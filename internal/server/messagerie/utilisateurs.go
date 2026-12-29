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
// succès, avec le nom de la boîte (SPEC § 484). Un /24 ou un /64 entier est
// accepté aussi. Le même réseau suffit (/24 ou
// /64) : un téléphone change souvent d'adresse. Une connexion après beaucoup
// d'essais ratés ne compte pas : mot de passe peut-être volé. sur : une semaine
// de connexions réussies a été vue ; sinon, une absence ne prouve rien.
func (s *Suivi) Utilisateurs(ctx context.Context, ips []string, t time.Time) (connues map[string]string, sur bool, err error) {
	connues = map[string]string{}
	voulus := map[string][]string{}
	for _, ip := range ips {
		r := Reseau(ip)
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
		for _, x := range voulus[Reseau(ip)] {
			connues[x] = compte
		}
		return nil
	}, `SELECT ip, max(compte), min(premier) FROM origines o
		WHERE NOT EXISTS (SELECT 1 FROM suspects s WHERE s.compte = o.compte AND s.ip = o.ip) GROUP BY ip`)
	return connues, sur, err
}

// Insistants : adresses avec au moins min mots de passe refusés depuis debut,
// les pires d'abord (SPEC § 485).
func (s *Suivi) Insistants(ctx context.Context, debut time.Time, min, limite int) (map[string]int, error) {
	out := map[string]int{}
	return out, s.lignes(ctx, func(scan func(...any) error) error {
		var ip string
		var n int
		err := scan(&ip, &n)
		out[ip] = n
		return err
	}, `SELECT ip, count(*) FROM echecs WHERE t >= ? GROUP BY ip HAVING count(*) >= ? ORDER BY 2 DESC, 1 LIMIT ?`, debut.Unix(), min, limite)
}

// Visee : une boîte dont on essaie le mot de passe. Le nom est choisi par
// l'inconnu : il peut ne pas exister.
type Visee struct {
	Compte      string
	N, Adresses int
	Dernier     int64
}

// Visees : les boîtes les plus visées depuis debut (SPEC § 485).
func (s *Suivi) Visees(ctx context.Context, debut time.Time, limite int) (l []Visee, err error) {
	err = s.lignes(ctx, func(scan func(...any) error) error {
		var x Visee
		if err := scan(&x.Compte, &x.N, &x.Adresses, &x.Dernier); err != nil {
			return err
		}
		l = append(l, x)
		return nil
	}, `SELECT compte, count(*), count(DISTINCT ip), max(t) FROM echecs WHERE t >= ? AND compte <> '' GROUP BY compte ORDER BY 2 DESC, 1 LIMIT ?`, debut.Unix(), limite)
	return l, err
}

// EchecsParJour : mots de passe refusés par jour (AAAA-MM-JJ, UTC).
func (s *Suivi) EchecsParJour(ctx context.Context, debut time.Time) (map[string]int64, error) {
	out := map[string]int64{}
	return out, s.lignes(ctx, func(scan func(...any) error) error {
		var jour string
		var n int64
		err := scan(&jour, &n)
		out[jour] = n
		return err
	}, `SELECT date(t, 'unixepoch'), count(*) FROM echecs WHERE t >= ? GROUP BY 1`, debut.Unix())
}

// EchecTranche : essais d'une adresse en dix minutes.
type EchecTranche struct {
	Premier, Dernier int64
	N, Comptes       int
	Compte           string // un des noms essayés, choisi par l'inconnu
}

// EchecsAdresse : pour la chronologie d'une adresse, les plus récents d'abord.
func (s *Suivi) EchecsAdresse(ctx context.Context, ip string, debut, fin time.Time, limite int) (l []EchecTranche, err error) {
	err = s.lignes(ctx, func(scan func(...any) error) error {
		var x EchecTranche
		if err := scan(&x.Premier, &x.Dernier, &x.N, &x.Comptes, &x.Compte); err != nil {
			return err
		}
		l = append(l, x)
		return nil
	}, `SELECT min(t), max(t), count(*), count(DISTINCT nullif(compte, '')), max(compte) FROM echecs
		WHERE ip = ? AND t >= ? AND t <= ? GROUP BY t / 600 ORDER BY 2 DESC LIMIT ?`, ip, debut.Unix(), fin.Unix(), limite)
	return l, err
}

// ChaqueRefus : mots de passe refusés de chaque adresse, jour par jour (début
// du jour, UTC) ; max lignes au plus (SPEC § 515).
func (s *Suivi) ChaqueRefus(ctx context.Context, debut time.Time, max int, f func(jour int64, ip string, n int)) error {
	return s.lignes(ctx, func(scan func(...any) error) error {
		var jour int64
		var ip string
		var n int
		if err := scan(&jour, &ip, &n); err != nil {
			return err
		}
		f(jour, ip, n)
		return nil
	}, `SELECT t / 86400 * 86400, ip, count(*) FROM echecs WHERE t >= ? GROUP BY 1, 2 ORDER BY 1 DESC LIMIT ?`, debut.Unix(), max)
}
