// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/modeles"
)

func (c *Console) routesRegles() {
	m := c.mux
	m.HandleFunc("GET /rules", c.lecture(c.pageRegles))
	m.HandleFunc("GET /rules/new", c.lecture(c.pageNouvelleRegle))
	m.HandleFunc("POST /rules/new", c.admin(c.postNouvelleRegle))
	m.HandleFunc("GET /rules/edit/{nom}", c.lecture(c.pageModifierRegle))
	m.HandleFunc("POST /rules/save", c.admin(c.postEnregistrerRegle))
	m.HandleFunc("POST /rules/action", c.admin(c.postActionRegle))
	m.HandleFunc("GET /rules/export.yaml", c.lecture(c.exportRegles))
	m.HandleFunc("GET /rules/import", c.lecture(c.pageImportRegles))
	m.HandleFunc("POST /rules/import", c.admin(c.postImporterRegles))
	m.HandleFunc("GET /rules/except/{nom}", c.lecture(c.pageSaufRegle))
	m.HandleFunc("POST /rules/except", c.admin(c.postSaufRegle))
	m.HandleFunc("GET /rules/history", c.lecture(c.pageHistoriqueRegles))
}

// --- Liste ---------------------------------------------------------------------------

type ligneRegle struct {
	R     alertes.Regle
	Sante alertes.SanteRegle
	// Modele : modèle qui gère la règle (SPEC § 27) ; elle ne se modifie
	// alors que dans le modèle (ici : activer ou désactiver).
	Modele *modeles.Modele
	Lien   string // page du modèle
	// Sauf : machines, groupes et sites exclus de la règle, en clair
	// (SPEC § 202).
	Sauf []string
	// Sans : mesures qui n'arrivent pas (SPEC § 276), nil : la règle voit.
	Sans *alertes.RegleAveugle
	// Semaine : alertes des 7 derniers jours, en cours comprises (SPEC § 564).
	Semaine int
	// Remplacee : la règle se tait sur les machines d'un modèle qui a la
	// sienne (SPEC § 565) ; nil : elle vaut partout.
	Remplacee *regleRemplacee
}

// aRegarder : alerte en cours, erreur, ou plus de mesure à lire.
func (l ligneRegle) aRegarder() bool {
	return l.Sante.EnAlerte > 0 || l.Sante.Erreur != "" || l.SansMesure()
}

// SansMesure : la règle ne peut plus sonner et c'est à regarder : mesures
// perdues, ou rien en 7 jours pour une règle à soi (nom mal écrit…). Une
// règle fournie jamais servie est normale : pas d'iDRAC, pas de RAID…
func (l ligneRegle) SansMesure() bool {
	return l.Sans != nil && (l.Sans.Jours > 0 || l.Modele == nil && l.R.Origine != "mirador")
}

// groupeRegles : un groupe de la liste (SPEC § 203) : replié sauf s'il a
// une alerte en cours ou une erreur (ou si un filtre est posé).
type groupeRegles struct {
	Nom string
	// Partie de la page (SPEC § 564) : à qui sont les règles du groupe.
	Partie                         string
	Lignes                         []ligneRegle
	EnAlerte, Desactivees, Erreurs int
	SansMesure                     int
	Semaine                        int // alertes des 7 derniers jours
	Ouvert                         bool
	// Calmes : dans un groupe « à regarder » (sans recherche ni filtre),
	// ses règles sans alerte ni erreur, repliées sous « + N autres
	// règles » (SPEC § 268) ; Lignes ne garde alors que les autres.
	Calmes []ligneRegle
	Apercu string // premiers noms de règles, sous le titre du groupe fermé
}

// Parties de la page Règles (SPEC § 564), dans leur ordre. Avant, « Mes
// règles » contenait surtout des règles fournies par Mirador.
const (
	partieRegarder = "regarder" // alerte, erreur ou mesure perdue
	partieMes      = "mes"      // créées ici ou importées
	partieFournies = "fournies" // posées par Mirador, pour tout le parc (« Générales »)
	partieModeles  = "modeles"  // posées par les modèles de surveillance (« Par type de machine »)
	partieRien     = "rien"     // fournies, mais aucune mesure à lire ici
)

var ordreParties = []string{partieRegarder, partieMes, partieFournies, partieModeles, partieRien}

// partieDeRegle : à qui est une règle, d'après son origine.
func partieDeRegle(r alertes.Regle) string {
	switch {
	case strings.HasPrefix(r.Origine, "modele:"):
		return partieModeles
	case r.Origine == "mirador":
		return partieFournies
	}
	return partieMes
}

// rienASurveiller : toutes les règles actives du groupe attendent une mesure
// jamais reçue (pas de NAS, pas d'onduleur…) et aucune n'a sonné cette
// semaine. Pas les règles à soi : là, c'est une erreur à regarder.
func (g *groupeRegles) rienASurveiller() bool {
	actives := 0
	for _, l := range g.Lignes {
		if !l.R.Active {
			continue
		}
		if actives++; l.Sans == nil || l.Sans.Jours > 0 {
			return false
		}
	}
	return actives > 0 && g.Semaine == 0 && g.Partie != partieMes
}

// apercuNoms : noms de règles montrés sous le titre d'un groupe fermé.
const apercuNoms = 5

// apercu : premiers noms de règles du groupe, sans répéter son titre
// (« Linux : CPU élevé » → « CPU élevé » dans le groupe « Linux »).
func (g *groupeRegles) apercu(l i18n.Langue) string {
	titre, vus := i18n.T(l, groupeRegle(g.Nom)), map[string]bool{}
	var noms []string
	for _, x := range g.Lignes {
		n := i18n.T(l, libelleRegle(x.R.Nom))
		for _, sep := range []string{" : ", ": "} {
			if court, ok := strings.CutPrefix(n, titre+sep); ok {
				n = majusculeDebut(court)
				break
			}
		}
		if vus[n] {
			continue
		}
		vus[n] = true
		if len(noms) == apercuNoms {
			return strings.Join(noms, ", ") + "…"
		}
		noms = append(noms, n)
	}
	return strings.Join(noms, ", ")
}

// partieRegles : une partie de la page et ses groupes.
type partieRegles struct {
	Cle     string
	Groupes []groupeRegles
}

