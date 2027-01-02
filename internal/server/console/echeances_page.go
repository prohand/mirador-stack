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
	"mirador-stack/internal/server/domaines"
	"mirador-stack/internal/server/flotte"
)

// Page « Échéances » (SPEC § 494) : tout ce qui a une date de fin, par ordre
// de date. Rien de neuf n'est lu : certificats, domaines, fins de support et
// de garantie, versions de bases et départs sont déjà suivis, chacun sur sa
// page.

const (
	cheminEcheances  = "/deadlines"
	joursEcheanceLin = 366 // au-delà : comptées, pas montrées
	oubliGarantie    = 30  // une garantie finie depuis plus longtemps n'est pas un problème
)

// genresEcheance : dans l'ordre du choix.
var genresEcheance = []struct{ cle, nom string }{
	{"certificat", "Certificats"}, {"domaine", "Domaines"}, {"support", "Fins de support"},
	{"garantie", "Garanties"}, {"base", "Bases de données"},
	{"contrat", "Contrats"}, {"licence", "Licences"}, {"abonnement", "Abonnements"}, {"autre", "Autres"}, {"depart", "Départs"},
}

type echeance struct {
	dateFin
	Genre, Nom, Machine, Detail, Lien string
	Date                              string
	Auto                              bool  // se renouvelle tout seul, d'après vos notes
	ID                                int64 // écrite à la main (SPEC § 500) ; 0 : trouvée par mirador
	Rappel                            int
}

// NomGenre : au singulier, pour le tableau.
func (e echeance) NomGenre() string {
	return map[string]string{"certificat": "Certificat", "domaine": "Domaine", "support": "Fin de support",
		"garantie": "Fin de garantie", "base": "Base de données", "depart": "Départ",
		"contrat": "Contrat", "licence": "Licence", "abonnement": "Abonnement", "autre": "Autre"}[e.Genre]
}

// Classe : couleur de la pastille « reste ». Un certificat se renouvelle
// souvent 30 jours avant : il ne presse qu'à 14 jours.
func (e echeance) Classe() string {
	attention, erreur := joursEcheanceUrgent, 7
	if e.Genre == "certificat" {
		attention = 14
	}
	switch {
	case e.Genre == "garantie" && e.Passee():
		return ""
	case e.Jours < 0 && e.Genre != "depart", e.Jours < erreur && e.Genre != "garantie" && e.Genre != "depart" && !e.Auto:
		return "erreur"
	case e.Jours <= attention && !e.Auto:
		return "attention"
	}
	return ""
}

type groupeEcheances struct {
	Titre  string
	Lignes []echeance
}

type vueEcheances struct {
	Groupes   []groupeEcheances
	Choix     []choixPersonne
	Genre     string
	Total     int
	Loin      int
	Incomplet bool
	Forme     formeEcheance
	Nouvelles int // écrites à la main
}

