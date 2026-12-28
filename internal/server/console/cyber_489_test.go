// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/auth"
)

// Compte dont la 2FA n'est pas créée (SPEC § 489) : dit après une semaine.
func TestMiradorSans2FA(t *testing.T) {
	b := nouveauBanc(t)
	b.premierAdmin("admin", mdpAdmin)
	ctx, m := t.Context(), b.h.maintenant()
	for i, n := range []string{"attend", "neuf", "ferme", "unique", "fini"} {
		cree := m.AddDate(0, 0, -30)
		if i == 1 {
			cree = m.AddDate(0, 0, -6)
		}
		if err := auth.CreerUtilisateur(ctx, b.c.db, n, auth.RoleLecture, mdpAdmin, "test", "", cree); err != nil {
			t.Fatal(err)
		}
	}
	b.executer(t, `UPDATE utilisateurs SET desactive = 1 WHERE nom = 'ferme'`)
	b.executer(t, `UPDATE utilisateurs SET oidc_sujet = 'x|y' WHERE nom = 'unique'`)
	b.executer(t, `UPDATE utilisateurs SET totp = 'x' WHERE nom = 'fini'`)
	if g := b.c.miradorSans2FACyber(ctx, m); objets(g) != "attend" || g.Lignes[0].Cle != "mirador-2fa|attend" {
		t.Errorf("%+v", g.Lignes)
	}
	// 2FA effacée par un administrateur : la semaine repart.
	if err := auth.ReinitialiserTOTP(ctx, b.c.db, "fini", "admin", "", m); err != nil {
		t.Fatal(err)
	}
	if g := b.c.miradorSans2FACyber(ctx, m.AddDate(0, 0, 6)); objets(g) != "attend neuf" {
		t.Errorf("effacée depuis 6 jours : %s", objets(g))
	}
	if g := b.c.miradorSans2FACyber(ctx, m.AddDate(0, 0, 8)); objets(g) != "attend fini neuf" {
		t.Errorf("effacée depuis 8 jours : %s", objets(g))
	}
	// Pas dit deux fois.
	if g := b.c.miradorOubliesCyber(ctx, m.AddDate(1, 0, 0)); strings.Contains(objets(g), "attend") {
		t.Errorf("en double : %s", objets(g))
	}
}

// Transferts : un point qui reste, et la fiche de la personne.
func TestTransfertsPersonne(t *testing.T) {
	b, c, boites, tour := bancBoites(t)
	*boites = `[{"username":"lea@example.org","active":2},{"username":"bob@example.org","active":1}]`
	tour()
	ctx, m := t.Context(), b.h.maintenant()
	s := b.c.opt.Messagerie.Liste()[0]
	mettre := func(compte, vers string, premier, dernier int, nouveau bool) {
		t.Helper()
		if _, err := s.DB.Exec(`INSERT INTO transferts(compte, vers, premier, dernier, n, nouveau) VALUES (?, ?, ?, ?, 2, ?)`,
			compte, vers, m.AddDate(0, 0, -premier).Unix(), m.AddDate(0, 0, -dernier).Unix(), nouveau); err != nil {
			t.Fatal(err)
		}
	}
	mettre("lea@example.org", "lea@perso.example", 20, 1, true)
	mettre("bob@example.org", "<b>bob@perso.example", 200, 2, false)
	mettre("bob@example.org", "vieux@perso.example", 200, 60, false)
	g := b.c.transfertsCyber(ctx, m)
	if len(g) != 2 || objets(g[0]) != "lea@example.org" || objets(g[1]) != "bob@example.org" || g[0].Gravite != "attention" || !g[0].Lignes[0].Depuis.Equal(time.Unix(m.AddDate(0, 0, -20).Unix(), 0)) {
		t.Fatalf("%+v", g)
	}
	_, x, _ := b.get(c, "/cybersecurity")
	pageContient(t, x, []string{"Nouveaux transferts de mails", "lea@perso.example", "Voir les transferts"}, []string{"<b>bob@", "vieux@perso.example"})
	b.post(c, "/cybersecurity", url.Values{"csrf": {b.csrf(c, "/cybersecurity")}, "action": {"accepter"}, "cle": {g[0].Lignes[0].Cle}, "texte": {"Transferts"}})
	if l := groupeDe(b.c.lirePointsCyber(ctx, m), g[0].Titre).Lignes; len(l) != 0 {
		t.Errorf("accepté : %+v", l)
	}

	envoyer := func(v url.Values) {
		t.Helper()
		v.Set("csrf", b.csrf(c, pagePers))
		b.post(c, "/cybersecurity", v)
	}
	envoyer(url.Values{"action": {"personne-enregistrer"}, "nom": {"Léa"}, "boite": {"lea@example.org"}})
	id := b.c.lirePersonnes(ctx)[0].ID
	_, x, _ = b.get(c, pagePers+"&personne="+id)
	pageContient(t, x, []string{"Copies envoyées dehors", "Boîtes mail partagées dont"}, []string{"encore depuis son départ", "bob@perso", "Transferts de sa boîte mail", "vieil-alias@"})
	if l := b.c.vuePersonnes(ctx, id, m).Une; len(l.Alias) != 2 || l.Alias[0].Adresse != "compta@example.org" || l.Alias[0].Seule || !l.Alias[1].Seule {
		t.Errorf("alias : %+v", l.Alias)
	}
	b.executer(t, `UPDATE reglages SET valeur = replace(valeur, '"nom":"Léa"', '"nom":"Léa","depart":`+fmt.Sprint(m.AddDate(0, 0, -3).Unix())+`') WHERE cle = ?`, clePersonnes)
	_, x, _ = b.get(c, pagePers+"&personne="+id)
	pageContient(t, x, []string{"encore depuis son départ", "connexion interdite"}, nil)
	// Boîte ailleurs : mirador ne sait pas tout.
	envoyer(url.Values{"action": {"personne-enregistrer"}, "personne": {id}, "nom": {"Léa"}, "boite": {"lea@example.org", "lea@autre.example"}})
	_, x, _ = b.get(c, pagePers+"&personne="+id)
	pageContient(t, x, []string{"Transferts de sa boîte mail"}, nil)
}

