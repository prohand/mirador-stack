// SPDX-License-Identifier: GPL-3.0-or-later

// Package syslog : réception syslog TLS du collecteur (SPEC § 23.14).
//
// Lecteur écrit à la main, borné et testé par fuzzing : trames RFC 5425
// (longueur en tête) ou une ligne par message ; formats RFC 5424 et
// RFC 3164 (BSD). Rien de ce qu'envoie l'émetteur ne choisit le nom de
// l'hôte : il vient de son adresse (liste des émetteurs).
package syslog

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// TailleMaxMessage : au-delà, le message est refusé (trame) ou coupé (ligne).
const TailleMaxMessage = 8 << 10

// Message : un message syslog lu.
type Message struct {
	Niveau string    // emerg, alert, crit, err, warning, notice, info, debug
	App    string    // programme (TAG ou APP-NAME), 48 caractères de [A-Za-z0-9._/-] au plus
	Texte  string    // message, UTF-8 valide
	Heure  time.Time // heure annoncée (zéro si absente ou illisible)
}

var niveaux = [8]string{"emerg", "alert", "crit", "err", "warning", "notice", "info", "debug"}

// ErrTrame : trame illisible (la connexion est fermée).
var ErrTrame = errors.New("trame syslog illisible")

// LireTrame lit le message suivant : « LONGUEUR ESPACE MESSAGE » (RFC 5425),
// sinon une ligne terminée par « \n ». Une ligne trop longue est coupée
// (le reste est jeté) ; une trame trop longue ferme la connexion.
func LireTrame(r *bufio.Reader) ([]byte, error) { return LireTrameDans(r, nil) }

// LireTrameDans : comme LireTrame, mais le message est écrit dans tampon
// (réutilisé d'un message à l'autre par la connexion : pas d'allocation
// par message). Le résultat n'est valable que jusqu'au prochain appel.
func LireTrameDans(r *bufio.Reader, tampon []byte) ([]byte, error) {
	for {
		b, _, err := lireTrameVides(r, tampon)
		if err != nil || len(b) > 0 {
			return b, err
		}
	}
}

// maxVidesSuite : lignes vides sautées au plus avant de rendre la main à
// l'appelant (qui les compte dans le débit), même sans message.
const maxVidesSuite = 64

// lireTrameVides : comme LireTrameDans ; vides : lignes vides sautées
// avant le message. Message vide (len 0, err nil) : maxVidesSuite lignes
// vides d'affilée, à compter avant de reprendre la lecture.
//
// Revue du 16/12, SPEC § 230.3 : les lignes vides étaient sautées ici sans
// jamais compter dans le seau de débit de l'émetteur ; un flot de fins de
// ligne passait sans limite. Elles comptent maintenant (Serveur.servir),
// sauf la fin de ligne qui suit une trame RFC 5425 (lue avec elle).
func lireTrameVides(r *bufio.Reader, tampon []byte) (b []byte, vides int, err error) {
	for {
		b, err = lireUneTrame(r, tampon[:0])
		if err != nil || len(b) > 0 {
			return b, vides, err
		}
		vides++
		if vides >= maxVidesSuite {
			return b, vides, nil
		}
	}
}

