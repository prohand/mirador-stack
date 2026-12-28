// SPDX-License-Identifier: GPL-3.0-or-later

// Package crowdsec lit et commande un CrowdSec par son API locale (SPEC
// § 504), à la place de crowdsec-web-ui : alertes et bannissements chaque
// minute, listes blanches, bannir et débannir. Les listes communautaires de
// CrowdSec ne sont pas lues.
package crowdsec

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"mirador-stack/internal/server/secrets"
)

const (
	CleReglage = "crowdsec"        // table reglages
	CleEteint  = "crowdsec_eteint" // fonction éteinte : réglage gardé, plus rien n'est lu
	usageMDP   = "crowdsec.mot_de_passe"

	rythme        = time.Minute
	rythmeActives = 5 * time.Minute // tous les bannissements en cours
	rythmeListes  = time.Hour
	rythmeLarge   = 6 * time.Hour // alertes arrivées en retard
	recouvre      = 15 * time.Minute
	retard        = 48 * time.Hour
	parLot        = 200
	maxTexte      = 120
	maxListes     = 50
	maxLignes     = 5000 // toutes listes blanches ensemble

	DureeMax = 365 * 24 * time.Hour
)

// Reglage : un seul CrowdSec central.
type Reglage struct {
	Adresse    string `json:"adresse"`
	Compte     string `json:"compte"`
	MotDePasse string `json:"mot_de_passe"` // chiffré
	Prive      bool   `json:"prive"`        // adresse interne permise
}

// LireReglage : ok faux si jamais réglé.
func LireReglage(ctx context.Context, db *sql.DB) (r Reglage, ok bool, err error) {
	var brut string
	err = db.QueryRowContext(ctx, `SELECT valeur FROM reglages WHERE cle = ?`, CleReglage).Scan(&brut)
	if errors.Is(err, sql.ErrNoRows) {
		return r, false, nil
	}
	if err == nil {
		err = json.Unmarshal([]byte(brut), &r)
	}
	return r, err == nil && r.Adresse != "", err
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
	Nom, Description string
	Console          bool // gérée dans la console en ligne de CrowdSec
	Lignes           []LigneListe
}

type LigneListe struct {
	Valeur, Description string
	Fin                 int64 // 0 : jamais
}

// Etat de la lecture.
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

// Suivi de CrowdSec.
type Suivi struct {
	DB       *sql.DB // crowdsec.db
	Reglages *sql.DB // base de mirador
	Cle      []byte
	Journal  *slog.Logger
	HTTP     *http.Client // tests

	tour    sync.Mutex // une lecture à la fois
	actLe   time.Time  // sous « tour » : dernières lectures larges
	largeLe time.Time
	menage  time.Time

	mu      sync.RWMutex
	cl      *client
	etat    Etat
	actives *indexActif

	une    sync.Once
	appel  chan struct{}
	tout   atomic.Bool // la lecture demandée relit tout
	regle  atomic.Bool
	eteint atomic.Bool
}

func (s *Suivi) init() { s.une.Do(func() { s.appel = make(chan struct{}, 1) }) }

// Ouvrir : tables, réglage, et ce qui était connu avant l'arrêt.
func (s *Suivi) Ouvrir(ctx context.Context) error {
	if _, err := s.DB.ExecContext(ctx, schema); err != nil {
		return err
	}
	lu, err := s.valeur(ctx, "lu")
	if err != nil {
		return err
	}
	if n, _ := strconv.ParseInt(lu, 10, 64); n > 0 {
		s.etat.Le = time.Unix(n, 0)
	}
	if err := s.relireActives(ctx, time.Now()); err != nil {
		return err
	}
	_, err = s.synchroniser(ctx)
	return err
}

// Regle : réglé et allumé (entrée du menu), sans lire la base.
func (s *Suivi) Regle() bool { return s.regle.Load() && !s.eteint.Load() }

// Configure : réglé, même éteint.
func (s *Suivi) Configure() bool { return s.regle.Load() }

// Eteint : fonction éteinte (Réglages › Fonctions).
func (s *Suivi) Eteint() bool { return s.eteint.Load() }

