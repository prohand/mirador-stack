// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"mirador-stack/internal/i18n"
)

// Traduction (demande du 08/12, SPEC § 159) : aucun texte des gabarits
// n'est laissé sans {{t}} ; toute clé utilisée a sa traduction anglaise.

// motsCommuns : mots identiques dans les deux langues (noms propres,
// sigles, unités internationales). Ne jamais y mettre un mot français.
var motsCommuns = map[string]bool{}

func init() {
	for _, m := range strings.Fields(`mirador mirador-stack mirador-agent mirador-server mirador-collector mirador-release
		mirador-maj-serveur IP IPv4 IPv6 MAC CSV JSON YAML URL API PromQL Telegram Olvid ntfy UniFi Proxmox PBS OPNsense
		Docker SSH TLS DNS CPU RAM GeoIP OK PWA nginx systemd HTTPS HTTP TCP UDP ICMP SMART Linux Windows Debian
		Ubuntu GitHub Gotify Discord Slack Mattermost Pushover Synology Telegraf iptables nftables CrowdSec Prometheus
		VictoriaMetrics VictoriaLogs Grafana Alertmanager vmalert Alloy LXC VM VPS NAS UPS NUT IPAM 2FA TOTP passkey
		passkeys WebAuthn Argon2id SQLite Go GPL-3.0-or-later ZFS RAID LVM NetFlow IPFIX sFlow ARP NDP DHCP VLAN WAN LAN
		SNMP PID UID GID SMTP IMAP S3 SFTP WebDAV journald D-Bus cgroup OOM Wi-Fi QR CIDR MTU ID UTC CET Europe/Paris
		min ms kbit/s Mbit/s Gbit/s bit/s x86_64 arm64 amd64 GiB MiB KiB TiB Hz MHz GHz °C dBm iOS Android Chrome
		Firefox Safari Edge Home Assistant Nextcloud Jellyfin Plex Pi-hole AdGuard Uptime Kuma Healthchecks cron
		crontab Kanban MCP noVNC HA PVE PDU SMB NFS iSCSI Ceph`) {
		motsCommuns[m] = true
	}
}

var (
	reCommentaire = regexp.MustCompile(`(?s)\{\{-?\s*/\*.*?\*/\s*-?\}\}|<!--.*?-->`)
	reScript      = regexp.MustCompile(`(?is)<(script|style|pre|code|svg)\b.*?</(script|style|pre|code|svg)>`)
	reAction      = regexp.MustCompile(`(?s)\{\{.*?\}\}`)
	reAttrTexte   = regexp.MustCompile(`(?i)\b(title|placeholder|aria-label|alt|data-confirmer)="([^"]*)"`)
	reBalise      = regexp.MustCompile(`(?s)<[^>]*>`)
	reMot         = regexp.MustCompile(`[\p{L}][\p{L}'’.\-/_0-9]*`)
	reCleT        = regexp.MustCompile(`(?:\{\{-?|\()\s*(?:t|tf)\s+("(?:[^"\\]|\\.)*")`)
	reOnglet      = regexp.MustCompile(`\{"[^"]*", ("(?:[^"\\]|\\.)*")\}`)
	reCleAccord   = regexp.MustCompile(`\baccord\s+[^"{}]+?\s+("(?:[^"\\]|\\.)*")`)
)

// texteVisible : mots d'un morceau de texte qui ne sont ni des actions de
// gabarit, ni des mots communs.
func texteVisible(s string) []string {
	s = reAction.ReplaceAllString(s, " ")
	var out []string
	for _, m := range reMot.FindAllString(s, -1) {
		m = strings.Trim(m, ".-/_'’")
		if len([]rune(m)) < 2 || motsCommuns[m] {
			continue
		}
		out = append(out, m)
	}
	return out
}

// garder : I18N_FICHIERS=« machine.html,detail_machine.go » limite les
// vérifications à ces fichiers (travail fichier par fichier).
func garder(p string) bool {
	f := os.Getenv("I18N_FICHIERS")
	if f == "" {
		return true
	}
	for _, m := range strings.Split(f, ",") {
		if m = strings.TrimSpace(m); m != "" && strings.HasSuffix(p, m) {
			return true
		}
	}
	return false
}

