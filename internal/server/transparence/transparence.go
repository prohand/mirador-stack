// SPDX-License-Identifier: GPL-3.0-or-later

// Package transparence signale un certificat créé pour vos domaines sans vous
// (SPEC § 395). Toute autorité doit écrire ses certificats dans des journaux
// publics (« Certificate Transparency »). Le service Cert Spotter les lit ;
// mirador lui demande une fois par jour ce qui est nouveau.
//
// Décoché par défaut : le nom de vos domaines sort du serveur.
package transparence

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"mirador-stack/internal/server/heuresure"
)

const (
	// URLService : sans compte, dix recherches par heure pour un domaine
	// entier ; nous nous arrêtons à huit.
	URLService      = "https://api.certspotter.com/v1/issuances"
	parHeure        = 8
	rythme          = 24 * time.Hour
	apresErreur     = 30 * time.Minute // puis le double à chaque échec de suite
	apresErreurMax  = 6 * time.Hour
	tailleMax       = 8 << 20
	maxDomaines     = 100
	maxNoms         = 300 // noms retenus par domaine
	maxNouveaux     = 20  // certificats à regarder, par domaine
	gardeNouveau    = 30 * 24 * time.Hour
	cleResultat     = "transparence.resultats"
	maxNomsMontres  = 5
	messageLimite   = "limite de Cert Spotter atteinte : suite dans une heure"
	Metrique        = "mirador_certificat_inconnu"
	RaisonAutorite  = "autorité jamais vue pour ce domaine"
	RaisonNom       = "nom jamais vu"
	premierPassages = 10 // pages lues au plus pour apprendre un domaine
)

// Certificat : créé pour un de vos domaines, avec quelque chose de nouveau.
type Certificat struct {
	ID       string   `json:"id"`
	Vu       int64    `json:"vu"`
	Debut    int64    `json:"debut"`
	Fin      int64    `json:"fin"`
	Autorite string   `json:"autorite"`
	Noms     []string `json:"noms"`
	Raison   string   `json:"raison"` // français, traduit à l'affichage
}

// Grave : autorité inconnue. Un nom de plus chez l'autorité habituelle est
// presque toujours un nouveau service à vous.
func (c Certificat) Grave() bool { return c.Raison == RaisonAutorite }

// Domaine : ce qu'on sait d'un domaine.
type Domaine struct {
	Le        int64        `json:"le"`               // dernière lecture finie
	Essai     int64        `json:"essai,omitempty"`  // dernier essai
	Dernier   string       `json:"dernier"`          // numéro du dernier certificat lu
	Appris    int64        `json:"appris"`           // première lecture finie : la suite est comparée
	Pages     int          `json:"pages,omitempty"`  // lues pour apprendre
	Lu        int64        `json:"lu,omitempty"`     // dernière lecture complète (Le revient à zéro pendant la suivante)
	Erreur    string       `json:"erreur,omitempty"` // dernier essai
	Echecs    int          `json:"echecs,omitempty"` // essais ratés de suite
	Autorites []string     `json:"autorites,omitempty"`
	Noms      []string     `json:"noms,omitempty"`
	Nouveaux  []Certificat `json:"nouveaux,omitempty"`
}

// Suivi : la boucle.
type Suivi struct {
	DB       *sql.DB
	Journal  *slog.Logger
	Client   *http.Client
	URL      string // essais
	Domaines func(context.Context) ([]string, error)

	// ApresChange : résultats écrits, pages ouvertes à prévenir ; nil : rien.
	ApresChange func()

	mu       sync.Mutex // un passage à la fois
	demandes []time.Time
	force    bool
	verrou   sync.Mutex // force
}

// Demander : passage dans la minute.
func (s *Suivi) Demander() {
	s.verrou.Lock()
	s.force = true
	s.verrou.Unlock()
}

// Boucle : rien n'est demandé tant que le réglage est décoché.
func (s *Suivi) Boucle(ctx context.Context, active func() bool) {
	tic := time.NewTicker(time.Minute)
	defer tic.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tic.C:
		}
		if !active() {
			continue
		}
		if err := s.Tour(ctx, heuresure.Maintenant(), active); err != nil && ctx.Err() == nil {
			s.Journal.Warn("certificats publics", "erreur", err)
		}
	}
}

