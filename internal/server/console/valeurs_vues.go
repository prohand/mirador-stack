// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"database/sql"
	"slices"
	"sync"
	"time"
)

// Choix d'un filtre tirés d'une grosse table (auteurs du journal d'audit,
// canaux des envois ; SPEC § 625). Chaque ouverture de la page relisait toute
// la table : 0,4 s pour un million de lignes. La liste est gardée, et seules
// les lignes ajoutées depuis sont lues. Un index aurait fait la même chose
// pour 16 Mo de disque et une écriture de plus à chaque ligne ; une lecture
// entière par jour coûte moins.
type valeursVues struct {
	mu      sync.Mutex
	valeurs []string
	dernier int64     // plus grand identifiant déjà lu
	refaire time.Time // lecture entière ensuite : ce que la purge a retiré
}

// lire : valeurs dans l'ordre, max au plus. requete rend la valeur et le plus
// grand identifiant, pour « id > ? » (écrite dans le code). Lecture ratée : ce
// qui était connu, et la suite sera relue à la page suivante.
func (v *valeursVues) lire(ctx context.Context, db *sql.DB, requete string, maxi int, t time.Time) []string {
	v.mu.Lock()
	defer v.mu.Unlock()
	depuis, vues := v.dernier, v.valeurs
	refaire := !t.Before(v.refaire)
	if refaire {
		depuis, vues = 0, nil
	}
	rows, err := db.QueryContext(ctx, requete, depuis)
	if err != nil {
		return slices.Clone(v.valeurs[:min(len(v.valeurs), maxi)])
	}
	defer rows.Close()
	vues, dernier := slices.Clone(vues), depuis
	for rows.Next() {
		var s string
		var id int64
		if err := rows.Scan(&s, &id); err != nil {
			continue
		}
		if k, deja := slices.BinarySearch(vues, s); !deja {
			vues = slices.Insert(vues, k, s)
		}
		dernier = max(dernier, id)
	}
	if rows.Err() == nil {
		v.valeurs, v.dernier = vues, dernier
		if refaire {
			v.refaire = t.Add(unJour)
		}
	}
	return slices.Clone(vues[:min(len(vues), maxi)])
}
