// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/dnspublic"
	"mirador-stack/internal/server/transparence"
)

const (
	cleLea     = "SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	cleAutre   = "SHA256:BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB"
	pagePers   = "/cybersecurity?vue=personnes"
	titreParti = "Accès encore ouverts d'une personne partie"
)

// Départ d'une personne (SPEC § 404) : ce qui reste ouvert est listé, signalé,
// et part tout seul une fois fermé ; une machine muette n'est jamais « fermée ».
func TestPersonnes(t *testing.T) {
	b, serie := bancMesures(t, "web1", "web2", "web3", "muette")
	m := b.h.maintenant()
	b.c.opt.Debut = m.Add(-48 * time.Hour)
	b.executer(t, `UPDATE machines SET vu_le = iif(nom = 'muette', 1, ?), battement_le = 0`, m.Unix())
	compte := func(machine, nom, etat string) {
		serie(1, "__name__", "mirador_compte_local_info", "instance", machine, "compte", nom, "etat", etat)
	}
	cle := func(machine, nom, emp string) {
		serie(1, "__name__", "mirador_cle_ssh_info", "instance", machine, "compte", nom, "genre", "ed25519", "taille", "256", "empreinte", emp)
	}
	serie(1, "__name__", "mirador_cles_ssh_lues", "instance", "web1")
	serie(1, "__name__", "mirador_cles_ssh_lues", "instance", "web2")
	compte("web1", "root", "ouvert")
	compte("web1", "lea", "ouvert")
	compte("web2", "lea", "bloque")
	compte("web1", "paul", "ouvert")
	cle("web1", "lea", cleLea)
	cle("web1", "root", cleLea)
	cle("web2", "lea", cleLea) // compte bloqué : la clé n'ouvre plus rien
	cle("web1", "root", cleAutre)
	serie(5, "__name__", "mirador_compte_admin_connexion_timestamp_seconds", "instance", "web1", "compte", "lea")
	serie(1, "__name__", "mirador_cles_ssh_ailleurs", "instance", "web2", "motif", "commande")
	b.executer(t, `INSERT INTO ssh_habitudes(machine, compte, jour, heures) VALUES ('web1', 'lea', 20261120, 1)`)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	b.executer(t, `INSERT INTO utilisateurs(nom, role, mot_de_passe, cree_le) VALUES ('lea.m', 'lecture', 'x', 0)`)
	envoyer := func(v url.Values) {
		t.Helper()
		v.Set("csrf", b.csrf(c, pagePers))
		b.post(c, "/cybersecurity", v)
	}
	_, corps, _ := b.get(c, pagePers)
	pageContient(t, corps, []string{"Ajouter une personne", `value="lea"`, `value="paul"`, cleLea, `value="lea.m"`, "web2", "AuthorizedKeysCommand"}, []string{`name="compte" value="root"`})

	envoyer(url.Values{"action": {"personne-enregistrer"}, "nom": {"Léa <b>"}, "compte": {"lea"}, "cle": {cleLea}, "mirador": {"lea.m"}})
	l := b.c.lirePersonnes(t.Context())
	if len(l) != 1 || l[0].Nom != "Léa <b>" || len(l[0].ID) != 12 {
		t.Fatalf("%+v", l)
	}
	id := l[0].ID
	une := func() lignePersonne {
		t.Helper()
		v := b.c.vuePersonnes(t.Context(), id, b.h.maintenant())
		if v.Une == nil {
			t.Fatal("personne absente")
		}
		return *v.Une
	}
	x := une()
	var acces []string
	for _, a := range x.Acces {
		acces = append(acces, fmt.Sprintf("%s/%s elle=%v bloque=%v admin=%v cles=%d %s", a.Machine, a.Compte, a.Compte1, a.Bloque, a.Admin, len(a.Cles), a.Derniere))
	}
	if got, voulu := strings.Join(acces, "\n"), "web1/lea elle=true bloque=false admin=true cles=1 20/11/2026\nweb1/root elle=false bloque=false admin=false cles=1 \nweb2/lea elle=true bloque=true admin=false cles=1 "; got != voulu {
		t.Errorf("accès :\n%s", got)
	}
	if x.Ouverts != 3 || x.Partagees != 1 { // lea et root sur web1, mirador
		t.Errorf("%+v", x)
	}
	// Présente : rien à traiter.
	if g := groupeDe(b.c.lirePointsCyber(t.Context(), m), titreParti); len(g.Lignes) != 0 {
		t.Errorf("%+v", g)
	}
	_, corps, _ = b.get(c, pagePers+"&personne="+id)
	pageContient(t, corps, []string{"Léa &lt;b&gt;", "Noter son départ", "partagé"}, []string{"usermod", "Léa <b>"})

	envoyer(url.Values{"action": {"personne-depart"}, "personne": {id}})
	_, corps, _ = b.get(c, pagePers+"&personne="+id)
	pageContient(t, corps, []string{"3 à fermer", "sudo usermod -L -e 1 lea", "sudo ssh-keygen -lf ~root/.ssh/authorized_keys", "Annuler le départ"}, nil)
	g := groupeDe(b.c.lirePointsCyber(t.Context(), m), titreParti)
	if len(g.Lignes) != 3 {
		t.Fatalf("%+v", g)
	}
	// Machine muette (muette) ou assistant arrêté (web3) : toujours ouvert. Sur
	// web2, lue et sans ce compte : fermé.
	for _, x := range []string{"muette", "web2", "web3"} {
		b.executer(t, `INSERT INTO cyber_points(machine, cle, gravite, titre, premiere, derniere) VALUES (?, ?, 'erreur', 'x', 1, 1)`, x, "parti|"+id+"|bob")
	}
	var pas []string
	for _, a := range une().Acces {
		if a.NonVerifie {
			pas = append(pas, a.Machine)
		}
	}
	if x := une(); x.Ouverts != 5 || strings.Join(pas, " ") != "muette web3" {
		t.Errorf("pas revérifiés : %v ; %+v", pas, x.Acces)
	}
	if v := b.c.vuePersonnes(t.Context(), id, m); len(v.Muettes) != 1 || strings.Join(v.PasVus, " ") != "web3" {
		t.Errorf("pas vus : %v ; muettes : %v", v.PasVus, v.Muettes)
	}
	// Retour : les points partent sans être « réglés ».
	envoyer(url.Values{"action": {"personne-retour"}, "personne": {id}})
	if ls, _ := lirePointsSuivis(t.Context(), b.c, `WHERE cle LIKE 'parti|%'`); len(ls) != 0 {
		t.Errorf("%+v", ls)
	}
	// Refus.
	for _, v := range []url.Values{
		{"action": {"personne-enregistrer"}, "nom": {""}},
		{"action": {"personne-enregistrer"}, "nom": {"x"}, "compte": {"root"}},
		{"action": {"personne-enregistrer"}, "nom": {"x"}, "cle": {"SHA256:court"}},
		{"action": {"personne-enregistrer"}, "nom": {"x"}, "personne": {"inconnue"}},
		{"action": {"personne-depart"}, "personne": {"inconnue"}},
		{"action": {"personne-autre"}, "personne": {id}},
	} {
		envoyer(v)
	}
	if l := b.c.lirePersonnes(t.Context()); len(l) != 1 || l[0].Depart != 0 {
		t.Errorf("%+v", l)
	}
	envoyer(url.Values{"action": {"personne-retirer"}, "personne": {id}})
	if l := b.c.lirePersonnes(t.Context()); len(l) != 0 {
		t.Errorf("%+v", l)
	}
}

