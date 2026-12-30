// SPDX-License-Identifier: GPL-3.0-or-later

// Package gardien : une erreur imprévue (« panic ») dans une tâche de fond
// n'arrête plus tout le serveur (SPEC § 552).
//
// Sans lui, une seule réponse mal lue (CrowdSec, un registre, un mail…)
// arrête le programme entier : collecte, alertes et interface comprises.
// Avec lui, la tâche fautive est notée, puis relancée seule ; les autres ne
// voient rien.
//
// Ce qu'il ne rattrape pas :
//   - les tâches essentielles (réception, alertes, envois) et les moteurs de
//     stockage : relancés sur place, ils pourraient garder un verrou fermé ou
//     un état à moitié écrit, et ne plus rien faire sans que ça se voie. Le
//     serveur s'arrête et Docker le relance de zéro, en une seconde ;
//   - les erreurs que Go refuse de rattraper (« fatal error »).
//
// Dans ces deux cas, le paquet marche garde la cause et prévient au retour.
package gardien

import (
	"context"
	"fmt"
	"log/slog"
	"runtime"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"
)

// Attentes avant chaque relance d'une tâche ; la dernière sert ensuite à
// toutes les suivantes. Une tâche tranquille pendant oubli repart au début.
var attentes = []time.Duration{time.Second, 10 * time.Second, time.Minute, 5 * time.Minute, 15 * time.Minute}

const (
	oubli          = time.Hour
	incidentsMax   = 50        // gardés en mémoire
	taillePile     = 8 << 10   // trace écrite dans le journal
	silenceMessage = time.Hour // un message par tâche et par heure
	tachesMax      = 200       // messages suivis (borne mémoire)
)

// Incident : une erreur imprévue rattrapée.
type Incident struct {
	Le    time.Time
	Tache string
	// Erreur : texte de Go (« index out of range [3] with length 3 »). Pour
	// une erreur d'un autre genre, seulement son type : son texte pourrait
	// contenir une donnée lue (adresse, contenu d'un mail…).
	Erreur string
}

// Gardien : garde les incidents et prévient.
type Gardien struct {
	Journal *slog.Logger
	// Prevenir : message à l'administrateur (nil : aucun). Appelé à part,
	// une fois par tâche et par heure au plus.
	Prevenir func(Incident)

	mu        sync.Mutex
	incidents []Incident
	total     int
	prevenu   map[string]time.Time
	attendre  func(context.Context, time.Duration) bool // essais
	heure     func() time.Time                          // essais
}

// courant : gardien du serveur en marche, pour Rattraper.
var courant atomic.Pointer[Gardien]

// Installer : g reçoit les erreurs vues par Rattraper dans tout le programme.
func (g *Gardien) Installer() { courant.Store(g) }

// Courant : gardien installé, nil sinon.
func Courant() *Gardien { return courant.Load() }

func (g *Gardien) maintenant() time.Time {
	if g.heure != nil {
		return g.heure()
	}
	return time.Now()
}

func (g *Gardien) dormir(ctx context.Context, d time.Duration) bool {
	if g.attendre != nil {
		return g.attendre(ctx, d)
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// Tourner lance f et attend sa fin. Si f échoue sur une erreur imprévue, elle
// est relancée après une pause de plus en plus longue, tant que ctx vit ; une
// tâche essentielle, elle, arrête le serveur (voir en haut du fichier).
func (g *Gardien) Tourner(ctx context.Context, tache string, essentielle bool, f func(context.Context)) {
	if essentielle {
		f(ctx)
		return
	}
	rang := 0
	var derniere time.Time
	for {
		if !g.essayer(ctx, tache, f) || ctx.Err() != nil {
			return // fin normale, ou arrêt du serveur
		}
		t := g.maintenant()
		if !derniere.IsZero() && t.Sub(derniere) > oubli {
			rang = 0
		}
		derniere = t
		if !g.dormir(ctx, attentes[min(rang, len(attentes)-1)]) {
			return
		}
		rang++
	}
}

// essayer : un passage de f ; vrai si f s'est arrêtée sur une erreur.
func (g *Gardien) essayer(ctx context.Context, tache string, f func(context.Context)) (rate bool) {
	defer func() {
		if p := recover(); p != nil {
			rate = true
			g.noter(tache, p, debug.Stack())
		}
	}()
	f(ctx)
	return false
}

// texteErreur : ce qui peut être montré (voir Incident.Erreur).
func texteErreur(p any) string {
	if e, ok := p.(runtime.Error); ok {
		return borner(e.Error(), 200)
	}
	return fmt.Sprintf("erreur de type %T", p)
}

func borner(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

func (g *Gardien) noter(tache string, p any, pile []byte) {
	i := Incident{Le: g.maintenant(), Tache: tache, Erreur: texteErreur(p)}
	if g.Journal != nil {
		// Le journal du serveur garde tout, comme avant (la trace de Go
		// écrite à l'arrêt) : c'est lui qui sert à corriger.
		g.Journal.Error("erreur imprévue rattrapée : la tâche est relancée seule", "tache", tache,
			"erreur", borner(fmt.Sprint(p), 500), "trace", string(pile[:min(len(pile), taillePile)]))
	}
	g.mu.Lock()
	g.total++
	g.incidents = append(g.incidents, i)
	if n := len(g.incidents) - incidentsMax; n > 0 {
		g.incidents = append([]Incident(nil), g.incidents[n:]...)
	}
	if g.prevenu == nil || len(g.prevenu) >= tachesMax {
		g.prevenu = map[string]time.Time{}
	}
	le, deja := g.prevenu[tache]
	dire := g.Prevenir != nil && (!deja || i.Le.Sub(le) >= silenceMessage)
	if dire {
		g.prevenu[tache] = i.Le
	}
	g.mu.Unlock()
	if dire {
		go func() {
			// L'envoi lui-même peut être en cause : jamais de boucle.
			defer func() { _ = recover() }()
			g.Prevenir(i)
		}()
	}
}

// Etat : incidents (le plus récent d'abord) et nombre depuis le démarrage.
func (g *Gardien) Etat() (incidents []Incident, total int) {
	if g == nil {
		return nil, 0
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	incidents = make([]Incident, 0, len(g.incidents))
	for n := len(g.incidents) - 1; n >= 0; n-- {
		incidents = append(incidents, g.incidents[n])
	}
	return incidents, g.total
}

// Rattraper : pour un travail lancé à part (« go func ») par une tâche ou une
// page. S'écrit en premier : « defer gardien.Rattraper("crowdsec") ». Le
// travail est perdu, le serveur continue.
func Rattraper(tache string) {
	if p := recover(); p != nil {
		signaler(tache, p)
	}
}

// RattraperErreur : comme Rattraper, et le dit dans *err.
func RattraperErreur(tache string, err *error) {
	if p := recover(); p != nil {
		signaler(tache, p)
		*err = fmt.Errorf("erreur imprévue (%s)", texteErreur(p))
	}
}

func signaler(tache string, p any) {
	g := courant.Load()
	if g == nil {
		g = &Gardien{Journal: slog.Default()}
	}
	g.noter(tache, p, debug.Stack())
}
