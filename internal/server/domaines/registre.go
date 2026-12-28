// SPDX-License-Identifier: GPL-3.0-or-later

package domaines

import (
	"encoding/json"
	"slices"
	"strings"
	"time"
)

// Ce que dit le registre en plus de la date d'expiration (SPEC § 470) : où
// le domaine est acheté, et s'il peut être transféré ailleurs. C'est dans la
// réponse déjà lue chaque jour : aucune demande de plus.

// Registre : dernière réponse lue.
type Registre struct {
	Bureau      string       `json:"bureau,omitempty"`    // bureau d'enregistrement
	BureauID    string       `json:"bureau_id,omitempty"` // son numéro à l'IANA
	Etats       []string     `json:"etats,omitempty"`     // « client transfer prohibited »…
	Cree        int64        `json:"cree,omitempty"`
	Changements []Changement `json:"changements,omitempty"`
}

// Changement vu chez le registre entre deux lectures.
type Changement struct {
	Le    int64  `json:"le"`
	Quoi  string `json:"quoi"` // en français, traduit à l'affichage
	Avant string `json:"avant,omitempty"`
	Apres string `json:"apres,omitempty"`
}

const (
	QuoiBureau    = "bureau d'enregistrement changé"
	QuoiVerrou    = "verrou de transfert retiré"
	QuoiTransfert = "transfert en cours"
	QuoiSuspendu  = "domaine suspendu"

	// MetriqueRegistre : changement chez le registre, pour l'alerte.
	MetriqueRegistre = "mirador_domaine_registre_change"

	gardeChangements = 30 * 24 * time.Hour
	maxChangements   = 10
	maxEtats         = 20
	numeroCommun     = "9999" // pris par tous les registres pour leurs propres noms
)

// a : un de ces états est présent. Certains registres les écrivent en un seul
// mot (« clientTransferProhibited »).
func (r Registre) a(etats ...string) bool {
	coller := func(s string) string { return strings.ReplaceAll(strings.ToLower(s), " ", "") }
	return slices.ContainsFunc(r.Etats, func(x string) bool {
		return slices.ContainsFunc(etats, func(y string) bool { return coller(x) == coller(y) })
	})
}

// Verrouille : le registre refuse un transfert.
func (r Registre) Verrouille() bool {
	return r.a("client transfer prohibited", "server transfer prohibited")
}

// Transfert : demande de transfert en cours.
func (r Registre) Transfert() bool { return r.a("pending transfer") }

// Suspendu : le domaine ne répond plus, ou va être effacé.
func (r Registre) Suspendu() bool {
	return r.a("client hold", "server hold", "redemption period", "pending delete")
}

// SansVerrou : pas de verrou, et l'extension en propose un. Les extensions de
// pays (deux lettres : « .fr ») ne le montrent souvent pas : ne rien en dire.
func (d Domaine) SansVerrou() bool {
	ext := d.Nom[strings.LastIndex(d.Nom, ".")+1:]
	return len(d.Registre.Etats) > 0 && !d.Registre.Verrouille() && len(ext) > 2 && !strings.HasPrefix(ext, "xn--")
}

// Recents : changements encore vrais (un verrou remis, un bureau revenu ne
// comptent plus), un par genre, le dernier.
func (r Registre) Recents() (out []Changement) {
	vus := map[string]bool{}
	for i := len(r.Changements) - 1; i >= 0; i-- {
		c := r.Changements[i]
		if vus[c.Quoi] {
			continue
		}
		vus[c.Quoi] = true
		vrai := false
		switch c.Quoi {
		case QuoiBureau:
			origine := c.Avant
			for _, x := range r.Changements[:i] {
				if x.Quoi == QuoiBureau {
					origine = x.Avant
					break
				}
			}
			vrai = !memeNom(origine, r.Bureau)
		case QuoiVerrou:
			vrai = !r.Verrouille()
		case QuoiTransfert:
			vrai = r.Transfert()
		case QuoiSuspendu:
			vrai = r.Suspendu()
		}
		if vrai {
			out = append(out, c)
		}
	}
	return out
}

func memeNom(a, b string) bool {
	return strings.EqualFold(strings.Join(strings.Fields(a), " "), strings.Join(strings.Fields(b), " "))
}

