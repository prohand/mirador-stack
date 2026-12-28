// SPDX-License-Identifier: GPL-3.0-or-later

package messagerie

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"mirador-stack/internal/server/secrets"
)

// Etat (ci-dessous) : ce qui n'a pas d'historique. Le reste est dans la base.

// EnFile : message qui attend dans la file.
type EnFile struct {
	File, Qid, Expediteur, Dest, Raison string
	NbDest                              int
	Arrive, Taille                      int64
}

// EnQuarantaine : message gardé à part par le serveur.
type EnQuarantaine struct {
	ID                                   string // pour agir dessus
	Qid, Sujet, Expediteur, Dest, Action string
	Score                                float64
	Virus                                bool
	Le                                   int64
}

// Conteneur du serveur (mailcow).
type Conteneur struct {
	Nom, Etat, Image string
	Demarre          time.Time
}

// Banni : adresse bloquée par le serveur de messagerie.
type Banni struct {
	ID             string // pour agir dessus (Stalwart)
	Reseau, Jusqua string // Jusqua : temps restant, dit par mailcow
	Fin            int64  // ou l'heure de fin (Stalwart)
	Permanent      bool
}

// Acces : un protocole, ouvert ou non au mot de passe principal de la boîte.
// Les mots de passe d'application ont leurs propres droits.
type Acces struct {
	Nom    string
	Ouvert bool
}

// Boite : remplissage, dernière connexion et protocoles ouverts.
type Boite struct {
	ID          string  // pour agir dessus (Stalwart)
	Acces       []Acces // mailcow (SPEC § 466) ; vide : pas dit
	TLSRecu     bool    // TLS exigé pour recevoir
	TLSEnvoi    bool    // TLS exigé pour envoyer
	Adresse     string
	Pourcent    int // -1 : sans limite
	Octets      int64
	Messages    int
	Active      bool
	SansLogin   bool // mailcow : reçoit encore, mais plus personne ne s'y connecte
	DerniereCnx int64
	CreeLe      int64 // 0 : mailcow ne le dit pas
}

// CleDKIM d'un domaine.
type CleDKIM struct{ Selecteur, Publique string }

// Etat : dernière lecture de ce qui n'a pas d'historique (en mémoire).
type Etat struct {
	Nom        string    // celui du réglage
	Le         time.Time // dernière lecture réussie
	Essai      time.Time
	Erreur     string // de la dernière lecture ; vide : réussie
	Version    string
	Disque     string // « 66% »
	DisqueLibr string // « 65G / 105G »
	File       []EnFile
	NbFile     int
	NbDiffere  int
	PlusVieux  int64 // arrivée du plus vieux message différé
	Quarant    []EnQuarantaine
	NbQuarant  int
	Conteneurs []Conteneur
	Bannis     []Banni
	Boites     []Boite
	Domaines   map[string]CleDKIM
	// Partiels : lectures annexes en échec (la page dit ce qui manque).
	Partiels       []string
	SansDossiers   bool // journal de Dovecot illisible
	SansConnexions bool // connexions ratées illisibles
	Alias          []Alias
	Limites        []Limite
	Derniere       string    // version publiée par l'éditeur
	DernierEnvoi   time.Time // événements reçus de Stalwart
	suivis         *Chiffres // dernière bonne lecture, gardée en base
}

// Chiffres : ce que les alertes regardent.
type Chiffres struct {
	Differes int
	Boites   []BoitePleine // les plus pleines d'abord
}

// BoitePleine : boîte active, remplie à boiteSuivie % ou plus.
type BoitePleine struct {
	Adresse  string
	Pourcent int
}

const boiteSuivie = 80 // % : en dessous, pas de série

// Chiffres : un serveur muet garde les derniers, même après un redémarrage de
// mirador ; sinon « boîte pleine » et « file d'attente » étaient annoncées
// résolues (SPEC § 468). nil : jamais lu.
func (e Etat) Chiffres() *Chiffres {
	if e.Le.IsZero() {
		return e.suivis
	}
	c := &Chiffres{Differes: e.NbDiffere}
	if e.Boites == nil && e.suivis != nil && slices.Contains(e.Partiels, "boîtes") {
		c.Boites = e.suivis.Boites // liste des boîtes illisible depuis le démarrage
	}
	for _, b := range e.Boites {
		if b.Active && b.Pourcent >= boiteSuivie {
			c.Boites = append(c.Boites, BoitePleine{b.Adresse, b.Pourcent})
		}
	}
	return c
}

const (
	maxFile      = 500
	maxQuarant   = 500
	maxBannis    = 500
	MaxBoites    = 2000
	maxDomaines  = 50
	rythme       = time.Minute
	rythmeMoyen  = 5 * time.Minute
	rythmeLent   = time.Hour
	attenteEchec = 5 * time.Minute
	rythmeVu     = 15 * time.Second // quelqu'un regarde la page
	dureeVue     = 40 * time.Second // après la dernière demande de la page
)

