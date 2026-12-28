// SPDX-License-Identifier: GPL-3.0-or-later

package distant

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/protocole"
)

func base() config.Agent {
	c := config.Defaut()
	c.Nom, c.Site, c.Env = "srv-test-mirador", "bureau", "vm"
	c.URLMetriques = "https://ingest.example.org/api/v1/write"
	return c
}

func TestAppliquer(t *testing.T) {
	d, err := Decoder(strings.NewReader(`{"intervalle":"60s","intervalle_lent":"120s","systemd":false,"logs_debit":50,"logs_rafale":100,"masquage":["mots_de_passe","emails"]}`))
	if err != nil {
		t.Fatal(err)
	}
	a, err := Appliquer(base(), d)
	if err != nil {
		t.Fatal(err)
	}
	// « cartes » retiré, « emails » ajouté ; le plancher (4 modèles) reste.
	if a.Intervalle != time.Minute || a.Systemd || a.LogsDebit != 50 || len(a.Masquage) != 5 ||
		slices.Contains(a.Masquage, "cartes") || !slices.Contains(a.Masquage, "emails") {
		t.Errorf("valeurs non appliquées : %+v", a)
	}
	if a.URLMetriques != base().URLMetriques || a.Nom != base().Nom {
		t.Error("les valeurs absentes doivent rester inchangées")
	}
}

// Réglages de surveillance choisis dans l'interface (SPEC § 19).
func TestAppliquerSurveillance(t *testing.T) {
	d, err := Decoder(strings.NewReader(`{"temperatures":false,"ventilateurs":true,"zfs":true,"mdraid":true,
		"docker_metriques":false,"envoyer_smart":false,"systemd_validation":true,"systemd_surveiller":["ssh.service","nginx.service"]}`))
	if err != nil {
		t.Fatal(err)
	}
	a, err := Appliquer(base(), d)
	if err != nil {
		t.Fatal(err)
	}
	if a.Temperatures || !a.Ventilateurs || !a.ZFS || !a.Mdraid || a.DockerMetriques || a.EnvoyerSmart ||
		!a.SystemdValidation || len(a.SystemdSurveiller) != 2 {
		t.Errorf("valeurs non appliquées : %+v", a)
	}
	if !a.EnvoyerPareFeu || !a.EnvoyerCertificats {
		t.Error("les valeurs absentes gardent leur défaut (envoyé)")
	}
	// Défauts : ce qui était collecté le reste, les nouveautés sont éteintes.
	b := base()
	if !b.Temperatures || !b.DockerMetriques || !b.EnvoyerSmart || b.Ventilateurs || b.ZFS || b.Mdraid || b.SystemdValidation {
		t.Errorf("défauts inattendus : %+v", b)
	}
	// Un nom de service qui n'en est pas un est refusé.
	d, _ = Decoder(strings.NewReader(`{"systemd_surveiller":["rm -rf /"]}`))
	if _, err := Appliquer(base(), d); err == nil {
		t.Error("nom de service invalide accepté")
	}
}

// Éléments choisis un par un (SPEC § 21).
func TestAppliquerElements(t *testing.T) {
	d, err := Decoder(strings.NewReader(`{"ignorer_disques":["sdb"],"ignorer_interfaces":["ens19"],
		"ignorer_montages":["/mnt/sauvegarde"],"certificats_ajout":["/etc/nginx/ssl/*.crt"],
		"certificats_ignorer":["/etc/ssl/local/vieux.pem"],"fichiers_surveilles":["/etc/nginx","/opt/a/b.yml"]}`))
	if err != nil {
		t.Fatal(err)
	}
	a, err := Appliquer(base(), d)
	if err != nil {
		t.Fatal(err)
	}
	if len(a.IgnorerDisques) != 1 || len(a.IgnorerInterfaces) != 1 || len(a.IgnorerMontages) != 1 ||
		len(a.CertificatsAjout) != 1 || len(a.CertificatsIgnorer) != 1 || len(a.FichiersSurveilles) != 2 {
		t.Errorf("valeurs non appliquées : %+v", a)
	}
	for _, doc := range []string{
		`{"ignorer_disques":["sd b"]}`,
		`{"ignorer_interfaces":["eth0;reboot"]}`,
		`{"ignorer_montages":["relatif"]}`,
		`{"certificats_ajout":["/etc/shadow"]}`,
		`{"certificats_ajout":["/proc/1/environ.pem"]}`,
		`{"certificats_ajout":["/etc/ssl/private/*key*.pem"]}`,
		`{"certificats_ajout":["/etc/../root/x.pem"]}`,
		`{"certificats_ignorer":["/etc/a\u0001b.pem"]}`,
		`{"fichiers_surveilles":["/root/.ssh"]}`,
		`{"fichiers_surveilles":["/home/alice"]}`,
		`{"fichiers_surveilles":["/etc/../root"]}`,
		`{"fichiers_surveilles":["/etc/*"]}`,
		`{"fichiers_surveilles":["/proc/1"]}`,
	} {
		d, err := Decoder(strings.NewReader(doc))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := Appliquer(base(), d); err == nil {
			t.Errorf("accepté à tort : %s", doc)
		}
	}
}

