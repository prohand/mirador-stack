// SPDX-License-Identifier: GPL-3.0-or-later

package sauvegarde

import (
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// placeSimulee remplace la lecture de la place libre ; appel(dossier) est
// fait à chaque contrôle. Rétablie à la fin du test.
func placeSimulee(t *testing.T, libre, total uint64, appel func(dossier string)) {
	t.Helper()
	avant := placeDisque
	placeDisque = func(dossier string) (uint64, uint64, error) {
		if appel != nil {
			appel(dossier)
		}
		return libre, total, nil
	}
	t.Cleanup(func() { placeDisque = avant })
}

func planificateurTest(t *testing.T, src Sources, maintenant *time.Time) *Planificateur {
	t.Helper()
	return &Planificateur{Sources: src, Cle: cle, Version: "test", Journal: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Maintenant: func() time.Time { return *maintenant }}
}

func lancer(t *testing.T, p *Planificateur, conserver int) Execution {
	t.Helper()
	r := ReglagesDefaut()
	r.Actif, r.Conserver = false, conserver
	if err := EcrireReglages(ctx, p.Sources.DB, r, "test", p.Maintenant()); err != nil {
		t.Fatal(err)
	}
	if _, err := Demander(ctx, p.Sources.DB, "commande", false, false, p.Maintenant()); err != nil {
		t.Fatal(err)
	}
	if err := p.Tour(ctx); err != nil {
		t.Fatal(err)
	}
	h, err := Historique(ctx, p.Sources.DB, 1)
	if err != nil || len(h) != 1 {
		t.Fatalf("historique : %v", err)
	}
	return h[0]
}

// Revue du 29/11 (S6) : pas de contrôle de place avant l'archive locale ;
// une sauvegarde pouvait remplir le disque des métriques et des logs.
func TestRevuePlaceAvantSauvegarde(t *testing.T) {
	src := preparer(t)
	maintenant := t0
	p := planificateurTest(t, src, &maintenant)
	// Disque de 100 Go, 5 Go libres : sous les 10 % gardés.
	placeSimulee(t, 5<<30, 100<<30, nil)
	e := lancer(t, p, 3)
	if e.Statut != "echec" || !strings.Contains(e.Erreur, "place insuffisante") {
		t.Fatalf("sauvegarde sans place : %+v", e)
	}
	if a, _ := Lister(DossierArchives(src.Dossier)); len(a) != 0 {
		t.Fatalf("%d archive(s) écrite(s) malgré le manque de place", len(a))
	}
	// 20 Go libres : assez.
	placeSimulee(t, 20<<30, 100<<30, nil)
	maintenant = maintenant.Add(time.Minute)
	if e := lancer(t, p, 3); e.Statut != "ok" {
		t.Fatalf("sauvegarde avec assez de place : %+v", e)
	}
	// La dernière archive compte (× 1,2) : avec juste 10 % libres, refus.
	placeSimulee(t, 10<<30, 100<<30, nil)
	maintenant = maintenant.Add(time.Minute)
	if e := lancer(t, p, 3); e.Statut != "echec" || !strings.Contains(e.Erreur, "dernière archive") {
		t.Fatalf("taille de la dernière archive ignorée : %+v", e)
	}
}

// Revue du 29/11 (S6) : la rétention était appliquée après la création
// (pic à conserver + 1 archives). Elle passe avant, à conserver − 1, sans
// jamais supprimer la dernière archive.
func TestRevueRetentionAvantSauvegarde(t *testing.T) {
	src := preparer(t)
	maintenant := t0
	p := planificateurTest(t, src, &maintenant)
	archives := DossierArchives(src.Dossier)
	presentes := -1
	placeSimulee(t, 50<<30, 100<<30, func(d string) {
		a, _ := Lister(d)
		presentes = len(a)
	})
	for i := 0; i < 3; i++ {
		maintenant = maintenant.Add(time.Minute)
		if e := lancer(t, p, 3); e.Statut != "ok" {
			t.Fatalf("sauvegarde %d : %+v", i, e)
		}
	}
	maintenant = maintenant.Add(time.Minute)
	if e := lancer(t, p, 3); e.Statut != "ok" {
		t.Fatalf("%+v", e)
	}
	if a, _ := Lister(archives); presentes != 2 || len(a) != 3 {
		t.Fatalf("%d archives pendant la sauvegarde (2 attendues), %d après (3 attendues)", presentes, len(a))
	}
	// Conserver 1 : la dernière archive reste pendant la sauvegarde suivante.
	maintenant = maintenant.Add(time.Minute)
	if e := lancer(t, p, 1); e.Statut != "ok" {
		t.Fatalf("%+v", e)
	}
	maintenant = maintenant.Add(time.Minute)
	if e := lancer(t, p, 1); e.Statut != "ok" {
		t.Fatalf("%+v", e)
	}
	if a, _ := Lister(archives); presentes != 1 || len(a) != 1 {
		t.Fatalf("conserver 1 : %d archive(s) pendant (1 attendue), %d après", presentes, len(a))
	}
	// Seuls les noms de mirador sont touchés.
	autre := filepath.Join(archives, "a-garder.txt")
	_ = os.WriteFile(autre, []byte("x"), 0o600)
	maintenant = maintenant.Add(time.Minute)
	_ = lancer(t, p, 1)
	if _, err := os.Stat(autre); err != nil {
		t.Fatal("fichier étranger supprimé")
	}
}

// statSimule : client SFTP simulé (taille du fichier distant, suppression).
type statSimule struct {
	taille    int64
	supprimes []string
}

type infoSimulee struct {
	fs.FileInfo
	taille int64
}

func (i infoSimulee) Size() int64 { return i.taille }

func (s *statSimule) Stat(string) (os.FileInfo, error) { return infoSimulee{taille: s.taille}, nil }
func (s *statSimule) Remove(p string) error            { s.supprimes = append(s.supprimes, p); return nil }

// Revue du 29/11 : copie SFTP tronquée sans erreur (NAS plein) renommée
// comme une archive complète. La taille distante est maintenant comparée.
func TestRevueSFTPTailleControlee(t *testing.T) {
	local := filepath.Join(t.TempDir(), "mirador-20261110-020000.sauvegarde")
	if err := os.WriteFile(local, []byte("archive complète"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(local)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	tronque := &statSimule{taille: 7}
	if err := controlerTaille(tronque, f, "/s/x.tmp"); err == nil || !strings.Contains(err.Error(), "incomplète") {
		t.Fatalf("copie tronquée acceptée : %v", err)
	}
	if len(tronque.supprimes) != 1 || tronque.supprimes[0] != "/s/x.tmp" {
		t.Fatalf("fichier provisoire non supprimé : %v", tronque.supprimes)
	}
	complet := &statSimule{taille: int64(len("archive complète"))}
	if err := controlerTaille(complet, f, "/s/x.tmp"); err != nil || len(complet.supprimes) != 0 {
		t.Fatalf("copie complète refusée : %v %v", err, complet.supprimes)
	}
}
