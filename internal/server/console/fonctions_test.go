// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/auth"
	"mirador-stack/internal/server/ipam"
)

// Réglages › Fonctions (SPEC § 283) : une page pour tout activer ou couper.
func TestPageFonctions(t *testing.T) {
	b := nouveauBanc(t)
	ctx := context.Background()
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(cl, cheminFonctions)
	// Toutes les cases, dont celles qui étaient dans Interface et IPAM.
	for _, m := range modulesAffiches {
		if !strings.Contains(corps, `name="module_`+m.Cle+`"`) || !strings.Contains(corps, `id="`+m.Cle+`"`) {
			t.Errorf("module %s absent", m.Cle)
		}
	}
	for _, attendu := range []string{`name="cve"`, `name="geoip" value="1" checked`, `name="explorer"`, `name="ipam"`, `id="modules"`,
		"api.osv.dev", "download.db-ip.com", `href="/settings/status-page"`, `href="/settings/sso"`, `id="geoip-detail"`} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("Fonctions : %q absent", attendu)
		}
	}
	if strings.Contains(corps, `id="cve-detail"`) {
		t.Error("détail des failles montré alors que la fonction est coupée")
	}
	// Interface n'a plus rien à activer ; l'IPAM renvoie ici.
	_, inter, _ := b.get(cl, "/settings/interface")
	for _, x := range []string{`name="cve"`, `name="geoip"`, `name="explorer"`, `name="module_`} {
		if strings.Contains(inter, x) {
			t.Errorf("Interface : %s encore là", x)
		}
	}
	if _, x, _ := b.get(cl, "/settings/ipam"); strings.Contains(x, `name="actif"`) || !strings.Contains(x, `href="/settings/features#ipam"`) {
		t.Error("IPAM : l'activation doit se faire dans Fonctions")
	}

	// Textes écrits dans le code Go : tous traduits.
	d := donneesFonctions{CVE: true, GeoIP: true}
	q := &req{r: httptest.NewRequest(http.MethodGet, cheminFonctions, nil), u: auth.Utilisateur{Nom: "admin", Role: auth.RoleAdmin}, t: b.h.maintenant()}
	for _, g := range b.c.groupesFonctions(q, ReglagesInterface{CVE: true, GeoIP: true}, &d) {
		textes := []string{g.Titre}
		for _, l := range g.Lignes {
			textes = append(textes, l.Titre, l.Aide, l.Dehors, l.Etat.Texte)
		}
		for _, x := range textes {
			if x != "" && !i18n.Connu(x) {
				t.Errorf("pas de traduction : %q", x)
			}
		}
	}
	for _, s := range sectionsReglages {
		if !i18n.Connu(s.Titre) || !i18n.Connu(s.Aide) || !i18n.Connu(s.Groupe) {
			t.Errorf("section %s : titre, aide ou groupe sans traduction", s.Cle)
		}
	}
	for _, x := range []string{"canal actif", "erreur", "pas encore vérifié", "pas encore téléchargée", "active", "incomplète : bouton caché", "en erreur"} {
		if !i18n.Connu(x) {
			t.Errorf("pas de traduction : %q", x)
		}
	}

	// Rien de réglé : interrupteur grisé et bouton vers la page (SPEC § 416.5).
	pageContient(t, corps, []string{`name="statut" value="1" disabled`, `<a class="bouton secondaire petit" href="/settings/status-page">Régler d'abord</a>`}, []string{`name="vu_statut"`, `name="vu_sso"`})

	csrf := b.csrf(cl, cheminFonctions)
	// Envoi incomplet (sans « action ») : refusé, rien n'est coupé.
	if code, _, _ := b.post(cl, cheminFonctions, url.Values{"csrf": {csrf}}); code != http.StatusBadRequest {
		t.Errorf("envoi sans action : %d", code)
	}
	avant := lireInterface(ctx, b.db)
	if !avant.GeoIP {
		t.Fatal("envoi incomplet : GéoIP coupée")
	}
	toutes := func(plus ...string) url.Values {
		v := url.Values{"csrf": {csrf}, "action": {"fonctions"}, "geoip": {"1"}}
		for _, m := range casesModules(lireModules(ctx, b.db), false) {
			if m.Coche {
				v.Set("module_"+m.Cle, "1")
			}
		}
		for _, p := range plus {
			v.Set(p, "1")
		}
		return v
	}
	// Rien de changé : rien d'écrit dans l'audit.
	b.post(cl, cheminFonctions, toutes())
	if n := b.nbAudit("reglages_interface") + b.nbAudit("reglages_modules") + b.nbAudit("reglages_ipam"); n != 0 {
		t.Errorf("rien de changé, %d ligne(s) d'audit", n)
	}
	// Tout cocher : chaque réglage est écrit une fois.
	b.post(cl, cheminFonctions, toutes("cve", "explorer", "ipam", "module_trafic_web"))
	r := lireInterface(ctx, b.db)
	if !r.CVE || !r.Explorer || !r.GeoIP || !ipam.Actif(ctx, b.db) || lireModules(ctx, b.db).carte()["trafic_web"] {
		t.Errorf("fonctions non activées : %+v", r)
	}
	if a, m, i := b.nbAudit("reglages_interface"), b.nbAudit("reglages_modules"), b.nbAudit("reglages_ipam"); a != 1 || m != 1 || i != 1 {
		t.Errorf("audit : interface %d, modules %d, ipam %d", a, m, i)
	}
	if _, corps, _ = b.get(cl, cheminFonctions); !strings.Contains(corps, `id="cve-detail"`) || !strings.Contains(corps, `href="/explorer"`) {
		t.Error("fonctions activées : détail des failles et lien Explorer attendus")
	}
	// « Valeurs par défaut » de l'affichage ne touche pas aux fonctions, et
	// enregistrer l'IPAM ne le coupe pas.
	b.post(cl, cheminFonctions, url.Values{"csrf": {csrf}, "action": {"geoip_pays"}, "pays_carte": {"be"}})
	b.post(cl, "/settings/interface", url.Values{"csrf": {csrf}, "action": {"defaut"}})
	if x := lireInterface(ctx, b.db); !x.CVE || !x.Explorer || !x.GeoIP || x.PaysCarte != "BE" {
		t.Errorf("valeurs par défaut : fonctions perdues : %+v", x)
	}
	b.post(cl, "/settings/ipam", url.Values{"csrf": {csrf}, "agents": {"1"}, "libre_jours": {"30"}, "plein_pct": {"90"}, "historique_jours": {"365"}})
	if !ipam.Actif(ctx, b.db) {
		t.Error("IPAM coupé par son propre formulaire")
	}
	if _, corps, _ = b.get(cl, "/settings"); !strings.Contains(corps, "activées sur") {
		t.Error("carte Fonctions sans état sur l'accueil des réglages")
	}

	// Compte en lecture : voit l'état, ne change rien, pas de lien réservé.
	lea := b.connecterLecture(t)
	code, corps, _ := b.get(lea, cheminFonctions)
	if code != http.StatusOK || !strings.Contains(corps, "disabled") || strings.Contains(corps, `href="/settings/sso"`) || strings.Contains(corps, `href="/explorer"`) {
		t.Errorf("compte en lecture : %d", code)
	}
	if code, _, _ := b.post(lea, cheminFonctions, url.Values{"csrf": {b.csrf(lea, "/account")}, "action": {"fonctions"}}); code != http.StatusForbidden {
		t.Errorf("compte en lecture : envoi accepté (%d)", code)
	}
}

