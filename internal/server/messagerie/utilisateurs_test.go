// SPDX-License-Identifier: GPL-3.0-or-later

package messagerie

import (
	"maps"
	"testing"
	"time"
)

// À un utilisateur : même réseau qu'une connexion réussie. Pas celle d'un
// mot de passe peut-être volé. Sans une semaine de recul, rien n'est sûr.
func TestUtilisateurs(t *testing.T) {
	_, s, _ := banc(t)
	T := time.Unix(1_798_000_000, 0)
	ips := []string{"203.0.113.7", "198.51.100.9", "192.0.2.1", "2001:db8:1:2::9"}
	voir := func(sur bool, voulu map[string]string) {
		t.Helper()
		m, ok, err := s.Utilisateurs(t.Context(), ips, T)
		if err != nil || ok != sur || !maps.Equal(m, voulu) {
			t.Errorf("%v %v %v", m, ok, err)
		}
	}
	voir(false, map[string]string{})
	ajouter := func(sql string, a ...any) {
		t.Helper()
		if _, err := s.DB.Exec(sql, a...); err != nil {
			t.Fatal(err)
		}
	}
	const origine = `INSERT INTO origines(compte, ip, service, premier, dernier, n) VALUES (?, ?, 'imap', ?, ?, 1)`
	hier := T.Add(-24 * time.Hour).Unix()
	ajouter(origine, "alice@example.org", "203.0.113.200", hier, hier) // même /24
	ajouter(origine, "bob@example.org", "2001:db8:1:2::1", hier, hier) // même /64
	ajouter(origine, "bob@example.org", "198.51.100.9", hier, hier)
	ajouter(`INSERT INTO suspects(t, compte, ip, service, essais) VALUES (?, 'bob@example.org', '198.51.100.9', 'imap', 30)`, hier)
	connues := map[string]string{"203.0.113.7": "alice@example.org", "2001:db8:1:2::9": "bob@example.org"}
	voir(false, connues)
	vieux := T.Add(-8 * 24 * time.Hour).Unix()
	ajouter(origine, "carl@example.org", "10.0.0.4", vieux, vieux)
	voir(true, connues)
}