// fichiersGabarits : tous les gabarits (chemin → contenu).
func fichiersGabarits(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := fs.WalkDir(fichiers, "gabarits", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".html") {
			return err
		}
		b, err := fs.ReadFile(fichiers, p)
		if garder(p) {
			out[p] = string(b)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// TestGabaritsSansTexteNonTraduit : tout texte visible passe par {{t}}.
func TestGabaritsSansTexteNonTraduit(t *testing.T) {
	var fautes []string
	for p, s := range fichiersGabarits(t) {
		s = reCommentaire.ReplaceAllString(s, " ")
		s = reScript.ReplaceAllString(s, " ")
		for _, m := range reAttrTexte.FindAllStringSubmatch(s, -1) {
			if mots := texteVisible(m[2]); len(mots) > 0 {
				fautes = append(fautes, p+" : "+m[1]+"=\""+m[2]+"\"")
			}
		}
		s = reAttrTexte.ReplaceAllString(s, " ")
		// Les balises (et leurs attributs techniques) ne sont pas du texte.
		s = reBalise.ReplaceAllString(reAction.ReplaceAllStringFunc(s, func(a string) string {
			return strings.NewReplacer("<", " ", ">", " ").Replace(a)
		}), "\n")
		for _, ligne := range strings.Split(s, "\n") {
			if mots := texteVisible(ligne); len(mots) > 0 {
				fautes = append(fautes, p+" : "+strings.Join(strings.Fields(reAction.ReplaceAllString(ligne, "…")), " "))
			}
		}
	}
	sort.Strings(fautes)
	if os.Getenv("I18N_LISTE") != "" {
		_ = os.WriteFile(os.Getenv("I18N_LISTE"), []byte(strings.Join(fautes, "\n")+"\n"), 0o644)
	}
	if len(fautes) > 0 {
		t.Errorf("%d texte(s) sans {{t}} dans les gabarits, dont :\n%s", len(fautes), strings.Join(fautes[:min(len(fautes), 40)], "\n"))
	}
}

// TestClesTraduites : chaque clé utilisée dans les gabarits, le code Go et
// les scripts a sa traduction anglaise.
func TestClesTraduites(t *testing.T) {
	if err := i18n.Erreur(); err != nil {
		t.Fatal(err)
	}
	manque := map[string][]string{}
	noter := func(ou, brut string) {
		cle, err := strconv.Unquote(brut)
		if err != nil {
			cle = strings.Trim(brut, "\"`")
		}
		if cle != "" && !i18n.Connu(cle) {
			manque[cle] = append(manque[cle], ou)
		}
	}
	for p, s := range fichiersGabarits(t) {
		for _, re := range []*regexp.Regexp{reCleT, reCleAccord} {
			for _, m := range re.FindAllStringSubmatch(s, -1) {
				noter(p, m[1])
			}
		}
	}
	// Code Go de l'interface et des paquets qui écrivent des textes.
	reGo := regexp.MustCompile(`(?:\bq\.Tf?|\bi18n\.(?:Tf?|Message)\([^,()]+,)\(?\s*("(?:[^"\\]|\\.)*"|` + "`[^`]*`" + `)`)
	_ = filepath.WalkDir("../..", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") || !garder(p) {
			return err
		}
		b, _ := os.ReadFile(p)
		for _, m := range reGo.FindAllStringSubmatch(string(b), -1) {
			noter(p, m[1])
		}
		// Onglets et filtres d'une page : écrits dans une liste, traduits
		// par le gabarit (« Mesures » oublié dans la 0.48.0, SPEC § 509).
		for _, ligne := range strings.Split(string(b), "\n") {
			if !strings.Contains(ligne, "[]ongletCyber{{") {
				continue
			}
			for _, m := range reOnglet.FindAllStringSubmatch(ligne, -1) {
				noter(p, m[1])
			}
		}
		return nil
	})
	// Messages de retour et erreurs de l'interface : traduits à l'affichage
	// (flash, i18n.Message) ; leur texte (ou leur modèle) doit être au
	// catalogue. « // i18n:non » en fin de ligne : texte jamais montré.
	reSortie := regexp.MustCompile(`(?:\bc\.retour\(q,[^\n]*?,\s*|\bc\.flash\(q,\s*(?:"[^"]*",\s*)?|\berrors\.New\(|\bfmt\.Errorf\()("(?:[^"\\]|\\.)*")`)
	_ = filepath.WalkDir(".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") || !garder(p) {
			return err
		}
		b, _ := os.ReadFile(p)
		for _, ligne := range strings.Split(string(b), "\n") {
			if strings.Contains(ligne, "i18n:non") {
				continue
			}
			for _, m := range reSortie.FindAllStringSubmatch(ligne, -1) {
				noter(p, m[1])
			}
		}
		return nil
	})
	// Scripts : T("…") doit être dans en/js.json.
	js := string(i18n.ScriptJS())
	reJS := regexp.MustCompile(`\bT\(("(?:[^"\\]|\\.)*")\)`)
	_ = fs.WalkDir(fichiers, "statique", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".js") || strings.Contains(p, "uplot") || !garder(p) {
			return err
		}
		b, _ := fs.ReadFile(fichiers, p)
		for _, m := range reJS.FindAllStringSubmatch(string(b), -1) {
			if !strings.Contains(js, m[1]+":") && !strings.Contains(js, m[1]+" :") {
				manque[m[1]] = append(manque[m[1]], p+" (en/js.json)")
			}
		}
		return nil
	})
	if len(manque) > 0 {
		var l []string
		for k, ou := range manque {
			l = append(l, strconv.Quote(k)+" ← "+ou[0])
		}
		sort.Strings(l)
		if os.Getenv("I18N_CLES") != "" {
			_ = os.WriteFile(os.Getenv("I18N_CLES"), []byte(strings.Join(l, "\n")+"\n"), 0o644)
		}
		t.Errorf("%d clé(s) sans traduction anglaise, dont :\n%s", len(l), strings.Join(l[:min(len(l), 40)], "\n"))
	}
}
