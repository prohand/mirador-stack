// SPDX-License-Identifier: GPL-3.0-or-later

package protocole

import (
	"regexp"
	"strings"
)

// Reconnaître une ligne de pare-feu (SPEC § 306).
//
// Une ligne de pare-feu est comptée puis, sauf réglage contraire, retirée des
// logs. Elle doit donc être reconnue à coup sûr : un texte choisi par un
// inconnu (nom d'utilisateur, page demandée…) peut contenir « IN= », « OUT= »
// et « SRC= ». Deux conditions :
//   - l'origine : le noyau, ou ulogd qui écrit pour lui (OriginePareFeu) ;
//   - la forme : « [heure] préfixe IN=… OUT=… » suivi seulement de champs du
//     noyau, jusqu'à la fin de la ligne (LignePaquet).

// OriginePareFeu : le programme qui a écrit la ligne peut-il être le pare-feu ?
// ident, unite, conteneur : champs de la ligne. Sous journald, une ligne du
// noyau n'a pas d'unité ; celle d'un compte local (« logger -t kernel ») en a
// une (sa session). declare : syslog d'un équipement, où l'en-tête du
// programme manque parfois.
func OriginePareFeu(ident, unite, conteneur string, declare bool) bool {
	if conteneur != "" {
		return false
	}
	switch {
	case ident == "kernel":
		return unite == ""
	case ident == "ulogd" || ident == "ulogd2":
		return unite == "" || strings.HasPrefix(unite, "ulogd")
	case ident == "":
		return declare && unite == ""
	}
	return false
}

// maxPrefixePaquet : préfixe du journal du pare-feu, le plus long permis par
// le noyau (nftables : 127 octets ; iptables : 29).
const maxPrefixePaquet = 127

var (
	// « IN= » collé au préfixe permis (« --log-prefix DROP » sans espace).
	reDebutPaquet = regexp.MustCompile(`IN=\S* OUT=\S*(?: |$)`)
	reHeureNoyau  = regexp.MustCompile(`^\s*\[\s*\d+\.\d+\]\s*`)
	// Autres messages du noyau qui citent un nom choisi par quelqu'un
	// (compte, processus, groupe, client NFS, appareil USB…).
	reCitation = regexp.MustCompile(`^(?:audit: type=|audit\(|cgroup: |Memory cgroup |lockd: |nfsd?: |rpc[\w.]*: |svc: |overlay(?:fs)?: |SELinux: |traps: |usb \d)`)
	// Champ du noyau : CLÉ=valeur, drapeau en majuscules (DF, SYN…),
	// FRAG:n, partie entre crochets ou parenthèses, texte masqué.
	reChampPaquet = regexp.MustCompile(`^(?:[A-Z][A-Za-z0-9]{0,15}=\S*|[A-Z]{2,12}|FRAG:\d+|\d+|bytes\]?|[\[(]\S*|\S*[\])]|\*{3})$`)
)

// LignePaquet : la ligne a-t-elle toute la forme d'un paquet écrit par le
// noyau ? Dans le doute, non : la ligne reste alors dans les logs.
func LignePaquet(msg string) bool { return lignePaquet(msg, maxPrefixePaquet) }

// LignePaquetSeule : comme LignePaquet, sans aucun préfixe. Certains
// équipements envoient « DROP_IN: IN=… » sans le nom du programme : le
// préfixe du pare-feu est alors pris pour le programme.
func LignePaquetSeule(msg string) bool { return lignePaquet(msg, 0) }

func lignePaquet(msg string, maxPrefixe int) bool {
	if !strings.Contains(msg, "SRC=") {
		return false
	}
	msg = msg[len(reHeureNoyau.FindString(msg)):]
	i := reDebutPaquet.FindStringIndex(msg)
	if i == nil || i[0] > maxPrefixe || reCitation.MatchString(msg[:i[0]]) {
		return false
	}
	source := false
	for _, champ := range strings.Fields(msg[i[0]:]) {
		if !reChampPaquet.MatchString(champ) {
			return false
		}
		source = source || strings.HasPrefix(champ, "SRC=")
	}
	return source
}
