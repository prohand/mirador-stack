// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Points de cybersécurité acceptés (« C'est voulu », SPEC § 344) : réglage
// « cyber.acceptes », une clé « genre|machine » ou « genre|machine|… » par
// point. Ils suivent la machine renommée et partent avec elle ; sinon une
// nouvelle machine du même nom hériterait de points cachés.

// CleCyberAcceptes : clé dans la table reglages.
const CleCyberAcceptes = "cyber.acceptes"

// genresCyberMachine : genres dont le deuxième morceau est une MACHINE. Les
// autres citent une sonde, un domaine, une adresse ou un module (« tls|web1 »
// est la sonde web1) et ne bougent pas. À compléter avec tout nouveau genre
// qui a une machine (TestRevue2512GenresCyber le vérifie).
var genresCyberMachine = map[string]bool{"ssh-vide": true, "ssh-root": true, "ssh-mdp": true, "cles": true, "port": true,
	"ct": true, "ct-port": true, "sudo": true, "sudo-peu": true, "support": true, "oubli": true,
	"cle-faible": true, "win-av": true, "win-sig": true, "win-disque": true, "img": true, "sauv": true, "parti": true, "secret-log": true,
	"trace": true, "trace-refus": true, "suid-ecarte": true, "bilan": true}

// PointAccepte : un point accepté.
type PointAccepte struct {
	Cle   string `json:"cle"`
	Texte string `json:"texte"` // en français
	Par   string `json:"par"`
	Le    int64  `json:"le"`
	Jusqu int64  `json:"jusqu,omitempty"` // reporté jusque-là ; 0 : accepté pour toujours
	// Machine, Avant : clé raccourcie (CouperCleCyber) d'une machine
	// renommée. L'empreinte de la clé contient l'ancien nom et ne se recalcule
	// pas : le point garde sa clé, et on note que la machine « Avant »
	// s'appelle maintenant « Machine ».
	Machine string `json:"machine,omitempty"`
	Avant   string `json:"avant,omitempty"`
}

// MachineDeCle : machine citée par la clé ("" : aucune).
func MachineDeCle(cle string) string {
	genre, reste, _ := strings.Cut(cle, "|")
	if !genresCyberMachine[genre] {
		return ""
	}
	m, _, _ := strings.Cut(reste, "|")
	return m
}

// RemplacerMachineCle : même clé (entière, pas raccourcie) pour une autre machine.
func RemplacerMachineCle(cle, nouveau string) string {
	genre, reste, _ := strings.Cut(cle, "|")
	_, fin, suite := strings.Cut(reste, "|")
	if suite {
		return genre + "|" + nouveau + "|" + fin
	}
	return genre + "|" + nouveau
}

// CouperCleCyber : clé d'un point accepté, 200 octets au plus. Sans espace
// au bout (droit sans détail) : le formulaire l'enlève, et la clé reçue ne
// serait plus celle de la ligne (SPEC § 363). Trop longue : la fin est
// remplacée par une empreinte du tout, sinon un droit de plus, coupé,
// passerait inaperçu (SPEC § 365).
func CouperCleCyber(s string) string {
	s = strings.TrimSpace(s)
	if len(s) <= 200 {
		return s
	}
	h := sha256.Sum256([]byte(s))
	n := 160
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "#" + hex.EncodeToString(h[:12])
}

// reCleCoupee : fin d'une clé raccourcie par CouperCleCyber.
var reCleCoupee = regexp.MustCompile(`#[0-9a-f]{24}$`)

func cleCoupee(cle string) bool { return len(cle) > 175 && reCleCoupee.MatchString(cle) }

// pointDe : le point concerne-t-il cette machine ?
func pointDe(p PointAccepte, machine string) bool {
	if p.Machine != "" {
		return p.Machine == machine
	}
	return MachineDeCle(p.Cle) == machine
}

// suivreAcceptes : nouveau vide, les points de la machine partent. Vrai si
// la liste a changé.
func suivreAcceptes(l *[]PointAccepte, ancien, nouveau string) bool {
	if !slices.ContainsFunc(*l, func(p PointAccepte) bool { return pointDe(p, ancien) }) {
		return false
	}
	// Reste d'une vieille machine du nouveau nom : ce n'est pas celle-ci.
	*l = slices.DeleteFunc(*l, func(p PointAccepte) bool {
		return nouveau == "" && pointDe(p, ancien) || nouveau != "" && pointDe(p, nouveau)
	})
	for i := range *l {
		p := &(*l)[i]
		switch {
		case !pointDe(*p, ancien):
		case p.Machine != "":
			if p.Machine = nouveau; p.Avant == nouveau { // nom d'origine repris
				p.Machine, p.Avant = "", ""
			}
		case cleCoupee(p.Cle):
			p.Machine, p.Avant = nouveau, ancien
		default:
			p.Cle = CouperCleCyber(RemplacerMachineCle(p.Cle, nouveau))
		}
	}
	return true
}

// compterAcceptes : points acceptés de la machine (aperçu).
func compterAcceptes(brut string, nom string, t time.Time) (n int) {
	var l []PointAccepte
	_ = json.Unmarshal([]byte(brut), &l) // abîmé : rien ne suivra non plus
	for _, p := range l {
		if pointDe(p, nom) && (p.Jusqu == 0 || p.Jusqu > t.Unix()) {
			n++
		}
	}
	return n
}
