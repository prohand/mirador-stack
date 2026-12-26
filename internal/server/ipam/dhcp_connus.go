// SPDX-License-Identifier: GPL-3.0-or-later

package ipam

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"time"
)

// Serveurs DHCP confirmés (« C'est le mien », SPEC § 409). Rangés par
// collecteur : la même adresse (192.168.1.1) peut être la bonne box sur un
// site et une intruse sur un autre. Le serveur écrit une série
// MetriqueDHCPConnu par ligne ; la règle DhcpServeurInconnu les écarte.

// DHCPConnu : un serveur DHCP confirmé par un administrateur.
type DHCPConnu struct {
	Collecteur string `json:"collecteur"`
	Serveur    string `json:"serveur"`
	Qui        string `json:"qui"`
	Le         int64  `json:"le"`
}

const (
	cleDHCPConnus = "ipam.dhcp_connus"
	maxDHCPConnus = 200
)

// LireDHCPConnus : liste vide si aucun.
func LireDHCPConnus(ctx context.Context, db *sql.DB) ([]DHCPConnu, error) {
	var v string
	err := db.QueryRowContext(ctx, `SELECT valeur FROM reglages WHERE cle = ?`, cleDHCPConnus).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var l []DHCPConnu
	if err := json.Unmarshal([]byte(v), &l); err != nil {
		return nil, fmt.Errorf("liste des serveurs DHCP abîmée : %w", err)
	}
	return l, nil
}

// ChangerDHCPConnu rend la liste avec (connu) ou sans ce serveur, et si
// elle a changé. Le nom du collecteur est vérifié par l'appelant.
func ChangerDHCPConnu(l []DHCPConnu, x DHCPConnu, connu bool) ([]DHCPConnu, bool, error) {
	a, err := netip.ParseAddr(x.Serveur)
	if err != nil || !a.Is4() || a.String() != x.Serveur || x.Collecteur == "" {
		return nil, false, errors.New("adresse du serveur DHCP invalide")
	}
	i := slices.IndexFunc(l, func(y DHCPConnu) bool { return y.Collecteur == x.Collecteur && y.Serveur == x.Serveur })
	switch {
	case connu == (i >= 0):
		return l, false, nil
	case !connu:
		return slices.Delete(slices.Clone(l), i, i+1), true, nil
	case len(l) >= maxDHCPConnus:
		return nil, false, fmt.Errorf("%d serveurs DHCP confirmés au plus", maxDHCPConnus)
	}
	return append(slices.Clone(l), x), true, nil
}

// EcrireDHCPConnus enregistre la liste (dans la transaction de l'audit).
func EcrireDHCPConnus(ctx context.Context, tx *sql.Tx, l []DHCPConnu, qui string, t time.Time) error {
	b, err := json.Marshal(l)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, ?, ?, ?)
		ON CONFLICT(cle) DO UPDATE SET valeur = excluded.valeur, modifie_le = excluded.modifie_le, modifie_par = excluded.modifie_par`,
		cleDHCPConnus, string(b), t.Unix(), qui)
	return err
}
