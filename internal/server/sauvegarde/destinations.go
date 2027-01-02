// SPDX-License-Identifier: GPL-3.0-or-later

package sauvegarde

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"

	"mirador-stack/internal/adresses"
	"mirador-stack/internal/server/secrets"
)

// Usages des secrets (liés au chiffré, voir le paquet secrets).
const (
	UsageCleSSH   = "sauvegarde.sftp.cle_ssh"
	UsageSecretS3 = "sauvegarde.s3.secret" // #nosec G101 -- nom d'usage d'un secret, pas un secret
)

// --- SFTP --------------------------------------------------------------------------

// SFTP : copie des archives sur un serveur SFTP, avec rétention.
type SFTP struct {
	Hote          string `json:"hote"` // nom:port
	Utilisateur   string `json:"utilisateur"`
	Dossier       string `json:"dossier"`        // chemin absolu sur le serveur
	EmpreinteHote string `json:"empreinte_hote"` // « SHA256:… » (ssh-keygen -lf) : OBLIGATOIRE
	CleSSH        string `json:"cle_ssh"`        // clé privée OpenSSH sans phrase, chiffrée en base
}

var reEmpreinte = regexp.MustCompile(`^SHA256:[A-Za-z0-9+/]{43}$`)

func (s *SFTP) valider() error {
	var errs []error
	if _, _, err := net.SplitHostPort(s.Hote); err != nil {
		errs = append(errs, errors.New("sftp.hote : nom:port attendu"))
	}
	if s.Utilisateur == "" || !strings.HasPrefix(s.Dossier, "/") {
		errs = append(errs, errors.New("sftp : utilisateur et dossier absolu obligatoires"))
	}
	if !reEmpreinte.MatchString(s.EmpreinteHote) {
		errs = append(errs, errors.New("sftp.empreinte_hote : « SHA256:… » obligatoire (ssh-keygen -lf), sinon un faux serveur passerait"))
	}
	if !secrets.EstChiffre(s.CleSSH) {
		errs = append(errs, errors.New("sftp.cle_ssh : doit être chiffrée avant enregistrement"))
	}
	return errors.Join(errs...)
}

type destinationSFTP struct {
	r   SFTP
	cle []byte
}

func (d *destinationSFTP) Nom() string { return "sftp " + d.r.Hote }

func (d *destinationSFTP) connecter(ctx context.Context) (*sftp.Client, *ssh.Client, error) {
	pem, err := secrets.Dechiffrer(d.cle, UsageCleSSH, d.r.CleSSH)
	if err != nil {
		return nil, nil, err
	}
	signeur, err := ssh.ParsePrivateKey([]byte(pem))
	if err != nil {
		return nil, nil, errors.New("clé SSH illisible (clé OpenSSH sans phrase de passe attendue)")
	}
	conf := &ssh.ClientConfig{
		User: d.r.Utilisateur,
		Auth: []ssh.AuthMethod{ssh.PublicKeys(signeur)},
		HostKeyCallback: func(_ string, _ net.Addr, k ssh.PublicKey) error {
			if ssh.FingerprintSHA256(k) != d.r.EmpreinteHote {
				return fmt.Errorf("empreinte du serveur %s différente de celle attendue : connexion refusée", ssh.FingerprintSHA256(k))
			}
			return nil
		},
		Timeout: 20 * time.Second,
	}
	conn, err := adresses.NumeroteurLAN(20*time.Second).DialContext(ctx, "tcp", d.r.Hote)
	if err != nil {
		return nil, nil, err
	}
	// conf.Timeout ne borne que ssh.Dial : la poignée de main sur une
	// connexion déjà ouverte reste bloquée si l'hôte ne répond plus.
	_ = conn.SetDeadline(time.Now().Add(conf.Timeout))
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() }) // contexte annulé pendant la poignée de main
	c, chans, reqs, err := ssh.NewClientConn(conn, d.r.Hote, conf)
	stop()
	if err != nil {
		_ = conn.Close()
		return nil, nil, err
	}
	_ = conn.SetDeadline(time.Time{})
	cs := ssh.NewClient(c, chans, reqs)
	// Contexte annulé (délai, arrêt du serveur) : la connexion est fermée,
	// ce qui débloque une copie figée (NAS qui ne répond plus).
	context.AfterFunc(ctx, func() { _ = cs.Close() })
	cl, err := sftp.NewClient(cs)
	if err != nil {
		_ = cs.Close()
		return nil, nil, err
	}
	return cl, cs, nil
}

