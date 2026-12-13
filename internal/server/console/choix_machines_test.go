// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"mirador-stack/internal/server/notif"
)

// lireChoixValeurs : cases cochées + champ « coller une liste », sans
// doublon, dans l'ordre.
func TestLireChoixValeurs(t *testing.T) {
	v := url.Values{"m": {"web1", " pbs ", ""}, "texte": {"web1, db1;db2\n  site:lyon\tdb1"}}
	if got := lireChoixValeurs(v, "m", "texte"); !slices.Equal(got, []string{"web1", "pbs", "db1", "db2", "site:lyon"}) {
		t.Errorf("lu : %q", got)
	}
	if got := lireChoixValeurs(v, "m", ""); !slices.Equal(got, []string{"web1", "pbs"}) {
		t.Errorf("sans champ texte : %q", got)
	}
}

// Sélecteur de machines (SPEC § 216) : recherche serveur (filtres, 50 au
// plus), dépliage des raccourcis, silence et maintenance par site/groupe.
func TestChoixMachines(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	ctx := context.Background()

	// 120 machines : 80 à lyon (groupe web), 40 à paris (groupe db) ; une
	// refusée (jamais proposée).
	tx, _ := b.db.Begin()
	for i := range 120 {
		site, groupe := "lyon", "web"
		if i >= 80 {
			site, groupe = "paris", "db"
		}
		if _, err := tx.Exec(`INSERT INTO machines(nom, statut, type, site, groupe, cree_le) VALUES (?, 'approuvee', 'agent', ?, ?, 1)`,
			fmt.Sprintf("srv%03d", i), site, groupe); err != nil {
			t.Fatal(err)
		}
	}
	_, _ = tx.Exec(`INSERT INTO machines(nom, statut, type, site, cree_le) VALUES ('intrus', 'refusee', 'agent', 'lyon', 1)`)
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	chercher := func(params string) reponseMachines {
		t.Helper()
		code, corps, _ := b.get(c, "/data/machine-search?"+params)
		var r reponseMachines
		if code != 200 || json.Unmarshal([]byte(corps), &r) != nil {
			t.Fatalf("recherche %q : %d %s", params, code, corps)
		}
		return r
	}
	r := chercher("")
	if r.Parc != 120 || r.Total != 120 || len(r.Machines) != resultatsMax || r.Machines[0].Nom != "srv000" ||
		len(r.Sites) != 2 || r.Sites[0] != (compteListe{"lyon", 80}) || len(r.Groupes) != 2 || r.Groupes[0] != (compteListe{"db", 40}) {
		t.Errorf("sans filtre : parc %d, total %d, %d renvoyées, sites %v, groupes %v", r.Parc, r.Total, len(r.Machines), r.Sites, r.Groupes)
	}
	if r = chercher("site=paris"); r.Total != 40 || len(r.Machines) != 40 || r.Machines[0] != (machineTrouvee{"srv080", "paris", "db"}) {
		t.Errorf("site paris : %d, %+v", r.Total, r.Machines[:1])
	}
	if r = chercher("q=SRV07&groupe=web"); r.Total != 10 {
		t.Errorf("q + groupe : %d", r.Total)
	}
	if r = chercher("q=intrus"); r.Total != 0 {
		t.Error("machine refusée proposée")
	}

	// Dépliage : site et groupe → machines du moment ; machine:N → N.
	p, _ := b.c.parcChoix(ctx)
	if d := p.deplier([]string{"groupe:db", "srv081", "machine:autre"}); len(d) != 41 || d[0] != "srv080" || d[40] != "autre" {
		t.Errorf("dépliés : %d %q", len(d), d)
	}

	// Silence sur « site paris » : déplié en ses 40 machines (un silence ne
	// sait viser que des étiquettes).
	csrf := b.csrf(c, "/mute")
	b.post(c, "/mute", url.Values{"csrf": {csrf}, "action": {"silence"}, "mode_cible": {"simple"}, "c_machines": {"site:paris"}, "duree": {"1h"}})
	ss, _ := notif.ListerSilences(ctx, b.db, false, b.h.maintenant())
	if len(ss) != 1 || !strings.Contains(ss[0].Selecteur, `instance=~"srv080|srv081|`) || !strings.Contains(ss[0].Selecteur, `srv119"`) {
		t.Fatalf("silence par site : %+v", ss)
	}
	// Maintenance sur « groupe web » seul : gardée telle quelle (suit le parc).
	b.post(c, "/mute", url.Values{"csrf": {csrf}, "action": {"maintenance"}, "mode_cible": {"simple"}, "c_machines": {"groupe:web"},
		"repeter": {"jour"}, "de": {"02:00"}, "a": {"03:00"}})
	ms, _ := notif.ListerMaintenances(ctx, b.db)
	if len(ms) != 1 || ms[0].Cible != "groupe:web" {
		t.Fatalf("maintenance par groupe : %+v", ms)
	}
	// Dépendance : groupe seul gardé tel quel ; groupe + machine dépliés ;
	// deux parents refusés.
	v := url.Values{"enfant_m": {"groupe:db"}, "parent": {"srv000"}}
	if e, p, err := b.c.lireDependance(ctx, v); err != nil || e != "groupe:db" || p != "srv000" {
		t.Errorf("dépendance par groupe : %q %q %v", e, p, err)
	}
	v = url.Values{"enfant_m": {"srv001"}, "enfant_texte": {"site:paris"}, "parent": {"machine:srv000"}}
	if e, p, err := b.c.lireDependance(ctx, v); err != nil || !strings.HasPrefix(e, `{instance=~"srv001|srv080|`) || p != "srv000" {
		t.Errorf("dépendance dépliée : %q %q %v", e, p, err)
	}
	if _, _, err := b.c.lireDependance(ctx, url.Values{"enfant_m": {"srv001"}, "parent": {"a", "b"}}); err == nil {
		t.Error("deux parents acceptés")
	}
	if _, _, err := b.c.lireDependance(ctx, url.Values{"parent": {"a"}}); err == nil {
		t.Error("enfant vide accepté")
	}
	// Page : puces en clair, aucune liste des 120 machines.
	_, corps, _ := b.get(c, "/mute")
	if strings.Contains(corps, "srv050") {
		t.Errorf("la page liste tout le parc\n%s", extrait(corps, "srv050"))
	}
	_, corps, _ = b.get(c, "/mute?modifier=maintenance:"+fmt.Sprint(ms[0].ID))
	if !strings.Contains(corps, `value="groupe:web" checked> <span>groupe web : 80 machines</span>`) {
		t.Errorf("puce du groupe absente\n%s", extrait(corps, "groupe:web"))
	}
}

