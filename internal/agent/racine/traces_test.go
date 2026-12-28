// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package racine

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/agent/config"
)

// enRoot : les fichiers d'essai comptent comme ceux de root.
func enRoot(t testing.TB) {
	t.Helper()
	avant := estARoot
	estARoot = func(i os.FileInfo) bool {
		uid, ok := proprietaire(i)
		return ok && int(uid) == os.Geteuid()
	}
	t.Cleanup(func() { estARoot = avant })
}

// programme : un faux /proc/<pid>, parti à depart (centièmes de seconde).
func programme(t testing.TB, racine, pid, nom, exe, cgroup string, depart int) {
	t.Helper()
	d := racine + "/proc/" + pid
	if err := os.MkdirAll(d, 0o755); err != nil {
		t.Fatal(err)
	}
	champs := slices.Repeat([]string{"0"}, 30)
	champs[19] = strconv.Itoa(depart)
	for f, c := range map[string]string{"comm": nom + "\n", "cgroup": cgroup, "stat": pid + " (" + nom + " x) " + strings.Join(champs, " ")} {
		if err := os.WriteFile(d+"/"+f, []byte(c), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if exe != "" {
		if err := os.Symlink(exe, d+"/exe"); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(racine, d+"/root"); err != nil {
		t.Fatal(err)
	}
}

func TestTracesProgrammes(t *testing.T) {
	r := t.TempDir()
	const jeune, vieux = 990000, 1000
	id := strings.Repeat("ab12", 16)
	poser(t, r, map[string]string{"/etc/passwd": "moi:x:" + strconv.Itoa(os.Geteuid()) + ":0::/:/bin/sh\n", "/usr/bin/neuf": "x"})
	programme(t, r, "self", "mirador-agent", "/usr/local/lib/mirador-agent/mirador-agent", "0::/", 1000000)
	programme(t, r, "2", "kthreadd", "", "0::/", vieux)
	programme(t, r, "10", "nginx", "/usr/sbin/nginx", "0::/", vieux)
	programme(t, r, "11", "xmr", "/tmp/.x/xmr", "0::/", vieux)
	programme(t, r, "12", "xmr", "/tmp/.x/xmr", "0::/", vieux)
	programme(t, r, "13", "installe", "/tmp/installe", "0::/", jeune)
	programme(t, r, "14", "neuf", "/usr/bin/neuf (deleted)", "0::/", vieux)
	programme(t, r, "15", "parti", "/usr/bin/parti (deleted)", "0::/", vieux)
	programme(t, r, "16", "k", "/memfd:kworker (deleted)", "0::/system.slice/docker-"+id+".scope", vieux)
	programme(t, r, "17", "runc", "/memfd:runc_cloned:/proc/self/exe (deleted)", "0::/", vieux)
	programme(t, r, "18", "lxc", "/tmp/dans-lxc", "0::/lxc/101/ns", vieux)
	programme(t, r, "19", "tmpfiles", "/tmpfiles/x", "0::/", vieux)
	x := lireTraces(r, nil, time.Now())
	attendu := []ProgrammeSuspect{{"memoire", "kworker", "ab12ab12ab12", "", 1}, {"tmp", "/tmp/.x/xmr", "", "moi", 2}, {"efface", "/usr/bin/parti", "", "moi", 1}}
	if !slices.Equal(x.Programmes, attendu) {
		t.Errorf("programmes : %+v", x.Programmes)
	}
	if !x.noms["nginx"] || x.Refus != 0 {
		t.Errorf("noms %v, refus %d", x.noms, x.Refus)
	}
	// Vrai /proc : rien ne plante, et ce test, lancé depuis /tmp, est trop jeune.
	if y := lireTraces("", &Traces{LentLe: time.Now()}, time.Now()); len(y.noms) == 0 {
		t.Error("vrai /proc : aucun programme vu")
	}
}

func TestTracesSuid(t *testing.T) {
	enRoot(t)
	r := t.TempDir()
	poser(t, r, map[string]string{"/usr/bin/sudo": "x", "/usr/bin/ls": "x", "/usr/lib/openssh/ssh-keysign": "x", "/home/a/b/sh": "x", "/srv/nfs/x": "x",
		"/proc/self/mounts": "h:/x /srv nfs4 rw 0 0\n", "/proc/1/root/etc/x": "", "/proc/1/root/tmp/.cache/sh": "x"})
	for _, f := range []string{"/usr/bin/sudo", "/usr/lib/openssh/ssh-keysign", "/home/a/b/sh", "/srv/nfs/x", "/proc/1/root/tmp/.cache/sh"} {
		if err := os.Chmod(r+f, 0o755|os.ModeSetuid); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.Symlink("usr/bin", r+"/bin") // compté une seule fois
	debut := time.Now()
	x := lireTraces(r, nil, debut)
	voir := func(l []DossierLu) string { return fmt.Sprint(l) }
	if s := voir(x.Suid); s != "[{/usr/bin [/usr/bin/sudo]} {/tmp [/tmp/.cache/sh]}]" {
		t.Errorf("courts : %s", s)
	}
	if s := voir(x.SuidLent); s != "[{/usr/lib [/usr/lib/openssh/ssh-keysign]} {/home [/home/a/b/sh]}]" {
		t.Errorf("lents : %s", s)
	}
	// Endroits longs : repris pendant six heures.
	_ = os.Remove(r + "/home/a/b/sh")
	if y := lireTraces(r, x, debut.Add(5*time.Hour)); voir(y.SuidLent) != voir(x.SuidLent) || !y.LentLe.Equal(x.LentLe) {
		t.Errorf("relu trop tôt : %+v", y.SuidLent)
	}
	if y := lireTraces(r, x, debut.Add(7*time.Hour)); strings.Contains(voir(y.SuidLent), "/home/a") {
		t.Errorf("pas relu : %+v", y.SuidLent)
	}
	// Horloge reculée : relu.
	if y := lireTraces(r, x, debut.Add(-time.Hour)); y.LentLe.Equal(x.LentLe) {
		t.Error("horloge reculée : jamais relu")
	}
}

func TestTracesComptesEtBibliotheques(t *testing.T) {
	r := t.TempDir()
	poser(t, r, map[string]string{"/etc/passwd": "root:x:0:0::/root:/bin/bash\ntoor:x:0:0::/root:/bin/bash\nz:x:00:0::/:/bin/sh\nalice:x:1000:0::/:/bin/sh\n",
		"/etc/ld.so.preload": "# rien\n/usr/lib/arm-linux-gnueabihf/libarmmem-v7l.so /lib/a.so:/lib/b.so # fin\n"})
	x := lireTraces(r, nil, time.Now())
	if !slices.Equal(x.UID0, []string{"toor", "z"}) || !slices.Equal(x.Preload, []string{"/lib/a.so", "/lib/b.so"}) {
		t.Errorf("%v %v", x.UID0, x.Preload)
	}
}

func TestChoisis(t *testing.T) {
	r, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	poser(t, r, map[string]string{"/etc/machine-id": "0123", "/etc/nginx/nginx.conf": "a", "/etc/nginx/a/b.conf": "b", "/etc/nginx/x~": "c",
		"/etc/shadow": "secret", "/srv/gros/1": "", "/opt/seul.conf": "s", "/proc/self/mounts": "h:/x /srv/nfs nfs4 rw 0 0\n", "/srv/nfs/x": "x"})
	for i := range maxFichiersChoisis {
		poser(t, r, map[string]string{"/srv/gros/f" + strconv.Itoa(i): "x"})
	}
	_ = os.Symlink("/etc/shadow", r+"/etc/nginx/lien") // jamais suivi
	_ = os.Symlink(r+"/proc", r+"/etc/dehors")
	_ = os.Symlink("nginx", r+"/etc/web")
	l := lireChoisis(r, []string{"/etc/nginx", "/etc/web", "/opt/seul.conf", "/opt/absent", "/srv/gros", "/srv/nfs", "/etc/dehors"})
	var vus []string
	for _, d := range l {
		s := d.Chemin + ":" + d.Ecarte
		for _, f := range d.Fichiers {
			s += " " + f.Chemin
		}
		vus = append(vus, s)
	}
	attendu := []string{"/etc/nginx: /etc/nginx/a/b.conf /etc/nginx/nginx.conf", "/etc/web: /etc/web/a/b.conf /etc/web/nginx.conf",
		"/opt/seul.conf: /opt/seul.conf", "/opt/absent:absent", "/srv/gros:trop", "/srv/nfs:reseau", "/etc/dehors:refuse"}
	if !slices.Equal(vus, attendu) {
		t.Errorf("obtenu :\n%s", strings.Join(vus, "\n"))
	}
	// L'empreinte dépend du contenu et de la machine : le serveur ne peut pas
	// la recalculer.
	avant := l[2].Fichiers[0].Empreinte
	poser(t, r, map[string]string{"/etc/machine-id": "4567"})
	autre := lireChoisis(r, []string{"/opt/seul.conf"})[0].Fichiers[0].Empreinte
	if avant == autre || avant == empreinteFichier(r, "/opt/seul.conf", false) {
		t.Error("empreinte sans l'identité de la machine")
	}
}

func TestCheminsDistants(t *testing.T) {
	f := filepath.Join(t.TempDir(), "c.json")
	if err := os.WriteFile(f, []byte(`{"certificats_ajout":["/etc/a.pem"],"fichiers_surveilles":["/etc/nginx","/etc/../root","/home/a","/etc/x*","/etc/x/"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	l, err := CheminsDistants(f)
	if !slices.Equal(l, []string{"/etc/nginx"}) || err == nil || !strings.HasPrefix(err.Error(), "4 ") {
		t.Errorf("%v %v", l, err)
	}
	if l, err := CheminsDistants(f + "-absent"); l != nil || err != nil {
		t.Errorf("absent : %v %v", l, err)
	}
	if l := cheminsSurveilles(config.Agent{FichiersSurveilles: []string{"/opt/a"}, FichiersAjout: []string{"/opt/a", "/opt/b"}}); !slices.Equal(l, []string{"/opt/a", "/opt/b"}) {
		t.Errorf("local et distant : %v", l)
	}
}

// Coût d'un passage sur la vraie machine d'essai : tout, puis sans les
// endroits longs.
func BenchmarkTraces(b *testing.B) {
	b.Run("complet", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			lireTraces("", nil, time.Now())
		}
	})
	b.Run("courant", func(b *testing.B) {
		b.ReportAllocs()
		avant := &Traces{LentLe: time.Now()}
		for b.Loop() {
			lireTraces("", avant, time.Now())
		}
	})
	b.Run("bilan", func(b *testing.B) {
		b.ReportAllocs()
		t := lireTraces("", &Traces{LentLe: time.Now()}, time.Now())
		for b.Loop() {
			controler("", nil, t)
		}
	})
}
