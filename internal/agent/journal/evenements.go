// SPDX-License-Identifier: GPL-3.0-or-later

package journal

// Journaux d'événements Windows (SPEC § 168) : fonctions sans appel système,
// testées sous Linux comme sous Windows. La lecture elle-même est dans
// lecteur_windows.go.

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// CanauxWindows : journaux lus. « Security » est exclu : il demande des
// droits d'administrateur et produit un très gros volume.
var CanauxWindows = []string{"System", "Application"}

// prioriteWindows convertit un niveau Windows en priorité syslog (même
// étiquette « level » que sous Linux) : 1 critique → crit, 2 erreur → err,
// 3 avertissement → warning, 0 et 4 information → info, 5 détaillé → debug.
func prioriteWindows(niveau uint8) int {
	switch niveau {
	case 1:
		return 2
	case 2:
		return 3
	case 3:
		return 4
	case 5:
		return 7
	}
	return 6
}

// requeteDepuis : requête XPath des événements après le numéro dernier,
// sans le niveau « détaillé » (5) et sans ceux de plus de ageMaxMs
// (reprise après un long arrêt, même limite que journald : 12 h).
func requeteDepuis(dernier uint64, ageMaxMs int64) string {
	return fmt.Sprintf("*[System[(Level=0 or Level=1 or Level=2 or Level=3 or Level=4) and EventRecordID>%d and TimeCreated[timediff(@SystemTime)<=%d]]]",
		dernier, ageMaxMs)
}

// curseurEvenements : position par journal, écrite « System=123;Application=45 »
// (forme acceptée par curseurValide).
type curseurEvenements map[string]uint64

func (c curseurEvenements) String() string {
	var b strings.Builder
	for _, canal := range CanauxWindows {
		if n, ok := c[canal]; ok {
			if b.Len() > 0 {
				b.WriteByte(';')
			}
			b.WriteString(canal + "=" + strconv.FormatUint(n, 10))
		}
	}
	return b.String()
}

// lireCurseurEvenements : positions connues ; un morceau illisible ou un
// journal inconnu est ignoré (on repartira de la fin de ce journal).
func lireCurseurEvenements(brut string) curseurEvenements {
	c := curseurEvenements{}
	if !curseurValide(brut) {
		return c
	}
	for _, morceau := range strings.Split(brut, ";") {
		canal, n, ok := strings.Cut(morceau, "=")
		if !ok {
			continue
		}
		v, err := strconv.ParseUint(n, 10, 64)
		if err != nil {
			continue
		}
		for _, connu := range CanauxWindows {
			if canal == connu {
				c[canal] = v
			}
		}
	}
	return c
}

// tailleMaxMessage : un message plus long est coupé (protection mémoire).
const tailleMaxMessage = 16 << 10

// messageEvenement : texte envoyé, précédé du numéro d'événement (utile
// pour chercher « 7036 » ou « 1000 ») ; fins de ligne Windows ramenées à
// « \n », blancs de fin retirés, longueur bornée sans couper un caractère.
func messageEvenement(id uint16, texte string) string {
	texte = strings.TrimSpace(strings.ReplaceAll(texte, "\r\n", "\n"))
	if texte == "" {
		texte = "(pas de texte pour cet événement)"
	}
	m := "[" + strconv.Itoa(int(id)) + "] " + texte
	if len(m) > tailleMaxMessage {
		m = m[:tailleMaxMessage]
		for !utf8.ValidString(m) {
			m = m[:len(m)-1]
		}
	}
	return m
}

// Texte d'un événement (EvtFormatMessage, en caractères UTF-16).
const (
	// texteGarde : taille du tampon gardé entre deux événements.
	texteGarde = 2048
	// texteMaxEvenement : au-delà, le texte n'est pas lu (2 Mio de tampon
	// pendant un instant au plus).
	texteMaxEvenement = 1 << 20
)

// tailleTexte : tampon à prévoir quand EvtFormatMessage répond « tampon
// trop petit » pour un texte de utilise caractères UTF-16 ; faux s'il ne
// faut pas le lire.
//
// Revue du 16/12, SPEC § 230.3 : un texte de plus de 32 Ki caractères
// (tailleMaxMessage × 2) était rendu VIDE. Windows ne remplit pas un
// tampon trop petit : il est donc lu en entier (jusqu'à 1 Mi caractères),
// puis coupé (voir texteLu et messageEvenement).
func tailleTexte(utilise uint32) (int, bool) {
	if utilise == 0 || utilise > texteMaxEvenement {
		return 0, false
	}
	return int(utilise), true
}

// texteLu : la partie du tampon à convertir en texte (utilise caractères
// écrits par Windows), coupée à tailleMaxMessage caractères : le message
// envoyé en garde au plus tailleMaxMessage octets.
func texteLu(tampon []uint16, utilise uint32) []uint16 {
	return tampon[:min(int(utilise), len(tampon), tailleMaxMessage)]
}

// lotEvenements : un appel à EvtNext. rendus : événements du lot (déjà
// transmis ou comptés illisibles) ; numero : le plus grand numéro vu ;
// fini : plus d'événement à lire.
type lotEvenements func() (rendus int, numero uint64, fini bool, err error)

// parcourir lit des lots jusqu'à la fin ou maxi événements. Rend le plus
// grand numéro vu (dernier au moins), le nombre d'événements lus et
// l'erreur d'un lot.
//
// Revue du 16/12, SPEC § 230.3 : même en cas d'erreur, le numéro des
// événements déjà transmis est rendu ; l'appelant le retient (fixer) AVANT
// de rendre l'erreur. Avant, une erreur au milieu du tour faisait relire
// au tour suivant tout ce qui avait déjà été envoyé (doublons).
func parcourir(dernier uint64, maxi int, lot lotEvenements) (uint64, int, error) {
	lus := 0
	for lus < maxi {
		n, numero, fini, err := lot()
		dernier = max(dernier, numero)
		lus += n
		if err != nil {
			return dernier, lus, err
		}
		if fini || n == 0 {
			break
		}
	}
	return dernier, lus, nil
}