// NbRegles : règles de la partie.
func (p partieRegles) NbRegles() int {
	n := 0
	for _, g := range p.Groupes {
		n += len(g.Lignes) + len(g.Calmes)
	}
	return n
}

// separerCalmes : règles en alerte ou en erreur d'un côté, les autres de
// l'autre (ordre gardé).
func separerCalmes(ls []ligneRegle) (aRegarder, calmes []ligneRegle) {
	for _, l := range ls {
		if l.aRegarder() {
			aRegarder = append(aRegarder, l)
		} else {
			calmes = append(calmes, l)
		}
	}
	return aRegarder, calmes
}

// modeleDeRegle : modèle qui gère une règle (nil : règle libre).
func modeleDeRegle(r alertes.Regle) (*modeles.Modele, string) {
	nom, ok := strings.CutPrefix(r.Origine, "modele:")
	if !ok {
		return nil, ""
	}
	m := modeles.Trouver(nom)
	if m == nil {
		return nil, ""
	}
	return m, lienModele(m)
}

// lienModele : page où un modèle se règle.
func lienModele(m *modeles.Modele) string {
	if m.Perso {
		return "/templates/custom/" + url.PathEscape(m.Nom)
	}
	return "/templates#" + url.PathEscape(m.Nom)
}

type donneesRegles struct {
	Parties []partieRegles
	// Recherche et filtre (SPEC § 203) ; Nb : nombre de règles par filtre
	// (pour les libellés) ; Montrees : règles affichées.
	Q, F     string
	Nb       map[string]int
	Montrees int
	Modeles  []modeleRegle
	Rapport  *alertes.Rapport
	Compteur map[string]int
	// Couvertes : règles importées remplacées par un modèle (SPEC § 27).
	Couvertes   []regleCouverte
	NbCouvertes int
	// Cout : règles les plus coûteuses (SPEC § 222).
	Cout blocCoutRegles
	// Semaine : colonne « 7 jours » montrée (non si la lecture a échoué).
	Semaine bool
}

func (c *Console) pageRegles(q *req) {
	rs, err := alertes.ListerRegles(q.r.Context(), c.db)
	if err != nil {
		c.flash(q, "", err.Error())
	}
	sante := map[string]alertes.SanteRegle{}
	var etats []alertes.SanteRegle
	if c.opt.Alertes != nil {
		etats = c.opt.Alertes.Sante()
		for _, s := range etats {
			sante[s.Nom] = s
		}
	}
	sauf, err := alertes.LireSauf(q.r.Context(), c.db)
	if err != nil {
		c.flash(q, "", err.Error())
	}
	aveugles := c.reglesAveugles(q.r.Context())
	semaine, err := alertes.CompterParRegle(q.r.Context(), c.db, q.t.AddDate(0, 0, -joursSemaine))
	if err != nil {
		c.opt.Journal.Warn("alertes par règle", "erreur", err) // la colonne « 7 jours » n'est pas montrée
	}
	remplacees := c.reglesRemplacees(q.r.Context(), q.t)
	v := q.r.URL.Query()
	d := donneesRegles{Modeles: modelesRegles, Q: strings.TrimSpace(v.Get("q")), F: v.Get("f"), Nb: map[string]int{}, Semaine: semaine != nil}
	if _, ok := filtresRegles[d.F]; !ok {
		d.F = ""
	}
	cherche := strings.ToLower(d.Q)
	groupes := map[string]*groupeRegles{}
	var noms []string
	for _, r := range rs {
		l := ligneRegle{R: r, Sante: sante[r.Nom], Sauf: textesSauf(q, sauf[r.Nom]), Semaine: semaine[r.Nom]}
		if l.Modele, l.Lien = modeleDeRegle(r); l.Modele == nil {
			if x, ok := remplacees[r.Nom]; ok {
				l.Remplacee = &x
			}
		}
		if a, ok := aveugles[r.Nom]; ok && r.Active {
			l.Sans = &a
		}
		// Recherche : nom technique, nom lisible (dans la langue de la
		// page), groupe et expression.
		if cherche != "" && !strings.Contains(strings.ToLower(r.Nom+"\x00"+q.T(libelleRegle(r.Nom))+"\x00"+r.Groupe+"\x00"+r.Expr), cherche) {
			continue
		}
		// Nombres des filtres : parmi les règles trouvées (SPEC § 564).
		for f, garde := range filtresRegles {
			if garde(&l) {
				d.Nb[f]++
			}
		}
		if !filtresRegles[d.F](&l) {
			continue
		}
		// Un même nom de groupe peut servir à des règles à soi et à des
		// règles fournies : deux groupes, chacun dans sa partie.
		partie := partieDeRegle(r)
		cle := partie + " " + r.Groupe
		g := groupes[cle]
		if g == nil {
			g = &groupeRegles{Nom: r.Groupe, Partie: partie}
			groupes[cle] = g
			noms = append(noms, cle)
		}
		g.Lignes = append(g.Lignes, l)
		g.EnAlerte += l.Sante.EnAlerte
		g.Semaine += l.Semaine
		if !r.Active {
			g.Desactivees++
		}
		if l.Sante.Erreur != "" {
			g.Erreurs++
		}
		if l.SansMesure() {
			g.SansMesure++
		}
		d.Montrees++
	}
	// Coût des règles (SPEC § 222) : rythme défini de chaque règle, pour
	// signaler celles que le moteur évalue moins souvent.
	definis := make(map[string]time.Duration, len(rs))
	for _, r := range rs {
		definis[r.Nom] = time.Duration(r.Intervalle)
	}
	d.Cout = coutRegles(q.l, etats, definis)
	// Ordre (SPEC § 564) : les parties, puis les groupes par titre affiché.
	probleme := func(g *groupeRegles) bool { return g.EnAlerte > 0 || g.Erreurs > 0 || g.SansMesure > 0 }
	sort.SliceStable(noms, func(i, j int) bool {
		a, b := groupes[noms[i]], groupes[noms[j]]
		return strings.ToLower(q.T(groupeRegle(a.Nom))) < strings.ToLower(q.T(groupeRegle(b.Nom)))
	})
	parties := map[string][]groupeRegles{}
	for _, n := range noms {
		g := groupes[n]
		g.Apercu = g.apercu(q.l)
		g.Ouvert = probleme(g) || d.Q != "" || d.F != ""
		if probleme(g) && d.Q == "" && d.F == "" {
			g.Lignes, g.Calmes = separerCalmes(g.Lignes)
		}
		partie := g.Partie
		switch {
		case probleme(g):
			partie = partieRegarder
		case d.Q == "" && d.F == "" && g.rienASurveiller():
			partie = partieRien
		}
		parties[partie] = append(parties[partie], *g)
	}
	for _, p := range ordreParties {
		if len(parties[p]) > 0 {
			d.Parties = append(d.Parties, partieRegles{Cle: p, Groupes: parties[p]})
		}
	}
	if c.lecteur != nil {
		d.Couvertes, _ = c.reglesCouvertes(q.r.Context(), q.t)
		for _, r := range d.Couvertes {
			if r.Couverte {
				d.NbCouvertes++
			}
		}
	}
	c.rendre(q, "regles", "Règles d'alerte", "regles", d)
}

