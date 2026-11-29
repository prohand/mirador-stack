// SPDX-License-Identifier: GPL-3.0-or-later

package notif

import (
	"context"
	"testing"
	"time"

	"mirador-stack/internal/server/alertes"
)

func TestHeuresCalmesPlage(t *testing.T) {
	paris, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Skip("fuseau Europe/Paris absent")
	}
	nuit := HeuresCalmesDefaut() // 22:00 – 07:00
	midi := HeuresCalmes{Actif: true, Debut: "12:00", Fin: "14:00"}
	cas := []struct {
		h     HeuresCalmes
		heure string
		dans  bool
	}{
		{nuit, "21:59", false}, {nuit, "22:00", true}, {nuit, "23:30", true},
		{nuit, "00:00", true}, {nuit, "06:59", true}, {nuit, "07:00", false}, {nuit, "12:00", false},
		{midi, "11:59", false}, {midi, "12:00", true}, {midi, "13:59", true}, {midi, "14:00", false},
		{HeuresCalmes{Debut: "22:00", Fin: "07:00"}, "23:00", false}, // désactivées
	}
	for _, c := range cas {
		h, _ := time.Parse("15:04", c.heure)
		quand := time.Date(2026, 11, 29, h.Hour(), h.Minute(), 0, 0, paris)
		// L'heure est donnée en UTC : la plage est lue dans le fuseau.
		if got := c.h.Contient(quand.UTC(), paris); got != c.dans {
			t.Errorf("%+v à %s : %v, attendu %v", c.h, c.heure, got, c.dans)
		}
	}
}

func TestHeuresCalmesValidation(t *testing.T) {
	for _, h := range []HeuresCalmes{
		{Debut: "22h", Fin: "07:00"}, {Debut: "22:00", Fin: "25:00"}, {Debut: "08:00", Fin: "08:00"}, {Debut: "", Fin: ""},
	} {
		if h.Valider() == nil {
			t.Errorf("%+v accepté", h)
		}
	}
	r := ReglagesDefaut()
	r.HeuresCalmes = &HeuresCalmes{Actif: false, Debut: "xx", Fin: "07:00"}
	if r.Valider() == nil {
		t.Error("heure fausse acceptée dans les réglages, même désactivées")
	}
	if err := HeuresCalmesDefaut().Valider(); err != nil {
		t.Error(err)
	}
}

// Des réglages enregistrés avant la 0.6.36 (sans heures calmes) gardent le
// défaut : 22 h – 7 h activées.
func TestHeuresCalmesAnciensReglages(t *testing.T) {
	db := baseTest(t)
	ctx := context.Background()
	if _, err := db.ExecContext(ctx, `INSERT INTO reglages (cle, valeur, modifie_le) VALUES ('notifications', ?, 0)`,
		`{"mode":"ombre","grouper_par":["alertname"],"routes":{"critical":{"attente":"10s","intervalle":"5m","rappel":"2h","son":true},`+
			`"warning":{"attente":"30s","intervalle":"5m","rappel":"12h","son":true},"info":{"attente":"30s","intervalle":"5m","rappel":"12h","son":false}},`+
			`"regles_panne":[],"fuseau":"Europe/Paris","canaux":{"principal":"telegram","tous":[]}}`); err != nil {
		t.Fatal(err)
	}
	r, err := LireReglages(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if r.HeuresCalmes == nil || !r.HeuresCalmes.Actif || r.HeuresCalmes.Debut != "22:00" || r.HeuresCalmes.Fin != "07:00" {
		t.Fatalf("heures calmes : %+v", r.HeuresCalmes)
	}
}

// De bout en bout : la nuit, un avertissement (son demandé) part sans son ;
// une critique sonne toujours ; le jour, l'avertissement sonne.
func TestHeuresCalmesMessages(t *testing.T) {
	b := nouveauBanc(t)
	ctx := context.Background()
	r, err := LireReglages(ctx, b.db)
	if err != nil {
		t.Fatal(err)
	}
	ro := r.Routes[alertes.Avertissement]
	ro.Son = true
	r.Routes[alertes.Avertissement] = ro
	if err := EcrireReglages(ctx, b.db, r, cleTest, "test", b.horloge); err != nil {
		t.Fatal(err)
	}
	// 22 h 30 UTC = 23 h 30 à Paris (heure d'hiver).
	b.horloge = time.Date(2026, 11, 10, 22, 30, 0, 0, time.UTC)
	if err := b.g.recharger(ctx, true); err != nil {
		t.Fatal(err)
	}
	w := alerte(1, "DisqueFaible", alertes.Avertissement, "pc1", b.horloge, "mountpoint", "/")
	c := alerte(2, "AgentMuet", alertes.Critique, "pc2", b.horloge)
	b.debut(w)
	b.debut(c)
	m := b.avancer(40 * time.Second)
	if len(m) != 2 {
		t.Fatalf("la nuit : %d message(s)", len(m))
	}
	for _, x := range m {
		if x.Gravite == alertes.Critique && !x.Son {
			t.Error("la nuit : critique sans son")
		}
		if x.Gravite == alertes.Avertissement && x.Son {
			t.Error("la nuit : avertissement avec son")
		}
	}
	// Le matin (8 h à Paris) : un nouvel avertissement sonne.
	b.horloge = time.Date(2026, 11, 11, 7, 0, 0, 0, time.UTC)
	w2 := alerte(3, "DisqueFaible", alertes.Avertissement, "pc3", b.horloge, "mountpoint", "/")
	b.debut(w2)
	m = b.avancer(40 * time.Second)
	sonne := false
	for _, x := range m {
		if x.Gravite == alertes.Avertissement && x.Nouvelles > 0 && x.Son {
			sonne = true
		}
	}
	if !sonne {
		t.Fatalf("le matin : avertissement sans son : %+v", m)
	}
}
