// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package racine

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

// Comparé à la bibliothèque SSH de Go : même empreinte, même genre.
func TestClesAutorisees(t *testing.T) {
	ed, _, _ := ed25519.GenerateKey(rand.Reader)
	r1, _ := rsa.GenerateKey(rand.Reader, 1024)
	ec, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	ligne := func(k any) (string, string) {
		p, err := ssh.NewPublicKey(k)
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(p))), ssh.FingerprintSHA256(p)
	}
	led, eed := ligne(ed)
	lrsa, ersa := ligne(&r1.PublicKey)
	lec, eec := ligne(&ec.PublicKey)
	r := t.TempDir()
	poser(t, r, map[string]string{
		"/etc/passwd":                       "root:x:0:0:root:/root:/bin/bash\nalice:x:1000:1000::/home/alice:/bin/bash\nalias:x:1000:1000::/home/alice:/bin/bash\n",
		"/root/.ssh/authorized_keys":        "# commentaire\n\n" + led + " prenom@portable\n" + led + "\nssh-rsa pasdubase64\nssh-ed25519 AAAA x\n",
		"/home/alice/.ssh/authorized_keys":  `from="192.0.2.1",command="echo \"a b\" c" ` + lrsa + "\n" + lec + "\n",
		"/home/alice/.ssh/authorized_keys2": led + "\n",
	})
	s := lireSecurite(r)
	attendu := []CleSSH{{"root", "ed25519", 256, eed}, {"alice", "rsa", 1024, ersa}, {"alice", "ecdsa", 384, eec}, {"alice", "ed25519", 256, eed}}
	if len(s.ClesSSH) != len(attendu) {
		t.Fatalf("%+v", s.ClesSSH)
	}
	for i, k := range attendu {
		if s.ClesSSH[i] != k {
			t.Errorf("clé %d : %+v, attendu %+v", i, s.ClesSSH[i], k)
		}
	}
}

// AuthorizedKeysFile (SPEC § 402) : mêmes motifs que sshd.
func TestClesAilleurs(t *testing.T) {
	const cle = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA x\n"
	const passwd = "root:x:0:0:root:/root:/bin/bash\nalice:x:1000:1000::/home/alice:/bin/bash\nbob:x:1001:1001::/home/bob:/bin/bash\nsvc:x:1002:1002::/nonexistent:/bin/bash\nnfs:x:1003:1003::/partage/nfs:/bin/bash\n"
	for _, x := range []struct {
		conf, comptes, ailleurs string
	}{
		{"", "root", ""},
		{"AuthorizedKeysFile none\n", "", ""},
		{"AuthorizedKeysFile /etc/ssh/cles/%u .ssh/authorized_keys\n", "root alice svc", ""},
		{"AuthorizedKeysFile %h/.cles/liste\n", "bob", ""},
		{"AuthorizedKeysFile \"/etc/ssh/cles/%U\"\n", "alice", ""},
		{"AuthorizedKeysFile /etc/ssh/commun\nAuthorizedKeysFile .ssh/authorized_keys\n", "*", ""},
		{"AuthorizedKeysFile /etc/ssh/%%u\n", "*", ""},
		{"AuthorizedKeysCommand /usr/bin/cles %u\nAuthorizedKeysCommandUser x\nTrustedUserCAKeys none\n", "root", "commande"},
		{"TrustedUserCAKeys /etc/ssh/ca.pub\nMatch User bob\n AuthorizedKeysFile /tmp/x\n PasswordAuthentication no\n", "root", "certificats match"},
		{"Include inclus.conf\nAuthorizedKeysFile .ssh/authorized_keys\n", "bob", ""},
		{"AuthorizedKeysFile a b c d e f\n", "", "motif"},
	} {
		r := t.TempDir()
		poser(t, r, map[string]string{"/etc/passwd": passwd, "/etc/ssh/sshd_config": x.conf, "/etc/ssh/inclus.conf": "AuthorizedKeysFile .cles/liste\n",
			"/root/.ssh/authorized_keys": cle, "/etc/ssh/cles/alice": cle, "/etc/ssh/cles/svc": cle, "/etc/ssh/cles/1000": cle,
			"/home/bob/.cles/liste": cle, "/etc/ssh/commun": cle, "/etc/ssh/%u": cle})
		s := lireSecurite(r)
		var l []string
		for _, k := range s.ClesSSH {
			l = append(l, k.Compte)
		}
		if got := strings.Join(l, " "); got != x.comptes {
			t.Errorf("%q : comptes %q, attendu %q", x.conf, got, x.comptes)
		}
		if got := strings.Join(s.ClesAilleurs, " "); got != x.ailleurs {
			t.Errorf("%q : ailleurs %q, attendu %q", x.conf, got, x.ailleurs)
		}
		if !s.MotifLu {
			t.Error("motif pas lu")
		}
		// Les fichiers réglés sont suivis comme les autres.
		if n := len(s.Fichiers); strings.Contains(x.conf, "commun") && s.Fichiers[n-1].Chemin != "/etc/ssh/commun" {
			t.Errorf("fichiers : %+v", s.Fichiers)
		}
	}
	// Lien vers un secret, et dossiers personnels sur un montage réseau.
	r := t.TempDir()
	poser(t, r, map[string]string{"/etc/passwd": passwd, "/etc/ssh/sshd_config": "AuthorizedKeysFile /etc/ssh/cles/%u .cles/liste\n",
		"/proc/self/mounts": "srv:/x /partage nfs4 rw 0 0\n", "/partage/nfs/.cles/liste": cle, "/secret": cle, "/home/alice/.cles/x": ""})
	if err := os.Symlink(r+"/secret", r+"/home/alice/.cles/liste"); err != nil {
		t.Fatal(err)
	}
	if s := lireSecurite(r); len(s.ClesSSH) != 0 || len(s.Fichiers) != 1 || !slices.Equal(s.ClesAilleurs, []string{"reseau"}) {
		t.Errorf("%+v", s)
	}
}