// reglesAveugles : règles sans mesure, par nom (SPEC § 276). Rien pour un
// compte limité à certaines machines (le calcul porte sur tout le parc), ni
// si la lecture échoue (noté dans le journal).
func (c *Console) reglesAveugles(ctx context.Context) map[string]alertes.RegleAveugle {
	if c.opt.Alertes == nil || perimetreDe(ctx) != nil {
		return nil
	}
	res, err := c.opt.Alertes.Aveugles(ctx)
	if err != nil && ctx.Err() == nil {
		c.opt.Journal.Warn("règles sans mesure", "erreur", err)
	}
	return res
}

// joursSemaine : période du chiffre « 7 jours » (page Règles, page Alertes).
const joursSemaine = 7

// filtresRegles : filtres de la liste (SPEC § 203), « » = toutes.
var filtresRegles = map[string]func(*ligneRegle) bool{
	"":            func(*ligneRegle) bool { return true },
	"alerte":      func(l *ligneRegle) bool { return l.Sante.EnAlerte > 0 },
	"desactivees": func(l *ligneRegle) bool { return !l.R.Active },
	"erreur":      func(l *ligneRegle) bool { return l.Sante.Erreur != "" },
	"mesure":      func(l *ligneRegle) bool { return l.SansMesure() },
	"sauf":        func(l *ligneRegle) bool { return len(l.Sauf) > 0 },
}

// pageImportRegles : onglet « Import / export » (SPEC § 203 : sorti de la
// liste des règles, où il prenait de la place sans servir souvent).
func (c *Console) pageImportRegles(q *req) {
	c.rendre(q, "regles-importer", "Import / export des règles", "regles", nil)
}

// --- Modèles prêts à l'emploi (formulaire sans YAML) --------------------------------

// modeleRegle : une règle courante fabriquée à partir de quelques champs.
type modeleRegle struct {
	Cle, Titre, Aide       string
	Seuil                  float64
	Unite                  string
	Pour, Gravite          string
	Parametre, ParamDefaut string // ex. nom du service ; '' = sans paramètre
	expr                   func(filtre, param string, seuil float64) string
	resume                 string
}

const fsIgnores = `fstype!~"tmpfs|overlay|squashfs|ramfs|nsfs|fuse.lxcfs"`

var modelesRegles = []modeleRegle{
	{Cle: "cpu", Titre: "CPU élevé", Aide: "CPU utilisé (moyenne 5 min) au-dessus du seuil", Seuil: 90, Unite: "%",
		Pour: "15m", Gravite: alertes.Avertissement,
		expr: func(f, _ string, s float64) string {
			return fmt.Sprintf(`100 * (1 - avg by (instance) (rate(node_cpu_seconds_total{mode="idle"%s}[5m]))) > %g`, f, s)
		},
		resume: "CPU à {{ $value | humanize }} % sur {{ $labels.instance }}"},
	{Cle: "memoire", Titre: "Mémoire presque pleine", Aide: "mémoire utilisée au-dessus du seuil", Seuil: 92, Unite: "%",
		Pour: "10m", Gravite: alertes.Avertissement,
		expr: func(f, _ string, s float64) string {
			return fmt.Sprintf(`100 * (1 - node_memory_MemAvailable_bytes{%s} / node_memory_MemTotal_bytes{%s}) > %g`,
				strings.TrimPrefix(f, ","), strings.TrimPrefix(f, ","), s)
		},
		resume: "Mémoire utilisée à {{ $value | humanize }} % sur {{ $labels.instance }}"},
	{Cle: "disque", Titre: "Disque presque plein", Aide: "système de fichiers rempli au-delà du seuil", Seuil: 90, Unite: "%",
		Pour: "15m", Gravite: alertes.Avertissement,
		expr: func(f, _ string, s float64) string {
			return fmt.Sprintf(`100 * (1 - node_filesystem_avail_bytes{%s%s} / node_filesystem_size_bytes{%s%s}) > %g`,
				fsIgnores, f, fsIgnores, f, s)
		},
		resume: "{{ $labels.mountpoint }} rempli à {{ $value | humanize }} % sur {{ $labels.instance }}"},
	{Cle: "service", Titre: "Service systemd en échec", Aide: "unité systemd à l'état « failed »", Unite: "",
		Pour: "5m", Gravite: alertes.Avertissement, Parametre: "Nom du service (expression, ex. nginx.service ou .+)", ParamDefaut: ".+",
		expr: func(f, p string, _ float64) string {
			return fmt.Sprintf(`node_systemd_unit_state{state="failed",name=~"%s"%s} == 1`, echapperPromQL(p), f)
		},
		resume: "Service {{ $labels.name }} en échec sur {{ $labels.instance }}"},
	{Cle: "conteneur", Titre: "Conteneur arrêté", Aide: "conteneur Docker qui devrait tourner (always / unless-stopped)",
		Pour: "5m", Gravite: alertes.Avertissement, Parametre: "Nom du conteneur (expression)", ParamDefaut: ".+",
		expr: func(f, p string, _ float64) string {
			return alertes.ExprConteneurArrete(fmt.Sprintf(`restart_policy=~"always|unless-stopped",name=~"%s"%s`, echapperPromQL(p), f))
		},
		resume: "Conteneur {{ $labels.name }} arrêté sur {{ $labels.instance }}"},
	{Cle: "certificat", Titre: "Certificat bientôt expiré", Aide: "jours restants sous le seuil", Seuil: 14, Unite: "jours",
		Pour: "1h", Gravite: alertes.Avertissement,
		expr: func(f, _ string, s float64) string {
			return fmt.Sprintf(`(ssl_cert_not_after_timestamp_seconds{%s} - time()) / 86400 < %g`, strings.TrimPrefix(f, ","), s)
		},
		resume: "Certificat {{ $labels.cn }} {{ if gt $value 0.0 }}expire dans {{ $value | jours }}{{ else }}a expiré{{ end }} ({{ $labels.instance }})"},
	{Cle: "muette", Titre: "Machine muette", Aide: "plus aucune donnée depuis le seuil", Seuil: 5, Unite: "minutes",
		Pour: "0s", Gravite: alertes.Critique,
		expr: func(f, _ string, s float64) string {
			return fmt.Sprintf(`lag(node_uname_info{%s}[1d]) > %g`, strings.TrimPrefix(f, ","), s*60)
		},
		resume: "{{ $labels.instance }} n'envoie plus rien depuis {{ $value | humanizeDuration }}"},
}

