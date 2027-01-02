// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/dnspublic"
	"mirador-stack/internal/server/portsinternet"
)

// Corrections de la revue du 25/12, navigateur (n° 47 à 51 et 92 à 98).

// fauxNavigateur : le strict nécessaire du navigateur, pour faire tourner
// une partie du script avec node, sans dépendance. Les minuteries et
// l'heure avancent à la main (avancer).
const fauxNavigateur = `
"use strict";
// pageRetenue (01-base.js) : boîte ouverte ou formulaire en attente.
var retenue = false, pageRetenue = function () { return retenue; };
var heure = 1750000000000, file = [], numero = 0;
Date.now = function () { return heure; };
var setTimeout = function (f, ms) { file.push({ n: ++numero, le: heure + (ms || 0), f: f }); return numero; };
var clearTimeout = function (n) { file = file.filter(function (x) { return x.n !== n; }); };
var setInterval = function (f, ms) { var t = function () { f(); setTimeout(t, ms); }; return setTimeout(t, ms); };
function avancer(ms) {
  var fin = heure + ms;
  for (;;) {
    file.sort(function (a, b) { return a.le - b.le || a.n - b.n; });
    if (!file.length || file[0].le > fin) { break; }
    var x = file.shift(); heure = Math.max(heure, x.le); x.f();
  }
  heure = fin;
}
function Cible() { this.ecoutes = {}; }
Cible.prototype.addEventListener = function (n, f) { (this.ecoutes[n] = this.ecoutes[n] || []).push(f); };
Cible.prototype.emettre = function (n, e) { e = e || {}; e.type = n; e.preventDefault = e.preventDefault || function () { e.defaultPrevented = true; }; (this.ecoutes[n] || []).slice().forEach(function (f) { f(e); }); return e; };
function classes() { var c = {}; return { add: function (x) { c[x] = 1; }, remove: function (x) { delete c[x]; }, contains: function (x) { return !!c[x]; },
  toggle: function (x, oui) { if (oui === undefined) { oui = !c[x]; } if (oui) { c[x] = 1; } else { delete c[x]; } return oui; } }; }
var document = new Cible(), window = new Cible(), location = { reload: function () { recharge++; }, href: "http://x/", pathname: "/", search: "", hash: "" }, recharge = 0;
window.location = location; window.setTimeout = setTimeout;
document.hidden = false; document.documentElement = { lang: "fr" };
var T = function (s) { return s; };
var mettre = function (t) { var v = arguments, i = 1; return t.replace(/%[sd]/g, function () { return String(v[i++]); }); };
var MENUS_OUVERTS = "menus", etatDetails = function () { return {}; }, remettreDetails = function () {};
function exiger(vrai, quoi) { if (!vrai) { throw new Error("ATTENDU : " + quoi); } }
// tours : laisse passer les promesses en attente.
async function tours() { for (var i = 0; i < 30; i++) { await null; } }
`

// jouer : lance node avec le faux navigateur, la préparation, le vrai
// fichier (ou un morceau), puis les vérifications.
func jouer(t *testing.T, avant, fichier, apres string) {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node absent")
	}
	src, err := os.ReadFile("statique/" + fichier) // #nosec G304 -- nom écrit dans le test
	if err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(t.TempDir(), "essai.js")
	corps := fauxNavigateur + avant + "\n" + string(src) + "\n(async function () {\n" + apres + "\n})().catch(function (e) { console.error(e.message); process.exit(1); });\n"
	if err := os.WriteFile(f, []byte(corps), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(node, f).CombinedOutput(); err != nil { // #nosec G204 -- node trouvé par LookPath
		t.Errorf("%s : %v\n%s", fichier, err, out)
	}
}

