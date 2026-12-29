// SPDX-License-Identifier: GPL-3.0-or-later

package sauvegarde

import (
	"bufio"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"

	"mirador-stack/internal/adresses"
	"mirador-stack/internal/server/secrets"
)

// Relecture des copies distantes (SPEC § 532) : une fois par mois et par
// destination, la dernière copie est téléchargée et contrôlée comme l'archive
// locale (§ 520). Elle passe en flux : seule la base est écrite sur le disque,
// le temps du contrôle.

const (
	cleRelectureDistante = "sauvegarde_relecture_distante"
	// rythmeDistante : un mois moins quelques heures, pour tomber à la même
	// sauvegarde du soir et ne pas glisser d'un jour chaque mois.
	rythmeDistante  = 30*24*time.Hour - 6*time.Hour
	repriseDistante = 20 * time.Hour // essai empêché : à la sauvegarde du lendemain
	essaisDistante  = 3              // réseau coupé : trois soirs de suite, puis un mois
	dureeMaxDistant = time.Hour      // par destination
)

// Raisons d'une relecture pas faite : ni bonne, ni abîmée.
const (
	EmpecheeRefus  = "refus"  // clé qui ne peut qu'écrire (conseillée pour S3)
	EmpecheeReseau = "reseau" // coupure, délai, service en panne
	EmpecheePlace  = "place"  // disque du serveur
)

var (
	errRefus    = errors.New("lecture refusée")
	errAbsente  = errors.New("copie absente de la destination")
	errDistante = errors.New("destination injoignable")
)

// RelectureDistante : ce que l'on sait des copies d'une destination.
type RelectureDistante struct {
	Le       int64  `json:"le,omitempty"`      // dernier contrôle fini (bon ou abîmé)
	Archive  string `json:"archive,omitempty"` // archive contrôlée
	Erreur   string `json:"erreur,omitempty"`  // copie abîmée ou absente ; vide : bonne
	Empechee string `json:"empechee,omitempty"`
	Detail   string `json:"detail,omitempty"` // erreur du dernier essai empêché
	Essais   int    `json:"essais,omitempty"` // empêchés par le réseau, à la suite
	Prochain int64  `json:"prochain,omitempty"`
}

// LireRelecturesDistantes : par nom de destination ; vide si rien n'est fait.
func LireRelecturesDistantes(ctx context.Context, db *sql.DB) (map[string]RelectureDistante, error) {
	l := map[string]RelectureDistante{}
	var v string
	err := db.QueryRowContext(ctx, `SELECT valeur FROM reglages WHERE cle = ?`, cleRelectureDistante).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return l, nil
	}
	if err != nil {
		return nil, err
	}
	if json.Unmarshal([]byte(v), &l) != nil || l == nil {
		return map[string]RelectureDistante{}, nil // à refaire
	}
	return l, nil
}

// NomsDistantes : destinations des réglages, pour l'affichage et la mesure.
func (r Reglages) NomsDistantes() []string {
	var l []string
	for _, d := range (&Planificateur{}).distantes(r) {
		l = append(l, d.Nom())
	}
	return l
}

// relireDistantes : appelée après chaque sauvegarde.
func (p *Planificateur) relireDistantes(ctx context.Context, r Reglages) error {
	dest := p.distantes(r)
	avant, err := LireRelecturesDistantes(ctx, p.Sources.DB)
	if err != nil || len(dest) == 0 && len(avant) == 0 {
		return err
	}
	h, err := Historique(ctx, p.Sources.DB, 60)
	if err != nil {
		return err
	}
	apres := map[string]RelectureDistante{} // destination retirée des réglages : oubliée
	change := len(dest) != len(avant)
	for _, d := range dest {
		x := avant[d.Nom()]
		if e, ok := derniereCopie(h, d.Nom()); ok && p.distanteDue(x, filepath.Base(e.Fichier)) {
			x = p.relireDistante(ctx, d, e, x)
			if err := ctx.Err(); err != nil {
				return err // arrêt du serveur : rien à noter
			}
			change = true
		}
		apres[d.Nom()] = x
	}
	if !change {
		return nil
	}
	brut, err := json.Marshal(apres)
	if err != nil {
		return err
	}
	_, err = p.Sources.DB.ExecContext(ctx, `INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, ?, ?, 'mirador')
		ON CONFLICT(cle) DO UPDATE SET valeur = excluded.valeur, modifie_le = excluded.modifie_le`, cleRelectureDistante, string(brut), p.Maintenant().Unix())
	p.prevenir()
	return err
}

