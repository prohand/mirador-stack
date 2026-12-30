// SPDX-License-Identifier: GPL-3.0-or-later

package i18n

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Message : texte venu du code (message de retour, erreur, libellé calculé)
// dans la langue demandée. D'abord la traduction exacte ; sinon, un modèle
// du catalogue avec des valeurs (« %d règle(s) importée(s) », « fuseau %q
// inconnu ») : les valeurs sont reprises telles quelles dans la phrase
// anglaise. Rien ne correspond : le texte reste en français.
//
// Coût : les modèles (clés qui contiennent un %) sont compilés une fois,
// rangés par leurs deux premières lettres ; un message n'en essaie que
// quelques-uns.
func Message(l Langue, s string) string {
	v := message(l, s, 0)
	if v == s && l == EN && strings.Contains(s, "mirador") {
		// Texte enregistré avant la majuscule (SPEC § 551) : ancienne alerte,
		// ancien événement, agent pas encore à jour.
		if n := nomAvecMajuscule(s); n != s {
			if w := message(l, n, 0); w != n {
				return w
			}
		}
	}
	return v
}

// nomAvecMajuscule : « mirador » écrit seul, comme un nom, prend sa majuscule ;
// mirador-agent, mirador_metrique ou une adresse ne changent pas.
func nomAvecMajuscule(s string) string {
	return nomSeul.ReplaceAllString(s, "${1}Mirador${2}")
}

var nomSeul = regexp.MustCompile(`(^|[\s («“’'])mirador($|[\s,;:!?)»”]|\.(?:$|\s))`)

// longueurMaxModele : au-delà, un texte n'est plus comparé aux modèles. Le
// plus long message de mirador (résumé d'alerte) fait 2 Kio au plus.
const longueurMaxModele = 4096

// message : profondeur limitée (une valeur d'un modèle peut être elle-même
// un message connu : « sauvegarde : %w » → l'erreur qui suit est traduite
// aussi).
func message(l Langue, s string, profondeur int) string {
	if l != EN || s == "" {
		return s
	}
	if v, ok := catalogue()[s]; ok {
		return v
	}
	// Texte très long : ce n'est pas une phrase du catalogue, et les essais
	// coûtent le carré de sa longueur (SPEC § 305).
	if profondeur > 2 || len(s) > longueurMaxModele {
		return s
	}
	ms := modelesCompiles()
	for _, m := range ms.par[debut(s)] {
		if v, ok := m.appliquer(s, profondeur); ok {
			return v
		}
	}
	for _, m := range ms.fin[fin(s)] {
		if v, ok := m.appliquer(s, profondeur); ok {
			return v
		}
	}
	for _, m := range ms.autres {
		if v, ok := m.appliquer(s, profondeur); ok {
			return v
		}
	}
	return s
}

type modele struct {
	fr   string // clé française (ordre des essais)
	fixe int    // longueur du texte fixe : le modèle le plus précis d'abord
	// morceaux : texte fixe avant, entre et après les valeurs (un de plus
	// que de valeurs). Pas d'expression régulière : 1 500 modèles compilés
	// prenaient 5,5 Mio ; ces morceaux, quelques centaines de Ko.
	morceaux []string
	types    []byte // verbe de chaque valeur : d, f ou s
	en       string
}

type modeles struct {
	par    map[string][]modele
	fin    map[string][]modele // commencent par une valeur : rangés par la fin
	autres []modele            // commencent et finissent par une valeur
}

var (
	unModele   sync.Once
	lesModeles modeles
)

// reVerbe : %d, %s, %q, %v, %.1f, %5.2f, %x… (pas %%). Pas de drapeau
// « espace » : « 90 % des » est du texte, pas un verbe.
var reVerbe = regexp.MustCompile(`%(?:\[\d+\])?[-+#0]*\d*(?:\.\d+)?[dsqvfgxXcw]`)

