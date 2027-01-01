// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"io/fs"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/alertes"
)

// Fluidité (SPEC § 574) : place gardée après une action, recherche sans
// recharger la page, barre d'attente.

// Une page qui cherche dès la frappe dit quoi remplacer, sinon elle se
// rechargerait en entier.
func TestZonesDeRecherche(t *testing.T) {
	pages, err := fs.Glob(fichiers, "gabarits/pages/*.html")
	if err != nil || len(pages) == 0 {
		t.Fatal(err, len(pages))
	}
	n := 0
	for _, p := range pages {
		brut, _ := fs.ReadFile(fichiers, p)
		if !strings.Contains(string(brut), "data-envoi-frappe") {
			continue
		}
		n++
		if !strings.Contains(string(brut), "data-zone-recherche=") {
			t.Error(p, ": recherche dès la frappe sans data-zone-recherche")
		}
	}
	if n < 6 {
		t.Error("pages avec recherche :", n)
	}
	// Les mêmes zones avec et sans résultat : le script en a besoin.
	b := nouveauBanc(t)
	b.ipamDonnees(t)
	b.cocherIpam(t)
	cl, _ := b.premierAdmin("admin", "un mot de passe long 1")
	for _, u := range []string{"/rules", "/machines", "/probes", "/audit", "/ipam", "/items", "/inventory", "/system-updates", "/system-updates?vue=paquets"} {
		_, tout, _ := b.get(cl, u)
		_, rien, _ := b.get(cl, u+map[bool]string{true: "&", false: "?"}[strings.Contains(u, "?")]+"q=zzzintrouvable")
		a, z := strings.Count(tout, "data-zone-recherche="), strings.Count(rien, "data-zone-recherche=")
		if a == 0 || a != z {
			t.Errorf("%s : %d zones, %d sans résultat", u, a, z)
		}
	}
}

