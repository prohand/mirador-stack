// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"cmp"
	"context"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/imagesdocker"
	"mirador-stack/internal/server/portsinternet"
)

// Page « Cybersécurité », onglet « À traiter » : âge de chaque point, points
// réglés (SPEC § 396) et rangement par sujet, par gravité ou par machine
// (§ 401).

const (
	rythmePoints    = 10 * time.Minute
	regleApres      = 90 * time.Minute // pas vu depuis : réglé
	ecrirePoint     = 30 * time.Minute // point inchangé : récrit au plus à ce rythme
	rechute         = 24 * time.Hour   // revenu avant : le même point, son âge continue
	gardeRegles     = 30 * unJour      // montrés
	oublierRegles   = 45 * unJour      // gardés : le rapport d'un mois est fait au début du suivant (SPEC § 405)
	maxReglesCyber  = 50               // montrés
	clePointsDepuis = "cyber.points_depuis"
)

// suiviPoints : un passage toutes les dix minutes.
type suiviPoints struct {
	mu sync.Mutex
	le time.Time
}

// pointSuivi : un point tel qu'il est gardé dans la table cyber_points.
type pointSuivi struct {
	Machine, Cle       string
	Gravite, Titre     string
	Objet, Texte       string
	Premiere, Derniere int64
	RegleLe            int64
	AuMoins, Accepte   bool
	ecrire             bool
}

// cleDeSuivi : le même point d'un jour à l'autre. La machine est à part
// (elle peut être renommée) ; un droit ou une liste de plus ne fait pas un
// autre point. Vide : pas suivi (réglage de mirador, simple relevé).
func cleDeSuivi(l ligneCyber) (machine, cle string) {
	if l.Suivi != "" {
		return l.Machine, coupeCle(l.Suivi)
	}
	k := cmp.Or(l.entiere, l.Cle)
	genre, reste, _ := strings.Cut(k, "|")
	switch m := flotte.MachineDeCle(k); {
	case k == "" || genre == "module" || genre == "depart": // un départ à venir n'est pas un point réglé le jour venu
		return "", ""
	case m != "":
		_, reste, _ = strings.Cut(reste, "|")
		switch genre {
		case "ct", "sudo", "sudo-peu":
			reste, _, _ = strings.Cut(reste, "|")
		}
		return m, coupeCle(genre + "|" + reste)
	case genre == "mail" || genre == "mail!" || genre == "listee" || genre == "mail-version":
		objet, _, _ := strings.Cut(reste, "|")
		return "", coupeCle(strings.TrimSuffix(genre, "!") + "|" + objet)
	}
	return "", coupeCle(k)
}

func lirePointsSuivis(ctx context.Context, c *Console, ou string, args ...any) (out []pointSuivi, err error) {
	err = c.parcourirLignes(ctx, `SELECT machine, cle, gravite, titre, objet, texte, premiere, derniere, regle_le, au_moins, accepte FROM cyber_points `+ou, args,
		func(lire func(...any) error) error {
			var p pointSuivi
			err := lire(&p.Machine, &p.Cle, &p.Gravite, &p.Titre, &p.Objet, &p.Texte, &p.Premiere, &p.Derniere, &p.RegleLe, &p.AuMoins, &p.Accepte)
			out = append(out, p)
			return err
		})
	return out, err
}

// tourPointsCyber : note les points présents et ceux qui ont disparu.
func (c *Console) tourPointsCyber(ctx context.Context, t time.Time) {
	c.pointsCyber.mu.Lock()
	defer c.pointsCyber.mu.Unlock()
	if t.Sub(c.pointsCyber.le) < rythmePoints {
		return
	}
	c.pointsCyber.le = t
	if err := c.suivrePoints(ctx, t); err != nil && ctx.Err() == nil {
		c.journal.Warn("cybersécurité : âge des points", "erreur", err)
	}
	if err := c.figerRapport(ctx, t); err != nil && ctx.Err() == nil {
		c.journal.Warn("cybersécurité : rapport du mois", "erreur", err)
	}
	if err := c.tourReseauxSuivis(ctx, t); err != nil && ctx.Err() == nil {
		c.journal.Warn("cybersécurité : réseaux bloqués", "erreur", err)
	}
	c.direDeparts(ctx, t)
	c.direRapport(ctx, t)
}

