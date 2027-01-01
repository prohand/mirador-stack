// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"errors"
	"time"
)

// Durée d'un blocage confirmé (SPEC § 326) : au choix, ou « auto », plus
// longue quand l'adresse ou la plage revient après un premier blocage.
const (
	unJour = 24 * time.Hour
	// toujoursBlocage : fin d'un blocage sans fin (31/12/9999), lue comme une
	// date normale par un serveur plus ancien.
	toujoursBlocage = 253402214400
	maxPassees      = 1000
	oubliPassee     = 90 * unJour // sans nouveau blocage : repart de zéro
)

// dureesAuto : 1er blocage, 2e, puis les suivants.
var dureesAuto = []time.Duration{7 * unJour, 30 * unJour, 90 * unJour}

var dureesBlocage = map[string]time.Duration{"1": unJour, "7": 7 * unJour, "30": 30 * unJour}

// PasseeBlocage : combien de fois une adresse ou une plage a été bloquée.
type PasseeBlocage struct {
	N   int   `json:"n"`
	Fin int64 `json:"fin"` // fin du dernier blocage
}

// finBlocage : fin du blocage pour ce choix ; deja : blocages d'avant.
func finBlocage(choix string, deja int, t time.Time) (int64, error) {
	switch choix {
	case "", "auto":
		return t.Add(dureesAuto[min(max(deja, 0), len(dureesAuto)-1)]).Unix(), nil
	case "toujours":
		return toujoursBlocage, nil
	}
	if d, ok := dureesBlocage[choix]; ok {
		return t.Add(d).Unix(), nil
	}
	return 0, errors.New("durée inconnue")
}

// bloquer : ajoute (ou prolonge) une adresse ou une plage dans la liste l, et
// compte ses blocages. Un blocage encore en cours ne compte qu'une fois.
func (r *ReglageBlocage) bloquer(l *[]AjoutBlocage, ip, qui, choix string, t time.Time, place int) error {
	passees := map[string]PasseeBlocage{}
	for k, p := range r.Passees { // copie : le réglage lu n'est pas touché si l'écriture échoue
		if time.Unix(p.Fin, 0).Add(oubliPassee).After(t) {
			passees[k] = p
		}
	}
	deja, depuis := passees[ip].N, t.Unix()
	for _, a := range *l {
		if a.IP == ip && a.Jusqu > t.Unix() {
			deja = deja - 1
			if a.Depuis > 0 { // prolongé : toujours le même blocage
				depuis = a.Depuis
			}
		}
	}
	fin, err := finBlocage(choix, deja, t)
	if err != nil {
		return err
	}
	delete(passees, ip)
	for len(passees) >= maxPassees {
		vieille := ""
		for k, p := range passees {
			if vieille == "" || p.Fin < passees[vieille].Fin {
				vieille = k
			}
		}
		delete(passees, vieille)
	}
	passees[ip] = PasseeBlocage{N: max(deja, 0) + 1, Fin: fin}
	r.Passees = passees
	*l = ajouterBlocage(*l, AjoutBlocage{IP: ip, Jusqu: fin, Par: qui, Depuis: depuis}, t, place)
	return nil
}

// ajouterBlocage : les blocages finis partent ; au-delà de max, ceux qui
// finissent le plus tôt.
func ajouterBlocage(l []AjoutBlocage, x AjoutBlocage, t time.Time, max int) []AjoutBlocage {
	out := []AjoutBlocage{}
	for _, a := range l {
		if a.IP != x.IP && a.Jusqu > t.Unix() {
			out = append(out, a)
		}
	}
	for len(out) >= max {
		k := 0
		for i, a := range out {
			if a.Jusqu < out[k].Jusqu {
				k = i
			}
		}
		out = append(out[:k], out[k+1:]...)
	}
	return append(out, x)
}
