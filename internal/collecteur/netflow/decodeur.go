// SPDX-License-Identifier: GPL-3.0-or-later

// Package netflow : réception NetFlow v5 et v9 du collecteur (SPEC § 146).
//
// Le pare-feu (OPNsense) envoie en UDP un résumé de chaque connexion
// (adresses, ports, protocole, octets). Ce paquet le décode (décodeur écrit
// ici, sans dépendance), additionne les octets par adresse et par minute,
// et prépare le résumé envoyé au serveur (protocole.TraficResume).
//
// Rien du contenu des échanges n'est vu : NetFlow ne transporte que des
// compteurs.
package netflow

import (
	"encoding/binary"
	"errors"
	"net/netip"
	"time"
)

// Flux : une connexion vue par l'exportateur, dans un sens.
//
// Octets : envoyés de Src vers Dst. OctetsRetour : de Dst vers Src (champ
// OUT_BYTES du v9, rarement présent ; 0 sinon).
type Flux struct {
	Src, Dst         netip.Addr
	Octets           uint64
	OctetsRetour     uint64
	Proto            uint8
	PortSrc, PortDst uint16
}

// Erreurs de décodage (le paquet entier est ignoré et compté).
var (
	ErrVersion  = errors.New("netflow : version non prise en charge (v5 ou v9 attendue)")
	ErrMalforme = errors.New("netflow : paquet malformé")
)

// Bornes du décodeur (mémoire bornée, quoi que reçoive le collecteur).
const (
	enteteV5       = 24
	enregistrerV5  = 48
	maxFluxV5      = 30 // limite de la norme v5
	enteteV9       = 20
	maxChampsModel = 64  // champs d'un modèle v9
	maxTailleModel = 512 // octets d'un enregistrement décrit par un modèle
	// MaxModeles : modèles v9 gardés par exportateur (toutes « source ID »
	// confondues) ; au-delà, le moins récemment annoncé est oublié.
	MaxModeles = 32
)

// Numéros des champs v9 utiles (RFC 3954, § 8).
const (
	champInBytes  = 1
	champProtocol = 4
	champSrcPort  = 7
	champSrcV4    = 8
	champDstPort  = 11
	champDstV4    = 12
	champOutBytes = 23
	champSrcV6    = 27
	champDstV6    = 28
)

// modele : un modèle v9 « compilé » : position de chaque champ utile dans
// un enregistrement (-1 : absent).
type modele struct {
	taille                     int
	srcV4, dstV4, srcV6, dstV6 int
	in, out                    int // position des compteurs d'octets
	inLong, outLong            int // longueur (1 à 8 octets)
	proto, portSrc, portDst    int
	vu                         time.Time // dernière annonce (oubli du plus ancien)
}

// utile : le modèle donne au moins des adresses et des octets.
func (m *modele) utile() bool {
	return m.in >= 0 && ((m.srcV4 >= 0 && m.dstV4 >= 0) || (m.srcV6 >= 0 && m.dstV6 >= 0))
}

type cleModele struct {
	source uint32 // « source ID » de l'en-tête v9
	id     uint16 // numéro du modèle (256 à 65535)
}

// Bilan : ce que le décodage d'un paquet a donné, pour les mesures.
type Bilan struct {
	SansModele int // blocs de données reçus avant leur modèle (ignorés)
	Incomplets int // blocs dont le modèle n'a pas d'adresses ou d'octets
	Modeles    int // modèles appris dans ce paquet
}

// Decodeur : décodeur d'UN exportateur (ses modèles v9). Pas de verrou :
// utilisé par une seule goroutine (la boucle de lecture UDP).
type Decodeur struct {
	modeles map[cleModele]*modele
}

// NouveauDecodeur prépare un décodeur vide.
func NouveauDecodeur() *Decodeur {
	return &Decodeur{modeles: map[cleModele]*modele{}}
}

// Modeles : nombre de modèles v9 connus.
func (d *Decodeur) Modeles() int { return len(d.modeles) }

