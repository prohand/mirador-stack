// SPDX-License-Identifier: GPL-3.0-or-later

package journaux

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"mirador-stack/internal/server/stockage"
)

// Revue du 17/12 : deux effacements lancés coup sur coup (machine renommée :
// nom actuel + ancien nom) passent l'un après l'autre ; le segment de
// l'heure en cours est réécrit malgré les écritures qui continuent ; les
// autres machines sont intactes, aucun bloc abîmé.
func TestEffacementsSimultanes(t *testing.T) {
	dossier := t.TempDir()
	h := nouvelleHorloge(t0.Add(50 * time.Minute)) // tout est dans l'heure en cours
	m := ouvrir(t, dossier, h, 8<<10)
	remplir(t, m, 3000) // pc et nas
	var web []stockage.Ligne
	for i := range 300 {
		web = append(web, ligne(time.Duration(i)*time.Second, "web", "info", "GET /"))
	}
	if err := m.Ecrire(ctx, web); err != nil {
		t.Fatal(err)
	}
	jusqu := t0.Add(time.Hour)
	if err := m.Effacer("nas", jusqu); err != nil {
		t.Fatal(err)
	}
	if err := m.Effacer("pc", jusqu); err != nil {
		t.Fatal(err)
	}
	// Les écritures continuent pendant l'effacement (même heure).
	for i := range 20 {
		if err := m.Ecrire(ctx, []stockage.Ligne{ligne(51*time.Minute+time.Duration(i)*time.Second, "web", "info", "GET /apres")}); err != nil {
			t.Fatal(err)
		}
		if err := m.Vider(); err != nil {
			t.Fatal(err)
		}
	}
	attendreEffaces(t, m, 3000)
	if err := m.Fermer(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dossier, fichierMasques)); err != nil {
		t.Fatal(err)
	}
	m = ouvrir(t, dossier, h, 8<<10)
	defer m.Fermer()
	if a := m.BlocsAbimes.Load(); a != 0 {
		t.Fatalf("%d bloc(s) abîmé(s) : segments mélangés", a)
	}
	for host, n := range map[string]int{"nas": 0, "pc": 0, "web": 320} {
		if g := compterMachine(t, m, host); g != n {
			t.Errorf("%s : %d lignes sur le disque, %d attendues", host, g, n)
		}
	}
}