// Tour : un domaine au plus par passage, celui qui attend depuis le plus
// longtemps. active est relu avant d'écrire : le réglage a pu être décoché
// pendant la lecture, et tout effacé.
func (s *Suivi) Tour(ctx context.Context, t time.Time, active func() bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.verrou.Lock()
	force := s.force
	s.force = false
	s.verrou.Unlock()
	domaines, err := s.Domaines(ctx)
	if err != nil {
		return err
	}
	slices.Sort(domaines)
	domaines = slices.Compact(domaines)
	domaines = domaines[:min(len(domaines), maxDomaines)]
	tout, err := Lire(ctx, s.DB)
	if err != nil {
		return err
	}
	retires := false
	for d := range tout {
		if !slices.Contains(domaines, d) {
			delete(tout, d)
			retires = true
		}
	}
	if force { // tous à relire, sauf ceux lus il y a peu
		for d, x := range tout {
			if t.Sub(time.Unix(x.Essai, 0)) > 10*time.Minute {
				x.Lu = max(x.Lu, x.Le)
				x.Le, x.Essai = 0, 0
				tout[d] = x
				retires = true
			}
		}
	}
	d := aLire(domaines, tout, t)
	s.demandes = slices.DeleteFunc(s.demandes, func(x time.Time) bool { return t.Sub(x) >= time.Hour })
	if d == "" || len(s.demandes) >= parHeure {
		if retires && active() {
			return s.noter(ctx, tout, t)
		}
		return nil
	}
	s.demandes = append(s.demandes, t)
	x := tout[d]
	x.Essai, x.Erreur = t.Unix(), ""
	l, err := s.demander(ctx, d, x.Dernier)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		x.Lu = max(x.Lu, x.Le) // écrit par une version d'avant : gardé
		x.Echecs++
		if x.Erreur = err.Error(); x.Erreur == messageLimite { // valable pour tous
			s.demandes = slices.Repeat([]time.Time{t}, parHeure)
		}
	} else {
		x.Echecs = 0
		x.ajouter(d, l, t)
	}
	if !active() {
		return nil
	}
	tout[d] = x
	return s.noter(ctx, tout, t)
}

// aLire : le domaine le plus en retard ; vide : tous à jour.
func aLire(domaines []string, tout map[string]Domaine, t time.Time) string {
	choix, plusVieux := "", int64(0)
	for _, d := range domaines {
		x := tout[d]
		attente := rythme
		if x.Erreur == messageLimite {
			attente = time.Hour
		} else if x.Erreur != "" {
			// Une panne du service dure rarement : vite refait, puis de moins en moins.
			attente = min(apresErreur<<min(max(x.Echecs-1, 0), 4), apresErreurMax)
		}
		// Le == 0 : lecture pas finie (domaine nouveau, ou pages à suivre).
		// Essai daté du futur (l'heure du serveur a été fausse) : à refaire.
		depuis := t.Sub(time.Unix(x.Essai, 0))
		if x.Erreur == "" && x.Le == 0 || depuis >= attente || depuis < -time.Hour {
			if choix == "" || x.Essai < plusVieux {
				choix, plusVieux = d, x.Essai
			}
		}
	}
	return choix
}

// ajouter : apprend ce qui existe la première fois, puis compare.
func (x *Domaine) ajouter(domaine string, l []emission, t time.Time) {
	for _, e := range l {
		autorite, noms := e.autorite(), e.noms(domaine)
		raison := ""
		if !slices.Contains(x.Autorites, autorite) {
			raison = RaisonAutorite
			x.Autorites = append(x.Autorites, autorite)
		}
		for _, n := range noms {
			if !slices.Contains(x.Noms, n) && len(x.Noms) < maxNoms {
				raison = cmp.Or(raison, RaisonNom)
				x.Noms = append(x.Noms, n)
			}
		}
		// Plus ancien que la première lecture : appris sans rien signaler
		// (domaine aux certificats si nombreux qu'il en restait à lire).
		if x.Appris > 0 && raison != "" && e.NotAfter.After(t) && e.NotBefore.Unix() > x.Appris-2*24*3600 {
			x.Nouveaux = append(x.Nouveaux, Certificat{ID: e.ID, Vu: t.Unix(), Debut: e.NotBefore.Unix(), Fin: e.NotAfter.Unix(),
				Autorite: autorite, Noms: noms[:min(len(noms), maxNomsMontres)], Raison: raison})
		}
		x.Dernier = e.ID
	}
	x.Nouveaux = slices.DeleteFunc(x.Nouveaux, func(c Certificat) bool { return t.Sub(time.Unix(c.Vu, 0)) > gardeNouveau })
	x.Nouveaux = x.Nouveaux[max(0, len(x.Nouveaux)-maxNouveaux):]
	if len(l) == 0 || x.Appris == 0 && x.Pages+1 >= premierPassages {
		if x.Appris == 0 {
			x.Appris = t.Unix()
		}
		x.Le, x.Lu, x.Pages = t.Unix(), t.Unix(), 0
		return
	}
	// D'autres pages peut-être : la suite au passage d'après.
	x.Lu = max(x.Lu, x.Le)
	x.Le = 0
	if x.Appris == 0 {
		x.Pages++
	}
}

