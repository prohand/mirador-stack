// SPDX-License-Identifier: GPL-3.0-or-later

// Package crowdsec lit et commande un ou plusieurs CrowdSec par leur API locale
// (SPEC § 504, § 505), à la place de crowdsec-web-ui : alertes et bannissements chaque
// minute, listes blanches, bannir et débannir. Les listes communautaires de
// CrowdSec ne sont pas lues.
package crowdsec

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"mirador-stack/internal/gardien"
	"mirador-stack/internal/server/heuresure"
	"mirador-stack/internal/server/secrets"
)

const (
	CleReglage = "crowdsec"        // table reglages
	CleEteint  = "crowdsec_eteint" // fonction éteinte : réglage gardé, plus rien n'est lu
	usageMDP   = "crowdsec.mot_de_passe"

	rythme        = time.Minute
	rythmeVu      = 15 * time.Second // la page est ouverte : alertes récentes seulement (SPEC § 525)
	dureeVue      = 40 * time.Second // après la dernière demande de la page
	rythmeActives = 5 * time.Minute  // tous les bannissements en cours
	rythmeListes  = time.Hour
	rythmeLarge   = 6 * time.Hour // alertes arrivées en retard
	recouvre      = 15 * time.Minute
	retard        = 48 * time.Hour
	parLot        = 200
	maxTexte      = 120
	maxListes     = 50
	maxLignes     = 5000 // toutes listes blanches ensemble

	DureeMax    = 365 * 24 * time.Hour
	MaxServeurs = 10
)

// Reglage d'un CrowdSec.
type Reglage struct {
	ID         int64    `json:"id"` // à partir de 1, jamais repris par un autre
	Nom        string   `json:"nom,omitempty"`
	Adresse    string   `json:"adresse"`
	Compte     string   `json:"compte"`
	MotDePasse string   `json:"mot_de_passe"`      // chiffré
	Prive      bool     `json:"prive"`             // adresse interne permise
	Mesures    []string `json:"mesures,omitempty"` // pages /metrics
}

// Titre : le nom choisi, sinon la machine de l'adresse.
func (r Reglage) Titre() string {
	if r.Nom != "" {
		return r.Nom
	}
	return hoteDe(r.Adresse)
}

func hoteDe(adresse string) string {
	if u, err := url.Parse(adresse); err == nil && u.Hostname() != "" {
		return u.Hostname()
	}
	return adresse
}

// Config : tous les CrowdSec suivis.
type Config struct {
	Serveurs []Reglage `json:"serveurs"`
	Dernier  int64     `json:"dernier"` // dernier numéro donné
}

// Un : le réglage d'un CrowdSec ; nil : inconnu.
func (c *Config) Un(id int64) *Reglage {
	if i := slices.IndexFunc(c.Serveurs, func(r Reglage) bool { return r.ID == id }); i >= 0 {
		return &c.Serveurs[i]
	}
	return nil
}

// LireConfig : vide si jamais réglé.
func LireConfig(ctx context.Context, db *sql.DB) (c Config, err error) {
	var brut string
	err = db.QueryRowContext(ctx, `SELECT valeur FROM reglages WHERE cle = ?`, CleReglage).Scan(&brut)
	if errors.Is(err, sql.ErrNoRows) {
		return c, nil
	}
	if err == nil {
		err = json.Unmarshal([]byte(brut), &c)
	}
	return c, err
}

var errAdresse = errors.New("adresse attendue : https://crowdsec.example.org, ou http://10.0.0.5:8080 sur un réseau privé")

// Adresse vérifie et range l'adresse de l'API. http : seulement avec prive.
func Adresse(s string, prive bool) (string, error) {
	s = strings.TrimSpace(s)
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || len(s) > 200 {
		return "", errAdresse
	}
	if u.Scheme == "http" && !prive {
		return "", errors.New("http : le mot de passe passerait en clair ; cocher « réseau privé », ou mettre l'API derrière https")
	}
	chemin := strings.TrimSuffix(strings.TrimRight(u.EscapedPath(), "/"), "/v1")
	return u.Scheme + "://" + strings.ToLower(u.Host) + chemin, nil
}

