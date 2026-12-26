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
	// AuthorizedKeysFile (SPEC § 402) : découvert par un assistant mis à jour,
	// rien à dire ; un fichier de plus ensuite, si.
	l["max by (instance) (mirador_cles_ssh_motif_lu)"] = []alertes.Echantillon{ech(1, "instance", "web1")}
	l[eFic] = append(l[eFic], fic(9, "web1", "/etc/ssh/cles/bob", "ff"))
	if cs := tour(4*time.Minute + 40*time.Second); len(cs) != 3 {
		t.Fatalf("clés rangées ailleurs, première fois : %v", cs)
	}
	l[eFic] = append(l[eFic], fic(9, "web1", "/etc/ssh/cles/eve", "00"))
	if cs := tour(4*time.Minute + 50*time.Second); len(cs) != 4 || cs[0] != "web1 Fichier ajouté : /etc/ssh/cles/eve" {
		t.Fatalf("clé rangée ailleurs ajoutée : %v", cs)
	}
	// Machine muette : ses fichiers ne sont pas « supprimés ».
	delete(l, eFic)
	if cs := tour(5 * time.Minute); len(cs) != 4 {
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

// Tâches et services (SPEC § 366) : premier relevé muet, même si l'agent
// suivait déjà les fichiers sensibles ; puis ajouté, modifié, supprimé.
func TestTachesSysteme(t *testing.T) {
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
	const eTac, eLues = `max by (instance, fichier, empreinte) (timestamp(mirador_tache_systeme))`, `max by (instance) (mirador_taches_systeme_lues)`
	t0 := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	tac := func(quand float64, f, emp string) alertes.Echantillon {
		return ech(quand, "instance", "web1", "fichier", f, "empreinte", emp)
	}
	l := fauxLecteur{eBoot: {ech(float64(t0.Add(-48*time.Hour).Unix()), "instance", "web1")}}
	det := &Detecteur{DB: db, Lecteur: l}
	n := 0
	tour := func(voulu ...string) {
		t.Helper()
		if err := det.Tour(ctx, t0.Add(time.Duration(n)*time.Minute)); err != nil {
			t.Fatal(err)
		}
		n++
		cs, _ := ListerType(ctx, db, Tache, t0.Add(-time.Hour), 50)
		if len(cs) != len(voulu) {
			t.Fatalf("tour %d : %v, voulu %v", n, cs, voulu)
		}
		if len(voulu) > 0 && cs[0].Detail != voulu[0] {
			t.Fatalf("tour %d : %q, voulu %q", n, cs[0].Detail, voulu[0])
		}
	}
	tour()
	l[eLues] = []alertes.Echantillon{ech(1, "instance", "web1")}
	tour() // les fichiers n'ont pas pu être lus : rien de noté
	l[eTac] = []alertes.Echantillon{tac(1, "/etc/crontab", "aa")}
	tour()
	l[eTac] = append(l[eTac], tac(2, "/etc/cron.d/porte", "bb"))
	const a, b, c = "Tâche ou service ajouté : /etc/cron.d/porte", "Tâche ou service modifié : /etc/crontab", "Tâche ou service supprimé : /etc/cron.d/porte"
	tour(a)
	l[eTac] = append(l[eTac], tac(3, "/etc/crontab", "cc"))
	tour(b, a)
	l[eTac] = []alertes.Echantillon{tac(4, "/etc/crontab", "cc")}
	tour(c, b, a)
	delete(l, eTac) // agent muet : rien n'est « supprimé »
	delete(l, eLues)
	tour(c, b, a)
}
