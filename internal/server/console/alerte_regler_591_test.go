// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/url"
	"strconv"
	"strings"
	"testing"

	"mirador-stack/internal/server/alertes"
)

// « Régler » sur une alerte fournie par Mirador (SPEC § 591).
func TestReglerAlerteFournie(t *testing.T) {
	b := nouveauBanc(t)
	ctx, m := t.Context(), b.h.maintenant()
	if _, err := alertes.PoserDefauts(ctx, b.c.db, m); err != nil {
		t.Fatal(err)
	}
	alerte := func(regle, etiquettes string) string {
		res, err := b.c.db.Exec(`INSERT INTO alertes(regle, etiquettes, gravite, etat, debut, active_le) VALUES (?, ?, 'warning', 'active', ?, ?)`,
			regle, `{"alertname":"`+regle+`",`+etiquettes+`}`, m.UnixMilli(), m.UnixMilli())
		if err != nil {
			t.Fatal(err)
		}
		n, _ := res.LastInsertId()
		return "/alerts/" + strconv.FormatInt(n, 10)
	}
	regle := func(nom string) alertes.Regle {
		t.Helper()
		rs, err := alertes.ListerRegles(ctx, b.c.db)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range rs {
			if r.Nom == nom {
				return r
			}
		}
		t.Fatalf("règle %s absente", nom)
		return alertes.Regle{}
	}
	c, _ := b.premierAdmin("admin", mdpAdmin)
	page := alerte("ConntrackPresquePlein", `"instance":"web1"`)
	origine := regle("ConntrackPresquePlein")
	csrf := b.csrf(c, page)
	envoyer := func(v url.Values) {
		t.Helper()
		v.Set("csrf", csrf)
		v.Set("action", "regler")
		b.post(c, page, v)
	}
	lire := func() string { _, corps, _ := b.get(c, page); return corps }
	seuil := func(quand string, veut float64) {
		t.Helper()
		if s, ok := alertes.SeuilDeRegle(regle("ConntrackPresquePlein")); !ok || s.Valeur != veut {
			t.Errorf("%s : seuil %v (%v), attendu %v", quand, s.Valeur, ok, veut)
		}
	}
	pageContient(t, lire(), []string{"menu-regler", "Table remplie (%)", `name="seuil" value="80"`, "part à partir de cette valeur, sur tout le parc.", `href="/rules/edit/ConntrackPresquePlein"`},
		[]string{`name="pour_qui"`, `name="origine"`})
	envoyer(url.Values{"seuil": {"92,5"}})
	pageContient(t, lire(), []string{`name="seuil" value="92.5"`, "réglé pour tout le parc", "Valeur d'origine : 80 %", `name="origine"`}, nil)
	seuil("réglé", 92.5)
	r := regle("ConntrackPresquePlein")
	if r.Expr = origine.Expr; r.Resume != origine.Resume || r.Gravite != origine.Gravite || r.Pour != origine.Pour || !r.Active {
		t.Errorf("autre chose que le seuil a changé : %+v", r)
	}
	for _, v := range []string{"150", "", "abc", "0"} {
		envoyer(url.Values{"seuil": {v}})
		seuil("refus de "+v, 92.5)
	}
	envoyer(url.Values{"seuil": {"92.5"}, "origine": {"1"}})
	if regle("ConntrackPresquePlein").Expr != origine.Expr {
		t.Error("valeur d'origine pas rendue")
	}
	// Place libre : l'alerte part en dessous.
	page = alerte("ServeurDisquePresquePlein", `"instance":"vps"`)
	pageContient(t, lire(), []string{"Place libre (%)", "part en dessous de cette valeur"}, nil)
	// Alerte sans machine (serveur de messagerie).
	page = alerte("MailFileAttente", `"serveur":"mx1"`)
	pageContient(t, lire(), []string{"menu-regler", "Mails en attente", `name="seuil" value="20"`}, []string{"Ne plus alerter pour <"})
	// Deux nombres dans la règle : le bouton ouvre la règle, comme avant.
	page = alerte("SudoRefuse", `"instance":"web1","utilisateur":"bob"`)
	pageContient(t, lire(), []string{`href="/rules/edit/SudoRefuse"`}, []string{"menu-regler"})
	// Compte « Lecture seule » : ni menu, ni envoi.
	l := b.connecterLecture(t)
	page = alerte("ConntrackPresquePlein", `"instance":"web2"`)
	if _, corps, _ := b.get(l, page); strings.Contains(corps, "menu-regler") {
		t.Error("menu Régler montré à un compte Lecture seule")
	}
	b.post(l, page, url.Values{"csrf": {b.csrf(l, page)}, "action": {"regler"}, "seuil": {"50"}})
	seuil("lecture seule", 80)
}
