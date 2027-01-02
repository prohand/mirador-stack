// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/url"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/taches"
)

// SPEC § 626 : une copie reçue par un PBS, déjà dans une sauvegarde suivie.
func TestCouvertePar(t *testing.T) {
	m := time.Unix(1_800_000_000, 0)
	nuit := m.Add(-8 * time.Hour)
	suivie := func(ok bool) ligneTache {
		return ligneTache{T: taches.Tache{Cle: "pve1|pve|vzdump", Source: "pve", Machine: "pve1", Nom: "vzdump", Releve: taches.Releve{Debut: nuit, Fin: nuit.Add(time.Hour),
			VMs: []taches.VMReleve{{ID: "101", Type: "qemu", OK: ok}, {ID: "200", Type: "lxc", OK: ok}}}}}
	}
	inv := invitesPVE{tous: map[string][]inviteVu{"101": {{"vm", "web"}}, "200": {{"ct", "dns"}}}}
	double := invitesPVE{tous: map[string][]inviteVu{"101": {{"vm", "web"}, {"vm", "autre"}}}}
	for nom, x := range map[string]struct {
		source, tache string
		fin           time.Time
		code          int
		ok            bool
		inv           invitesPVE
		couverte      bool
	}{
		"reçue pendant la nuit":                {"pbs", "backup principal:vm-101", nuit.Add(20 * time.Minute), 0, true, inv, true},
		"conteneur":                            {"pbs", `backup principal:ct\x2d200`, nuit.Add(20 * time.Minute), 0, true, inv, true},
		"même numéro, autre genre":             {"pbs", "backup principal:ct-101", nuit.Add(20 * time.Minute), 0, true, inv, false},
		"à une autre heure":                    {"pbs", "backup principal:vm-101", nuit.Add(5 * time.Hour), 0, true, inv, false},
		"arrêtée depuis la veille":             {"pbs", "backup principal:vm-101", nuit.Add(-24 * time.Hour), 0, true, inv, false},
		"en échec alors que Proxmox réussit":   {"pbs", "backup principal:vm-101", nuit.Add(20 * time.Minute), 1, true, inv, false},
		"en échec des deux côtés":              {"pbs", "backup principal:vm-101", nuit.Add(20 * time.Minute), 1, false, inv, true},
		"numéro porté par deux VM":             {"pbs", "backup principal:vm-101", nuit.Add(20 * time.Minute), 0, true, double, false},
		"machine, pas une VM":                  {"pbs", "backup principal:host-101", nuit.Add(20 * time.Minute), 0, true, inv, false},
		"vzdump à part, vieux de trois jours":  {"pve", "vzdump 101", m.Add(-72 * time.Hour), 0, true, inv, true},
		"vzdump à part, hier":                  {"pve", "vzdump 101", m.Add(-20 * time.Hour), 0, true, inv, false},
		"vzdump à part, la suivie a échoué":    {"pve", "vzdump 101", m.Add(-72 * time.Hour), 0, false, inv, false},
		"vzdump d'une VM que rien ne contient": {"pve", "vzdump 300", m.Add(-72 * time.Hour), 0, true, inv, false},
	} {
		d := &taches.Detectee{Machine: map[string]string{"pbs": "pbs1", "pve": "pve1"}[x.source], Source: x.source, Nom: x.tache, Releve: taches.Releve{Fin: x.fin, Code: x.code}}
		par := suiviesParVM([]ligneTache{suivie(x.ok)}, nil)
		if got := couvertePar(d, nil, par, x.inv, m); (got == "vzdump") != x.couverte {
			t.Errorf("%s : %q", nom, got)
		}
	}
}

