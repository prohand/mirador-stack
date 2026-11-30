// SPDX-License-Identifier: GPL-3.0-or-later

package protocole

import (
	"strconv"
	"testing"
)

func resumeTest() TraficResume {
	return TraficResume{Debut: 1_800_000_000 - 1_800_000_000%60, Duree: 60, Exportateur: "fw", Lignes: []TraficLigne{
		{Genre: TraficLAN, Cle: "192.168.1.20", Recu: 1000, Envoye: 50000},
		{Genre: TraficInternet, Cle: "8.8.8.8", Local: "192.168.1.20", Recu: 1000, Envoye: 50000},
		{Genre: TraficService, Cle: "tcp/443", Recu: 1000, Envoye: 50000},
	}}
}

func TestTraficValide(t *testing.T) {
	r := resumeTest()
	if err := r.Valider(); err != nil {
		t.Fatal(err)
	}
}

func TestTraficRefuse(t *testing.T) {
	cas := map[string]func(*TraficResume){
		"début pas aligné":        func(r *TraficResume) { r.Debut++ },
		"durée":                   func(r *TraficResume) { r.Duree = 30 },
		"exportateur vide":        func(r *TraficResume) { r.Exportateur = "" },
		"LAN publique":            func(r *TraficResume) { r.Lignes[0].Cle = "8.8.4.4" },
		"Internet privée":         func(r *TraficResume) { r.Lignes[1].Cle = "10.0.0.1" },
		"Internet doc":            func(r *TraficResume) { r.Lignes[1].Cle = "203.0.113.7" },
		"local publique":          func(r *TraficResume) { r.Lignes[1].Local = "1.1.1.1" },
		"service":                 func(r *TraficResume) { r.Lignes[2].Cle = "https" },
		"genre":                   func(r *TraficResume) { r.Lignes[2].Genre = "autre" },
		"octets":                  func(r *TraficResume) { r.Lignes[0].Recu = MaxOctetsTraficLigne + 1 },
		"double":                  func(r *TraficResume) { r.Lignes = append(r.Lignes, r.Lignes[0]) },
		"local sur une ligne LAN": func(r *TraficResume) { r.Lignes[0].Local = "192.168.1.1" },
	}
	for nom, f := range cas {
		r := resumeTest()
		f(&r)
		if r.Valider() == nil {
			t.Errorf("%s : accepté", nom)
		}
	}
	r := resumeTest()
	r.Lignes = nil
	for i := 0; i <= MaxLignesTraficGenre; i++ {
		r.Lignes = append(r.Lignes, TraficLigne{Genre: TraficService, Cle: "tcp/" + strconv.Itoa(1000+i)})
	}
	if r.Valider() == nil {
		t.Error("51 lignes d'un genre acceptées")
	}
}
