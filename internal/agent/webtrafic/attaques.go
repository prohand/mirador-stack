// SPDX-License-Identifier: GPL-3.0-or-later

package webtrafic

import (
	"net/url"
	"strings"
	"sync"
	"sync/atomic"

	"mirador-stack/internal/protocole"
)

// Requêtes d'attaque (SPEC § 355). L'adresse complète est regardée une fois,
// à la lecture de la ligne ; seuls le genre et le chemin sans paramètres sont
// gardés : la partie après « ? » ne quitte jamais la machine.

// Textes cherchés en minuscules, une fois les %xx décodés.
var (
	textesAttaque = []struct{ genre, texte string }{
		{"sql", "union select"}, {"sql", "union all select"}, {"sql", "union/**/"}, {"sql", "information_schema"},
		{"sql", "' or '"}, {"sql", "' or 1"}, {"sql", " or 1=1"}, {"sql", " and 1=1"}, {"sql", "pg_sleep("}, {"sql", "sleep("},
		{"sql", "benchmark("}, {"sql", "waitfor delay"}, {"sql", "extractvalue("}, {"sql", "updatexml("},
		{"xss", "<script"}, {"xss", "onerror="}, {"xss", "<svg/onload"}, {"xss", "<svg onload"},
		{"commande", "${jndi:"}, {"commande", "/bin/sh"}, {"commande", "/bin/bash"}, {"commande", "eval-stdin.php"},
		{"commande", "allow_url_include"}, {"commande", "auto_prepend_file"}, {"commande", "<?php"}, {"commande", ";wget "},
		{"commande", ";curl "}, {"commande", "|wget "}, {"commande", "|curl "}, {"commande", "cmd.exe"}, {"commande", "invokefunction&function="},
		{"remontée", "../.."}, {"remontée", `..\..`}, {"remontée", "/etc/passwd"}, {"remontée", "/proc/self/environ"}, {"remontée", "win.ini"},
	}
	// Fichiers qui ne doivent jamais être lisibles sur un site.
	fichiersSensibles = []string{"/.env", "/.git/", "/.svn/", "/.aws/", "/.ssh/", "/.docker/", "/.htpasswd", "/.npmrc", "/.pypirc",
		"/id_rsa", "/id_ed25519", "/wp-config.php.", "/wp-config.php~", "/wp-config.bak", "/wp-config.old", "/dump.sql", "/backup.sql", "/database.sql",
		"/db.sql", "/phpinfo.php", "/docker-compose.yml", "/credentials.json"}
	// Pages de connexion et d'administration cherchées au hasard.
	pagesConnexion = []string{"/wp-login.php", "/wp-admin/", "/xmlrpc.php", "/phpmyadmin", "/pma/", "/administrator/", "/manager/html",
		"/boaform/", "/hnap1", "/cgi-bin/luci", "/setup.cgi", "/solr/admin"}
)

// genreAttaque : "" pour une requête ordinaire (presque toutes).
func genreAttaque(s string) string {
	if len(s) > 2048 {
		s = s[:2048]
	}
	bas := strings.ToLower(s)
	for range 2 { // « %252e » : codé deux fois
		if !strings.ContainsAny(bas, "%+") {
			break
		}
		d, err := url.QueryUnescape(bas)
		if err != nil {
			break
		}
		bas = strings.ToLower(d)
	}
	// Rien de tout cela sans l'un de ces caractères.
	if strings.ContainsAny(bas, " <$;|\\({'*?") || strings.Contains(bas, "..") || strings.Contains(bas, "/etc/") || strings.Contains(bas, "/proc/") || strings.Contains(bas, ".php") {
		for _, x := range textesAttaque {
			if strings.Contains(bas, x.texte) {
				return x.genre
			}
		}
	}
	chemin, _, _ := strings.Cut(bas, "?")
	for _, x := range fichiersSensibles {
		if strings.Contains(chemin, x) {
			return "fichier"
		}
	}
	for _, x := range pagesConnexion {
		if strings.Contains(chemin, x) {
			return "connexion"
		}
	}
	return ""
}

// poserChemin : chemin sans paramètres, et genre d'attaque.
func (r *Requete) poserChemin(s string) {
	r.Chemin, r.Attaque = cheminSansRequete(s), genreAttaque(s)
}

