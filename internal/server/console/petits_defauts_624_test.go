// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"io/fs"
	"net/url"
	"os/exec"
	"strings"
	"testing"

	"mirador-stack/internal/server/notif"
)

// Schéma réseau : les onglets passent avant les chiffres, dans la vue
// « Débits » comme dans les autres (ils ne bougent plus, SPEC § 624).
func TestOngletsSchemaSousLeTitre(t *testing.T) {
	brut, err := fs.ReadFile(fichiers, "gabarits/pages/schema.html")
	if err != nil {
		t.Fatal(err)
	}
	onglets, chiffres := strings.Index(string(brut), `<p class="onglets">`), strings.Index(string(brut), `class="kpis`)
	if onglets < 0 || chiffres < 0 || onglets > chiffres {
		t.Errorf("onglets en %d, chiffres en %d : les onglets d'abord", onglets, chiffres)
	}
}

// Bulle d'une courbe : « pas de mesure » quand il n'y en a pas, et pas de
// total si aucune courbe n'a de mesure (SPEC § 624).
func TestBulleSansMesure(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node absent")
	}
	brut, err := fs.ReadFile(fichiers, "statique/graphes.js")
	if err != nil {
		t.Fatal(err)
	}
	_, js, ok := strings.Cut(string(brut), "  var LIGNES_BULLE")
	js, _, ok2 := strings.Cut(js, "  // poserBulle :")
	if !ok || !ok2 {
		t.Fatal("ecrireBulle introuvable")
	}
	// Faux document : chaque élément garde son texte et ses enfants.
	script := `
function El() { this.enfants = []; this.style = {}; this.offsetWidth = 100; }
El.prototype.appendChild = function (e) { this.enfants.push(e); };
Object.defineProperty(El.prototype, "textContent", { set: function (t) { this.texte = t; this.enfants = []; }, get: function () { return (this.texte || "") + this.enfants.map(function (e) { return e.textContent; }).join(" "); } });
var document = { createElement: function () { return new El(); }, createTextNode: function (t) { return { textContent: t }; } };
function T(x) { return x; } function couleurDe() { return "bleu"; } function couleurVar() { return "gris"; } function quandBulle() { return "midi"; }
function formater(v) { return v === null || v === undefined ? "—" : String(v); }
  var LIGNES_BULLE` + js + `
function bulle(series) {
  var el = { bulle: new El(), survolee: true };
  ecrireBulle(el, { cursor: { idx: 0, left: 5 }, over: { clientWidth: 400 }, series: [{}].concat(series.map(function () { return { show: true }; })) },
    { empile: true, x: [0], series: series.map(function (v, i) { return { nom: "c" + i, v: [v] }; }) }, function (i) { return formater(series[i]); });
  return el.bulle.textContent;
}
console.log([bulle([null, null]), bulle([2, null]), bulle([0, 0])].join("|"));`
	sortie, err := exec.Command(node, "-e", script).CombinedOutput() // #nosec G204 -- test
	if err != nil {
		t.Fatalf("%v\n%s", err, sortie)
	}
	cas := strings.Split(strings.TrimSpace(string(sortie)), "|")
	if len(cas) != 3 {
		t.Fatalf("sortie : %s", sortie)
	}
	if strings.Count(cas[0], "pas de mesure") != 2 || strings.Contains(cas[0], "au total") {
		t.Errorf("aucune mesure : %q", cas[0])
	}
	if strings.Count(cas[1], "pas de mesure") != 1 || !strings.Contains(cas[1], "2  au total") {
		t.Errorf("une mesure sur deux : %q", cas[1])
	}
	if strings.Contains(cas[2], "pas de mesure") || !strings.Contains(cas[2], "0  au total") {
		t.Errorf("zéro est une mesure : %q", cas[2])
	}
}

// « none » dans l'interface en anglais vaut « aucune » : une seule forme en
// base, montrée dans la langue de la page (SPEC § 624).
func TestAucuneRegleCourantAnglais(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	langue := func(l string) {
		b.post(c, "/account/language", url.Values{"csrf": {b.csrf(c, "/account")}, "langue": {l}, "retour": {"/mute"}})
	}
	langue("en")
	b.post(c, "/settings/notifications", url.Values{"csrf": {b.csrf(c, "/mute")}, "action": {"regles_panne"}, "regles_panne": {"AgentMuet"}, "regles_courant": {"None"}})
	r, err := notif.LireReglages(context.Background(), b.c.db)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.ReglesCourant) != 1 || r.ReglesCourant[0] != motAucune {
		t.Errorf("enregistré : %v", r.ReglesCourant)
	}
	_, corps, _ := b.get(c, "/mute")
	if !strings.Contains(corps, ">none</textarea>") || !strings.Contains(corps, "Write “none”") {
		t.Error("page en anglais : « none » attendu dans le champ et dans l'aide")
	}
	langue("fr")
	if _, corps, _ = b.get(c, "/mute"); !strings.Contains(corps, ">aucune</textarea>") {
		t.Error("page en français : « aucune » attendu dans le champ")
	}
}
