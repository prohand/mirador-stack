// SPDX-License-Identifier: GPL-3.0-or-later

package journaux

import (
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"

	"mirador-stack/internal/server/stockage"
)

// compterMachine : lignes trouvées pour une machine sur 3 h autour de t0.
func compterMachine(t *testing.T, m *Moteur, host string) int {
	t.Helper()
	r := Requete{Debut: t0.Add(-time.Hour).UnixMilli(), Fin: t0.Add(2 * time.Hour).UnixMilli(), Limite: 100000,
		Champs: map[string]string{"host": host}}
	res, err := m.Chercher(ctx, r, lim)
	if err != nil {
		t.Fatal(err)
	}
	return len(res.Lignes)
}

// SPEC § 228 : logs d'une machine supprimée cachés tout de suite (et
// après un redémarrage) ; les lignes écrites après restent visibles.
func TestMasquer(t *testing.T) {
	dossier := t.TempDir()
	h := nouvelleHorloge(t0.Add(30 * time.Minute))
	m := ouvrir(t, dossier, h, 8<<10)
	remplir(t, m, 1000) // pc et nas, une ligne par seconde
	if compterMachine(t, m, "nas") != 500 || compterMachine(t, m, "pc") != 500 {
		t.Fatal("jeu d'essai inattendu")
	}
	// Pour une seule recherche (nom réutilisé, SPEC § 316) : rien n'est retenu.
	if r, err := m.Chercher(ctx, Requete{Debut: t0.UnixMilli(), Fin: t0.Add(2 * time.Hour).UnixMilli(), Champs: map[string]string{"host": "nas"}, Limite: 2000,
		Depuis: map[string]int64{"nas": t0.Add(time.Hour).UnixMilli()}}, LimitesRechercheDefaut()); err != nil || len(r.Lignes) != 0 {
		t.Errorf("%d lignes d'avant, %v", len(r.Lignes), err)
	}
	if n := compterMachine(t, m, "nas"); n != 500 {
		t.Errorf("masque d'une recherche retenu : %d lignes", n)
	}
	if err := m.Masquer("nas", t0.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if n := compterMachine(t, m, "nas"); n != 0 {
		t.Errorf("nas caché : %d lignes encore trouvées", n)
	}
	if n := compterMachine(t, m, "pc"); n != 500 {
		t.Errorf("pc touché par le masque : %d lignes", n)
	}
	// Nouvelle machine du même nom, après la suppression : visible.
	if err := m.Ecrire(ctx, []stockage.Ligne{ligne(90*time.Minute, "nas", "info", "nouvelle")}); err != nil {
		t.Fatal(err)
	}
	if n := compterMachine(t, m, "nas"); n != 1 {
		t.Errorf("ligne d'après la suppression : %d trouvée(s), 1 attendue", n)
	}
	segs, lib, _ := m.Segments()
	lib()
	if len(segs) == 0 || segs[len(segs)-1].Nom != fichierMasques || len(segs[len(segs)-1].Contenu) == 0 {
		t.Error("masques.json absent de la liste sauvegardée")
	}
	if err := m.Fermer(); err != nil {
		t.Fatal(err)
	}
	m = ouvrir(t, dossier, h, 8<<10)
	defer m.Fermer()
	if n := compterMachine(t, m, "nas"); n != 1 {
		t.Errorf("après redémarrage : %d ligne(s) de nas, 1 attendue (masque perdu ?)", n)
	}
}

// SPEC § 228 : Effacer retire vraiment les lignes du disque (vérifié sans
// le masque), garde celles des autres machines, et rend de la place.
func TestEffacer(t *testing.T) {
	dossier := t.TempDir()
	h := nouvelleHorloge(t0.Add(30 * time.Minute))
	m := ouvrir(t, dossier, h, 8<<10)
	remplir(t, m, 2000)
	// Lignes encore en mémoire (pas écrites) : retirées aussi.
	if err := m.Ecrire(ctx, []stockage.Ligne{ligne(35*time.Minute, "nas", "info", "en mémoire")}); err != nil {
		t.Fatal(err)
	}
	avant := m.Taille()
	if err := m.Effacer("nas", t0.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if n := compterMachine(t, m, "nas"); n != 0 {
		t.Errorf("nas encore visible pendant l'effacement : %d", n)
	}
	// Attendre la fin de la réécriture : un arrêt l'interrompt (la suite reste
	// cachée), et sur une machine chargée elle n'avait pas encore commencé.
	for fin := time.Now().Add(20 * time.Second); m.Effaces.Load() == 0 && time.Now().Before(fin); {
		time.Sleep(5 * time.Millisecond)
	}
	if err := m.Fermer(); err != nil {
		t.Fatal(err)
	}
	if m.Effaces.Load() != 1001 {
		t.Errorf("lignes effacées : %d, 1001 attendues", m.Effaces.Load())
	}
	if err := os.Remove(filepath.Join(dossier, fichierMasques)); err != nil {
		t.Fatal(err)
	}
	m = ouvrir(t, dossier, h, 8<<10)
	defer m.Fermer()
	if n := compterMachine(t, m, "nas"); n != 0 {
		t.Errorf("sans le masque : %d ligne(s) de nas encore sur le disque", n)
	}
	if n := compterMachine(t, m, "pc"); n != 1000 {
		t.Errorf("pc : %d lignes, 1000 attendues", n)
	}
	if apres := m.Taille(); apres >= avant {
		t.Errorf("taille %d → %d : rien de rendu", avant, apres)
	}
	if fichiers, _ := filepath.Glob(filepath.Join(dossier, "*.tmp")); len(fichiers) > 0 {
		t.Errorf("fichiers temporaires restés : %v", fichiers)
	}
}

// TestMesureEffacer : coût de l'effacement des logs d'une machine sur une
// journée du parc réel (≈ 1,4 M lignes, 25 machines). Lancée à la main :
// MESURE=1 go test -run TestMesureEffacer -v
func TestMesureEffacer(t *testing.T) {
	if os.Getenv("MESURE") == "" {
		t.Skip("MESURE=1 pour lancer la mesure")
	}
	dossier := t.TempDir()
	h := nouvelleHorloge(t0)
	m := ouvrir(t, dossier, h, 0)
	const parSeconde = 16
	for s := 0; s < 86400; s++ {
		h.regler(t0.Add(time.Duration(s) * time.Second))
		lot := make([]stockage.Ligne, 0, parSeconde)
		for i := 0; i < parSeconde; i++ {
			lot = append(lot, stockage.Ligne{T: t0.Add(time.Duration(s)*time.Second + time.Duration(i)*time.Millisecond).UnixMilli(),
				Msg:    "Accepted publickey for admin from 192.0.2.7 port " + strconv.Itoa(40000+s%20000) + " ssh2",
				Champs: map[string]string{"host": "machine" + strconv.Itoa((s*parSeconde+i)%25), "job": "journal", "level": "info"}})
		}
		if err := m.Ecrire(ctx, lot); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.Vider(); err != nil {
		t.Fatal(err)
	}
	h.regler(t0.Add(25 * time.Hour))
	avant := m.Taille()
	var ru0, ru1 syscall.Rusage
	_ = syscall.Getrusage(syscall.RUSAGE_SELF, &ru0)
	debut := time.Now()
	pauseReecriture = 0
	m.fin.Add(1)
	m.reecrire("machine7", t0.Add(25*time.Hour).UnixMilli())
	duree := time.Since(debut)
	_ = syscall.Getrusage(syscall.RUSAGE_SELF, &ru1)
	cpu := time.Duration(ru1.Utime.Nano()+ru1.Stime.Nano()-ru0.Utime.Nano()-ru0.Stime.Nano()) * time.Nanosecond
	t.Logf("disque %.1f → %.1f Mo ; %d lignes effacées ; durée %v ; CPU %v ; lu+écrit ≈ %.1f Mo",
		float64(avant)/1e6, float64(m.Taille())/1e6, m.Effaces.Load(), duree.Round(time.Millisecond), cpu.Round(time.Millisecond), 2*float64(avant)/1e6)
	_ = m.Fermer()
}
