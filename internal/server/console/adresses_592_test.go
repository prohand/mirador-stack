// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"encoding/json"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/modeles"
)

// Jeton d'une adresse testée : ni dans une courbe, ni dans un tableau (SPEC § 592).
func TestCourbesSansJeton(t *testing.T) {
	b := nouveauBanc(t)
	serie := func(nom, cible string) serieTest {
		return serieTest{[]string{"__name__", "mirador_check_ok", "instance", "web1", "nom", nom, "cible", cible}, constante(1)}
	}
	db := b.metriquesSimulees(t, []serieTest{
		serie("h.lan/etat_token_secret-de-test-1", "https://h.lan/etat?token=secret-de-test-1"),
		serie("Mon site", "https://h.lan/etat?token=secret-de-test-2"),
		serie("libre.lan", "https://libre.lan/")})
	b.c.lecteur = alertes.NouveauLecteur(db, nil)
	ctx, m := t.Context(), b.h.maintenant()

	for _, legende := range []string{"", "{{cible}}", "{{nom}}"} {
		rq := []Requete{{ID: "A", Expr: "mirador_check_ok", Legende: legende}}
		var noms []string
		for _, s := range b.c.courbe(ctx, rq, "", nil, time.Hour, m).Series {
			noms = append(noms, s.Nom)
		}
		for _, genre := range []string{PanneauBarres, PanneauTableau} {
			vp := vuePanneau{P: &Panneau{Type: genre, Requetes: rq}}
			if err := b.c.remplirPanneau(ctx, &vp, nil, time.Minute, time.Hour, m); err != nil {
				t.Fatal(err)
			}
			for _, x := range vp.Barres {
				noms = append(noms, x.Nom)
			}
			if genre == PanneauTableau && len(vp.Lignes) != 3 {
				t.Errorf("tableau : %d lignes, attendu 3 (deux jetons, deux lignes)", len(vp.Lignes))
			}
			for _, l := range vp.Lignes {
				for _, v := range l {
					noms = append(noms, v.Texte)
				}
			}
		}
		tout := strings.Join(noms, "\n")
		if len(noms) < 9 || strings.Contains(tout, "secret-de-test") || !strings.Contains(tout, "h.lan/etat…") || !strings.Contains(tout, "libre.lan") {
			t.Errorf("légende %q : %s", legende, tout)
		}
		if legende != "{{cible}}" && !strings.Contains(tout, "Mon site") {
			t.Errorf("légende %q : nom choisi par l'utilisateur perdu : %s", legende, tout)
		}
	}
	// Adresse dans une autre étiquette ; rien à cacher : rien ne change.
	if e := etiquettesSansSecret(labels.FromStrings("adresse", "http://h/status?cle=x")); e.Get("adresse") != "http://h/status…" {
		t.Errorf("autre étiquette : %s", e)
	}
	if e := labels.FromStrings("instance", "web1", "nom", "a?b=c"); !labels.Equal(etiquettesSansSecret(e), e) {
		t.Error("étiquettes sans adresse changées")
	}
}