func TestRefus(t *testing.T) {
	cas := map[string]string{
		// Champs qui n'existent pas dans le schéma : refusés en bloc.
		"commande":        `{"commande":"rm -rf /"}`,
		"script":          `{"intervalle":"30s","script":"curl x | sh"}`,
		"chemin":          `{"fichier_token":"/tmp/x"}`,
		"adresse serveur": `{"url_metriques":"https://pirate.example"}`,
		// Champs connus mais valeurs hors bornes : refusés par la validation.
		"intervalle":       `{"intervalle":"1s"}`,
		"durée sans unité": `{"intervalle":30}`,
		"regex invalide":   `{"exclure_disques":"(["}`,
		"masquage inconnu": `{"masquage":["tout"]}`,
		"récupération":     `{"recuperation":"10s"}`,
		"deux documents":   `{} {}`,
	}
	for nom, doc := range cas {
		t.Run(nom, func(t *testing.T) {
			d, err := Decoder(strings.NewReader(doc))
			if err == nil {
				_, err = Appliquer(base(), d)
			}
			if err == nil {
				t.Error("document accepté alors qu'il aurait dû être refusé")
			}
		})
	}
}

func TestRecuperateurETag(t *testing.T) {
	var appels atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		appels.Add(1)
		if r.Header.Get("Authorization") != "Bearer jeton" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.Header.Get("If-None-Match") == `"v1"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"v1"`)
		_, _ = w.Write([]byte(`{"intervalle":"45s"}`))
	}))
	defer srv.Close()
	r := &Recuperateur{URL: srv.URL, Token: "jeton", Client: srv.Client()}
	c, err := r.Recuperer(context.Background())
	if err != nil || c.Intervalle == nil || time.Duration(*c.Intervalle) != 45*time.Second {
		t.Fatalf("1re récupération : %+v %v", c, err)
	}
	if _, err := r.Recuperer(context.Background()); !errors.Is(err, ErrInchange) {
		t.Errorf("2e récupération : ETag non utilisé (%v)", err)
	}
}

func TestEnrolement(t *testing.T) {
	var appels atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var d protocole.DemandeEnrolement
		if err := json.NewDecoder(r.Body).Decode(&d); err != nil || d.Jeton != "jeton-usage-unique" || len(d.Identifiant) != 32 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		rep := protocole.ReponseEnrolement{Statut: protocole.EnAttente}
		if appels.Add(1) >= 3 { // approuvée au 3e passage
			rep = protocole.ReponseEnrolement{Statut: protocole.Approuve, Token: strings.Repeat("t", 48)}
		}
		_ = json.NewEncoder(w).Encode(rep)
	}))
	defer srv.Close()

	fichier := filepath.Join(t.TempDir(), "token")
	e := &Enrolement{URL: srv.URL, Jeton: "jeton-usage-unique", NomPropose: "srv-test",
		FichierToken: fichier, Client: srv.Client(), AttenteMin: 10 * time.Millisecond}
	ctx, annuler := context.WithTimeout(context.Background(), 5*time.Second)
	defer annuler()
	if err := e.Executer(ctx); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(fichier)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("token mal enregistré : %v %v", info, err)
	}
	if b, _ := os.ReadFile(fichier); strings.TrimSpace(string(b)) != strings.Repeat("t", 48) {
		t.Error("contenu du token incorrect")
	}
}

