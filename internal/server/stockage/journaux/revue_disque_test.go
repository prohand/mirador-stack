// SPDX-License-Identifier: GPL-3.0-or-later

package journaux

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"mirador-stack/internal/server/stockage"
)

// disquePlein remplace l'écriture des blocs : chaque appel écrit la moitié
// du bloc (si partiel) puis échoue comme un disque plein. Rétabli à la fin
// du test.
func disquePlein(t *testing.T, partiel bool) (retablir func()) {
	t.Helper()
	avant := ecrireBloc
	ecrireBloc = func(f *os.File, b []byte) (int, error) {
		if partiel {
			n, _ := f.Write(b[:len(b)/2])
			return n, syscall.ENOSPC
		}
		return 0, syscall.ENOSPC
	}
	retablir = func() { ecrireBloc = avant }
	t.Cleanup(retablir)
	return retablir
}

func lot(n int, debut time.Duration, host string) []stockage.Ligne {
	out := make([]stockage.Ligne, n)
	for i := range out {
		out[i] = ligne(debut+time.Duration(i)*time.Millisecond, host, "info", fmt.Sprintf("ligne %d de %s, assez longue pour remplir", i, host))
	}
	return out
}

func compter(t *testing.T, m *Moteur) int {
	t.Helper()
	res, err := m.Chercher(ctx, Requete{Debut: t0.Add(-time.Hour).UnixMilli(), Fin: t0.Add(time.Hour).UnixMilli(), Limite: 100000}, lim)
	if err != nil {
		t.Fatal(err)
	}
	return len(res.Lignes)
}

// Revue du 29/11 (S1) : disque plein. Avant, le tampon était vidé AVANT
// l'écriture : les lignes déjà acquittées (204) étaient perdues.
func TestRevueDisquePleinGardeLesLignes(t *testing.T) {
	h := nouvelleHorloge(t0)
	m := ouvrir(t, t.TempDir(), h, 8<<10)
	defer m.Fermer()

	if err := m.Ecrire(ctx, lot(10, 0, "pc")); err != nil { // acquitté, en mémoire
		t.Fatal(err)
	}
	retablir := disquePlein(t, false)
	if err := m.Vider(); err == nil {
		t.Fatal("vidage réussi sur un disque plein")
	}
	if n := compter(t, m); n != 10 {
		t.Fatalf("%d lignes encore visibles, 10 attendues (gardées en mémoire)", n)
	}
	// Tant que le disque refuse : lot refusé (503 pour l'agent, qui le garde).
	if err := m.Ecrire(ctx, lot(5, time.Second, "pc")); err == nil {
		t.Fatal("lot accepté alors que le disque est en panne")
	}
	// Panne déclarée seulement après 3 min d'échecs.
	if panne, _ := m.Sante.EnPanne(h.maintenant().Add(time.Minute), 3*time.Minute); panne {
		t.Error("panne déclarée trop tôt")
	}
	if panne, _ := m.Sante.EnPanne(h.maintenant().Add(4*time.Minute), 3*time.Minute); !panne {
		t.Error("panne non déclarée après 4 min d'échecs")
	}
	if m.Sante.Echecs.Load() == 0 {
		t.Error("échec non compté")
	}

	// Disque revenu : la tâche de fond réessaie (toutes les 5 s) et tout est écrit.
	retablir()
	h.regler(t0.Add(10 * time.Second))
	limite := time.Now().Add(5 * time.Second)
	for m.Blocs.Load() == 0 && time.Now().Before(limite) {
		time.Sleep(20 * time.Millisecond)
	}
	if m.Blocs.Load() != 1 {
		t.Fatal("bloc gardé non écrit après le retour du disque")
	}
	if err := m.Ecrire(ctx, lot(5, time.Second, "pc")); err != nil {
		t.Fatalf("lot refusé après le retour du disque : %v", err)
	}
	if panne, _ := m.Sante.EnPanne(h.maintenant().Add(time.Hour), 3*time.Minute); panne {
		t.Error("panne encore déclarée après une écriture réussie")
	}
	if n := compter(t, m); n != 15 {
		t.Fatalf("%d lignes, 15 attendues", n)
	}

	// Échec pendant un lot qui remplit le bloc : les lignes du lot sont
	// retirées (l'agent renverra le lot entier, sans doublon), les anciennes
	// gardées.
	disquePlein(t, false)
	if err := m.Ecrire(ctx, lot(500, 2*time.Second, "pc")); err == nil {
		t.Fatal("lot accepté alors que son bloc n'a pas pu être écrit")
	}
	m.mu.Lock()
	enAttente := len(m.lignesEnCours())
	m.mu.Unlock()
	if enAttente != 5 {
		t.Fatalf("%d lignes en attente, 5 attendues (celles d'avant le lot)", enAttente)
	}
}