// N° 47 : Ctrl+P charge les courbes jamais vues (trois à la fois), puis
// imprime ; une simple visite n'en demande aucune. N° 48 : au passage en
// couleurs de jour, chaque courbe est redessinée tout de suite, avec les
// données déjà là (aucune demande).
func TestImprimerLesCourbes(t *testing.T) {
	avant := `
var demandes = 0, enMemeTemps = 0, plusHaut = 0, attentes = [], dessins = [], couleur = "nuit", impressions = 0;
function uPlot(opts, donnees, el) {
  this.data = donnees; this.width = opts.width; this.scales = { x: {}, y: {} }; this.root = el; this.legend = {}; this.series = opts.series; this.cursor = {};
  this.setLegend = this.setScale = this.setSize = this.setSeries = this.setCursor = this.destroy = function () {};
  var moi = this; this.couleur = couleur; this.dessine = false;
  this.batch = function (f) { f(moi); moi.dessine = true; };
  dessins.push(this);
}
uPlot.sync = function () { return { sub: function () {} }; };
window.uPlot = uPlot;
function noeud(tag) {
  var n = new Cible();
  Object.assign(n, { tagName: tag, nodeName: tag, classList: classes(), attr: {}, enfants: [], clientWidth: 600, textContent: "", style: {}, rects: 1,
    getAttribute: function (a) { return a in n.attr ? n.attr[a] : null; }, setAttribute: function (a, v) { n.attr[a] = v; }, hasAttribute: function (a) { return a in n.attr; }, removeAttribute: function (a) { delete n.attr[a]; },
    closest: function () { return null; }, querySelector: function () { return null; }, querySelectorAll: function () { return []; },
    getClientRects: function () { return { length: n.rects }; }, getBoundingClientRect: function () { return { left: 0, top: 0, width: 600, height: 200 }; },
    appendChild: function (x) { n.enfants.push(x); return x; }, insertBefore: function (x) { n.enfants.push(x); return x; }, insertAdjacentElement: function () {}, remove: function () { n.enleve = true; }, replaceChildren: function () {} });
  return n;
}
var courbes = [];
for (var i = 0; i < 9; i++) { var c = noeud("DIV"); c.attr["data-courbe"] = "/data/" + i; courbes.push(c); }
courbes[8].rects = 0; // section repliée : pas sur le papier
document.body = noeud("BODY");
document.querySelectorAll = function (s) { return s === "[data-courbe]" ? courbes : []; };
document.querySelector = function () { return null; };
document.createElement = document.createElementNS = noeud;
document.createTextNode = noeud;
window.dispatchEvent = function () {};
window.innerHeight = 900; window.devicePixelRatio = 1;
window.localStorage = { getItem: function () { return null; }, setItem: function () {} };
window.history = { replaceState: function () {} };
window.print = function () { impressions++; window.emettre("beforeprint"); };
var getComputedStyle = window.getComputedStyle = function () { return { getPropertyValue: function () { return couleur; } }; };
window.matchMedia = function () { return { matches: false, addEventListener: function () {} }; };
window.IntersectionObserver = function () { this.observe = this.unobserve = function () {}; };
var IntersectionObserver = window.IntersectionObserver;
var ResizeObserver = window.ResizeObserver = function () { this.observe = function () {}; };
var Event = function () {}, CustomEvent = function () {};
var dureeTexte = function (s) { return s + " s"; };
var fetch = window.fetch = function () {
  demandes++; enMemeTemps++; plusHaut = Math.max(plusHaut, enMemeTemps);
  return new Promise(function (ok) { attentes.push(function () { enMemeTemps--; ok({ ok: true, status: 200, json: function () { return Promise.resolve({ unite: "", x: [1, 2, 3], series: [{ nom: "a", v: [1, 2, 3] }] }); } }); }); });
};
var delaiFetch = function () {};
`
	apres := `
await tours();
exiger(demandes === 0, "aucune courbe demandée à une simple visite, loin de l'écran (" + demandes + ")");
var e = document.emettre("keydown", { key: "p", ctrlKey: true });
exiger(e.defaultPrevented, "Ctrl+P attend les courbes manquantes");
await tours();
exiger(demandes === 3, "trois demandes à la fois, pas " + demandes);
exiger(document.emettre("keydown", { key: "p", ctrlKey: true }).defaultPrevented, "deuxième Ctrl+P pendant la préparation retenu");
while (attentes.length) { attentes.shift()(); await tours(); }
exiger(demandes === 8 && plusHaut === 3, "8 courbes visibles demandées, 3 à la fois au plus : " + demandes + ", " + plusHaut);
exiger(impressions === 1, "l'impression s'ouvre une fois, à la fin (" + impressions + ")");
exiger(!document.emettre("keydown", { key: "p", ctrlKey: true }).defaultPrevented, "tout est là : impression ordinaire");
// 48 : couleurs de jour, sans demande et dessiné tout de suite.
dessins = []; couleur = "jour";
document.emettre("mirador:theme");
exiger(demandes === 8, "changement de couleurs sans rien demander au serveur");
exiger(dessins.length === 8 && dessins.every(function (d) { return d.couleur === "jour" && d.dessine; }), "8 courbes redessinées en couleurs de jour avant l'impression : " + dessins.length);
// Menu « Imprimer » du navigateur : le papier dit que la courbe manque, puis elle est chargée.
var neuve = noeud("DIV"); neuve.attr["data-courbe"] = "/data/neuve"; courbes.push(neuve);
window.emettre("beforeprint");
exiger(/pas encore chargée/.test(neuve.textContent), "cadre vide expliqué sur le papier");
window.emettre("afterprint");
exiger(!/pas encore chargée/.test(neuve.textContent), "texte retiré après l'impression");
await tours();
exiger(demandes === 9, "courbe manquante chargée après l'impression");
// Serveur qui ne répond pas : imprimé quand même, au bout de 20 s.
var lente = noeud("DIV"); lente.attr["data-courbe"] = "/data/lente"; courbes.push(lente);
attentes.shift()(); await tours();
document.emettre("keydown", { key: "P", metaKey: true });
await tours(); exiger(impressions === 1, "attend la réponse"); avancer(20000);
exiger(impressions === 2, "serveur muet : imprimé après 20 s");
process.exit(0);
`
	jouer(t, avant, "graphes.js", apres)
}

