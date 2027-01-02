// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"html"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/tsdb"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/auth"
	"mirador-stack/internal/server/taches"
	"mirador-stack/internal/server/traficweb"
)

// Gros parc (SPEC § 625) : la fiche d'une machine ne lit que les tâches de
// cette machine, avec leur historique ; les autres ne sont ni relevées ni
// relues dans la base.
func TestFicheMachineSesTachesSeulement(t *testing.T) {
	b, serie := bancMesures(t, "web1", "web2")
	m := b.h.maintenant()
	fin := m.Add(-2 * time.Hour)
	for _, machine := range []string{"web1", "web2"} {
		for _, nom := range []string{"menage.timer", "rapport.timer"} {
			serie(float64(fin.Unix()), "__name__", "mirador_tache_fin_timestamp_seconds", "instance", machine, "source", "systemd", "tache", nom)
			serie(0, "__name__", "mirador_tache_code", "instance", machine, "source", "systemd", "tache", nom)
			for j := range 4 {
				b.executer(t, `INSERT INTO taches_executions(cle, fin, debut, code) VALUES (?, ?, 0, 0)`, taches.CleAgent(machine, "systemd", nom), fin.Add(-time.Duration(j)*24*time.Hour).Unix())
			}
		}
		if err := taches.Suivre(t.Context(), b.db, taches.Tache{Source: "systemd", Machine: machine, Nom: "menage.timer", Periode: 24 * time.Hour, Marge: time.Hour, Gravite: "warning"}, m.Add(-48*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	q := &req{r: httptest.NewRequest("GET", "/machines/web1", nil), t: m, l: i18n.FR}
	d := b.c.tachesMachine(q, "web1")
	if d == nil || len(d.Suivies) != 1 || len(d.Detectees) != 1 || len(d.Suivies[0].Frise) == 0 || len(d.Detectees[0].Frise) == 0 {
		t.Fatalf("tâches de web1 : %+v", d)
	}
	for k := range d.det {
		if d.det[k].Machine != "web1" {
			t.Errorf("relevé lu pour rien : %s", k)
		}
	}
	if len(d.hist) != 2 || len(d.hist["web1|systemd|menage.timer"]) != 4 {
		t.Errorf("historique lu : %d tâches, 2 attendues (%v)", len(d.hist), d.hist)
	}
	// Tout le parc : suivie et détectée à la fois, comptée une fois.
	if d := b.c.donneesTaches(q, ""); len(d.Suivies) != 2 || len(d.Detectees) != 2 || len(d.hist["web2|systemd|menage.timer"]) != 4 {
		t.Errorf("parc : %d suivies, %d détectées", len(d.Suivies), len(d.Detectees))
	}
}

// Plus de 2 000 conteneurs : leurs courbes, leurs noms dans la page
// Applications, leurs liens de dépendance et la recherche restent là.
func TestPlusDe2000Conteneurs(t *testing.T) {
	b, _ := bancMesures(t, "web1")
	m := b.h.maintenant()
	app := b.mesures.(*tsdb.DB).Appender(t.Context())
	ajout := func(v float64, quand time.Time, nom, conteneur string) {
		t.Helper()
		if _, err := app.Append(0, labels.FromStrings("__name__", nom, "instance", "web1", "name", conteneur, "project", "site"), quand.UnixMilli(), v); err != nil {
			t.Fatal(err)
		}
	}
	const nb = alertes.LecteurSeriesMax + 1
	for n := range nb {
		nom := "app" + strconv.Itoa(n)
		ajout(1, m.Add(-time.Minute), "node_docker_container_running", nom)
		// Une heure de processeur : deux points au moins par courbe.
		for i := range 11 {
			ajout(float64(i), m.Add(time.Duration(i-11)*5*time.Minute), "node_docker_container_cpu_seconds_total", nom)
		}
	}
	if err := app.Commit(); err != nil {
		t.Fatal(err)
	}
	if n := len(b.c.etincellesConteneurs(t.Context(), m)); n != nb {
		t.Errorf("courbes : %d, %d attendues", n, nb)
	}
	if n := len(b.c.conteneursConnus(t.Context(), m)); n != nb {
		t.Errorf("page Applications : %d conteneurs, %d attendus", n, nb)
	}
	q := &req{r: httptest.NewRequest("GET", "/network-map", nil), t: m, l: i18n.FR}
	if n := len(b.c.lireParcLie(t.Context(), q).conteneurs["web1"]); n != nb {
		t.Errorf("dépendances : %d conteneurs, %d attendus", n, nb)
	}
}

// Dernier export et dernier dossier de reprise : lus dans leur petit index,
// pas dans tout le journal d'audit.
func TestDernierAuditParIndex(t *testing.T) {
	b := nouveauBanc(t)
	b.executer(t, `INSERT INTO audit(le, qui, action) VALUES (10, 'a', ?), (20, 'a', ?), (30, 'a', 'connexion'), (15, 'a', ?)`, actionExport, actionExport, actionReprise)
	for action, attendu := range map[string]int64{actionExport: 20, actionReprise: 15, "jamais": 0} {
		if le := b.c.dernierAudit(t.Context(), action); le != attendu {
			t.Errorf("%s : %d, %d attendu", action, le, attendu)
		}
		if action == "jamais" {
			continue
		}
		var x int
		var plan string
		if err := b.db.QueryRow("EXPLAIN QUERY PLAN "+sqlDernierAudit, action).Scan(&x, &x, &x, &plan); err != nil || !strings.Contains(plan, "audit_dernier") {
			t.Errorf("%s : %s (%v)", action, plan, err)
		}
	}
}

// Auteurs du journal d'audit : gardés, avec les nouveaux dès la page suivante
// et sans relire ce qui l'a déjà été ; refaits au bout d'un jour.
func TestValeursVues(t *testing.T) {
	b := nouveauBanc(t)
	const requete = `SELECT qui, MAX(id) FROM audit WHERE id > ? GROUP BY qui`
	b.executer(t, `DELETE FROM audit`)
	b.executer(t, `INSERT INTO audit(id, le, qui, action) VALUES (1, 1, 'zoe', 'x'), (2, 1, 'alice', 'x')`)
	var v valeursVues
	m := b.h.maintenant()
	verifier := func(quoi string, t0 time.Time, attendu ...string) {
		t.Helper()
		if l := v.lire(t.Context(), b.db, requete, 3, t0); !slices.Equal(l, attendu) {
			t.Errorf("%s : %v, %v attendu", quoi, l, attendu)
		}
	}
	verifier("première lecture", m, "alice", "zoe")
	// Ligne déjà lue changée à la main : pas relue ; nouvelle ligne : lue.
	b.executer(t, `UPDATE audit SET qui = 'bob' WHERE id = 1`)
	b.executer(t, `INSERT INTO audit(id, le, qui, action) VALUES (3, 1, 'carl', 'x')`)
	verifier("lignes ajoutées", m, "alice", "carl", "zoe")
	passe, annuler := context.WithCancel(t.Context())
	annuler()
	if l := v.lire(passe, b.db, requete, 3, m.Add(25*time.Hour)); len(l) != 3 {
		t.Errorf("lecture ratée : %v", l)
	}
	verifier("un jour plus tard", m.Add(25*time.Hour), "alice", "bob", "carl")
}

// Page État de mirador : les tailles ne demandent rien à la base (sa seule
// connexion est prise ici), elle comptait tout le journal d'audit.
func TestTaillesSansLireLaBase(t *testing.T) {
	b := nouveauBanc(t)
	b.executer(t, `INSERT INTO audit(le, qui, action) VALUES (10, 'a', 'x')`)
	cx, err := b.db.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	fini := make(chan EtatStockage, 1)
	go func() { fini <- b.c.taillesStockage(b.h.maintenant()) }()
	select {
	case e := <-fini:
		if e.AuditLignes != 0 {
			t.Errorf("audit compté : %d", e.AuditLignes)
		}
	case <-time.After(5 * time.Second):
		t.Error("la base est lue")
	}
	_ = cx.Close()
	if e := b.c.etatStockage(b.h.maintenant()); e.AuditLignes == 0 || e.AuditOctets == 0 || e.PlusAncienAudit.IsZero() {
		t.Errorf("page Conservation : %+v", e)
	}
}

// Journal d'une machine : même expression que l'index « alertes_machine ».
func TestEvenementsMachineParIndex(t *testing.T) {
	b := nouveauBanc(t)
	var x int
	var plan string
	if err := b.db.QueryRow(`EXPLAIN QUERY PLAN SELECT id FROM alertes WHERE active_le > 0 AND (active_le BETWEEN 1 AND 2 OR fin BETWEEN 1 AND 2) AND `+
		alertes.ExprMachine+` = ?`, "web1").Scan(&x, &x, &x, &plan); err != nil || !strings.Contains(plan, "alertes_machine") {
		t.Errorf("%s (%v)", plan, err)
	}
}

// Classements de 7 et 30 jours : gardés quelques minutes, sans mélanger les
// filtres ni les comptes, oubliés dès que l'historique est effacé ou masqué.
func TestClassementsTWGardes(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "vps", "web1")
	jour := b.h.maintenant().Truncate(24 * time.Hour)
	for m, nom := range map[int]string{1: "/a", 2: "/b"} {
		b.executer(t, `INSERT INTO trafic_web_heure_site(machine_id, heure, site, serveur, requetes) VALUES (?, ?, 'exemple.fr', 'nginx', 5)`, m, jour.Unix())
		b.executer(t, `INSERT INTO trafic_web_jour(machine_id, jour, site, serveur, liste, nom, n) VALUES (?, ?, 'exemple.fr', 'nginx', 0, ?, 5)`, m, jour.Unix(), nom)
	}
	k := &b.c.classementsTW
	nb := func(ctx context.Context, f traficweb.FiltreHeures) int {
		t.Helper()
		c, err := k.lire(ctx, b.db, jour, jour.Add(time.Hour), f, 10)
		if err != nil {
			t.Fatal(err)
		}
		return len(c.Listes[traficweb.ListeChemins])
	}
	tout, une := traficweb.FiltreHeures{}, traficweb.FiltreHeures{Machine: 1}
	if nb(t.Context(), tout) != 2 || nb(t.Context(), une) != 1 || nb(t.Context(), traficweb.FiltreHeures{Site: "1"}) != 0 {
		t.Error("filtres mélangés")
	}
	b.executer(t, `DELETE FROM trafic_web_jour`)
	if nb(t.Context(), tout) != 2 || nb(t.Context(), une) != 1 {
		t.Error("relu à chaque ouverture")
	}
	if nb(avecPerimetre(t.Context(), nouveauPerimetre(auth.Perimetre{Sorte: "site", Valeurs: []string{"site-1"}}, nil, nil)), tout) != 0 {
		t.Error("résultat d'un compte servi à un autre")
	}
	k.oublier()
	if nb(t.Context(), tout) != 0 {
		t.Error("données effacées encore montrées")
	}
	for n := range 3 * classementsTWMax { // adresses tapées au hasard : mémoire bornée
		nb(t.Context(), traficweb.FiltreHeures{Site: strconv.Itoa(n)})
	}
	if len(k.tout) > classementsTWMax {
		t.Errorf("%d résultats gardés", len(k.tout))
	}
}

// Courbe trop longue à calculer : la page ne l'attend qu'une fois, puis la
// laisse au navigateur ; les autres arrivent toujours avec la page.
func TestCourbesTardives(t *testing.T) {
	b := nouveauBanc(t)
	parcLinux(b, t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	const page = "/dashboards/serveurs-linux?instance=web1&periode=6h"
	_, corps, _ := b.get(cl, page)
	avant := reCourbeDansPage.FindAllStringSubmatch(corps, -1)
	if len(avant) < 2 {
		t.Fatalf("%d courbes dans la page", len(avant))
	}
	courbe := html.UnescapeString(avant[0][1])
	b.c.courbesTardives.noter(courbe, b.h.maintenant())
	if _, corps, _ = b.get(cl, page); strings.Contains(corps, `data-courbe="`+avant[0][1]+`" data-json=`) || !strings.Contains(corps, `data-courbe="`+avant[1][1]+`" data-json=`) {
		t.Error("courbe tardive encore attendue, ou les autres avec elle")
	}
	if b.c.courbesTardives.tardive(courbe, b.h.maintenant().Add(dureeCourbeTardive)) {
		t.Error("jamais réessayée")
	}
	for n := range 3 * courbesTardivesMax {
		b.c.courbesTardives.noter(strconv.Itoa(n), b.h.maintenant())
	}
	if n := len(b.c.courbesTardives.jusqua); n > courbesTardivesMax {
		t.Errorf("%d courbes retenues", n)
	}
}