// Suivi d'un serveur : sa base et son état.
type Suivi struct {
	ID       string
	DB       *sql.DB // mail-ID.db
	Reglages *sql.DB // mirador.db
	Cle      []byte  // clé des secrets
	Journal  *slog.Logger
	HTTP     *http.Client // tests
	// Publiee : dernière version d'un dépôt de GitHub ; peut être nil.
	Publiee func(ctx context.Context, depot string) (string, error)
	// ApresRefus : appelée pour chaque mot de passe refusé ; peut être nil.
	ApresRefus func(MotRefuse)

	mu      sync.Mutex
	etat    Etat
	tour    sync.Mutex // une lecture à la fois
	enCours atomic.Bool
	vu      atomic.Int64 // page ouverte jusqu'à (s)
	recus   sync.Mutex   // un envoi de Stalwart à la fois
	mem     memoire
	version time.Time // version publiée : prochaine lecture

	moyen, lent, echec time.Time
	enService          string // adresse lue la dernière fois
	client             *Client
	jmap               *JMAP
	cleClient          string
	purge              time.Time
	sujetsOublies      bool

	vie    context.Context // finie quand le serveur n'est plus suivi ; peut être nil
	retire context.CancelFunc
}

// prendreTour attend la fin de la lecture en cours, cinq secondes au plus.
func (s *Suivi) prendreTour(ctx context.Context) bool {
	for range 100 {
		if s.tour.TryLock() {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(50 * time.Millisecond):
		}
	}
	return false
}

// Ouvrir crée les tables au besoin.
func (s *Suivi) Ouvrir(ctx context.Context) error {
	if _, err := s.DB.ExecContext(ctx, schema+schemaConnexions+schemaAnalyses); err != nil {
		return err
	}
	d := s.domainesRetenus(ctx)
	s.poser(func(e *Etat) { e.Domaines = d })
	return nil
}

// retenirDomaines : aussi sur le disque. Après un redémarrage, un serveur en
// panne ne fait pas oublier ses domaines (DNS, rapports DMARC).
func (s *Suivi) retenirDomaines(ctx context.Context, l map[string]CleDKIM) {
	if !maps.Equal(l, s.Etat().Domaines) {
		b, err := json.Marshal(l)
		if err == nil {
			_, err = s.DB.ExecContext(ctx, `INSERT OR REPLACE INTO lecture(cle, valeur) VALUES ('domaines', ?)`, string(b))
		}
		if err != nil {
			s.Journal.Warn("messagerie : domaines", "erreur", err)
		}
	}
	s.poser(func(e *Etat) { e.Domaines = l })
}

func (s *Suivi) domainesRetenus(ctx context.Context) (l map[string]CleDKIM) {
	var brut string
	if s.DB.QueryRowContext(ctx, `SELECT valeur FROM lecture WHERE cle = 'domaines'`).Scan(&brut) == nil {
		_ = json.Unmarshal([]byte(brut), &l) // écrit par nous
	}
	return l
}

// retenirChiffres : aussi sur le disque, seulement s'ils ont changé.
func (s *Suivi) retenirChiffres(ctx context.Context) {
	e := s.Etat()
	c := e.Chiffres()
	if e.suivis != nil && c.Differes == e.suivis.Differes && slices.Equal(c.Boites, e.suivis.Boites) {
		return
	}
	b, err := json.Marshal(c)
	if err == nil {
		_, err = s.DB.ExecContext(ctx, `INSERT OR REPLACE INTO lecture(cle, valeur) VALUES ('chiffres', ?)`, string(b))
	}
	if err != nil {
		s.Journal.Warn("messagerie : derniers chiffres", "erreur", err)
		return
	}
	s.poser(func(e *Etat) { e.suivis = c })
}

func (s *Suivi) chiffresRetenus(ctx context.Context) (c *Chiffres) {
	var brut string
	if s.DB.QueryRowContext(ctx, `SELECT valeur FROM lecture WHERE cle = 'chiffres'`).Scan(&brut) == nil {
		_ = json.Unmarshal([]byte(brut), &c) // écrit par nous
	}
	return c
}

// Regarder : la page est ouverte, à lire plus souvent (SPEC § 412).
func (s *Suivi) Regarder(t time.Time) { s.vu.Store(t.Add(dureeVue).Unix()) }

func (s *Suivi) regarde(t time.Time) bool { return t.Unix() <= s.vu.Load() }

// Etat : copie de la dernière lecture.
func (s *Suivi) Etat() Etat {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.etat
}

func (s *Suivi) poser(f func(*Etat)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f(&s.etat)
}

