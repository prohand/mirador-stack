// SPDX-License-Identifier: GPL-3.0-or-later

package traficweb

import (
	"context"
	"database/sql"
	"net/netip"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"
	"time"

	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/base"
)

// Classements horaires (SPEC § 219, lot 3).

func baseTest(t testing.TB) *sql.DB {
	t.Helper()
	db, err := base.Ouvrir(filepath.Join(t.TempDir(), "mirador.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := base.Migrer(context.Background(), db, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO machines(id, nom, statut, cree_le) VALUES (1, 'web1', 'approuvee', 1)`,
		`INSERT INTO machines(id, nom, statut, cree_le) VALUES (2, 'web2', 'approuvee', 1)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	return db
}

// paysTest : 198.51.100.0/24 en France, 203.0.113.0/24 en Allemagne.
func paysTest(a netip.Addr) string {
	switch {
	case netip.MustParsePrefix("198.51.100.0/24").Contains(a):
		return "FR"
	case netip.MustParsePrefix("203.0.113.0/24").Contains(a):
		return "DE"
	}
	return ""
}

func heureTest(h int64, site string, n int) *protocole.TraficWebHeure {
	return &protocole.TraficWebHeure{Heure: h, Sites: []protocole.TraficWebHeureSite{{Site: site, Serveur: "nginx", Requetes: n,
		Chemins:   []protocole.DirectCompte{{Nom: "/", N: n - 10}, {Nom: "/.env", N: 10, E4xx: 10}},
		Clients:   []protocole.DirectCompte{{Nom: "198.51.100.7", N: n - 20}, {Nom: "203.0.113.x", N: 10, E4xx: 10}, {Nom: "192.168.1.2", N: 10}},
		Logiciels: []protocole.DirectCompte{{Nom: "Firefox", N: n}},
		Codes:     []protocole.DirectCompte{{Nom: "200", N: n - 10}, {Nom: "404", N: 10, E4xx: 10}},
	}}}
}

func TestVerifierHeure(t *testing.T) {
	t0 := time.Unix(1_765_000_800, 0).Add(30 * time.Minute) // 30 min dans l'heure
	h := t0.Truncate(time.Hour).Unix()
	if VerifierHeure(h, t0) == nil {
		t.Error("heure en cours acceptée")
	}
	if err := VerifierHeure(h-3600, t0); err != nil {
		t.Error(err)
	}
	// Horloge de l'agent un peu en avance : marge de 5 min.
	if err := VerifierHeure(h, t0.Add(27*time.Minute)); err != nil {
		t.Error("marge d'horloge :", err)
	}
	if VerifierHeure(h-27*3600, t0) == nil {
		t.Error("heure de plus de 26 h acceptée")
	}
}

func TestEnregistrerLireHeures(t *testing.T) {
	db := baseTest(t)
	ctx := context.Background()
	h0 := int64(1_765_000_800)
	for _, x := range []struct {
		m    int64
		h    *protocole.TraficWebHeure
		pays func(netip.Addr) string
	}{
		{1, heureTest(h0, "a.example.org", 100), paysTest},
		{1, heureTest(h0+3600, "a.example.org", 50), paysTest},
		{2, heureTest(h0, "b.example.org", 30), nil}, // GeoIP coupée : pas de pays
	} {
		if err := EnregistrerHeure(ctx, db, x.m, x.h, x.pays, time.UTC); err != nil {
			t.Fatal(err)
		}
	}
	// Heure renvoyée (réponse perdue) : remplace, ne s'ajoute pas.
	if err := EnregistrerHeure(ctx, db, 1, heureTest(h0, "a.example.org", 100), paysTest, time.UTC); err != nil {
		t.Fatal(err)
	}
	debut, fin := time.Unix(h0, 0), time.Unix(h0+2*3600, 0)
	c, err := LireHeures(ctx, db, debut, fin, FiltreHeures{}, 10)
	if err != nil {
		t.Fatal(err)
	}
	if c.Heures != 2 || c.Requetes != 180 || !c.Debut.Equal(debut) || !c.Fin.Equal(fin) {
		t.Fatalf("période : %+v", c)
	}
	if ch := c.Listes[ListeChemins]; len(ch) != 2 || ch[0].Nom != "/" || ch[0].N != 90+40+20 || ch[1].N != 30 || ch[1].E4xx != 30 {
		t.Fatalf("chemins : %+v", ch)
	}
	// Pays : adresses privées écartées, bloc masqué compté.
	if p := c.Listes[ListePays]; len(p) != 2 || p[0].Nom != "FR" || p[0].N != 80+30 || p[1].Nom != "DE" || p[1].N != 20 {
		t.Fatalf("pays : %+v", p)
	}
	// Filtres : machine, site.
	c, _ = LireHeures(ctx, db, debut, fin, FiltreHeures{Machine: 2}, 10)
	if c.Requetes != 30 || c.Heures != 1 || len(c.Listes[ListePays]) != 0 {
		t.Fatalf("machine 2 : %+v", c)
	}
	c, _ = LireHeures(ctx, db, debut, fin, FiltreHeures{Site: "a.example.org", Serveur: "nginx"}, 1)
	if c.Requetes != 150 || len(c.Listes[ListeCodes]) != 1 {
		t.Fatalf("site a, 1 par liste : %+v", c)
	}
	// Carte du monde (SPEC § 242) : tous les pays, même avec 1 par liste.
	if len(c.Listes[ListePays]) != 1 || len(c.Pays) != 2 || c.Pays[0].Nom != "FR" || c.Pays[1].Nom != "DE" {
		t.Fatalf("pays de la carte : liste %+v, carte %+v", c.Listes[ListePays], c.Pays)
	}
	c, _ = LireHeures(ctx, db, debut.Add(-24*time.Hour), debut, FiltreHeures{}, 10)
	if !c.Vide() {
		t.Fatalf("hier : %+v", c)
	}
}

func TestPaysSeulement(t *testing.T) {
	db := baseTest(t)
	ctx := context.Background()
	h := heureTest(1_765_000_800, "a.example.org", 100)
	h.Sites[0].PaysSeulement = true
	if err := EnregistrerHeure(ctx, db, 1, h, paysTest, time.UTC); err != nil {
		t.Fatal(err)
	}
	c, _ := LireHeures(ctx, db, time.Unix(0, 0), time.Unix(2e9, 0), FiltreHeures{}, 10)
	if len(c.Listes[ListeClients]) != 0 || len(c.Listes[ListePays]) != 2 {
		t.Fatalf("adresses non gardées : %+v", c.Listes)
	}
}

func TestMasquerEffacerHeures(t *testing.T) {
	db := baseTest(t)
	ctx := context.Background()
	if err := EnregistrerHeure(ctx, db, 1, heureTest(1_765_000_800, "a.example.org", 100), paysTest, time.UTC); err != nil {
		t.Fatal(err)
	}
	clients := func() []Classement {
		c, _ := LireHeures(ctx, db, time.Unix(0, 0), time.Unix(2e9, 0), FiltreHeures{}, 10)
		return c.Listes[ListeClients]
	}
	if _, err := MasquerClients(ctx, db, AdressesEntieres); err == nil {
		t.Error("réglage « entières » : rien à masquer")
	}
	n, err := MasquerClients(ctx, db, AdressesMasquees)
	if err != nil || n != 2 {
		t.Fatalf("masquer : %d %v", n, err)
	}
	cl := clients()
	if len(cl) != 3 || cl[0].Nom != "198.51.100.x" || cl[1].Nom != "192.168.1.x" || cl[2].Nom != "203.0.113.x" {
		t.Fatalf("après masquage : %+v", cl)
	}
	// Deux adresses du même bloc : fusionnées à la lecture.
	if err := EnregistrerHeure(ctx, db, 1, &protocole.TraficWebHeure{Heure: 1_765_000_800 + 3600, Sites: []protocole.TraficWebHeureSite{{
		Site: "a.example.org", Requetes: 5, Clients: []protocole.DirectCompte{{Nom: "198.51.100.200", N: 5}}}}}, nil, time.UTC); err != nil {
		t.Fatal(err)
	}
	if _, err := MasquerClients(ctx, db, AdressesMasquees); err != nil {
		t.Fatal(err)
	}
	if cl := clients(); cl[0].Nom != "198.51.100.x" || cl[0].N != 85 {
		t.Fatalf("même bloc : %+v", cl)
	}
	if n, err := MasquerClients(ctx, db, AdressesAucune); err != nil || n != 4 || len(clients()) != 0 {
		t.Fatalf("effacer les adresses : %d %v", n, err)
	}
	if err := EffacerHeures(ctx, db); err != nil {
		t.Fatal(err)
	}
	var k int
	_ = db.QueryRow(`SELECT (SELECT count(*) FROM trafic_web_heure) + (SELECT count(*) FROM trafic_web_heure_site) + (SELECT count(*) FROM trafic_web_jour)`).Scan(&k)
	if k != 0 {
		t.Fatalf("%d lignes après effacement", k)
	}
}

// Cumul par jour : égal à la somme des heures ; une heure renvoyée ne
// compte qu'une fois ; masquage appliqué aussi.
func TestCumulJour(t *testing.T) {
	db := baseTest(t)
	ctx := context.Background()
	paris, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Skip("fuseau Europe/Paris absent")
	}
	minuit := time.Date(2026, 12, 10, 0, 0, 0, 0, paris)
	// 23:00 la veille (autre jour), puis 00:00 à 05:00.
	if err := EnregistrerHeure(ctx, db, 1, heureTest(minuit.Add(-time.Hour).Unix(), "a.example.org", 1000), paysTest, paris); err != nil {
		t.Fatal(err)
	}
	for h := range 6 {
		if err := EnregistrerHeure(ctx, db, 1, heureTest(minuit.Add(time.Duration(h)*time.Hour).Unix(), "a.example.org", 100), paysTest, paris); err != nil {
			t.Fatal(err)
		}
	}
	// Renvoi de 03:00 avec d'autres valeurs : remplace.
	if err := EnregistrerHeure(ctx, db, 1, heureTest(minuit.Add(3*time.Hour).Unix(), "a.example.org", 40), paysTest, paris); err != nil {
		t.Fatal(err)
	}
	fin := minuit.Add(6 * time.Hour)
	ph, _ := LireHeures(ctx, db, minuit, fin, FiltreHeures{}, 10)
	pj, err := LireJours(ctx, db, minuit, fin, FiltreHeures{}, 10)
	if err != nil {
		t.Fatal(err)
	}
	if pj.Requetes != 540 || !reflect.DeepEqual(pj.Listes, ph.Listes) {
		t.Fatalf("jour %+v\nheures %+v", pj, ph)
	}
	if c := pj.Listes[ListeChemins]; c[0].N != 5*90+30 {
		t.Fatalf("renvoi compté deux fois : %+v", c)
	}
	// Veille : son propre jour.
	if v, _ := LireJours(ctx, db, minuit.AddDate(0, 0, -1), minuit, FiltreHeures{}, 10); v.Listes[ListeChemins][0].N != 990 {
		t.Fatalf("veille : %+v", v.Listes[ListeChemins])
	}
	// Masquage : appliqué au cumul, blocs fusionnés.
	if _, err := MasquerClients(ctx, db, AdressesMasquees); err != nil {
		t.Fatal(err)
	}
	ph, _ = LireHeures(ctx, db, minuit, fin, FiltreHeures{}, 10)
	pj, _ = LireJours(ctx, db, minuit, fin, FiltreHeures{}, 10)
	if !reflect.DeepEqual(pj.Listes, ph.Listes) || pj.Listes[ListeClients][0].Nom != "198.51.100.x" {
		t.Fatalf("masquage : jour %+v, heures %+v", pj.Listes[ListeClients], ph.Listes[ListeClients])
	}
	if _, err := MasquerClients(ctx, db, AdressesAucune); err != nil {
		t.Fatal(err)
	}
	if pj, _ = LireJours(ctx, db, minuit, fin, FiltreHeures{}, 10); len(pj.Listes[ListeClients]) != 0 {
		t.Fatalf("adresses effacées : %+v", pj.Listes[ListeClients])
	}
}

// BenchmarkLireJours7j : même volume que BenchmarkLireHeures7j.
func BenchmarkLireJours7j(b *testing.B) {
	db := baseTest(b)
	ctx := context.Background()
	h0 := int64(1_765_000_800) - 1_765_000_800%86400
	for i := int64(3); i <= 10; i++ {
		if _, err := db.Exec(`INSERT INTO machines(id, nom, statut, cree_le) VALUES (?, ?, 'approuvee', 1)`, i, "web"+strconv.FormatInt(i, 10)); err != nil {
			b.Fatal(err)
		}
	}
	for m := int64(1); m <= 10; m++ {
		for h := int64(0); h < 7*24; h++ {
			if err := EnregistrerHeure(ctx, db, m, heureLourde(h0+h*3600, m, h), nil, time.UTC); err != nil {
				b.Fatal(err)
			}
		}
	}
	var lignes int
	_ = db.QueryRow(`SELECT count(*) FROM trafic_web_jour`).Scan(&lignes)
	b.ReportMetric(float64(lignes), "lignes_jour")
	b.ResetTimer()
	for b.Loop() {
		if _, err := LireJours(ctx, db, time.Unix(h0, 0), time.Unix(h0+7*24*3600, 0), FiltreHeures{}, 10); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkEnregistrerHeure : une heure de 10 sites (un envoi), listes
// pleines, cumul du jour compris.
func BenchmarkEnregistrerHeure(b *testing.B) {
	db := baseTest(b)
	ctx := context.Background()
	h0 := int64(1_765_000_800)
	i := int64(0)
	for b.Loop() {
		e := heureLourde(h0+i*3600, 1, i)
		e2 := heureLourde(h0+i*3600, 2, i)
		e.Sites = append(e.Sites, e2.Sites...)
		if err := EnregistrerHeure(ctx, db, 1, e, nil, time.UTC); err != nil {
			b.Fatal(err)
		}
		i++
	}
}

// Machine supprimée : ses classements partent avec elle.
func TestHeuresMachineSupprimee(t *testing.T) {
	db := baseTest(t)
	ctx := context.Background()
	if err := EnregistrerHeure(ctx, db, 1, heureTest(1_765_000_800, "a.example.org", 100), nil, time.UTC); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DELETE FROM machines WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	var k int
	_ = db.QueryRow(`SELECT (SELECT count(*) FROM trafic_web_heure) + (SELECT count(*) FROM trafic_web_heure_site) + (SELECT count(*) FROM trafic_web_jour)`).Scan(&k)
	if k != 0 {
		t.Fatalf("%d lignes après suppression de la machine", k)
	}
}

// BenchmarkLireHeures7j : lecture par heures (7 j et 24 h) ; 7 jours, 10 machines × 5 sites, listes pleines.
func BenchmarkLireHeures7j(b *testing.B) {
	db := baseTest(b)
	ctx := context.Background()
	for i := int64(3); i <= 10; i++ {
		if _, err := db.Exec(`INSERT INTO machines(id, nom, statut, cree_le) VALUES (?, ?, 'approuvee', 1)`, i, "web"+strconv.FormatInt(i, 10)); err != nil {
			b.Fatal(err)
		}
	}
	h0 := int64(1_765_000_800)
	for m := int64(1); m <= 10; m++ {
		for h := int64(0); h < 7*24; h++ {
			e := heureLourde(h0+h*3600, m, h)
			if err := EnregistrerHeure(ctx, db, m, e, nil, time.UTC); err != nil {
				b.Fatal(err)
			}
		}
	}
	for _, d := range []int64{7 * 24, 24} {
		b.Run(strconv.FormatInt(d, 10)+"h", func(b *testing.B) {
			fin := h0 + 7*24*3600
			for b.Loop() {
				if _, err := LireHeures(ctx, db, time.Unix(fin-d*3600, 0), time.Unix(fin, 0), FiltreHeures{}, 10); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// heureLourde : 5 sites, 20 entrées par liste, noms qui changent un peu
// d'une heure à l'autre.
func heureLourde(heure, m, h int64) *protocole.TraficWebHeure {
	e := &protocole.TraficWebHeure{Heure: heure}
	for s := 0; s < 5; s++ {
		site := protocole.TraficWebHeureSite{Site: "s" + strconv.Itoa(s) + ".m" + strconv.FormatInt(m, 10) + ".example.org", Serveur: "nginx", Requetes: 10000}
		for i := 0; i < 20; i++ {
			k := strconv.FormatInt(int64(i)+h%7, 10)
			site.Chemins = append(site.Chemins, protocole.DirectCompte{Nom: "/rubrique/page-" + k + ".html", N: 500 - i})
			site.Clients = append(site.Clients, protocole.DirectCompte{Nom: "198.51.100." + k, N: 300 - i})
			site.Logiciels = append(site.Logiciels, protocole.DirectCompte{Nom: "Logiciel " + k, N: 200 - i})
			site.Codes = append(site.Codes, protocole.DirectCompte{Nom: strconv.Itoa(200 + i), N: 100 - i})
		}
		e.Sites = append(e.Sites, site)
	}
	return e
}

// Au plus MaxSitesHeure sites par machine et par heure (SPEC § 303) ; un
// site déjà gardé est toujours remplacé.
func TestSitesParHeure(t *testing.T) {
	db, ctx := baseTest(t), context.Background()
	h := time.Now().Unix()/3600*3600 - 3600
	envoyer := func(machine, h int64, site string, n int) {
		t.Helper()
		if err := EnregistrerHeure(ctx, db, machine, heureTest(h, site, n), paysTest, time.UTC); err != nil {
			t.Fatal(err)
		}
	}
	for i := range MaxSitesHeure + 5 {
		envoyer(1, h, "s"+strconv.Itoa(i)+".example.org", 100)
	}
	envoyer(1, h, "s0.example.org", 250)
	envoyer(1, h-3600, "autre.example.org", 100) // une autre heure
	envoyer(2, h, "autre.example.org", 100)      // une autre machine
	var n, req, total int
	if err := db.QueryRow(`SELECT count(*) FROM trafic_web_heure_site WHERE machine_id = 1 AND heure = ?`, h).Scan(&n); err != nil || n != MaxSitesHeure {
		t.Errorf("sites gardés : %d (%v)", n, err)
	}
	if err := db.QueryRow(`SELECT requetes FROM trafic_web_heure_site WHERE machine_id = 1 AND heure = ? AND site = 's0.example.org'`, h).Scan(&req); err != nil || req != 250 {
		t.Errorf("site renvoyé : %d requêtes (%v)", req, err)
	}
	if err := db.QueryRow(`SELECT count(*) FROM trafic_web_heure_site`).Scan(&total); err != nil || total != MaxSitesHeure+2 {
		t.Errorf("total : %d (%v)", total, err)
	}
}