func modele(cle string) *modeleRegle {
	for i := range modelesRegles {
		if modelesRegles[i].Cle == cle {
			return &modelesRegles[i]
		}
	}
	return nil
}

var reValeurSimple = regexp.MustCompile(`^[A-Za-z0-9._-]{1,63}$`)

// filtreCible : « », machine:NOM, site:X, env:X, groupe:G → morceau de
// sélecteur (commençant par une virgule). Un groupe vit dans la base, pas
// dans les données : il est remplacé par la liste de ses machines au moment
// de l'enregistrement.
func (c *Console) filtreCible(q *req, cible string) (string, error) {
	if cible == "" || cible == "toutes" {
		return "", nil
	}
	genre, v, ok := strings.Cut(cible, ":")
	if !ok || !reValeurSimple.MatchString(v) {
		return "", errors.New("cible : toutes, machine:NOM, site:X, env:X ou groupe:G")
	}
	switch genre {
	case "machine":
		return `,instance="` + v + `"`, nil
	case "site", "env":
		return "," + genre + `="` + v + `"`, nil
	case "groupe":
		ms, err := c.machines(q.r.Context())
		if err != nil {
			return "", err
		}
		var noms []string
		for _, m := range ms {
			if m.Groupe == v && m.Statut == "approuvee" {
				noms = append(noms, regexp.QuoteMeta(m.Nom))
			}
		}
		if len(noms) == 0 {
			return "", fmt.Errorf("groupe %s : aucune machine", v)
		}
		return `,instance=~"` + echapperPromQL(strings.Join(noms, "|")) + `"`, nil
	}
	return "", errors.New("cible inconnue")
}

// filtreCibles (SPEC § 216) : valeurs du sélecteur de machines → morceau
// de filtre. Aucune : toutes ; une seule : filtreCible (un site suit le
// parc) ; plusieurs sites seuls : « site=~ » (suit le parc) ; sinon les
// sites et groupes sont dépliés en leurs machines du moment.
func (c *Console) filtreCibles(q *req, vals []string) (string, error) {
	switch {
	case len(vals) == 0:
		return "", nil
	case len(vals) == 1:
		v := vals[0]
		if !strings.Contains(v, ":") && v != "toutes" {
			v = "machine:" + v // nom tapé ou coché
		}
		return c.filtreCible(q, v)
	}
	var sites []string
	for _, v := range vals {
		if s, ok := strings.CutPrefix(v, "site:"); ok && reValeurSimple.MatchString(s) {
			sites = append(sites, regexp.QuoteMeta(s))
		}
		if strings.HasPrefix(v, "env:") || v == "toutes" {
			return "", errors.New("cible : « toutes » ou env:X seuls, sans autre machine")
		}
	}
	if len(sites) == len(vals) {
		return `,site=~"` + echapperPromQL(strings.Join(sites, "|")) + `"`, nil
	}
	p, err := c.parcChoix(q.r.Context())
	if err != nil {
		return "", err
	}
	noms := p.deplier(vals)
	if len(noms) == 0 {
		return "", errors.New("cible : aucune machine dans ce site ou ce groupe")
	}
	for i, n := range noms {
		if !reValeurSimple.MatchString(n) {
			return "", fmt.Errorf("cible : nom de machine invalide %q", n)
		}
		noms[i] = regexp.QuoteMeta(n)
	}
	return `,instance=~"` + echapperPromQL(strings.Join(noms, "|")) + `"`, nil
}

type donneesFormRegle struct {
	R        alertes.Regle
	Nouvelle bool
	Test     *resultatTest
	Modeles  []modeleRegle
	Etiq     string   // étiquettes en texte « nom=valeur » par ligne
	Sauf     []string // machines exclues (SPEC § 202)
	// Type : type choisi dans « Nouvelle règle » (« perso » : formulaire
	// complet), vide tant que rien n'est choisi ; Choisi : ce type.
	Type   string
	Choisi *modeleRegle
	Etat   *etatRegle
}

// etatRegle : haut de la page d'une règle (SPEC § 564) : ce qu'elle fait en
// ce moment, avant le formulaire. nil : nouvelle règle ou essai en cours.
type etatRegle struct {
	L          ligneRegle // santé, mesures perdues
	Origine    string     // d'où vient la règle, en clair
	Semaine    bool       // chiffre « 7 jours » connu
	Dernieres  *blocDernieresAlertes
	Historique string // lien vers ses modifications
}

// texteOrigine : d'où vient une règle, en clair.
func texteOrigine(origine string) string {
	switch {
	case origine == "mirador":
		return "Fournie par Mirador"
	case strings.HasPrefix(origine, "vmalert:"):
		return "Importée d'une autre supervision"
	}
	return "Créée ici"
}