// mailcow en retard : à faire dès deux mois.
func TestVersionMail(t *testing.T) {
	b, _, boites, tour := bancBoites(t) // le serveur d'essai est en 2026-11
	*boites = `[]`
	s := b.c.opt.Messagerie.Liste()[0]
	for _, x := range []struct{ publiee, gravite string }{{"2026-11", ""}, {"2026-11b", "info"}, {"2026-12a", "info"}, {"2027-01", "attention"}, {"illisible", ""}} {
		s.Publiee = func(context.Context, string) (string, error) { return x.publiee, nil }
		b.h.avancer(25 * time.Hour)
		tour()
		g := b.c.versionMailCyber()
		if x.gravite == "" {
			if len(g.Lignes) != 0 {
				t.Errorf("%s : %+v", x.publiee, g)
			}
			continue
		}
		if len(g.Lignes) != 1 || g.Gravite != x.gravite || g.Lignes[0].Texte != "2026-11 → "+x.publiee {
			t.Fatalf("%s : %+v", x.publiee, g)
		}
		if _, k := cleDeSuivi(g.Lignes[0]); k != "mail-version|"+s.ID {
			t.Errorf("l'âge ne repart pas à chaque version : %s", k)
		}
	}
}

// « Envoyer maintenant » : le dernier mois fini, sinon le mois en cours.
func TestEssaiRapport(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	var envois []string
	recu := true
	b.c.informer = func(_ context.Context, _, texte string) bool { envois = append(envois, texte); return recu }
	const u = "/settings/notifications"
	essai := func() {
		t.Helper()
		b.post(c, u, url.Values{"csrf": {b.csrf(c, u)}, "action": {"mois-essai"}})
	}
	essai()
	if len(envois) != 1 || !strings.Contains(envois[0], "novembre 2026") || !strings.Contains(envois[0], "Points ouverts :") {
		t.Fatalf("%q", envois)
	}
	b.executer(t, `INSERT INTO cyber_rapports(mois, ecrit_le, document) VALUES ('2026-10', 1, '{"mois":"2026-10","fini":true,"nb_regles":3,"ouverts":2}')`)
	essai()
	if len(envois) != 2 || !strings.Contains(envois[1], "octobre 2026") || !strings.Contains(envois[1], "Points ouverts à la fin du mois : 2") {
		t.Fatalf("%q", envois)
	}
	var n int
	if err := b.c.db.QueryRow(`SELECT count(*) FROM reglages WHERE cle = ?`, cleRapportDit).Scan(&n); err != nil || n != 0 {
		t.Error("un essai ne remplace pas l'envoi du 1er", n, err)
	}
	recu = false
	essai()
	if _, x, _ := b.get(c, u); !strings.Contains(x, "Envoyer maintenant") {
		t.Error("bouton absent")
	}
}

// Alias livré ailleurs que chez vous (SPEC § 490).
func TestAliasDehors(t *testing.T) {
	b, c, boites, tour := bancBoites(t)
	*boites = `[{"username":"lea@example.org","active":1}]`
	b.alias = `[{"address":"compta@example.org","goto":"lea@example.org,<b>x@cabinet.example","active":1},
		{"address":"vieux@example.org","goto":"y@cabinet.example","active":0},
		{"address":"poubelle@example.org","goto":"null@localhost","active":1},
		{"address":"interne@example.org","goto":"z@autre.example","active":1},
		{"address":"w@autre.example","goto":"lea@example.org","active":1}]`
	b.domaines = `[]`
	tour()
	if g := b.c.aliasDehorsCyber(); len(g.Lignes) != 0 {
		t.Fatalf("domaines pas lus : %+v", g.Lignes)
	}
	b.domaines = `[{"domain_name":"example.org","active":1}]`
	for range 6 { // la session reste ouverte
		b.h.avancer(21 * time.Minute)
		b.get(c, cheminMail)
	}
	tour()
	g := b.c.aliasDehorsCyber()
	if objets(g) != "compta@example.org" || !strings.HasSuffix(g.Lignes[0].Texte, "x@cabinet.example") || !strings.HasPrefix(g.Lignes[0].Cle, "mail-alias|compta@example.org|") {
		t.Fatalf("%+v", g.Lignes)
	}
	_, x, _ := b.get(c, "/cybersecurity")
	pageContient(t, x, []string{"Alias qui envoient les mails dehors", "x@cabinet.example"}, []string{"<b>x@", "y@cabinet", "null@localhost"})
	_, x, _ = b.get(c, cheminMail+"?vue=boites")
	if strings.Count(x, ">dehors</span>") != 1 {
		t.Error("pastille « dehors »")
	}
}
