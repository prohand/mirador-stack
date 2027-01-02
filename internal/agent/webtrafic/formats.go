// SPDX-License-Identifier: GPL-3.0-or-later

// Package webtrafic : trafic web lu dans les journaux d'accès (SPEC § 219).
//
// L'agent lit les journaux d'accès des serveurs web et des proxys (nginx,
// Traefik, Caddy, Apache, HAProxy, Nginx Proxy Manager), reconnaît leur
// format tout seul, et compte sur place : par site, les requêtes par
// famille de code, les octets et les durées. Aucune ligne n'est envoyée
// telle quelle. Rien n'est lu tant que le serveur ne l'a pas demandé
// (module « Trafic web », désactivé par défaut).
package webtrafic

import (
	"cmp"
	"encoding/json"
	"net/netip"
	"strconv"
	"strings"

	"mirador-stack/internal/protocole"
)

// Requete : ce qu'une ligne du journal d'accès apprend. Les champs inconnus
// restent vides (texte) ou à -1 (nombres).
type Requete struct {
	Hote     string  // nom demandé (en-tête Host), vide si inconnu
	Routeur  string  // Traefik : routeur ; HAProxy : frontend
	Methode  string  // GET, POST…
	Chemin   string  // sans la partie après « ? »
	Code     int     // 0 : inconnu (mode TCP, ligne sans code)
	Envoye   int64   // octets envoyés au client (-1 : inconnu)
	Recu     int64   // octets reçus du client (-1 : inconnu)
	Duree    float64 // secondes (-1 : inconnue)
	IP       string  // adresse du client
	Logiciel string  // User-Agent
	TCP      bool    // HAProxy en mode TCP : ni code ni chemin
	Attaque  string  // genre d'attaque reconnu dans l'adresse complète (attaques.go)
	Origine  int     // qui a répondu (protocole.OrigineApp…) ; 0 : inconnu (origine.go)
	DureeApp float64 // temps pris par l'application, en secondes ; 0 : inconnu
}

// Formats reconnus.
const (
	FormatJSON          = "json"           // Traefik, Caddy, nginx (escape=json)
	FormatCombined      = "combined"       // nginx, Apache (combined, avec ou sans champs en plus)
	FormatCommon        = "common"         // nginx, Apache (common, sans référent ni logiciel)
	FormatVhostCombined = "vhost_combined" // Apache : « hôte:port » en tête
	FormatTraefikCLF    = "traefik_clf"    // Traefik : combined + n°, routeur, service, durée
	FormatNPM           = "npm"            // Nginx Proxy Manager
	FormatHAProxyHTTP   = "haproxy_http"   // HAProxy, option httplog
	FormatHAProxyTCP    = "haproxy_tcp"    // HAProxy, option tcplog
)

// ordreFormats : ordre des essais quand le format n'est pas encore connu
// (du plus précis au plus large : combined accepterait le début d'une ligne
// de Traefik).
var ordreFormats = []string{FormatJSON, FormatTraefikCLF, FormatNPM, FormatHAProxyHTTP, FormatHAProxyTCP,
	FormatVhostCombined, FormatCombined, FormatCommon}

// Longueur maximale d'une ligne lue (au-delà : ignorée, comptée illisible).
const LongueurMax = 16 << 10

// Analyseur : reconnaît le format d'une source et lit ses lignes. Un
// analyseur par source (pas partagé entre goroutines).
type Analyseur struct {
	Serveur string // nginx, apache, traefik, caddy, haproxy, npm (aide aux cas ambigus)
	Format  string // format retenu ("" : pas encore reconnu)
	// Modele : format personnalisé saisi dans l'interface (lot 4), essayé
	// avant les autres ; nil : aucun.
	Modele *Modele
	jetons []jeton
}

// Analyser lit une ligne. ok faux : pas une ligne de journal d'accès connue.
// Le format retenu est essayé d'abord ; s'il échoue, les autres le sont, et
// celui qui réussit devient le format de la source (configuration changée).
func (a *Analyseur) Analyser(ligne string) (Requete, bool) {
	if len(ligne) == 0 || len(ligne) > LongueurMax {
		return Requete{}, false
	}
	if ligne = strings.TrimRight(ligne, "\r\n"); ligne == "" { // « \r\n » seul
		return Requete{}, false
	}
	if a.Modele != nil {
		if r, ok := a.Modele.Lire(ligne); ok {
			a.Format = FormatPerso
			return r, true
		}
	}
	if a.Format != "" && a.Format != FormatPerso {
		if r, ok := a.essayer(a.Format, ligne); ok {
			return r, true
		}
	}
	for _, f := range ordreFormats {
		if f == a.Format {
			continue
		}
		if r, ok := a.essayer(f, ligne); ok {
			a.Format = f
			return r, true
		}
	}
	return Requete{}, false
}

