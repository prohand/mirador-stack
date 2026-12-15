// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"testing"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
)

// Coût des règles (SPEC § 222) : moyenne × évaluations par minute, tri,
// part du total, rythme allongé signalé.
func TestCoutRegles(t *testing.T) {
	etats := []alertes.SanteRegle{
		// 52 ms toutes les 5 min (allongée, définie à 1 min) → 10,4 ms/min.
		{Nom: "CollecteCertificatsMuette", Evaluations: 4, TempsTotal: 208 * time.Millisecond, Intervalle: 5 * time.Minute},
		// 20 ms chaque minute → 20 ms/min.
		{Nom: "ServiceSystemdEnEchec", Evaluations: 10, TempsTotal: 200 * time.Millisecond, Intervalle: time.Minute},
		// 0,5 ms toutes les 30 s → 1 ms/min.
		{Nom: "AgentMuet", Evaluations: 2, TempsTotal: time.Millisecond, Intervalle: 30 * time.Second},
		{Nom: "JamaisEvaluee", Intervalle: time.Minute},
	}
	definis := map[string]time.Duration{"CollecteCertificatsMuette": time.Minute, "ServiceSystemdEnEchec": time.Minute, "AgentMuet": 30 * time.Second}
	b := coutRegles(i18n.FR, etats, definis)
	if len(b.Lignes) != 3 {
		t.Fatalf("%d lignes : %+v", len(b.Lignes), b.Lignes)
	}
	l0, l1, l2 := b.Lignes[0], b.Lignes[1], b.Lignes[2]
	if l0.Nom != "ServiceSystemdEnEchec" || l1.Nom != "CollecteCertificatsMuette" || l2.Nom != "AgentMuet" {
		t.Fatalf("ordre : %s, %s, %s", l0.Nom, l1.Nom, l2.Nom)
	}
	if l1.Moyenne != "52 ms" || l1.Rythme != "5 min" || !l1.Allonge || l0.Allonge || l2.Moyenne != "0,5 ms" || l2.Rythme != "30 s" {
		t.Errorf("lignes : %+v / %+v / %+v", l0, l1, l2)
	}
	// Total 31,4 ms par minute = 0,05 % d'un cœur ; 20/31,4 = 63 %.
	if b.Total != "0,05 %" || l0.Part != 63 || l0.Cout != "0,03 %" {
		t.Errorf("total %q, part %d, coût %q", b.Total, l0.Part, l0.Cout)
	}
	if en := coutRegles(i18n.EN, etats, definis); en.Lignes[2].Moyenne != "0.5 ms" {
		t.Errorf("anglais : %q", en.Lignes[2].Moyenne)
	}
	if vide := coutRegles(i18n.FR, nil, nil); vide.Lignes != nil || vide.Total != "" {
		t.Error("sans règle évaluée : bloc vide attendu")
	}
	if pctCoeur(time.Millisecond) != "< 0,01 %" || pctCoeur(0) != "0,00 %" {
		t.Errorf("petites parts : %q %q", pctCoeur(time.Millisecond), pctCoeur(0))
	}
	if rythme(150*time.Second) != "2 min 30 s" || millisecondes(1500*time.Millisecond) != "1,5 s" {
		t.Error("formats")
	}
}
