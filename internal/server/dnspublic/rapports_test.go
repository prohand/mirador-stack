// SPDX-License-Identifier: GPL-3.0-or-later

package dnspublic

import (
	"slices"
	"testing"
)

// Demandes de rapports (SPEC § 473) : la ligne proposée garde tout ce qui est
// déjà écrit, et rien n'est proposé quand la ligne lue n'est pas sûre.
func TestDemanderRapports(t *testing.T) {
	const boite = "Rapports@example.org"
	p := func(d string) Point { return Point{Etat: OK, Texte: "x", Detail: d} }
	sans := Point{Texte: dmarcAbsent}
	for _, x := range []struct {
		cas, nom   string
		d          Domaine
		dmarc, tls string
		lignes     []string
	}{
		{"déjà là", "example.org", Domaine{DMARC: p("v=DMARC1;p=reject;RUA = mailto:a@x.fr, mailto:RAPPORTS@example.org!10m")}, RapportsIci, "", nil},
		{"pas demandés", "example.org", Domaine{DMARC: p("v=DMARC1; p=reject;")}, RapportsNon, "", []string{"_dmarc.example.org|v=DMARC1; p=reject; rua=mailto:rapports@example.org"}},
		{"ailleurs", "example.org", Domaine{DMARC: p("v=DMARC1; rua=mailto:a@x.fr!5m; p=none")}, RapportsAilleurs, "", []string{"_dmarc.example.org|v=DMARC1; rua=mailto:a@x.fr!5m,mailto:rapports@example.org; p=none"}},
		{"absent, autre domaine", "exemple.fr", Domaine{DMARC: sans, Recoit: true, TLSRPT: Point{Texte: facultatif.Texte, Vu: 5}}, RapportsNon, RapportsNon,
			[]string{"_dmarc.exemple.fr|v=DMARC1; p=none; rua=mailto:rapports@example.org", "exemple.fr._report._dmarc.example.org|v=DMARC1", "_smtp._tls.exemple.fr|v=TLSRPTv1; rua=mailto:rapports@example.org"}},
		{"accord manquant", "exemple.fr", Domaine{DMARC: p("v=DMARC1; p=none; rua=mailto:rapports@example.org"), SansAccord: []string{"example.org"}}, RapportsSansAccord, "", []string{"exemple.fr._report._dmarc.example.org|v=DMARC1"}},
		{"accord donné", "exemple.fr", Domaine{DMARC: p("v=DMARC1; p=none; rua=mailto:rapports@example.org")}, RapportsIci, "", nil},
		{"coupée", "example.org", Domaine{DMARC: p("v=DMARC1; p=none; rua=mailto:a@x.fr…")}, RapportsInconnu, "", nil},
		{"deux fois", "example.org", Domaine{DMARC: p("v=DMARC1; p=none | v=DMARC1; p=reject")}, RapportsInconnu, "", nil},
		{"DNS muet", "example.org", Domaine{Recoit: true, DMARC: Point{Texte: pasDeReponse}, TLSRPT: Point{Texte: pasDeReponse}}, RapportsInconnu, RapportsInconnu, nil},
		{"sous-domaine", "mail.example.org", Domaine{DMARC: p("v=DMARC1; p=none"), Recoit: true, TLSRPT: p("v=TLSRPTv1; rua=https://x.fr/r")}, "", RapportsAilleurs, []string{"_smtp._tls.mail.example.org|v=TLSRPTv1; rua=https://x.fr/r,mailto:rapports@example.org"}},
	} {
		r := x.d.DemanderRapports(x.nom, boite)
		var l []string
		for _, y := range r.Lignes {
			l = append(l, y.Nom+"|"+y.Valeur)
		}
		if r.DMARC != x.dmarc || r.TLS != x.tls || !slices.Equal(l, x.lignes) {
			t.Errorf("%s : %q %q %q", x.cas, r.DMARC, r.TLS, l)
		}
	}
	// Compte qui n'est pas une adresse, ou à coder : aucune ligne.
	for _, b := range []string{"rapports", "a,b@example.org", "a@b", ""} {
		if r := (Domaine{DMARC: sans, Recoit: true, TLSRPT: facultatif}).DemanderRapports("example.org", b); len(r.Lignes) != 0 {
			t.Errorf("%q : %v", b, r.Lignes)
		}
	}
}

func TestSansAccord(t *testing.T) {
	f := &fauxDNS{noms: map[string][]string{
		"txt:example.org._report._dmarc.oui.example.net": {"v=DMARC1"},
		"txt:example.org._report._dmarc.faux.example.fr": {"autre chose"},
	}}
	s := &Suivi{DNS: f}
	p := Point{valeur: "v=DMARC1; rua=mailto:a@example.org,mailto:b@m.example.org,mailto:c@oui.example.net,mailto:d@faux.example.fr,mailto:e@non.example.com,https://x.example.com"}
	if l := s.sansAccord(t.Context(), "example.org", p); !slices.Equal(l, []string{"faux.example.fr", "non.example.com"}) {
		t.Errorf("%v", l)
	}
	if l := s.sansAccord(t.Context(), "mail.example.org", p); l != nil {
		t.Errorf("sous-domaine : %v", l)
	}
}
