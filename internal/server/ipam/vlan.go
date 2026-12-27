// SPDX-License-Identifier: GPL-3.0-or-later

package ipam

import (
	"context"
	"errors"
	"net/netip"
	"strconv"
	"strings"
	"time"
)

// Numéro de VLAN d'un sous-réseau (SPEC § 447) : lu dans Leazone (§ 166),
// sauf si un administrateur en saisit un (table ipam_vlans), qui passe
// devant. Utile quand les serveurs DHCP sont branchés dans le réseau sans
// étiquette VLAN : aucune source ne connaît alors le numéro.

// ErrVLAN : saisie refusée.
var ErrVLAN = errors.New("VLAN : nombre de 1 à 4094")

// LireVLAN : numéro saisi ; 0 pour un champ vide (automatique).
func LireVLAN(s string) (int, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, nil
	}
	v, err := strconv.Atoi(s)
	if err != nil || v < 1 || v > 4094 || strconv.Itoa(v) != s {
		return 0, ErrVLAN
	}
	return v, nil
}

// EcrireVLAN : numéro choisi pour un sous-réseau (0 : automatique).
func EcrireVLAN(ctx context.Context, x Execer, p netip.Prefix, vlan int, qui string, t time.Time) error {
	if vlan < 0 || vlan > 4094 {
		return ErrVLAN
	}
	if vlan == 0 {
		_, err := x.ExecContext(ctx, `DELETE FROM ipam_vlans WHERE prefixe = ?`, p.Masked().String())
		return err
	}
	_, err := x.ExecContext(ctx, `INSERT INTO ipam_vlans(prefixe, vlan, par, le) VALUES (?, ?, ?, ?)
		ON CONFLICT(prefixe) DO UPDATE SET vlan = excluded.vlan, par = excluded.par, le = excluded.le`,
		p.Masked().String(), vlan, qui, t.Unix())
	return err
}
