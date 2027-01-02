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

const (
	cheminDomaines = "/domains"
)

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
	Registre   domaines.Registre
	SansVerrou bool
	Lien       string
	Auto       bool // renouvellement automatique, d'après la note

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
	CertPanne   bool  // l'échec dure (voir Domaine.EnPanne)
	CertLe      int64 // dernière lecture finie
	CertAttente int   // domaines pas encore lus
	CAA         []ligneCAA
	Incomplet   bool
	// SPEC § 470.
	AFaire   []groupeAFaire
	Conseils []pointAFaire // facultatifs, repliés
	Notes    map[string]domaines.Note
	Total    string // prix par an, écrit dans les notes
	Devise   string
	Tuiles   []tuileDomaine // SPEC § 534
	Fins     *finsDomaines

	domaines []domaines.Domaine
}

// lienDomaine : fiche du domaine principal.
func lienDomaine(nom string) string {
	if p := domaines.Principal(nom); p != "" {
		return cheminDomaines + "/" + url.PathEscape(p)
	}
	return cheminDomaines
}

func (c *Console) pageDomaines(q *req) {
	d := c.lireDomaines(q, "")
	if len(d.Lignes) > 0 {
		d.Tuiles = tuilesDomaines(q.l, &d)
		d.Fins = finsParMois(q.l, d.domaines, d.Notes, q.t)
	}
	c.rendre(q, "domaines", "Domaines", "domaines", d)
}

