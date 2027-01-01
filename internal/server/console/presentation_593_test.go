// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"io/fs"
	"net/url"
	"strings"
	"testing"
	"time"
)

// TestSondesSobres : une sonde qui va bien n'a plus ses heures ni le bouton
// « Vérifier maintenant » sur sa ligne, ils sont dans « ⋯ » ; une sonde en
// échec les garde (SPEC § 593).
func TestSondesSobres(t *testing.T) {
	b := nouveauBanc(t)
	s := func(sonde, nom string, v float64) serieTest {
		return serieTest{[]string{"__name__", nom, "instance", "mirador-server", "job", "sondes", "sonde", sonde}, constante(v)}
	}
	b.metriquesSimulees(t, []serieTest{
		s("Panne", "mirador_sonde_succes", 0), s("Panne", "mirador_sonde_duree_secondes", 0.9),
		s("Tardive", "mirador_sonde_succes", 1), s("Tardive", "mirador_sonde_duree_secondes", 0.04), s("Tardive", "mirador_sonde_lente", 0),
		s("Bonne", "mirador_sonde_succes", 1), s("Bonne", "mirador_sonde_duree_secondes", 0.04), s("Bonne", "mirador_sonde_lente", 0),
	})
	cl, secret := b.premierAdmin("admin", mdpAdmin)
	for _, nom := range []string{"Panne", "Tardive", "Bonne"} {
		b.post(cl, "/probes", url.Values{"csrf": {b.csrf(cl, "/probes")}, "action": {"ajouter"}, "code": {b.code(secret)},
			"nom": {nom}, "type": {"tcp"}, "cible": {"192.0.2.1:22"}, "depuis": {"serveur"}, "intervalle": {map[string]string{"Bonne": "10m"}[nom]}})
		b.h.avancer(31 * time.Second) // code TOTP suivant (anti-rejeu)
	}
	_, corps, _ := b.get(cl, "/probes")
	ligne := func(nom string) string {
		_, suite, ok := strings.Cut(corps, `id="sonde-`+ancre(nom)+`"`)
		if !ok {
			t.Fatalf("ligne de %s absente", nom)
		}
		l, _, _ := strings.Cut(suite, "</tr>")
		return l
	}
	const heures, bouton = `heures-essai">Dernier essai `, `class="enligne verifier-sonde"`
	if l := ligne("Panne"); !strings.Contains(l, heures) || strings.Count(l, bouton) != 1 || strings.Count(l, "/test\"") != 1 {
		t.Errorf("sonde en échec : heures ou bouton absents : %s", l)
	}
	// Dernier essai bon, mais plus rien depuis : elle reste à voir.
	if l := ligne("Tardive"); !strings.Contains(l, "En retard (prévu vers ") || strings.Count(l, bouton) != 1 {
		t.Errorf("sonde en retard : pas montrée sur sa ligne : %s", l)
	}
	l := ligne("Bonne")
	if strings.Contains(l, heures) || strings.Contains(l, bouton) {
		t.Errorf("sonde qui va bien : heures ou bouton encore sur la ligne : %s", l)
	}
	_, menu, _ := strings.Cut(l, "liste-actions")
	for _, a := range []string{`<small class="doux">Dernier essai `, `<small class="doux">Prochain vers `, `action="/probes/Bonne/test"`, "↻ Vérifier maintenant"} {
		if !strings.Contains(menu, a) {
			t.Errorf("sonde qui va bien : %q absent du menu", a)
		}
	}
	if !strings.Contains(l, `title="Dernier essai `) {
		t.Error("sonde qui va bien : heures absentes de l'info-bulle")
	}
}

// TestColonnesDesSites : place prise par un site sur la page Machines.
func TestColonnesDesSites(t *testing.T) {
	ts := func(n int) []tuileMachine { return make([]tuileMachine, n) }
	for _, x := range []struct {
		g       groupeMachines
		attendu int
	}{
		{groupeMachines{Tuiles: ts(1)}, 1},
		{groupeMachines{Petites: ts(3)}, 3},
		{groupeMachines{Tuiles: ts(2), Petites: ts(4)}, 4},
		{groupeMachines{Tuiles: ts(6)}, 0},
		{groupeMachines{Tuiles: ts(1), Replie: true}, 0},
		{groupeMachines{}, 0},
	} {
		if n := x.g.Colonnes(); n != x.attendu {
			t.Errorf("%d tuiles, %d petites, replié %v : %d, attendu %d", len(x.g.Tuiles), len(x.g.Petites), x.g.Replie, n, x.attendu)
		}
	}
}

// TestPresentation593 : chevrons servis, plus de triangle dessiné, et les
// règles de la feuille de style qui tiennent les huit retouches.
func TestPresentation593(t *testing.T) {
	lire := func(f string) string {
		g, err := fs.ReadFile(fichiers, f)
		if err != nil {
			t.Fatal(err)
		}
		return string(g)
	}
	css := lire("statique/mirador.css")
	if strings.Contains(css, `"▸"`) {
		t.Error("triangle « ▸ » dessiné : prendre /static/chevron.svg")
	}
	for _, r := range []string{
		`:where(details) > :where(summary) { list-style: inside url("/static/chevron.svg"); }`,
		`> tr > td:first-child { order: 0;`,
		`main .cases-cyber > .tuile { display: grid; grid-template-rows: subgrid;`,
		`main .pages-reglages a.actif {`,
		`> .bloc-tuiles.large-1 { grid-column: span 1; }`,
	} {
		if !strings.Contains(css, r) {
			t.Errorf("règle absente : %s", r)
		}
	}
	if g := lire("gabarits/pages/tableaux.html"); !strings.Contains(g, `value="installer" class="secondaire petit"`) {
		t.Error("« Installer » n'est plus un bouton secondaire")
	}
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	for _, f := range []string{"/static/chevron.svg", "/static/chevron-bas.svg"} {
		r, err := cl.Get(b.srv.URL + f)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		if r.StatusCode != 200 || !strings.HasPrefix(r.Header.Get("Content-Type"), "image/svg+xml") {
			t.Errorf("%s : %d, %s", f, r.StatusCode, r.Header.Get("Content-Type"))
		}
	}
}
