// SPDX-License-Identifier: GPL-3.0-or-later

package snmp

import (
	"errors"
	"math/big"
	"strings"

	"github.com/gosnmp/gosnmp"

	"mirador-stack/internal/agent/metrics"
)

// Onduleur avec sa carte réseau (SPEC § 437), préréglage « onduleur ».
//
// Deux formats lus dans le même relevé, rendus sous les mêmes noms
// (mirador_onduleur_…) :
//   - la norme RFC 1628 (UPS-MIB), comprise par la plupart des cartes ;
//   - celui d'APC (PowerNet-MIB) : ces cartes ne suivent la norme que selon
//     leur version. S'il répond, il passe devant, la norme bouche les trous.
//
// Une valeur absente ou impossible (négative, plus de 200 %) n'est pas
// envoyée : mieux vaut rien qu'un faux zéro.

const (
	rfc1628 = "1.3.6.1.2.1.33.1."
	apc     = "1.3.6.1.4.1.318.1.1.1."
	// maxLignesOnduleur : phases et alarmes lues au plus par table.
	maxLignesOnduleur = 24
)

// Source du courant (upsOutputSource de la RFC 1628).
const (
	sourceAutre    = 1
	sourceAucune   = 2 // sortie coupée
	sourceSecteur  = 3
	sourceDetour   = 4 // « bypass » : le courant passe, sans protection
	sourceBatterie = 5
	sourceHausse   = 6 // secteur trop bas, relevé
	sourceBaisse   = 7 // secteur trop haut, abaissé
)

// sourcesAPC : upsBasicOutputStatus → source de la norme. Absent : autre.
var sourcesAPC = map[int]float64{
	2: sourceSecteur, 3: sourceBatterie, 4: sourceHausse, 5: sourceAucune, 6: sourceDetour, 7: sourceAucune, 9: sourceDetour,
	10: sourceDetour, 11: sourceAucune, 12: sourceBaisse, 13: sourceSecteur, 14: sourceSecteur, 15: sourceSecteur, 16: sourceDetour,
	17: sourceDetour, 19: sourceSecteur, 20: sourceSecteur, 21: sourceSecteur, 22: sourceSecteur, 24: sourceSecteur, 25: sourceSecteur, 28: sourceSecteur,
}

// alarmesOnduleur : alarmes connues de la norme (upsWellKnownAlarms) qui
// demandent quelqu'un. Les autres (sur batterie, essai en cours…) se lisent
// déjà ailleurs.
var alarmesOnduleur = map[string]string{
	"1": "batterie à changer", "5": "température", "7": "sortie", "8": "surcharge", "13": "chargeur",
	"16": "ventilateur", "17": "fusible", "18": "panne", "19": "essai raté",
}

var oidsOnduleur = []string{
	rfc1628 + "1.1.0", rfc1628 + "1.2.0", // marque, modèle
	rfc1628 + "2.1.0", rfc1628 + "2.2.0", rfc1628 + "2.3.0", rfc1628 + "2.4.0", rfc1628 + "2.7.0", // état, s sur batterie, min restantes, %, °C
	rfc1628 + "4.1.0", rfc1628 + "9.6.0", // source, watts au plus
	apc + "1.1.1.0", apc + "2.1.1.0", apc + "2.1.2.0", // modèle, état de la batterie, temps sur batterie
	apc + "2.2.1.0", apc + "2.2.2.0", apc + "2.2.3.0", apc + "2.2.4.0", apc + "2.3.1.0", // %, °C, autonomie, à changer, % au dixième
	apc + "3.2.1.0", apc + "4.1.1.0", apc + "4.2.1.0", // volts en entrée, état, volts en sortie
	apc + "4.2.3.0", apc + "4.2.8.0", apc + "4.3.3.0", // charge %, watts, charge au dixième
}

