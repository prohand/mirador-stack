// SPDX-License-Identifier: GPL-3.0-or-later

package notif

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/alertes"
)

// Modifier un silence, une maintenance, une inhibition, une dépendance
// (SPEC § 215) : valeurs changées, auteur d'origine gardé, audit avec
// l'avant et l'après, mêmes refus qu'à la création.
func TestModifierSourdine(t *testing.T) {
	db := baseTest(t)
	ctx := context.Background()
	t0 := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)

	audit := func(action, id string) (avant, apres string) {
		t.Helper()
		if err := db.QueryRow(`SELECT avant, apres FROM audit WHERE action = ? AND objet = ? ORDER BY rowid DESC LIMIT 1`,
			action, id).Scan(&avant, &apres); err != nil {
			t.Fatalf("audit %s %s : %v", action, id, err)
		}
		return
	}

	// Silence.
	id, err := AjouterSilence(ctx, db, `{instance="pbs"}`, t0, time.Hour, "alice", "vérif", t0)
	if err != nil {
		t.Fatal(err)
	}
	if err := ModifierSilence(ctx, db, id, `{alertname="Inhabituel", instance="pbs"}`, t0, 3*time.Hour, "bob", "vérif hebdo", t0); err != nil {
		t.Fatal(err)
	}
	s, err := LireSilence(ctx, db, id, t0)
	if err != nil || s.Selecteur != `{alertname="Inhabituel", instance="pbs"}` || !s.Fin.Equal(t0.Add(3*time.Hour)) ||
		s.Commentaire != "vérif hebdo" || s.Auteur != "alice" {
		t.Fatalf("silence modifié : %v %+v", err, s)
	}
	if av, ap := audit("silence_modifie", strconv.FormatInt(id, 10)); !strings.Contains(av, `{instance="pbs"}`) || !strings.Contains(ap, "Inhabituel") {
		t.Errorf("audit du silence : %q → %q", av, ap)
	}
	// Refus : sélecteur qui vise tout, durée hors bornes ; rien ne change.
	if err := ModifierSilence(ctx, db, id, `{instance=~".*"}`, t0, time.Hour, "bob", "", t0); err == nil {
		t.Error("sélecteur qui vise tout accepté")
	}
	if err := ModifierSilence(ctx, db, id, `{instance="pbs"}`, t0, 91*24*time.Hour, "bob", "", t0); err == nil {
		t.Error("silence de 91 j accepté")
	}
	if s, _ := LireSilence(ctx, db, id, t0); s.Commentaire != "vérif hebdo" {
		t.Errorf("silence changé malgré le refus : %+v", s)
	}
	// Annulé ou fini : plus modifiable.
	if err := ModifierSilence(ctx, db, id, `{instance="pbs"}`, t0, time.Hour, "bob", "", t0.Add(4*time.Hour)); !errors.Is(err, ErrIntrouvable) {
		t.Errorf("silence fini modifié : %v", err)
	}
	if err := AnnulerSilence(ctx, db, id, "bob", t0); err != nil {
		t.Fatal(err)
	}
	if err := ModifierSilence(ctx, db, id, `{instance="pbs"}`, t0, time.Hour, "bob", "", t0); !errors.Is(err, ErrIntrouvable) {
		t.Errorf("silence annulé modifié : %v", err)
	}

	// Maintenance : ponctuelle → récurrente, puis cible changée.
	mid, err := AjouterMaintenance(ctx, db, "machine:pbs", t0, t0.Add(2*time.Hour), nil, "alice", "", t0)
	if err != nil {
		t.Fatal(err)
	}
	rec := &Recurrence{Rythme: "semaine", Jours: []string{"dim"}, Heure: "04:00", Duree: alertes.Duree(3 * time.Hour), Fuseau: "Europe/Paris"}
	if err := ModifierMaintenance(ctx, db, mid, `{alertname="Inhabituel", instance="pbs"}`, t0, t0, rec, "bob", "vérification", t0); err != nil {
		t.Fatal(err)
	}
	m, err := LireMaintenance(ctx, db, mid)
	if err != nil || m.Recurrence == nil || m.Recurrence.Heure != "04:00" || !m.Debut.IsZero() || m.Auteur != "alice" ||
		m.Cible != `{alertname="Inhabituel", instance="pbs"}` || m.Commentaire != "vérification" {
		t.Fatalf("maintenance modifiée : %v %+v", err, m)
	}
	if av, ap := audit("maintenance_modifiee", strconv.FormatInt(mid, 10)); !strings.HasPrefix(av, "machine:pbs du ") || !strings.Contains(ap, `"heure":"04:00"`) {
		t.Errorf("audit de la maintenance : %q → %q", av, ap)
	}
	if err := ModifierMaintenance(ctx, db, mid, "nimporte", t0, t0.Add(time.Hour), nil, "bob", "", t0); err == nil {
		t.Error("cible illisible acceptée")
	}
	if err := ModifierMaintenance(ctx, db, 999, "machine:x", t0, t0.Add(time.Hour), nil, "bob", "", t0); !errors.Is(err, ErrIntrouvable) {
		t.Errorf("maintenance inconnue : %v", err)
	}

	// Inhibition et dépendance.
	iid, err := AjouterInhibition(ctx, db, `{alertname="A"}`, `{severity="info"}`, []string{"instance"}, "alice", "", t0)
	if err != nil {
		t.Fatal(err)
	}
	if err := ModifierInhibition(ctx, db, iid, `{alertname="B"}`, `{severity=~"info|warning"}`, []string{"instance", "site"}, "bob", "plus large", t0); err != nil {
		t.Fatal(err)
	}
	ins, _ := ListerInhibitions(ctx, db)
	if len(ins) != 1 || ins[0].Source != `{alertname="B"}` || len(ins[0].Egales) != 2 || ins[0].Commentaire != "plus large" {
		t.Errorf("inhibition modifiée : %+v", ins)
	}
	did, err := AjouterDependance(ctx, db, "machine:vm1", "pve1", "alice", "", t0)
	if err != nil {
		t.Fatal(err)
	}
	if err := ModifierDependance(ctx, db, did, "machine:vm1", "vm1", "bob", "", t0); err == nil {
		t.Error("dépendance d'une machine envers elle-même acceptée")
	}
	if err := ModifierDependance(ctx, db, did, "groupe:vms", "pve2", "bob", "déplacées", t0); err != nil {
		t.Fatal(err)
	}
	ds, _ := ListerDependances(ctx, db)
	if len(ds) != 1 || ds[0].Enfant != "groupe:vms" || ds[0].Parent != "pve2" {
		t.Errorf("dépendance modifiée : %+v", ds)
	}
	if av, ap := audit("dependance_modifiee", strconv.FormatInt(did, 10)); !strings.Contains(av, "pve1") || !strings.Contains(ap, "pve2") {
		t.Errorf("audit de la dépendance : %q → %q", av, ap)
	}
}

