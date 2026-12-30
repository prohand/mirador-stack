// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"fmt"
	"math"
	"os"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/paquets"
)

// Onglet « Mises à jour système » (SPEC § 233) : cases, rangement, machine
// ouverte avec « En attente depuis », vue Par paquet, pastille de l'onglet.
func TestPageMajSysteme(t *testing.T) {
	b := nouveauBanc(t)
	pq := func(m, nom, avant, apres, sec string) []string {
		return []string{"__name__", "apt_upgrade_package", "instance", m, "package", nom, "from", avant, "to", apres, "security", sec}
	}
	v := func(nom, m string) []string { return []string{"__name__", nom, "instance", m} }
	b.metriquesSimulees(t, []serieTest{
		// web1 : 1 sécurité + 1 normal, un nouveau paquet, redémarrage.
		{v("apt_upgrades_pending", "web1"), constante(2)},
		{v("apt_upgrades_security_pending", "web1"), constante(1)},
		{v("apt_upgrades_new_pending", "web1"), constante(1)},
		{v("node_reboot_required", "web1"), constante(1)},
		{v("apt_upgrades_calcule_le", "web1"), constante(float64(b.h.maintenant().Add(-2 * time.Hour).Unix()))},
		{pq("web1", "openssl", "3.0.15-1~deb12u1", "3.0.17-1~deb12u1", "1"), constante(1)},
		{pq("web1", "curl", "7.88.1-10+deb12u8", "7.88.1-10+deb12u12", "0"), constante(1)},
		{pq("web1", "linux-image-6.1.0-37-amd64", "", "6.1.140-1", "0"), constante(1)},
		// db1 : 2 normaux (curl à la même version que web1).
		{v("apt_upgrades_pending", "db1"), constante(2)},
		{v("apt_upgrades_security_pending", "db1"), constante(0)},
		{pq("db1", "curl", "7.88.1-10+deb12u9", "7.88.1-10+deb12u12", "0"), constante(1)},
		{pq("db1", "tzdata", "2025a-0+deb12u1", "2025b-0+deb12u1", "0"), constante(1)},
		// nas : à jour.
		{v("apt_upgrades_pending", "nas"), constante(0)},
		{v("apt_upgrades_security_pending", "nas"), constante(0)},
		// vieux : relevé en échec.
		{v("apt_upgrades_pending", "vieux"), constante(4)},
		{[]string{"__name__", "mirador_agent_mises_a_jour_echec", "instance", "vieux", "raison", "dpkg verrouillé"}, constante(1)},
		// rocky : RPM (commande dnf).
		{v("apt_upgrades_pending", "rocky"), constante(1)},
		{pq("rocky", "kernel", "5.14.0-503.el9", "5.14.0-570.el9_6", "0"), constante(1)},
	})
	b.machinesApprouvees(t, "web1", "db1", "nas", "vieux", "rocky", "windows")
	if _, err := b.db.Exec(`UPDATE machines SET version_agent = '1.0.0' WHERE nom = 'windows'`); err != nil {
		t.Fatal(err)
	}
	maint := b.h.maintenant()
	if _, err := b.c.db.Exec(`INSERT INTO paquets_attente VALUES ('web1', 'openssl', '3.0.15-1~deb12u1', 1, ?, 0),
		('web1', 'curl', '7.88.1-10+deb12u8', 0, ?, 1), ('db1', 'curl', '7.88.1-10+deb12u9', 0, ?, 0)`,
		maint.Add(-12*24*time.Hour).Unix(), maint.Add(-8*24*time.Hour).Unix(), maint.Add(-3*time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	cl, _ := b.premierAdmin("admin", mdpAdmin)

	code, corps, _ := b.get(cl, "/system-updates")
	if code != 200 {
		t.Fatalf("code %d", code)
	}
	for _, attendu := range []string{
		`class="actif" aria-current="page" href="/system-updates"`,                // onglet actif…
		`Mises à jour système <span class="pastille attention"`,                   // …avec sa pastille
		"<b>1 <i>machine</i></b>", "1 paquet · le plus ancien attend depuis 12 j", // case sécurité
		"9 paquets en tout", // 2 + 2 + 1 + 4 (« vieux » : dernier calcul réussi)
		`>Redémarrage nécessaire</small><b>1</b><span class="s">web1</span>`,
		"1 en échec : vieux", "« dpkg verrouillé »",
		`Toutes <b>5</b>`, `Sécurité <b>1</b>`, `Normales seulement <b>3</b>`, `Redémarrage <b>1</b>`, `À jour <b>1</b>`, `Relevé en échec <b>1</b>`,
		"1 machine à agent sans relevé des paquets", // windows
	} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("page : %q absent", attendu)
		}
	}
	// Sécurité d'abord.
	if i, j := strings.Index(corps, `id="m-web1"`), strings.Index(corps, `id="m-db1"`); i < 0 || j < 0 || i > j {
		t.Errorf("web1 (sécurité) avant db1 : %d %d", i, j)
	}
	if strings.Contains(corps, "majsys-detail") {
		t.Error("aucune machine ouverte par défaut")
	}

	// Machine ouverte : paquets, dates, nouveau paquet, commande.
	_, corps, _ = b.get(cl, "/system-updates?machine=web1")
	for _, attendu := range []string{
		`<strong>openssl</strong>`, `<span class="majsys-long">12 j</span>`, // sécurité de plus de 7 jours : en orange
		"8 j ou plus",                // daté au début de l'historique
		"linux-image-6.1.0-37-amd64", // nouveau paquet, à part
		`<code id="cmd-web1">sudo apt update &amp;&amp; sudo apt upgrade</code>`,
		`data-copier="#cmd-web1"`, `href="/machines/web1#paquets"`,
	} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("machine ouverte : %q absent", attendu)
		}
	}
	if strings.Index(corps, "<strong>openssl</strong>") > strings.Index(corps, "<strong>curl</strong>") {
		t.Error("openssl (sécurité) avant curl")
	}
	_, corps, _ = b.get(cl, "/system-updates?machine=rocky")
	if !strings.Contains(corps, `sudo dnf upgrade</code>`) {
		t.Error("rocky : commande dnf attendue (versions .el9)")
	}

	// Filtre : à jour seulement.
	_, corps, _ = b.get(cl, "/system-updates?filtre=ajour")
	if !strings.Contains(corps, `id="m-nas"`) || strings.Contains(corps, `id="m-web1"`) {
		t.Error("filtre « à jour » : nas seule")
	}
	// Recherche sur un nom de paquet.
	_, corps, _ = b.get(cl, "/system-updates?q=tzdata")
	if !strings.Contains(corps, `id="m-db1"`) || strings.Contains(corps, `id="m-web1"`) {
		t.Error("recherche « tzdata » : db1 seule")
	}

	// Vue Par paquet : curl réunit web1 et db1 ; la date la plus ancienne.
	_, corps, _ = b.get(cl, "/system-updates?vue=paquets")
	corps = sansNoms(corps)
	for _, attendu := range []string{`Tous <b>5</b>`, `Sécurité <b>1</b>`, `Normaux <b>4</b>`, // dont le nouveau paquet
		`<b>2</b> <small class="doux">db1, web1</small>`, `aria-current="page">Par paquet`} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("vue par paquet : %q absent", attendu)
		}
	}
	if strings.Index(corps, "<strong>openssl</strong>") > strings.Index(corps, "<strong>curl</strong>") {
		t.Error("vue par paquet : sécurité d'abord")
	}
	_, corps, _ = b.get(cl, "/system-updates?vue=paquets&paquet="+"curl%7C7.88.1-10%2Bdeb12u12")
	for _, attendu := range []string{"sudo apt update &amp;&amp; sudo apt install --only-upgrade curl",
		`data-copier-json="db1
web1"`, "7.88.1-10&#43;deb12u9"} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("paquet ouvert : %q absent", attendu)
		}
	}

	// Page Machines : la case sécurité mène à l'onglet ; pastille sur les
	// autres onglets de Machines.
	_, corps, _ = b.get(cl, "/machines")
	if !strings.Contains(corps, `href="/system-updates?filtre=securite"`) {
		t.Error("case « Mises à jour de sécurité » : lien vers l'onglet")
	}
	_, corps, _ = b.get(cl, "/updates")
	if !strings.Contains(corps, `Mises à jour système <span class="pastille attention"`) {
		t.Error("pastille sur l'onglet depuis la page des agents")
	}
}