// Page entière : noms lisibles, doublon rangé, VM supprimée cachée, tâche du
// système pas proposée, taille envoyée, suivi de plusieurs à la fois.
func TestPageSauvegardes626(t *testing.T) {
	b := nouveauBanc(t)
	m := b.h.maintenant()
	et := func(nom string, l ...string) []string { return append([]string{"__name__", nom, "job", "node"}, l...) }
	var s []serieTest
	tache := func(machine, source, nom string, il time.Duration) {
		e := []string{"instance", machine, "source", source, "tache", nom}
		s = append(s, serieTest{et("mirador_tache_fin_timestamp_seconds", e...), constante(float64(m.Add(-il).Unix()))},
			serieTest{et("mirador_tache_debut_timestamp_seconds", e...), constante(float64(m.Add(-il - 30*time.Minute).Unix()))},
			serieTest{et("mirador_tache_code", e...), constante(0)})
	}
	tache("pve1", "pve", "vzdump", 6*time.Hour)
	tache("pve1", "pve", "vzdump 109", 17*24*time.Hour) // VM supprimée
	tache("pbs1", "pbs", "backup principal:vm-101", 6*time.Hour+10*time.Minute)
	tache("pbs1", "pbs", "backup principal:ct-300", 2*time.Hour)
	tache("pbs1", "pbs", "backup principal:host-portable", 2*time.Hour)
	tache("pbs1", "systemd", "proxmox-backup-daily-update", 2*time.Hour)
	for vm, v := range map[string][2]float64{"101": {1.5 * (1 << 30), 32 << 30}, "102": {0, 8 << 30}} {
		e := []string{"instance", "pve1", "source", "pve", "tache", "vzdump", "vm", vm}
		s = append(s, serieTest{et("mirador_tache_vm", append(append([]string{}, e...), "type", "qemu", "nom", "web"+vm)...), constante(1)},
			serieTest{et("mirador_tache_vm_octets", e...), constante(v[1])},
			serieTest{et("mirador_tache_vm_envoye_octets", e...), constante(v[0])}, serieTest{et("mirador_tache_vm_total_octets", e...), constante(v[1])})
	}
	s = append(s, serieTest{et("mirador_pve_invite_info", "instance", "pve1", "id", "101", "type", "qemu", "nom", "web101"), constante(1)},
		serieTest{et("mirador_pve_invite_info", "instance", "pve1", "id", "300", "type", "lxc", "nom", "dns"), constante(1)})
	b.metriquesSimulees(t, s)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	if _, err := b.c.db.Exec(`INSERT INTO taches(cle, nom, source, machine, periode, marge, gravite, cree_le, libelle, sauvegarde) VALUES ('pve1|pve|vzdump', 'vzdump', 'pve', 'pve1', 86400, 7200, 'warning', 1, 'Nuit', 0)`); err != nil {
		t.Fatal(err)
	}
	_, page, _ := b.get(c, "/backups")
	for _, x := range []string{"<strong>CT 300 · dns</strong>", "<strong>Machine · portable</strong>", "Datastore principal", "Déjà couvertes par une sauvegarde suivie : 1",
		"dans « Nuit »", "supprimés : 1 ", "1,5 Go envoyés sur 32,0 Go", "rien de nouveau (8,0 Go)", ">/ 40,0 Go<", `<tr class="ligne-suite" data-suite><td colspan="7"`, `value="pbs1|pbs|backup principal:ct-300"`} {
		if !strings.Contains(page, x) {
			t.Errorf("absent : %s", x)
		}
	}
	for _, x := range []string{"vzdump 109", "daily-update", "<strong>VM 101"} {
		if strings.Contains(page, x) {
			t.Errorf("en trop : %s", x)
		}
	}
	lot := func(cles ...string) {
		b.post(c, "/backups", url.Values{"csrf": {b.csrf(c, "/backups")}, "action": {"suivre_lot"}, "lot": cles})
	}
	n := func() (n int) { _ = b.c.db.QueryRow(`SELECT COUNT(*) FROM taches`).Scan(&n); return }
	if lot(); n() != 1 {
		t.Error("rien de coché : rien ne doit être suivi")
	}
	if lot("pbs1|pbs|inventee"); n() != 1 {
		t.Error("une tâche jamais vue ne doit pas être suivie")
	}
	lot("pbs1|pbs|backup principal:ct-300", "pbs1|pbs|backup principal:host-portable")
	var periode, marge, audit int
	_ = b.c.db.QueryRow(`SELECT periode, marge FROM taches WHERE nom = 'backup principal:ct-300' AND machine = 'pbs1'`).Scan(&periode, &marge)
	_ = b.c.db.QueryRow(`SELECT COUNT(*) FROM audit WHERE action = 'tache_suivie'`).Scan(&audit)
	if n() != 3 || periode != 86400 || marge != 7200 || audit != 2 {
		t.Errorf("suivi groupé : %d tâches, période %d, marge %d, %d au journal", n(), periode, marge, audit)
	}
	// Encore une fois (deux onglets ouverts) : refus clair, rien en double.
	lot("pbs1|pbs|backup principal:ct-300")
	if _, page, _ = b.get(c, "/backups"); n() != 3 || !strings.Contains(page, "Tâche déjà suivie") {
		t.Errorf("déjà suivie : %d tâches", n())
	}
}

