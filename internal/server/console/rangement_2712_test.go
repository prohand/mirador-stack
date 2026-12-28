// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/tsdb"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/auth"
	"mirador-stack/internal/server/notif"
	"mirador-stack/internal/server/secrets"
	"mirador-stack/internal/server/taches"
)

// Doublons et navigation (SPEC § 452).

// Menu personnalisé d'avant : les entrées retirées sont ignorées, le reste
// garde sa place ; « Flux bloqués » arrive derrière Bande passante.
func TestMenuEntreesRetirees(t *testing.T) {
	p := &Page{Admin: true}
	construireMenu(p, auth.Utilisateur{Menu: `{"ordi":{"ordre":["securite","sante","audit","regles"],"caches":["elements","audit"]},"tel":{"bas":["audit","logs"]}}`})
	rang := map[string]int{}
	for i, e := range p.MenuElements {
		rang[e.Cle] = i
	}
	for _, c := range entreesRetirees {
		if _, ok := rang[c]; ok {
			t.Errorf("%s encore au menu", c)
		}
	}
	if _, ok := rang["flux"]; !ok {
		t.Error("Flux bloqués absent du menu")
	}
	if len(p.MenuBas) != 1 || p.MenuBas[0].Cle != "logs" {
		t.Errorf("barre du bas : %+v", p.MenuBas)
	}
	q := &Page{Admin: true}
	construireMenu(q, auth.Utilisateur{Menu: `{"tel":{"bas":["audit","securite"]}}`})
	if len(q.MenuBas) != len(basDefaut) {
		t.Errorf("barre faite d'entrées retirées : %+v", q.MenuBas)
	}
	// Onglet ouvert avant la mise à jour : accepté, sans les entrées retirées.
	m, err := verifierMenu(demandeMenu{Mode: "tel", Ordre: []string{"audit", "logs"}, Caches: []string{"securite", "regles"}, Bas: []string{"audit", "logs"}})
	if err != nil || !slices.Equal(m.Ordre, []string{"logs"}) || !slices.Equal(m.Caches, []string{"regles"}) || !slices.Equal(m.Bas, []string{"logs"}) {
		t.Errorf("menu d'avant : %+v %v", m, err)
	}
	r := prefMode{Ordre: []string{"sondes", "bande-passante", "ipam"}}.rangs()
	if r["flux"] != r["bande-passante"]+1 {
		t.Errorf("Flux bloqués loin de Bande passante : %v", r)
	}
}

// Réglages › Accès : comptes, sécurité, connexion unique et audit ; en
// lecture, le groupe s'ouvre sur l'audit (rien de réservé).
func TestReglagesAcces(t *testing.T) {
	trouverAcces := func(admin bool) (string, []string) {
		v := ongletsReglagesDe("audit", false, admin)
		var cles []string
		for _, p := range v.Pages {
			cles = append(cles, p.Cle)
		}
		for _, g := range v.Groupes {
			if g.Titre == "Accès" {
				return g.Href, cles
			}
		}
		return "", cles
	}
	if h, c := trouverAcces(true); h != "/users" || !slices.Equal(c, []string{"utilisateurs", "securite", "sso", "audit"}) {
		t.Errorf("administrateur : %s %v", h, c)
	}
	if h, c := trouverAcces(false); h != "/audit" || !slices.Equal(c, []string{"audit"}) {
		t.Errorf("lecture : %s %v", h, c)
	}
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	for _, chemin := range []string{"/users", "/security", "/audit"} {
		pageContient(t, func() string { _, x, _ := b.get(c, chemin); return x }(),
			[]string{`class="onglets-reglages"`, `<a class="actif" aria-current="page" href="` + chemin + `"`, `href="/settings" title="Réglages" class="`}, nil)
	}
}