// Chiffrer le mot de passe du compte.
func Chiffrer(cle []byte, mdp string) (string, error) { return secrets.Chiffrer(cle, usageMDP, mdp) }

// Dechiffrer le mot de passe du compte.
func Dechiffrer(cle []byte, x string) (string, error) { return secrets.Dechiffrer(cle, usageMDP, x) }

// Liste blanche de CrowdSec.
type Liste struct {
	Serveur          string // le CrowdSec qui l'a ; vide s'il n'y en a qu'un
	Nom, Description string
	Console          bool // gérée dans la console en ligne de CrowdSec
	Lignes           []LigneListe
}

type LigneListe struct {
	Valeur, Description string
	Fin                 int64 // 0 : jamais
}

// Etat de la lecture d'un CrowdSec, ou de tous ensemble.
type Etat struct {
	Reglage        // sans le mot de passe
	Regle          bool
	Le             time.Time // dernière lecture réussie
	Erreur         string
	Essaye         bool
	Listes         []Liste
	ListesErreur   string
	ListesLe       time.Time
	Reste          int   // bannissements importés, pas gardés un à un
	Histo          int64 // alertes lues jusqu'à cette date (s) ; 0 : rien encore
	Heure          int   // alertes de la dernière heure
	Habitude       float64
	Silence        bool // plus aucune alerte depuis un jour, alors qu'il y en a d'habitude
	DerniereAlerte int64
}

// source : un CrowdSec suivi.
type source struct {
	id   int64
	tout atomic.Bool // la lecture demandée relit tout

	tour    sync.Mutex // une lecture à la fois
	actLe   time.Time  // sous « tour » : dernières lectures larges
	largeLe time.Time
	mesLe   time.Time
	sondes  map[string]*sonde // pages /metrics, par adresse

	// Sous Suivi.mu :
	cl      *client
	etat    Etat
	mesures []Mesures
}

// Suivi des CrowdSec.
type Suivi struct {
	DB       *sql.DB // crowdsec.db
	Reglages *sql.DB // base de mirador
	Cle      []byte
	Journal  *slog.Logger
	HTTP     *http.Client // tests
	// ApresAlertes : alertes écrites pour la première fois, ou dont la suite a
	// changé ; peut être nil.
	ApresAlertes func([]Alerte)
	// ApresChange : ce que montrent les pages a changé ; peut être nil.
	ApresChange func()

	vu      atomic.Int64 // page ouverte jusqu'à (s)
	ecrites atomic.Int64 // alertes neuves ou changées depuis le démarrage
	muDit   sync.Mutex
	dit     string // ce que ApresChange a déjà annoncé

	muMenage sync.Mutex
	menage   time.Time
	muIndex  sync.Mutex // une relecture des bannissements à la fois

	mu      sync.RWMutex
	sources []*source
	actives *indexActif

	une    sync.Once
	appel  chan struct{}
	regle  atomic.Bool
	eteint atomic.Bool
}

// Regarder : une page est ouverte, à lire plus souvent (SPEC § 525).
func (s *Suivi) Regarder(t time.Time) { s.vu.Store(t.Add(dureeVue).Unix()) }

func (s *Suivi) regarde(t time.Time) bool { return t.Unix() <= s.vu.Load() }

func (s *Suivi) init() { s.une.Do(func() { s.appel = make(chan struct{}, 1) }) }

// Ouvrir : tables, réglage, et ce qui était connu avant l'arrêt.
func (s *Suivi) Ouvrir(ctx context.Context) error {
	if _, err := s.DB.ExecContext(ctx, schema); err != nil {
		return err
	}
	if err := s.relireActives(ctx, heuresure.Maintenant()); err != nil {
		return err
	}
	return s.Synchroniser(ctx)
}

