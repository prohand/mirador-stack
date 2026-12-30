// SPDX-License-Identifier: GPL-3.0-or-later

// Package checks : contrôles demandés par les modèles de surveillance
// (SPEC.md § 24.10). Que des mesures en lecture : une requête GET, une
// connexion TCP ouverte puis fermée, une résolution DNS, un écho ICMP, la
// lecture de /proc et de dates de fichiers. Jamais de commande.
//
// Les checks tournent à part, en tâche de fond (toutes les 60 s, dossiers
// toutes les 15 min), au plus 8 à la fois, chacun avec son délai (10 s par
// défaut, 30 s au plus) : un site lent ne retarde pas la collecte. Le
// collecteur renvoie les derniers résultats à chaque passage.
//
// Le délai est tenu même quand le système ne rend pas la main (revue du
// 25/12) : la lecture d'un partage NFS dont le serveur est mort peut rester
// bloquée sans fin. Un tel check est en échec, ne retient pas les autres, et
// n'est pas relancé tant que sa lecture n'est pas revenue : une seule
// lecture bloquée par check, jamais plus.
package checks

import (
	"context"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/agent/metrics"
	"mirador-stack/internal/gardien"
)

// Résultat d'un check.
type resultat struct {
	ok     bool
	duree  time.Duration
	valeur map[string]float64 // mesures propres au type (code, âge, taille…)
	le     time.Time
}

// Moteur : fait les checks et garde leurs résultats.
type Moteur struct {
	checks []config.Check // tels que reçus (étiquettes des mesures)
	proc   string         // racine de /proc (tests)
	opt    Options
	ref    refus // adresses refusées aux checks http et tcp (reseau.go)

	// Liste effective (garde du « contient », contient.go), lue et changée
	// seulement par la tâche de fond : eff[i] est fait si actifs[i] ;
	// revoir : heure où un changement mis de côté pourra être accepté.
	eff    []config.Check
	actifs []bool
	revoir time.Time

	lance atomic.Bool // tâche de fond déjà lancée (Tourner)
	mu    sync.Mutex
	res   map[int]resultat
	// bloques : checks dont la lecture n'est pas (encore) revenue ; pas
	// relancés tant qu'ils y sont. Vide entre deux passages, sauf partage
	// réseau mort.
	bloques map[int]bool

	// Remplaçables dans les tests.
	periode, periodeDossier time.Duration
	grace                   time.Duration // attente d'un check après son délai
	maintenant              func() time.Time
	faire                   func(ctx context.Context, c config.Check) resultat
}

// paralleles : checks en même temps au plus.
const paralleles = 8

const (
	// graceCheck : temps laissé à un check, après son délai, pour rendre ce
	// qu'il a déjà mesuré (dossier parcouru en partie, durée d'un site lent).
	graceCheck = time.Second
	// margeResultat : un résultat plus vieux que deux périodes et cette
	// marge n'est plus envoyé : il serait pris pour une mesure récente. La
	// marge couvre un passage de 50 checks lents (30 s chacun, 8 à la fois).
	margeResultat = 5 * time.Minute
)

// Nouveau prépare le moteur sans réglage local (tests, configuration
// locale seule) : « contient » permis, sans délai entre deux changements.
func Nouveau(checks []config.Check, proc string) *Moteur {
	return NouveauAvec(checks, proc, Options{})
}

// NouveauAvec prépare le moteur avec les réglages locaux de l'agent (rien
// ne tourne avant le premier passage du collecteur).
func NouveauAvec(checks []config.Check, proc string, o Options) *Moteur {
	checks, ecartes := faisables(checks, runtime.GOOS)
	if len(ecartes) > 0 && o.Journal != nil {
		o.Journal.Warn("checks que l'agent ne sait pas faire sur ce système : ignorés", "types", ecartes)
	}
	m := &Moteur{checks: checks, proc: proc, opt: o, ref: nouveauRefus(o.Docker), res: map[int]resultat{},
		bloques: map[int]bool{}, periode: time.Minute, periodeDossier: 15 * time.Minute, grace: graceCheck, maintenant: time.Now}
	m.faire = m.executer
	m.appliquerContient(time.Now())
	return m
}

// faisables : checks que ce système sait faire, et types écartés (Windows :
// pas de /proc ni de chemin « / », voir config.TypesCheckImpossibles). Un
// serveur récent ne les envoie pas ; un plus ancien si : sans ce tri,
// l'agent les rendait « en échec », donc une fausse alerte.
func faisables(l []config.Check, systeme string) (gardes []config.Check, ecartes []string) {
	impossibles := config.TypesCheckImpossibles(systeme)
	if len(impossibles) == 0 {
		return l, nil
	}
	for _, c := range l {
		switch {
		case !impossibles[c.Type]:
			gardes = append(gardes, c)
		case !slices.Contains(ecartes, c.Type):
			ecartes = append(ecartes, c.Type)
		}
	}
	return gardes, ecartes
}

func (m *Moteur) Nom() string { return "checks" }
func (m *Moteur) Lent() bool  { return false }

// Tourner : tâche de fond des checks, arrêtée avec le contexte de l'agent
// (lancée par agent.Tourner, comme les autres tâches de fond).
//
// Revue du 16/12, SPEC § 230 : la tâche était lancée par le premier
// Collecter avec context.Background(), donc jamais arrêtée. Sous Windows,
// le service relance l'agent dans le même processus : les anciens checks
// continuaient en double à chaque redémarrage (configuration reçue).
func (m *Moteur) Tourner(ctx context.Context) {
	if !m.lance.CompareAndSwap(false, true) {
		return // déjà lancée : une seule boucle par moteur
	}
	m.tourner(ctx)
}

