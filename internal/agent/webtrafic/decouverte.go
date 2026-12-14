// SPDX-License-Identifier: GPL-3.0-or-later

package webtrafic

import (
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"mirador-stack/internal/agent/dockerlogs"
)

// Recherche des journaux d'accès (SPEC § 219.2) : chemins habituels des
// paquets, chemins écrits dans les fichiers de configuration de nginx et
// d'Apache, volumes des conteneurs. Seulement des fichiers ordinaires,
// modifiés depuis moins de 7 jours, dont le nom ne dit pas « error ».

// dossiersHabituels : dossier → serveur.
var dossiersHabituels = []struct{ motif, serveur string }{
	{"var/log/nginx/*.log", "nginx"},
	{"var/log/nginx/*access*", "nginx"},
	{"var/log/apache2/*.log", "apache"},
	{"var/log/httpd/*access*", "apache"},
	{"var/log/caddy/*.log", "caddy"},
	{"var/log/traefik/*.log", "traefik"},
	{"var/log/haproxy*.log", "haproxy"},
	{"var/log/haproxy/*.log", "haproxy"},
}

// configurations : fichiers de configuration lus pour y trouver les chemins
// des journaux d'accès (access_log de nginx, CustomLog d'Apache).
var configurations = []struct{ motif, serveur string }{
	{"etc/nginx/nginx.conf", "nginx"},
	{"etc/nginx/conf.d/*.conf", "nginx"},
	{"etc/nginx/sites-enabled/*", "nginx"},
	{"etc/apache2/sites-enabled/*", "apache"},
	{"etc/apache2/apache2.conf", "apache"},
	{"etc/httpd/conf/httpd.conf", "apache"},
	{"etc/httpd/conf.d/*.conf", "apache"},
}

// reCheminJournal : « access_log /var/log/nginx/x.log … ; » ou
// « CustomLog "/var/log/apache2/x.log" combined ».
var reCheminJournal = regexp.MustCompile(`(?m)^\s*(?:access_log|CustomLog)\s+"?(/[^\s";]+)`)

// Bornes de la recherche.
const (
	maxFichiersConfig = 100
	maxOctetsConfig   = 256 << 10
	ageMaxJournal     = 7 * 24 * time.Hour
)

// fichiersHote : journaux d'accès trouvés sur la machine (chemin → serveur).
func fichiersHote(racine string) map[string]string {
	out := map[string]string{}
	for _, d := range dossiersHabituels {
		ms, _ := filepath.Glob(filepath.Join(racine, d.motif))
		for _, m := range ms {
			if journalAcces(m) {
				out[m] = d.serveur
			}
		}
	}
	lus := 0
	for _, c := range configurations {
		ms, _ := filepath.Glob(filepath.Join(racine, c.motif))
		for _, m := range ms {
			if lus >= maxFichiersConfig {
				return out
			}
			lus++
			for _, chemin := range cheminsConfig(m) {
				// Chemins de la configuration : sous /var/log seulement (un
				// chemin avec une variable nginx, « $host », est ignoré).
				if !strings.HasPrefix(chemin, "/var/log/") || strings.ContainsAny(chemin, "$*?") {
					continue
				}
				p := filepath.Join(racine, chemin)
				if journalAcces(p) {
					if _, deja := out[p]; !deja {
						out[p] = c.serveur
					}
				}
			}
		}
	}
	return out
}

// cheminsConfig : chemins des journaux d'accès écrits dans un fichier de
// configuration (lecture bornée).
func cheminsConfig(chemin string) []string {
	st, err := os.Lstat(chemin)
	if err != nil || !st.Mode().IsRegular() && st.Mode()&os.ModeSymlink == 0 {
		return nil // sites-enabled : liens symboliques vers sites-available, admis
	}
	f, err := os.Open(chemin) // #nosec G304 -- fichier de configuration trouvé sous les dossiers fixes des serveurs web
	if err != nil {
		return nil
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxOctetsConfig))
	if err != nil {
		return nil
	}
	var out []string
	for _, m := range reCheminJournal.FindAllSubmatch(b, 50) {
		out = append(out, filepath.Clean(string(m[1])))
	}
	return out
}

// journalAcces : fichier ordinaire, récent, pas un journal d'erreurs ni une
// archive de la rotation.
func journalAcces(chemin string) bool {
	nom := strings.ToLower(filepath.Base(chemin))
	if strings.Contains(nom, "error") || strings.HasSuffix(nom, ".gz") || strings.HasSuffix(nom, ".zst") ||
		strings.HasSuffix(nom, ".xz") || strings.HasSuffix(nom, ".bz2") || rotation(nom) {
		return false
	}
	st, err := os.Lstat(chemin)
	if err != nil || !st.Mode().IsRegular() {
		return false
	}
	return time.Since(st.ModTime()) < ageMaxJournal
}

// rotation : « access.log.1 », « access.log-20261213 ».
func rotation(nom string) bool {
	if i := strings.LastIndexAny(nom, ".-"); i >= 0 && i+1 < len(nom) {
		fin := nom[i+1:]
		for j := 0; j < len(fin); j++ {
			if fin[j] < '0' || fin[j] > '9' {
				return false
			}
		}
		return true
	}
	return false
}

// fichiersConteneur : journaux d'accès écrits dans les volumes d'un
// conteneur de serveur web : NPM (/data/logs/proxy-host-*_access.log),
// Traefik ou Caddy avec un fichier d'accès dans un volume de logs.
func fichiersConteneur(racine string, c dockerlogs.Conteneur) map[string]string {
	sv := serveurImage(c.Image)
	if sv == "" {
		return nil
	}
	out := map[string]string{}
	for _, m := range c.Montages {
		if !filepath.IsAbs(m.Source) || m.Source == "/" {
			continue
		}
		var motifs []string
		switch {
		case sv == "npm" && m.Destination == "/data":
			motifs = []string{"logs/proxy-host-*_access.log"}
		case sv == "npm" && m.Destination == "/data/logs":
			motifs = []string{"proxy-host-*_access.log"}
		case sv != "npm" && strings.Contains(strings.ToLower(m.Destination), "log"):
			motifs = []string{"*access*.log", "*access*.json"}
		}
		for _, motif := range motifs {
			ms, _ := filepath.Glob(filepath.Join(racine, m.Source, motif))
			for _, f := range ms {
				if journalAcces(f) {
					out[f] = sv
				}
			}
		}
	}
	return out
}
