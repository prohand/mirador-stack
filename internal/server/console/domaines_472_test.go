// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"fmt"
	"net/url"
	"strings"
	"testing"

	"mirador-stack/internal/server/dnspublic"
	"mirador-stack/internal/server/domaines"
	"mirador-stack/internal/server/rapportsmail"
)

// Domaines (SPEC § 472) : date d'expiration à la main, « C'est voulu » sur la
// page, export et import.
func TestDomaines472(t *testing.T) {
	b := nouveauBanc(t)
	b.c.opt.DNSPublic = &dnspublic.Suivi{DB: b.c.db, Journal: b.c.journal}
	m := b.h.maintenant()
	h := m.Unix() - 3600
	b.executer(t, `INSERT INTO domaines(nom, sous, expire, verifie_le, erreur) VALUES ('example.org', '', 0, ?1, 'pas de RDAP pour .eu'), ('example.net', '', ?2, ?1, '')`, h, m.Add(300*unJour).Unix())
	b.executer(t, `INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES ('dns_public.domaines', '["example.org"]', 0, 't'), ('dns_public.resultats', ?, 0, 't')`,
		fmt.Sprintf(`{"edition":6,"le":%d,"domaines":{"example.org":{"spf":{"etat":"erreur","texte":"faute SPF"},"dkim":{"etat":"ok","texte":"x"},"dmarc":{"etat":"attention","texte":"faute DMARC"}}}}`, h))
	c, _ := b.premierAdmin("admin", mdpAdmin)
	page := func(u string) string { t.Helper(); _, x, _ := b.get(c, u); return x }
	poster := func(u string, v url.Values) {
		t.Helper()
		v.Set("csrf", b.csrf(c, cheminDomaines))
		b.post(c, u, v)
	}
	// Date inconnue : dite une fois en conseil, champ ouvert dans la fiche.
	pageContient(t, page("/domains/example.org"), []string{"Écrire la date d'expiration", `name="domaine_expire"`, "pas de RDAP"}, nil)
	pageContient(t, page("/domains/example.net"), nil, []string{"Écrire la date d'expiration", `name="domaine_expire"`})
	poster("/domains/example.org", url.Values{"domaine_expire": {"n'importe quoi"}})
	poster("/domains/example.org", url.Values{"domaine_expire": {m.Add(10 * unJour).Format("2006-01-02")}, "domaine_note": {"facture"}})
	fiche := page("/domains/example.org")
	pageContient(t, fiche, []string{"Renouveler le domaine", "date de vos notes", m.Add(10 * unJour).Format("02/01/2006"), "la changer une fois le domaine renouvelé"}, []string{"Écrire la date d'expiration", "pas de RDAP"})
	if l := b.c.ligneDomaines(t.Context(), m); l.Etat != "ok" {
		t.Errorf("santé : %+v", l)
	}

	// Un seul point voulu : l'autre reste, ici et dans Cybersécurité.
	accepter := func(cle, domaine string) {
		t.Helper()
		if !strings.Contains(page(cheminDomaines), `value="`+cle+`"`) {
			t.Errorf("%s : pas de bouton", cle)
		}
		poster("/cybersecurity", url.Values{"action": {"accepter"}, "cle": {cle}, "texte": {"SPF"}, "retour": {"domaines"}, "domaine": {domaine}})
	}
	accepter("mail!|example.org|SPF", "example.org")
	pageContient(t, page("/domains/example.org"), []string{"faute DMARC", "Point accepté"}, []string{`value="mail!|example.org|SPF"`})
	pageContient(t, page("/cybersecurity?sujet=domaines"), []string{`value="mail|example.org|DMARC"`, "Domaines faciles à imiter par mail"}, []string{"protection d'un domaine cassée"})
	accepter("mail|example.org|DMARC", "")
	pageContient(t, page(cheminDomaines), nil, []string{`value="mail|example.org|DMARC"`})
	pts := b.c.lirePointsCyber(t.Context(), m)
	n := 0
	for _, x := range pts.masques {
		if x.ligne.Objet == "example.org" {
			n++
		}
	}
	if pts.NbPoints != 0 || n != 1 {
		t.Errorf("points %d, acceptés %d", pts.NbPoints, n)
	}
	// Le retour ne mène nulle part ailleurs.
	b.executer(t, `DELETE FROM reglages WHERE cle = 'cyber.acceptes'`)
	_, _, r := b.post(c, "/cybersecurity", url.Values{"csrf": {b.csrf(c, cheminDomaines)}, "action": {"accepter"}, "cle": {"x"}, "texte": {"x"}, "retour": {"domaines"}, "domaine": {"https://ailleurs.example/"}})
	if l := r.Get("Location"); !strings.HasPrefix(l, cheminDomaines) {
		t.Errorf("retour vers %q", l)
	}
	lea := b.connecterLecture(t)
	_, x, _ := b.get(lea, cheminDomaines)
	pageContient(t, x, []string{"faute DMARC"}, []string{`value="accepter"`})

	// Export, tout effacé, import : la même chose ; deux fois : « déjà là ».
	_, yaml, _ := b.get(c, "/settings/export.yaml")
	b.executer(t, `DELETE FROM domaines_notes`)
	b.executer(t, `UPDATE reglages SET valeur = '["example.com"]' WHERE cle = 'dns_public.domaines'`)
	champs := url.Values{"csrf": {b.csrf(c, "/settings/export")}, "parties": {"domaines"}}
	importer := func(y string) string {
		t.Helper()
		_, x := b.postFichier(c, "/settings/import", champs, y)
		return x
	}
	importer(yaml)
	l, _ := dnspublic.LireDomaines(t.Context(), b.c.db)
	notes, _ := domaines.ListerNotes(t.Context(), b.c.db)
	if strings.Join(l, " ") != "example.com example.org" || notes["example.org"].Note != "facture" || notes["example.org"].Expire == "" {
		t.Errorf("import : %v %+v", l, notes)
	}
	if x := importer(yaml); strings.Count(x, "déjà là") != 2 {
		t.Errorf("deuxième import : %s", x)
	}
	if x := importer(strings.ReplaceAll(yaml, "domaine: example.org", "domaine: nas.lan")); !strings.Contains(x, "ÉCHEC") {
		t.Error("nom interne accepté")
	}
	// Export d'avant : sans la partie, rien ne change.
	i, j := strings.Index(yaml, "\ndomaines:"), strings.Index(yaml, "\nexporte_le:")
	if i < 0 || j < i {
		t.Fatal(yaml)
	}
	importer(yaml[:i] + yaml[j:])
	if l, _ := dnspublic.LireDomaines(t.Context(), b.c.db); len(l) != 2 {
		t.Errorf("vieil export : %v", l)
	}
}

