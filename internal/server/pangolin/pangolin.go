// SPDX-License-Identifier: GPL-3.0-or-later

// Package pangolin suit les tunnels d'un ou plusieurs serveurs Pangolin
// (SPEC § 411) : une lecture par minute de la liste des sites, par l'API
// d'intégration. Lecture seule ; l'état n'est gardé qu'en mémoire.
package pangolin

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"mirador-stack/internal/adresses"
	"mirador-stack/internal/gardien"
	"mirador-stack/internal/server/heuresure"
	"mirador-stack/internal/server/secrets"
)

const (
	CleReglage  = "pangolin"        // table reglages
	cleSites    = "pangolin_sites"  // derniers tunnels connus, relus au démarrage
	CleEteint   = "pangolin_eteint" // fonction éteinte : serveurs gardés, plus rien n'est lu
	MaxServeurs = 5

	rythme    = time.Minute
	delai     = 20 * time.Second
	parPage   = 100
	maxSites  = 500
	maxPages  = 50 // un serveur peut en rendre moins de parPage à la fois
	tailleMax = 4 << 20
	maxTexte  = 80
)

// Reglage d'un serveur.
type Reglage struct {
	ID      string `json:"id"`
	Nom     string `json:"nom"`
	Adresse string `json:"adresse"` // de l'API : https://api.example.org
	Org     string `json:"org"`     // identifiant de l'organisation
	Cle     string `json:"cle"`     // chiffrée
}

// UsageCle lie la clé chiffrée à son serveur.
func UsageCle(id string) string { return "pangolin.cle." + id }

// LireReglages : liste vide si jamais réglé.
func LireReglages(ctx context.Context, db *sql.DB) (l []Reglage, err error) {
	var brut string
	err = db.QueryRowContext(ctx, `SELECT valeur FROM reglages WHERE cle = ?`, CleReglage).Scan(&brut)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err == nil {
		err = json.Unmarshal([]byte(brut), &l)
	}
	return l[:min(len(l), MaxServeurs)], err
}

// NouvelID : jamais pris par un serveur de la liste.
func NouvelID(l []Reglage) string {
	n := 0
	for _, r := range l {
		x, _ := strconv.Atoi(r.ID)
		n = max(n, x)
	}
	return strconv.Itoa(n + 1)
}

// Adresse vérifie et range l'adresse de l'API. Celle de sa documentation
// (…/v1/docs) est acceptée : c'est elle que Pangolin montre.
func Adresse(s string) (string, error) {
	s = strings.TrimSpace(s)
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || len(s) > 200 {
		return "", errors.New("adresse attendue : https://api.example.org")
	}
	return "https://" + strings.ToLower(u.Host), nil
}

var reOrg = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// Organisation : lettres, chiffres et tirets, comme Pangolin les crée.
func Organisation(s string) (string, error) {
	if s = strings.TrimSpace(s); !reOrg.MatchString(s) {
		return "", errors.New("organisation : son identifiant, lettres, chiffres et tirets")
	}
	return s, nil
}

// Site : un tunnel, vu par Pangolin.
type Site struct {
	ID         int64
	Nom        string
	Genre      string // newt, wireguard, local
	EnLigne    bool
	Connu      bool // s'est déjà connecté au moins une fois
	Attente    bool // pas encore approuvé
	Version    string
	Noeud      string // serveur de sortie
	Ressources int
	Recu       float64 // Mo
	Envoye     float64
}

// Tunnel : faux pour un site « local », servi par le serveur lui-même.
func (s Site) Tunnel() bool { return s.Genre != "local" }

// OctetsRecus, OctetsEnvoyes : pour l'affichage.
func (s Site) OctetsRecus() int64   { return octets(s.Recu) }
func (s Site) OctetsEnvoyes() int64 { return octets(s.Envoye) }

func octets(mo float64) int64 { return int64(min(mo, 1e12) * (1 << 20)) }

