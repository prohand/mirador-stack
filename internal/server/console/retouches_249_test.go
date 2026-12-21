// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

// Sondes pas encore essayées (SPEC § 249.12) : comptées dans leur propre
// case, jamais dans « OK » ; leur groupe ne dit pas « Tout va bien ».
func TestSondesSansEssai249(t *testing.T) {
	b := nouveauBanc(t)
	s := func(sonde, nom string, v float64) serieTest {
		return serieTest{[]string{"__name__", nom, "instance", "mirador-server", "job", "sondes", "sonde", sonde}, constante(v)}
	}
	b.metriquesSimulees(t, []serieTest{
		s("Vaultwarden", "mirador_sonde_succes", 1), s("Vaultwarden", "mirador_sonde_duree_secondes", 0.041), s("Vaultwarden", "mirador_sonde_lente", 0),
	})
	cl, secret := b.premierAdmin("admin", mdpAdmin)
	for _, v := range []url.Values{
		{"nom": {"Vaultwarden"}, "type": {"http"}, "cible": {"https://pass.exemple.fr/alive"}, "depuis": {"serveur"}},
		{"nom": {"Neuve"}, "type": {"http"}, "cible": {"https://neuve.exemple.fr/"}, "depuis": {"serveur"}},
	} {
		v.Set("csrf", b.csrf(cl, "/probes"))
		v.Set("action", "ajouter")
		v.Set("code", b.code(secret))
		b.post(cl, "/probes", v)
		b.h.avancer(31 * time.Second) // code TOTP suivant (anti-rejeu)
	}
	_, corps, _ := b.get(cl, "/probes?vue=machine")
	for _, attendu := range []string{"<small>Pas encore essayées</small><b>1</b>", "<small>OK</small><b>1</b>",
		`class="tuile critique zero"`, `<span class="pastille">En attente du 1er essai</span>`, `<span class="pastille ok">Tout va bien</span>`,
		`data-envoi-frappe`, `<noscript><button class="secondaire petit">Filtrer</button></noscript>`, `class="lien-danger"`} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("page Sondes : %q absent", attendu)
		}
	}
}

// Fiche machine (SPEC § 249.5) : le nom ne porte que l'état ; les actions
// à faire sont sur leur propre ligne. Page Machines (§ 249.8) : recherche
// dès la frappe, « Filtrer » seulement sans JavaScript. Alertes (§ 249.7) :
// cases à zéro neutres.
func TestRetouches249(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "web1")
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(c, "/machines/web1")
	i, j := strings.Index(corps, "<h1>"), strings.Index(corps, "</h1>")
	if i < 0 || j < i || strings.Contains(corps[i:j], "à valider") || strings.Contains(corps[i:j], "paquet") {
		t.Errorf("titre de la fiche : seulement le nom et l'état attendus, vu %q", corps[i:max(i, j)])
	}
	_, corps, _ = b.get(c, "/machines")
	for _, attendu := range []string{`data-envoi-frappe`, `class="menu-action menu-machines menu-affichage"`, `<span class="segment filtre-etat"`} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("page Machines : %q absent", attendu)
		}
	}
	if strings.Contains(corps, `</label><button class="secondaire">Filtrer</button>`) {
		t.Error("page Machines : « Filtrer » doit être dans <noscript>")
	}
	_, corps, _ = b.get(c, "/alerts")
	// Gravités à 0 grisées : filtres en boutons depuis SPEC § 269 (avant : tuiles « zero »).
	for _, attendu := range []string{`gravite=critical" class=" vide"`, `gravite=warning" class=" vide"`, `gravite=info" class=" vide"`} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("page Alertes : %q absent", attendu)
		}
	}
	// Feuille de style : règles des retouches présentes (une seule fois).
	css, err := os.ReadFile("statique/mirador.css")
	if err != nil {
		t.Fatal(err)
	}
	for _, regle := range []string{".seul-tel { display: none; }", ".resume-alertes .tuile.zero {", ".tuile-machine.point-erreur { background: var(--carte);",
		"details.attente-alertes:not([open]) {", "button.lien-danger { background: none;", ".titre-page .actions > .plus-actions { display: none; }"} {
		if n := strings.Count(string(css), regle); n != 1 {
			t.Errorf("mirador.css : %q trouvé %d fois", regle, n)
		}
	}
}

// « À valider » (SPEC § 250.9) : seulement pour les agents. Un collecteur
// n'a ni « À surveiller » ni « Modèles » sur sa fiche : sa tuile ne doit
// pas afficher « 1 à valider » qui ne mène nulle part.
func TestAValiderAgentsSeulement250(t *testing.T) {
	b := nouveauBanc(t)
	if _, err := b.c.db.Exec(`INSERT INTO machines(nom, statut, type, cree_le, vu_le) VALUES ('collecteur-lan', 'approuvee', 'collecteur', 1, 1), ('web1', 'approuvee', 'agent', 1, 1)`); err != nil {
		t.Fatal(err)
	}
	s := func(instance string) serieTest {
		return serieTest{[]string{"__name__", "mirador_agent_detecte", "instance", instance, "genre", "zfs", "nom", "rpool"}, constante(1)}
	}
	b.metriquesSimulees(t, []serieTest{s("web1"), s("collecteur-lan")})
	out, _ := b.c.calculerAValider(context.Background(), b.h.maintenant())
	if out["web1"] == 0 || out["collecteur-lan"] != 0 {
		t.Errorf("à valider = %v : web1 seul attendu", out)
	}
	c, _ := b.premierAdmin("admin", mdpAdmin)
	if _, corps, _ := b.get(c, "/machines"); !strings.Contains(corps, `href="/machines/web1#surveillance"`) {
		t.Error("tuile : « à valider » doit mener au bloc « À surveiller »")
	}
}

