// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
)

// regleAgentMuet : expression d'AgentMuet (1re partie) : lit 24 h
// d'historique. C'est elle qui gardait ouvertes les alertes d'une machine
// supprimée ou de l'ancien nom d'une machine renommée (retour du 08/12).
const regleAgentMuet = `min by (instance) (lag(node_uname_info[1d])) > 60`

// listeMachines : liste modifiable pendant le test.
type listeMachines struct {
	mu   sync.Mutex
	noms map[string]bool
	err  error
}

func (l *listeMachines) lire(context.Context) (map[string]bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.err != nil {
		return nil, l.err
	}
	c := map[string]bool{}
	for k, v := range l.noms {
		c[k] = v
	}
	return c, nil
}

func (l *listeMachines) retirer(nom string) {
	l.mu.Lock()
	delete(l.noms, nom)
	l.mu.Unlock()
}

// parcAgentMuet : règle AgentMuet et trois machines muettes depuis t0+3 min.
func parcAgentMuet(t *testing.T) (context.Context, *Options, time.Time) {
	t.Helper()
	ctx := context.Background()
	db := baseTest(t)
	donnees := tsdbTest(t)
	t0 := time.Now().Truncate(time.Minute).Add(-2 * time.Hour)
	if _, err := Enregistrer(ctx, db, []Regle{{Nom: "AgentMuet", Expr: regleAgentMuet,
		Pour: Duree(time.Minute), Garder: Duree(10 * time.Minute), Gravite: Critique, Active: true}}, "test", t0); err != nil {
		t.Fatal(err)
	}
	for _, nom := range []string{"pc", "supprimee", "ancien"} {
		ecrirePoints(t, donnees, labels.FromStrings("__name__", "node_uname_info", "instance", nom),
			t0, t0.Add(3*time.Minute), 30*time.Second, func(time.Time) float64 { return 1 })
	}
	return ctx, &Options{DB: db, Donnees: donnees}, t0
}

func instances(as []Alerte) map[string]bool {
	out := map[string]bool{}
	for _, a := range as {
		out[a.Etiquettes.Get("instance")] = true
	}
	return out
}

// Retour du 08/12 : machine supprimée et machine renommée (« ancien » →
// « nouveau ») : leurs alertes AgentMuet se ferment tout de suite et ne
// reviennent pas, alors que node_uname_info reste lisible 24 h. « pc »,
// vraie panne, reste en alerte.
func TestMachineSupprimeeOuRenommeeAlerteFermee(t *testing.T) {
	ctx, opt, t0 := parcAgentMuet(t)
	parc := &listeMachines{noms: map[string]bool{"pc": true, "supprimee": true, "ancien": true}}
	rec := &recepteurTest{}
	opt.Recepteur, opt.Machines = rec, parc.lire
	m, err := Nouveau(ctx, *opt)
	if err != nil {
		t.Fatal(err)
	}
	m.debut = t0.Add(-time.Hour)
	m.EvaluerTout(ctx, t0.Add(10*time.Minute))
	m.EvaluerTout(ctx, t0.Add(12*time.Minute))
	if evs := rec.vider(); len(evs) != 3 {
		t.Fatalf("3 débuts attendus : %v", evs)
	}

	// Suppression et renommage : fin tout de suite (malgré « garder »).
	parc.retirer("supprimee")
	parc.retirer("ancien")
	parc.mu.Lock()
	parc.noms["nouveau"] = true
	parc.mu.Unlock()
	m.MachinesChangees(ctx)
	evs := rec.vider()
	if len(evs) != 2 || evs[0].Type != "fin" || evs[1].Type != "fin" {
		t.Fatalf("2 fins attendues : %v", evs)
	}
	if ec := instances(m.EnCours()); len(ec) != 1 || !ec["pc"] {
		t.Fatalf("seule pc doit rester : %v", ec)
	}
	// Plusieurs heures plus tard : la série reste lisible (lag sur 24 h)
	// mais les alertes ne reviennent pas.
	m.EvaluerTout(ctx, t0.Add(time.Hour))
	m.EvaluerTout(ctx, t0.Add(time.Hour+2*time.Minute))
	if evs := rec.vider(); len(evs) != 0 || len(m.EnCours()) != 1 {
		t.Fatalf("les alertes ne doivent pas revenir : %v, %v", evs, m.EnCours())
	}
	// En base : résolues.
	h, err := Historique(ctx, opt.DB, 10)
	if err != nil {
		t.Fatal(err)
	}
	resolues := map[string]bool{}
	for _, a := range h {
		if a.Etat == Resolue {
			resolues[a.Etiquettes.Get("instance")] = true
		}
	}
	if !resolues["supprimee"] || !resolues["ancien"] {
		t.Fatalf("non résolues en base : %v", h)
	}
}

// Cas de l'utilisateur : alertes ouvertes hier soir, serveur mis à jour
// (redémarré) ensuite. Les alertes relues de la base se ferment à la
// première évaluation.
func TestMachineSupprimeeAlerteFermeeApresRedemarrage(t *testing.T) {
	ctx, opt, t0 := parcAgentMuet(t)
	rec := &recepteurTest{}
	opt.Recepteur = rec // ancienne version : pas de liste des machines
	avant, err := Nouveau(ctx, *opt)
	if err != nil {
		t.Fatal(err)
	}
	avant.debut = t0.Add(-time.Hour)
	avant.EvaluerTout(ctx, t0.Add(10*time.Minute))
	avant.EvaluerTout(ctx, t0.Add(12*time.Minute))
	// Ancien comportement (le défaut) : toujours ouvertes 1 h après.
	avant.EvaluerTout(ctx, t0.Add(time.Hour))
	if n := len(avant.EnCours()); n != 3 {
		t.Fatalf("3 alertes attendues avant la correction : %d", n)
	}
	rec.vider()

	parc := &listeMachines{noms: map[string]bool{"pc": true, "nouveau": true}}
	opt.Machines = parc.lire
	apres, err := Nouveau(ctx, *opt)
	if err != nil {
		t.Fatal(err)
	}
	apres.debut = t0.Add(-time.Hour)
	apres.EvaluerTout(ctx, t0.Add(time.Hour+time.Minute))
	if ec := instances(apres.EnCours()); len(ec) != 1 || !ec["pc"] {
		t.Fatalf("seule pc doit rester après redémarrage : %v", ec)
	}
	if evs := rec.vider(); len(evs) != 2 {
		t.Fatalf("2 fins attendues : %v", evs)
	}
}

