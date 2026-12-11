// SPDX-License-Identifier: GPL-3.0-or-later

package habitudes

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/tsdb"

	"mirador-stack/internal/server/alertes"
)

// parc : machines simulées sur 14 jours, un point par minute.
//   - web1 : CPU à 10 %, sauf de 2 h à 3 h (sauvegarde : 80 %) ; réseau
//     1 Mo/s ; à partir de debutPic, CPU à 85 % (inhabituel à 15 h) et
//     réseau coupé ;
//   - web2 : 3 jours d'historique seulement (pas d'habitude).
func parc(t testing.TB, maintenant, debutPic time.Time, machines int) *alertes.Lecteur {
	db, err := tsdb.Open(t.TempDir(), nil, nil, tsdb.DefaultOptions(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	noms := []string{"web1", "web2"}
	for i := 2; i < machines; i++ {
		noms = append(noms, "m"+string(rune('a'+i%26))+string(rune('a'+i/26)))
	}
	// Écrit dans l'ordre du temps (la base refuse un point plus ancien que
	// ceux déjà validés), validé toutes les 6 h.
	type compteurs struct{ idle, rx, tx, lu float64 }
	cs := make([]compteurs, len(noms))
	app := db.Appender(context.Background())
	debut := maintenant.Add(-jours * 24 * time.Hour)
	for ts := debut; !ts.After(maintenant); ts = ts.Add(time.Minute) {
		ms := ts.UnixMilli()
		for k, nom := range noms {
			if nom == "web2" && ts.Before(maintenant.Add(-3*24*time.Hour)) {
				continue
			}
			occupe := 0.10
			if ts.Hour() == 2 {
				occupe = 0.80
			}
			debit := 1e6
			if nom == "web1" && !ts.Before(debutPic) {
				occupe, debit = 0.85, 0
			}
			c := &cs[k]
			c.idle += (1 - occupe) * 60
			c.rx += debit * 60
			c.tx += debit / 10 * 60
			c.lu += 1e5 * 60
			ajout := func(v float64, l ...string) {
				if _, err := app.Append(0, labels.FromStrings(append([]string{"instance", nom}, l...)...), ms, v); err != nil {
					t.Fatal(err)
				}
			}
			ajout(c.idle, "__name__", "node_cpu_seconds_total", "cpu", "0", "mode", "idle")
			ajout(4e9, "__name__", "node_memory_MemAvailable_bytes")
			ajout(8e9, "__name__", "node_memory_MemTotal_bytes")
			ajout(c.rx, "__name__", "node_network_receive_bytes_total", "device", "eth0")
			ajout(c.tx, "__name__", "node_network_transmit_bytes_total", "device", "eth0")
			ajout(c.rx*100, "__name__", "node_network_receive_bytes_total", "device", "lo") // ignorée
			ajout(c.lu, "__name__", "node_disk_read_bytes_total", "device", "sda")
			ajout(c.lu, "__name__", "node_disk_written_bytes_total", "device", "sda")
		}
		if ts.Minute() == 0 && ts.Hour()%6 == 0 {
			if err := app.Commit(); err != nil {
				t.Fatal(err)
			}
			app = db.Appender(context.Background())
		}
	}
	if err := app.Commit(); err != nil {
		t.Fatal(err)
	}
	return alertes.NouveauLecteur(db, nil)
}

func suivi(l Lecteur, machines ...string) *Suivi {
	return &Suivi{Lecteur: l, Machines: func(context.Context) []string { return machines },
		Fuseau: func() *time.Location { return time.UTC }}
}

func etatDe(es []Etat, inst, mesure string) (Etat, bool) {
	for _, e := range es {
		if e.Instance == inst && e.Mesure == mesure {
			return e, true
		}
	}
	return Etat{}, false
}

func TestHabitudes(t *testing.T) {
	maintenant := time.Date(2026, 12, 10, 15, 0, 0, 0, time.UTC)
	debutPic := maintenant.Add(-20 * time.Minute)
	s := suivi(parc(t, maintenant, debutPic, 2), "web1", "web2", `bad"nom`)
	ctx := context.Background()
	s.Tour(ctx, maintenant)

	// Habitude de web1 : 10 % l'après-midi, la sauvegarde de 2 h connue.
	h := s.habitudes[cle{"web1", "CPU"}]
	if h == nil {
		t.Fatal("pas d'habitude pour web1")
	}
	if p := h[15]; !p.Connue() || p.Bas < 9 || p.Haut > 11 {
		t.Errorf("habitude de 15 h : %+v", p)
	}
	if p := h[2]; p.Haut < 70 {
		t.Errorf("sauvegarde de 2 h absente de l'habitude : %+v", p)
	}
	if s.habitudes[cle{"web2", "CPU"}] != nil {
		t.Error("habitude avec 3 jours d'historique")
	}

	// Comparaison : CPU à 85 % à 15 h, au-dessus de la limite (10 + 20).
	es := s.Etats(maintenant)
	e, ok := etatDe(es, "web1", "CPU")
	if !ok || e.Valeur < 80 || e.Haut < 29 || e.Haut > 31 {
		t.Fatalf("état CPU de web1 : %+v (%v)", e, es)
	}
	if e.Valeur <= e.Haut {
		t.Error("CPU à 85 % non vu comme inhabituel")
	}
	// Mémoire à 50 % comme d'habitude : sous la limite.
	if e, ok := etatDe(es, "web1", "mémoire"); !ok || e.Valeur > e.Haut || e.Valeur < 49 || e.Valeur > 51 {
		t.Errorf("mémoire : %+v", e)
	}
	// Réseau coupé (habitude 8,8 Mbit/s) : sous la limite basse ; lo ignorée.
	if e, ok := etatDe(es, "web1", "réseau"); !ok || !e.AvecBas || e.Valeur >= e.Bas || e.Bas < 2e6 || e.Bas > 2.3e6 {
		t.Errorf("réseau : %+v", e)
	}
	// Disque sans pic : pas de limite basse.
	if e, ok := etatDe(es, "web1", "disque"); !ok || e.AvecBas || e.Valeur > e.Haut {
		t.Errorf("disque : %+v", e)
	}
	if _, ok := etatDe(es, "web2", "CPU"); ok {
		t.Error("web2 comparée sans habitude")
	}

	// Bande des courbes : habitude de chaque instant.
	x := []int64{maintenant.Add(-13 * time.Hour).Unix(), maintenant.Unix()} // 2 h et 15 h
	bas, haut := s.Bande("web1", "CPU", x)
	if len(bas) != 2 || bas[0] == nil || haut[1] == nil || *haut[0] < 70 || *haut[1] > 11 {
		t.Errorf("bande : %v %v", bas, haut)
	}
	if b, _ := s.Bande("web2", "CPU", x); b != nil {
		t.Error("bande sans habitude")
	}

	// Rythme : pas de recalcul avant 24 h ; comparaison toutes les 5 min.
	avant := s.calculeLe
	s.Tour(ctx, maintenant.Add(2*time.Minute))
	if s.verifieLe != maintenant || s.calculeLe != avant {
		t.Error("tour trop tôt")
	}
	// État trop vieux : plus rendu.
	if s.Etats(maintenant.Add(time.Hour)) != nil {
		t.Error("état périmé rendu")
	}
}

// Filtres : noms douteux écartés, paquets de 20, caractères échappés.
func TestPaquets(t *testing.T) {
	var noms []string
	for i := range 120 {
		noms = append(noms, "m"+string(rune('a'+i%26))+string(rune('a'+i/26)))
	}
	f := paquets(append(noms, `x"y`, "a.b", "a.b"))
	if len(f) != 7 {
		t.Fatalf("%d paquets", len(f))
	}
	if f[0] != `instance=~"a\\.b|maa|mab|mac|mad|mae|mba|mbb|mbc|mbd|mbe|mca|mcb|mcc|mcd|mce|mda|mdb|mdc|mdd"` {
		t.Errorf("premier paquet : %s", f[0])
	}
	if paquets(nil) != nil {
		t.Error("paquets sans machine")
	}
}

// Limites : plancher, écart habituel, baisse seulement si l'habitude est haute.
func TestLimites(t *testing.T) {
	cpu, _ := MesureNommee("CPU")
	if l := cpu.LimiteHaute(Plage{Bas: 10, Haut: 12}); l != 32 {
		t.Errorf("plancher : %v", l)
	}
	if l := cpu.LimiteHaute(Plage{Bas: 10, Haut: 80}); l != 115 {
		t.Errorf("écart habituel : %v", l)
	}
	if _, ok := cpu.LimiteBasse(Plage{Bas: 50, Haut: 60}); ok {
		t.Error("CPU suivi à la baisse")
	}
	res, _ := MesureNommee("réseau")
	if _, ok := res.LimiteBasse(Plage{Bas: 1e6, Haut: 3e6}); ok {
		t.Error("baisse suivie sur un réseau calme")
	}
	if b, ok := res.LimiteBasse(Plage{Bas: 8e6, Haut: 9e6}); !ok || b != 2e6 {
		t.Errorf("limite basse : %v %v", b, ok)
	}
}

// Coût (SPEC § 190) : calcul de l'habitude et comparaison pour 50 machines
// sur 14 jours (un point par minute). Lancé à la main : MIRADOR_MESURE=1.
func TestCoutHabitudes(t *testing.T) {
	if os.Getenv("MIRADOR_MESURE") == "" {
		t.Skip("mesure : MIRADOR_MESURE=1")
	}
	maintenant := time.Date(2026, 12, 10, 15, 0, 0, 0, time.UTC)
	l := parc(t, maintenant, maintenant.Add(time.Hour), 50)
	var noms []string
	noms = append(noms, "web1", "web2")
	for i := 2; i < 50; i++ {
		noms = append(noms, "m"+string(rune('a'+i%26))+string(rune('a'+i/26)))
	}
	ctx := context.Background()
	f := paquets(noms)
	calc := testing.Benchmark(func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			if _, err := suivi(l).calculer(ctx, f, maintenant); err != nil {
				b.Fatal(err)
			}
		}
	})
	s := suivi(l, noms...)
	s.Tour(ctx, maintenant)
	comp := testing.Benchmark(func(b *testing.B) {
		b.ReportAllocs()
		for range b.N {
			if _, err := s.comparer(ctx, f, maintenant); err != nil {
				b.Fatal(err)
			}
		}
	})
	t.Logf("calcul (1 fois par jour) : %v, %d Kio alloués ; comparaison (toutes les 5 min) : %v, %d Kio ; habitudes gardées : %d",
		time.Duration(calc.NsPerOp()), calc.AllocedBytesPerOp()/1024, time.Duration(comp.NsPerOp()), comp.AllocedBytesPerOp()/1024, len(s.habitudes))
}
