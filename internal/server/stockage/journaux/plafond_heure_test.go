// SPDX-License-Identifier: GPL-3.0-or-later

package journaux

import (
	"bytes"
	"encoding/base64"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"mirador-stack/internal/server/stockage"
)

const blocPlafond = 64 << 10 // blocs des tests de ce fichier

// noyer envoie environ « octets » de logs presque incompressibles (deux
// machines, une ligne sur deux), une milliseconde par ligne après *t1.
// Aucun lot ne doit être refusé ; apres est appelé après chaque lot.
func noyer(t *testing.T, m *Moteur, r *rand.ChaCha8, t1 *int64, octets int, apres func()) {
	t.Helper()
	brut := make([]byte, 3<<10)
	for envoye := 0; envoye < octets; {
		lot := make([]stockage.Ligne, 0, 20)
		for i := range 20 {
			_, _ = r.Read(brut)
			host := "bavarde"
			if i%2 == 1 {
				host = "nas"
			}
			*t1++
			lot = append(lot, stockage.Ligne{T: *t1, Msg: base64.StdEncoding.EncodeToString(brut), Champs: map[string]string{"host": host}})
			envoye += len(brut)
		}
		if err := m.Ecrire(ctx, lot); err != nil {
			t.Fatalf("lot refusé : %v", err)
		}
		if apres != nil {
			apres()
		}
	}
}

// surDisque : octets réellement présents dans le dossier des logs.
func surDisque(t *testing.T, dossier string) int64 {
	t.Helper()
	entrees, err := os.ReadDir(dossier)
	if err != nil {
		t.Fatal(err)
	}
	var n int64
	for _, e := range entrees {
		if info, err := e.Info(); err == nil {
			n += info.Size()
		}
	}
	return n
}

// verifierOrdre : segments fermés sauf le dernier, numéros et lignes dans
// l'ordre d'écriture. Rend le nombre de segments et le dernier numéro.
func verifierOrdre(t *testing.T, m *Moteur) (segments, dernier int) {
	t.Helper()
	m.mu.Lock()
	defer m.mu.Unlock()
	var tmax int64
	for i, f := range m.fichiers {
		num := numeroSegment(filepath.Base(f.chemin))
		if num <= dernier || (len(f.blocs) > 0 && f.tmin <= tmax) {
			t.Fatalf("segment %s mal placé (après le numéro %d)", f.chemin, dernier)
		}
		if f.f != nil && i != len(m.fichiers)-1 {
			t.Fatalf("segment %s resté ouvert", f.chemin)
		}
		dernier, tmax = num, max(tmax, f.tmax)
	}
	return len(m.fichiers), dernier
}

