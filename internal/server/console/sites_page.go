// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/flotte"
)

// Réglages › Sites, types et groupes, page revue le 21/11 (maquette v2
// validée, SPEC § 107) : un onglet par liste, machines de chaque valeur,
// « Aussi utilisé par », renommer (avec ce qui change), fusionner,
// « Machines… » pour ranger plusieurs machines d'un coup.

// listeMachines : ce qui distingue les trois listes.
type listeMachines struct {
	Cle       string // sites, types, groupes (adresse et formulaires)
	Titre     string // « Sites »
	Un        string // « site » (dans les phrases)
	Etiquette string // site, env, groupe (étiquette des données)
}

var listesMachines = []listeMachines{
	{"sites", "Sites", "site", "site"},
	{"types", "Types de machine", "type", "env"},
	{"groupes", "Groupes de configuration", "groupe", "groupe"},
}

func trouverListe(cle string) (listeMachines, bool) {
	for _, l := range listesMachines {
		if l.Cle == cle {
			return l, true
		}
	}
	return listeMachines{}, false
}

// valeurs : la liste choisie dans ListesMachines.
func (l *ListesMachines) valeurs(cle string) *[]string {
	switch cle {
	case "types":
		return &l.Types
	case "groupes":
		return &l.Groupes
	}
	return &l.Sites
}

// valeurDe : la valeur de la machine pour cette liste.
func valeurDe(m flotte.InfoMachine, cle string) string {
	switch cle {
	case "types":
		return m.Env
	case "groupes":
		return m.Groupe
	}
	return m.Site
}

// machinesVisibles : nombre de noms montrés en pastilles avant « +N ».
const machinesVisibles = 4

type ligneListe struct {
	Valeur   string
	Machines int      // machines qui l'utilisent
	Noms     []string // les premières (pastilles)
	Plus     int      // les autres (lien vers la liste filtrée)
	Lien     string   // /machines?q=…
	Aussi    []aussi  // autres usages (maintenances, réglages d'agent…)
}

type aussi struct{ Texte, Lien string }

type ongletListe struct {
	listeMachines
	Nombre int
	Actif  bool
}

type donneesSites struct {
	Liste    listeMachines
	Onglets  []ongletListe
	Lignes   []ligneListe
	Renommer *panneauRenommer
	Choisir  string        // valeur dont on range les machines (« Machines… »)
	Puces    []puceMachine // machines déjà rangées sur cette valeur (SPEC § 216)
}

type panneauRenommer struct {
	Ancien, Nouveau string
	Fusion          bool // le nouveau nom existe déjà : confirmation
	Impact          impactRenommage
}

func (c *Console) pageSites(q *req) {
	ctx := q.r.Context()
	u := q.r.URL.Query()
	liste, ok := trouverListe(u.Get("liste"))
	if !ok {
		liste = listesMachines[0]
	}
	l := c.lireListes(ctx)
	ms, _ := c.machines(ctx)
	d := donneesSites{Liste: liste}
	for _, x := range listesMachines {
		d.Onglets = append(d.Onglets, ongletListe{x, len(*l.valeurs(x.Cle)), x.Cle == liste.Cle})
	}
	usages := c.usages(ctx, q.l, liste)
	for _, v := range *l.valeurs(liste.Cle) {
		lg := ligneListe{Valeur: v, Lien: "/machines?q=" + url.QueryEscape(prefixeRecherche[liste.Cle]+v), Aussi: usages[v]}
		for _, m := range ms {
			if m.Statut == "approuvee" && valeurDe(m, liste.Cle) == v {
				lg.Machines++
				if len(lg.Noms) < machinesVisibles {
					lg.Noms = append(lg.Noms, m.Nom)
				}
			}
		}
		lg.Plus = lg.Machines - len(lg.Noms)
		d.Lignes = append(d.Lignes, lg)
	}
	if a := u.Get("renommer"); a != "" && slices.Contains(*l.valeurs(liste.Cle), a) {
		p := &panneauRenommer{Ancien: a, Nouveau: strings.TrimSpace(u.Get("nouveau"))}
		p.Fusion = p.Nouveau != "" && p.Nouveau != a && slices.Contains(*l.valeurs(liste.Cle), p.Nouveau)
		p.Impact = c.impact(ctx, liste, a)
		d.Renommer = p
	}
	if v := u.Get("machines"); v != "" && slices.Contains(*l.valeurs(liste.Cle), v) {
		d.Choisir = v
		for _, m := range ms {
			if m.Statut == "refusee" {
				continue
			}
			// Grand parc (SPEC § 216) : seules les machines déjà rangées
			// sont dans la page (puces du sélecteur) ; les autres se
			// cherchent.
			if valeurDe(m, liste.Cle) == v {
				d.Puces = append(d.Puces, puceMachine{Valeur: m.Nom, Texte: m.Nom})
			}
		}
	}
	c.rendre(q, "sites", "Sites, types et groupes", "reglages", d)
}