// toutesEcheances : de la plus ancienne à la plus lointaine. personnes : avec
// les départs prévus (administrateurs seulement).
func (c *Console) toutesEcheances(ctx context.Context, l i18n.Langue, personnes bool, t time.Time) (out []echeance) {
	ajouter := func(genre, nom, machine, detail, lien string, d dateFin, auto bool) {
		out = append(out, echeance{dateFin: d, Genre: genre, Nom: nom, Machine: machine, Detail: detail, Lien: lien, Auto: auto})
	}
	// Certificats des sites (sondes HTTPS) : une ligne par site, même suivi
	// par plusieurs sondes.
	reglees := c.sondesFaites(ctx)
	vus := map[string]int{}
	es, err := c.instantParc(ctx, `min by (instance, sonde, type, cible) (last_over_time(mirador_sonde_certificat_fin_timestamp_seconds[`+fenetreSondes+`]))`, t)
	c.lectureRatee(ctx, "échéances : certificats des sites", err)
	for _, e := range es {
		u, err := url.Parse(e.Etiquettes.Get("cible"))
		if err != nil || u.Hostname() == "" || !sondeActuelle(reglees, e.Etiquettes) {
			continue
		}
		d, hote := jourDe(e.Valeur, t), strings.ToLower(u.Host)
		if i, deja := vus[hote]; deja {
			if d.Le.Before(out[i].Le) {
				out[i].dateFin = d
			}
			continue
		}
		vus[hote] = len(out)
		ajouter("certificat", hote, "", "", "/probes?sonde="+url.QueryEscape(e.Etiquettes.Get("sonde")), d, false)
	}
	// Certificats lus dans un fichier, par un agent ou un collecteur.
	es, err = c.instantParc(ctx, `min by (instance, path) (last_over_time(ssl_cert_not_after_timestamp_seconds[1h]))`, t)
	c.lectureRatee(ctx, "échéances : certificats des machines", err)
	anciens := c.anciensNoms()
	for _, e := range es {
		m := e.Etiquettes.Get("instance")
		if m != "" && anciens[m] == "" {
			ajouter("certificat", e.Etiquettes.Get("path"), m, "", "/dashboards/certificats-tls?instance="+url.QueryEscape(m), jourDe(e.Valeur, t), false)
		}
	}
	ds, err := domaines.Lister(ctx, c.db)
	c.lectureRatee(ctx, "échéances : domaines", err)
	notes, err := domaines.ListerNotes(ctx, c.db)
	c.lectureRatee(ctx, "échéances : notes des domaines", err)
	for _, d := range ds {
		if !d.Expire.IsZero() {
			ajouter("domaine", d.Nom, "", d.Registre.Bureau, lienDomaine(d.Nom)+"#registre", jourDe(float64(d.Expire.Unix()), t),
				notes[d.Nom].Renouvellement == domaines.RenouvelleAuto)
		}
	}
	for _, e := range c.echeances(ctx, l, "", t) {
		if e.Support.Connue() {
			ajouter("support", e.Systeme, e.Machine, "", lienMachine(e.Machine), e.Support, false)
		}
		if e.Garantie.Connue() && e.Garantie.Jours >= -oubliGarantie {
			ajouter("garantie", e.GarantieNote, e.Machine, "", lienMachine(e.Machine), e.Garantie, false)
		}
	}
	for _, x := range c.finsBases(ctx, t) {
		ajouter("base", x.Nom, x.Machine, x.Version, cheminBases, x.Fin, false)
	}
	ps, err := flotte.EcheancesPerso(ctx, c.db)
	c.lectureRatee(ctx, "échéances écrites à la main", err)
	for _, x := range ps {
		if d, ok := x.Jour(); ok {
			ajouter(x.Genre, x.Nom, "", x.Note, "", nouvelleDateFin(d, t), x.Auto)
			out[len(out)-1].ID, out[len(out)-1].Rappel = x.ID, x.Rappel
		}
	}
	if personnes {
		for _, x := range c.lirePersonnes(ctx) {
			if d, err := time.Parse(time.DateOnly, x.Prevu); err == nil && x.Depart == 0 {
				ajouter("depart", x.Nom, "", "", vuePersonnesU+"&personne="+url.QueryEscape(x.ID), nouvelleDateFin(d, t), false)
			}
		}
	}
	slices.SortFunc(out, func(a, b echeance) int {
		return cmp.Or(a.Le.Compare(b.Le), cmp.Compare(a.Genre, b.Genre), comparerNaturel(a.Machine, b.Machine), comparerNaturel(a.Nom, b.Nom))
	})
	return out
}

// jourDe : jour d'un horodatage (s), dans le fuseau de l'interface.
func jourDe(s float64, t time.Time) dateFin {
	a, m, j := time.Unix(int64(s), 0).In(fuseau.Load()).Date()
	return nouvelleDateFin(time.Date(a, m, j, 0, 0, 0, 0, time.UTC), t)
}

func (c *Console) pageEcheances(q *req) {
	ctx, lectures := suivreLectures(q.r.Context())
	v := vueEcheances{Genre: q.r.URL.Query().Get("genre")}
	compte := map[string]int{}
	groupes := []groupeEcheances{{Titre: "Dépassées"}, {Titre: "Dans les 30 jours"}, {Titre: "Dans les 3 mois"}, {Titre: "Dans l'année"}, {Titre: "Plus tard"}}
	toutes := c.toutesEcheances(ctx, q.l, q.admin(), q.t)
	if !slices.ContainsFunc(toutes, func(e echeance) bool { return e.Genre == v.Genre }) {
		v.Genre = ""
	}
	for _, e := range toutes {
		if e.Jours > joursEcheanceLin && e.ID == 0 { // écrite à la main : toujours là, pour la corriger
			v.Loin += b2i(v.Genre == "" || v.Genre == e.Genre)
			continue
		}
		compte[e.Genre]++
		if v.Genre != "" && v.Genre != e.Genre {
			continue
		}
		g := 3
		switch {
		case e.Passee():
			g = 0
		case e.Jours <= joursEcheanceUrgent:
			g = 1
		case e.Jours <= joursEcheanceProche:
			g = 2
		case e.Jours > joursEcheanceLin:
			g = 4
		}
		e.Date = e.Jour(q.l)
		groupes[g].Lignes = append(groupes[g].Lignes, e)
		v.Total++
	}
	for _, g := range groupes {
		if len(g.Lignes) > 0 {
			v.Groupes = append(v.Groupes, g)
		}
	}
	for _, g := range genresEcheance {
		if compte[g.cle] > 0 {
			v.Choix = append(v.Choix, choixPersonne{Valeur: g.cle, Nom: q.T(g.nom), N: compte[g.cle], Coche: g.cle == v.Genre})
		}
	}
	for _, e := range toutes {
		v.Nouvelles += b2i(e.ID != 0)
	}
	if q.admin() {
		v.Forme = c.formeEcheance(ctx, q)
	}
	v.Incomplet = lectures.ratee.Load()
	c.rendre(q, "echeances", "Échéances", "machines", v)
}