// Gestionnaire deviné d'après les versions, et commande d'un paquet.
func TestCommandesMajSysteme(t *testing.T) {
	for v, g := range map[string]string{"3.0.17-1~deb12u1": "apt", "5.14.0-570.el9_6": "dnf", "6.12.4-200.fc41": "dnf",
		"1.2.13-150500.4.3.1": "zypper", "2.38-lp156.2.1": "zypper", "2025b": "apt"} {
		if r := gestionnaireDe(v); r != g {
			t.Errorf("%s : %s, attendu %s", v, r, g)
		}
	}
	if c := commandePaquet("apt", "openssl; rm -rf /"); c != "" {
		t.Errorf("nom de paquet douteux : aucune commande, eu %q", c)
	}
	if c := commandePaquet("zypper", "libxml2-2"); c != "sudo zypper update libxml2-2" {
		t.Error(c)
	}
}

// Durée d'attente : jours entiers au-delà de 2 jours, « ou plus » si la
// date est le début de l'historique lu, orange au-delà de 7 jours pour la
// sécurité seulement.
func TestTexteAttente(t *testing.T) {
	t0 := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	cas := []struct {
		a         paquets.Attente
		texte     string
		long      bool
		texteAngl string
	}{
		{paquets.Attente{Depuis: t0.Add(-90 * time.Minute)}, "1 h 30", false, "1 h 30"},
		{paquets.Attente{Depuis: t0.Add(-12*24*time.Hour - 3*time.Hour), Securite: true}, "12 j", true, "12 d"},
		{paquets.Attente{Depuis: t0.Add(-12 * 24 * time.Hour)}, "12 j", false, "12 d"},
		{paquets.Attente{Depuis: t0.Add(-7 * 24 * time.Hour), AuMoins: true}, "7 j ou plus", false, "7 d or more"},
	}
	for _, c := range cas {
		if txt, long := texteAttente(i18n.FR, c.a, true, t0); txt != c.texte || long != c.long {
			t.Errorf("%+v : %q %v, attendu %q %v", c.a, txt, long, c.texte, c.long)
		}
		if txt, _ := texteAttente(i18n.EN, c.a, true, t0); txt != c.texteAngl {
			t.Errorf("anglais %+v : %q, attendu %q", c.a, txt, c.texteAngl)
		}
	}
	if txt, _ := texteAttente(i18n.FR, paquets.Attente{}, false, t0); txt != "" {
		t.Errorf("pas encore noté : vide, eu %q", txt)
	}
}

