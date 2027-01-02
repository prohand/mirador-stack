// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/modeles"
	"mirador-stack/internal/server/notif"
)

// Noms de règles tapés à la main dans « Dépendances » (SPEC § 569). Avant, un
// nom mal tapé était accepté sans rien dire et la règle voulue ne comptait plus.

// motAucune : « aucune » vide la liste des règles d'onduleur (SPEC § 436).
const motAucune = "aucune"

// listeCourant : règles d'onduleur tapées ; « aucune », ou « none » dans
// l'interface en anglais, est gardé sous une seule forme (SPEC § 624).
func listeCourant(l []string) []string {
	if len(l) == 1 && (strings.EqualFold(l[0], motAucune) || strings.EqualFold(l[0], "none")) {
		return []string{motAucune}
	}
	return l
}

// verifierNomsRegles refuse un nom qui n'existe nulle part : ni en base, ni
// parmi celles que Mirador fournit. gardes : noms déjà enregistrés (une règle
// supprimée depuis ne bloque pas la page).
func (c *Console) verifierNomsRegles(ctx context.Context, noms, gardes []string) error {
	regles, err := alertes.ListerRegles(ctx, c.db)
	if err != nil {
		return err
	}
	// Les deux listes fournies aussi : quelques noms viennent d'anciennes règles.
	connus := append(notif.ReglagesDefaut().ReglesPanne, notif.ReglesCourantDefaut()...)
	for _, l := range [][]alertes.Regle{regles, alertes.ReglesMirador(), modeles.Regles()} {
		for _, r := range l {
			connus = append(connus, r.Nom)
		}
	}
	var errs []error
	for _, n := range noms {
		if n == motAucune || slices.Contains(connus, n) || slices.Contains(gardes, n) {
			continue
		}
		if p := nomProche(n, connus); p != "" {
			errs = append(errs, fmt.Errorf("règle inconnue : « %s ». Vouliez-vous dire « %s » ?", raccourcirTexte(n, 60), p))
		} else {
			errs = append(errs, fmt.Errorf("règle inconnue : « %s ». Les noms sont dans Alertes › Règles.", raccourcirTexte(n, 60)))
		}
	}
	return errors.Join(errs[:min(len(errs), 5)]...)
}

// reglesAbsentes : noms des listes sans règle en base (supprimée, ou jamais posée).
func reglesAbsentes(regles, noms []string) []string {
	var out []string
	for _, n := range noms {
		if n != motAucune && !slices.Contains(out, n) && !slices.Contains(regles, n) {
			out = append(out, n)
		}
	}
	return out
}

// nomProche : le nom connu qui ressemble le plus à n (3 lettres d'écart au
// plus, majuscules ignorées) ; vide si aucun.
func nomProche(n string, connus []string) string {
	mieux, ecart := "", 4
	if len(n) > 80 {
		return ""
	}
	for _, c := range connus {
		if e := ecartMots(strings.ToLower(n), strings.ToLower(c)); e < ecart {
			mieux, ecart = c, e
		}
	}
	return mieux
}

// ecartMots : lettres à changer, ajouter ou ôter pour passer de a à b.
func ecartMots(a, b string) int {
	x, y := []rune(a), []rune(b)
	ligne := make([]int, len(y)+1)
	for j := range ligne {
		ligne[j] = j
	}
	for i := 1; i <= len(x); i++ {
		diagonale := ligne[0]
		ligne[0] = i
		for j := 1; j <= len(y); j++ {
			cout := diagonale
			if x[i-1] != y[j-1] {
				cout++
			}
			diagonale = ligne[j]
			ligne[j] = min(cout, ligne[j]+1, ligne[j-1]+1)
		}
	}
	return ligne[len(y)]
}
