// SPDX-License-Identifier: GPL-3.0-or-later

package cyber

import (
	"testing"
	"time"

	"mirador-stack/internal/agent/logs"
	"mirador-stack/internal/server/changements"
	"mirador-stack/internal/server/stockage"
)

func ligne(ident, msg string, plus ...string) stockage.Ligne {
	c := map[string]string{"job": "journal", "host": "web1", "ident": ident, "unit": "session-3.scope"}
	for i := 0; i+1 < len(plus); i += 2 {
		c[plus[i]] = plus[i+1]
	}
	return stockage.Ligne{Msg: msg, Champs: c}
}

// Lignes réelles des programmes, comme elles arrivent (après le masquage de
// l'agent, qui coupe « passwd:chauthtok) »).
func TestLire(t *testing.T) {
	masque, err := logs.NewMasqueur([]string{"mots_de_passe", "tokens", "autorisation"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range []struct{ ident, msg, typ, detail string }{
		{"useradd", "new user: name=alice, UID=1001, GID=1001, home=/home/alice, shell=/bin/bash, from=/dev/pts/0", changements.Compte, "Compte créé : alice"},
		{"useradd", "new user: name=toor, UID=0, GID=0, home=/root, shell=/bin/bash, from=none", changements.Droits, "Compte créé avec les droits de root : toor"},
		{"useradd", "new user: name=postgres, UID=113, GID=121, home=/var/lib/postgresql, shell=/bin/bash, from=none", "", ""},
		{"userdel", "delete user 'alice'", changements.Compte, "Compte supprimé : alice"},
		{"usermod", "add 'alice' to group 'sudo'", changements.Droits, "alice ajouté au groupe sudo"},
		{"usermod", "add 'alice' to shadow group 'sudo'", "", ""}, // même ajout, dit deux fois
		{"usermod", "add 'alice' to group 'www-data'", "", ""},
		{"usermod", "change user 'bob' UID from '1002' to '0'", changements.Droits, "Droits de root donnés à : bob"},
		{"gpasswd", "user alice added by root to group docker", changements.Droits, "alice ajouté au groupe docker"},
		{"passwd", "pam_unix(passwd:chauthtok): password changed for root", changements.Compte, "Mot de passe changé : root"},
		{"cron", "new user: name=alice, UID=1001, GID=1001, home=x", "", ""}, // autre programme
	} {
		a, ok := Lire(ligne(x.ident, masque.Masquer(x.msg)))
		if ok != (x.typ != "") || a.Type != x.typ || a.Detail != x.detail {
			t.Errorf("%s : %q → %+v", x.ident, x.msg, a)
		}
	}
	bon := "new user: name=alice, UID=1001, GID=1001, home=x"
	for _, x := range [][]string{{"container", "web"}, {"collecteur", "col1"}, {"job", "docker"}} {
		if _, ok := Lire(ligne("useradd", bon, x...)); ok {
			t.Errorf("origine acceptée : %v", x)
		}
	}
}

func TestSudo(t *testing.T) {
	t0 := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	var notes []changements.Changement
	s := &Suivi{Noter: func(c changements.Changement) { notes = append(notes, c) }}
	envoyer := func(quand time.Time, ident, msg string) {
		l := ligne(ident, msg)
		l.T = quand.UnixMilli()
		s.Lignes([]stockage.Ligne{l}, t0)
	}
	envoyer(t0, "sudo", "     bob : 3 incorrect password attempts ; TTY=pts/0 ; PWD=/home/bob ; USER=root ; COMMAND=/bin/ls")
	envoyer(t0.Add(-10*time.Minute), "sudo", "bob : 1 incorrect password attempt ; TTY=pts/0 ; PWD=/ ; USER=root ; COMMAND=/bin/ls")
	envoyer(t0, "sudo", "www-data : user NOT in sudoers ; PWD=/var/www ; USER=root ; COMMAND=/bin/sh")
	envoyer(t0, "sudo", "bob : TTY=pts/0 ; PWD=/ ; USER=root ; COMMAND=/bin/echo x : user NOT in sudoers ;") // commande permise
	envoyer(t0.Add(-25*time.Hour), "useradd", "new user: name=vieux, UID=1001, GID=1001, home=x")
	envoyer(t0.Add(time.Hour), "useradd", "new user: name=alice, UID=1001, GID=1001, home=x")
	if r := s.Refus(t0); len(r) != 2 || r[0].Compte != "bob" || r[0].N != 4 || r[0].Interdit || r[1].Compte != "www-data" || !r[1].Interdit {
		t.Fatalf("refus : %+v", r)
	}
	if r := s.Refus(t0.Add(55 * time.Minute)); len(r) != 2 || r[0].N != 3 {
		t.Errorf("après 55 min : %+v", r)
	}
	if r := s.Refus(t0.Add(2 * time.Hour)); len(r) != 0 || len(s.sudo) != 0 {
		t.Errorf("après 2 h : %+v", r)
	}
	if len(notes) != 1 || notes[0].Machine != "web1" || !notes[0].Le.Equal(t0) {
		t.Errorf("notés : %+v", notes)
	}
	// Mémoire bornée.
	for i := range 3 * maxParCompte {
		s.refuser(cleSudo{"web1", "bob", false}, refus{t0.Add(time.Duration(i) * time.Second), 1})
		s.refuser(cleSudo{"web1", string(rune('a'+i%26)) + time.Duration(i).String(), false}, refus{t0, 1})
	}
	for i := range 2 * maxComptes {
		s.refuser(cleSudo{"web2", time.Duration(i).String(), false}, refus{t0, 1})
	}
	if len(s.sudo) != maxComptes || len(s.sudo[cleSudo{"web1", "bob", false}]) != maxParCompte {
		t.Errorf("mémoire : %d comptes", len(s.sudo))
	}
}

func BenchmarkLire(b *testing.B) {
	ls := []stockage.Ligne{ligne("nginx", "GET / 200"), ligne("kernel", "eth0: link up"), ligne("CRON", "pam_unix(cron:session): session opened for user root")}
	for i := range b.N {
		Lire(ls[i%len(ls)])
	}
}
