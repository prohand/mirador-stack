// SPDX-License-Identifier: GPL-3.0-or-later

package ipam

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"time"
)

// Sous-réseau (VLAN) créé à la main (demande du 08/12, SPEC § 165) : pour
// un réseau qu'aucune source ne trouve (VLAN sans agent, sans étendue DHCP,
// sans voisin). Il apparaît dans la liste comme les autres, peut être
// coché pour le scan ping, et n'est jamais effacé par le ménage de
// l'historique. Son nom est rangé comme la note du sous-réseau (clé
// « r: »), qui passe devant le nom trouvé : un nom donné plus tard par une
// source ne le remplace pas.
//
// Coût : une ligne de plus dans ipam_reseaux, rien de plus par tour.

// ErrExiste : le sous-réseau est déjà connu (trouvé ou créé).
var ErrExiste = errors.New("ce sous-réseau existe déjà")

// NouveauReseau : saisie d'un sous-réseau.
type NouveauReseau struct {
	Prefixe netip.Prefix
	Nom     string // nom (note du sous-réseau), facultatif
	VLAN    int    // 0 : pas de VLAN, sinon 1 à 4094
	Site    string // facultatif
}

// LireNouveauReseau : saisie vérifiée. Préfixe en forme canonique (adresse
// du réseau), mêmes tailles qu'un sous-réseau trouvé (IPv4 /8 à /30, IPv6
// /32 à /64) ; nom et site sur une ligne, bornés.
func LireNouveauReseau(prefixe, nom, vlan, site string) (NouveauReseau, error) {
	var n NouveauReseau
	p, err := netip.ParsePrefix(strings.TrimSpace(prefixe))
	if err != nil || p.Addr().Zone() != "" {
		return n, errors.New("sous-réseau attendu (ex. 192.168.40.0/24)")
	}
	p = netip.PrefixFrom(p.Addr().Unmap(), p.Bits())
	if p != p.Masked() {
		return n, fmt.Errorf("sous-réseau : %s n'est pas l'adresse du réseau (%s attendu)", p, p.Masked())
	}
	if !ReseauGarde(p) {
		return n, errors.New("sous-réseau : IPv4 de /8 à /30, IPv6 de /32 à /64")
	}
	n.Prefixe = p
	if n.Nom, err = NettoyerNote(nom); err != nil {
		return n, err
	}
	if v := strings.TrimSpace(vlan); v != "" {
		if _, err := fmt.Sscan(v, &n.VLAN); err != nil || n.VLAN < 1 || n.VLAN > 4094 || fmt.Sprint(n.VLAN) != v {
			return n, errors.New("VLAN : nombre de 1 à 4094")
		}
	}
	n.Site = strings.TrimSpace(site)
	if len(n.Site) > 64 || strings.ContainsFunc(n.Site, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return n, errors.New("site : 64 caractères au plus, sur une ligne")
	}
	return n, nil
}

// CreerReseau : range le sous-réseau créé à la main et son nom (note), dans
// la transaction de l'appelant (qui écrit l'audit). Refusé s'il existe déjà
// ou si la limite de sous-réseaux est atteinte (limite : LimitesPour).
func CreerReseau(ctx context.Context, tx *sql.Tx, n NouveauReseau, limite int, qui string, t time.Time) error {
	var existe, total int
	if err := tx.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM ipam_reseaux WHERE prefixe = ?), (SELECT COUNT(*) FROM ipam_reseaux)`,
		n.Prefixe.String()).Scan(&existe, &total); err != nil {
		return err
	}
	switch {
	case existe > 0:
		return ErrExiste
	case total >= limite:
		return fmt.Errorf("limite de %d sous-réseaux atteinte", limite)
	}
	d, f := bornes(n.Prefixe)
	if _, err := tx.ExecContext(ctx, `INSERT INTO ipam_reseaux(prefixe, debut, fin, nom, site, vlan, premiere, derniere, manuel)
		VALUES (?, ?, ?, '', ?, ?, ?, ?, 1)`, n.Prefixe.String(), d, f, n.Site, n.VLAN, t.Unix(), t.Unix()); err != nil {
		return err
	}
	if n.Nom != "" {
		return EcrireNote(ctx, tx, "r:"+n.Prefixe.String(), n.Nom, qui, t)
	}
	return nil
}

// SupprimerReseau : retire un sous-réseau créé à la main et sa note (nom).
// Un sous-réseau trouvé par une source ne se supprime pas (il reviendrait
// au tour suivant) : ErrPasManuel. Les adresses vues dedans restent (elles
// sont rangées à part et suivent leur propre historique).
func SupprimerReseau(ctx context.Context, tx *sql.Tx, p netip.Prefix) error {
	res, err := tx.ExecContext(ctx, `DELETE FROM ipam_reseaux WHERE prefixe = ? AND manuel = 1`, p.String())
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrPasManuel
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM ipam_notes WHERE cle = ?`, "r:"+p.String()); err != nil {
		return err
	}
	// Type choisi à la main : retiré aussi (revue du 16/12, SPEC § 230.2 ;
	// sinon un sous-réseau recréé plus tard en héritait).
	_, err = tx.ExecContext(ctx, `DELETE FROM ipam_genres WHERE prefixe = ?`, p.String())
	return err
}

// ErrPasManuel : sous-réseau absent ou trouvé par une source.
var ErrPasManuel = errors.New("seul un sous-réseau créé à la main peut être supprimé")
