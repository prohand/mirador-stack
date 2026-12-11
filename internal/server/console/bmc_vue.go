// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"math"
	"sort"
	"strconv"
	"strings"
)

// Bloc « Matériel (carte de gestion) » de la fiche d'un équipement relevé
// par sa carte iDRAC, iLO… (SPEC § 199) : sous tension ou non, santé par
// partie, consommation, températures, ventilateurs, alimentations.
//
// Coût à l'ouverture : 2 requêtes instantanées (séries mirador_bmc_* et
// « up » de l'équipement), rien si l'équipement n'a pas de carte.

type vueMateriel struct {
	Lue          bool // dernière lecture réussie
	Allume       *bool
	Modele       string // fabricant et modèle
	Firmware     string
	Protocole    string
	Puissance    string // « 182 W »
	Parties      []capteurBmc
	Temperatures []capteurBmc
	Ventilateurs []capteurBmc
	Alims        []capteurBmc
	NbProblemes  int
}

type capteurBmc struct {
	Nom, Valeur  string
	Classe, Etat string
	tri          float64
}

var nomsPartiesBmc = map[string]string{"systeme": "Système", "processeurs": "Processeurs", "memoire": "Mémoire",
	"refroidissement": "Refroidissement", "disques": "Disques"}

// santeTexte : classe et texte d'une santé 0, 1, 2.
func santeTexte(v float64) (string, string) {
	switch {
	case v >= 2:
		return "erreur", "critique"
	case v >= 1:
		return "attention", "avertissement"
	}
	return "ok", "OK"
}

// materielDe : nil si l'équipement n'a pas de carte de gestion.
func (c *Console) materielDe(ctx context.Context, q *req, machine string) *vueMateriel {
	if c.lecteur == nil {
		return nil
	}
	sel := `instance=` + strconv.Quote(machine) + `, job="bmc"`
	ech, err := c.instant(ctx, `{__name__=~"mirador_bmc_.+", `+sel+`}`, q.t)
	if err != nil {
		return nil
	}
	up := c.parEtiquette(ctx, `up{`+sel+`}`, q.t, "instance")
	if len(ech) == 0 && len(up) == 0 {
		return nil
	}
	v := &vueMateriel{Lue: up[machine] >= 1}
	sante := map[string]map[string]float64{} // type → capteur → santé
	for _, e := range ech {
		if math.IsNaN(e.Valeur) {
			continue
		}
		et := e.Etiquettes
		switch et.Get("__name__") {
		case "mirador_bmc_info":
			v.Modele = strings.TrimSpace(et.Get("fabricant") + " " + et.Get("modele"))
			v.Firmware, v.Protocole = et.Get("firmware"), et.Get("protocole")
		case "mirador_bmc_allume":
			a := e.Valeur >= 1
			v.Allume = &a
		case "mirador_bmc_puissance_watts":
			v.Puissance = strconv.FormatFloat(math.Round(e.Valeur), 'f', 0, 64) + " W"
		case "mirador_bmc_sante":
			cl, tx := santeTexte(e.Valeur)
			p := et.Get("partie")
			nom := nomsPartiesBmc[p]
			if nom == "" {
				nom = p
			}
			v.Parties = append(v.Parties, capteurBmc{Nom: nom, Classe: cl, Etat: tx, tri: -e.Valeur})
		case "mirador_bmc_capteur_sante":
			t := et.Get("type")
			if sante[t] == nil {
				sante[t] = map[string]float64{}
			}
			sante[t][et.Get("capteur")] = e.Valeur
		case "mirador_bmc_temperature_celsius":
			v.Temperatures = append(v.Temperatures, capteurBmc{Nom: et.Get("capteur"),
				Valeur: strconv.FormatFloat(e.Valeur, 'f', 0, 64) + " °C", tri: e.Valeur})
		case "mirador_bmc_ventilateur":
			u := " tr/min"
			if et.Get("unite") == "pourcent" {
				u = " %"
			}
			v.Ventilateurs = append(v.Ventilateurs, capteurBmc{Nom: et.Get("capteur"),
				Valeur: strconv.FormatFloat(e.Valeur, 'f', 0, 64) + u})
		}
	}
	// Santé des capteurs ; alimentations : seulement une santé.
	appliquer := func(l []capteurBmc, typ string) []capteurBmc {
		vus := map[string]bool{}
		for i := range l {
			vus[l[i].Nom] = true
			if s, ok := sante[typ][l[i].Nom]; ok {
				l[i].Classe, l[i].Etat = santeTexte(s)
				if s >= 1 {
					v.NbProblemes++
				}
			}
		}
		for nom, s := range sante[typ] { // capteur sans valeur (ventilateur sans lecture)
			if !vus[nom] {
				cl, tx := santeTexte(s)
				l = append(l, capteurBmc{Nom: nom, Valeur: "—", Classe: cl, Etat: tx})
				if s >= 1 {
					v.NbProblemes++
				}
			}
		}
		sort.SliceStable(l, func(i, j int) bool { return l[i].Nom < l[j].Nom })
		return l
	}
	v.Temperatures = appliquer(v.Temperatures, "temperature")
	v.Ventilateurs = appliquer(v.Ventilateurs, "ventilateur")
	v.Alims = appliquer(nil, "alimentation")
	for _, p := range v.Parties {
		if p.tri <= -1 {
			v.NbProblemes++
		}
	}
	sort.SliceStable(v.Parties, func(i, j int) bool { return v.Parties[i].Nom < v.Parties[j].Nom })
	return v
}
