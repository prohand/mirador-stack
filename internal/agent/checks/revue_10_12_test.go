// SPDX-License-Identifier: GPL-3.0-or-later

package checks

// Tests de la revue du 10/12 (SPEC § 181) : motif des checks fichier borné,
// relais Docker et métadonnées des clouds refusés aux checks réseau.

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mirador-stack/internal/agent/config"
)

// Joker dans un dossier : refusé à la validation ET au moment du check
// (configuration d'un agent plus ancien gardée sur disque).
func TestFichierJokerDansDossierRefuse(t *testing.T) {
	d := t.TempDir()
	if err := os.MkdirAll(filepath.Join(d, "a"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d, "a", "x.tar"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	cible := filepath.Join(d, "*", "x.tar")
	if err := config.ValiderCible("fichier", cible); err == nil {
		t.Error("joker dans un dossier accepté par la validation")
	}
	for _, c := range []string{"/*/*/*/*/*/*", "/srv/*/sauv.tar", "/srv/sauv[/x.tar", `/srv/a\b/x`, "/srv/[a-"} {
		if err := config.ValiderCible("fichier", c); err == nil {
			t.Errorf("%s accepté", c)
		}
	}
	for _, c := range []string{"/srv/sauvegardes/*.tar.gz", "/var/backups/db-????.sql", "/srv/f[0-9].log", "/etc/hostname"} {
		if err := config.ValiderCible("fichier", c); err != nil {
			t.Errorf("%s refusé : %v", c, err)
		}
	}
	r := checkFichier(context.Background(), config.Check{Type: "fichier", Nom: "x", Cible: cible}, time.Now())
	if r.ok {
		t.Errorf("joker dans un dossier suivi à l'exécution : %+v", r)
	}
}

// Motif dans le nom : plusieurs paquets de noms lus, le plus récent gardé ;
// délai dépassé : parcours arrêté et signalé incomplet.
func TestFichierMotifBorne(t *testing.T) {
	d := t.TempDir()
	base := time.Now().Add(-48 * time.Hour)
	for i := range 3 * paquetNoms {
		f := filepath.Join(d, fmt.Sprintf("sauv-%04d.tar", i))
		if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		_ = os.Chtimes(f, base.Add(time.Duration(i)*time.Minute), base.Add(time.Duration(i)*time.Minute))
	}
	_ = os.WriteFile(filepath.Join(d, "autre.txt"), []byte("plus récent mais hors motif"), 0o600)
	maintenant := base.Add(time.Duration(3*paquetNoms-1)*time.Minute + time.Hour)
	c := config.Check{Type: "fichier", Nom: "sauv", Cible: filepath.Join(d, "sauv-*.tar")}
	r := checkFichier(context.Background(), c, maintenant)
	if !r.ok || int(r.valeur["mirador_check_fichier_age_secondes"]+0.5) != 3600 || r.valeur["mirador_check_fichier_incomplet"] != 0 {
		t.Errorf("plus récent mal trouvé : %+v", r)
	}
	ctx, fin := context.WithCancel(context.Background())
	fin()
	r = checkFichier(ctx, c, maintenant)
	if r.ok || r.valeur["mirador_check_fichier_incomplet"] != 1 {
		t.Errorf("délai dépassé : parcours non arrêté : %+v", r)
	}
	// Sans joker : le chemin tel quel.
	r = checkFichier(context.Background(), config.Check{Type: "fichier", Nom: "f", Cible: filepath.Join(d, "autre.txt")}, time.Now())
	if !r.ok {
		t.Errorf("fichier sans joker : %+v", r)
	}
}

// Relais Docker de l'agent et métadonnées hors lien local : refusés ; le
// reste de la machine et du LAN : permis.
func TestRelaisDockerEtMetadonneesRefuses(t *testing.T) {
	pont := netip.MustParsePrefix("10.99.0.0/29")
	ref := nouveauRefus("http://127.0.0.1:12375")
	ref.pont = func() []netip.Prefix { return []netip.Prefix{pont} }
	refuses := []string{
		"127.0.0.1:12375", "127.0.0.2:12375", "[::1]:12375", "0.0.0.0:12375", "[::ffff:127.0.0.1]:12375",
		"172.31.254.2:2375",              // relais, plage par défaut
		"10.99.0.2:2375", "10.99.0.2:80", // réseau du pont br-mirador (plage choisie à l'installation)
		"[fd00:ec2::254]:80", "100.100.100.200:80", "192.0.0.192:80", "168.63.129.16:80",
		"169.254.169.254:80", "[fe80::1]:80",
	}
	for _, a := range refuses {
		if err := numeroteur(ref).Control("tcp", a, nil); err == nil {
			t.Errorf("%s permis", a)
		}
	}
	permis := []string{"127.0.0.1:80", "127.0.0.1:2375", "192.168.1.10:12375", "10.99.0.9:80", "172.31.254.2:80", "[2001:db8::1]:443"}
	for _, a := range permis {
		if err := numeroteur(ref).Control("tcp", a, nil); err != nil {
			t.Errorf("%s refusé : %v", a, err)
		}
	}
	// Relais en socket Unix : aucun port local refusé.
	if r := nouveauRefus("unix:///run/docker-proxy.sock"); r.portLocal != 0 {
		t.Errorf("port pour un socket Unix : %d", r.portLocal)
	}
	if !metadonnees(net.ParseIP("100.100.100.200")) || metadonnees(net.ParseIP("100.100.100.201")) {
		t.Error("métadonnées mal reconnues")
	}
}

// Check tcp réel vers le relais : refusé avant toute connexion.
func TestCheckTCPRelaisRefuse(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skip(err)
	}
	defer l.Close()
	_, port, _ := net.SplitHostPort(l.Addr().String())
	m := NouveauAvec(nil, "/proc", Options{Docker: "http://127.0.0.1:" + port})
	ctx, fin := context.WithTimeout(context.Background(), 3*time.Second)
	defer fin()
	if r := checkTCP(ctx, config.Check{Type: "tcp", Nom: "relais", Cible: l.Addr().String()}, m.ref); r.ok {
		t.Error("check tcp vers le relais Docker : ok")
	}
	if r := checkHTTP(ctx, config.Check{Type: "http", Nom: "relais", Cible: "http://" + l.Addr().String() + "/containers/json"}, m.ref); r.ok {
		t.Error("check http vers le relais Docker : ok")
	}
	if r := checkTCP(ctx, config.Check{Type: "tcp", Nom: "autre", Cible: l.Addr().String()}, refus{}); !r.ok {
		t.Error("même port sans relais configuré : refusé")
	}
}
