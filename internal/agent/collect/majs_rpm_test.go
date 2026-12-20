// SPDX-License-Identifier: GPL-3.0-or-later

package collect

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Extraits réels (09/12) : « dnf -C -q check-update » puis « --security »,
// sans droits root. Rocky 9 (dnf 4) : ligne vide en tête ; un nom long
// coupé à la ligne (dnf 4) et une partie « Obsoleting » ajoutés à la main.
const sortieDnf4 = `
curl-minimal.x86_64                 7.76.1-44.el9_9.1                     baseos
expat.x86_64                        2.5.0-9.el9_9.8                       baseos
python3-un-nom-de-paquet-tres-long-pour-la-colonne.noarch
                                    1.2.3-4.el9                           appstream
vim-minimal.x86_64                  2:8.2.2637-44.el9_9                   baseos
Obsoleting Packages
grub2-tools.x86_64                  1:2.06-104.el9_9                      baseos
    grub2-tools.x86_64              1:2.06-94.el9                         @anaconda
` + "\n" + separateurSecurite + `

curl-minimal.x86_64                   7.76.1-44.el9_9.1                   baseos
expat.x86_64                          2.5.0-9.el9_9.8                     baseos
`

// Fedora 45 (dnf5) : ligne « Upgrades » en tête.
const sortieDnf5 = `Upgrades
audit-libs.x86_64                    4.2.2-2.fc45      updates
curl.x86_64                          8.21.0-12.fc45    updates
dnf5.x86_64                          5.4.9.0-1.fc45    updates
` + separateurSecurite + `
Upgrades
curl.x86_64          8.21.0-12.fc45 updates
`

func TestLireDnf(t *testing.T) {
	ps, total, sec, neufs := lireDnf([]byte(sortieDnf4))
	if total != 4 || sec != 2 || neufs != 0 || len(ps) != 4 {
		t.Fatalf("dnf 4 : total=%d sécurité=%d nouveaux=%d liste=%d, attendu 4, 2, 0, 4", total, sec, neufs, len(ps))
	}
	if ps[0] != (paquetAJour{nom: "curl-minimal", apres: "7.76.1-44.el9_9.1", securite: true}) {
		t.Errorf("premier paquet : %+v", ps[0])
	}
	if ps[2].nom != "python3-un-nom-de-paquet-tres-long-pour-la-colonne" || ps[2].apres != "1.2.3-4.el9" || ps[2].securite {
		t.Errorf("nom coupé à la ligne mal lu : %+v", ps[2])
	}
	if ps[3].apres != "2:8.2.2637-44.el9_9" {
		t.Errorf("époque perdue : %+v", ps[3])
	}
	_, total, sec, _ = lireDnf([]byte(sortieDnf5))
	if total != 3 || sec != 1 {
		t.Errorf("dnf5 : total=%d sécurité=%d, attendu 3 et 1", total, sec)
	}
	if _, total, sec, _ := lireDnf(nil); total != 0 || sec != 0 {
		t.Error("sortie vide : 0 attendu")
	}
}

// Extrait réel (openSUSE Leap 16, zypper 1.14) raccourci.
const sortieZypper = `<?xml version='1.0'?>
<stream>
<message type="info">Loading repository data...</message>
<message type="info">Reading installed packages...</message>
<update-status version="0.6">
<update-list>
<update kind="package" name="patterns-base-fips" edition="20241218+leap-lp160.1.1" arch="x86_64" edition-old="20241218-lp160.5.1"><summary>FIPS 140-3</summary><description>x</description><license/><source url="http://cdn.opensuse.org/x" alias="repo-oss"/></update>
<update kind="package" name="openssl-3" edition="3.5.0-160000.3.1" arch="x86_64" edition-old="3.5.0-160000.2.2"><summary>s</summary><description>d &amp; e</description><license/></update>
</update-list>
</update-status>
</stream>
` + separateurSecurite + `
<?xml version='1.0'?>
<stream>
<update-status version="0.6">
<update-list>
<update kind="patch" name="openSUSE-Leap-16.0-1126" edition="1" arch="noarch" status="needed" category="recommended" severity="moderate"><summary>r</summary></update>
<update kind="patch" name="openSUSE-Leap-16.0-1200" edition="1" arch="noarch" status="needed" category="security" severity="important"><summary>s</summary></update>
<update kind="patch" name="openSUSE-Leap-16.0-1100" edition="1" arch="noarch" status="applied" category="security" severity="important"><summary>s</summary></update>
</update-list>
</update-status>
</stream>
`