// N° 49 : flux bloqués en direct : refus du serveur (429, redémarrage) dit
// à la page, puis nouvel essai, de plus en plus espacé.
func TestFluxDirectReessaie(t *testing.T) {
	jouer(t, `
var ouvertes = [];
function EventSource() { Cible.call(this); this.readyState = 0; this.close = function () { this.readyState = 2; }; ouvertes.push(this); }
EventSource.prototype = Object.create(Cible.prototype);
window.EventSource = EventSource;
var etat = { classList: classes(), lastChild: { textContent: "En direct" } };
var page = { getAttribute: function () { return "/flux"; }, querySelector: function (s) { return s === "[data-flux-etat]" ? etat : null; } };
document.querySelector = function () { return page; };
function refuser(s) { s.readyState = 2; s.emettre("error"); }
`, "js/25-blocked-flows.js", `
exiger(ouvertes.length === 1, "direct ouvert");
ouvertes[0].readyState = 1; ouvertes[0].emettre("open");
exiger(etat.lastChild.textContent === "En direct" && !etat.classList.contains("coupe"), "en direct");
// Coupure courte : le navigateur se reconnecte seul, pas de deuxième direct.
ouvertes[0].readyState = 0; ouvertes[0].emettre("error");
exiger(/coupé/.test(etat.lastChild.textContent), "coupure dite : " + etat.lastChild.textContent);
avancer(60000); exiger(ouvertes.length === 1, "une seule connexion");
ouvertes[0].readyState = 1; ouvertes[0].emettre("open");
exiger(etat.lastChild.textContent === "En direct", "« En direct » remis");
// Refus définitif.
refuser(ouvertes[0]);
exiger(/coupé/.test(etat.lastChild.textContent), "refus dit : " + etat.lastChild.textContent);
avancer(4000); exiger(ouvertes.length === 1, "pas de nouvel essai avant 5 s");
avancer(4000); exiger(ouvertes.length === 2, "nouvel essai après 5 s (" + ouvertes.length + ")");
// Refusé sans fin : espacé jusqu'à une minute.
var s = 0; while (s < 3600) { var d = ouvertes[ouvertes.length - 1]; if (d.readyState !== 2) { refuser(d); } avancer(2000); s += 2; }
exiger(ouvertes.length > 50 && ouvertes.length < 75, "un essai par minute environ : " + ouvertes.length + " en une heure");
avancer(62000);
var fin = ouvertes[ouvertes.length - 1]; fin.readyState = 1; fin.emettre("open");
exiger(etat.lastChild.textContent === "En direct" && !etat.classList.contains("coupe"), "direct revenu tout seul");
process.exit(0);
`)
}

