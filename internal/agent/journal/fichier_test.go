// SPDX-License-Identifier: GPL-3.0-or-later

package journal

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAnalyserSyslog(t *testing.T) {
	maintenant := time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)
	var e Entree
	if !analyserSyslog([]byte("Jan  2 09:58:01 fbsd sshd[812]: error: PAM: authentication error for root"), maintenant, &e) ||
		e.Ident != "sshd" || e.Priorite != 3 || e.Message != "error: PAM: authentication error for root" ||
		!e.Temps.Equal(time.Date(2026, 1, 2, 9, 58, 1, 0, time.UTC)) {
		t.Fatalf("sshd : %+v", e)
	}
	// 31 décembre lu le 2 janvier : année précédente.
	if !analyserSyslog([]byte("Dec 31 23:59:59 fbsd kernel: vtnet0: link state changed to UP"), maintenant, &e) ||
		e.Temps.Year() != 2025 || e.Transport != "kernel" || e.Priorite != 6 {
		t.Fatalf("kernel : %+v", e)
	}
	if !analyserSyslog([]byte("Jan  2 09:00:00 fbsd last message repeated 3 times"), maintenant, &e) || e.Ident != "" {
		t.Fatalf("répétition : %+v", e)
	}
	for _, l := range []string{"", "pas une date du tout", "Foo  2 09:00:00 h x: y"} {
		if analyserSyslog([]byte(l), maintenant, &e) {
			t.Errorf("%q accepté", l)
		}
	}
}

// Suivi du fichier : départ à la fin, lignes ajoutées, ligne incomplète,
// rotation (nouveau fichier), position relue.
func TestSuiviFichier(t *testing.T) {
	chemin := filepath.Join(t.TempDir(), "messages")
	ecrire := func(s string, ajout bool) {
		mode := os.O_CREATE | os.O_WRONLY | os.O_TRUNC
		if ajout {
			mode = os.O_CREATE | os.O_WRONLY | os.O_APPEND
		}
		f, err := os.OpenFile(chemin, mode, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.WriteString(s)
		f.Close()
	}
	lire := func(s *suiviFichier, ino uint64, depuisFin bool) []string {
		f, err := os.Open(chemin)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		info, _ := f.Stat()
		l, err := s.lire(f, ino, info.Size(), depuisFin)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, x := range l {
			out = append(out, string(x))
		}
		return out
	}
	ecrire("ancienne\n", false)
	var s suiviFichier
	if l := lire(&s, 7, true); len(l) != 0 {
		t.Fatalf("départ : %v", l)
	}
	ecrire("une\ndeux\ntro", true)
	if l := lire(&s, 7, false); len(l) != 2 || l[0] != "une" || l[1] != "deux" {
		t.Fatalf("ajout : %v", l)
	}
	ecrire("is\n", true)
	if l := lire(&s, 7, false); len(l) != 1 || l[0] != "trois" {
		t.Fatalf("fin de ligne : %v", l)
	}
	var r suiviFichier
	if !r.reprendre(s.curseur()) || r.pos != s.pos || r.inode != 7 || !curseurValide(s.curseur()) {
		t.Fatalf("position : %q", s.curseur())
	}
	ecrire("neuve\n", false) // rotation : autre inode
	if l := lire(&s, 8, false); len(l) != 1 || l[0] != "neuve" {
		t.Fatalf("rotation : %v", l)
	}
	if r.reprendre("ino=1;pos=-3") || r.reprendre("n'importe quoi") {
		t.Fatal("position invalide acceptée")
	}
}

// BenchmarkAnalyserSyslog : coût d'une ligne de /var/log/messages (FreeBSD).
func BenchmarkAnalyserSyslog(b *testing.B) {
	maintenant := time.Date(2026, 1, 2, 10, 0, 0, 0, time.Local)
	ligne := []byte("Jan  2 09:58:01 fbsd sshd[812]: error: PAM: authentication error for root from 192.0.2.10")
	var e Entree
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		analyserSyslog(ligne, maintenant, &e)
	}
}