// Revue du 29/11 (S1) : le tampon gardé pendant une panne est borné
// (4 blocs) ; les lignes en trop sont comptées perdues.
func TestRevueDisquePleinTamponBorne(t *testing.T) {
	h := nouvelleHorloge(t0)
	m, err := Ouvrir(Options{Dossier: t.TempDir(), Maintenant: h.maintenant, TailleBloc: 4 << 10, Partitions: 16})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Fermer()
	// 16 machines, chaque tampon presque plein (sous 4 Kio) : ~50 Kio en tout.
	for i := 0; i < 16; i++ {
		if err := m.Ecrire(ctx, lot(40, time.Duration(i)*time.Second, fmt.Sprintf("srv-%02d", i))); err != nil {
			t.Fatal(err)
		}
	}
	m.mu.Lock()
	total := len(m.lignesEnCours())
	m.mu.Unlock()
	disquePlein(t, false)
	// Passage à un seul tampon : rien n'est écrit, tout se retrouve dans un tampon, borné.
	if err := m.ReglerPartitions(1); err == nil {
		t.Fatal("vidage réussi sur un disque plein")
	}
	m.mu.Lock()
	reste, taille := len(m.lignesEnCours()), m.enCours[0].taille
	m.mu.Unlock()
	if taille > 4*(4<<10) || m.LignesPerdues.Load() == 0 || reste+int(m.LignesPerdues.Load()) != total {
		t.Fatalf("tampon %d octets, %d gardées + %d perdues sur %d", taille, reste, m.LignesPerdues.Load(), total)
	}
}

// Revue du 29/11 (S2) : écriture partielle. Avant, les octets écrits
// restaient en fin de segment : le bloc suivant était décalé et, au
// redémarrage, tous les bons blocs suivants étaient coupés.
func TestRevueEcriturePartielle(t *testing.T) {
	dir := t.TempDir()
	h := nouvelleHorloge(t0)
	m := ouvrir(t, dir, h, 1<<20)
	if err := m.Ecrire(ctx, lot(10, 0, "pc")); err != nil {
		t.Fatal(err)
	}
	if err := m.Vider(); err != nil {
		t.Fatal(err)
	}
	retablir := disquePlein(t, true)
	_ = m.Ecrire(ctx, lot(10, time.Second, "pc"))
	if err := m.Vider(); err == nil {
		t.Fatal("écriture partielle non signalée")
	}
	f := m.fichiers[len(m.fichiers)-1]
	if info, _ := os.Stat(f.chemin); info.Size() != f.taille {
		t.Fatalf("octets orphelins : fichier de %d octets, index %d", info.Size(), f.taille)
	}
	retablir()
	if err := m.Vider(); err != nil {
		t.Fatal(err)
	}
	if err := m.Ecrire(ctx, lot(10, 2*time.Second, "pc")); err != nil {
		t.Fatal(err)
	}
	if err := m.Fermer(); err != nil {
		t.Fatal(err)
	}
	m = ouvrir(t, dir, h, 1<<20)
	defer m.Fermer()
	if n := compter(t, m); n != 30 || m.BlocsAbimes.Load() != 0 {
		t.Fatalf("après redémarrage : %d lignes (30 attendues), %d blocs abîmés", n, m.BlocsAbimes.Load())
	}
}

