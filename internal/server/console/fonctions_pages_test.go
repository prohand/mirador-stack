// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"testing"

	"mirador-stack/internal/server/base"
	"mirador-stack/internal/server/messagerie"
	"mirador-stack/internal/server/pangolin"
	"mirador-stack/internal/server/secrets"
)

// Interrupteurs qui changent le réglage d'une autre page (SPEC § 416.5).
func TestFonctionsAutresPages(t *testing.T) {
	b := nouveauBanc(t)
	ctx := context.Background()
	appels := 0
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		appels++
		http.Error(w, "non", http.StatusBadGateway)
	}))
	defer srv.Close()
	regler := func(cle string, v any) {
		t.Helper()
		j, _ := json.Marshal(v)
		if err := ecrireReglage(ctx, b.db, cle, string(j), "test", b.h.maintenant()); err != nil {
			t.Fatal(err)
		}
	}
	cm, _ := secrets.Chiffrer(cleTest, messagerie.UsageCle("1"), "cle-essai")
	cp, _ := secrets.Chiffrer(cleTest, pangolin.UsageCle("1"), "cle-essai")
	regler(messagerie.CleReglage, []messagerie.Reglage{{ID: "1", Genre: messagerie.Mailcow, Nom: "courrier", Adresse: srv.URL, Cle: cm, Jours: 7}})
	regler(pangolin.CleReglage, []pangolin.Reglage{{ID: "1", Nom: "VPS", Adresse: srv.URL, Org: "maison", Cle: cp}})
	regler(cleStatut, ReglagesStatut{Titre: "Services", Jeton: "jeton-essai", Applications: []string{"Site"}})
	d := t.TempDir()
	efface := false
	parc := &messagerie.Parc{Reglages: b.db, Cle: cleTest, Journal: b.c.journal, HTTP: srv.Client(),
		Base:    func(id string) (*sql.DB, error) { return base.Ouvrir(filepath.Join(d, "mail-"+id+".db")) },
		Effacer: func(string) error { efface = true; return nil }}
	defer parc.Fermer() //nolint:errcheck // essai
	tunnels := &pangolin.Suivi{DB: b.db, Cle: cleTest, Journal: b.c.journal, HTTP: srv.Client()}
	if err := parc.Synchroniser(ctx); err != nil {
		t.Fatal(err)
	}
	if err := tunnels.Synchroniser(ctx); err != nil {
		t.Fatal(err)
	}
	b.c.opt.Messagerie, b.c.opt.Pangolin = parc, tunnels
	cl, secret := b.premierAdmin("admin", mdpAdmin)
	page := func(p string) string { _, corps, _ := b.get(cl, p); return corps }
	pageContient(t, page(cheminFonctions), []string{`name="statut" value="1" data-code-case="allumer"`,
		`name="sso" value="1" disabled`, `href="/integrations"`}, []string{`name="mail"`, `name="tunnels"`, `name="crowdsec"`})
	envoyer := func(plus url.Values) string {
		v := url.Values{"csrf": {b.csrf(cl, cheminFonctions)}, "action": {"fonctions"}, "geoip": {"1"}}
		for _, m := range casesModules(lireModules(ctx, b.db), false) {
			if m.Coche {
				v.Set("module_"+m.Cle, "1")
			}
		}
		for k, x := range plus {
			v[k] = x
		}
		b.post(cl, cheminFonctions, v)
		return page(cheminFonctions)
	}

	// Case absente (page ouverte avant le réglage) : rien n'est coupé.
	envoyer(nil)
	if !parc.Regle() || !tunnels.Regle() {
		t.Fatal("coupé par une case absente")
	}
	// Éteints : ni menu, ni lecture, ni alerte ; serveurs et clés gardés.
	service := func(p, action, cle string) {
		t.Helper()
		if code, _, _ := b.post(cl, p, url.Values{"csrf": {b.csrf(cl, p)}, "action": {action}, "cle": {cle}}); code != http.StatusSeeOther {
			t.Fatalf("%s sur %s : %d", action, p, code)
		}
	}
	pageContient(t, page("/integrations"), []string{`href="/tunnels#regler-1">Régler`, `vue=reglages&amp;serveur=1">Régler`}, []string{`value="allumer"`})
	pageContient(t, page(cheminMailReglages), []string{`id="interrupteur"`, `value="eteindre"`}, nil)
	pageContient(t, page(cheminTunnels), []string{`id="interrupteur"`, `value="eteindre"`, `id="regler-1"`}, nil)
	service(cheminMail, "eteindre", "")
	service(cheminTunnels, "eteindre", "")
	if parc.Regle() || len(parc.Liste()) != 0 || parc.Regles() != 1 || tunnels.Regle() || len(tunnels.Etats()) != 0 || tunnels.Regles() != 1 || efface {
		t.Errorf("éteints : %v %v, effacé %v", parc.Regles(), tunnels.Regles(), efface)
	}
	appels = 0
	if parc.Tour(ctx, b.h.maintenant(), true) != nil || tunnels.Tour(ctx, b.h.maintenant()) != nil || appels != 0 {
		t.Errorf("éteints, %d appel(s)", appels)
	}
	tunnels.Series(func(nom string, _ float64, _ ...string) { t.Error("éteint, série", nom) })
	pageContient(t, page(cheminMail), []string{"Fonction éteinte", "courrier"}, []string{"Relire maintenant"})
	pageContient(t, page(cheminTunnels), []string{"Fonction éteinte", "serveur-1", "désactivé"}, []string{"Relire maintenant"})
	pageContient(t, page("/integrations"), []string{`>Pangolin</a><span class="pastille">éteinte`, `value="allumer"`, "réglages gardés"}, []string{`class="int-tuile" data-carte="pangolin"`})
	pageContient(t, page(cheminMail), []string{`value="allumer"`}, nil)
	// Rallumés.
	service("/integrations", "allumer", "mail")
	service("/integrations", "allumer", "pangolin")
	if !parc.Regle() || !tunnels.Regle() || len(parc.Liste()) != 1 || b.nbAudit("mail_eteint") != 1 || b.nbAudit("pangolin_allume") != 1 {
		t.Error("pas rallumés, ou pas dans l'audit")
	}
	// Dernier serveur retiré pendant l'arrêt : le prochain ajouté sera lu.
	service(cheminTunnels, "eteindre", "")
	b.post(cl, cheminTunnels, url.Values{"csrf": {b.csrf(cl, cheminTunnels)}, "action": {"retirer"}, "serveur": {"1"}})
	if tunnels.Eteint() || tunnels.Regles() != 0 {
		t.Error("arrêt gardé sans serveur")
	}

	b.quitterModeAdmin(cl)
	// Page de statut : code 2FA pour publier, pas pour couper.
	allumer := url.Values{"vu_statut": {"0"}, "statut": {"1"}}
	pageContient(t, envoyer(allumer), []string{"code 2FA demandé"}, nil)
	if lireStatut(ctx, b.db).Actif {
		t.Fatal("publiée sans code")
	}
	allumer.Set("code", b.code(secret))
	envoyer(allumer)
	if s := lireStatut(ctx, b.db); !s.Actif || s.Jeton != "jeton-essai" {
		t.Errorf("page de statut : %+v", s)
	}
	if envoyer(url.Values{"vu_statut": {"1"}}); lireStatut(ctx, b.db).Actif {
		t.Error("page de statut encore publiée")
	}

	// Connexion unique : un code neuf, même en mode administration.
	regler(cleReglageOIDC, ReglagesOIDC{Actif: true, Emetteur: "https://idp.example.org", ClientID: "x", Secret: "chiffre", Interface: "https://mirador.example.org"})
	pageContient(t, envoyer(url.Values{"vu_sso": {"1"}}), []string{"code 2FA demandé, à changer sur sa page"}, nil)
	if !b.c.lireOIDC(ctx).Actif {
		t.Error("connexion unique coupée sans code")
	}
	envoyer(url.Values{"vu_sso": {"1"}, "code": {b.code(secret)}})
	if o := b.c.lireOIDC(ctx); o.Actif || o.Secret != "chiffre" {
		t.Errorf("connexion unique : %+v", o.Actif)
	}
}