// Onglet Rapports, boîte réglée (SPEC § 473) : ce que chaque domaine demande.
func TestDemandesRapports(t *testing.T) {
	b := nouveauBanc(t)
	b.c.opt.DNSPublic = &dnspublic.Suivi{DB: b.c.db, Journal: b.c.journal}
	b.executer(t, `INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES ('dns_public.domaines', '["example.org","example.net","example.com","exemple.fr"]', 0, 't'), ('dns_public.resultats', ?, 0, 't')`,
		fmt.Sprintf(`{"edition":6,"le":%d,"domaines":{"example.org":{"dmarc":{"etat":"ok","texte":"x","detail":"v=DMARC1; p=reject; rua=mailto:r@example.org"}},"example.net":{"dmarc":{"etat":"ok","texte":"x","detail":"v=DMARC1; p=reject"}},"example.com":{"dmarc":{"etat":"ok","texte":"x","detail":"v=DMARC1; p=reject"}}}}`, b.h.maintenant().Unix()))
	d := rapportsMail{R: rapportsmail.Reglage{Compte: "r@example.org"}, Regle: true}
	b.c.demandesRapports(t.Context(), &d, []rapportsmail.Bilan{{Domaine: "example.com", Rapports: 3}})
	if strings.Join(d.DemandesOK, " ") != "example.com example.org" || len(d.Demandes) != 2 {
		t.Fatalf("%v %+v", d.DemandesOK, d.Demandes)
	}
	if x := d.Demandes[0]; x.Nom != "example.net" || x.DMARC != dnspublic.RapportsNon || len(x.Lignes) != 2 {
		t.Errorf("%+v", x)
	}
	if x := d.Demandes[1]; x.Nom != "exemple.fr" || x.DMARC != dnspublic.RapportsInconnu || len(x.Lignes) != 0 {
		t.Errorf("%+v", x)
	}
}
