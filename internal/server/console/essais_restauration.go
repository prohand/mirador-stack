// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"errors"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Essais de restauration (SPEC § 279) : une sauvegarde jamais restaurée
// n'est pas sûre. mirador ne restaure rien (aucune commande à distance) :
// l'utilisateur fait l'essai, note le résultat ici, et mirador rappelle le
// prochain (onglet « Essais », rapport de la semaine). Gardé dans le
// réglage de la couverture, avec les sauvegardes manuelles.

// essaiPrevu : rappel et derniers essais, du plus récent au plus ancien.
type essaiPrevu struct {
	Jours  int             `json:"jours"`
	Essais []essaiResultat `json:"essais,omitempty"`
}

// essaiResultat : un essai noté par l'utilisateur.
type essaiResultat struct {
	Le   int64  `json:"le"` // unix
	OK   bool   `json:"ok,omitempty"`
	Note string `json:"note,omitempty"`
	Qui  string `json:"qui,omitempty"`
}

// Bornes : au plus ~2 Mo de réglage dans le pire des cas.
const (
	maxEssaisPrevus    = 300
	maxEssaisGardes    = 10
	maxNoteEssai       = 300
	ageMaxEssai        = 10 * 365 * 24 * time.Hour
	sepEssai           = "|" // clé « machine|quoi », comme les ignorées : suit un renommage
	maxNomSauvegardeEs = 200
)

func cleEssai(machine, quoi string) string { return machine + sepEssai + quoi }

// ligneEssai : une ligne de l'onglet « Essais ».
type ligneEssai struct {
	Cle, Machine, Quoi string
	Jours              int
	Essais             []essaiResultat
	Dernier            *essaiResultat // nil : jamais essayée
	Echeance           time.Time
	AFaire             bool // jamais essayée, dernier essai raté ou délai dépassé
}

// sansEssai : sauvegarde suivie, sans essai prévu.
type sansEssai struct{ Machine, Quoi string }

// essaisVue : essais prévus, à faire en premier.
func essaisVue(cv reglageCouverture, t time.Time) []ligneEssai {
	var out []ligneEssai
	for cle, e := range cv.Essais {
		machine, quoi, _ := strings.Cut(cle, sepEssai)
		x := ligneEssai{Cle: cle, Machine: machine, Quoi: quoi, Jours: max(1, e.Jours), Essais: e.Essais, AFaire: true}
		if len(e.Essais) > 0 {
			x.Dernier = &e.Essais[0]
			x.Echeance = time.Unix(x.Dernier.Le, 0).Add(time.Duration(x.Jours) * 24 * time.Hour)
			x.AFaire = !x.Dernier.OK || t.After(x.Echeance)
		}
		out = append(out, x)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.AFaire != b.AFaire {
			return a.AFaire
		}
		if c := comparerNaturel(a.Quoi, b.Quoi); c != 0 {
			return c < 0
		}
		return a.Cle < b.Cle
	})
	return out
}

// sansEssaiPrevu : sauvegardes suivies pour lesquelles aucun essai n'est
// prévu (proposées sous le tableau). Les fichiers contrôlés en font partie.
func sansEssaiPrevu(toutes []ligneSauv, cv reglageCouverture) []sansEssai {
	var out []sansEssai
	vues := map[string]bool{}
	for _, l := range toutes {
		// Même nettoyage qu'à l'enregistrement : sinon la ligne resterait
		// proposée après « Prévoir ».
		cle := cleEssai(l.Machine, nomEssai(l.Nom))
		if _, prevu := cv.Essais[cle]; prevu || vues[cle] || nomEssai(l.Nom) == "" {
			continue
		}
		vues[cle] = true
		out = append(out, sansEssai{Machine: l.Machine, Quoi: nomEssai(l.Nom)})
	}
	sort.Slice(out, func(i, j int) bool {
		if c := comparerNaturel(out[i].Quoi, out[j].Quoi); c != 0 {
			return c < 0
		}
		return comparerNaturel(out[i].Machine, out[j].Machine) < 0
	})
	return out
}

func nomEssai(s string) string {
	return couperUTF8(strings.Join(strings.Fields(s), " "), maxNomSauvegardeEs)
}

