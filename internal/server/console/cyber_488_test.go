// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/auth"
	"mirador-stack/internal/server/cyber"
)

// Page d'une adresse : ses attaques web y sont (SPEC § 488).
func TestAdresseAttaquesWeb(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	m := b.h.maintenant()
	e := &cyber.Evenements{DB: b.c.db, Journal: b.c.journal}
	e.Noter(cyber.Evenement{Type: cyber.WebAttaque, Machine: "web1", Adresse: "203.0.113.23", Detail: "sql · www/<b>x · 404", N: 240, Dernier: m.Add(-72 * time.Hour)})
	e.Noter(cyber.Evenement{Type: cyber.WebAttaque, Machine: "web1", Adresse: "203.0.113.23", Detail: "secret · www/.env · 200", N: 2, Dernier: m.Add(-72 * time.Hour)})
	e.Noter(cyber.Evenement{Type: cyber.WebServi, Machine: "web1", Adresse: "203.0.113.23", Detail: "secret · www/.env · 200", N: 2, Dernier: m.Add(-72 * time.Hour)})
	e.Noter(cyber.Evenement{Type: cyber.WebAttaque, Machine: "web1", Adresse: "203.0.113.24", Detail: "sql · autre/ · 404", N: 1, Dernier: m.Add(-time.Hour)})
	e.Ecrire(t.Context(), m)
	_, x, _ := b.get(c, "/address?ip=203.0.113.23")
	pageContient(t, x, []string{"Attaques web, 7 jours", ">242</small>", "www/", "le site a répondu"}, []string{"Rien d'autre sur cette adresse", "<b>x", "autre/"})
	_, x, _ = b.get(c, "/address?ip=203.0.113.99")
	pageContient(t, x, []string{"Rien d'autre sur cette adresse"}, []string{"Attaques web, 7 jours"})
}

func objets(g groupeCyber) string {
	var l []string
	for _, x := range g.Lignes {
		l = append(l, x.Objet)
	}
	return strings.Join(l, " ")
}

// Boîtes mail où personne ne se connecte.
func TestBoitesOubliees(t *testing.T) {
	b, _, boites, tour := bancBoites(t)
	m := b.h.maintenant()
	jours := func(n int) int64 { return m.AddDate(0, 0, -n).Unix() }
	cree := func(n int) string { return m.AddDate(0, 0, -n).UTC().Format(time.DateTime) }
	*boites = fmt.Sprintf(`[
		{"username":"vieille@example.org","active":1,"last_imap_login":"%d","last_smtp_login":"0"},
		{"username":"envoi@example.org","active":1,"last_imap_login":"%d","last_smtp_login":"%d"},
		{"username":"fermee@example.org","active":0,"last_imap_login":"%[1]d"},
		{"username":"sanslogin@example.org","active":2,"last_imap_login":"%[1]d"},
		{"username":"jamais@example.org","active":1,"created":%[4]q},
		{"username":"neuve@example.org","active":1,"created":%[5]q},
		{"username":"inconnue@example.org","active":1}]`, jours(200), jours(200), jours(3), cree(120), cree(10))
	tour()
	g := b.c.boitesOublieesCyber(m)
	if objets(g) != "jamais@example.org vieille@example.org" && objets(g) != "vieille@example.org jamais@example.org" {
		t.Errorf("%s", objets(g))
	}
	if l := groupeDe(b.c.lirePointsCyber(t.Context(), m), g.Titre).Lignes; len(l) != 2 || !strings.HasPrefix(l[0].Cle, "mail-oubli|") || l[0].Machine != "" {
		t.Errorf("%+v", l)
	}
}