func TestLireZypper(t *testing.T) {
	ps, total, sec, _ := lireZypper([]byte(sortieZypper))
	if total != 2 || sec != 1 || len(ps) != 2 {
		t.Fatalf("total=%d sécurité=%d liste=%d, attendu 2, 1, 2", total, sec, len(ps))
	}
	if ps[1] != (paquetAJour{nom: "openssl-3", avant: "3.5.0-160000.2.2", apres: "3.5.0-160000.3.1"}) {
		t.Errorf("paquet : %+v", ps[1])
	}
	if _, total, sec, _ := lireZypper([]byte("pas du xml")); total != 0 || sec != 0 {
		t.Error("sortie illisible : 0 attendu")
	}
}

func TestChoisirGestionnaire(t *testing.T) {
	for _, c := range []struct {
		present []string
		attendu string
	}{
		{[]string{cheminAptGet, cheminDnf}, cheminAptGet}, // apt d'abord
		{[]string{cheminDnf, cheminZypper}, cheminDnf},
		{[]string{cheminZypper}, cheminZypper},
		{nil, cheminAptGet},
	} {
		m := &MisesAJour{commande: cheminAptGet, fichierRedemarrage: "/run/reboot-required", analyser: lireMisesAJour}
		m.choisirGestionnaire(func(chemin string) bool {
			for _, p := range c.present {
				if p == chemin {
					return true
				}
			}
			return false
		})
		if m.commande != c.attendu {
			t.Errorf("%v : %s, attendu %s", c.present, m.commande, c.attendu)
		}
		if c.attendu == cheminDnf && m.redemarrage == nil {
			t.Error("dnf : redémarrage d'après les noyaux attendu")
		}
		if c.attendu == cheminZypper && m.fichierRedemarrage != "/run/reboot-needed" {
			t.Error("zypper : /run/reboot-needed attendu")
		}
	}
}

func TestRedemarrageNoyau(t *testing.T) {
	dir := t.TempDir()
	noyau := func(nom string, age time.Duration) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(dir, nom), 0o755); err != nil {
			t.Fatal(err)
		}
		f := filepath.Join(dir, nom, "modules.dep")
		if err := os.WriteFile(f, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		d := time.Now().Add(-age)
		if err := os.Chtimes(f, d, d); err != nil {
			t.Fatal(err)
		}
	}
	courant := "5.14.0-500.el9.x86_64"
	f := redemarrageNoyau(dir, func() string { return courant })
	if _, connu := f(); connu {
		t.Error("aucun noyau : inconnu attendu")
	}
	noyau(courant, 48*time.Hour)
	if requis, connu := f(); !connu || requis {
		t.Errorf("seul noyau en marche : requis=%v connu=%v", requis, connu)
	}
	if err := os.MkdirAll(filepath.Join(dir, "5.14.0-400.el9.x86_64"), 0o755); err != nil { // reste vide
		t.Fatal(err)
	}
	noyau("5.14.0-611.el9.x86_64", time.Hour) // installé après le démarrage
	if requis, connu := f(); !connu || !requis {
		t.Errorf("nouveau noyau : requis=%v connu=%v", requis, connu)
	}
}

func TestDossierPaquets(t *testing.T) {
	t.Setenv("STATE_DIRECTORY", "/var/lib/mirador-agent:/autre")
	if d := dossierPaquets(); d != "/var/lib/mirador-agent/paquets" {
		t.Errorf("dossier : %s", d)
	}
}

// TestPaquetsReel lance la vraie mesure si dnf ou zypper est présent (CI :
// conteneurs Rocky, Fedora, openSUSE, sans droits root).
func TestPaquetsReel(t *testing.T) {
	m := NewMisesAJour()
	m.statutDpkg = ""
	if m.commande == cheminAptGet {
		t.Skip("ni dnf ni zypper")
	}
	ctx, annuler := context.WithTimeout(context.Background(), time.Minute)
	defer annuler()
	sortie, err := m.lancer(ctx)
	if err != nil {
		t.Fatalf("%s : %v", m.commande, err)
	}
	ps, total, sec, _ := m.analyser(sortie)
	t.Logf("%s : %d mises à jour, dont %d de sécurité ; premières : %+v", m.commande, total, sec, ps[:min(3, len(ps))])
	if m.redemarrage != nil {
		requis, connu := m.redemarrage()
		t.Logf("redémarrage : requis=%v connu=%v", requis, connu)
	}
}