// Aperçu (SPEC § 215) : alertes en cours touchées par une cible.
func TestViser(t *testing.T) {
	db := baseTest(t)
	ctx := context.Background()
	t0 := time.Now()
	if _, err := db.Exec(`INSERT INTO machines(nom, groupe, statut, cree_le) VALUES ('pbs', 'sauvegarde', 'approuvee', 0)`); err != nil {
		t.Fatal(err)
	}
	actives := []alertes.Alerte{
		alerte(1, "Inhabituel", "info", "pbs", t0, "mesure", "réseau"),
		alerte(2, "Inhabituel", "info", "pbs", t0, "mesure", "CPU"),
		alerte(3, "Inhabituel", "info", "proxmoxbackup", t0, "mesure", "réseau"),
		alerte(4, "DisquePlein", "warning", "web1", t0),
	}
	ids := func(as []alertes.Alerte) string {
		var s []string
		for _, a := range as {
			s = append(s, strconv.FormatInt(a.ID, 10))
		}
		return strings.Join(s, ",")
	}
	for _, c := range []struct {
		cible  string
		seul   bool
		attend string
	}{
		{`{alertname="Inhabituel", mesure="réseau"}`, true, "1,3"},
		{`{alertname="Inhabituel", instance=~"pbs|proxmoxbackup", mesure="réseau"}`, true, "1,3"},
		{"machine:pbs", false, "1,2"},
		{"groupe:sauvegarde", false, "1,2"},
		{`{instance="rien"}`, true, ""},
	} {
		got, err := Viser(ctx, db, c.cible, c.seul, actives)
		if err != nil || ids(got) != c.attend {
			t.Errorf("%s : %v [%s], attendu [%s]", c.cible, err, ids(got), c.attend)
		}
	}
	// Un silence n'accepte qu'un sélecteur.
	if _, err := Viser(ctx, db, "machine:pbs", true, actives); err == nil {
		t.Error("machine:pbs accepté pour un silence")
	}
}

// Coût de l'aperçu (SPEC § 215) : 1 000 alertes en cours, cible par
// groupe (lecture des machines en base comprise).
func BenchmarkViser(b *testing.B) {
	db := baseTest(b)
	ctx := context.Background()
	t0 := time.Now()
	var actives []alertes.Alerte
	for i := range 1000 {
		m := "vm" + strconv.Itoa(i%200)
		if i < 200 {
			if _, err := db.Exec(`INSERT INTO machines(nom, groupe, statut, cree_le) VALUES (?, 'g', 'approuvee', 0)`, m); err != nil {
				b.Fatal(err)
			}
		}
		actives = append(actives, alerte(int64(i), "Regle"+strconv.Itoa(i%20), "info", m, t0, "mesure", "réseau"))
	}
	b.ReportAllocs()
	for b.Loop() {
		if as, err := Viser(ctx, db, "groupe:g", false, actives); err != nil || len(as) != 1000 {
			b.Fatal(err, len(as))
		}
	}
}

// Aperçu d'une inhibition : même résultat que le moteur.
func TestViserInhibition(t *testing.T) {
	t0 := time.Now()
	actives := []alertes.Alerte{
		alerte(1, "AgentMuet", "critical", "web1", t0),
		alerte(2, "DisquePlein", "warning", "web1", t0),
		alerte(3, "CpuEleve", "info", "web1", t0),
		alerte(4, "DisquePlein", "warning", "web2", t0), // autre machine : pas tue
	}
	n, tues, err := ViserInhibition(`{alertname="AgentMuet"}`, `{severity=~"warning|info"}`, []string{"instance"}, actives, nil)
	if err != nil || n != 1 || len(tues) != 2 || tues[0].ID != 2 || tues[1].ID != 3 {
		t.Errorf("inhibition : %d sources, %+v, %v", n, tues, err)
	}
	// La source ne se tait pas elle-même ; sans étiquette égale, toutes.
	if _, tues, _ = ViserInhibition(`{alertname="AgentMuet"}`, `{alertname=~".+", alertname!="AgentMuet"}`, nil, actives, nil); len(tues) != 3 {
		t.Errorf("sans étiquette égale : %d", len(tues))
	}
	if _, _, err := ViserInhibition(`{}`, `{severity="info"}`, nil, actives, nil); err == nil {
		t.Error("source vide acceptée")
	}
}
