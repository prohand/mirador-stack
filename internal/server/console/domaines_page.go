// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"cmp"
	"context"
	"net/url"
	"slices"
	"strings"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/dnspublic"
	"mirador-stack/internal/server/domaines"
	"mirador-stack/internal/server/transparence"
)

// Page « Domaines » (SPEC § 393) : tout ce que mirador sait d'un nom de
// domaine, avant rangé dans trois pages (Certificats, Cybersécurité,
// Messagerie). Rien n'est demandé dehors à l'ouverture de la page.

const cheminDomaines = "/domains"

// ligneDomainePage : un domaine, ses échéances et ses protections.
type ligneDomainePage struct {
	Nom        string
	Expiration *ligneDomaine // du domaine principal ; nil : pas encore lue
	Certif     string        // « dans 23 j » ; vide : aucune sonde HTTPS
	ClasseCert string
	SiteCertif string // celui qui expire en premier
	Serveurs   string // DNS
	NSChange   bool
	Connu      bool // DNS déjà lu
	Suivi      bool // DNS vérifié chaque jour
	Mails      string
	ClasseMail string
	Manques    []string // SPF, DKIM, DMARC à revoir

	fin time.Time
}

type certificatPage struct {
	Domaine string
	transparence.Certificat
}

type donneesDomaines struct {
	Lignes  []ligneDomainePage
	Mails   vueMails
	Changes []changementDNS
	// Certificats publics (SPEC § 395).
	CertActifs  bool
	CertPossede bool // la boucle existe
	Certs       []certificatPage
	CertErreur  string
	CertLe      int64 // dernière lecture finie
	CertAttente int   // domaines pas encore lus
	Incomplet   bool
	Urgent      int // domaines qui expirent dans moins de 30 jours
}

func (c *Console) pageDomaines(q *req) {
	ctx, lectures := suivreLectures(q.r.Context())
	q.r = q.r.WithContext(ctx)
	t := q.t
	d := donneesDomaines{Mails: c.vueMails(ctx), CertPossede: c.opt.Certificats != nil, CertActifs: c.CertificatsActifs()}
	par := map[string]*ligneDomainePage{}
	ligne := func(nom string) *ligneDomainePage {
		if par[nom] == nil {
			par[nom] = &ligneDomainePage{Nom: nom}
		}
		return par[nom]
	}
	ds, err := domaines.Lister(ctx, c.db)
	c.lectureRatee(ctx, "domaines", err)
	expire := map[string]ligneDomaine{}
	for _, x := range lignesDomainesL(q.l, ds, t) {
		expire[x.Nom] = x
		ligne(x.Nom)
		if x.Classe != "" && x.Classe != "ok" {
			d.Urgent++
		}
	}
	for _, x := range d.Mails.Domaines {
		l := ligne(x.Nom)
		l.Suivi, l.Connu = true, x.Connu
		l.Serveurs = x.ServeursDNS()
		_, l.NSChange = dernierNS(x.Domaine)
		l.Mails, l.ClasseMail, l.Manques = bilanMails(x.Domaine)
		for _, y := range x.Changements {
			d.Changes = append(d.Changes, changementDNS{y, x.Nom})
		}
	}
	slices.SortFunc(d.Changes, func(a, b changementDNS) int { return cmp.Compare(b.Le, a.Le) })
	for nom, l := range par {
		if x, ok := expire[domaines.Principal(nom)]; ok {
			l.Expiration = &x
		}
	}
	c.certificatsSondes(ctx, q.l, par, t)
	for _, l := range par {
		d.Lignes = append(d.Lignes, *l)
	}
	slices.SortFunc(d.Lignes, func(a, b ligneDomainePage) int { return cmp.Compare(a.Nom, b.Nom) })
	if d.CertActifs {
		c.certificatsPublics(ctx, q.l, &d)
	}
	d.Incomplet = lectures.ratee.Load()
	c.rendre(q, "domaines", "Domaines", "domaines", d)
}

