// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/http"
	"strings"
	"testing"

	"mirador-stack/internal/server/auth"
)

// Menu réorganisable (SPEC § 79) : ordre par groupe et par mode, entrées
// masquées, entrées fixes jamais masquées, barre du bas.
func TestConstruireMenu(t *testing.T) {
	p := &Page{Admin: true, Menu: "logs"}
	construireMenu(p, auth.Utilisateur{Menu: `{"ordi":{"ordre":["logs","alertes"],"caches":["elements","reglages"]},"tel":{"bas":["alertes","sondes"]}}`})
	classe := map[string]string{}
	for _, e := range p.MenuElements {
		classe[e.Cle] = e.Classe
	}
	if !strings.Contains(classe["logs"], "o-1 ") || !strings.Contains(classe["alertes"], "o-2 ") || !strings.Contains(classe["accueil"], "o-3 ") {
		t.Fatalf("ordre ordinateur : %v", classe)
	}
	if !strings.Contains(classe["accueil"], "t-1") { // téléphone : ordre par défaut
		t.Fatalf("ordre téléphone : %q", classe["accueil"])
	}
	if !strings.Contains(classe["elements"], "cache-o") || strings.Contains(classe["reglages"], "cache-o") {
		t.Fatalf("entrées masquées : éléments %q, réglages %q", classe["elements"], classe["reglages"])
	}
	// Groupes (SPEC § 226.8) : Réseau de 31 à 59, Configuration à partir de 61 ;
	// classe g-N pour le repli, sous-entrées de Machines en retrait.
	if !strings.Contains(classe["schema"], "o-3") || !strings.Contains(classe["schema"], " g-1") {
		t.Fatalf("groupe Réseau : %q", classe["schema"])
	}
	if !strings.Contains(classe["regles"], "o-61") || !strings.Contains(classe["regles"], " g-2") {
		t.Fatalf("groupe Configuration : %q", classe["regles"])
	}
	if !strings.Contains(classe["taches"], "sous-entree") || strings.Contains(classe["machines"], "sous-entree") {
		t.Fatalf("sous-entrées : tâches %q, machines %q", classe["taches"], classe["machines"])
	}
	// Replier Machines ne cache que ses pages, pas Domaines (SPEC § 416).
	if !strings.Contains(classe["taches"], "sous-machines") || !strings.Contains(classe["domaines"], "sous-sondes") {
		t.Fatalf("entrée des sous-entrées : tâches %q, domaines %q", classe["taches"], classe["domaines"])
	}
	if _, ok := classe["g-1"]; !ok {
		t.Fatal("titre du groupe Réseau absent")
	}
	// Groupe sans entrée (modules réseau masqués, IPAM coupé) : pas de titre seul.
	r := &Page{Admin: true, Caches: map[string]bool{"bande_passante": true, "schema": true, "trafic_web": true}}
	construireMenu(r, auth.Utilisateur{})
	for _, e := range r.MenuElements {
		if e.Cle == "g-1" {
			t.Fatal("titre « Réseau » sans entrée")
		}
	}
	if len(p.MenuBas) != 2 || p.MenuBas[0].Href != "/alerts" || p.MenuBas[1].Href != "/probes" {
		t.Fatalf("barre du bas : %+v", p.MenuBas)
	}
	// Compte lecture : pas d'entrées réservées aux admins.
	q := &Page{}
	construireMenu(q, auth.Utilisateur{})
	for _, e := range q.MenuElements {
		if e.Cle == "securite" || e.Cle == "utilisateurs" {
			t.Fatal("entrée admin dans le menu d'un compte lecture")
		}
	}
	if len(q.MenuBas) != 4 {
		t.Fatal("barre du bas par défaut")
	}
}

