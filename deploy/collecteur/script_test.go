// SPDX-License-Identifier: GPL-3.0-or-later

package installcollecteur

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"mirador-stack/internal/agent/config"
)

// unite : texte d'une unité écrite par le script (fonction unite_NOM).
func unite(t *testing.T, nom string) string {
	t.Helper()
	_, reste, ok := strings.Cut(string(Script), "\n"+nom+"() {\n  cat <<'EOF'\n")
	texte, _, fin := strings.Cut(reste, "\nEOF\n")
	if !ok || !fin {
		t.Fatalf("fonction %s introuvable", nom)
	}
	return texte
}

func lignes(u, cle string) (out []string) {
	for _, m := range regexp.MustCompile(`(?m)^`+cle+`=(.*)$`).FindAllStringSubmatch(u, -1) {
		out = append(out, m[1])
	}
	return out
}

// Écoutes permises par le service systemd (SPEC § 146) : le seul port UDP
// ouvert est celui du NetFlow, le même que celui imposé par la
// configuration ; tout le reste de l'UDP (sauf le port 0 du SNMP) et les
// ports TCP privilégiés restent refusés.
func TestEcoutesDuService(t *testing.T) {
	s := unite(t, "unite_collecteur")
	if permis := lignes(s, "SocketBindAllow"); len(permis) != 1 || permis[0] != "udp:"+strconv.Itoa(config.PortNetFlow) {
		t.Fatalf("SocketBindAllow : %v (udp:%d seul attendu)", permis, config.PortNetFlow)
	}
	// « any » casserait le SNMP (bind explicite sur le port 0).
	if l := lignes(s, "SocketBindDeny"); !slices.Equal(l, []string{"udp:1-65535", "tcp:1-1023"}) {
		t.Errorf("SocketBindDeny : %v", l)
	}
}

// Droits de chaque service : aucun, sauf la recherche DHCP (SPEC § 409),
// qui n'a que le port réservé UDP 68, sur option.
func TestDroitsDesServices(t *testing.T) {
	const port = "CAP_NET_BIND_SERVICE"
	for nom, droits := range map[string]string{"unite_collecteur": "", "unite_retour": "", "unite_processus": "", "unite_dhcp": port} {
		u := unite(t, nom)
		for _, cle := range []string{"CapabilityBoundingSet", "AmbientCapabilities"} {
			if l := lignes(u, cle); len(l) != 1 || l[0] != droits {
				t.Errorf("%s, %s : %v", nom, cle, l)
			}
		}
		if len(lignes(u, "User")) != 1 || lignes(u, "User")[0] == "root" || !slices.Equal(lignes(u, "NoNewPrivileges"), []string{"yes"}) {
			t.Errorf("%s : compte ou NoNewPrivileges", nom)
		}
	}
	u := unite(t, "unite_dhcp")
	if !slices.Equal(lignes(u, "SocketBindAllow"), []string{"udp:68"}) || !slices.Equal(lignes(u, "SocketBindDeny"), []string{"any"}) {
		t.Error("recherche DHCP : autre port que UDP 68 permis")
	}
	if !strings.Contains(string(Script), `DHCP=""`) || strings.Contains(string(Script), `: "${DHCP:=oui}"`) {
		t.Error("recherche DHCP : doit rester une option")
	}
}

// TestGardeFousLiens : root ne suit jamais un lien posé par le collecteur
// dans ses dossiers (SPEC § 181, revue du 10/12) : bin créé sous son
// identité, refus des liens, -verifier lancé depuis la copie root, token lu
// sous son identité, version en place prise d'une source root.
func TestGardeFousLiens(t *testing.T) {
	s := string(Script)
	for _, attendu := range []string{
		`dossier_sans_lien "$VARLIB"`,
		`dossier_sans_lien "$BIN_DIR"`,
		// Commandes sous l'identité du service, sans le terminal de root (SPEC § 435).
		`sous_compte() { setsid -w runuser -u "$UTILISATEUR" -- "$@"; }`,
		`sous_compte sh -c 'if [ ! -d "$1" ]; then mkdir -m 0750 -- "$1"; fi && chmod 0750 -- "$1"' sh "$BIN_DIR"`,
		`sous_compte "$ESSAI/mirador-collector" -verifier`,
		`sous_compte head -c 4096 -- "$1"`,
		`AUTH=$(secret_collecteur "$VARLIB/token")`,
		`"$BIN_PROC" -version`,
		`EN_PLACE=$(plus_recente "$EN_PLACE" "$LIEN_COLL")`,
	} {
		if !strings.Contains(s, attendu) {
			t.Errorf("garde-fou absent : %s", attendu)
		}
	}
	interdits := []*regexp.Regexp{
		regexp.MustCompile(`install -d[^|;&]*"\$BIN_DIR"`),
		regexp.MustCompile(`"\$BIN_DIR/current" -verifier`),
		regexp.MustCompile(`"\$BIN_DIR"/\*|"\$BIN_DIR"/[a-z]`),
		regexp.MustCompile(`< "\$VARLIB/`),
		regexp.MustCompile(`-s "\$VARLIB/`),
	}
	for _, l := range strings.Split(s, "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), "#") {
			continue
		}
		for _, re := range interdits {
			if re.MatchString(l) {
				t.Errorf("tournure dangereuse (%s) : %s", re, strings.TrimSpace(l))
			}
		}
		if strings.Contains(l, "readlink") && !strings.Contains(l, "sous_compte readlink ") {
			t.Errorf("readlink lancé par root : %s", strings.TrimSpace(l))
		}
	}
	// Essai réel de dossier_sans_lien : un lien vers un dossier de root
	// est refusé, un vrai dossier accepté.
	if _, err := exec.LookPath("bash"); err != nil {
		return
	}
	debut := strings.Index(s, "dossier_sans_lien() {\n")
	if debut < 0 {
		t.Fatal("fonction dossier_sans_lien introuvable")
	}
	fin := strings.Index(s[debut:], "\n}\n")
	if fin < 0 {
		t.Fatal("fin de dossier_sans_lien introuvable")
	}
	f := s[debut : debut+fin+2]
	d := t.TempDir()
	if err := os.Symlink(d, filepath.Join(d, "lien")); err != nil {
		t.Fatal(err)
	}
	for nom, attendu := range map[string]string{".": "ok", "lien": "refus"} {
		code := `die() { echo refus; exit 0; }` + "\n" + f + "\n" + `dossier_sans_lien "$1"; echo ok`
		sortie, err := exec.Command("bash", "-c", code, "test", filepath.Join(d, nom)).CombinedOutput() // #nosec G204 -- code du dépôt
		if err != nil {
			t.Fatalf("%s : %v\n%s", nom, err, sortie)
		}
		if g := strings.TrimSpace(string(sortie)); g != attendu {
			t.Errorf("dossier_sans_lien %s = %s, attendu %s", nom, g, attendu)
		}
	}
}
