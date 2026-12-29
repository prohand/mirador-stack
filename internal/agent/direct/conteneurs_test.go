// SPDX-License-Identifier: GPL-3.0-or-later

package direct

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/protocole"
)

func ecrireFichier(t testing.TB, contenu string, chemin ...string) {
	t.Helper()
	f := filepath.Join(chemin...)
	if err := os.MkdirAll(filepath.Dir(f), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f, []byte(contenu), 0o600); err != nil {
		t.Fatal(err)
	}
}

// SPEC § 526 : les deux organisations des cgroups, un conteneur qui range ses
// processus plus bas, un numéro de processus qui a resservi, un arrêt.
func TestReleverConteneurs(t *testing.T) {
	d := t.TempDir()
	proc, cg := filepath.Join(d, "proc"), filepath.Join(d, "cgroup")
	id := func(c string) string { return strings.Repeat(c, 64) }
	ecrireFichier(t, "0::/system.slice/docker-"+id("a")+".scope/init.scope\n", proc, "10", "cgroup")
	ecrireFichier(t, "4:memory:/docker/"+id("b")+"\n2:cpu,cpuacct:/docker/"+id("b")+"\n0::/system.slice/containerd.service\n", proc, "11", "cgroup")
	ecrireFichier(t, "0::/user.slice/session-3.scope\n", proc, "12", "cgroup")
	ecrireFichier(t, "0::/../../docker/"+id("d")+"\n", proc, "13", "cgroup")
	a, b := filepath.Join(cg, "system.slice", "docker-"+id("a")+".scope"), filepath.Join("docker", id("b"))
	mesures := func(us int) {
		ecrireFichier(t, fmt.Sprintf("usage_usec %d\nuser_usec 1\n", us), a, "cpu.stat")
		ecrireFichier(t, fmt.Sprintf("%d\n", 2*us*1000), cg, "cpuacct", b, "cpuacct.usage")
	}
	mesures(1_000_000)
	ecrireFichier(t, "5000\n", a, "memory.current")
	ecrireFichier(t, "anon 1\ninactive_file 1200\n", a, "memory.stat")
	ecrireFichier(t, "9000\n", cg, "memory", b, "memory.usage_in_bytes")
	ecrireFichier(t, "inactive_file 1\ntotal_inactive_file 10000\n", cg, "memory", b, "memory.stat")
	liste := []Conteneur{{id("a"), "appli", 10}, {id("b"), "vieux", 11}, {id("c"), "parti", 12}, {id("d"), "ailleurs", 13}, {id("e"), "sans-pid", 0}}
	c := &Conteneurs{Liste: func() []Conteneur { return liste }, proc: proc, cgroup: cg}
	t0 := time.Unix(1_800_000_000, 0)
	if l := c.Relever(t0); len(l) != 0 {
		t.Fatalf("première seconde : %+v", l)
	}
	mesures(1_250_000)
	l := c.Relever(t0.Add(time.Second))
	if len(l) != 2 || l[0] != (protocole.ConteneurDirect{Nom: "appli", CPU: 25, Memoire: 3800}) || l[1] != (protocole.ConteneurDirect{Nom: "vieux", CPU: 50}) {
		t.Fatalf("relevé : %+v", l)
	}
	// Redémarré : autre numéro de processus, compteurs repartis de zéro.
	ecrireFichier(t, "0::/system.slice/docker-"+id("a")+".scope\n", proc, "20", "cgroup")
	mesures(10)
	liste = []Conteneur{{id("a"), "appli", 20}}
	if l = c.Relever(t0.Add(2 * time.Second)); len(l) != 0 || len(c.suivis) != 1 {
		t.Errorf("redémarré : %+v, %d suivis", l, len(c.suivis))
	}
	if err := os.RemoveAll(a); err != nil {
		t.Fatal(err)
	}
	if l = c.Relever(t0.Add(3 * time.Second)); len(l) != 0 {
		t.Errorf("arrêté : %+v", l)
	}
	c.Oublier()
	(*Conteneurs)(nil).Oublier()
	if c.suivis != nil || (*Conteneurs)(nil).Relever(t0) != nil {
		t.Error("oubli")
	}
}

func BenchmarkReleverConteneurs(b *testing.B) {
	d := b.TempDir()
	proc, cg := filepath.Join(d, "proc"), filepath.Join(d, "cgroup")
	var liste []Conteneur
	for i := range 50 {
		id := fmt.Sprintf("%064d", i+1)
		id = fmt.Sprintf("%012d", i+1) + id[12:]
		n := fmt.Sprint(100 + i)
		ecrireFichier(b, "0::/docker/"+id+"\n", proc, n, "cgroup")
		ecrireFichier(b, "usage_usec 100\nuser_usec 1\nsystem_usec 1\n", cg, "docker", id, "cpu.stat")
		ecrireFichier(b, "5000\n", cg, "docker", id, "memory.current")
		ecrireFichier(b, strings.Repeat("anon 123456\n", 20)+"inactive_file 1200\n"+strings.Repeat("slab 1234\n", 20), cg, "docker", id, "memory.stat")
		liste = append(liste, Conteneur{id, "c" + n, 100 + i})
	}
	c := &Conteneurs{Liste: func() []Conteneur { return liste }, proc: proc, cgroup: cg}
	t := time.Unix(1_800_000_000, 0)
	b.ReportAllocs()
	for b.Loop() {
		t = t.Add(time.Second)
		if n := len(c.Relever(t)); n != 0 && n != 50 {
			b.Fatal(n)
		}
	}
}