// Une seule machine envoie trois fois le plafond dans la même heure (horloge
// arrêtée : aucune purge de la minute). Avant, le segment en cours grossissait
// sans limite et remplissait le disque. Les logs tiennent sous le plafond (à
// un segment et deux blocs près), sans refuser de lot, pendant une sauvegarde,
// après un redémarrage et après un effacement.
func TestPlafondDansLHeure(t *testing.T) {
	const plafond = 4 << 20
	const borne = plafond + 1<<20 + 2*blocPlafond
	dossier := t.TempDir()
	h := nouvelleHorloge(t0.Add(10 * time.Minute))
	r := rand.NewChaCha8([32]byte{35})
	t1 := t0.UnixMilli()
	m := ouvrir(t, dossier, h, blocPlafond)
	if err := m.Regler(Reglages{Retention: 24 * time.Hour, MaxOctets: plafond}); err != nil {
		t.Fatal(err)
	}
	sousPlafond := func() {
		t.Helper()
		if n, d := m.Taille(), surDisque(t, dossier); n > borne || d > borne {
			t.Fatalf("%d octets comptés, %d sur le disque : plus de %d", n, d, borne)
		}
	}
	noyer(t, m, r, &t1, 3*plafond, sousPlafond)
	segments, dernier := verifierOrdre(t, m)
	if segments > 6 || dernier < 10 {
		t.Fatalf("%d segments gardés, dernier numéro %d", segments, dernier)
	}
	if m.Taille() < plafond/2 {
		t.Fatalf("%d octets gardés : la purge en retire trop", m.Taille())
	}

	// Sauvegarde en cours pendant que la purge retire les segments listés :
	// celui qui est ouvert se lit jusqu'au bout ; les autres sont absents ou
	// intacts, jamais remplacés par un nouveau fichier du même nom.
	segs, liberer, err := m.Segments()
	if err != nil {
		t.Fatal(err)
	}
	copies := make([][]byte, len(segs))
	for i, s := range segs {
		if copies[i], err = os.ReadFile(s.Chemin); err != nil || int64(len(copies[i])) != s.Taille {
			t.Fatalf("%s : %d octets, %d attendus (%v)", s.Nom, len(copies[i]), s.Taille, err)
		}
	}
	ouvert, err := os.Open(segs[0].Chemin)
	if err != nil {
		t.Fatal(err)
	}
	defer ouvert.Close()
	noyer(t, m, r, &t1, 2<<20, sousPlafond)
	if _, err := os.Stat(segs[0].Chemin); !os.IsNotExist(err) {
		t.Fatalf("segment le plus ancien encore là : %v", err)
	}
	if b, err := io.ReadAll(ouvert); err != nil || !bytes.Equal(b, copies[0]) {
		t.Errorf("segment purgé pendant sa copie : %d octets lus sur %d, %v", len(b), len(copies[0]), err)
	}
	for i, s := range segs {
		b, err := os.ReadFile(s.Chemin)
		if err == nil && !bytes.HasPrefix(b, copies[i]) {
			t.Errorf("%s remplacé pendant la sauvegarde", s.Nom)
		}
	}
	liberer()

	// Redémarrage dans la même heure : même ordre, numéros qui continuent.
	_, dernier = verifierOrdre(t, m)
	if err := m.Fermer(); err != nil {
		t.Fatal(err)
	}
	m = ouvrir(t, dossier, h, blocPlafond)
	if err := m.Regler(Reglages{Retention: 24 * time.Hour, MaxOctets: plafond}); err != nil {
		t.Fatal(err)
	}
	if a := m.BlocsAbimes.Load(); a != 0 {
		t.Fatalf("%d bloc(s) abîmé(s)", a)
	}
	noyer(t, m, r, &t1, plafond, sousPlafond)
	if _, d := verifierOrdre(t, m); d <= dernier {
		t.Fatalf("dernier numéro %d après redémarrage, %d avant", d, dernier)
	}
	// Les dernières lignes sont là (celles en mémoire comprises).
	if res, err := m.Chercher(ctx, Requete{Debut: t1 - 9, Fin: t1}, lim); err != nil || len(res.Lignes) != 10 {
		t.Fatalf("%d des 10 dernières lignes trouvées, %v", len(res.Lignes), err)
	}

	// Effacement d'une machine : tous les segments de l'heure sont réécrits,
	// puis le plafond tient toujours.
	attendues := compterMachine(t, m, "nas")
	if err := m.Effacer("bavarde", t0.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	attendreEffaces(t, m, 1)
	if n := compterMachine(t, m, "nas"); n != attendues || compterMachine(t, m, "bavarde") != 0 {
		t.Errorf("après effacement : %d lignes de nas, %d attendues", n, attendues)
	}
	noyer(t, m, r, &t1, 2*plafond, sousPlafond)
	verifierOrdre(t, m)
	if err := m.Fermer(); err != nil {
		t.Fatal(err)
	}
}

// Taille d'un segment : 1/16 du plafond, 1 Mio au moins ; sans plafond, un
// seul fichier par heure, comme avant. Plafond baissé à chaud : le gros
// segment en cours est fermé puis purgé dès le bloc suivant.
func TestSegmentPlein(t *testing.T) {
	m := ouvrir(t, t.TempDir(), nouvelleHorloge(t0), blocPlafond)
	defer m.Fermer()
	for _, c := range []struct{ plafond, seuil int64 }{
		{1, 1 << 20}, {16 << 20, 1 << 20}, {64 << 20, 4 << 20}, {4 << 30, 256 << 20}, {4 << 40, 256 << 30}} {
		m.mu.Lock()
		m.reglages.MaxOctets = c.plafond
		if m.plein(&fichier{taille: c.seuil - 1}) || !m.plein(&fichier{taille: c.seuil}) {
			t.Errorf("plafond %d : segment plein à %d octets attendu", c.plafond, c.seuil)
		}
		m.reglages.MaxOctets = 0
		if m.plein(&fichier{taille: 1 << 50}) {
			t.Error("segment plein sans plafond")
		}
		m.mu.Unlock()
	}

	r := rand.NewChaCha8([32]byte{36})
	t1 := t0.UnixMilli()
	noyer(t, m, r, &t1, 3<<20, nil)
	if n, _ := verifierOrdre(t, m); n != 1 {
		t.Fatalf("%d segments sans plafond, 1 attendu", n)
	}
	if err := m.Regler(Reglages{Retention: 24 * time.Hour, MaxOctets: 2 << 20}); err != nil {
		t.Fatal(err)
	}
	noyer(t, m, r, &t1, 2*blocPlafond, nil)
	if n, d := verifierOrdre(t, m); n != 1 || d != 2 || m.Taille() > 1<<20 {
		t.Fatalf("plafond baissé : %d segment(s), dernier numéro %d, %d octets", n, d, m.Taille())
	}
}

// Pannes au moment de changer de segment : aucun lot refusé de plus qu'avant.
func TestSegmentPleinPannes(t *testing.T) {
	dossier := t.TempDir()
	m := ouvrir(t, dossier, nouvelleHorloge(t0), blocPlafond)
	defer m.Fermer()
	if err := m.Regler(Reglages{Retention: 24 * time.Hour, MaxOctets: 16 << 20}); err != nil {
		t.Fatal(err)
	}
	r := rand.NewChaCha8([32]byte{37})
	t1 := t0.UnixMilli()

	// Création de fichier impossible : la suite reste dans le segment plein.
	noyer(t, m, r, &t1, 2*blocPlafond, nil)
	m.mu.Lock()
	m.opt.Dossier = filepath.Join(dossier, "absent")
	m.mu.Unlock()
	noyer(t, m, r, &t1, 5<<19, nil)
	if n, d := verifierOrdre(t, m); n != 1 || d != 1 || m.Taille() < 2<<20 {
		t.Fatalf("%d segment(s), dernier numéro %d, %d octets", n, d, m.Taille())
	}
	m.mu.Lock()
	m.opt.Dossier = dossier
	m.mu.Unlock()
	noyer(t, m, r, &t1, 2*blocPlafond, nil)
	if n, d := verifierOrdre(t, m); n != 2 || d != 2 {
		t.Fatalf("création de nouveau possible : %d segment(s), dernier numéro %d", n, d)
	}

	// Écriture partielle impossible à effacer : « -2 » abandonné, « -3 »
	// prend la suite, puis « -4 » une fois « -3 » plein.
	retablir := disquePlein(t, true)
	avantCouper := couper
	couper = func(*os.File, int64) error { return syscall.EIO }
	t.Cleanup(func() { couper = avantCouper })
	if err := m.Vider(); err == nil {
		t.Fatal("écriture partielle non signalée")
	}
	retablir()
	couper = avantCouper
	if err := m.Vider(); err != nil {
		t.Fatal(err)
	}
	noyer(t, m, r, &t1, 3<<19, nil)
	if n, d := verifierOrdre(t, m); n != 4 || d != 4 {
		t.Fatalf("après un segment abandonné : %d segments, dernier numéro %d", n, d)
	}
}