func lireUneTrame(r *bufio.Reader, ligne []byte) ([]byte, error) {
	premier, err := r.Peek(1)
	if err != nil {
		return nil, err
	}
	if premier[0] >= '1' && premier[0] <= '9' {
		// Longueur en tête : 5 chiffres au plus (8 Kio).
		n := 0
		for i := 0; i < 6; i++ {
			c, err := r.ReadByte()
			if err != nil {
				return nil, err
			}
			if c == ' ' {
				break
			}
			if c < '0' || c > '9' || i == 5 {
				return nil, ErrTrame
			}
			n = n*10 + int(c-'0')
		}
		if n <= 0 || n > TailleMaxMessage {
			return nil, ErrTrame
		}
		msg := slices.Grow(ligne, n)[:n]
		if _, err := io.ReadFull(r, msg); err != nil {
			return nil, err
		}
		// Fin de ligne collée à la trame (« 12 <14>app: un\n », courant) :
		// lue avec elle si elle est déjà arrivée (jamais d'attente), pour
		// ne pas compter comme une ligne vide dans le débit.
		if p, _ := r.Peek(min(2, r.Buffered())); len(p) > 0 && p[0] == '\n' {
			_, _ = r.Discard(1)
		} else if len(p) == 2 && p[0] == '\r' && p[1] == '\n' {
			_, _ = r.Discard(2)
		}
		return bytes.TrimRight(msg, "\r\n\x00"), nil
	}
	// Une ligne par message.
	// Ligne trop longue (relecture du 21/11) : le DÉBUT est gardé (8 Kio),
	// tout le reste jusqu'à la fin de ligne est jeté. Avant, un morceau trop
	// long était jeté mais les suivants gardés : la ligne disparaissait, ou
	// seule sa fin restait (et pouvait passer pour un autre message).
	// Fin de message : « \n », ou « \0 » (cadrage cité par la RFC 6587 ;
	// relecture du 21/11 : 1 000 messages terminés par NUL n'en faisaient
	// qu'un, le reste était jeté).
	for {
		// Ce qui est déjà en mémoire (au moins un octet : attend s'il le faut).
		dispo, err := r.Peek(max(1, r.Buffered()))
		if len(dispo) == 0 {
			if len(ligne) > 0 && errors.Is(err, io.EOF) {
				return bytes.TrimRight(ligne, "\r\n\x00"), nil
			}
			return nil, err
		}
		fin := bytes.IndexAny(dispo, "\n\x00")
		morceau := dispo
		if fin >= 0 {
			morceau = dispo[:fin+1]
		}
		if place := TailleMaxMessage - len(ligne); place > 0 {
			ligne = append(ligne, morceau[:min(place, len(morceau))]...)
		}
		_, _ = r.Discard(len(morceau))
		if fin >= 0 {
			return bytes.TrimRight(ligne, "\r\n\x00"), nil
		}
	}
}

// Analyser lit un message RFC 5424 ou RFC 3164. Le PRI (<0> à <191>) est
// obligatoire ; le reste est lu avec indulgence (les équipements prennent
// des libertés avec les formats).
func Analyser(b []byte) (Message, bool) {
	var m Message
	if len(b) < 3 || b[0] != '<' {
		return m, false
	}
	fin := bytes.IndexByte(b[:min(len(b), 5)], '>')
	if fin < 2 {
		return m, false
	}
	pri, err := strconv.Atoi(string(b[1:fin]))
	if err != nil || pri < 0 || pri > 191 {
		return m, false
	}
	m.Niveau = niveaux[pri%8]
	reste := b[fin+1:]
	if len(reste) >= 2 && reste[0] == '1' && reste[1] == ' ' {
		analyser5424(reste[2:], &m)
	} else {
		analyser3164(reste, &m)
	}
	m.App = NettoyerApp(m.App)
	m.Texte = propre(m.Texte, TailleMaxMessage)
	return m, true
}

// analyser5424 : « HORODATAGE HÔTE APP PROCID MSGID [SD] MESSAGE ».
func analyser5424(b []byte, m *Message) {
	champs := [5][]byte{}
	for i := range champs {
		j := bytes.IndexByte(b, ' ')
		if j < 0 {
			champs[i], b = b, nil
			break
		}
		champs[i], b = b[:j], b[j+1:]
	}
	if t, err := time.Parse(time.RFC3339Nano, string(champs[0])); err == nil {
		m.Heure = t
	}
	if string(champs[2]) != "-" {
		m.App = string(champs[2])
	}
	// Données structurées : « - » ou une suite de [ … ] (crochets échappés
	// par « \ » à l'intérieur) ; ignorées.
	if len(b) > 0 && b[0] == '-' {
		b = b[1:]
	} else {
		for len(b) > 0 && b[0] == '[' {
			i, echappe := 1, false
			for ; i < len(b); i++ {
				if echappe {
					echappe = false
					continue
				}
				if b[i] == '\\' {
					echappe = true
				} else if b[i] == ']' {
					break
				}
			}
			if i >= len(b) {
				b = nil
				break
			}
			b = b[i+1:]
		}
	}
	b = bytes.TrimPrefix(bytes.TrimPrefix(b, []byte(" ")), []byte("\xef\xbb\xbf")) // marque UTF-8 (BOM)
	m.Texte = string(b)
}

