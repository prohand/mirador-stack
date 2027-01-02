// SPDX-License-Identifier: GPL-3.0-or-later

package rapportsmail

import (
	"context"
	"crypto/tls"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"mirador-stack/internal/adresses"
	"mirador-stack/internal/server/heuresure"
	"mirador-stack/internal/server/secrets"
)

// CleReglage : table reglages. UsageMdp : lie le mot de passe à ce réglage.
const (
	CleReglage = "messagerie.rapports"
	UsageMdp   = "messagerie.rapports.imap"

	rythme    = time.Hour // d'office
	delaiTour = 5 * time.Minute

	// Après la lecture d'un message (SPEC § 419). Vide : rien n'est touché.
	MarquerRapports = "lus"     // les rapports gardés
	MarquerTout     = "tous"    // tous les messages lus, même sans rapport
	Effacer         = "effacer" // les rapports gardés ; jamais un autre message

	LotMin, LotMax = 10, parPassage
)

// Cadences possibles, en minutes.
var Cadences = []int{15, 30, 60, 180, 360, 720, 1440}

// Reglage : boîte où arrivent les rapports.
type Reglage struct {
	Hote    string `json:"hote"`
	Port    int    `json:"port"`
	Compte  string `json:"compte"`
	Mdp     string `json:"mdp"` // chiffré
	Dossier string `json:"dossier"`

	// Zéro ou vide : comme avant ces réglages.
	Apres         string `json:"apres,omitempty"`
	Cadence       int    `json:"cadence,omitempty"` // minutes
	Lot           int    `json:"lot,omitempty"`     // messages par lecture
	SansDemarrage bool   `json:"sans_demarrage,omitempty"`
}

// lieu : changer ce qu'on fait des messages les fait tous relire, pour traiter
// aussi ceux déjà lus.
func (r Reglage) lieu() string {
	l := r.Hote + "|" + r.Compte + "|" + r.Dossier
	if r.Apres != "" {
		l += "|" + r.Apres
	}
	return l
}

// Minutes entre deux lectures.
func (r Reglage) Minutes() int {
	if slices.Contains(Cadences, r.Cadence) {
		return r.Cadence
	}
	return int(rythme / time.Minute)
}

func (r Reglage) pas() time.Duration { return time.Duration(r.Minutes()) * time.Minute }

// ParLecture : messages lus à chaque fois ; le reste à la lecture suivante.
func (r Reglage) ParLecture() int {
	if r.Lot < LotMin || r.Lot > LotMax {
		return LotMax
	}
	return r.Lot
}

// LireReglage : vide si jamais réglé.
func LireReglage(ctx context.Context, db *sql.DB) (r Reglage, err error) {
	var brut string
	err = db.QueryRowContext(ctx, `SELECT valeur FROM reglages WHERE cle = ?`, CleReglage).Scan(&brut)
	if errors.Is(err, sql.ErrNoRows) {
		return r, nil
	}
	if err == nil {
		err = json.Unmarshal([]byte(brut), &r)
	}
	return r, err
}

// Suivi : lit la boîte toutes les heures, ou au rythme réglé.
type Suivi struct {
	DB       *sql.DB // mail-rapports.db
	Reglages *sql.DB
	Cle      []byte
	Journal  *slog.Logger
	// Domaines : les vôtres. Les rapports sur d'autres sont ignorés.
	Domaines func(context.Context) ([]string, error)
	// Autres : rapports déjà lus par un serveur Stalwart ; peut être nil.
	Autres func(context.Context) ([]*Rapport, error)

	Dial func(ctx context.Context, reseau, adresse string) (net.Conn, error) // essais
	TLS  *tls.Config                                                         // essais

	ecrit, tour sync.Mutex
	mu          sync.Mutex
	etat        Etat
	une         sync.Once
	reveil      chan struct{}
}

// Etat de la dernière lecture de la boîte.
type Etat struct {
	Le      time.Time
	Erreur  string
	Lus     int // messages
	Neufs   int // rapports
	Ignores int // messages sans rapport lisible, trop gros, refusés par le serveur…
	Autres  int // rapports sur un domaine que mirador ne connaît pas
	Plein   bool
	Traites int // messages marqués comme lus, ou effacés
}

func (s *Suivi) Ouvrir(ctx context.Context) error {
	_, err := s.DB.ExecContext(ctx, schema)
	return err
}

func (s *Suivi) Etat() Etat {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.etat
}

func (s *Suivi) canal() chan struct{} {
	s.une.Do(func() { s.reveil = make(chan struct{}, 1) })
	return s.reveil
}

