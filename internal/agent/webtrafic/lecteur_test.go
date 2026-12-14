// SPDX-License-Identifier: GPL-3.0-or-later

package webtrafic

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/agent/dockerlogs"
	"mirador-stack/internal/agent/journal"
	"mirador-stack/internal/agent/metrics"
)

// texteLot : points du lot, « nom{étiquettes} valeur », un par ligne.
func texteLot(b *metrics.Batch) string {
	var sb strings.Builder
	for i := range b.Samples {
		s := &b.Samples[i]
		sb.WriteString(s.Name + "{")
		for _, l := range s.Labels[:s.N] {
			sb.WriteString(l.Name + "=" + l.Value + ",")
		}
		fmt.Fprintf(&sb, "} %g\n", s.Value)
	}
	return sb.String()
}

func ligneNginx(code int, hote string, duree float64) string {
	return fmt.Sprintf(`203.0.113.24 - - [13/Dec/2026:12:41:07 +0100] "GET /x HTTP/1.1" %d 1000 "-" "Mozilla/5.0" %.3f %s`+"\n", code, duree, hote)
}

func ajouter(t *testing.T, chemin, texte string) {
	t.Helper()
	f, err := os.OpenFile(chemin, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(texte); err != nil {
		t.Fatal(err)
	}
	f.Close()
}

// Fichiers sur l'hôte : trouvés, lus depuis la fin, rotation et
// troncature, journal d'erreurs et archives écartés.
func TestLecteurFichiers(t *testing.T) {
	racine := t.TempDir()
	dossier := filepath.Join(racine, "var/log/nginx")
	if err := os.MkdirAll(dossier, 0o755); err != nil {
		t.Fatal(err)
	}
	acces := filepath.Join(dossier, "access.log")
	ajouter(t, acces, ligneNginx(200, "cloud.exemple.fr", 0.1)) // déjà là : pas relu
	ajouter(t, filepath.Join(dossier, "error.log"), "2026/12/13 12:41:07 [error] x\n")
	ajouter(t, filepath.Join(dossier, "access.log.1"), ligneNginx(200, "vieux.exemple.fr", 0.1))
	// Chemin donné par la configuration de nginx.
	if err := os.MkdirAll(filepath.Join(racine, "etc/nginx/conf.d"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(racine, "var/log/sites"), 0o755); err != nil {
		t.Fatal(err)
	}
	photos := filepath.Join(racine, "var/log/sites/photos.log")
	ajouter(t, photos, "")
	ajouter(t, filepath.Join(racine, "etc/nginx/conf.d/photos.conf"), "server {\n  access_log /var/log/sites/photos.log combined;\n  access_log /var/log/$host.log;\n}\n")

	l := Nouveau(Options{Racine: racine})
	l.rechercher(t.Context())
	if len(l.fichiers) != 2 {
		t.Fatalf("fichiers suivis : %d, attendu 2 (access.log, photos.log)", len(l.fichiers))
	}
	l.lireFichiers() // ouverture à la fin
	ajouter(t, acces, ligneNginx(200, "cloud.exemple.fr", 0.04)+ligneNginx(502, "cloud.exemple.fr", 1.5)+"ligne illisible\n")
	ajouter(t, photos, ligneNginx(304, "photos.exemple.fr", 0.002))
	l.lireFichiers()
	// Rotation : l'ancien fichier renommé, un nouveau créé.
	ajouter(t, acces, ligneNginx(404, "cloud.exemple.fr", 0.003))
	if err := os.Rename(acces, acces+".1"); err != nil {
		t.Fatal(err)
	}
	ajouter(t, acces, ligneNginx(200, "cloud.exemple.fr", 0.2))
	l.lireFichiers()
	// Troncature : reprise au début.
	if err := os.Truncate(photos, 0); err != nil {
		t.Fatal(err)
	}
	l.lireFichiers() // lecture chaque seconde : la troncature se voit avant la réécriture
	ajouter(t, photos, ligneNginx(200, "photos.exemple.fr", 0.002))
	l.lireFichiers()

	b := metrics.NewBatch(64, nil)
	if err := l.Collecter(b); err != nil {
		t.Fatal(err)
	}
	txt := texteLot(b)
	for _, attendu := range []string{
		"mirador_web_requetes_total{site=cloud.exemple.fr,serveur=nginx,classe=2xx,} 2",
		"mirador_web_requetes_total{site=cloud.exemple.fr,serveur=nginx,classe=4xx,} 1",
		"mirador_web_requetes_total{site=cloud.exemple.fr,serveur=nginx,classe=5xx,} 1",
		"mirador_web_requetes_total{site=photos.exemple.fr,serveur=nginx,classe=3xx,} 1",
		"mirador_web_requetes_total{site=photos.exemple.fr,serveur=nginx,classe=2xx,} 1",
		"mirador_web_octets_total{site=cloud.exemple.fr,serveur=nginx,sens=envoye,} 4000",
		"mirador_web_duree_secondes_bucket{site=cloud.exemple.fr,serveur=nginx,le=0.05,} 2",
		"mirador_web_duree_secondes_bucket{site=cloud.exemple.fr,serveur=nginx,le=2.5,} 4",
		"mirador_web_duree_secondes_count{site=cloud.exemple.fr,serveur=nginx,} 4",
		"resultat=illisibles,} 1",
		"format=combined,etat=illisible,duree=1,hote=1,", // 1 ligne sur 5 illisible : plus de 10 %
	} {
		if !strings.Contains(txt, attendu) {
			t.Errorf("%q absent :\n%s", attendu, txt)
		}
	}
	if strings.Contains(txt, "vieux.exemple.fr") || strings.Contains(txt, "error.log") {
		t.Error("archive ou journal d'erreurs lu")
	}
	// Fichier supprimé : plus suivi au tour suivant.
	if err := os.Remove(photos); err != nil {
		t.Fatal(err)
	}
	l.rechercher(t.Context())
	if len(l.fichiers) != 1 {
		t.Errorf("après suppression : %d fichiers suivis", len(l.fichiers))
	}
}

// Source ignorée (case « Suivi » décochée) : pas lue.
func TestLecteurIgnorer(t *testing.T) {
	racine := t.TempDir()
	dossier := filepath.Join(racine, "var/log/nginx")
	if err := os.MkdirAll(dossier, 0o755); err != nil {
		t.Fatal(err)
	}
	acces := filepath.Join(dossier, "access.log")
	ajouter(t, acces, "")
	l := Nouveau(Options{Racine: racine, Ignorer: []string{"fichier:" + acces, "journal:haproxy", "docker:traefik"}})
	l.rechercher(t.Context())
	if len(l.fichiers) != 0 {
		t.Error("fichier ignoré suivi quand même")
	}
	l.Journal(&journal.Entree{Ident: "haproxy", Message: `198.51.100.7:40000 [13/Dec/2026:12:41:07.123] tcp-443 tls/srv1 0/1/5230 9120 -- 2/2/1/1/0 0/0`})
	if l.garderConteneur("traefik:v3.1", "traefik") {
		t.Error("conteneur ignoré suivi quand même")
	}
	if l.cpt.NbSites() != 0 {
		t.Error("journal ignoré lu quand même")
	}
}

// Journal du système (HAProxy) et sortie des conteneurs (Traefik) : les
// messages du programme ne comptent pas comme illisibles.
func TestLecteurJournalEtDocker(t *testing.T) {
	l := Nouveau(Options{})
	l.Journal(&journal.Entree{Ident: "haproxy", Message: "Proxy web started."})
	l.Journal(&journal.Entree{Ident: "haproxy", Message: `203.0.113.24:51234 [13/Dec/2026:12:41:07.123] https~ web/web1 0/0/1/40/41 200 2048 - - ---- 3/3/1/1/0 0/0 {cloud.exemple.fr} "GET / HTTP/1.1"`})
	l.Journal(&journal.Entree{Ident: "sshd", Message: "Accepted publickey"})
	if !l.garderConteneur("docker.io/library/traefik:v3.1@sha256:abc", "traefik") || l.garderConteneur("postgres:16", "base") ||
		l.garderConteneur("jc21/nginx-proxy-manager:latest", "npm") {
		t.Fatal("choix des conteneurs")
	}
	l.ligneDocker(time.Now(), `time="2026-12-13T11:41:07Z" level=info msg="Configuration loaded"`, "traefik", "stdout")
	l.ligneDocker(time.Now(), `{"ClientHost":"203.0.113.24","DownstreamStatus":200,"Duration":1000000,"RequestHost":"mirador.exemple.fr","RequestMethod":"POST","RequestPath":"/api"}`, "traefik", "stdout")
	l.ligneDocker(time.Now(), `{"ClientHost":"203.0.113.24","DownstreamStatus":200}`, "inconnu", "stdout")
	b := metrics.NewBatch(64, nil)
	_ = l.Collecter(b)
	txt := texteLot(b)
	for _, attendu := range []string{
		"mirador_web_requetes_total{site=cloud.exemple.fr,serveur=haproxy,classe=2xx,} 1",
		"mirador_web_requetes_total{site=mirador.exemple.fr,serveur=traefik,classe=2xx,} 1",
		"mirador_web_source_info{source=journal:haproxy,serveur=haproxy,format=haproxy_http,etat=lu,duree=1,hote=1,} 1",
		"mirador_web_source_info{source=docker:traefik,serveur=traefik,format=json,etat=lu,duree=1,hote=1,} 1",
	} {
		if !strings.Contains(txt, attendu) {
			t.Errorf("%q absent :\n%s", attendu, txt)
		}
	}
	if strings.Contains(txt, "illisibles,} 1") || strings.Contains(txt, "sshd") {
		t.Errorf("messages du programme comptés :\n%s", txt)
	}
}

func TestServeurImage(t *testing.T) {
	for image, attendu := range map[string]string{
		"traefik:v3.1": "traefik", "fosrl/pangolin:1.2": "", "caddy:2-alpine": "caddy", "nginx:1.27": "nginx",
		"lscr.io/linuxserver/swag": "nginx", "jc21/nginx-proxy-manager:2": "npm", "httpd:2.4": "apache", "haproxy:2.8": "haproxy",
		"registry.exemple.fr:5000/outils/traefik:v3": "traefik", "postgres:16": "", "registry:5000/nginx-exporter": "nginx",
	} {
		if s := serveurImage(image); s != attendu {
			t.Errorf("%s → %q, attendu %q", image, s, attendu)
		}
	}
}

// Volumes des conteneurs : NPM (/data/logs), Traefik (fichier d'accès dans
// un volume de logs).
func TestFichiersConteneur(t *testing.T) {
	racine := t.TempDir()
	npm := filepath.Join(racine, "opt/npm/data/logs")
	tr := filepath.Join(racine, "opt/traefik/logs")
	for _, d := range []string{npm, tr} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	ajouter(t, filepath.Join(npm, "proxy-host-1_access.log"), "x\n")
	ajouter(t, filepath.Join(npm, "proxy-host-1_error.log"), "x\n")
	ajouter(t, filepath.Join(tr, "access.log"), "x\n")
	ajouter(t, filepath.Join(tr, "traefik.log"), "x\n")
	f := fichiersConteneur(racine, dockerlogs.Conteneur{Image: "jc21/nginx-proxy-manager:latest", Montages: []dockerlogs.Montage{{Source: "/opt/npm/data", Destination: "/data"}}})
	if len(f) != 1 || f[filepath.Join(npm, "proxy-host-1_access.log")] != "npm" {
		t.Errorf("NPM : %v", f)
	}
	f = fichiersConteneur(racine, dockerlogs.Conteneur{Image: "traefik:v3", Montages: []dockerlogs.Montage{{Source: "/opt/traefik/logs", Destination: "/var/log/traefik"}, {Source: "/", Destination: "/hote"}}})
	if len(f) != 1 || f[filepath.Join(tr, "access.log")] != "traefik" {
		t.Errorf("Traefik : %v", f)
	}
}

// Bornes : 50 sites ; un nom jamais servi (Host inventé, réponse 4xx) va
// dans « autres ».
func TestBornesSites(t *testing.T) {
	c := NouveauxCompteurs()
	for i := 0; i < 80; i++ {
		c.Ajouter(&Requete{Hote: fmt.Sprintf("s%d.exemple.fr", i), Code: 200, Duree: -1}, "nginx")
	}
	c.Ajouter(&Requete{Hote: "invente.exemple.fr", Code: 404, Duree: -1}, "traefik")
	c.Ajouter(&Requete{Code: 200, Duree: -1}, "nginx")
	if n := c.NbSites(); n != MaxSites+3 { // 50 noms + autres (nginx) + autres (traefik) + « - »
		t.Errorf("%d sites, attendu %d", n, MaxSites+3)
	}
	// Oubli après 24 h sans requête : place rendue.
	c.maintenant = func() time.Time { return time.Now().Add(25 * time.Hour) }
	_ = c.Collecter
	c.Collecter(metrics.NewBatch(16, nil))
	if c.NbSites() != 0 || c.nbNoms != 0 {
		t.Errorf("après 25 h : %d sites, %d noms", c.NbSites(), c.nbNoms)
	}
}