// Lire décode un paquet et ajoute ses flux à sortie (réutilisée d'un
// paquet à l'autre : aucune allocation une fois les modèles appris). Paquet
// malformé : sortie rendue telle qu'avant l'appel, erreur.
func (d *Decodeur) Lire(p []byte, maintenant time.Time, sortie []Flux) ([]Flux, Bilan, error) {
	if len(p) < 2 {
		return sortie, Bilan{}, ErrMalforme
	}
	switch binary.BigEndian.Uint16(p) {
	case 5:
		return lireV5(p, sortie)
	case 9:
		return d.lireV9(p, maintenant, sortie)
	}
	return sortie, Bilan{}, ErrVersion
}

// --- NetFlow v5 ---------------------------------------------------------------

// lireV5 : en-tête de 24 octets, puis « count » enregistrements de 48.
func lireV5(p []byte, sortie []Flux) ([]Flux, Bilan, error) {
	if len(p) < enteteV5 {
		return sortie, Bilan{}, ErrMalforme
	}
	n := int(binary.BigEndian.Uint16(p[2:]))
	if n < 1 || n > maxFluxV5 || len(p) < enteteV5+n*enregistrerV5 {
		return sortie, Bilan{}, ErrMalforme
	}
	// Échantillonnage (2 bits de mode, 14 bits d'intervalle) : 1 paquet sur
	// N compté, octets multipliés par N. OPNsense n'échantillonne pas.
	echant := uint64(binary.BigEndian.Uint16(p[22:]) & 0x3fff)
	if binary.BigEndian.Uint16(p[22:])>>14 == 0 || echant < 1 {
		echant = 1
	}
	for i := 0; i < n; i++ {
		r := p[enteteV5+i*enregistrerV5:]
		sortie = append(sortie, Flux{
			Src:     netip.AddrFrom4([4]byte(r[0:4])),
			Dst:     netip.AddrFrom4([4]byte(r[4:8])),
			Octets:  uint64(binary.BigEndian.Uint32(r[20:])) * echant,
			PortSrc: binary.BigEndian.Uint16(r[32:]),
			PortDst: binary.BigEndian.Uint16(r[34:]),
			Proto:   r[38],
		})
	}
	return sortie, Bilan{}, nil
}

// --- NetFlow v9 ---------------------------------------------------------------

// lireV9 : en-tête de 20 octets, puis des blocs (« flowsets ») : 0 =
// modèles, 1 = modèles d'options (ignorés), 256 et plus = données.
func (d *Decodeur) lireV9(p []byte, maintenant time.Time, sortie []Flux) ([]Flux, Bilan, error) {
	var b Bilan
	if len(p) < enteteV9 {
		return sortie, b, ErrMalforme
	}
	avant := len(sortie)
	source := binary.BigEndian.Uint32(p[16:])
	reste := p[enteteV9:]
	for len(reste) > 0 {
		// Rembourrage final (moins qu'un en-tête de bloc) : toléré.
		if len(reste) < 4 {
			break
		}
		id := binary.BigEndian.Uint16(reste)
		long := int(binary.BigEndian.Uint16(reste[2:]))
		if long < 4 || long > len(reste) {
			return sortie[:avant], b, ErrMalforme
		}
		bloc := reste[4:long]
		reste = reste[long:]
		switch {
		case id == 0:
			n, err := d.lireModeles(source, bloc, maintenant)
			b.Modeles += n
			if err != nil {
				return sortie[:avant], b, err
			}
		case id == 1, id < 256:
			// Modèles d'options (1) et numéros réservés (2 à 255) : ignorés.
		default:
			m := d.modeles[cleModele{source, id}]
			switch {
			case m == nil:
				b.SansModele++
			case !m.utile():
				b.Incomplets++
			default:
				sortie = m.lireDonnees(bloc, sortie)
			}
		}
	}
	return sortie, b, nil
}