// Nouvelle règle (SPEC § 216) : valeurs du sélecteur → filtre PromQL.
func TestFiltreCibles(t *testing.T) {
	b := nouveauBanc(t)
	for _, l := range [][3]string{{"web1", "lyon", "web"}, {"web2", "lyon", "web"}, {"db1", "paris", "db"}} {
		if _, err := b.db.Exec(`INSERT INTO machines(nom, statut, type, site, groupe, cree_le) VALUES (?, 'approuvee', 'agent', ?, ?, 1)`, l[0], l[1], l[2]); err != nil {
			t.Fatal(err)
		}
	}
	q := &req{r: httptest.NewRequest("GET", "/", nil)}
	for _, cas := range []struct {
		vals []string
		veut string
	}{
		{nil, ""},
		{[]string{"toutes"}, ""},
		{[]string{"web1"}, `,instance="web1"`},
		{[]string{"site:lyon"}, `,site="lyon"`},
		{[]string{"env:prod"}, `,env="prod"`},
		{[]string{"groupe:web"}, `,instance=~"web1|web2"`},
		{[]string{"site:lyon", "site:paris"}, `,site=~"lyon|paris"`},
		{[]string{"site:paris", "web1"}, `,instance=~"db1|web1"`},
		{[]string{"web1", "web2", "machine:web1"}, `,instance=~"web1|web2"`},
	} {
		if got, err := b.c.filtreCibles(q, cas.vals); err != nil || got != cas.veut {
			t.Errorf("%q → %q (%v), attendu %q", cas.vals, got, err, cas.veut)
		}
	}
	for _, refus := range [][]string{{"env:prod", "web1"}, {"toutes", "web1"}, {"site:vide", "groupe:vide"}, {"a b", "web1"}} {
		if got, err := b.c.filtreCibles(q, refus); err == nil {
			t.Errorf("%q accepté : %q", refus, got)
		}
	}
}
