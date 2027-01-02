// SPDX-License-Identifier: GPL-3.0-or-later

package installagent

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"

	installcollecteur "mirador-stack/deploy/collecteur"
	"mirador-stack/internal/protocole"
	"mirador-stack/internal/release"
)

// TestScriptSyntaxe : le script embarqué est du bash valide (bash -n).
func TestScriptSyntaxe(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash absent")
	}
	cmd := exec.Command("bash", "-n", "mirador-agent-install.sh")
	if sortie, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("bash -n : %v\n%s", err, sortie)
	}
}

// fonctionScript : texte d'une fonction du script (de « nom() { » à « } »).
func fonctionScript(t *testing.T, nom string) string {
	t.Helper()
	lignes := strings.Split(string(Script), "\n")
	for i, l := range lignes {
		if l != nom+"() {" {
			continue
		}
		for j := i + 1; j < len(lignes); j++ {
			if lignes[j] == "}" {
				return strings.Join(lignes[i:j+1], "\n")
			}
		}
	}
	t.Fatalf("fonction %s introuvable dans le script", nom)
	return ""
}

// TestPlageRelais : plage du relais Docker (SPEC § 126) : privée, /24 à
// /29, alignée ; passerelle .1 et relais .2 du bloc.
func TestPlageRelais(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash absent")
	}
	f := fonctionScript(t, "plage_relais")
	cas := []struct {
		plage, attendu string // attendu : "passerelle relais", ou "refus"
	}{
		{"172.31.254.0/29", "172.31.254.1 172.31.254.2"},
		{"10.99.0.8/29", "10.99.0.9 10.99.0.10"},
		{"192.168.200.0/24", "192.168.200.1 192.168.200.2"},
		{"172.254.254.0/29", "refus"}, // publique (hors 172.16/12)
		{"172.15.0.0/29", "refus"},
		{"8.8.8.0/29", "refus"},
		{"10.99.0.4/29", "refus"}, // pas au début d'un bloc /29
		{"300.1.1.0/29", "refus"},
		{"172.31.254.0/30", "refus"},
		{"172.31.254.0/29x", "refus"},
		{"", "refus"},
	}
	for _, c := range cas {
		code := `die() { echo refus; exit 0; }` + "\n" + f + "\n" +
			`plage_relais "$1"; echo "$PROXY_PASSERELLE $PROXY_IP"`
		sortie, err := exec.Command("bash", "-c", code, "test", c.plage).CombinedOutput() // #nosec G204 -- code du dépôt, plage de test
		if err != nil {
			t.Fatalf("%q : %v\n%s", c.plage, err, sortie)
		}
		if g := strings.TrimSpace(string(sortie)); g != c.attendu {
			t.Errorf("plage_relais %q = %q, attendu %q", c.plage, g, c.attendu)
		}
	}
}

// fonctionsSignature : fonctions de vérification du manifeste, communes aux
// scripts de l'agent et du collecteur.
var fonctionsSignature = []string{"valeur_entete", "champ_json", "openssl_recent", "cle_double_valide", "verifier_ed25519", "verifier_double", "cle_annoncee", "verifier_manifeste", "version_plus_ancienne", "plus_recente"}

// TestFonctionsSignatureIdentiques : les deux scripts vérifient la signature
// de la même façon (fonctions recopiées à l'identique).
func TestFonctionsSignatureIdentiques(t *testing.T) {
	for _, nom := range fonctionsSignature {
		a := fonctionScript(t, nom)
		c := fonctionDans(t, string(installcollecteur.Script), nom)
		if a != c {
			t.Errorf("fonction %s différente entre les scripts de l'agent et du collecteur", nom)
		}
	}
}

// fonctionDans : comme fonctionScript, dans un autre texte.
func fonctionDans(t *testing.T, texte, nom string) string {
	t.Helper()
	lignes := strings.Split(texte, "\n")
	for i, l := range lignes {
		if l != nom+"() {" {
			continue
		}
		for j := i + 1; j < len(lignes); j++ {
			if lignes[j] == "}" {
				return strings.Join(lignes[i:j+1], "\n")
			}
		}
	}
	t.Fatalf("fonction %s introuvable", nom)
	return ""
}

