// SPDX-License-Identifier: GPL-3.0-or-later

package netflow

import (
	"encoding/binary"
	"errors"
	"math/rand/v2"
	"net/netip"
	"testing"
	"time"
)

// --- Paquets construits pour les essais ---------------------------------------

// fluxV5 : un enregistrement v5.
type fluxV5 struct {
	src, dst         string
	octets           uint32
	portSrc, portDst uint16
	proto            uint8
}

// paquetV5 : en-tête et enregistrements v5 (échantillonnage : 0 = aucun).
func paquetV5(echant uint16, flux ...fluxV5) []byte {
	p := make([]byte, enteteV5+len(flux)*enregistrerV5)
	binary.BigEndian.PutUint16(p, 5)
	binary.BigEndian.PutUint16(p[2:], uint16(len(flux)))
	binary.BigEndian.PutUint32(p[8:], 1_800_000_000)
	binary.BigEndian.PutUint16(p[22:], echant)
	for i, f := range flux {
		r := p[enteteV5+i*enregistrerV5:]
		s, d := netip.MustParseAddr(f.src).As4(), netip.MustParseAddr(f.dst).As4()
		copy(r[0:], s[:])
		copy(r[4:], d[:])
		binary.BigEndian.PutUint32(r[16:], 1)
		binary.BigEndian.PutUint32(r[20:], f.octets)
		binary.BigEndian.PutUint16(r[32:], f.portSrc)
		binary.BigEndian.PutUint16(r[34:], f.portDst)
		r[38] = f.proto
	}
	return p
}

// champ v9 : type et longueur.
type champ struct{ typ, long uint16 }

// modeleV4 : modèle d'OPNsense (ng_netflow) pour l'IPv4, en gros.
var modeleV4 = []champ{{champSrcV4, 4}, {champDstV4, 4}, {15, 4}, {10, 2}, {14, 2}, {2, 4}, {champInBytes, 4},
	{22, 4}, {21, 4}, {champSrcPort, 2}, {champDstPort, 2}, {6, 1}, {champProtocol, 1}, {5, 1}}

// modeleV6 : IPv6, octets sur 8 octets et OUT_BYTES.
var modeleV6 = []champ{{champSrcV6, 16}, {champDstV6, 16}, {champInBytes, 8}, {champOutBytes, 8},
	{champSrcPort, 2}, {champDstPort, 2}, {champProtocol, 1}}

// v9 : constructeur de paquets v9 (blocs ajoutés dans l'ordre).
type v9 struct {
	source uint32
	blocs  [][]byte
}

func (v *v9) modele(id uint16, champs []champ) *v9 {
	b := make([]byte, 4, 8+4*len(champs))
	binary.BigEndian.PutUint16(b, 0)
	b = binary.BigEndian.AppendUint16(b, id)
	b = binary.BigEndian.AppendUint16(b, uint16(len(champs)))
	for _, c := range champs {
		b = binary.BigEndian.AppendUint16(b, c.typ)
		b = binary.BigEndian.AppendUint16(b, c.long)
	}
	binary.BigEndian.PutUint16(b[2:], uint16(len(b)))
	v.blocs = append(v.blocs, b)
	return v
}

// donnees : enregistrements (déjà encodés) d'un modèle, avec rembourrage
// jusqu'à un multiple de 4 octets (comme le font les exportateurs).
func (v *v9) donnees(id uint16, enregistrements ...[]byte) *v9 {
	b := make([]byte, 4)
	binary.BigEndian.PutUint16(b, id)
	for _, e := range enregistrements {
		b = append(b, e...)
	}
	for len(b)%4 != 0 {
		b = append(b, 0)
	}
	binary.BigEndian.PutUint16(b[2:], uint16(len(b)))
	v.blocs = append(v.blocs, b)
	return v
}

func (v *v9) octets() []byte {
	p := make([]byte, enteteV9)
	binary.BigEndian.PutUint16(p, 9)
	binary.BigEndian.PutUint16(p[2:], uint16(len(v.blocs)))
	binary.BigEndian.PutUint32(p[8:], 1_800_000_000)
	binary.BigEndian.PutUint32(p[16:], v.source)
	for _, b := range v.blocs {
		p = append(p, b...)
	}
	return p
}