// etatDeRegle : lectures de l'état d'une règle (santé en mémoire, deux
// lectures bornées de la table des alertes).
func (c *Console) etatDeRegle(q *req, r alertes.Regle) *etatRegle {
	ctx := q.r.Context()
	e := &etatRegle{L: ligneRegle{R: r}, Origine: texteOrigine(r.Origine), Historique: lienHistoriqueRegles(r.Nom)}
	if c.opt.Alertes != nil {
		for _, s := range c.opt.Alertes.Sante() {
			if s.Nom == r.Nom {
				e.L.Sante = s
			}
		}
	}
	if a, ok := c.reglesAveugles(ctx)[r.Nom]; ok && r.Active {
		e.L.Sans = &a
	}
	if x, ok := c.reglesRemplacees(ctx, q.t)[r.Nom]; ok {
		e.L.Remplacee = &x
	}
	// Page refusée aux comptes limités à certaines machines : tout le parc.
	if n, err := alertes.CompterParRegle(ctx, c.db, q.t.AddDate(0, 0, -joursSemaine)); err == nil {
		e.Semaine, e.L.Semaine = true, n[r.Nom]
	}
	e.Dernieres = c.dernieresAlertes(ctx, alertes.Filtre{Regle: r.Nom}, "/alerts?regle="+url.QueryEscape(r.Nom)+"#liste-historique", q.t).enLangue(q.l)
	return e
}

func (c *Console) pageNouvelleRegle(q *req) {
	r := alertes.Regle{Groupe: "perso", Gravite: alertes.Avertissement, Active: true, Origine: "interface",
		Intervalle: alertes.Duree(time.Minute)}
	// Machines : sélecteur commun (SPEC § 216), rien du parc dans la page.
	// Un seul formulaire à la fois (SPEC § 565) : celui du type choisi.
	d := donneesFormRegle{R: r, Nouvelle: true, Modeles: modelesRegles, Type: q.r.URL.Query().Get("type")}
	if d.Choisi = modele(d.Type); d.Choisi == nil && d.Type != "perso" {
		d.Type = ""
	}
	// Depuis Trafic web › Requêtes HTTP (SPEC § 219.17) : formulaire complet
	// pré-rempli d'après le filtre ; rien n'est enregistré avant « Enregistrer ».
	if q.r.URL.Query().Get("depuis") == "requetes" {
		d.R, d.Type, d.Choisi = regleDepuisRQ(q.r.URL.Query()), "perso", nil
		c.flash(q, "règle préparée d'après le filtre : régler le seuil, tester, puis enregistrer", "")
	}
	c.rendre(q, "regle-nouvelle", "Nouvelle règle", "regles", d)
}

// postNouvelleRegle : le formulaire simple fabrique la règle, puis la page
// de modification s'ouvre avec la règle pré-remplie (rien n'est enregistré
// tant qu'on n'a pas cliqué « enregistrer »).
func (c *Console) postNouvelleRegle(q *req) {
	f := func(k string) string { return strings.TrimSpace(q.r.PostFormValue(k)) }
	err := func() error {
		m := modele(f("modele"))
		if m == nil {
			return errors.New("modèle inconnu")
		}
		filtre, err := c.filtreCibles(q, lireChoix(q, "cible", "cible_texte"))
		if err != nil {
			return err
		}
		seuil := m.Seuil
		if m.Unite != "" {
			if seuil, err = strconv.ParseFloat(strings.Replace(f("seuil"), ",", ".", 1), 64); err != nil {
				return errors.New("seuil : nombre attendu")
			}
		}
		param := f("parametre")
		if param == "" {
			param = m.ParamDefaut
		}
		if len(param) > 200 {
			return errors.New("paramètre trop long")
		}
		r := alertes.Regle{Nom: f("nom"), Groupe: "perso", Intervalle: alertes.Duree(time.Minute), Expr: m.expr(filtre, param, seuil),
			Gravite: f("gravite"), Resume: m.resume, Active: true, Origine: "modèle " + m.Cle, Description: m.Aide}
		if r.Pour, err = alertes.LireDuree(f("pour")); err != nil {
			return errors.New("durée « pendant » illisible (ex. 5m)")
		}
		if _, err := r.Valider(); err != nil {
			return err
		}
		d := donneesFormRegle{R: r, Nouvelle: true}
		d.Test = c.testerRegle(q, r, 1)
		c.flash(q, "règle préparée et testée sur 24 h : vérifier puis enregistrer", "")
		c.rendre(q, "regle", "Nouvelle règle", "regles", d)
		return errRedirige
	}()
	if errors.Is(err, errRedirige) {
		return
	}
	vers := "/rules/new"
	if m := modele(f("modele")); m != nil {
		vers += "?type=" + m.Cle
	}
	c.retour(q, vers, err, "")
}

func (c *Console) pageModifierRegle(q *req) {
	rs, err := alertes.ListerRegles(q.r.Context(), c.db)
	if err != nil {
		c.retour(q, "/rules", err, "")
		return
	}
	for _, r := range rs {
		if r.Nom == q.r.PathValue("nom") {
			if m, lien := modeleDeRegle(r); m != nil {
				c.retour(q, lien, nil, fmt.Sprintf("règle gérée par le modèle « %s » : elle se règle dans le modèle", m.Titre))
				return
			}
			sauf, _ := alertes.LireSauf(q.r.Context(), c.db)
			c.rendre(q, "regle", libelleRegle(r.Nom), "regles", donneesFormRegle{R: r, Etiq: texteEtiquettes(r.Etiquettes), Sauf: textesSauf(q, sauf[r.Nom]), Etat: c.etatDeRegle(q, r)})
			return
		}
	}
	// Règle supprimée ou renommée (lien d'une ancienne alerte, d'un
	// favori) : SPEC § 182 (revue de l'interface du 10/12), la page
	// propose la liste des règles et l'historique de ce nom.
	nom := q.r.PathValue("nom")
	c.rendreCode(q, http.StatusNotFound, "introuvable", "Règle introuvable", "regles", &aideIntrouvable{
		Texte: q.Tf("La règle « %s » n'existe pas (ou plus) : elle a pu être supprimée ou renommée.", nom),
		Liens: []lienAide{
			{"/rules", q.T("Toutes les règles")},
			{lienHistoriqueRegles(nom), q.T("Modifications de ce nom de règle")},
			{"/alerts?regle=" + url.QueryEscape(nom) + "#liste-historique", q.T("Alertes passées de ce nom de règle")},
		}})
}

