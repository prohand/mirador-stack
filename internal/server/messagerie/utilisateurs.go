// SPDX-License-Identifier: GPL-3.0-or-later

package messagerie

import (
	"context"
	"time"
)

// reculUtilisateurs : en dessous, mirador n'a pas vu assez de connexions
// réussies pour dire qu'une adresse n'est à personne.
const reculUtilisateurs = 7 * 24 * time.Hour

// Utilisateurs : parmi ces adresses, celles d'où une boîte a été ouverte avec
// succès, avec le nom de la boîte (SPEC § 484). Le même réseau suffit (/24 ou
// /64) : un téléphone change souvent d'adresse. Une connexion après beaucoup
// d'essais ratés ne compte pas : mot de passe peut-être volé. sur : une semaine
// de connexions réussies a été vue ; sinon, une absence ne prouve rien.
func (s *Suivi) Utilisateurs(ctx context.Context, ips []string, t time.Time) (connues map[string]string, sur bool, err error) {
	connues = map[string]string{}
	voulus := map[string][]string{}
	for _, ip := range ips {
		r := reseau(ip)
		voulus[r] = append(voulus[r], ip)
	}
	limite := t.Add(-reculUtilisateurs).Unix()
	err = s.lignes(ctx, func(scan func(...any) error) error {
		var ip, compte string
		var premier int64
		if err := scan(&ip, &compte, &premier); err != nil {
			return err
		}
		sur = sur || premier <= limite
		for _, x := range voulus[reseau(ip)] {
			connues[x] = compte
		}
		return nil
	}, `SELECT ip, max(compte), min(premier) FROM origines o
		WHERE NOT EXISTS (SELECT 1 FROM suspects s WHERE s.compte = o.compte AND s.ip = o.ip) GROUP BY ip`)
	return connues, sur, err
}
