// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"bytes"
	"encoding/json"
	"net"
	"regexp"
	"strings"
)

// Coloration des messages de logs (SPEC § 234, maquette B validée le 17/12).
//
// Le message est découpé en morceaux, chacun avec un « genre » qui devient
// la classe CSS logs-<genre> :
//
//	ip      adresses IPv4 (port, masque), IPv6, MAC
//	num     nombres, avec leur unité (12ms, 1.5s, 2.1 KiB, 94 %)
//	str     textes entre guillemets
//	cle     clés : clé=valeur, "clé": (JSON), « clé: »
//	pale    horodatages, UUID, PID [1234], empreintes
//	chemin  URL et chemins de fichiers
//	meth    méthode HTTP (GET, POST…)
//	c2 c4 c5  code de réponse HTTP (2xx et 3xx, 4xx, 5xx)
//	err avert ok  mots d'échec, d'avertissement, de succès
//
// Une seule expression (RE2 : temps linéaire, pas de retour arrière
// explosif), essayée de gauche à droite ; le genre de chaque morceau trouvé
// est ensuite retrouvé en essayant les mêmes motifs un par un sur ce seul
// morceau. Le texte n'est jamais modifié : la page l'échappe comme avant.

// motifCouleur : un motif et son genre (dans l'ordre de priorité).
type motifCouleur struct {
	genre string
	expr  string
}

var motifsCouleurs = []motifCouleur{
	// Requête HTTP d'un journal d'accès : "GET /chemin HTTP/1.1" 200.
	{"requete", `"(?:GET|HEAD|POST|PUT|DELETE|PATCH|OPTIONS|CONNECT|TRACE|PROPFIND|PROPPATCH|MKCOL|COPY|MOVE|LOCK|UNLOCK|REPORT) [^"\s]+ HTTP/[0-9.]{1,3}"(?: [1-5][0-9]{2}\b)?`},
	{"cle", `"[A-Za-z_@$][\w.\-@$]{0,63}"\s{0,3}:`},
	{"str", `"(?:[^"\\\n]|\\.)*"`},
	{"chemin", `\b(?:https?|wss?|ftp)://[^\s"'<>()\[\]{}]+`},
	{"pale", `\b[0-9A-Fa-f]{8}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{12}\b`},
	{"pale", `\b\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}:\d{2}(?:[.,]\d{1,9})?(?:Z|[+-]\d{2}:?\d{2})?`},
	{"pale", `\b\d{4}/\d{2}/\d{2} \d{2}:\d{2}:\d{2}`},
	{"pale", `\[\d{2}/[A-Z][a-z]{2}/\d{4}:\d{2}:\d{2}:\d{2} [+-]\d{4}\]`},
	{"pale", `\[\d{1,10}\]`},
	{"ip", `\b[0-9A-Fa-f]{2}(?:[:-][0-9A-Fa-f]{2}){5}\b`},
	{"ip", `\b\d{1,3}(?:\.\d{1,3}){3}(?:/\d{1,2}|:\d{1,5})?\b`},
	// IPv6 : candidat vérifié ensuite (une heure « 11:21:47 » n'en est pas une).
	{"ipv6", `[0-9A-Fa-f]{0,4}(?::[0-9A-Fa-f]{0,4}){2,7}`},
	// Chemin de fichier : précédé d'un blanc, d'un signe ou du début.
	{"chemin", `(?:^|[\s(=:,'\[])/[\w.\-~@%+]+(?:/[\w.\-~@%+]*)*`},
	{"cle", `\b[A-Za-z_][\w.\-]{0,40}=`},
	{"cle", `\b[A-Za-z][\w\-]{1,30}: `},
	{"meth", `\b(?:GET|HEAD|POST|PUT|DELETE|PATCH|OPTIONS)\b`},
	{"num", `\b0x[0-9A-Fa-f]{1,16}\b`},
	{"pale", `\b[0-9a-f]{12,64}\b`},
	// Mot entier : sa couleur (erreur, avertissement, succès) vient de
	// motsCouleur. Un seul motif pour tous les mots coûte bien moins cher
	// qu'une longue liste de mots dans l'expression (mesure SPEC § 234).
	{"mot", `(?i:\btimed out\b)|\b[A-Za-z]+\b`},
	// Unité collée ou après un blanc ; \b : « 200 duration » ne prend pas le « d ».
	{"num", `\d+(?:[.,]\d+)?(?:(?: ?(?:ms|µs|us|ns|s|sec|secs|min|mins|h|d|[KMGTP]i?B|[KMGT]B/s|B|bytes))\b| ?%| ?°C)?`},
}