// derniereCopie : dernière archive envoyée à cette destination.
func derniereCopie(h []Execution, nom string) (Execution, bool) {
	i := slices.IndexFunc(h, func(e Execution) bool {
		return e.Fichier != "" && slices.Contains(strings.Split(e.Destinations, ", "), nom)
	})
	if i < 0 {
		return Execution{}, false
	}
	return h[i], true
}

// distanteDue : une copie abîmée est relue dès qu'il y en a une plus récente,
// l'alerte se ferme alors toute seule. Date trop loin (horloge du serveur
// reculée) : relue.
func (p *Planificateur) distanteDue(x RelectureDistante, archive string) bool {
	if x.Erreur != "" && x.Archive == archive {
		return false
	}
	t, prochain := p.Maintenant(), time.Unix(x.Prochain, 0)
	return !t.Before(prochain) || prochain.Sub(t) > 2*rythmeDistante
}

// relireDistante : contrôle la copie et dit ce qu'il faut retenir.
func (p *Planificateur) relireDistante(ctx context.Context, d Destination, e Execution, x RelectureDistante) RelectureDistante {
	t, archive := p.Maintenant(), filepath.Base(e.Fichier)
	ctxR, fin := context.WithTimeout(ctx, dureeMaxDistant)
	defer fin()
	err := controlerDistante(ctxR, d, archive, e.Taille, p.Cle, p.Sources.Dossier)
	empecher := func(raison string, dans time.Duration) RelectureDistante {
		// Une copie vue abîmée le reste : l'alerte ne se ferme pas sur une coupure.
		x.Empechee, x.Detail, x.Prochain = raison, tronquer(err.Error(), 300), t.Add(dans).Unix()
		return x
	}
	switch {
	case err == nil:
		p.Journal.Info("copie distante relue : bonne", "destination", d.Nom(), "archive", archive, "duree", p.Maintenant().Sub(t).Round(time.Second).String())
		return RelectureDistante{Le: t.Unix(), Archive: archive, Prochain: t.Add(rythmeDistante).Unix()}
	case errors.Is(err, errRefus):
		p.Journal.Info("copie distante pas relue : lecture refusée", "destination", d.Nom())
		x.Essais = 0
		return empecher(EmpecheeRefus, repriseDistante)
	case errors.Is(err, errTravail):
		p.Journal.Warn("copie distante pas relue", "destination", d.Nom(), "erreur", err)
		return empecher(EmpecheePlace, repriseDistante)
	case errors.Is(err, errDistante) || ctxR.Err() != nil:
		p.Journal.Warn("copie distante pas relue", "destination", d.Nom(), "erreur", err)
		if x.Essais++; x.Essais >= essaisDistante {
			x.Essais = 0
			return empecher(EmpecheeReseau, rythmeDistante)
		}
		return empecher(EmpecheeReseau, repriseDistante)
	}
	p.Journal.Error("copie distante illisible", "destination", d.Nom(), "archive", archive, "erreur", err)
	return RelectureDistante{Le: t.Unix(), Archive: archive, Erreur: tronquer(err.Error(), 300)}
}

// controlerDistante : taille d'abord (rien à télécharger si elle est fausse),
// puis lecture entière.
func controlerDistante(ctx context.Context, d Destination, archive string, taille int64, cle []byte, dossier string) error {
	if err := VerifierPlace(dossier); err != nil {
		return errors.Join(errTravail, err)
	}
	f, vue, err := d.Ouvrir(ctx, archive)
	if err != nil {
		return err
	}
	defer f.Close()
	if vue >= 0 && taille > 0 && vue != taille {
		return fmt.Errorf("copie de %d octets, %d envoyés", vue, taille)
	}
	// Jamais plus que la taille attendue : une destination ne fait pas
	// télécharger sans fin.
	var borne io.Reader = f
	if taille > 0 {
		borne = io.LimitReader(f, taille)
	}
	suivi := &lecteurSuivi{r: borne}
	// 1 Mio d'avance : SFTP demande alors plusieurs morceaux à la fois.
	err = relireFlux(ctx, bufio.NewReaderSize(suivi, 1<<20), cle, dossier)
	if err != nil && suivi.err != nil {
		return errors.Join(errDistante, suivi.err) // la coupure, pas l'archive
	}
	return err
}

