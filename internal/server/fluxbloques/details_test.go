// SPDX-License-Identifier: GPL-3.0-or-later

package fluxbloques

import (
	"context"
	"fmt"
	"math/rand/v2"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/base"
	"mirador-stack/internal/server/stockage"
)

// Ports et règles d'une adresse (SPEC § 543) : la somme est toujours celle des
// blocages comptés, même au-delà des bornes et pour l'historique d'avant.
func TestPortsAdresse(t *testing.T) {
	db, err := base.Ouvrir(filepath.Join(t.TempDir(), "flux.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	h0 := time.Date(2026, 12, 28, 10, 5, 0, 0, time.UTC)
	horloge := h0
	ouvrir := func(detail bool) *Magasin {
		m, err := Nouveau(context.Background(), Options{DB: db, Detail: detail, Maintenant: func() time.Time { return horloge }})
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	ip := "203.0.113.7"
	bloquer := func(m *Magasin, pf, regle string, port, n int) {
		m.Recevoir(pf, protocole.FluxBloque{IP: netip.MustParseAddr(ip), Proto: "tcp", Port: port, N: n, Regle: regle}, horloge)
	}
	m := ouvrir(false) // une version d'avant : aucun port gardé
	bloquer(m, "fw", "règle 81", 22, 7)
	m.Ecrire(t.Context(), true)
	horloge = h0.Add(time.Hour)
	m = ouvrir(true)
	bloquer(m, "fw", "règle 81", 22, 10)
	bloquer(m, "fw", "règle 82", 22, 3)
	bloquer(m, "vps", "DROP_IN:", 443, 30)
	m.Ecrire(t.Context(), true)
	horloge = horloge.Add(10 * time.Minute)
	m = ouvrir(true) // redémarrage dans la même heure : rien de compté deux fois
	bloquer(m, "fw", "règle 81", 22, 1)
	m.Ecrire(t.Context(), true)
	lire := func(max int) (s string) {
		l, err := m.PortsAdresse(t.Context(), ip, h0.Add(-time.Hour), horloge, max)
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range l {
			s += fmt.Sprintf("%s %s %s %d|", x.PareFeu, x.Port, x.Regle, x.N)
		}
		return s
	}
	if s := lire(10); s != "vps tcp/443 DROP_IN: 30|fw tcp/22 règle 81 11|fw tcp/22 règle 82 3|fw   7|" {
		t.Error(s)
	}
	// La ligne sans port date de l'heure d'avant les détails, pas de la dernière.
	if l, err := m.PortsAdresse(t.Context(), ip, h0.Add(-time.Hour), horloge, 10); err != nil || len(l) != 4 || l[3].Le != h0.Truncate(time.Hour).Unix() || l[1].Le != horloge.Truncate(time.Hour).Unix() {
		t.Errorf("heures : %+v %v", l, err)
	}
	if s := lire(1); s != "vps tcp/443 DROP_IN: 30|fw tcp/22 règle 81 11|fw   10|" {
		t.Error(s)
	}
	// Balayage de ports : 6 gardés par heure, le reste en une ligne.
	horloge = h0.Add(3 * time.Hour)
	for p := 1; p <= 500; p++ {
		bloquer(m, "fw", "", p, 1)
	}
	if n := len(m.heure.details); n != maxDetailIP {
		t.Errorf("%d détails en mémoire", n)
	}
	m.Ecrire(t.Context(), true)
	var lignes int
	if err := db.QueryRow(`SELECT count(*) FROM heures WHERE genre = 'd' AND heure = ?`, horloge.Truncate(time.Hour).Unix()).Scan(&lignes); err != nil || lignes != garderDetail {
		t.Errorf("%d lignes, %v", lignes, err)
	}
	l, err := m.PortsAdresse(t.Context(), ip, horloge, horloge, 10)
	if err != nil || len(l) != garderDetail+1 || l[garderDetail].N != 500-garderDetail || l[garderDetail].Port != "" {
		t.Errorf("%+v %v", l, err)
	}
	if l, err := m.PortsAdresse(t.Context(), "203.0.113.99", h0, horloge, 10); err != nil || l != nil {
		t.Errorf("%+v %v", l, err)
	}
	horloge = h0.Add(9 * 24 * time.Hour)
	m.Nettoyer(t.Context())
	if err := db.QueryRow(`SELECT count(*) FROM heures WHERE genre = 'd'`).Scan(&lignes); err != nil || lignes != 0 {
		t.Errorf("%d lignes après 9 jours, %v", lignes, err)
	}
}

// Un ping bloqué (pas de port) est noté « icmp » (SPEC § 547).
func TestICMPNote(t *testing.T) {
	db, err := base.Ouvrir(filepath.Join(t.TempDir(), "flux.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	h := time.Date(2026, 12, 29, 22, 18, 0, 0, time.UTC)
	e, _ := Nouveau(context.Background(), Options{DB: db, Detail: true, Maintenant: func() time.Time { return h }})
	so, _ := Nouveau(context.Background(), Options{Maintenant: func() time.Time { return h }})
	f := NouveauFlux(e, so)
	f.Lignes(false, []stockage.Ligne{{T: h.UnixMilli(), Msg: "[12345.6] DROP_IN: IN=eth0 OUT= MAC=00 SRC=45.143.203.10 DST=1.2.3.4 LEN=84 TOS=0x00 PREC=0x00 TTL=50 ID=1 PROTO=ICMP TYPE=8 CODE=0 ID=1 SEQ=2",
		Champs: map[string]string{"host": "proxy", "ident": "kernel"}}})
	e.Ecrire(t.Context(), true)
	l, err := e.PortsAdresse(t.Context(), "45.143.203.10", h, h, 10)
	if err != nil || len(l) != 1 || l[0].Port != "icmp" {
		t.Errorf("ICMP pas noté : %+v %v", l, err)
	}
}

// TestMesureDetails : 7 jours, 3 000 adresses et 20 000 blocages par heure.
// Lancé à la main : MESURE=1 go test -run TestMesureDetails -v
func TestMesureDetails(t *testing.T) {
	if os.Getenv("MESURE") == "" {
		t.Skip("MESURE=1 pour lancer la mesure")
	}
	for _, detail := range []bool{false, true} {
		chemin := filepath.Join(t.TempDir(), "flux.db")
		db, err := base.Ouvrir(chemin)
		if err != nil {
			t.Fatal(err)
		}
		horloge := time.Date(2026, 12, 20, 0, 30, 0, 0, time.UTC)
		m, err := Nouveau(t.Context(), Options{DB: db, Detail: detail, Maintenant: func() time.Time { return horloge }})
		if err != nil {
			t.Fatal(err)
		}
		r := rand.New(rand.NewPCG(1, 2)) // #nosec G404 -- données de test
		var recevoir, ecrire time.Duration
		n := 0
		for range 7 * 24 {
			d := time.Now()
			for range 20_000 {
				x := r.IntN(3000)
				if r.IntN(2) == 0 {
					x = r.IntN(60) // les insistantes
				}
				n = max(n, len(m.heure.details))
				m.Recevoir([]string{"fw", "vps1", "vps2"}[r.IntN(3)], protocole.FluxBloque{IP: netip.AddrFrom4([4]byte{45, 143, byte(x >> 8), byte(x)}), Proto: "tcp", // #nosec G115 -- x < 3000
					Port: []int{22, 23, 445, 3389, 8080, 1 + r.IntN(60000)}[r.IntN(6)], N: 1, Regle: "DROP_IN:"}, horloge)
			}
			recevoir += time.Since(d)
			horloge = horloge.Add(time.Hour)
			d = time.Now()
			m.Ecrire(t.Context(), false)
			ecrire += time.Since(d)
		}
		_, _ = db.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`)
		info, err := os.Stat(chemin)
		if err != nil {
			t.Fatal(err)
		}
		d := time.Now()
		l, err := m.PortsAdresse(t.Context(), "45.143.0.7", horloge.Add(-7*24*time.Hour), horloge, 10)
		t.Logf("détail %v : %.1f Mo, %d détails en mémoire au plus, %v par blocage, %v par écriture d'une heure ; lecture %v, %d lignes, %v",
			detail, float64(info.Size())/1e6, n, recevoir/(7*24*20_000), ecrire/(7*24), time.Since(d).Round(time.Microsecond), len(l), err)
		_ = db.Close()
	}
}