// Demander : lecture dans la foulée.
func (s *Suivi) Demander() {
	select {
	case s.canal() <- struct{}{}:
	default:
	}
}

func (s *Suivi) Boucle(ctx context.Context) {
	attente := time.NewTimer(2 * time.Minute) // le démarrage d'abord
	defer attente.Stop()
	demarrage := true
	for {
		forcer := false
		select {
		case <-ctx.Done():
			return
		case <-attente.C:
		case <-s.canal():
			forcer = true
		}
		r, _ := LireReglage(ctx, s.Reglages) // illisible : dit par le tour
		if demarrage && !r.SansDemarrage {
			forcer = true
		}
		demarrage = false
		if err := s.passer(ctx, heuresure.Maintenant(), forcer); err != nil && ctx.Err() == nil {
			s.Journal.Warn("rapports DMARC et TLS", "erreur", err)
		}
		// Une fois par heure au moins : Stalwart, et un nouvel essai si la boîte
		// n'a pas répondu.
		attente.Reset(min(r.pas(), rythme))
	}
}

// Tour : une lecture, tout de suite.
func (s *Suivi) Tour(ctx context.Context, t time.Time) error { return s.passer(ctx, t, true) }

// tropTot : dernière lecture réussie il y a moins que le rythme réglé. Notée
// dans la base : un redémarrage ne repousse pas la suivante.
func (s *Suivi) tropTot(ctx context.Context, t time.Time, r Reglage) (bool, error) {
	v, err := s.valeur(ctx, "releve")
	n, _ := strconv.ParseInt(v, 10, 64)
	if err != nil || n <= 0 {
		return false, err
	}
	le := time.Unix(n, 0)
	s.mu.Lock()
	if s.etat.Le.IsZero() {
		s.etat.Le = le
	}
	s.mu.Unlock()
	return !le.After(t) && t.Before(le.Add(r.pas()-time.Minute)), nil
}

func (s *Suivi) passer(ctx context.Context, t time.Time, forcer bool) error {
	s.tour.Lock()
	defer s.tour.Unlock()
	ctx, fin := context.WithTimeout(ctx, delaiTour)
	defer fin()
	errs := s.purger(ctx, t)
	if s.Autres != nil {
		l, err := s.Autres(ctx)
		if err == nil {
			_, _, err = s.Garder(ctx, t, l)
		}
		errs = errors.Join(errs, err)
	}
	r, err := LireReglage(ctx, s.Reglages)
	if err != nil {
		return errors.Join(errs, err)
	}
	if r.Hote != "" && !forcer {
		if tot, err := s.tropTot(ctx, t, r); tot || err != nil {
			return errors.Join(errs, err)
		}
	}
	var e Etat
	if r.Hote != "" {
		if e, err = s.lireBoite(ctx, t, r); err == nil {
			err = s.noter(ctx, "releve", strconv.FormatInt(t.Unix(), 10))
		}
		if e.Le = t; err != nil {
			e.Erreur = err.Error()
		}
		e.Plein, _ = s.plein(ctx)
	}
	s.mu.Lock()
	s.etat = e
	s.mu.Unlock()
	return errors.Join(errs, err)
}

func (s *Suivi) ouvrir(ctx context.Context, r Reglage, mdp string) (*imap, string, error) {
	d := s.Dial
	if d == nil { // jamais une adresse interne
		d = (&net.Dialer{Timeout: 10 * time.Second, Control: adresses.Controle(adresses.InterditeServeur, "interne refusée (messagerie)")}).DialContext
	}
	return ouvrirIMAP(ctx, d, s.TLS, r.Hote, r.Port, r.Compte, mdp, r.Dossier, r.Apres)
}

// Essayer un réglage saisi, avant de l'enregistrer. nb : messages de 90 jours.
func (s *Suivi) Essayer(ctx context.Context, r Reglage, mdp string, t time.Time) (nb int, err error) {
	i, _, err := s.ouvrir(ctx, r, mdp)
	if err != nil {
		return 0, err
	}
	defer i.fermer()
	l, err := i.chercher(0, t.Add(-Garde))
	return len(l), err
}

