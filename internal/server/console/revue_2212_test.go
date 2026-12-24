// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/tsdb"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/modeles"
	"mirador-stack/internal/server/notif"
	"mirador-stack/internal/server/stockage"
	"mirador-stack/internal/server/stockage/journaux"
	"mirador-stack/internal/server/taches"
)

// Revue du 22/12 (SPEC § 285).

// compteLimite : compte lecture limité au groupe « web », connecté.
func (b *banc) compteLimite() *http.Client {
	b.t.Helper()
	c, secret := b.premierAdmin("admin", mdpAdmin)
	b.post(c, "/users", url.Values{"csrf": {b.csrf(c, "/users")}, "action": {"creer"}, "nom": {"lea"}, "role": {"lecture"}, "mot_de_passe": {"mot de passe de lea"}, "code": {b.code(secret)}})
	b.post(c, "/users", url.Values{"csrf": {b.csrf(c, "/users")}, "action": {"perimetre"}, "nom": {"lea"}, "perimetre": {"groupe:web"}, "code": {b.code(secret)}})
	cl := b.client()
	b.post(cl, "/login", url.Values{"nom": {"lea"}, "mot_de_passe": {"mot de passe de lea"}})
	_, corps, _ := b.get(cl, "/login/2fa-setup")
	sl := strings.ReplaceAll(trouver(b.t, reSecret, corps), " ", "")
	b.post(cl, "/login/2fa-setup", url.Values{"csrf": {trouver(b.t, reCSRF, corps)}, "code": {b.code(sl)}})
	return cl
}

// Compte limité : ni nom d'une autre machine (site injoignable, dépendance),
// ni lien vers une page refusée.
func TestCompteLimiteSansFuite(t *testing.T) {
	for _, cas := range []string{"site", "dependance"} {
		t.Run(cas, func(t *testing.T) {
			b := nouveauBanc(t)
			ctx := context.Background()
			m := b.h.maintenant()
			for _, x := range [][2]string{{"web1", "web"}, {"db-secret", "bdd"}} {
				if _, err := b.db.Exec(`INSERT INTO machines(nom, statut, type, site, groupe, cree_le, vu_le) VALUES (?, 'approuvee', 'agent', 'paris', ?, 1, ?)`, x[0], x[1], m.Add(-10*time.Minute).Unix()); err != nil {
					t.Fatal(err)
				}
			}
			regle1 := "AgentMuet"
			if cas == "dependance" {
				regle1 = "DisquePlein"
				if _, err := b.db.Exec(`INSERT INTO dependances(enfant, parent, commentaire, cree_le) VALUES ('machine:web1','db-secret','',1)`); err != nil {
					t.Fatal(err)
				}
			}
			var regles []alertes.Regle
			for i, x := range [][2]string{{regle1, "web1"}, {"AgentMuet", "db-secret"}} {
				if _, err := b.db.Exec(`INSERT INTO alertes(id, regle, etiquettes, gravite, etat, debut, active_le) VALUES (?, ?, ?, 'critical', 'active', ?, ?)`, i+1, x[0],
					`{"alertname":"`+x[0]+`","instance":"`+x[1]+`"}`, m.Add(-5*time.Minute).UnixMilli(), m.Add(-5*time.Minute).UnixMilli()); err != nil {
					t.Fatal(err)
				}
				if i == 0 || x[0] != regle1 {
					regles = append(regles, alertes.Regle{Nom: x[0], Groupe: "perso", Expr: `node_load5 > 1`, Gravite: "critical", Active: true, Origine: "interface", Intervalle: alertes.Duree(time.Minute)})
				}
			}
			if _, err := alertes.Enregistrer(ctx, b.db, regles, "test", m); err != nil {
				t.Fatal(err)
			}
			vides, err := tsdb.Open(t.TempDir(), nil, nil, tsdb.DefaultOptions(), nil)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { vides.Close() })
			if b.c.opt.Alertes, err = alertes.Nouveau(ctx, alertes.Options{DB: b.db, Donnees: vides, Maintenant: b.h.maintenant}); err != nil {
				t.Fatal(err)
			}
			g, err := notif.Nouveau(ctx, notif.Options{DB: b.db, EnCours: b.c.opt.Alertes.EnCours, Maintenant: b.h.maintenant})
			if err != nil {
				t.Fatal(err)
			}
			g.Tour(ctx)
			b.c.opt.Aiguilleur = g
			if cas == "site" && len(g.SitesInjoignables()) != 1 {
				t.Fatal("essai sans site injoignable")
			}
			if a := b.c.opt.Alertes.EnCours(); cas == "dependance" && !slices.ContainsFunc(a, func(a alertes.Alerte) bool { return strings.Contains(g.RaisonSourdine(&a), "db-secret") }) {
				t.Fatal("essai sans alerte tue par la dépendance")
			}
			cl := b.compteLimite()
			vu := false
			for _, p := range []string{"/alerts", "/alerts/1", "/machines", "/machines/web1", "/fragments/alerts", "/logs"} {
				code, corps, _ := b.get(cl, p)
				if code != 200 || strings.Contains(corps, "db-secret") {
					t.Errorf("%s : code %d, nom caché montré : %v", p, code, strings.Contains(corps, "db-secret"))
				}
				vu = vu || strings.Contains(corps, "Site paris injoignable") || strings.Contains(corps, "une autre machine en panne")
				for _, l := range regexp.MustCompile(`<a\b[^>]*\shref="(/[^"]*)"`).FindAllStringSubmatch(corps, -1) {
					if !ouverteLimite(l[1]) {
						t.Errorf("%s : lien vers %s, refusé à ce compte", p, l[1])
					}
				}
			}
			if !vu {
				t.Error("raison absente des pages")
			}
		})
	}
}

