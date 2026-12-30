// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"bytes"
	"fmt"
	"html"
	"html/template"
	"net/netip"
	"regexp"
	"strings"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/flotte"
)

// Une adresse IP publique affichée mène à sa fiche (SPEC § 562).
//
// Dans les gabarits :
//   - {{avecFiches .Resume}} : le texte, ses adresses publiques en liens ;
//   - {{ficheDe .Texte}} : quand le texte est déjà un lien vers autre chose,
//     une petite icône à côté, vers la fiche de la première adresse.
//
// La fiche est réservée aux administrateurs : pour les autres comptes,
// executer retire ces liens (sansFiches). Aucune condition à écrire dans les
// gabarits. Un oubli de « Admin » donne du texte, jamais un lien refusé.

// classeFiche : marque de ces liens, cherchée par sansFiches. Un texte venu
// d'ailleurs est échappé : il ne peut pas l'imiter.
const classeFiche = `<a class="fiche-ip`

// reAdresse : IPv4, ou suite qui ressemble à une IPv6 (vérifiée ensuite :
// « 11:21:47 » n'en est pas une).
var reAdresse = regexp.MustCompile(`[0-9]{1,3}(?:\.[0-9]{1,3}){3}|[0-9A-Fa-f]{0,4}(?::[0-9A-Fa-f]{0,4}){2,8}`)

// ipv6Internet : les seules IPv6 joignables d'Internet.
var ipv6Internet = netip.MustParsePrefix("2000::/3")

// ipPublique : cette adresse vient-elle d'Internet ? Sa fiche dit alors
// quelque chose. Les adresses d'exemple (203.0.113.0/24…) comptent comme
// publiques : la démonstration s'en sert.
func ipPublique(a netip.Addr) bool {
	if a.Is6() && !a.Is4In6() {
		return ipv6Internet.Contains(a)
	}
	b := a.Unmap().As4()
	return !flotte.AdresseLocale(a) && b[0] != 0 && b[0] < 224 // 224 et plus : multicast, réservées
}

// adressesDans : place (début, fin) et valeur de chaque adresse publique d'un
// texte. Une plage (« /24 ») n'a pas de fiche ; un numéro de version collé à
// un mot ou à un tiret (« v1.2.3.4 », « 9.18.1.2-1ubuntu ») n'est pas une adresse.
func adressesDans(s string, faire func(debut, fin int, a netip.Addr)) {
	// L'expression ne sert que sur les suites de chiffres, de « . » et de « : »
	// assez longues : sur une ligne de log, cinq fois moins de calcul.
	for i := 0; i < len(s); i++ {
		depart, points, deux := i, 0, 0
		for ; i < len(s) && dansAdresse(s[i]); i++ {
			switch s[i] {
			case '.':
				points++
			case ':':
				deux++
			}
		}
		if points >= 3 || deux >= 2 {
			adressesDansSuite(s, depart, i, faire)
		}
	}
}

// dansAdresse : signe permis dans une adresse IP.
func dansAdresse(c byte) bool {
	return c >= '0' && c <= '9' || c == '.' || c == ':' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
}

func adressesDansSuite(s string, depart, arrivee int, faire func(debut, fin int, a netip.Addr)) {
	for _, m := range reAdresse.FindAllStringIndex(s[depart:arrivee], -1) {
		debut, fin := depart+m[0], depart+m[1]
		// « 2001:db8::1: refusé » : le dernier « : » est de la phrase.
		if x := s[debut:fin]; strings.Count(x, ":") > 1 && strings.HasSuffix(x, ":") && !strings.HasSuffix(x, "::") {
			fin--
		}
		a, err := netip.ParseAddr(s[debut:fin])
		if err != nil || !ipPublique(a) || !bordsAdresse(s, debut, fin) {
			continue
		}
		faire(debut, fin, a)
	}
}

// bordsAdresse : ce qui touche l'adresse la laisse-t-il entière ?
func bordsAdresse(s string, debut, fin int) bool {
	mot := func(i int) bool {
		if i < 0 || i >= len(s) {
			return false
		}
		c := s[i]
		return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
	}
	if mot(debut-1) || debut > 0 && strings.IndexByte(".-", s[debut-1]) >= 0 && mot(debut-2) {
		return false
	}
	if mot(fin) {
		return false
	}
	return !(fin < len(s) && strings.IndexByte("./-", s[fin]) >= 0 && mot(fin+1))
}

