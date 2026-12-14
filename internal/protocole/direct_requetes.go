// SPDX-License-Identifier: GPL-3.0-or-later

package protocole

import (
	"net/url"
	"strconv"
	"strings"
)

// Page « Requêtes » du trafic web (SPEC § 219.16, demande du 14/12 : « voir
// toutes les requêtes en temps réel, avec filtre si besoin »).
//
// Pendant qu'elle regarde, le mode du direct porte « requetes » et l'en-tête
// EnteteDirectFiltre donne le filtre de la page. L'agent l'applique avant de
// choisir les lignes : toutes celles qui correspondent partent (200 par
// seconde au plus, échantillon au-delà), au lieu de 50 tirées au hasard
// parmi toutes. Les compteurs (sites, classements) ne changent pas : ils
// comptent toujours tout.
//
// Compatibilité : un ancien agent ignore « requetes » et l'en-tête du
// filtre (50 lignes au hasard, que le serveur filtre) ; un ancien serveur
// n'envoie ni l'un ni l'autre.
//
// Le filtre ne porte que sur ce que la ligne montre : adresse déjà masquée
// selon le réglage, chemin déjà nettoyé. Un filtre ne permet donc jamais de
// retrouver une adresse ou un chemin que le réglage cache.

const (
	// DirectModeRequetes : la page Requêtes regarde (avec « web »).
	DirectModeRequetes = "requetes"
	// EnteteDirectFiltre : filtre de la page Requêtes (forme d'une adresse :
	// « codes=err&site=… »), avec le mode « requetes ».
	EnteteDirectFiltre = "X-Mirador-Direct-Filtre"
	// DirectRequetesLignes : lignes par relevé au plus en mode « requetes ».
	DirectRequetesLignes = 200
	// TailleMaxDirectRequetes : relevé du mode « requetes » (200 lignes).
	TailleMaxDirectRequetes = 128 << 10
	// tailleMaxFiltre : longueur de l'en-tête du filtre.
	tailleMaxFiltre = 600
)

// LireModeRequetes : le mode demande les requêtes (page Requêtes).
func LireModeRequetes(v string) bool {
	for _, m := range strings.Split(v, ",") {
		if strings.TrimSpace(m) == DirectModeRequetes {
			return true
		}
	}
	return false
}

// FiltreDirect : filtre de la page Requêtes. Champ vide : pas de filtre.
type FiltreDirect struct {
	Site string
	// Code : « 2xx », « 3xx », « 4xx », « 5xx », « err » (4xx et 5xx) ou un
	// code exact (« 404 »).
	Code    string
	Methode string // exacte (GET, POST…)
	Chemin  string // le chemin contient ce texte (sans tenir compte des majuscules)
	// Client : adresse exacte, ou début d'adresse s'il finit par « . »,
	// « : » ou « * » (« 203.0.113. »).
	Client string
	// Logiciel : « navigateurs », « robots », « outils » ou une famille
	// exacte (« Firefox », « robot Googlebot »).
	Logiciel string
	LentMs   int // durée au moins égale (ms) ; 0 : pas de filtre
}

// Familles de logiciels du filtre.
const (
	LogicielsNavigateurs = "navigateurs"
	LogicielsRobots      = "robots"
	LogicielsOutils      = "outils"
)

// CodesFiltre : valeurs proposées pour le filtre des codes.
var CodesFiltre = []string{"2xx", "3xx", "4xx", "5xx", "err"}

// Vide : aucun filtre.
func (f FiltreDirect) Vide() bool { return f == FiltreDirect{} }

// Valeurs : le filtre sous forme d'adresse (clés de la page).
func (f FiltreDirect) Valeurs() url.Values {
	v := url.Values{}
	for _, c := range [][2]string{{"site", f.Site}, {"codes", f.Code}, {"methode", f.Methode}, {"chemin", f.Chemin},
		{"client", f.Client}, {"logiciel", f.Logiciel}} {
		if c[1] != "" {
			v.Set(c[0], c[1])
		}
	}
	if f.LentMs > 0 {
		v.Set("lent", strconv.Itoa(f.LentMs))
	}
	return v
}

