// SPDX-License-Identifier: GPL-3.0-or-later

// Package messagerie suit un ou plusieurs serveurs de messagerie, mailcow
// (SPEC § 375) ou Stalwart (§ 379) : messages passés, file d'attente,
// quarantaine, adresses bloquées, boîtes, connexions.
package messagerie

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"mirador-stack/internal/gardien"
	"mirador-stack/internal/server/heuresure"
)

// CleReglage : table reglages, liste des serveurs.
const (
	CleReglage            = "messagerie"
	JoursDefaut, JoursMax = 7, 30
	MaxServeurs           = 5
)

// Genres de serveur.
const (
	Mailcow  = "mailcow"
	Stalwart = "stalwart"
)

// Reglage d'un serveur de messagerie.
type Reglage struct {
	ID        string `json:"id"`
	Genre     string `json:"genre"`
	Nom       string `json:"nom"`
	Adresse   string `json:"adresse"`
	Cle       string `json:"cle"`                  // API, lecture ; chiffrée
	CleAction string `json:"cle_action,omitempty"` // API, écriture ; chiffrée ; vide : aucune action
	Secret    string `json:"secret,omitempty"`     // signature des envois de Stalwart ; chiffré
	Jours     int    `json:"jours"`
	SansSujet bool   `json:"sans_sujet,omitempty"`
}

// Hote : nom du serveur, tiré de son adresse web ; vide si c'est une adresse IP.
func (r Reglage) Hote() string {
	u, err := url.Parse(r.Adresse)
	if err != nil {
		return ""
	}
	n := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if _, err := netip.ParseAddr(n); err == nil || !strings.Contains(n, ".") {
		return ""
	}
	return n
}

// CleEteint : fonction éteinte (Réglages › Fonctions, SPEC § 416.5). Les
// serveurs réglés et leurs messages sont gardés, plus rien n'est lu.
const CleEteint = "messagerie_eteinte"

// UsageCle, UsageAction, UsageSecret : lient un secret chiffré à son serveur.
func UsageCle(id string) string    { return "messagerie.cle." + id }
func UsageAction(id string) string { return "messagerie.action." + id }
func UsageSecret(id string) string { return "messagerie.secret." + id }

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
	for i := range l {
		if l[i].Jours < 1 || l[i].Jours > JoursMax {
			l[i].Jours = JoursDefaut
		}
	}
	return l, err
}

// LireReglage : un serveur ; vide s'il n'existe pas.
func LireReglage(ctx context.Context, db *sql.DB, id string) (Reglage, error) {
	l, err := LireReglages(ctx, db)
	for _, r := range l {
		if r.ID == id {
			return r, err
		}
	}
	return Reglage{}, err
}

// NouvelID : pas encore pris.
func NouvelID(l []Reglage) string {
	n := 0
	for _, r := range l {
		x, _ := strconv.Atoi(r.ID)
		n = max(n, x)
	}
	return strconv.Itoa(n + 1)
}

// Parc : les serveurs suivis.
type Parc struct {
	Base     func(id string) (*sql.DB, error) // ouvre mail-ID.db
	Effacer  func(id string) error            // l'efface du disque
	Reglages *sql.DB
	Cle      []byte
	Journal  *slog.Logger
	HTTP     *http.Client // tests
	Publiee  func(ctx context.Context, depot string) (string, error)
	// ApresRefus : voir Suivi.
	ApresRefus func(MotRefuse)

	synchro sync.Mutex // un changement de la liste à la fois

	mu     sync.RWMutex // le temps de lire ou remplacer la liste
	suivis []*Suivi
	n      atomic.Int32
	eteint atomic.Bool
	une    sync.Once
	reveil chan struct{}
	encore sync.WaitGroup // lectures en cours
}

