// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"strings"
	"testing"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
)

// Un seul chiffre par onglet, la couleur du plus grave, et une bulle qui
// dit ce qu'il compte (SPEC § 261).
func TestOngletsMachineUnChiffre(t *testing.T) {
	d := donneesMachine{
		Agent:    true,
		Alertes:  []resumeAlerte{{Gravite: alertes.Critique}, {Gravite: "warning"}},
		Coupures: &vueCoupures{NbRecentes: 1},
		Services: &vueServices{NbEchec: 1},
		Taches:   &donneesTaches{NbProbleme: 2},
		Paquets:  &vuePaquets{Nombre: 3, NbSecurite: 1},
		Sondes:   &vueSondesMachine{},
		IPv6:     &vueIPv6{Ouverte: true},
		Modeles:  vueModeles{Proposes: 3},
	}
	d.Surv.NbAValider = 2
	o := ongletsMachineL(&d, i18n.FR)
	for _, c := range []struct {
		nom          string
		p            pastilleOnglet
		n            int
		classe, bull string
	}{
		{"activité", o.Activite, 3, "erreur", "2 alertes en cours · 1 coupure d'envoi en 24 h"},
		{"système", o.Systeme, 4, "erreur", "1 service en échec · 2 tâches planifiées en échec ou en retard · 1 paquet de sécurité"},
		{"réglages", o.Reglages, 6, "erreur", "IPv6 joignable depuis Internet ? · 2 éléments à valider · 3 modèles détectés"},
	} {
		if c.p.N != c.n || c.p.Classe != c.classe || c.p.Titre != c.bull {
			t.Errorf("%s : %+v, attendu %d %s %q", c.nom, c.p, c.n, c.classe, c.bull)
		}
	}
	if o.Liens.N != 0 || o.Vue.N != 0 {
		t.Errorf("onglets sans problème avec un chiffre : %+v %+v", o.Liens, o.Vue)
	}
	// Seulement des avertissements : orange.
	d2 := donneesMachine{Paquets: &vuePaquets{NbSecurite: 2}}
	if p := ongletsMachineL(&d2, i18n.FR).Systeme; p.N != 2 || p.Classe != "attention" {
		t.Errorf("paquets de sécurité seuls : %+v", p)
	}
	// Mise à jour en échec : chiffre rouge sur « Vue d'ensemble », où elle s'affiche.
	d3 := donneesMachine{Maj: vueMaj{Echec: "pas de battement"}}
	if p := ongletsMachineL(&d3, i18n.EN).Vue; p.N != 1 || p.Classe != "erreur" || p.Titre != "update failed" {
		t.Errorf("mise à jour en échec : %+v", p)
	}
}

// Tuiles de « Vue d'ensemble » : alertes toujours, le reste selon la
// machine ; chaque tuile mène au bon bloc.
func TestResumeVueMachine(t *testing.T) {
	d := donneesMachine{
		Agent:   true,
		Alertes: []resumeAlerte{{Gravite: "warning"}, {Gravite: "warning"}},
		Prises:  []resumeAlerte{{}},
		Paquets: &vuePaquets{Nombre: 3, NbSecurite: 1, Redemarrage: true},
		Taches:  &donneesTaches{Suivies: make([]ligneTache, 3), NbProbleme: 2},
		Modeles: vueModeles{Proposes: 3},
	}
	var b strings.Builder
	for _, x := range resumeVueL(&d, i18n.FR) {
		b.WriteString(x.Titre + "|" + x.Valeur + "|" + x.Note + "|" + x.Classe + "|" + x.Ancre + "\n")
	}
	attendu := "Alertes en cours|2|avertissements · 1 prise en charge|avert|alertes\n" +
		"Paquets|3 à mettre à jour|dont 1 de sécurité · redémarrage nécessaire|avert|paquets\n" +
		"Tâches planifiées|3 tâches|2 à regarder|critique|taches\n" +
		"À valider|3 éléments|3 modèles détectés|avert|modeles\n"
	if b.String() != attendu {
		t.Errorf("tuiles :\n%s\nattendu :\n%s", b.String(), attendu)
	}
	// Machine sans rien : une seule tuile, « aucune », qui mène à l'onglet.
	vide := resumeVueL(&donneesMachine{}, i18n.FR)
	if len(vide) != 1 || vide[0].Valeur != "aucune" || vide[0].Ancre != "activite" || vide[0].Classe != "" {
		t.Errorf("machine sans rien : %+v", vide)
	}
}

// Page d'une machine : onglets juste sous le titre, plus de ligne « À
// faire », alertes dans « Activité », graphiques dans leur onglet avec
// « Quoi » et « Quand », modèles inutilisés repliés (SPEC § 261).
func TestFicheMachineSimplifiee(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "web1")
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(c, "/machines/web1")
	if strings.Contains(corps, "a-faire-machine") || strings.Contains(corps, "resume-taches") || strings.Contains(corps, "sommaire-machine") {
		t.Error("ligne « À faire », résumé des tâches ou ancien sommaire encore là")
	}
	nav := strings.Index(corps, `class="onglets onglets-machine"`)
	if nav < 0 || nav > strings.Index(corps, `data-panneau-onglet="vue"`) {
		t.Fatal("onglets absents ou après la Vue d'ensemble")
	}
	if h1 := strings.Index(corps, "<h1>"); h1 < 0 || strings.Contains(corps[h1:nav], "<section") {
		t.Error("un bloc s'intercale entre le titre et les onglets")
	}
	for _, attendu := range []string{`data-onglet="graphiques">Graphiques</a>`, `class="resume-alertes resume-vue"`,
		`<span class="bp-lbl">Quoi</span>`, `<span class="bp-lbl">Quand</span>`, `data-section="r-ressources"`,
		`<a href="#courbes" data-section="">Tout</a>`, `id="surveillance" data-memoire-ouvert="surveillance"`,
		`id="modeles" data-memoire-ouvert="modeles"`, "Autres modèles du catalogue ("} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("fiche machine : %q absent", attendu)
		}
	}
	// Liens de la période : restent sur l'onglet « Graphiques ».
	if !strings.Contains(corps, `href="/machines/web1?periode=24h#graphiques"`) {
		t.Error("période sans retour sur l'onglet Graphiques")
	}
	// Plus de lien « Surveillance et modèles » ni « Logs » dans la barre des graphiques.
	if i := strings.Index(corps, `class="bp-nav graph-nav"`); i < 0 {
		t.Error("barre Quoi / Quand absente")
	} else if barre := corps[i : i+strings.Index(corps[i:], `id="courbes"`)]; strings.Contains(barre, "/logs") || strings.Contains(barre, "#surveillance") {
		t.Error("liens Logs ou Surveillance encore dans la barre des graphiques")
	}
}
