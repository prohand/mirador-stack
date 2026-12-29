// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/server/alertes"
)

// Bloc « Ce qui remplit les disques » de la page d'une machine (SPEC § 519) :
// dossiers et gros fichiers lus la nuit par l'assistant root, comparés à la
// veille et à la semaine d'avant (gardés par les métriques).

const haussePlaceMin = 100 << 20 // moins que ça depuis hier : pas dit en tête

type lignePlace struct {
	Chemin    string
	Debut     string // partie déjà dite par le dossier au-dessus
	Fin       string
	Conteneur string
	Fichier   bool
	Octets    int64
	Part      int      // % de la place prise
	Jour      *int64   // depuis hier ; nil : pas de lecture hier
	Semaine   *int64   // depuis 7 jours
	Nouveau   bool     // absent de la lecture d'hier
	octets    [3]int64 // maintenant, hier, il y a 7 jours
}

type montagePlace struct {
	Montage string
	Occupe  int64
	SansNom int64
	Arret   string // lecture pas finie : raison
	Lignes  []lignePlace
	Hausse  *lignePlace // ce qui a le plus grossi depuis hier
}

type vuePlaceMachine struct {
	Le       int64
	Montages []montagePlace
	Ouvrir   bool // une alerte de disque est en cours
}

// placeDe : nil si la machine n'envoie rien (agent plus ancien, option coupée,
// première lecture pas encore faite).
func (c *Console) placeDe(ctx context.Context, q *req, machine string, enCours []resumeAlerte) *vuePlaceMachine {
	if c.lecteur == nil {
		return nil
	}
	m := `{instance=` + strconv.Quote(machine) + `}`
	ech, err := c.instant(ctx, `{__name__=~"mirador_place_.+", instance=`+strconv.Quote(machine)+`}`, q.t)
	if err != nil || len(ech) == 0 {
		return nil
	}
	v := &vuePlaceMachine{}
	par := map[string]*montagePlace{}
	du := func(e alertes.Echantillon) *montagePlace {
		k := e.Etiquettes.Get("montage")
		if par[k] == nil {
			par[k] = &montagePlace{Montage: k}
		}
		return par[k]
	}
	lignes := map[[2]string]*lignePlace{}
	for _, e := range ech {
		n := int64(e.Valeur)
		switch e.Etiquettes.Get("__name__") {
		case "mirador_place_lecture_timestamp_seconds":
			v.Le = n
		case "mirador_place_occupe_octets":
			du(e).Occupe = n
		case "mirador_place_sans_nom_octets":
			du(e).SansNom = n
		case "mirador_place_arret":
			du(e).Arret = e.Etiquettes.Get("raison")
		case "mirador_place_octets":
			k := [2]string{e.Etiquettes.Get("montage"), e.Etiquettes.Get("chemin")}
			x := lignes[k]
			if x == nil {
				x = &lignePlace{Chemin: k[1], Fichier: e.Etiquettes.Get("genre") == "fichier"}
				lignes[k] = x
				du(e)
			}
			// Nom du conteneur arrivé entre-temps : deux séries pendant cinq minutes.
			x.Conteneur = cmp.Or(e.Etiquettes.Get("conteneur"), x.Conteneur)
			x.octets[0] = max(x.octets[0], n)
		}
	}
	lues := [3]map[string]bool{}
	for i, recul := range []string{"", "24h", "7d"} {
		if i == 0 {
			continue
		}
		lues[i] = map[string]bool{}
		avant, err := c.instant(ctx, `max by (montage, chemin) (last_over_time(mirador_place_octets`+m+`[2h] offset `+recul+`))`, q.t)
		c.lectureRatee(ctx, "place des disques", err)
		for _, e := range avant {
			mont := e.Etiquettes.Get("montage")
			lues[i][mont] = true
			if x := lignes[[2]string{mont, e.Etiquettes.Get("chemin")}]; x != nil {
				x.octets[i] = int64(e.Valeur)
			}
		}
	}
	for k, x := range lignes {
		mont := par[k[0]]
		x.Octets = x.octets[0]
		if mont.Occupe > 0 {
			x.Part = min(int(x.Octets*100/mont.Occupe), 100)
		}
		ecart := func(i int) *int64 {
			if x.octets[i] == 0 {
				return nil
			}
			n := x.octets[0] - x.octets[i]
			return &n
		}
		x.Jour, x.Semaine = ecart(1), ecart(2)
		x.Nouveau = x.Jour == nil && lues[1][k[0]]
		mont.Lignes = append(mont.Lignes, *x)
	}
	for _, mont := range par {
		mont.ranger()
		v.Montages = append(v.Montages, *mont)
	}
	slices.SortFunc(v.Montages, func(a, b montagePlace) int {
		return cmp.Or(cmp.Compare(b.Occupe, a.Occupe), cmp.Compare(a.Montage, b.Montage))
	})
	v.Ouvrir = slices.ContainsFunc(enCours, func(a resumeAlerte) bool { return regleDisquePlein(a.Regle) })
	return v
}

// ranger : chaque dossier suivi de ce qu'il contient, les plus gros d'abord.
func (m *montagePlace) ranger() {
	slices.SortFunc(m.Lignes, func(a, b lignePlace) int {
		return cmp.Or(cmp.Compare(b.Octets, a.Octets), cmp.Compare(len(a.Chemin), len(b.Chemin)), cmp.Compare(a.Chemin, b.Chemin))
	})
	// Dossier au-dessus : le plus long chemin de la liste qui contient celui-ci.
	enfants := map[string][]lignePlace{}
	for _, x := range m.Lignes {
		haut := ""
		for _, y := range m.Lignes {
			if !y.Fichier && len(y.Chemin) > len(haut) && strings.HasPrefix(x.Chemin, y.Chemin+"/") {
				haut = y.Chemin
			}
		}
		x.Debut, x.Fin = haut, x.Chemin[len(haut):]
		enfants[haut] = append(enfants[haut], x)
	}
	m.Lignes = m.Lignes[:0:0]
	var poser func(haut string)
	poser = func(haut string) {
		for _, x := range enfants[haut] {
			m.Lignes = append(m.Lignes, x)
			if !x.Fichier {
				poser(x.Chemin)
			}
		}
	}
	poser("")
	// Ce qui a le plus grossi : le plus précis des dossiers qui portent
	// l'essentiel de la hausse.
	for i := range m.Lignes {
		x := &m.Lignes[i]
		if x.Jour == nil || *x.Jour < haussePlaceMin {
			continue
		}
		if m.Hausse == nil || *x.Jour > *m.Hausse.Jour ||
			strings.HasPrefix(x.Chemin, m.Hausse.Chemin+"/") && *x.Jour*10 >= *m.Hausse.Jour*8 {
			m.Hausse = x
		}
	}
}

// regleDisquePlein : alertes de disque qui se remplit (pas celles d'un disque
// lent, chaud ou abîmé).
func regleDisquePlein(regle string) bool {
	return regle == "DisqueFaible" || regle == "DisqueSaturationPrevue"
}

// lienPlace : page de la machine, au bloc de la place, pour une alerte de
// disque plein. Vide si la machine n'envoie pas ce détail.
func (c *Console) lienPlace(ctx context.Context, regle, machine string, t time.Time) string {
	if c.lecteur == nil || machine == "" || !regleDisquePlein(regle) {
		return ""
	}
	if ech, err := c.instant(ctx, `mirador_place_lecture_timestamp_seconds{instance=`+strconv.Quote(machine)+`}`, t); err != nil || len(ech) == 0 {
		return ""
	}
	return lienMachine(machine) + "#place"
}
