// SPDX-License-Identifier: GPL-3.0-or-later

package modeles

import (
	"context"
	"database/sql"
	"errors"
	"maps"
	"strings"
	"sync"
	"time"
)

// Seuil d'une règle réglé depuis l'alerte (SPEC § 585) : pour la machine, son
// groupe ou tout le parc. Ordre : machine > groupe > parc > défaut du modèle.

// EtatSeuils : la ligne d'un groupe ou du parc ne porte que des seuils. Elle
// n'applique le modèle à personne : seules les machines qui l'ont déjà en
// tiennent compte.
const EtatSeuils = "seuils"

// PorteeParc : toutes les machines qui ont le modèle.
const PorteeParc = "parc"

// ParametresRegle : seuils auxquels une règle du modèle se compare. Une taille
// (« / $table_etats ») n'en est pas un : elle se règle sur la page du modèle.
func (m *Modele) ParametresRegle(regle string) (out []Parametre) {
	for _, r := range m.Regles {
		if r.Nom != regle {
			continue
		}
		for _, p := range m.Parametres {
			for _, ref := range reRefParametre.FindAllStringSubmatchIndex(r.Expr, -1) {
				if r.Expr[ref[2]:ref[3]] == p.Nom && !strings.HasSuffix(strings.TrimRight(r.Expr[:ref[0]], " "), "/") {
					out = append(out, p)
					break
				}
			}
		}
	}
	return out
}

// Trouve : l'attribution d'un modèle dans une liste (nil : aucune).
func trouverAttribution(as []Attribution, modele string) *Attribution {
	for i := range as {
		if as[i].Modele == modele {
			return &as[i]
		}
	}
	return nil
}

// verrouSeuils : un seuil à la fois. Deux seuils du même modèle réglés au même
// moment : le deuxième effaçait le premier (revue du 02/01).
var verrouSeuils sync.Mutex

// ReglerSeuil change un seul seuil d'une portée ; les autres seuils et les
// listes de cette portée sont gardés. valeur nil : seuil retiré (retour à la
// portée au-dessus). Rien à changer : rien n'est écrit.
func ReglerSeuil(ctx context.Context, db *sql.DB, portee, modele, param string, valeur *float64, qui string, maintenant time.Time) error {
	verrouSeuils.Lock()
	defer verrouSeuils.Unlock()
	as, err := Lister(ctx, db, portee)
	if err != nil {
		return err
	}
	a := Attribution{Etat: EtatSeuils}
	if strings.HasPrefix(portee, "machine:") {
		a.Etat = EtatActif // comme la page des seuils d'une machine
	}
	if x := trouverAttribution(as, modele); x != nil {
		a = *x
	}
	avant, la := a.Parametres[param]
	if (valeur == nil && !la) || (valeur != nil && la && avant == *valeur) {
		return nil
	}
	if a.Etat == EtatIgnore {
		return errors.New("ce modèle n'est pas appliqué à cette machine")
	}
	params := maps.Clone(a.Parametres)
	if params == nil {
		params = map[string]float64{}
	}
	if valeur == nil {
		delete(params, param)
	} else {
		params[param] = *valeur
	}
	etat := a.Etat
	if len(params) == 0 && len(a.Listes) == 0 && strings.HasPrefix(portee, "machine:") {
		// Le groupe a aussi le modèle : la ligne vide de la machine ne sert plus.
		var n int
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM modeles_attribues a JOIN machines m ON a.portee = 'groupe:' || m.groupe
			WHERE a.modele = ? AND a.etat = ? AND 'machine:' || m.id = ?`, modele, EtatActif, portee).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			etat = EtatSeuils // vide : Definir la retire
		}
	}
	return Definir(ctx, db, portee, modele, etat, params, a.Listes, qui, maintenant)
}

// Etendue : qui serait touché par un seuil réglé pour le groupe ou le parc.
type Etendue struct {
	Groupe, Parc               int // machines qui ont le modèle
	GroupePropres, ParcPropres int // celles qui ont leur propre valeur, et la gardent
}

// EtendueSeuil compte les machines approuvées qui ont le modèle, dans le
// groupe de la machine et dans le parc. Deux lectures, quel que soit le parc.
func EtendueSeuil(ctx context.Context, db *sql.DB, modele, param string, machine int64, groupe string) (Etendue, error) {
	var e Etendue
	lignes, err := lister(ctx, db, `modele = ?`, modele)
	if err != nil {
		return e, err
	}
	par := map[string]Attribution{}
	for _, a := range lignes {
		par[a.Portee] = a
	}
	rows, err := db.QueryContext(ctx, `SELECT id, groupe FROM machines WHERE statut = 'approuvee'`)
	if err != nil {
		return e, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var g string
		if err := rows.Scan(&id, &g); err != nil {
			return e, err
		}
		m, aMachine := par[PorteeMachine(id)]
		dg := par[PorteeGroupe(g)] // groupe vide : aucune ligne ne porte ce nom
		if (aMachine && m.Etat != EtatActif) || (!aMachine && dg.Etat != EtatActif) {
			continue
		}
		_, propre := m.Parametres[param]
		propre = propre && id != machine // le sien est remplacé
		_, propreGroupe := dg.Parametres[param]
		e.Parc++
		if propre || (propreGroupe && g != groupe) {
			e.ParcPropres++
		}
		if g != "" && g == groupe {
			e.Groupe++
			if propre {
				e.GroupePropres++
			}
		}
	}
	return e, rows.Err()
}

// SeuilDe : valeur d'un seuil pour une machine et d'où elle vient (« machine »,
// « groupe », « parc », ou vide : défaut du modèle). ok : la machine a le modèle.
func SeuilDe(ctx context.Context, db *sql.DB, modele, param string, machine int64, groupe string) (v float64, origine string, ok bool, err error) {
	effs, err := Effectifs(ctx, db, machine, groupe)
	if err != nil {
		return 0, "", false, err
	}
	for _, e := range effs {
		if strings.EqualFold(e.Modele.Nom, modele) {
			v, ok = e.Parametres[param]
			return v, e.Origines[param], ok, nil
		}
	}
	return 0, "", false, nil
}
