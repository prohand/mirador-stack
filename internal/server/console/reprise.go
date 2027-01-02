// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/servicesmetier"
	"mirador-stack/internal/server/taches"
	"mirador-stack/internal/server/texte"
)

// Dossier de reprise (SPEC § 502) : dans quel ordre tout rallumer, avec les
// adresses, les copies et les notes. À imprimer ou à télécharger d'avance :
// mirador peut être en panne lui aussi. Lecture seule.

const (
	cheminReprise       = "/recovery"
	cleReprise          = "reprise"
	consignesMax        = 4000 // caractères
	repriseNomsMax      = 12
	repriseMachinesMax  = 1000
	repriseVieux        = 90 * 24 * time.Hour
	actionReprise       = "reprise_telechargee"
	actionExport        = "export_configuration"
	etapeReste          = 6
	repriseTexteType    = "text/plain; charset=utf-8"
	repriseLargeurTitre = 60
)

// etapesReprise : dans l'ordre, à partir de 1.
var etapesReprise = []string{"Courant et réseau", "Stockage", "Hôtes des VM", "DNS et annuaire", "Bases de données", "Le reste"}

type copieReprise struct {
	Ou string
	Le string // date écrite en entier : le papier vieillit
	t  time.Time
}

type machineReprise struct {
	N               int
	Nom, IP, Modele string
	Systeme         string
	Besoins         []besoin
	Invites         groupeNoms
	Conteneurs      groupeNoms
	Copies          []copieReprise
	Notes           string
	Choix           int // étape choisie par l'administrateur, 0 : aucune
}

type etapeReprise struct {
	Titre    string
	Machines []machineReprise
}

type siteReprise struct {
	Nom    string
	Etapes []etapeReprise
}

type vueReprise struct {
	Fait       string
	Sites      []siteReprise
	Machines   int
	Plus       int
	Apps       []servicesmetier.Service
	Consignes  string
	EtapesNoms []string
	Dernier    int64 // dernier téléchargement (s), 0 : jamais
	Vieux      bool
	Incomplet  bool
}

type reglageReprise struct {
	Consignes string `json:"consignes,omitempty"`
}

// hebergeSur : nom tourne-t-elle (de proche en proche) sur hote ?
func (p *parcLie) hebergeSur(nom, hote string) bool {
	for range 10 { // VM dans une VM : jamais plus de quelques niveaux
		haut := ""
		for _, b := range p.hauts[nom] {
			if b.Raison == lienHote {
				haut = b.Avec
			}
		}
		if haut == "" {
			return false
		}
		if haut == hote {
			return true
		}
		nom = haut
	}
	return false
}

// avant : machines à rallumer avant nom. Un hôte passe avant sa propre VM,
// même quand cette VM lui donne son réseau ou son stockage.
func (p *parcLie) avant(nom string) (out []string) {
	for _, b := range p.hauts[nom] {
		if !p.hebergeSur(b.Avec, nom) {
			out = append(out, b.Avec)
		}
	}
	return out
}

// etapeDe : d'après ce que fait la machine, sans regarder les autres.
func (p *parcLie) etapeDe(nom string) int {
	heberge := false
	partage := false
	surHote := false
	for _, b := range p.bas[nom] {
		heberge = heberge || b.Raison == lienHote
		partage = partage || b.Raison == lienPartage
	}
	for _, b := range p.hauts[nom] {
		surHote = surHote || b.Raison == lienHote
	}
	po := p.ports[nom]
	un := func(ports ...int) bool { return slices.ContainsFunc(ports, func(n int) bool { return po[n] }) }
	switch g := p.genres[nom]; {
	case p.sortes[nom] == "onduleur" || !surHote && (g == genreRouteur || g == genreSwitch || g == genreBorne):
		return 1
	case g == genreRouteur: // routeur en VM : juste après son hôte, avant les autres
		return 3
	case (partage || p.sortes[nom] == "synology") && !heberge:
		return 2
	case heberge || len(p.invites[nom]) > 0:
		return 3
	case un(53, 389, 636):
		return 4
	case un(3306, 5432, 1433, 1521, 27017):
		return 5
	}
	return etapeReste
}

