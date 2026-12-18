// SPDX-License-Identifier: GPL-3.0-or-later

package taches

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"mirador-stack/internal/server/base"
)

// Reconnaissance d'une sauvegarde d'après la source et le nom (SPEC § 236).
func TestReconnue(t *testing.T) {
	mots := MotsDefaut()
	cas := []struct {
		source, nom, outil string
		ok                 bool
	}{
		{"pve", "vzdump", "Proxmox VE", true},
		{"pve", "vzdump 101", "Proxmox VE", true},
		{"pve", "qmstart 101", "", false},
		{"pbs", "garbage_collection principal", "", false}, // entretien : rangé dans Stockage
		{"pbs", "verificationjob store1:v-1a2b", "", false},
		{"pbs", "prunejob store1:p-1", "", false},
		{"pbs", "backup store1:vm/100", "Proxmox Backup Server", true},
		{"pbs", "syncjob distant:store1:s-1", "Proxmox Backup Server", true}, // copie vers un autre PBS
		{"systemd", "restic-backup.timer", "restic", true},
		{"systemd", "resticprofile-backup@maison.timer", "resticprofile", true},
		{"systemd", "borgmatic.timer", "borgmatic", true},
		{"systemd", "borg-home.timer", "Borg", true},
		{"docker", "pg_dump-nuit", "pg_dump", true},
		{"ping", "Sauvegarde NAS (Hyper Backup)", "Hyper Backup", true},
		{"ping", "backup du site", "", true},
		{"systemd", "certbot.timer", "", false},
		{"systemd", "sauvegarde-restic.timer", "restic", true},
		{"windows", "Windows Server Backup", "Windows Server Backup", true},
		{"windows", "Veeam Agent : Poste compta", "Veeam", true},
	}
	for _, c := range cas {
		o, ok := Reconnue(c.source, c.nom, mots)
		if ok != c.ok || o != c.outil {
			t.Errorf("%s %q : %q %v, attendu %q %v", c.source, c.nom, o, ok, c.outil, c.ok)
		}
	}
	// Choix de l'utilisateur : prime sur la reconnaissance.
	if EstSauvegarde(Tache{Source: "systemd", Nom: "restic.timer", Sauvegarde: -1}, mots) {
		t.Error("« non » forcé ignoré")
	}
	if !EstSauvegarde(Tache{Source: "systemd", Nom: "nas.timer", Sauvegarde: 1}, mots) {
		t.Error("« oui » forcé ignoré")
	}
	if !EstSauvegarde(Tache{Source: "systemd", Nom: "nas.timer", Libelle: "Sauvegarde du NAS"}, mots) {
		t.Error("le nom affiché doit compter")
	}
	// Mot ajouté par l'utilisateur : affiché tel quel.
	if o, ok := OutilDe("copie-nas.timer", []string{"copie-nas"}); !ok || o != "copie-nas" {
		t.Errorf("mot perso : %q %v", o, ok)
	}
}

