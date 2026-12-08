// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"mirador-stack/internal/server/auth"
)

// Explorer (demande du 04/12, SPEC § 149) : désactivé par défaut (404, pas
// dans le menu) ; activé dans Réglages › Interface : courbe, valeurs du
// moment, erreur en français ; administrateurs seulement.
func TestExplorer(t *testing.T) {
	b := nouveauBanc(t)
	b.metriquesSimulees(t, []serieTest{
		{[]string{"__name__", "node_load5", "instance", "web1"}, constante(0.5)},
		{[]string{"__name__", "node_load5", "instance", "web2"}, constante(2.25)},
	})
	cl, _ := b.premierAdmin("admin", mdpAdmin)

	// 1. Désactivé : page et données en 404, pas d'entrée de menu.
	code, corps, _ := b.get(cl, "/explorer?expr=node_load5")
	if code != http.StatusNotFound || !strings.Contains(corps, "désactivé") {
		t.Fatalf("désactivé : %d", code)
	}
	if strings.Contains(corps, `href="/explorer"`) {
		t.Error("entrée de menu présente alors que l'explorateur est désactivé")
	}
	if code, _, _ := b.get(cl, "/explorer/donnees?expr=node_load5"); code != http.StatusNotFound {
		t.Errorf("données, désactivé : %d", code)
	}

	// 2. Activation (Réglages › Interface).
	b.post(cl, "/reglages/interface", url.Values{"csrf": {b.csrf(cl, "/reglages/interface")}, "action": {"explorer"}, "explorer": {"1"}})
	code, corps, _ = b.get(cl, "/explorer?expr=node_load5&legende=%7B%7Binstance%7D%7D&periode=24h")
	if code != http.StatusOK {
		t.Fatalf("activé : %d", code)
	}
	for _, attendu := range []string{"<h1>Explorer</h1>", `href="/explorer"`, `data-courbe="/explorer/donnees?`, `data-echelle="auto"`, "instance=web2", "2,25",
		"2 séries", `class="actif" aria-current="true">24 h`, "Métriques reçues"} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("page : %q absent", attendu)
		}
	}
	if strings.Index(corps, "instance=web2") > strings.Index(corps, "instance=web1") {
		t.Error("la valeur la plus haute doit venir en premier")
	}
	code, js, _ := b.get(cl, "/explorer/donnees?expr=node_load5&legende=%7B%7Binstance%7D%7D&periode=1h")
	if code != http.StatusOK || !strings.Contains(js, `"nom":"web1"`) || !strings.Contains(js, `"nom":"web2"`) {
		t.Errorf("données : %d %.200s", code, js)
	}

	// 3. Requête fausse : erreur lisible, pas de courbe.
	_, corps, _ = b.get(cl, "/explorer?expr=sum(node_load5")
	if !strings.Contains(corps, `class="message erreur"`) || strings.Contains(corps, "data-courbe=") {
		t.Error("requête fausse : message d'erreur attendu, sans courbe")
	}
	// Fonction hors du langage permis : refusée comme dans les tableaux.
	_, corps, _ = b.get(cl, "/explorer?expr=info(node_load5)")
	if !strings.Contains(corps, `class="message erreur"`) {
		t.Error("fonction non permise acceptée")
	}

	// 4. Compte en lecture seule : refusé, même activé.
	if err := auth.CreerUtilisateur(context.Background(), b.db, "lea", auth.RoleLecture, "mot de passe de lea", "test", "", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	lea := b.client()
	b.post(lea, "/connexion", url.Values{"nom": {"lea"}, "mot_de_passe": {"mot de passe de lea"}})
	_, c2fa, _ := b.get(lea, "/connexion/2fa-creer")
	sl := strings.ReplaceAll(trouver(t, reSecret, c2fa), " ", "")
	b.post(lea, "/connexion/2fa-creer", url.Values{"csrf": {trouver(t, reCSRF, c2fa)}, "code": {b.code(sl)}})
	if code, c, _ := b.get(lea, "/explorer?expr=node_load5"); code == http.StatusOK && strings.Contains(c, "<h1>Explorer</h1>") {
		t.Error("compte en lecture : explorateur ouvert")
	}
	if code, _, _ := b.get(lea, "/explorer/donnees?expr=node_load5"); code == http.StatusOK {
		t.Error("compte en lecture : données servies")
	}
	if _, c, _ := b.get(lea, "/"); strings.Contains(c, `href="/explorer"`) {
		t.Error("compte en lecture : entrée de menu visible")
	}

	// 5. Désactivation : de nouveau 404.
	b.post(cl, "/reglages/interface", url.Values{"csrf": {b.csrf(cl, "/reglages/interface")}, "action": {"explorer"}})
	if code, _, _ := b.get(cl, "/explorer?expr=node_load5"); code != http.StatusNotFound {
		t.Errorf("désactivé à nouveau : %d", code)
	}
}