// lireModeles : un bloc de modèles (un ou plusieurs). Un modèle invalide
// rend le paquet malformé ; ceux d'avant restent appris (sans danger).
func (d *Decodeur) lireModeles(source uint32, bloc []byte, maintenant time.Time) (int, error) {
	n := 0
	for len(bloc) >= 4 {
		id := binary.BigEndian.Uint16(bloc)
		nb := int(binary.BigEndian.Uint16(bloc[2:]))
		if id < 256 || nb < 1 || nb > maxChampsModel || len(bloc) < 4+4*nb {
			return n, ErrMalforme
		}
		m := &modele{srcV4: -1, dstV4: -1, srcV6: -1, dstV6: -1, in: -1, out: -1, proto: -1, portSrc: -1, portDst: -1, vu: maintenant}
		for i := 0; i < nb; i++ {
			typ := binary.BigEndian.Uint16(bloc[4+4*i:])
			long := int(binary.BigEndian.Uint16(bloc[6+4*i:]))
			if long < 1 || m.taille+long > maxTailleModel {
				return n, ErrMalforme
			}
			m.placer(typ, long)
			m.taille += long
		}
		bloc = bloc[4+4*nb:]
		d.apprendre(cleModele{source, id}, m)
		n++
	}
	// Reste de moins de 4 octets : rembourrage.
	return n, nil
}

// placer : retient la position d'un champ utile si sa longueur est celle
// attendue (sinon il est ignoré, comme s'il était absent).
func (m *modele) placer(typ uint16, long int) {
	pos := m.taille
	switch {
	case typ == champSrcV4 && long == 4:
		m.srcV4 = pos
	case typ == champDstV4 && long == 4:
		m.dstV4 = pos
	case typ == champSrcV6 && long == 16:
		m.srcV6 = pos
	case typ == champDstV6 && long == 16:
		m.dstV6 = pos
	case typ == champInBytes && long <= 8:
		m.in, m.inLong = pos, long
	case typ == champOutBytes && long <= 8:
		m.out, m.outLong = pos, long
	case typ == champProtocol && long == 1:
		m.proto = pos
	case typ == champSrcPort && long == 2:
		m.portSrc = pos
	case typ == champDstPort && long == 2:
		m.portDst = pos
	}
}

// apprendre : range un modèle (remplace celui de même numéro). Plein : le
// moins récemment annoncé est oublié (un exportateur réannonce ses modèles
// régulièrement).
func (d *Decodeur) apprendre(k cleModele, m *modele) {
	if _, ok := d.modeles[k]; !ok && len(d.modeles) >= MaxModeles {
		var vieux cleModele
		var t time.Time
		premier := true
		for c, x := range d.modeles {
			if premier || x.vu.Before(t) {
				vieux, t, premier = c, x.vu, false
			}
		}
		delete(d.modeles, vieux)
	}
	d.modeles[k] = m
}

// lireDonnees : enregistrements d'un bloc de données ; le reste trop court
// pour un enregistrement est du rembourrage.
func (m *modele) lireDonnees(bloc []byte, sortie []Flux) []Flux {
	for len(bloc) >= m.taille {
		r := bloc[:m.taille]
		bloc = bloc[m.taille:]
		f := Flux{Octets: entier(r, m.in, m.inLong)}
		if m.out >= 0 {
			f.OctetsRetour = entier(r, m.out, m.outLong)
		}
		// IPv4 d'abord ; IPv6 si le modèle n'a que lui, ou si l'IPv4 est vide.
		if m.srcV4 >= 0 && m.dstV4 >= 0 {
			f.Src = netip.AddrFrom4([4]byte(r[m.srcV4 : m.srcV4+4]))
			f.Dst = netip.AddrFrom4([4]byte(r[m.dstV4 : m.dstV4+4]))
		}
		if m.srcV6 >= 0 && m.dstV6 >= 0 && (!f.Src.IsValid() || f.Src.IsUnspecified() && f.Dst.IsUnspecified()) {
			f.Src = netip.AddrFrom16([16]byte(r[m.srcV6 : m.srcV6+16])).Unmap()
			f.Dst = netip.AddrFrom16([16]byte(r[m.dstV6 : m.dstV6+16])).Unmap()
		}
		if m.proto >= 0 {
			f.Proto = r[m.proto]
		}
		if m.portSrc >= 0 {
			f.PortSrc = binary.BigEndian.Uint16(r[m.portSrc:])
		}
		if m.portDst >= 0 {
			f.PortDst = binary.BigEndian.Uint16(r[m.portDst:])
		}
		sortie = append(sortie, f)
	}
	return sortie
}

// entier : nombre non signé de long octets (1 à 8, ordre réseau).
func entier(r []byte, pos, long int) uint64 {
	var v uint64
	for _, x := range r[pos : pos+long] {
		v = v<<8 | uint64(x)
	}
	return v
}
