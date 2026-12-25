// SPDX-License-Identifier: GPL-3.0-or-later

package journal

// Journaux d'événements Windows (SPEC § 168) : fonctions sans appel système,
// testées sous Linux comme sous Windows. La lecture elle-même est dans
// lecteur_windows.go.

import (
	"encoding/xml"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// CanauxWindows : journaux lus. « Security » n'est lu que pour quelques
// événements (requeteSecurite), si le service en a le droit.
var CanauxWindows = []string{"System", "Application", CanalSecurite}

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

// --- Journal de sécurité (SPEC § 359) ------------------------------------------------

// CanalSecurite : lu à part, et seulement quelques numéros : le journal
// entier fait des millions de lignes par jour sur un serveur chargé.
const CanalSecurite = "Security"

// numerosSecurite : 4625 connexion ratée, 4720 compte créé, 4726 compte
// supprimé, 4723/4724 mot de passe changé, 4728/4732/4756 ajout à un groupe,
// 4740 compte verrouillé, 1102 journal effacé, 4624 connexion réussie (type
// 10 seulement : bureau à distance).
const numerosSecurite = "(EventID=4625 or EventID=4720 or EventID=4726 or EventID=4723 or EventID=4724 or EventID=4728 or EventID=4732 or EventID=4756 or EventID=4740 or EventID=1102)"

func requeteSecurite(dernier uint64, ageMaxMs int64) string {
	depuis := fmt.Sprintf("EventRecordID>%d and TimeCreated[timediff(@SystemTime)<=%d]", dernier, ageMaxMs)
	return "*[System[" + numerosSecurite + " and " + depuis + "]] or *[System[EventID=4624 and " + depuis + "] and EventData[Data[@Name='LogonType']='10']]"
}

// evenementXML : ce qui est lu dans un événement (EvtRender, format XML).
type evenementXML struct {
	EventData struct {
		Data []struct {
			Name  string `xml:"Name,attr"`
			Texte string `xml:",chardata"`
		} `xml:"Data"`
	} `xml:"EventData"`
	UserData struct {
		Efface struct {
			Compte string `xml:"SubjectUserName"`
		} `xml:"LogFileCleared"`
	} `xml:"UserData"`
}

var nomsSecurite = map[uint16]string{4624: "bureau", 4625: "echec", 4720: "compte_cree", 4726: "compte_supprime", 4723: "mot_de_passe",
	4724: "mot_de_passe", 4728: "groupe", 4732: "groupe", 4756: "groupe", 4740: "verrouille", 1102: "journal_efface"}

// messageSecurite : ligne courte et toujours pareille, quelle que soit la
// langue de Windows (relue par cyber.lireWindows, côté serveur) :
// « evenement=echec compte=bob adresse=203.0.113.7 par=… ».
// Vide : événement sans intérêt (compte de machine, valeurs absentes).
func messageSecurite(id uint16, brut string) string {
	var x evenementXML
	if xml.Unmarshal([]byte(brut), &x) != nil {
		return ""
	}
	v := map[string]string{}
	for _, d := range x.EventData.Data {
		if t := strings.TrimSpace(d.Texte); t != "-" {
			v[d.Name] = t
		}
	}
	nom, ok := nomsSecurite[id]
	if !ok {
		return ""
	}
	compte, par, groupe := v["TargetUserName"], v["SubjectUserName"], ""
	switch nom {
	case "groupe": // la cible est le groupe ; le membre peut n'avoir qu'un SID
		groupe, compte = compte, v["MemberName"]
		if s, ok := strings.CutPrefix(compte, "CN="); ok {
			compte, _, _ = strings.Cut(s, ",")
		}
		if compte == "" {
			compte = v["MemberSid"]
		}
	case "journal_efface":
		par = x.UserData.Efface.Compte
	}
	if nom != "journal_efface" && compte == "" && nom != "echec" || strings.HasSuffix(compte, "$") && nom != "groupe" {
		return ""
	}
	var b strings.Builder
	b.WriteString("evenement=" + nom)
	for _, c := range []struct{ cle, valeur string }{{"compte", compte}, {"adresse", v["IpAddress"]}, {"groupe", groupe}, {"par", par}} {
		if c.valeur == "" {
			continue
		}
		s := c.valeur
		for len(s) > 128 || !utf8.ValidString(s) {
			s = s[:min(len(s)-1, 128)]
		}
		b.WriteString(" " + c.cle + "=")
		if strings.IndexFunc(s, func(r rune) bool {
			return (r < '0' || r > '9') && (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && !strings.ContainsRune(".:_-@$", r)
		}) >= 0 {
			s = strconv.Quote(s)
		}
		b.WriteString(s)
	}
	return b.String()
}