// La liste des pages ouvertes à un compte limité suit les routes.
func TestPagesLimite(t *testing.T) {
	fichiers, _ := filepath.Glob("*.go")
	route := regexp.MustCompile(`HandleFunc\("GET (/[^"]*)", c\.(\w+)\(`)
	n := 0
	for _, f := range fichiers {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range route.FindAllStringSubmatch(string(b), -1) {
			if r[1] == "/" || strings.HasSuffix(r[1], "/") {
				continue
			}
			exemple := regexp.MustCompile(`\{[^}]*\}`).ReplaceAllString(r[1], "x")
			if ouverteLimite(exemple) != (r[2] == "limite") {
				t.Errorf("%s (c.%s) : ouverteLimite = %v", r[1], r[2], ouverteLimite(exemple))
			}
			n++
		}
	}
	if n < 60 {
		t.Errorf("%d routes lues seulement", n)
	}
	if ouverteLimite("/mute?alerte=1") || !ouverteLimite("/alerts?machine=web1&vue=site") || !ouverteLimite("/machines/web%2F1") {
		t.Error("adresses avec paramètres")
	}
}

// Rôle lecture : ni carte ni onglet vers une page de Réglages réservée aux
// administrateurs.
func TestReglagesLectureSansLienFerme(t *testing.T) {
	b := nouveauBanc(t)
	c, secret := b.premierAdmin("admin", mdpAdmin)
	b.post(c, "/users", url.Values{"csrf": {b.csrf(c, "/users")}, "action": {"creer"}, "nom": {"lea"}, "role": {"lecture"}, "mot_de_passe": {"mot de passe de lea"}, "code": {b.code(secret)}})
	cl := b.client()
	b.post(cl, "/login", url.Values{"nom": {"lea"}, "mot_de_passe": {"mot de passe de lea"}})
	_, corps, _ := b.get(cl, "/login/2fa-setup")
	sl := strings.ReplaceAll(trouver(t, reSecret, corps), " ", "")
	b.post(cl, "/login/2fa-setup", url.Values{"csrf": {trouver(t, reCSRF, corps)}, "code": {b.code(sl)}})
	for _, p := range []string{"/settings", "/settings/server", "/settings/export", "/settings/notifications"} {
		code, corps, _ := b.get(cl, p)
		if code != 200 {
			t.Fatalf("%s : code %d", p, code)
		}
		for h := range reglagesAdmin {
			if strings.Contains(corps, `href="`+h+`"`) {
				t.Errorf("%s : lien vers %s", p, h)
			}
		}
		if strings.Contains(corps, `href="/settings/export.yaml"`) || strings.Contains(corps, `href="/settings/olvid/install"`) {
			t.Errorf("%s : lien réservé aux administrateurs", p)
		}
	}
	if _, corps, _ = b.get(c, "/settings"); !strings.Contains(corps, `href="/settings/sso"`) || !strings.Contains(corps, `href="/users"`) {
		t.Error("cartes absentes pour un administrateur")
	}
}