// Etat d'un serveur. Une lecture ratée garde les derniers sites connus :
// sinon un tunnel coupé paraîtrait revenu.
type Etat struct {
	Reglage // sans la clé
	Sites   []Site
	Le      time.Time // dernière lecture réussie
	Erreur  string
	Essaye  bool
}

// Coupes : tunnels coupés qui ont déjà marché.
func (e Etat) Coupes() (n int) {
	for _, s := range e.Sites {
		if s.Coupe() {
			n++
		}
	}
	return n
}

// Coupe : tunnel coupé, qui a déjà marché.
func (s Site) Coupe() bool { return s.Tunnel() && s.Connu && !s.EnLigne && !s.Attente }

// EnLignes : tunnels ouverts.
func (e Etat) EnLignes() (n int) {
	for _, s := range e.Sites {
		if s.Tunnel() && s.EnLigne {
			n++
		}
	}
	return n
}

// Suivi des serveurs réglés.
type Suivi struct {
	DB      *sql.DB
	Cle     []byte
	Journal *slog.Logger
	HTTP    *http.Client // tests
	// ApresChange : un tunnel s'ouvre ou se coupe, un serveur ne répond plus
	// (pages ouvertes, SPEC § 527). Peut être nil.
	ApresChange func()

	tour  sync.Mutex // une lecture à la fois
	mu    sync.RWMutex
	etats []Etat
	relu  bool   // tunnels d'avant l'arrêt relus
	ecrit string // derniers tunnels écrits en base (sous « tour »)
	une   sync.Once
	http  *http.Client
	appel chan struct{}
	n     atomic.Int32

	eteint atomic.Bool
}

func (s *Suivi) init() {
	s.une.Do(func() {
		s.appel = make(chan struct{}, 1)
		s.http = clientHTTP()
	})
}

func (s *Suivi) client() *http.Client {
	if s.HTTP != nil {
		return s.HTTP
	}
	return s.http
}