var (
	reCouleurs     *regexp.Regexp   // toutes les alternatives, dans l'ordre
	reGenres       []*regexp.Regexp // chacune seule, ancrée (pour retrouver le genre)
	reRequeteHTTP  = regexp.MustCompile(`^"([A-Z]+) (\S+) (HTTP/[0-9.]+)"(?: ([1-5][0-9]{2}))?$`)
	reNombreSimple = regexp.MustCompile(`^\d+(?:[.,]\d+)?`)
	reCheminSeul   = regexp.MustCompile(`^(?:(?:https?|wss?|ftp)://[^\s"'<>]+|/[\w.\-~@%+]+(?:/[\w.\-~@%+]*)*)$`)
)

func init() {
	for genre, mots := range map[string]string{
		"err": "failed failure failures fail error errors err fatal panic denied refused emerg emergency critical crit alert " +
			"timed|out timeout unreachable invalid exception aborted segfault oom",
		"avert": "warn warning warnings deprecated retry retrying retries slow degraded throttled throttling skipped missing",
		"ok":    "accepted success successful successfully succeeded started connected completed finished healthy ready listening",
	} {
		for _, m := range strings.Fields(mots) {
			motsCouleur[strings.ReplaceAll(m, "|", " ")] = genre
		}
	}
	alt := make([]string, len(motifsCouleurs))
	reGenres = make([]*regexp.Regexp, len(motifsCouleurs))
	for i, m := range motifsCouleurs {
		alt[i] = "(?:" + m.expr + ")"
		reGenres[i] = regexp.MustCompile("^(?:" + m.expr + ")$")
	}
	reCouleurs = regexp.MustCompile(strings.Join(alt, "|"))
}

// Mots qui donnent leur couleur à une valeur (level=error, "level":"warn").
var (
	motsNiveauErreur = map[string]bool{"error": true, "err": true, "fatal": true, "panic": true, "crit": true, "critical": true,
		"alert": true, "emerg": true, "emergency": true, "failed": true, "failure": true}
	motsNiveauAvert = map[string]bool{"warn": true, "warning": true}
	// Mots colorés partout dans le texte (en minuscules).
	motsCouleur = map[string]string{}
	// Clés dont la valeur à 3 chiffres est un code de réponse HTTP.
	clesCodeHTTP = map[string]bool{"status": true, "code": true, "status_code": true, "statuscode": true,
		"http_status": true, "response_code": true, "downstreamstatus": true, "originstatus": true}
)

// colorer : découpe les morceaux non surlignés selon leur genre. Les mots
// cherchés (Marque) restent tels quels ; un message trop long aussi.
func colorer(segs []segment) []segment {
	return colorerMax(segs, surlignageMax)
}

func colorerMax(segs []segment, maxOctets int) []segment {
	var out []segment
	for _, s := range segs {
		if s.Marque || s.Genre != "" || len(s.Texte) > maxOctets {
			out = append(out, s)
			continue
		}
		out = append(out, decouper(s.Texte)...)
	}
	return codesHTTP(out)
}

// decouper : un texte en morceaux colorés.
func decouper(t string) []segment {
	var out []segment
	plain := func(a, b int) {
		if b > a {
			out = append(out, segment{Texte: t[a:b]})
		}
	}
	debut := 0
	for _, m := range reCouleurs.FindAllStringIndex(t, -1) {
		a, b := m[0], m[1]
		if a < debut || b <= a {
			continue
		}
		morceaux := classer(t, a, b)
		if morceaux == nil {
			continue // pas coloré : reste dans le texte simple
		}
		plain(debut, a)
		out = append(out, morceaux...)
		debut = b
	}
	plain(debut, len(t))
	// Morceaux simples voisins réunis (ceux de classer compris).
	return fusionnerSegments(out)
}

