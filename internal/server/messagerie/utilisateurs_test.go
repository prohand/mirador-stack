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
	ips := []string{"203.0.113.7", "198.51.100.9", "192.0.2.1", "2001:db8:1:2::9", "203.0.113.0/24"}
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
	connues := map[string]string{"203.0.113.7": "alice@example.org", "2001:db8:1:2::9": "bob@example.org", "203.0.113.0/24": "alice@example.org"}
	voir(false, connues)
	vieux := T.Add(-8 * 24 * time.Hour).Unix()
	ajouter(origine, "carl@example.org", "10.0.0.4", vieux, vieux)
	voir(true, connues)
}

func TestInsistantsVisees(t *testing.T) {
	_, s, _ := banc(t)
	T := time.Unix(1_798_000_000, 0)
	if _, err := s.DB.Exec(`INSERT INTO echecs(t, compte, ip, service) VALUES (?1, 'a@example.org', '203.0.113.7', 'imap'), (?1, 'a@example.org', '203.0.113.7', 'imap'),
		(?1 + 1, 'a@example.org', '203.0.113.8', 'imap'), (?1, 'b@example.org', '203.0.113.7', 'smtp'), (?1, '', '203.0.113.8', 'smtp'), (?1 - 9*86400, 'c@example.org', '203.0.113.9', 'imap')`, T.Unix()); err != nil {
		t.Fatal(err)
	}
	debut := T.AddDate(0, 0, -7)
	if m, err := s.Insistants(t.Context(), debut, 3, 10); err != nil || !maps.Equal(m, map[string]int{"203.0.113.7": 3}) {
		t.Error(m, err)
	}
	l, err := s.Visees(t.Context(), debut, 10)
	if err != nil || len(l) != 2 || l[0] != (Visee{"a@example.org", 3, 2, T.Unix() + 1}) || l[1].Compte != "b@example.org" {
		t.Error(l, err)
	}
}

// Une attaque dépasse nettement l'habitude ; le bruit de tous les jours, non.
func TestAttaque(t *testing.T) {
	_, s, regler := banc(t)
	regler(Reglage{Adresse: "essai", Cle: cleEssai, Jours: 7})
	t0 := time.Date(2026, 12, 28, 12, 30, 0, 0, time.UTC)
	ajouter := func(le time.Time, n int) {
		t.Helper()
		for range n {
			if _, err := s.DB.Exec(`INSERT INTO echecs(t, compte, ip, service) VALUES (?, 'a@example.org', '192.0.2.7', 'imap')`, le.Unix()); err != nil {
				t.Fatal(err)
			}
		}
	}
	attendre := func(quoi string, le time.Time, n int) {
		t.Helper()
		if x, err := s.Attaque(t.Context(), le); err != nil || x != n {
			t.Errorf("%s : %d %v (attendu %d)", quoi, x, err, n)
		}
	}
	debut := func(le time.Time) {
		t.Helper()
		if _, err := s.DB.Exec(`INSERT OR REPLACE INTO lecture(cle, valeur) VALUES ('debut', ?)`, le.Unix()); err != nil {
			t.Fatal(err)
		}
	}
	ajouter(t0.Add(-10*time.Minute), 49)
	debut(t0.Add(-time.Hour))
	attendre("trop peu", t0, 0)
	ajouter(t0.Add(-5*time.Minute), 11)
	attendre("suivi depuis une heure", t0, 0)
	debut(t0.AddDate(0, 0, -5))
	attendre("attaque", t0, 60)
	attendre("encore dans la journée", t0.Add(20*time.Hour), 60)
	attendre("le lendemain", t0.Add(25*time.Hour), 0)
	ajouter(t0.AddDate(0, 0, -3), 21)
	attendre("habitude", t0, 0) // 60 < 3 × 21
	ajouter(t0.Add(-4*time.Minute), 3)
	attendre("trois fois l'habitude", t0, 63)
	ajouter(t0.Add(time.Hour), 500)
	attendre("rien du futur", t0, 63)
	regler(Reglage{Adresse: "essai", Cle: cleEssai, Jours: 1})
	attendre("rien gardé d'hier", t0, 0)
}