// opensslRecent : openssl 3 (ou plus) est-il là pour les essais ?
func opensslRecent() bool {
	sortie, err := exec.Command("openssl", "version").Output()
	if err != nil {
		return false
	}
	champs := strings.Fields(string(sortie))
	return len(champs) >= 2 && champs[0] == "OpenSSL" && !strings.HasPrefix(champs[1], "0.") && !strings.HasPrefix(champs[1], "1.")
}

// TestVerifierManifeste : la vérification EN SHELL (openssl) du manifeste
// signé par le code Go du dépôt (revue de sécurité du 28/11, M2) : signature,
// produit, architecture, empreinte, taille ; refus dans tous les autres cas.
func TestVerifierManifeste(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash absent")
	}
	if !opensslRecent() {
		t.Skip("openssl 3 absent")
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pubAutre, privAutre, _ := ed25519.GenerateKey(rand.Reader)
	cle := base64.StdEncoding.EncodeToString(pub)
	cleAutre := base64.StdEncoding.EncodeToString(pubAutre)

	dir := t.TempDir()
	binaire := make([]byte, 4096)
	_, _ = rand.Read(binaire)
	cheminBinaire := filepath.Join(dir, "binaire")
	if err := os.WriteFile(cheminBinaire, binaire, 0o600); err != nil {
		t.Fatal(err)
	}
	h := sha256.Sum256(binaire)
	signer := func(m protocole.Manifeste, p ed25519.PrivateKey) protocole.Manifeste {
		m.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(p, m.MessageSigne()))
		return m
	}
	agent := signer(protocole.Manifeste{Version: "1.2.3", Architecture: "amd64", SHA256: hex.EncodeToString(h[:]), Taille: int64(len(binaire))}, priv)
	collecteur := signer(protocole.Manifeste{Produit: protocole.ProduitCollecteur, Version: "0.7.1", Architecture: "arm64",
		SHA256: hex.EncodeToString(h[:]), Taille: int64(len(binaire)), RetourAutorise: true, RetourJusqua: 1999999999}, priv)
	versionChangee := agent
	versionChangee.Version = "9.9.9" // signature d'origine gardée
	tailleChangee := signer(protocole.Manifeste{Version: "1.2.3", Architecture: "amd64", SHA256: hex.EncodeToString(h[:]), Taille: 12}, priv)
	autreBinaire := signer(protocole.Manifeste{Version: "1.2.3", Architecture: "amd64", SHA256: strings.Repeat("ab", 32), Taille: int64(len(binaire))}, priv)

	// entetes : fichier d'en-têtes façon curl (-D) ou wget (-S, lignes décalées).
	entetes := func(m *protocole.Manifeste, signe string, wget bool) string {
		var b strings.Builder
		decalage := ""
		if wget {
			decalage = "  "
		}
		b.WriteString(decalage + "HTTP/1.1 200 OK\r\n")
		b.WriteString(decalage + "X-Mirador-SHA256: " + hex.EncodeToString(h[:]) + "\r\n")
		if m != nil {
			brut, _ := json.Marshal(m)
			b.WriteString(decalage + "X-Mirador-Manifeste: " + base64.StdEncoding.EncodeToString(brut) + "\r\n")
		}
		if signe != "" {
			b.WriteString(decalage + "X-Mirador-Signe: " + signe + "\r\n")
		}
		f := filepath.Join(t.TempDir(), "entetes")
		_ = os.WriteFile(f, []byte(b.String()), 0o600)
		return f
	}
	code := "die() { echo \"refus : $*\"; exit 0; }\n"
	for _, nom := range fonctionsSignature {
		code += fonctionScript(t, nom) + "\n"
	}
	code += `verifier_manifeste "$1" "$2" "$3" "$4" "$5"; echo "ok $VERSION_SIGNEE $RETOUR_SIGNE $RETOUR_JUSQUA"`

	cas := []struct {
		nom, entetes, produit, arch, cles, attendu string
	}{
		{"agent, curl", entetes(&agent, "oui", false), "mirador-agent", "amd64", cle, "ok 1.2.3 non 0"},
		{"agent, wget", entetes(&agent, "oui", true), "mirador-agent", "amd64", cle, "ok 1.2.3 non 0"},
		{"deux clés, la 2e est la bonne", entetes(&agent, "oui", false), "mirador-agent", "amd64", cleAutre + "\n" + cle, "ok 1.2.3 non 0"},
		{"collecteur, retour signé", entetes(&collecteur, "oui", false), "mirador-collector", "arm64", cle, "ok 0.7.1 oui 1999999999"},
		{"mauvaise clé", entetes(&agent, "oui", false), "mirador-agent", "amd64", cleAutre, "refus : SIGNATURE INVALIDE"},
		{"signé par une autre clé", entetes(ptr(signer(agent, privAutre)), "oui", false), "mirador-agent", "amd64", cle, "refus : SIGNATURE INVALIDE"},
		{"version changée", entetes(&versionChangee, "oui", false), "mirador-agent", "amd64", cle, "refus : SIGNATURE INVALIDE"},
		{"autre produit", entetes(&agent, "oui", false), "mirador-collector", "amd64", cle, "refus : manifeste signé d'un autre produit"},
		{"autre architecture", entetes(&agent, "oui", false), "mirador-agent", "arm64", cle, "refus : manifeste signé d'une autre architecture"},
		{"autre binaire", entetes(&autreBinaire, "oui", false), "mirador-agent", "amd64", cle, "refus : le binaire reçu ne correspond pas au manifeste signé (empreinte)"},
		{"autre taille", entetes(&tailleChangee, "oui", false), "mirador-agent", "amd64", cle, "refus : le binaire reçu ne correspond pas au manifeste signé (taille)"},
		{"binaire embarqué non signé", entetes(nil, "non", false), "mirador-agent", "amd64", cle, "refus : le serveur n'a qu'un binaire « embarqué » NON SIGNÉ"},
		{"serveur ancien", entetes(nil, "", false), "mirador-agent", "amd64", cle, "refus : le serveur n'a pas envoyé de manifeste signé"},
	}
	for _, c := range cas {
		sortie, err := exec.Command("bash", "-c", code, "test", c.entetes, cheminBinaire, c.produit, c.arch, c.cles).CombinedOutput() // #nosec G204 -- code du dépôt, fichiers de test
		if err != nil {
			t.Fatalf("%s : %v\n%s", c.nom, err, sortie)
		}
		if g := strings.TrimSpace(string(sortie)); !strings.HasPrefix(g, c.attendu) {
			t.Errorf("%s : %q, attendu %q…", c.nom, g, c.attendu)
		}
	}
}

