// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// Améliorations du design (SPEC § 226) : vue d'ensemble sans doublons,
// tuiles courtes, « À regarder » cliquable, stockage vide, états vides
// « Tout va bien ».
func TestAccueil226(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "web1")
	_, _ = b.c.db.Exec(`INSERT INTO machines(nom, statut, type, site, cree_le, vu_le) VALUES ('nas-backup', 'approuvee', 'agent', 'maison', 1, 1)`)
	_, _ = b.c.db.Exec(`INSERT INTO machines(nom, statut, cree_le) VALUES ('nouvelle', 'en_attente', 1)`)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(c, "/")
	// 226.1 : plus de bouton « en attente » ni de pastille « à valider » dans l'en-tête.
	if strings.Contains(corps, `<a class="bouton secondaire" href="/machines">1 machine en attente`) || strings.Contains(corps, `class="bouton secondaire" href="/machines">1 en attente`) {
		t.Error("bouton « en attente d'approbation » encore dans l'en-tête")
	}
	if !strings.Contains(corps, "<b>1 machine en attente d'approbation</b>") {
		t.Error("« À regarder » ne liste plus la machine en attente")
	}
	// 226.2 : tuile Machines courte.
	if !strings.Contains(corps, ">1 muette</span>") || strings.Contains(corps, "depuis plus de 5 min</div>") {
		t.Error("tuile Machines : texte court attendu (« 1 muette »)")
	}
	// 226.3 : lignes cliquables, sans pastille « Voir ».
	if !strings.Contains(corps, `<a class="l `) {
		t.Error("« À regarder » : ligne entière cliquable attendue")
	}
	debut := strings.Index(corps, `class="liste-regarder"`)
	fin := strings.Index(corps[debut:], "</section>")
	if debut < 0 || fin < 0 || strings.Contains(corps[debut:debut+fin], `<a class="pastille"`) {
		t.Error("« À regarder » : pastille « Voir » encore là")
	}
	// 226.4 : rien d'écrit encore → texte, pas de « 0,0 Go ».
	if !strings.Contains(corps, "Pas encore de données") {
		t.Error("tuile Stockage vide : « Pas encore de données » attendu")
	}
	// 226.7 : état vide positif sur la page Alertes.
	_, corps, _ = b.get(c, "/alerts")
	if !strings.Contains(corps, `<p class="vide ok">`) || !strings.Contains(corps, "Tout va bien") {
		t.Error("page Alertes sans alerte : « Tout va bien » attendu")
	}
}

// Densité compacte (SPEC § 226.12) : réglage serveur, appliqué à la page ;
// valeur inconnue refusée.
func TestDensite226(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	csrf := b.csrf(c, "/account")
	envoyer := func(densite string) {
		code, _, _ := b.post(c, "/settings/interface", url.Values{"csrf": {csrf}, "action": {"apparence"},
			"theme": {"auto"}, "menu": {"gauche"}, "densite": {densite}})
		if code != http.StatusSeeOther {
			t.Fatalf("densité %q : code %d", densite, code)
		}
	}
	_, corps, _ := b.get(c, "/")
	if strings.Contains(corps, "data-densite") {
		t.Fatal("densité compacte sans réglage")
	}
	envoyer("compacte")
	if r := lireInterface(context.Background(), b.db); r.Densite != "compacte" {
		t.Fatalf("densité non enregistrée : %+v", r)
	}
	if _, corps, _ = b.get(c, "/"); !strings.Contains(corps, `data-densite="compacte"`) {
		t.Error("densité compacte non appliquée à la page")
	}
	envoyer("serree") // inconnue : refusée, l'ancienne valeur reste
	if r := lireInterface(context.Background(), b.db); r.Densite != "compacte" {
		t.Errorf("densité inconnue acceptée : %q", r.Densite)
	}
	envoyer("confortable") // défaut : écrit vide
	if r := lireInterface(context.Background(), b.db); r.Densite != "" {
		t.Errorf("densité confortable : %q", r.Densite)
	}
}