// clientHTTP : certificat vérifié, ni redirection (la clé partirait
// ailleurs), ni proxy, ni adresse interne.
func clientHTTP() *http.Client {
	d := &net.Dialer{Timeout: 10 * time.Second, Control: adresses.Controle(adresses.InterditeServeur, "interne refusée (Pangolin)")}
	return &http.Client{Timeout: delai,
		Transport: &http.Transport{Proxy: nil, DialContext: d.DialContext, TLSHandshakeTimeout: 10 * time.Second,
			MaxIdleConns: MaxServeurs, IdleConnTimeout: 90 * time.Second, ForceAttemptHTTP2: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// Etats : dans l'ordre d'ajout. Vide si la fonction est éteinte : ni alerte,
// ni page.
func (s *Suivi) Etats() []Etat {
	if s.eteint.Load() {
		return nil
	}
	return s.Tous()
}

// Tous : même éteinte, pour les réglages.
func (s *Suivi) Tous() []Etat {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return slices.Clone(s.etats)
}

// Regle : au moins un serveur suivi (entrée du menu), sans lire la base.
func (s *Suivi) Regle() bool { return s.n.Load() > 0 && !s.eteint.Load() }

// Eteint : fonction éteinte (Réglages › Fonctions, SPEC § 416.5).
func (s *Suivi) Eteint() bool { return s.eteint.Load() }

// Regles : serveurs réglés, même éteinte.
func (s *Suivi) Regles() int { return int(s.n.Load()) }

// Demander : lecture dans la foulée.
func (s *Suivi) Demander() {
	s.init()
	select {
	case s.appel <- struct{}{}:
	default:
	}
}

// Synchroniser : la liste suivie devient celle des réglages, sans lecture.
func (s *Suivi) Synchroniser(ctx context.Context) error {
	_, err := s.synchroniser(ctx)
	return err
}

func (s *Suivi) synchroniser(ctx context.Context) ([]Reglage, error) {
	l, err := LireReglages(ctx, s.DB)
	if err != nil {
		return nil, err
	}
	var eteint bool // une ligne dans « reglages » : éteinte
	if err := s.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM reglages WHERE cle = ?)`, CleEteint).Scan(&eteint); err != nil {
		return nil, err
	}
	s.eteint.Store(eteint)
	var retenus map[string][]Site
	if !s.reluFait() {
		retenus = s.sitesRetenus(ctx)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	neufs := make([]Etat, 0, len(l))
	for _, r := range l {
		var e Etat
		if i := slices.IndexFunc(s.etats, func(e Etat) bool { return e.ID == r.ID }); i >= 0 && memeCible(s.etats[i].Reglage, r) {
			e = s.etats[i]
		} else if !s.relu {
			e.Sites = retenus[cleCible(r)]
		}
		e.Reglage = r
		e.Cle = ""
		neufs = append(neufs, e)
	}
	s.etats, s.relu = neufs, true
	s.n.Store(int32(len(neufs))) // #nosec G115 -- cinq au plus
	return l, nil
}

func memeCible(a, b Reglage) bool { return a.ID == b.ID && a.Adresse == b.Adresse && a.Org == b.Org }

// Tour : lit tous les serveurs, en même temps ; un lent ne retient pas les autres.
func (s *Suivi) Tour(ctx context.Context, t time.Time) error {
	s.init()
	s.tour.Lock()
	defer s.tour.Unlock()
	l, err := s.synchroniser(ctx)
	if err != nil || s.eteint.Load() {
		return err
	}
	avant := s.resume()
	var tous sync.WaitGroup
	for _, r := range l {
		tous.Go(func() {
			defer gardien.Rattraper("tunnels Pangolin")
			cle, err := secrets.Dechiffrer(s.Cle, UsageCle(r.ID), r.Cle)
			var sites []Site
			if err != nil {
				err = errors.New("clé de l'API illisible : la saisir à nouveau")
			} else {
				sites, err = lire(ctx, s.client(), r, cle)
			}
			if ctx.Err() != nil {
				return
			}
			s.mu.Lock()
			defer s.mu.Unlock()
			i := slices.IndexFunc(s.etats, func(e Etat) bool { return memeCible(e.Reglage, r) })
			if i < 0 {
				return // retiré ou changé entre-temps
			}
			e := &s.etats[i]
			if e.Essaye = true; err != nil {
				e.Erreur = err.Error()
				return
			}
			e.Sites, e.Le, e.Erreur = sites, t, ""
		})
	}
	tous.Wait()
	if ctx.Err() == nil {
		s.retenirSites(ctx)
	}
	if s.ApresChange != nil && s.resume() != avant {
		s.ApresChange()
	}
	return nil
}

// resume : ce qui mérite de prévenir les pages. Pas les octets, qui changent à
// chaque lecture : la page les relit une fois par minute.
func (s *Suivi) resume() string {
	var b strings.Builder
	for _, e := range s.Tous() {
		fmt.Fprintf(&b, "%s|%t|%s\n", e.ID, e.Essaye, e.Erreur)
		for _, x := range e.Sites {
			fmt.Fprintf(&b, "%v|%t|%t|%t\n", x.ID, x.Connu, x.EnLigne, x.Attente)
		}
	}
	return b.String()
}

func cleCible(r Reglage) string { return r.ID + " " + r.Adresse + " " + r.Org }

func (s *Suivi) reluFait() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.relu
}

// sitesRetenus : tunnels connus avant l'arrêt de mirador. Sans eux, un
// Pangolin muet au redémarrage faisait annoncer « résolu » un tunnel toujours
// coupé (SPEC § 468).
func (s *Suivi) sitesRetenus(ctx context.Context) (l map[string][]Site) {
	var brut string
	if s.DB.QueryRowContext(ctx, `SELECT valeur FROM reglages WHERE cle = ?`, cleSites).Scan(&brut) == nil {
		_ = json.Unmarshal([]byte(brut), &l) // écrit par nous
	}
	return l
}

// retenirSites : écrit seulement si l'état d'un tunnel a changé (les octets,
// eux, changent à chaque lecture et ne sont pas gardés).
func (s *Suivi) retenirSites(ctx context.Context) {
	l := map[string][]Site{}
	for _, e := range s.Tous() {
		for _, x := range e.Sites {
			x.Recu, x.Envoye = 0, 0
			l[cleCible(e.Reglage)] = append(l[cleCible(e.Reglage)], x)
		}
	}
	b, err := json.Marshal(l)
	if err == nil && string(b) != s.ecrit {
		_, err = s.DB.ExecContext(ctx, `INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, ?, ?, 'mirador')
			ON CONFLICT(cle) DO UPDATE SET valeur = excluded.valeur, modifie_le = excluded.modifie_le`, cleSites, string(b), time.Now().Unix())
	}
	if err != nil {
		if s.Journal != nil {
			s.Journal.Warn("pangolin : derniers tunnels", "erreur", err)
		}
		return
	}
	s.ecrit = string(b)
}

// Boucle : chaque minute, et tout de suite après un changement.
func (s *Suivi) Boucle(ctx context.Context) {
	s.init()
	t := time.NewTicker(rythme)
	defer t.Stop()
	attente := time.NewTimer(25 * time.Second) // le démarrage d'abord
	defer attente.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-attente.C:
		case <-t.C:
		case <-s.appel:
		}
		if err := s.Tour(ctx, heuresure.Maintenant()); err != nil && ctx.Err() == nil {
			s.Journal.Warn("pangolin", "erreur", err)
		}
	}
}

// Essayer : réglage saisi, avant de l'enregistrer. Rend le nombre de sites.
func (s *Suivi) Essayer(ctx context.Context, r Reglage, cle string) (int, error) {
	s.init()
	l, err := lire(ctx, s.client(), r, cle)
	return len(l), err
}

// lire : toutes les pages de la liste des sites. Un serveur qui rend toujours la
// même page (numéro de page ignoré) annonce sans fin d'autres sites : on s'arrête à
// la première qui n'apprend rien, et de toute façon après maxPages (SPEC § 625).
func lire(ctx context.Context, h *http.Client, r Reglage, cle string) (l []Site, err error) {
	for page := 1; len(l) < maxSites && page <= maxPages; page++ {
		brut, err := demander(ctx, h, fmt.Sprintf("%s/v1/org/%s/sites?pageSize=%d&page=%d", r.Adresse, url.PathEscape(r.Org), parPage, page), cle)
		if err != nil {
			return nil, err
		}
		lus, total, err := lireSites(brut)
		if err != nil {
			return nil, err
		}
		avant := len(l)
		for _, x := range lus { // une page peut glisser pendant la lecture
			if !slices.ContainsFunc(l, func(y Site) bool { return x.ID == y.ID }) {
				l = append(l, x)
			}
		}
		if len(l) == avant || page*parPage >= total {
			break
		}
	}
	slices.SortStableFunc(l, func(a, b Site) int {
		return cmp.Or(strings.Compare(strings.ToLower(a.Nom), strings.ToLower(b.Nom)), cmp.Compare(a.ID, b.ID))
	})
	return l[:min(len(l), maxSites)], nil
}

func demander(ctx context.Context, h *http.Client, adresse, cle string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, adresse, nil)
	if err != nil {
		return nil, errors.New("adresse attendue : https://api.example.org")
	}
	req.Header.Set("Authorization", "Bearer "+cle)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "mirador-server")
	rep, err := h.Do(req)
	if err != nil {
		var u *url.Error // sans l'adresse complète
		if errors.As(err, &u) {
			err = u.Err
		}
		return nil, fmt.Errorf("serveur injoignable : %w", err)
	}
	defer rep.Body.Close()
	switch rep.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized:
		return nil, errors.New("Pangolin refuse la clé") //nolint:staticcheck // nom propre
	case http.StatusForbidden:
		return nil, errors.New("la clé n'a pas le droit « List Sites » sur cette organisation")
	case http.StatusNotFound:
		return nil, errors.New("rien à cette adresse : l'API d'intégration est-elle allumée, et l'organisation juste ?")
	default:
		return nil, fmt.Errorf("Pangolin : réponse %d", rep.StatusCode) //nolint:staticcheck // nom propre
	}
	brut, err := io.ReadAll(io.LimitReader(rep.Body, tailleMax+1))
	if err != nil {
		return nil, errors.New("Pangolin : lecture coupée") //nolint:staticcheck // nom propre
	}
	if len(brut) > tailleMax {
		return nil, errors.New("Pangolin : réponse trop grosse") //nolint:staticcheck // nom propre
	}
	return brut, nil
}

// lireSites : une page. Les champs inconnus sont ignorés, un champ absent vaut
// « rien » : l'API change d'une version à l'autre.
func lireSites(brut []byte) (l []Site, total int, err error) {
	var x struct {
		Donnees *struct {
			Sites []struct {
				ID         int64    `json:"siteId"`
				Nom        string   `json:"name"`
				Genre      string   `json:"type"`
				EnLigne    *bool    `json:"online"`
				Recu       *float64 `json:"megabytesIn"`
				Envoye     *float64 `json:"megabytesOut"`
				Version    *string  `json:"newtVersion"`
				Noeud      *string  `json:"exitNodeName"`
				Etat       *string  `json:"status"`
				Ressources int      `json:"resourceCount"`
			} `json:"sites"`
			Pagination struct {
				Total int `json:"total"`
			} `json:"pagination"`
		} `json:"data"`
	}
	if json.Unmarshal(brut, &x) != nil || x.Donnees == nil || x.Donnees.Sites == nil {
		return nil, 0, errors.New("réponse illisible : est-ce bien l'adresse de l'API de Pangolin ?")
	}
	for _, s := range x.Donnees.Sites {
		if s.ID <= 0 {
			continue
		}
		n := Site{ID: s.ID, Nom: nettoyer(s.Nom), Genre: nettoyer(s.Genre), Version: nettoyer(val(s.Version)), Noeud: nettoyer(val(s.Noeud)),
			Attente: val(s.Etat) == "pending", Ressources: max(s.Ressources, 0), Recu: max(val(s.Recu), 0), Envoye: max(val(s.Envoye), 0)}
		if n.Nom == "" {
			n.Nom = "site " + strconv.FormatInt(s.ID, 10)
		}
		if s.EnLigne == nil && n.Genre != "local" {
			return nil, 0, errors.New("cette version de Pangolin ne dit pas l'état des tunnels")
		}
		n.EnLigne = val(s.EnLigne)
		n.Connu = n.EnLigne || n.Version != "" || n.Recu+n.Envoye > 0
		l = append(l, n)
	}
	return l, x.Donnees.Pagination.Total, nil
}

func val[T any](p *T) (v T) {
	if p != nil {
		v = *p
	}
	return v
}

// nettoyer : textes venus d'un autre serveur, courts et sans caractère de contrôle.
func nettoyer(s string) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f || r >= 0x202a && r <= 0x202e || r >= 0x2066 && r <= 0x2069 {
			return -1
		}
		return r
	}, s))
	if r := []rune(s); len(r) > maxTexte {
		s = string(r[:maxTexte])
	}
	return s
}

// Series : par serveur et par tunnel qui a déjà marché.
func (s *Suivi) Series(ajout func(nom string, v float64, etq ...string)) {
	un := func(b bool) float64 {
		if b {
			return 1
		}
		return 0
	}
	for _, e := range s.Etats() {
		if !e.Essaye {
			continue
		}
		ajout("mirador_pangolin_joignable", un(e.Erreur == ""), "serveur", e.Nom)
		noms := map[string]bool{}
		for _, x := range e.Sites {
			if !x.Tunnel() || !x.Connu || x.Attente {
				continue
			}
			nom := x.Nom
			if noms[nom] { // deux sites du même nom
				nom += " (" + strconv.FormatInt(x.ID, 10) + ")"
			}
			noms[nom] = true
			ajout("mirador_pangolin_tunnel", un(x.EnLigne), "serveur", e.Nom, "site", nom)
		}
	}
}
