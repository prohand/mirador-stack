// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// Disque du serveur plein (SPEC § 454) : la connexion reste refusée (le code
// 2FA ne peut pas être noté), le message dit quoi faire, et tout repart dès
// que la base accepte d'écrire.
func TestConnexionDisquePlein(t *testing.T) {
	b := nouveauBanc(t)
	_, secret := b.premierAdmin("admin", mdpAdmin)
	if _, err := b.db.Exec(`CREATE TRIGGER plein BEFORE UPDATE ON utilisateurs BEGIN SELECT RAISE(ABORT, 'database or disk is full'); END`); err != nil {
		t.Fatal(err)
	}
	c := b.client()
	b.post(c, "/login", url.Values{"nom": {"admin"}, "mot_de_passe": {mdpAdmin}})
	_, corps, _ := b.get(c, "/login/code")
	code, corps, _ := b.post(c, "/login/code", url.Values{"csrf": {trouver(t, reCSRF, corps)}, "code": {b.code(secret)}})
	if code != http.StatusServiceUnavailable || !strings.Contains(corps, "disque du serveur mirador plein") {
		t.Errorf("disque plein : %d %q", code, corps)
	}
	if code, _, _ := b.get(c, "/machines"); code == http.StatusOK {
		t.Error("connecté alors que le code 2FA n'a pas été noté")
	}
	if _, err := b.db.Exec(`DROP TRIGGER plein`); err != nil {
		t.Fatal(err)
	}
	b.connecter("admin", mdpAdmin, secret)
}
