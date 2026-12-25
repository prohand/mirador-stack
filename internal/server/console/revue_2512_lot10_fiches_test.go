// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"html"
	"net/http"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/servicesmetier"
)

// Relecture du 25/12, lot 10 : fiche d'application, paquets d'une machine.

// 88 : disponibilité d'une application = périodes où elle était en panne
// (comme la page de statut), pas celles de ses éléments.
func TestRevue2512DispoApplication(t *testing.T) {
	b := nouveauBanc(t)
	ctx := context.Background()
	b.machinesApprouvees(t, "nas")
	if err := servicesmetier.Enregistrer(ctx, b.c.db, []servicesmetier.Service{
		{Nom: "Nextcloud", Composants: []servicesmetier.Composant{{Sorte: servicesmetier.Machine, Nom: "nas", Cle: true}}},
	}, "test", "", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	m := b.h.maintenant()
	alerte := func(regle, etq string, debut, fin time.Duration) {
		if _, err := b.db.Exec(`INSERT INTO alertes(regle, etiquettes, gravite, etat, debut, active_le, fin) VALUES (?, ?, 'critical', 'resolue', ?, ?, ?)`,
			regle, etq, m.Add(-debut).UnixMilli(), m.Add(-debut).UnixMilli(), m.Add(-fin).UnixMilli()); err != nil {
			t.Fatal(err)
		}
	}
	// 3 jours sur 30 en panne : 90 % ; dégradée 6 jours : ne compte pas.
	alerte("ApplicationEnPanne", `{"service":"Nextcloud"}`, 96*time.Hour, 24*time.Hour)
	alerte("ApplicationDegradee", `{"service":"Nextcloud"}`, 300*time.Hour, 156*time.Hour)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	code, corps, _ := b.get(cl, "/applications/Nextcloud")
	if code != http.StatusOK {
		t.Fatalf("fiche : %d", code)
	}
	i := strings.Index(corps, "Disponibilité 30 j")
	if i < 0 || !strings.Contains(html.UnescapeString(corps[i:min(len(corps), i+300)]), "90 %") {
		t.Errorf("disponibilité de 90 %% attendue : %q", corps[max(0, i):min(len(corps), max(0, i)+300)])
	}
}

// 52 : aucun paquet en attente, mais un redémarrage : le bloc le dit.
func TestRevue2512RedemarrageSansPaquet(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	b.machinesApprouvees(t, "debian", "autre", "ajour")
	s := func(nom, m string, v float64) serieTest { return serieTest{ss10(nom, m), constante(v)} }
	b.metriquesSimulees(t, []serieTest{
		s("apt_upgrades_pending", "debian", 0), s("node_reboot_required", "debian", 1),
		s("node_reboot_required", "autre", 1), // pas de gestionnaire de paquets connu
		s("apt_upgrades_pending", "ajour", 0), s("node_reboot_required", "ajour", 0),
	})
	_, corps, _ := b.get(cl, "/machines/debian")
	pq := html.UnescapeString(blocDetails(corps, `id="paquets"`))
	for _, attendu := range []string{"Redémarrage nécessaire", "À jour", "Aucun paquet à mettre à jour."} {
		if !strings.Contains(pq, attendu) {
			t.Errorf("debian : %q absent du bloc Paquets", attendu)
		}
	}
	if strings.Contains(pq, "apt upgrade") || strings.Contains(pq, "nombre de paquets (0)") {
		t.Error("debian : texte de la liste montré sans paquet")
	}
	_, corps, _ = b.get(cl, "/machines/autre")
	pq = html.UnescapeString(blocDetails(corps, `id="paquets"`))
	if !strings.Contains(pq, "Redémarrage nécessaire") || strings.Contains(pq, "À jour") {
		t.Error("autre : redémarrage sans « À jour » attendu")
	}
	_, corps, _ = b.get(cl, "/machines/ajour")
	if strings.Contains(corps, `id="paquets"`) {
		t.Error("ajour : bloc Paquets inutile")
	}
}
