// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/http"
	"sort"
	"strings"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
)

// Écran mural (/wall) : SPEC § 31, § 37.3, § 235.
//
// Mêmes données que la vue d'ensemble, puis, propre au mur :
//   - ?site=Paris : un seul site (compteurs, bandeau, alertes, machines) ;
//     un site inconnu est ignoré (tous les sites) ;
//   - tous les sites, s'il y en a au moins 2 : machines rangées par site,
//     les sites qui ont un souci d'abord (SPEC § 235.8) ;
//   - texte des alertes dans la tuile de chaque machine ; la liste du haut
//     ne garde que les alertes sans tuile (serveur, applications…) ;
//   - noms dans l'ordre naturel (srv-9 avant srv-10, SPEC § 235.7).

// donneesMur : données de la page.
type donneesMur struct {
	donneesAccueil
	Heure, Jour string
	NbSaines    int // machines sans souci (compteur montré quand elles ne tiennent plus)
	// Site choisi ("" : tous) et liste des sites (choix en haut de la page).
	Site       string
	ChoixSites []string
	// Groupes : un bloc par site (tous les sites, au moins 2) ; vide sinon.
	Groupes []groupeMur
	// AlertesMachine : alertes à montrer dans la tuile de chaque machine.
	AlertesMachine map[string][]resumeAlerte
	// AutresAlertes : alertes sans tuile sur cette page (liste du haut).
	AutresAlertes []resumeAlerte
	// AlertesEnTuile : au moins une alerte est dans une tuile (titre de la
	// liste : « Autres alertes en cours »).
	AlertesEnTuile bool
}

// groupeMur : les machines d'un site.
type groupeMur struct {
	Nom                   string // "" : machines sans site
	Machines              []ligneParc
	NbARegarder, NbSaines int
	Classe                string // erreur, attention ou ok (couleur du titre)
	pire                  int    // rang de la pire machine (0 critique … 3 en ligne)
}

func (c *Console) pageMur(q *req) {
	d := c.donneesAccueil(q)
	m := donneesMur{Heure: q.t.In(fuseau.Load()).Format("15:04"), Jour: strings.TrimSpace(libelleJourCourt(q.l, q.t))}

	// Sites connus (ordre naturel) ; un site demandé mais inconnu est ignoré.
	vus := map[string]bool{}
	for _, l := range d.Parc {
		if l.Site != "" && !vus[l.Site] {
			vus[l.Site] = true
			m.ChoixSites = append(m.ChoixSites, l.Site)
		}
	}
	sort.Slice(m.ChoixSites, func(i, j int) bool { return comparerNaturel(m.ChoixSites[i], m.ChoixSites[j]) < 0 })
	if s := q.r.URL.Query().Get("site"); vus[s] {
		m.Site = s
		c.filtrerSite(q, &d, s)
	}

	// Copie triée : gravité comme la vue d'ensemble, puis ordre naturel.
	d.Parc = append([]ligneParc(nil), d.Parc...)
	sort.SliceStable(d.Parc, func(i, j int) bool {
		if d.Parc[i].rang != d.Parc[j].rang {
			return d.Parc[i].rang < d.Parc[j].rang
		}
		return comparerNaturel(d.Parc[i].Nom, d.Parc[j].Nom) < 0
	})
	for _, l := range d.Parc {
		if !l.ARegarderMur() {
			m.NbSaines++
		}
	}

	// Alertes : dans la tuile de leur machine, sinon dans la liste du haut.
	tuiles := map[string]bool{}
	for _, l := range d.Parc {
		tuiles[l.Nom] = true
	}
	m.AlertesMachine = map[string][]resumeAlerte{}
	for _, a := range d.Alertes {
		if tuiles[a.Machine] {
			m.AlertesMachine[a.Machine] = append(m.AlertesMachine[a.Machine], a)
			m.AlertesEnTuile = true
		} else {
			m.AutresAlertes = append(m.AutresAlertes, a)
		}
	}

	// Bandeau « N alertes critiques » : la vue d'ensemble renvoie à « la
	// liste plus bas », qui n'a plus ces alertes sur le mur : on nomme les
	// machines (ou les règles sans machine).
	if b := &d.R.Bandeau; b.Lien == "/alerts" && b.Classe == "erreur" {
		var noms []string
		for _, a := range d.Alertes {
			if a.Gravite == alertes.Critique && a.Etat == "active" && a.Sourdine == "" {
				n := a.Machine
				if n == "" {
					n = i18n.T(q.l, libelleRegle(a.Regle))
				}
				if !contient(noms, n) {
					noms = append(noms, n)
				}
			}
		}
		if len(noms) > 0 {
			b.Texte = resumeNomsL(q.l, noms) + modeOmbreL(q.l, d.Mode)
		}
	}

	// Un bloc par site, quand on regarde tous les sites et qu'il y en a 2 ou plus.
	if m.Site == "" && len(m.ChoixSites) >= 2 {
		m.Groupes = grouperParSite(d.Parc)
	}
	m.donneesAccueil = d
	q.w.Header().Set("Cache-Control", "no-store")
	c.gab(q.l).executer(q.w, http.StatusOK, "ecran", Page{Titre: q.T("Écran mural"), Utilisateur: q.u.Nom, CSRF: q.s.CSRF,
		Version: c.opt.Version, D: m})
}

