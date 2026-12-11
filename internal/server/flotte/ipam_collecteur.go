// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/netip"
	"strconv"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/server/ipam"
)

// avecPingIPAM : clé « ipam_ping » du réglage « collecteur » (SPEC § 163),
// posée par le serveur, jamais saisie à la main. Sous-réseaux cochés dans
// Réglages › IPAM, envoyés aux collecteurs du même site (à tous si le
// sous-réseau n'a pas de site). Scan coupé, ou rien pour ce site : clé
// retirée. Ajoute aussi la clé « decouverte » (SPEC § 197).
func avecPingIPAM(ctx context.Context, db *sql.DB, brut json.RawMessage, site string, reg ipam.Reglages) (json.RawMessage, error) {
	m := map[string]json.RawMessage{}
	if len(brut) > 0 {
		if err := json.Unmarshal(brut, &m); err != nil {
			return nil, fmt.Errorf("réglage « collecteur » : %w", err)
		}
	}
	delete(m, "ipam_ping")
	delete(m, config.CapaciteDecouverte)
	// Découverte des services (SPEC § 197) : rythme seul, ports et adresses
	// choisis par le collecteur.
	if reg.Decouverte {
		m[config.CapaciteDecouverte] = json.RawMessage(`{"intervalle":"24h"}`)
	}
	if reg.Actif && reg.Ping {
		ps, err := ipam.PrefixesPing(reg.PingReseaux)
		if err != nil {
			return nil, err
		}
		var garde []string
		for _, p := range ps {
			// Réseau public coché : jamais envoyé (le collecteur refuserait
			// toute sa configuration ; revue du 09/12).
			if !config.PingLAN(p.Addr()) || !config.PingLAN(dernierePing(p)) {
				continue
			}
			var s string
			err := db.QueryRowContext(ctx, `SELECT site FROM ipam_reseaux WHERE prefixe = ?`, p.String()).Scan(&s)
			if err != nil && err != sql.ErrNoRows {
				return nil, err
			}
			if s == "" || s == site {
				garde = append(garde, p.String())
			}
		}
		if len(garde) > 0 {
			v, err := json.Marshal(map[string]any{"reseaux": garde, "intervalle": strconv.Itoa(reg.PingHeures) + "h"})
			if err != nil {
				return nil, err
			}
			m["ipam_ping"] = v
		}
	}
	return json.Marshal(m)
}

// dernierePing : dernière adresse d'un sous-réseau IPv4.
func dernierePing(p netip.Prefix) netip.Addr {
	a := p.Masked().Addr().As4()
	binary.BigEndian.PutUint32(a[:], binary.BigEndian.Uint32(a[:])|(1<<(32-p.Bits())-1))
	return netip.AddrFrom4(a)
}
