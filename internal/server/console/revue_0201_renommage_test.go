// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"net/url"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/notif"
	essais "mirador-stack/internal/sondes"
)

// Silences et maintenances d'une sonde ou d'une machine renommée (revue du
// 02/01/2027) : ils visent le nouveau nom tout de suite, et encore l'ancien le
// temps que ses alertes se ferment. Avant, l'alerte sonnait de nouveau.
func TestSilencesSuiventLeRenommage(t *testing.T) {
	b := nouveauBanc(t)
	c, secret := b.premierAdmin("admin", "une longue phrase de passe")
	ctx, m := context.Background(), b.h.maintenant()
	if _, err := b.db.Exec(`INSERT INTO machines(id, nom, statut, cree_le, vu_le) VALUES (1, 'nas', 'approuvee', 1, ?)`, m.Unix()); err != nil {
		t.Fatal(err)
	}
	if err := flotte.EnregistrerSondes(ctx, b.db, []essais.Sonde{{Nom: "Site", Type: essais.HTTP, Cible: "https://example.org/", Depuis: essais.ServeurLocal}}, "x", m); err != nil {
		t.Fatal(err)
	}
	alerte := func(regle string, etq ...string) *alertes.Alerte {
		return &alertes.Alerte{Regle: regle, Etiquettes: labels.FromStrings(append([]string{"alertname", regle}, etq...)...)}
	}
	sonde := func(nom string) *alertes.Alerte { return alerte("SondeEnEchec", "instance", "mirador", "sonde", nom) }
	machine := func(nom string) *alertes.Alerte { return alerte("DisquePlein", "instance", nom, "mountpoint", "/") }
	for _, a := range []*alertes.Alerte{sonde("Site"), machine("nas")} {
		if _, err := notif.AjouterSilence(ctx, b.db, notif.SelecteurAlerte(a), m, 30*24*time.Hour, "admin", "travaux", m); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := notif.AjouterMaintenance(ctx, b.db, `{alertname="AgentMuet",instance=~"nas|web"}`, time.Time{}, time.Time{},
		&notif.Recurrence{Rythme: "jour", Heure: "00:00", Duree: alertes.Duree(24 * time.Hour)}, "admin", "chaque jour", m); err != nil {
		t.Fatal(err)
	}
	if _, err := b.db.Exec(`INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES ('objectifs_disponibilite', '{"s:Site":99.5}', 1, 'x')`); err != nil {
		t.Fatal(err)
	}

	csrf := b.csrf(c, "/probes")
	b.post(c, "/probes", url.Values{"csrf": {csrf}, "action": {"modifier"}, "ancien": {"Site"}, "nom": {"Site public"}, "type": {"http"},
		"cible": {"https://example.org/"}, "depuis": {essais.ServeurLocal}, "code": {b.code(secret)}})
	if l, _ := flotte.LireSondes(ctx, b.db); len(l) != 1 || l[0].Nom != "Site public" {
		t.Fatalf("sonde pas renommée : %+v", l)
	}
	if err := flotte.Renommer(ctx, b.db, "nas", "stockage", "admin", m); err != nil {
		t.Fatal(err)
	}

	tue := func(quand time.Duration, a *alertes.Alerte) bool {
		t.Helper()
		s, err := notif.Charger(ctx, b.db, nil, m.Add(quand))
		if err != nil {
			t.Fatal(err)
		}
		return s.Raison(a, nil, m.Add(quand)) != ""
	}
	for _, x := range []struct {
		quand time.Duration
		a     *alertes.Alerte
		tue   bool
	}{
		{time.Minute, sonde("Site public"), true}, {time.Minute, sonde("Site"), true},
		{time.Hour, sonde("Site public"), true}, {time.Hour, sonde("Site"), false}, {31 * 24 * time.Hour, sonde("Site public"), false},
		{time.Minute, machine("stockage"), true}, {time.Minute, machine("nas"), true},
		{time.Hour, machine("stockage"), true}, {time.Hour, machine("nas"), false},
		{time.Hour, alerte("AgentMuet", "instance", "stockage"), true}, {time.Hour, alerte("AgentMuet", "instance", "web"), true},
	} {
		if got := tue(x.quand, x.a); got != x.tue {
			t.Errorf("après %s, %s : tue %v, attendu %v", x.quand, x.a.Etiquettes, got, x.tue)
		}
	}
	if o := b.c.lireObjectifs(ctx); o["s:Site public"] != 99.5 || len(o) != 1 {
		t.Errorf("objectif de la sonde : %v", o)
	}
}
