// SPDX-License-Identifier: GPL-3.0-or-later

// Package ipam : adresses IP du parc (demande du 08/12, maquette validée,
// SPEC § 158), pour remplacer phpIPAM. Tout est rempli tout seul à partir
// des données déjà reçues ; la seule saisie est une note par adresse ou par
// sous-réseau.
//
// Sources (étape 1) :
//   - agents : adresses de leurs interfaces, avec le préfixe et la MAC
//     (série mirador_adresse_info, étiquettes « prefixe » et « mac » envoyées
//     seulement quand l'IPAM est activé) ;
//   - appareils UniFi : IP, MAC et nom des bornes, switchs et passerelles
//     (série unpoller_device_info, déjà reçue).
//
// Fonction désactivable (désactivée par défaut) : désactivée, rien n'est lu
// ni écrit, les agents n'envoient rien de plus, la page n'existe pas.
//
// Coût : un tour toutes les 5 minutes (deux requêtes instantanées, une
// transaction) ; aucune donnée gardée en mémoire entre deux tours.
package ipam

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"strings"
)

// Cle : réglages de l'IPAM dans la table reglages.
const Cle = "ipam"

// cleEtat : état du dernier tour (sources lues, nombres, erreur).
const cleEtat = "ipam_etat"

// Sources (bits de la colonne sources).
const (
	SourceAgent  = 1
	SourceUniFi  = 2
	toutesSource = SourceAgent | SourceUniFi
)

// Reglages : réglés dans Réglages › Adresses IP.
type Reglages struct {
	Actif bool `json:"actif"`
	// Sources lues.
	Agents bool `json:"agents"`
	UniFi  bool `json:"unifi"`
	// LibreJours : une adresse pas vue depuis ce nombre de jours compte
	// comme libre (elle reste listée, grisée).
	LibreJours int `json:"libre_jours"`
	// PleinPct : sous-réseau « presque plein » à partir de ce taux.
	PleinPct int `json:"plein_pct"`
	// HistoriqueJours : une adresse pas vue depuis ce nombre de jours est
	// effacée (ses notes restent).
	HistoriqueJours int `json:"historique_jours"`
}

// Defaut : désactivé ; sources cochées pour le jour où il est activé.
func Defaut() Reglages {
	return Reglages{Agents: true, UniFi: true, LibreJours: 30, PleinPct: 90, HistoriqueJours: 90}
}

// Valider : bornes des réglages.
func (r Reglages) Valider() error {
	switch {
	case r.LibreJours < 1 || r.LibreJours > 365:
		return errors.New("adresse libre après 1 à 365 jours")
	case r.PleinPct < 50 || r.PleinPct > 100:
		return errors.New("« presque plein » entre 50 et 100 %")
	case r.HistoriqueJours < 7 || r.HistoriqueJours > 730:
		return errors.New("historique de 7 à 730 jours")
	case r.HistoriqueJours < r.LibreJours:
		return errors.New("l'historique doit être au moins aussi long que le délai « libre »")
	}
	return nil
}

// Lire : réglages en base (défaut s'ils sont absents ou abîmés).
func Lire(ctx context.Context, db *sql.DB) (Reglages, error) {
	r := Defaut()
	var s string
	err := db.QueryRowContext(ctx, `SELECT valeur FROM reglages WHERE cle = ?`, Cle).Scan(&s)
	if errors.Is(err, sql.ErrNoRows) {
		return r, nil
	}
	if err != nil {
		return Defaut(), err
	}
	dec := json.NewDecoder(strings.NewReader(s))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil || r.Valider() != nil {
		return Defaut(), fmt.Errorf("réglages de l'IPAM abîmés en base")
	}
	return r, nil
}

// Actif : l'IPAM est-il activé ? (faux si la base ne répond pas).
func Actif(ctx context.Context, db *sql.DB) bool {
	r, err := Lire(ctx, db)
	return err == nil && r.Actif
}

// Limites : plafonds tirés de la taille du parc (évolutif, comme
// config.DimensionsPour) : 100 adresses par machine, 5 000 au moins ;
// 4 sous-réseaux par machine, 200 au moins.
type Limites struct {
	Adresses int
	Reseaux  int
}

// LimitesPour : plafonds pour n machines.
func LimitesPour(n int) Limites {
	return Limites{Adresses: max(5000, n*100), Reseaux: max(200, n*4)}
}

// Taille de la page de la liste d'adresses.
const ParPage = 200

// --- Adresses sur 16 octets ---------------------------------------------------------

// octets : adresse sur 16 octets (IPv4 écrite dans IPv6), pour le tri et
// les plages.
func octets(a netip.Addr) []byte {
	b := a.Unmap().As16() // IPv4 : ::ffff:a.b.c.d
	return b[:]
}

// depuisOctets : inverse de octets.
func depuisOctets(b []byte) netip.Addr {
	if len(b) != 16 {
		return netip.Addr{}
	}
	return netip.AddrFrom16([16]byte(b)).Unmap()
}

// bornes : première et dernière adresse d'un préfixe (16 octets).
func bornes(p netip.Prefix) (debut, fin []byte) {
	p = p.Masked()
	d := p.Addr()
	b := d.As16()
	bits := p.Bits()
	if d.Is4() {
		bits += 96
	}
	f := b
	for i := bits; i < 128; i++ {
		f[i/8] |= 1 << (7 - i%8)
	}
	return octets(d), octets(netip.AddrFrom16(f))
}

// taille : nombre d'adresses utilisables (IPv4 : sans réseau ni diffusion
// au-dessous de /31) ; -1 pour un IPv6 (on compte seulement les vues).
func taille(p netip.Prefix) int {
	if !p.Addr().Is4() {
		return -1
	}
	n := 1 << (32 - p.Bits())
	if p.Bits() <= 30 {
		n -= 2
	}
	return n
}

// ReseauGarde : un préfixe envoyé par un agent devient-il un sous-réseau ?
// IPv4 de /8 à /30, IPv6 de /32 à /64 (un /128 ou un /32 IPv4 n'est que
// l'adresse elle-même).
func ReseauGarde(p netip.Prefix) bool {
	if p.Addr().Is4() {
		return p.Bits() >= 8 && p.Bits() <= 30
	}
	return p.Bits() >= 32 && p.Bits() <= 64
}

// privee : réseau privé (RFC 1918, ULA, CGNAT) : toujours gardé. Un réseau
// public (VPS chez un hébergeur) n'est gardé que si deux machines du parc
// au moins y sont : sinon ce n'est que le réseau de l'hébergeur.
func privee(a netip.Addr) bool {
	a = a.Unmap()
	return a.IsPrivate() || cgnat.Contains(a)
}

var cgnat = netip.MustParsePrefix("100.64.0.0/10")