// classer : genre du morceau t[a:b] (et sous-morceaux) ; nil : texte simple.
func classer(t string, a, b int) []segment {
	x := t[a:b]
	// Mot fait de lettres seules (le cas le plus courant) : réponse directe,
	// sans essayer chaque motif.
	if lettresSeules(x) {
		if motsMethodes[x] {
			return []segment{{Texte: x, Genre: "meth"}}
		}
		if g := motsCouleur[strings.ToLower(x)]; g != "" {
			return []segment{{Texte: x, Genre: g}}
		}
		return nil
	}
	genre := ""
	for i, re := range reGenres {
		if re.MatchString(x) {
			genre = motifsCouleurs[i].genre
			break
		}
	}
	switch genre {
	case "":
		return nil
	case "requete":
		return requeteHTTP(x)
	case "mot":
		if g := motsCouleur[strings.ToLower(x)]; g != "" {
			return []segment{{Texte: x, Genre: g}}
		}
		return nil
	case "ipv6":
		if !ipv6Valide(x) {
			return nil
		}
		return []segment{{Texte: x, Genre: "ip"}}
	case "chemin":
		// Caractère d'avant (blanc, parenthèse…) laissé en texte simple ;
		// ponctuation finale d'une phrase hors du chemin.
		var avant string
		if x != "" && x[0] != '/' && !strings.Contains(x, "://") {
			avant, x = x[:1], x[1:]
		}
		fin := strings.TrimRight(x, ".,;:!?")
		apres := x[len(fin):]
		if fin == "" || fin == "/" {
			return nil
		}
		return sansVides([]segment{{Texte: avant}, {Texte: fin, Genre: "chemin"}, {Texte: apres}})
	case "cle":
		// « warning: » et « error: » sont des mots, pas des clés.
		nom := nomCle(x)
		if strings.HasSuffix(x, ": ") {
			if motsNiveauErreur[nom] {
				return []segment{{Texte: x[:len(x)-1], Genre: "err"}, {Texte: " "}}
			}
			if motsNiveauAvert[nom] || nom == "warnings" {
				return []segment{{Texte: x[:len(x)-1], Genre: "avert"}, {Texte: " "}}
			}
			return []segment{{Texte: x[:len(x)-1], Genre: "cle"}, {Texte: " "}}
		}
		return []segment{{Texte: x, Genre: "cle"}}
	case "str":
		// "error", "warn" : la valeur d'un niveau prend sa couleur.
		v := strings.ToLower(strings.Trim(x, `"`))
		if motsNiveauErreur[v] {
			return []segment{{Texte: x, Genre: "err"}}
		}
		if motsNiveauAvert[v] {
			return []segment{{Texte: x, Genre: "avert"}}
		}
		// "http://…" ou "/chemin" : guillemets simples, le reste en chemin.
		if dedans := x[1 : len(x)-1]; reCheminSeul.MatchString(dedans) {
			return []segment{{Texte: `"`}, {Texte: dedans, Genre: "chemin"}, {Texte: `"`}}
		}
		return []segment{{Texte: x, Genre: "str"}}
	case "pale":
		// Suite de chiffres seuls (horodatage Unix…) : un nombre.
		if strings.Trim(x, "0123456789") == "" {
			if !bordsNombre(t, a, b) {
				return nil
			}
			return []segment{{Texte: x, Genre: "num"}}
		}
		if len(x) >= 12 && x[0] != '[' && !strings.ContainsAny(x, "0123456789") {
			return nil // mot fait seulement de lettres a à f (« deadbeefcafe »)
		}
		return []segment{{Texte: x, Genre: "pale"}}
	case "num":
		if strings.HasPrefix(x, "0x") {
			return []segment{{Texte: x, Genre: "num"}}
		}
		if bordsNombre(t, a, b) {
			return []segment{{Texte: x, Genre: "num"}}
		}
		// Unité collée à un mot (« 22 days ») : le nombre seul.
		if n := reNombreSimple.FindString(x); n != "" && n != x && bordsNombre(t, a, a+len(n)) {
			return []segment{{Texte: n, Genre: "num"}, {Texte: x[len(n):]}}
		}
		return nil
	}
	return []segment{{Texte: x, Genre: genre}}
}

// nomCle : « "status": », « status= », « client: » → status, client.
func nomCle(x string) string {
	return strings.ToLower(strings.Trim(strings.TrimRight(x, ":= \t"), `"`))
}

// bordsNombre : le nombre t[a:b] n'est pas collé à un mot (« ssh2 »,
// « session-101.scope », « 1.2.3 » restent du texte simple).
func bordsNombre(t string, a, b int) bool {
	if a > 0 {
		c := t[a-1]
		if estMot(c) || c == '.' || c == '-' || c == '/' || c >= 0x80 {
			return false
		}
	}
	if b < len(t) {
		c := t[b]
		if estMot(c) || c >= 0x80 {
			return false
		}
		// « 1.2.3 », « 6.1-37 » ; « 1/5 » aussi (le 5 ne serait pas coloré).
		if (c == '.' || c == '-' || c == ':' || c == '/') && b+1 < len(t) && estMot(t[b+1]) {
			return false
		}
	}
	return true
}