// Liste des mots : lecture, écriture, bornes, retour à la liste par défaut.
func TestMots(t *testing.T) {
	db, err := base.Ouvrir(filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	if _, err := base.Migrer(ctx, db, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	m := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	if len(LireMots(ctx, db)) != len(motsConnus) {
		t.Fatal("liste par défaut attendue")
	}
	if err := EcrireMots(ctx, db, "Restic\ncopie-nas, restic\n\n", "admin", m); err != nil {
		t.Fatal(err)
	}
	if l := LireMots(ctx, db); len(l) != 2 || l[0] != "restic" || l[1] != "copie-nas" {
		t.Fatalf("mots : %v", l)
	}
	if err := EcrireMots(ctx, db, "x", "admin", m); err == nil {
		t.Error("mot d'une lettre accepté")
	}
	if err := EcrireMots(ctx, db, "  ", "admin", m); err != nil || len(LireMots(ctx, db)) != len(motsConnus) {
		t.Errorf("vide : retour à la liste par défaut attendu (%v)", err)
	}
}

// Signal curl avec taille et nombre de fichiers ; taille en baisse.
func TestSignalTaille(t *testing.T) {
	db, err := base.Ouvrir(filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	if _, err := base.Migrer(ctx, db, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	m := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	jeton, err := CreerPing(ctx, db, Tache{Nom: "borgmatic", Periode: 24 * time.Hour, Marge: time.Hour, Gravite: "warning"}, m)
	if err != nil {
		t.Fatal(err)
	}
	var n Noteur
	for i, o := range []float64{4e9, 4.1e9, 1e9} {
		s := Signal{Duree: time.Minute, Octets: o, AvecOctets: true, Fichiers: 1200, AvecFichiers: true}
		if err := Signaler(ctx, db, jeton, s, m.Add(time.Duration(i)*24*time.Hour)); err != nil {
			t.Fatal(err)
		}
		ts, _ := Lister(ctx, db)
		if err := n.Noter(ctx, db, ts[0].Cle, ts[0].Releve); err != nil {
			t.Fatal(err)
		}
	}
	ts, _ := Lister(ctx, db)
	r := ts[0].Releve
	if o, ok := r.Taille(); !ok || o != 1e9 || !r.AvecFich || r.Fichiers != 1200 {
		t.Fatalf("relevé : %+v", r)
	}
	hist, _ := Historiques(ctx, db, []string{ts[0].Cle}, 30)
	if len(hist[ts[0].Cle]) != 3 || hist[ts[0].Cle][1].Octets != 4.1e9 {
		t.Fatalf("historique : %+v", hist)
	}
	a := Anomalies(r, hist[ts[0].Cle], m.Add(49*time.Hour))
	if len(a) != 1 || a[0].Type != "taille" {
		t.Fatalf("taille en baisse attendue : %+v", a)
	}
	// Signal sans taille : plus de taille connue (dernier signal seulement).
	_ = Signaler(ctx, db, jeton, Signal{}, m.Add(72*time.Hour))
	ts, _ = Lister(ctx, db)
	if _, ok := ts[0].Releve.Taille(); ok || ts[0].Releve.AvecFich {
		t.Errorf("taille gardée à tort : %+v", ts[0].Releve)
	}
}

// Entretien d'un datastore PBS : genre et datastore lus dans le nom.
func TestMaintenancePBS(t *testing.T) {
	for nom, attendu := range map[string][2]string{
		"garbage_collection store1":     {EntretienGC, "store1"},
		"verificationjob store1:v-1a2b": {EntretienVerif, "store1"},
		"verify s3-offsite":             {EntretienVerif, "s3-offsite"},
		"prunejob local:p-9":            {EntretienElagage, "local"},
		// Vu chez l'utilisateur le 18/12 (SPEC § 238) : tiret échappé par PBS.
		`garbage_collection s3\x2doffsite`:                {EntretienGC, "s3-offsite"},
		`verificationjob next\x2doffsite:v-1a442c21-7a2c`: {EntretienVerif, "next-offsite"},
	} {
		g, ds, ok := MaintenancePBS(nom)
		if !ok || g != attendu[0] || ds != attendu[1] {
			t.Errorf("%s : %q %q %v", nom, g, ds, ok)
		}
	}
	if _, _, ok := MaintenancePBS("backup store1:vm/100"); ok {
		t.Error("backup pris pour de l'entretien")
	}
}

// SPEC § 238 : échappement à la manière de systemd.
func TestDesechapper(t *testing.T) {
	for brut, attendu := range map[string]string{
		`s3\x2doffsite`: "s3-offsite", "NasOullins": "NasOullins", `a\x3ab`: "a:b",
		`fin\x2`: `fin\x2`, `\xZZ`: `\xZZ`, "": "",
	} {
		if got := Desechapper(brut); got != attendu {
			t.Errorf("%q : %q, attendu %q", brut, got, attendu)
		}
	}
}
