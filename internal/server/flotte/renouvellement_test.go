// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/netip"
	"testing"
	"time"

	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/ingestion"
)

// Renouvellement du token (SPEC § 196) : récent → rien ; vieux → nouveau
// token, l'ancien marche encore ; premier usage du nouveau → l'ancien
// expire 24 h plus tard ; remis mais jamais utilisé → révoqué à la
// demande suivante. Jamais de blocage.
func TestRenouvellementToken(t *testing.T) {
	b := nouveauBanc(t)
	ip := netip.MustParseAddr("192.0.2.10")
	ancien, err := TokenManuel(ctx, b.db, "pc", "admin", t0.Add(-10*24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	demander := func(token string) (int, string) {
		w := b.requete(http.MethodPost, protocole.CheminToken, token, nil, "")
		var r protocole.ReponseToken
		if w.Code == http.StatusOK {
			if err := json.Unmarshal(w.Body.Bytes(), &r); err != nil {
				t.Fatal(err)
			}
			if w.Header().Get("Cache-Control") != "no-store" {
				t.Error("réponse sans Cache-Control: no-store")
			}
		}
		return w.Code, r.Token
	}
	// Token de 10 jours : rien à faire.
	if code, _ := demander(ancien); code != http.StatusNoContent {
		t.Fatalf("token récent : HTTP %d", code)
	}
	// Token de 100 jours : renouvelé.
	if _, err := b.db.Exec(`UPDATE tokens SET cree_le = ?`, t0.Add(-100*24*time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	code, perdu := demander(ancien)
	if code != http.StatusOK || len(perdu) < 40 || perdu == ancien {
		t.Fatalf("renouvellement : HTTP %d %q", code, perdu)
	}
	// Réponse « perdue » : l'agent redemande ; le token remis est révoqué,
	// un autre est remis.
	code, neuf := demander(ancien)
	if code != http.StatusOK || neuf == perdu {
		t.Fatalf("seconde demande : HTTP %d", code)
	}
	auth := func(token string, quand time.Time) error {
		_, err := ingestion.NouvelleAuth(b.db).Verifier(ctx, token, ip, quand)
		return err
	}
	if err := auth(perdu, t0); !errors.Is(err, ingestion.ErrTokenRevoque) {
		t.Errorf("token remis puis remplacé : %v", err)
	}
	// Un seul token actif affiché, l'ancien (le neuf n'a pas encore servi).
	if n := tokensActifs(t, b, "pc"); n != 1 {
		t.Errorf("%d tokens actifs avant confirmation", n)
	}
	if err := auth(ancien, t0.Add(30*24*time.Hour)); err != nil {
		t.Errorf("ancien refusé avant le premier usage du nouveau : %v", err)
	}
	// Premier usage du neuf (à t0) : l'ancien vaut encore 24 h.
	if err := auth(neuf, t0); err != nil {
		t.Fatalf("nouveau token refusé : %v", err)
	}
	if err := auth(ancien, t0.Add(23*time.Hour)); err != nil {
		t.Errorf("ancien refusé pendant le délai de grâce : %v", err)
	}
	if err := auth(ancien, t0.Add(25*time.Hour)); !errors.Is(err, ingestion.ErrTokenRevoque) {
		t.Errorf("ancien accepté après le délai de grâce : %v", err)
	}
	if err := auth(neuf, t0.Add(25*time.Hour)); err != nil {
		t.Errorf("nouveau token refusé après le délai : %v", err)
	}
	if n := tokensActifs(t, b, "pc"); n != 1 {
		t.Errorf("%d tokens actifs après confirmation", n)
	}
	// L'ancien, en délai de grâce, ne déclenche pas d'autre renouvellement ;
	// le neuf, récent, non plus.
	for _, tok := range []string{ancien, neuf} {
		if code, _ := demander(tok); code != http.StatusNoContent {
			t.Errorf("demande après renouvellement : HTTP %d", code)
		}
	}
	// Journal d'audit, sans le token.
	var n int
	_ = b.db.QueryRow(`SELECT count(*) FROM audit WHERE action = 'token_renouvele' AND objet = 'pc' AND apres = '***'`).Scan(&n)
	if n != 2 {
		t.Errorf("%d lignes d'audit", n)
	}
	if code, _ := demander(""); code != http.StatusUnauthorized {
		t.Errorf("sans token : %d", code)
	}
}

func tokensActifs(t *testing.T, b *banc, nom string) int {
	t.Helper()
	ms, err := ListerMachines(ctx, b.db)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range ms {
		if m.Nom == nom {
			return m.TokensActifs
		}
	}
	t.Fatalf("machine %s absente", nom)
	return 0
}
