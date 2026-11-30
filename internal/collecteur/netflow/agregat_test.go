// SPDX-License-Identifier: GPL-3.0-or-later

package netflow

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"runtime"
	"testing"
	"time"

	"mirador-stack/internal/protocole"
)

func ip(s string) netip.Addr { return netip.MustParseAddr(s) }

// ligne : la ligne genre/cle d'un résumé (nil si absente).
func ligne(r protocole.TraficResume, genre, cle string) *protocole.TraficLigne {
	for i := range r.Lignes {
		if r.Lignes[i].Genre == genre && r.Lignes[i].Cle == cle {
			return &r.Lignes[i]
		}
	}
	return nil
}

// Sens des octets, adresse locale de chaque adresse publique, services.
func TestSensDesOctets(t *testing.T) {
	var a Agregat
	flux := []Flux{
		// PC → serveur web (envoyé) et sa réponse (reçu).
		{Src: ip("192.168.1.20"), Dst: ip("93.184.216.34"), Octets: 2000, Proto: 6, PortSrc: 50000, PortDst: 443},
		{Src: ip("93.184.216.34"), Dst: ip("192.168.1.20"), Octets: 90000, Proto: 6, PortSrc: 443, PortDst: 50000},
		// Le NAS échange moins avec le même serveur.
		{Src: ip("192.168.1.30"), Dst: ip("93.184.216.34"), Octets: 100, Proto: 6, PortSrc: 40000, PortDst: 443},
		// DNS en UDP, avec OUT_BYTES (flux dans les deux sens).
		{Src: ip("192.168.1.20"), Dst: ip("1.1.1.1"), Octets: 60, OctetsRetour: 200, Proto: 17, PortSrc: 53000, PortDst: 53},
		// ICMP, GRE (autre), IPv6 ULA.
		{Src: ip("192.168.1.20"), Dst: ip("8.8.8.8"), Octets: 84, Proto: 1, PortDst: 2048},
		{Src: ip("192.168.1.40"), Dst: ip("8.8.4.4"), Octets: 500, Proto: 47},
		{Src: ip("2606:4700::1"), Dst: ip("fd00::20"), Octets: 7000, Proto: 6, PortSrc: 443, PortDst: 51000},
		// Ignorés : LAN ↔ LAN, public ↔ public, incomplet.
		{Src: ip("192.168.1.20"), Dst: ip("192.168.2.5"), Octets: 1e9, Proto: 6},
		{Src: ip("2a01:e0a::5"), Dst: ip("93.184.216.34"), Octets: 1e9, Proto: 6},
		{Src: ip("192.168.1.20"), Octets: 10},
	}
	if clos := a.Ajouter("fw", flux, t0); len(clos) != 0 {
		t.Fatalf("minute close trop tôt : %+v", clos)
	}
	if clos := a.Clore(t0.Add(20 * time.Second)); len(clos) != 0 {
		t.Fatal("minute pas finie, close quand même")
	}
	clos := a.Clore(t0.Add(40 * time.Second))
	if len(clos) != 1 {
		t.Fatalf("%d résumés", len(clos))
	}
	r := clos[0]
	if err := r.Valider(); err != nil {
		t.Fatal(err)
	}
	if r.Debut != 1_800_000_000-1_800_000_000%60 || r.Duree != 60 || r.Exportateur != "fw" {
		t.Errorf("fenêtre : %d %d %q", r.Debut, r.Duree, r.Exportateur)
	}
	attendu := []struct {
		genre, cle, local string
		recu, envoye      uint64
	}{
		{"lan", "192.168.1.20", "", 90000 + 200, 2000 + 60 + 84},
		{"lan", "192.168.1.30", "", 0, 100},
		{"lan", "fd00::20", "", 7000, 0},
		{"internet", "93.184.216.34", "192.168.1.20", 90000, 2100},
		{"internet", "1.1.1.1", "192.168.1.20", 200, 60},
		{"service", "tcp/443", "", 97000, 2100},
		{"service", "udp/53", "", 200, 60},
		{"service", "icmp/0", "", 0, 84},
		{"service", "autre/0", "", 0, 500},
	}
	for _, x := range attendu {
		l := ligne(r, x.genre, x.cle)
		if l == nil || l.Recu != x.recu || l.Envoye != x.envoye || l.Local != x.local {
			t.Errorf("%s %s : %+v (attendu reçu %d, envoyé %d, local %q)", x.genre, x.cle, l, x.recu, x.envoye, x.local)
		}
	}
	if ligne(r, "lan", "192.168.2.5") != nil || ligne(r, "internet", "2a01:e0a::5") != nil {
		t.Error("flux LAN ↔ LAN ou public ↔ public compté")
	}
	if a.Comptes.Load() != 7 || a.Ignores[0].Load() != 1 || a.Ignores[1].Load() != 1 || a.Ignores[2].Load() != 1 {
		t.Errorf("comptés %d, ignorés %d/%d/%d", a.Comptes.Load(), a.Ignores[0].Load(), a.Ignores[1].Load(), a.Ignores[2].Load())
	}
	// Lignes rangées des plus grosses aux plus petites dans chaque genre.
	if r.Lignes[0].Cle != "192.168.1.20" {
		t.Errorf("ordre : %+v", r.Lignes[0])
	}
}