// La raison d'un carré orange est écrite.
func TestFriseRaisonOrange(t *testing.T) {
	m := time.Unix(1_800_000_000, 0)
	var h []taches.Execution
	for i := range 8 {
		d := 10 * time.Minute
		if i == 0 {
			d = time.Hour
		}
		fin := m.Add(-time.Duration(i) * 24 * time.Hour)
		h = append(h, taches.Execution{Debut: fin.Add(-d), Fin: fin})
	}
	f := friseTacheL(i18n.FR, h)
	if x := f[len(f)-1]; x.Classe != "at" || !strings.Contains(x.Titre, "bien plus long que d'habitude (10 min") {
		t.Errorf("dernière : %+v", x)
	}
	if strings.Contains(f[0].Titre, "habitude") {
		t.Errorf("normale : %+v", f[0])
	}
}

// Une ligne de détail suit toujours la sienne, au tri et à l'ordre de départ.
func TestTriAvecLigneDeDetail(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node absent")
	}
	src, err := os.ReadFile("statique/js/08-table-sort.js")
	if err != nil {
		t.Fatal(err)
	}
	_, s, ok := strings.Cut(string(src), "  function suiteDe(")
	s, _, ok2 := strings.Cut(s, "  // menuTri : ")
	if !ok || !ok2 {
		t.Fatal("fonctions du tri introuvables")
	}
	script := `var retenu = "0:asc";
function lire() { return retenu; }
function valeur(c) { return c.v; }
function comparer(a, b) { return a < b ? -1 : a > b ? 1 : 0; }
function suiteDe(` + s + `
function ligne(v, rang, suite) { return { nom: v + (suite ? "+" : ""), cells: [{ v: v }], hasAttribute: function (a) { return suite && a === "data-suite"; }, getAttribute: function () { return rang; },
  get nextElementSibling() { return corps.rows[corps.rows.indexOf(this) + 1] || null; } }; }
var corps = { rows: [], appendChild: function (l) { this.rows.splice(this.rows.indexOf(l), 1); this.rows.push(l); } };
corps.rows = [ligne("c", 0), ligne("c", null, true), ligne("a", 1), ligne("b", 2), ligne("b", null, true)];
var table = { tBodies: [corps], tHead: { rows: [{ cells: [] }] } };
function noms() { return corps.rows.map(function (l) { return l.nom; }).join(" "); }
var vus = [];
trier(table, "x"); vus.push(noms());
retenu = "0:desc"; trier(table, "x"); vus.push(noms());
retenu = ""; trier(table, "x"); vus.push(noms());
console.log(vus.join(" / "));`
	out, err := exec.Command(node, "-e", script).CombinedOutput()
	if got := strings.TrimSpace(string(out)); err != nil || got != "a b b+ c c+ / c c+ b b+ a / c c+ a b b+" {
		t.Errorf("%v : %s", err, got)
	}
}
