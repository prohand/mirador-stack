// SPDX-License-Identifier: GPL-3.0-or-later

package traficweb

import (
	"context"
	"strconv"
	"testing"
	"time"

	"mirador-stack/internal/protocole"
)

// Erreurs 5xx gardées 24 h (SPEC § 219.17) : borne par machine, lecture
// (filtre, machines permises, perdues), masquage, effacement.
func TestErreurs24h(t *testing.T) {
	db := baseTest(t)
	ctx := context.Background()
	t0 := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	ligne := func(dt time.Duration, site, client string) protocole.DirectLigne {
		return protocole.DirectLigne{T: t0.Add(dt).UnixMilli(), Site: site, Methode: "GET", Chemin: "/x", Code: 503, Duree: -1, Octets: -1,
			Client: client, Logiciel: "curl"}
	}
	if err := EnregistrerErreurs(ctx, db, 1, []protocole.DirectLigne{ligne(-time.Hour, "a.example.org", "198.51.100.7"),
		ligne(-2*time.Hour, "b.example.org", "203.0.113.9")}, 0, t0); err != nil {
		t.Fatal(err)
	}
	if err := EnregistrerErreurs(ctx, db, 2, []protocole.DirectLigne{ligne(-time.Minute, "a.example.org", "198.51.100.8")}, 4, t0); err != nil {
		t.Fatal(err)
	}
	// Toutes, la plus récente d'abord.
	ls, perdues, err := ListerErreurs(ctx, db, 0, "", t0, 10, nil, nil)
	if err != nil || len(ls) != 3 || perdues != 4 || ls[0].Machine != "web2" || ls[2].Site != "b.example.org" {
		t.Fatalf("toutes : %+v, %d, %v", ls, perdues, err)
	}
	// Machine, site, garde, machines permises, limite.
	if ls, _, _ = ListerErreurs(ctx, db, 1, "", t0, 10, nil, nil); len(ls) != 2 {
		t.Errorf("machine : %d", len(ls))
	}
	if ls, _, _ = ListerErreurs(ctx, db, 0, "a.example.org", t0, 10, nil, nil); len(ls) != 2 {
		t.Errorf("site : %d", len(ls))
	}
	if ls, _, _ = ListerErreurs(ctx, db, 0, "", t0, 10, nil, func(l *LigneErreur) bool { return l.Client == "203.0.113.9" }); len(ls) != 1 {
		t.Errorf("garde : %d", len(ls))
	}
	ls, perdues, _ = ListerErreurs(ctx, db, 0, "", t0, 10, func(m string) bool { return m == "web1" }, nil)
	if len(ls) != 2 || perdues != 0 {
		t.Errorf("périmètre : %d lignes, %d perdues", len(ls), perdues)
	}
	if ls, _, _ = ListerErreurs(ctx, db, 0, "", t0, 1, nil, nil); len(ls) != 1 {
		t.Errorf("limite : %d", len(ls))
	}
	// 24 h passées : plus lues ; effacées au prochain envoi de la machine.
	if ls, _, _ = ListerErreurs(ctx, db, 0, "", t0.Add(23*time.Hour+30*time.Minute), 10, nil, nil); len(ls) != 1 {
		t.Errorf("après 23 h 30 : %d", len(ls))
	}
	if err := EnregistrerErreurs(ctx, db, 1, nil, 0, t0.Add(25*time.Hour)); err != nil {
		t.Fatal(err)
	}
	var n int
	db.QueryRow(`SELECT count(*) FROM trafic_web_erreur WHERE machine_id = 1`).Scan(&n) //nolint:errcheck
	if n != 0 {
		t.Errorf("vieilles lignes gardées : %d", n)
	}
	// Borne par machine : au-delà, comptées comme perdues.
	beaucoup := make([]protocole.DirectLigne, MaxErreursMachine+5)
	for i := range beaucoup {
		beaucoup[i] = ligne(-time.Second, "c.example.org", "198.51.100.1")
	}
	if err := EnregistrerErreurs(ctx, db, 1, beaucoup, 0, t0); err != nil {
		t.Fatal(err)
	}
	db.QueryRow(`SELECT count(*) FROM trafic_web_erreur WHERE machine_id = 1`).Scan(&n) //nolint:errcheck
	_, perdues, _ = ListerErreurs(ctx, db, 1, "", t0, 1, nil, nil)
	if n != MaxErreursMachine || perdues != 5 {
		t.Errorf("borne : %d lignes, %d perdues", n, perdues)
	}
	// « Masquer aussi l'historique » : adresses masquées, puis retirées.
	if _, err := MasquerClients(ctx, db, AdressesMasquees); err != nil {
		t.Fatal(err)
	}
	ls, _, _ = ListerErreurs(ctx, db, 2, "", t0, 10, nil, nil)
	if len(ls) != 1 || ls[0].Client != "198.51.100.x" {
		t.Errorf("masquée : %+v", ls)
	}
	if _, err := MasquerClients(ctx, db, AdressesAucune); err != nil {
		t.Fatal(err)
	}
	if ls, _, _ = ListerErreurs(ctx, db, 2, "", t0, 10, nil, nil); len(ls) != 1 || ls[0].Client != "" {
		t.Errorf("retirée : %+v", ls)
	}
	// Effacer (réglage décoché) ; « Effacer les données » aussi.
	if err := EffacerErreurs(ctx, db); err != nil {
		t.Fatal(err)
	}
	if ls, perdues, _ = ListerErreurs(ctx, db, 0, "", t0, 10, nil, nil); len(ls) != 0 || perdues != 0 {
		t.Errorf("effacées : %d, %d", len(ls), perdues)
	}
	EnregistrerErreurs(ctx, db, 2, []protocole.DirectLigne{ligne(-time.Minute, "a", "")}, 1, t0) //nolint:errcheck
	if err := EffacerHeures(ctx, db); err != nil {
		t.Fatal(err)
	}
	if ls, perdues, _ = ListerErreurs(ctx, db, 0, "", t0, 10, nil, nil); len(ls) != 0 || perdues != 0 {
		t.Errorf("effacées avec le trafic web : %d, %d", len(ls), perdues)
	}
}

