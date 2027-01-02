// SPDX-License-Identifier: GPL-3.0-or-later

package vsphere

import (
	"context"
	"strings"
	"testing"
)

// Revue du 16/12, SPEC § 230 : une erreur pendant une lecture ne rouvre
// pas de session sans Logout. Vue disparue : seule la vue est recréée ;
// erreur réseau, ou vue refusée : session gardée. Un seul Login en tout.
func TestSessionsPasAccumulees(t *testing.T) {
	h := nouvelHote(t, "bon")
	c := nouveauClient(h.cfg)
	lire := func(etape string, pannes map[string][2]string, echec bool) {
		t.Helper()
		h.mu.Lock()
		h.pannes = pannes
		h.mu.Unlock()
		if _, err := c.Lire(context.Background()); (err != nil) != echec {
			t.Fatalf("%s : erreur %v", etape, err)
		}
	}
	lire("première lecture", nil, false)
	// Vue disparue (ManagedObjectNotFound) : vue recréée, même session.
	lire("vue disparue", map[string][2]string{"RetrievePropertiesEx": {"500", fauteXML("ManagedObjectNotFound")}}, false)
	// Hôte en difficulté (HTTP 503) : lecture en échec, session gardée.
	lire("erreur HTTP", map[string][2]string{"RetrievePropertiesEx": {"503", ""}}, true)
	lire("après l'erreur HTTP", nil, false)
	// Vue refusée une fois : la lecture suivante ne recrée que la vue.
	h.mu.Lock()
	h.ops = nil
	h.mu.Unlock()
	lire("vue refusée", map[string][2]string{
		"RetrievePropertiesEx": {"500", fauteXML("ManagedObjectNotFound")},
		"CreateContainerView":  {"503", ""},
	}, true)
	lire("après la vue refusée", nil, false)
	if got := h.operations(); got != "RetrievePropertiesEx,CreateContainerView,CreateContainerView,RetrievePropertiesEx,ContinueRetrievePropertiesEx" {
		t.Errorf("opérations : %s", got)
	}
	h.mu.Lock()
	logins := 0
	for _, op := range h.corps {
		if strings.Contains(op, "<Login>") {
			logins++
		}
	}
	h.mu.Unlock()
	if logins != 1 {
		t.Errorf("%d Login pour une seule session (sessions laissées ouvertes sur l'hôte)", logins)
	}
	// Session vraiment fermée par l'hôte : nouveau Login (rien à fermer).
	h.mu.Lock()
	h.ops, h.expirer = nil, true
	h.mu.Unlock()
	lire("session expirée", nil, false)
	if got := h.operations(); got != "RetrievePropertiesEx,RetrieveServiceContent,Login,CreateContainerView,RetrievePropertiesEx,ContinueRetrievePropertiesEx" {
		t.Errorf("reprise : %s", got)
	}
	c.fermer()
	if !strings.HasSuffix(h.operations(), ",Logout") {
		t.Errorf("pas de Logout à la fermeture : %s", h.operations())
	}
}
