// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"encoding/json"
	"html"
	"math"
	"net/url"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
)

// Graphiques vides expliqués (SPEC § 284).
func TestGraphesVides(t *testing.T) {
	b := nouveauBanc(t)
	// 25 h de points, un toutes les 30 s ; « swap » s'arrête 10 h avant la fin.
	arret := int((15 * time.Hour) / (30 * time.Second))
	jusqua := func(k int) float64 {
		if k > arret {
			return math.NaN()
		}
		return 5
	}
	b.metriquesSimulees(t, []serieTest{
		{[]string{"__name__", "node_load1", "instance", "web1"}, constante(1)},
		{[]string{"__name__", "node_load1", "instance", "vieux"}, jusqua},
		{[]string{"__name__", "node_memory_SwapFree_bytes", "instance", "web1"}, jusqua},
		{[]string{"__name__", "node_hwmon_temp_celsius", "instance", "hote"}, constante(40)},
		{[]string{"__name__", "node_systemd_unit_state", "instance", "web1", "state", "failed", "name", "a.service"}, constante(0)},
	})
	b.machinesApprouvees(t, "web1", "hote", "vieux")
	m := b.h.maintenant()
	fini := m.Add(-10 * time.Hour)
	if _, err := b.c.db.Exec(`UPDATE machines SET vu_le = ? WHERE nom = 'vieux'`, fini.Unix()); err != nil {
		t.Fatal(err)
	}
	date := func(q time.Time) string { return dateMsFR(q.UnixMilli()) }
	for _, cas := range []struct {
		nom, expr string
		d         time.Duration
		attendu   string
	}{
		{"machine muette", `node_load1{instance="vieux"}`, time.Hour, "vieux ne répond plus depuis le " + date(fini) + "."},
		{"plus ancienne que la période", `rate(node_memory_SwapFree_bytes{instance="web1"}[2m])`, 6 * time.Hour, "Elle se voit sur 24 h."},
		{"pas de cette machine", `node_hwmon_temp_celsius{instance="web1"}`, time.Hour, "web1 n'envoie pas cette mesure, d'autres machines oui. Une machine virtuelle"},
		{"pas avec ce filtre", `node_hwmon_temp_celsius{chip="x"}`, time.Hour, "Mesure reçue, mais pas avec ce filtre."},
		{"jamais reçue", `mirador_pve_invite_info{instance=~".*"}`, time.Hour, "Aucune machine n'envoie cette mesure. Vient seulement d'un nœud Proxmox VE."},
		{"SNMP", `max(temperature{job="snmp"})`, time.Hour, "Relevé par un collecteur, en SNMP."},
		{"condition", `node_systemd_unit_state{instance="web1", state="failed"} == 1`, time.Hour, "Les mesures arrivent, mais aucune ne remplit la condition."},
		{"0/0", `(node_load1{instance="web1"} * 0) / 0`, time.Hour, "Les mesures arrivent, mais aucune ne remplit la condition."},
		{"sans mesure", `vector(1) > 2`, time.Hour, ""},
	} {
		rs := []Requete{{ID: "A", Expr: cas.expr}}
		j := b.c.courbe(context.Background(), rs, "", nil, cas.d, m)
		b.c.expliquerCourbe(context.Background(), i18n.FR, &j, rs, nil, cas.d, m)
		if len(j.Series) != 0 || !strings.Contains(j.Vide, cas.attendu) || (cas.attendu == "") != (j.Vide == "") {
			t.Errorf("%s : %d séries, %q", cas.nom, len(j.Series), j.Vide)
		}
	}

	// Une courbe qui a des points n'a pas de raison.
	rs := []Requete{{ID: "A", Expr: `node_load1{instance="web1"}`}}
	j := b.c.courbe(context.Background(), rs, "", nil, time.Hour, m)
	if b.c.expliquerCourbe(context.Background(), i18n.FR, &j, rs, nil, time.Hour, m); j.Vide != "" || len(j.Series) != 1 {
		t.Errorf("courbe pleine : %d séries, %q", len(j.Series), j.Vide)
	}

	// Page d'un tableau (chiffres) et données d'une courbe, en français puis en anglais.
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(cl, "/dashboards/synology")
	if !strings.Contains(corps, `<small class="raison-vide">Aucune machine n`) {
		t.Error("tableau Synology vide : raison absente")
	}
	_, corps, _ = b.get(cl, "/dashboards/serveurs-linux?instance=web1")
	if !strings.Contains(html.UnescapeString(corps), "Rien à signaler</p>") {
		t.Error("unités en échec : « Rien à signaler » absent")
	}
	_, corps, _ = b.get(cl, "/explorer/data?"+url.Values{"expr": {`node_inconnue`}, "periode": {"1h"}}.Encode())
	var e jsonCourbe
	if err := json.Unmarshal([]byte(corps), &e); err == nil && e.Erreur == "" && !strings.Contains(e.Vide, "Aucune machine") {
		t.Errorf("Explorer : %s", corps)
	}
	// Machine muette : jamais « Rien à signaler ».
	_, corps, _ = b.get(cl, "/dashboards/serveurs-linux?instance=vieux")
	if strings.Contains(corps, "Rien à signaler") || !strings.Contains(corps, "vieux ne répond plus depuis le") {
		t.Error("machine muette : raison absente, ou « Rien à signaler »")
	}
	if s, _ := b.c.expliquerVide(context.Background(), i18n.EN, []Requete{{Expr: `node_docker_x`}}, nil, time.Hour, m.Add(-time.Hour), m); !strings.HasPrefix(s, "No machine sends this metric. Docker is needed") {
		t.Errorf("anglais : %q", s)
	}
}

// Compte limité (SPEC § 176) : ni le nom ni l'existence d'une machine hors
// de son périmètre.
func TestGraphesVidesPerimetre(t *testing.T) {
	b := nouveauBanc(t)
	db := b.metriquesSimulees(t, []serieTest{{[]string{"__name__", "node_load1", "instance", "secret"}, constante(1)}})
	b.c.lecteur = alertes.NouveauLecteur(avecNomsAnciens(db, b.c.anciensNoms, b.c.machinesRetirees), nil)
	b.machinesApprouvees(t, "secret", "web1")
	if _, err := b.c.db.Exec(`UPDATE machines SET vu_le = 5 WHERE nom = 'secret'`); err != nil {
		t.Fatal(err)
	}
	m := b.h.maintenant()
	ctx := avecPerimetre(context.Background(), &perimetreReq{machines: map[string]bool{"web1": true}, noms: []string{"web1"}})
	s, _ := b.c.expliquerVide(ctx, i18n.FR, []Requete{{Expr: `node_load1{instance="web1"}`}}, nil, time.Hour, m.Add(-time.Hour), m)
	if !strings.HasPrefix(s, "Aucune machine n'envoie cette mesure.") {
		t.Errorf("machine visible : %q", s)
	}
	if s, _ = b.c.expliquerVide(ctx, i18n.FR, []Requete{{Expr: `node_load1{instance="secret"}`}}, nil, time.Hour, m.Add(-time.Hour), m); strings.Contains(s, "secret") {
		t.Errorf("machine cachée : %q", s)
	}
}
