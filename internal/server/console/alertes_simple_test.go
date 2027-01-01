// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

// Page Alertes simplifiée (SPEC § 269) : filtres de gravité en boutons, un
// seul bloc (titres des colonnes une fois), tout dans le menu « ⋯ » (SPEC § 608),
// gravité en trait de couleur, historique replié.
func TestPageAlertesSimple(t *testing.T) {
	b := nouveauBanc(t)
	d := donneesEnCours{Vue: "machine", Critiques: 1, Avertissements: 1, Total: 2, Retour: "/alerts?vue=machine",
		Groupes: []groupeAlertes{
			{Titre: "gladys", Lien: "/machines/gladys", Gravites: []string{"critical"}, Ouvert: true, Alertes: []vueAlerte{
				{resumeAlerte: resumeAlerte{ID: 7, Regle: "DockerConteneurArrete", Gravite: "critical", Machine: "gladys", Etat: "active", Depuis: 1},
					Verif: &vueVerif{Machine: "gladys", Possible: true}}}},
			{Titre: "nas", Lien: "/machines/nas", Gravites: []string{"warning"}, Ouvert: true, Alertes: []vueAlerte{
				{resumeAlerte: resumeAlerte{ID: 8, Regle: "LinuxDisqueFaible", Gravite: "warning", Machine: "nas", Etat: "active", Depuis: 2}}}},
		}}
	rendre := func(admin bool) string {
		w := httptest.NewRecorder()
		b.c.pages.executer(w, http.StatusOK, "alertes-fragment", Page{CSRF: "jeton", Admin: admin, D: d})
		return w.Body.String()
	}
	corps := rendre(true)
	for _, attendu := range []string{
		// 1 : filtres en boutons, la gravité à 0 grisée, « nouvelles » cachée tant qu'il n'y en a pas
		`<div class="filtres-gravite">`, `href="/alerts?vue=machine" class="actif" aria-current="true">Toutes <b>2</b>`,
		`gravite=info" class=" vide"`, `data-nouvelles hidden`,
		// 2 : un seul bloc, titres des colonnes une fois en haut
		`<div class="bloc-alertes">`, `class="table-alertes tete-alertes" aria-hidden="true"`, `data-sans-tri data-sans-menu-tri`,
		// 3 : menu « ⋯ » avec acquitter, silence, graphique et vérifier
		`name="action" value="acquitter"`, `<button name="duree_ack" value="fin">jusqu'à la fin</button>`,
		`class="menu-action menu-carte"`, `name="action" value="silence"`, `<button name="duree" value="1h">1 h</button>`,
		`/mute?alerte=7&amp;pour=maintenance#maintenance`, `class="sep" href="/alerts/7#graphique"`, `data-verifier-vite="gladys"`,
		// 4 : gravité en trait (classe de la ligne), le mot gardé pour les lecteurs d'écran
		`class="ligne-alerte g-critical"`, `class="ligne-alerte g-warning"`, `<td class="col-gravite"><span class="pastille critical">`,
	} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("%q absent", attendu)
		}
	}
	for _, absent := range []string{`class="resume-alertes"`, `{{t "Silence ▾"}}`, "Silence ▾", "Acquitter ▾", `class="carte groupe-alertes" open><summary><span class="point-gravite critical" title="Alerte la plus grave du groupe"></span><strong><a href="/machines/gladys">gladys</a></strong><span class="nb">1 alerte</span>
<div class="defile"><table class="table-alertes" data-cartes><thead>`} {
		if strings.Contains(corps, absent) {
			t.Errorf("%q encore présent", absent)
		}
	}
	if n := strings.Count(corps, "tete-alertes"); n != 1 {
		t.Errorf("titres des colonnes en haut : %d fois", n)
	}
	// Lecture seule : pas de menu, le lien « Graphique » seul.
	lecteur := rendre(false)
	if strings.Contains(lecteur, "menu-action") || !strings.Contains(lecteur, `class="bouton secondaire petit" href="/alerts/7#graphique"`) {
		t.Error("lecteur : menu présent ou lien Graphique absent")
	}

	// 5 : historique replié ; ouvert d'office avec une période ou un filtre.
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, page, _ := b.get(c, "/alerts")
	if !strings.Contains(page, `<details class="carte volet-alertes historique-alertes" id="historique" data-memoire-ouvert="alertes-bloc-historique">`) {
		t.Error("historique pas replié par défaut")
	}
	for _, u := range []string{"/alerts?hp=7j", "/alerts?machine=web1"} {
		if _, p, _ := b.get(c, u); !strings.Contains(p, `data-memoire-ouvert="alertes-bloc-historique" data-ouvrir>`) {
			t.Errorf("%s : historique pas ouvert d'office", u)
		}
	}
	// Page d'une alerte : la barre garde tous ses boutons (Silence ▾ visible).
	m := b.h.maintenant().UnixMilli()
	r, err := b.c.db.Exec(`INSERT INTO alertes(regle, etiquettes, gravite, etat, debut, active_le) VALUES ('LinuxDisqueFaible',
		'{"alertname":"LinuxDisqueFaible","instance":"nas"}', 'warning', 'active', ?, ?)`, m, m)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := r.LastInsertId()
	if _, p, _ := b.get(c, "/alerts/"+strconv.FormatInt(id, 10)); !strings.Contains(p, "Silence ▾") || strings.Contains(p, `class="menu-action menu-carte"`) {
		t.Error("page d'une alerte : barre d'actions changée")
	}
}