// Méthodes HTTP colorées hors d'une requête (motif « meth »).
var motsMethodes = map[string]bool{"GET": true, "HEAD": true, "POST": true, "PUT": true, "DELETE": true, "PATCH": true, "OPTIONS": true}

// lettresSeules : x n'a que des lettres ASCII (et au moins une).
func lettresSeules(x string) bool {
	for i := 0; i < len(x); i++ {
		if c := x[i] | 0x20; c < 'a' || c > 'z' {
			return false
		}
	}
	return x != ""
}

func estMot(c byte) bool {
	return c == '_' || (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// ipv6Valide : adresse IPv6 (pas une heure ni un mot hexadécimal).
func ipv6Valide(x string) bool {
	if len(x) < 3 || !strings.Contains(x, ":") {
		return false
	}
	ip := net.ParseIP(x)
	return ip != nil && ip.To4() == nil
}

// requeteHTTP : "GET /chemin HTTP/1.1" 200 en morceaux.
func requeteHTTP(x string) []segment {
	m := reRequeteHTTP.FindStringSubmatch(x)
	if m == nil {
		return []segment{{Texte: x, Genre: "str"}}
	}
	out := []segment{{Texte: `"`}, {Texte: m[1], Genre: "meth"}, {Texte: " "}, {Texte: m[2], Genre: "chemin"}, {Texte: " " + m[3] + `"`}}
	if m[4] != "" {
		out = append(out, segment{Texte: " "}, segment{Texte: m[4], Genre: genreCode(m[4])})
	}
	return out
}

// genreCode : couleur d'un code de réponse HTTP.
func genreCode(c string) string {
	switch {
	case len(c) != 3:
		return "num"
	case c[0] == '5':
		return "c5"
	case c[0] == '4':
		return "c4"
	case c[0] >= '1' && c[0] <= '3':
		return "c2"
	}
	return "num"
}

// codesHTTP : status=404, "status":503 → couleur du code.
func codesHTTP(segs []segment) []segment {
	for i := 1; i < len(segs); i++ {
		if segs[i].Genre != "num" || len(segs[i].Texte) != 3 {
			continue
		}
		j := i - 1 // clé juste avant (un blanc entre les deux permis : JSON mis en forme)
		if j > 0 && segs[j].Genre == "" && strings.TrimSpace(segs[j].Texte) == "" {
			j--
		}
		switch {
		case segs[j].Genre == "cle" && clesCodeHTTP[nomCle(segs[j].Texte)]:
			segs[i].Genre = genreCode(segs[i].Texte)
		case segs[j].Genre == "chemin" && j >= 2 && segs[j-2].Genre == "meth" && segs[j-1].Texte == " " && j == i-2:
			// « GET /chemin 200 » (journal d'une application) : code de réponse.
			segs[i].Genre = genreCode(segs[i].Texte)
		}
	}
	return segs
}

func sansVides(segs []segment) []segment {
	out := segs[:0]
	for _, s := range segs {
		if s.Texte != "" {
			out = append(out, s)
		}
	}
	return out
}

// fusionner : morceaux simples voisins réunis (moins de balises).
func fusionnerSegments(segs []segment) []segment {
	var out []segment
	for _, s := range segs {
		if n := len(out); n > 0 && s.Genre == "" && out[n-1].Genre == "" && !s.Marque && !out[n-1].Marque && !s.Var && !out[n-1].Var {
			out[n-1].Texte += s.Texte
			continue
		}
		out = append(out, s)
	}
	return out
}

// --- JSON mis en forme ------------------------------------------------------------------

const jsonJoliMax = 16 << 10 // octets du message JSON mis en forme au plus

// jsonJoli : message JSON (objet ou tableau) mis en forme et coloré, pour le
// détail d'une ligne ; nil si ce n'est pas du JSON.
func jsonJoli(msg string) []segment {
	m := strings.TrimSpace(msg)
	if len(m) < 2 || len(m) > jsonJoliMax || (m[0] != '{' && m[0] != '[') || !json.Valid([]byte(m)) {
		return nil
	}
	var b bytes.Buffer
	if err := json.Indent(&b, []byte(m), "", "  "); err != nil || b.Len() > 4*jsonJoliMax {
		return nil
	}
	return colorerMax([]segment{{Texte: b.String()}}, 4*jsonJoliMax)
}
