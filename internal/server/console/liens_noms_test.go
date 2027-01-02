// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/i18n"
)

// sansNoms : la page avec les noms en texte simple, pour les tests qui
// regardent le reste du bloc.
func sansNoms(corps string) string {
	return string(retirerLiens([]byte(corps), classeNom, func([]byte) (bool, bool) { return false, true }))
}

func TestNomsEnLien(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ nom, eu, attendu string }{
		{"machine", string(nomMachine("web1")), `<a class="lien-nom" href="/machines/web1">web1</a>`},
		{"domaine", string(nomDomaine("exemple.fr")), `<a class="lien-nom" href="/domains/exemple.fr">exemple.fr</a>`},
		{"vide", string(nomMachine("")), ""},
		{"rien", string(nomMachine(nil)), ""},
		{"liste", sansNoms(string(motsMachines([]string{"web1", "db1"}))), "web1, db1"},
		{"résumé", sansNoms(string(motsMachines("web1, db1 et 4 <autres>"))), "web1, db1 et 4 &lt;autres&gt;"},
	} {
		if c.eu != c.attendu {
			t.Errorf("%s : %s", c.nom, c.eu)
		}
	}
	// Un nom vient parfois d'un log ou d'un équipement : jamais de balise.
	for _, h := range []string{string(nomMachine(`"><script>x</script>`)), string(nomDomaine(`"><script>x</script>`)), string(motsMachines(`"><script>x</script>`))} {
		if strings.Contains(h, "<script") || strings.Contains(h, `href=""`) {
			t.Errorf("nom pas échappé : %s", h)
		}
	}
}

func TestGarderNoms(t *testing.T) {
	t.Parallel()
	page := "a " + string(nomMachine("web1")) + " b " + string(nomMachine("switch")) + " c " + string(nomDomaine("exemple.fr")) + " d"
	lues := 0
	connus := func(domaine bool) map[string]bool {
		lues++
		return map[string]bool{"/machines/web1": !domaine}
	}
	if eu := string(garderNoms([]byte(page), connus)); eu != "a "+string(nomMachine("web1"))+" b switch c exemple.fr d" {
		t.Errorf("noms sans fiche : %s", eu)
	}
	if lues != 2 {
		t.Errorf("listes lues %d fois, une par sorte attendue", lues)
	}
	if eu := string(garderNoms([]byte(page), nil)); eu != "a web1 b switch c exemple.fr d" {
		t.Errorf("page sans liste : %s", eu)
	}
	lues = 0
	if garderNoms([]byte("<p>rien</p>"), connus); lues != 0 {
		t.Error("liste lue pour une page sans nom")
	}
	// Page coupée au milieu d'un lien : rendue telle quelle, sans boucle.
	if eu := string(garderNoms([]byte(classeNom+`" href="/machines/web1`), connus)); eu != classeNom+`" href="/machines/web1` {
		t.Errorf("page coupée : %s", eu)
	}
}

// L'icône d'une machine sans fiche disparaît (rien à écrire à sa place), et un
// compte limité n'a de lien que vers ses machines.
func TestFicheMachine(t *testing.T) {
	t.Parallel()
	icone := string(ficheMachine(i18n.FR, `a"b`))
	if !strings.Contains(icone, `aria-label="Fiche de la machine a&#34;b"`) || ficheMachine(i18n.FR, "") != "" {
		t.Errorf("icône : %s", icone)
	}
	if eu := string(garderNoms([]byte("x"+icone+"y"), nil)); eu != "xy" {
		t.Errorf("icône sans fiche : %s", eu)
	}
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "web1", "db1")
	limite := avecPerimetre(t.Context(), &perimetreReq{machines: map[string]bool{"web1": true}, noms: []string{"web1"}})
	if f := b.c.fichesConnues(limite, false); !f["/machines/web1"] || f["/machines/db1"] {
		t.Errorf("compte limité : %v", f)
	}
}

// Dans une vraie page : la machine connue a son lien, une machine supprimée
// reste en texte.
func TestNomsDansLesPages(t *testing.T) {
	t.Parallel()
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "web1")
	h := b.h.maintenant().Add(-time.Hour).Unix()
	b.executer(t, `INSERT INTO changements(machine, le, type, detail) VALUES ('web1', ?1, 'paquets', 'a 1 → 2'), ('partie', ?1, 'paquets', 'a 1 → 2')`, h)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(c, "/events")
	pageContient(t, corps, []string{`<span class="doux">` + string(nomMachine("web1")) + `</span>`, `<span class="doux">partie</span>`}, []string{classeNom + `" href="/machines/partie"`})
}

// Inventaire du tableau Proxmox : une VM suivie par un agent mène à sa fiche,
// les autres invités restent en texte.
func TestInvitesProxmoxEnLien(t *testing.T) {
	t.Parallel()
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "web1", "pve1")
	invite := func(id, nom string) serieTest {
		return serieTest{[]string{"__name__", "mirador_pve_invite_info", "instance", "pve1", "id", id, "type", "qemu", "nom", nom}, constante(1)}
	}
	b.metriquesSimulees(t, []serieTest{invite("101", "web1"), invite("102", "box-tv")})
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(c, "/dashboards/proxmox")
	pageContient(t, corps, []string{"<td class=\"\">" + string(nomMachine("web1")) + "</td>", "<td class=\"\">box-tv</td>"}, nil)
}
