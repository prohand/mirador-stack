// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/tsdb"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/auth"
	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/stockage/journaux"
)

// Nom d'une machine supprimée qui resservait (SPEC § 316) : un compte limité
// ne voit que ce qui date d'après la suppression.
func TestNomReutilise(t *testing.T) {
	b := nouveauBanc(t)
	ctx := context.Background()
	db, err := tsdb.Open(t.TempDir(), nil, nil, tsdb.DefaultOptions(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m := b.h.maintenant()
	coupure := m.Add(-time.Hour)
	app := db.Appender(ctx)
	for i := 120; i >= 0; i -= 10 {
		if _, err := app.Append(0, labels.FromStrings("__name__", "node_load1", "instance", "web1"), m.Add(-time.Duration(i)*time.Minute).UnixMilli(), float64(i)); err != nil {
			t.Fatal(err)
		}
	}
	_ = app.Commit()
	b.c.lecteur = alertes.NouveauLecteur(avecNomsAnciens(db, b.c.anciensNoms, nil), nil)
	paris := auth.Perimetre{Sorte: auth.PerimetreSite, Valeurs: []string{"paris"}}
	p := nouveauPerimetre(paris, []flotte.InfoMachine{{Nom: "web1", Site: "paris", Statut: "approuvee"},
		{Nom: "demande", Site: "paris", Statut: "en_attente"}}, map[string]int64{"web1": coupure.UnixMilli()})
	limite := avecPerimetre(ctx, p)
	if p.voit("demande") {
		t.Error("demande en attente dans le périmètre")
	}
	// 13 points en tout, 7 depuis la coupure.
	for _, x := range []struct {
		ctx context.Context
		n   float64
		max float64
	}{{ctx, 13, 120}, {limite, 7, 60}} {
		for expr, attendu := range map[string]float64{"count_over_time(node_load1[3h])": x.n, "max_over_time(node_load1[3h])": x.max} {
			if es, err := b.c.instant(x.ctx, expr, m); err != nil || len(es) != 1 || es[0].Valeur != attendu {
				t.Errorf("%s : %v %v, attendu %v", expr, es, err, attendu)
			}
		}
	}
	// Alertes passées.
	for _, d := range []time.Time{coupure.Add(-time.Minute), coupure.Add(time.Minute)} {
		if _, err := b.db.Exec(`INSERT INTO alertes(regle, etiquettes, gravite, etat, debut, active_le, fin) VALUES ('r', '{"instance":"web1"}', 'info', 'resolue', ?, ?, ?)`,
			d.UnixMilli(), d.UnixMilli(), d.UnixMilli()+1); err != nil {
			t.Fatal(err)
		}
	}
	tous, _ := alertes.HistoriqueFiltre(ctx, b.db, alertes.Filtre{Machines: []string{"web1"}})
	vues, err := alertes.HistoriqueFiltre(ctx, b.db, alertes.Filtre{Machines: p.noms, Coupures: p.coupuresVues()})
	if err != nil || len(tous) != 2 || len(vues) != 1 || vues[0].Debut.Before(coupure) {
		t.Errorf("alertes : %d puis %v %v", len(tous), vues, err)
	}
	for _, a := range tous {
		if p.voitAlerte(&a) == a.Debut.Before(coupure) {
			t.Errorf("fiche de l'alerte du %s", a.Debut)
		}
	}
	// Repères des courbes et changements de la machine (SPEC § 435) : demandés
	// d'abord par un compte non limité, pour essayer aussi le cache.
	b.machinesApprouvees(t, "web1")
	for _, d := range []time.Time{coupure.Add(-time.Minute), coupure.Add(time.Minute)} {
		if err := Auditer(ctx, b.db, "web:admin", "machine_notes", "web1", "", "", "", d); err != nil {
			t.Fatal(err)
		}
	}
	for _, x := range []struct {
		ctx context.Context
		n   int
	}{{ctx, 2}, {limite, 1}} {
		an := b.c.annotationsMachine(x.ctx, "web1", m.Add(-3*time.Hour), m)
		if len(an.Alertes) != x.n || len(an.Evenements) != x.n {
			t.Errorf("repères : %d alertes et %d événements, attendu %d", len(an.Alertes), len(an.Evenements), x.n)
		}
		if l := b.c.lignesChangements(x.ctx, "web1", m.Add(-3*time.Hour), m, 50, i18n.FR); len(l) != x.n {
			t.Errorf("changements : %d, attendu %d", len(l), x.n)
		}
	}
	// Logs : même date.
	if r, ok := b.c.requetePerimetre(journaux.Requete{Champs: map[string]string{"host": "web1"}}, p); !ok || r.Depuis["web1"] != coupure.UnixMilli() {
		t.Errorf("logs : %v", r.Depuis)
	}
	if p.cle() == nouveauPerimetre(paris, []flotte.InfoMachine{{Nom: "web1", Site: "paris"}}, nil).cle() {
		t.Error("cache commun avant et après la suppression")
	}
}

// Suppression : le nom et les anciens noms sont datés. Flux en cours d'un
// compte limité : coupé dès que son périmètre change.
func TestFluxPerimetreChange(t *testing.T) {
	b := nouveauBanc(t)
	ctx := context.Background()
	adm, secret := b.premierAdmin("admin", mdpAdmin)
	b.machinesApprouvees(t, "web1", "web2")
	if _, err := b.db.Exec(`UPDATE machines SET site = 'paris'`); err != nil {
		t.Fatal(err)
	}
	cl, _ := b.compteAvec2FA(adm, secret, "lea", "lecture", "Mot2Passe-Lea!xyz")
	if _, err := b.db.Exec(`UPDATE utilisateurs SET perimetre = 'site:paris' WHERE nom = 'lea'`); err != nil {
		t.Fatal(err)
	}
	b.c.oublierComptes()
	u, err := auth.LireUtilisateur(ctx, b.db, "lea")
	if err != nil {
		t.Fatal(err)
	}
	p, err := b.c.perimetreDuCompte(ctx, auth.PerimetreDe(u))
	if err != nil || !slices.Equal(p.noms, []string{"web1", "web2"}) {
		t.Fatalf("%v %v", p, err)
	}
	q := &req{s: b.sessionDuClient(cl), r: httptest.NewRequest("GET", "/logs/stream", nil).WithContext(avecPerimetre(ctx, p))}
	if !b.c.fluxValable(q) {
		t.Fatal("flux coupé sans raison")
	}
	if _, err := b.db.Exec(`UPDATE machines SET site = 'lyon' WHERE nom = 'web2'`); err != nil {
		t.Fatal(err)
	}
	if b.c.fluxValable(q) {
		t.Error("machine sortie du périmètre : flux gardé")
	}
	if b.c.fluxValable(&req{s: b.sessionDuClient(cl), r: httptest.NewRequest("GET", "/logs/stream", nil)}) {
		t.Error("compte devenu limité : flux complet gardé")
	}
	if err := flotte.Supprimer(ctx, b.db, "web1", "admin", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	if n, err := flotte.CoupuresNoms(ctx, b.db); err != nil || n["web1"] != b.h.maintenant().UnixMilli() {
		t.Errorf("%v %v", n, err)
	}
	if s := p.texteCollecteur("fr", "col-lyon"); strings.Contains(s, "lyon") {
		t.Errorf("collecteur nommé : %s", s)
	}
}
