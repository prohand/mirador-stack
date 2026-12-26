// SPDX-License-Identifier: GPL-3.0-or-later

package dnspublic

import (
	"context"
	"slices"
	"strings"

	"golang.org/x/net/dns/dnsmessage"
	"golang.org/x/net/publicsuffix"
)

// CAA (SPEC § 403, RFC 8659) : autorités qui ont le droit de créer un
// certificat pour le domaine. Facultatif : sans lui, toutes l'ont.

const typeCAA dnsmessage.Type = 257

// AucuneAutorite : « issue ";" », personne ne peut créer de certificat.
const AucuneAutorite = "aucune"

// caa : Detail donne les autorités permises, séparées par « , ». Le premier
// nom qui a un CAA compte, en remontant jusqu'au domaine principal.
func (s *Suivi) caa(ctx context.Context, d string) Point {
	if s.Question == nil {
		return Point{}
	}
	principal, err := publicsuffix.EffectiveTLDPlusOne(d)
	if err != nil {
		principal = d
	}
	for {
		l, err := s.Question(ctx, d, typeCAA)
		if err != nil {
			return Point{Texte: pasDeReponse}
		}
		if len(l) > 0 {
			return lireCAA(l)
		}
		if _, parent, ok := strings.Cut(d, "."); ok && d != principal {
			d = parent
			continue
		}
		return Point{Texte: "absent : toutes les autorités peuvent"}
	}
}

// lireCAA : un enregistrement = drapeaux (1 octet), longueur du mot (1), mot,
// valeur.
func lireCAA(l [][]byte) Point {
	var permis, tout []string
	limite := false
	for _, b := range l {
		if len(b) < 2 || len(b) < 2+int(b[1]) {
			continue
		}
		mot := strings.ToLower(string(b[2 : 2+int(b[1])]))
		if mot != "issue" && mot != "issuewild" {
			continue // iodef (contact), issuemail… : pas de limite pour un site
		}
		nom, _, _ := strings.Cut(string(b[2+int(b[1]):]), ";")
		nom = couper(strings.ToLower(strings.ToValidUTF8(strings.TrimSpace(nom), "?")), 100)
		limite = limite || mot == "issue"
		if tout = append(tout, mot+" "+nom); nom != "" && !slices.Contains(permis, nom) {
			permis = append(permis, nom)
		}
	}
	slices.Sort(permis)
	slices.Sort(tout)
	switch valeur := strings.Join(slices.Compact(tout), ", "); {
	case !limite: // « issuewild » seul ne limite que les certificats « * »
		return Point{Etat: Attention, Texte: "présent, mais aucune ligne « issue » : toutes les autorités peuvent", valeur: valeur}
	case len(permis) == 0:
		return Point{Etat: OK, Texte: "aucune autorité n'a le droit", Detail: AucuneAutorite, valeur: valeur}
	default:
		return Point{Etat: OK, Texte: "autorités limitées", Detail: couper(strings.Join(permis, ", "), 300), valeur: valeur}
	}
}

// Autorites permises par le CAA ; limite : il y en a un.
func (d Domaine) Autorites() (l []string, limite bool) {
	if d.CAA.Etat != OK {
		return nil, false
	}
	if d.CAA.Detail == AucuneAutorite {
		return nil, true
	}
	return strings.Split(d.CAA.Detail, ", "), true
}