// Troisième série (SPEC § 251) : en-tête d'un collecteur, cases à zéro des
// tâches, « ⋯ » des Logs, règles de la feuille de style et du script.
func TestRetouches251(t *testing.T) {
	b := nouveauBanc(t)
	if _, err := b.c.db.Exec(`INSERT INTO machines(nom, statut, type, cree_le, vu_le, version_agent) VALUES ('collecteur-lan', 'approuvee', 'collecteur', 1, 1, '0.3.0'), ('web1', 'approuvee', 'agent', 1, 1, '0.3.0')`); err != nil {
		t.Fatal(err)
	}
	c, _ := b.premierAdmin("admin", mdpAdmin)
	if _, corps, _ := b.get(c, "/machines/collecteur-lan"); !strings.Contains(corps, "Collecteur 0.3.0") || strings.Contains(corps, "Agent 0.3.0") {
		t.Error("fiche d'un collecteur : « Collecteur 0.3.0 » attendu dans l'en-tête")
	}
	if _, corps, _ := b.get(c, "/machines/web1"); !strings.Contains(corps, "Agent 0.3.0") {
		t.Error("fiche d'un agent : « Agent 0.3.0 » attendu dans l'en-tête")
	}
	if _, corps, _ := b.get(c, "/tasks"); !strings.Contains(corps, `class="tuile bon zero"`) || !strings.Contains(corps, `class="tuile info zero"`) {
		t.Error("Tâches planifiées : cases à 0 sans couleur attendues")
	}
	if _, corps, _ := b.get(c, "/logs"); !strings.Contains(corps, `<div class="logs-tete"><h1>Logs</h1><div class="actions">`) {
		t.Error("Logs : boutons d'en-tête dans <div class=\"actions\"> attendus")
	}
	css, err := os.ReadFile("statique/mirador.css")
	if err != nil {
		t.Fatal(err)
	}
	for _, regle := range []string{".resume-alertes .tuile.zero::before {", ".table-taches tr.ligne-sonde.echec { background: none; }",
		".elements-app .n a { color: var(--accent-texte);", ".table-taches .desc-tache {", ".logs-tete > .actions > .plus-actions { display: none; }",
		".onglets.filtre-taches > a { flex: 1 1 0;", ".reglages-securite .pile { display: flex;"} {
		if n := strings.Count(string(css), regle); n != 1 {
			t.Errorf("mirador.css : %q trouvé %d fois", regle, n)
		}
	}
	js, err := os.ReadFile("statique/js/20-phone-top-bar.js")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(js), ".logs-tete > .actions:not([data-plus-actions])") {
		t.Error("20-phone-top-bar.js : l'en-tête des Logs doit avoir « ⋯ »")
	}
}

// Quatrième série (SPEC § 252) : IPAM (une recherche, cases à trait),
// Modèles (« détectées »), Mon compte, règles de la feuille de style.
func TestRetouches252(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	if _, corps, _ := b.get(c, "/account"); !strings.Contains(corps, `<button class="bouton-court">Changer</button>`) {
		t.Error("Mon compte : bouton « Changer » à la taille du texte attendu")
	}
	for _, f := range []string{"gabarits/pages/ipam.html", "gabarits/pages/schema.html", "gabarits/pages/modeles.html"} {
		g, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		s := string(g)
		if strings.Contains(s, `kpi-valeur{{if`) {
			t.Errorf("%s : chiffre coloré dans une case (trait attendu)", f)
		}
		if strings.Contains(s, "★ {{.NbDetec}}") {
			t.Errorf("%s : « ★ 3 » à remplacer par « 3 détectées »", f)
		}
	}
	if g, _ := os.ReadFile("gabarits/pages/ipam.html"); !strings.Contains(string(g), `data-envoi-frappe></label><noscript>`) || !strings.Contains(string(g), `<table class="ipam-reseaux" data-cartes="serrees" data-sans-filtre>`) {
		t.Error("IPAM : une seule recherche, dès la frappe, attendue")
	}
	css, err := os.ReadFile("statique/mirador.css")
	if err != nil {
		t.Fatal(err)
	}
	for _, regle := range []string{".cases-etat > a.case-etat .s, .cases-etat > a.case-etat .barre-etat { display: none; }",
		"form.pile > button.bouton-court { align-self: flex-start; }"} {
		if n := strings.Count(string(css), regle); n != 1 {
			t.Errorf("mirador.css : %q trouvé %d fois", regle, n)
		}
	}
	if strings.Contains(string(css), ".kpi-valeur.attention {") {
		t.Error("mirador.css : .kpi-valeur.attention ne sert plus")
	}
}
