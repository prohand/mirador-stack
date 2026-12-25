// SPDX-License-Identifier: GPL-3.0-or-later

package logalertes

import (
	"fmt"
	"testing"
	"time"

	"mirador-stack/internal/server/stockage"
	"mirador-stack/internal/server/stockage/journaux"
)

func ligne(h, msg, niveau string, t time.Time) stockage.Ligne {
	return stockage.Ligne{T: t.UnixMilli(), Msg: msg, Champs: map[string]string{"host": h, "level": niveau, "job": "journal"}}
}

func TestAlertesLogs(t *testing.T) {
	t0 := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	s := &Suivi{}
	r := Regle{ID: 1, Nom: "refus", Gravite: "warning", Seuil: 10, Minutes: 5, Requete: journaux.Requete{Mots: "refused", Champs: map[string]string{"level": "err"}, SansMots: []string{"test"}}}
	s.Lignes([]stockage.Ligne{ligne("web", "refused", "err", t0)}, t0) // aucune règle
	s.Definir([]Regle{r}, nil)
	for i := range 9 {
		le := t0.Add(time.Duration(i*20) * time.Second)
		s.Lignes([]stockage.Ligne{ligne("web", "Connection REFUSED by peer", "err", le), ligne("web", "refused", "info", le), ligne("web", "refused (test)", "err", le),
			ligne("db", "refused", "err", le), ligne("web", "autre", "err", le)}, le)
	}
	fin := t0.Add(4 * time.Minute)
	if d := s.Depassements(fin); len(d) != 0 {
		t.Fatalf("trop tôt : %+v", d)
	}
	s.Lignes([]stockage.Ligne{ligne("web", "refused", "err", fin), ligne("db", "refused", "err", t0.Add(-3*time.Hour))}, fin)
	d := s.Depassements(fin)
	if len(d) != 1 || d[0] != (Depassement{"refus", "warning", "web", 10, 10, 5}) {
		t.Fatalf("dépassement : %+v", d)
	}
	// Autre règle changée : les compteurs restent ; elle-même : zéro.
	s.Definir([]Regle{r}, func(int64) bool { return true })
	if len(s.Depassements(fin)) != 1 {
		t.Error("compteurs perdus")
	}
	if d := s.Depassements(fin.Add(8 * time.Minute)); len(d) != 0 {
		t.Errorf("fenêtre passée : %+v", d)
	}
	s.Definir([]Regle{r}, func(int64) bool { return false })
	if len(s.Depassements(fin)) != 0 {
		t.Error("compteurs gardés après un changement")
	}
	var vide *Suivi
	vide.Lignes(nil, fin)
	if vide.Depassements(fin) != nil {
		t.Error("suivi absent")
	}
}

func BenchmarkLignes(b *testing.B) {
	t0 := time.Now()
	s := &Suivi{}
	var rs []Regle
	for i := range MaxRegles {
		rs = append(rs, Regle{ID: int64(i), Seuil: 1 << 30, Minutes: 5, Requete: journaux.Requete{Mots: fmt.Sprintf("erreur%d", i)}})
	}
	s.Definir(rs, nil)
	ls := []stockage.Ligne{ligne("web", "GET /index.html HTTP/1.1 200 512 un message de journal ordinaire de cent vingt caractères environ pour mesurer", "info", t0)}
	b.ReportAllocs()
	for b.Loop() {
		s.Lignes(ls, t0)
	}
}