// Envoyer copie l'archive (nom provisoire puis renommage : jamais d'archive
// à moitié copiée sous le nom final), puis applique la rétention distante.
func (d *destinationSFTP) Envoyer(ctx context.Context, chemin string, conserver int) error {
	cl, cs, err := d.connecter(ctx)
	if err != nil {
		return err
	}
	defer cs.Close()
	defer cl.Close()
	src, err := os.Open(chemin) // #nosec G304 -- archive écrite par le serveur
	if err != nil {
		return err
	}
	defer src.Close()
	nom := filepath.Base(chemin)
	final := path.Join(d.r.Dossier, nom)
	tmp := final + ".tmp"
	retirerRestes(cl, d.r.Dossier, nom)
	dst, err := cl.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err != nil {
		return err
	}
	if _, err := io.Copy(dst, src); err != nil {
		_ = dst.Close()
		_ = cl.Remove(tmp)
		return err
	}
	if err := dst.Close(); err != nil {
		_ = cl.Remove(tmp)
		return err
	}
	if err := controlerTaille(cl, src, tmp); err != nil {
		return err
	}
	_ = cl.Remove(final)
	if err := cl.Rename(tmp, final); err != nil {
		return err
	}
	// Rétention : seulement les fichiers nommés par mirador.
	entrees, err := cl.ReadDir(d.r.Dossier)
	if err != nil {
		return err
	}
	var noms []string
	for _, e := range entrees {
		if reNom.MatchString(e.Name()) {
			noms = append(noms, e.Name())
		}
	}
	sort.Slice(noms, func(i, j int) bool { // le nom contient la date : ordre = âge
		di, dj := reNom.FindStringSubmatch(noms[i])[1], reNom.FindStringSubmatch(noms[j])[1]
		if di != dj {
			return di > dj
		}
		return numero(noms[i]) > numero(noms[j])
	})
	var errs []error
	for _, n := range noms[min(conserver, len(noms)):] {
		errs = append(errs, cl.Remove(path.Join(d.r.Dossier, n)))
	}
	return errors.Join(errs...)
}

// reReste : copie distante jamais finie (arrêt du serveur, réseau coupé) :
// la connexion étant fermée, elle n'a pas pu être supprimée sur le moment.
var reReste = regexp.MustCompile(`^mirador-(\d{8}-\d{6})(-\d{1,3})?\.sauvegarde\.tmp$`)

// retirerRestes supprime ces copies avant un envoi : la rétention ne les voit
// pas, et chaque archive a un autre nom : elles remplissaient peu à peu le
// NAS. Seulement celles plus vieilles de 3 h que l'archive envoyée (une
// sauvegarde dure 2 h au plus). Un échec ici n'empêche pas l'envoi.
func retirerRestes(cl *sftp.Client, dossier, archive string) {
	date := func(nom string, re *regexp.Regexp) (time.Time, bool) {
		m := re.FindStringSubmatch(nom)
		if m == nil {
			return time.Time{}, false
		}
		t, err := time.Parse("20060102-150405", m[1])
		return t, err == nil
	}
	actuelle, ok := date(archive, reNom)
	entrees, err := cl.ReadDir(dossier)
	if !ok || err != nil {
		return
	}
	for _, e := range entrees {
		if t, ok := date(e.Name(), reReste); ok && e.Mode().IsRegular() && actuelle.Sub(t) > 3*time.Hour {
			_ = cl.Remove(path.Join(dossier, e.Name()))
		}
	}
}

// distantStat : ce qu'il faut du client SFTP pour contrôler une copie.
type distantStat interface {
	Stat(p string) (os.FileInfo, error)
	Remove(p string) error
}

// controlerTaille : avant de donner son nom final à la copie distante, sa
// taille doit être celle de l'archive locale (revue du 29/11) ; sinon
// (disque du NAS plein, copie tronquée sans erreur), le fichier provisoire
// est supprimé et l'envoi échoue (alerte SauvegardeEnEchec).
func controlerTaille(cl distantStat, local *os.File, tmp string) error {
	infoLocale, err := local.Stat()
	if err != nil {
		_ = cl.Remove(tmp)
		return err
	}
	infoDistante, err := cl.Stat(tmp)
	if err != nil {
		_ = cl.Remove(tmp)
		return fmt.Errorf("copie distante introuvable après l'envoi : %w", err)
	}
	if infoDistante.Size() != infoLocale.Size() {
		_ = cl.Remove(tmp)
		return fmt.Errorf("copie distante incomplète (%d octets sur %d) : supprimée", infoDistante.Size(), infoLocale.Size())
	}
	return nil
}

// --- S3 ----------------------------------------------------------------------------

// S3 : envoi des archives dans un compartiment compatible S3. Mirador
// n'efface rien : la rétention se règle par une règle de cycle de vie du
// compartiment, et la clé peut n'avoir que le droit d'écrire (une machine
// compromise ne peut pas détruire les sauvegardes).
type S3 struct {
	Adresse   string `json:"adresse"`    // https://s3.fr-par.scw.cloud
	Region    string `json:"region"`     // fr-par
	Seau      string `json:"seau"`       // compartiment
	Prefixe   string `json:"prefixe"`    // ex. mirador/
	CleAcces  string `json:"cle_acces"`  // identifiant (pas secret)
	Secret    string `json:"secret"`     // chiffré en base
	StyleHote bool   `json:"style_hote"` // https://seau.adresse/… au lieu de https://adresse/seau/…
}