// analyser3164 : « Mmm jj hh:mm:ss HÔTE TAG[pid]: MESSAGE », horodatage et
// hôte facultatifs.
func analyser3164(b []byte, m *Message) {
	// Heure ISO 8601 à la place de « Mmm jj hh:mm:ss » (rsyslog
	// RSYSLOG_ForwardFormat, syslog-ng ts-format(iso)) : relecture du 21/11,
	// « 2026-11-21T10 » était pris pour le programme (un flux de logs de
	// plus chaque heure).
	if len(b) >= 20 && b[4] == '-' && b[7] == '-' && b[10] == 'T' {
		if j := bytes.IndexByte(b, ' '); j > 0 {
			if t, err := time.Parse(time.RFC3339Nano, string(b[:j])); err == nil {
				m.Heure = t
			}
			b = b[j+1:]
			if j := bytes.IndexByte(b, ' '); j > 0 && !bytes.ContainsAny(b[:j], ":[]") {
				b = b[j+1:]
			}
		}
	} else if len(b) >= 16 && b[3] == ' ' && b[6] == ' ' && b[9] == ':' && b[12] == ':' && b[15] == ' ' {
		if t, err := time.Parse(time.Stamp, string(b[:15])); err == nil {
			m.Heure = t // sans année ni fuseau : remplacée par l'heure de réception
		}
		b = b[16:]
		// Hôte annoncé : premier mot sans « : » ni crochet (« sshd[42]: » ou
		// « kernel: » sont des TAG). Ignoré : l'hôte vient de l'adresse.
		if j := bytes.IndexByte(b, ' '); j > 0 && !bytes.ContainsAny(b[:j], ":[]") {
			b = b[j+1:]
		}
	}
	// TAG : jusqu'à « [ », « : » ou une espace (32 caractères au plus).
	i := 0
	for i < len(b) && i < 33 && b[i] != '[' && b[i] != ':' && b[i] != ' ' {
		i++
	}
	if i > 0 && i < len(b) && i <= 32 && (b[i] == '[' || b[i] == ':') {
		m.App = string(b[:i])
		b = b[i:]
		if b[0] == '[' {
			if j := bytes.IndexByte(b, ']'); j > 0 && j < 16 {
				b = b[j+1:]
			}
		}
		b = bytes.TrimPrefix(b, []byte(":"))
		b = bytes.TrimPrefix(b, []byte(" "))
	}
	m.Texte = string(b)
}

// propre : UTF-8 valide (caractères invalides remplacés), coupé à max
// octets sans couper un caractère (le remplacement peut allonger le texte :
// la coupe vient après).
func propre(s string, max int) string {
	if !utf8.ValidString(s) {
		s = string(bytes.ToValidUTF8([]byte(s), []byte("\uFFFD")))
	}
	if len(s) > max {
		i := max
		for i > 0 && !utf8.RuneStart(s[i]) {
			i--
		}
		s = s[:i]
	}
	return s
}

// TailleMaxApp : longueur du programme (TAG ou APP-NAME) gardée au plus.
const TailleMaxApp = 48

// NettoyerApp : nom du programme sûr pour le champ « ident » des logs
// (champ de flux côté serveur). SPEC § 181 (revue du 10/12) :
//   - lettres et chiffres ASCII, « . _ / - » seulement ; tout autre
//     caractère devient « _ » (un émetteur ne crée plus de flux avec des
//     caractères de contrôle ou des variantes Unicode) ;
//   - un nom qui commence par « mirador- » (quelle que soit la casse) est
//     préfixé par « x- » : « mirador-flux » (protocole.IdentFlux) est
//     réservé aux comptages que le collecteur écrit lui-même ; un émetteur
//     qui l'annonçait faisait compter par le serveur jusqu'à 1 000 000 de
//     blocages par ligne ;
//   - TailleMaxApp octets au plus.
//
// Idempotente : appliquée deux fois, même résultat.
func NettoyerApp(app string) string {
	sur := len(app) <= TailleMaxApp
	for i := 0; sur && i < len(app); i++ {
		sur = appOK(app[i])
	}
	if !sur {
		var b strings.Builder
		for _, r := range app { // rune invalide : U+FFFD, remplacée aussi
			if b.Len() >= TailleMaxApp {
				break
			}
			if r < utf8.RuneSelf && appOK(byte(r)) { // #nosec G115 -- r < utf8.RuneSelf vérifié avant : ASCII
				b.WriteByte(byte(r)) // #nosec G115 -- r < utf8.RuneSelf : ASCII, tient dans un octet
			} else {
				b.WriteByte('_')
			}
		}
		app = b.String()
	}
	if len(app) >= 8 && strings.EqualFold(app[:8], "mirador-") {
		app = "x-" + app
		if len(app) > TailleMaxApp {
			app = app[:TailleMaxApp]
		}
	}
	return app
}

// appOK : caractère gardé tel quel dans le nom du programme.
func appOK(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '_' || c == '/' || c == '-'
}
