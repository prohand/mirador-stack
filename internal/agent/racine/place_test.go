// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package racine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestMontagesDisque(t *testing.T) {
	d, points := montagesDisque(`22 1 8:1 / / rw,relatime shared:1 - ext4 /dev/sda1 rw
23 22 0:5 / /dev rw - devtmpfs udev rw
24 22 8:1 /srv/a /mnt/a rw - ext4 /dev/sda1 rw
25 22 8:17 / /mnt/mon\040disque rw - xfs /dev/sdb1 rw
26 22 0:40 / /mnt/nas rw - nfs4 nas:/x rw
27 22 0:50 / /var/lib/docker/overlay2/x/merged rw - overlay overlay rw
28 22 0:60 /@home /home rw - btrfs /dev/sdc1 rw
29 22 0:60 /@ /mnt/b rw - btrfs /dev/sdc1 rw
30 22 8:33 / /data rw - ext4 /dev/sdd1 rw
31 22 8:33 /x /data/x rw - ext4 /dev/sdd1 rw
ligne coupée`)
	var l []string
	for _, m := range d {
		l = append(l, m.chemin)
	}
	slices.Sort(l)
	if s := strings.Join(l, "|"); s != "/|/data|/home|/mnt/b|/mnt/mon disque" {
		t.Error(s)
	}
	for p, veut := range map[string]bool{"/mnt/a": true, "/mnt/nas": true, "/home": true, "/var/lib/docker/overlay2/x/merged": true, "/data/x": false} {
		if points[p] != veut {
			t.Errorf("%s : %v", p, points[p])
		}
	}
	// Conteneur LXC : sa racine est un dossier du disque de l'hôte.
	d, _ = montagesDisque("1 0 8:1 /lxc/100 / rw - ext4 /dev/sda1 rw\n2 1 8:1 /partage /mnt/p rw - ext4 /dev/sda1 rw")
	if len(d) != 2 {
		t.Errorf("LXC : %v", d)
	}
}

func TestPlaceDue(t *testing.T) {
	nuit := time.Date(2026, 12, 29, 5, 30, 0, 0, time.UTC) // après l'étalement, dans la fenêtre
	avant := func(age time.Duration) *Place {
		return &Place{Le: nuit.Add(-age), Montages: []PlaceMontage{{Montage: "/", Occupe: 50 << 30}}}
	}
	plein := func(go_ int64) map[string]place { return map[string]place{"/": {100 << 30, go_ << 30}} }
	for _, c := range []struct {
		nom   string
		avant *Place
		occ   map[string]place
		t     time.Time
		veut  bool
	}{
		{"jamais lu", nil, plein(50), nuit, true},
		{"hier", avant(24 * time.Hour), plein(50), nuit, true},
		{"cette nuit", avant(20 * time.Minute), plein(50), nuit, false},
		{"le jour", avant(8 * time.Hour), plein(50), nuit.Add(8 * time.Hour), false},
		{"trop vieux", avant(40 * time.Hour), plein(50), nuit.Add(8 * time.Hour), true},
		{"se remplit", avant(-5 * time.Hour), plein(56), nuit.Add(8 * time.Hour), true},
		{"un peu", avant(-5 * time.Hour), plein(54), nuit.Add(8 * time.Hour), false},
		{"se remplit, mais lu il y a une heure", avant(-7 * time.Hour), plein(80), nuit.Add(8 * time.Hour), false},
		{"horloge reculée", avant(-time.Hour), plein(50), nuit, true},
	} {
		if placeDue(c.avant, "vps", c.occ, c.t) != c.veut {
			t.Errorf("%s : %v attendu", c.nom, c.veut)
		}
	}
	// Une seule fois par nuit, quelle que soit la machine.
	for _, m := range []string{"a", "vps", "nas-01"} {
		p, n := avant(24*time.Hour), 0
		p.Le = time.Date(2026, 12, 28, 3, 0, 0, 0, time.UTC)
		for x := nuit.Truncate(24 * time.Hour); x.Before(nuit.Add(18 * time.Hour)); x = x.Add(15 * time.Minute) {
			if placeDue(p, m, plein(50), x) {
				p = &Place{Le: x, Montages: p.Montages}
				n++
			}
		}
		if n != 1 {
			t.Errorf("%s : %d lectures en une nuit", m, n)
		}
	}
}

func gros(t testing.TB, chemin string, mo int64) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(chemin), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(chemin)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := syscall.Fallocate(int(f.Fd()), 0, 0, mo<<20); err != nil {
		t.Skip("réservation de place impossible ici :", err)
	}
}