// aideIntrouvable : page 404 avec une explication et des pages utiles
// (gabarit « introuvable ») ; nil : page 404 simple.
type aideIntrouvable struct {
	Texte string
	Liens []lienAide
}

type lienAide struct{ URL, Texte string }

func texteEtiquettes(m map[string]string) string {
	var lignes []string
	for k, v := range m {
		lignes = append(lignes, k+"="+v)
	}
	sort.Strings(lignes)
	return strings.Join(lignes, "\n")
}

// regleDuFormulaire : tous les champs d'une règle.
func regleDuFormulaire(q *req) (alertes.Regle, error) {
	f := func(k string) string { return strings.TrimSpace(q.r.PostFormValue(k)) }
	r := alertes.Regle{Nom: f("nom"), Groupe: f("groupe"), Expr: f("expr"), Gravite: f("gravite"), Resume: f("resume"),
		Description: f("description"), Active: f("active") != "", Origine: f("origine"), Note: f("note"),
		Procedure: strings.ReplaceAll(strings.TrimSpace(q.r.PostFormValue("procedure")), "\r\n", "\n"),
		Absence:   f("absence")}
	var e1, e2, e3, e4 error
	r.Intervalle, e1 = alertes.LireDuree(f("intervalle"))
	if f("pour") != "" {
		r.Pour, e2 = alertes.LireDuree(f("pour"))
	}
	if f("garder") != "" {
		r.Garder, e3 = alertes.LireDuree(f("garder"))
	}
	if f("absence_apres") != "" {
		r.AbsenceApres, e4 = alertes.LireDuree(f("absence_apres"))
	}
	if err := errors.Join(e1, e2, e3, e4); err != nil {
		return r, errors.New("durées illisibles (ex. 30s, 5m, 1h)")
	}
	// Marge de retour (SPEC § 224.11) : vide = sans marge ; virgule acceptée.
	if m := strings.Replace(f("marge_retour"), ",", ".", 1); m != "" {
		v, err := strconv.ParseFloat(m, 64)
		if err != nil {
			return r, errors.New("marge de retour illisible (ex. 5 ou 2.5)")
		}
		r.MargeRetour = v
	}
	var err error
	if r.Etiquettes, err = lireEtiquettesSaisies(f("etiquettes")); err != nil {
		return r, err
	}
	r.Defauts()
	_, err = r.Valider()
	return r, err
}

// lireEtiquettesSaisies : « nom=valeur », une par ligne (nil sans étiquette).
func lireEtiquettesSaisies(texte string) (map[string]string, error) {
	var out map[string]string
	for _, l := range strings.Split(texte, "\n") {
		if l = strings.TrimSpace(l); l == "" {
			continue
		}
		k, v, ok := strings.Cut(l, "=")
		if !ok {
			return out, fmt.Errorf("étiquette %q : nom=valeur attendu", l)
		}
		if out == nil {
			out = map[string]string{}
		}
		out[strings.TrimSpace(k)] = strings.TrimSpace(v)
	}
	return out, nil
}

// postEnregistrerRegle : « tester » (rien n'est enregistré) ou « enregistrer ».
func (c *Console) postEnregistrerRegle(q *req) {
	r, err := regleDuFormulaire(q)
	d := donneesFormRegle{R: r, Nouvelle: q.r.PostFormValue("nouvelle") != "", Etiq: q.r.PostFormValue("etiquettes")}
	if err != nil {
		c.flash(q, "", err.Error())
		c.rendre(q, "regle", "Règle", "regles", d)
		return
	}
	if b := q.r.PostFormValue("bouton"); b == "tester" || b == "tester7" {
		d.Test = c.testerRegle(q, r, joursTest(b))
		c.rendre(q, "regle", libelleRegle(r.Nom), "regles", d)
		return
	}
	if c.regleDeModele(q, r.Nom) {
		return
	}
	// Changer une règle peut faire taire une alerte : code 2FA ou mode
	// administration (audit du 16/11, SPEC § 34). Le formulaire est
	// réaffiché tel quel si le code manque.
	if err := c.verifierCode(q); err != nil {
		c.flash(q, "", err.Error())
		c.rendre(q, "regle", libelleRegle(r.Nom), "regles", d)
		return
	}
	// Modification : la règle doit exister (relecture du 21/11 : le nom
	// n'était protégé que par « readonly » dans le navigateur ; un nom changé
	// créait une autre règle et laissait l'ancienne en place).
	if !d.Nouvelle {
		existe := false
		if rs, err := alertes.ListerRegles(q.r.Context(), c.db); err == nil {
			for _, x := range rs {
				existe = existe || x.Nom == r.Nom
			}
		}
		if !existe {
			c.flash(q, "", "règle inconnue : pour une nouvelle règle, passer par « Nouvelle règle »")
			c.rendre(q, "regle", libelleRegle(r.Nom), "regles", d)
			return
		}
	}
	if d.Nouvelle {
		if rs, err := alertes.ListerRegles(q.r.Context(), c.db); err == nil {
			for _, x := range rs {
				if x.Nom == r.Nom {
					c.flash(q, "", "une règle porte déjà ce nom")
					c.rendre(q, "regle", libelleRegle(r.Nom), "regles", d)
					return
				}
			}
		}
	}
	_, err = alertes.Enregistrer(q.r.Context(), c.db, []alertes.Regle{r}, q.qui(), q.t)
	c.retour(q, "/rules", err, fmt.Sprintf("règle %s enregistrée (appliquée en 10 s au plus)", r.Nom))
}

