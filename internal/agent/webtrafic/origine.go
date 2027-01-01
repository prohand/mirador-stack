// SPDX-License-Identifier: GPL-3.0-or-later

package webtrafic

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"

	"mirador-stack/internal/protocole"
)

// Qui est lent, qui est en panne : le proxy ou l'application derrière lui
// (SPEC § 599). Le journal le dit souvent, chacun à sa façon :
//   - Traefik (JSON) : temps et code rendus par le service (OriginDuration,
//     OriginStatus), à 0 quand Traefik a répondu seul ;
//   - nginx : $upstream_response_time et $upstream_header_time, à « - »
//     quand nginx a répondu seul ;
//   - HAProxy : minuteur Tr (-1 : pas de réponse) et état de fin ;
//   - Nginx Proxy Manager : code rendu derrière, sans le temps.
// Ce que le journal ne dit pas reste « inconnu » : rien n'est deviné.

// tempsAppMax : au-delà (11 jours), ce n'est pas un temps ; le serveur le
// refuserait, avec tout le relevé.
const tempsAppMax = 1e6

// poserOrigine : qui a répondu, et le temps pris par l'application (s ;
// négatif : inconnu). Un temps connu, même nul, n'est jamais 0 (= inconnu).
func (r *Requete) poserOrigine(qui int, temps float64) {
	r.Origine, r.DureeApp = qui, 0
	if qui != protocole.OrigineProxy && temps >= 0 && temps <= tempsAppMax {
		r.DureeApp = max(temps, protocole.DureeAppMin)
	}
}

// tempsAppConnu : le temps de l'application est connu (rien quand le proxy a
// répondu seul).
func (r *Requete) tempsAppConnu() bool {
	return r.DureeApp > 0 || r.Origine == protocole.OrigineProxy
}

// taillesMuettes : réponses écrites par Traefik lui-même quand le service
// derrière ne répond pas : « Bad Gateway », « Gateway Timeout » et « no
// available server ». Vu de son journal, ce code vient du service ; seule la
// taille les distingue d'un 502 rendu par l'application.
var taillesMuettes = map[int]float64{502: 11, 504: 15, 503: 20}

// origineTraefik : champs Origin* et Overhead du journal JSON.
func origineTraefik(r *Requete, m map[string]json.RawMessage) {
	lire := func(cle string) (float64, bool) {
		if _, ok := m[cle]; !ok {
			return 0, false
		}
		return nombreJSON(m, []string{cle})
	}
	code, avecCode := lire("OriginStatus")
	temps, avecTemps := lire("OriginDuration")
	surplus, avecSurplus := lire("Overhead") // temps pris par Traefik lui-même
	if !avecCode && !avecTemps && !avecSurplus {
		return // pas Traefik, ou champs retirés de son journal
	}
	if !avecTemps && avecSurplus && r.Duree >= 0 {
		temps, avecTemps = r.Duree*1e9-surplus, true
	}
	if avecCode && code == 0 || !avecCode && avecTemps && temps < 1000 { // moins d'une microseconde
		r.poserOrigine(protocole.OrigineProxy, 0)
		return
	}
	s := -1.0
	if avecTemps && temps >= 0 {
		s = temps / 1e9
	}
	qui := protocole.OrigineApp
	if t, ok := lire("OriginContentSize"); taillesMuettes[r.Code] > 0 && avecCode && int(code) == r.Code {
		switch {
		case !ok:
			qui = protocole.OrigineInconnue // 502 sans sa taille : impossible à dire
		case t == taillesMuettes[r.Code]:
			qui = protocole.OrigineMuette
		}
	}
	r.poserOrigine(qui, s)
}

// amont : ce que nginx dit du serveur derrière lui. Vide : pas dans le journal.
type amont struct {
	temps, entete, code string
	vu                  bool // au moins un des champs est dans le journal
}