// Texte : forme de l'en-tête (clés triées : deux filtres égaux ont le
// même texte).
func (f FiltreDirect) Texte() string { return f.Valeurs().Encode() }

// LireFiltreDirect : filtre d'après une adresse ou l'en-tête. Les valeurs
// impossibles sont ignorées (filtre plus large, jamais d'erreur) ; texte
// trop long : pas de filtre.
func LireFiltreDirect(v url.Values) FiltreDirect {
	val := func(cle string, n int) string { return texteBorne(v.Get(cle), n) }
	f := FiltreDirect{Site: val("site", DirectWebTexte), Methode: strings.ToUpper(val("methode", 16)),
		Chemin: val("chemin", DirectWebChemin), Client: val("client", DirectWebTexte), Logiciel: val("logiciel", DirectWebTexte)}
	if c := strings.ToLower(val("codes", 8)); c == "err" || (len(c) == 3 && c[1:] == "xx" && c[0] >= '1' && c[0] <= '5') {
		f.Code = c
	} else if n, err := strconv.Atoi(c); err == nil && n >= 100 && n <= 999 {
		f.Code = c
	}
	if n, err := strconv.Atoi(val("lent", 8)); err == nil && n > 0 && n <= 3_600_000 {
		f.LentMs = n
	}
	return f
}

// LireEnteteFiltre : filtre reçu dans l'en-tête EnteteDirectFiltre.
func LireEnteteFiltre(s string) FiltreDirect {
	if s == "" || len(s) > tailleMaxFiltre {
		return FiltreDirect{}
	}
	v, err := url.ParseQuery(s)
	if err != nil {
		return FiltreDirect{}
	}
	return LireFiltreDirect(v)
}

// Navigateur : famille de logiciel d'un navigateur (« Firefox mobile »).
func Navigateur(famille string) bool {
	nom, _, _ := strings.Cut(famille, " ")
	switch nom {
	case "Firefox", "Chrome", "Safari", "Edge", "Opera":
		return true
	}
	return false
}

// Accepte : la ligne passe le filtre.
func (f FiltreDirect) Accepte(l *DirectLigne) bool {
	if f.Site != "" && l.Site != f.Site {
		return false
	}
	if f.Methode != "" && l.Methode != f.Methode {
		return false
	}
	if f.Code != "" && !codeAccepte(f.Code, l.Code) {
		return false
	}
	if f.Chemin != "" && !strings.Contains(strings.ToLower(l.Chemin), strings.ToLower(f.Chemin)) {
		return false
	}
	if f.Client != "" {
		debut, etoile := strings.CutSuffix(f.Client, "*")
		if etoile || strings.HasSuffix(debut, ".") || strings.HasSuffix(debut, ":") {
			if !strings.HasPrefix(l.Client, debut) {
				return false
			}
		} else if l.Client != debut {
			return false
		}
	}
	if f.Logiciel != "" && !logicielAccepte(f.Logiciel, l.Logiciel) {
		return false
	}
	if f.LentMs > 0 && (l.Duree < 0 || l.Duree*1000 < float64(f.LentMs)) {
		return false
	}
	return true
}

func codeAccepte(f string, code int) bool {
	switch f {
	case "err":
		return code >= 400 && code <= 599
	case "1xx", "2xx", "3xx", "4xx", "5xx":
		return code/100 == int(f[0]-'0')
	}
	return strconv.Itoa(code) == f
}

func logicielAccepte(f, l string) bool {
	robot := strings.HasPrefix(l, "robot")
	switch f {
	case LogicielsNavigateurs:
		return Navigateur(l)
	case LogicielsRobots:
		return robot
	case LogicielsOutils:
		return !robot && !Navigateur(l) && l != "" && l != "-" && l != "autre"
	}
	return l == f
}