// La sauvegarde fige la liste : aucun segment remplacé tant qu'elle copie ;
// l'effacement attend puis se termine.
func TestSegmentsFigesPendantSauvegarde(t *testing.T) {
	dossier := t.TempDir()
	h := nouvelleHorloge(t0.Add(3 * time.Hour)) // segments d'heures passées
	m := ouvrir(t, dossier, h, 8<<10)
	remplir(t, m, 2000)
	segs, liberer, err := m.Segments()
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Effacer("nas", t0.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	for _, s := range segs {
		if s.Contenu != nil {
			continue
		}
		if info, err := os.Stat(s.Chemin); err != nil || info.Size() != s.Taille {
			t.Errorf("%s changé pendant la copie : %v %v", s.Nom, info, err)
		}
	}
	if m.Effaces.Load() != 0 {
		t.Error("effacement fini pendant la copie")
	}
	liberer()
	attendreEffaces(t, m, 1000)
	if err := m.Fermer(); err != nil {
		t.Fatal(err)
	}
}

// Restes d'un arrêt brutal (segment en réécriture, masques) : retirés au
// démarrage ; le reste n'est pas touché.
func TestTemporairesRetires(t *testing.T) {
	dossier := t.TempDir()
	for _, n := range []string{".2026111003.seg.tmp-42", ".masques.json.tmp-7"} {
		if err := os.WriteFile(filepath.Join(dossier, n), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	m := ouvrir(t, dossier, nouvelleHorloge(t0), 8<<10)
	defer m.Fermer()
	if e, _ := os.ReadDir(dossier); len(e) != 0 {
		t.Errorf("restent : %v", e)
	}
}

// attendreEffaces : l'arrêt du moteur interrompt un effacement (voulu) ;
// les tests attendent sa fin avant d'arrêter.
func attendreEffaces(t *testing.T, m *Moteur, n uint64) {
	t.Helper()
	for range 200 {
		if m.Effaces.Load() >= n {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("effacées : %d, %d attendues", m.Effaces.Load(), n)
}

// Segment de l'heure en cours : rouvert par les écritures pendant que
// l'effacement traite les heures passées ; il doit être réécrit quand même
// (avant : laissé, « segment modifié pendant la réécriture »).
func TestEffacerHeureEnCours(t *testing.T) {
	avant := pauseReecriture
	pauseReecriture = 100 * time.Millisecond
	defer func() { pauseReecriture = avant }()
	dossier := t.TempDir()
	h := nouvelleHorloge(t0)
	m := ouvrir(t, dossier, h, 8<<10)
	for k := range 4 {
		h.regler(t0.Add(time.Duration(k)*time.Hour + 10*time.Minute))
		var lot []stockage.Ligne
		for i := range 200 {
			d := time.Duration(k)*time.Hour + time.Duration(i)*time.Second
			lot = append(lot, ligne(d, "nas", "info", "a"), ligne(d, "pc", "info", "b"))
		}
		if err := m.Ecrire(ctx, lot); err != nil {
			t.Fatal(err)
		}
		if err := m.Vider(); err != nil {
			t.Fatal(err)
		}
	}
	h.regler(t0.Add(3*time.Hour + 50*time.Minute))
	if err := m.Effacer("nas", t0.Add(4*time.Hour)); err != nil {
		t.Fatal(err)
	}
	for i := range 5 { // écritures pendant l'effacement, même heure
		if err := m.Ecrire(ctx, []stockage.Ligne{ligne(3*time.Hour+51*time.Minute+time.Duration(i)*time.Second, "pc", "info", "c")}); err != nil {
			t.Fatal(err)
		}
		if err := m.Vider(); err != nil {
			t.Fatal(err)
		}
		time.Sleep(30 * time.Millisecond)
	}
	attendreEffaces(t, m, 800)
	if err := m.Fermer(); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(filepath.Join(dossier, fichierMasques))
	m = ouvrir(t, dossier, h, 8<<10)
	defer m.Fermer()
	r := Requete{Debut: t0.Add(-time.Hour).UnixMilli(), Fin: t0.Add(5 * time.Hour).UnixMilli(), Limite: 100000}
	for host, n := range map[string]int{"nas": 0, "pc": 805} {
		r.Champs = map[string]string{"host": host}
		res, err := m.Chercher(ctx, r, lim)
		if err != nil || len(res.Lignes) != n {
			t.Errorf("%s : %d lignes sur le disque, %d attendues (%v)", host, len(res.Lignes), n, err)
		}
	}
}

// Revue du 17/12 (SPEC § 232) : un effacement qui attend la fin d'une
// sauvegarde ne bloque plus les recherches (page Logs, extraits de logs
// des alertes) ; il se fait une fois la sauvegarde finie.
func TestRechercheLibrePendantSauvegardeEtEffacement(t *testing.T) {
	h := nouvelleHorloge(t0.Add(3 * time.Hour))
	m := ouvrir(t, t.TempDir(), h, 8<<10)
	remplir(t, m, 2000)
	_, liberer, err := m.Segments() // sauvegarde en cours
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Effacer("nas", t0.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond) // l'effacement attend la sauvegarde
	fini := make(chan struct{})
	go func() {
		d, f := periode(2 * time.Hour)
		_, _ = m.Chercher(ctx, Requete{Debut: d, Fin: f, Limite: 10}, lim)
		close(fini)
	}()
	select {
	case <-fini:
	case <-time.After(2 * time.Second):
		t.Error("recherche bloquée tant que la sauvegarde copie")
	}
	liberer()
	<-fini
	_ = m.Fermer()
}