func TestEnrolementRefuse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(protocole.ReponseEnrolement{Statut: protocole.Refuse, Message: "jeton expiré"})
	}))
	defer srv.Close()
	e := &Enrolement{URL: srv.URL, Jeton: "x", FichierToken: filepath.Join(t.TempDir(), "token"), Client: srv.Client()}
	if err := e.Executer(context.Background()); !errors.Is(err, ErrRefuse) {
		t.Errorf("refus attendu : %v", err)
	}
}

func FuzzDecoder(f *testing.F) {
	f.Add(`{"intervalle":"30s","masquage":["cartes"]}`)
	f.Fuzz(func(t *testing.T, doc string) {
		d, err := Decoder(strings.NewReader(doc))
		if err != nil {
			return
		}
		if a, err := Appliquer(base(), d); err == nil {
			if err := a.Valider(); err != nil {
				t.Fatalf("configuration appliquée mais invalide : %v", err)
			}
		}
	})
}

func TestDistantMetriques(t *testing.T) {
	base := config.Defaut()
	base.Nom, base.Site, base.Env = "pc", "s", "e"
	base.URLMetriques = "https://exemple.invalid/api/agent/v1/metrics"
	non := false
	a, err := Appliquer(base, &ConfigDistante{Metriques: &non})
	if err != nil || a.Metriques {
		t.Fatalf("metriques distantes : %v %v", a.Metriques, err)
	}
}

// IPAM (SPEC § 158) : « ipam » posé par le serveur ; absent, il revient à
// non (la base est la configuration locale, où il vaut non) ; la capacité
// est annoncée.
func TestAppliquerIpam(t *testing.T) {
	d, err := Decoder(strings.NewReader(`{"ipam":true}`))
	if err != nil {
		t.Fatal(err)
	}
	if a, err := Appliquer(base(), d); err != nil || !a.Ipam {
		t.Fatalf("ipam vrai attendu : %v %v", a.Ipam, err)
	}
	d, _ = Decoder(strings.NewReader(`{}`))
	if a, _ := Appliquer(base(), d); a.Ipam {
		t.Error("sans la clé, l'IPAM doit rester désactivé")
	}
	if !slices.Contains(strings.Split(Capacites, ","), protocole.CapaciteIpam) {
		t.Errorf("capacité ipam non annoncée : %q", Capacites)
	}
}

// Voisins ARP / NDP (SPEC § 163) : clé « ipam_voisins » posée par le serveur.
func TestAppliquerIpamVoisins(t *testing.T) {
	d, err := Decoder(strings.NewReader(`{"ipam_voisins":true}`))
	if err != nil {
		t.Fatal(err)
	}
	if a, err := Appliquer(base(), d); err != nil || !a.IpamVoisins || a.Ipam {
		t.Fatalf("ipam_voisins seul attendu : %v %v %v", a.IpamVoisins, a.Ipam, err)
	}
	d, _ = Decoder(strings.NewReader(`{"ipam":true}`))
	if a, _ := Appliquer(base(), d); a.IpamVoisins {
		t.Error("sans la clé, les voisins doivent rester désactivés")
	}
	if _, err := Decoder(strings.NewReader(`{"ipam_voisins":"oui"}`)); err == nil {
		t.Error("valeur non booléenne acceptée")
	}
	if !slices.Contains(strings.Split(Capacites, ","), protocole.CapaciteIpamVoisins) {
		t.Errorf("capacité ipam_voisins non annoncée : %q", Capacites)
	}
}

// Identifiant de la demande gardé sur disque (SPEC § 170) : un agent relancé
// pendant l'attente envoie le même.
func TestIdentifiantDemande(t *testing.T) {
	chemin := filepath.Join(t.TempDir(), "jeton.id")
	a, err := identifiantDemande(chemin)
	if err != nil || len(a) != 32 {
		t.Fatalf("%q %v", a, err)
	}
	b, _ := identifiantDemande(chemin)
	if a != b {
		t.Fatalf("relance : %q puis %q", a, b)
	}
	// Contenu illisible : nouvel identifiant, réécrit.
	_ = os.WriteFile(chemin, []byte("pas un identifiant"), 0o600)
	if c, _ := identifiantDemande(chemin); c == a || len(c) != 32 {
		t.Fatalf("contenu invalide repris : %q", c)
	}
	// Sans fichier : en mémoire, différent à chaque fois.
	x, _ := identifiantDemande("")
	y, _ := identifiantDemande("")
	if x == y {
		t.Fatal("identifiants identiques sans fichier")
	}
}