func ptr(m protocole.Manifeste) *protocole.Manifeste { return &m }

// TestVerifierManifesteRelease : un manifeste fabriqué par mirador-release
// (release.Signer, sur un vrai exécutable Linux) passe la vérification shell.
func TestVerifierManifesteRelease(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash absent")
	}
	if !opensslRecent() || (runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64") || runtime.GOOS != "linux" {
		t.Skip("openssl 3, Linux amd64 ou arm64 nécessaires")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	binaire, err := os.ReadFile(exe) // #nosec G304 -- l'exécutable du test lui-même
	if err != nil {
		t.Fatal(err)
	}
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	for _, produit := range []string{protocole.ProduitAgent, protocole.ProduitCollecteur} {
		m, err := release.Signer(priv, binaire, produit, "2.0.0", runtime.GOARCH, false)
		if err != nil {
			t.Fatal(err)
		}
		brut, _ := json.Marshal(m)
		dir := t.TempDir()
		entetes := filepath.Join(dir, "entetes")
		_ = os.WriteFile(entetes, []byte("HTTP/1.1 200 OK\r\nX-Mirador-Manifeste: "+base64.StdEncoding.EncodeToString(brut)+"\r\nX-Mirador-Signe: oui\r\n"), 0o600)
		code := "die() { echo \"refus : $*\"; exit 0; }\n"
		for _, nom := range fonctionsSignature {
			code += fonctionScript(t, nom) + "\n"
		}
		code += `verifier_manifeste "$1" "$2" "$3" "$4" "$5"; echo "ok $VERSION_SIGNEE"`
		sortie, err := exec.Command("bash", "-c", code, "test", entetes, exe, produit, runtime.GOARCH, base64.StdEncoding.EncodeToString(pub)).CombinedOutput() // #nosec G204 -- code du dépôt, fichiers de test
		if err != nil || strings.TrimSpace(string(sortie)) != "ok 2.0.0" {
			t.Fatalf("%s : %v %q", produit, err, sortie)
		}
	}
}