// Alertes : 4 onglets ; les 5 pages du passé (rapport du mois : § 495) sous « Historique ».
func TestOngletsAlertes(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	onglets := func(chemin string) string {
		_, corps, _ := b.get(c, chemin)
		_, x, ok := strings.Cut(corps, `<nav class="onglets-reglages" aria-label="Alertes">`)
		if !ok {
			t.Fatalf("%s : onglets absents", chemin)
		}
		x, _, _ = strings.Cut(x, "</nav>")
		return x
	}
	for _, p := range []string{"/alerts", "/mute", "/deliveries"} {
		if x := onglets(p); strings.Count(x, "<a ") != 4 || strings.Contains(x, "segment") {
			t.Errorf("%s : %s", p, x)
		}
	}
	for _, p := range []string{"/events", "/incidents", "/outages", "/uptime", cheminRapportParc} {
		x := onglets(p)
		if strings.Count(x, "<a ") != 9 || !strings.Contains(x, `<a class="actif" href="/events">Historique</a>`) || !strings.Contains(x, `<a class="actif" aria-current="page" href="`+p+`">`) {
			t.Errorf("%s : %s", p, x)
		}
	}
}

// Une seule adresse de l'interface : la connexion unique la suit, avec un code
// frais ; une adresse d'avant, différente, reste en service.
func TestAdresseInterfaceUnique(t *testing.T) {
	b := nouveauBanc(t)
	ctx := context.Background()
	c, secret := b.premierAdmin("admin", mdpAdmin)
	general := func(lien, code string) {
		t.Helper()
		v := url.Values{"csrf": {b.csrf(c, "/settings/interface")}, "action": {"general"}, "fuseau": {"Europe/Paris"}, "lien": {lien}, "ingestion": {""}}
		if code != "" {
			v.Set("code", code)
		}
		b.post(c, "/settings/interface", v)
	}
	lien := func() string { return b.c.lienInterface(ctx) }
	sso := func(adresse string) {
		t.Helper()
		chiffre, _ := secrets.Chiffrer(cleTest, usageSecretOIDC, "secret-du-client")
		j, _ := json.Marshal(ReglagesOIDC{Actif: true, Emetteur: "https://idp.exemple.fr", ClientID: "mirador", Secret: chiffre, Interface: adresse})
		if err := ecrireReglage(ctx, b.db, cleReglageOIDC, string(j), "test", b.h.maintenant()); err != nil {
			t.Fatal(err)
		}
	}
	// Sans adresse : la page le dit, plus de champ en double.
	_, corps, _ := b.get(c, "/settings/sso")
	pageContient(t, corps, []string{"Il manque l'adresse de l'interface"}, []string{`name="interface"`})
	general("https://mirador.exemple.fr/", "")
	if lien() != "https://mirador.exemple.fr" {
		t.Fatalf("adresse : %q", lien())
	}
	_, corps, _ = b.get(c, "/settings/sso")
	pageContient(t, corps, []string{"<code>https://mirador.exemple.fr/login/oidc/callback</code>", "Elle vient de l"}, []string{`name="reprendre_adresse"`})

	// Active et sur la même adresse : code frais demandé, même en mode
	// administration ; adresse inutilisable refusée.
	sso("https://mirador.exemple.fr")
	general("https://nouveau.exemple.fr", "")
	if lien() != "https://mirador.exemple.fr" {
		t.Error("adresse de la connexion unique changée sans code")
	}
	for _, mauvais := range []string{"", "https://nouveau.exemple.fr/chemin"} {
		if general(mauvais, b.code(secret)); lien() != "https://mirador.exemple.fr" {
			t.Errorf("adresse %q acceptée : connexion unique cassée", mauvais)
		}
	}
	general("https://nouveau.exemple.fr", b.code(secret))
	if r := b.c.lireOIDC(ctx); lien() != "https://nouveau.exemple.fr" || r.Interface != lien() || !r.pret() {
		t.Errorf("la connexion unique n'a pas suivi : %q / %q", lien(), r.Interface)
	}
	if _, corps, _ = b.get(c, "/settings/interface"); !strings.Contains(corps, "https://nouveau.exemple.fr/login/oidc/callback") {
		t.Error("nouvelle adresse de retour pas donnée")
	}

	// Deux saisies différentes d'avant : la sienne reste en service.
	sso("https://ancien.exemple.fr")
	general("https://encore.exemple.fr", "")
	if r := b.c.lireOIDC(ctx); lien() != "https://encore.exemple.fr" || r.Interface != "https://ancien.exemple.fr" {
		t.Errorf("adresse d'avant perdue : %q / %q", lien(), r.Interface)
	}
	_, corps, _ = b.get(c, "/settings/sso")
	pageContient(t, corps, []string{"https://ancien.exemple.fr/login/oidc/callback", `name="reprendre_adresse"`}, []string{"Elle vient de l"})
	// Désactivée puis « Utiliser l'adresse de Réglages › Interface ».
	b.post(c, "/settings/sso", url.Values{"csrf": {b.csrf(c, "/settings/sso")}, "emetteur": {"https://idp.exemple.fr"}, "client_id": {"mirador"},
		"reprendre_adresse": {"1"}, "code": {b.code(secret)}})
	if r := b.c.lireOIDC(ctx); r.Interface != "https://encore.exemple.fr" || r.Secret == "" {
		t.Errorf("adresse non reprise : %+v", r)
	}
}

