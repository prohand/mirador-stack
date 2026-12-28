// SPDX-License-Identifier: GPL-3.0-or-later

package collect

import (
	"bytes"
	"encoding/binary"
	"errors"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"time"
)

// Serveur de temps suivi par la machine (SPEC § 426), demandé au service
// lui-même, sur la machine seulement (127.0.0.1) :
//   - chrony : la question de « chronyc tracking » (port 323) ;
//   - ntpd et ntpsec : la question de « ntpq -c rv » (port 123).
//
// Lectures seules, ouvertes par défaut à tout compte de la machine. Ports
// sous 1024 : seul root peut répondre à la place du service. Les réponses
// sont quand même bornées et contrôlées. Aucun paquet ne sort de la machine.

const (
	adresseChrony   = "127.0.0.1:323"
	adresseNTP      = "127.0.0.1:123"
	delaiHeure      = time.Second
	maxServeurHeure = 128
)

// serveurDeTemps : le service qui répond, et le serveur qu'il suit (vide si
// aucun n'est retenu). Service vide : ni chrony ni ntpd. ok : chrony dit qu'il
// est à l'heure de ce serveur. Sans « rtcsync » dans chrony.conf, il laisse le
// drapeau du noyau « pas à l'heure », et timedated le croit (SPEC § 468).
func serveurDeTemps(chrony, ntp string) (service, serveur string, ok bool) {
	if s, ok, err := serveurChrony(chrony); err == nil {
		return "chrony", s, ok && s != ""
	}
	if s, err := serveurNTPD(ntp); err == nil {
		return "ntpd", s, false
	}
	return "", "", false
}

var errReponseHeure = errors.New("réponse inattendue du service de temps")

// questionHeure : un paquet, une réponse (delaiHeure au plus).
func questionHeure(c net.Conn, question []byte) ([]byte, error) {
	if err := c.SetDeadline(time.Now().Add(delaiHeure)); err != nil {
		return nil, err
	}
	if _, err := c.Write(question); err != nil {
		return nil, err
	}
	rep := make([]byte, 1024)
	n, err := c.Read(rep)
	return rep[:n], err
}

// --- chrony ---------------------------------------------------------------------

// Protocole de commande de chrony, version 6 (chrony 2 à 4). La question doit
// être au moins aussi longue que la réponse attendue.
const (
	enteteQuestionChrony = 20
	enteteReponseChrony  = 28
	tailleQuestionChrony = 320
	chronySuivi          = 33 // REQ_TRACKING, réponse 5
	chronyNomSource      = 65 // REQ_NTP_SOURCE_NAME, réponse 19 (chrony 4)
	tailleAdresseChrony  = 20 // adresse (16), famille (2), réserve (2)
	chronyPasALHeure     = 3  // « leap status » du suivi : pas synchronisé
)

func demandeChrony(c net.Conn, commande, reponse uint16, corps []byte) ([]byte, error) {
	q := make([]byte, tailleQuestionChrony)
	q[0], q[1] = 6, 1
	binary.BigEndian.PutUint16(q[4:], commande)
	binary.BigEndian.PutUint32(q[8:], uint32(commande)) // numéro : la réponse le répète
	copy(q[enteteQuestionChrony:], corps)
	r, err := questionHeure(c, q)
	if err != nil {
		return nil, err
	}
	if len(r) < enteteReponseChrony || r[0] != 6 || r[1] != 2 || binary.BigEndian.Uint16(r[4:]) != commande ||
		binary.BigEndian.Uint16(r[6:]) != reponse || binary.BigEndian.Uint16(r[8:]) != 0 || binary.BigEndian.Uint32(r[16:]) != uint32(commande) {
		return nil, errReponseHeure
	}
	return r[enteteReponseChrony:], nil
}