// Comptes de mirador que personne n'ouvre : toutes les connexions comptent.
func TestMiradorOublies(t *testing.T) {
	b := nouveauBanc(t)
	b.premierAdmin("admin", mdpAdmin)
	ctx, m := t.Context(), b.h.maintenant()
	vieux, frais := m.AddDate(0, 0, -200).Unix(), m.AddDate(0, 0, -3).Unix()
	for _, n := range []string{"vieux", "jamais", "neuf", "ferme", "cle", "appareil", "adresse"} {
		if err := auth.CreerUtilisateur(ctx, b.c.db, n, auth.RoleLecture, mdpAdmin, "test", "", m); err != nil {
			t.Fatal(err)
		}
	}
	id := func(n string) string { return `(SELECT id FROM utilisateurs WHERE nom = '` + n + `')` }
	b.executer(t, `UPDATE utilisateurs SET cree_le = ? WHERE nom != 'neuf'`, vieux)
	b.executer(t, `UPDATE utilisateurs SET connecte_le = ? WHERE nom NOT IN ('jamais', 'neuf')`, vieux) // admin : session ouverte
	b.executer(t, `UPDATE utilisateurs SET desactive = 1 WHERE nom = 'ferme'`)
	b.executer(t, `UPDATE utilisateurs SET totp = 'x' WHERE totp = ''`) // sans 2FA : un autre point (SPEC § 489)
	b.executer(t, `INSERT INTO passkeys(utilisateur_id, identifiant, cle_publique, algorithme, domaine, nom, cree_le, utilise_le) VALUES (`+id("cle")+`, x'01', x'01', -7, 'x', 'x', 1, ?)`, frais)
	b.executer(t, `INSERT INTO appareils_confiance(empreinte, utilisateur_id, generation, cree_le, vu_le, adresse, appareil) VALUES ('e', `+id("appareil")+`, 1, 1, ?, '', '')`, frais)
	b.executer(t, `INSERT INTO adresses_connues(utilisateur_id, adresse, vue_le) VALUES (`+id("adresse")+`, 'x', ?)`, frais)
	g := b.c.miradorOubliesCyber(ctx, m)
	if objets(g) != "jamais vieux" || g.Lignes[0].Raisons[0].Texte != "jamais connecté" || len(g.Lignes[1].Raisons) != 1 {
		t.Errorf("%+v", g.Lignes)
	}
	u, err := auth.LireUtilisateur(ctx, b.c.db, "vieux")
	if err != nil {
		t.Fatal(err)
	}
	if err := auth.NoterConnexion(ctx, b.c.db, u.ID, m); err != nil {
		t.Fatal(err)
	}
	if g := b.c.miradorOubliesCyber(ctx, m); objets(g) != "jamais" {
		t.Errorf("connecté : %s", objets(g))
	}
}

// Départ prévu : rappel sept jours avant, puis départ tout seul.
func TestDepartPrevu(t *testing.T) {
	b, c, boites, tour := bancBoites(t)
	*boites = `[{"username":"lea@example.org","active":1}]`
	tour()
	ctx := t.Context()
	var envois []string
	b.c.informer = func(_ context.Context, _, texte string) bool { envois = append(envois, texte); return true }
	envoyer := func(v url.Values) string {
		t.Helper()
		v.Set("csrf", b.csrf(c, pagePers))
		b.post(c, "/cybersecurity", v)
		_, x, _ := b.get(c, pagePers)
		return x
	}
	envoyer(url.Values{"action": {"personne-enregistrer"}, "nom": {"Léa"}, "boite": {"lea@example.org"}})
	id := b.c.lirePersonnes(ctx)[0].ID
	for _, faux := range []string{"demain", "2099-01-01", "2001-01-01", "2026-02-31"} {
		envoyer(url.Values{"action": {"personne-depart"}, "personne": {id}, "dernier": {faux}})
		if p := b.c.lirePersonnes(ctx)[0]; p.Prevu != "" || p.Depart != 0 {
			t.Fatalf("%s : %+v", faux, p)
		}
	}
	m := b.h.maintenant().In(fuseau.Load())
	dernier := time.Date(m.Year(), m.Month(), m.Day()+10, 0, 0, 0, 0, fuseau.Load())
	envoyer(url.Values{"action": {"personne-depart"}, "personne": {id}, "dernier": {dernier.Format(time.DateOnly)}})
	_, x, _ := b.get(c, pagePers+"&personne="+id)
	pageContient(t, x, []string{"dernier jour " + dernier.Format("02/01/2006"), "Annuler le départ"}, []string{"à fermer</span>", "Noter son départ"})
	_, x, _ = b.get(c, pagePers)
	pageContient(t, x, []string{"part le " + dernier.Format("02/01/2006")}, nil)
	// Modifier la fiche garde la date.
	envoyer(url.Values{"action": {"personne-enregistrer"}, "personne": {id}, "nom": {"Léa M."}, "boite": {"lea@example.org"}})
	if p := b.c.lirePersonnes(ctx)[0]; p.Prevu != dernier.Format(time.DateOnly) || p.Nom != "Léa M." {
		t.Fatalf("%+v", p)
	}
	rappel := func(t1 time.Time) int { return len(b.c.departsPrevusCyber(ctx, t1).Lignes) }
	if rappel(dernier.AddDate(0, 0, -7).Add(-time.Minute)) != 0 || rappel(dernier.AddDate(0, 0, -7)) != 1 || rappel(dernier.Add(23*time.Hour)) != 1 || rappel(dernier.AddDate(0, 0, 1)) != 0 {
		t.Error("fenêtre du rappel")
	}
	dire := func(t1 time.Time) int { // les deux heures : celle du tour et celle de la console
		b.h.avancer(t1.Sub(b.h.maintenant()))
		b.c.direDeparts(ctx, t1)
		return len(envois)
	}
	if n := dire(dernier.AddDate(0, 0, -8).Add(12 * time.Hour)); n != 0 {
		t.Fatalf("trop tôt : %q", envois)
	}
	if n := dire(dernier.AddDate(0, 0, -7).Add(7 * time.Hour)); n != 0 {
		t.Fatalf("avant l'heure réglée : %q", envois)
	}
	dire(dernier.AddDate(0, 0, -7).Add(9 * time.Hour))
	if n := dire(dernier.AddDate(0, 0, -6).Add(9 * time.Hour)); n != 1 || !strings.Contains(envois[0], "dernier jour le "+dernier.Format("02/01/2006")) || !strings.Contains(envois[0], ": 1.") {
		t.Fatalf("%q", envois)
	}
	dire(dernier.AddDate(0, 0, 1).Add(9 * time.Hour))
	if n := dire(dernier.AddDate(0, 0, 2).Add(9 * time.Hour)); n != 2 || !strings.Contains(envois[1], "dernier jour passé") || !strings.Contains(envois[1], "à fermer : 1") {
		t.Fatalf("%q", envois)
	}
	if p := b.c.lirePersonnes(ctx)[0]; p.Depart != dernier.AddDate(0, 0, 1).Unix() {
		t.Errorf("départ : %+v", p)
	}
	if l := groupeDe(b.c.lirePointsCyber(ctx, b.h.maintenant()), titreParti).Lignes; len(l) != 1 {
		t.Errorf("accès ouverts : %+v", l)
	}
}