// usages : « Aussi utilisé par » pour chaque valeur de la liste, écrit
// dans la langue l.
func (c *Console) usages(ctx context.Context, l i18n.Langue, liste listeMachines) map[string][]aussi {
	nombre := func(n int, format string) string { return accorderTexteL(l, i18n.Tf(l, format, n)) }
	r := map[string][]aussi{}
	prefixe := liste.Un + ":" // maintenances : site:NOM, groupe:NOM
	if liste.Cle != "types" {
		if rows, err := c.db.QueryContext(ctx, `SELECT cible, COUNT(*) FROM maintenances WHERE cible LIKE ? GROUP BY cible`, prefixe+"%"); err == nil {
			for rows.Next() {
				var cible string
				var n int
				if rows.Scan(&cible, &n) == nil {
					v := strings.TrimPrefix(cible, prefixe)
					r[v] = append(r[v], aussi{nombre(n, "%d maintenance(s)"), "/mute"})
				}
			}
			c.lectureIncomplete(rows.Err(), "usages")
			_ = rows.Close()
		}
		if rows, err := c.db.QueryContext(ctx, `SELECT enfant, COUNT(*) FROM dependances WHERE enfant LIKE ? GROUP BY enfant`, prefixe+"%"); err == nil {
			for rows.Next() {
				var enfant string
				var n int
				if rows.Scan(&enfant, &n) == nil {
					v := strings.TrimPrefix(enfant, prefixe)
					r[v] = append(r[v], aussi{nombre(n, "%d dépendance(s)"), "/mute"})
				}
			}
			c.lectureIncomplete(rows.Err(), "usages")
			_ = rows.Close()
		}
	}
	switch liste.Cle {
	case "sites":
		if ms, err := c.machines(ctx); err == nil {
			for _, m := range ms {
				if m.Type == "collecteur" && m.Site != "" {
					r[m.Site] = append(r[m.Site], aussi{i18n.Tf(l, "%s (collecteur du site)", m.Nom), "/machines/" + url.PathEscape(m.Nom)})
				}
			}
		}
	case "groupes":
		if rows, err := c.db.QueryContext(ctx, `SELECT cle FROM reglages WHERE cle LIKE 'config_agent:groupe:%'`); err == nil {
			for rows.Next() {
				var cle string
				if rows.Scan(&cle) == nil {
					v := strings.TrimPrefix(cle, "config_agent:groupe:")
					r[v] = append(r[v], aussi{i18n.T(l, "réglages d'agent"), "/settings/agents?portee=groupe:" + url.QueryEscape(v)})
				}
			}
			c.lectureIncomplete(rows.Err(), "usages")
			_ = rows.Close()
		}
		if rows, err := c.db.QueryContext(ctx, `SELECT portee, COUNT(*) FROM modeles_attribues WHERE portee LIKE 'groupe:%' GROUP BY portee`); err == nil {
			for rows.Next() {
				var portee string
				var n int
				if rows.Scan(&portee, &n) == nil {
					v := strings.TrimPrefix(portee, "groupe:")
					r[v] = append(r[v], aussi{nombre(n, "%d modèle(s)"), "/settings/agents?portee=groupe:" + url.QueryEscape(v)})
				}
			}
			c.lectureIncomplete(rows.Err(), "usages")
			_ = rows.Close()
		}
	}
	return r
}

