// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/stockage"
	"mirador-stack/internal/server/stockage/journaux"
)

// Réglage de conservation illisible (arrêt du serveur pendant un tour,
// réglage abîmé) : les logs gardés plus longtemps que la durée par défaut
// restent (SPEC § 612).
func TestConservationIllisibleNEffaceRien(t *testing.T) {
	b := nouveauBanc(t)
	ctx, m := context.Background(), b.h.maintenant()
	jx, err := journaux.Ouvrir(journaux.Options{Dossier: t.TempDir(), Maintenant: b.h.maintenant,
		Reglages: journaux.Reglages{Retention: logsMax}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = jx.Fermer() })
	b.c.opt.Logs = jx
	n, _ := LireConservation(ctx, b.c.db)
	n.Logs, n.MaxLogs = alertes.Duree(logsMax), 0
	if _, err := EcrireConservation(ctx, b.c.db, n, "admin", "", m); err != nil {
		t.Fatal(err)
	}
	b.c.appliquerConservation(ctx, m)
	for _, j := range []int{100, 1, 0} {
		b.h.avancer(m.AddDate(0, 0, -j).Sub(b.h.maintenant()))
		if err := jx.Ecrire(ctx, []stockage.Ligne{{T: b.h.maintenant().UnixMilli(), Msg: "ligne", Champs: map[string]string{"host": "web1"}}}); err != nil {
			t.Fatal(err)
		}
		if _, liberer, err := jx.Segments(); err == nil { // écrit le bloc en cours
			liberer()
		}
	}
	avant := jx.PlusAncien()
	if age := m.Sub(avant); age < 99*24*time.Hour {
		t.Fatalf("essai mal préparé : plus ancien log de %s", age)
	}
	arret, fin := context.WithCancel(ctx)
	fin()
	b.c.Tour(arret)
	b.executer(t, `UPDATE reglages SET valeur = '{"brut":' WHERE cle = 'conservation'`)
	b.c.appliquerConservation(ctx, m)
	if apres := jx.PlusAncien(); !apres.Equal(avant) {
		t.Errorf("plus ancien log : %s avant, %s après", avant.Format("02/01/2006"), apres.Format("02/01/2006"))
	}
	// Le formulaire n'enregistre rien à partir de valeurs par défaut.
	c, csrf := b.premierAdmin("admin", mdpAdmin)
	b.post(c, "/settings/retention", map[string][]string{"csrf": {csrf}, "brut": {"7d"}, "agrege": {"30d"}, "logs": {"30d"}, "confirmer": {"1"}})
	var v string
	if err := b.db.QueryRow(`SELECT valeur FROM reglages WHERE cle = 'conservation'`).Scan(&v); err != nil || !strings.HasPrefix(v, `{"brut":`) || len(v) > 10 {
		t.Errorf("réglage réécrit : %q %v", v, err)
	}
	// Sortie : « Valeurs par défaut », traitée comme une réduction.
	if _, err := EcrireConservation(ctx, b.c.db, ConservationDefaut(), "admin", "", m); err != nil {
		t.Fatal(err)
	}
	if a, err := LireAttente(ctx, b.c.db); err != nil || a == nil || a.Valeur != ConservationDefaut() {
		t.Fatalf("valeurs par défaut pas mises en attente : %+v %v", a, err)
	}
	b.c.appliquerConservation(ctx, m.Add(DelaiReduction))
	if n, err := LireConservation(ctx, b.c.db); err != nil || n != ConservationDefaut() {
		t.Errorf("après l'attente : %+v %v", n, err)
	}
}