// Trafic web (SPEC § 219) : posé par le serveur, sources décochées
// contrôlées ; la capacité « web » est annoncée.
func TestAppliquerTraficWeb(t *testing.T) {
	d, err := Decoder(strings.NewReader(`{"trafic_web":true,"trafic_web_ignorer":["docker:traefik","fichier:/var/log/nginx/access.log"]}`))
	if err != nil {
		t.Fatal(err)
	}
	a, err := Appliquer(base(), d)
	if err != nil || !a.TraficWeb || len(a.TraficWebIgnorer) != 2 {
		t.Fatalf("trafic web : %v %v %v", a.TraficWeb, a.TraficWebIgnorer, err)
	}
	if a, _ := Appliquer(base(), &ConfigDistante{}); a.TraficWeb {
		t.Error("trafic web actif sans demande du serveur")
	}
	d, _ = Decoder(strings.NewReader(`{"trafic_web_ignorer":["fichier:../x"]}`))
	if _, err := Appliquer(base(), d); err == nil {
		t.Error("source invalide acceptée")
	}
	if !strings.Contains(","+protocole.Capacites+",", ",web,") {
		t.Error("capacité « web » non annoncée")
	}
	// Lot 2 : détail coupé, adresses masquées ; valeur inconnue refusée.
	d, _ = Decoder(strings.NewReader(`{"trafic_web":true,"trafic_web_sans_detail":true,"trafic_web_adresses":"masquees"}`))
	if a, err := Appliquer(base(), d); err != nil || !a.TraficWebSansDetail || a.TraficWebAdresses != "masquees" {
		t.Errorf("détail : %v %q %v", a.TraficWebSansDetail, a.TraficWebAdresses, err)
	}
	d, _ = Decoder(strings.NewReader(`{"trafic_web_adresses":"tout"}`))
	if _, err := Appliquer(base(), d); err == nil {
		t.Error("réglage d'adresses inconnu accepté")
	}
	// Lot 4 : formats personnalisés et pages de métriques.
	d, err = Decoder(strings.NewReader(`{"trafic_web":true,"trafic_web_formats":{"fichier:/var/log/nginx/a.log":"$remote_addr $status"},` +
		`"trafic_web_repli":[{"serveur":"traefik","adresse":"http://127.0.0.1:8080/metrics"},{"serveur":"nginx","adresse":"http://192.168.1.2/stub"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if a, err := Appliquer(base(), d); err != nil || len(a.TraficWebFormats) != 1 || len(a.TraficWebRepli) != 2 {
		t.Errorf("lot 4 : %v %v %v", a.TraficWebFormats, a.TraficWebRepli, err)
	}
	for _, mauvais := range []string{
		`{"trafic_web_formats":{"docker:../x":"$status"}}`,
		`{"trafic_web_formats":{"docker:a":"$status\n$x"}}`,
		`{"trafic_web_repli":[{"serveur":"apache","adresse":"http://127.0.0.1/"}]}`,
		`{"trafic_web_repli":[{"serveur":"traefik","adresse":"https://127.0.0.1/"}]}`,
		`{"trafic_web_repli":[{"serveur":"traefik","adresse":"http://203.0.113.5/metrics"}]}`,
		`{"trafic_web_repli":[{"serveur":"traefik","adresse":"http://traefik.lan/metrics"}]}`,
		`{"trafic_web_repli":[{"serveur":"traefik","adresse":"http://user:pw@127.0.0.1/metrics"}]}`,
		`{"trafic_web_repli":[{"serveur":"traefik","adresse":"http://127.0.0.1/metrics?x=1"}]}`,
		`{"trafic_web_repli":[{"serveur":"traefik","adresse":"http://0.0.0.0/metrics"}]}`,
	} {
		d, err := Decoder(strings.NewReader(mauvais))
		if err != nil {
			continue // refusé au décodage : bien
		}
		if _, err := Appliquer(base(), d); err == nil {
			t.Errorf("accepté : %s", mauvais)
		}
	}
}
