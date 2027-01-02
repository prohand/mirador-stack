// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"cmp"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/servicesmetier"
	"mirador-stack/internal/server/taches"
)

// Page « Si cette machine s'arrête » (SPEC § 501) : ce qui tombe avec elle, à
// regarder avant une maintenance. Lecture seule.

const impactListeMax = 60

type groupeNoms struct {
	Machine string
	Noms    []string
	Plus    int
}

// aveugle : ce qui n'est plus surveillé, avec sa page.
type aveugle struct{ Nom, Lien string }

type appTouchee struct {
	Nom    string
	Panne  bool // un élément clé tombe
	Causes []string
}

type tachePrevue struct {
	Machine, Nom string
	Quand        time.Time
}

type vueImpact struct {
	M          flotte.InfoMachine
	Tombent    []tombe
	Plus       int
	Invites    []groupeNoms // VM sans agent
	Conteneurs []groupeNoms
	NbCts      int
	NbInvites  int
	Apps       []appTouchee
	Sondes     []string // de ces machines : passeront en échec
	PlusSondes int
	Aveugles   []aveugle // relevés ou sondes faits par un collecteur arrêté
	PlusAveu   int
	Copies     []string // endroits de sauvegarde arrêtés
	NbCopies   int      // VM et machines qui y ont une copie
	Taches     []tachePrevue
	PlusTaches int
	Roles      []string
	Besoins    []besoin // ce dont elle a besoin elle-même
	Incomplet  bool
}

func (v vueImpact) Rien() bool {
	return len(v.Tombent)+len(v.Invites)+len(v.Conteneurs)+len(v.Apps)+len(v.Aveugles)+len(v.Copies)+len(v.Roles) == 0
}

func (c *Console) pageImpact(q *req) {
	m, ok := c.machine(q)
	if !ok || m.Statut != "approuvee" {
		c.rendreCode(q, http.StatusNotFound, "introuvable", "Machine introuvable", "machines", nil)
		return
	}
	ctx, lectures := suivreLectures(q.r.Context())
	q.r = q.r.WithContext(ctx) // relevesTaches note aussi ses lectures ratées
	p := c.lireParcLie(ctx, q)
	v := vueImpact{M: m, Tombent: p.tombentAvec(m.Nom), Besoins: p.hauts[m.Nom]}
	noms := []string{m.Nom}
	tombees := map[string]bool{m.Nom: true}
	for _, x := range v.Tombent {
		noms = append(noms, x.Nom)
		tombees[x.Nom] = true
	}
	v.Tombent, v.Plus = borner(v.Tombent, impactListeMax)
	for _, n := range noms {
		var ns []string
		for _, inv := range p.invites[n] {
			if inv.enMarche {
				ns = append(ns, premierTexte(inv.nom, inv.id))
			}
		}
		v.NbInvites += len(ns)
		v.Invites = ajouterGroupe(v.Invites, n, ns)
		v.NbCts += len(p.conteneurs[n])
		v.Conteneurs = ajouterGroupe(v.Conteneurs, n, p.conteneurs[n])
	}
	sondes, err := flotte.LireSondes(ctx, c.db)
	c.lectureRatee(ctx, "si cette machine s'arrête", err)
	surTombee := map[string]bool{}
	for _, s := range sondes {
		switch {
		case s.Pause:
		case tombees[s.Depuis]:
			v.Aveugles = append(v.Aveugles, aveugle{q.Tf("sonde %s", s.Nom), "/probes?sonde=" + url.QueryEscape(s.Nom)})
		case tombees[s.Machine]:
			surTombee[s.Nom] = true
			v.Sondes = append(v.Sondes, s.Nom)
		}
	}
	for _, n := range noms {
		if p.machines[n].Type == "collecteur" {
			es, err := flotte.EquipementsDe(ctx, c.db, p.machines[n].ID)
			c.lectureRatee(ctx, "si cette machine s'arrête", err)
			for _, e := range es {
				if !tombees[e.Nom] {
					v.Aveugles = append(v.Aveugles, aveugle{e.Nom, lienMachine(e.Nom)})
				}
			}
		}
	}
	slices.SortFunc(v.Sondes, comparerNaturel)
	slices.SortFunc(v.Aveugles, func(a, b aveugle) int { return comparerNaturel(a.Nom, b.Nom) })
	v.Sondes, v.PlusSondes = borner(v.Sondes, impactListeMax)
	v.Aveugles, v.PlusAveu = borner(v.Aveugles, impactListeMax)
	svcs, err := servicesmetier.Lire(ctx, c.db)
	c.lectureRatee(ctx, "si cette machine s'arrête", err)
	v.Apps = appsTouchees(svcs, tombees, surTombee)

	det, _ := c.relevesTaches(q, "")
	v.Copies, v.NbCopies = copiesChez(c.copiesSauv(ctx, q, det), tombees)
	mots := taches.LireMots(ctx, c.db)
	for _, d := range det {
		if x := d.Releve.Prochaine; tombees[d.Machine] && x.After(q.t) && x.Before(q.t.Add(24*time.Hour)) && taches.EstSauvegarde(taches.Tache{Source: d.Source, Nom: d.Nom}, mots) {
			v.Taches = append(v.Taches, tachePrevue{d.Machine, d.Affiche(), x})
		}
	}
	slices.SortFunc(v.Taches, func(a, b tachePrevue) int {
		return cmp.Or(a.Quand.Compare(b.Quand), comparerNaturel(a.Machine, b.Machine), cmp.Compare(a.Nom, b.Nom))
	})
	v.Taches, v.PlusTaches = borner(v.Taches, 12)
	for _, n := range noms {
		for _, r := range p.roles(n) {
			v.Roles = append(v.Roles, q.Tf(r, n))
		}
	}
	v.Roles, _ = borner(v.Roles, impactListeMax)
	v.Incomplet = lectures.ratee.Load()
	c.rendre(q, "impact", "Si cette machine s'arrête", "machines", v)
}