// Base en panne au milieu de l'enregistrement : rien n'est changé, ni en base,
// ni en mémoire (SPEC § 468). Avant, le début était gardé.
func TestFonctionsToutOuRien(t *testing.T) {
	b := nouveauBanc(t)
	ctx := t.Context()
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	csrf := b.csrf(cl, cheminFonctions)
	v := url.Values{"csrf": {csrf}, "action": {"fonctions"}, "geoip": {"1"}, "explorer": {"1"}, "ipam": {"1"}}
	// L'IPAM est écrit en dernier.
	if _, err := b.db.Exec(`CREATE TRIGGER panne BEFORE INSERT ON reglages WHEN new.cle = '` + ipam.Cle + `' BEGIN SELECT RAISE(ABORT, 'panne'); END`); err != nil {
		t.Fatal(err)
	}
	modules := lireModules(ctx, b.db)
	b.post(cl, cheminFonctions, v)
	if lireInterface(ctx, b.db).Explorer || ipam.Actif(ctx, b.db) || !memesModules(modules, lireModules(ctx, b.db)) {
		t.Error("une partie a été gardée")
	}
	if n := b.nbAudit("reglages_interface") + b.nbAudit("reglages_modules") + b.nbAudit("reglages_ipam"); n != 0 {
		t.Errorf("%d ligne(s) d'audit pour rien", n)
	}
	if _, err := b.db.Exec(`DROP TRIGGER panne`); err != nil {
		t.Fatal(err)
	}
	b.post(cl, cheminFonctions, v)
	if !lireInterface(ctx, b.db).Explorer || !ipam.Actif(ctx, b.db) || memesModules(modules, lireModules(ctx, b.db)) {
		t.Error("base revenue : pas enregistré")
	}
}
