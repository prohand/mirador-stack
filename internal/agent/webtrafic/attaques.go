// SPDX-License-Identifier: GPL-3.0-or-later

package webtrafic

import (
	"net/url"
	"slices"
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
	maxSitesReponses = 200 // sites dont on retient des réponses « 200 »
	maxReponses      = 30  // réponses différentes gardées par site
	grandePage       = 2048
)

type cleAttaque struct {
	genre, site, chemin, client string
	code                        int
}

// attaques : ce qui attend l'envoi.
type attaques struct {
	actif    atomic.Bool
	mu       sync.Mutex
	lignes   map[cleAttaque]int
	reponses map[string][]reponse // site → réponses « 200 »
}

// reponse « 200 » d'un site : page d'accueil, page de connexion ou fichier
// sensible. Gardée d'un envoi à l'autre : un balayage lent demande un fichier
// par heure (SPEC § 444).
type reponse struct {
	chemin string
	taille int64
	unique bool // aucune autre adresse n'a donné la même page
}

// memePage : deux réponses de même taille. Une grande page de connexion recopie
// l'adresse demandée ou un jeton : quelques octets d'écart. En dessous de
// 2 Ko, la taille d'un vrai .env : taille exacte seulement.
func memePage(a, b reponse) bool {
	ecart := max(a.taille, b.taille) - min(a.taille, b.taille)
	if min(a.taille, b.taille) < grandePage {
		return ecart == 0
	}
	n := len(a.chemin) - len(b.chemin)
	return ecart <= max(a.taille, b.taille)*3/100+8*int64(max(n, -n))
}

// retenir une réponse « 200 » (a.mu tenu).
func (a *attaques) retenir(site, chemin string, taille int64) {
	l, connu := a.reponses[site]
	if !connu && len(a.reponses) >= maxSitesReponses {
		for x := range a.reponses { // un au hasard : des noms inventés ne prennent pas toute la place
			delete(a.reponses, x)
			break
		}
	}
	n := reponse{chemin, taille, true}
	for i := range l {
		if l[i].chemin == chemin {
			if memePage(l[i], n) {
				l[i].taille = taille
				return
			}
			l = slices.Delete(l, i, i+1) // la page a changé
			break
		}
	}
	for i := range l {
		if memePage(l[i], n) {
			l[i].unique, n.unique = false, false
		}
	}
	if n.unique || len(l) < maxReponses/2 { // une page de plus parmi d'autres pareilles n'apprend rien
		if len(l) >= maxReponses {
			l = slices.Delete(l, 0, 1)
		}
		l = append(l, n)
	}
	if a.reponses == nil {
		a.reponses = map[string][]reponse{}
	}
	a.reponses[site] = l
}

// pagePangolin : l'interface de Pangolin (son routeur Traefik « next-router »)
// répond « 200 » avec sa page de connexion à n'importe quelle adresse. Elle ne
// sert aucun fichier du disque.
func pagePangolin(r *Requete) bool { return r.Routeur == "next-router" }

// noter : appelé pour chaque ligne lue si actif.
func (a *attaques) noter(r *Requete, o *Options) {
	if r.Attaque == "" {
		// Un site qui répond sa page d'accueil à tout : sa taille le montre.
		if r.Chemin == "/" && r.Code == 200 && r.Envoye > 0 && r.Methode == "GET" {
			a.mu.Lock()
			a.retenir(siteDe(r), "/", r.Envoye)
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
		a.lignes = map[cleAttaque]int{}
	}
	if _, vu := a.lignes[k]; !vu && len(a.lignes) >= protocole.MaxAttaquesWeb {
		k.chemin, k.code = "", 0 // trop de chemins : seul le nombre reste
		if _, vu := a.lignes[k]; !vu && len(a.lignes) >= 2*protocole.MaxAttaquesWeb {
			return
		}
	}
	a.lignes[k]++
	if r.Attaque == "fichier" && r.Code == 200 && r.Envoye > 0 && r.Methode == "GET" && !pagePangolin(r) {
		a.retenir(k.site, k.chemin, r.Envoye)
	}
}

// vraimentServi : ni la page d'accueil, ni une réponse unique donnée à tout.
func (a *attaques) vraimentServi(site, chemin string) bool {
	for _, x := range a.reponses[site] {
		if x.chemin == chemin {
			return x.unique
		}
	}
	return false
}

// GarderAttaques : réponse du serveur.
func (l *Lecteur) GarderAttaques(oui bool) {
	oui = oui && !l.opt.SansDetail
	l.att.actif.Store(oui)
	if !oui {
		l.att.mu.Lock()
		l.att.lignes, l.att.reponses = nil, nil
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
	return e
}