func modelesCompiles() modeles {
	unModele.Do(func() {
		lesModeles.par = map[string][]modele{}
		lesModeles.fin = map[string][]modele{}
		for fr, en := range catalogue() {
			if !strings.Contains(fr, "%") || strings.Count(fr, "%") == 2*strings.Count(fr, "%%") {
				continue
			}
			m, ok := compiler(fr, en)
			if !ok {
				continue
			}
			if d := debut(fr); d != "" && !strings.HasPrefix(fr, "%") {
				lesModeles.par[d] = append(lesModeles.par[d], m)
			} else if f := fin(fr); f != "" && !reFinVerbe.MatchString(fr) {
				lesModeles.fin[f] = append(lesModeles.fin[f], m)
			} else {
				lesModeles.autres = append(lesModeles.autres, m)
			}
		}
		// Ordre fixe : le modèle qui a le plus de texte fixe passe avant
		// (« Sonde %s injoignable depuis %s » avant « Sonde %s ») ; à
		// égalité, l'ordre des clés. Sans cela, l'ordre d'une table Go
		// changerait la traduction d'un démarrage à l'autre.
		trier := func(ms []modele) {
			sort.Slice(ms, func(i, j int) bool {
				if ms[i].fixe != ms[j].fixe {
					return ms[i].fixe > ms[j].fixe
				}
				return ms[i].fr < ms[j].fr
			})
		}
		for _, ms := range lesModeles.par {
			trier(ms)
		}
		for _, ms := range lesModeles.fin {
			trier(ms)
		}
		trier(lesModeles.autres)
	})
	return lesModeles
}

// compiler : « %d règle(s) de %s » → morceaux ["", " règle(s) de ", ""],
// valeurs d et s.
func compiler(fr, en string) (modele, bool) {
	var morceaux []string
	var types []byte
	reste := fr
	for {
		loc := reVerbe.FindStringIndex(reste)
		if loc == nil {
			morceaux = append(morceaux, strings.ReplaceAll(reste, "%%", "%"))
			break
		}
		morceaux = append(morceaux, strings.ReplaceAll(reste[:loc[0]], "%%", "%"))
		switch reste[loc[1]-1] {
		case 'd', 'x', 'X':
			types = append(types, 'd')
		case 'f', 'g':
			types = append(types, 'f')
		default:
			types = append(types, 's')
		}
		reste = reste[loc[1]:]
	}
	fixe := 0
	for _, m := range morceaux {
		fixe += len(m)
	}
	// Phrase anglaise prête : les valeurs arrivent en texte, %d et %f
	// deviennent %s (%q reste : remis entre guillemets ; %[2]d → %[2]s).
	en = reVerbe.ReplaceAllStringFunc(en, func(v string) string {
		if strings.HasSuffix(v, "q") {
			return v
		}
		if strings.HasPrefix(v, "%[") {
			return v[:strings.Index(v, "]")+1] + "s"
		}
		return "%s"
	})
	return modele{fr: fr, fixe: fixe, morceaux: morceaux, types: types, en: en}, true
}

// valeurs : le texte suit-il le modèle ? Rend les valeurs trouvées. Une
// valeur %s prend le moins de texte possible (comme (.+?)), avec retour en
// arrière si la suite ne colle pas ; %d : chiffres (ou hexadécimal), signe
// permis ; %f : chiffres avec virgule ou point.
func (m modele) valeurs(s string) ([]string, bool) {
	// Tri rapide avant le détail : début, fin, puis chaque morceau fixe
	// présent quelque part (la plupart des modèles s'arrêtent là).
	if !strings.HasPrefix(s, m.morceaux[0]) || !strings.HasSuffix(s, m.morceaux[len(m.morceaux)-1]) {
		return nil, false
	}
	for _, f := range m.morceaux[1 : len(m.morceaux)-1] {
		if !strings.Contains(s, f) {
			return nil, false
		}
	}
	vals := make([]string, len(m.types))
	reste := s[len(m.morceaux[0]):]
	r := recherche{vals: vals, total: len(reste)}
	if len(reste) > seuilMemo {
		r.echecs = make([]bool, len(m.types)*(len(reste)+1))
	}
	if m.suite(reste, 0, &r) {
		return vals, true
	}
	return nil, false
}

// seuilMemo : au-delà de cette longueur, les échecs déjà vus sont retenus
// (SPEC § 181 (revue du 10/12) : sans cela, le retour en arrière coûtait
// environ n⁴ : 18 ms pour 1,4 Ko, 296 ms pour 2,9 Ko). En dessous, rien
// n'est alloué : les textes courts vont aussi vite qu'avant.
const seuilMemo = 64