// Synchroniser : ouvre les serveurs ajoutés, ferme et efface ceux retirés.
func (p *Parc) Synchroniser(ctx context.Context) error {
	p.synchro.Lock()
	defer p.synchro.Unlock()
	l, err := LireReglages(ctx, p.Reglages)
	if err != nil {
		return err
	}
	var eteint bool // une ligne dans « reglages » : éteinte
	if err := p.Reglages.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM reglages WHERE cle = ?)`, CleEteint).Scan(&eteint); err != nil {
		return err
	}
	p.eteint.Store(eteint)
	var errs error
	var garde, retires []*Suivi
	for _, s := range p.Tous() {
		if slices.ContainsFunc(l, func(r Reglage) bool { return r.ID == s.ID }) {
			garde = append(garde, s)
			continue
		}
		retires = append(retires, s)
	}
	if len(retires) > 0 {
		p.poser(garde)
	}
	for _, s := range retires {
		s.retire()    // sa lecture en cours s'arrête
		s.tour.Lock() // et finit d'abord
		errs = errors.Join(errs, s.DB.Close(), p.Effacer(s.ID))
		s.tour.Unlock()
	}
	for _, r := range l[:min(len(l), MaxServeurs)] {
		if slices.ContainsFunc(garde, func(s *Suivi) bool { return r.ID == s.ID }) {
			continue
		}
		db, err := p.Base(r.ID)
		if err != nil {
			errs = errors.Join(errs, err)
			continue
		}
		s := &Suivi{ID: r.ID, DB: db, Reglages: p.Reglages, Cle: p.Cle, Journal: p.Journal.With("serveur", r.Nom), HTTP: p.HTTP, Publiee: p.Publiee, ApresRefus: p.ApresRefus}
		s.vie, s.retire = context.WithCancel(context.Background())
		if err := s.Ouvrir(ctx); err != nil {
			s.retire()
			errs = errors.Join(errs, err, db.Close())
			continue
		}
		garde = append(garde, s)
	}
	slices.SortFunc(garde, func(a, b *Suivi) int { // ordre d'ajout
		return cmp.Or(cmp.Compare(len(a.ID), len(b.ID)), strings.Compare(a.ID, b.ID))
	})
	p.poser(garde)
	return errs
}

func (p *Parc) poser(l []*Suivi) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.suivis = slices.Clone(l)
	p.n.Store(int32(len(l))) // #nosec G115 -- cinq au plus
}

// Regle : au moins un serveur suivi (entrée du menu), sans lire la base.
func (p *Parc) Regle() bool { return p.n.Load() > 0 && !p.eteint.Load() }

// Eteint : fonction éteinte ; Regles : serveurs réglés, même éteinte.
func (p *Parc) Eteint() bool { return p.eteint.Load() }
func (p *Parc) Regles() int  { return int(p.n.Load()) }

// Liste : les serveurs suivis, dans l'ordre d'ajout. Vide si la fonction est
// éteinte : ni page, ni alerte, ni envoi reçu.
func (p *Parc) Liste() []*Suivi {
	if p.eteint.Load() {
		return nil
	}
	return p.Tous()
}

// Tous : même fonction éteinte (leurs bases restent ouvertes).
func (p *Parc) Tous() []*Suivi {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return slices.Clone(p.suivis)
}

// Un : nil s'il n'existe pas.
func (p *Parc) Un(id string) *Suivi {
	for _, s := range p.Liste() {
		if s.ID == id {
			return s
		}
	}
	return nil
}

func (p *Parc) canal() chan struct{} {
	p.une.Do(func() { p.reveil = make(chan struct{}, 1) })
	return p.reveil
}

// Demander : lecture dans la foulée.
func (p *Parc) Demander() {
	select {
	case p.canal() <- struct{}{}:
	default:
	}
}

// Boucle : chaque minute, ou toutes les quinze secondes pour un serveur dont la
// page est ouverte. Un serveur lent ne retient pas les autres.
func (p *Parc) Boucle(ctx context.Context) {
	defer p.encore.Wait()
	t := time.NewTicker(rythmeVu)
	defer t.Stop()
	attente := time.NewTimer(20 * time.Second) // le démarrage d'abord
	defer attente.Stop()
	for n := 0; ; {
		force, tous := false, true
		select {
		case <-ctx.Done():
			return
		case <-attente.C:
		case <-t.C:
			n = (n + 1) % int(rythme/rythmeVu)
			tous = n == 0
		case <-p.canal():
			force = true
		}
		if tous {
			if err := p.Synchroniser(ctx); err != nil && ctx.Err() == nil {
				p.Journal.Warn("messagerie : serveurs", "erreur", err)
			}
		}
		if tous && p.eteint.Load() { // la durée de conservation tient toujours
			for _, s := range p.Tous() {
				if err := s.purgerSeul(ctx, heuresure.Maintenant()); err != nil && ctx.Err() == nil {
					s.Journal.Warn("messagerie : messages trop vieux", "erreur", err)
				}
			}
		}
		for _, s := range p.Liste() {
			if !tous && !s.regarde(heuresure.Maintenant()) {
				continue
			}
			if !s.enCours.CompareAndSwap(false, true) {
				continue
			}
			p.encore.Go(func() {
				defer s.enCours.Store(false)
				defer gardien.Rattraper("messagerie")
				if err := s.Tour(ctx, heuresure.Maintenant(), force); err != nil && ctx.Err() == nil && s.vie.Err() == nil {
					s.Journal.Warn("messagerie", "erreur", err)
				}
			})
		}
	}
}

// Tour : tous les serveurs, et attend la fin (essais, démonstration).
func (p *Parc) Tour(ctx context.Context, t time.Time, force bool) error {
	errs := p.Synchroniser(ctx)
	for _, s := range p.Liste() {
		errs = errors.Join(errs, s.Tour(ctx, t, force))
	}
	return errs
}

// Fermer les bases, à l'arrêt.
func (p *Parc) Fermer() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	var errs error
	for _, s := range p.suivis {
		errs = errors.Join(errs, s.DB.Close())
	}
	p.suivis = nil
	return errs
}

// ClesDKIM : domaines des serveurs, pour la vérification du DNS (une autre
// fonction : les derniers connus servent encore quand celle-ci est éteinte).
func (p *Parc) ClesDKIM() map[string]CleDKIM {
	out := map[string]CleDKIM{}
	for _, s := range p.Tous() {
		for d, k := range s.Etat().Domaines {
			if avant, vu := out[d]; !vu || avant.Publique == "" {
				out[d] = k
			}
		}
	}
	return out
}

// Essayer : réglage saisi, avant de l'enregistrer.
func (p *Parc) Essayer(ctx context.Context, r Reglage, cle string) (version string, err error) {
	if r.Genre == Stalwart {
		return NouveauJMAP(r.Adresse, cle, p.HTTP).Version(ctx)
	}
	return NouveauClient(r.Adresse, cle, p.HTTP).Version(ctx)
}