// Liste des machines illisible : rien n'est fermé à tort.
func TestMachinesIllisiblesRienFerme(t *testing.T) {
	ctx, opt, t0 := parcAgentMuet(t)
	parc := &listeMachines{err: errors.New("base indisponible")}
	rec := &recepteurTest{}
	opt.Recepteur, opt.Machines = rec, parc.lire
	m, err := Nouveau(ctx, *opt)
	if err != nil {
		t.Fatal(err)
	}
	m.debut = t0.Add(-time.Hour)
	m.EvaluerTout(ctx, t0.Add(10*time.Minute))
	m.EvaluerTout(ctx, t0.Add(12*time.Minute))
	m.MachinesChangees(ctx)
	if n := len(m.EnCours()); n != 3 {
		t.Fatalf("les 3 alertes doivent rester : %d", n)
	}
}

// Alerte sans étiquette « instance » (ex. ApplicationEnPanne) : jamais
// fermée par le tri des machines.
func TestMachinesSansInstanceGardee(t *testing.T) {
	ctx := context.Background()
	db := baseTest(t)
	donnees := tsdbTest(t)
	t0 := time.Now().Truncate(time.Minute).Add(-time.Hour)
	if _, err := Enregistrer(ctx, db, []Regle{{Nom: "ApplicationEnPanne", Expr: `max by (service) (mirador_service_etat) == 2`,
		Gravite: Critique, Active: true}}, "test", t0); err != nil {
		t.Fatal(err)
	}
	ecrirePoints(t, donnees, labels.FromStrings("__name__", "mirador_service_etat", "instance", "mirador-server", "service", "web"),
		t0, t0.Add(2*time.Minute), 30*time.Second, func(time.Time) float64 { return 2 })
	rec := &recepteurTest{}
	m, err := Nouveau(ctx, Options{DB: db, Donnees: donnees, Recepteur: rec,
		Machines: func(context.Context) (map[string]bool, error) { return map[string]bool{}, nil }})
	if err != nil {
		t.Fatal(err)
	}
	m.debut = t0.Add(-time.Hour)
	m.EvaluerTout(ctx, t0.Add(time.Minute))
	m.MachinesChangees(ctx)
	if len(m.EnCours()) != 1 {
		t.Fatalf("l'alerte sans instance doit rester : %v", m.EnCours())
	}
}

// Noms sortis du parc (SPEC § 160) : notés pour l'interface ; une machine
// nouvelle n'y est jamais, une machine recréée en sort.
func TestMachinesParties(t *testing.T) {
	ctx := context.Background()
	parc := &listeMachines{noms: map[string]bool{"pc": true, "vieux": true}}
	m, err := Nouveau(ctx, Options{DB: baseTest(t), Donnees: tsdbTest(t), Recepteur: &recepteurTest{}, Machines: parc.lire})
	if err != nil {
		t.Fatal(err)
	}
	m.MachinesChangees(ctx)
	if p := m.MachinesParties(); len(p) != 0 {
		t.Fatalf("rien de parti au départ : %v", p)
	}
	parc.mu.Lock()
	parc.noms = map[string]bool{"pc": true, "nouveau": true}
	parc.mu.Unlock()
	m.MachinesChangees(ctx)
	if p := m.MachinesParties(); len(p) != 1 || !p["vieux"] {
		t.Fatalf("seul « vieux » est parti : %v", p)
	}
	parc.mu.Lock()
	parc.noms = map[string]bool{"pc": true, "nouveau": true, "vieux": true}
	parc.mu.Unlock()
	m.MachinesChangees(ctx)
	if p := m.MachinesParties(); len(p) != 0 {
		t.Fatalf("« vieux » recréé n'est plus parti : %v", p)
	}
}

// Interface figée en 0.6.48 : le moteur garde son verrou en attendant la
// base (ecrire), et l'interface lit la liste du parc au milieu de ses
// lectures de métriques, parfois base occupée. La lecture ne doit jamais
// attendre le verrou du moteur.
func TestMachinesDuParcSansVerrou(t *testing.T) {
	ctx := context.Background()
	parc := &listeMachines{noms: map[string]bool{"pc": true}}
	m, err := Nouveau(ctx, Options{DB: baseTest(t), Donnees: tsdbTest(t), Recepteur: &recepteurTest{}, Machines: parc.lire})
	if err != nil {
		t.Fatal(err)
	}
	m.MachinesChangees(ctx)
	m.mu.Lock() // comme ecrire, bloqué sur la base
	defer m.mu.Unlock()
	fini := make(chan map[string]bool, 1)
	go func() {
		_ = m.MachinesParties()
		fini <- m.MachinesDuParc()
	}()
	select {
	case noms := <-fini:
		if !noms["pc"] {
			t.Fatalf("liste du parc : %v", noms)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("MachinesDuParc attend le verrou du moteur (blocage de l'interface)")
	}
}