func TestCommandesPersonne(t *testing.T) {
	for _, x := range []struct{ compte, ferme, cle string }{
		{"lea", "sudo usermod -L -e 1 lea", "sudo ssh-keygen -lf ~lea/.ssh/authorized_keys"},
		{"x; rm -rf /", "", ""}, {"$(id)", "", ""}, {"*", "", ""}, {"-x", "", ""},
	} {
		a := accesPersonne{Compte: x.compte, Compte1: true, Cles: []string{"k"}}
		if a.Commande() != x.ferme || a.CommandeCle() != x.cle {
			t.Errorf("%q : %q / %q", x.compte, a.Commande(), a.CommandeCle())
		}
	}
}

// Rapport du mois (SPEC § 405) : le mois fini est écrit une fois.
func TestRapportMois(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "web1")
	j := func(mois time.Month, jour, h int) time.Time {
		return time.Date(2026, mois, jour, h, 0, 0, 0, fuseau.Load())
	}
	point := func(cle, gravite string, premiere, regle time.Time, auMoins, accepte bool) {
		var r int64
		if !regle.IsZero() {
			r = regle.Unix()
		}
		b.executer(t, `INSERT INTO cyber_points(machine, cle, gravite, titre, objet, premiere, derniere, regle_le, au_moins, accepte) VALUES ('web1', ?, ?, ?, '', ?, ?, ?, ?, ?)`,
			cle, gravite, "Point "+cle, premiere.Unix(), premiere.Unix(), r, auMoins, accepte)
	}
	var jamais time.Time
	point("regle", "erreur", j(11, 2, 0), j(11, 5, 0), false, false)
	point("regle-apres", "attention", j(11, 20, 0), j(12, 1, 1), false, false) // ouvert à la fin de novembre
	point("vieux", "attention", j(9, 1, 0), jamais, true, false)
	point("accepte", "attention", j(9, 1, 0), jamais, true, true)
	point("avant", "attention", j(9, 1, 0), j(10, 3, 0), false, false)
	point("info", "info", j(11, 1, 0), jamais, false, false)
	point("neuf", "erreur", j(12, 1, 1), jamais, false, false)
	b.executer(t, `INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, ?, 0, 't')`, clePointsDepuis, j(9, 1, 0).Unix())
	b.executer(t, `INSERT INTO changements(machine, le, type, detail) VALUES ('web1', ?, 'droits', 'x'), ('web1', ?, 'droits', 'y')`, j(11, 9, 0).Unix(), j(12, 1, 0).Unix())
	b.executer(t, `INSERT INTO cyber_rapports(mois, ecrit_le, document) VALUES ('2026-11', ?, '{"mois":"2026-11","jours":{"2026-11-03":{"ssh":120,"flux":4000}}}'), ('2024-01', 0, '{}')`, j(11, 30, 23).Unix())
	t0 := j(12, 1, 2)
	if err := b.c.figerRapport(t.Context(), t0); err != nil {
		t.Fatal(err)
	}
	r, _, err := b.c.lireRapport(t.Context(), "2026-11")
	if err != nil || !r.Fini || r.NbRegles != 1 || r.ReglesGrav != 1 || r.Delai != int64((3*unJour).Seconds()) || r.Apparus != 2 || r.Ouverts != 2 || r.Graves != 0 ||
		r.NbVieux != 1 || r.Vieux[0].Titre != "Point vieux" || r.Acceptes != 1 || r.Changements != 1 || r.Depuis != 0 || r.Jours["2026-11-03"].SSH != 120 {
		t.Fatalf("%+v (%v)", r, err)
	}
	// Plus rien ne le change.
	b.executer(t, `DELETE FROM cyber_points`)
	if err := b.c.figerRapport(t.Context(), t0.Add(3*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if x, _, _ := b.c.lireRapport(t.Context(), "2026-11"); x.NbRegles != 1 {
		t.Errorf("rapport fini changé : %+v", x)
	}
	n := 0
	_ = b.c.db.QueryRow(`SELECT count(*) FROM cyber_rapports WHERE mois = '2024-01'`).Scan(&n)
	if n != 0 {
		t.Error("vieux rapport gardé")
	}
	b.h.avancer(t0.Add(3 * time.Hour).Sub(b.h.maintenant()))
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(c, "/cybersecurity?vue=rapport&mois=2026-11")
	pageContient(t, corps, []string{"novembre 2026", "Mois fini", "Point vieux", "Point regle", "120", "90 j au moins", "data-imprimer"}, []string{"Point neuf"})
	for _, m := range []string{"", "2020-01", "../x", "2026-13"} {
		if code, corps, _ := b.get(c, "/cybersecurity?vue=rapport&mois="+url.QueryEscape(m)); code != 200 || !strings.Contains(corps, "Rapport de sécurité") {
			t.Errorf("%q : %d", m, code)
		}
	}
}

// Rien suivi le mois d'avant : pas de rapport vide.
func TestRapportPremierMois(t *testing.T) {
	b := nouveauBanc(t)
	t0 := b.h.maintenant()
	b.executer(t, `INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, ?, 0, 't')`, clePointsDepuis, t0.Unix())
	if err := b.c.figerRapport(t.Context(), t0); err != nil {
		t.Fatal(err)
	}
	n := 0
	_ = b.c.db.QueryRow(`SELECT count(*) FROM cyber_rapports`).Scan(&n)
	if n != 1 {
		t.Errorf("%d rapports, un seul attendu (mois en cours)", n)
	}
}

// CAA (SPEC § 403) : ligne proposée, autorité oubliée, sous-domaine.
func TestPageCAA(t *testing.T) {
	b := nouveauBanc(t)
	m := b.h.maintenant()
	b.c.opt.DNSPublic = &dnspublic.Suivi{DB: b.c.db, Journal: b.c.journal}
	b.c.opt.Certificats = &transparence.Suivi{DB: b.c.db, Journal: b.c.journal}
	b.executer(t, `INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES ('dns_public.domaines', '["example.org","www.example.org","example.net","example.com"]', 0, 't'), ('dns_public.resultats', ?, 0, 't'), ('transparence.resultats', ?, 0, 't')`,
		fmt.Sprintf(`{"le":%[1]d,"domaines":{"example.org":{"caa":{"texte":"absent : toutes les autorités peuvent","vu":%[1]d}},"www.example.org":{"caa":{"texte":"absent : toutes les autorités peuvent","vu":%[1]d}},
			"example.net":{"caa":{"etat":"ok","texte":"autorités limitées","detail":"letsencrypt.org","vu":%[1]d}},"example.com":{"caa":{"texte":"pas de réponse du DNS"}}}}`, m.Unix()),
		`{"example.org":{"appris":1,"autorites":["Let's Encrypt","Autorité X"]},"example.net":{"appris":1,"autorites":["Let's Encrypt","Google Trust Services"]}}`)
	b.reglerInterface(t, `{"certificats":true}`)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(c, cheminDomaines)
	pageContient(t, corps, []string{"Limiter qui peut créer un certificat (CAA)", ">0 issue &#34;letsencrypt.org&#34;</code>", "mais pas permise (CAA)", "Google Trust Services"}, []string{"<code>www.example.org</code>", "<code>example.net</code>"})
	_, corps, _ = b.get(c, "/domains/example.org")
	pageContient(t, corps, []string{"example.org. CAA 0 issue &#34;letsencrypt.org&#34;"}, []string{"www.example.org. CAA", "Google Trust Services"})
	_, corps, _ = b.get(c, "/domains/example.net")
	pageContient(t, corps, []string{"mais pas permise", "Google Trust Services"}, []string{"example.net. CAA"})
	var l []string
	for _, x := range groupeDe(b.c.lirePointsCyber(t.Context(), m), "Domaines sans CAA").Lignes {
		l = append(l, x.Objet)
	}
	if strings.Join(l, " ") != "example.org" {
		t.Errorf("%v", l)
	}
}
