// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package racine

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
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
