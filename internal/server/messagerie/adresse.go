// SPDX-License-Identifier: GPL-3.0-or-later

package messagerie

import (
	"context"
	"time"
)

// Ce qu'une adresse a essayé, pour sa fiche (SPEC § 543), et qui essaie
// d'ouvrir une boîte.

// EssaiBoite : mots de passe refusés à une adresse, pour une boîte.
type EssaiBoite struct {
	Compte   string // choisi par l'inconnu ; vide : pas noté par le serveur
	Services string
	N        int
	Dernier  int64
}

// EssaisAdresse : les boîtes visées par une adresse, et le total des essais.
func (s *Suivi) EssaisAdresse(ctx context.Context, ip string, debut time.Time, limite int) (l []EssaiBoite, total int, err error) {
	if err := s.DB.QueryRowContext(ctx, `SELECT count(*) FROM echecs WHERE t >= ? AND ip = ?`, debut.Unix(), ip).Scan(&total); err != nil || total == 0 {
		return nil, 0, err
	}
	err = s.lignes(ctx, func(scan func(...any) error) error {
		var x EssaiBoite
		err := scan(&x.Compte, &x.Services, &x.N, &x.Dernier)
		l = append(l, x)
		return err
	}, `SELECT compte, group_concat(DISTINCT service), count(*), max(t) FROM echecs WHERE t >= ? AND ip = ? GROUP BY compte ORDER BY 3 DESC, 4 DESC LIMIT ?`,
		debut.Unix(), ip, limite)
	return l, total, err
}

// RefusAdresse : messages d'une adresse refusés dès l'entrée, par raison.
func (s *Suivi) RefusAdresse(ctx context.Context, ip string, debut time.Time, limite int) (l []Refus, err error) {
	err = s.lignes(ctx, func(scan func(...any) error) error {
		x := Refus{IP: ip}
		err := scan(&x.Motif, &x.Expediteur, &x.Vers, &x.N, &x.Dernier)
		l = append(l, x)
		return err
	}, `SELECT motif, expediteur, vers, sum(n), max(dernier) FROM refus WHERE jour >= ? AND ip = ? GROUP BY motif ORDER BY 4 DESC, 5 DESC LIMIT ?`,
		debut.Unix()/86400, ip, limite)
	return l, err
}

// EssaisBoite : les adresses qui essaient le mot de passe d'une boîte.
func (s *Suivi) EssaisBoite(ctx context.Context, compte string, debut time.Time, limite int) (l []EchecCnx, err error) {
	err = s.lignes(ctx, func(scan func(...any) error) error {
		var x EchecCnx
		err := scan(&x.IP, &x.N, &x.Services, &x.Dernier)
		l = append(l, x)
		return err
	}, `SELECT ip, count(*), group_concat(DISTINCT service), max(t) FROM echecs WHERE compte = ? AND t >= ? GROUP BY ip ORDER BY 2 DESC, 4 DESC LIMIT ?`,
		compte, debut.Unix(), limite)
	return l, err
}