// enregistrementV4 : un flux selon modeleV4.
func enregistrementV4(src, dst string, octets uint32, portSrc, portDst uint16, proto uint8) []byte {
	r := make([]byte, 0, 45)
	s, d := netip.MustParseAddr(src).As4(), netip.MustParseAddr(dst).As4()
	r = append(r, s[:]...)
	r = append(r, d[:]...)
	r = append(r, 0, 0, 0, 0, 0, 1, 0, 2)    // next hop, interfaces
	r = binary.BigEndian.AppendUint32(r, 10) // paquets
	r = binary.BigEndian.AppendUint32(r, octets)
	r = append(r, 0, 0, 0, 9, 0, 0, 0, 1) // dernier, premier
	r = binary.BigEndian.AppendUint16(r, portSrc)
	r = binary.BigEndian.AppendUint16(r, portDst)
	return append(r, 0x18, proto, 0) // drapeaux TCP, protocole, ToS
}

// enregistrementV6 : un flux selon modeleV6.
func enregistrementV6(src, dst string, octets, retour uint64, portSrc, portDst uint16, proto uint8) []byte {
	s, d := netip.MustParseAddr(src).As16(), netip.MustParseAddr(dst).As16()
	r := append(append([]byte{}, s[:]...), d[:]...)
	r = binary.BigEndian.AppendUint64(r, octets)
	r = binary.BigEndian.AppendUint64(r, retour)
	r = binary.BigEndian.AppendUint16(r, portSrc)
	r = binary.BigEndian.AppendUint16(r, portDst)
	return append(r, proto)
}

var t0 = time.Unix(1_800_000_030, 0)

// --- Essais --------------------------------------------------------------------

func TestV5(t *testing.T) {
	d := NouveauDecodeur()
	p := paquetV5(0,
		fluxV5{"192.168.1.20", "93.184.216.34", 1500, 50000, 443, 6},
		fluxV5{"93.184.216.34", "192.168.1.20", 90000, 443, 50000, 6})
	flux, _, err := d.Lire(p, t0, nil)
	if err != nil || len(flux) != 2 {
		t.Fatalf("%v, %d flux", err, len(flux))
	}
	f := flux[0]
	if f.Src != netip.MustParseAddr("192.168.1.20") || f.Dst != netip.MustParseAddr("93.184.216.34") || f.Octets != 1500 ||
		f.PortSrc != 50000 || f.PortDst != 443 || f.Proto != 6 || f.OctetsRetour != 0 {
		t.Errorf("flux lu : %+v", f)
	}
	// Échantillonnage 1 sur 10 (mode 1) : octets multipliés.
	flux, _, _ = d.Lire(paquetV5(1<<14|10, fluxV5{"10.0.0.1", "1.1.1.1", 100, 1, 53, 17}), t0, nil)
	if len(flux) != 1 || flux[0].Octets != 1000 {
		t.Errorf("échantillonnage : %+v", flux)
	}
	// Malformés : tronqué, compte nul, compte trop grand.
	for nom, mauvais := range map[string][]byte{
		"tronqué":    p[:len(p)-1],
		"en-tête":    p[:10],
		"compte nul": func() []byte { q := append([]byte{}, p...); q[3] = 0; return q }(),
		"compte 31":  func() []byte { q := append([]byte{}, p...); q[3] = 31; return q }(),
	} {
		if flux, _, err := d.Lire(mauvais, t0, nil); !errors.Is(err, ErrMalforme) || len(flux) != 0 {
			t.Errorf("%s : %v, %d flux", nom, err, len(flux))
		}
	}
	if _, _, err := d.Lire([]byte{0, 10, 0, 0}, t0, nil); !errors.Is(err, ErrVersion) {
		t.Errorf("IPFIX (v10) : %v", err)
	}
}

