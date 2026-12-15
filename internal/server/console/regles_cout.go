// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
)

// Coût des règles d'alerte (SPEC § 222) : mesure du VPS du 15/12, règles
// 2,2 % d'un cœur sans savoir lesquelles. Le moteur mesure déjà chaque
// évaluation ; la page Règles montre les plus coûteuses, pour viser les
// vraies règles lourdes au lieu de deviner. Rien de plus n'est calculé :
// lecture de l'état du moteur (déjà en mémoire).

// coutRegles : nombre de règles montrées dans le bloc.
const coutReglesMax = 10

// regleCouteuse : une ligne du bloc « Règles les plus coûteuses ».
type regleCouteuse struct {
	Nom      string
	Moyenne  string // temps moyen d'une évaluation (« 52 ms »)
	Rythme   string // rythme réel (« 1 min », « 5 min »)
	Allonge  bool   // rythme allongé d'office (fenêtre longue, SPEC § 222)
	Cout     string // part d'un cœur estimée (« 0,09 % »)
	Part     int    // part du coût de toutes les règles, en %
	parMinTs time.Duration
}

// blocCoutRegles : coût total estimé et règles les plus coûteuses.
type blocCoutRegles struct {
	Total  string // part d'un cœur, toutes règles (estimée)
	Lignes []regleCouteuse
}

// coutRegles : à partir de l'état du moteur. Coût d'une règle = temps moyen
// d'une évaluation × évaluations par minute (rythme réel) ; c'est du temps
// passé, proche du CPU. Les évaluations en plus (« Vérifier maintenant »,
// réveil après une panne) ne changent que la moyenne.
func coutRegles(l i18n.Langue, sante []alertes.SanteRegle, intervalles map[string]time.Duration) blocCoutRegles {
	var b blocCoutRegles
	var total time.Duration
	var lignes []regleCouteuse
	for _, s := range sante {
		if s.Evaluations == 0 || s.Intervalle <= 0 {
			continue
		}
		// En flottant : Evaluations est un uint64 (pas de conversion vers int64, gosec G115).
		moy := time.Duration(float64(s.TempsTotal) / float64(s.Evaluations))
		parMin := time.Duration(float64(moy) * float64(time.Minute) / float64(s.Intervalle))
		total += parMin
		lignes = append(lignes, regleCouteuse{Nom: s.Nom, Moyenne: i18n.Valeur(l, millisecondes(moy)),
			Rythme: i18n.Valeur(l, rythme(s.Intervalle)), Allonge: s.Intervalle > intervalles[s.Nom] && intervalles[s.Nom] > 0,
			Cout: i18n.Valeur(l, pctCoeur(parMin)), parMinTs: parMin})
	}
	if total <= 0 {
		return b
	}
	sort.Slice(lignes, func(i, j int) bool {
		if lignes[i].parMinTs != lignes[j].parMinTs {
			return lignes[i].parMinTs > lignes[j].parMinTs
		}
		return lignes[i].Nom < lignes[j].Nom
	})
	if len(lignes) > coutReglesMax {
		lignes = lignes[:coutReglesMax]
	}
	for i := range lignes {
		lignes[i].Part = int(100 * lignes[i].parMinTs / total) // arrondi vers le bas
	}
	b.Total, b.Lignes = i18n.Valeur(l, pctCoeur(total)), lignes
	return b
}

// pctCoeur : temps de calcul par minute → part d'un cœur (« 0,37 % »).
func pctCoeur(parMinute time.Duration) string {
	p := 100 * parMinute.Seconds() / 60
	if p > 0 && p < 0.005 {
		return "< 0,01 %"
	}
	dec := 2
	if p >= 10 {
		dec = 1
	}
	return strings.Replace(strconv.FormatFloat(p, 'f', dec, 64), ".", ",", 1) + " %"
}

// millisecondes : « 52 ms », « 0,4 ms », « 1,2 s ».
func millisecondes(d time.Duration) string {
	ms := float64(d) / float64(time.Millisecond)
	switch {
	case ms >= 1000:
		return strings.Replace(strconv.FormatFloat(ms/1000, 'f', 1, 64), ".", ",", 1) + " s"
	case ms >= 10:
		return strconv.Itoa(int(ms+0.5)) + " ms"
	default:
		return strings.Replace(strconv.FormatFloat(ms, 'f', 1, 64), ".", ",", 1) + " ms"
	}
}

// rythme : « 30 s », « 1 min », « 2 min 30 s ».
func rythme(d time.Duration) string {
	switch {
	case d < time.Minute:
		return strconv.Itoa(int(d.Seconds())) + " s"
	case d%time.Minute == 0:
		return strconv.Itoa(int(d.Minutes())) + " min"
	default:
		return fmt.Sprintf("%d min %02d s", int(d.Minutes()), int(d.Seconds())%60)
	}
}