func TestVerifierMenu(t *testing.T) {
	for nom, d := range map[string]demandeMenu{
		"clé inconnue":      {Mode: "ordi", Ordre: []string{"inconnue"}},
		"doublon":           {Mode: "ordi", Ordre: []string{"logs", "logs"}},
		"réglages masqués":  {Mode: "ordi", Caches: []string{"reglages"}},
		"sécurité masquée":  {Mode: "tel", Caches: []string{"securite"}},
		"5 raccourcis":      {Mode: "tel", Bas: []string{"accueil", "alertes", "machines", "logs", "sondes"}},
		"raccourci inconnu": {Mode: "tel", Bas: []string{"nulle-part"}},
	} {
		if _, err := verifierMenu(d); err == nil {
			t.Errorf("%s : accepté", nom)
		}
	}
	if m, err := verifierMenu(demandeMenu{Mode: "tel", Ordre: []string{"alertes"}, Caches: []string{"audit"}, Bas: []string{"alertes"}}); err != nil || len(m.Bas) != 1 {
		t.Fatalf("menu valide refusé : %v", err)
	}
}

// Enregistrement (« Terminé ») puis menu de la page, et retour par défaut.
func TestPostMenu(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	csrf := b.csrf(c, "/")
	envoyer := func(corps string) int {
		r, _ := http.NewRequest(http.MethodPost, b.srv.URL+"/account/menu", strings.NewReader(corps))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-CSRF", csrf)
		resp, err := c.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if code := envoyer(`{"mode":"tel","ordre":["logs"],"caches":["audit"],"bas":["logs","sondes"]}`); code != http.StatusNoContent {
		t.Fatalf("enregistrement : %d", code)
	}
	_, corps, _ := b.get(c, "/")
	if !strings.Contains(corps, `data-menu-bas="logs sondes"`) || !strings.Contains(corps, `cache-t`) {
		t.Fatal("menu enregistré absent de la page")
	}
	if code := envoyer(`{"mode":"ordi","caches":["securite"]}`); code != http.StatusBadRequest {
		t.Fatalf("Sécurité masquée acceptée : %d", code)
	}
	if code := envoyer(`{"mode":"tel","defaut":true}`); code != http.StatusNoContent {
		t.Fatalf("retour par défaut : %d", code)
	}
	var menu string
	_ = b.db.QueryRow(`SELECT menu FROM utilisateurs WHERE nom = 'admin'`).Scan(&menu)
	if menu != "" {
		t.Fatalf("menu par défaut : %q", menu)
	}
	// Sans jeton CSRF : refusé.
	r, _ := http.NewRequest(http.MethodPost, b.srv.URL+"/account/menu", strings.NewReader(`{"mode":"ordi"}`))
	if resp, err := c.Do(r); err != nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("sans CSRF : %v", resp.StatusCode)
	}
}