func TestV9Modeles(t *testing.T) {
	d := NouveauDecodeur()
	// Données reçues avant le modèle : ignorées, comptées.
	donnees := (&v9{source: 7}).donnees(256, enregistrementV4("192.168.1.20", "1.1.1.1", 80, 40000, 53, 17)).octets()
	flux, b, err := d.Lire(donnees, t0, nil)
	if err != nil || len(flux) != 0 || b.SansModele != 1 {
		t.Fatalf("avant le modèle : %v %d %+v", err, len(flux), b)
	}
	// Modèle (et modèle d'options, ignoré), puis données dans le même paquet.
	opt := []byte{0, 1, 0, 12, 1, 0, 0, 4, 0, 4, 0, 0} // bloc 1 : options (ignoré)
	p := (&v9{source: 7}).modele(256, modeleV4).octets()
	p = append(p, opt...)
	p = append(p, (&v9{}).donnees(256,
		enregistrementV4("192.168.1.20", "1.1.1.1", 80, 40000, 53, 17),
		enregistrementV4("1.1.1.1", "192.168.1.20", 120, 53, 40000, 17)).blocs[0]...)
	flux, b, err = d.Lire(p, t0, nil)
	if err != nil || len(flux) != 2 || b.Modeles != 1 || d.Modeles() != 1 {
		t.Fatalf("modèle + données : %v %d %+v", err, len(flux), b)
	}
	if f := flux[1]; f.Src != netip.MustParseAddr("1.1.1.1") || f.Octets != 120 || f.PortSrc != 53 || f.Proto != 17 {
		t.Errorf("flux : %+v", f)
	}
	// Paquet suivant : données seules, modèle déjà connu.
	if flux, _, err = d.Lire(donnees, t0, nil); err != nil || len(flux) != 1 {
		t.Errorf("modèle gardé : %v %d", err, len(flux))
	}
	// Autre « source ID » : modèle inconnu pour elle.
	autre := (&v9{source: 8}).donnees(256, enregistrementV4("192.168.1.20", "1.1.1.1", 80, 40000, 53, 17)).octets()
	if flux, b, _ = d.Lire(autre, t0, nil); len(flux) != 0 || b.SansModele != 1 {
		t.Errorf("source ID mélangées : %d flux", len(flux))
	}
	// IPv6, octets sur 8 octets, OUT_BYTES.
	p = (&v9{source: 7}).modele(300, modeleV6).donnees(300, enregistrementV6("fd00::20", "2606:4700::1", 5000, 70000, 51000, 443, 6)).octets()
	if flux, _, err = d.Lire(p, t0, nil); err != nil || len(flux) != 1 || flux[0].OctetsRetour != 70000 || flux[0].Octets != 5000 ||
		flux[0].Src != netip.MustParseAddr("fd00::20") {
		t.Errorf("IPv6 : %v %+v", err, flux)
	}
	// Modèle sans adresses : blocs comptés « incomplets ».
	p = (&v9{source: 7}).modele(301, []champ{{champInBytes, 4}}).donnees(301, []byte{0, 0, 0, 9}).octets()
	if flux, b, _ = d.Lire(p, t0, nil); len(flux) != 0 || b.Incomplets != 1 {
		t.Errorf("modèle incomplet : %d flux, %+v", len(flux), b)
	}
	// Champ de longueur inattendue (adresse sur 3 octets) : ignoré.
	p = (&v9{source: 7}).modele(302, []champ{{champSrcV4, 3}, {champDstV4, 4}, {champInBytes, 4}}).octets()
	if _, _, err = d.Lire(p, t0, nil); err != nil || d.modeles[cleModele{7, 302}].srcV4 != -1 {
		t.Errorf("champ de longueur inattendue : %v", err)
	}
}

// Modèles bornés : au-delà de MaxModeles, le moins récent est oublié.
func TestV9ModelesBornes(t *testing.T) {
	d := NouveauDecodeur()
	for i := 0; i < MaxModeles+10; i++ {
		p := (&v9{source: uint32(i)}).modele(256, modeleV4).octets()
		if _, _, err := d.Lire(p, t0.Add(time.Duration(i)*time.Second), nil); err != nil {
			t.Fatal(err)
		}
	}
	if d.Modeles() != MaxModeles {
		t.Fatalf("%d modèles gardés", d.Modeles())
	}
	if _, ok := d.modeles[cleModele{0, 256}]; ok {
		t.Error("le plus ancien n'a pas été oublié")
	}
	if _, ok := d.modeles[cleModele{uint32(MaxModeles + 9), 256}]; !ok {
		t.Error("le plus récent manque")
	}
}