// ordre : étape de chaque machine (jamais avant ce dont elle a besoin), puis
// l'ordre dans l'étape. choix : étapes fixées par l'administrateur.
func (p *parcLie) ordre(choix map[string]int) (noms []string, etapes map[string]int) {
	etapes = map[string]int{}
	tous := make([]string, 0, len(p.machines))
	avant := map[string][]string{}
	for nom := range p.machines {
		tous = append(tous, nom)
		avant[nom] = p.avant(nom)
		if etapes[nom] = p.etapeDe(nom); choix[nom] > 0 {
			etapes[nom] = choix[nom]
		}
	}
	slices.SortFunc(tous, comparerNaturel)
	for change := true; change; { // chaque tour monte au moins une étape, bornée à 6
		change = false
		for _, nom := range tous {
			for _, h := range avant[nom] {
				if choix[nom] == 0 && etapes[h] > etapes[nom] {
					etapes[nom], change = etapes[h], true
				}
			}
		}
	}
	vus := map[string]bool{}
	var poser func(string)
	poser = func(nom string) {
		if vus[nom] {
			return
		}
		vus[nom] = true
		for _, h := range avant[nom] {
			poser(h)
		}
		noms = append(noms, nom)
	}
	for _, nom := range tous {
		poser(nom)
	}
	slices.SortStableFunc(noms, func(a, b string) int {
		return cmp.Or(etapes[a]-etapes[b], b2i(p.sortes[b] == "onduleur")-b2i(p.sortes[a] == "onduleur")) // le courant d'abord
	})
	return noms, etapes
}

func (c *Console) lireReprise(ctx context.Context) (r reglageReprise) {
	var brut string
	if c.db.QueryRowContext(ctx, `SELECT valeur FROM reglages WHERE cle = ?`, cleReprise).Scan(&brut) == nil {
		_ = json.Unmarshal([]byte(brut), &r)
	}
	return r
}

// copiesParNom : où sont les copies de chaque machine ou VM (nom en
// minuscules) et la date de la dernière réussie.
func (c *Console) copiesParNom(ctx context.Context, q *req, det map[string]*taches.Detectee, jour func(time.Time) string) (map[string][]copieReprise, error) {
	out := map[string][]copieReprise{}
	for _, x := range c.copiesSauv(ctx, q, det) {
		if x.tri == copieAncienne {
			continue // VM sans doute supprimée
		}
		k := strings.ToLower(x.Nom)
		for _, l := range x.lieux {
			out[k] = append(out[k], copieReprise{Ou: l.nom, Le: jour(l.le), t: l.le})
		}
	}
	// Sauvegardes faites par la machine elle-même (restic, borg…).
	mots := taches.LireMots(ctx, c.db)
	var cles []string
	for cle, d := range det {
		if d.Source != "pve" && d.Source != "pbs" && taches.EstSauvegarde(taches.Tache{Source: d.Source, Nom: d.Nom}, mots) {
			cles = append(cles, cle)
		}
	}
	slices.Sort(cles)
	hist, err := taches.Historiques(ctx, c.db, cles, 60)
	for _, cle := range cles {
		var le time.Time
		for _, e := range avecDerniere(hist[cle], det[cle].Releve) {
			if e.Code == 0 && e.Fin.After(le) {
				le = e.Fin
			}
		}
		k := strings.ToLower(det[cle].Machine)
		out[k] = append(out[k], copieReprise{Ou: det[cle].Affiche(), Le: jour(le), t: le})
	}
	// La plus récente d'abord, une fois toutes les copies réunies.
	for _, l := range out {
		slices.SortStableFunc(l, func(a, b copieReprise) int { return b.t.Compare(a.t) })
	}
	return out, err
}

