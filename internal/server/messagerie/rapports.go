// SPDX-License-Identifier: GPL-3.0-or-later

package messagerie

import (
	"context"
	"strings"
	"time"
	"unicode"

	"mirador-stack/internal/server/rapportsmail"
	"mirador-stack/internal/server/secrets"
)

const maxRapports = 1000

// Rapports : ceux que Stalwart a reçus et déjà analysés (SPEC § 381). Rien
// pour mailcow, qui ne les analyse pas.
func (p *Parc) Rapports(ctx context.Context) (l []*rapportsmail.Rapport, err error) {
	for _, s := range p.Liste() {
		r, e := LireReglage(ctx, p.Reglages, s.ID)
		if e != nil || r.Genre != Stalwart {
			continue
		}
		cle, e := secrets.Dechiffrer(p.Cle, UsageCle(s.ID), r.Cle)
		if e != nil {
			continue // dit par la lecture du serveur
		}
		x, e := rapportsStalwart(ctx, NouveauJMAP(r.Adresse, cle, p.HTTP))
		if l = append(l, x...); e != nil {
			err = e
		}
	}
	return l, err
}

type rapportDMARC struct {
	Rapport struct {
		Organisme string            `json:"orgName"`
		Mail      string            `json:"email"`
		Numero    string            `json:"reportId"`
		Debut     time.Time         `json:"dateRangeStart"`
		Fin       time.Time         `json:"dateRangeEnd"`
		Domaine   string            `json:"policyDomain"`
		Politique string            `json:"policyDisposition"`
		Lignes    map[string]source `json:"records"`
	} `json:"report"`
}

type source struct {
	IP     string                `json:"sourceIp"`
	N      int64                 `json:"count"`
	Sort   string                `json:"evaluatedDisposition"`
	DKIM   string                `json:"evaluatedDkim"`
	SPF    string                `json:"evaluatedSpf"`
	De     string                `json:"headerFrom"`
	Signes map[string]resultatDe `json:"dkimResults"`
	Chemin map[string]resultatDe `json:"spfResults"`
}

type resultatDe struct {
	Domaine  string `json:"domain"`
	Resultat string `json:"result"`
}

type rapportTLS struct {
	Rapport struct {
		Organisme  string    `json:"organizationName"`
		Numero     string    `json:"reportId"`
		Debut      time.Time `json:"dateRangeStart"`
		Fin        time.Time `json:"dateRangeEnd"`
		Politiques map[string]struct {
			Genre    string   `json:"policyType"`
			Domaine  string   `json:"policyDomain"`
			MX       ensemble `json:"mxHosts"`
			Reussies int64    `json:"totalSuccessfulSessions"`
			Ratees   int64    `json:"totalFailedSessions"`
			Echecs   map[string]struct {
				Raison string `json:"resultType"`
				IP     string `json:"sendingMtaIp"`
				MX     string `json:"receivingMxHostname"`
				N      int64  `json:"failedSessionCount"`
			} `json:"failureDetails"`
		} `json:"policies"`
	} `json:"report"`
}

func rapportsStalwart(ctx context.Context, j *JMAP) (out []*rapportsmail.Rapport, err error) {
	d, err := liste[rapportDMARC](ctx, j, "DmarcExternalReport", []string{"report"}, maxRapports)
	if err != nil {
		return nil, err
	}
	for _, x := range d {
		r := &rapportsmail.Rapport{Genre: rapportsmail.DMARC, Organisme: x.Rapport.Organisme, Numero: x.Rapport.Numero, Domaine: x.Rapport.Domaine,
			Debut: x.Rapport.Debut.Unix(), Fin: x.Rapport.Fin.Unix(), Politique: strings.ToLower(x.Rapport.Politique)}
		if r.Organisme == "" {
			r.Organisme = x.Rapport.Mail
		}
		for _, l := range x.Rapport.Lignes {
			s := rapportsmail.Source{IP: l.IP, N: borne(l.N), DKIM: l.DKIM == "pass", SPF: l.SPF == "pass", Sort: strings.ToLower(l.Sort), De: l.De}
			var signe []string
			for _, y := range l.Signes {
				signe = append(signe, "DKIM "+y.Domaine+" "+strings.ToLower(y.Resultat))
			}
			for _, y := range l.Chemin {
				signe = append(signe, "SPF "+y.Domaine+" "+strings.ToLower(y.Resultat))
			}
			s.Signe = strings.Join(signe, ", ")
			r.Sources = append(r.Sources, s)
		}
		out = append(out, r)
	}
	t, err := liste[rapportTLS](ctx, j, "TlsExternalReport", []string{"report"}, maxRapports)
	if err != nil {
		return out, err
	}
	for _, x := range t {
		par := map[string]*rapportsmail.Rapport{}
		for _, p := range x.Rapport.Politiques {
			r := par[p.Domaine]
			if r == nil {
				r = &rapportsmail.Rapport{Genre: rapportsmail.TLS, Organisme: x.Rapport.Organisme, Numero: x.Rapport.Numero, Domaine: p.Domaine, Debut: x.Rapport.Debut.Unix(), Fin: x.Rapport.Fin.Unix()}
				par[p.Domaine], out = r, append(out, r)
			}
			l := rapportsmail.Liaison{Genre: tirets(p.Genre), Reussies: borne(p.Reussies), Ratees: borne(p.Ratees)}
			for mx := range p.MX {
				l.MX = strings.TrimPrefix(l.MX+", "+mx, ", ")
			}
			for _, e := range p.Echecs {
				l.Echecs = append(l.Echecs, rapportsmail.EchecTLS{Raison: tirets(e.Raison), MX: e.MX, IP: e.IP, N: borne(e.N)})
			}
			r.Liaisons = append(r.Liaisons, l)
		}
	}
	return out, nil
}

func borne(n int64) int { return int(min(max(n, 0), 1_000_000_000)) }

// tirets : « certificateExpired » s'écrit « certificate-expired » dans la norme.
func tirets(s string) string {
	var b strings.Builder
	for _, r := range s {
		if unicode.IsUpper(r) {
			b.WriteByte('-')
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}