// N° 50 : tri des colonnes « durée puis détail » par durée, pas par ordre
// alphabétique ; les autres colonnes gardent leur valeur.
func TestTriDureesAvecDetail(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node absent")
	}
	src, err := os.ReadFile("statique/js/08-table-sort.js")
	if err != nil {
		t.Fatal(err)
	}
	_, s, ok := strings.Cut(string(src), "  var unites = {")
	s, _, ok2 := strings.Cut(s, "  function comparer(")
	if !ok || !ok2 {
		t.Fatal("fonctions du tri introuvables")
	}
	script := `var document = { documentElement: { lang: process.argv[1] } };
  var unites = {` + s + `
function td() {
  var n = Array.prototype.map.call(arguments, function (x) { return { nodeName: x[0], textContent: x[1] || "" }; });
  n.forEach(function (x, i) { x.nextSibling = n[i + 1] || null; });
  return { firstChild: n[0] || null, textContent: n.map(function (x) { return x.textContent; }).join(""), getAttribute: function () { return null; } };
}
// carte : contenu mis dans une <span class="valeur-carte"> (tableaux en cartes).
function carte(c) { return { firstChild: { nodeName: "SPAN", textContent: c.textContent, nextSibling: null }, textContent: c.textContent, getAttribute: c.getAttribute, querySelector: function (s) { return s === ".valeur-carte" ? c : null; } }; }
var fr = document.documentElement.lang === "fr";
var o = fr ? [
  td(["TIME", "il y a 3 min"], ["BR"], ["SMALL", "a duré 4 min"]),
  td(["#text", "\n"], ["TIME", "il y a 10 h"], ["BR"], ["SMALL", "25/12/2026 04:00"]),
  carte(td(["TIME", "il y a 2 j"], ["BR"], ["SMALL", "x"])),
  td(["#text", "dans 28 h 43 "], ["SMALL", "si elle dure"]),
  td(["#text", "bientôt "], ["SMALL", "si elle dure"]),
  td(["#text", "prévue il y a 2 h"], ["BR"], ["SMALL", "vers 04:00"]),
  td(["#text", "il y a 4 min · pare-feu, SMART"]),
  td(["#text", "20,5 Go"]), td(["#text", "1 234,5"]), td(["#text", "—"]), td(["#text", "web1"], ["BR"], ["SMALL", "il y a 3 h"])
] : [ td(["TIME", "3 min ago"], ["BR"], ["SMALL", "x"]), td(["#text", "in 28 h 43 "], ["SMALL", "if it lasts"]), td(["#text", "due 2 h ago"], ["BR"], ["SMALL", "x"]), td(["#text", "20.5 GB"]) ];
console.log(o.map(valeur).join("|"));`
	for langue, attendu := range map[string]string{
		"fr": "180|36000|172800|103380|0|-7200|240|22011707392|1234.5||web1il y a 3 h",
		"en": "180|103380|-7200|22011707392",
	} {
		out, err := exec.Command(node, "-e", script, langue).CombinedOutput() // #nosec G204 -- test
		if g := strings.TrimSpace(string(out)); err != nil || g != attendu {
			t.Errorf("%s : %v\nobtenu  %s\nattendu %s", langue, err, g, attendu)
		}
	}
}