// Vue d'ensemble réorganisable (SPEC § 83) : enregistrement par mode,
// classes de la page et du fragment, menu gardé, retour par défaut.
func TestPostAccueil(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	csrf := b.csrf(c, "/")
	envoyer := func(chemin, corps string) int {
		r, _ := http.NewRequest(http.MethodPost, b.srv.URL+chemin, strings.NewReader(corps))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-CSRF", csrf)
		resp, err := c.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if code := envoyer("/account/menu", `{"mode":"ordi","caches":["audit"]}`); code != http.StatusNoContent {
		t.Fatalf("menu : %d", code)
	}
	if code := envoyer("/account/home", `{"mode":"ordi","ordre":["stockage","machines","parc","tuiles"],"caches":["chaleur","alertes"]}`); code != http.StatusNoContent {
		t.Fatalf("enregistrement : %d", code)
	}
	for _, chemin := range []string{"/", "/fragments/home"} {
		_, corps, _ := b.get(c, chemin)
		for _, attendu := range []string{`class="kpi o-0 t-4" data-bloc="stockage"`, `class="kpi o-1 t-0" data-bloc="machines"`,
			`class="kpi o-2 t-1 cache-o" data-bloc="alertes"`, `class="carte o-0 t-9 cache-t" data-parc data-bloc="parc"`, `class="kpis o-1 t-1" data-bloc="tuiles"`,
			`data-bloc="chaleur"`} {
			if !strings.Contains(corps, attendu) {
				t.Errorf("%s : %q absent", chemin, attendu)
			}
		}
	}
	if _, corps, _ := b.get(c, "/"); !strings.Contains(corps, "cache-o") || !strings.Contains(corps, `data-modifier-accueil`) {
		t.Error("menu masqué perdu ou bouton absent")
	}
	for _, mauvais := range []string{`{"mode":"ordi","ordre":["inconnu"]}`, `{"mode":"ordi","ordre":["parc","parc"]}`, `{"mode":"montre"}`,
		`{"mode":"tel","caches":["machines","alertes","notifications","sondes","certificats","stockage","bandeau","tuiles","sites","alertes-cours","prises","masquees","attente","regarder","apercu","parc","chaleur","sauvegardes","bas"]}`} {
		if code := envoyer("/account/home", mauvais); code != http.StatusBadRequest {
			t.Errorf("%s accepté : %d", mauvais, code)
		}
	}
	envoyer("/account/home", `{"mode":"ordi","defaut":true}`)
	envoyer("/account/menu", `{"mode":"ordi","defaut":true}`)
	var menu string
	_ = b.db.QueryRow(`SELECT menu FROM utilisateurs WHERE nom = 'admin'`).Scan(&menu)
	if menu != "" {
		t.Fatalf("par défaut : %q", menu)
	}
}

// Barre du bas du téléphone : libellés courts (« Accueil », « Tâches »),
// libellé complet en infobulle (retour du 20/11).
func TestLibellesCourtsBarreDuBas(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(c, "/")
	i := strings.Index(corps, `class="nav-bas"`)
	if i < 0 {
		t.Fatal("barre du bas absente")
	}
	bas := corps[i:]
	bas = bas[:strings.Index(bas, "</nav>")]
	if !strings.Contains(bas, `title="Vue d&#39;ensemble"`) || !strings.Contains(bas, "<span>Accueil</span>") || strings.Contains(bas, "<span>Vue d'ensemble</span>") {
		t.Errorf("barre du bas :\n%s", bas)
	}
	if !strings.Contains(corps, `<span class="txt">Vue d'ensemble</span>`) {
		t.Error("le menu complet doit garder « Vue d'ensemble »")
	}
}

// Écran mural (retour du 17/12) : une entrée du menu, car son ancien lien
// était dans le bloc « Machines » de la vue d'ensemble, masqué par défaut.
func TestMenuEcranMural(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(c, "/")
	if !strings.Contains(corps, `href="/wall" title="Écran mural"`) || !strings.Contains(corps, `data-cle="mur"`) {
		t.Error("entrée « Écran mural » absente du menu")
	}
	if code, _, _ := b.get(c, "/wall"); code != http.StatusOK {
		t.Errorf("/wall : %d", code)
	}
}

// Page ajoutée après un menu réordonné (SPEC § 416) : une sous-entrée se
// range sous son entrée ; une place choisie par l'utilisateur reste.
func TestMenuSousEntreeNouvelle(t *testing.T) {
	r := prefMode{Ordre: []string{"accueil", "machines", "conteneurs", "taches", "services", "elements", "sondes", "alertes", "sauvegardes"}}.rangs()
	if r["domaines"] != r["sondes"]+1 || r["alertes"] != r["domaines"]+1 {
		t.Errorf("Domaines hors de Sondes : %v", r)
	}
	if r["bases"] != r["services"]+1 || r["elements"] != r["bases"]+1 {
		t.Errorf("Bases de données hors de Machines : %v", r)
	}
	if len(r) != len(entreesMenu) || r["mur"] < r["sauvegardes"] {
		t.Errorf("les autres nouvelles suivent : %v", r)
	}
	r = prefMode{Ordre: []string{"domaines", "alertes", "sondes"}}.rangs()
	if r["domaines"] != 0 || r["sondes"] != 2 {
		t.Errorf("place choisie perdue : %v", r)
	}
	r = prefMode{}.rangs()
	for i, e := range entreesMenu {
		if r[e.Cle] != i {
			t.Errorf("ordre par défaut changé : %s", e.Cle)
		}
	}
}
