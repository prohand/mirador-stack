// SPDX-License-Identifier: GPL-3.0-or-later

package ipam

import (
	"context"
	"database/sql"
	"errors"
	"net/netip"
	"time"
)

// Type d'un sous-réseau (demande du 16/12, SPEC § 229) : une IPv6
// « globale » (2a01:…) d'une machine du LAN n'est pas une « IP publique »
// comme celle d'un VPS, même si elle est joignable depuis Internet quand
// le pare-feu le permet.
//
//   - GenreLAN : réseau local (derrière la box) ;
//   - GenreDMZ : réseau exposé exprès (serveurs ouverts sur Internet) ;
//   - GenreInternet : adresse chez un hébergeur (VPS), lien vers Internet ;
//   - "" : inconnu (ni choisi, ni deviné) : affiché comme avant.
//
// Le type est choisi à la main par un administrateur (table ipam_genres),
// sinon deviné (GenreAuto) :
//
//   - IPv4 : privée → LAN ; publique → Internet ;
//   - IPv6 locale (fc00::/7) → LAN ;
//   - IPv6 globale : on regarde les machines du parc qui y ont une adresse
//     et leurs IPv4 sur la MÊME interface : IPv4 privée → LAN, IPv4
//     publique → Internet (un VPS) ; la majorité l'emporte (Internet à
//     égalité : le plus prudent) ; aucune machine → inconnu.
//
// Coût : une table de quelques lignes, lue avec les sous-réseaux (jointure
// sur la clé). Devinette : un passage sur les adresses déjà en mémoire
// (page IPAM), ou une requête de plus sur la page d'un sous-réseau IPv6.
const (
	GenreLAN      = "lan"
	GenreDMZ      = "dmz"
	GenreInternet = "internet"
)

// GenreValide : valeur acceptée par le formulaire ("" : automatique).
func GenreValide(g string) bool {
	switch g {
	case "", GenreLAN, GenreDMZ, GenreInternet:
		return true
	}
	return false
}

// GenreEffectif : le type choisi, sinon celui deviné.
func (r Reseau) GenreEffectif() string {
	if r.Genre != "" {
		return r.Genre
	}
	return r.GenreAuto
}

// cleIface : une interface d'une machine du parc.
type cleIface struct{ machine, iface string }

// indexV4 : IPv4 des machines du parc, par interface.
func indexV4(as []Adresse) map[cleIface][]netip.Addr {
	out := map[cleIface][]netip.Addr{}
	for _, a := range as {
		if a.Machine != "" && a.IP.Is4() {
			k := cleIface{a.Machine, a.Iface}
			out[k] = append(out[k], a.IP)
		}
	}
	return out
}

// deviner : type d'un sous-réseau d'après ses adresses (dedans) et les
// IPv4 des mêmes interfaces (v4).
func deviner(p netip.Prefix, dedans []Adresse, v4 map[cleIface][]netip.Addr) string {
	switch a := p.Addr(); {
	case privee(a):
		return GenreLAN // IPv4 privée, IPv6 locale (fc00::/7)
	case a.Is4():
		return GenreInternet
	}
	lan, internet := 0, 0
	vu := map[cleIface]bool{}
	for _, x := range dedans {
		k := cleIface{x.Machine, x.Iface}
		if x.Machine == "" || vu[k] {
			continue
		}
		vu[k] = true
		pv, pb := false, false
		for _, ip := range v4[k] {
			if privee(ip) {
				pv = true
			} else {
				pb = true
			}
		}
		switch {
		case pb:
			internet++
		case pv:
			lan++
		}
	}
	switch {
	case internet > 0 && internet >= lan:
		return GenreInternet
	case lan > 0:
		return GenreLAN
	}
	return ""
}

// Exposition d'une adresse (libellé de la liste) :
//
//   - ExpoPrivee : adresse privée (192.168.x.x, fd00::…) ;
//   - ExpoGlobale : adresse publique dans un sous-réseau de type LAN (IPv6
//     globale d'une machine du LAN) : joignable depuis Internet seulement
//     si le pare-feu le permet ;
//   - ExpoPublique : adresse publique ailleurs (VPS, DMZ, réseau inconnu).
const (
	ExpoPrivee   = "privee"
	ExpoGlobale  = "globale"
	ExpoPublique = "publique"
)

// Exposition : voir ExpoPrivee.
func (d *Donnees) Exposition(ip netip.Addr) string {
	if privee(ip) {
		return ExpoPrivee
	}
	if r, ok := d.ReseauDe(ip); ok && r.GenreEffectif() == GenreLAN {
		return ExpoGlobale
	}
	return ExpoPublique
}

// compagnonsV4 : IPv4 des interfaces (machine du parc) qui ont une adresse
// entre debut et fin (page d'un sous-réseau, où les autres adresses ne
// sont pas lues).
func compagnonsV4(ctx context.Context, db *sql.DB, debut, fin []byte) (map[cleIface][]netip.Addr, error) {
	d4, f4 := bornes(netip.MustParsePrefix("0.0.0.0/0"))
	rows, err := db.QueryContext(ctx, `SELECT a.machine, a.interface, a.octets FROM ipam_adresses a
		WHERE a.machine != '' AND a.octets BETWEEN ? AND ?
		AND EXISTS (SELECT 1 FROM ipam_adresses b WHERE b.machine = a.machine AND b.interface = a.interface AND b.octets BETWEEN ? AND ?)`,
		d4, f4, debut, fin)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // lecture seule
	out := map[cleIface][]netip.Addr{}
	for rows.Next() {
		var k cleIface
		var o []byte
		if err := rows.Scan(&k.machine, &k.iface, &o); err != nil {
			return nil, err
		}
		out[k] = append(out[k], depuisOctets(o))
	}
	return out, rows.Err()
}

// ErrGenre : type inconnu.
var ErrGenre = errors.New("type de réseau inconnu")

// EcrireGenre : choisit le type d'un sous-réseau ("" : automatique).
func EcrireGenre(ctx context.Context, x Execer, p netip.Prefix, genre, qui string, t time.Time) error {
	if !GenreValide(genre) {
		return ErrGenre
	}
	if genre == "" {
		_, err := x.ExecContext(ctx, `DELETE FROM ipam_genres WHERE prefixe = ?`, p.Masked().String())
		return err
	}
	_, err := x.ExecContext(ctx, `INSERT INTO ipam_genres(prefixe, genre, par, le) VALUES (?, ?, ?, ?)
		ON CONFLICT(prefixe) DO UPDATE SET genre = excluded.genre, par = excluded.par, le = excluded.le`,
		p.Masked().String(), genre, qui, t.Unix())
	return err
}
