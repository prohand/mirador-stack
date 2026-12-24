// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/storage"

	"mirador-stack/internal/server/alertes"
)

// La page « Tableaux » s'ouvre sans attendre les calculs (SPEC § 331) : base
// bloquée, elle montre les derniers chiffres connus et se recharge seule.
func TestPageTableauxNAttendPas(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	if err := b.c.InstallerTableau(context.Background(), "serveurs-linux", "admin", "", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	bloque, bloquer := make(chan struct{}), false
	b.c.lecteur = alertes.NouveauLecteur(storage.QueryableFunc(func(int64, int64) (storage.Querier, error) {
		if bloquer {
			<-bloque
		}
		return storage.NoopQuerier(), nil
	}), nil)
	b.get(cl, "/account") // compteurs du menu, communs à toutes les pages : lus et gardés
	bloquer = true
	b.c.attenteResumes = 20 * time.Millisecond
	ouvrir := func() string {
		t.Helper()
		debut := time.Now()
		code, corps, _ := b.get(cl, "/dashboards")
		if d := time.Since(debut); code != 200 || d > 5*time.Second {
			t.Fatalf("page : %d en %v", code, d)
		}
		return corps
	}
	const enCours, carte, sansDonnees = `data-recharger="5"`, `data-tableau="serveurs-linux"`, "Sans données chez vous"

	// Rien de connu : cartes sans chiffres, pas de « sans données » inventé.
	corps := ouvrir()
	if !strings.Contains(corps, enCours) || !strings.Contains(corps, carte) || strings.Contains(corps, sansDonnees) || strings.Contains(corps, "Rien de neuf") {
		t.Error("première ouverture : carte sans chiffres et rechargement attendus")
	}

	// Chiffre périmé depuis peu : montré en attendant ; trop ancien : non.
	poser := func(expire time.Time) {
		b.c.resumesTab.mu.Lock()
		b.c.resumesTab.tout = map[string]resumeTableau{"serveurs-linux": {Etat: "tout va bien", ClasseEtat: "ok", expire: expire}}
		b.c.resumesTab.mu.Unlock()
	}
	poser(b.h.maintenant().Add(-time.Minute))
	if corps = ouvrir(); !strings.Contains(corps, enCours) || !strings.Contains(corps, "tout va bien") {
		t.Error("ancien chiffre pas montré en attendant")
	}
	poser(b.h.maintenant().Add(-2 * ageMaxResume))
	if corps = ouvrir(); !strings.Contains(corps, enCours) || strings.Contains(corps, "tout va bien") {
		t.Error("chiffre de plus d'une heure encore montré")
	}

	// Calcul fini : plus de rechargement, tout est classé.
	close(bloque)
	b.c.attenteResumes = 30 * time.Second
	if corps = ouvrir(); strings.Contains(corps, enCours) || !strings.Contains(corps, sansDonnees) {
		t.Error("calcul fini : page complète attendue")
	}
}

// Un calcul qui n'aboutit pas n'est pas redemandé en boucle.
func TestResumeRatePause(t *testing.T) {
	b := nouveauBanc(t)
	m := b.h.maintenant()
	b.c.noterResume("x", false, m)
	if _, connu, aJour := b.c.resumeVu("x", m.Add(30*time.Second)); connu || !aJour {
		t.Error("calcul raté redemandé tout de suite")
	}
	if _, _, aJour := b.c.resumeVu("x", m.Add(2*time.Minute)); aJour {
		t.Error("calcul raté jamais redemandé")
	}
	b.c.noterResume("x", true, m)
	if _, _, aJour := b.c.resumeVu("x", m); aJour {
		t.Error("échec pas oublié après un calcul abouti")
	}
}
