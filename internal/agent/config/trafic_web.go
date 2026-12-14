// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
)

// Trafic web, lot 4 (SPEC § 219.14) : formats personnalisés par source et
// repli sur les métriques du serveur web quand aucun journal n'est lisible.

// RepliWeb : page de métriques d'un serveur web, lue seulement si aucun
// journal de ce serveur n'est lu sur la machine.
type RepliWeb struct {
	// Serveur : « traefik », « caddy » ou « nginx » (page stub_status).
	Serveur string `json:"serveur"`
	// Adresse : http://IP[:port]/chemin ; IP de la boucle locale ou du LAN,
	// jamais un nom (rien à résoudre, rien à détourner).
	Adresse string `json:"adresse"`
}

// Bornes du lot 4.
const (
	MaxFormatsWeb = 20
	MaxReplisWeb  = 5
	// LongueurFormatWebMax : comme webtrafic.LongueurModeleMax (le paquet
	// config ne dépend pas de webtrafic ; le modèle est compilé, donc
	// vérifié en entier, par l'agent).
	LongueurFormatWebMax = 1000
)

// ServeursRepliWeb : serveurs dont la page de métriques est comprise.
var ServeursRepliWeb = map[string]bool{"traefik": true, "caddy": true, "nginx": true}

// AdresseRepliWeb : adresse découpée et contrôlée. http seulement (page
// locale ou du LAN, sans identifiant), hôte = adresse IP littérale de la
// boucle locale ou privée.
func AdresseRepliWeb(s string) (*url.URL, error) {
	if len(s) > 256 {
		return nil, errors.New("adresse trop longue")
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "http" || u.Host == "" {
		return nil, errors.New("adresse http://IP[:port]/chemin attendue")
	}
	if u.User != nil || u.Fragment != "" || u.Opaque != "" || u.RawQuery != "" {
		return nil, errors.New("adresse sans identifiant, ni « ? », ni « # »")
	}
	if !reCheminExporteur.MatchString(u.EscapedPath()) {
		return nil, errors.New("chemin avec des caractères refusés")
	}
	hote, port, err := net.SplitHostPort(u.Host)
	if err != nil {
		hote, port = strings.Trim(u.Host, "[]"), ""
	}
	if port != "" {
		if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
			return nil, errors.New("port invalide")
		}
	}
	a, err := netip.ParseAddr(hote)
	if err != nil || a.Zone() != "" {
		return nil, errors.New("adresse IP attendue (ex. 127.0.0.1:8080), pas un nom")
	}
	if !a.IsLoopback() && !AdressePrivee(a) {
		return nil, errors.New("adresse de la machine (127.0.0.1) ou du LAN attendue")
	}
	return u, nil
}

// ValiderTraficWeb : formats et replis, pour le serveur (première erreur).
func ValiderTraficWeb(formats map[string]string, replis []RepliWeb) error {
	if e := validerTraficWeb(formats, replis); len(e) > 0 {
		return errors.New(e[0])
	}
	return nil
}

// validerTraficWeb : formats et replis (messages sans recopier de valeur
// longue).
func validerTraficWeb(formats map[string]string, replis []RepliWeb) []string {
	var erreurs []string
	if len(formats) > MaxFormatsWeb {
		erreurs = append(erreurs, fmt.Sprintf("trafic_web_formats : %d sources au plus", MaxFormatsWeb))
	}
	for src, f := range formats {
		if err := ValiderSourceWeb(src); err != nil {
			erreurs = append(erreurs, fmt.Sprintf("trafic_web_formats : %v", err))
		}
		if f == "" || len(f) > LongueurFormatWebMax || strings.ContainsAny(f, "\x00\r\n") {
			erreurs = append(erreurs, fmt.Sprintf("trafic_web_formats : format de %q vide, trop long ou sur plusieurs lignes", src))
		}
	}
	if len(replis) > MaxReplisWeb {
		erreurs = append(erreurs, fmt.Sprintf("trafic_web_repli : %d adresses au plus", MaxReplisWeb))
	}
	for _, r := range replis {
		if !ServeursRepliWeb[r.Serveur] {
			erreurs = append(erreurs, "trafic_web_repli : serveur « traefik », « caddy » ou « nginx » attendu")
		}
		if _, err := AdresseRepliWeb(r.Adresse); err != nil {
			erreurs = append(erreurs, fmt.Sprintf("trafic_web_repli : %v", err))
		}
	}
	return erreurs
}