// Changement de minute par un paquet : la minute d'avant part ; un
// exportateur par résumé.
func TestMinuteSuivante(t *testing.T) {
	var a Agregat
	f := []Flux{{Src: ip("192.168.1.20"), Dst: ip("1.1.1.1"), Octets: 10, Proto: 17, PortDst: 53}}
	a.Ajouter("fw", f, t0)
	a.Ajouter("fw2", f, t0)
	clos := a.Ajouter("fw", f, t0.Add(time.Minute))
	if len(clos) != 2 || clos[0].Exportateur != "fw" || clos[1].Exportateur != "fw2" {
		t.Fatalf("résumés : %+v", clos)
	}
	clos = a.Clore(t0.Add(2 * time.Minute))
	if len(clos) != 1 || clos[0].Debut != minute(t0)+60 {
		t.Fatalf("minute suivante : %+v", clos)
	}
	// Rien compté (que du LAN ↔ LAN) : pas de résumé.
	a.Ajouter("fw", []Flux{{Src: ip("192.168.1.20"), Dst: ip("192.168.1.1"), Octets: 10}}, t0.Add(3*time.Minute))
	if clos = a.Clore(t0.Add(4 * time.Minute)); len(clos) != 0 {
		t.Errorf("résumé vide envoyé : %+v", clos)
	}
}

// 50 plus grosses lignes par genre, le reste compté ; le résumé le plus gros
// possible tient dans la taille acceptée par le serveur.
func TestTop50(t *testing.T) {
	var a Agregat
	var flux []Flux
	for i := 1; i <= 80; i++ {
		flux = append(flux, Flux{Src: ip(fmt.Sprintf("fd00::ffff:%x", i)), Dst: ip(fmt.Sprintf("2606:4700:%x::%x", i, i)),
			Octets: uint64(i) * 1000, OctetsRetour: protocole.MaxOctetsTraficLigne + 5, Proto: 6, PortDst: uint16(1000 + i)})
	}
	a.Ajouter("pare-feu-du-bureau", flux, t0)
	clos := a.Clore(t0.Add(time.Minute))
	if len(clos) != 1 {
		t.Fatal("pas de résumé")
	}
	r := clos[0]
	if err := r.Valider(); err != nil {
		t.Fatal(err)
	}
	if len(r.Lignes) != 150 || a.LignesPerdues.Load() != 90 {
		t.Errorf("%d lignes, %d perdues", len(r.Lignes), a.LignesPerdues.Load())
	}
	// Plafond : jamais au-delà de la borne du serveur.
	if l := ligne(r, "lan", "fd00::ffff:50"); l == nil || l.Recu != protocole.MaxOctetsTraficLigne {
		t.Errorf("plus grosse ligne gardée ? %+v", l)
	}
	if ligne(r, "lan", "fd00::ffff:1") != nil {
		t.Error("une petite ligne a été gardée")
	}
	corps, _ := json.Marshal(r)
	if len(corps) > protocole.MaxTaillePosteTrafic/2 {
		t.Errorf("résumé de %d octets (borne du serveur %d)", len(corps), protocole.MaxTaillePosteTrafic)
	}
	t.Logf("résumé le plus gros : %d octets en JSON", len(corps))
}

// Mémoire bornée : au-delà de Max entrées, flux ignorés et comptés.
func TestAdressesBornees(t *testing.T) {
	a := Agregat{Max: 100}
	for i := 0; i < 1000; i++ {
		a.Ajouter("fw", []Flux{{Src: ip(fmt.Sprintf("10.0.%d.%d", i/250, i%250+1)), Dst: ip(fmt.Sprintf("8.%d.%d.1", i/250, i%250)), Octets: 1, Proto: 6, PortDst: 443}}, t0)
	}
	if n := a.Entrees(); n > 100 {
		t.Fatalf("%d entrées suivies (borne 100)", n)
	}
	if a.Ignores[3].Load() == 0 || a.Comptes.Load()+a.Ignores[3].Load() != 1000 {
		t.Errorf("comptés %d, pleins %d", a.Comptes.Load(), a.Ignores[3].Load())
	}
	// Adresses déjà suivies : toujours comptées, même quand c'est plein.
	avant := a.Comptes.Load()
	a.Ajouter("fw", []Flux{{Src: ip("10.0.0.1"), Dst: ip("8.0.0.1"), Octets: 1, Proto: 6, PortDst: 443}}, t0)
	if a.Comptes.Load() != avant+1 {
		t.Error("flux d'adresses connues refusé")
	}
	a.Clore(t0.Add(time.Minute))
	if a.Entrees() != 0 || a.Suivies.Load() > 100 {
		t.Errorf("après la minute : %d entrées, %d suivies", a.Entrees(), a.Suivies.Load())
	}
}

// Mémoire au pire : MaxEntrees entrées (adresses publiques toutes
// différentes), mesurée pour PROGRES.md.
func TestMemoireAuPire(t *testing.T) {
	if testing.Short() {
		t.Skip("mesure")
	}
	var avant, apres runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&avant)
	var a Agregat
	flux := make([]Flux, 0, 20)
	for i := 0; i < MaxEntrees; i++ {
		flux = flux[:0]
		for j := 0; j < 20; j++ {
			k := i*20 + j
			flux = append(flux, Flux{Src: ip(fmt.Sprintf("10.%d.%d.%d", k>>16&255, k>>8&255, k&255)),
				Dst: netip.AddrFrom4([4]byte{11, byte(k >> 16), byte(k >> 8), byte(k)}), Octets: uint64(k), Proto: 6, PortDst: uint16(k)})
		}
		a.Ajouter("fw", flux, t0)
		if a.Ignores[3].Load() > 0 {
			break
		}
	}
	runtime.GC()
	runtime.ReadMemStats(&apres)
	tas := int64(apres.HeapAlloc) - int64(avant.HeapAlloc)
	t.Logf("%d entrées suivies : %.1f Mio de tas (%.0f octets par entrée)", a.Entrees(), float64(tas)/(1<<20), float64(tas)/float64(a.Entrees()))
	if tas > 8<<20 {
		t.Errorf("mémoire au pire : %d octets", tas)
	}
	runtime.KeepAlive(&a)
}