func (c *Console) postActionRegle(q *req) {
	nom := q.r.PostFormValue("nom")
	var err error
	ok := "fait"
	switch q.r.PostFormValue("action") {
	case "activer":
		err = alertes.Activer(q.r.Context(), c.db, nom, true, q.qui(), q.t)
		ok = nom + " activée"
	case "desactiver":
		// Désactiver fait taire une alerte : code 2FA ou mode administration.
		if err = c.verifierCode(q); err == nil {
			err = alertes.Activer(q.r.Context(), c.db, nom, false, q.qui(), q.t)
			ok = nom + " désactivée"
		}
	case "supprimer":
		if c.regleDeModele(q, nom) {
			return
		}
		if err = c.verifierCode(q); err == nil {
			err = alertes.Supprimer(q.r.Context(), c.db, nom, q.qui(), q.t)
			ok = nom + " supprimée"
		}
	case "retirer_couvertes":
		if err = c.verifierCode(q); err == nil {
			ok, err = c.retirerCouvertes(q)
		}
	default:
		err = errors.New("action inconnue")
	}
	// Activer ou désactiver depuis la page de la règle : on y reste.
	if a := q.r.PostFormValue("action"); q.r.PostFormValue("page") == "regle" && (a == "activer" || a == "desactiver") {
		c.retour(q, "/rules/edit/"+url.PathEscape(nom), err, ok)
		return
	}
	// Liste filtrée ou cherchée : on retrouve les mêmes règles (SPEC § 574).
	vers := "/rules"
	if u, e := url.Parse(refererLocal(q.r)); e == nil && u.Path == "/rules" && u.RawQuery != "" {
		vers += "?" + u.RawQuery
	}
	c.retour(q, vers, err, ok)
}

// --- « Tester la règle » : déclenchements sur 24 h ou 7 jours --------------------

type declenchement struct {
	Serie            string
	Machine          string
	Fois             int
	Total            time.Duration
	Premier, Dernier time.Time
	ValeurMax        float64
}

type resultatTest struct {
	Erreur         string
	Jours          int // période regardée : 1 ou 7
	Declenchements []declenchement
	Series         int
	Fois           int // déclenchements, toutes séries
	Pas            time.Duration
	// Règle enregistrée, sur la même période (SPEC § 428) ; nil : règle
	// nouvelle, ou condition inchangée.
	Avant *resultatTest
}

// joursTest : période demandée par le bouton cliqué.
func joursTest(bouton string) int {
	if bouton == "tester7" {
		return 7
	}
	return 1
}

// testerRegle : la règle est évaluée sur 24 h ou 7 jours (un point par
// intervalle, une minute au moins). Une alerte « aurait été envoyée » quand
// la condition est restée vraie au moins « pour » de suite. Une règle déjà
// enregistrée est évaluée aussi, pour comparer (SPEC § 428).
func (c *Console) testerRegle(q *req, r alertes.Regle, jours int) *resultatTest {
	ctx, annuler := context.WithTimeout(q.r.Context(), delaiTestRegle)
	defer annuler()
	res := c.essayerRegle(ctx, r, jours, q.t)
	if res.Erreur != "" {
		return res
	}
	rs, err := alertes.ListerRegles(ctx, c.db)
	if err != nil {
		return res
	}
	for _, x := range rs {
		if x.Nom == r.Nom && (x.Expr != r.Expr || x.Pour != r.Pour || x.Intervalle != r.Intervalle) {
			if avant := c.essayerRegle(ctx, x, jours, q.t); avant.Erreur == "" {
				res.Avant = avant
			}
		}
	}
	return res
}

// delaiTestRegle : essai et comparaison compris ; au-delà, la page le dit.
const delaiTestRegle = 40 * time.Second

// essaiSerie : une série en cours d'essai.
type essaiSerie struct {
	d           declenchement
	debut, prec int64 // -1 : condition fausse
	vue         bool
}

func (c *Console) essayerRegle(ctx context.Context, r alertes.Regle, jours int, t time.Time) *resultatTest {
	res := &resultatTest{Jours: jours}
	if c.lecteur == nil {
		res.Erreur = "métriques indisponibles"
		return res
	}
	pas := max(time.Duration(r.Intervalle), time.Minute)
	pour := time.Duration(r.Pour)
	series := map[string]*essaiSerie{}
	fermer := func(s *essaiSerie) {
		if s.debut < 0 {
			return
		}
		duree := time.Duration(s.prec-s.debut)*time.Millisecond + res.Pas
		if duree > pour || (pour == 0 && duree > 0) {
			s.d.Fois++
			s.d.Total += duree
			if s.d.Premier.IsZero() {
				s.d.Premier = time.UnixMilli(s.debut)
			}
			s.d.Dernier = time.UnixMilli(s.prec)
		}
		s.debut = -1
	}
	fin := t.Truncate(pas)
	// Un jour à la fois : le pas reste fin (une minute) et la mémoire ne
	// dépend pas de la période.
	for debut := fin.Add(-time.Duration(jours) * unJour); debut.Before(fin); {
		jusque := debut.Add(unJour)
		if jusque.After(fin) {
			jusque = fin
		}
		courbes, pasReel, err := c.lecteur.Plage(ctx, r.Expr, debut, jusque, pas)
		if err != nil {
			res.Erreur = err.Error()
			if ctx.Err() != nil {
				res.Erreur = "essai trop long : règle trop lourde pour cette période"
			}
			return res
		}
		res.Pas = pasReel
		for _, cb := range courbes {
			cle := cb.Etiquettes.String()
			s := series[cle]
			if s == nil {
				if len(series) >= alertes.LecteurSeriesMax {
					res.Erreur = "trop de séries sur cette période : affiner"
					return res
				}
				s = &essaiSerie{debut: -1, prec: -1, d: declenchement{Serie: nomSerie(cb.Etiquettes), Machine: cb.Etiquettes.Get("instance")}}
				series[cle] = s
			}
			for i, ms := range cb.T {
				if ms == s.prec {
					continue // point commun à deux jours
				}
				if s.debut >= 0 && ms-s.prec > pasReel.Milliseconds() {
					fermer(s)
				}
				if s.debut < 0 {
					s.debut = ms
				}
				s.prec = ms
				if cb.V[i] > s.d.ValeurMax || !s.vue {
					s.d.ValeurMax, s.vue = cb.V[i], true
				}
			}
		}
		debut = jusque
	}
	res.Series = len(series)
	for _, s := range series {
		fermer(s)
		if s.d.Fois > 0 {
			res.Fois += s.d.Fois
			res.Declenchements = append(res.Declenchements, s.d)
		}
	}
	slices.SortFunc(res.Declenchements, func(a, b declenchement) int {
		return cmp.Or(cmp.Compare(b.Total, a.Total), cmp.Compare(a.Serie, b.Serie))
	})
	return res
}

