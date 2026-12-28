// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package racine

import (
	"errors"
	"fmt"
	"io/fs"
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
	programme(t, r, "20", "sh", "/memfd: (deleted)", "0::/", vieux) // sans nom : celui de « ps »
	programme(t, r, "18", "lxc", "/tmp/dans-lxc", "0::/lxc/101/ns", vieux)
	programme(t, r, "19", "tmpfiles", "/tmpfiles/x", "0::/", vieux)
	x := lireTraces(r, nil, time.Now())
	attendu := []ProgrammeSuspect{{"memoire", "kworker", "ab12ab12ab12", "", 1}, {"memoire", "sh", "", "moi", 1}, {"tmp", "/tmp/.x/xmr", "", "moi", 2}, {"efface", "/usr/bin/parti", "", "moi", 1}}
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
	_ = os.Symlink("/etc/shadow", r+"/etc/nginx/lien") // jamais suivi, mais dit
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
	attendu := []string{"/etc/nginx: /etc/nginx/a/b.conf /etc/nginx/lien /etc/nginx/nginx.conf", "/etc/web: /etc/web/a/b.conf /etc/web/lien /etc/web/nginx.conf",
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

// Ce qu'un pirate pourrait tenter pour ne pas être vu (relecture du 28/12).
func TestChoisisPieges(t *testing.T) {
	r, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	poser(t, r, map[string]string{"/etc/machine-id": "0123", "/var/www/site/wp-content/uploads/2026/12/x.php": "x", "/etc/nginx/a": "a",
		"/proc/self/mounts": "h:/x /var/www/site/nfs nfs4 rw 0 0\n", "/var/www/site/nfs/loin": "x", "/usr/local/bin/gros": strings.Repeat("a", tailleMaxSensible+1)})
	poser(t, r, map[string]string{"/srv/x": ""})
	if err := os.Symlink(r+"/var/www/site", r+"/srv/www"); err != nil {
		t.Fatal(err)
	}
	_ = os.Symlink("/opt/bon", r+"/etc/nginx/lien")
	lire := func() map[string]string {
		out := map[string]string{}
		for _, d := range lireChoisis(r, []string{"/srv/www", "/etc/nginx", "/usr/local/bin"}) {
			if d.Ecarte != "" {
				out[d.Chemin] = d.Ecarte
			}
			for _, f := range d.Fichiers {
				out[f.Chemin] = f.Empreinte
			}
		}
		return out
	}
	avant := lire()
	// Tous les niveaux ; pas le partage réseau, même atteint par un lien.
	if avant["/srv/www/wp-content/uploads/2026/12/x.php"] == "" || avant["/srv/www/nfs/loin"] != "" {
		t.Errorf("sous-dossiers : %v", avant)
	}
	// Lien changé de destination ; gros fichier remplacé, même taille, même date.
	_ = os.Remove(r + "/etc/nginx/lien")
	_ = os.Symlink("/opt/mauvais", r+"/etc/nginx/lien")
	gros := r + "/usr/local/bin/gros"
	i, _ := os.Stat(gros)
	if err := os.WriteFile(gros, []byte(strings.Repeat("b", tailleMaxSensible+1)), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(gros, i.ModTime(), i.ModTime())
	apres := lire()
	if apres["/etc/nginx/lien"] == avant["/etc/nginx/lien"] || apres["/usr/local/bin/gros"] == avant["/usr/local/bin/gros"] || apres["/etc/nginx/a"] != avant["/etc/nginx/a"] {
		t.Errorf("avant %v\naprès %v", avant, apres)
	}
	// Noms énormes : ce dossier seul est laissé de côté.
	long := "/etc/nginx"
	for range 3 {
		long += "/" + strings.Repeat("<", 200)
	}
	for i := range 150 {
		poser(t, r, map[string]string{long + "/" + strconv.Itoa(i): ""})
	}
	if x := lire(); x["/etc/nginx"] != "trop" || x["/srv/www/wp-content/uploads/2026/12/x.php"] == "" {
		t.Errorf("noms énormes : %v", x["/etc/nginx"])
	}
}

// Recherche SUID pas finie à temps : la suite au passage suivant, sans oublier
// l'ancien résultat ; un endroit laissé de côté est dit.
func TestSuidEnPlusieursFois(t *testing.T) {
	enRoot(t)
	r := t.TempDir()
	poser(t, r, map[string]string{"/opt/a": "x", "/srv/b": "x", "/home/c": "x", "/proc/self/mounts": "h:/x /home nfs4 rw 0 0\n"})
	for _, f := range []string{"/opt/a", "/srv/b"} {
		if err := os.Chmod(r+f, 0o755|os.ModeSetuid); err != nil {
			t.Fatal(err)
		}
	}
	m := time.Now()
	x := lireTraces(r, nil, m)
	if fmt.Sprint(x.SuidLent) != "[{/opt [/opt/a]} {/srv [/srv/b]}]" || fmt.Sprint(x.Ecartes) != "[{/home reseau}]" || len(x.ALire) != 0 {
		t.Fatalf("complet : %+v", x)
	}
	// Reste /srv à lire : /opt et la raison de /home sont gardés.
	x.ALire = []string{"/srv", "/pas/permis"}
	_ = os.Remove(r + "/srv/b")
	_ = os.Remove(r + "/opt/a")
	y := lireTraces(r, x, m.Add(time.Hour))
	if fmt.Sprint(y.SuidLent) != "[{/opt [/opt/a]} {/srv []}]" || fmt.Sprint(y.Ecartes) != "[{/home reseau}]" || len(y.ALire) != 0 || !y.LentLe.Equal(x.LentLe) {
		t.Errorf("suite : %+v", y)
	}
}

func TestParcourir(t *testing.T) {
	r := t.TempDir()
	for i := range lotParcours + 10 {
		poser(t, r, map[string]string{"/d/" + strconv.Itoa(i): ""})
	}
	poser(t, r, map[string]string{"/non/x": ""})
	_ = os.Symlink(r, r+"/d/boucle")
	n := 0
	if err := parcourir(r, func(p string, _ fs.DirEntry) error {
		n++
		if strings.HasSuffix(p, "/non") {
			return fs.SkipDir
		}
		return nil
	}); err != nil || n != lotParcours+10+3 {
		t.Errorf("%d entrées, %v", n, err)
	}
	if err := parcourir(r, func(string, fs.DirEntry) error { return errTropGros }); !errors.Is(err, errTropGros) {
		t.Errorf("arrêt : %v", err)
	}
}