func lire(t testing.TB, base string, occupe int64, points map[string]bool, delai time.Duration) PlaceMontage {
	t.Helper()
	ctx, fin := context.WithTimeout(t.Context(), delai)
	defer fin()
	p := mesurerPlace(ctx, base, []montageDisque{{chemin: "/", typeFS: "ext4"}}, points, map[string]place{"/": {200 << 30, occupe}}, time.Now())
	if len(p.Montages) != 1 {
		t.Fatal(p)
	}
	return p.Montages[0]
}

func TestMesurerPlace(t *testing.T) {
	d := t.TempDir()
	gros(t, d+"/opt/pangolin/config/traefik/logs/access.log", 300)
	gros(t, d+"/opt/pangolin/config/traefik/logs/access.log.20261228", 250)
	gros(t, d+"/opt/pangolin/config/traefik/logs/vacances à la mer.mp4", 120)
	gros(t, d+"/home/alice/films/famille/noel.tar", 200)
	gros(t, d+"/mnt/nas/x.log", 500)
	gros(t, d+"/srv/petit.log", 5)
	for _, x := range [][2]string{{"/opt/pangolin/config/traefik/logs/access.log", "/opt/copie.log"}} {
		if err := os.Link(d+x[0], d+x[1]); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("/", d+"/opt/tout"); err != nil {
		t.Fatal(err)
	}
	// Fichier à trous : grand, mais presque rien sur le disque.
	if err := os.Truncate(d+"/srv/petit.log", 50<<30); err != nil {
		t.Fatal(err)
	}
	m := lire(t, d, 5<<30, map[string]bool{"/": true, "/mnt/nas": true}, time.Minute)
	texte := ""
	for _, x := range m.Lignes {
		texte += fmt.Sprintf("%s %d %v\n", x.Chemin, x.Octets>>20, x.Fichier)
	}
	attendu := []string{"/opt/pangolin/config/traefik/logs", "/home/alice/films 200 false"}
	for _, a := range attendu {
		if !strings.Contains(texte, a) {
			t.Errorf("%q absent :\n%s", a, texte)
		}
	}
	// Chez une personne : pas plus loin. Film : pas nommé. Dossiers qui ne
	// font que contenir : pas montrés. Partage et lien : pas suivis.
	for _, a := range []string{"famille", "noel", "mp4", "nas", "petit", "tout", "/opt/pangolin "} {
		if strings.Contains(texte, a) {
			t.Errorf("%q de trop :\n%s", a, texte)
		}
	}
	if m.SansNom < 4<<30 || m.Raison != "" {
		t.Errorf("place pas retrouvée : %d %q", m.SansNom, m.Raison)
	}
	if n := strings.Count(texte, "access.log") + strings.Count(texte, "copie.log"); n != 2 {
		t.Errorf("fichier à deux noms : %s", texte)
	}
	// Temps écoulé : dit, et pas de « place pas retrouvée » inventée.
	if m := lire(t, d, 5<<30, nil, time.Nanosecond); m.Raison != raisonPlaceLent || m.SansNom != 0 {
		t.Errorf("délai : %+v", m)
	}
}

func TestChoisirPlace(t *testing.T) {
	var l []PlaceDossier
	for i := range 60 {
		l = append(l, PlaceDossier{Chemin: fmt.Sprintf("/d%02d", i), Octets: 1 << 30}, PlaceDossier{Chemin: fmt.Sprintf("/f%02d.log", i), Octets: 1 << 30, Fichier: true})
	}
	if n := len(choisirPlace(l, 50<<30)); n != maxPlaceDossiers+maxPlaceFichiers {
		t.Error(n)
	}
}

// BenchmarkPlace : MESURE_PLACE=/ pour un vrai disque.
func BenchmarkPlace(b *testing.B) {
	base := os.Getenv("MESURE_PLACE")
	if base == "" {
		b.Skip("MESURE_PLACE=/chemin")
	}
	for b.Loop() {
		m := lire(b, strings.TrimSuffix(base, "/"), 100<<30, map[string]bool{"/proc": true, "/sys": true, "/dev": true}, delaiPlace)
		var s runtime.MemStats
		runtime.ReadMemStats(&s)
		b.Log(len(m.Lignes), "lignes", m.Raison, s.Sys>>20, "Mo", m.Lignes[:min(8, len(m.Lignes))])
	}
}