func borner[T any](l []T, n int) ([]T, int) {
	if len(l) <= n {
		return l, 0
	}
	return l[:n], len(l) - n
}

func ajouterGroupe(gs []groupeNoms, machine string, noms []string) []groupeNoms {
	if len(noms) == 0 || len(gs) >= impactListeMax {
		return gs
	}
	g := groupeNoms{Machine: machine}
	noms = slices.SortedFunc(slices.Values(noms), comparerNaturel)
	g.Noms, g.Plus = borner(noms, impactListeMax)
	return append(gs, g)
}

// appsTouchees : même règle que l'état des applications : en panne si un
// élément clé tombe, dégradée sinon.
func appsTouchees(svcs []servicesmetier.Service, machines, sondes map[string]bool) (out []appTouchee) {
	for _, s := range svcs {
		a := appTouchee{Nom: s.Nom}
		for _, x := range s.Composants {
			hote, _, _ := strings.Cut(x.Nom, "/")
			if x.Sorte == servicesmetier.Machine && machines[x.Nom] || x.Sorte == servicesmetier.Conteneur && machines[hote] ||
				x.Sorte == servicesmetier.Sonde && sondes[x.Nom] {
				a.Causes = append(a.Causes, x.Nom)
				a.Panne = a.Panne || x.Cle
			}
		}
		if len(a.Causes) > 0 {
			out = append(out, a)
		}
	}
	slices.SortStableFunc(out, func(a, b appTouchee) int { return cmp.Or(b2i(b.Panne)-b2i(a.Panne), comparerNaturel(a.Nom, b.Nom)) })
	return out
}

// copiesChez : serveurs de sauvegarde PBS arrêtés, et ce qui y a une copie.
func copiesChez(copies []copieVM, machines map[string]bool) (lieux []string, nb int) {
	for _, x := range copies {
		la := false
		for _, l := range x.lieux {
			if machines[l.machine] && strings.Contains(l.cle, "|pbs|") {
				la = true
				if !slices.Contains(lieux, l.nom) {
					lieux = append(lieux, l.nom)
				}
			}
		}
		nb += b2i(la)
	}
	slices.SortFunc(lieux, comparerNaturel)
	return lieux, nb
}

// roles : services dont tout le réseau a besoin, d'après les ports ouverts.
func (p *parcLie) roles(nom string) (out []string) {
	po := p.ports[nom]
	if po[53] {
		out = append(out, "%s répond aux demandes DNS : sans un autre DNS, plus aucun nom ne marche.")
	}
	if po[88] && po[389] {
		out = append(out, "%s tient l'annuaire Active Directory : sans un autre contrôleur, plus d'ouverture de session.")
	} else if po[389] || po[636] {
		out = append(out, "%s tient un annuaire LDAP : les connexions qui en dépendent seront refusées.")
	}
	if slices.ContainsFunc(p.conteneurs[nom], func(n string) bool { return strings.Contains(strings.ToLower(n), "mirador-server") }) {
		out = append(out, "%s fait tourner Mirador : plus de surveillance ni d'alerte pendant l'arrêt.")
	}
	return out
}