// N° 92 : le rechargement automatique ne vide pas un champ rempli.
func TestRechargementGardeLaSaisie(t *testing.T) {
	// saisieEnCours vient de 01-base.js, la vraie est jouée ici.
	src, err := os.ReadFile("statique/js/01-base.js")
	if err != nil {
		t.Fatal(err)
	}
	_, saisie, ok := strings.Cut(string(src), "var saisieEnCours = ")
	saisie, _, ok2 := strings.Cut(saisie, "\n})();\n")
	if !ok || !ok2 {
		t.Fatal("saisieEnCours introuvable")
	}
	jouer(t, `
var fini = false, remplaces = 0, notes = [];
function champ(nom, dans) { return { matches: function () { return false; }, name: nom, tagName: "INPUT", type: "text", value: "", defaultValue: "", dans: dans }; }
var ancien = champ("nom", true), ailleurs = champ("cible", false), filtre = champ("", true);
filtre.value = "web";
function bloc() { return { getAttribute: function () { return "5"; }, querySelector: function () { return null; }, querySelectorAll: function () { return [ancien, filtre]; },
  parentNode: { insertBefore: function (n) { notes.push(n); } }, replaceWith: function () { remplaces++; } }; }
document.querySelector = function () { return bloc(); };
document.querySelectorAll = function () { return [ancien, ailleurs, filtre]; };
document.activeElement = null;
document.createElement = function () { return { setAttribute: function () {}, remove: function () { notes = []; } }; };
document.importNode = bloc; document.dispatchEvent = function () {};
var Event = function () {}, demandes = 0;
var DOMParser = function () { this.parseFromString = function () { return { querySelector: function () { return fini ? null : bloc(); } }; }; };
var fetch = function () { demandes++; return Promise.resolve({ ok: true, text: function () { return Promise.resolve("<html>"); } }); };
function saisir(c, v) { c.value = v; document.emettre("input", { target: c }); }
async function passer() { avancer(5000); await tours(); }
var saisieEnCours = `+saisie+`
})();
`, "js/11-step-progress.js", `
document.emettre("input", { target: filtre });
await passer(); exiger(remplaces === 1, "rien de saisi : le bloc avance (" + remplaces + ")");
saisir(ailleurs, "10.0.0.1");
await passer(); exiger(remplaces === 2, "champ rempli hors du bloc : le bloc avance encore");
saisir(ancien, "nas");
await passer(); exiger(remplaces === 2 && demandes === 2, "champ rempli dans le bloc : pas remplacé");
saisir(ancien, ""); retenue = true;
await passer(); exiger(remplaces === 2 && demandes === 2, "code 2FA demandé : pas remplacé");
retenue = false; fini = true;
await passer(); exiger(recharge === 0, "étape finie, champ rempli ailleurs : la page n'est pas rechargée");
exiger(notes.length && /terminé/.test(notes[0].textContent), "la fin est dite");
saisir(ailleurs, "");
await passer(); exiger(recharge === 1, "champ vidé : page rechargée");
process.exit(0);
`)
}