// Adresses privées : une seule case, cochée si l'une des deux d'avant l'était.
func TestAdressesPriveesUneCase(t *testing.T) {
	b := nouveauBanc(t)
	ctx := context.Background()
	c, _ := b.premierAdmin("admin", mdpAdmin)
	r, err := notif.LireReglages(ctx, b.db)
	if err != nil {
		t.Fatal(err)
	}
	r.Canaux.Webhook = &notif.Webhook{Actif: true, URL: "http://192.0.2.10/api/webhook/x", Format: "json", ReseauPrive: true}
	if err := notif.EcrireReglages(ctx, b.db, r, cleTest, "test", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	code, corps, _ := b.get(c, "/settings/notifications")
	if code != http.StatusOK || strings.Count(corps, `name="reseau_prive"`) != 1 || strings.Contains(corps, `name="wh_prive"`) {
		t.Fatalf("une seule case attendue (%d)", code)
	}
	if !strings.Contains(corps, `name="reseau_prive" value="1" checked`) {
		t.Error("choix d'avant (webhook) pas repris dans la case")
	}
}

// SNMP, UniFi, Leazone : plus de case ; le bloc est toujours montré, même si
// un réglage d'avant le masquait.
func TestModulesEquipementsRetires(t *testing.T) {
	b := nouveauBanc(t)
	ctx := context.Background()
	if err := ecrireReglage(ctx, b.db, cleModules, `{"caches":["snmp","docker","leazone","unifi"]}`, "test", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	if m := lireModules(ctx, b.db); !slices.Equal(m.Caches, []string{"docker"}) {
		t.Errorf("modules masqués : %v", m.Caches)
	}
	c, _ := b.premierAdmin("admin", mdpAdmin)
	for _, p := range []string{cheminFonctions, "/setup"} {
		if _, corps, _ := b.get(c, p); strings.Contains(corps, "module_snmp") || strings.Contains(corps, "module_unifi") || strings.Contains(corps, "module_leazone") {
			t.Errorf("%s : case encore là", p)
		}
	}
}

// Une sauvegarde suivie est montrée et comptée à un seul endroit : la page
// Sauvegardes ; module Sauvegardes décoché, la page Tâches (SPEC § 452).
func TestSauvegardeUnSeulEndroit(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	b.machinesApprouvees(t, "web1")
	ctx, m := t.Context(), b.h.maintenant()
	var series []taches.Tache
	for _, nom := range []string{"restic-backup.timer", "rapport-nuit.timer"} {
		x := taches.Tache{Source: "systemd", Machine: "web1", Nom: nom, Periode: 24 * time.Hour, Marge: time.Hour, Gravite: "warning"}
		if err := taches.Suivre(ctx, b.db, x, m.Add(-72*time.Hour)); err != nil {
			t.Fatal(err)
		}
		x.Releve = taches.Releve{Fin: m.Add(-48 * time.Hour)}
		series = append(series, x)
	}
	// Séries écrites chaque minute par le serveur : les deux sont en retard.
	base, err := tsdb.Open(t.TempDir(), nil, nil, tsdb.DefaultOptions(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { base.Close() })
	app := base.Appender(ctx)
	for _, s := range taches.Series(series, nil, taches.MotsDefaut()) {
		if _, err := app.Append(0, labels.FromStrings(append([]string{"__name__", s.Nom}, s.Etiquettes...)...), m.UnixMilli(), s.Valeur); err != nil {
			t.Fatal(err)
		}
	}
	if err := app.Commit(); err != nil {
		t.Fatal(err)
	}
	b.c.lecteur = alertes.NouveauLecteur(base, nil)
	verifier := func(quand string, dansTaches, nbTaches, nbSauvegardes int) {
		t.Helper()
		_, page, _ := b.get(cl, "/tasks")
		if n := strings.Count(page, "<strong>restic-backup.timer</strong>"); n != dansTaches {
			t.Errorf("%s : sauvegarde %d fois dans Tâches, attendu %d", quand, n, dansTaches)
		}
		if !strings.Contains(page, "<strong>rapport-nuit.timer</strong>") {
			t.Errorf("%s : tâche ordinaire absente", quand)
		}
		if lien := strings.Contains(page, `<a href="/backups">1 sauvegarde suivie</a>`); lien != (dansTaches == 0) {
			t.Errorf("%s : lien vers Sauvegardes : %v", quand, lien)
		}
		if a, s := b.c.nbTachesEnProbleme(ctx, m), b.c.nbSauvegardesEnProbleme(ctx, m); a != nbTaches || s != nbSauvegardes {
			t.Errorf("%s : compteurs %d et %d, attendus %d et %d", quand, a, s, nbTaches, nbSauvegardes)
		}
	}
	verifier("module coché", 0, 1, 1)
	if _, page, _ := b.get(cl, "/backups"); !strings.Contains(page, "restic-backup.timer") || strings.Contains(page, "rapport-nuit.timer") {
		t.Error("page Sauvegardes : la sauvegarde, et elle seule, attendue")
	}
	// Suivre une sauvegarde depuis Tâches : on arrive sur la page qui la montre.
	csrf := b.csrf(cl, "/tasks")
	for nom, vers := range map[string]string{"borg-nuit.timer": "/backups", "menage.timer": "/tasks"} {
		_, _, h := b.post(cl, "/tasks", url.Values{"csrf": {csrf}, "action": {"suivre"}, "nom": {nom}, "source": {"systemd"}, "machine": {"web1"},
			"periode": {"86400"}, "marge": {"1"}, "gravite": {"warning"}})
		if h.Get("Location") != vers {
			t.Errorf("suivre %s : %q, attendu %q", nom, h.Get("Location"), vers)
		}
	}
	b.post(cl, "/settings/features", url.Values{"csrf": {b.csrf(cl, "/settings/features")}, "action": {"fonctions"}, "module_docker": {"1"}})
	verifier("module décoché", 1, 2, 0)
}

// L'onglet « Modifications » des règles ouvre le journal d'audit filtré ; la
// carte « Module » de Réglages › Trafic web est devenue une ligne.
func TestRenvoisUtiles(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	if _, page, _ := b.get(cl, "/rules"); !strings.Contains(page, `href="/audit?categorie=regles&amp;periode=tout">Modifications</a>`) {
		t.Error("règles : onglet Modifications sans lien vers l'audit")
	}
	if code, page, _ := b.get(cl, "/audit?categorie=regles&periode=tout"); code != http.StatusOK || !strings.Contains(page, `<option value="regles" selected>`) {
		t.Errorf("audit filtré : %d", code)
	}
	if _, page, _ := b.get(cl, "/settings/web-traffic"); strings.Contains(page, "<h2>Module</h2>") || !strings.Contains(page, `href="/settings/features#trafic_web"`) {
		t.Error("trafic web : carte Module encore là, ou lien vers Fonctions absent")
	}
}