func (a *Analyseur) essayer(format, ligne string) (Requete, bool) {
	if format == FormatJSON {
		if ligne[0] != '{' {
			return Requete{}, false
		}
		return lireJSON(ligne)
	}
	if ligne[0] == '{' {
		return Requete{}, false
	}
	switch format {
	case FormatHAProxyHTTP, FormatHAProxyTCP:
		a.jetons = decouper(sansEnteteSyslog(ligne), a.jetons[:0])
		return lireHAProxy(a.jetons, format == FormatHAProxyTCP)
	}
	a.jetons = decouper(ligne, a.jetons[:0])
	switch format {
	case FormatNPM:
		return lireNPM(a.jetons)
	case FormatTraefikCLF:
		return lireCombined(a.jetons, a.Serveur, formatTraefik)
	case FormatVhostCombined:
		return lireCombined(a.jetons, a.Serveur, formatVhost)
	case FormatCombined:
		return lireCombined(a.jetons, a.Serveur, formatCombined)
	case FormatCommon:
		return lireCombined(a.jetons, a.Serveur, formatCommon)
	}
	return Requete{}, false
}

// --- Découpage des lignes de texte ------------------------------------------------

// jeton : un morceau de ligne. genre : ' ' mot, '"' entre guillemets,
// '[' entre crochets, '{' entre accolades.
type jeton struct {
	texte string
	genre byte
}

// maxJetons : une ligne d'accès en a moins de 25 ; au-delà, le reste est
// ignoré (ligne hostile ou autre chose qu'un journal d'accès).
const maxJetons = 40

// decouper : mots, textes entre guillemets (\" compris), crochets, accolades.
func decouper(s string, out []jeton) []jeton {
	i := 0
	for i < len(s) && len(out) < maxJetons {
		for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		if i >= len(s) {
			break
		}
		switch c := s[i]; c {
		case '"':
			j := i + 1
			for j < len(s) && s[j] != '"' {
				if s[j] == '\\' {
					j++
				}
				j++
			}
			if j > len(s) {
				j = len(s)
			}
			out = append(out, jeton{s[i+1 : j], '"'})
			i = j + 1
		case '[', '{':
			fin := byte(']')
			if c == '{' {
				fin = '}'
			}
			j := strings.IndexByte(s[i+1:], fin)
			if j < 0 {
				return append(out, jeton{s[i+1:], c})
			}
			out = append(out, jeton{s[i+1 : i+1+j], c})
			i = i + 2 + j
		default:
			j := i
			for j < len(s) && s[j] != ' ' && s[j] != '\t' {
				j++
			}
			out = append(out, jeton{s[i:j], ' '})
			i = j
		}
	}
	return out
}

// --- combined, common, vhost_combined, Traefik CLF ---------------------------------

const (
	formatCommon = iota
	formatCombined
	formatVhost
	formatTraefik
)