func (c *Console) suivrePoints(ctx context.Context, t time.Time) error {
	suivi, lectures := suivreLectures(ctx)
	p := c.lirePointsCyber(suivi, t)
	if lectures.ratee.Load() {
		return nil // une lecture a manqué : rien ne dit qu'un point est réglé
	}
	connus, err := lirePointsSuivis(ctx, c, "")
	if err != nil {
		return err
	}
	par := map[[2]string]*pointSuivi{}
	for i := range connus {
		par[[2]string{connus[i].Machine, connus[i].Cle}] = &connus[i]
	}
	var depuis int64
	if _, err := lireJSONReglage(ctx, c.db, clePointsDepuis, &depuis); err != nil {
		return err
	}
	vus := map[[2]string]*pointSuivi{}
	noter := func(g groupeCyber, l ligneCyber, accepte bool) {
		m, k := cleDeSuivi(l)
		if k == "" || l.alerte {
			return // une alerte a déjà son histoire
		}
		id := [2]string{m, k}
		if vus[id] != nil {
			return
		}
		x := par[id]
		if x == nil || x.RegleLe > 0 && t.Unix()-x.RegleLe > int64(rechute.Seconds()) {
			x = &pointSuivi{Machine: m, Cle: k, Premiere: t.Unix(), AuMoins: depuis == 0}
			if !l.Depuis.IsZero() {
				x.Premiere, x.AuMoins = l.Depuis.Unix(), false
			}
		}
		avant := *x
		x.RegleLe, x.Accepte = 0, accepte
		x.Gravite, x.Titre, x.Objet, x.Texte = g.Gravite, g.Titre, couperTexte(l.Objet), couperTexte(l.Texte)
		if x.Texte == "" && len(l.Raisons) == 1 {
			x.Texte = couperTexte(l.Raisons[0].Detail)
		}
		// Rien de neuf : pas d'écriture à chaque passage.
		if *x != avant || t.Unix()-x.Derniere >= int64(ecrirePoint.Seconds()) {
			x.Derniere, x.ecrire = t.Unix(), true
		}
		vus[id] = x
	}
	for _, g := range p.Groupes {
		for _, l := range g.Lignes {
			noter(g, l, false)
		}
	}
	for _, x := range p.masques {
		noter(x.groupe, x.ligne, true)
	}
	// Pas vus : réglés, si on peut le savoir. Une machine muette, une fonction
	// éteinte ou un serveur qui vient de démarrer ne règlent rien.
	muettes, err := c.machinesMuettes(ctx, t)
	if err != nil {
		return err
	}
	jugeable := t.Sub(c.opt.Debut) > regleApres
	eteints := c.genresEteints(ctx)
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // sans effet après Commit
	for _, x := range vus {
		if !x.ecrire {
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO cyber_points(machine, cle, gravite, titre, objet, texte, premiere, derniere, regle_le, au_moins, accepte)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?)`, x.Machine, x.Cle, x.Gravite, x.Titre, x.Objet, x.Texte, x.Premiere, x.Derniere, x.AuMoins, x.Accepte); err != nil {
			return err
		}
	}
	for id, x := range par {
		genre, _, _ := strings.Cut(x.Cle, "|")
		retirer := false
		switch {
		case vus[id] != nil:
			continue
		case x.RegleLe > 0:
			retirer = t.Unix()-x.RegleLe > int64(oublierRegles.Seconds())
		case eteints[genre]:
			retirer = true
		case !jugeable || t.Unix()-x.Derniere < int64(regleApres.Seconds()) || x.Machine != "" && muettes[x.Machine]:
		case x.Accepte:
			retirer = true // plus à traiter depuis longtemps
		default:
			if _, err := tx.ExecContext(ctx, `UPDATE cyber_points SET regle_le = ? WHERE machine = ? AND cle = ?`, t.Unix(), x.Machine, x.Cle); err != nil {
				return err
			}
		}
		if retirer {
			if _, err := tx.ExecContext(ctx, `DELETE FROM cyber_points WHERE machine = ? AND cle = ?`, x.Machine, x.Cle); err != nil {
				return err
			}
		}
	}
	if depuis == 0 {
		if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, ?, ?, 'mirador')`,
			clePointsDepuis, t.Unix(), t.Unix()); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func couperTexte(s string) string {
	if r := []rune(s); len(r) > 200 {
		return string(r[:200]) + "…"
	}
	return s
}

// machinesMuettes : machines dont plus rien n'arrive depuis un quart d'heure
// (et celles qu'on ne connaît plus : suppression en cours).
func (c *Console) machinesMuettes(ctx context.Context, t time.Time) (map[string]bool, error) {
	out := map[string]bool{}
	return out, c.parcourirLignes(ctx, `SELECT nom, max(vu_le, battement_le) FROM machines`, nil, func(lire func(...any) error) error {
		var nom string
		var le int64
		err := lire(&nom, &le)
		out[nom] = t.Unix()-le > 15*60
		return err
	})
}

// genresEteints : points d'une fonction éteinte. Ils partent sans être
// comptés « réglés ».
func (c *Console) genresEteints(ctx context.Context) map[string]bool {
	internet, err := portsinternet.Lire(ctx, c.db)
	return map[string]bool{"faille": !c.CVEActive(), "certif": !c.CertificatsActifs(), "img": !c.ImagesActives(),
		"sauv": !c.sauvegardesActif(), "sauv-vm": !c.sauvegardesActif(), "sauv-une": !c.sauvegardesActif(), "sauv-rien": !c.sauvegardesActif(), "net": err == nil && len(internet) == 0, "support": !c.echeancesActif()}
}

// datesPoints : « depuis 12 j » sur chaque ligne montrée.
func (c *Console) datesPoints(ctx context.Context, l i18n.Langue, d *PointsCyber, t time.Time) {
	ls, err := lirePointsSuivis(ctx, c, "WHERE regle_le = 0")
	c.lectureRatee(ctx, "cybersécurité : âge des points", err)
	par := map[[2]string]pointSuivi{}
	for _, x := range ls {
		par[[2]string{x.Machine, x.Cle}] = x
	}
	for i := range d.Groupes {
		for j := range d.Groupes[i].Lignes {
			x := &d.Groupes[i].Lignes[j]
			debut, auMoins := x.Depuis, false
			if debut.IsZero() {
				m, k := cleDeSuivi(*x)
				p, vu := par[[2]string{m, k}]
				if !vu || k == "" {
					continue
				}
				debut, auMoins = time.Unix(p.Premiere, 0), p.AuMoins
			}
			age := t.Sub(debut)
			texte := i18n.Valeur(l, dureeLisible(age))
			switch {
			case auMoins && age < unJour: // premier jour de suivi : on n'en sait rien
			case auMoins:
				x.Age = i18n.Tf(l, "depuis plus de %s", texte)
			case age < time.Hour:
				x.Age = i18n.T(l, "nouveau")
			default:
				x.Age = i18n.Tf(l, "depuis %s", texte)
			}
		}
	}
}

// pointsRegles : réglés depuis trente jours, le plus récent d'abord, et
// combien en tout.
func (c *Console) pointsRegles(ctx context.Context, t time.Time) (ls []pointSuivi, n int) {
	ls, err := lirePointsSuivis(ctx, c, `WHERE regle_le >= ? AND gravite != 'info' ORDER BY regle_le DESC, machine, cle`, t.Add(-gardeRegles).Unix())
	c.lectureRatee(ctx, "cybersécurité : points réglés", err)
	return ls[:min(len(ls), maxReglesCyber)], len(ls)
}

// --- Rangement (SPEC § 401) ----------------------------------------------------------

// sujetsCyber : filtres de l'onglet, dans l'ordre affiché.
var sujetsCyber = []ongletCyber{{"alertes", "Alertes"}, {"traces", "Traces de piratage"}, {"bilan", "Droits et réglages"}, {"acces", "Comptes et accès"}, {"majs", "Mises à jour"}, {"reseau", "Ports et sites"},
	{"conteneurs", "Conteneurs"}, {"domaines", "Domaines et mails"}, {"windows", "Windows"}, {"sauvegardes", "Sauvegardes"}, {"reglages", "À activer"}}

type sujetCyber struct {
	Cle, Nom, Lien string
	N              int
	Gravite        string // la pire
	Actif          bool
}

// blocCyber : les points d'une même gravité, ou d'une même machine.
type blocCyber struct {
	Gravite, Titre string
	Machine        string
	N              int
	Groupes        []groupeCyber
}

// rangementCyber : ce qui est choisi en haut de l'onglet.
type rangementCyber struct {
	Sujet       string
	ParMachine  bool
	Sujets      []sujetCyber
	Blocs       []blocCyber
	LienMachine string // l'autre rangement
	Tous        string // sans filtre
	N           int    // points hors « info », avec le filtre
}

func lienPoints(sujet string, parMachine bool) string {
	v := url.Values{}
	if sujet != "" {
		v.Set("sujet", sujet)
	}
	if parMachine {
		v.Set("par", "machine")
	}
	if len(v) == 0 {
		return "/cybersecurity"
	}
	return "/cybersecurity?" + v.Encode()
}

// choixPoints : filtre et rangement demandés ; une valeur inconnue est ignorée.
func choixPoints(v url.Values) (sujet string, parMachine bool) {
	if s := v.Get("sujet"); slices.ContainsFunc(sujetsCyber, func(x ongletCyber) bool { return x.Cle == s }) {
		sujet = s
	}
	return sujet, v.Get("par") == "machine"
}

func rangerPoints(l i18n.Langue, d PointsCyber, sujet string, parMachine bool) rangementCyber {
	r := rangementCyber{Sujet: sujet, ParMachine: parMachine, LienMachine: lienPoints(sujet, !parMachine), Tous: lienPoints("", parMachine)}
	var gs []groupeCyber
	for _, s := range sujetsCyber {
		x := sujetCyber{Cle: s.Cle, Nom: s.Nom, Lien: lienPoints(s.Cle, parMachine), Gravite: "info", Actif: s.Cle == sujet}
		for _, g := range d.Groupes {
			if g.Sujet != s.Cle {
				continue
			}
			x.N += len(g.Lignes)
			if rangCyber(g.Gravite) < rangCyber(x.Gravite) {
				x.Gravite = g.Gravite
			}
		}
		if x.N > 0 || x.Actif {
			r.Sujets = append(r.Sujets, x)
		}
	}
	for _, g := range d.Groupes {
		if sujet == "" || g.Sujet == sujet {
			gs = append(gs, g)
			if g.Gravite != "info" {
				r.N += len(g.Lignes)
			}
		}
	}
	if parMachine {
		r.Blocs = blocsParMachine(l, gs)
		return r
	}
	for _, b := range []blocCyber{{Gravite: "erreur", Titre: "À traiter d'abord"}, {Gravite: "attention", Titre: "Ensuite"}, {Gravite: "info", Titre: "Pour information"}} {
		for _, g := range gs {
			if g.Gravite == b.Gravite {
				b.Groupes = append(b.Groupes, g)
				b.N += len(g.Lignes)
			}
		}
		if b.N > 0 {
			r.Blocs = append(r.Blocs, b)
		}
	}
	return r
}

// blocsParMachine : un bloc par machine, la plus touchée d'abord ; ce qui n'a
// pas de machine (domaine, site) vient après.
func blocsParMachine(l i18n.Langue, gs []groupeCyber) (out []blocCyber) {
	rang := map[string]int{}
	poids := map[string]int{}
	for _, g := range gs {
		par := map[string][]ligneCyber{}
		for _, x := range g.Lignes {
			par[x.Machine] = append(par[x.Machine], x)
		}
		for m, ls := range par {
			i, vu := rang[m]
			if !vu {
				i = len(out)
				rang[m] = i
				out = append(out, blocCyber{Machine: m, Titre: m, Gravite: g.Gravite})
				if m == "" {
					out[i].Titre = i18n.T(l, "Sans machine : domaines, sites, réglages")
				}
			}
			b := &out[i]
			h := g
			h.Lignes, h.Partout = ls, nil
			b.Groupes = append(b.Groupes, h) // déjà par gravité
			b.N += len(ls)
			if rangCyber(g.Gravite) < rangCyber(b.Gravite) {
				b.Gravite = g.Gravite
			}
			poids[m] += len(ls) * map[string]int{"erreur": 10000, "attention": 100, "info": 1}[g.Gravite]
		}
	}
	slices.SortFunc(out, func(a, b blocCyber) int {
		if (a.Machine == "") != (b.Machine == "") {
			return cmp.Compare(b.Machine, "") - cmp.Compare(a.Machine, "")
		}
		return cmp.Or(cmp.Compare(poids[b.Machine], poids[a.Machine]), comparerNaturel(a.Machine, b.Machine))
	})
	return out
}

// Apercu : premiers noms du groupe, lisibles sans l'ouvrir.
func (g groupeCyber) Apercu() string {
	var noms []string
	for _, l := range g.Lignes {
		n := cmp.Or(l.Machine, l.Objet)
		if n == "" || slices.Contains(noms, n) {
			continue
		}
		if len(noms) == 3 {
			return strings.Join(noms, ", ") + "…"
		}
		noms = append(noms, n)
	}
	return strings.Join(noms, ", ")
}

// lecteurParc : métriques du parc, pour les paquets qui en lisent.
type lecteurParc struct{ c *Console }

// imagesAnciennes : conteneurs dont une image plus récente est publiée,
// « machine|nom » → vrai. Rien si le réglage est décoché.
func (c *Console) imagesAnciennes(ctx context.Context, t time.Time) (out []imagesdocker.Conteneur) {
	if !c.ImagesActives() || c.modulesCaches()["docker"] {
		return nil
	}
	m, err := imagesdocker.Lire(ctx, c.db)
	c.lectureRatee(ctx, "images Docker", err)
	if len(m) == 0 {
		return nil
	}
	cs, err := imagesdocker.Conteneurs(ctx, lecteurParc{c}, t)
	c.lectureRatee(ctx, "images Docker : conteneurs", err)
	for _, x := range cs {
		if m[x.Image].Etat(x) == imagesdocker.Ancienne {
			out = append(out, x)
		}
	}
	return out
}