// SPEC § 468 : les comptes du système, qui partagent un dossier, ne prennent
// pas la place des vrais ; au-delà des bornes, c'est dit.
func TestClesBeaucoupDeComptes(t *testing.T) {
	voir := func(comptes int) *Securite {
		r, passwd := t.TempDir(), ""
		f := map[string]string{"/etc/ssh/sshd_config": ""}
		for i := range 40 {
			passwd += fmt.Sprintf("sys%d:x:%d:%d::/usr/sbin:/usr/sbin/nologin\n", i, i, i)
		}
		for i := range comptes {
			passwd += fmt.Sprintf("u%d:x:%d:%d::/home/u%d:/bin/bash\n", i, 1000+i, 1000+i, i)
			f[fmt.Sprintf("/home/u%d/.ssh/authorized_keys", i)] = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA x\n"
		}
		f["/etc/passwd"] = passwd
		poser(t, r, f)
		return lireSecurite(r)
	}
	if s := voir(80); len(s.ClesSSH) != 80 || len(s.ClesAilleurs) != 0 {
		t.Errorf("%d clés, %v", len(s.ClesSSH), s.ClesAilleurs)
	}
	if s := voir(120); len(s.ClesSSH) != 99 || !slices.Equal(s.ClesAilleurs, []string{"trop"}) {
		t.Errorf("%d clés, %v", len(s.ClesSSH), s.ClesAilleurs)
	}
}

// SPEC § 468 : certificat SSH dans authorized_keys, taille de sa vraie clé.
func TestTailleCertificatRSA(t *testing.T) {
	k, _ := rsa.GenerateKey(rand.Reader, 2048)
	p, err := ssh.NewPublicKey(&k.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	autorite, _ := ssh.NewSignerFromKey(k)
	c := &ssh.Certificate{Key: p, CertType: ssh.UserCert, ValidPrincipals: []string{"alice"}, ValidBefore: ssh.CertTimeInfinity}
	if err := c.SignCert(rand.Reader, autorite); err != nil {
		t.Fatal(err)
	}
	if x, ok := lireCleAutorisee(string(ssh.MarshalAuthorizedKey(c))); !ok || x.Genre != "rsa" || x.Taille != 2048 {
		t.Errorf("%+v %v", x, ok)
	}
}

func TestComptesLocaux(t *testing.T) {
	r := t.TempDir()
	poser(t, r, map[string]string{
		"/etc/passwd": "root:x:0:0:root:/root:/bin/bash\ndaemon:x:1:1::/:/usr/sbin/nologin\nrobot:x:999:999::/x:/bin/bash\nlea:x:1000:1000::/home/lea:/bin/bash\nzoe:x:1001:1001::/home/zoe:/bin/zsh\nftp:x:1002:1002::/x:/bin/false\nnobody:x:65534:65534::/:/bin/sh\nmal\n",
		"/etc/shadow": "lea:*:19000:0:99999:7:::\nzoe:!:19000:0:99999:7::1:\n"})
	if l := comptesLocaux(r); !slices.Equal(l, []CompteLocal{{"root", false}, {"lea", false}, {"zoe", true}}) {
		t.Errorf("%+v", l)
	}
}

func FuzzCleAutorisee(f *testing.F) {
	f.Add(`from="a b" ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIA== x`)
	f.Add("ssh-rsa AAAAB3NzaC1yc2EAAAADAQABAAAAgQ==")
	f.Add("ssh-dss AAAAB3NzaC1kc3MAAAAA")
	f.Fuzz(func(t *testing.T, l string) {
		k, ok := lireCleAutorisee(l)
		if ok && (k.Genre == "" || !strings.HasPrefix(k.Empreinte, "SHA256:") || k.Taille < 0) {
			t.Fatalf("%q : %+v", l, k)
		}
	})
}