// bilanMails : « 3 sur 3 », et ce qui manque.
func bilanMails(x dnspublic.Domaine) (texte, classe string, manques []string) {
	pire, lus := "ok", 0
	for _, p := range []struct {
		nom string
		p   dnspublic.Point
	}{{"SPF", x.SPF}, {"DKIM", x.DKIM}, {"DMARC", x.DMARC}} {
		switch p.p.Etat {
		case dnspublic.OK:
			lus++
		case dnspublic.Erreur:
			lus, pire = lus+1, "erreur"
			manques = append(manques, p.nom)
		case dnspublic.Attention:
			lus++
			if pire == "ok" {
				pire = "attention"
			}
			manques = append(manques, p.nom)
		}
	}
	switch {
	case lus == 0:
		return "", "", nil
	case pire == "ok":
		return "en place", "ok", nil
	case pire == "erreur":
		return "à corriger", pire, manques
	}
	return "à revoir", pire, manques
}

// certificatsSondes : le certificat qui expire en premier parmi les sites de
// chaque domaine (sondes HTTPS).
func (c *Console) certificatsSondes(ctx context.Context, lg i18n.Langue, par map[string]*ligneDomainePage, t time.Time) {
	es, err := c.instant(ctx, `min by (sonde, cible) (last_over_time(mirador_sonde_certificat_fin_timestamp_seconds[`+fenetreSondes+`]))`, t)
	c.lectureRatee(ctx, "domaines : certificats", err)
	for _, e := range es {
		u, err := url.Parse(e.Etiquettes.Get("cible"))
		if err != nil || u.Hostname() == "" {
			continue
		}
		hote, fin := strings.ToLower(u.Hostname()), time.Unix(int64(e.Valeur), 0)
		for nom, l := range par {
			if hote != nom && !strings.HasSuffix(hote, "."+nom) || !l.fin.IsZero() && !fin.Before(l.fin) {
				continue
			}
			l.fin, l.SiteCertif = fin, hote
			reste := fin.Sub(t)
			switch {
			case reste <= 0:
				l.Certif, l.ClasseCert = i18n.T(lg, "expiré"), "erreur"
			case reste < 7*unJour:
				l.Certif, l.ClasseCert = i18n.Tf(lg, "dans %s", i18n.Valeur(lg, dureeLisible(reste))), "erreur"
			case reste < 14*unJour:
				l.Certif, l.ClasseCert = i18n.Tf(lg, "dans %s", i18n.Valeur(lg, dureeLisible(reste))), "attention"
			default:
				l.Certif, l.ClasseCert = i18n.Tf(lg, "dans %s", i18n.Valeur(lg, dureeLisible(reste))), "ok"
			}
		}
	}
}

// certificatsPublics : ce que les journaux publics ont montré de nouveau.
func (c *Console) certificatsPublics(ctx context.Context, lg i18n.Langue, d *donneesDomaines) {
	m, err := transparence.Lire(ctx, c.db)
	c.lectureRatee(ctx, "certificats publics", err)
	vus := map[string]bool{}
	for _, x := range d.Mails.Domaines {
		p := domaines.Principal(x.Nom)
		if p == "" || vus[p] {
			continue
		}
		vus[p] = true
		if m[p].Appris == 0 && m[p].Erreur == "" {
			d.CertAttente++
		}
	}
	for nom, x := range m {
		if x.Erreur != "" && d.CertErreur == "" {
			d.CertErreur = i18n.Message(lg, x.Erreur)
		}
		if x.Le > 0 && (d.CertLe == 0 || x.Le < d.CertLe) {
			d.CertLe = x.Le
		}
		for _, y := range x.Nouveaux {
			d.Certs = append(d.Certs, certificatPage{nom, y})
		}
	}
	slices.SortFunc(d.Certs, func(a, b certificatPage) int {
		return cmp.Or(cmp.Compare(b.Vu, a.Vu), cmp.Compare(a.Domaine, b.Domaine), cmp.Compare(b.ID, a.ID))
	})
	d.Certs = d.Certs[:min(len(d.Certs), 50)]
}