func (c *Console) donneesReprise(ctx context.Context, q *req) vueReprise {
	p := c.lireParcLie(ctx, q)
	loc := fuseau.Load()
	jour := func(t time.Time) string {
		if t.IsZero() {
			return q.T("jamais réussie")
		}
		return nouvelleDateFin(t.In(loc), t).Jour(q.l)
	}
	v := vueReprise{Fait: jour(q.t) + " " + q.t.In(loc).Format("15:04"), Consignes: c.lireReprise(ctx).Consignes}
	for _, e := range etapesReprise {
		v.EtapesNoms = append(v.EtapesNoms, q.T(e))
	}
	choix, err := flotte.EtapesReprise(ctx, c.db)
	c.lectureRatee(ctx, "dossier de reprise", err)
	notes, err := flotte.ToutesNotes(ctx, c.db)
	c.lectureRatee(ctx, "dossier de reprise", err)
	inv := map[string]inventaireMachine{}
	parc, _ := c.inventaireParc(ctx, q.t, q.l)
	for _, x := range parc {
		inv[x.Machine] = x
	}
	det, _ := c.relevesTaches(q, "") // illisibles : noté dans ctx, dit en tête du dossier
	copies, err := c.copiesParNom(ctx, q, det, jour)
	c.lectureRatee(ctx, "dossier de reprise", err)
	noms, etapes := p.ordre(choix)
	noms, v.Plus = borner(noms, repriseMachinesMax)
	v.Machines = len(noms)
	sites := map[string]*siteReprise{}
	var liste []string
	for _, nom := range noms {
		m := p.machines[nom]
		s := sites[m.Site]
		if s == nil {
			s = &siteReprise{Nom: m.Site}
			sites[m.Site] = s
			liste = append(liste, m.Site)
		}
		titre := etapesReprise[etapes[nom]-1]
		if n := len(s.Etapes); n == 0 || s.Etapes[n-1].Titre != titre {
			s.Etapes = append(s.Etapes, etapeReprise{Titre: titre})
		}
		ips, _ := borner(p.ips[nom], 3)
		x := machineReprise{Nom: nom, IP: strings.Join(ips, ", "), Modele: inv[nom].Materiel(), Systeme: inv[nom].Systeme, Besoins: p.hauts[nom],
			Notes: notes[nom], Copies: copies[strings.ToLower(nom)], Choix: choix[nom]}
		if v := p.nomVM[nom]; v != "" { // la VM porte un autre nom chez l'hôte
			x.Copies = append(slices.Clone(copies[strings.ToLower(v)]), x.Copies...)
		}
		cts := slices.SortedFunc(slices.Values(p.conteneurs[nom]), comparerNaturel)
		x.Conteneurs.Noms, x.Conteneurs.Plus = borner(cts, repriseNomsMax)
		var vms []string
		for _, i := range p.invites[nom] {
			n := premierTexte(i.nom, i.id)
			if cs := copies[strings.ToLower(i.nom)]; len(cs) > 0 && i.nom != "" {
				n += " (" + q.Tf("copie %s, %s", cs[0].Ou, cs[0].Le) + ")"
			}
			vms = append(vms, n)
		}
		x.Invites.Noms, x.Invites.Plus = borner(slices.SortedFunc(slices.Values(vms), comparerNaturel), impactListeMax)
		e := &s.Etapes[len(s.Etapes)-1]
		e.Machines = append(e.Machines, x)
	}
	slices.SortFunc(liste, func(a, b string) int { return cmp.Or(b2i(a == "")-b2i(b == ""), comparerNaturel(a, b)) })
	for _, nom := range liste {
		n := 0
		for i := range sites[nom].Etapes {
			for j := range sites[nom].Etapes[i].Machines {
				n++
				sites[nom].Etapes[i].Machines[j].N = n
			}
		}
		v.Sites = append(v.Sites, *sites[nom])
	}
	v.Apps, err = servicesmetier.Lire(ctx, c.db)
	c.lectureRatee(ctx, "dossier de reprise", err)
	return v
}

func (c *Console) pageReprise(q *req) {
	ctx, lectures := suivreLectures(q.r.Context())
	q.r = q.r.WithContext(ctx)
	v := c.donneesReprise(ctx, q)
	v.Incomplet = lectures.ratee.Load()
	if q.r.URL.Query().Get("format") == "txt" {
		if err := Auditer(ctx, c.db, q.qui(), actionReprise, "", "", "", q.ip.String(), q.t); err != nil {
			c.journal.Warn("dossier de reprise : audit", "err", err)
		}
		q.w.Header().Set("Content-Type", repriseTexteType)
		q.w.Header().Set("Content-Disposition", `attachment; filename="mirador-reprise-`+q.t.In(fuseau.Load()).Format(time.DateOnly)+`.txt"`)
		_, _ = q.w.Write([]byte(texteReprise(q, v)))
		return
	}
	v.Dernier = c.dernierAudit(ctx, actionReprise)
	v.Vieux = v.Dernier > 0 && q.t.Sub(time.Unix(v.Dernier, 0)) > repriseVieux
	c.rendre(q, "reprise", "Dossier de reprise", "machines", v)
}

// sqlDernierAudit : lu dans l'index « audit_dernier », qui ne range que les
// actions demandées ici (migration 0094) : en ajouter une l'agrandit aussi.
const sqlDernierAudit = `SELECT COALESCE(MAX(le), 0) FROM audit WHERE action = ?`

// dernierAudit : dernière fois qu'une action a été faite ; 0 : jamais.
func (c *Console) dernierAudit(ctx context.Context, action string) (le int64) {
	_ = c.db.QueryRowContext(ctx, sqlDernierAudit, action).Scan(&le)
	return le
}

