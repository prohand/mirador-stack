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
	"mirador-stack/internal/server/secrets"
)

// CleReglage : table reglages. UsageMdp : lie le mot de passe à ce réglage.
const (
	CleReglage = "messagerie.rapports"
	UsageMdp   = "messagerie.rapports.imap"

	rythme    = time.Hour
	delaiTour = 5 * time.Minute
)

// Reglage : boîte où arrivent les rapports.
type Reglage struct {
	Hote    string `json:"hote"`
	Port    int    `json:"port"`
	Compte  string `json:"compte"`
	Mdp     string `json:"mdp"` // chiffré
	Dossier string `json:"dossier"`
}

func (r Reglage) lieu() string { return r.Hote + "|" + r.Compte + "|" + r.Dossier }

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

// Suivi : lit la boîte toutes les heures.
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
	Ignores int // messages sans rapport lisible, trop gros…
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
	t := time.NewTicker(rythme)
	defer t.Stop()
	attente := time.NewTimer(2 * time.Minute) // le démarrage d'abord
	defer attente.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-attente.C:
		case <-t.C:
		case <-s.canal():
		}
		if err := s.Tour(ctx, time.Now()); err != nil && ctx.Err() == nil {
			s.Journal.Warn("rapports DMARC et TLS", "erreur", err)
		}
	}
}

// Tour : une lecture.
func (s *Suivi) Tour(ctx context.Context, t time.Time) error {
	s.tour.Lock()
	defer s.tour.Unlock()
	ctx, fin := context.WithTimeout(ctx, delaiTour)
	defer fin()
	errs := s.purger(ctx, t)
	if s.Autres != nil {
		l, err := s.Autres(ctx)
		if err == nil {
			_, err = s.Garder(ctx, t, l)
		}
		errs = errors.Join(errs, err)
	}
	r, err := LireReglage(ctx, s.Reglages)
	if err != nil {
		return errors.Join(errs, err)
	}
	var e Etat
	if r.Hote != "" {
		e, err = s.lireBoite(ctx, t, r)
		if e.Le = t; err != nil {
			e.Erreur = err.Error()
		}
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
	return ouvrirIMAP(ctx, d, s.TLS, r.Hote, r.Port, r.Compte, mdp, r.Dossier)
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
	i, validite, err := s.ouvrir(ctx, r, mdp)
	if err != nil {
		return e, err
	}
	defer i.fermer()
	avant, err := s.valeur(ctx, "boite")
	if err != nil {
		return e, err
	}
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
	uids = uids[:min(len(uids), parPassage)] // le reste au passage suivant
	tailles, err := i.tailles(uids)
	if err != nil {
		return e, fmt.Errorf("liste des messages : %w", err)
	}
	for _, u := range uids {
		var l []*Rapport
		if n, vu := tailles[u]; vu && n <= TailleMax { // absent : effacé entre-temps
			b, err := i.message(u)
			if err != nil {
				return e, fmt.Errorf("lecture d'un message : %w", err)
			}
			e.Lus++
			if l, err = Fichier(b); err != nil {
				e.Ignores++
			}
		}
		n, err := s.Garder(ctx, t, l)
		if err != nil {
			return e, err
		}
		e.Neufs += n
		if err := s.noter(ctx, "boite", prefixe+strconv.FormatUint(u, 10)); err != nil {
			return e, err
		}
	}
	return e, nil
}
