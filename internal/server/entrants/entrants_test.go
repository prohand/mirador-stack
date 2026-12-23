// SPDX-License-Identifier: GPL-3.0-or-later

package entrants

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/base"
)

func baseTest(t *testing.T) *sql.DB {
	t.Helper()
	db, err := base.Ouvrir(filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := base.Migrer(context.Background(), db, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	return db
}

// Corps réels de chaque outil (formes de leur documentation).
const (
	kumaDown = `{"heartbeat":{"monitorID":3,"status":0,"time":"2026-12-20 22:37:01","msg":"timeout of 48000ms exceeded","important":true,"duration":60},
		"monitor":{"id":3,"name":"nas · HTTPS","url":"https://nas.lan:5001","hostname":null,"port":null,"type":"http"},"msg":"[nas · HTTPS] [🔴 Down] timeout"}`
	kumaUp    = `{"heartbeat":{"status":1,"msg":"200 - OK","ping":212},"monitor":{"id":3,"name":"nas · HTTPS"},"msg":"[nas · HTTPS] [✅ Up] 200 - OK"}`
	kumaEssai = `{"heartbeat":null,"monitor":null,"msg":"Uptime Kuma Webhook Testing"}`
	amFiring  = `{"version":"4","status":"firing","receiver":"mirador","alerts":[
		{"status":"firing","labels":{"alertname":"DiskFull","severity":"critical","instance":"pve1:9100"},
		 "annotations":{"summary":"Disque plein sur pve1","description":"/var à 97 %"},"fingerprint":"abc123"},
		{"status":"resolved","labels":{"alertname":"HighLoad","severity":"warning","instance":"web"},"annotations":{},"fingerprint":"def456"}]}`
	hetrixOffline = `{"monitor_id":"ThisWillBeTheMonitorID32CharLong","monitor_name":"site-web","monitor_target":"https:\/\/exemple.org\/",
		"monitor_type":"website","monitor_category":"Prod","monitor_status":"offline","timestamp":1499666192,
		"monitor_errors":{"New York":"http code 403","Dallas":"timeout"}}`
	hetrixOnline = `{"monitor_id":"ThisWillBeTheMonitorID32CharLong","monitor_name":"site-web","monitor_status":"online","timestamp":1499666500}`
	hetrixCPU    = `{"monitor_id":"Srv32","monitor_name":"vps-web","timestamp":1499666613,
		"resource_usage":{"resource_type":"cpu","current_usage":"94.60","average_usage":"95.29","average_minutes":"3"}}`
	hetrixAgent = `{"monitor_id":"Srv32","monitor_name":"vps-web","timestamp":1499666613,"resource_usage":{"resource_type":"service","error":["mysql","nginx"]}}`
)

func TestDecoderFormats(t *testing.T) {
	cas := []struct {
		nom, format, corps string
		attendu            []Message
	}{
		{"kuma down", FormatUptimeKuma, kumaDown, []Message{{Cle: "nas · HTTPS", Titre: "nas · HTTPS ne répond plus", Source: "nas · HTTPS", Texte: "timeout of 48000ms exceeded"}}},
		{"kuma up", FormatUptimeKuma, kumaUp, []Message{{Cle: "nas · HTTPS", Titre: "nas · HTTPS répond", Source: "nas · HTTPS", Texte: "200 - OK", Fin: true}}},
		{"kuma essai", FormatUptimeKuma, kumaEssai, []Message{{Cle: "essai", Titre: "Uptime Kuma Webhook Testing", Ignorer: true, Raison: "essai reçu (bouton « Tester »)"}}},
		{"alertmanager", FormatAlertmanager, amFiring, []Message{
			{Cle: "abc123", Titre: "Disque plein sur pve1", Source: "pve1", Texte: "/var à 97 %", Gravite: "critical"},
			{Cle: "def456", Titre: "HighLoad", Source: "web", Gravite: "warning", Fin: true}}},
		{"hetrix offline", FormatHetrixTools, hetrixOffline, []Message{{Cle: "dispo:ThisWillBeTheMonitorID32CharLong", Titre: "site-web hors ligne",
			Source: "site-web", Texte: "Dallas : timeout ; New York : http code 403"}}},
		{"hetrix online", FormatHetrixTools, hetrixOnline, []Message{{Cle: "dispo:ThisWillBeTheMonitorID32CharLong", Titre: "site-web en ligne", Source: "site-web", Fin: true}}},
		{"hetrix cpu", FormatHetrixTools, hetrixCPU, []Message{{Cle: "usage:Srv32:cpu", Titre: "vps-web : CPU 94.60 %", Source: "vps-web",
			Texte: "actuel 94.60 %, moyenne 95.29 % sur 3 min", Gravite: "warning", SansFin: true}}},
		{"hetrix services", FormatHetrixTools, hetrixAgent, []Message{{Cle: "usage:Srv32:service", Titre: "vps-web : services arrêtés", Source: "vps-web",
			Texte: "mysql, nginx", Gravite: "warning", SansFin: true}}},
		{"json fr", FormatJSON, `{"titre":"Onduleur sur batterie","etat":"probleme","gravite":"critique","machine":"nas","message":"secteur coupé"}`,
			[]Message{{Cle: "nas · Onduleur sur batterie", Titre: "Onduleur sur batterie", Source: "nas", Texte: "secteur coupé", Gravite: "critical"}}},
		{"json liste en", FormatJSON, `[{"title":"Backup","status":"resolved","host":"srv1","key":"b1"},{"title":"Sans état","severity":"info"}]`,
			[]Message{{Cle: "b1", Titre: "Backup", Source: "srv1", Fin: true}, {Cle: "Sans état", Titre: "Sans état", Gravite: "info", SansFin: true}}},
	}
	for _, c := range cas {
		ms, err := Decoder(c.format, []byte(c.corps))
		if err != nil {
			t.Fatalf("%s : %v", c.nom, err)
		}
		if len(ms) != len(c.attendu) {
			t.Fatalf("%s : %d messages, attendu %d : %+v", c.nom, len(ms), len(c.attendu), ms)
		}
		for i := range ms {
			if ms[i] != c.attendu[i] {
				t.Errorf("%s[%d] :\n reçu   %+v\n attendu %+v", c.nom, i, ms[i], c.attendu[i])
			}
		}
	}
}

func TestDecoderRefus(t *testing.T) {
	for _, c := range []struct{ format, corps string }{
		{FormatUptimeKuma, ``},
		{FormatUptimeKuma, `pas du json`},
		{FormatUptimeKuma, `{"heartbeat":{"status":9},"monitor":{"name":"x"}}`},
		{FormatAlertmanager, `{"status":"firing"}`},
		{FormatHetrixTools, `{"monitor_name":"x"}`},
		{"inconnu", `{}`},
	} {
		if _, err := Decoder(c.format, []byte(c.corps)); err == nil {
			t.Errorf("%s %q : accepté", c.format, c.corps)
		}
	}
	// Trop d'alertes dans un même corps.
	var b strings.Builder
	b.WriteString(`{"alerts":[`)
	for i := range MessagesMax + 1 {
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString(`{"status":"firing","labels":{"alertname":"x"}}`)
	}
	b.WriteString(`]}`)
	if _, err := Decoder(FormatAlertmanager, []byte(b.String())); !errors.Is(err, ErrIllisible) {
		t.Errorf("101 alertes : %v", err)
	}
	// Textes nettoyés et coupés.
	ms, err := Decoder(FormatJSON, []byte(`{"titre":"a\nb\u0007c `+strings.Repeat("é", 300)+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	if strings.ContainsAny(ms[0].Titre, "\n\a") || len(ms[0].Titre) > longueurTitre+len("…") {
		t.Errorf("titre mal nettoyé : %q (%d)", ms[0].Titre, len(ms[0].Titre))
	}
}

func TestTrouverMachine(t *testing.T) {
	parc := []string{"nas", "pve", "pve1", "vps-web"}
	for src, attendu := range map[string]string{
		"nas · HTTPS": "nas", "NAS - ping": "nas", "nas.lan": "nas", "nas": "nas", "nasdaq": "",
		"pve1": "pve1", "pve1:9100": "pve1", "pve2": "", "vps-web": "vps-web", "": "", "box": "",
	} {
		if m := TrouverMachine(src, parc); m != attendu {
			t.Errorf("%q → %q, attendu %q", src, m, attendu)
		}
	}
}

func TestCycleWebhook(t *testing.T) {
	ctx := context.Background()
	db := baseTest(t)
	t0 := time.Unix(1_800_000_000, 0)
	id, jeton, err := Creer(ctx, db, Webhook{Nom: "Uptime Kuma", Format: FormatUptimeKuma, Gravite: "critical", FinAuto: FinAutoDefaut}, "admin", t0)
	if err != nil {
		t.Fatal(err)
	}
	if len(jeton) < 20 {
		t.Fatalf("jeton court : %q", jeton)
	}
	if _, _, err := Creer(ctx, db, Webhook{Nom: "Uptime Kuma", Format: FormatJSON, Gravite: "info"}, "admin", t0); !errors.Is(err, ErrNomPris) {
		t.Errorf("nom en double : %v", err)
	}
	// Le jeton n'est jamais gardé en clair.
	var brut string
	_ = db.QueryRow(`SELECT jeton FROM webhooks_entrants WHERE id = ?`, id).Scan(&brut)
	if brut == jeton || brut != Empreinte(jeton) {
		t.Errorf("jeton gardé : %q", brut)
	}
	w, err := ParJeton(ctx, db, jeton)
	if err != nil || w.ID != id {
		t.Fatalf("ParJeton : %v %+v", err, w)
	}
	if _, err := ParJeton(ctx, db, jeton+"x"); !errors.Is(err, ErrInconnu) {
		t.Errorf("mauvais jeton : %v", err)
	}

	// DOWN : alerte ouverte, rattachée à nas.
	appliquer := func(corps string, t1 time.Time) []string {
		t.Helper()
		ms, err := Decoder(FormatUptimeKuma, []byte(corps))
		if err != nil {
			t.Fatal(err)
		}
		e, _, err := Appliquer(ctx, db, w, ms, t1, nil)
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	if e := appliquer(kumaDown, t0); e[0] != EffetOuverte {
		t.Errorf("DOWN : %v", e)
	}
	if e := appliquer(kumaDown, t0.Add(time.Minute)); e[0] != EffetGardee {
		t.Errorf("DOWN encore : %v", e)
	}
	l, err := Alertes(ctx, db, []string{"nas", "pve1"})
	if err != nil || len(l) != 1 || l[0].Machine != "nas" || !l[0].Fermee.IsZero() || !l[0].Depuis.Equal(t0) {
		t.Fatalf("alertes : %v %+v", err, l)
	}
	s := Series(l, t0)
	if len(s) != 1 || s[0].Valeur("instance") != "nas" || s[0].Valeur("gravite") != "critical" || s[0].Points[0].V != 1 ||
		s[0].Valeur("__name__") != MetriqueAlerte {
		t.Errorf("série : %+v", s)
	}
	// Machine choisie à la main : l'emporte ; « aucune » : pas d'instance.
	if err := ChoisirMachine(ctx, db, id, "nas · HTTPS", "", false); err != nil {
		t.Fatal(err)
	}
	l, _ = Alertes(ctx, db, []string{"nas"})
	if l[0].Machine != "" || Series(l, t0)[0].Valeur("instance") != "" {
		t.Errorf("machine « aucune » : %+v", l[0])
	}
	src, _ := Sources(ctx, db, id, []string{"nas"})
	if len(src) != 1 || !src[0].Choisie {
		t.Errorf("sources : %+v", src)
	}
	_ = ChoisirMachine(ctx, db, id, "nas · HTTPS", "", true)

	// UP : alerte terminée, série à 0 pendant 10 min, puis effacée.
	if e := appliquer(kumaUp, t0.Add(2*time.Minute)); e[0] != EffetFermee {
		t.Errorf("UP : %v", e)
	}
	if e := appliquer(kumaUp, t0.Add(3*time.Minute)); e[0] != EffetRien {
		t.Errorf("UP encore : %v", e)
	}
	l, _ = Alertes(ctx, db, nil)
	if len(l) != 1 || l[0].Fermee.IsZero() || Series(l, t0)[0].Points[0].V != 0 {
		t.Errorf("après UP : %+v", l)
	}
	if _, err := Nettoyer(ctx, db, t0.Add(20*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if l, _ = Alertes(ctx, db, nil); len(l) != 0 {
		t.Errorf("alerte fermée gardée : %+v", l)
	}
	// Essai : noté, sans effet.
	if e := appliquer(kumaEssai, t0.Add(21*time.Minute)); e[0] != EffetEssai {
		t.Errorf("essai : %v", e)
	}
	r, _ := Recus(ctx, db, id, 10)
	if len(r) != 5 || r[0].Effet != EffetEssai || r[4].Effet != EffetOuverte {
		t.Errorf("reçus : %+v", r)
	}
	w, _ = Lire(ctx, db, id)
	if w.Recus != 5 || w.DernierLe.IsZero() {
		t.Errorf("compteurs : %+v", w)
	}

	// Désactivé : refusé.
	w.Actif = false
	if err := Modifier(ctx, db, w, t0); err != nil {
		t.Fatal(err)
	}
	if _, err := ParJeton(ctx, db, jeton); !errors.Is(err, ErrInactif) {
		t.Errorf("désactivé : %v", err)
	}
	// Nouveau jeton : l'ancien ne sert plus.
	j2, err := NouveauJeton(ctx, db, id)
	if err != nil || j2 == jeton {
		t.Fatal(err)
	}
	if _, err := ParJeton(ctx, db, jeton); !errors.Is(err, ErrInconnu) {
		t.Errorf("ancien jeton : %v", err)
	}
	if err := Supprimer(ctx, db, id); err != nil {
		t.Fatal(err)
	}
	if l, _ := Lister(ctx, db); len(l) != 0 {
		t.Errorf("supprimé : %+v", l)
	}
}

// Fin automatique : alerte d'usage HetrixTools (aucune fin annoncée).
func TestFinAutomatique(t *testing.T) {
	ctx := context.Background()
	db := baseTest(t)
	t0 := time.Unix(1_800_000_000, 0)
	id, _, err := Creer(ctx, db, Webhook{Nom: "HetrixTools", Format: FormatHetrixTools, Gravite: "critical", FinAuto: 30 * time.Minute}, "admin", t0)
	if err != nil {
		t.Fatal(err)
	}
	w, _ := Lire(ctx, db, id)
	ms, _ := Decoder(FormatHetrixTools, []byte(hetrixCPU))
	if _, _, err := Appliquer(ctx, db, w, ms, t0, nil); err != nil {
		t.Fatal(err)
	}
	if ferme, _ := Nettoyer(ctx, db, t0.Add(29*time.Minute)); ferme {
		t.Error("fermée trop tôt")
	}
	if ferme, _ := Nettoyer(ctx, db, t0.Add(31*time.Minute)); !ferme {
		t.Error("pas fermée après 30 min")
	}
	l, _ := Alertes(ctx, db, nil)
	if len(l) != 1 || l[0].Fermee.IsZero() || l[0].Gravite != "warning" {
		t.Errorf("après fin auto : %+v", l)
	}
	// Réglages refusés.
	for _, x := range []Webhook{{Nom: "", Format: FormatJSON, Gravite: "info"}, {Nom: "a", Format: "x", Gravite: "info"},
		{Nom: "a", Format: FormatJSON, Gravite: "grave"}, {Nom: "a", Format: FormatJSON, Gravite: "info", FinAuto: time.Minute},
		{Nom: strings.Repeat("n", 61), Format: FormatJSON, Gravite: "info"}} {
		if Verifier(x) == nil {
			t.Errorf("accepté : %+v", x)
		}
	}
}

// Messages gardés : 50 par webhook.
func TestRecusLimites(t *testing.T) {
	ctx := context.Background()
	db := baseTest(t)
	t0 := time.Unix(1_800_000_000, 0)
	id, _, _ := Creer(ctx, db, Webhook{Nom: "J", Format: FormatJSON, Gravite: "info"}, "admin", t0)
	for i := range 70 {
		if err := NoterRecu(ctx, db, id, Recu{Le: t0.Add(time.Duration(i) * time.Second), Statut: 400, Resume: "x", Effet: EffetIllisible}); err != nil {
			t.Fatal(err)
		}
	}
	var n int
	_ = db.QueryRow(`SELECT count(*) FROM webhooks_entrants_recus WHERE webhook_id = ?`, id).Scan(&n)
	w, _ := Lire(ctx, db, id)
	if n != gardes || w.Refuses != 70 || w.Recus != 0 {
		t.Errorf("gardés %d, refusés %d", n, w.Refuses)
	}
}