// origineNginx : d'après $upstream_response_time, $upstream_header_time et
// $upstream_status. Plusieurs serveurs essayés : « 0.100, 0.004 » (ou « : »
// après une redirection interne) : les temps s'ajoutent, le dernier compte
// pour le reste.
func origineNginx(r *Requete, a amont) {
	if !a.vu {
		return
	}
	somme, connu, contacte := 0.0, false, false
	dernier := func(liste string) (d string) {
		for x := range strings.FieldsFuncSeq(liste, func(c rune) bool { return c == ',' || c == ' ' || c == ':' }) {
			d = x
			contacte = contacte || x != "-"
		}
		return d
	}
	for x := range strings.FieldsFuncSeq(a.temps, func(c rune) bool { return c == ',' || c == ' ' || c == ':' }) {
		if v, err := strconv.ParseFloat(x, 64); err == nil && v >= 0 && !math.IsInf(v, 0) {
			somme, connu = somme+v, true
		}
	}
	dernier(a.temps)
	entete, code := dernier(a.entete), dernier(a.code)
	if !contacte {
		r.poserOrigine(protocole.OrigineProxy, 0)
		return
	}
	// L'application ne peut pas durer plus que la requête (1 s de marge) : le
	// champ lu n'est pas le bon.
	if !connu || r.Duree >= 0 && somme > r.Duree+1 {
		somme = -1
	}
	qui := protocole.OrigineApp
	if r.Code == 502 || r.Code == 503 || r.Code == 504 {
		_, err := strconv.ParseFloat(entete, 64)
		switch {
		case entete != "" && err != nil: // « - » : aucune réponse n'a commencé
			qui = protocole.OrigineMuette
		case entete == "" && (code == "" || code == strconv.Itoa(r.Code)):
			// nginx écrit aussi 502 pour un serveur injoignable.
			qui = protocole.OrigineInconnue
		}
	}
	r.poserOrigine(qui, somme)
}

// origineHAProxy : minuteur Tr (ms, -1 : pas de réponse), serveur choisi
// (« <NOSRV> » : aucun) et état de fin (première lettre : qui a coupé).
func origineHAProxy(r *Requete, tr, serveur, etat string) {
	sansServeur := strings.HasSuffix(serveur, "/<NOSRV>")
	coupe := byte('-')
	if etat != "" {
		coupe = etat[0] &^ 0x20 // majuscule : s (délai) et S (coupé) disent pareil
		if etat[0] == '-' {
			coupe = '-'
		}
	}
	ms, err := strconv.ParseFloat(tr, 64)
	passerelle := r.Code == 502 || r.Code == 503 || r.Code == 504
	switch {
	case !sansServeur && err == nil && ms >= 0:
		r.poserOrigine(protocole.OrigineApp, ms/1000)
	case passerelle && coupe == 'S': // aucun serveur debout, injoignable, ou trop long
		r.poserOrigine(protocole.OrigineMuette, r.Duree)
	case sansServeur || coupe == 'P' || coupe == 'L':
		r.poserOrigine(protocole.OrigineProxy, 0)
	}
}

// champsAmont : « app="0.012" entete="0.011" » à la fin d'une ligne de nginx
// (réglage conseillé) ; rend les morceaux qui restent.
func champsAmont(plus []jeton) (reste []jeton, a amont) {
	for i := 0; i < len(plus); i++ {
		t := plus[i].texte
		var vers *string
		switch {
		case plus[i].genre != ' ':
		case strings.HasPrefix(t, `app="`):
			vers, t = &a.temps, t[len(`app="`):]
		case strings.HasPrefix(t, `entete="`):
			vers, t = &a.entete, t[len(`entete="`):]
		}
		if vers == nil {
			reste = append(reste, plus[i])
			continue
		}
		// La liste peut avoir des espaces : jusqu'au guillemet de fin.
		for !strings.HasSuffix(t, `"`) && i+1 < len(plus) {
			i++
			t += " " + plus[i].texte
		}
		*vers, a.vu = strings.TrimSuffix(t, `"`), true
	}
	return reste, a
}