// lireCombined : « IP - utilisateur [heure] "MÉTHODE chemin PROTO" code
// octets "référent" "logiciel" » et ses variantes :
//   - vhost_combined (Apache) : « hôte:port » en tête ;
//   - Traefik CLF : puis n°, "routeur", "service", « 12ms » ;
//   - nginx et Apache : champs en plus à la fin ($request_time,
//     $upstream_response_time, $host, %D…), reconnus à leur forme.
func lireCombined(j []jeton, serveur string, variante int) (Requete, bool) {
	r := Requete{Envoye: -1, Recu: -1, Duree: -1}
	d := 0
	if variante == formatVhost {
		if len(j) < 1 || j[0].genre != ' ' {
			return r, false
		}
		r.Hote = normaliserHote(j[0].texte)
		if r.Hote == "" && !strings.Contains(j[0].texte, ":") {
			return r, false
		}
		d = 1
	}
	if len(j) < d+7 || j[d].genre != ' ' || j[d+1].genre != ' ' || j[d+2].genre != ' ' || j[d+3].genre != '[' || j[d+4].genre != '"' ||
		j[d+5].genre != ' ' || j[d+6].genre != ' ' {
		return r, false
	}
	// Variante « vhost » : le premier champ ne doit pas être une adresse
	// (sinon c'est un combined ordinaire, l'adresse du client en tête).
	if variante == formatVhost && estAdresse(j[0].texte) {
		return r, false
	}
	code, ok := lireCode(j[d+5].texte)
	if !ok {
		return r, false
	}
	r.Code = code
	r.Envoye = lireOctets(j[d+6].texte)
	r.IP = j[d].texte
	r.lireLigneRequete(j[d+4].texte)
	reste := j[d+7:]
	switch variante {
	case formatCommon:
		if len(reste) != 0 {
			return r, false // combined (ou plus) : pas « common »
		}
		return r, true
	}
	if len(reste) < 2 || reste[0].genre != '"' || reste[1].genre != '"' {
		return r, false
	}
	r.Logiciel = reste[1].texte
	plus := reste[2:]
	if variante == formatTraefik {
		// n° "routeur" "service" 12ms
		if len(plus) < 4 || plus[0].genre != ' ' || plus[1].genre != '"' || plus[2].genre != '"' || !strings.HasSuffix(plus[3].texte, "ms") {
			return r, false
		}
		r.Routeur = nomRouteur(plus[1].texte)
		if ms, err := strconv.ParseFloat(strings.TrimSuffix(plus[3].texte, "ms"), 64); err == nil && ms >= 0 {
			r.Duree = ms / 1000
		}
		if plus[2].texte == "-" { // aucun service appelé : Traefik a répondu seul
			r.poserOrigine(protocole.OrigineProxy, 0)
		}
		return r, true
	}
	if len(plus) >= 4 && plus[0].genre == ' ' && plus[1].genre == '"' && plus[2].genre == '"' && strings.HasSuffix(plus[3].texte, "ms") {
		return r, false // ligne de Traefik : le format Traefik la lira
	}
	plus, amont := champsAmont(plus)
	champsEnPlus(&r, plus, serveur)
	origineNginx(&r, amont)
	return r, true
}

// champsEnPlus : champs ajoutés au format combined, reconnus à leur forme :
// un nombre à virgule = durée en secondes (nginx $request_time, le premier) ;
// un entier chez Apache = %D (microsecondes) ; un nom d'hôte = $host.
func champsEnPlus(r *Requete, plus []jeton, serveur string) {
	for _, x := range plus {
		t := strings.Trim(x.texte, " ")
		if t == "" || t == "-" {
			continue
		}
		if strings.Contains(t, ".") {
			if v, err := strconv.ParseFloat(t, 64); err == nil {
				if r.Duree < 0 && v >= 0 {
					r.Duree = v
				}
				continue
			}
		} else if v, err := strconv.ParseInt(t, 10, 64); err == nil {
			if serveur == "apache" && r.Duree < 0 && v >= 0 {
				r.Duree = float64(v) / 1e6
			}
			continue
		}
		if r.Hote == "" && !strings.ContainsAny(t, "/ ") {
			r.Hote = normaliserHote(t)
		}
	}
}

// --- Nginx Proxy Manager -------------------------------------------------------------

// lireNPM : format des hôtes de proxy de NPM :
// [heure] cache statut_amont code - MÉTHODE schéma hôte "chemin"
// [Client ip] [Length n] [Gzip x] [Sent-to y] "logiciel" "référent"
func lireNPM(j []jeton) (Requete, bool) {
	r := Requete{Envoye: -1, Recu: -1, Duree: -1}
	if len(j) < 10 || j[0].genre != '[' || j[8].genre != '"' || j[9].genre != '[' || !strings.HasPrefix(j[9].texte, "Client ") {
		return r, false
	}
	if code, ok := lireCode(j[3].texte); ok {
		r.Code = code
	} else if j[3].texte != "-" {
		return r, false
	}
	r.Methode = methode(j[5].texte)
	r.Hote = normaliserHote(j[7].texte)
	r.poserChemin(j[8].texte)
	r.IP = strings.TrimPrefix(j[9].texte, "Client ")
	for _, x := range j[10:] {
		switch {
		case x.genre == '[' && strings.HasPrefix(x.texte, "Length "):
			r.Envoye = lireOctets(strings.TrimPrefix(x.texte, "Length "))
		case x.genre == '"' && r.Logiciel == "":
			r.Logiciel = x.texte
		}
	}
	origineNginx(&r, amont{code: j[2].texte, vu: true})
	return r, true
}