// maxDeclenchements : lignes montrées par la page.
const maxDeclenchements = 200

// Montres : les séries les plus bavardes d'abord.
func (r *resultatTest) Montres() []declenchement {
	return r.Declenchements[:min(len(r.Declenchements), maxDeclenchements)]
}

// --- Import / export YAML --------------------------------------------------------------

func (c *Console) exportRegles(q *req) {
	rs, err := alertes.ListerRegles(q.r.Context(), c.db)
	if err != nil {
		http.Error(q.w, err.Error(), http.StatusInternalServerError)
		return
	}
	var b bytes.Buffer
	if err := alertes.Exporter(&b, rs); err != nil {
		http.Error(q.w, err.Error(), http.StatusInternalServerError)
		return
	}
	q.w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
	q.w.Header().Set("Content-Disposition", `attachment; filename="mirador-regles-`+q.t.Format("2006-01-02")+`.yaml"`)
	_, _ = q.w.Write(b.Bytes())
}

// postImporterRegles : fichier YAML (mirador ou vmalert). « Essai » montre
// le rapport sans rien enregistrer.
func (c *Console) postImporterRegles(q *req) {
	err := func() error {
		if err := q.r.ParseMultipartForm(1 << 20); err != nil {
			return errors.New("fichier illisible (1 Mo au plus)")
		}
		defer q.r.MultipartForm.RemoveAll() //nolint:errcheck // rien sur disque sous 1 Mio
		fh, en, err := q.r.FormFile("fichier")
		if err != nil {
			return errors.New("aucun fichier")
		}
		defer fh.Close()
		rap, err := alertes.Importer(io.LimitReader(fh, 2<<20), en.Filename)
		if err != nil {
			return err
		}
		if q.r.PostFormValue("desactivees") != "" {
			for i := range rap.Regles {
				rap.Regles[i].Active = false
			}
		}
		d := donneesRegles{Rapport: rap, Compteur: rap.Compter(), Modeles: modelesRegles}
		if q.r.PostFormValue("essai") == "" {
			// Un import peut écraser ou désactiver des règles : code 2FA ou
			// mode administration. L'essai (rien n'est enregistré) reste libre.
			if err := c.verifierCode(q); err != nil {
				return err
			}
			n, err := alertes.Enregistrer(q.r.Context(), c.db, rap.Regles, q.qui(), q.t)
			if err != nil {
				return err
			}
			c.flash(q, fmt.Sprintf("%d règle(s) enregistrée(s) ou changée(s)", n), "")
		} else {
			c.flash(q, "essai : rien n'a été enregistré", "")
		}
		// Notes du rapport dans la langue de la page (SPEC § 159) : une note
		// peut en réunir plusieurs (« … ; … »), traduites une à une.
		for i := range rap.Lignes {
			rap.Lignes[i].Note = traduireNotes(q, rap.Lignes[i].Note)
		}
		c.rendre(q, "regles-import", "Rapport d'import", "regles", d)
		return errRedirige
	}()
	if errors.Is(err, errRedirige) {
		return
	}
	c.retour(q, "/rules/import", err, "")
}

// traduireNotes : « note ; note » du rapport d'import, chaque note traduite et
// sans renvoi interne (SPEC § 535).
func traduireNotes(q *req, notes string) string {
	notes = alertes.NoteLisible(notes)
	if notes == "" {
		return ""
	}
	if q.l != i18n.EN {
		return notes
	}
	parts := strings.Split(notes, " ; ")
	for i, n := range parts {
		parts[i] = q.T(n)
	}
	return strings.Join(parts, "; ")
}

// --- Historique des modifications des règles ----------------------------------------

type ligneAudit struct {
	ID, Le                                    int64
	Qui, Action, Objet, Avant, Apres, Adresse string
}

// lienHistoriqueRegles : journal d'audit filtré sur les règles, sans limite
// de date (SPEC § 452) ; nom : une seule règle, avec les changements faits
// par mirador.
func lienHistoriqueRegles(nom string) string {
	f := filtreAudit{Categorie: "regles", Periode: "tout", Recherche: nom, Auto: nom != ""}
	return "/audit?" + f.requete()
}

// pageHistoriqueRegles : ancienne page « Modifications des règles »
// (favoris, liens d'avant) ; ?regle=NOM : ce nom seulement.
func (c *Console) pageHistoriqueRegles(q *req) {
	http.Redirect(q.w, q.r, lienHistoriqueRegles(strings.TrimSpace(q.r.URL.Query().Get("regle"))), http.StatusSeeOther)
}

// lireAuditID : la condition est toujours écrite dans le code (jamais par
// l'utilisateur) ; les valeurs passent en paramètres SQL.
func (c *Console) lireAuditID(q *req, condition string, args []any, limite int) ([]ligneAudit, error) {
	requete := `SELECT id, le, qui, action, objet, avant, apres, adresse FROM audit WHERE ` + condition + ` ORDER BY id DESC LIMIT ?` // #nosec G202 -- condition écrite dans le code ; valeurs en paramètres
	rows, err := c.db.QueryContext(q.r.Context(), requete, append(args, limite)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ligneAudit
	for rows.Next() {
		var l ligneAudit
		if err := rows.Scan(&l.ID, &l.Le, &l.Qui, &l.Action, &l.Objet, &l.Avant, &l.Apres, &l.Adresse); err != nil {
			return nil, err
		}
		if !q.admin() {
			masquerLigneAudit(&l)
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// regleDeModele : refuse (et renvoie vers le modèle) une modification ou une
// suppression d'une règle gérée par un modèle. Vrai si refusé.
func (c *Console) regleDeModele(q *req, nom string) bool {
	rs, err := alertes.ListerRegles(q.r.Context(), c.db)
	if err != nil {
		return false
	}
	for _, r := range rs {
		if r.Nom != nom {
			continue
		}
		if m, lien := modeleDeRegle(r); m != nil {
			c.retour(q, lien, fmt.Errorf("règle gérée par le modèle « %s » : la changer dans le modèle (copie personnelle pour un modèle livré)", m.Titre), "")
			return true
		}
	}
	return false
}
