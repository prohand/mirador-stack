// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Raison précise d'une alerte (SPEC § 224.9).
//
// Une sonde en échec disait « Sonde X en échec (-) » et renvoyait à la page
// Sondes pour savoir pourquoi. La raison (délai dépassé, code 503, contenu
// absent…) est déjà envoyée par le collecteur ou le serveur dans la série
// mirador_sonde_erreur{instance, sonde, erreur} : on la lit au moment du
// message et de l'affichage de la page de l'alerte.
//
// Coût : une requête instantanée sur une ou deux séries (index par
// étiquettes), seulement pour une alerte SondeEnEchec ou de processeur.

// RaisonAlerte : raison précise, ou vide (règle sans raison connue, pas
// de série, lecture en erreur).
func (l *Lecteur) RaisonAlerte(ctx context.Context, a *Alerte, t time.Time) string {
	if l == nil || a == nil {
		return ""
	}
	if regleProcesseur(a.Regle) {
		return l.raisonProcesseur(ctx, a.Etiquettes.Get("instance"), t)
	}
	if a.Regle != "SondeEnEchec" {
		return ""
	}
	sonde, inst := a.Etiquettes.Get("sonde"), a.Etiquettes.Get("instance")
	if sonde == "" {
		return ""
	}
	// La plus récente (plus petit lag) si l'erreur a changé. Lue sur 65 min
	// (SPEC § 244) : une sonde peut être réglée jusqu'à 1 h entre deux
	// essais ; avant, la raison manquait 5 min après l'essai raté.
	expr := `min by (erreur) (lag(mirador_sonde_erreur{instance=` + strconv.Quote(inst) + `, sonde=` + strconv.Quote(sonde) + `}[65m]))`
	es, err := l.Instant(ctx, expr, t)
	if err != nil {
		return ""
	}
	raison, age := "", -1.0
	for _, e := range es {
		if v := e.Etiquettes.Get("erreur"); v != "" && (age < 0 || e.Valeur < age) {
			raison, age = v, e.Valeur
		}
	}
	return raison
}

// Processeur pris par l'hébergeur (SPEC § 540). « CPU élevé » compte aussi
// ce temps (« steal ») : on accusait les programmes de la machine alors que
// c'est l'hyperviseur qui ne lui laisse pas le processeur.
const (
	exprProcesseurPris = `100 * avg by (instance) (rate(node_cpu_seconds_total{mode="steal"}[5m])) > 10`
	// raisonPrisMin : en dessous, le temps pris n'explique rien.
	raisonPrisMin = 5
)

// regleProcesseur : règles de processeur ou de charge, celles des modèles
// comme celles créées à la main (« CpuEleve », « LinuxCpuEleve »…).
func regleProcesseur(nom string) bool {
	nom = strings.ToLower(nom)
	for _, mot := range []string{"cpu", "chargeelevee", "loadaverage", "processeurpris"} {
		if strings.Contains(nom, mot) {
			return true
		}
	}
	return false
}

// raisonProcesseur : part prise par l'hébergeur et part de la machine
// elle-même (programmes et noyau) ; vide si l'hébergeur prend peu. Une
// lecture des compteurs de cette machine sur 5 min.
func (l *Lecteur) raisonProcesseur(ctx context.Context, inst string, t time.Time) string {
	if inst == "" {
		return ""
	}
	es, err := l.Instant(ctx, `100 * sum by (mode) (rate(node_cpu_seconds_total{instance=`+strconv.Quote(inst)+
		`, mode!~"idle|iowait"}[5m])) / scalar(count(rate(node_cpu_seconds_total{instance=`+strconv.Quote(inst)+`, mode="idle"}[5m])))`, t)
	if err != nil {
		return ""
	}
	var pris, machine float64
	for _, e := range es {
		if e.Etiquettes.Get("mode") == "steal" {
			pris = e.Valeur
		} else {
			machine += e.Valeur
		}
	}
	if !(pris >= raisonPrisMin) { // NaN écarté aussi
		return ""
	}
	return fmt.Sprintf("%.0f %% du processeur pris par l'hébergeur, %.0f %% utilisés par la machine", pris, machine)
}
