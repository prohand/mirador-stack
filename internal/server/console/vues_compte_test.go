// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"mirador-stack/internal/server/auth"
)

// Vues retenues par le compte (SPEC § 182, revue de l'interface du 10/12) :
// la page appelée sans paramètre prend tout de suite la vue retenue (plus
// de redirection par le navigateur), un paramètre explicite l'emporte et
// devient le nouveau choix, /logs garde sa période par défaut.
func TestVuesRetenuesParLeCompte(t *testing.T) {
	b := nouveauBanc(t)
	b.metriquesSimulees(t, []serieTest{
		{[]string{"__name__", "node_cpu_seconds_total", "instance", "web1", "cpu", "0", "mode", "idle"}, func(k int) float64 { return float64(k) * 20 }},
		{[]string{"__name__", "node_uname_info", "instance", "web1", "site", "maison", "env", "vm"}, constante(1)},
		{[]string{"__name__", "node_docker_container_running", "instance", "web1", "name", "postgres", "state", "running", "restart_policy", "always"}, constante(1)},
	})
	b.machinesApprouvees(t, "web1")
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	actif7j := `class="actif" aria-current="true">7 j</a>`
	tableau := "/dashboards/serveurs-linux?instance=web1"

	// Tableau : période choisie, puis retrouvée sans paramètre.
	if _, corps, _ := b.get(cl, tableau+"&periode=7d"); !strings.Contains(corps, actif7j) {
		t.Fatal("période explicite non appliquée")
	}
	code, corps, _ := b.get(cl, tableau)
	if code != http.StatusOK || !strings.Contains(corps, actif7j) {
		t.Fatalf("période retenue non appliquée au tableau : %d", code)
	}
	// Fiche machine : même période, sans redirection.
	code, corps, _ = b.get(cl, "/machines/web1")
	if code != http.StatusOK || !strings.Contains(corps, `href="/machines/web1?periode=7d#graphiques" class="actif"`) {
		t.Fatalf("période retenue non appliquée à la fiche machine : %d", code)
	}
	// Zoom sans période : période par défaut de la page (comme avant).
	if _, corps, _ = b.get(cl, "/machines/web1?de=1&a=2"); strings.Contains(corps, `periode=7d#graphiques" class="actif"`) {
		t.Error("zoom : la période retenue ne doit pas s'appliquer")
	}
	// /logs : pas de période longue reprise.
	if _, corps, _ = b.get(cl, "/logs"); strings.Contains(corps, "<option selected>7d</option>") {
		t.Error("/logs a repris la période retenue")
	}
	// Un paramètre explicite l'emporte et devient le choix retenu.
	if _, corps, _ = b.get(cl, "/machines/web1?periode=1h"); !strings.Contains(corps, `href="/machines/web1?periode=1h#graphiques" class="actif"`) {
		t.Error("paramètre explicite non prioritaire")
	}
	if u, _ := auth.LireUtilisateur(context.Background(), b.db, "admin"); u.Periode != "1h" {
		t.Errorf("période retenue : %q", u.Periode)
	}
	// Valeur inconnue : pas retenue.
	b.get(cl, tableau+"&periode=2h")
	if u, _ := auth.LireUtilisateur(context.Background(), b.db, "admin"); u.Periode != "1h" {
		t.Errorf("période inconnue retenue : %q", u.Periode)
	}

	// Vue d'ensemble : onglet Ruche retenu, Résumé le remplace.
	b.get(cl, "/?vue=ruche")
	if _, corps, _ = b.get(cl, "/"); !strings.Contains(corps, `class="ruche"`) || !strings.Contains(corps, `data-rafraichir="/fragments/home?vue=ruche`) {
		t.Error("onglet Ruche non repris")
	}
	b.get(cl, "/?vue=resume")
	if _, corps, _ = b.get(cl, "/"); strings.Contains(corps, `class="ruche"`) {
		t.Error("onglet Résumé non repris")
	}
	// Conteneurs : vue Liste retenue.
	b.get(cl, "/containers?vue=liste")
	if _, corps, _ = b.get(cl, "/containers"); !strings.Contains(corps, `data-vue-ct="liste"`) {
		t.Error("vue Liste non reprise")
	}
	if _, corps, _ = b.get(cl, "/containers?vue=projet"); !strings.Contains(corps, `data-vue-ct="projet"`) {
		t.Error("vue de l'adresse non prioritaire")
	}

	// Compte en lecture seule : préférence permise (ce n'est pas une
	// modification des données).
	lea := b.connecterLecture(t)
	b.get(lea, "/?vue=ruche")
	if _, corps, _ = b.get(lea, "/"); !strings.Contains(corps, `class="ruche"`) {
		t.Error("lecture : onglet Ruche non repris")
	}
	if u, _ := auth.LireUtilisateur(context.Background(), b.db, "admin"); u.VueAccueil != "resume" {
		t.Errorf("le choix de lea a changé celui d'admin : %q", u.VueAccueil)
	}
}