// filtrerSite : ne garde que les machines du site, leurs alertes et les
// compteurs qui en découlent ; le bandeau est recalculé sur ce site.
// Alertes sans machine du site (serveur, applications) : retirées.
func (c *Console) filtrerSite(q *req, d *donneesAccueil, site string) {
	du := map[string]bool{}
	var parc []ligneParc
	for _, l := range d.Parc {
		if l.Site == site {
			parc = append(parc, l)
			du[l.Nom] = true
		}
	}
	garder := func(l []resumeAlerte) []resumeAlerte {
		var out []resumeAlerte
		for _, a := range l {
			if du[a.Machine] {
				out = append(out, a)
			}
		}
		return out
	}
	d.Parc = parc
	d.Alertes, d.Prises, d.Masquees, d.Attente = garder(d.Alertes), garder(d.Prises), garder(d.Masquees), garder(d.Attente)
	d.Machines, d.Muettes = len(parc), 0
	for _, l := range parc {
		if l.Muette {
			d.Muettes++
		}
	}
	// Compteurs : même calcul que donneesAccueil, sur les alertes du site.
	d.Critiques, d.Avertissements, d.Infos = 0, 0, 0
	for _, a := range d.Alertes {
		if a.Etat != "active" || a.Sourdine != "" {
			continue
		}
		switch a.Gravite {
		case alertes.Critique:
			d.Critiques++
		case alertes.Avertissement:
			d.Avertissements++
		default:
			d.Infos++
		}
	}
	d.Actives = d.Critiques + d.Avertissements + d.Infos
	var sites = d.Sites[:0:0]
	for _, s := range d.Sites {
		if s.Site == site {
			sites = append(sites, s)
		}
	}
	d.Sites = sites
	d.R = c.regarderAccueilL(q.r.Context(), q.l, d, c.majEchecs(q.r.Context()), q.t)
}

// grouperParSite : un groupe par site ; les sites avec une machine à
// regarder d'abord (le plus grave en tête), puis par nom ; « sans site » en
// dernier à gravité égale. Les machines gardent leur ordre (déjà trié).
func grouperParSite(parc []ligneParc) []groupeMur {
	index := map[string]int{}
	var gs []groupeMur
	for _, l := range parc {
		i, ok := index[l.Site]
		if !ok {
			i = len(gs)
			index[l.Site] = i
			gs = append(gs, groupeMur{Nom: l.Site, pire: 3})
		}
		g := &gs[i]
		g.Machines = append(g.Machines, l)
		if l.ARegarderMur() {
			g.NbARegarder++
		} else {
			g.NbSaines++
		}
		if l.rang < g.pire {
			g.pire = l.rang
		}
		switch {
		case l.Muette || l.ClasseEtat == "erreur":
			g.Classe = "erreur"
		case l.ARegarderMur() && g.Classe != "erreur":
			g.Classe = "attention"
		}
	}
	for i := range gs {
		if gs[i].Classe == "" {
			gs[i].Classe = "ok"
		}
	}
	sort.SliceStable(gs, func(i, j int) bool {
		a, b := gs[i], gs[j]
		if (a.NbARegarder > 0) != (b.NbARegarder > 0) {
			return a.NbARegarder > 0
		}
		if a.NbARegarder > 0 && a.pire != b.pire {
			return a.pire < b.pire
		}
		if (a.Nom == "") != (b.Nom == "") {
			return b.Nom == ""
		}
		return comparerNaturel(a.Nom, b.Nom) < 0
	})
	return gs
}

func contient(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

// ARegarderMur : machine montrée en grande tuile, en tête de l'écran mural
// (SPEC § 235.3) : muette, en alerte, ou disque plein bientôt.
func (l ligneParc) ARegarderMur() bool {
	return l.Muette || l.ClasseEtat != "ok" || l.PleinUrgent || l.DisquePlein
}

// comparerNaturel : ordre « naturel » de deux noms, sans tenir compte des
// majuscules : les suites de chiffres sont comparées comme des nombres
// (« srv-9 » < « srv-10 » < « srv-100 »). Résultat -1, 0 ou 1.
func comparerNaturel(a, b string) int {
	a, b = strings.ToLower(a), strings.ToLower(b)
	for a != "" && b != "" {
		if chiffre(a[0]) && chiffre(b[0]) {
			na, nb := longueurChiffres(a), longueurChiffres(b)
			// Zéros de tête ignorés pour la valeur : « 007 » = « 7 ».
			va, vb := strings.TrimLeft(a[:na], "0"), strings.TrimLeft(b[:nb], "0")
			if len(va) != len(vb) {
				return comparerEntiers(len(va), len(vb))
			}
			if r := strings.Compare(va, vb); r != 0 {
				return r
			}
			a, b = a[na:], b[nb:]
			continue
		}
		if a[0] != b[0] {
			return comparerEntiers(int(a[0]), int(b[0]))
		}
		a, b = a[1:], b[1:]
	}
	return comparerEntiers(len(a), len(b))
}

func chiffre(c byte) bool { return c >= '0' && c <= '9' }

func longueurChiffres(s string) int {
	n := 0
	for n < len(s) && chiffre(s[n]) {
		n++
	}
	return n
}

func comparerEntiers(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}