// TestVersionPlusAncienne : refus du retour vers une version plus ancienne.
func TestVersionPlusAncienne(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash absent")
	}
	f := fonctionScript(t, "version_plus_ancienne")
	cas := map[[2]string]string{
		{"0.6.9", "0.6.34"}: "oui", {"0.6.34", "0.6.34"}: "non", {"0.7.0", "0.6.34"}: "non",
		{"1.0.0", ""}: "non", {"0.6.1", "dev"}: "non",
	}
	for c, attendu := range cas {
		sortie, err := exec.Command("bash", "-c", f+"\nif version_plus_ancienne \"$1\" \"$2\"; then echo oui; else echo non; fi", "test", c[0], c[1]).CombinedOutput() // #nosec G204 -- code du dépôt
		if err != nil {
			t.Fatalf("%v : %v", c, err)
		}
		if g := strings.TrimSpace(string(sortie)); g != attendu {
			t.Errorf("version_plus_ancienne %s %s = %s, attendu %s", c[0], c[1], g, attendu)
		}
	}
}

// TestScriptEmbarque : le script embarqué est bien celui du dépôt.
func TestScriptEmbarque(t *testing.T) {
	disque, err := os.ReadFile("mirador-agent-install.sh")
	if err != nil {
		t.Fatal(err)
	}
	if string(disque) != string(Script) {
		t.Error("script embarqué différent du fichier")
	}
}

// lignesCode : lignes du script hors commentaires (pour chercher une
// commande sans tomber sur un commentaire qui la cite).
func lignesCode(texte string) []string {
	var code []string
	for _, l := range strings.Split(texte, "\n") {
		if t := strings.TrimSpace(l); t != "" && !strings.HasPrefix(t, "#") {
			code = append(code, l)
		}
	}
	return code
}

// TestGardeFousLiens : root ne suit jamais un lien posé par l'agent dans
// ses dossiers (SPEC § 181, revue du 10/12) : bin créé sous l'identité de
// l'agent, refus des liens, -verifier lancé depuis la copie root, token lu
// sous l'identité de l'agent, version en place prise d'une source root,
// désinstallation sans passer par bin.
func TestGardeFousLiens(t *testing.T) {
	s := string(Script)
	for _, attendu := range []string{
		`dossier_sans_lien "$VARLIB"`,
		`dossier_sans_lien "$BIN_DIR"`,
		// Commandes sous l'identité du service, sans le terminal de root (SPEC § 435).
		`sous_compte() { setsid -w runuser -u "$UTILISATEUR" -- "$@"; }`,
		`sous_compte sh -c 'if [ ! -d "$1" ]; then mkdir -m 0750 -- "$1"; fi && chmod 0750 -- "$1"' sh "$BIN_DIR"`,
		`sous_compte "$ESSAI/mirador-agent" -verifier`,
		`sous_compte head -c 4096 -- "$1"`,
		`AUTH=$(secret_agent "$VARLIB/token")`,
		`"$ROOT_DIR/mirador-agent" -version`,
		`EN_PLACE=$(plus_recente "$EN_PLACE" "$LIEN_AGENT")`,
		`rm -rf -- "$BIN_DIR"`,
	} {
		if !strings.Contains(s, attendu) {
			t.Errorf("garde-fou absent : %s", attendu)
		}
	}
	interdits := []*regexp.Regexp{
		regexp.MustCompile(`install -d[^|;&]*"\$BIN_DIR"`),     // suivrait un lien bin
		regexp.MustCompile(`"\$BIN_DIR/current" -verifier`),    // binaire réécrivable par l'agent
		regexp.MustCompile(`"\$BIN_DIR"/\*|"\$BIN_DIR"/[a-z]`), // glob à travers bin
		regexp.MustCompile(`< "\$VARLIB/`),                     // lecture root d'un fichier de l'agent
		regexp.MustCompile(`-s "\$VARLIB/`),                    // idem (suit les liens)
	}
	for _, l := range lignesCode(s) {
		for _, re := range interdits {
			if re.MatchString(l) {
				t.Errorf("tournure dangereuse (%s) : %s", re, strings.TrimSpace(l))
			}
		}
		// readlink dans les dossiers de l'agent : seulement sous son identité.
		if strings.Contains(l, "readlink") && !strings.Contains(l, "sous_compte readlink ") {
			t.Errorf("readlink lancé par root : %s", strings.TrimSpace(l))
		}
	}
}

