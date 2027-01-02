// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"context"
	"database/sql"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/prometheus/prometheus/model/labels"
)

// Silences, maintenances, inhibitions et dépendances écrits avec un sélecteur
// ({alertname="…",instance="pve1"}) : ils suivent une machine ou une sonde
// renommée. Avant, seule la forme « machine:NOM » suivait : un silence de
// 30 jours ne visait plus rien après un renommage, et les alertes sonnaient.

// EtiquettesMachine : étiquettes qui portent le nom d'une machine dans une
// alerte. Pour une sonde : « sonde ».
var EtiquettesMachine = []string{"instance", "host"}

// gardeAncienNom : les alertes ouvertes sous l'ancien nom mettent quelques
// minutes à se fermer ; le silence en cours les tait encore ce temps-là.
const gardeAncienNom = 15 * time.Minute

// SuivreSelecteurs : dans la transaction du renommage. La sourdine est relue
// par le serveur si quelque chose a changé.
func SuivreSelecteurs(ctx context.Context, tx *sql.Tx, etiquettes []string, ancien, nouveau string, t time.Time) error {
	if ancien == "" || nouveau == "" || ancien == nouveau {
		return nil
	}
	n := 0
	// Silences : ceux qui servent encore.
	l, err := lireSelecteurs(ctx, tx, `SELECT id, selecteur, debut FROM silences WHERE annule_le = 0 AND fin > ?`, t.UnixMilli())
	if err != nil {
		return err
	}
	for _, x := range l {
		sel, ok := RenommerDansSelecteur(x.texte, etiquettes, ancien, nouveau)
		if !ok {
			continue
		}
		n++
		if x.debut > t.UnixMilli() { // pas encore commencé
			if _, err := tx.ExecContext(ctx, `UPDATE silences SET selecteur = ? WHERE id = ?`, sel, x.id); err != nil {
				return err
			}
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO silences(selecteur, debut, fin, auteur, commentaire, cree_le)
			SELECT ?, debut, fin, auteur, commentaire, cree_le FROM silences WHERE id = ?`, sel, x.id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE silences SET fin = min(fin, ?) WHERE id = ?`, t.Add(gardeAncienNom).UnixMilli(), x.id); err != nil {
			return err
		}
	}
	// Le reste n'a pas de fin proche : changé sur place.
	for _, r := range []struct{ lire, ecrire string }{
		{`SELECT id, cible, 0 FROM maintenances`, `UPDATE maintenances SET cible = ? WHERE id = ?`},
		{`SELECT id, source, 0 FROM inhibitions`, `UPDATE inhibitions SET source = ? WHERE id = ?`},
		{`SELECT id, cible, 0 FROM inhibitions`, `UPDATE inhibitions SET cible = ? WHERE id = ?`},
		{`SELECT id, enfant, 0 FROM dependances`, `UPDATE dependances SET enfant = ? WHERE id = ?`},
	} {
		l, err := lireSelecteurs(ctx, tx, r.lire)
		if err != nil {
			return err
		}
		for _, x := range l {
			sel, ok := RenommerDansSelecteur(x.texte, etiquettes, ancien, nouveau)
			if !ok {
				continue
			}
			n++
			if _, err := tx.ExecContext(ctx, r.ecrire, sel, x.id); err != nil {
				return err
			}
		}
	}
	if n == 0 {
		return nil
	}
	return Incrementer(ctx, tx, "sourdine")
}

type ligneSelecteur struct {
	id, debut int64
	texte     string
}

func lireSelecteurs(ctx context.Context, tx *sql.Tx, requete string, args ...any) ([]ligneSelecteur, error) {
	rows, err := tx.QueryContext(ctx, requete, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ligneSelecteur
	for rows.Next() {
		var x ligneSelecteur
		if err := rows.Scan(&x.id, &x.texte, &x.debut); err != nil {
			return nil, err
		}
		if strings.HasPrefix(strings.TrimSpace(x.texte), "{") { // « machine:NOM », « groupe:X »… : suivis ailleurs
			out = append(out, x)
		}
	}
	return out, rows.Err()
}

// RenommerDansSelecteur : le sélecteur au nouveau nom ; faux si l'ancien nom
// n'y est pas. Compris : instance="a" et les listes instance=~"a|b" que
// fabrique l'interface. Une autre expression est laissée telle quelle.
func RenommerDansSelecteur(sel string, etiquettes []string, ancien, nouveau string) (string, bool) {
	ms, err := analyseur.ParseMetricSelector(sel)
	if err != nil {
		return sel, false
	}
	change := false
	parts := make([]string, 0, len(ms))
	for _, m := range ms {
		if slices.Contains(etiquettes, m.Name) {
			valeur := m.Value
			switch m.Type {
			case labels.MatchEqual, labels.MatchNotEqual:
				if valeur == ancien {
					valeur = nouveau
				}
			case labels.MatchRegexp, labels.MatchNotRegexp:
				noms := strings.Split(valeur, "|")
				for i := range noms {
					if noms[i] == ancien || noms[i] == regexp.QuoteMeta(ancien) {
						noms[i] = regexp.QuoteMeta(nouveau)
					}
				}
				valeur = strings.Join(noms, "|")
			}
			if valeur != m.Value {
				x, err := labels.NewMatcher(m.Type, m.Name, valeur)
				if err != nil {
					return sel, false
				}
				m, change = x, true
			}
		}
		parts = append(parts, m.String())
	}
	if !change {
		return sel, false
	}
	return "{" + strings.Join(parts, ", ") + "}", true
}