// comparer note ce qui a changé depuis la dernière lecture. La première
// apprend en silence ; ce que la réponse ne dit pas n'est jamais un changement.
func (r Registre) comparer(avant Registre, appris bool, t time.Time) Registre {
	r.Changements = nil
	for _, c := range avant.Changements {
		if t.Sub(time.Unix(c.Le, 0)) < gardeChangements {
			r.Changements = append(r.Changements, c)
		}
	}
	if r.Bureau == "" {
		r.Bureau, r.BureauID = avant.Bureau, avant.BureauID
	}
	if len(r.Etats) == 0 {
		r.Etats = avant.Etats
	}
	if r.Cree == 0 {
		r.Cree = avant.Cree
	}
	if !appris {
		return r
	}
	noter := func(quoi, a, b string) {
		r.Changements = append(r.Changements, Changement{Le: t.Unix(), Quoi: quoi, Avant: a, Apres: b})
	}
	memeNumero := r.BureauID != "" && r.BureauID != numeroCommun && r.BureauID == avant.BureauID
	if avant.Bureau != "" && !memeNumero && !memeNom(avant.Bureau, r.Bureau) {
		noter(QuoiBureau, avant.Bureau, r.Bureau)
	}
	if avant.Verrouille() && !r.Verrouille() {
		noter(QuoiVerrou, "", "")
	}
	if len(avant.Etats) > 0 && !avant.Transfert() && r.Transfert() {
		noter(QuoiTransfert, "", "")
	}
	if len(avant.Etats) > 0 && !avant.Suspendu() && r.Suspendu() {
		noter(QuoiSuspendu, "", "")
	}
	r.Changements = r.Changements[max(0, len(r.Changements)-maxChangements):]
	return r
}

// reponseRDAP : ce qui est lu dans la réponse du registre (RFC 9083). Les
// noms des personnes ne sont ni lus ni gardés.
type reponseRDAP struct {
	Events []struct {
		Action string `json:"eventAction"`
		Date   string `json:"eventDate"`
	} `json:"events"`
	// Lus à part : un registre qui les écrit de travers ne doit pas faire
	// perdre la date.
	Status   json.RawMessage `json:"status"`
	Entities json.RawMessage `json:"entities"`
}

type entiteRDAP struct {
	Roles     []string `json:"roles"`
	PublicIDs []struct {
		Type       string `json:"type"`
		Identifier string `json:"identifier"`
	} `json:"publicIds"`
	VCard []any `json:"vcardArray"`
}

func (x reponseRDAP) registre() (r Registre) {
	var etats []string
	var entites []json.RawMessage
	_ = json.Unmarshal(x.Status, &etats)
	_ = json.Unmarshal(x.Entities, &entites)
	for _, s := range etats {
		if s = strings.ToLower(strings.TrimSpace(s)); s != "" && len(r.Etats) < maxEtats {
			r.Etats = append(r.Etats, couper(s, 60))
		}
	}
	slices.Sort(r.Etats)
	for _, e := range x.Events {
		if e.Action == "registration" {
			if t, err := time.Parse(time.RFC3339, e.Date); err == nil {
				r.Cree = t.Unix()
			}
		}
	}
	for _, brut := range entites {
		var e entiteRDAP
		if json.Unmarshal(brut, &e) != nil || !slices.Contains(e.Roles, "registrar") {
			continue
		}
		r.Bureau = couper(nomVCard(e.VCard), 100)
		for _, p := range e.PublicIDs {
			if strings.Contains(strings.ToLower(p.Type), "iana") {
				r.BureauID = couper(p.Identifier, 20)
			}
		}
		break
	}
	return r
}

// nomVCard : ["vcard", [["fn", {}, "text", "OVH"], …]] (RFC 7095).
func nomVCard(v []any) string {
	if len(v) < 2 {
		return ""
	}
	champs, _ := v[1].([]any)
	for _, c := range champs {
		if l, _ := c.([]any); len(l) > 3 && l[0] == "fn" {
			nom, _ := l[3].(string)
			return strings.Join(strings.Fields(nom), " ")
		}
	}
	return ""
}

func couper(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
