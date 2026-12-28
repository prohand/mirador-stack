// SPDX-License-Identifier: GPL-3.0-or-later

package messagerie

import (
	"regexp"
	"slices"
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
	genre                   int
	qid                     string
	msgid, de, vers, alias  string
	ip, compte              string
	taille                  int64
	nbDest                  int
	statut, relais, reponse string
	delai                   float64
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

// Suite : ce qu'une règle de tri (Sieve) a fait d'un message (SPEC § 477).
// Tiré du journal à l'affichage, rien de plus n'est gardé.
type Suite struct {
	Quoi   string // transfere, jete, refuse, absence, pasrange
	Detail string
}

// Ce que les règles de tri peuvent faire, à part ranger.
const (
	Transfere = "transfere"
	Jete      = "jete"
	Renvoye   = "refuse"
	Absence   = "absence" // réponse automatique
	PasRange  = "pasrange"
)

var suitesDovecot = []struct {
	quoi string
	re   *regexp.Regexp
}{
	{Transfere, regexp.MustCompile(`(?i)(?:^|action: )forwarded to <?([^<>\s]+)`)},
	{Renvoye, regexp.MustCompile(`(?i)(?:^|action: )(?:rejected|refused) message`)},
	{Absence, regexp.MustCompile(`(?i)(?:^|action: )sent vacation response to <?([^<>\s]+)`)},
	{PasRange, regexp.MustCompile(`(?i)(?:^|action: )failed to store (?:mail )?into mailbox (.+)$`)},
	{Jete, regexp.MustCompile(`(?i)(?:^|action: )marked message to be discarded`)},
}

// reLivraison : une livraison, « lmtp(boîte)<processus><session> ».
var reLivraison = regexp.MustCompile(`^lmtp\([^)]*\)(?:<[^>]*>)*`)

// Suites, par boîte (en minuscules), dans l'ordre du journal. « Jeté » ne vaut
// que si la même livraison n'a rangé le message nulle part.
func Suites(lignes []Ligne) map[string][]Suite {
	type jete struct{ boite, livraison string }
	out, ranges := map[string][]Suite{}, map[string]bool{}
	var jetes []jete
	for _, l := range lignes {
		x := reDovecot.FindStringSubmatch(l.Texte)
		if x == nil {
			continue
		}
		boite, livraison := strings.ToLower(x[1]), reLivraison.FindString(l.Texte)
		if reDossier.MatchString(x[3]) {
			ranges[livraison] = true
			continue
		}
		for _, r := range suitesDovecot {
			y := r.re.FindStringSubmatch(x[3])
			if y == nil {
				continue
			}
			s := Suite{Quoi: r.quoi, Detail: strings.Join(y[1:], "")}
			if r.quoi == Jete {
				jetes = append(jetes, jete{boite, livraison})
			} else if !slices.Contains(out[boite], s) {
				out[boite] = append(out[boite], s)
			}
			break
		}
	}
	for _, j := range jetes {
		if s := (Suite{Quoi: Jete}); !ranges[j.livraison] && !slices.Contains(out[j.boite], s) {
			out[j.boite] = append(out[j.boite], s)
		}
	}
	return out
}

// SuitesDe : celles d'une adresse. « alice+achats@ » arrive chez « alice@ ».
func SuitesDe(m map[string][]Suite, adresse string) []Suite {
	a := strings.ToLower(adresse)
	if l := m[a]; l != nil {
		return l
	}
	return m[sansMot(a)]
}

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