// serveurChrony : nom écrit dans sa configuration (chrony 4), sinon
// l'adresse, sinon le genre de source (GPS, PPS…).
func serveurChrony(adresse string) (serveur string, ok bool, err error) {
	c, err := net.Dial("udp", adresse)
	if err != nil {
		return "", false, err
	}
	defer c.Close()
	s, err := demandeChrony(c, chronySuivi, 5, nil)
	if err != nil {
		return "", false, err
	}
	if len(s) < 4+tailleAdresseChrony+4 {
		return "", false, errReponseHeure
	}
	// Après l'adresse : strate (2), puis « leap status » (2).
	ok = binary.BigEndian.Uint16(s[4+tailleAdresseChrony+2:]) != chronyPasALHeure
	brute := s[4 : 4+tailleAdresseChrony]
	var ip netip.Addr
	switch binary.BigEndian.Uint16(brute[16:]) {
	case 1:
		ip = netip.AddrFrom4([4]byte(brute[:4]))
	case 2:
		ip = netip.AddrFrom16([16]byte(brute[:16]))
	default: // pas un serveur du réseau : récepteur local, ou rien
		return sourceLocale(s[:4]), ok, nil
	}
	if n, err := demandeChrony(c, chronyNomSource, 19, brute); err == nil {
		n, _, _ = bytes.Cut(n, []byte{0})
		if nom := nettoyerTexte(string(n), maxServeurHeure); nom != "" {
			return nom, ok, nil
		}
	}
	return ip.String(), ok, nil
}

// sourceLocale : « GPS », « PPS »… ; vide pour zéro (rien) ou 127.127.1.1
// (l'horloge de la machine elle-même).
func sourceLocale(ref []byte) string {
	s := strings.TrimRight(string(ref), "\x00")
	if s == "" {
		return ""
	}
	for _, r := range []byte(s) {
		if r < 'A' || r > 'Z' {
			if r < '0' || r > '9' {
				return ""
			}
		}
	}
	return s
}

// --- ntpd, ntpsec -----------------------------------------------------------------

// serveurNTPD : message de contrôle (mode 6) « lire des variables ». Le
// serveur suivi est l'association dont le numéro est dans « peer ».
func serveurNTPD(adresse string) (string, error) {
	c, err := net.Dial("udp", adresse)
	if err != nil {
		return "", err
	}
	defer c.Close()
	v, err := variablesNTPD(c, 1, 0, "peer,refid")
	if err != nil {
		return "", err
	}
	n, err := strconv.ParseUint(v["peer"], 10, 16)
	if err != nil {
		return "", errReponseHeure
	}
	if n == 0 {
		return "", nil // aucun serveur retenu
	}
	for i, nom := range []string{"srchost", "srcadr"} { // nom de la configuration, sinon adresse
		v, err := variablesNTPD(c, uint16(2+i), uint16(n), nom) // #nosec G115 -- deux tours
		if s := v[nom]; err == nil && s != "" {
			if ip, err := netip.ParseAddr(s); err == nil && ip.IsLoopback() || strings.HasPrefix(s, "127.127.") {
				break // récepteur branché sur la machine : son genre est dans refid
			}
			return s, nil
		}
	}
	return sourceLocale([]byte(strings.Trim(v["refid"], "."))), nil
}

func variablesNTPD(c net.Conn, numero, association uint16, noms string) (map[string]string, error) {
	q := make([]byte, 12, 32)
	q[0], q[1] = 2<<3|6, 2 // version 2, mode 6 ; lire des variables
	binary.BigEndian.PutUint16(q[2:], numero)
	binary.BigEndian.PutUint16(q[6:], association)
	binary.BigEndian.PutUint16(q[10:], uint16(len(noms))) // #nosec G115 -- texte court du code
	q = append(q, noms...)
	for len(q)%4 != 0 {
		q = append(q, 0)
	}
	r, err := questionHeure(c, q)
	if err != nil {
		return nil, err
	}
	if len(r) < 12 || r[0]&7 != 6 || r[1] != 0x80|2 || binary.BigEndian.Uint16(r[2:]) != numero {
		return nil, errReponseHeure // autre message, erreur, ou réponse en plusieurs morceaux
	}
	taille := int(binary.BigEndian.Uint16(r[10:]))
	if taille > len(r)-12 {
		return nil, errReponseHeure
	}
	v := map[string]string{}
	for _, x := range strings.Split(string(r[12:12+taille]), ",") {
		nom, valeur, _ := strings.Cut(strings.TrimSpace(x), "=")
		v[nom] = nettoyerTexte(strings.Trim(valeur, `"`), maxServeurHeure)
	}
	return v, nil
}