// Désactiver une règle depuis une liste filtrée ramène à cette liste ; une
// adresse d'une autre page n'est pas suivie.
func TestActionRegleGardeLaListe(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", "un mot de passe long 1")
	r := alertes.Regle{Nom: "RegleTest", Groupe: "essai", Intervalle: alertes.Duree(time.Minute), Expr: "up == 0", Gravite: alertes.Critique}
	if _, err := alertes.Enregistrer(t.Context(), b.db, []alertes.Regle{r}, "test", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	suite := *cl
	suite.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	for depuis, veut := range map[string]string{
		"/rules?f=alerte&q=disque":        "/rules?f=alerte&q=disque",
		"/rules":                          "/rules",
		"/alerts?q=disque":                "/rules",
		"https://ailleurs.example/x?q=1":  "/rules",
		"https://ailleurs.example//y?q=1": "/rules",
	} {
		v := url.Values{"csrf": {b.csrf(cl, "/rules")}, "nom": {r.Nom}, "action": {"activer"}}
		req, _ := http.NewRequest(http.MethodPost, b.srv.URL+"/rules/action", strings.NewReader(v.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if strings.HasPrefix(depuis, "/") {
			depuis = b.srv.URL + depuis
		}
		req.Header.Set("Referer", depuis)
		rep, err := suite.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = rep.Body.Close()
		if rep.StatusCode != http.StatusSeeOther || rep.Header.Get("Location") != veut {
			t.Error(depuis, rep.StatusCode, rep.Header.Get("Location"))
		}
		// Page du résultat : rien n'est dessiné avant la reprise de la place.
		_, apres, _ := b.get(cl, veut)
		if !strings.Contains(apres, `defer blocking="render"></script>`) {
			t.Error(depuis, ": le haut de la page passerait à l'écran")
		}
		if _, ensuite, _ := b.get(cl, veut); strings.Contains(ensuite, "blocking=") {
			t.Error("page ordinaire retenue sans raison")
		}
	}
}

// Place notée au départ, reprise à l'arrivée : seulement la même page, sans
// refus, sans ancre, sans rien à copier.
func TestPlaceGardee(t *testing.T) {
	const avant = `
var memoire = {}, sessionStorage = { getItem: function (k) { return memoire[k] || null; }, setItem: function (k, v) { memoire[k] = v; }, removeItem: function (k) { delete memoire[k]; } };
var CAS = JSON.parse(process.env.CAS || "{}"), vers = null, message = CAS.message || "", cleDetails = function () { return "k"; };
location.pathname = "/rules"; location.hash = CAS.ancre || "";
memoire["mirador-place"] = JSON.stringify({ page: CAS.page || "/rules", le: heure - (CAS.age || 1000), haut: -400, reperes: [["bloc", 300]], volets: {} });
var bloc = { getClientRects: function () { return [1]; }, getBoundingClientRect: function () { return { top: 900 }; } };
var texte = { textContent: message, getBoundingClientRect: function () { return { bottom: 50 }; } };
var main = { firstElementChild: null, querySelector: function (s) { return /erreur/.test(s) ? (CAS.refus ? {} : null) : (message ? texte : null); } };
document.querySelector = function () { return main; }; document.getElementById = function (i) { return i === "bloc" && !CAS.parti ? bloc : null; };
document.readyState = "loading"; window.scrollY = 0; window.scrollTo = function (o) { vers = o.top; };
window.performance = { getEntriesByType: function () { return [{ type: CAS.nav || "navigate" }]; } }; var performance = window.performance;
`
	for cas, veut := range map[string]string{
		`{}`: "600", // le bloc revient à la même hauteur à l'écran
		`{"message":"PostgresReplicationSlotInactifLongtemps désactivée"}`: "600",
		`{"parti":1}`:            "400", // bloc disparu : même distance du haut
		`{"page":"/alerts"}`:     "null",
		`{"age":61000}`:          "null",
		`{"refus":1}`:            "null",
		`{"ancre":"#dhcp"}`:      "null",
		`{"nav":"back_forward"}`: "null",
		`{"message":"nouveau jeton (affiché une seule fois) : mirador_x"}`: "null",
	} {
		t.Setenv("CAS", cas)
		jouer(t, avant, "js/41-keep-place.js", `
exiger(String(vers) === "`+veut+`", process.env.CAS + " : " + vers + " au lieu de `+veut+`");
exiger(!memoire["mirador-place"], "place servie une seule fois");
process.exit(0);
`)
	}
}

// Barre d'attente : après 0,2 s, pas pour un fichier, un nouvel onglet, une
// ancre de la page ou un départ arrêté par un autre script.
func TestBarreAttente(t *testing.T) {
	jouer(t, `
var barres = 0;
location.origin = "http://x"; location.pathname = "/rules";
document.createElement = function () { return { setAttribute: function () {}, remove: function () { barres--; } }; };
document.body = { appendChild: function () { barres++; } };
function clic(u, e) { var a = { href: u, target: "", hasAttribute: function () { return false; } }; e = e || {}; e.button = 0; e.target = { closest: function () { return a; } }; document.emettre("click", e); }
`, "js/42-waiting-bar.js", `
clic("http://x/alerts"); avancer(150); exiger(barres === 0, "page rapide : rien"); avancer(100); exiger(barres === 1, "page lente : la barre");
window.emettre("pageshow"); exiger(barres === 0, "retirée au retour");
["http://x/audit.csv?q=1", "http://x/settings/export/tout", "http://ailleurs/", "http://x/rules#bas"].forEach(function (u) { clic(u); avancer(1000); exiger(barres === 0, u); });
clic("http://x/alerts", { ctrlKey: true }); avancer(1000); exiger(barres === 0, "nouvel onglet");
clic("http://x/alerts", { defaultPrevented: true }); avancer(1000); exiger(barres === 0, "lien ouvert dans la page");
clic("http://x/alerts"); avancer(20000); exiger(barres === 0, "jamais sans fin");
process.exit(0);
`)
}