// texteReprise : le même contenu, lisible sur n'importe quel appareil.
func texteReprise(q *req, v vueReprise) string {
	var b strings.Builder
	ligne := func(f string, a ...any) { fmt.Fprintf(&b, f+"\n", a...) }
	// Fins de ligne de Windows : lisible aussi dans le Bloc-notes.
	bloc := func(marge, s string) {
		for l := range strings.SplitSeq(s, "\n") {
			ligne("%s%s", marge, l)
		}
	}
	champ := func(titre string, vals []string, plus int) {
		if len(vals) == 0 {
			return
		}
		s := texte.Ligne(strings.Join(vals, ", "), 4000) // noms venus des machines
		if plus > 0 {
			s += " " + q.Tf("et %d de plus", plus)
		}
		ligne("    %s%s%s", q.T(titre), q.T(" : "), s)
	}
	ligne("%s", strings.ToUpper(q.T("Dossier de reprise")))
	ligne("%s", q.Tf("Écrit par Mirador le %s", v.Fait))
	if v.Incomplet {
		ligne("%s", q.T("Attention : une lecture a échoué, ce dossier est peut-être incomplet."))
	}
	if v.Consignes != "" {
		ligne("\n%s\n%s", q.T("Consignes"), strings.Repeat("=", repriseLargeurTitre))
		bloc("", v.Consignes)
	}
	for _, s := range v.Sites {
		if len(v.Sites) > 1 || s.Nom != "" {
			ligne("\n%s%s%s\n%s", q.T("Site"), q.T(" : "), premierTexte(s.Nom, q.T("Sans site")), strings.Repeat("=", repriseLargeurTitre))
		}
		for _, e := range s.Etapes {
			ligne("\n%s\n%s", q.T(e.Titre), strings.Repeat("-", repriseLargeurTitre))
			for _, m := range e.Machines {
				ligne("[ ] %d. %s", m.N, m.Nom)
				for _, x := range []struct {
					titre, val string
				}{{"Adresse", m.IP}, {"Matériel", m.Modele}, {"Système", m.Systeme}} {
					if x.val != "" {
						champ(x.titre, []string{x.val}, 0)
					}
				}
				var bs, cs []string
				for _, x := range m.Besoins {
					bs = append(bs, q.Tf(x.Texte(), x.Avec))
				}
				for _, x := range m.Copies {
					cs = append(cs, x.Ou+" ("+x.Le+")")
				}
				champ("Dépend de", bs, 0)
				champ("VM", m.Invites.Noms, m.Invites.Plus)
				champ("Conteneurs", m.Conteneurs.Noms, m.Conteneurs.Plus)
				champ("Copies", cs, 0)
				if m.Notes != "" {
					ligne("    %s", strings.TrimRight(q.T("Notes")+q.T(" : "), " "))
					bloc("      ", m.Notes)
				}
			}
		}
	}
	if len(v.Apps) > 0 {
		ligne("\n%s\n%s", q.T("À vérifier à la fin"), strings.Repeat("=", repriseLargeurTitre))
		for _, a := range v.Apps {
			ligne("[ ] %s", a.Nom)
		}
	}
	return strings.ReplaceAll(b.String(), "\n", "\r\n")
}

func (c *Console) postReprise(q *req) {
	ctx, f := q.r.Context(), champs{q}
	var err error
	ok, vers := "", cheminReprise
	switch f.texte("action") {
	case "etape":
		n, errN := strconv.Atoi(f.texte("etape"))
		if errN != nil || n < 0 || n > len(etapesReprise) {
			err = errors.New("étape inconnue")
			break
		}
		err = flotte.ChoisirEtapeReprise(ctx, c.db, f.texte("machine"), n, q.qui(), q.t)
		ok = "étape enregistrée"
	case "consignes":
		err = c.ecrireConsignes(ctx, q, q.r.PostFormValue("reprise_consignes"))
		ok, vers = "consignes enregistrées", vers+"#consignes"
	default:
		err = errors.New("action inconnue")
	}
	c.retour(q, vers, err, ok)
}

func (c *Console) ecrireConsignes(ctx context.Context, q *req, s string) error {
	s = strings.TrimSpace(strings.ToValidUTF8(strings.ReplaceAll(s, "\r\n", "\n"), ""))
	n := utf8.RuneCountInString(s)
	if n > consignesMax {
		return fmt.Errorf("consignes trop longues : %d caractères, %d au plus", n, consignesMax)
	}
	if strings.ContainsFunc(s, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' }) {
		return errors.New("consignes : caractère de contrôle refusé")
	}
	b, _ := json.Marshal(reglageReprise{Consignes: s})
	if _, err := c.db.ExecContext(ctx, `INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, ?, ?, ?)
		ON CONFLICT(cle) DO UPDATE SET valeur = excluded.valeur, modifie_le = excluded.modifie_le, modifie_par = excluded.modifie_par`,
		cleReprise, string(b), q.t.Unix(), q.qui()); err != nil {
		return err
	}
	_ = Auditer(ctx, c.db, q.qui(), "reprise_consignes", "", "", fmt.Sprintf("%d caractères", n), q.ip.String(), q.t)
	return nil
}