// premiereAdresse : première adresse publique d'un texte ; vide s'il n'y en a pas.
func premiereAdresse(s string) string {
	ip := ""
	adressesDans(s, func(_, _ int, a netip.Addr) {
		if ip == "" {
			ip = a.String()
		}
	})
	return ip
}

// ipPubliqueTexte : ce texte est-il, en entier, une adresse publique ?
func ipPubliqueTexte(s string) bool {
	a, err := netip.ParseAddr(s)
	return err == nil && ipPublique(a)
}

// lienFiche : adresse de la fiche ; vide si ce texte n'a pas d'adresse
// publique, ou si ce compte ne peut pas l'ouvrir (vues en direct : le script
// reçoit le lien tout fait).
func lienFiche(admin bool, ip string) string {
	if !admin {
		return ""
	}
	if ip = premiereAdresse(ip); ip == "" {
		return ""
	}
	return lienAdresse(ip, "")
}

// avecFiches : texte échappé, chaque adresse publique en lien vers sa fiche.
// v : texte simple, ou texte déjà échappé par {{t}} et {{tf}} (laissé tel
// quel s'il contient des balises).
func avecFiches(v any) template.HTML {
	var s string
	switch x := v.(type) {
	case nil:
		return ""
	case template.HTML:
		if strings.Contains(string(x), "<") {
			return x
		}
		s = string(x)
	case string:
		s = html.EscapeString(x)
	default:
		s = html.EscapeString(fmt.Sprint(x))
	}
	var b strings.Builder
	suite := 0
	adressesDans(s, func(debut, fin int, a netip.Addr) {
		b.WriteString(s[suite:debut])
		b.WriteString(classeFiche + `" href="` + html.EscapeString(lienAdresse(a.String(), "")) + `">` + s[debut:fin] + `</a>`)
		suite = fin
	})
	if suite == 0 {
		return template.HTML(s) // #nosec G203 -- échappé ci-dessus
	}
	b.WriteString(s[suite:])
	return template.HTML(b.String()) // #nosec G203 -- texte échappé, adresses vérifiées par netip
}

// coupeOuFiche : adresse d'une sonde ou d'un site. Les points de coupure de
// coupeURL couperaient une adresse IP en morceaux : elle est écrite entière.
func coupeOuFiche(s string) template.HTML {
	if premiereAdresse(s) == "" {
		return coupeURL(s)
	}
	return avecFiches(s)
}

// ficheDe : icône vers la fiche de la première adresse publique du texte, à
// mettre après un lien qui mène ailleurs ; rien s'il n'y en a pas.
func ficheDe(l i18n.Langue, v any) template.HTML {
	premiere := premiereAdresse(fmt.Sprint(v))
	if premiere == "" {
		return ""
	}
	nom := html.EscapeString(i18n.Tf(l, "Fiche de l'adresse %s", premiere))
	return template.HTML(classeFiche + ` fiche-icone" href="` + html.EscapeString(lienAdresse(premiere, "")) + `" title="` + nom + `" aria-label="` + nom + // #nosec G203 -- adresse vérifiée par netip, le reste vient du code
		`"><svg class="icone" aria-hidden="true"><use href="#i-cible"></use></svg></a>`)
}

// sansFiches : la page d'un compte qui ne peut pas ouvrir la fiche. Le lien
// redevient du texte, l'icône disparaît. Coût : une recherche dans la page.
func sansFiches(page []byte) []byte {
	marque, fin := []byte(classeFiche), []byte("</a>")
	if !bytes.Contains(page, marque) {
		return page
	}
	out := make([]byte, 0, len(page))
	for {
		i := bytes.Index(page, marque)
		if i < 0 {
			return append(out, page...)
		}
		out = append(out, page[:i]...)
		page = page[i:]
		j, k := bytes.IndexByte(page, '>'), bytes.Index(page, fin)
		if j < 0 || k < j {
			return append(out, page...)
		}
		if !bytes.HasPrefix(page[len(marque):], []byte(" fiche-icone")) {
			out = append(out, page[j+1:k]...)
		}
		page = page[k+len(fin):]
	}
}