// Reprise des anciens choix du navigateur (localStorage) : une fois, sans
// remplacer un choix déjà retenu, valeurs inconnues ignorées.
func TestVuesRepriseNavigateur(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	csrf := b.csrf(cl, "/")
	b.get(cl, "/?vue=resume") // choix déjà fait au compte
	code, _, _ := b.post(cl, "/account/views", url.Values{"periode": {"7d"}, "accueil": {"ruche"}, "conteneurs": {"tableau"}},
		"X-Requested-With", "mirador", "X-CSRF", csrf)
	if code != http.StatusNoContent {
		t.Fatalf("reprise : %d", code)
	}
	u, _ := auth.LireUtilisateur(context.Background(), b.db, "admin")
	if u.Periode != "7d" || u.VueAccueil != "resume" || u.VueConteneurs != "" {
		t.Errorf("reprise : %q %q %q", u.Periode, u.VueAccueil, u.VueConteneurs)
	}
	if code, _, _ = b.post(cl, "/account/views", url.Values{"periode": {"1h"}}, "X-Requested-With", "mirador"); code != http.StatusForbidden {
		t.Errorf("sans jeton CSRF : %d", code)
	}
}

// Fuseau de l'interface sur <body> (courbes à l'heure de mirador) et
// repère des pages introuvables (pas notées dans « Récents »).
func TestFuseauEtIntrouvable(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(cl, "/")
	if !strings.Contains(corps, `data-fuseau="`+fuseau.Load().String()+`"`) {
		t.Error("data-fuseau absent de <body>")
	}
	code, corps, _ := b.get(cl, "/nulle-part")
	if code != http.StatusNotFound || !strings.Contains(corps, "data-page-introuvable") {
		t.Errorf("page introuvable : %d, repère absent", code)
	}
	if _, corps, _ = b.get(cl, "/machines/inconnue"); !strings.Contains(corps, "data-page-introuvable") {
		t.Error("machine introuvable : repère absent")
	}
}

// Page Alertes (SPEC § 182, A6) : la vue choisie (machine, règle, site,
// liste) est retenue par le compte et reprise sans paramètre ; une vue
// inconnue n'est pas retenue.
func TestVueAlertesRetenue(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	actif := func(v string) string { return `href="/alerts?vue=` + v + `" class="actif"` }
	if _, corps, _ := b.get(cl, "/alerts"); !strings.Contains(corps, actif("machine")) {
		t.Fatal("vue par défaut : machine attendue")
	}
	if _, corps, _ := b.get(cl, "/alerts?vue=regle"); !strings.Contains(corps, actif("regle")) {
		t.Fatal("vue explicite non appliquée")
	}
	code, corps, _ := b.get(cl, "/alerts")
	if code != http.StatusOK || !strings.Contains(corps, actif("regle")) {
		t.Fatalf("vue retenue non reprise : %d", code)
	}
	if !strings.Contains(corps, `data-rafraichir="/fragments/alerts?vue=regle`) {
		t.Error("le bloc rechargé ne garde pas la vue retenue")
	}
	b.get(cl, "/alerts?vue=nimporte")
	if u, _ := auth.LireUtilisateur(context.Background(), b.db, "admin"); u.VueAlertes != "regle" {
		t.Errorf("vue retenue : %q", u.VueAlertes)
	}
}
