// SPDX-License-Identifier: GPL-3.0-or-later

package racine

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func poserFichier(t *testing.T, racine, chemin, contenu string) {
	t.Helper()
	p := filepath.Join(racine, chemin)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(contenu), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestTachesLancees(t *testing.T) {
	r := t.TempDir()
	for _, f := range []string{"etc/crontab", "etc/cron.d/essai", "etc/cron.d/.placeholder", "etc/cron.daily/logrotate",
		"var/spool/cron/crontabs/root", "etc/systemd/system/outil.service", "etc/systemd/system/outil.service.d/plus.conf",
		"etc/systemd/system/disque.mount", "etc/ld.so.preload",
		"var/spool/cron/crontabs/tmp.Ab12", "etc/cron.d/essai~", "etc/cron.d/essai.dpkg-dist"} {
		poserFichier(t, r, f, "contenu")
	}
	poserFichier(t, r, "usr/lib/systemd/system/ssh.service", "x")
	for lien, cible := range map[string]string{"systemd/system/sshd.service": "/usr/lib/systemd/system/ssh.service", "systemd/system/masque.service": "/dev/null",
		"systemd/system/porte.service": "/opt/porte.service", "cron.d/lien": "/opt/lien"} {
		if err := os.Symlink(cible, r+"/etc/"+lien); err != nil {
			t.Fatal(err)
		}
	}
	poserFichier(t, r, "etc/systemd/system/snap.a.b.service", "ExecStart=/usr/bin/snap run a\nX=/snap/a/120")
	lire := func() map[string]string {
		m := map[string]string{}
		for _, x := range tachesLancees(r) {
			m[x.Chemin] = x.Empreinte
		}
		return m
	}
	a := lire()
	if len(a) != 10 || a["/etc/systemd/system/porte.service"] == "" || a["/etc/cron.d/lien"] == "" {
		t.Errorf("%d fichiers : %v", len(a), a)
	}
	for _, c := range []string{"/etc/cron.d/.placeholder", "/etc/systemd/system/sshd.service", "/etc/systemd/system/disque.mount"} {
		if a[c] != "" {
			t.Errorf("%s suivi", c)
		}
	}
	poserFichier(t, r, "etc/systemd/system/snap.a.b.service", "ExecStart=/usr/bin/snap run a\nX=/snap/a/121")
	poserFichier(t, r, "var/spool/cron/crontabs/root", "autre")
	b := lire()
	if a["/etc/systemd/system/snap.a.b.service"] != b["/etc/systemd/system/snap.a.b.service"] {
		t.Error("nouvelle version d'un snap signalée")
	}
	if a["/var/spool/cron/crontabs/root"] == b["/var/spool/cron/crontabs/root"] {
		t.Error("crontab changée pas vue")
	}
	if s := lireSecurite(r); !s.TachesLues || len(s.Taches) != 10 {
		t.Errorf("%+v", s)
	}
}

func TestSudoSansMdp(t *testing.T) {
	for _, x := range []struct{ nom, sudoers, voulu string }{
		{"avec mot de passe", "root ALL=(ALL:ALL) ALL\n%sudo ALL=(ALL:ALL) ALL", ""},
		{"tout", "alice ALL=(ALL) NOPASSWD:ALL", "alice tout"},
		{"collé et tabulations", "alice\tALL=(ALL:ALL)\tNOPASSWD: ALL # commentaire", "alice tout"},
		{"groupe", "%admin ALL=(ALL) NOPASSWD: ALL", "%admin tout"},
		{"commandes", "bob ALL=(root) NOPASSWD: /bin/a, /bin/b -x, PASSWD: /bin/c", "bob 2"},
		{"après", "bob ALL= /bin/a, NOPASSWD: /bin/b", "bob 1"},
		{"étiquettes", "bob ALL=(ALL) SETENV: NOPASSWD: /bin/a", "bob 1"},
		{"pas root", "bob ALL=(postgres) NOPASSWD: ALL", ""},
		{"deux comptes", "alice, bob ALL=(ALL) NOPASSWD: ALL", "alice tout, bob tout"},
		{"alias", "User_Alias OPS = alice, %ops\nOPS ALL=(ALL) NOPASSWD: ALL", "%ops tout, alice tout"},
		{"ligne coupée", "alice ALL=(ALL) \\\n  NOPASSWD: ALL", "alice tout"},
		{"commentaire", "# alice ALL=(ALL) NOPASSWD: ALL\n#alice ALL=(ALL) NOPASSWD: ALL", ""},
		{"numéro de compte", "#1000 ALL=(ALL) NOPASSWD: ALL", "#1000 tout"},
		{"sans authentification", "Defaults env_reset, !authenticate", "ALL tout"},
		{"sans authentification, un compte", "Defaults:bob !authenticate", "bob tout"},
		{"option devant", "bob ALL=(ALL) CWD=* NOPASSWD: ALL", "bob tout"},
		{"alias de root", "Runas_Alias ADM = root, bin\nbob ALL=(ADM) NOPASSWD: ALL", "bob tout"},
		{"plusieurs machines", "bob srv1 = /bin/a : srv2 = NOPASSWD: ALL", "bob tout"},
		{"sauf un compte", "ALL, !alice ALL=(ALL) NOPASSWD: ALL", "ALL tout"},
		{"réglage de deux comptes", "Defaults:alice,bob !authenticate\nbob ALL=(ALL) ALL", "alice tout, bob tout"},
		// La dernière règle qui convient gagne.
		{"annulé par le groupe", "alice ALL=(ALL) NOPASSWD: ALL\ncarl ALL=(ALL) NOPASSWD: ALL\n%sudo ALL=(ALL:ALL) ALL", "carl tout"},
		{"pas annulé avant", "%sudo ALL=(ALL:ALL) ALL\nalice ALL=(ALL) NOPASSWD: ALL", "alice tout"},
		{"root ne compte pas", "root ALL=(ALL) NOPASSWD: ALL", ""},
		{"inclus", "@includedir /etc/sudoers.d", "carl tout"},
		{"inclus, ancienne écriture", "#includedir /etc/sudoers.d", "carl tout"},
		{"boucle", "@include /etc/sudoers", ""},
		{"abîmé", "alice ALL=(ALL NOPASSWD: ALL\n= NOPASSWD: ALL\n,=,NOPASSWD:,", ""},
	} {
		r := t.TempDir()
		poserFichier(t, r, "etc/sudoers", x.sudoers)
		poserFichier(t, r, "etc/group", "sudo:x:27:alice,bob\n")
		poserFichier(t, r, "etc/sudoers.d/90-carl", "carl ALL=(ALL) NOPASSWD:ALL")
		poserFichier(t, r, "etc/sudoers.d/vieux.bak", "dave ALL=(ALL) NOPASSWD:ALL") // ignoré par sudo
		var l []string
		for _, s := range sudoSansMdp(r) {
			if s.Tout {
				l = append(l, s.Qui+" tout")
			} else {
				l = append(l, fmt.Sprintf("%s %d", s.Qui, s.Commandes))
			}
		}
		if got := strings.Join(l, ", "); got != x.voulu {
			t.Errorf("%s : %q, voulu %q", x.nom, got, x.voulu)
		}
	}
}

func FuzzSudoSansMdp(f *testing.F) {
	f.Add("a ALL=(ALL) NOPASSWD: ALL")
	f.Fuzz(func(_ *testing.T, s string) { commandesSansMdp(s, nil); lignesSudoers([]byte(s)) })
}

func BenchmarkSecuriteTaches(b *testing.B) {
	r := b.TempDir()
	for i := range 40 {
		p := fmt.Sprintf("%s/etc/systemd/system/s%d.service", r, i)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		_ = os.WriteFile(p, []byte(strings.Repeat("Option=1\n", 80)), 0o600)
	}
	_ = os.WriteFile(r+"/etc/sudoers", []byte("alice ALL=(ALL) NOPASSWD: ALL\n"), 0o600)
	b.ReportAllocs()
	for b.Loop() {
		lireSecurite(r)
	}
}
