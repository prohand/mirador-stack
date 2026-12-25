// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package collect

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func ecrireFichier(t *testing.T, chemin, contenu string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(chemin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(chemin, []byte(contenu), 0o600); err != nil {
		t.Fatal(err)
	}
}

// Revue du 25/12, n° 7 : dans un conteneur, /proc/vmstat est celui de
// l'hôte ; le compteur vient du cgroup, sinon rien n'est envoyé.
func TestOOMConteneur(t *testing.T) {
	const sansOrigine, avecOrigine = "node_vmstat_oom_kill", "node_vmstat_oom_kill|origine=conteneur"
	proc, sys := t.TempDir(), t.TempDir()
	hote := func(n int) {
		ecrireFichier(t, filepath.Join(proc, "vmstat"), fmt.Sprintf("nr_free_pages 1\npswpin 5\npswpout 6\noom_kill %d\n", n))
	}
	hote(7)
	v := NewVMStatConteneur(proc, sys)
	if m := collecter(t, v); len(m) != 0 {
		t.Errorf("sans cgroup lisible, rien attendu (compteurs de l'hôte) : %v", m)
	}
	// Machine ou VM : inchangé.
	verifier(t, collecter(t, NewVMStat(proc)), map[string]float64{sansOrigine: 7, "node_vmstat_pswpin": 5})

	// cgroup v2.
	ecrireFichier(t, filepath.Join(sys, "fs/cgroup/memory.events"), "low 0\nhigh 0\nmax 12\noom 3\noom_kill 2\noom_group_kill 0\n")
	hote(9) // tué ailleurs sur l'hôte
	m := collecter(t, v)
	if verifier(t, m, map[string]float64{avecOrigine: 2}); len(m) != 1 {
		t.Errorf("cgroup v2 : %v", m)
	}
}

func TestOOMConteneurV1(t *testing.T) {
	proc, sys := t.TempDir(), t.TempDir()
	racine := filepath.Join(sys, "fs/cgroup/memory")
	hote := func(n int) { ecrireFichier(t, filepath.Join(proc, "vmstat"), fmt.Sprintf("a 1\noom_kill %d\n", n)) }
	groupe := func(nom string, n int) {
		ecrireFichier(t, filepath.Join(racine, nom, "memory.oom_control"), fmt.Sprintf("oom_kill_disable 0\nunder_oom 0\noom_kill %d\n", n))
	}
	c := NouveauCompteurOOM(proc, sys, true)
	lire := func(etape string, attendu uint64) {
		t.Helper()
		if n, ok := c.Lire(); !ok || n != attendu {
			t.Errorf("%s : %d (connu %v), attendu %d", etape, n, ok, attendu)
		}
	}
	hote(10)
	if _, ok := c.Lire(); ok {
		t.Error("cgroup v1 absent : compteur rendu")
	}
	c = NouveauCompteurOOM(proc, sys, true)
	groupe("", 0)
	groupe("system.slice/web.service", 4) // d'avant le démarrage de l'agent
	lire("départ", 0)
	hote(11)
	lire("tué sur l'hôte", 0)
	hote(13)
	groupe("system.slice/web.service", 5)
	groupe("system.slice/neuf.service", 1)
	lire("tués dans le conteneur", 2)
	hote(14)
	groupe("system.slice/web.service", 1) // groupe recréé
	lire("groupe recréé", 3)
	if err := os.RemoveAll(filepath.Join(racine, "system.slice/web.service")); err != nil {
		t.Fatal(err)
	}
	hote(15)
	lire("groupe effacé : le total ne baisse pas", 3)
}

// Revue du 25/12, n° 28 : la requête ne trie plus sur un texte que Windows
// traduit ; l'hôte, rendu avec les VM, est écarté.
func TestHyperVToutesLangues(t *testing.T) {
	for _, q := range requetesHyperV {
		if strings.Contains(q, "WHERE") {
			t.Errorf("requête triée : %s", q)
		}
	}
	out := assemblerHyperV([]ligneWMI{
		{"Name": "SRV-HYPERV1", "ElementName": "SRV-HYPERV1", "EnabledState": uint16(2)},
		{"Name": guidWeb, "ElementName": "web", "EnabledState": uint16(2)},
	}, nil, nil, nil, nil, nil, nil)
	if len(out) != 1 || out[0].ID != guidWeb {
		t.Errorf("VM : %+v", out)
	}
}

// Revue du 25/12, n° 57 : plus de 256 Kio de services : tous les morceaux
// sont lus, à partir de la reprise donnée par Windows.
func TestServicesWindowsParMorceaux(t *testing.T) {
	encore := errors.New("il en reste")
	const total, parMorceau = 3200, 1500
	lire := func(reprise *uint32) (uint32, error) {
		n := min(total-*reprise, parMorceau)
		*reprise += n
		if *reprise < total {
			return n, encore
		}
		return n, nil
	}
	var lus, morceaux uint32
	if err := lirePages(lire, encore, func(n uint32) { lus += n; morceaux++ }); err != nil || lus != total || morceaux != 3 {
		t.Errorf("%d services lus en %d morceaux : %v", lus, morceaux, err)
	}
	// Autre erreur, ou rien reçu : arrêt avec l'erreur, sans boucle sans fin.
	autre := errors.New("accès refusé")
	for _, e := range []error{autre, encore} {
		if err := lirePages(func(*uint32) (uint32, error) { return 0, e }, encore, func(uint32) {}); !errors.Is(err, e) {
			t.Errorf("%v rendu pour %v", err, e)
		}
	}
	morceaux = 0
	_ = lirePages(func(*uint32) (uint32, error) { return 1, encore }, encore, func(uint32) { morceaux++ })
	if morceaux != maxPagesServices {
		t.Errorf("%d morceaux, borne %d", morceaux, maxPagesServices)
	}
}

// Revue du 25/12, n° 29 : versions comparées, pas les dates des dossiers.
func TestRedemarrageNoyauPiloteRecompile(t *testing.T) {
	const ancien, recent = "5.14.0-570.12.1.el9_6.x86_64", "5.14.0-611.el9.x86_64"
	dir := t.TempDir()
	for nom, age := range map[string]time.Duration{ancien: time.Minute, recent: 24 * time.Hour,
		"5.14.0-700.el9.x86_64+debug": time.Hour, "6.1.0-1.rt5.3.el9.x86_64": time.Hour} {
		f := filepath.Join(dir, nom, "modules.dep")
		ecrireFichier(t, f, "")
		d := time.Now().Add(-age)
		if err := os.Chtimes(f, d, d); err != nil {
			t.Fatal(err)
		}
	}
	for courant, attendu := range map[string]string{
		recent:                        "false true",
		ancien:                        "true true",
		"5.14.0-611.el9.x86_64+debug": "true true",
		"6.8.12-4-pve":                "false false", // conteneur : noyau de l'hôte
		"":                            "false false",
	} {
		requis, connu := redemarrageNoyau(dir, func() string { return courant })()
		if s := fmt.Sprint(requis, connu); s != attendu {
			t.Errorf("en marche %q : %s, attendu %s", courant, s, attendu)
		}
	}
}

func TestComparerNoyauxRpm(t *testing.T) {
	// Du plus ancien au plus récent, dans chaque liste (même sorte).
	for _, l := range [][]string{
		{"4.18.0-553.el8_10.x86_64", "4.18.0-553.5.1.el8_10.x86_64", "4.18.0-553.16.1.el8_10.x86_64", "5.14.0-427.el9.x86_64",
			"5.14.0-427.el9_4.x86_64", "5.14.0-427.13.1.el9_4.x86_64", "5.14.0-503.11.1.el9_5.x86_64", "6.12.0-55.el10.x86_64"},
		{"6.8.5-301.fc40.x86_64", "6.8.10-300.fc40.x86_64", "6.11.4-201.fc40.x86_64", "6.11.4-201.fc41.x86_64",
			"6.12.0-0.rc3.20241015gite.30.fc42.x86_64", "6.12.0-100.fc41.x86_64"},
		{"5.14.0-70.13.1.rt21.83.el9_0.x86_64", "5.14.0-284.11.1.rt14.296.el9_2.x86_64"},
		{"5.15.0-100.96.32.el9uek.aarch64", "5.15.0-205.149.5.1.el9uek.aarch64"},
		{"5.14.0-427.el9.x86_64+rt", "5.14.0-503.el9.x86_64+rt"},
	} {
		for i := range l {
			for j := range l {
				a, ok1 := lireNoyauRpm(l[i])
				b, ok2 := lireNoyauRpm(l[j])
				if c := a.compare(b); !ok1 || !ok2 || a.sorte != b.sorte || (c < 0) != (i < j) || (c > 0) != (i > j) {
					t.Errorf("%s / %s : %d (sortes %q %q)", l[i], l[j], c, a.sorte, b.sorte)
				}
			}
		}
	}
	for nom, sorte := range map[string]string{"5.14.0-427.el9.x86_64+debug": "debug", "5.14.0-70.rt21.el9.x86_64": "rt",
		"5.14.0-427.el9.x86_64+rt-debug": "rt-debug", "6.1.1-1.el9.elrepo.x86_64": "elrepo", "6.8.5-301.fc40.x86_64": ""} {
		if n, ok := lireNoyauRpm(nom); !ok || n.sorte != sorte {
			t.Errorf("%s : sorte %q, attendu %q", nom, n.sorte, sorte)
		}
	}
}

// Revue du 25/12, n° 9 : un appel bloqué (partage mort) ne retient que son
// montage, une seule lecture reste en attente, et la suivante repart après.
func TestLectureBornee(t *testing.T) {
	var l lectureBornee[int]
	mort, appels := make(chan struct{}), make(chan struct{}, 8)
	bloque := func() (int, error) { appels <- struct{}{}; <-mort; return 1, nil }
	debut := time.Now()
	for range 5 {
		if _, ok := l.lire("/mnt/nas", 20*time.Millisecond, bloque); ok {
			t.Fatal("lecture bloquée rendue comme réussie")
		}
	}
	if d := time.Since(debut); d > time.Second || len(appels) != 1 {
		t.Errorf("%d appels en attente (1 au plus), %v", len(appels), d)
	}
	if v, ok := l.lire("/", time.Second, func() (int, error) { return 7, nil }); !ok || v != 7 {
		t.Errorf("autre montage retenu : %d %v", v, ok)
	}
	if _, ok := l.lire("/ferme", time.Second, func() (int, error) { return 7, os.ErrPermission }); ok {
		t.Error("échec rendu comme réussi")
	}
	close(mort)
	for range 200 {
		if v, ok := l.lire("/mnt/nas", time.Second, func() (int, error) { return 9, nil }); ok && v == 9 {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Error("montage jamais relu après le retour du partage")
}

// Revue du 25/12, n° 20 : un conteneur arrêté garde sa dernière santé dans
// Docker (« unhealthy ») ; elle n'est plus envoyée.
func TestSanteConteneurArrete(t *testing.T) {
	const unhealthy = `{"HostConfig":{"RestartPolicy":{"Name":"always"}},"State":{"Health":{"Status":"unhealthy","FailingStreak":3,"Log":[{"ExitCode":1,"Output":"non"}]}}}`
	reponses := map[string]string{
		"/containers/json":                  `[{"Id":"aaaaaaaaaaaaaaaa","Names":["/arrete"],"State":"exited"},{"Id":"bbbbbbbbbbbbbbbb","Names":["/marche"],"State":"running"}]`,
		"/containers/aaaaaaaaaaaaaaaa/json": unhealthy, "/containers/bbbbbbbbbbbbbbbb/json": unhealthy,
		"/containers/bbbbbbbbbbbbbbbb/stats": `{}`,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s, ok := reponses[r.URL.Path]; ok {
			_, _ = w.Write([]byte(s))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	d, err := NewDocker(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	var arrete, marche int
	for k := range collecter(t, d) {
		if !strings.Contains(k, "health") {
			continue
		}
		if strings.Contains(k, "=arrete") {
			arrete++
		}
		if strings.Contains(k, "=marche") {
			marche++
		}
	}
	if arrete != 0 || marche == 0 {
		t.Errorf("séries de santé : %d pour l'arrêté (0 attendu), %d pour celui en marche", arrete, marche)
	}
}