// Tour : une lecture.
func (s *Suivi) Tour(ctx context.Context, t time.Time, force bool) error {
	s.tour.Lock()
	defer s.tour.Unlock()
	if s.vie != nil {
		var fin context.CancelFunc
		ctx, fin = context.WithCancel(ctx)
		defer fin()
		defer context.AfterFunc(s.vie, fin)()
	}
	r, err := LireReglage(ctx, s.Reglages, s.ID)
	if err != nil {
		return err
	}
	if r.Adresse == "" { // retiré entre-temps
		return nil
	}
	if r.Adresse != s.enService {
		// Serveur changé : rien de l'ancien ne reste. Au démarrage, l'adresse
		// d'avant est relue dans la base.
		var avant string
		if err := s.DB.QueryRowContext(ctx, `SELECT valeur FROM lecture WHERE cle = 'serveur'`).Scan(&avant); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if avant != r.Adresse {
			if err := vider(ctx, s.DB); err != nil {
				return err
			}
			if _, err := s.DB.ExecContext(ctx, `INSERT OR REPLACE INTO lecture(cle, valeur) VALUES ('serveur', ?)`, r.Adresse); err != nil {
				return err
			}
		}
		s.enService, s.moyen, s.lent, s.echec, s.cleClient = r.Adresse, time.Time{}, time.Time{}, time.Time{}, ""
		s.version = time.Time{}
		// Depuis quand : les pics d'envoi demandent deux jours d'habitude, les
		// transferts une semaine.
		for _, cle := range []string{"debut", "transferts"} {
			if _, err := s.DB.ExecContext(ctx, `INSERT OR IGNORE INTO lecture(cle, valeur) VALUES (?, ?)`, cle, strconv.FormatInt(t.Unix(), 10)); err != nil {
				return err
			}
		}
		d, c := s.domainesRetenus(ctx), s.chiffresRetenus(ctx)
		s.poser(func(e *Etat) { *e = Etat{Domaines: d, suivis: c} })
	}
	if err := s.purgerVieux(ctx, t, r.Jours); err != nil {
		return err
	}
	if r.SansSujet && !s.sujetsOublies {
		if err := oublierSujets(ctx, s.DB); err != nil {
			return err
		}
	}
	s.sujetsOublies = r.SansSujet
	s.poser(func(e *Etat) { e.Nom = r.Nom })
	if force {
		s.moyen, s.lent, s.echec = time.Time{}, time.Time{}, time.Time{}
	}
	if d := t.Sub(s.echec); d >= 0 && d < attenteEchec-rythme/2 {
		return nil
	}
	err = s.lire(ctx, t, r)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err := vieillir(ctx, s.DB, t); err != nil {
		return err
	}
	s.poser(func(e *Etat) {
		e.Essai, e.Erreur = t, ""
		if err != nil {
			e.Erreur = err.Error()
			return
		}
		e.Le = t
	})
	s.echec = time.Time{}
	if err != nil {
		s.echec = t
		return err
	}
	s.retenirChiffres(ctx)
	return nil
}

func (s *Suivi) lire(ctx context.Context, t time.Time, r Reglage) error {
	if s.cleClient != r.Cle || s.cleClient == "" {
		cle, err := secrets.Dechiffrer(s.Cle, UsageCle(s.ID), r.Cle)
		if err != nil {
			return errors.New("clé de l'API illisible : la saisir à nouveau")
		}
		s.client, s.jmap, s.cleClient = NouveauClient(r.Adresse, cle, s.HTTP), NouveauJMAP(r.Adresse, cle, s.HTTP), r.Cle
	}
	var err error
	if r.Genre == Stalwart {
		err = s.lireStalwart(ctx, t, r)
	} else {
		err = s.lireMailcow(ctx, t, r)
	}
	if err == nil {
		s.lireDerniere(ctx, t, r.Genre)
	}
	return err
}

// annexes : ces lectures peuvent manquer sans empêcher de suivre les messages.
// Celles en échec sont montrées par la page.
type annexe struct {
	nom  string
	lent bool // une fois par heure ; sinon toutes les cinq minutes
	lire func(context.Context) error
}

func (s *Suivi) annexes(ctx context.Context, t time.Time, l []annexe) {
	moyen, lent := t.Sub(s.moyen) >= rythmeMoyen, t.Sub(s.lent) >= rythmeLent
	if !moyen && !lent {
		return
	}
	avant := s.Etat().Partiels
	var partiels []string
	for _, a := range l {
		if a.lent && !lent || !a.lent && !moyen { // pas son tour : l'échec d'avant reste montré
			if slices.Contains(avant, a.nom) {
				partiels = append(partiels, a.nom)
			}
			continue
		}
		if err := a.lire(ctx); err != nil {
			partiels = append(partiels, a.nom)
			s.Journal.Debug("messagerie : lecture annexe", "quoi", a.nom, "erreur", err)
		}
	}
	if moyen {
		s.moyen = t
	}
	if lent {
		s.lent = t
	}
	s.poser(func(e *Etat) { e.Partiels = partiels })
}

// purgerVieux : une fois par heure.
func (s *Suivi) purgerVieux(ctx context.Context, t time.Time, jours int) error {
	if d := t.Sub(s.purge); d >= 0 && d < time.Hour {
		return nil
	}
	s.purge = t
	return purger(ctx, s.DB, t, jours)
}

// purgerSeul : sans lecture, quand la fonction est éteinte.
func (s *Suivi) purgerSeul(ctx context.Context, t time.Time) error {
	s.tour.Lock()
	defer s.tour.Unlock()
	r, err := LireReglage(ctx, s.Reglages, s.ID)
	if err != nil || r.ID == "" {
		return err
	}
	return s.purgerVieux(ctx, t, r.Jours)
}