// lireDomaines : seul = domaine principal de la fiche ; vide : tous.
func (c *Console) lireDomaines(q *req, seul string) donneesDomaines {
	ctx, lectures := suivreLectures(q.r.Context())
	q.r = q.r.WithContext(ctx)
	t := q.t
	d := donneesDomaines{Mails: c.vueMails(ctx), CertPossede: c.opt.Certificats != nil, CertActifs: c.CertificatsActifs()}
	par := map[string]*ligneDomainePage{}
	ligne := func(nom string) *ligneDomainePage {
		if par[nom] == nil {
			par[nom] = &ligneDomainePage{Nom: nom, Lien: lienDomaine(nom)}
		}
		return par[nom]
	}
	ds, err := domaines.Lister(ctx, c.db)
	c.lectureRatee(ctx, "domaines", err)
	d.domaines = ds
	d.Notes, err = domaines.ListerNotes(ctx, c.db)
	c.lectureRatee(ctx, "domaines : notes", err)
	registres := map[string]domaines.Domaine{}
	total := int64(0)
	for _, x := range ds {
		registres[x.Nom] = x
		total += d.Notes[x.Nom].Prix
		for _, y := range x.Registre.Changements {
			d.Changes = append(d.Changes, changementDNS{dnspublic.Changement{Le: y.Le, Quoi: y.Quoi, Avant: y.Avant, Apres: y.Apres}, x.Nom})
		}
	}
	if total > 0 {
		r, err := c.lireReglageEnergie(ctx) // la même monnaie partout
		c.lectureRatee(ctx, "monnaie", err)
		d.Total, d.Devise = prixTexte(q.l, total), r.Devise
	}
	expire := map[string]ligneDomaine{}
	for _, x := range lignesDomainesL(q.l, ds, t) {
		expire[x.Nom] = x
		ligne(x.Nom)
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
			y := registres[x.Nom]
			l.Registre, l.SansVerrou, l.Auto = y.Registre, y.SansVerrou(), d.Notes[x.Nom].Renouvellement == domaines.RenouvelleAuto
		}
	}
	c.certificatsSondes(ctx, q.l, par, t)
	for _, l := range par {
		d.Lignes = append(d.Lignes, *l)
	}
	slices.SortFunc(d.Lignes, func(a, b ligneDomainePage) int { return cmp.Compare(a.Nom, b.Nom) })
	if d.CertActifs {
		c.certificatsPublics(ctx, q.l, q.t, &d, seul)
	}
	d.CAA = c.autoritesPermises(ctx, d.Mails.Domaines, d.CertActifs)
	var conseils, faire []aFaireDomaine
	for _, x := range c.aFaireDomaines(ctx, q.l, &d, t) {
		switch {
		case seul != "" && domaines.Principal(x.Domaine) != seul:
		case x.Gravite == "info":
			conseils = append(conseils, x)
		default:
			faire = append(faire, x)
		}
	}
	d.AFaire, d.Conseils = grouperAFaire(q.l, faire), reunirPoints(q.l, conseils)
	d.Incomplet = lectures.ratee.Load()
	return d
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
	es, err := c.instantParc(ctx, `min by (sonde, cible) (last_over_time(mirador_sonde_certificat_fin_timestamp_seconds[`+fenetreSondes+`]))`, t)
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
// seul : ce domaine-là (fiche) ; son état et ses 50 certificats, pas ceux des
// autres (SPEC § 471).
func (c *Console) certificatsPublics(ctx context.Context, lg i18n.Langue, t time.Time, d *donneesDomaines, seul string) {
	m, err := transparence.Lire(ctx, c.db)
	c.lectureRatee(ctx, "certificats publics", err)
	vus := map[string]bool{}
	for _, x := range d.Mails.Domaines {
		p := domaines.Principal(x.Nom)
		if p == "" || vus[p] || seul != "" && p != seul {
			continue
		}
		vus[p] = true
		if m[p].Appris == 0 && m[p].Erreur == "" {
			d.CertAttente++
		}
	}
	for nom, x := range m {
		if seul != "" && domaines.Principal(nom) != seul {
			continue
		}
		if x.Erreur != "" {
			panne := x.EnPanne(t)
			if d.CertErreur == "" || panne && !d.CertPanne {
				d.CertErreur = i18n.Message(lg, x.Erreur)
			}
			d.CertPanne = d.CertPanne || panne
		}
		if lu := max(x.Le, x.Lu); lu > 0 && (d.CertLe == 0 || lu < d.CertLe) {
			d.CertLe = lu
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

// --- Autorités permises (CAA, SPEC § 403) ------------------------------------------

type ligneCAA struct {
	Domaine  string
	Connu    bool
	Point    dnspublic.Point
	Permises []string
	Limite   bool
	Oubliees []string // vues sur un certificat, pas permises par le CAA
	Lignes   []string // à écrire dans le DNS
}

// autoritesCAA : nom vu sur un certificat → nom à écrire dans le CAA. Une
// autorité absente d'ici n'est pas proposée : mieux vaut rien qu'une ligne
// fausse, qui bloquerait le prochain renouvellement.
var autoritesCAA = []struct{ vue, caa string }{
	{"let's encrypt", "letsencrypt.org"}, {"zerossl", "sectigo.com"}, {"sectigo", "sectigo.com"}, {"google trust", "pki.goog"},
	{"digicert", "digicert.com"}, {"globalsign", "globalsign.com"}, {"ssl.com", "ssl.com"}, {"buypass", "buypass.com"},
	{"amazon", "amazon.com"}, {"actalis", "actalis.it"}, {"certum", "certum.pl"}, {"certigna", "certigna.fr"}, {"harica", "harica.gr"},
}

func nomCAA(autorite string) string {
	a := strings.ToLower(autorite)
	for _, x := range autoritesCAA {
		if strings.Contains(a, x.vue) {
			return x.caa
		}
	}
	return ""
}

// autoritesPermises : une ligne par domaine principal (ses sous-domaines
// héritent), et par sous-domaine qui a le sien.
func (c *Console) autoritesPermises(ctx context.Context, ds []domaineMail, certificats bool) (out []ligneCAA) {
	var vues map[string]transparence.Domaine
	if certificats {
		var err error
		vues, err = transparence.Lire(ctx, c.db)
		c.lectureRatee(ctx, "certificats publics", err)
	}
	principaux := map[string]dnspublic.Point{}
	for _, d := range ds {
		if d.Connu {
			principaux[d.Nom] = d.CAA
		}
	}
	for _, d := range ds {
		p := domaines.Principal(d.Nom)
		if x, ok := principaux[p]; ok && d.Nom != p && x.Detail == d.CAA.Detail && x.Etat == d.CAA.Etat {
			continue
		}
		l := ligneCAA{Domaine: d.Nom, Connu: d.Connu && d.CAA.Texte != "", Point: d.CAA}
		l.Permises, l.Limite = d.Autorites()
		for _, a := range vues[p].Autorites {
			nom := nomCAA(a)
			switch {
			case nom == "":
			case l.Limite && !slices.Contains(l.Permises, nom) && !slices.Contains(l.Oubliees, a):
				l.Oubliees = append(l.Oubliees, a)
			case !l.Limite:
				if x := d.Nom + `. CAA 0 issue "` + nom + `"`; !slices.Contains(l.Lignes, x) {
					l.Lignes = append(l.Lignes, x)
				}
			}
		}
		slices.Sort(l.Lignes)
		out = append(out, l)
	}
	return out
}

// caaCyber : domaines où n'importe quelle autorité peut créer un certificat.
func (c *Console) caaCyber(ctx context.Context) groupeCyber {
	g := groupeCyber{Gravite: "info", Titre: "Domaines sans CAA",
		Aide: "Toutes les autorités du monde peuvent créer un certificat pour ce domaine. Une ligne CAA dans le DNS n'en permet que quelques-unes. Facultatif. Mettre la vôtre, sinon le prochain renouvellement sera refusé."}
	ds := c.lireDNSPublic(ctx).Domaines
	for d, x := range ds {
		p := domaines.Principal(d)
		if _, ok := ds[p]; ok && p != d || x.CAA.Vu == 0 || x.CAA.Etat == dnspublic.OK {
			continue // dit une fois, sur le domaine principal
		}
		g.Lignes = append(g.Lignes, ligneCyber{Objet: d, Texte: map[bool]string{true: "ligne CAA sans « issue » : ne limite rien"}[x.CAA.Etat == dnspublic.Attention],
			Cle: coupeCle("caa|" + d), Lien: lienDomaine(d) + "#caa", Voir: "Voir le domaine"})
	}
	return g
}