const (
	maxSitesAccueil = 500 // tailles d'accueil gardées
	maxServis       = 50  // fichiers sensibles « 200 » gardés par site
)

type cleAttaque struct {
	genre, site, chemin, client string
	code                        int
}

// attaques : ce qui attend l'envoi.
type attaques struct {
	actif   atomic.Bool
	mu      sync.Mutex
	lignes  map[cleAttaque]int
	accueil map[string]int64            // site → taille de sa page d'accueil
	servis  map[string]map[string]int64 // site → fichier sensible → taille
}

// noter : appelé pour chaque ligne lue si actif.
func (a *attaques) noter(r *Requete, o *Options) {
	if r.Attaque == "" {
		// Un site qui répond sa page d'accueil à tout : sa taille le montre.
		if r.Chemin == "/" && r.Code == 200 && r.Envoye > 0 && r.Methode == "GET" {
			a.mu.Lock()
			if _, vu := a.accueil[siteDe(r)]; vu || len(a.accueil) < maxSitesAccueil {
				if a.accueil == nil {
					a.accueil = map[string]int64{}
				}
				a.accueil[siteDe(r)] = r.Envoye
			}
			a.mu.Unlock()
		}
		return
	}
	// Page de connexion d'un site qui l'a vraiment : pas une attaque, sauf
	// un mot de passe refusé par WordPress (POST qui répond 200).
	if r.Attaque == "connexion" && r.Code < 400 && (r.Methode != "POST" || r.Code != 200) {
		return
	}
	k := cleAttaque{r.Attaque, siteDe(r), cheminDirect(r.Chemin, o.Masquer), adresseClient(r.IP, o.Adresses), r.Code}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.lignes == nil {
		a.lignes, a.servis = map[cleAttaque]int{}, map[string]map[string]int64{}
	}
	if _, vu := a.lignes[k]; !vu && len(a.lignes) >= protocole.MaxAttaquesWeb {
		k.chemin, k.code = "", 0 // trop de chemins : seul le nombre reste
		if _, vu := a.lignes[k]; !vu && len(a.lignes) >= 2*protocole.MaxAttaquesWeb {
			return
		}
	}
	a.lignes[k]++
	if r.Attaque == "fichier" && r.Code == 200 && r.Envoye > 0 && r.Methode == "GET" {
		s := a.servis[k.site]
		if s == nil {
			if len(a.servis) >= maxSitesAccueil {
				return
			}
			s = map[string]int64{}
			a.servis[k.site] = s
		}
		if len(s) < maxServis {
			s[k.chemin] = r.Envoye
		}
	}
}

// vraimentServi : ni la page d'accueil, ni une réponse unique donnée à tout.
func (a *attaques) vraimentServi(site, chemin string) bool {
	taille, ok := a.servis[site][chemin]
	if !ok || taille == a.accueil[site] {
		return false
	}
	for c, t := range a.servis[site] {
		if c != chemin && t == taille {
			return false
		}
	}
	return true
}

// GarderAttaques : réponse du serveur.
func (l *Lecteur) GarderAttaques(oui bool) {
	oui = oui && !l.opt.SansDetail
	l.att.actif.Store(oui)
	if !oui {
		l.att.mu.Lock()
		l.att.lignes, l.att.servis, l.att.accueil = nil, nil, nil
		l.att.mu.Unlock()
	}
}

// Attaques : lignes à envoyer, retirées de la mémoire.
func (l *Lecteur) Attaques() protocole.AttaquesWeb {
	a := &l.att
	a.mu.Lock()
	defer a.mu.Unlock()
	var e protocole.AttaquesWeb
	for k, n := range a.lignes {
		if len(e.Lignes) >= protocole.MaxAttaquesWeb {
			break // le reste au prochain envoi
		}
		e.Lignes = append(e.Lignes, protocole.AttaqueWeb{Genre: k.genre, Site: k.site, Chemin: k.chemin, Code: k.code, Client: k.client, N: n,
			Servi: k.genre == "fichier" && k.code == 200 && a.vraimentServi(k.site, k.chemin)})
		delete(a.lignes, k)
	}
	if len(a.lignes) == 0 {
		clear(a.servis)
	}
	return e
}
