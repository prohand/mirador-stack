// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/url"
	"strconv"
	"strings"
	"testing"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/modeles"
)

// « Régler » sur la page d'une alerte (SPEC § 585).
func TestReglerDepuisAlerte(t *testing.T) {
	b := nouveauBanc(t)
	ctx, m := t.Context(), b.h.maintenant()
	b.machinesApprouvees(t, "sup", "web1", "web2")
	b.executer(t, `UPDATE machines SET groupe = 'web' WHERE nom IN ('web1', 'web2')`)
	id := func(nom string) (n int64) {
		if err := b.c.db.QueryRow(`SELECT id FROM machines WHERE nom = ?`, nom).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for _, p := range []string{modeles.PorteeGroupe("web"), modeles.PorteeMachine(id("sup"))} {
		if err := modeles.Definir(ctx, b.c.db, p, "linux", modeles.EtatActif, nil, nil, "admin", m); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := alertes.Enregistrer(ctx, b.c.db, []alertes.Regle{
		{Nom: "LinuxDisqueFaible", Groupe: "modele_linux", Origine: "modele:linux", Expr: `up < 1`, Gravite: "warning", Active: true},
		{Nom: "LinuxRedemarre", Groupe: "modele_linux", Origine: "modele:linux", Expr: `up == 0`, Gravite: "warning", Active: true},
		{Nom: "RegleAMoi", Groupe: "perso", Expr: `up < 1`, Gravite: "warning", Active: true}}, "test", m); err != nil {
		t.Fatal(err)
	}
	alerte := func(regle, machine string) string {
		res, err := b.c.db.Exec(`INSERT INTO alertes(regle, etiquettes, gravite, etat, debut, active_le) VALUES (?, ?, 'warning', 'active', ?, ?)`,
			regle, `{"alertname":"`+regle+`","instance":"`+machine+`"}`, m.UnixMilli(), m.UnixMilli())
		if err != nil {
			t.Fatal(err)
		}
		n, _ := res.LastInsertId()
		return "/alerts/" + strconv.FormatInt(n, 10)
	}
	c, _ := b.premierAdmin("admin", mdpAdmin)
	page := alerte("LinuxDisqueFaible", "web1")
	defaut, _ := modeles.Trouver("linux").Defaut("disque_libre_pct")

	contient := func(quand string, veut ...string) {
		t.Helper()
		_, corps, _ := b.get(c, page)
		i := strings.Index(corps, "menu-regler")
		if i < 0 {
			t.Fatalf("%s : menu Régler absent", quand)
		}
		menu := corps[i : i+strings.Index(corps[i:], "</details>")]
		for _, x := range veut {
			if !strings.Contains(menu, x) {
				t.Errorf("%s : %q absent de %s", quand, x, menu)
			}
		}
	}
	contient("départ", `name="seuil" value="`+formatSeuil(defaut)+`"`, "la valeur d'origine", `value="machine" checked`, "web1 seulement",
		"Le groupe web <small>2 machines", "Tout le parc <small>3 machines", `href="/templates`)

	seuils := func(quand string, veut map[string]float64) {
		t.Helper()
		for nom, v := range veut {
			g := "web"
			if nom == "sup" {
				g = ""
			}
			if x, _, _, err := modeles.SeuilDe(ctx, b.c.db, "linux", "disque_libre_pct", id(nom), g); err != nil || x != v {
				t.Errorf("%s, %s : %v (%v), attendu %v", quand, nom, x, err, v)
			}
		}
	}
	csrf := b.csrf(c, page)
	envoyer := func(v url.Values) {
		t.Helper()
		v.Set("csrf", csrf)
		v.Set("action", "regler")
		b.post(c, page, v)
	}
	envoyer(url.Values{"seuil": {"7"}, "pour_qui": {"machine"}})
	seuils("machine", map[string]float64{"web1": 7, "web2": defaut, "sup": defaut})
	contient("machine", "réglé pour cette machine", "Valeur d'origine : 15 %", `name="origine"`)
	envoyer(url.Values{"seuil": {"8,5"}, "pour_qui": {"groupe"}})
	seuils("groupe", map[string]float64{"web1": 8.5, "web2": 8.5, "sup": defaut})
	contient("groupe", `value="groupe" checked`, "réglé pour le groupe")
	envoyer(url.Values{"seuil": {"9"}, "pour_qui": {"parc"}})
	seuils("parc", map[string]float64{"web1": 9, "web2": 9, "sup": 9})
	contient("parc", `value="parc" checked`, "réglé pour tout le parc")
	if _, corps, _ := b.get(c, "/templates"); !strings.Contains(corps, `name="p.disque_libre_pct" value="9"`) {
		t.Error("page Modèles : valeur du parc absente")
	}
	// Refusés, rien ne change : hors bornes, vide, pour personne.
	envoyer(url.Values{"seuil": {"500"}, "pour_qui": {"parc"}})
	envoyer(url.Values{"seuil": {""}, "pour_qui": {"parc"}})
	envoyer(url.Values{"seuil": {"10"}, "pour_qui": {"tous"}})
	seuils("refus", map[string]float64{"web1": 9, "sup": 9})
	// Page Modèles : seuil du parc changé, puis vidé ; il n'applique le modèle à personne.
	b.post(c, "/templates", url.Values{"csrf": {csrf}, "action": {"parametres"}, "modele": {"linux"}, "groupe": {""}, "p.disque_libre_pct": {"6"}})
	seuils("page Modèles", map[string]float64{"web1": 6, "sup": 6})
	envoyer(url.Values{"origine": {"1"}, "seuil": {"6"}, "pour_qui": {"parc"}})
	seuils("origine", map[string]float64{"web1": defaut, "web2": defaut, "sup": defaut})
	if as, _ := modeles.Lister(ctx, b.c.db, modeles.PorteeParc); len(as) != 0 {
		t.Errorf("ligne du parc restée : %+v", as)
	}
	// Machine sans groupe : pas de choix « groupe » ; envoyé quand même : refusé.
	page = alerte("LinuxDisqueFaible", "sup")
	if _, corps, _ := b.get(c, page); strings.Contains(corps, `name="pour_qui" value="groupe"`) {
		t.Error("choix du groupe proposé à une machine sans groupe")
	}
	envoyer(url.Values{"seuil": {"10"}, "pour_qui": {"groupe"}})
	seuils("sans groupe", map[string]float64{"sup": defaut})
	// Règle sans seuil, ou règle à soi : le bouton ouvre la règle.
	for regle, lien := range map[string]string{"LinuxRedemarre": "/templates", "RegleAMoi": "/rules/edit/RegleAMoi"} {
		_, corps, _ := b.get(c, alerte(regle, "web1"))
		if strings.Contains(corps, "menu-regler") || !strings.Contains(corps, `class="bouton secondaire petit" href="`+lien) {
			t.Errorf("%s : lien « Régler » vers %s attendu", regle, lien)
		}
	}
	// Compte « Lecture seule » : ni menu, ni envoi.
	l := b.connecterLecture(t)
	page = alerte("LinuxDisqueFaible", "web2")
	if _, corps, _ := b.get(l, page); strings.Contains(corps, "menu-regler") {
		t.Error("menu Régler montré à un compte Lecture seule")
	}
	b.post(l, page, url.Values{"csrf": {b.csrf(l, page)}, "action": {"regler"}, "seuil": {"3"}, "pour_qui": {"parc"}})
	seuils("lecture seule", map[string]float64{"web2": defaut})
}