// lireDateEssai : « 2026-12-21 » (vide : maintenant). Pas dans le futur.
func lireDateEssai(s string, t time.Time) (int64, error) {
	loc := fuseau.Load()
	if s == "" || s == t.In(loc).Format(time.DateOnly) {
		return t.Unix(), nil
	}
	j, err := time.ParseInLocation(time.DateOnly, s, loc)
	if err != nil {
		return 0, errors.New("date de l'essai invalide")
	}
	j = j.Add(12 * time.Hour) // midi : le bon jour quel que soit le fuseau d'affichage
	if j.After(t) {
		return 0, errors.New("date de l'essai dans le futur")
	}
	if t.Sub(j) > ageMaxEssai {
		return 0, errors.New("date de l'essai trop ancienne (10 ans au plus)")
	}
	return j.Unix(), nil
}

// postEssai : actions de l'onglet « Essais ».
//   - essai_prevoir : ajouter ou changer le délai (code 2FA) ;
//   - essai_noter : noter un essai, réussi ou raté ;
//   - essai_retirer : ne plus rappeler (code 2FA : l'historique est perdu).
func (c *Console) postEssai(ctx context.Context, q *req, f url.Values) (string, error) {
	action := f.Get("action")
	if action != "essai_noter" {
		if err := c.verifierCode(q); err != nil {
			return "", err
		}
	}
	cv, err := c.lireCouvertureSur(ctx)
	if err != nil {
		return "", err
	}
	if action == "essai_prevoir" {
		machine, quoi := strings.TrimSpace(f.Get("machine")), nomEssai(f.Get("quoi"))
		jours, _ := strconv.Atoi(f.Get("jours"))
		if quoi == "" {
			return "", errors.New("nom de la sauvegarde manquant")
		}
		if jours < 1 || jours > 3650 {
			return "", errors.New("rappel : entre 1 et 3650 jours")
		}
		cle := cleEssai(machine, quoi)
		e, existe := cv.Essais[cle]
		if !existe {
			if machine != "" {
				var n int
				if err := c.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM machines WHERE nom = ?`, machine).Scan(&n); err != nil {
					return "", err
				}
				if n == 0 {
					return "", errors.New("machine inconnue")
				}
			}
			if len(cv.Essais) >= maxEssaisPrevus {
				return "", errors.New("trop d'essais prévus (300 au plus)")
			}
		}
		e.Jours = jours
		cv.Essais[cle] = e
		if err := c.ecrireCouverture(ctx, cv, q.qui(), q.t); err != nil {
			return "", err
		}
		_ = Auditer(ctx, c.db, q.qui(), "essai_restauration_prevu", quoi, machine, strconv.Itoa(jours)+" j", q.ip.String(), q.t)
		return "essai de restauration prévu", nil
	}
	cle := f.Get("cle")
	e, ok := cv.Essais[cle]
	if !ok {
		return "", errors.New("essai de restauration inconnu")
	}
	machine, quoi, _ := strings.Cut(cle, sepEssai)
	audit, detail, msg := "essai_restauration_retire", "", "essai de restauration retiré"
	if action == "essai_retirer" {
		delete(cv.Essais, cle)
	} else {
		le, err := lireDateEssai(f.Get("le"), q.t)
		if err != nil {
			return "", err
		}
		r := essaiResultat{Le: le, Note: couperUTF8(strings.TrimSpace(f.Get("note")), maxNoteEssai), Qui: q.qui()}
		audit, detail, msg = "essai_restauration_note", "raté", "essai noté : raté, à refaire"
		switch f.Get("resultat") {
		case "ok":
			r.OK, detail, msg = true, "réussi", "essai noté : réussi"
		case "rate":
		default:
			return "", errors.New("résultat de l'essai manquant (réussi ou raté)")
		}
		// Copie neuve, triée ; à date égale, le dernier noté passe devant.
		es := append([]essaiResultat{r}, e.Essais...)
		sort.SliceStable(es, func(i, j int) bool { return es[i].Le > es[j].Le })
		e.Essais = es[:min(maxEssaisGardes, len(es))]
		cv.Essais[cle] = e
	}
	if err := c.ecrireCouverture(ctx, cv, q.qui(), q.t); err != nil {
		return "", err
	}
	_ = Auditer(ctx, c.db, q.qui(), audit, quoi, machine, detail, q.ip.String(), q.t)
	return msg, nil
}

// nomsEssais : essais à faire, pour le rapport de la semaine.
func nomsEssais(es []ligneEssai) []string {
	var out []string
	for _, e := range es {
		if e.AFaire {
			out = append(out, strings.Trim(e.Machine+" · "+e.Quoi, " ·"))
		}
	}
	return out
}