// lecteurSuivi retient une erreur de lecture : elle distingue une coupure
// d'une archive abîmée.
type lecteurSuivi struct {
	r   io.Reader
	err error
}

func (l *lecteurSuivi) Read(b []byte) (int, error) {
	n, err := l.r.Read(b)
	if err != nil && !errors.Is(err, io.EOF) {
		l.err = err
	}
	return n, err
}

// --- Lecture d'une copie ------------------------------------------------------------

// fluxSFTP ferme aussi la connexion.
type fluxSFTP struct {
	*sftp.File
	cl *sftp.Client
	cs *ssh.Client
}

func (f *fluxSFTP) Close() error {
	return errors.Join(f.File.Close(), f.cl.Close(), f.cs.Close())
}

// Ouvrir : copie à lire et sa taille.
func (d *destinationSFTP) Ouvrir(ctx context.Context, archive string) (io.ReadCloser, int64, error) {
	cl, cs, err := d.connecter(ctx)
	if err != nil {
		return nil, 0, errors.Join(errDistante, err)
	}
	fermer := func(err error) (io.ReadCloser, int64, error) {
		_, _ = cl.Close(), cs.Close()
		switch {
		case errors.Is(err, fs.ErrNotExist):
			err = errAbsente
		case errors.Is(err, fs.ErrPermission):
			err = errors.Join(errRefus, err)
		default:
			err = errors.Join(errDistante, err)
		}
		return nil, 0, err
	}
	f, err := cl.Open(path.Join(d.r.Dossier, archive))
	if err != nil {
		return fermer(err)
	}
	info, err := f.Stat()
	if err != nil {
		return fermer(err)
	}
	return &fluxSFTP{f, cl, cs}, info.Size(), nil
}

// empreinteVide : SHA-256 d'une requête sans corps.
var empreinteVide = func() string { h := sha256.Sum256(nil); return hex.EncodeToString(h[:]) }()

// Ouvrir : la clé conseillée n'a que le droit d'écrire ; elle est alors
// refusée (403), ce qui n'est pas une panne.
func (d *destinationS3) Ouvrir(ctx context.Context, archive string) (io.ReadCloser, int64, error) {
	secret, err := secrets.Dechiffrer(d.cle, UsageSecretS3, d.r.Secret)
	if err != nil {
		return nil, 0, errors.Join(errDistante, err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, d.adresse(archive), nil)
	if err != nil {
		return nil, 0, errors.Join(errDistante, err)
	}
	req.Header.Set("x-amz-content-sha256", empreinteVide)
	identite := aws.Credentials{AccessKeyID: d.r.CleAcces, SecretAccessKey: secret}
	if err := v4.NewSigner().SignHTTP(ctx, identite, req, empreinteVide, "s3", d.r.Region, time.Now()); err != nil {
		return nil, 0, errors.Join(errDistante, err)
	}
	client := d.client
	if client == nil {
		client = adresses.ClientLAN(0) // durée : celle du contexte
	}
	resp, err := client.Do(req) //nolint:bodyclose // rendu à l'appelant, ou fermé plus bas
	if err != nil {
		return nil, 0, errors.Join(errDistante, err)
	}
	if resp.StatusCode == http.StatusOK {
		return resp.Body, resp.ContentLength, nil
	}
	defer resp.Body.Close()
	extrait, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
	detail := fmt.Errorf("HTTP %d : %s", resp.StatusCode, ligneCourte(extrait))
	switch resp.StatusCode {
	case http.StatusNotFound:
		return nil, 0, errAbsente
	case http.StatusForbidden, http.StatusUnauthorized:
		return nil, 0, errors.Join(errRefus, detail)
	}
	return nil, 0, errors.Join(errDistante, detail)
}

// adresse de l'archive dans le compartiment (envoi et relecture).
func (d *destinationS3) adresse(archive string) string {
	u, _ := url.Parse(d.r.Adresse)
	cle := strings.TrimPrefix(d.r.Prefixe+archive, "/")
	if d.r.StyleHote {
		u.Host = d.r.Seau + "." + u.Host
		u.Path = "/" + cle
	} else {
		u.Path = "/" + d.r.Seau + "/" + cle
	}
	return u.String()
}