// --- HAProxy ---------------------------------------------------------------------------

// sansEnteteSyslog : retire « Dec 13 12:00:00 lb1 haproxy[123]: » d'une
// ligne écrite par rsyslog (le journal du système le retire déjà).
func sansEnteteSyslog(s string) string {
	if i := strings.Index(s, "]: "); i >= 0 && i < 160 && strings.Contains(s[:i], "haproxy") {
		return s[i+3:]
	}
	return s
}

// lireHAProxy : option httplog ou tcplog.
// httplog : ip:port [date] frontend backend/serveur TR/Tw/Tc/Tr/Ta code
// octets cookie cookie état conns files {captures} "MÉTHODE chemin PROTO"
// tcplog  : ip:port [date] frontend backend/serveur Tw/Tc/Tt octets état conns files
// Format réglé à la main avec « [IPv6]:port » : lu aussi.
func lireHAProxy(j []jeton, tcp bool) (Requete, bool) {
	r := Requete{Envoye: -1, Recu: -1, Duree: -1, TCP: tcp}
	if len(j) > 1 && j[0].genre == '[' && strings.HasPrefix(j[1].texte, ":") {
		j = append([]jeton{{genre: ' ', texte: j[0].texte + j[1].texte}}, j[2:]...)
	}
	if len(j) < 9 || j[0].genre != ' ' || j[1].genre != '[' || !strings.Contains(j[3].texte, "/") || strings.Count(j[4].texte, "/") < 2 {
		return r, false
	}
	// Le port suit le dernier « : » : HAProxy écrit une adresse IPv6 sans
	// crochets (« 2001:db8::12:33317 », « ::ffff:192.168.1.5:52426 »).
	k := strings.LastIndexByte(j[0].texte, ':')
	if k < 0 || !estAdresse(j[0].texte[:k]) {
		return r, false
	}
	r.IP = j[0].texte[:k]
	r.Routeur = j[2].texte
	minuteurs := strings.Split(j[4].texte, "/")
	if tcp != (len(minuteurs) == 3) {
		return r, false
	}
	if ms, err := strconv.ParseFloat(strings.TrimPrefix(minuteurs[len(minuteurs)-1], "+"), 64); err == nil && ms >= 0 {
		r.Duree = ms / 1000
	}
	if tcp {
		r.Envoye = lireOctets(strings.TrimPrefix(j[5].texte, "+"))
		return r, r.Envoye >= 0
	}
	if len(j) < 12 {
		return r, false
	}
	code, ok := lireCode(j[5].texte)
	if !ok && j[5].texte != "-1" {
		return r, false
	}
	r.Code = code
	r.Envoye = lireOctets(strings.TrimPrefix(j[6].texte, "+"))
	for _, x := range j[12:] {
		switch x.genre {
		case '{': // première capture : souvent l'en-tête Host
			if r.Hote == "" {
				premier, _, _ := strings.Cut(x.texte, "|")
				r.Hote = normaliserHote(premier)
			}
		case '"':
			r.lireLigneRequete(x.texte)
		}
	}
	if len(minuteurs) == 5 {
		origineHAProxy(&r, minuteurs[3], j[3].texte, j[9].texte)
	}
	return r, true
}

// --- JSON (Traefik, Caddy, nginx escape=json) ------------------------------------------

// Clés connues, par champ, dans l'ordre de préférence.
var (
	clesHote     = []string{"RequestHost", "host", "server_name", "vhost", "http_host", "request_host"}
	clesMethode  = []string{"RequestMethod", "method", "request_method"}
	clesChemin   = []string{"RequestPath", "uri", "request_uri", "path", "url"}
	clesCode     = []string{"DownstreamStatus", "status", "OriginStatus", "response_status", "status_code"}
	clesEnvoye   = []string{"DownstreamContentSize", "size", "body_bytes_sent", "bytes_sent", "response_size"}
	clesRecu     = []string{"RequestContentSize", "bytes_read", "request_length"}
	clesIP       = []string{"ClientHost", "remote_addr", "remote_ip", "client_ip", "ClientAddr"}
	clesLogiciel = []string{"request_User-Agent", "http_user_agent", "user_agent", "useragent"}
)

