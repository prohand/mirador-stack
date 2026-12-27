// SPDX-License-Identifier: GPL-3.0-or-later

package servicesmetier

import (
	"context"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/server/alertes"
	essais "mirador-stack/internal/sondes"
)

// Lecture des mesures des applications (SPEC § 307).
//
// Avant : une requête sur tout le parc, limitée à 2 000 séries. Une seule
// machine qui en envoyait trop la faisait échouer, et l'échec passait pour
// « rien reçu ». Maintenant :
//   - seuls les conteneurs et les sondes des applications sont demandés ;
//   - les sondes sont lues collecteur par collecteur : l'un ne peut pas faire
//     échouer la lecture d'un autre, ni répondre à sa place ;
//   - un échec est dit (illisible) et ne change pas l'état d'avant.

// mesures : valeurs lues, par élément (« machine/conteneur » ou sonde).
type mesures struct {
	marche, sain, succes, duree, lente map[string]float64
	illisible                          map[Composant]bool // clé : sorte et nom seuls
}

type lecteurMesures struct {
	ctx context.Context
	l   Lecteur
	t   time.Time
}

// noter lit expr et range la plus haute valeur de chaque élément (toutes
// sont ≥ 0) ; cle vide : série écartée. Faux : lecture en échec.
func (x lecteurMesures) noter(out map[string]float64, expr string, cle func(alertes.Echantillon) string) bool {
	ech, err := x.l.InstantParc(x.ctx, expr, x.t)
	if err != nil {
		return false
	}
	for _, e := range ech {
		if math.IsNaN(e.Valeur) {
			continue
		}
		if k := cle(e); k != "" {
			out[k] = max(e.Valeur, out[k])
		}
	}
	return true
}

// octetsFiltre : noms d'un même filtre, bien sous alertes.TailleMaxExpr (une
// expression les répète deux fois).
const octetsFiltre = 1200

// paquets : noms (triés, sans double) en filtres « a|b|c » de taille bornée,
// avec les noms de chacun.
func paquets(noms []string) (filtres []string, contenu [][]string) {
	noms = slices.Clone(noms)
	slices.Sort(noms)
	noms = slices.Compact(noms)
	var b strings.Builder
	debut := 0
	for i, n := range noms {
		q := regexp.QuoteMeta(n)
		if b.Len() > 0 && b.Len()+len(q) > octetsFiltre {
			filtres, contenu = append(filtres, strconv.Quote(b.String())), append(contenu, noms[debut:i])
			b.Reset()
			debut = i
		}
		if b.Len() > 0 {
			b.WriteByte('|')
		}
		b.WriteString(q)
	}
	if b.Len() > 0 {
		filtres, contenu = append(filtres, strconv.Quote(b.String())), append(contenu, noms[debut:])
	}
	return filtres, contenu
}

func lireMesures(ctx context.Context, l Lecteur, sondes []essais.Sonde, services []Service, t time.Time) mesures {
	m := mesures{marche: map[string]float64{}, sain: map[string]float64{}, succes: map[string]float64{},
		duree: map[string]float64{}, lente: map[string]float64{}, illisible: map[Composant]bool{}}
	if l == nil {
		return m
	}
	x := lecteurMesures{ctx, l, t}
	conteneurs, demandees := map[string][]string{}, map[string]bool{} // machine → conteneurs ; sondes
	for _, s := range services {
		for _, c := range s.Composants {
			switch c.Sorte {
			case Conteneur:
				if machine, nom, ok := strings.Cut(c.Nom, "/"); ok {
					conteneurs[machine] = append(conteneurs[machine], nom)
				}
			case Sonde:
				demandees[c.Nom] = true
			}
		}
	}
	x.conteneurs(&m, conteneurs)
	x.sondes(&m, sondes, demandees)
	return m
}