// Collecter : derniers résultats (faits par la tâche de fond, Tourner).
func (m *Moteur) Collecter(b *metrics.Batch) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	maintenant := m.maintenant()
	for i, c := range m.checks {
		r, ok := m.res[i]
		if !ok || maintenant.Sub(r.le) > 2*m.periodeDe(c)+margeResultat {
			continue // pas encore fait, ou trop vieux pour être encore vrai
		}
		l := [4]metrics.Label{metrics.L("type", c.Type), metrics.L("nom", c.Nom), metrics.L("modele", c.Modele), metrics.L("cible", c.Cible)}
		b.Add("mirador_check_ok", bool01(r.ok), l[:]...)
		b.Add("mirador_check_duree_secondes", r.duree.Seconds(), l[:]...)
		for nom, v := range r.valeur {
			b.Add(nom, v, l[:]...)
		}
	}
	return nil
}

// tourner : passe sur tous les checks à leur rythme.
func (m *Moteur) tourner(ctx context.Context) {
	prochain := map[int]time.Time{}
	for {
		maintenant := m.maintenant()
		// Un « contient » mis de côté devient permis : liste revue.
		if !m.revoir.IsZero() && !maintenant.Before(m.revoir) {
			m.appliquerContient(maintenant)
		}
		var lot []int
		for i, c := range m.eff {
			if !m.actifs[i] || maintenant.Before(prochain[i]) {
				continue
			}
			prochain[i] = maintenant.Add(m.periodeDe(c))
			lot = append(lot, i)
		}
		m.passer(ctx, lot)
		// Dossier bloqué : revu toutes les minutes, pas tous les quarts
		// d'heure (le retour du partage est vu tout de suite).
		for _, i := range lot {
			if m.estBloque(i) {
				prochain[i] = maintenant.Add(m.periode)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(m.periode / 6):
		}
	}
}

// periodeDe : rythme d'un check.
func (m *Moteur) periodeDe(c config.Check) time.Duration {
	if c.Type == "dossier" {
		return m.periodeDossier
	}
	return m.periode
}

// passer : fait un lot de checks, 8 à la fois au plus.
func (m *Moteur) passer(ctx context.Context, lot []int) {
	sem := make(chan struct{}, paralleles)
	var wg sync.WaitGroup
	for _, i := range lot {
		sem <- struct{}{}
		wg.Add(1)
		go func(i int) {
			defer func() { <-sem; wg.Done() }()
			c := m.eff[i]
			r := m.faireDansDelai(ctx, i, c)
			r.le = m.maintenant()
			m.mu.Lock()
			m.res[i] = r
			m.mu.Unlock()
		}(i)
	}
	wg.Wait()
}

// faireDansDelai : un check, rendu au plus tard peu après son délai. Une
// lecture bloquée par le système (stat sur un NFS mort) ne connaît pas ctx :
// elle est laissée à part, le check est en échec (ok = 0, sans autre mesure :
// l'alerte sonne), et il n'est pas relancé avant qu'elle soit revenue.
func (m *Moteur) faireDansDelai(ctx context.Context, i int, c config.Check) resultat {
	delai := c.DelaiEffectif()
	m.mu.Lock()
	if m.bloques[i] {
		m.mu.Unlock()
		return resultat{duree: delai}
	}
	m.bloques[i] = true
	m.mu.Unlock()
	ctxC, fin := context.WithTimeout(ctx, delai)
	rendu := make(chan resultat, 1)
	go func() {
		defer fin()
		var r resultat // erreur imprévue : check en échec
		defer func() {
			m.mu.Lock()
			delete(m.bloques, i)
			m.mu.Unlock()
			rendu <- r
		}()
		defer gardien.Rattraper("check : " + c.Type)
		r = m.faire(ctxC, c)
	}()
	select {
	case r := <-rendu:
		return r
	case <-ctxC.Done():
	}
	t := time.NewTimer(m.grace)
	defer t.Stop()
	select {
	case r := <-rendu:
		return r
	case <-t.C:
	}
	if m.opt.Journal != nil && ctx.Err() == nil {
		m.opt.Journal.Warn("check bloqué (partage réseau injoignable ?) : en échec tant que la lecture n'est pas revenue",
			"type", c.Type, "cible", c.Cible)
	}
	return resultat{duree: delai}
}

// estBloque : la lecture de ce check n'est pas revenue.
func (m *Moteur) estBloque(i int) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.bloques[i]
}

// executer : un check selon son type.
func (m *Moteur) executer(ctx context.Context, c config.Check) resultat {
	debut := time.Now()
	var r resultat
	switch c.Type {
	case "http":
		r = checkHTTP(ctx, c, m.ref)
	case "tcp":
		r = checkTCP(ctx, c, m.ref)
	case "dns":
		r = checkDNS(ctx, c)
	case "ping":
		r = checkPing(ctx, c)
	case "processus":
		r = checkProcessus(m.proc, c)
	case "fichier":
		r = checkFichier(ctx, c, time.Now())
	case "dossier":
		r = checkDossier(ctx, c)
	}
	if r.duree == 0 {
		r.duree = time.Since(debut)
	}
	return r
}

func bool01(b bool) float64 {
	if b {
		return 1
	}
	return 0
}