// Revue du 29/11 (S2) : l'écriture partielle ne peut pas être effacée
// (Truncate en échec) : le segment est abandonné, la suite va dans
// « AAAAMMJJHH-2.seg », lu, purgé et sauvegardé comme les autres.
func TestRevueSegmentAbandonne(t *testing.T) {
	dir := t.TempDir()
	h := nouvelleHorloge(t0)
	m := ouvrir(t, dir, h, 1<<20)
	if err := m.Ecrire(ctx, lot(10, 0, "pc")); err != nil {
		t.Fatal(err)
	}
	if err := m.Vider(); err != nil {
		t.Fatal(err)
	}
	retablir := disquePlein(t, true)
	avantCouper := couper
	couper = func(*os.File, int64) error { return syscall.EIO }
	t.Cleanup(func() { couper = avantCouper })
	_ = m.Ecrire(ctx, lot(10, time.Second, "pc"))
	if err := m.Vider(); err == nil {
		t.Fatal("écriture partielle non signalée")
	}
	retablir()
	couper = avantCouper
	if err := m.Vider(); err != nil {
		t.Fatal(err)
	}
	segs, lib, err := m.Segments()
	lib()
	if err != nil || len(segs) != 2 || segs[0].Nom != "2026110912.seg" || segs[1].Nom != "2026110912-2.seg" {
		t.Fatalf("segments : %+v %v", segs, err)
	}
	if n := compter(t, m); n != 20 {
		t.Fatalf("%d lignes, 20 attendues", n)
	}
	if err := m.Fermer(); err != nil {
		t.Fatal(err)
	}
	// Redémarrage : la fin orpheline du premier segment est coupée, rien
	// d'autre n'est perdu ; on continue dans le dernier fichier de l'heure.
	m = ouvrir(t, dir, h, 1<<20)
	defer m.Fermer()
	if n := compter(t, m); n != 20 || m.BlocsAbimes.Load() != 1 {
		t.Fatalf("après redémarrage : %d lignes (20 attendues), %d blocs abîmés (1 attendu)", n, m.BlocsAbimes.Load())
	}
	if err := m.Ecrire(ctx, lot(10, 2*time.Second, "pc")); err != nil {
		t.Fatal(err)
	}
	if err := m.Vider(); err != nil {
		t.Fatal(err)
	}
	segs, lib, _ = m.Segments()
	lib()
	if len(segs) != 2 {
		t.Fatalf("un nouveau segment créé au lieu de continuer « -2 » : %+v", segs)
	}
	if !m.PlusAncien().Equal(t0) {
		t.Errorf("plus ancien : %v", m.PlusAncien())
	}
	// Purge : les deux fichiers de l'heure partent avec la rétention.
	h.regler(t0.Add(48 * time.Hour))
	if err := m.Regler(Reglages{Retention: time.Hour}); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	fs := len(m.fichiers)
	m.mu.Unlock()
	if fs != 1 { // le dernier (ouvert) est toujours gardé
		t.Fatalf("%d segments après purge", fs)
	}
}

// Revue du 29/11 (S7) : un segment illisible ou impossible à couper ne
// bloque plus le démarrage du serveur.
func TestRevueDemarrageSegmentAbime(t *testing.T) {
	dir := t.TempDir()
	h := nouvelleHorloge(t0)
	m := ouvrir(t, dir, h, 1<<20)
	if err := m.Ecrire(ctx, lot(10, 0, "pc")); err != nil {
		t.Fatal(err)
	}
	if err := m.Fermer(); err != nil {
		t.Fatal(err)
	}
	// Segment illisible (lien cassé : ouverture impossible, même en root).
	illisible := filepath.Join(dir, "2026110911.seg")
	if err := os.Symlink(filepath.Join(dir, "absent"), illisible); err != nil {
		t.Fatal(err)
	}
	// Fin abîmée, et coupe impossible (disque en lecture seule simulé).
	seg := filepath.Join(dir, "2026110912.seg")
	fd, err := os.OpenFile(seg, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fd.Write([]byte("MLB1 fin abîmée"))
	_ = fd.Close()
	avant := tronquer
	tronquer = func(string, int64) error { return syscall.EROFS }
	t.Cleanup(func() { tronquer = avant })

	m, err = Ouvrir(Options{Dossier: dir, Maintenant: h.maintenant, TailleBloc: 1 << 20})
	if err != nil {
		t.Fatalf("démarrage refusé : %v", err)
	}
	defer m.Fermer()
	if m.BlocsAbimes.Load() != 2 {
		t.Errorf("%d blocs abîmés comptés, 2 attendus", m.BlocsAbimes.Load())
	}
	if _, err := os.Lstat(illisible + ".abime"); err != nil {
		t.Errorf("segment illisible non mis de côté : %v", err)
	}
	if n := compter(t, m); n != 10 {
		t.Fatalf("%d lignes lisibles, 10 attendues", n)
	}
	// Le segment à la fin abîmée n'est plus jamais complété : la suite va ailleurs.
	if err := m.Ecrire(ctx, lot(10, time.Second, "pc")); err != nil {
		t.Fatal(err)
	}
	if err := m.Vider(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "2026110912-2.seg")); err != nil {
		t.Fatalf("suite non écrite dans un nouveau segment : %v", err)
	}
	if n := compter(t, m); n != 20 {
		t.Fatalf("%d lignes, 20 attendues", n)
	}
}

func TestHeureSegment(t *testing.T) {
	for nom, ok := range map[string]bool{"2026110912.seg": true, "2026110912-2.seg": true, "2026110912-12.seg": true,
		"2026110912-1.seg": false, "2026110912-x.seg": false, "2026110912.seg.abime": false, "x.seg": false} {
		if _, got := heureSegment(nom); got != ok {
			t.Errorf("%s : %v", nom, got)
		}
	}
	if numeroSegment("2026110912.seg") != 1 || numeroSegment("2026110912-3.seg") != 3 {
		t.Error("numéros")
	}
}