// Le 1er du mois : un message, une fois.
func TestMessageRapport(t *testing.T) {
	b := nouveauBanc(t)
	b.premierAdmin("admin", mdpAdmin)
	ctx := t.Context()
	var envois []string
	b.c.informer = func(_ context.Context, _, texte string) bool { envois = append(envois, texte); return true }
	x := b.h.maintenant().In(fuseau.Load())
	premier := time.Date(x.Year(), x.Month()+1, 1, 9, 0, 0, 0, fuseau.Load())
	mois, avant := premier.AddDate(0, -1, 0).Format("2006-01"), premier.AddDate(0, -2, 0).Format("2006-01")
	b.c.direRapport(ctx, premier)
	if len(envois) != 0 {
		t.Fatalf("sans rapport : %q", envois)
	}
	b.executer(t, `INSERT INTO cyber_rapports(mois, ecrit_le, document) VALUES (?, 1, ?)`, avant, fmt.Sprintf(`{"mois":%q,"fini":true,"nb_regles":9,"ouverts":4}`, avant))
	b.executer(t, `INSERT INTO cyber_rapports(mois, ecrit_le, document) VALUES (?, 1, ?)`, mois,
		fmt.Sprintf(`{"mois":%q,"fini":true,"nb_regles":3,"ouverts":2,"jours":{"%[1]s-05":{"ssh":1500,"flux":0}}}`, mois))
	b.c.direRapport(ctx, premier.Add(-2*time.Hour)) // 7 h : pas encore
	b.c.direRapport(ctx, premier.AddDate(0, 0, 4))  // trop tard
	if len(envois) != 0 {
		t.Fatalf("pas le moment : %q", envois)
	}
	b.c.direRapport(ctx, premier)
	b.c.direRapport(ctx, premier.Add(time.Hour))
	if len(envois) != 1 || !strings.Contains(envois[0], "Points réglés : 3 (") || !strings.Contains(envois[0], ": 9)") || !strings.Contains(envois[0], "Connexions SSH ratées : 1") || strings.Contains(envois[0], "Paquets") {
		t.Fatalf("%q", envois)
	}
	b.executer(t, `DELETE FROM reglages WHERE cle = ?`, cleRapportDit)
	r := b.c.lireResume(ctx)
	r.SansMois = true
	if err := b.c.ecrireResume(ctx, r, "test", "", premier); err != nil {
		t.Fatal(err)
	}
	b.c.direRapport(ctx, premier)
	if len(envois) != 1 {
		t.Error("réglage coupé, et envoyé")
	}
}

// SPEC § 619 : une attaque sans exemple gardé n'affiche pas de point à la fin.
func TestTexteChronoSansExemple(t *testing.T) {
	for detail, veut := range map[string]string{"": "autres attaques", "sql": "injection SQL", "sql · /a?id=": "injection SQL · /a?id=", " · /b": "autres · /b"} {
		if v := texteChrono(i18n.FR, cyber.Evenement{Type: cyber.WebAttaque, Detail: detail}); v != veut {
			t.Errorf("%q : %q, attendu %q", detail, v, veut)
		}
	}
}