// Regle : réglé et allumé (entrée du menu), sans lire la base.
func (s *Suivi) Regle() bool { return s.regle.Load() && !s.eteint.Load() }

// Configure : réglé, même éteint.
func (s *Suivi) Configure() bool { return s.regle.Load() }

// Eteint : fonction éteinte (Réglages › Fonctions).
func (s *Suivi) Eteint() bool { return s.eteint.Load() }

// liste : les CrowdSec suivis, dans l'ordre du réglage.
func (s *Suivi) liste() []*source {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return slices.Clone(s.sources)
}

func (s *Suivi) suivie(x *source) bool { return slices.Contains(s.liste(), x) }

// etatDe : le dernier connu.
func (s *Suivi) etatDe(x *source) Etat {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return x.etat
}

// Etats : le dernier connu de chaque CrowdSec. Rien ne leur est demandé.
func (s *Suivi) Etats() (l []Etat) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, x := range s.sources {
		l = append(l, x.etat)
	}
	return l
}

// Etat : tous ensemble. Une seule panne, une seule lecture en retard se voit.
func (s *Suivi) Etat() (e Etat) {
	l := s.Etats()
	if len(l) == 1 {
		return l[0]
	}
	for i, x := range l {
		if i == 0 || x.Le.Before(e.Le) {
			e.Le = x.Le
		}
		if i == 0 || x.ListesLe.Before(e.ListesLe) {
			e.ListesLe = x.ListesLe
		}
		if e.Erreur == "" {
			e.Erreur = x.Erreur
		}
		if e.ListesErreur == "" {
			e.ListesErreur = x.ListesErreur
		}
		for _, y := range x.Listes {
			y.Serveur = x.Titre()
			e.Listes = append(e.Listes, y)
		}
		e.Regle, e.Essaye, e.Silence = true, e.Essaye || x.Essaye, e.Silence || x.Silence
		e.Reste, e.Heure, e.Habitude = e.Reste+x.Reste, e.Heure+x.Heure, e.Habitude+x.Habitude
		e.Histo, e.DerniereAlerte = max(e.Histo, x.Histo), max(e.DerniereAlerte, x.DerniereAlerte)
	}
	return e
}

// Demander : relit tout, dans la foulée.
func (s *Suivi) Demander() {
	s.init()
	for _, x := range s.liste() {
		x.tout.Store(true)
	}
	select {
	case s.appel <- struct{}{}:
	default:
	}
}

