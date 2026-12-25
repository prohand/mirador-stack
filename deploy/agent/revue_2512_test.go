// SPDX-License-Identifier: GPL-3.0-or-later

package installagent

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	installcollecteur "mirador-stack/deploy/collecteur"
	"mirador-stack/internal/agent/config"
)

// afficherConfig2512 : agent.conf que le script Linux écrirait par-dessus
// « ancien » (option --afficher-config), dans un dossier de test : copie du
// script sans ses contrôles « root » et « systemd ». Renvoie aussi tout ce
// qui est affiché avant.
func afficherConfig2512(t *testing.T, ancien string, options ...string) (conf, avant string) {
	t.Helper()
	for _, outil := range []string{"bash", "useradd", "runuser", "sha256sum"} {
		if _, err := exec.LookPath(outil); err != nil {
			t.Skip(outil + " absent")
		}
	}
	d := t.TempDir()
	s := string(Script)
	for _, r := range [][2]string{
		{"\nETC=/etc/mirador-agent\n", "\nETC=" + d + "/etc\n"},
		{"\nVARLIB=/var/lib/mirador-agent\n", "\nVARLIB=" + d + "/var\n"},
		{`[ "$(id -u)" -eq 0 ] ||`, "true ||"},
		{"[ -d /run/systemd/system ] ||", "true ||"},
		{"[ -r /etc/default/alloy ]", "false"},
	} {
		if !strings.Contains(s, r[0]) {
			t.Fatalf("%q absent du script", r[0])
		}
		s = strings.ReplaceAll(s, r[0], r[1])
	}
	script := filepath.Join(d, "script.sh")
	for ch, contenu := range map[string]string{script: s, filepath.Join(d, "etc", "agent.conf"): ancien} {
		if err := os.MkdirAll(filepath.Dir(ch), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(ch, []byte(contenu), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	args := append([]string{script, "--langue", "fr", "--afficher-config", "--serveur", "https://mirador.exemple",
		"--jeton", "mirador_enrol_" + strings.Repeat("a", 43)}, options...)
	sortie, err := exec.Command("bash", args...).CombinedOutput() // #nosec G204 -- script du dépôt
	if err != nil {
		t.Fatalf("%v\n%s", err, sortie)
	}
	avant, reste, ok := strings.Cut(string(sortie), "/agent.conf\n")
	if !ok {
		t.Fatalf("agent.conf absent :\n%s", sortie)
	}
	conf, _, _ = strings.Cut(reste, "----- mirador-agent.service")
	return conf, avant
}

const ancien2512 = `# posé à la main
MIRADOR_NOM=machine-1
MIRADOR_SERVEUR=https://ancien.exemple
MIRADOR_METRIQUES=oui
MIRADOR_JOURNAL=oui
MIRADOR_LOGS_DOCKER=non
MIRADOR_MAJ_AUTO=non
MIRADOR_CHECKS = non
MIRADOR_CHECKS=oui
MIRADOR_MASQUAGE_PERSO_1=cle=[0-9]+
MIRADOR_URL_LOGS=https://ancien.exemple/logs
MIRADOR_TOKEN=secret-a-ne-pas-reprendre
PATH=/tmp
MIRADOR_SMART=non
`

// N° 6 : relancer le script gardait seulement les réglages qu'il connaît ;
// MIRADOR_CHECKS=non (refus local) disparaissait sans un mot.
func TestRevue2512ReglagesGardes(t *testing.T) {
	conf, _ := afficherConfig2512(t, ancien2512)
	for _, l := range []string{"\nMIRADOR_CHECKS=non\n", "\nMIRADOR_MASQUAGE_PERSO_1=cle=[0-9]+\n", "\nMIRADOR_LOGS_DOCKER=non\n", "\nMIRADOR_JOURNAL=oui\n"} {
		if strings.Count(conf, l) != 1 {
			t.Errorf("attendu une fois %q :\n%s", l, conf)
		}
	}
	for _, l := range []string{"CHECKS=oui", "ancien.exemple", "ne-pas-reprendre", "PATH="} {
		if strings.Contains(conf, l) {
			t.Errorf("%s repris à tort", l)
		}
	}
	// Le résultat est accepté par l'agent (pas de clé en double).
	if _, err := config.Lire(strings.NewReader(conf)); err != nil {
		t.Errorf("configuration refusée : %v\n%s", err, conf)
	}
	// Une option donnée l'emporte.
	conf, _ = afficherConfig2512(t, ancien2512, "--avec-logs")
	if !strings.Contains(conf, "\nMIRADOR_LOGS_DOCKER=oui\n") {
		t.Errorf("--avec-logs ignoré :\n%s", conf)
	}
}

// N° 6 : --smart, --pare-feu, --docker et --docker-proxy gardés quand le
// script est relancé ; ce qu'il a décidé seul reste redécidé à chaque fois.
func TestRevue2512ChoixGardes(t *testing.T) {
	for _, c := range []struct{ ancien, option, attendu string }{
		{"MIRADOR_PAREFEU=oui\nMIRADOR_SMART=non\n# Décidé par le script : smart=oui\n", "", "MIRADOR_SMART=non"}, // modifié à la main
		{"MIRADOR_SMART=oui\n# Décidé par le script : docker=non\n", "", "MIRADOR_SMART=oui"},                     // --smart oui
		{"MIRADOR_SMART=oui\n# Décidé par le script : docker=non\n", "--smart=non", "MIRADOR_SMART=non"},
		{"MIRADOR_PAREFEU=non\n# Décidé par le script : pare-feu=non\n", "--env=vps", "MIRADOR_PAREFEU=oui"}, // redécidé
		{"MIRADOR_PAREFEU=non\n# Décidé par le script : docker=non\n", "--env=vps", "MIRADOR_PAREFEU=non"},   // --pare-feu non
		{"MIRADOR_PAREFEU=non\n", "--env=vps", "MIRADOR_PAREFEU=non"},                                        // fichier d'avant : refus gardé
		{"MIRADOR_DOCKER=http://127.0.0.1:2375\n", "", "MIRADOR_DOCKER=http://127.0.0.1:2375"},               // relais de l'administrateur
		{"MIRADOR_DOCKER=http://127.0.0.1:2375\n", "--docker=non", "MIRADOR_DOCKER="},
	} {
		var options []string
		if c.option != "" {
			options = strings.SplitN(c.option, "=", 2)
		}
		conf, avant := afficherConfig2512(t, "MIRADOR_NOM=machine-1\nMIRADOR_SERVEUR=https://mirador.exemple\n"+c.ancien, options...)
		if !strings.Contains(conf, "\n"+c.attendu+"\n") {
			t.Errorf("%q %s : %s attendu :\n%s\n%s", c.ancien, c.option, c.attendu, avant, conf)
		}
	}
	// Le fichier produit, relu, donne le même résultat.
	un, _ := afficherConfig2512(t, "MIRADOR_NOM=machine-1\nMIRADOR_SERVEUR=https://mirador.exemple\n", "--smart", "oui", "--pare-feu", "non")
	deux, _ := afficherConfig2512(t, un)
	_, finUn, _ := strings.Cut(un, "# Collecteurs") // avant : chemins des deux dossiers de test
	if _, finDeux, _ := strings.Cut(deux, "# Collecteurs"); finUn == "" || finUn != finDeux {
		t.Errorf("second passage différent :\n%s\n---\n%s", un, deux)
	}
}

// Les fonctions de reprise sont les mêmes dans les trois scripts.
func TestRevue2512FonctionsIdentiques(t *testing.T) {
	for _, nom := range []string{"reglages_repris", "noms_reglages", "cle_inconnue"} {
		a := fonctionScript(t, nom)
		if a != fonctionDans(t, string(installcollecteur.Script), nom) || a != fonctionDans(t, string(ScriptFreeBSD), nom) {
			t.Errorf("fonction %s différente entre les scripts", nom)
		}
	}
}

// entre2512 : texte de « debut » (compris) à « fin » (exclu).
func entre2512(t *testing.T, s, debut, fin string) string {
	t.Helper()
	i := strings.Index(s, debut)
	if i < 0 {
		t.Fatalf("%q introuvable", debut)
	}
	j := strings.Index(s[i:], fin)
	if j < 0 {
		t.Fatalf("%q introuvable", fin)
	}
	return s[i : i+j]
}

// N° 24 : le script FreeBSD relancé renvoyait les logs malgré --sans-logs
// (et perdait les réglages posés à la main, n° 6). Une clé que la version
// installée ne connaît pas est retirée ; une configuration refusée ne
// remplace jamais celle en place.
func TestRevue2512FreeBSDRelance(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh absent")
	}
	s := string(ScriptFreeBSD)
	choix := entre2512(t, s, "if [ -r \"$ETC/agent.conf\" ]; then\n  lire()", `[ -n "$SERVEUR" ] || die`)
	defauts := regexp.MustCompile(`LOGS=[a-z"]*; METRIQUES=[a-z"]*;`).FindString(s)
	ecriture := entre2512(t, s, "# ---------------------------------------------------------------- configuration\n", "# ---------------------------------------------------------------- service rc.d")
	// Faux agent : refuse MIRADOR_CLE_FUTURE et MIRADOR_REFUS, comme le vrai.
	stub := `en_agent() {
  if grep -q '^MIRADOR_CLE_FUTURE=' "$4"; then echo 'ligne 9 : clé inconnue "MIRADOR_CLE_FUTURE"'; return 1; fi
  if grep -q '^MIRADOR_REFUS=' "$4"; then echo 'refus'; return 1; fi
  echo 'configuration valide'
}
chown() { :; }
m() { printf '%s' "$1"; }
die() { echo "ERREUR : $1"; exit 1; }
info() { echo "==> $1"; }
`
	lancer := func(ancien, options string) (string, string, error) {
		d := t.TempDir()
		ch := filepath.Join(d, "agent.conf")
		if err := os.WriteFile(ch, []byte(ancien), 0o600); err != nil {
			t.Fatal(err)
		}
		code := "set -eu\nETC=" + d + "; VARDB=" + d + "; UTILISATEUR=x; BINAIRE_CIBLE=x; VERSION=1; NOM=n; SERVEUR=https://mirador.exemple; SITE=; ENV_=; CA=; PROXY_SORTANT=\n" +
			defauts + "\n" + options + "\n" + stub + choix + ecriture
		sortie, err := exec.Command("sh", "-c", code).CombinedOutput() // #nosec G204 -- code du dépôt
		conf, _ := os.ReadFile(ch)
		return string(conf), string(sortie), err
	}
	ancien := "MIRADOR_NOM=n\nMIRADOR_JOURNAL=non\nMIRADOR_METRIQUES=oui\nMIRADOR_CHECKS=non\nMIRADOR_CLE_FUTURE=x\n"
	conf, sortie, err := lancer(ancien, "")
	if err != nil || strings.Count(conf, "\nMIRADOR_JOURNAL=non\n") != 1 || strings.Count(conf, "\nMIRADOR_CHECKS=non\n") != 1 || strings.Contains(conf, "FUTURE") {
		t.Errorf("relancé : %v\n%s\n%s", err, sortie, conf)
	}
	if !strings.Contains(sortie, "repris : MIRADOR_CHECKS=non") || !strings.Contains(sortie, "ATTENTION : MIRADOR_CLE_FUTURE") {
		t.Errorf("reprise pas dite à l'écran :\n%s", sortie)
	}
	if conf, _, err = lancer(ancien, "LOGS=oui"); err != nil || !strings.Contains(conf, "\nMIRADOR_JOURNAL=oui\n") {
		t.Errorf("--avec-logs : %v\n%s", err, conf)
	}
	ancien = "MIRADOR_NOM=n\nMIRADOR_REFUS=x\n"
	if conf, _, err = lancer(ancien, ""); err == nil || conf != ancien {
		t.Errorf("configuration refusée : %v, fichier en place changé :\n%s", err, conf)
	}
}

// N° 24 : même reprise dans le script Windows (lancé pour de vrai par la CI
// Windows ; ici, seulement le texte).
func TestRevue2512WindowsRelance(t *testing.T) {
	for _, attendu := range []string{
		"[switch]$AvecLogs,", "[switch]$AvecMetriques,",
		"(Valeur-Config 'MIRADOR_JOURNAL') -eq 'non'", "(Valeur-Config 'MIRADOR_METRIQUES') -eq 'non'",
		"$repris = @(Reglages-Repris $lignes)",
	} {
		if !strings.Contains(string(ScriptWindows), attendu) {
			t.Errorf("%q absent du script", attendu)
		}
	}
}

// N° 8 : l'essai de 10 min d'une mise à jour automatique est oublié avant de
// changer de binaire, dans les deux scripts, sous l'identité du service.
func TestRevue2512EssaiOublie(t *testing.T) {
	for nom, s := range map[string]string{"agent": string(Script), "collecteur": string(installcollecteur.Script)} {
		i := strings.Index(s, `runuser -u "$UTILISATEUR" -- rm -f -- "$BIN_DIR/essai.json"`)
		j := strings.Index(s, `mv -Tf "$2/current.nouveau" "$2/current"`)
		if i < 0 || i > j {
			t.Errorf("%s : essai.json pas effacé avant de changer de binaire (%d, %d)", nom, i, j)
		}
	}
}

// N° 62 : la désinstallation ne laisse aucun fichier de l'agent.
func TestRevue2512Desinstallation(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash absent")
	}
	bloc := entre2512(t, string(Script), `  rm -f "$ETC/agent.conf"`, `  userdel "$UTILISATEUR"`)
	for _, l := range lignesCode(bloc) { // sécurité du test : rien hors du dossier de test
		if strings.Contains(l, "rm") && regexp.MustCompile(`(^|\s)"?/[a-z]`).MatchString(strings.ReplaceAll(l, "/dev/null", "")) {
			t.Fatalf("chemin absolu dans la désinstallation : %s", l)
		}
	}
	d := t.TempDir()
	for _, f := range []string{"etc/agent.conf", "etc/agent.conf.tmp", "lib/mirador-agent", "lib/mirador-agent.precedent",
		"var/token", "var/jeton.id", "var/actualiser-racine", "var/config-distante.json", "var/bin/mirador-agent-1.0.0", "var/tampon/1"} {
		ch := filepath.Join(d, f)
		if err := os.MkdirAll(filepath.Dir(ch), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(ch, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	code := "set -euo pipefail\nETC=$1/etc; ROOT_DIR=$1/lib; VARLIB=$1/var; BIN_DIR=$VARLIB/bin; PROXY_CONFIG=$ETC/r.cfg; LISTE_TRAFIC_WEB=$ETC/t\n" + bloc
	if sortie, err := exec.Command("bash", "-c", code, "test", d).CombinedOutput(); err != nil { // #nosec G204 -- code du dépôt, dossier de test
		t.Fatalf("%v\n%s", err, sortie)
	}
	_ = filepath.Walk(d, func(ch string, _ os.FileInfo, err error) error {
		if err == nil && ch != d {
			t.Errorf("reste après la désinstallation : %s", strings.TrimPrefix(ch, d))
		}
		return nil
	})
}