// releveOnduleur : préréglage « onduleur ».
func releveOnduleur(src Source, b *metrics.Batch) error {
	vals := map[string]gosnmp.SnmpPDU{}
	for i := 0; i < len(oidsOnduleur); i += maxOIDParGet {
		vars, err := lireScalaires(src, oidsOnduleur[i:min(i+maxOIDParGet, len(oidsOnduleur))])
		if err != nil {
			return err
		}
		for _, p := range vars {
			vals[strings.TrimPrefix(p.Name, ".")] = p
		}
	}
	// n : valeur × facteur entre 0 et maxi ; -1 : absente ou impossible. Un
	// temps « TimeTicks » (APC) est en centièmes de seconde.
	n := func(oid string, facteur, maxi float64) float64 {
		p, ok := vals[oid]
		if !ok {
			return -1
		}
		v, ok := entierSNMP(p)
		if p.Type == gosnmp.TimeTicks {
			v /= 100
		}
		if v *= facteur; !ok || v < 0 || v > maxi {
			return -1
		}
		return v
	}
	premier := func(vs ...float64) float64 {
		for _, v := range vs {
			if v >= 0 {
				return v
			}
		}
		return -1
	}
	const semaine = 7 * 86400

	source := n(rfc1628+"4.1.0", 1, 7)
	if v := n(apc+"4.1.1.0", 1, 1000); v >= 0 {
		if s := sourcesAPC[int(v)]; s != 0 {
			source = s
		} else if source < 1 {
			source = sourceAutre
		}
	}
	if source < 1 {
		return errors.New("ni la norme RFC 1628 ni le format APC ne répondent (carte sans SNMP, vue de l'utilisateur SNMP, ou pas un onduleur)")
	}
	b.Add("mirador_onduleur_source", source)

	marque, modele := texte(vals[rfc1628+"1.1.0"].Value), texte(vals[rfc1628+"1.2.0"].Value)
	if m := texte(vals[apc+"1.1.1.0"].Value); m != "" {
		marque, modele = "APC", m
	}
	if marque != "" || modele != "" {
		b.Add("mirador_onduleur_info", 1, metrics.L("marque", marque), metrics.L("modele", modele))
	}

	entree, _ := phases(src, rfc1628+"3.3.1.3", 1000)
	sortie, _ := phases(src, rfc1628+"4.4.1.2", 1000)
	_, watts := phases(src, rfc1628+"4.4.1.4", 1e6)
	charge, _ := phases(src, rfc1628+"4.4.1.5", 200) // la phase la plus chargée

	autonomie := premier(n(apc+"2.2.3.0", 1, semaine), n(rfc1628+"2.3.0", 60, semaine))
	if autonomie == 0 && source != sourceBatterie {
		autonomie = -1 // des cartes répondent 0 quand elles ne savent pas
	}
	// État de la batterie, comme la norme : 2 normale, 3 faible, 4 vide. Le 4
	// d'APC veut dire « en défaut » : rendu par une alarme.
	etat := premier(n(apc+"2.1.1.0", 1, 3), n(rfc1628+"2.1.0", 1, 4))
	for _, x := range []struct {
		nom string
		v   float64
	}{
		{"batterie_etat", etat},
		{"batterie_pct", premier(n(apc+"2.3.1.0", 0.1, 100), n(apc+"2.2.1.0", 1, 100), n(rfc1628+"2.4.0", 1, 100))},
		{"batterie_celsius", premier(n(apc+"2.2.2.0", 1, 150), n(rfc1628+"2.7.0", 1, 150))},
		{"autonomie_secondes", autonomie},
		{"sur_batterie_secondes", premier(n(apc+"2.1.2.0", 1, semaine), n(rfc1628+"2.2.0", 1, semaine))},
		{"charge_pct", premier(n(apc+"4.3.3.0", 0.1, 200), n(apc+"4.2.3.0", 1, 200), charge)},
		{"watts", premier(n(apc+"4.2.8.0", 1, 1e6), watts)},
		{"watts_max", premier(n(rfc1628+"9.6.0", 1, 1e6))},
		{"entree_volts", premier(n(apc+"3.2.1.0", 1, 1000), entree)},
		{"sortie_volts", premier(n(apc+"4.2.1.0", 1, 1000), sortie)},
	} {
		if x.v < 0 || x.nom == "watts_max" && x.v == 0 {
			continue
		}
		b.Add("mirador_onduleur_"+x.nom, x.v)
	}

	alarmes := map[string]bool{}
	if n(apc+"2.2.4.0", 1, 10) == 2 || n(apc+"2.1.1.0", 1, 10) == 4 {
		alarmes[alarmesOnduleur["1"]] = true
	}
	// La norme ne liste que les alarmes en cours ; l'alarme est un OID.
	l, _ := marcherBorne(src, rfc1628+"6.2.1.2", maxLignesOnduleur)
	for _, p := range l {
		if s, ok := p.Value.(string); ok && p.Type == gosnmp.ObjectIdentifier {
			num, connue := strings.CutPrefix(strings.TrimPrefix(s, "."), rfc1628+"6.3.")
			if nom := alarmesOnduleur[num]; connue && nom != "" {
				alarmes[nom] = true
			}
		}
	}
	for nom := range alarmes {
		b.Add("mirador_onduleur_alarme", 1, metrics.L("alarme", nom))
	}
	return nil
}

// phases : la plus grande valeur d'une colonne (une ligne par phase), et la
// somme ; -1 : rien de lisible.
func phases(src Source, colonne string, maxi float64) (grande, somme float64) {
	l, _ := marcherBorne(src, colonne, maxLignesOnduleur)
	grande, somme = -1, -1
	for _, p := range l {
		if v, ok := entierSNMP(p); ok && v >= 0 && v <= maxi {
			grande, somme = max(grande, v), max(somme, 0)+v
		}
	}
	return grande, somme
}

// entierSNMP : valeur d'un nombre entier SNMP.
func entierSNMP(p gosnmp.SnmpPDU) (float64, bool) {
	switch p.Type {
	case gosnmp.Integer, gosnmp.Counter32, gosnmp.Gauge32, gosnmp.TimeTicks, gosnmp.Counter64, gosnmp.Uinteger32:
		v, _ := new(big.Float).SetInt(gosnmp.ToBigInt(p.Value)).Float64()
		return v, true
	}
	return 0, false
}