func (x lecteurMesures) conteneurs(m *mesures, demandes map[string][]string) {
	parCt := func(e alertes.Echantillon) string {
		return e.Etiquettes.Get("instance") + "/" + e.Etiquettes.Get("name")
	}
	for machine, noms := range demandes {
		filtres, contenu := paquets(noms)
		for i, f := range filtres {
			filtre := `instance=` + strconv.Quote(machine) + `, name=~` + f
			lire := func(out map[string]float64, expr string) bool {
				return x.noter(out, `max by (instance, name) (`+expr+`)`, parCt)
			}
			ok := lire(m.marche, alertes.ExprConteneurs(filtre)) // état le plus récent (SPEC § 464)
			if ok = lire(m.sain, `node_docker_container_healthy{`+filtre+`}`) && ok; !ok {
				for _, n := range contenu[i] {
					m.illisible[Composant{Sorte: Conteneur, Nom: machine + "/" + n}] = true
				}
			}
		}
	}
}

// instanceServeur : étiquette « instance » des sondes faites par le serveur
// (server.InstanceServeur, répétée ici : pas d'import circulaire).
const instanceServeur = "mirador-server"

func (x lecteurMesures) sondes(m *mesures, reglees []essais.Sonde, demandees map[string]bool) {
	connues := map[string]alertes.SondeConnue{}
	parCollecteur := map[string][]string{} // "" : sonde pas dans la liste, lue partout
	vues := map[string]bool{}
	for _, s := range reglees {
		if !demandees[s.Nom] {
			continue
		}
		vues[s.Nom] = true
		if s.Pause {
			continue // rien à lire
		}
		inst := s.Depuis
		if inst == essais.ServeurLocal {
			inst = instanceServeur
		}
		connues[s.Nom] = alertes.SondeConnue{Type: s.Type, Cible: s.Cible} // qui la fait : dans le filtre (instance)
		parCollecteur[inst] = append(parCollecteur[inst], s.Nom)
	}
	for nom := range demandees {
		if !vues[nom] {
			parCollecteur[""] = append(parCollecteur[""], nom)
		}
	}
	parSonde := func(e alertes.Echantillon) string {
		nom := e.Etiquettes.Get("sonde")
		if s, ok := connues[nom]; ok && !s.Memes(e.Etiquettes) {
			return "" // série d'avant un changement de la sonde
		}
		return nom
	}
	// Valeur des 5 dernières minutes d'abord ; sinon la dernière des 65 min
	// (sonde réglée à plus de 5 min entre deux essais, SPEC § 244).
	expr := func(metrique, filtre string) string {
		const par = `max by (sonde, instance, type, cible) (`
		return par + metrique + `{` + filtre + `}) or ` + par + `last_over_time(` + metrique + `{` + filtre + `}[65m]))`
	}
	lire := func(filtre string, cle func(alertes.Echantillon) string) bool {
		if !x.noter(m.succes, expr("mirador_sonde_succes", filtre), cle) {
			return false
		}
		_ = x.noter(m.duree, expr("mirador_sonde_duree_secondes", filtre), cle)
		_ = x.noter(m.lente, expr("mirador_sonde_lente", filtre), cle)
		return true
	}
	var absentes []string // lues sans erreur, mais rien de leur collecteur
	for inst, noms := range parCollecteur {
		filtres, contenu := paquets(noms)
		for i, f := range filtres {
			filtre := `sonde=~` + f
			if inst != "" {
				filtre = `instance=` + strconv.Quote(inst) + `, ` + filtre
			}
			lue := lire(filtre, parSonde)
			for _, n := range contenu[i] {
				if !lue {
					m.illisible[Composant{Sorte: Sonde, Nom: n}] = true
				} else if inst != "" && !hasKey(m.succes, n) {
					absentes = append(absentes, n)
				}
			}
		}
	}
	// Sonde confiée à un autre collecteur : ses essais d'avant comptent
	// jusqu'au premier du nouveau (65 min au plus). Seulement s'ils portent
	// exactement le type et la cible de la sonde.
	filtres, _ := paquets(absentes)
	for _, f := range filtres {
		lire(`sonde=~`+f, func(e alertes.Echantillon) string {
			nom := e.Etiquettes.Get("sonde")
			if s := connues[nom]; e.Etiquettes.Get("type") != s.Type || e.Etiquettes.Get("cible") != s.Cible {
				return ""
			}
			return nom
		})
	}
}