// Machine renommée : ses pannes passées comptent toujours.
func TestDisponibiliteApresRenommage(t *testing.T) {
	b := nouveauBanc(t)
	ctx := context.Background()
	m := b.h.maintenant()
	if _, err := b.db.Exec(`INSERT INTO machines(nom, statut, type, cree_le, vu_le) VALUES ('web1', 'approuvee', 'agent', 1, ?)`, m.Unix()); err != nil {
		t.Fatal(err)
	}
	d := m.Add(-72 * time.Hour)
	if _, err := b.db.Exec(`INSERT INTO alertes(regle, etiquettes, etat, gravite, debut, active_le, fin) VALUES ('AgentMuet', '{"alertname":"AgentMuet","instance":"web1"}', 'resolue', 'critical', ?, ?, ?)`, d.UnixMilli(), d.UnixMilli(), d.Add(24*time.Hour).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	c, secret := b.premierAdmin("admin", mdpAdmin)
	b.post(c, "/machines/web1", url.Values{"csrf": {b.csrf(c, "/machines/web1")}, "action": {"renommer"}, "nouveau": {"web2"}, "code": {b.code(secret)}})
	if iv := b.c.pannes(ctx, []string{"AgentMuet"}, m.Add(-30*24*time.Hour), m); len(iv["m:web2"]) != 1 || len(iv["m:web1"]) != 0 {
		t.Errorf("pannes : %+v", iv)
	}
	if _, corps, _ := b.get(c, "/uptime"); !strings.Contains(corps, "Dépassé de") {
		t.Error("/uptime : panne d'avant le renommage oubliée")
	}
	for _, p := range []string{"/alerts?machine=web2", "/machines/web2"} {
		if _, corps, _ := b.get(c, p); !strings.Contains(corps, `href="/alerts/1"`) {
			t.Errorf("%s : alerte d'avant le renommage absente", p)
		}
	}
}

// Machine muette depuis des heures et mise à jour avant de se taire : son
// système actuel, sa date de fin de support et ses cœurs restent connus.
func TestInventaireMuetteMiseAJour(t *testing.T) {
	b := nouveauBanc(t)
	m := b.h.maintenant()
	entre := func(d, f int) func(int) float64 {
		return func(k int) float64 {
			if k < d || k > f {
				return math.NaN()
			}
			return 1
		}
	}
	b.metriquesSimulees(t, []serieTest{
		{[]string{"__name__", "node_os_info", "instance", "vieux", "id", "debian", "version_id", "9", "pretty_name", "Debian GNU/Linux 9 (stretch)"}, entre(0, 500)},
		{[]string{"__name__", "node_os_info", "instance", "vieux", "id", "debian", "version_id", "10", "pretty_name", "Debian GNU/Linux 10 (buster)"}, entre(501, 2400)},
		{[]string{"__name__", "node_cpu_seconds_total", "instance", "vieux", "cpu", "0", "mode", "idle"}, entre(0, 2400)},
		{[]string{"__name__", "node_cpu_seconds_total", "instance", "vieux", "cpu", "0", "mode", "user"}, entre(0, 2400)},
	})
	b.machinesApprouvees(t, "vieux")
	if _, err := b.db.Exec(`UPDATE machines SET version_agent = '0.22.1', vu_le = ?`, m.Add(-5*time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	inv, _ := b.c.inventaireParc(ctx, m, i18n.FR)
	if len(inv) != 1 || !strings.Contains(inv[0].Systeme, "10 (buster)") || inv[0].Coeurs != 1 {
		t.Errorf("inventaire : %+v", inv)
	}
	e := b.c.echeances(ctx, i18n.FR, "vieux", m)["vieux"]
	if e == nil || !strings.Contains(e.Systeme, "10 (buster)") || e.Support.ISO() == "" {
		t.Errorf("échéance : %+v", e)
	}
}

// « Charger plus ancien » ne saute aucune ligne, même quand 40 lignes ont le
// même horodatage à la coupure.
func TestLogsPlusAncienSansTrou(t *testing.T) {
	b := nouveauBanc(t)
	jx, err := journaux.Ouvrir(journaux.Options{Dossier: t.TempDir(), Maintenant: b.h.maintenant})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = jx.Fermer() })
	b.c.opt.Logs = jx
	var ls []stockage.Ligne
	base := b.h.maintenant().Add(-10 * time.Minute).UnixMilli()
	for i := range 400 {
		ls = append(ls, stockage.Ligne{T: base + int64(i/40)*1000, Msg: "evt-" + strconv.Itoa(1000+i) + " mot" + string(rune('a'+i%26)) + "x" + strconv.Itoa(i), Champs: map[string]string{"host": "fw", "job": "syslog"}})
	}
	if err := jx.Ecrire(context.Background(), ls); err != nil {
		t.Fatal(err)
	}
	c, _ := b.premierAdmin("admin", mdpAdmin)
	vus := map[string]bool{}
	page := "/logs?host=fw&periode=1h&replier=non"
	for range 10 {
		if page == "" {
			break
		}
		_, corps, _ := b.get(c, page)
		for _, x := range regexp.MustCompile(`evt-\d+`).FindAllString(corps, -1) {
			vus[x] = true
		}
		page = ""
		if x := regexp.MustCompile(`class="logs-plus-ancien"><a class="bouton secondaire" href="([^"]+)"`).FindStringSubmatch(corps); x != nil {
			page = strings.ReplaceAll(x[1], "&amp;", "&")
		}
	}
	if len(vus) != 400 {
		t.Errorf("%d lignes vues sur 400", len(vus))
	}
	// Une page entière du même horodatage : gardée, on avance quand même.
	if n := len(pageDeLogs(ls[:40], 10, false)); n != 10 {
		t.Errorf("même horodatage partout : %d lignes", n)
	}
	if n := len(pageDeLogs(ls[:40], 300, false)); n != 40 {
		t.Errorf("tout tient : %d lignes", n)
	}
}

// Modifier une tâche laisse une trace dans l'audit ; ne rien changer, non.
func TestAuditTacheModifiee(t *testing.T) {
	b := nouveauBanc(t)
	if _, err := taches.CreerPing(context.Background(), b.db, taches.Tache{Nom: "sauvegarde", Periode: 24 * time.Hour, Marge: time.Hour, Gravite: "critical"}, b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	c, _ := b.premierAdmin("admin", mdpAdmin)
	for range 2 { // la seconde fois : rien de changé
		b.post(c, "/tasks", url.Values{"csrf": {b.csrf(c, "/tasks")}, "action": {"modifier"}, "id": {"1"}, "source": {"ping"}, "nom": {"sauvegarde"}, "periode": {"604800"}, "marge": {"168"}, "gravite": {"warning"}})
	}
	if n := b.nbAudit("tache_modifiee"); n != 1 {
		t.Fatalf("%d ligne(s) d'audit", n)
	}
	var av, ap string
	if err := b.db.QueryRow(`SELECT avant, apres FROM audit WHERE action = 'tache_modifiee'`).Scan(&av, &ap); err != nil || !strings.Contains(av, "critical") || !strings.Contains(ap, "warning") {
		t.Errorf("audit : %q → %q, %v", av, ap, err)
	}
}

// Toutes les règles fournies ont un nom traduit.
func TestReglesFourniesTraduites(t *testing.T) {
	for _, r := range append(alertes.ReglesMirador(), modeles.Regles()...) {
		if l := libelleRegle(r.Nom); i18n.Message(i18n.EN, l) == l && l != "Proxmox" {
			t.Errorf("%s : « %s » sans traduction", r.Nom, l)
		}
	}
	for _, s := range []string{"muette 2 h 03", "Sondes depuis le serveur", "Sondes depuis col-1"} {
		if i18n.Message(i18n.EN, s) == s {
			t.Errorf("« %s » sans traduction", s)
		}
	}
}

// Raison d'une alerte tue, vue par un compte limité.
func TestSourdinePermise(t *testing.T) {
	p := &perimetreReq{machines: map[string]bool{"web1": true}}
	for raison, attendu := range map[string]string{
		"":                               "",
		"silence 3":                      "silence 3",
		"dépendance : web1 en panne":     "dépendance : web1 en panne",
		"dépendance : db en panne":       "dépendance : une autre machine en panne",
		"inhibée par AgentMuet (web1)":   "inhibée par AgentMuet (web1)",
		"inhibée par AgentMuet (db)":     "inhibée par une autre alerte",
		"maintenance 2 (site:paris)":     "maintenance 2 (site:paris)",
		"inhibée par AgentMuet (db (x))": "inhibée par une autre alerte",
		"maintenance 2 (machine:web1)":   "maintenance 2 (machine:web1)",
		"maintenance 2 (machine:db)":     "maintenance 2",
		`maintenance 2 ({host=~"db|x"})`: "maintenance 2",
		"impactée par postgres, redis":   "impactée par une autre panne",
		"autre raison (db)":              "tue par un réglage",
	} {
		if v := p.sourdinePermise(raison); v != attendu {
			t.Errorf("%q → %q, attendu %q", raison, v, attendu)
		}
		if v := (*perimetreReq)(nil).sourdinePermise(raison); v != raison {
			t.Errorf("sans périmètre : %q → %q", raison, v)
		}
	}
}

// Navigateur (revue du 22/12, SPEC § 285) : une session finie ne perd plus
// la page (retour après connexion), et les demandes de fond ont un délai.
func TestScriptsDelaiEtRetour(t *testing.T) {
	fichiers, err := filepath.Glob("statique/js/*.js")
	if err != nil || len(fichiers) == 0 {
		t.Fatalf("scripts introuvables : %v", err)
	}
	fichiers = append(fichiers, "statique/graphes.js", "statique/recharge-page.js", "statique/push.js")
	for _, f := range fichiers {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), `window.location = "/login";`) {
			t.Errorf("%s : connexion sans retour à la page (versConnexion)", f)
		}
	}
	for f, n := range map[string]int{"statique/js/03-auto-refresh.js": 2, "statique/graphes.js": 1, "statique/recharge-page.js": 1} {
		b, _ := os.ReadFile(f)
		if strings.Count(string(b), "signal: ") < n {
			t.Errorf("%s : demande de fond sans délai", f)
		}
	}
}