func (c *Console) postSites(q *req) {
	ctx := q.r.Context()
	f := champs{q}
	liste, ok := trouverListe(f.texte("liste"))
	if !ok {
		c.retour(q, "/settings/sites", errors.New("liste inconnue"), "")
		return
	}
	retour := "/settings/sites?liste=" + liste.Cle
	l, err := c.lireListesSur(ctx)
	if err != nil {
		c.retour(q, retour, err, "")
		return
	}
	cible := l.valeurs(liste.Cle)
	nom := liste.Un
	v := strings.TrimSpace(f.texte("valeur"))
	message := "liste enregistrée"
	err = func() error {
		switch f.texte("action") {
		case "ajouter":
			if !reValeurListe.MatchString(v) {
				return erreurListe(nom, " %q : lettres, chiffres, . _ - (63 au plus, sans espace)", v)
			}
			if x := dejaEcrit(*cible, v); x != "" {
				return erreurListe(nom, " %q existe déjà", x)
			}
			if len(*cible) >= 100 {
				return errors.New("100 valeurs au plus")
			}
			*cible = append(*cible, v)
		case "supprimer":
			i := slices.Index(*cible, v)
			if i < 0 {
				return erreurListe(nom, " %q inconnu", v)
			}
			if ms, err := c.machines(ctx); err == nil {
				for _, m := range ms {
					if valeurDe(m, liste.Cle) == v {
						return erreurListe(nom, " %q utilisé par %s : changer d'abord ses machines", v, m.Nom)
					}
				}
			}
			*cible = slices.Delete(*cible, i, i+1)
			if liste.Cle == "groupes" {
				im := c.impact(ctx, liste, v)
				reste := im.Comptes+im.Exclusions+im.Destinataires+len(im.Regles)+len(im.Tableaux) > 0
				n, err := c.supprimerGroupe(ctx, l, v, q)
				switch {
				case err != nil:
					return err
				case n > 0 && reste:
					message = fmt.Sprintf("groupe « %s » supprimé, avec ce qui ne servait qu'à lui (%d élément(s)) ; son nom reste dans des comptes, des règles, des tableaux ou des destinataires : à retirer s'il ne sert plus", v, n)
				case n > 0:
					message = fmt.Sprintf("groupe « %s » supprimé, avec ce qui ne servait qu'à lui (%d élément(s))", v, n)
				case reste:
					message = fmt.Sprintf("groupe « %s » supprimé ; son nom reste dans des comptes, des règles, des tableaux ou des destinataires : à retirer s'il ne sert plus", v)
				}
				return nil
			}
			// Site : ce qui le vise est gardé (des équipements sans agent peuvent
			// encore en dépendre), mais dit.
			if im := c.impact(ctx, liste, v); im.Maintenances+im.Dependances > 0 {
				message = fmt.Sprintf("liste enregistrée ; des maintenances ou des dépendances visent encore « %s » : les supprimer si elles ne servent plus", v)
			}
		case "renommer":
			nouveau := strings.TrimSpace(f.texte("nouveau"))
			// Même mot à une majuscule près : c'est le nom existant (SPEC § 570).
			// Le sien (« cave » → « Cave ») peut changer de majuscules.
			if x := dejaEcrit(slices.DeleteFunc(slices.Clone(*cible), func(x string) bool { return x == v }), nouveau); x != "" && nouveau != v {
				nouveau = x
			}
			// Nom déjà pris et fusion pas encore confirmée : on revient au
			// panneau, qui demande la confirmation.
			if nouveau != v && slices.Contains(*cible, nouveau) && !f.coche("fusionner") {
				retour += "&renommer=" + url.QueryEscape(v) + "&nouveau=" + url.QueryEscape(nouveau)
				return fmt.Errorf("« %s » existe déjà : cocher « Fusionner » pour réunir les deux", nouveau)
			}
			// Change la configuration des agents et ce que voient les comptes
			// limités (SPEC § 315).
			if err := c.verifierCode(q); err != nil {
				retour += "&renommer=" + url.QueryEscape(v)
				return err
			}
			n, err := c.renommerValeur(ctx, liste, v, nouveau, q)
			if err != nil {
				retour += "&renommer=" + url.QueryEscape(v)
				return err
			}
			message = fmt.Sprintf("« %s » renommé en « %s » (%d machine(s))", v, nouveau, n) // accordé à l'affichage
			return nil
		case "machines":
			if !slices.Contains(*cible, v) {
				return erreurListe(nom, " %q inconnu", v)
			}
			if err := c.verifierCode(q); err != nil {
				return err
			}
			n, err := c.rangerMachines(ctx, liste, v, lireChoix(q, "machine", "machine_texte"), q)
			message = fmt.Sprintf("%d machine(s) changée(s) pour « %s »", n, v) // accordé à l'affichage
			return err
		default:
			return errors.New("action inconnue")
		}
		return c.ecrireListes(ctx, l, q)
	}()
	c.retour(q, retour, err, message)
}

