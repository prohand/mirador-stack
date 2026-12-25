// SPDX-License-Identifier: GPL-3.0-or-later

package messagerie

import (
	"regexp"
	"strconv"
	"strings"
)

// Lignes du journal Postfix. Un message y est suivi par son numéro de file
// (« 4BCD12 ») ; chaque destinataire a sa ligne « status=… ».

// ligneLog : une ligne de /get/logs/postfix.
type ligneLog struct {
	T         nombre `json:"time"`
	Programme string `json:"program"`
	Message   string `json:"message"`
}

// genres d'événements.
const (
	evDebut     = iota + 1 // arrivée d'un client
	evMessageID            // identifiant du message
	evDe                   // expéditeur et taille
	evVers                 // un destinataire, et ce qui s'est passé
	evRejet                // refusé après lecture (Rspamd)
	evRefus                // refusé avant lecture, sans numéro
	evExpire               // abandonné après des jours d'essais
	evRetire               // sorti de la file
)

type evenement struct {
	genre                            int
	qid                              string
	msgid, de, vers, alias           string
	ip, compte                       string
	taille                           int64
	nbDest                           int
	statut, relais, reponse, message string
	delai                            float64
}

var (
	// Numéro court (hexadécimal) ou long (sans voyelle, avec un chiffre).
	reQid    = regexp.MustCompile(`^([0-9A-F]{6,16}|[0-9B-DF-HJ-NP-TV-Zb-df-hj-np-tv-z]{10,24}): (.*)$`)
	reClient = regexp.MustCompile(`^client=[^\[]*\[([0-9A-Fa-f.:]+)\]`)
	reVers   = regexp.MustCompile(`^to=<([^>]*)>, (?:orig_to=<([^>]*)>, )?relay=([^,]*), (?:conn_use=\d+, )?delay=([0-9.]+),.*?status=([a-z-]+) ?(?:\((.*)\))?$`)
	reRejet  = regexp.MustCompile(`^(?:milter-)?reject: \S+ from [^\[]*\[([0-9A-Fa-f.:]+)\](?::\d+)?: (.*?); (?:.*?)from=<([^>]*)>,? to=<([^>]*)>`)
)

func champ(s, cle string) string {
	_, r, ok := strings.Cut(s, cle+"=")
	if !ok {
		return ""
	}
	r, _, _ = strings.Cut(r, ",")
	r, _, _ = strings.Cut(r, " ")
	return strings.Trim(r, "<>")
}

func lirePostfix(m string) (e evenement, ok bool) {
	if r, trouve := strings.CutPrefix(m, "NOQUEUE: "); trouve {
		x := reRejet.FindStringSubmatch(r)
		if x == nil {
			return e, false
		}
		return evenement{genre: evRefus, ip: x[1], reponse: x[2], de: x[3], vers: x[4]}, true
	}
	x := reQid.FindStringSubmatch(m)
	if x == nil || !strings.ContainsAny(x[1], "0123456789") {
		return e, false
	}
	e.qid = x[1]
	r := x[2]
	switch {
	case strings.HasPrefix(r, "client="):
		e.genre, e.compte = evDebut, champ(r, "sasl_username")
		if c := reClient.FindStringSubmatch(r); c != nil {
			e.ip = c[1]
		}
	case strings.HasPrefix(r, "message-id="):
		e.genre, e.msgid = evMessageID, strings.Trim(strings.TrimPrefix(r, "message-id="), "<> ")
	case strings.HasPrefix(r, "from="):
		e.de, _, _ = strings.Cut(strings.TrimPrefix(r, "from=<"), ">")
		if strings.Contains(r, "status=expired") {
			e.genre = evExpire
			break
		}
		e.genre = evDe
		e.taille, _ = strconv.ParseInt(champ(r, "size"), 10, 64)
		if n, err := strconv.Atoi(champ(r, "nrcpt")); err == nil && n > 0 {
			e.nbDest = min(n, 1_000_000)
		}
	case strings.HasPrefix(r, "to="):
		v := reVers.FindStringSubmatch(r)
		if v == nil {
			return e, false
		}
		e.genre, e.vers, e.alias, e.relais, e.statut, e.reponse = evVers, v[1], v[2], v[3], v[5], v[6]
		e.delai, _ = strconv.ParseFloat(v[4], 64)
	case strings.HasPrefix(r, "milter-reject: "):
		v := reRejet.FindStringSubmatch(r)
		if v == nil {
			return e, false
		}
		e.genre, e.ip, e.reponse, e.de, e.vers = evRejet, v[1], v[2], v[3], v[4]
	case strings.HasPrefix(r, "reject: "): // un destinataire refusé, les autres acceptés
		v := reRejet.FindStringSubmatch(r)
		if v == nil {
			return e, false
		}
		e.genre, e.ip, e.reponse, e.de, e.vers = evRefus, v[1], v[2], v[3], v[4]
	case r == "removed":
		e.genre = evRetire
	default:
		return e, false
	}
	return e, true
}

// surveillance : essais que mailcow s'envoie à lui-même toutes les minutes.
func surveillance(adresse string) bool {
	switch strings.ToLower(adresse) {
	case "watchdog@invalid", "watchdog@localhost", "null@localhost":
		return true
	}
	return false
}

// reAdresse : « <x@example.org>: » dans un refus.
var reAdresse = regexp.MustCompile(`<[^>]*>:? ?`)

// motifRefus : la raison sans l'adresse, pour compter ensemble les mêmes.
func motifRefus(s string) string {
	return nettoyer(reAdresse.ReplaceAllString(s, ""), 200)
}

// --- Dovecot -----------------------------------------------------------------

// rangement : ce que Dovecot a fait d'un message pour une boîte.
type rangement struct{ boite, msgid, dossier string }

var (
	reDovecot = regexp.MustCompile(`^lmtp\(([^)]+)\).*?: msgid=<?([^>\s]+)>?: (.*)$`)
	reDossier = regexp.MustCompile(`(?:stored mail into mailbox '(.+)'|saved mail to (.+?))$`)
)

// lireDovecot : « lmtp(boîte)<…>: sieve: msgid=<…>: fileinto action: stored
// mail into mailbox 'INBOX' ». Dossier vide : autre chose (transféré, jeté).
func lireDovecot(m string) (r rangement, ok bool) {
	x := reDovecot.FindStringSubmatch(m)
	if x == nil {
		return r, false
	}
	r.boite, r.msgid = x[1], strings.TrimSuffix(x[2], ":")
	if d := reDossier.FindStringSubmatch(x[3]); d != nil {
		r.dossier = d[1] + d[2]
	}
	return r, true
}
