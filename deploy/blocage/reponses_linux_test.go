// SPDX-License-Identifier: GPL-3.0-or-later

package scriptblocage

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// reglesDuScript : ce que le vrai script donne à nft pour cette liste.
func reglesDuScript(t *testing.T, liste string) string {
	t.Helper()
	d := t.TempDir()
	ecrire := func(nom, texte string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(d, nom), []byte(texte), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	ecrire("script.sh", strings.Replace(string(Script), "FICHIER_URL=/etc/mirador-blocage.url", "FICHIER_URL="+d+"/url", 1))
	ecrire("url", "https://mirador.exemple.fr/blocklist/JETON.txt\n")
	ecrire("liste", liste)
	ecrire("id", "#!/bin/sh\necho 0\n")
	ecrire("nft", "#!/bin/sh\n[ \"$1\" = -f ] && cp \"$2\" "+d+"/regles\nexit 0\n")
	ecrire("curl", "#!/bin/sh\ncat >/dev/null\nprintf 200\nwhile [ \"$1\" != -o ]; do shift; done\ncp "+d+"/liste \"$2\"\n")
	cmd := exec.Command("sh", filepath.Join(d, "script.sh"), "--appliquer") // #nosec G204 -- script du projet
	cmd.Env = []string{"PATH=" + d + ":" + os.Getenv("PATH")}
	if s, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, s)
	}
	b, err := os.ReadFile(filepath.Join(d, "regles"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestReponsesPassent (SPEC § 625) : avec de vraies règles nftables, dans un
// réseau à part (le noyau le permet sans être root) : la machine joint une
// adresse de la liste et lit sa réponse ; cette adresse ne peut ni ouvrir une
// connexion, ni garder celle qu'elle avait, même ouverte avant la première règle
// qui suit les connexions.
func TestReponsesPassent(t *testing.T) {
	if os.Getenv("MIRADOR_RESEAU_A_PART") != "" {
		reponses(t)
		return
	}
	if _, err := exec.LookPath("nft"); err != nil {
		t.Skip("pas de nft")
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestReponsesPassent$", "-test.v") // #nosec G204 -- ce même essai
	cmd.Env = append(os.Environ(), "MIRADOR_RESEAU_A_PART=oui")
	cmd.SysProcAttr = &syscall.SysProcAttr{Cloneflags: syscall.CLONE_NEWUSER | syscall.CLONE_NEWNET,
		UidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getuid(), Size: 1}}, GidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getgid(), Size: 1}}}
	s, err := cmd.CombinedOutput()
	if s := string(s); strings.Contains(s, "--- SKIP") || err != nil && !strings.Contains(s, "=== RUN") {
		t.Skipf("réseau à part impossible ici : %v %s", err, s)
	}
	if err != nil {
		t.Fatalf("%v\n%s", err, s)
	}
}

func reponses(t *testing.T) {
	// Boucle locale allumée : 127.0.0.1 est la machine, 127.0.0.2 l'adresse bloquée.
	f, err := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	lo, _ := unix.NewIfreq("lo")
	lo.SetUint16(unix.IFF_UP)
	if err := unix.IoctlIfreq(f, unix.SIOCSIFFLAGS, lo); err != nil {
		t.Skip("boucle locale : ", err)
	}
	_ = unix.Close(f)
	const machine, bloquee = "127.0.0.1", "127.0.0.2"
	ecouter := func(ip string) net.Listener {
		l, err := net.Listen("tcp", net.JoinHostPort(ip, "0"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = l.Close() })
		return l
	}
	lm, lb := ecouter(machine), ecouter(bloquee)
	// ouvrir : connexion de l'adresse de vers l, et l'autre bout.
	ouvrir := func(de string, l net.Listener) (a, b net.Conn) {
		d := net.Dialer{Timeout: time.Second, LocalAddr: &net.TCPAddr{IP: net.ParseIP(de)}}
		a, err := d.Dial("tcp", l.Addr().String())
		if err != nil {
			return nil, nil
		}
		t.Cleanup(func() { _ = a.Close() })
		_ = l.(*net.TCPListener).SetDeadline(time.Now().Add(time.Second))
		if b, err = l.Accept(); err != nil {
			return nil, nil
		}
		t.Cleanup(func() { _ = b.Close() })
		return a, b
	}
	arrive := func(de, vers net.Conn) bool {
		_, _ = de.Write([]byte("x"))
		_ = vers.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
		n, _ := vers.Read(make([]byte, 10))
		return n > 0
	}
	vieille, chezNous := ouvrir(bloquee, lm)
	if vieille == nil || !arrive(vieille, chezNous) {
		t.Fatal("l'adresse doit pouvoir se connecter avant le blocage")
	}
	nft := exec.Command("nft", "-f", "-")
	nft.Stdin = strings.NewReader(reglesDuScript(t, bloquee+"\n2001:db8::7\n"))
	if s, err := nft.CombinedOutput(); err != nil {
		if strings.Contains(string(s), "not permitted") || strings.Contains(string(s), "not supported") {
			t.Skipf("nft : %s", s)
		}
		t.Fatalf("nft : %v\n%s", err, s)
	}
	if a, b := ouvrir(machine, lb); a == nil || !arrive(a, b) || !arrive(b, a) {
		t.Error("la machine ne lit pas la réponse d'une adresse qu'elle a jointe")
	}
	if a, _ := ouvrir(bloquee, lm); a != nil {
		t.Error("l'adresse bloquée ouvre encore une connexion")
	}
	_, _ = chezNous.Write([]byte("x")) // pire cas : c'est la machine qui parle la première
	if arrive(vieille, chezNous) {
		t.Error("la connexion ouverte avant le blocage n'est pas coupée")
	}
}