// Grand parc : 11 machines × 200 paquets = 2 200 séries, au-delà de la
// limite du lecteur (2 000) : la vue Par paquet lit par lots et voit tout.
func TestPageMajSystemeGrandParc(t *testing.T) {
	b := nouveauBanc(t)
	dernier := func(k int) float64 { // un point les 5 dernières minutes
		if k < 25*120-10 {
			return math.NaN()
		}
		return 1
	}
	var series []serieTest
	var noms []string
	for i := range 11 {
		m := fmt.Sprintf("m%02d", i)
		noms = append(noms, m)
		series = append(series, serieTest{[]string{"__name__", "apt_upgrades_pending", "instance", m}, constante(200)})
		for p := range 200 {
			series = append(series, serieTest{[]string{"__name__", "apt_upgrade_package", "instance", m,
				"package", fmt.Sprintf("p%03d", p), "from", "1", "to", "2", "security", "0"}, dernier})
		}
	}
	b.metriquesSimulees(t, series)
	b.machinesApprouvees(t, noms...)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	code, corps, _ := b.get(cl, "/system-updates?vue=paquets")
	if code != 200 {
		t.Fatalf("code %d", code)
	}
	if !strings.Contains(corps, `Tous <b>200</b>`) || !strings.Contains(corps, "<b>11</b>") {
		t.Errorf("vue Par paquet incomplète : %s", corps[strings.Index(corps, "filtres-maj"):][:600])
	}
}

// TestMesureMajSysteme (MESURE_PAQUETS=1) : durée de la page pour 50
// machines × 50 paquets (cache des requêtes vidé à chaque appel).
//
//	MESURE_PAQUETS=1 go test ./internal/server/console -run TestMesureMajSysteme -v
func TestMesureMajSysteme(t *testing.T) {
	if os.Getenv("MESURE_PAQUETS") == "" {
		t.Skip("MESURE_PAQUETS non défini")
	}
	b := nouveauBanc(t)
	dernier := func(k int) float64 {
		if k < 25*120-10 {
			return math.NaN()
		}
		return 1
	}
	var series []serieTest
	var noms []string
	for i := range 50 {
		m := fmt.Sprintf("m%02d", i)
		noms = append(noms, m)
		series = append(series, serieTest{[]string{"__name__", "apt_upgrades_pending", "instance", m}, constante(50)},
			serieTest{[]string{"__name__", "apt_upgrades_security_pending", "instance", m}, constante(5)})
		for p := range 50 {
			series = append(series, serieTest{[]string{"__name__", "apt_upgrade_package", "instance", m,
				"package", fmt.Sprintf("p%03d", p), "from", "1", "to", "2", "security", fmt.Sprint(p % 10 / 9)}, dernier})
		}
	}
	b.metriquesSimulees(t, series)
	b.machinesApprouvees(t, noms...)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	for _, u := range []string{"/system-updates", "/system-updates?machine=m07", "/system-updates?vue=paquets", "/machines"} {
		var total time.Duration
		var taille int
		for range 10 {
			b.c.cache.mu.Lock()
			clear(b.c.cache.tout)
			b.c.cache.mu.Unlock()
			debut := time.Now()
			code, corps, _ := b.get(cl, u)
			total += time.Since(debut)
			if code != 200 {
				t.Fatalf("%s : code %d", u, code)
			}
			taille = len(corps)
		}
		t.Logf("%-32s %6.1f ms  %4d Kio", u, float64(total.Microseconds())/10000, taille/1024)
	}
}