// emission : un certificat, tel que Cert Spotter l'écrit.
type emission struct {
	ID       string   `json:"id"`
	DNSNames []string `json:"dns_names"`
	Issuer   struct {
		Nom       string `json:"friendly_name"`
		Technique string `json:"name"`
	} `json:"issuer"`
	NotBefore time.Time `json:"not_before"`
	NotAfter  time.Time `json:"not_after"`
}

// autorite : « Let's Encrypt », pas « R11 » : ses certificats
// intermédiaires changent plusieurs fois par an.
func (e emission) autorite() string {
	n := e.Issuer.Nom
	if n == "" {
		for _, p := range strings.Split(e.Issuer.Technique, ", ") {
			if v, ok := strings.CutPrefix(p, "O="); ok {
				n = v
			}
		}
	}
	return couper(cmp.Or(n, e.Issuer.Technique, "inconnue"), 80)
}

// noms : ceux de ce domaine seulement (un certificat peut en porter d'autres).
func (e emission) noms(domaine string) (out []string) {
	for _, n := range e.DNSNames {
		n = strings.ToLower(n)
		if (n == domaine || strings.HasSuffix(n, "."+domaine)) && len(n) <= 253 && !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	slices.Sort(out)
	return out
}

func (s *Suivi) demander(ctx context.Context, domaine, apres string) ([]emission, error) {
	v := url.Values{"domain": {domaine}, "include_subdomains": {"true"}, "expand": {"dns_names", "issuer"}}
	if apres != "" {
		v.Set("after", apres)
	}
	ctx, fin := context.WithTimeout(ctx, 60*time.Second)
	defer fin()
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, cmp.Or(s.URL, URLService)+"?"+v.Encode(), nil)
	if err != nil {
		return nil, err
	}
	r.Header.Set("User-Agent", "mirador-stack")
	rep, err := s.Client.Do(r)
	if err != nil {
		var e *url.Error
		if errors.As(err, &e) {
			err = e.Err // sans l'adresse, qui porte le nom du domaine
		}
		return nil, fmt.Errorf("pas de réponse de Cert Spotter : %w", err)
	}
	defer rep.Body.Close()
	if rep.StatusCode == http.StatusTooManyRequests {
		return nil, errors.New(messageLimite)
	}
	if rep.StatusCode >= 500 { // de leur côté, rien à faire ici (SPEC § 629)
		return nil, errors.New("Cert Spotter est en panne (réponse " + strconv.Itoa(rep.StatusCode) + ")")
	}
	if rep.StatusCode != http.StatusOK {
		return nil, errors.New("réponse " + strconv.Itoa(rep.StatusCode) + " de Cert Spotter")
	}
	b, err := io.ReadAll(io.LimitReader(rep.Body, tailleMax+1))
	if err != nil {
		return nil, err
	}
	if len(b) > tailleMax {
		return nil, errors.New("réponse de Cert Spotter trop longue")
	}
	var l []emission
	if err := json.Unmarshal(b, &l); err != nil {
		return nil, errors.New("réponse de Cert Spotter illisible")
	}
	for _, e := range l {
		if _, err := strconv.ParseUint(e.ID, 10, 64); err != nil {
			return nil, errors.New("réponse de Cert Spotter illisible")
		}
	}
	return l, nil
}

// EnPanne : l'échec dure (deux jours sans lecture complète, ou quatre essais
// ratés pour un domaine jamais lu). Avant, rien à faire : le service est
// relu tout seul et ce qui est montré reste juste.
func (x Domaine) EnPanne(t time.Time) bool {
	lu := max(x.Le, x.Lu)
	if x.Erreur == "" || lu == 0 {
		return x.Erreur != "" && x.Echecs > 3
	}
	return t.Sub(time.Unix(lu, 0)) >= 2*rythme
}

// Lire : ce qu'on sait de chaque domaine.
func Lire(ctx context.Context, db *sql.DB) (map[string]Domaine, error) {
	out := map[string]Domaine{}
	var brut string
	err := db.QueryRowContext(ctx, `SELECT valeur FROM reglages WHERE cle = ?`, cleResultat).Scan(&brut)
	if errors.Is(err, sql.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	return out, json.Unmarshal([]byte(brut), &out)
}

func (s *Suivi) noter(ctx context.Context, m map[string]Domaine, t time.Time) error {
	err := ecrire(ctx, s.DB, m, t)
	if err == nil && s.ApresChange != nil {
		s.ApresChange()
	}
	return err
}

func ecrire(ctx context.Context, db *sql.DB, m map[string]Domaine, t time.Time) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, ?, ?, 'mirador')
		ON CONFLICT(cle) DO UPDATE SET valeur = excluded.valeur, modifie_le = excluded.modifie_le`, cleResultat, string(b), t.Unix())
	return err
}

// Effacer : réglage décoché.
func Effacer(ctx context.Context, db *sql.DB) error {
	_, err := db.ExecContext(ctx, `DELETE FROM reglages WHERE cle = ?`, cleResultat)
	return err
}

func couper(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