// TailleMaxS3 : un seul envoi S3 est limité à 5 Gio.
const TailleMaxS3 = 5 << 30

var reSeau = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)

func (s *S3) valider() error {
	var errs []error
	u, err := url.Parse(s.Adresse)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.Path != "" && u.Path != "/" {
		errs = append(errs, errors.New("s3.adresse : https://hôte attendu"))
	}
	if s.Region == "" || !reSeau.MatchString(s.Seau) || s.CleAcces == "" {
		errs = append(errs, errors.New("s3 : région, compartiment et clé d'accès obligatoires"))
	}
	if strings.Contains(s.Prefixe, "..") || strings.HasPrefix(s.Prefixe, "/") {
		errs = append(errs, errors.New("s3.prefixe : sans « .. » et sans « / » au début"))
	}
	if !secrets.EstChiffre(s.Secret) {
		errs = append(errs, errors.New("s3.secret : doit être chiffré avant enregistrement"))
	}
	return errors.Join(errs...)
}

type destinationS3 struct {
	r      S3
	cle    []byte
	client *http.Client // nil : client par défaut (tests : remplacé)
}

func (d *destinationS3) Nom() string { return "s3 " + d.r.Seau }

func (d *destinationS3) Envoyer(ctx context.Context, chemin string, _ int) error {
	secret, err := secrets.Dechiffrer(d.cle, UsageSecretS3, d.r.Secret)
	if err != nil {
		return err
	}
	f, err := os.Open(chemin) // #nosec G304 -- archive écrite par le serveur
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if info.Size() > TailleMaxS3 {
		return errors.New("archive de plus de 5 Go : trop grosse pour un envoi S3 (utiliser SFTP, ou ne pas inclure métriques et logs)")
	}
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	empreinte := hex.EncodeToString(h.Sum(nil))
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	ctx, annuler := context.WithTimeout(ctx, 2*time.Hour)
	defer annuler()
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, d.adresse(filepath.Base(chemin)), f)
	if err != nil {
		return err
	}
	req.ContentLength = info.Size()
	req.Header.Set("x-amz-content-sha256", empreinte)
	req.Header.Set("Content-Type", "application/octet-stream")
	identite := aws.Credentials{AccessKeyID: d.r.CleAcces, SecretAccessKey: secret}
	if err := signataireS3().SignHTTP(ctx, identite, req, empreinte, "s3", d.r.Region, time.Now()); err != nil {
		return err
	}
	client := d.client
	if client == nil {
		client = adresses.ClientLAN(0) // durée : celle du contexte
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	extrait, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
	if resp.StatusCode != http.StatusOK {
		if l := ligneCourte(extrait); l != "" {
			return fmt.Errorf("HTTP %d : %s", resp.StatusCode, l)
		}
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return nil
}

// signataireS3 : S3 signe le chemin tel qu'il est dans l'adresse, encodé une
// seule fois (les autres services d'AWS l'encodent deux fois) : sans ce
// réglage, un espace ou un accent dans le préfixe fait refuser la signature.
func signataireS3() *v4.Signer {
	return v4.NewSigner(func(o *v4.SignerOptions) { o.DisableURIPathEscaping = true })
}

// encoderCheminS3 : tout sauf les lettres sans accent, les chiffres, « - _ . ~ »
// et « / », comme S3 le refait pour contrôler la signature (Go laisse « + » ou
// « : » tels quels).
func encoderCheminS3(chemin string) string {
	var b strings.Builder
	for _, c := range []byte(chemin) {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', strings.IndexByte("-_.~/", c) >= 0:
			b.WriteByte(c)
		default:
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// ligneCourte : première ligne d'une réponse d'erreur, nettoyée (sans
// caractère de contrôle) et bornée à 120 caractères (revue du 28/11 : la
// réponse entière, jusqu'à 2 Kio, était recopiée dans l'erreur affichée).
// Le code S3 (« <Code>AccessDenied</Code> ») est gardé s'il est là.
func ligneCourte(b []byte) string {
	s := strings.ToValidUTF8(string(b), "")
	if i := strings.Index(s, "<Code>"); i >= 0 {
		if j := strings.Index(s[i:], "</Code>"); j > 0 {
			s = s[i+len("<Code>") : i+j]
		}
	}
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
	if r := []rune(s); len(r) > 120 {
		s = string(r[:120]) + "…"
	}
	return strings.TrimSpace(s)
}