// Paquets v9 malformés : ignorés en entier (aucun flux), jamais de panique.
func TestV9Malformes(t *testing.T) {
	d := NouveauDecodeur()
	bon := (&v9{source: 1}).modele(256, modeleV4).donnees(256, enregistrementV4("192.168.1.2", "8.8.8.8", 10, 1, 53, 17)).octets()
	if flux, _, err := d.Lire(bon, t0, nil); err != nil || len(flux) != 1 {
		t.Fatalf("paquet de référence : %v", err)
	}
	cas := map[string][]byte{
		"en-tête court":         bon[:12],
		"bloc trop long":        func() []byte { q := append([]byte{}, bon...); binary.BigEndian.PutUint16(q[22:], 2000); return q }(),
		"bloc de longueur 0":    func() []byte { q := append([]byte{}, bon...); binary.BigEndian.PutUint16(q[22:], 0); return q }(),
		"modèle numéro 10":      (&v9{}).modele(10, modeleV4).octets(),
		"modèle sans champ":     (&v9{}).modele(256, nil).octets(),
		"modèle trop grand":     (&v9{}).modele(256, make([]champ, maxChampsModel+1)).octets(),
		"champ de longueur 0":   (&v9{}).modele(256, []champ{{champSrcV4, 0}}).octets(),
		"enregistrement énorme": (&v9{}).modele(256, []champ{{champSrcV4, 4}, {99, 600}}).octets(),
	}
	// Données valides suivies d'un bloc malformé : les flux déjà lus sont rendus.
	q := append([]byte{}, bon...)
	q = append(q, 1, 0, 0, 99)
	cas["données puis bloc malformé"] = q
	for nom, p := range cas {
		sortie := []Flux{{Octets: 1}}
		flux, _, err := d.Lire(p, t0, sortie)
		if err == nil || len(flux) != 1 {
			t.Errorf("%s : %v, %d flux", nom, err, len(flux))
		}
	}
	// Rembourrage final (moins de 4 octets) : accepté.
	if _, _, err := d.Lire(append(append([]byte{}, bon...), 0, 0), t0, nil); err != nil {
		t.Errorf("rembourrage : %v", err)
	}
}

// Octets au hasard et paquets abîmés : jamais de panique (complète le fuzz,
// qui ne tourne que sur demande).
func TestDecodeurHasard(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	d := NouveauDecodeur()
	graines := [][]byte{
		paquetV5(0, fluxV5{"192.168.1.20", "93.184.216.34", 1500, 50000, 443, 6}),
		(&v9{source: 1}).modele(256, modeleV4).donnees(256, enregistrementV4("192.168.1.2", "8.8.8.8", 10, 1, 53, 17)).octets(),
		(&v9{source: 1}).modele(300, modeleV6).donnees(300, enregistrementV6("fd00::20", "2606:4700::1", 5000, 70000, 51000, 443, 6)).octets(),
	}
	var flux []Flux
	for i := 0; i < 200_000; i++ {
		p := append([]byte{}, graines[i%len(graines)]...)
		for j := r.IntN(6); j >= 0; j-- {
			switch r.IntN(3) {
			case 0:
				p[r.IntN(len(p))] = byte(r.IntN(256))
			case 1:
				p = p[:r.IntN(len(p)+1)]
			default:
				p = append(p, byte(r.IntN(256)))
			}
			if len(p) == 0 {
				break
			}
		}
		flux, _, _ = d.Lire(p, t0, flux[:0])
	}
	if d.Modeles() > MaxModeles {
		t.Errorf("%d modèles gardés", d.Modeles())
	}
}

// FuzzLire : go test ./internal/collecteur/netflow/ -run '^$' -fuzz FuzzLire -fuzztime 30s
func FuzzLire(f *testing.F) {
	f.Add(paquetV5(0, fluxV5{"192.168.1.20", "93.184.216.34", 1500, 50000, 443, 6}))
	f.Add((&v9{source: 1}).modele(256, modeleV4).donnees(256, enregistrementV4("192.168.1.2", "8.8.8.8", 10, 1, 53, 17)).octets())
	f.Add((&v9{source: 1}).modele(300, modeleV6).donnees(300, enregistrementV6("fd00::20", "2606:4700::1", 5000, 70000, 51000, 443, 6)).octets())
	d := NouveauDecodeur()
	f.Fuzz(func(t *testing.T, p []byte) {
		flux, _, err := d.Lire(p, t0, nil)
		if err != nil && len(flux) != 0 {
			t.Fatal("flux rendus pour un paquet refusé")
		}
		if d.Modeles() > MaxModeles {
			t.Fatal("modèles non bornés")
		}
		var a Agregat
		a.Max = 100
		a.Ajouter("fw", flux, t0)
		for _, r := range a.Clore(t0.Add(time.Minute)) {
			if err := r.Valider(); err != nil {
				t.Fatal(err)
			}
		}
	})
}
