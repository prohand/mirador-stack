// SPDX-License-Identifier: GPL-3.0-or-later

package changements

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/base"
)

// Fichiers sensibles (SPEC § 346) et changements signalés par les logs
// (§ 345) : premier envoi muet, puis modifié, ajouté, supprimé.
func TestFichiersSensibles(t *testing.T) {
	ctx := context.Background()
	d := t.TempDir()
	db, err := base.Ouvrir(filepath.Join(d, "mirador.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := base.Migrer(ctx, db, filepath.Join(d, "copies")); err != nil {
		t.Fatal(err)
	}
	const eFic = `max by (instance, fichier, empreinte) (timestamp(mirador_fichier_sensible))`
	t0 := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	fic := func(quand float64, inst, f, emp string) alertes.Echantillon {
		return ech(quand, "instance", inst, "fichier", f, "empreinte", emp)
	}
	l := fauxLecteur{eBoot: {ech(float64(t0.Add(-48*time.Hour).Unix()), "instance", "web1")}}
	det := &Detecteur{DB: db, Lecteur: l}
	tour := func(dt time.Duration) []string {
		t.Helper()
		if err := det.Tour(ctx, t0.Add(dt)); err != nil {
			t.Fatal(err)
		}
		cs, _ := ListerType(ctx, db, Fichier, t0.Add(-time.Hour), 50)
		var out []string
		for _, c := range cs {
			out = append(out, c.Machine+" "+c.Detail)
		}
		return out
	}
	tour(0)
	// Agent mis à jour : premier envoi, rien à dire.
	l[eFic] = []alertes.Echantillon{fic(1, "web1", "/etc/sudoers", "aa"), fic(1, "web1", "/etc/ssh/sshd_config", "bb")}
	if cs := tour(time.Minute); len(cs) != 0 {
		t.Fatalf("premier envoi : %v", cs)
	}
	// Modifié : l'ancienne série se lit encore, la plus récente compte.
	l[eFic] = []alertes.Echantillon{fic(5, "web1", "/etc/sudoers", "cc"), fic(1, "web1", "/etc/sudoers", "aa"), fic(5, "web1", "/etc/ssh/sshd_config", "bb")}
	if cs := tour(2 * time.Minute); len(cs) != 1 || cs[0] != "web1 Fichier modifié : /etc/sudoers" {
		t.Fatalf("modifié : %v", cs)
	}
	if cs := tour(3 * time.Minute); len(cs) != 1 {
		t.Fatalf("redit : %v", cs)
	}
	l[eFic] = []alertes.Echantillon{fic(9, "web1", "/etc/sudoers", "cc"), fic(9, "web1", "/root/.ssh/authorized_keys", "dd")}
	// Script d'installation relancé : clés lues pour la première fois, rien
	// à dire ; seul sshd_config a disparu.
	l["max by (instance) (mirador_cles_ssh_lues)"] = []alertes.Echantillon{ech(1, "instance", "web1")}
	if cs := tour(4 * time.Minute); len(cs) != 2 || cs[0] != "web1 Fichier supprimé : /etc/ssh/sshd_config" {
		t.Fatalf("supprimé, clés lues pour la première fois : %v", cs)
	}
	l[eFic] = append(l[eFic], fic(9, "web1", "/home/bob/.ssh/authorized_keys", "ee"))
	if cs := tour(4*time.Minute + 30*time.Second); len(cs) != 3 || cs[0] != "web1 Fichier ajouté : /home/bob/.ssh/authorized_keys" {
		t.Fatalf("clé ajoutée : %v", cs)
	}
	// Machine muette : ses fichiers ne sont pas « supprimés ».
	delete(l, eFic)
	if cs := tour(5 * time.Minute); len(cs) != 3 {
		t.Errorf("machine muette : %v", cs)
	}
	c := Changement{Machine: "web1", Le: t0, Type: Droits, Detail: "alice ajouté au groupe sudo"}
	det.Signaler(c)
	det.Signaler(c)
	tour(6 * time.Minute)
	if x, _ := ListerType(ctx, db, Droits, t0.Add(-time.Hour), 9); len(x) != 1 || x[0].Detail != c.Detail || !x[0].Le.Equal(t0) {
		t.Errorf("signalé : %+v", x)
	}
}