// dejaEcrit : nom de la liste égal à v, majuscules mises à part ; l'écriture
// exacte d'abord. Vide : aucun. « Cave » et « cave » sont le même site.
func dejaEcrit(liste []string, v string) string {
	if slices.Contains(liste, v) {
		return v
	}
	if i := slices.IndexFunc(liste, func(x string) bool { return strings.EqualFold(x, v) }); i >= 0 {
		return liste[i]
	}
	return ""
}

// erreurListe : erreur sur une valeur d'une liste, le mot de la liste en
// tête (« site "maison" existe déjà »). Traduction : une phrase par liste
// au catalogue (« site %q existe déjà », « type %q existe déjà »…), plus
// sûr qu'un modèle « %s %q existe déjà » qui prendrait n'importe quelle
// phrase finissant pareil.
func erreurListe(un, suite string, v ...any) error {
	return fmt.Errorf(un+suite, v...)
}

// rangerMachines : machines cochées mises sur la valeur ; celles qui
// l'avaient et ne sont plus cochées la perdent (valeur vide). Une ligne
// d'audit par machine changée (comme dans sa fiche).
func (c *Console) rangerMachines(ctx context.Context, liste listeMachines, v string, cochees []string, q *req) (int, error) {
	ms, err := c.machines(ctx)
	if err != nil {
		return 0, err
	}
	// Noms inconnus (faute de frappe dans « coller des noms ») : refusés,
	// rien n'est changé.
	coche := map[string]bool{}
	connues := map[string]bool{}
	for _, m := range ms {
		connues[m.Nom] = true
	}
	var inconnues []string
	for _, n := range cochees {
		coche[n] = true
		if !connues[n] {
			inconnues = append(inconnues, n)
		}
	}
	if len(inconnues) > 0 {
		return 0, fmt.Errorf("machines inconnues : %s", strings.Join(inconnues[:min(len(inconnues), 10)], ", "))
	}
	n := 0
	// Étiquettes relues par l'ingestion même si une écriture échoue en
	// route (les machines déjà rangées le restent).
	defer func() {
		if n > 0 {
			c.oublierEtiquettes()
		}
	}()
	for _, m := range ms {
		// Machines refusées ou en attente : pas touchées (relecture du
		// 21/11 : elles perdaient leur site sans être dans la liste).
		if m.Statut != "approuvee" {
			continue
		}
		avant := valeurDe(m, liste.Cle)
		apres := avant
		if coche[m.Nom] {
			apres = v
		} else if avant == v {
			apres = ""
		}
		if apres == avant {
			continue
		}
		site, env, groupe := m.Site, m.Env, m.Groupe
		switch liste.Cle {
		case "sites":
			site = apres
		case "types":
			env = apres
		case "groupes":
			groupe = apres
		}
		if err := flotte.DefinirEtiquettes(ctx, c.db, m.Nom, site, env, groupe, q.qui(), q.t); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// oublierEtiquettes : les étiquettes des machines sont gardées en mémoire
// par l'ingestion ; effet immédiat sur les prochaines données.
func (c *Console) oublierEtiquettes() {
	if c.opt.Ingestion != nil {
		c.opt.Ingestion.Auth().Oublier()
		c.opt.Ingestion.OublierEquipements()
	}
	flotte.SignalerConfig()
}

// prefixeRecherche : recherche exacte de la liste des machines pour chaque
// liste de Réglages › Sites (même compte que le lien « +N »).
var prefixeRecherche = map[string]string{"sites": "site:", "types": "type:", "groupes": "groupe:"}
