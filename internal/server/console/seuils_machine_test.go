// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"net/url"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/modeles"
)

// Seuils par machine (demande du 10/12) : bouton « Seuils d'alerte » en
// haut de la page de la machine, page des seuils qui dit clairement qu'ils
// ne valent que pour cette machine, nouveaux seuils réglables du modèle
// Linux (trafic sortant, erreurs réseau, swap, I/O disque).
func TestSeuilsParMachine(t *testing.T) {
	b := nouveauBanc(t)
	c, secret := b.premierAdmin("admin", mdpAdmin)
	ctx := context.Background()
	if _, err := b.c.db.Exec(`INSERT INTO machines(nom, statut, type, groupe, cree_le) VALUES ('web1', 'approuvee', 'agent', 'web', 1)`); err != nil {
		t.Fatal(err)
	}
	id, _ := flotte.IDMachine(ctx, b.c.db, "web1")
	csrf := b.csrf(c, "/machines/web1")
	if _, corps, _ := b.get(c, "/machines/web1"); strings.Contains(corps, ">Seuils d'alerte<") {
		t.Error("bouton Seuils sans modèle appliqué")
	}
	b.h.avancer(31 * time.Second)
	b.post(c, "/machines/web1", url.Values{"csrf": {csrf}, "action": {"modeles"}, "m": {"linux"}, "code": {b.code(secret)}})
	_, corps, _ := b.get(c, "/machines/web1")
	if !strings.Contains(corps, `href="/machines/web1/templates/linux"`) || !strings.Contains(corps, ">Seuils d'alerte<") {
		t.Fatal("bouton « Seuils d'alerte » absent de la page de la machine")
	}
	// Capture du 10/12 : le bouton reste en haut à droite (titre-machine).
	if !strings.Contains(corps, `class="titre-page titre-machine"`) {
		t.Error("titre de la machine sans la classe titre-machine")
	}
	_, corps, _ = b.get(c, "/machines/web1/templates/linux")
	for _, x := range []string{"Seuils de la machine web1 seulement", `href="/templates#linux"`, `name="p.trafic_sortant_mbits"`,
		`name="p.erreurs_reseau_s"`, `name="p.swap_pages_s"`, `name="p.io_disque_pct"`} {
		if !strings.Contains(corps, x) {
			t.Errorf("page des seuils : %q absent", x)
		}
	}
	// Nouveau seuil réglé pour cette machine seulement.
	b.post(c, "/machines/web1/templates/linux", url.Values{"csrf": {csrf}, "p.trafic_sortant_mbits": {"300"}, "p.io_disque_pct": {"75"}})
	effs, _ := modeles.Effectifs(ctx, b.c.db, id, "web")
	if len(effs) != 1 || effs[0].Parametres["trafic_sortant_mbits"] != 300 || effs[0].Parametres["io_disque_pct"] != 75 || effs[0].Parametres["swap_pages_s"] != 100 {
		t.Fatalf("seuils : %+v", effs)
	}
}

// Modèle Linux : les seuils autrefois fixes passent par le seuil de chaque
// machine ; la nouvelle règle de trafic sortant existe ; les textes sont
// traduits.
func TestModeleLinuxNouveauxSeuils(t *testing.T) {
	m := modeles.Trouver("linux")
	if m == nil {
		t.Fatal("modèle linux absent")
	}
	attendus := map[string]string{"LinuxSwapIntensif": "swap_pages_s", "LinuxIoDisqueSature": "io_disque_pct",
		"LinuxErreursReseau": "erreurs_reseau_s", "LinuxTraficSortantEleve": "trafic_sortant_mbits"}
	for _, r := range m.Regles {
		if p, ok := attendus[r.Nom]; ok {
			if !strings.Contains(m.ExprRegle(r), `parametre="`+p+`"`) {
				t.Errorf("%s : seuil %s non utilisé", r.Nom, p)
			}
			delete(attendus, r.Nom)
		}
	}
	if len(attendus) != 0 {
		t.Errorf("règles absentes : %v", attendus)
	}
	for _, p := range m.Parametres {
		if i18n.Message(i18n.EN, p.Titre) == p.Titre || (p.Unite != "" && p.Unite != "Mbit/s" && p.Unite != "%" && i18n.Message(i18n.EN, p.Unite) == p.Unite) {
			t.Errorf("seuil %s : texte non traduit", p.Nom)
		}
	}
	for fr, en := range map[string]string{
		"Disque sda occupé à 95.3 % du temps sur web1":      "Disk sda busy 95.3 % of the time on web1",
		"Trafic sortant élevé sur eth0 (web1) : 850 Mbit/s": "High outbound traffic on eth0 (web1): 850 Mbit/s",
	} {
		if got := i18n.Message(i18n.EN, fr); got != en {
			t.Errorf("traduction de %q : %q", fr, got)
		}
	}
}