// Etat : le dernier connu. Rien n'est demandé à CrowdSec.
func (s *Suivi) Etat() Etat {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.etat
}

// Demander : relit tout, dans la foulée.
func (s *Suivi) Demander() {
	s.init()
	s.tout.Store(true)
	select {
	case s.appel <- struct{}{}:
	default:
	}
}

// Synchroniser : après un changement du réglage.
func (s *Suivi) Synchroniser(ctx context.Context) error {
	_, err := s.synchroniser(ctx)
	return err
}

func (s *Suivi) synchroniser(ctx context.Context) (Reglage, error) {
	r, ok, err := LireReglage(ctx, s.Reglages)
	if err != nil {
		return r, err
	}
	var eteint bool
	if err := s.Reglages.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM reglages WHERE cle = ?)`, CleEteint).Scan(&eteint); err != nil {
		return r, err
	}
	s.eteint.Store(eteint)
	s.regle.Store(ok)
	sans := r
	sans.MotDePasse = ""
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.etat.Reglage != sans { // autre adresse ou autre compte
		s.etat.Erreur, s.etat.Essaye = "", false
	}
	s.etat.Reglage, s.etat.Regle = sans, ok
	return r, nil
}

// Retirer : plus rien n'est gardé.
func (s *Suivi) Retirer(ctx context.Context) error {
	s.tour.Lock()
	defer s.tour.Unlock()
	s.actLe, s.largeLe = time.Time{}, time.Time{}
	if err := s.vider(ctx); err != nil {
		return err
	}
	s.mu.Lock()
	s.etat, s.actives, s.cl = Etat{}, nil, nil
	s.mu.Unlock()
	return s.Synchroniser(ctx)
}

// client : le même tant que le réglage ne change pas (jeton gardé).
func (s *Suivi) client(r Reglage) (*client, error) {
	mdp, err := Dechiffrer(s.Cle, r.MotDePasse)
	if err != nil {
		return nil, errors.New("mot de passe illisible : le saisir à nouveau")
	}
	x := cible{Adresse: r.Adresse, Compte: r.Compte, MotDePasse: mdp, Prive: r.Prive}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cl == nil || s.cl.cible != x {
		s.cl = nouveauClient(x, s.HTTP)
	}
	return s.cl, nil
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

// Tour : une lecture.
func (s *Suivi) Tour(ctx context.Context, t time.Time) error {
	s.tour.Lock()
	defer s.tour.Unlock()
	r, err := s.synchroniser(ctx)
	if err != nil || !s.Regle() {
		return err
	}
	lecture := s.lire(ctx, r, t)
	if ctx.Err() != nil {
		return nil
	}
	err = s.relireActives(ctx, t)
	heure, habitude, derniere, e := s.rythmeAlertes(ctx, t)
	err = errors.Join(err, e)
	if lecture == nil {
		err = errors.Join(err, s.poser(ctx, "lu", strconv.FormatInt(t.Unix(), 10)))
	}
	if t.Sub(s.menage) >= time.Hour {
		s.menage = t
		err = errors.Join(err, s.purger(ctx, t))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	x := &s.etat
	x.Essaye, x.Heure, x.Habitude, x.DerniereAlerte = true, heure, habitude, derniere
	if x.Erreur = ""; lecture != nil {
		x.Erreur = lecture.Error()
		return err
	}
	x.Le = t
	x.Silence = derniere > 0 && t.Unix()-derniere > 86400 && habitude*24 >= 10
	return err
}

func (s *Suivi) lire(ctx context.Context, r Reglage, t time.Time) error {
	c, err := s.client(r)
	if err != nil {
		return err
	}
	if err := c.battre(ctx); err != nil && !errors.Is(err, errAbsent) {
		return err
	}
	tout := s.tout.Swap(false)
	// Les récentes d'abord : un bannissement tout neuf est ainsi connu avant
	// la liste de ceux en cours.
	depuis := recouvre
	if le := s.Etat().Le; !le.IsZero() {
		depuis += t.Sub(le)
	}
	large := t.Sub(s.largeLe) >= rythmeLarge
	if large {
		depuis = max(depuis, retard)
	}
	if _, err := s.prendre(ctx, c, url.Values{"since": {ilYA(min(depuis, Garde))}}, t, nil); err != nil {
		return err
	}
	if large {
		s.largeLe = t
	}
	if tout || t.Sub(s.actLe) >= rythmeActives {
		vues, sauf := map[int64]bool{}, map[int64]bool{}
		reste, err := s.prendre(ctx, c, url.Values{"has_active_decision": {"true"}, "simulated": {"false"}}, t, func(a Alerte, reste int) {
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
		if err := s.leverAbsentes(ctx, vues, sauf, t); err != nil {
			return err
		}
		s.actLe = t
		s.mu.Lock()
		s.etat.Reste = reste
		s.mu.Unlock()
	}
	if err := s.remonter(ctx, c, t); err != nil {
		return err
	}
	if e := s.Etat(); tout || t.Sub(e.ListesLe) >= rythmeListes {
		s.lireListes(ctx, c, t)
	}
	return nil
}

// prendre : lit et écrit par lots ; jamais toute la réponse en mémoire.
func (s *Suivi) prendre(ctx context.Context, c *client, v url.Values, t time.Time, vue func(Alerte, int)) (reste int, err error) {
	var lot []Alerte
	err = c.alertes(ctx, v, func(a *alerteLAPI) error {
		x, ok := convertir(a, t)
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
func (s *Suivi) remonter(ctx context.Context, c *client, t time.Time) error {
	v, err := s.valeur(ctx, "histo")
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
	if _, err := s.prendre(ctx, c, url.Values{"since": {ilYA(t.Sub(debut))}, "until": {ilYA(t.Sub(jusqu) - time.Minute)}}, t, nil); err != nil {
		return err
	}
	v = strconv.FormatInt(debut.Unix(), 10)
	if !debut.After(fond) {
		v = "fini"
	}
	s.mu.Lock()
	s.etat.Histo = debut.Unix()
	s.mu.Unlock()
	return s.poser(ctx, "histo", v)
}

// lireListes : une version ancienne de CrowdSec ne les a pas ; ce n'est pas
// une panne.
func (s *Suivi) lireListes(ctx context.Context, c *client, t time.Time) {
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
	s.etat.ListesLe, s.etat.ListesErreur = t, ""
	switch {
	case errors.Is(err, errAbsent):
		s.etat.ListesErreur = "cette version de CrowdSec n'a pas de listes blanches (il faut la 1.6.8 ou plus récente)"
	case err != nil:
		s.etat.ListesErreur = err.Error()
	default:
		s.etat.Listes = out
	}
}

// rythmeAlertes : dernière heure, moyenne par heure des 7 jours d'avant, et
// date de la dernière.
func (s *Suivi) rythmeAlertes(ctx context.Context, t time.Time) (heure int, habitude float64, derniere int64, err error) {
	var n int
	var premiere int64
	err = s.DB.QueryRowContext(ctx, `SELECT coalesce(sum(t > ?2), 0), coalesce(sum(t <= ?2), 0), coalesce(min(t), 0), coalesce(max(t), 0) FROM alertes WHERE t > ?1 AND simulee = 0`,
		t.Add(-7*24*time.Hour-time.Hour).Unix(), t.Add(-time.Hour).Unix()).Scan(&heure, &n, &premiere, &derniere)
	if h := float64(t.Unix()-3600-premiere) / 3600; n > 0 && h > 0 {
		habitude = float64(n) / max(h, 24)
	}
	return heure, habitude, derniere, err
}

// Boucle : chaque minute, et tout de suite après une demande.
func (s *Suivi) Boucle(ctx context.Context) {
	s.init()
	t := time.NewTicker(rythme)
	defer t.Stop()
	attente := time.NewTimer(35 * time.Second) // le démarrage d'abord
	defer attente.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-attente.C:
		case <-t.C:
		case <-s.appel:
		}
		if err := s.Tour(ctx, time.Now()); err != nil && ctx.Err() == nil {
			s.Journal.Warn("crowdsec", "erreur", err)
		}
	}
}

// --- Bannir et débannir ----------------------------------------------------------------

// ErrPermise : l'adresse est dans une liste blanche de CrowdSec.
type ErrPermise struct{ Raison string }

func (e ErrPermise) Error() string {
	return "dans une liste blanche de CrowdSec : pas bannie (" + e.Raison + ")"
}

func (s *Suivi) pret(ctx context.Context) (*client, error) {
	r, err := s.synchroniser(ctx)
	if err != nil {
		return nil, err
	}
	if !s.Regle() {
		return nil, errors.New("CrowdSec n'est pas réglé, ou la fonction est éteinte") //nolint:staticcheck // nom propre
	}
	return s.client(r)
}

// Bannir une adresse ou une plage. L'appelant a déjà vérifié que ce n'est pas
// une adresse à protéger.
func (s *Suivi) Bannir(ctx context.Context, x netip.Prefix, raison string, duree time.Duration, t time.Time) error {
	if duree < time.Minute || duree > DureeMax {
		return errors.New("durée : d'une minute à un an")
	}
	c, err := s.pret(ctx)
	if err != nil {
		return err
	}
	valeur := x.String()
	if x.IsSingleIP() {
		valeur = x.Addr().String()
	}
	// CrowdSec ne regarde pas ses listes blanches pour un ajout à la main.
	oui, pourquoi, err := c.permise(ctx, valeur)
	if err != nil && !errors.Is(err, errAbsent) {
		return err
	}
	if oui {
		return ErrPermise{pourquoi}
	}
	if err := c.bannir(ctx, x, nettoyer(raison, maxTexte), duree, t); err != nil {
		return err
	}
	defer s.Demander()
	// Montré tout de suite. Une lecture est déjà en cours, ou celle-ci rate :
	// la suivante, demandée juste au-dessus, le montrera.
	if s.tour.TryLock() {
		defer s.tour.Unlock()
		if _, err := s.prendre(ctx, c, url.Values{"since": {ilYA(recouvre)}}, t, nil); err != nil {
			s.Journal.Warn("relecture après un bannissement", "erreur", err)
		} else if err := s.relireActives(ctx, t); err != nil {
			s.Journal.Warn("relecture après un bannissement", "erreur", err)
		}
	}
	return nil
}

// Debannir : toutes les décisions sur cette valeur exacte. Rend leur nombre.
func (s *Suivi) Debannir(ctx context.Context, valeur string) (int, error) {
	c, err := s.pret(ctx)
	if err != nil {
		return 0, err
	}
	n, err := c.lever(ctx, valeur)
	if err != nil {
		return 0, err
	}
	if n == 0 { // écrite autrement dans CrowdSec (IPv6 longue…) : par numéro
		l, err := s.lireDecisions(ctx, `d.valeur = ?1 AND d.fin > ?2`, valeur, time.Now().Unix())
		if err != nil {
			return 0, err
		}
		for _, d := range l {
			if err := c.leverUne(ctx, d.ID); err != nil && !errors.Is(err, errAbsent) {
				return n, err
			}
			n++
		}
	}
	// Montré tout de suite, sans attendre la lecture suivante.
	t := time.Now()
	if _, err := s.DB.ExecContext(ctx, `UPDATE decisions SET fin = ?1, levee = 1 WHERE valeur = ?2 AND fin > ?1`, t.Unix(), valeur); err != nil {
		return n, err
	}
	s.Demander()
	return n, s.relireActives(ctx, t)
}

// --- Séries -------------------------------------------------------------------------------

// Series : pour les alertes de mirador.
func (s *Suivi) Series(ajout func(nom string, v float64, etq ...string)) {
	e := s.Etat()
	if !s.Regle() || !e.Essaye {
		return
	}
	un := func(b bool) float64 {
		if b {
			return 1
		}
		return 0
	}
	ajout("mirador_crowdsec_joignable", un(e.Erreur == ""))
	if e.Erreur != "" { // chiffres d'avant la panne : rien à en dire
		return
	}
	ajout("mirador_crowdsec_alertes_heure", float64(e.Heure))
	ajout("mirador_crowdsec_alertes_habitude", e.Habitude)
	ajout("mirador_crowdsec_silence", un(e.Silence))
	if x := s.index(); x != nil {
		ajout("mirador_crowdsec_bannissements", float64(len(x.liste)+e.Reste))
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