// N° 93 : aucune lettre perdue pendant une recherche. Depuis SPEC § 574, la
// page ne se recharge plus : seules les zones marquées sont remplacées, et la
// réponse à une recherche dépassée est jetée.
func TestRechercheSansRecharger(t *testing.T) {
	jouer(t, `
var demandes = [], adresses = [], pages = 0, evenements = 0;
location.pathname = "/rules"; location.href = "http://x/rules";
var form = { getAttribute: function () { return "/rules"; }, submit: function () { pages++; } };
var champ = { name: "q", value: "", form: form, matches: function (s) { return /data-envoi-frappe/.test(s); } };
var zone = { nom: "liste", className: "", innerHTML: "tout", getAttribute: function () { return this.nom; } };
var FormData = function () { this.forEach = function (f) { f("", "f"); f(champ.value, "q"); }; };
var DOMParser = function () { this.parseFromString = function (html) { return { querySelector: function (s) { return html !== "autre page" && /liste/.test(s) ? { className: "neuve", innerHTML: html } : null; } }; }; };
var history = { state: null, replaceState: function (a, b, u) { adresses.push(u); } }, Event = function (n) { this.nom = n; };
window.history = history; window.DOMParser = DOMParser;
var delaiFetch = function () {}, fetch = window.fetch = function (u, o) { return new Promise(function (ok) { demandes.push({ u: u, repondre: function (html, code) { ok({ ok: !code, redirected: false, text: function () { return Promise.resolve(html); } }); } }); }); };
document.querySelectorAll = function (s) { return /data-zone-recherche/.test(s) ? [zone] : []; };
document.querySelector = function () { return { appendChild: function () {} }; };
document.createElement = function () { return { setAttribute: function () {} }; };
document.dispatchEvent = function () { evenements++; };
function taper(v) { champ.value = v; document.emettre("input", { target: champ }); }
`, "js/40-live-search.js", `
taper("p"); avancer(200); taper("pare"); avancer(400);
exiger(demandes.length === 1 && demandes[0].u === "/rules?q=pare", "une demande après la pause, sans champ vide : " + demandes.map(function (d) { return d.u; }));
taper("pare feu"); demandes[0].repondre("lignes pare"); await tours();
exiger(zone.innerHTML === "tout", "réponse dépassée jetée"); exiger(champ.value === "pare feu", "champ jamais touché");
avancer(400); demandes[1].repondre("lignes pare feu"); await tours();
exiger(zone.innerHTML === "lignes pare feu" && zone.className === "neuve" && evenements === 1, "zone remplacée, scripts prévenus");
exiger(adresses.join() === "/rules?q=pare+feu", "adresse : " + adresses);
// Formulaire en attente (code 2FA, serveur absent) : la liste change après.
taper("nas"); avancer(400); retenue = true; demandes[2].repondre("lignes nas"); await tours();
exiger(zone.innerHTML === "lignes pare feu", "formulaire en attente : rien ne bouge");
retenue = false; avancer(1000); demandes[3].repondre("lignes nas"); await tours();
exiger(zone.innerHTML === "lignes nas", "puis la liste vient : " + zone.innerHTML);
taper("pare feu "); avancer(400); taper("pare feu"); avancer(400);
// Entrée : tout de suite, sans envoyer le formulaire.
champ.value = "dns"; var e = document.emettre("keydown", { key: "Enter", target: champ });
var n = demandes.length; exiger(e.defaultPrevented && demandes[n - 1].u === "/rules?q=dns" && pages === 0, "Entrée");
// Session finie ou page sans ses zones : la page entière.
demandes[n - 1].repondre("", 401); await tours(); exiger(pages === 1, "session finie : page entière");
taper("x"); avancer(400); demandes[demandes.length - 1].repondre("autre page"); await tours(); exiger(pages === 2, "zones absentes : page entière");
process.exit(0);
`)
}

