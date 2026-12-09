// SPDX-License-Identifier: GPL-3.0-or-later

// Package heure : fuseau horaire par défaut du serveur (SPEC § 167).
//
// Avant, « Europe/Paris » était écrit en dur (installation de l'auteur).
// Maintenant le défaut suit la machine : variable TZ, sinon le lien
// /etc/localtime, sinon UTC. Le fuseau reste réglable dans l'interface
// (Réglages › Interface, assistant de premier démarrage).
//
// Coût : calculé une seule fois (une lecture de lien au plus), rien ensuite.
package heure

import (
	"os"
	"strings"
	"sync"
	"time"
)

var (
	une    sync.Once
	defaut string
)

// FuseauDefaut : nom IANA du fuseau de la machine (« Europe/Paris »,
// « America/New_York »…) ou « UTC ». Toujours un nom que time.LoadLocation
// accepte.
func FuseauDefaut() string {
	une.Do(func() { defaut = trouver(os.Getenv("TZ"), lienLocaltime()) })
	return defaut
}

// lienLocaltime : cible du lien /etc/localtime (« » s'il n'existe pas).
func lienLocaltime() string {
	cible, err := os.Readlink("/etc/localtime")
	if err != nil {
		return ""
	}
	return cible
}

// trouver : choix du fuseau (séparé pour les tests). tz : variable TZ ;
// lien : cible de /etc/localtime (ex. « /usr/share/zoneinfo/Europe/Paris »).
func trouver(tz, lien string) string {
	tz = strings.TrimPrefix(strings.TrimSpace(tz), ":") // « :Europe/Paris » est permis par la libc
	if valide(tz) {
		return tz
	}
	if i := strings.Index(lien, "zoneinfo/"); i >= 0 {
		if nom := lien[i+len("zoneinfo/"):]; valide(nom) {
			return nom
		}
	}
	return "UTC"
}

// valide : nom IANA connu (pas de chemin absolu, pas de « Local »).
func valide(nom string) bool {
	if nom == "" || nom == "Local" || strings.HasPrefix(nom, "/") || strings.Contains(nom, "..") || len(nom) > 64 {
		return false
	}
	_, err := time.LoadLocation(nom)
	return err == nil
}
