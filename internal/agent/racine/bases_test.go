// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package racine

import (
	"database/sql"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

const enteteSQLite = "SQLite format 3\x00"

func ecrireFichier(t testing.TB, chemin, contenu string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(chemin), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(chemin, []byte(contenu), 0o600); err != nil {
		t.Fatal(err)
	}
}

// fauxProcessus : dossier /proc/<pid> avec ses fichiers ouverts.
func fauxProcessus(t testing.TB, proc string, pid int, comm, cgroup string, ouverts ...string) {
	t.Helper()
	d := filepath.Join(proc, strconv.Itoa(pid))
	ecrireFichier(t, filepath.Join(d, "comm"), comm+"\n")
	ecrireFichier(t, filepath.Join(d, "cgroup"), "0::"+cgroup+"\n")
	if err := os.MkdirAll(filepath.Join(d, "fd"), 0o750); err != nil {
		t.Fatal(err)
	}
	for i, o := range ouverts {
		if err := os.Symlink(o, filepath.Join(d, "fd", strconv.Itoa(i))); err != nil {
			t.Fatal(err)
		}
	}
}

func trouver(l []BaseFichier, chemin string) *BaseFichier {
	for i := range l {
		if l[i].Chemin == chemin {
			return &l[i]
		}
	}
	return nil
}

// Une vraie base SQLite, ouverte par ce programme de test, trouvée dans le
// vrai /proc ; puis fermée.
func TestBasesFichierReelle(t *testing.T) {
	chemin := filepath.Join(t.TempDir(), "notes.db")
	db, err := sql.Open("sqlite", chemin)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"PRAGMA journal_mode=WAL", "CREATE TABLE a(x)", "INSERT INTO a VALUES (randomblob(200000))"} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	maintenant := time.Now()
	l, _, err := lireBasesFichier("/proc", nil, nil, maintenant)
	if err != nil {
		t.Fatal(err)
	}
	b := trouver(l, chemin)
	if b == nil || b.Moteur != "sqlite" || !b.Ouverte || b.Octets == 0 || b.Journal < 200000 || b.Programme == "" || time.Since(b.Ecriture) > time.Minute {
		t.Fatalf("base ouverte : %+v", b)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	// Fermée : gardée une journée, puis oubliée ; donnée par son chemin : lue.
	l2, _, _ := lireBasesFichier("/proc", nil, l, maintenant.Add(time.Hour))
	if b := trouver(l2, chemin); b == nil || b.Ouverte {
		t.Errorf("base fermée depuis peu : %+v", b)
	}
	l2, _, _ = lireBasesFichier("/proc", nil, l, maintenant.Add(25*time.Hour))
	if b := trouver(l2, chemin); b != nil {
		t.Errorf("base fermée depuis un jour : %+v", b)
	}
	l2, _, _ = lireBasesFichier("/proc", []string{filepath.Dir(chemin) + "/*.db"}, nil, maintenant)
	if b := trouver(l2, chemin); b == nil || b.Ouverte || b.Octets < 200000 {
		t.Errorf("base donnée par son chemin : %+v", b)
	}
}

func TestBasesFichierTri(t *testing.T) {
	proc, d := t.TempDir(), t.TempDir()
	f := func(nom, contenu string) string {
		c := filepath.Join(d, nom)
		ecrireFichier(t, c, contenu)
		return c
	}
	id := strings.Repeat("ab12", 16)
	duck := f("ventes.duckdb", "\x00\x01\x02\x03\x04\x05\x06\x07DUCK\x40\x00\x00\x00"+strings.Repeat("x", 500))
	duckWal := f("ventes.duckdb.wal", strings.Repeat("w", 70))
	sq := f("app.db", enteteSQLite+strings.Repeat("x", 100))
	sansExt := f("Donnees", enteteSQLite)
	sansExtWal := f("Donnees-wal", "abc")
	bolt := f("meta.db", strings.Repeat("\x00", 64))
	vide := f("vide.sqlite", "")
	navig := f(".mozilla/cookies.sqlite", enteteSQLite)
	invite := f("invite.db", enteteSQLite)
	piege := f("mau\nvais.db", enteteSQLite)
	fauxDossier := filepath.Join(d, "dossier.db")
	if err := os.Mkdir(fauxDossier, 0o750); err != nil {
		t.Fatal(err)
	}
	fauxProcessus(t, proc, 10, "metabase", "/system.slice/docker-"+id+".scope", duck, duckWal, "socket:[12]", "/dev/null")
	fauxProcessus(t, proc, 20, "app", "/system.slice/app.service", sq, sansExt, sansExtWal, bolt, vide, navig, piege, fauxDossier, "/n/existe/pas.db")
	fauxProcessus(t, proc, 30, "autre", "/system.slice/autre.service", sq)
	fauxProcessus(t, proc, 40, "ct", "/lxc/105/ns/system.slice/x.service", invite)
	l, _, err := lireBasesFichier(proc, nil, []BaseFichier{
		{Chemin: "/vieux", Conteneur: "ffffffffffff", Moteur: "sqlite", Vue: time.Now()}, // conteneur disparu
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	var noms []string
	for _, b := range l {
		noms = append(noms, filepath.Base(b.Chemin)+":"+b.Moteur+":"+b.Programme+":"+b.Conteneur+":"+strconv.FormatInt(b.Journal, 10))
	}
	if voulu := []string{"ventes.duckdb:duckdb:metabase:" + id[:12] + ":70", "app.db:sqlite:app::0", "Donnees:sqlite:app::3"}; !slices.Equal(noms, voulu) {
		t.Errorf("trouvées : %q\nvoulu : %q", noms, voulu)
	}
}

// Beaucoup de bases : les plus grosses seulement.
func TestBasesFichierBornees(t *testing.T) {
	proc, d := t.TempDir(), t.TempDir()
	var l []string
	for i := range 60 {
		c := filepath.Join(d, strconv.Itoa(i)+".db")
		ecrireFichier(t, c, enteteSQLite+strings.Repeat("x", i))
		l = append(l, c)
	}
	fauxProcessus(t, proc, 5, "a", "/", l...)
	got, _, err := lireBasesFichier(proc, nil, nil, time.Now())
	if err != nil || len(got) != maxBasesFichier || filepath.Base(got[0].Chemin) != "59.db" {
		t.Errorf("%d bases, %v", len(got), err)
	}
}

// Coût d'un passage : 400 programmes de 60 fichiers ouverts, 20 bases.
func BenchmarkBasesFichier(b *testing.B) {
	proc, d := b.TempDir(), b.TempDir()
	for p := range 400 {
		var l []string
		for i := range 60 {
			l = append(l, "/usr/lib/x/"+strconv.Itoa(p)+"-"+strconv.Itoa(i)+".so")
		}
		if p < 20 {
			c := filepath.Join(d, strconv.Itoa(p)+".db")
			ecrireFichier(b, c, enteteSQLite)
			l = append(l, c)
		}
		fauxProcessus(b, proc, p+1, "a", "/", l...)
	}
	b.ReportAllocs()
	for b.Loop() {
		if l, _, err := lireBasesFichier(proc, nil, nil, time.Now()); err != nil || len(l) != 20 {
			b.Fatal(len(l), err)
		}
	}
}

// SPEC § 434 : Gladys (Node.js 24) s'annonce « MainThread ».
func TestNomProgramme(t *testing.T) {
	proc := t.TempDir()
	fauxProcessus(t, proc, 7, "MainThread", "/")
	d := filepath.Join(proc, "7")
	if n := nomProgramme(d); n != "MainThread" {
		t.Error(n)
	}
	if err := os.Symlink("/usr/local/bin/node", filepath.Join(d, "exe")); err != nil {
		t.Fatal(err)
	}
	if n := nomProgramme(d); n != "node" {
		t.Error(n)
	}
}

// Sans le droit de voir les fichiers ouverts, le nombre de programmes cachés
// est rendu (avant : une liste vide, sans un mot).
func TestBasesFichierRefus(t *testing.T) {
	_, refus, err := lireBasesFichier("/proc", nil, nil, time.Now())
	if err != nil || (refus == 0 && os.Getuid() != 0) {
		t.Errorf("%d programme(s) cachés (%v)", refus, err)
	}
}

// SPEC § 468 : un programme à beaucoup de processus ne compte qu'une fois.
func TestBasesFichierBeaucoupDeProcessus(t *testing.T) {
	proc, d := t.TempDir(), t.TempDir()
	var l []string
	for i := range 6 {
		c := filepath.Join(d, strconv.Itoa(i)+".db")
		contenu := enteteSQLite
		if i == 5 {
			contenu = "pas une base du tout"
		}
		ecrireFichier(t, c, contenu)
		l = append(l, c)
	}
	for p := range 120 {
		fauxProcessus(t, proc, p+1, "web", "/", l...)
	}
	autre := filepath.Join(d, "autre.db")
	ecrireFichier(t, autre, enteteSQLite)
	fauxProcessus(t, proc, 900, "autre", "/", autre)
	got, _, err := lireBasesFichier(proc, nil, nil, time.Now())
	if err != nil || len(got) != 6 || trouver(got, autre) == nil {
		t.Errorf("%d bases, %v", len(got), err)
	}
}

// SPEC § 468 : base partagée par deux conteneurs, le premier redémarre.
func TestBasePartageeSansDouble(t *testing.T) {
	proc, d := t.TempDir(), t.TempDir()
	c := filepath.Join(d, "a.db")
	ecrireFichier(t, c, enteteSQLite)
	a, b := strings.Repeat("a", 64), strings.Repeat("b", 64)
	fauxProcessus(t, proc, 10, "a", "/system.slice/docker-"+a+".scope", c)
	fauxProcessus(t, proc, 20, "b", "/system.slice/docker-"+b+".scope", c)
	l, _, err := lireBasesFichier(proc, nil, nil, time.Now())
	if err != nil || len(l) != 1 || l[0].Conteneur != a[:12] {
		t.Fatalf("%+v %v", l, err)
	}
	l[0].Chemin = "/data/a.db" // chaque conteneur la voit sous son chemin
	if err := os.RemoveAll(filepath.Join(proc, "10")); err != nil {
		t.Fatal(err)
	}
	fauxProcessus(t, proc, 30, "a", "/system.slice/docker-"+a+".scope", c)
	l, _, err = lireBasesFichier(proc, nil, l, time.Now())
	if err != nil || len(l) != 1 || !l[0].Ouverte || l[0].Conteneur != b[:12] {
		t.Errorf("%+v %v", l, err)
	}
}