// N° 97 : glisser un panneau puis Échap : l'ordre de départ revient et rien
// n'est enregistré. « Générer » qui échoue le dit.
func TestEditeurTableauAnnuler(t *testing.T) {
	jouer(t, `
var envois = 0, ed = new Cible(), rangee, panneaux;
function panneau(id) { var p = { id: id, classList: classes(), getAttribute: function (a) { return a === "data-glisser" ? "panneau" : id; }, getBoundingClientRect: function () { return { left: 0, top: 0, width: 100, height: 50 }; } };
  p.closest = function (s) { return s === "[data-zone]" ? zone : p; }; Object.defineProperty(p, "nextSibling", { get: function () { return zone.liste[zone.liste.indexOf(p) + 1] || null; } }); p.parentNode = zone; return p; }
var zone = { liste: [], insertBefore: function (n, a) { this.liste = this.liste.filter(function (x) { return x !== n; }); var i = a ? this.liste.indexOf(a) : this.liste.length; this.liste.splice(i, 0, n); }, querySelector: function () { return null; } };
["a", "b", "c"].forEach(function (x) { zone.liste.push(panneau(x)); });
function ordre() { return zone.liste.map(function (p) { return p.id; }).join(""); }
ed.querySelectorAll = function () { return [{ querySelectorAll: function () { return zone.liste; }, getAttribute: function () { return "r"; } }]; };
var form = { elements: { ordre: {} }, submit: function () { envois++; } };
var noterPlace = function () {}, attentePage = { partir: function () {}, arreter: function () {} };
// Assistant « sans PromQL ».
var champs = {}; ["metrique", "calcul", "combiner", "par", "filtre_etiquette", "filtre_valeur", "generer", "erreur", "filtres_tableau"].forEach(function (n) { champs[n] = new Cible(); champs[n].value = ""; champs[n].hidden = true; });
var assistant = { getAttribute: function () { return "t"; }, querySelector: function (s) { return champs[s.slice(9, -2)]; } };
document.body = { getAttribute: function () { return ""; } };
document.querySelector = function (s) { return s === "[data-editeur]" ? ed : s === "[data-assistant]" ? assistant : null; };
document.querySelectorAll = function () { return []; };
document.getElementById = function () { return form; };
var fetch = function () { return Promise.reject(new Error("coupé")); };
function glisser(de, vers) {
  ed.emettre("dragstart", { target: de, dataTransfer: { setData: function () {} } });
  ed.emettre("dragover", { target: vers, clientX: 90, clientY: 0 });
}
`, "js/04-dashboard-editor.js", `
glisser(zone.liste[0], zone.liste[2]);
exiger(ordre() === "bca", "ordre montré pendant le glisser : " + ordre());
ed.emettre("dragend", { dataTransfer: { dropEffect: "none" } });
exiger(ordre() === "abc" && envois === 0, "Échap : ordre de départ, rien d'envoyé (" + ordre() + ", " + envois + ")");
glisser(zone.liste[0], zone.liste[2]);
document.emettre("drop", {}); ed.emettre("drop", {}); ed.emettre("dragend", { dataTransfer: { dropEffect: "move" } });
exiger(ordre() === "bca" && envois === 1, "lâché : ordre envoyé une fois (" + ordre() + ", " + envois + ")");
champs.generer.emettre("click"); await tours();
exiger(!champs.erreur.hidden && /pas générée/.test(champs.erreur.textContent), "« Générer » en échec : dit à l'écran");
process.exit(0);
`)
}

// N° 94 : vue « Liste » des alertes : la mise en page de tablette existe et
// ne change pas l'impression (mesures : navigateur, voir la demande).
func TestListeAlertesTablette(t *testing.T) {
	b, err := os.ReadFile("statique/mirador.css")
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range []string{`@media screen and (min-width: 641px) and (max-width: 1199px) {
  main [data-alertes] > .defile > table`, `@media screen and (min-width: 641px) and (max-width: 1023px) {
  [data-alertes] > .defile > table`} {
		if !strings.Contains(string(b), x) {
			t.Errorf("règle de tablette absente : %q", x)
		}
	}
	h, err := os.ReadFile("gabarits/morceaux.html")
	if err != nil {
		t.Fatal(err)
	}
	_, liste, _ := strings.Cut(string(h), `{{define "liste-alertes"}}`)
	liste, _, _ = strings.Cut(liste, "</thead>")
	if cols := strings.Split(liste, "<th"); len(cols) != 8 || !strings.Contains(cols[5], "Résumé") { // <thead> puis 6 colonnes
		t.Errorf("vue « Liste » : la règle de tablette attend 6 colonnes, le résumé en 4e : %q", cols)
	}
}

// N° 95 : « Effacer les filtres » de la chronologie : la période de départ
// annoncée au script est celle du serveur.
func TestChronoPeriodeParDefaut(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, h, _ := b.get(c, "/cybersecurity?vue=chronologie")
	m := regexp.MustCompile(`name="periode" data-defaut="([^"]*)"`).FindStringSubmatch(h)
	choisie := regexp.MustCompile(`(?s)id="ch-periode".*?<option value="([^"]*)" selected`).FindStringSubmatch(h)
	if m == nil || choisie == nil || m[1] != choisie[1] {
		t.Errorf("période de départ : script %v, serveur %v", m, choisie)
	}
}