// Fichier d'un modèle personnel : sans jeton, et repris à l'import.
func TestModeleExporteSansJeton(t *testing.T) {
	b := nouveauBanc(t)
	ctx := t.Context()
	t.Cleanup(func() { // les modèles personnels sont gardés par le programme, pas par le banc
		b.executer(t, `DELETE FROM modeles_perso`)
		_ = modeles.ChargerPerso(ctx, b.c.db)
	})
	c, _ := b.premierAdmin("admin", mdpAdmin)
	m := &modeles.Modele{Version: 1, Nom: "maison", Titre: "Maison",
		Config: json.RawMessage(`{"checks":[{"type":"http","nom":"un","cible":"https://h/etat?token=secret-de-test"}]}`)}
	if err := modeles.EnregistrerPerso(ctx, b.c.db, m, "t", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	_, fichier, _ := b.get(b.connecterLecture(t), "/templates/export/maison")
	if strings.Contains(fichier, "secret-de-test") || !strings.Contains(fichier, "https://h/etat…") {
		t.Fatalf("fichier : %s", fichier)
	}
	importer := func(json string) {
		t.Helper()
		b.post(c, "/templates/custom", url.Values{"csrf": {b.csrf(c, "/templates")}, "action": {"importer"}, "json": {json}})
	}
	config := func(nom string) string {
		if x := modeles.Trouver(nom); x != nil {
			return string(x.Config)
		}
		return ""
	}
	importer(strings.Replace(fichier, `"Maison"`, `"Maison 2"`, 1))
	if x := modeles.Trouver("maison"); x.Titre != "Maison 2" || !strings.Contains(config("maison"), "token=secret-de-test") {
		t.Errorf("import sur le même serveur : %s %s", x.Titre, config("maison"))
	}
	// Inconnu ici : refusé, plutôt qu'un test sur une adresse coupée.
	importer(strings.Replace(fichier, `"maison"`, `"autre"`, 1))
	if modeles.Trouver("autre") != nil {
		t.Errorf("modèle importé avec une adresse coupée : %s", config("autre"))
	}
	if noms := slices.Collect(func(y func(string) bool) {
		for _, x := range modeles.Tous() {
			if x.Perso && !y(x.Nom) {
				return
			}
		}
	}); !slices.Equal(noms, []string{"maison"}) {
		t.Errorf("modèles personnels : %v", noms)
	}
}

// Pages des modèles : un compte en lecture ne voit pas le jeton, un
// administrateur voit l'adresse entière (il la modifie). Audit : personne.
func TestPagesModelesSansJeton(t *testing.T) {
	b := nouveauBanc(t)
	ctx, le := t.Context(), b.h.maintenant()
	t.Cleanup(func() {
		b.executer(t, `DELETE FROM modeles_perso`)
		_ = modeles.ChargerPerso(ctx, b.c.db)
	})
	adm, _ := b.premierAdmin("admin", mdpAdmin)
	m := &modeles.Modele{Version: 1, Nom: "maison", Titre: "Maison",
		Listes: []modeles.ListeParam{{Nom: "pages", Titre: "Pages", Type: "http", Exemple: "https://ex/?token=secret-de-test"}},
		Config: json.RawMessage(`{"checks":[{"type":"http","nom":"un","cible":"https://h/etat?token=secret-de-test"}]}`)}
	if err := modeles.EnregistrerPerso(ctx, b.c.db, m, "t", le); err != nil {
		t.Fatal(err)
	}
	b.machinesApprouvees(t, "web1")
	b.executer(t, `UPDATE machines SET groupe = 'web'`)
	listes := map[string][]string{"pages": {"https://h/liste?token=secret-de-test"}}
	if err := modeles.Definir(ctx, b.c.db, modeles.PorteeGroupe("web"), "maison", modeles.EtatActif, nil, listes, "t", le); err != nil {
		t.Fatal(err)
	}
	lect := b.connecterLecture(t)
	for _, c := range []struct{ page, montre string }{{"/templates", "https://h/liste…"}, {"/templates/custom/maison", "https://h/etat…"},
		{"/templates/new?depuis=maison", "https://h/etat…"}, {"/machines/web1/templates/maison", "https://h/liste…"}} {
		code, corps, _ := b.get(lect, c.page)
		if code != 200 || strings.Contains(corps, "secret-de-test") || !strings.Contains(corps, c.montre) {
			t.Errorf("lecture, %s : code %d, jeton visible : %v", c.page, code, strings.Contains(corps, "secret-de-test"))
		}
		if _, corps, _ := b.get(adm, c.page); !strings.Contains(corps, "token=secret-de-test") {
			t.Errorf("administrateur, %s : adresse coupée, l'enregistrer la perdrait", c.page)
		}
	}
	if err := modeles.EnregistrerPerso(ctx, b.c.db, m, "t", le); err != nil { // « avant » rempli
		t.Fatal(err)
	}
	var n int
	if err := b.c.db.QueryRow(`SELECT COUNT(*) FROM audit WHERE avant || apres LIKE '%secret-de-test%'`).Scan(&n); err != nil || n != 0 {
		t.Errorf("audit : %d ligne(s) avec le jeton (%v)", n, err)
	}
	if !strings.Contains(string(modeles.Trouver("maison").Config), "secret-de-test") {
		t.Error("le modèle enregistré a perdu son adresse")
	}
}