// lireJSON : une ligne JSON d'accès. Sans code de réponse, ce n'est pas une
// ligne d'accès (journal du programme : ok faux).
func lireJSON(ligne string) (Requete, bool) {
	r := Requete{Envoye: -1, Recu: -1, Duree: -1}
	var m map[string]json.RawMessage
	if err := json.Unmarshal([]byte(ligne), &m); err != nil {
		return r, false
	}
	// Caddy : « request » est un objet (hôte, méthode, chemin, adresses,
	// en-têtes) ; nginx : « request » peut être la ligne « GET / HTTP/1.1 ».
	var req map[string]json.RawMessage
	if brut, ok := m["request"]; ok && len(brut) > 0 {
		if brut[0] == '{' {
			_ = json.Unmarshal(brut, &req)
		} else if s, ok := texteJSON(brut); ok {
			r.lireLigneRequete(s)
		}
	}
	code, ok := nombreJSON(m, clesCode)
	if !ok {
		return r, false
	}
	r.Code = int(code)
	if r.Code < 100 || r.Code > 599 {
		r.Code = 0
	}
	if s := texteCles(req, "host"); s != "" {
		r.Hote = normaliserHote(s)
	} else {
		r.Hote = normaliserHote(texteCles(m, clesHote...))
	}
	r.Routeur = nomRouteur(texteCles(m, "RouterName"))
	if s := texteCles(req, "method"); s != "" {
		r.Methode = methode(s)
	} else if s := texteCles(m, clesMethode...); s != "" {
		r.Methode = methode(s)
	}
	if s := texteCles(req, "uri"); s != "" {
		r.poserChemin(s)
	} else if s := texteCles(m, clesChemin...); s != "" {
		r.poserChemin(s)
	}
	if v, ok := nombreJSON(m, clesEnvoye); ok && v >= 0 {
		r.Envoye = int64(v)
	}
	if v, ok := nombreJSON(m, clesRecu); ok && v >= 0 {
		r.Recu = int64(v)
	}
	r.IP = premierNonVide(texteCles(req, "client_ip", "remote_ip"), texteCles(m, clesIP...))
	if h, ok := req["headers"]; ok {
		var en map[string][]string
		if json.Unmarshal(h, &en) == nil && len(en["User-Agent"]) > 0 {
			r.Logiciel = en["User-Agent"][0]
		}
	}
	if r.Logiciel == "" {
		r.Logiciel = texteCles(m, clesLogiciel...)
	}
	r.Duree = dureeJSON(m, req != nil)
	origineTraefik(&r, m)
	origineNginx(&r, amontJSON(m))
	return r, true
}

// amontJSON : champs de nginx (un texte, ou un nombre écrit sans guillemets).
func amontJSON(m map[string]json.RawMessage) (a amont) {
	for cle, vers := range map[string]*string{"upstream_response_time": &a.temps, "upstream_header_time": &a.entete, "upstream_status": &a.code} {
		brut, ok := m[cle]
		if !ok || len(brut) == 0 || brut[0] == 'n' { // null
			continue
		}
		a.vu = true
		if s, ok := texteJSON(brut); ok {
			*vers = cmp.Or(s, "-") // escape=json : vide au lieu de « - »
		} else {
			*vers = string(brut)
		}
	}
	return a
}

// dureeJSON : Traefik « Duration » en nanosecondes ; Caddy « duration » en
// secondes ; nginx « request_time » en secondes ; « duration_ms » en ms.
func dureeJSON(m map[string]json.RawMessage, caddy bool) float64 {
	if v, ok := nombreJSON(m, []string{"Duration"}); ok && v >= 0 {
		return v / 1e9
	}
	if v, ok := nombreJSON(m, []string{"request_time", "response_time"}); ok && v >= 0 {
		return v
	}
	if v, ok := nombreJSON(m, []string{"duration_ms"}); ok && v >= 0 {
		return v / 1000
	}
	if v, ok := nombreJSON(m, []string{"duration"}); ok && v >= 0 {
		if caddy || v < 1000 {
			return v
		}
		return v / 1e9 // entier énorme : nanosecondes
	}
	return -1
}