// N° 96 : une ligne fausse ne fait pas retaper toute la liste.
func TestInternetSaisieGardee(t *testing.T) {
	b := nouveauBanc(t)
	b.c.opt.PortsInternet = &portsinternet.Suivi{DB: b.c.db, Journal: b.c.journal}
	b.c.opt.DNSPublic = &dnspublic.Suivi{DB: b.c.db, Journal: b.c.journal}
	c, _ := b.premierAdmin("admin", mdpAdmin)
	for _, x := range []struct {
		envoi   url.Values
		attendu string
	}{
		{url.Values{"action": {"internet"}, "adresses": {"203.0.113.7\r\nexemple"}, "proposee": {"203.0.113.9"}}, `name="adresses" rows="4" maxlength="2000" spellcheck="false" autocomplete="off">203.0.113.7` + "\r\nexemple\n203.0.113.9</textarea>"},
		{url.Values{"domaines": {"example.com\r\nnas.lan"}}, `name="domaines" rows="4" maxlength="4000" spellcheck="false" autocomplete="off">example.com` + "\r\nnas.lan</textarea>"},
	} {
		page, vers := cheminInternet, "/cybersecurity"
		if x.envoi.Get("action") == "" {
			page, vers = cheminDomaines, cheminDomaines
		}
		x.envoi.Set("csrf", b.csrf(c, page))
		b.post(c, vers, x.envoi)
		_, h, _ := b.get(c, page)
		pageContient(t, h, []string{x.attendu}, nil)
		// Une seule fois : la page suivante montre de nouveau la liste enregistrée.
		_, h, _ = b.get(c, page)
		pageContient(t, h, nil, []string{x.attendu})
	}
}

// N° 98 : nombres à lire écrits selon la langue, motif d'un blocage traduit.
func TestMessagerieSelonLaLangue(t *testing.T) {
	for _, x := range []struct {
		l       i18n.Langue
		nom     string
		v       float64
		attendu string
	}{
		{i18n.FR, "decimale", 5.25, "5,2"}, {i18n.EN, "decimale", 5.25, "5.2"}, {i18n.FR, "decimaleSigne", 1.5, "+1,5"},
		{i18n.EN, "decimaleSigne", -1.5, "-1.5"}, {i18n.FR, "decimaleSigne", -0.4, "-0,4"},
	} {
		f, ok := fonctions(x.l)[x.nom].(func(float64) string)
		if !ok {
			t.Fatalf("fonction %s absente", x.nom)
		}
		if g := f(x.v); g != x.attendu {
			t.Errorf("%v %s(%v) = %q, attendu %q", x.l, x.nom, x.v, g, x.attendu)
		}
	}
	// Plus aucun nombre à lire écrit avec printf : seulement les places d'un
	// dessin (dans un attribut).
	re := regexp.MustCompile(`>[^<"]*\{\{printf "%\+?\.[1-9]f"`)
	for _, dossier := range []string{"gabarits", "gabarits/pages"} {
		es, err := os.ReadDir(dossier)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range es {
			if e.IsDir() {
				continue
			}
			h, err := os.ReadFile(filepath.Join(dossier, e.Name())) // #nosec G304 -- fichier du dépôt
			if err != nil {
				t.Fatal(err)
			}
			if m := re.Find(h); m != nil {
				t.Errorf("%s : nombre toujours écrit avec un point : %s", e.Name(), m)
			}
		}
	}
	mail, err := os.ReadFile("gabarits/pages/mail.html")
	if err != nil {
		t.Fatal(err)
	}
	_, blocages, _ := strings.Cut(string(mail), "{{range $p.Blocages}}")
	blocages, _, _ = strings.Cut(blocages, "\n")
	if !strings.Contains(blocages, "{{t .Motif}}") || i18n.T(i18n.EN, "trop d'essais ratés") == "trop d'essais ratés" {
		t.Error("blocages : motif pas traduit")
	}
}
