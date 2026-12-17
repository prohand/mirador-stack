// SPDX-License-Identifier: GPL-3.0-or-later

package notif

import (
	"context"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/alertes"
)

// Condensé quotidien des infos (SPEC § 224.13) : l'info ne part pas tout
// de suite, l'avertissement si ; le lendemain à 8 h, un seul message la
// liste ; pas deux fois le même jour.
func TestCondenseInfos(t *testing.T) {
	b := nouveauBanc(t)
	ctx := context.Background()
	r, err := LireReglages(ctx, b.db)
	if err != nil {
		t.Fatal(err)
	}
	r.Fuseau, r.Lien = "UTC", "https://mirador.exemple"
	r.Condense = &Condense{Actif: true, Heure: "08:00"}
	if err := EcrireReglages(ctx, b.db, r, cleTest, "test", b.horloge); err != nil {
		t.Fatal(err)
	}
	b.g.recharger(ctx, true) //nolint:errcheck // relu au tour suivant sinon
	info := alerte(1, "MiseAJourDisponible", alertes.Info, "web", b.horloge)
	if _, err := b.db.Exec(`INSERT INTO alertes(regle, etiquettes, gravite, etat, debut, active_le, resume) VALUES (?, ?, 'info', 'active', ?, ?, ?)`,
		info.Regle, `{"alertname":"MiseAJourDisponible","instance":"web","severity":"info"}`, b.horloge.UnixMilli(), b.horloge.UnixMilli(),
		"12 paquets à mettre à jour"); err != nil {
		t.Fatal(err)
	}
	b.debut(info)
	b.debut(alerte(2, "DisqueQuasiPlein", alertes.Avertissement, "nas", b.horloge))
	ms := b.avancer(time.Minute)
	if len(ms) != 1 || ms[0].Gravite != alertes.Avertissement {
		t.Fatalf("seul l'avertissement doit partir : %d message(s) %+v", len(ms), ms[0])
	}
	if got := b.g.RaisonSourdine(&info); got != RaisonCondense {
		t.Errorf("raison affichée : %q", got)
	}
	// Le soir et la nuit : rien (12 h + 19 h = 7 h du matin).
	for _, m := range b.avancer(19 * time.Hour) {
		if m.Type == TypeCondense || m.Gravite == alertes.Info {
			t.Fatalf("info avant l'heure : %s", Texte(m, Mise{}))
		}
	}
	ms = b.avancer(time.Hour) // 8 h
	var condense *Message
	for _, m := range ms {
		if m.Type == TypeCondense {
			condense = m
		}
	}
	if condense == nil {
		t.Fatalf("pas de condensé à 8 h (%d message(s))", len(ms))
	}
	texte := Texte(condense, Mise{})
	for _, attendu := range []string{"Condensé des infos : 1 alerte sur 24 h", "web · 12 paquets à mettre à jour · en cours depuis",
		"https://mirador.exemple/alerts"} {
		if !strings.Contains(texte, attendu) {
			t.Errorf("%q absent :\n%s", attendu, texte)
		}
	}
	for _, m := range b.avancer(time.Hour) {
		if m.Type == TypeCondense {
			t.Fatal("condensé envoyé deux fois le même jour")
		}
	}
}
