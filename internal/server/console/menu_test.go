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
	construireMenu(p, auth.Utilisateur{Menu: `{"ordi":{"ordre":["logs","alertes"],"caches":["services","reglages","elements"]},"tel":{"bas":["alertes","sondes"]}}`})
	classe := map[string]string{}
	for _, e := range p.MenuElements {
		classe[e.Cle] = e.Classe
	}
	if !strings.Contains(classe["logs"], "o-1 ") || !strings.Contains(classe["cyber"], "o-2 ") || !strings.Contains(classe["tableaux"], "o-3 ") || !strings.Contains(classe["alertes"], "o-4 ") || !strings.Contains(classe["accueil"], "o-5 ") {
		t.Fatalf("ordre ordinateur : %v", classe)
	}
	if !strings.Contains(classe["accueil"], "t-1") { // téléphone : ordre par défaut
		t.Fatalf("ordre téléphone : %q", classe["accueil"])
	}
	if !strings.Contains(classe["services"], "cache-o") || strings.Contains(classe["reglages"], "cache-o") {
		t.Fatalf("entrées masquées : applications %q, réglages %q", classe["services"], classe["reglages"])
	}
	// Groupes (SPEC § 424) : titre à g×18, ses pages ensuite, en retrait ;
	// les accès directs n'ont ni titre ni retrait.
	for cle, veut := range map[string]string{"g-1": "o-18 t-18 g-1", "machines": "o-19 t-19 g-1 sous-entree", "schema": " g-2 sous-entree",
		"g-4": "o-72 t-72 g-4", "regles": "o-73 t-73 g-4 sous-entree"} {
		if !strings.Contains(classe[cle], veut) {
			t.Errorf("%s : %q, voulu %q", cle, classe[cle], veut)
		}
	}
	if _, ok := classe["g-0"]; ok || strings.Contains(classe["logs"], "sous-entree") {
		t.Errorf("accès direct : %q", classe["logs"])
	}
	// Départ : Infrastructure ouverte, les autres repliés, sauf celui de la page.
	if p.MenuPlies != " plie-g-2 plie-g-4" {
		t.Errorf("repliés au départ : %q", p.MenuPlies)
	}
	s := &Page{Admin: true, Menu: "regles"}
	construireMenu(s, auth.Utilisateur{Menu: `{"tel":{"caches":["tableaux","mur"]}}`})
	if s.MenuPlies != " plie-g-2" {
		t.Errorf("page Règles : %q", s.MenuPlies)
	}
	for _, e := range s.MenuElements {
		if e.Cle == "g-4" && (!e.Ouvert || !strings.Contains(e.Classe, "en-cours")) {
			t.Errorf("groupe de la page : %+v", e)
		}
		if e.Cle == "g-3" && (!strings.Contains(e.Classe, "cache-t") || strings.Contains(e.Classe, "cache-o")) {
			t.Errorf("groupe dont tout est masqué au téléphone : %q", e.Classe)
		}
	}
	// Compte limité à un site : une seule page d'infrastructure, sans groupe.
	l := &Page{Limite: true}
	construireMenu(l, auth.Utilisateur{})
	if len(l.MenuElements) != 3 || l.MenuPlies != "" || strings.Contains(l.MenuElements[2].Classe, "sous-entree") {
		t.Errorf("compte limité : %+v %q", l.MenuElements, l.MenuPlies)
	}
	// Place gardée à chaque groupe.
	parGroupe := map[int]int{}
	for _, e := range entreesMenu {
		if parGroupe[e.Groupe]++; parGroupe[e.Groupe] >= pasGroupe {
			t.Fatalf("groupe %d : trop de pages pour les classes o-N", e.Groupe)
		}
	}
	if len(groupesMenu)*pasGroupe > 90 {
		t.Fatal("la feuille de style s'arrête à o-89")
	}
	if len(p.MenuBas) != 2 || p.MenuBas[0].Href != "/alerts" || p.MenuBas[1].Href != "/probes" {
		t.Fatalf("barre du bas : %+v", p.MenuBas)
	}
	// Compte lecture : pas d'entrées réservées aux admins.
	q := &Page{}
	construireMenu(q, auth.Utilisateur{})
	for _, e := range q.MenuElements {
		if e.Cle == "integrations" || e.Lien.Href == "/cybersecurity" {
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
		"5 raccourcis":      {Mode: "tel", Bas: []string{"accueil", "alertes", "machines", "logs", "sondes"}},
		"raccourci inconnu": {Mode: "tel", Bas: []string{"nulle-part"}},
	} {
		if _, err := verifierMenu(d); err == nil {
			t.Errorf("%s : accepté", nom)
		}
	}
	if m, err := verifierMenu(demandeMenu{Mode: "tel", Ordre: []string{"alertes"}, Caches: []string{"regles"}, Bas: []string{"alertes"}}); err != nil || len(m.Bas) != 1 {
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
	if code := envoyer(`{"mode":"tel","ordre":["logs"],"caches":["regles"],"bas":["logs","sondes"]}`); code != http.StatusNoContent {
		t.Fatalf("enregistrement : %d", code)
	}
	_, corps, _ := b.get(c, "/")
	if !strings.Contains(corps, `data-menu-bas="logs sondes"`) || !strings.Contains(corps, `cache-t`) {
		t.Fatal("menu enregistré absent de la page")
	}
	if code := envoyer(`{"mode":"ordi","caches":["reglages"]}`); code != http.StatusBadRequest {
		t.Fatalf("Réglages masqués acceptés : %d", code)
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
	if code := envoyer("/account/menu", `{"mode":"ordi","caches":["regles"]}`); code != http.StatusNoContent {
		t.Fatalf("menu : %d", code)
	}
	if code := envoyer("/account/home", `{"mode":"ordi","ordre":["stockage","machines","parc","tuiles"],"caches":["chaleur","alertes"]}`); code != http.StatusNoContent {
		t.Fatalf("enregistrement : %d", code)
	}
	for _, chemin := range []string{"/", "/fragments/home"} {
		_, corps, _ := b.get(c, chemin)
		for _, attendu := range []string{`class="kpi o-0 t-4" data-bloc="stockage"`, `class="kpi o-1 t-0" data-bloc="machines"`,
			`class="kpi o-2 t-1 cache-o kpi-ok" data-bloc="alertes"`, `class="carte o-0 t-9 cache-t" data-parc data-bloc="parc"`, `class="kpis o-1 t-1" data-bloc="tuiles"`,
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

// Écran mural : un bouton de Tableaux, pour tous les comptes (SPEC § 584).
func TestBoutonEcranMural(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	for _, x := range []*http.Client{c, b.connecterLecture(t)} {
		if _, corps, _ := b.get(x, "/dashboards"); !strings.Contains(corps, `<a class="bouton secondaire" href="/wall"`) || strings.Contains(corps, `data-cle="mur"`) {
			t.Error("bouton « Écran mural » absent de Tableaux, ou encore dans le menu")
		}
	}
	if code, _, _ := b.get(c, "/wall"); code != http.StatusOK {
		t.Errorf("/wall : %d", code)
	}
}

// Page ajoutée après un menu réordonné (SPEC § 416) : une sous-entrée se
// range derrière sa voisine habituelle ; une place choisie par l'utilisateur reste.
func TestMenuSousEntreeNouvelle(t *testing.T) {
	r := prefMode{Ordre: []string{"accueil", "machines", "conteneurs", "taches", "services", "elements", "sondes", "alertes", "sauvegardes"}}.rangs()
	if r["domaines"] != r["sondes"]+1 {
		t.Errorf("Domaines loin de Sondes : %v", r)
	}
	if r["bases"] != r["services"]+1 {
		t.Errorf("Bases de données loin d'Applications : %v", r)
	}
	if len(r) != len(entreesMenu) || r["regles"] < r["sauvegardes"] {
		t.Errorf("groupe jamais vu : à la fin : %v", r)
	}
	r = prefMode{Ordre: []string{"domaines", "alertes", "sondes"}}.rangs()
	if r["domaines"] != 0 || r["sondes"] < r["domaines"] {
		t.Errorf("place choisie perdue : %v", r)
	}
	r = prefMode{}.rangs()
	for i, e := range entreesMenu {
		if r[e.Cle] != i {
			t.Errorf("ordre par défaut changé : %s", e.Cle)
		}
	}
}

// L'onglet CrowdSec de Cybersécurité (là si CrowdSec est suivi), ailleurs et
// sur sa page.
const ongletCrowdsec, menuCrowdsec = `<a href="/crowdsec">`, `<a href="/crowdsec" class="actif"`

// Cybersécurité, une entrée et trois onglets ; un compte « Lecture seule » ne
// voit que Flux bloqués (SPEC § 584).
func TestOngletsSecurite(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	for _, p := range []string{"/cybersecurity", "/blocked-flows"} {
		_, corps, _ := b.get(c, p)
		pageContient(t, corps, []string{"</span>Cybersécurité</h1>", `<a href="/cybersecurity" title="Cybersécurité"`, `<a href="` + p + `" class="actif" aria-current="true">`}, []string{`data-cle="flux"`, `href="/crowdsec"`})
	}
	lecture := b.connecterLecture(t)
	code, corps, _ := b.get(lecture, "/blocked-flows")
	if code != http.StatusOK {
		t.Fatalf("lecture : %d", code)
	}
	pageContient(t, corps, []string{"</span>Flux bloqués</h1>", `<a href="/blocked-flows" title="Flux bloqués"`, `data-cle="cyber" aria-current="page"`}, []string{`href="/cybersecurity"`, "onglets-pages"})
	if code, _, _ := b.get(lecture, "/cybersecurity"); code != http.StatusForbidden {
		t.Errorf("Points de sécurité ouverts en lecture : %d", code)
	}
}