// texteJSON : une valeur JSON texte.
func texteJSON(brut json.RawMessage) (string, bool) {
	if len(brut) == 0 || brut[0] != '"' {
		return "", false
	}
	var s string
	if json.Unmarshal(brut, &s) != nil {
		return "", false
	}
	return s, true
}

// texteCles : première clé présente avec un texte non vide (« - » = vide).
func texteCles(m map[string]json.RawMessage, cles ...string) string {
	for _, k := range cles {
		if s, ok := texteJSON(m[k]); ok && s != "" && s != "-" {
			return s
		}
	}
	return ""
}

// nombreJSON : première clé présente avec un nombre (ou un texte qui en
// est un : nginx écrit "0.123" entre guillemets).
func nombreJSON(m map[string]json.RawMessage, cles []string) (float64, bool) {
	for _, k := range cles {
		brut, ok := m[k]
		if !ok || len(brut) == 0 {
			continue
		}
		s := string(brut)
		if brut[0] == '"' {
			if s, ok = texteJSON(brut); !ok {
				continue
			}
		}
		if v, err := strconv.ParseFloat(s, 64); err == nil {
			return v, true
		}
	}
	return 0, false
}

// --- Petits outils -------------------------------------------------------------------------

// lireCode : code de réponse HTTP (100 à 599).
func lireCode(s string) (int, bool) {
	if len(s) != 3 {
		return 0, false
	}
	v, err := strconv.Atoi(s)
	if err != nil || v < 100 || v > 599 {
		return 0, false
	}
	return v, true
}

// lireOctets : nombre d'octets (« - » : 0, comme le dit le format).
func lireOctets(s string) int64 {
	if s == "-" {
		return 0
	}
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil || v < 0 {
		return -1
	}
	return v
}

// lireLigneRequete : « GET /chemin?x=1 HTTP/1.1 » → GET, /chemin. Une
// ligne mal formée (robot, TLS envoyé en clair) reste une requête : sans
// méthode ni chemin.
func (r *Requete) lireLigneRequete(s string) {
	r.Methode, r.Chemin, r.Attaque = "", "", ""
	m, reste, ok := strings.Cut(s, " ")
	if !ok {
		return
	}
	// « GET /a?b=1 or 1=1 HTTP/1.1 » : l'attaque peut contenir des espaces.
	if i := strings.LastIndex(reste, " HTTP/"); i >= 0 {
		reste = reste[:i]
	}
	r.poserChemin(reste)
	r.Chemin, _, _ = strings.Cut(r.Chemin, " ")
	r.Methode = methode(m)
}

// methode : en majuscules, 20 lettres au plus ; sinon vide.
func methode(s string) string {
	if len(s) == 0 || len(s) > 20 {
		return ""
	}
	for i := 0; i < len(s); i++ {
		if s[i] < 'A' || s[i] > 'Z' {
			return ""
		}
	}
	return s
}

// cheminSansRequete : partie après « ? » retirée (les jetons s'y trouvent
// souvent), 200 caractères au plus.
func cheminSansRequete(s string) string {
	s, _, _ = strings.Cut(s, "?")
	if len(s) > 200 {
		s = s[:200]
	}
	if s == "-" {
		return ""
	}
	return s
}

// normaliserHote : nom d'hôte en minuscules, sans port ni point final ;
// vide si ce n'est pas un nom (adresse IP, caractères interdits, trop long).
func normaliserHote(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" || s == "-" || strings.HasPrefix(s, "[") {
		return "" // vide, ou adresse IPv6
	}
	if h, _, ok := strings.Cut(s, ":"); ok {
		s = h
	}
	s = strings.TrimSuffix(s, ".")
	if len(s) == 0 || len(s) > 100 || estAdresse(s) {
		return ""
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '.' || c == '-' || c == '_') {
			return ""
		}
	}
	return s
}

// nomRouteur : routeur de Traefik sans son fournisseur (« web@docker » →
// « web »), 100 caractères au plus.
func nomRouteur(s string) string {
	s, _, _ = strings.Cut(s, "@")
	if s == "-" || len(s) > 100 {
		return ""
	}
	return s
}

// estAdresse : adresse IPv4 ou IPv6.
func estAdresse(s string) bool {
	_, err := netip.ParseAddr(s)
	return err == nil
}

func premierNonVide(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