// BenchmarkErreurs24h : lecture de la vue « Erreurs 5xx (24 h) » au pire
// (20 machines pleines : 100 000 lignes) ; taille en base par ligne.
func BenchmarkErreurs24h(b *testing.B) {
	db := baseTest(b)
	ctx := context.Background()
	t0 := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	for m := int64(1); m <= 20; m++ {
		if m > 2 {
			if _, err := db.Exec(`INSERT INTO machines(id, nom, statut, cree_le) VALUES (?, ?, 'approuvee', 1)`, m, "web"+strconv.FormatInt(m, 10)); err != nil {
				b.Fatal(err)
			}
		}
		ls := make([]protocole.DirectLigne, MaxErreursMachine)
		for i := range ls {
			ls[i] = protocole.DirectLigne{T: t0.Add(-time.Duration(i) * 17 * time.Second).UnixMilli(), Site: "boutique.example.org", Methode: "POST",
				Chemin: "/api/v2/commandes/…/paiement", Code: 502, Duree: 30.001, Octets: 166, Client: "2001:db8:1234:5678:9abc:def0:1234:" + strconv.Itoa(i%9999),
				Logiciel: "Chrome mobile"}
		}
		if err := EnregistrerErreurs(ctx, db, m, ls, 0, t0); err != nil {
			b.Fatal(err)
		}
	}
	var pages, taille int64
	db.QueryRow(`SELECT count(*) FROM dbstat WHERE name LIKE 'trafic_web_erreur%'`).Scan(&pages)                  //nolint:errcheck
	db.QueryRow(`SELECT coalesce(sum(pgsize), 0) FROM dbstat WHERE name LIKE 'trafic_web_erreur%'`).Scan(&taille) //nolint:errcheck
	b.ResetTimer()
	for b.Loop() {
		// Filtre qui ne garde rien : toutes les lignes lues (le pire).
		if _, _, err := ListerErreurs(ctx, db, 0, "", t0, 500, nil, func(l *LigneErreur) bool { return l.Client == "x" }); err != nil {
			b.Fatal(err)
		}
	}
	if taille > 0 {
		b.ReportMetric(float64(taille)/float64(20*MaxErreursMachine), "octets/ligne")
	}
	_ = pages
}
