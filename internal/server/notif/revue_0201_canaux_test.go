// SPDX-License-Identifier: GPL-3.0-or-later

package notif

import (
	"fmt"
	"slices"
	"testing"
)

func etatDuCanal(t *testing.T, b *bancPostier, nom string) EtatCanal {
	t.Helper()
	l, _, _ := b.Etat()
	i := slices.IndexFunc(l, func(e EtatCanal) bool { return e.Nom == nom })
	if i < 0 {
		t.Fatalf("canal %s absent", nom)
	}
	return l[i]
}

// Bot Telegram exclu du groupe : il répond aux vérifications, mais tout envoi
// est refusé. Le canal n'était jamais dit en panne, ou annoncé revenu à tort.
func TestCanalQuiRefuseToutEstEnPanne(t *testing.T) {
	for _, avecSecours := range []bool{true, false} {
		t.Run(fmt.Sprintf("secours %v", avecSecours), func(t *testing.T) {
			tg, nt := &canalDifficile{nom: NomTelegram, panne: true}, &canalDifficile{nom: NomNtfy}
			var secours Canal
			if avecSecours {
				secours = nt
			}
			b := postierTest(t, tg, secours, nil)
			for i := range 48 { // une alerte par demi-heure, pendant un jour
				b.alerte(fmt.Sprintf("g%d", i))
				b.tours(360)
			}
			if !etatDuCanal(t, b, NomTelegram).EnPanne {
				t.Error("un jour sans un seul envoi réussi : pas en panne")
			}
			if n := b.compter(t, "type = 'retour_canal' AND statut = 'ok'"); n != 0 {
				t.Errorf("%d fois « revenu à la normale »", n)
			}
			if avecSecours {
				if n := b.compter(t, "type = 'panne_canal' AND canal = 'ntfy' AND statut = 'ok'"); n != 1 {
					t.Errorf("panne annoncée %d fois, une attendue", n)
				}
				for i := range 48 {
					if !slices.Contains(nt.recus, fmt.Sprintf("g%d", i)) {
						t.Errorf("g%d perdu", i)
					}
				}
				if n := b.compter(t, "type = 'retour_canal'"); n > 50 {
					t.Errorf("%d essais de retour en un jour", n)
				}
			}
			// Le bot est remis dans le groupe : revenu sans attendre une alerte.
			tg.panne = false
			b.tours(12 * 35)
			if etatDuCanal(t, b, NomTelegram).EnPanne {
				t.Error("toujours en panne 35 min après")
			}
			if n := b.TailleFile(t.Context()); n != 0 {
				t.Errorf("%d messages encore en file", n)
			}
			if n := b.compter(t, "type = 'retour_canal' AND canal = 'telegram' AND statut = 'ok'"); n != 1 {
				t.Errorf("retour annoncé %d fois, une attendue", n)
			}
			b.alerte("fin")
			if !slices.Contains(tg.recus, "fin") {
				t.Error("les alertes ne reviennent pas sur Telegram")
			}
		})
	}
}

// Un seul message refusé, entre des vérifications réussies : pas de panne.
func TestUnSeulEnvoiRefuseSansPanne(t *testing.T) {
	for _, avecSecours := range []bool{true, false} {
		tg := &canalDifficile{nom: NomTelegram, refuse: []string{"trop-long"}}
		var secours Canal
		if avecSecours {
			secours = &canalDifficile{nom: NomNtfy}
		}
		b := postierTest(t, tg, secours, nil)
		b.alerte("trop-long")
		b.tours(12 * 60 * 6)
		if etatDuCanal(t, b, NomTelegram).EnPanne || b.compter(t, "type = 'panne_canal'") != 0 {
			t.Errorf("secours %v : panne annoncée pour un seul message refusé", avecSecours)
		}
	}
}

// Nouveau réglage (jeton corrigé) ou essai réussi : pas de longue attente.
func TestRetourRapideApresEssaiReussi(t *testing.T) {
	tg, nt := &canalDifficile{nom: NomTelegram, panne: true}, &canalDifficile{nom: NomNtfy}
	b := postierTest(t, tg, nt, nil)
	for i := range 3 {
		b.alerte(fmt.Sprintf("g%d", i))
	}
	b.tours(12 * 120)
	tg.panne = false
	if _, err := b.db.Exec(`INSERT INTO tests_canaux(canal, demande_le) VALUES ('telegram', ?)`, b.horloge.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	b.tours(1)
	if e := etatDuCanal(t, b, NomTelegram); e.EnPanne {
		t.Errorf("essai réussi, toujours en panne : %+v", e)
	}
}