// TestDossierSansLien : refus d'un lien ou d'un fichier, dossier accepté.
func TestDossierSansLien(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash absent")
	}
	f := fonctionScript(t, "dossier_sans_lien")
	d := t.TempDir()
	cible := filepath.Join(d, "cible")
	if err := os.Mkdir(cible, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(cible, filepath.Join(d, "lien")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d, "fichier"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	cas := map[string]string{"cible": "ok", "absent": "ok", "lien": "refus", "fichier": "refus"}
	for nom, attendu := range cas {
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

// TestSecretAgent : token lu (sous_compte simulé), ignoré s'il est mal formé
// (il part dans un en-tête HTTP).
func TestSecretAgent(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash absent")
	}
	code := `UTILISATEUR=essai; id() { return 0; }; sous_compte() { "$@"; }` + "\n" +
		fonctionScript(t, "lire_agent") + "\n" + fonctionScript(t, "secret_agent") + "\n" +
		`secret_agent "$1"`
	cas := []struct{ contenu, attendu string }{
		{"mirador_AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA\n", "mirador_AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"},
		{"court\n", ""},
		{"x\r\nAuthorization: y\n", ""},
		{"root:$6$abc:19000:0:99999:7:::", ""},
	}
	d := t.TempDir()
	for i, c := range cas {
		f := filepath.Join(d, "token"+strconv.Itoa(i))
		if err := os.WriteFile(f, []byte(c.contenu), 0o600); err != nil {
			t.Fatal(err)
		}
		sortie, err := exec.Command("bash", "-c", "set -euo pipefail\n"+code, "test", f).CombinedOutput() // #nosec G204 -- code du dépôt
		if err != nil {
			t.Fatalf("%q : %v\n%s", c.contenu, err, sortie)
		}
		if g := string(sortie); g != c.attendu {
			t.Errorf("secret_agent(%q) = %q, attendu %q", c.contenu, g, c.attendu)
		}
	}
	// Fichier absent : rien, sans erreur.
	sortie, err := exec.Command("bash", "-c", "set -euo pipefail\n"+code, "test", filepath.Join(d, "absent")).CombinedOutput() // #nosec G204 -- code du dépôt
	if err != nil || len(sortie) != 0 {
		t.Errorf("fichier absent : %v %q", err, sortie)
	}
}

// TestPlusRecente : seuil du refus de retour arrière (SPEC § 181) : la plus
// récente des versions valables ; une valeur illisible ne l'abaisse jamais.
func TestPlusRecente(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash absent")
	}
	f := fonctionScript(t, "version_plus_ancienne") + "\n" + fonctionScript(t, "plus_recente")
	cas := map[[2]string]string{
		{"0.7.4", "0.0.1"}: "0.7.4", {"0.7.4", "0.8.0"}: "0.8.0", {"0.7.4", ""}: "0.7.4",
		{"", "0.7.4"}: "0.7.4", {"", ""}: "", {"0.7.4", "dev"}: "0.7.4", {"x", "y"}: "",
		{"0.7.4", "0.7.4"}: "0.7.4",
	}
	for c, attendu := range cas {
		sortie, err := exec.Command("bash", "-c", f+"\nplus_recente \"$1\" \"$2\"", "test", c[0], c[1]).CombinedOutput() // #nosec G204 -- code du dépôt
		if err != nil {
			t.Fatalf("%v : %v", c, err)
		}
		if g := strings.TrimSpace(string(sortie)); g != attendu {
			t.Errorf("plus_recente %q %q = %q, attendu %q", c[0], c[1], g, attendu)
		}
	}
}

// TestListeBlancheRelais : chemins permis par le relais Docker (revue du
// 28/11, M1 ; /events depuis le 10/12, SPEC § 185) : ceux de l'agent, en
// lecture ; tout le reste refusé.
func TestListeBlancheRelais(t *testing.T) {
	f := fonctionScript(t, "config_relais")
	m := regexp.MustCompile(`path -m reg '([^']+)'`).FindStringSubmatch(f)
	if m == nil {
		t.Fatal("liste blanche introuvable dans config_relais")
	}
	re := regexp.MustCompile(m[1])
	for _, c := range []string{"/_ping", "/version", "/v1.41/version", "/events", "/v1.47/events", "/containers/json", "/containers/0123456789ab/json",
		"/v1.47/containers/0123456789abcdef/stats", "/containers/0123456789ab/logs", "/images/json", "/v1.47/images/json", "/volumes"} {
		if !re.MatchString(c) {
			t.Errorf("%s refusé", c)
		}
	}
	for _, c := range []string{"/events/x", "/eventsx", "/versionx", "/version/x", "/containers/0123456789ab/archive", "/containers/0123456789ab/export",
		"/containers/0123456789ab/exec", "/images/nginx/json", "/images/json/x", "/volumes/donnees", "/system/df", "/exec/abc/start", "/containers/create"} {
		if re.MatchString(c) {
			t.Errorf("%s permis", c)
		}
	}
	// Taille des images et du cache seulement (SPEC § 496) : jamais les volumes.
	if !strings.Contains(f, "acl place_permise query -m str 'type=image&type=build-cache'\n") {
		t.Error("/system/df sans sa limite")
	}
	if !strings.Contains(f, "acl lecture method GET") || !strings.Contains(f, "http-request deny unless lecture chemin_permis || lecture place place_permise\n") {
		t.Error("lecture seule (GET) absente")
	}
}

// SPEC § 274 : script relancé sans options, choix déjà en place gardés
// (mises à jour automatiques, logs, métriques).
func TestChoixDejaEnPlace(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash absent")
	}
	s := string(Script)
	i := strings.Index(s, "\ndeja() {")
	fin := `: "${MAJ_AUTO:=non}" "${METRIQUES:=oui}" "${LOGS:=oui}"`
	j := strings.Index(s, fin)
	if i < 0 || j < i {
		t.Fatal("bloc des choix déjà en place introuvable")
	}
	bloc := s[i:j+len(fin)] + "\n" + `echo "$MAJ_AUTO $METRIQUES $LOGS"`
	for _, c := range []struct{ conf, avant, attendu string }{
		{"MIRADOR_MAJ_AUTO=oui\nMIRADOR_METRIQUES=oui\nMIRADOR_JOURNAL=non\n", "MIRADOR=oui", "oui oui non"},
		{"MIRADOR_MAJ_AUTO=\"oui\"\n", "MIRADOR=oui", "oui oui oui"},
		{"MIRADOR_MAJ_AUTO=oui\nMIRADOR_JOURNAL=non\n", "MIRADOR=oui MAJ_AUTO=non LOGS=oui", "non oui oui"},
		{"MIRADOR_MAJ_AUTO=oui; rm x\n", "MIRADOR=oui", "non oui oui"},
		{"MIRADOR_URL_LOGS=\n", "MIRADOR=non", "non oui non"},
		{"", "MIRADOR=oui", "non oui oui"},
	} {
		d := t.TempDir()
		if c.conf != "" {
			if err := os.WriteFile(filepath.Join(d, "agent.conf"), []byte(c.conf), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		code := "set -euo pipefail\nLOGS=''; METRIQUES=''; MAJ_AUTO=''; ETC=$1\n" + strings.ReplaceAll(c.avant, " ", "\n") + "\n" + bloc
		sortie, err := exec.Command("bash", "-c", code, "test", d).CombinedOutput() // #nosec G204 -- code du dépôt, fichier de test
		if g := strings.TrimSpace(string(sortie)); err != nil || g != c.attendu {
			t.Errorf("%q (%s) : %q %v, attendu %q", c.conf, c.avant, g, err, c.attendu)
		}
	}
}

// Désinstallation sur une machine où --trafic-web n'a jamais servi : pas de
// liste de dossiers, le script continue quand même (SPEC § 612 ; avant, il
// s'arrêtait là, sans message, et l'agent restait installé).
func TestDesinstallerSansTraficWeb(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash absent")
	}
	d := t.TempDir()
	liste := filepath.Join(d, "liste")
	script := "set -euo pipefail\nUTILISATEUR=essai\nLISTE_TRAFIC_WEB='" + liste + "'\nDOSSIERS_WEB_HABITUELS=('" + d + "/absent')\n" +
		"setfacl() { echo \"setfacl $*\"; }\n" + fonctionScript(t, "retirer_acl_trafic_web") + "\nretirer_acl_trafic_web\necho SUITE\n"
	for _, avec := range []bool{false, true} {
		if avec { // avec une liste : ses dossiers sont toujours traités
			if err := os.WriteFile(liste, []byte(d+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		sortie, err := exec.Command("bash", "-c", script).CombinedOutput()
		if err != nil || !strings.HasSuffix(string(sortie), "SUITE\n") {
			t.Errorf("liste présente %v : désinstallation arrêtée en route : %v %q", avec, err, sortie)
		}
		if avec && !strings.Contains(string(sortie), "setfacl -R -P -x u:essai -- "+d) {
			t.Errorf("dossier noté oublié : %q", sortie)
		}
	}
}
