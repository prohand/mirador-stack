// SPDX-License-Identifier: GPL-3.0-or-later

package protocole

import (
	"crypto/tls"
	"slices"
	"strings"
)

// EnteteEchange : échange de clés de la liaison vue par l'agent (ex.
// « X25519MLKEM768 »), joint au battement (SPEC § 575). L'agent seul le sait :
// derrière un proxy, le serveur ne voit pas ce chiffrement. Un en-tête, pas un
// champ du battement : un serveur plus ancien l'ignore, alors qu'il refuserait
// un champ inconnu.
const EnteteEchange = "X-Mirador-Echange"

// echangesPostQuantiques : échanges doubles (classique et ML-KEM) et ML-KEM
// seul. Ce qui est enregistré aujourd'hui restera illisible pour un futur
// ordinateur quantique.
var echangesPostQuantiques = []tls.CurveID{tls.X25519MLKEM768, tls.SecP256r1MLKEM768, tls.SecP384r1MLKEM1024, tls.MLKEM1024}

// PostQuantique : cet échange de clés résiste à un ordinateur quantique.
func PostQuantique(c tls.CurveID) bool { return slices.Contains(echangesPostQuantiques, c) }

// NomEchange : nom de l'échange d'une connexion, "" sans TLS ou inconnu.
func NomEchange(e *tls.ConnectionState) string {
	if e == nil || e.CurveID == 0 {
		return ""
	}
	n := e.CurveID.String()
	if strings.ContainsAny(n, "()") { // « CurveID(1234) » : pas un nom
		return ""
	}
	return n
}

// echangesConnus : ce que le serveur accepte d'un agent.
var echangesConnus = append([]tls.CurveID{tls.X25519, tls.CurveP256, tls.CurveP384, tls.CurveP521}, echangesPostQuantiques...)

// LireEchange retrouve l'échange d'après son nom ; faux s'il est inconnu.
func LireEchange(nom string) (tls.CurveID, bool) {
	for _, c := range echangesConnus {
		if c.String() == nom {
			return c, true
		}
	}
	return 0, false
}