// recherche : état d'une comparaison texte / modèle.
type recherche struct {
	vals  []string
	total int // longueur du texte après le premier morceau fixe
	// echecs[i*(total+1)+len(s)] : la valeur i ne colle pas avec ce reste
	// du texte. Le reste est toujours une fin du texte : sa longueur suffit
	// à le reconnaître. nil : pas de mémoire (texte court).
	echecs []bool
}

// suite : à partir de la valeur i, le reste du texte colle-t-il ?
// Résultat identique avec ou sans mémoire : un échec déjà vu pour (i, reste)
// est simplement rendu sans refaire les essais.
func (m modele) suite(s string, i int, r *recherche) bool {
	if i == len(m.types) {
		return s == ""
	}
	k := i*(r.total+1) + len(s)
	if r.echecs != nil && r.echecs[k] {
		return false
	}
	if m.essayer(s, i, r) {
		return true
	}
	if r.echecs != nil {
		r.echecs[k] = true
	}
	return false
}

// essayer : essais du plus court au plus long ; chaque fin possible de la
// valeur est une position où commence le morceau suivant.
func (m modele) essayer(s string, i int, r *recherche) bool {
	apres := m.morceaux[i+1]
	for fin := 1; fin <= len(s); fin++ {
		if m.types[i] == 's' && apres != "" {
			// Texte libre : saut direct à la prochaine place du morceau
			// suivant (mêmes positions que l'essai un par un, en moins cher).
			j := strings.Index(s[fin:], apres)
			if j < 0 {
				return false
			}
			fin += j
		}
		v := s[:fin]
		if !valeurPermise(m.types[i], v) {
			if m.types[i] != 's' {
				return false // un nombre ne redevient pas valable en s'allongeant
			}
			continue
		}
		if !strings.HasPrefix(s[fin:], apres) {
			continue
		}
		if m.suite(s[fin+len(apres):], i+1, r) {
			r.vals[i] = v
			return true
		}
	}
	return false
}

// valeurPermise : v peut-il être (le début d') une valeur de ce type ?
func valeurPermise(t byte, v string) bool {
	switch t {
	case 'd':
		for k, r := range v {
			if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f' || r >= 'A' && r <= 'F' || r == '-' && k == 0) {
				return false
			}
		}
		return v != "-"
	case 'f':
		point := false
		for k, r := range v {
			switch {
			case r >= '0' && r <= '9':
			case r == '-' && k == 0:
			case (r == '.' || r == ',') && !point && k > 0:
				point = true
			default:
				return false
			}
		}
		return v != "-"
	}
	return true
}

// appliquer : valeurs du texte français remises dans la phrase anglaise.
// Les valeurs sont données comme du texte (déjà mises en forme), les %d et
// %f de la phrase anglaise deviennent donc %s.
func (m modele) appliquer(s string, profondeur int) (string, bool) {
	p, ok := m.valeurs(s)
	if !ok {
		return "", false
	}
	args := make([]any, 0, len(p))
	for i, v := range p {
		if strings.HasPrefix(v, "\"") {
			if u, err := strconv.Unquote(v); err == nil {
				args = append(args, u)
				continue
			}
		}
		switch m.types[i] {
		case 'f':
			v = Valeur(EN, v)
		case 's':
			// Seulement la valeur : la phrase anglaise est déjà écrite, et un
			// nom ne change pas (n° 67 de la revue du 25/12).
			if t := message(EN, v, profondeur+1); t != v {
				v = t
			} else {
				v = valeurDeMessage(v, m.morceaux[i+1])
			}
		}
		args = append(args, v)
	}
	return fmt.Sprintf(m.en, args...), true
}

// debut : deux premières lettres (clé de rangement des modèles).
func debut(s string) string {
	r := []rune(s)
	if len(r) < 2 {
		return string(r)
	}
	return string(r[:2])
}

// fin : deux dernières lettres (rangement des modèles qui commencent par une
// valeur).
func fin(s string) string {
	r := []rune(s)
	if len(r) < 2 {
		return string(r)
	}
	return string(r[len(r)-2:])
}

// reFinVerbe : la clé finit par une valeur (ou par un « % » collé à ses
// deux dernières lettres) : pas rangée par la fin.
var reFinVerbe = regexp.MustCompile(`%(?:\[\d+\])?[-+#0]*\d*(?:\.\d+)?[dsqvfgxXcw]$|%.?.?$`)
