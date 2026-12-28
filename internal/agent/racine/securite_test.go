// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package racine

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func poser(t *testing.T, racine string, fichiers map[string]string) {
	t.Helper()
	for f, c := range fichiers {
		if err := os.MkdirAll(filepath.Dir(racine+f), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(racine+f, []byte(c), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSecurite(t *testing.T) {
	r := t.TempDir()
	poser(t, r, map[string]string{
		"/etc/passwd": "root:x:0:0:root:/root:/bin/bash\nalice:x:1000:1000::/home/alice:/bin/bash\nbob:x:1001:1001::/home/bob:/bin/bash\n" +
			"eve:x:1002:1002::/home/eve:/bin/bash\ntube:x:1003:1003::/home/tube:/bin/sh\nnfs:x:1004:1004::/partage/nfs:/bin/sh\nd:x:1:1::/:/x\ncourt\n",
		"/proc/self/mounts":                 "srv:/x /partage nfs4 rw 0 0\n/dev/sda1 / ext4 rw 0 0\n",
		"/partage/nfs/.ssh/authorized_keys": "x",
		"/etc/shadow":                       "root:secret",
		"/etc/sudoers":                      "root ALL=(ALL) ALL\n",
		"/etc/sudoers.d/README":             "x",
		"/etc/sudoers.d/alice":              "alice ALL=(ALL) NOPASSWD: ALL\n",
		"/etc/ssh/sshd_config":              "Include /etc/ssh/sshd_config.d/*.conf\nPermitRootLogin no\nPasswordAuthentication yes\nUsePAM yes\nKbdInteractiveAuthentication no\nMatch User x\n PermitEmptyPasswords yes\n",
		"/etc/ssh/sshd_config.d/50.conf":    "# essai\nPermitRootLogin\tyes\n",
		"/root/.ssh/authorized_keys":        "ssh-ed25519 AAAA a\n",
		"/home/alice/.ssh/authorized_keys":  "ssh-ed25519 AAAA b\n",
	})
	for _, d := range []string{"/home/bob/.ssh", "/home/eve", "/home/tube/.ssh"} {
		if err := os.MkdirAll(r+d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// Lien vers un secret, et tube qui bloquerait la lecture : pas lus.
	_ = os.Symlink(r+"/etc/shadow", r+"/home/bob/.ssh/authorized_keys")
	_ = syscall.Mkfifo(r+"/home/tube/.ssh/authorized_keys", 0o600)
	s := lireSecurite(r)
	var vus []string
	for _, f := range s.Fichiers {
		vus = append(vus, f.Chemin)
		if len(f.Empreinte) != 16 {
			t.Errorf("%s : empreinte %q", f.Chemin, f.Empreinte)
		}
	}
	attendu := []string{"/etc/ssh/sshd_config", "/etc/sudoers", "/etc/ssh/sshd_config.d/50.conf", "/etc/sudoers.d/alice", "/root/.ssh/authorized_keys", "/home/alice/.ssh/authorized_keys",
		"/etc/passwd", "/etc/shadow"}
	if len(vus) != len(attendu) {
		t.Fatalf("fichiers : %v", vus)
	}
	for i := range attendu {
		if vus[i] != attendu[i] {
			t.Errorf("fichier %d : %s, attendu %s", i, vus[i], attendu[i])
		}
	}
	if !s.ClesLues || s.SSHD["root"] != "yes" || s.SSHD["mot_de_passe"] != "oui" || s.SSHD["mot_de_passe_vide"] != "non" {
		t.Errorf("réglages : %+v", s)
	}
	avant := s.Fichiers[1].Empreinte
	poser(t, r, map[string]string{"/etc/sudoers": "root ALL=(ALL) ALL\nbob ALL=(ALL) ALL\n"})
	if x := lireSecurite(r).Fichiers[1].Empreinte; x == avant {
		t.Error("contenu changé, même empreinte")
	}
	// Service installé avant : /root vide ; pas de serveur SSH.
	vide := t.TempDir()
	poser(t, vide, map[string]string{"/etc/passwd": "root:x:0:0:root:/root:/bin/bash\n"})
	_ = os.Mkdir(vide+"/root", 0o700)
	if s := lireSecurite(vide); s.ClesLues || s.SSHD != nil || len(s.Fichiers) != 1 {
		t.Errorf("rien à lire : %+v", s)
	}
}

func TestReglageSSHD(t *testing.T) {
	for _, x := range []struct{ conf, root, mdp, videMdp string }{
		{"", "prohibit-password", "oui", "non"},
		{"PermitRootLogin without-password\nPasswordAuthentication no\nUsePAM yes\n", "prohibit-password", "oui", "non"}, // clavier interactif
		{"passwordauthentication = no\nChallengeResponseAuthentication no\nUsePAM yes\npermitrootlogin NO", "no", "non", "non"},
		{"PermitRootLogin yes\nPermitRootLogin no\nPermitEmptyPasswords yes", "yes", "oui", "oui"},
		{"Match all\nPermitRootLogin yes\n", "prohibit-password", "oui", "non"},
		{"Include sshd_config\nPermitRootLogin <b>\n", "autre", "oui", "non"}, // s'inclut lui-même
	} {
		r := t.TempDir()
		poser(t, r, map[string]string{"/etc/ssh/sshd_config": x.conf})
		if v := lireSSHD(r).reglages; v["root"] != x.root || v["mot_de_passe"] != x.mdp || v["mot_de_passe_vide"] != x.videMdp {
			t.Errorf("%q : %v", x.conf, v)
		}
	}
}

func BenchmarkSecurite(b *testing.B) {
	for range b.N {
		lireSecurite("")
	}
}