func (s *Suivi) lireBoite(ctx context.Context, t time.Time, r Reglage) (e Etat, err error) {
	mdp, err := secrets.Dechiffrer(s.Cle, UsageMdp, r.Mdp)
	if err != nil {
		return e, errors.New("mot de passe illisible : le saisir à nouveau")
	}
	avant, err := s.valeur(ctx, "boite")
	if err != nil {
		return e, err
	}
	// Un rapport lu avant que son domaine soit connu serait perdu.
	permis, err := s.domaines(ctx)
	switch {
	case err != nil:
		return e, fmt.Errorf("vos domaines : %w", err)
	case len(permis) == 0:
		return e, errors.New("aucun domaine connu : en écrire un, ou suivre un serveur de messagerie")
	}
	connus, err := s.valeur(ctx, "domaines")
	if err != nil {
		return e, err
	}
	if l := strings.Fields(connus); slices.ContainsFunc(permis, func(d string) bool { return !slices.Contains(l, d) }) {
		avant = "" // domaine nouveau : tout est relu, les rapports déjà gardés ne le sont pas deux fois
		if err := s.noter(ctx, "boite", ""); err != nil {
			return e, err
		}
	}
	if liste := strings.Join(permis, " "); liste != connus {
		if err := s.noter(ctx, "domaines", liste); err != nil {
			return e, err
		}
	}
	i, validite, err := s.ouvrir(ctx, r, mdp)
	if err != nil {
		return e, err
	}
	defer i.fermer()
	// Même boîte, même numérotation : on reprend après le dernier lu.
	prefixe := r.lieu() + "|" + validite + "|"
	var dernier uint64
	if x, ok := strings.CutPrefix(avant, prefixe); ok {
		dernier, _ = strconv.ParseUint(x, 10, 32)
	}
	uids, err := i.chercher(dernier, t.Add(-Garde))
	if err != nil {
		return e, fmt.Errorf("liste des messages : %w", err)
	}
	slices.Sort(uids)
	uids = uids[:min(len(uids), r.ParLecture())] // le reste au passage suivant
	tailles, err := i.tailles(uids)
	if err != nil {
		return e, fmt.Errorf("liste des messages : %w", err)
	}
	// Message en cours quand mirador s'est arrêté d'un coup : pas relu.
	fatal, err := s.valeur(ctx, "essai")
	if err != nil {
		return e, err
	}
	var refus error
	refuses, intraites := 0, 0
	for _, u := range uids {
		if err := ctx.Err(); err != nil {
			return e, err
		}
		ici := prefixe + strconv.FormatUint(u, 10)
		if ici == fatal {
			e.Ignores++
			if err := s.noter(ctx, "boite", ici); err != nil {
				return e, err
			}
			continue
		}
		var l []*Rapport
		lu, entier := false, true
		if n, vu := tailles[u]; vu && n <= TailleMax { // absent : effacé entre-temps
			b, err := i.message(u)
			if errors.Is(err, errNon) { // les suivants d'abord ; relu si aucun ne passe
				refus, refuses = err, refuses+1
				continue
			}
			if err != nil {
				return e, fmt.Errorf("lecture d'un message : %w", err)
			}
			if err := s.noter(ctx, "essai", ici); err != nil {
				return e, err
			}
			e.Lus++
			lu = true
			if l, err = Fichier(b); err != nil {
				e.Ignores++
				entier = false
			}
		} else if vu {
			e.Ignores++
		}
		n, autres, laisses, err := s.garder(ctx, t, l)
		// Le message est passé : une base occupée n'en fait pas un message fatal.
		if err := errors.Join(err, s.noter(context.WithoutCancel(ctx), "essai", "")); err != nil {
			return e, err
		}
		e.Neufs, e.Autres = e.Neufs+n, e.Autres+autres
		if lu {
			// Tout ce que le message apportait est dans la base (déjà là compris).
			garde := entier && len(l) > 0 && autres == 0 && laisses == 0
			switch err := i.traiter(u, r.Apres, garde); {
			case errors.Is(err, errRienAFaire):
			case errors.Is(err, errNon):
				intraites++
			case err != nil:
				return e, fmt.Errorf("message lu, pas traité : %w", err)
			default:
				e.Traites++
			}
		}
		if err := s.noter(ctx, "boite", ici); err != nil {
			return e, err
		}
	}
	e.Ignores += refuses
	if refuses > 0 && refuses == len(uids) {
		return e, fmt.Errorf("lecture d'un message : %w", refus)
	}
	if intraites > 0 {
		return e, errors.New("rapports gardés, mais le serveur refuse de marquer ou de supprimer des messages")
	}
	return e, nil
}

var errRienAFaire = errors.New("rien à faire")

// traiter un message lu, comme réglé. garde : tous ses rapports sont dans la
// base ; seul un tel message peut être effacé.
func (i *imap) traiter(uid uint64, apres string, garde bool) error {
	switch {
	case apres == MarquerTout, apres == MarquerRapports && garde:
		return i.marquerLu(uid)
	case apres == Effacer && garde:
		return i.effacer(uid)
	}
	return errRienAFaire
}