// Synchroniser : relit le réglage. Un CrowdSec retiré n'est plus lu ; ses
// alertes sont effacées par Retirer.
func (s *Suivi) Synchroniser(ctx context.Context) error {
	k, err := LireConfig(ctx, s.Reglages)
	if err != nil {
		return err
	}
	var eteint bool
	if err := s.Reglages.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM reglages WHERE cle = ?)`, CleEteint).Scan(&eteint); err != nil {
		return err
	}
	lus := map[int64]time.Time{}
	for _, r := range k.Serveurs {
		v, err := s.valeur(ctx, cleDe("lu", r.ID))
		if err != nil {
			return err
		}
		if n, _ := strconv.ParseInt(v, 10, 64); n > 0 {
			lus[r.ID] = time.Unix(n, 0)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	avant := s.sources
	s.sources = nil
	for _, r := range k.Serveurs {
		r.MotDePasse = ""
		var x *source
		if i := slices.IndexFunc(avant, func(x *source) bool { return x.id == r.ID }); i >= 0 {
			x = avant[i]
		} else {
			x = &source{id: r.ID, etat: Etat{Le: lus[r.ID]}, sondes: map[string]*sonde{}}
		}
		if y := x.etat; y.Adresse != r.Adresse || y.Compte != r.Compte || y.Prive != r.Prive { // autre adresse ou autre compte
			x.etat.Erreur, x.etat.Essaye = "", false
		}
		x.etat.Reglage, x.etat.Regle = r, true
		s.sources = append(s.sources, x)
	}
	s.eteint.Store(eteint)
	s.regle.Store(len(k.Serveurs) > 0)
	return nil
}

// Retirer : à appeler une fois le CrowdSec sorti du réglage. Plus rien de lui
// n'est gardé.
func (s *Suivi) Retirer(ctx context.Context, id int64) error {
	l := s.liste()
	if i := slices.IndexFunc(l, func(x *source) bool { return x.id == id }); i >= 0 {
		l[i].tour.Lock() // la lecture en cours finit d'abord ; les suivantes voient qu'il est parti
		defer l[i].tour.Unlock()
	}
	if err := s.Synchroniser(ctx); err != nil {
		return err
	}
	if err := s.vider(ctx, id); err != nil {
		return err
	}
	return s.relireActives(ctx, heuresure.Maintenant())
}

// client : le même tant que le réglage ne change pas (jeton gardé).
func (s *Suivi) client(ctx context.Context, x *source) (*client, error) {
	k, err := LireConfig(ctx, s.Reglages)
	if err != nil {
		return nil, err
	}
	r := k.Un(x.id)
	if r == nil {
		return nil, errors.New("CrowdSec n'est pas réglé, ou la fonction est éteinte") //nolint:staticcheck // nom propre
	}
	mdp, err := Dechiffrer(s.Cle, r.MotDePasse)
	if err != nil {
		return nil, errors.New("mot de passe illisible : le saisir à nouveau")
	}
	y := cible{Adresse: r.Adresse, Compte: r.Compte, MotDePasse: mdp, Prive: r.Prive}
	s.mu.Lock()
	defer s.mu.Unlock()
	if x.cl == nil || x.cl.cible != y {
		x.cl = nouveauClient(y, s.HTTP)
	}
	return x.cl, nil
}

// Essayer : réglage saisi, avant de l'enregistrer. Rend le nombre d'alertes du
// dernier jour.
func (s *Suivi) Essayer(ctx context.Context, r Reglage, mdp string) (n int, err error) {
	c := nouveauClient(cible{Adresse: r.Adresse, Compte: r.Compte, MotDePasse: mdp, Prive: r.Prive}, s.HTTP)
	if s.HTTP == nil {
		defer c.http.CloseIdleConnections()
	}
	err = c.alertes(ctx, url.Values{"since": {ilYA(24 * time.Hour)}, "simulated": {"false"}}, func(*alerteLAPI) error { n++; return nil })
	return n, err
}

// Tour : une lecture de chaque CrowdSec, en même temps : l'un en panne ne
// retient pas les autres.
func (s *Suivi) Tour(ctx context.Context, t time.Time) error {
	if err := s.Synchroniser(ctx); err != nil || !s.Configure() {
		return err
	}
	var l []*source
	if !s.Eteint() { // éteint : rien n'est lu, mais l'historique vieillit quand même
		l = s.liste()
	}
	errs := make([]error, len(l)+1)
	var attente sync.WaitGroup
	for i, x := range l {
		attente.Go(func() {
			defer gardien.RattraperErreur("CrowdSec", &errs[i])
			errs[i] = s.tourDe(ctx, x, t)
		})
	}
	attente.Wait()
	if ctx.Err() != nil {
		return nil
	}
	s.annoncer()
	s.muMenage.Lock()
	defer s.muMenage.Unlock()
	if t.Sub(s.menage) >= time.Hour {
		s.menage = t
		errs[len(l)] = s.purger(ctx, t)
	}
	return errors.Join(errs...)
}

func (s *Suivi) tourDe(ctx context.Context, x *source, t time.Time) error {
	x.tour.Lock()
	defer x.tour.Unlock()
	if !s.suivie(x) { // retiré entre-temps
		return nil
	}
	lecture := s.lire(ctx, x, t)
	if ctx.Err() != nil {
		return nil
	}
	err := s.relireActives(ctx, t)
	heure, habitude, derniere, e := s.rythmeAlertes(ctx, x.id, t)
	err = errors.Join(err, e)
	if lecture == nil {
		err = errors.Join(err, s.poser(ctx, cleDe("lu", x.id), strconv.FormatInt(t.Unix(), 10)))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	y := &x.etat
	y.Essaye, y.Heure, y.Habitude, y.DerniereAlerte = true, heure, habitude, derniere
	if y.Erreur = ""; lecture != nil {
		y.Erreur = lecture.Error()
		return err
	}
	y.Le = t
	y.Silence = derniere > 0 && t.Unix()-derniere > 86400 && habitude*24 >= 10
	return err
}

// rapide : entre deux tours, page ouverte. Seulement les alertes récentes de
// chaque CrowdSec (une petite question) ; une panne attend le tour suivant,
// qui la dira.
func (s *Suivi) rapide(ctx context.Context, t time.Time) error {
	if s.Eteint() {
		return nil
	}
	l := s.liste()
	errs := make([]error, len(l))
	var attente sync.WaitGroup
	for i, x := range l {
		attente.Go(func() {
			defer gardien.RattraperErreur("CrowdSec", &errs[i])
			if !x.tour.TryLock() {
				return
			}
			defer x.tour.Unlock()
			e := s.etatDe(x)
			if !e.Essaye || e.Erreur != "" || t.Sub(e.Le) >= recouvre || !s.suivie(x) {
				return
			}
			c, err := s.client(ctx, x)
			if err != nil {
				return
			}
			avant := s.ecrites.Load()
			if _, err := s.prendre(ctx, x.id, c, url.Values{"since": {ilYA(recouvre)}}, t, nil); err != nil || s.ecrites.Load() == avant {
				return
			}
			heure, habitude, derniere, err := s.rythmeAlertes(ctx, x.id, t)
			errs[i] = errors.Join(err, s.relireActives(ctx, t))
			if err == nil {
				s.mu.Lock()
				x.etat.Heure, x.etat.Habitude, x.etat.DerniereAlerte = heure, habitude, derniere
				s.mu.Unlock()
			}
		})
	}
	attente.Wait()
	if ctx.Err() != nil {
		return nil
	}
	s.annoncer()
	return errors.Join(errs...)
}

// annoncer : une fois par changement (alerte, bannissement, panne), pas à
// chaque lecture.
func (s *Suivi) annoncer() {
	if s.ApresChange == nil {
		return
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%d", s.ecrites.Load())
	for _, e := range s.Etats() {
		fmt.Fprintf(&b, "|%d %q %v %d %d", e.ID, e.Erreur, e.Silence, e.Reste, len(e.Listes))
	}
	if x := s.index(); x != nil {
		fmt.Fprintf(&b, "|%d", len(x.liste))
	}
	s.muDit.Lock()
	change := b.String() != s.dit
	s.dit = b.String()
	s.muDit.Unlock()
	if change {
		s.ApresChange()
	}
}

func (s *Suivi) lire(ctx context.Context, x *source, t time.Time) error {
	tout := x.tout.Swap(false)
	if tout || t.Sub(x.mesLe) >= rythmeMesures {
		x.mesLe = t
		s.lireMesures(ctx, x, t) // même si l'API ne répond pas
	}
	c, err := s.client(ctx, x)
	if err != nil {
		return err
	}
	if err := c.battre(ctx); err != nil && !errors.Is(err, errAbsent) {
		return err
	}
	// Les récentes d'abord : un bannissement tout neuf est ainsi connu avant
	// la liste de ceux en cours.
	depuis := recouvre
	if le := s.etatDe(x).Le; !le.IsZero() {
		depuis += t.Sub(le)
	}
	large := t.Sub(x.largeLe) >= rythmeLarge
	if large {
		depuis = max(depuis, retard)
	}
	if _, err := s.prendre(ctx, x.id, c, url.Values{"since": {ilYA(min(depuis, Garde))}}, t, nil); err != nil {
		return err
	}
	if large {
		x.largeLe = t
	}
	if tout || t.Sub(x.actLe) >= rythmeActives {
		vues, sauf := map[int64]bool{}, map[int64]bool{}
		reste, err := s.prendre(ctx, x.id, c, url.Values{"has_active_decision": {"true"}, "simulated": {"false"}}, t, func(a Alerte, reste int) {
			for _, d := range a.Decisions {
				vues[d.ID] = true
			}
			if reste > 0 {
				sauf[a.ID] = true
			}
		})
		if err != nil {
			return err
		}
		if err := s.leverAbsentes(ctx, x.id, vues, sauf, t); err != nil {
			return err
		}
		x.actLe = t
		s.mu.Lock()
		x.etat.Reste = reste
		s.mu.Unlock()
	}
	if err := s.remonter(ctx, x, c, t); err != nil {
		return err
	}
	if e := s.etatDe(x); tout || t.Sub(e.ListesLe) >= rythmeListes {
		s.lireListes(ctx, x, c, t)
	}
	return nil
}

// prendre : lit et écrit par lots ; jamais toute la réponse en mémoire.
func (s *Suivi) prendre(ctx context.Context, serveur int64, c *client, v url.Values, t time.Time, vue func(Alerte, int)) (reste int, err error) {
	var lot []Alerte
	err = c.alertes(ctx, v, func(a *alerteLAPI) error {
		x, ok := convertir(a, serveur, t)
		if !ok {
			return nil
		}
		if reste += a.Reste; vue != nil {
			vue(x, a.Reste)
		}
		if lot = append(lot, x); len(lot) < parLot {
			return nil
		}
		defer func() { lot = lot[:0] }()
		return s.garder(ctx, lot, t)
	})
	if err != nil {
		return 0, err
	}
	return reste, s.garder(ctx, lot, t)
}

// remonter : au premier branchement, ce que CrowdSec a gardé, trois jours par
// tour, du plus récent au plus ancien.
func (s *Suivi) remonter(ctx context.Context, x *source, c *client, t time.Time) error {
	v, err := s.valeur(ctx, cleDe("histo", x.id))
	if err != nil || v == "fini" {
		return err
	}
	jusqu := t.Add(-retard + time.Hour)
	if n, _ := strconv.ParseInt(v, 10, 64); n > 0 {
		jusqu = time.Unix(n, 0)
	}
	debut, fond := jusqu.Add(-3*24*time.Hour), t.Add(-Garde)
	if debut.Before(fond) {
		debut = fond
	}
	if _, err := s.prendre(ctx, x.id, c, url.Values{"since": {ilYA(t.Sub(debut))}, "until": {ilYA(t.Sub(jusqu) - time.Minute)}}, t, nil); err != nil {
		return err
	}
	v = strconv.FormatInt(debut.Unix(), 10)
	if !debut.After(fond) {
		v = "fini"
	}
	s.mu.Lock()
	x.etat.Histo = debut.Unix()
	s.mu.Unlock()
	return s.poser(ctx, cleDe("histo", x.id), v)
}

// lireListes : une version ancienne de CrowdSec ne les a pas ; ce n'est pas
// une panne.
func (s *Suivi) lireListes(ctx context.Context, src *source, c *client, t time.Time) {
	l, err := c.listes(ctx)
	var out []Liste
	n := 0
	for _, x := range l[:min(len(l), maxListes)] {
		y := Liste{Nom: nettoyer(x.Nom, maxTexte), Description: nettoyer(x.Description, 300), Console: x.Console}
		for _, i := range x.Lignes {
			if n++; n > maxLignes {
				break
			}
			var fin int64
			if i.Expire.Year() > 1970 {
				if fin = i.Expire.Unix(); fin < t.Unix() {
					continue
				}
			}
			y.Lignes = append(y.Lignes, LigneListe{nettoyer(i.Valeur, maxTexte), nettoyer(i.Description, 300), fin})
		}
		out = append(out, y)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	src.etat.ListesLe, src.etat.ListesErreur = t, ""
	switch {
	case errors.Is(err, errAbsent):
		src.etat.ListesErreur = "cette version de CrowdSec n'a pas de listes blanches (il faut la 1.6.8 ou plus récente)"
	case err != nil:
		src.etat.ListesErreur = err.Error()
	default:
		src.etat.Listes = out
	}
}

// rythmeAlertes : dernière heure, moyenne par heure des 7 jours d'avant, et
// date de la dernière.
func (s *Suivi) rythmeAlertes(ctx context.Context, serveur int64, t time.Time) (heure int, habitude float64, derniere int64, err error) {
	var n int
	var premiere int64
	bas, haut := numeros(serveur)
	err = s.DB.QueryRowContext(ctx, `SELECT coalesce(sum(t > ?2), 0), coalesce(sum(t <= ?2), 0), coalesce(min(t), 0), coalesce(max(t), 0) FROM alertes WHERE t > ?1 AND simulee = 0 AND id BETWEEN ?3 AND ?4`,
		t.Add(-7*24*time.Hour-time.Hour).Unix(), t.Add(-time.Hour).Unix(), bas, haut).Scan(&heure, &n, &premiere, &derniere)
	if h := float64(t.Unix()-3600-premiere) / 3600; n > 0 && h > 0 {
		habitude = float64(n) / max(h, 24)
	}
	return heure, habitude, derniere, err
}

// Boucle : chaque minute, et tout de suite après une demande. Page ouverte :
// les alertes récentes toutes les quinze secondes en plus.
func (s *Suivi) Boucle(ctx context.Context) {
	s.init()
	t := time.NewTicker(rythmeVu)
	defer t.Stop()
	attente := time.NewTimer(35 * time.Second) // le démarrage d'abord
	defer attente.Stop()
	for n := 0; ; {
		select {
		case <-ctx.Done():
			return
		case <-attente.C:
		case <-t.C:
			if n = (n + 1) % int(rythme/rythmeVu); n != 0 {
				if s.regarde(heuresure.Maintenant()) {
					if err := s.rapide(ctx, heuresure.Maintenant()); err != nil && ctx.Err() == nil {
						s.Journal.Warn("crowdsec", "erreur", err)
					}
				}
				continue
			}
		case <-s.appel:
		}
		if err := s.Tour(ctx, heuresure.Maintenant()); err != nil && ctx.Err() == nil {
			s.Journal.Warn("crowdsec", "erreur", err)
		}
	}
}

// --- Séries -------------------------------------------------------------------------------

// Series : pour les alertes de mirador.
func (s *Suivi) Series(ajout func(nom string, v float64, etq ...string)) {
	if !s.Regle() {
		return
	}
	un := func(b bool) float64 {
		if b {
			return 1
		}
		return 0
	}
	bannis := map[int64]int{}
	if x := s.index(); x != nil {
		for _, d := range x.liste {
			bannis[d.Serveur()]++
		}
	}
	for _, e := range s.Etats() {
		if !e.Essaye {
			continue
		}
		dire := func(nom string, v float64) { ajout(nom, v, "serveur", e.Titre()) }
		dire("mirador_crowdsec_joignable", un(e.Erreur == ""))
		if e.Erreur != "" { // chiffres d'avant la panne : rien à en dire
			continue
		}
		dire("mirador_crowdsec_alertes_heure", float64(e.Heure))
		dire("mirador_crowdsec_alertes_habitude", e.Habitude)
		dire("mirador_crowdsec_silence", un(e.Silence))
		dire("mirador_crowdsec_bannissements", float64(bannis[e.ID]+e.Reste))
	}
}

// nettoyer : textes venus d'un autre serveur, courts, sans caractère de
// contrôle ni changement de sens de lecture.
func nettoyer(s string, nb int) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r >= 0x202a && r <= 0x202e || r >= 0x2066 && r <= 0x2069 || r == unicode.ReplacementChar {
			return -1
		}
		return r
	}, s))
	if r := []rune(s); len(r) > nb {
		s = string(r[:nb-1]) + "…"
	}
	return s
}
