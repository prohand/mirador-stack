// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/url"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/auth"
)

func TestCiteNom(t *testing.T) {
	for _, x := range []struct {
		texte             string
		renommer, effacer bool // web1 → web2 ; web1 supprimée
	}{
		{`up{instance="web1"} == 0`, true, true},
		{`up{instance = "web1", job="x"}`, true, true},
		{`up{instance!="web1"}`, true, true},
		{`up{instance=~"web1|nas"}`, true, true},
		{`up{instance!~"nas|web1"}`, true, true},
		{`{host="web1"}`, true, true},
		{`up{instance=~"web.*"}`, false, false}, // vise toujours web2
		{`up{instance=~".*1"}`, true, false},
		{`up{instance=~"web1|web2"}`, false, true},
		{`up{instance="web10"}`, false, false},
		{`up{job="web1"}`, false, false},
		{`up{sousinstance="web1"}`, false, false},
		{`web1`, false, false},
		{`up{instance=~"("}`, false, false}, // illisible : ignoré
	} {
		if v := citeNom("web1", "web2")(x.texte); v != x.renommer {
			t.Errorf("renommer, %s : %v", x.texte, v)
		}
		if v := citeNom("web1", "")(x.texte); v != x.effacer {
			t.Errorf("supprimer, %s : %v", x.texte, v)
		}
	}
	for doc, attendu := range map[string]bool{
		`{"e":["up{instance=\"web1\"}"]}`: true, `{"f":{"instance":"web1"}}`: true, `{"f":{"nom":"web1"}}`: false, `pas du JSON {host="web1"}`: true,
	} {
		if citeJSON(doc, "web1", citeNom("web1", "")) != attendu {
			t.Errorf("%s : attendu %v", doc, attendu)
		}
	}
}

// Aperçu avant de renommer ou supprimer (SPEC § 278).
func TestApercuMachinePages(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "web1", "web2", "col1")
	m := b.h.maintenant()
	for i, e := range []string{`up{instance="web1"} == 0`, `up{instance=~"web.*"} == 0`} {
		r := alertes.Regle{Nom: []string{"RegleWeb1", "RegleTous"}[i], Groupe: "perso", Expr: e, Gravite: alertes.Critique, Active: true, Intervalle: alertes.Duree(time.Minute)}
		if _, err := alertes.Enregistrer(t.Context(), b.c.db, []alertes.Regle{r}, "test", m); err != nil {
			t.Fatal(err)
		}
	}
	for _, x := range []struct {
		sql string
		v   []any
	}{
		{`INSERT INTO silences(selecteur, debut, fin, auteur, cree_le) VALUES ('{instance="web1",job="actif"}', 1, ?, 'a', 1), ('{instance="web1",job="fini"}', 1, 2, 'a', 1)`, []any{m.Add(time.Hour).UnixMilli()}},
		{`INSERT INTO maintenances(cible, auteur, cree_le) VALUES ('machine:web1', 'a', 1)`, nil},
		{`INSERT INTO reglages(cle, valeur, modifie_le) VALUES ('sondes', '[{"nom":"box","type":"tcp","cible":"192.168.1.1:443","depuis":"col1"}]', 1)`, nil},
	} {
		if _, err := b.c.db.Exec(x.sql, x.v...); err != nil {
			t.Fatal(x.sql, err)
		}
	}
	cl, secret := b.premierAdmin("admin", mdpAdmin)
	verifier := func(page string, presents, absents []string) {
		t.Helper()
		_, corps, _ := b.get(cl, page)
		for _, x := range presents {
			if !strings.Contains(corps, x) {
				t.Errorf("%s : %q absent", page, x)
			}
		}
		for _, x := range absents {
			if strings.Contains(corps, x) {
				t.Errorf("%s : %q en trop", page, x)
			}
		}
	}
	verifier("/machines/web1", []string{`action="/machines/web1/rename"`, `href="/machines/web1/delete"`}, []string{`value="renommer"`, `value="supprimer"`})
	verifier("/machines/web1/rename?nouveau=proxy", []string{"À corriger à la main", `href="/rules/edit/RegleWeb1"`, `href="/rules/edit/RegleTous"`, "job=&#34;actif&#34;",
		"1 maintenance</li>", `name="nouveau" value="proxy"`, "Renommer en proxy"}, []string{"job=&#34;fini&#34;", "message erreur"})
	verifier("/machines/web1/rename?nouveau=web3", []string{"RegleWeb1"}, []string{"RegleTous"})
	// Nom pris : dit tout de suite, pas de bouton.
	verifier("/machines/web1/rename?nouveau=web2", []string{"Ce nom est déjà pris"}, []string{`value="renommer"`, "Ce qui suit tout seul"})
	verifier("/machines/web1/delete", []string{"RegleWeb1", `value="supprimer"`, `name="code"`}, []string{"RegleTous"})
	verifier("/machines/web2/delete", []string{"Rien à corriger à la main"}, []string{"À corriger à la main</h2>"})
	verifier("/machines/col1/delete", []string{"1 sonde faite depuis col1"}, []string{`value="supprimer"`})
	if code, _, _ := b.get(cl, "/machines/inconnue/delete"); code != 404 {
		t.Errorf("machine inconnue : %d", code)
	}
	// Rien n'a changé ; un compte « lecture » n'y va pas.
	var n int
	_ = b.c.db.QueryRow(`SELECT COUNT(*) FROM machines WHERE nom = 'web1'`).Scan(&n)
	if n != 1 {
		t.Error("l'aperçu a modifié la machine")
	}
	if err := auth.CreerUtilisateur(t.Context(), b.db, "lea", auth.RoleLecture, "mot de passe de lea", "test", "", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	lea := b.client()
	b.post(lea, "/login", url.Values{"nom": {"lea"}, "mot_de_passe": {"mot de passe de lea"}})
	_, c2fa, _ := b.get(lea, "/login/2fa-setup")
	sl := strings.ReplaceAll(trouver(t, reSecret, c2fa), " ", "")
	b.post(lea, "/login/2fa-setup", url.Values{"csrf": {trouver(t, reCSRF, c2fa)}, "code": {b.code(sl)}})
	for _, page := range []string{"/machines/web1/delete", "/machines/web1/rename?nouveau=x"} {
		if code, _, _ := b.get(lea, page); code != 403 {
			t.Errorf("lecture seule, %s : %d", page, code)
		}
	}
	b.h.avancer(31 * time.Second)
	b.post(cl, "/machines/web1", url.Values{"csrf": {b.csrf(cl, "/machines/web1/rename?nouveau=proxy")}, "action": {"renommer"}, "nouveau": {"proxy"}, "code": {b.code(secret)}})
	_ = b.c.db.QueryRow(`SELECT COUNT(*) FROM machines WHERE nom = 'proxy'`).Scan(&n)
	if n != 1 {
		t.Error("renommage depuis l'aperçu")
	}
}
