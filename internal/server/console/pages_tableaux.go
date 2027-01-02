// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/prometheus/prometheus/model/labels"

	"mirador-stack/internal/gardien"
	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/modeles"
	essais "mirador-stack/internal/sondes"
)

// --- Cache des requêtes ----------------------------------------------------------
//
// Deux personnes qui regardent le même tableau (ou une page rechargée) ne
// refont pas les calculs : résultats gardés 20 s, 400 entrées et 32 Mio
// d'étiquettes au plus (SPEC § 312).

type cacheRequetes struct {
	mu     sync.Mutex
	tout   map[string]entreeRequete
	octets int
}

// garder range un résultat. Trop gros à lui seul : pas gardé (il est recalculé
// à la demande).
func (x *cacheRequetes) garder(cle string, e entreeRequete) {
	e.octets = len(cle) + 200
	for i := range e.ech {
		e.octets += 32
		e.ech[i].Etiquettes.Range(func(l labels.Label) { e.octets += len(l.Name) + len(l.Value) })
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	if avant, ok := x.tout[cle]; ok {
		x.octets -= avant.octets
		delete(x.tout, cle)
	}
	if e.octets > cacheOctetsMax/2 {
		return
	}
	if len(x.tout) >= cacheRequetesMax || x.octets+e.octets > cacheOctetsMax {
		x.tout, x.octets = map[string]entreeRequete{}, 0
	}
	x.tout[cle] = e
	x.octets += e.octets
}

type entreeRequete struct {
	ech    []alertes.Echantillon
	err    error
	expire time.Time
	parc   bool // lu par instantParc (sans la limite de 2 000 séries)
	octets int  // place prise (garder)
}

const (
	dureeCacheRequete = 20 * time.Second
	cacheRequetesMax  = 400
	cacheOctetsMax    = 32 << 20
)

// instant : requête instantanée (avec cache).
func (c *Console) instant(ctx context.Context, expr string, t time.Time) ([]alertes.Echantillon, error) {
	return c.lireInstant(ctx, expr, t, false)
}

// instantParc : comme instant, sans la limite de 2 000 séries
// (alertes.Lecteur.InstantParc). Expression écrite dans le code seulement.
func (c *Console) instantParc(ctx context.Context, expr string, t time.Time) ([]alertes.Echantillon, error) {
	return c.lireInstant(ctx, expr, t, true)
}

// lireInstant rend toujours une copie de ce qui est gardé en mémoire : les
// pages trient leur liste sur place (revue du 02/01 : deux pages ouvertes en
// même temps mélangeaient la liste partagée, une ligne en double, une perdue).
func (c *Console) lireInstant(ctx context.Context, expr string, t time.Time, parc bool) (ech []alertes.Echantillon, err error) {
	defer func() { noterLecture(ctx, err) }()
	if c.lecteur == nil {
		return nil, errSansMetriques
	}
	// Compte limité (SPEC § 176) : son résultat (filtré) n'est jamais servi à
	// un autre compte, ni l'inverse.
	cle := perimetreDe(ctx).cle() + expr
	// Heure passée (cause probable d'une alerte d'hier, SPEC § 98) : l'heure
	// fait partie de la clé, sinon le résultat de « maintenant » était servi
	// pour une autre heure, et l'inverse (revue du 17/12). Près de
	// maintenant (moins d'une minute), la clé reste l'expression seule :
	// deux pages ouvertes à quelques secondes d'écart partagent le calcul.
	maintenant := c.maintenant()
	if t.Before(maintenant.Add(-time.Minute)) {
		cle += "\x00@" + strconv.FormatInt(t.Unix(), 10)
	}
	c.cache.mu.Lock()
	e, ok := c.cache.tout[cle]
	c.cache.mu.Unlock()
	// Expiration sur l'horloge réelle, pas sur t (une heure passée donnait
	// une entrée déjà expirée, ou valable bien trop longtemps).
	// La même expression saisie (limitée) et lue pour le parc (sans limite)
	// ne partagent ni leur erreur ni un résultat au-delà de la limite. En
	// dessous, la réponse est la même des deux côtés (SPEC § 625).
	if ok && maintenant.Before(e.expire) && (e.parc == parc || e.err == nil && len(e.ech) <= alertes.LecteurSeriesMax) {
		return slices.Clone(e.ech), e.err
	}
	lire := c.lecteur.Instant
	if parc {
		lire = c.lecteur.InstantParc
	}
	ech, err = lire(ctx, expr, t)
	// Requête annulée (page quittée ou rechargée pendant le calcul) : jamais
	// gardée en cache, sinon les pages suivantes, d'autres personnes
	// comprises, affichaient « Context canceled » (retour du 20/11).
	// « Serveur occupé » non plus : ce n'est pas la réponse à cette lecture.
	if err != nil && (requeteAnnulee(ctx, err) || errors.Is(err, alertes.ErrOccupe)) {
		return ech, err
	}
	c.cache.garder(cle, entreeRequete{ech: slices.Clone(ech), err: err, expire: maintenant.Add(dureeCacheRequete), parc: parc})
	return ech, err
}

// lecturePassagere : lecture non faite (page quittée, serveur occupé). Un
// calcul qui en dépend ne va pas dans un cache partagé (SPEC § 317).
func lecturePassagere(ctx context.Context, err error) bool {
	return ctx.Err() != nil || err != nil && (requeteAnnulee(ctx, err) || errors.Is(err, alertes.ErrOccupe))
}

// requeteAnnulee : erreur due à l'annulation de la requête (contexte annulé
// ou dépassé), et non à l'expression ou aux données.
func requeteAnnulee(ctx context.Context, err error) bool {
	if ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	m := strings.ToLower(err.Error())
	return strings.Contains(m, "canceled") || strings.Contains(m, "cancelled") || strings.Contains(m, "deadline exceeded")
}

// --- Vues des panneaux ---------------------------------------------------------------

type vueValeur struct {
	Texte, Couleur, Legende, Lien string
	Brut                          float64
	// Barre : pourcentage d'une colonne de tableau (0 à 100), dessiné en
	// petite barre à côté du texte (maquette du 26/11).
	Barre bool
	Pct   float64
	// mesure : valeur mise en forme (pas une étiquette) ; écrite à
	// l'anglaise quand l'interface est en anglais.
	mesure bool
	// Machine : nom qui peut être celui d'une machine suivie (VM ou conteneur
	// d'un hyperviseur) : lien vers sa fiche si elle existe (SPEC § 563).
	Machine bool
	// zeroCalcule : 0 donné par « or vector(0) » quand rien n'est reçu ; ce
	// n'est pas une donnée (SPEC § 572).
	zeroCalcule bool
}

type vueBarre struct {
	Nom, Texte, Couleur string
	Valeur, Max         float64
	Prevision           string // « plein dans 18 j » (SPEC § 31), vide sinon
	Urgent              bool   // plein dans moins de 7 jours
}

type vuePanneau struct {
	P        *Panneau
	Erreur   string
	Note     string // ex. « 60 sur 1 480 : les plus critiques » (grand parc, SPEC § 141)
	Chiffres []vueValeur
	Barres   []vueBarre
	Entetes  []string
	Lignes   [][]vueValeur
	Courbe   string // adresse des données de la courbe
	// CourbeJSON : données déjà calculées (aperçu de l'éditeur : le panneau
	// n'est pas encore enregistré, Courbe vaut alors « apercu »).
	CourbeJSON string
	// Vide : pourquoi ce panneau n'a rien à montrer (SPEC § 284).
	Vide string
	// RienASignaler : liste vide, et les mesures arrivent bien.
	RienASignaler bool
}

type vueRangee struct {
	Titre    string
	francais string // voir Rangee.francais
	Enroulee bool
	Douze    bool // une largeur est choisie : grille de 12 colonnes
	Panneaux []vuePanneau
}

// ID : ancre de la rangée, la même dans les deux langues.
func (r vueRangee) ID() string {
	if r.francais != "" {
		return ancre(r.francais)
	}
	return ancre(r.Titre)
}

// NbProblemes : chiffres de la rangée en attention ou en erreur (sommaire
// du tableau, maquette du 26/11 : « Disques · 1 »).
func (r vueRangee) NbProblemes() int {
	n := 0
	for _, p := range r.Panneaux {
		for _, v := range p.Chiffres {
			if v.Couleur == "erreur" || v.Couleur == "attention" {
				n++
			}
		}
	}
	return n
}

// lienPeriode : une période du sélecteur, avec les filtres en cours.
type lienPeriode struct {
	Texte, URL string
	Actif      bool
}

// liensPeriodes : un lien par période proposée, filtres gardés.
func liensPeriodes(nom string, t *Tableau, vals map[string]string, active string) []lienPeriode {
	var out []lienPeriode
	for _, p := range periodesProposees {
		q := url.Values{}
		for _, v := range t.Variables {
			if x := vals[v.Nom]; x != "" {
				q.Set(v.Nom, x)
			}
		}
		q.Set("periode", p)
		out = append(out, lienPeriode{Texte: dureeFr(p), URL: "/dashboards/" + url.PathEscape(nom) + "?" + q.Encode(), Actif: p == active})
	}
	return out
}

type vueVariable struct {
	Nom, Titre, Valeur string
	Choix              []string
	lue                bool // false : requête en échec, liste inconnue
}

type donneesTableau struct {
	T           *Tableau
	Variables   []vueVariable
	Rangees     []vueRangee
	Periode     string
	Periodes    []string
	Requete     string // filtres et période, pour les liens
	Tableaux    []*Tableau
	LienMachine bool
	Installe    bool // false : aperçu d'un tableau du catalogue
	Liens       []lienPeriode
}

var periodesProposees = []string{"1h", "6h", "24h", "7d", "30d"}

// lireFiltres : valeurs des variables (vérifiées) et période.
func lireFiltres(t *Tableau, v url.Values) (map[string]string, string, time.Duration, error) {
	vals := map[string]string{}
	for _, va := range t.Variables {
		x := strings.TrimSpace(v.Get(va.Nom))
		if x != "" && !reValeurVariable.MatchString(x) {
			return nil, "", 0, fmt.Errorf("filtre %s : caractères non permis", va.Nom)
		}
		vals[va.Nom] = x
	}
	p := periodeCourante(v.Get("periode"))
	if p == "" {
		p = t.Periode
	}
	d, err := lirePeriode(p)
	if err != nil {
		return nil, "", 0, err
	}
	return vals, p, d, nil
}

// pasPour : environ 300 points par courbe (lisible et léger).
func pasPour(periode time.Duration) time.Duration {
	p := (periode / 300).Truncate(time.Second)
	if p < 15*time.Second {
		p = 15 * time.Second
	}
	return p
}

// evaluerTableau calcule tous les panneaux (sauf les courbes, chargées par
// le navigateur). seulement : titres des rangées à garder (vide = toutes).
func (c *Console) evaluerTableau(ctx context.Context, t *Tableau, vals map[string]string, periode string, d time.Duration,
	maintenant time.Time, seulement map[string]bool) []vueRangee {
	pas := pasPour(d)
	qs := url.Values{}
	for k, v := range vals {
		if v != "" && !strings.HasPrefix(k, prefixeTous) {
			qs.Set(k, v)
		}
	}
	qs.Set("periode", periode)
	var out []vueRangee
	for ri := range t.Rangees {
		r := &t.Rangees[ri]
		if seulement != nil && !seulement[r.Titre] {
			continue
		}
		vr := vueRangee{Titre: r.Titre, francais: r.francais, Enroulee: r.Enroulee, Douze: largeurChoisie(r)}
		for pi := range r.Panneaux {
			p := &r.Panneaux[pi]
			vp := vuePanneau{P: p}
			if p.Type == PanneauCourbe {
				q := url.Values{}
				for k, v := range qs {
					q[k] = v
				}
				q.Set("tableau", t.Nom)
				q.Set("panneau", strconv.Itoa(ri)+"."+strconv.Itoa(pi))
				vp.Courbe = "/data/chart?" + q.Encode()
			} else if err := c.remplirPanneau(ctx, &vp, vals, pas, d, maintenant); err != nil {
				vp.Erreur = err.Error()
			}
			vr.Panneaux = append(vr.Panneaux, vp)
		}
		out = append(out, vr)
	}
	return out
}

func valeurVue(v float64, unite string, dec *int, seuils []Seuil, cs []Correspondance) vueValeur {
	if txt, coul, ok := correspondance(v, cs); ok {
		return vueValeur{Texte: txt, Couleur: coul, Brut: v}
	}
	return vueValeur{Texte: formater(v, unite, dec), Couleur: couleur(v, seuils), Brut: v, mesure: true}
}

func nomSerie(e labels.Labels) string {
	e = etiquettesSansSecret(e)
	var parts []string
	e.Range(func(l labels.Label) {
		if l.Name != "__name__" {
			parts = append(parts, l.Name+"="+l.Value)
		}
	})
	if len(parts) == 0 {
		return e.Get("__name__")
	}
	return strings.Join(parts, ", ")
}

// etiquettesSansSecret : étiquettes d'une série telles qu'on les montre
// (SPEC § 592). Une adresse testée y est coupée avant son jeton ; la mesure,
// elle, garde l'adresse entière. Rien à cacher : les mêmes, sans copie.
func etiquettesSansSecret(e labels.Labels) labels.Labels {
	e = alertes.EtiquettesMontrees(e)
	var b *labels.Builder
	e.Range(func(l labels.Label) {
		if propre := essais.TexteSansSecret(l.Value); propre != l.Value {
			if b == nil {
				b = labels.NewBuilder(e)
			}
			b.Set(l.Name, propre)
		}
	})
	if b == nil {
		return e
	}
	return b.Labels()
}

// remplirPanneau : chiffre, barres ou tableau (requêtes instantanées).
func (c *Console) remplirPanneau(ctx context.Context, vp *vuePanneau, vals map[string]string, pas, d time.Duration, t time.Time) error {
	p := vp.P
	switch p.Type {
	case PanneauChiffre, PanneauBarres:
		var prev map[string]float64
		if p.Type == PanneauBarres && p.PrevisionDisque {
			prev = c.previsionsDisques(ctx, substituer(filtreDisques, vals, pas, d), t)
		}
		for _, rq := range p.Requetes {
			ech, err := c.instant(ctx, substituer(rq.Expr, vals, pas, d), t)
			if err != nil {
				return err
			}
			sort.Slice(ech, func(i, j int) bool { return nomSerie(ech[i].Etiquettes) < nomSerie(ech[j].Etiquettes) })
			max := 0.0
			for _, e := range ech {
				max = math.Max(max, e.Valeur)
			}
			switch p.Unite {
			case "percent":
				max = 100
			case "percentunit":
				max = 1
			}
			for _, e := range ech {
				nom := legende(rq.Legende, etiquettesSansSecret(e.Etiquettes).Get, nomSerie(e.Etiquettes))
				v := valeurVue(e.Valeur, p.Unite, p.Decimales, p.Seuils, p.Correspondances)
				if p.Type == PanneauChiffre {
					v.Legende = nom
					v.zeroCalcule = e.Valeur == 0 && e.Etiquettes.IsEmpty() && strings.Contains(rq.Expr, "vector(0)")
					vp.Chiffres = append(vp.Chiffres, v)
				} else {
					b := vueBarre{Nom: nom, Texte: v.Texte, Couleur: v.Couleur, Valeur: math.Max(0, e.Valeur), Max: max}
					if j, ok := prev[e.Etiquettes.Get("instance")+"|"+e.Etiquettes.Get("mountpoint")]; ok {
						b.Prevision, b.Urgent = pleinDans(j), j < 7
					}
					vp.Barres = append(vp.Barres, b)
				}
			}
		}
		// Une seule valeur : pas besoin de légende.
		if len(vp.Chiffres) == 1 {
			vp.Chiffres[0].Legende = ""
		}
		// Grand parc (SPEC § 141) : au-delà de 60 barres, les 60 les plus
		// critiques d'après les seuils (avant : les 60 premières par nom,
		// un disque plein en « z… » ne se voyait pas).
		vp.Barres, vp.Note = garderCritiques(vp.Barres, p.Seuils)
	case PanneauTableau:
		return c.remplirTableau(ctx, vp, vals, pas, d, t)
	}
	return nil
}

// rangTableau : un jeu d'étiquettes et la valeur de chaque requête.
type rangTableau struct {
	cle    string
	etq    map[string]string
	valeur map[string]float64
}

// maxFormesTableau : jeux de noms d'étiquettes différents au-delà desquels on
// ne réunit plus rien (tableau importé très hétéroclite).
const maxFormesTableau = 30

// reunirLignes : une requête peut donner moins de détails qu'une autre
// (« modèle » par disque d'un côté, « état » par disque de l'autre) : sans
// réunion, un même disque avait deux lignes à moitié vides (bug 44). Une ligne
// rejoint celle qui a les mêmes étiquettes et d'autres en plus. Au moindre
// doute (deux lignes possibles qui se contredisent, valeur déjà remplie), les
// lignes restent séparées : jamais deux appareils ou deux disques mélangés.
func reunirLignes(lignes []*rangTableau) []*rangTableau {
	trier := func() { slices.SortFunc(lignes, func(a, b *rangTableau) int { return strings.Compare(a.cle, b.cle) }) }
	trier()
	formes := map[string][]string{} // jeux de noms d'étiquettes
	for _, l := range lignes {
		n := slices.Sorted(maps.Keys(l.etq))
		formes[strings.Join(n, "\x00")] = n
	}
	if len(formes) < 2 || len(formes) > maxFormesTableau {
		return lignes
	}
	// Du plus détaillé au moins détaillé.
	ordre := slices.Collect(maps.Values(formes))
	slices.SortFunc(ordre, func(a, b []string) int { return cmp.Or(cmp.Compare(len(b), len(a)), slices.Compare(a, b)) })
	for _, noms := range ordre {
		if len(noms) == 0 {
			continue // aucune étiquette : rien ne dit de qui il s'agit
		}
		partie := func(l *rangTableau) (string, bool) {
			var b strings.Builder
			for _, n := range noms {
				v, ok := l.etq[n]
				if !ok {
					return "", false
				}
				b.WriteString(v + "\x00")
			}
			return b.String(), true
		}
		candidats := map[string][]*rangTableau{} // lignes plus détaillées, par valeurs de ces étiquettes
		for _, l := range lignes {
			if len(l.etq) > len(noms) {
				if k, ok := partie(l); ok {
					candidats[k] = append(candidats[k], l)
				}
			}
		}
		retirees := map[*rangTableau]bool{}
		for _, l := range lignes {
			if len(l.etq) != len(noms) {
				continue
			}
			k, ok := partie(l)
			if !ok || len(candidats[k]) == 0 || !concordent(l, candidats[k]) {
				continue
			}
			garde := candidats[k][0]
			for _, x := range append([]*rangTableau{l}, candidats[k][1:]...) {
				maps.Copy(garde.etq, x.etq)
				maps.Copy(garde.valeur, x.valeur)
				retirees[x] = true
			}
		}
		if len(retirees) > 0 {
			lignes = slices.DeleteFunc(lignes, func(l *rangTableau) bool { return retirees[l] })
		}
	}
	for _, l := range lignes {
		var b strings.Builder
		for _, n := range slices.Sorted(maps.Keys(l.etq)) {
			b.WriteString(n + "=" + l.etq[n] + ",")
		}
		l.cle = b.String()
	}
	trier()
	return lignes
}

// concordent : ces lignes parlent-elles d'une seule et même chose ? Plusieurs
// lignes plus détaillées (modèle d'un côté, version de l'autre) ne se
// réunissent que si l'étiquette commune est une machine, qu'elles n'ajoutent
// chacune qu'une étiquette, et que rien ne se contredit.
func concordent(l *rangTableau, plus []*rangTableau) bool {
	if len(plus) > 1 && (l.etq["instance"] == "" || len(plus) > maxFormesTableau) {
		return false
	}
	etq, valeur := maps.Clone(l.etq), maps.Clone(l.valeur)
	for _, x := range plus {
		if len(plus) > 1 && len(x.etq) != len(l.etq)+1 {
			return false
		}
		for n, v := range x.etq {
			if avant, ok := etq[n]; ok && avant != v {
				return false
			}
			etq[n] = v
		}
		for id, v := range x.valeur {
			if _, ok := valeur[id]; ok {
				return false
			}
			valeur[id] = v
		}
	}
	return true
}

// remplirTableau : une ligne par chose mesurée, une colonne par requête
// (comme la transformation « merge » de Grafana).
func (c *Console) remplirTableau(ctx context.Context, vp *vuePanneau, vals map[string]string, pas, d time.Duration, t time.Time) error {
	p := vp.P
	lignes := map[string]*rangTableau{}
	masque := map[string]bool{"__name__": true, "Time": true}
	for _, m := range p.Masquer {
		masque[m] = true
	}
	etiquettes := map[string]bool{}
	for _, rq := range p.Requetes {
		ech, err := c.instant(ctx, substituer(rq.Expr, vals, pas, d), t)
		if err != nil {
			return err
		}
		for _, e := range ech {
			etq := map[string]string{}
			var cle []string
			montrees := etiquettesSansSecret(e.Etiquettes)
			e.Etiquettes.Range(func(l labels.Label) {
				if !masque[l.Name] {
					etq[l.Name] = montrees.Get(l.Name)
					cle = append(cle, l.Name+"="+l.Value) // entière : deux jetons, deux lignes
					etiquettes[l.Name] = true
				}
			})
			k := strings.Join(cle, ",")
			li := lignes[k]
			if li == nil {
				li = &rangTableau{cle: k, etq: etq, valeur: map[string]float64{}}
				lignes[k] = li
			}
			li.valeur[rq.ID] = e.Valeur
		}
	}
	cols := p.Colonnes
	if len(cols) == 0 {
		var noms []string
		for n := range etiquettes {
			noms = append(noms, n)
		}
		sort.Strings(noms)
		for _, n := range noms {
			cols = append(cols, Colonne{Champ: n, Titre: n})
		}
		for _, rq := range p.Requetes {
			cols = append(cols, Colonne{Champ: rq.ID, Titre: rq.ID})
		}
	}
	ids := map[string]bool{}
	for _, rq := range p.Requetes {
		ids[rq.ID] = true
	}
	var gardees []Colonne
	for _, co := range cols {
		if !masque[co.Champ] && (ids[co.Champ] || etiquettes[co.Champ]) {
			gardees = append(gardees, co)
		}
	}
	for _, co := range gardees {
		vp.Entetes = append(vp.Entetes, co.Titre)
	}
	rangees := reunirLignes(slices.Collect(maps.Values(lignes)))
	if len(rangees) > 500 {
		rangees = rangees[:500]
	}
	for _, li := range rangees {
		var rang []vueValeur
		for _, co := range gardees {
			if ids[co.Champ] {
				v, ok := li.valeur[co.Champ]
				if !ok {
					rang = append(rang, vueValeur{Texte: ""})
					continue
				}
				u, dec, s, cs := co.Unite, co.Decimales, co.Seuils, co.Correspondances
				if u == "" {
					u = p.Unite
				}
				if dec == nil {
					dec = p.Decimales
				}
				if s == nil && len(p.Colonnes) == 0 {
					s = p.Seuils
				}
				if cs == nil && len(p.Colonnes) == 0 {
					cs = p.Correspondances
				}
				vv := valeurVue(v, u, dec, s, cs)
				switch u {
				case "percent":
					vv.Barre, vv.Pct = true, math.Max(0, math.Min(100, v))
				case "percentunit":
					vv.Barre, vv.Pct = true, math.Max(0, math.Min(100, v*100))
				}
				rang = append(rang, vv)
				continue
			}
			vv := vueValeur{Texte: li.etq[co.Champ], Machine: co.Champ == "nom"}
			if co.Champ == "instance" && vv.Texte != "" {
				vv.Lien = "/machines/" + url.PathEscape(vv.Texte)
			}
			rang = append(rang, vv)
		}
		vp.Lignes = append(vp.Lignes, rang)
	}
	return nil
}

// variables : choix de chaque filtre (valeurs vues sur le dernier jour).
func (c *Console) variables(ctx context.Context, t *Tableau, vals map[string]string, maintenant time.Time) []vueVariable {
	var out []vueVariable
	for _, v := range t.Variables {
		vv := vueVariable{Nom: v.Nom, Titre: v.Titre, Valeur: vals[v.Nom]}
		vv.Choix, vv.lue = c.choixVariable(ctx, v, vals, maintenant)
		out = append(out, vv)
	}
	return out
}

// choixVariable : valeurs proposées par un filtre (label_values), triées.
// false si la requête échoue (liste inconnue).
func (c *Console) choixVariable(ctx context.Context, v Variable, vals map[string]string, maintenant time.Time) ([]string, bool) {
	m := reLabelValues.FindStringSubmatch(v.Requete)
	if m == nil || c.lecteur == nil {
		return nil, false
	}
	vues := map[string]bool{}
	if perimetreDe(ctx).coupuresVues() != nil {
		// Compte limité, et une machine supprimée portait un de ses noms : seules
		// les dates des points disent à qui est la série (SPEC § 316).
		expr, err := requeteVariable(v.Requete, vals)
		if err != nil {
			return nil, false
		}
		ech, err := c.instant(ctx, expr, maintenant)
		if err != nil {
			return nil, false
		}
		for _, e := range ech {
			vues[e.Etiquettes.Get(m[2])] = true
		}
	} else {
		// Liste seulement : aucune valeur n'est lue (SPEC § 618).
		series, err := c.lecteur.Series(ctx, substituer(m[1], vals, time.Minute, time.Hour), maintenant.Add(-unJour), maintenant)
		noterLecture(ctx, err)
		if err != nil {
			return nil, false
		}
		for _, e := range series {
			vues[e.Get(m[2])] = true
		}
	}
	var choix []string
	for x := range vues {
		if x != "" && reValeurVariable.MatchString(x) && essais.TexteSansSecret(x) == x {
			choix = append(choix, x)
		}
	}
	sort.Strings(choix)
	return choix, true
}

// Filtre de machines sur « tous » (retour du 04/12) : avant, il devenait
// instance=~".*", donc toutes les machines du parc. Le tableau Proxmox VE
// montrait ainsi le CPU, la mémoire… de toutes les machines, pas seulement
// des nœuds. Maintenant, comme « All » dans Grafana : les machines de la
// liste du filtre seulement. Limité aux filtres sur l'étiquette instance :
// pour les autres (site, interface, Wi-Fi…), des séries sans l'étiquette
// disparaîtraient. Valeurs rangées sous une clé interne de vals, jamais
// reprise dans les adresses.
const (
	prefixeTous     = "\x00tous:"
	tousMachinesMax = 2000 // au-delà : =~".*" (même résultat en pratique, requête plus courte)
)

func cleTous(nom string) string { return prefixeTous + nom }

// completerTous : pour chaque filtre de machines laissé sur « tous », range
// la liste de ses machines (expression régulière d'égalités). Liste
// inconnue (requête en échec) : rien, l'ancien =~".*" s'applique.
// lues : listes déjà lues par variables() avec les mêmes valeurs, nil sinon.
func (c *Console) completerTous(ctx context.Context, t *Tableau, vals map[string]string, maintenant time.Time, lues []vueVariable) {
	for i, v := range t.Variables {
		if vals[v.Nom] != "" {
			continue
		}
		m := reLabelValues.FindStringSubmatch(v.Requete)
		if m == nil || m[2] != "instance" {
			continue
		}
		var choix []string
		var ok bool
		if lues != nil {
			choix, ok = lues[i].Choix, lues[i].lue // même liste pas relue (SPEC § 625)
			lues = nil                             // un filtre suivant dépend de celui-ci
		} else {
			choix, ok = c.choixVariable(ctx, v, vals, maintenant)
		}
		if !ok || len(choix) > tousMachinesMax {
			continue
		}
		vals[cleTous(v.Nom)] = alternance(choix)
	}
}

// alternance : « a|b|c » où chaque valeur est prise telle quelle (points et
// « + » échappés), écrite pour une chaîne PromQL (barres obliques doublées).
func alternance(valeurs []string) string {
	parts := make([]string, len(valeurs))
	for i, x := range valeurs {
		parts[i] = strings.ReplaceAll(regexp.QuoteMeta(x), `\`, `\\`)
	}
	return strings.Join(parts, "|")
}

func (c *Console) pageTableau(q *req) {
	t, installe := c.tableauOuCatalogue(q.r.PathValue("nom"))
	if t == nil {
		c.rendreCode(q, http.StatusNotFound, "introuvable", "Tableau introuvable", "tableaux", nil)
		return
	}
	// Tableau fourni : textes dans la langue de l'interface (SPEC § 159).
	t = c.traduireSi(q.l, t)
	// Période de l'adresse, sinon celle retenue par le compte (SPEC § 182).
	vals, periode, d, err := lireFiltres(t, c.periodeRetenue(q))
	if err != nil {
		c.flash(q, "", err.Error())
		vals, periode, d = map[string]string{}, t.Periode, 6*time.Hour
	}
	ctx := q.r.Context()
	vis := c.variables(ctx, t, vals, q.t) // avant completerTous : listes affichées sans la clé interne
	c.completerTous(ctx, t, vals, q.t, vis)
	dt := donneesTableau{T: t, Installe: installe, Periode: periode, Periodes: periodesProposees, Tableaux: c.listeTableaux(),
		Variables: vis, Rangees: traduireVues(q.l, c.evaluerTableau(ctx, t, vals, periode, d, q.t, nil)),
		Liens: liensPeriodes(t.Nom, t, vals, periode)}
	c.expliquerPanneaux(ctx, q.l, dt.Rangees, vals, d, q.t)
	for i := range dt.Liens {
		dt.Liens[i].Texte = q.V(dt.Liens[i].Texte)
	}
	c.courbesDansLaPage(q, dt.Rangees, vals, d)
	c.rendre(q, "tableau", t.Titre, "tableaux", dt)
}

// Courbes dans la page (R2, SPEC § 200) : les premières courbes visibles
// sont calculées pendant la page et posées dans data-json ; le navigateur
// les dessine sans attendre une seconde demande. Calcul en parallèle, avec
// un temps borné : une courbe pas prête à temps est demandée comme avant.
const (
	courbesDansLaPageMax   = 4
	courbesDansLaPageDelai = 300 * time.Millisecond
	courbeDansLaPageTaille = 64 << 10 // au-delà : demandée à part (page légère)
)

// courbesTardives : courbes qui n'étaient pas prêtes dans la page la dernière
// fois. Sur 3 000 conteneurs sans filtre, la page attendait 300 ms pour rien à
// chaque ouverture, et le navigateur refaisait le calcul (SPEC § 625) ; elles
// sont laissées au navigateur pendant 10 minutes.
type courbesTardives struct {
	mu     sync.Mutex
	jusqua map[string]time.Time // adresse de la courbe (filtres et période compris)
}

const (
	dureeCourbeTardive = 10 * time.Minute
	courbesTardivesMax = 200
)

func (k *courbesTardives) tardive(courbe string, t time.Time) bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	return t.Before(k.jusqua[courbe])
}

func (k *courbesTardives) noter(courbe string, t time.Time) {
	k.mu.Lock()
	defer k.mu.Unlock()
	maps.DeleteFunc(k.jusqua, func(_ string, fin time.Time) bool { return !t.Before(fin) })
	if k.jusqua == nil || len(k.jusqua) >= courbesTardivesMax {
		k.jusqua = map[string]time.Time{}
	}
	k.jusqua[courbe] = t.Add(dureeCourbeTardive)
}

func (c *Console) courbesDansLaPage(q *req, rs []vueRangee, vals map[string]string, d time.Duration) {
	if c.lecteur == nil || estPrecharge(q.r) {
		return
	}
	var cibles []*vuePanneau
	premieres := 0
	for ri := range rs {
		if rs[ri].Enroulee {
			continue // rangée repliée : rien n'est dessiné avant ouverture
		}
		for pi := range rs[ri].Panneaux {
			vp := &rs[ri].Panneaux[pi]
			if vp.P != nil && vp.P.Type == PanneauCourbe && vp.Courbe != "" && premieres < courbesDansLaPageMax {
				premieres++
				if !c.courbesTardives.tardive(vp.Courbe, q.t) {
					cibles = append(cibles, vp)
				}
			}
		}
	}
	if len(cibles) == 0 {
		return
	}
	ctx, fin := context.WithTimeout(q.r.Context(), courbesDansLaPageDelai)
	defer fin()
	resultats := make([]string, len(cibles))
	var g sync.WaitGroup
	for i, vp := range cibles {
		g.Add(1)
		go func() {
			defer g.Done()
			defer gardien.Rattraper("courbes des tableaux")
			u, err := url.Parse(vp.Courbe)
			if err != nil {
				return
			}
			donnees := c.calculerCourbe(ctx, q, vp.P, vals, d, u.Query())
			if ctx.Err() != nil && q.r.Context().Err() == nil {
				c.courbesTardives.noter(vp.Courbe, q.t)
			}
			if ctx.Err() != nil || donnees.Erreur != "" {
				return // trop tard ou en erreur : le navigateur redemandera
			}
			if b, err := json.Marshal(donnees); err == nil && len(b) <= courbeDansLaPageTaille {
				resultats[i] = string(b)
			}
		}()
	}
	g.Wait()
	for i, vp := range cibles {
		vp.CourbeJSON = resultats[i]
	}
}

// evaluerTableauL : comme evaluerTableau, textes d'un tableau fourni dans la
// langue demandée (titres, légendes, valeurs, messages). seulement : titres
// des rangées en français, comme dans le tableau livré.
func (c *Console) evaluerTableauL(ctx context.Context, l i18n.Langue, t *Tableau, vals map[string]string, periode string,
	d time.Duration, maintenant time.Time, seulement map[string]bool) []vueRangee {
	tt := c.traduireSi(l, t)
	if tt != t && seulement != nil {
		s := make(map[string]bool, len(seulement))
		for k, v := range seulement {
			s[i18n.T(l, k)] = v
		}
		seulement = s
	}
	rs := traduireVues(l, c.evaluerTableau(ctx, tt, vals, periode, d, maintenant, seulement))
	c.expliquerPanneaux(ctx, l, rs, vals, d, maintenant)
	return rs
}

// traduireVues : valeurs mises en forme (« 12,5 Gio » → « 12.5 GiB ») et
// messages des panneaux dans la langue demandée. Les titres viennent du
// tableau (déjà traduit par traduireTableau).
func traduireVues(l i18n.Langue, rs []vueRangee) []vueRangee {
	if l != i18n.EN {
		return rs
	}
	val := func(v *vueValeur) {
		if v.mesure {
			v.Texte = i18n.Valeur(l, v.Texte)
		}
	}
	for ri := range rs {
		for pi := range rs[ri].Panneaux {
			p := &rs[ri].Panneaux[pi] // #nosec G602 -- ri et pi viennent des range juste au-dessus
			p.Erreur, p.Note = i18n.Message(l, p.Erreur), i18n.Message(l, p.Note)
			for i := range p.Chiffres {
				val(&p.Chiffres[i])
			}
			for i := range p.Barres {
				p.Barres[i].Texte = i18n.Valeur(l, p.Barres[i].Texte)
				p.Barres[i].Prevision = i18n.Message(l, p.Barres[i].Prevision)
			}
			for i := range p.Lignes {
				for j := range p.Lignes[i] {
					val(&p.Lignes[i][j])
				}
			}
		}
	}
	return rs
}

// --- Données d'une courbe (JSON pour graphes.js) -------------------------------------

type jsonSerie struct {
	Nom string     `json:"nom"`
	V   []*float64 `json:"v"`
	// Couleur : variable CSS imposée (« --erreur » pour les 5xx) ; sinon la
	// palette, dans l'ordre (SPEC § 442).
	Couleur string `json:"couleur,omitempty"`
	// AuDela : points (rangs dans V) dont la vraie valeur est plus grande :
	// « > 2,5 s » (SPEC § 445).
	AuDela []int `json:"au_dela,omitempty"`
}

type jsonCourbe struct {
	Unite  string      `json:"unite"`
	X      []int64     `json:"x"` // secondes Unix
	Series []jsonSerie `json:"series"`
	Erreur string      `json:"erreur,omitempty"`
	// Vide : pourquoi il n'y a rien à tracer (SPEC § 284), déjà dans la
	// langue de l'interface.
	Vide string `json:"vide,omitempty"`
	// Seuil : seuil du modèle pour la machine affichée (pointillé), SPEC § 29.
	Seuil *float64 `json:"seuil,omitempty"`
	// Annotations : alertes et événements de la machine affichée, SPEC § 31.
	Annotations *annotationsCourbe `json:"annotations,omitempty"`
	// Empile : aires empilées ; Precedent : la seule courbe, 7 jours plus
	// tôt, sur les mêmes instants (comparaison, SPEC § 31).
	Empile    bool       `json:"empile,omitempty"`
	Precedent []*float64 `json:"precedent,omitempty"`
	// Calme : instants relevés mais sans aucune durée mesurée (rangs dans X) :
	// zone grise, ou pointillé s'ils sont peu nombreux, pas un trou (SPEC § 445, 456).
	Calme []int `json:"calme,omitempty"`
	// SansDuree : ceux de Calme où des requêtes sont arrivées, mais d'un
	// journal qui n'écrit pas leur durée. Total : toutes les requêtes par
	// minute, avec ou sans durée (SPEC § 460).
	SansDuree []int     `json:"sans_duree,omitempty"`
	Total     []float64 `json:"total,omitempty"`
	// Tranche : chaque valeur vaut pour les secondes qui suivent son instant
	// (messages d'une heure, d'un jour). Barres : dessinée en barres, posées
	// l'une sur l'autre (SPEC § 482).
	Tranche int64 `json:"tranche,omitempty"`
	Barres  bool  `json:"barres,omitempty"`
	// Fourchette : surface entre les deux courbes et point le plus haut
	// écrit ; Nb : requêtes par minute à chaque instant (SPEC § 456).
	Fourchette bool      `json:"fourchette,omitempty"`
	Nb         []float64 `json:"nb,omitempty"`
	// Habitude : zone grise « habituel à cette heure-ci » (SPEC § 190).
	Habitude *jsonHabitude `json:"habitude,omitempty"`
	// instances : machines présentes dans les séries (repères du parc,
	// SPEC § 188) ; pas envoyé au navigateur.
	instances []string
}

const seriesParCourbeMax = 50

// jsonHabitude : bas et haut habituels à chaque instant de X.
type jsonHabitude struct {
	Bas  []*float64 `json:"bas"`
	Haut []*float64 `json:"haut"`
}

func (c *Console) donneesCourbe(q *req) {
	w := q.w
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	p, vals, _, d, err := c.courbeDemandee(q)
	if p == nil || err != nil {
		code := http.StatusBadRequest
		if p == nil {
			code = http.StatusNotFound
		}
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(jsonCourbe{Erreur: q.T(err.Error())})
		return
	}
	ecrireCourbe(q, c.calculerCourbe(q.r.Context(), q, p, vals, d, q.r.URL.Query()))
}

// courbeDemandee : panneau « courbe » d'un tableau (?tableau=&panneau=),
// valeurs de ses filtres et période. Sert aussi à Explorer. Panneau inconnu :
// nil et une erreur.
func (c *Console) courbeDemandee(q *req) (*Panneau, map[string]string, string, time.Duration, error) {
	v := q.r.URL.Query()
	t, _ := c.tableauOuCatalogue(v.Get("tableau"))
	t = c.traduireSi(q.l, t) // légendes des courbes (SPEC § 159)
	var p *Panneau
	if t != nil {
		var ri, pi int
		if _, err := fmt.Sscanf(v.Get("panneau"), "%d.%d", &ri, &pi); err == nil &&
			ri >= 0 && ri < len(t.Rangees) && pi >= 0 && pi < len(t.Rangees[ri].Panneaux) {
			p = &t.Rangees[ri].Panneaux[pi]
		}
	}
	if p == nil || p.Type != PanneauCourbe {
		return nil, nil, "", 0, errors.New("panneau inconnu")
	}
	vals, periode, d, err := lireFiltres(t, v)
	if err == nil {
		c.completerTous(q.r.Context(), t, vals, q.t, nil)
	}
	return p, vals, periode, d, err
}

// calculerCourbe : données d'une courbe de tableau, comme graphes.js les
// demande (vals déjà complétées) ; reprise par la page du tableau pour
// ses premières courbes (R2, SPEC § 200).
func (c *Console) calculerCourbe(ctx context.Context, q *req, p *Panneau, vals map[string]string, d time.Duration, qv url.Values) jsonCourbe {
	// Compte limité (SPEC § 176) : ni seuil ni annotations d'une machine
	// hors de son périmètre (les mesures, elles, sont filtrées à la lecture).
	horsPerimetre := vals["instance"] != "" && !perimetreDe(ctx).voit(vals["instance"])
	donnees := c.courbe(ctx, p.Requetes, p.Unite, vals, d, q.t)
	if !horsPerimetre {
		donnees.Seuil = c.seuilModele(ctx, p.SeuilModele, vals["instance"])
	}
	c.expliquerCourbe(ctx, q.l, &donnees, p.Requetes, vals, d, q.t)
	donnees.Empile = p.Empile
	// Semaine dernière : même période décalée de 7 jours (une seule courbe).
	if qv.Get("comparer") == "1" && len(donnees.Series) == 1 && !p.Empile && d <= 7*24*time.Hour {
		avant := c.courbe(ctx, p.Requetes, p.Unite, vals, d, q.t.Add(-7*24*time.Hour))
		if len(avant.Series) == 1 && len(avant.Series[0].V) == len(donnees.X) {
			donnees.Precedent = avant.Series[0].V
		}
	}
	if n := len(donnees.X); n > 1 && qv.Get("annoter") == "1" && !horsPerimetre {
		fin := time.Unix(donnees.X[n-1], 0).Add(pasPour(d))
		if fin.After(q.t) {
			fin = q.t
		}
		donnees.Annotations = c.annotationsMachineL(ctx, vals["instance"], time.Unix(donnees.X[0], 0), fin, q.l)
	} else if n > 1 && qv.Get("annoter") == "" {
		// Tableau : changements des machines de la courbe (SPEC § 188). Séries
		// sans étiquette « instance » (somme par mode…) : la machine choisie
		// dans le filtre, s'il n'y en a qu'une.
		if len(donnees.instances) == 0 && uneSeuleMachine(vals["instance"]) {
			donnees.instances = []string{vals["instance"]}
		}
		fin := time.Unix(donnees.X[n-1], 0).Add(pasPour(d))
		if fin.After(q.t) {
			fin = q.t
		}
		donnees.Annotations = traduireAnnotations(c.annotationsParc(ctx, donnees.instances, time.Unix(donnees.X[0], 0), fin), q.l)
	}
	// Habitude (SPEC § 190) : une seule machine, une seule courbe.
	if p.Habitude != "" && c.opt.Habitudes != nil && !horsPerimetre && len(donnees.Series) == 1 && len(donnees.instances) == 1 {
		if bas, haut := c.opt.Habitudes.Bande(donnees.instances[0], p.Habitude, donnees.X); bas != nil {
			donnees.Habitude = &jsonHabitude{Bas: bas, Haut: haut}
		}
	}
	return donnees
}

// uneSeuleMachine : la valeur du filtre est un nom de machine, pas une
// expression (« a|b », « .* »). Un point seul est permis : « srv.lan ».
func uneSeuleMachine(valeur string) bool {
	return valeur != "" && !strings.ContainsAny(valeur, `|*+?^$()[]{}\`)
}

// seuilModele : seuil du modèle pour une seule machine qui le porte (nil
// sinon : plusieurs machines, ou modèle pas porté).
func (c *Console) seuilModele(ctx context.Context, s *SeuilModele, instance string) *float64 {
	if s == nil || !uneSeuleMachine(instance) {
		return nil
	}
	var id int64
	var groupe string
	if err := c.db.QueryRowContext(ctx, `SELECT id, groupe FROM machines WHERE nom = ?`, instance).Scan(&id, &groupe); err != nil {
		return nil
	}
	effs, err := modeles.Effectifs(ctx, c.db, id, groupe)
	if err != nil {
		return nil
	}
	for _, e := range effs {
		if e.Modele.Nom != s.Modele {
			continue
		}
		v, ok := e.Parametres[s.Parametre]
		if !ok {
			return nil
		}
		if s.Inverse {
			v = 100 - v
		}
		if s.Facteur != 0 {
			v *= s.Facteur
		}
		return &v
	}
	return nil
}

// ecrireCourbe : JSON d'une courbe. Compressé par avecCompression, comme les
// pages : ses compresseurs sont réutilisés. Avant, un compresseur neuf
// (~1 Mio) était créé pour chaque courbe demandée (SPEC § 451).
func ecrireCourbe(q *req, donnees jsonCourbe) {
	w := q.w
	donnees.Erreur = q.T(donnees.Erreur) // message dans la langue de l'interface (SPEC § 159)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(donnees)
}

// donneesVolumeLogs : lignes de logs reçues par minute, par machine (toutes,
// ou une seule avec ?instance=) ; compteur du serveur (SPEC § 18.20).
func (c *Console) donneesVolumeLogs(q *req) {
	v := q.r.URL.Query()
	d, err := lirePeriode(v.Get("periode"))
	if err != nil {
		d = 24 * time.Hour
	}
	sel := `mirador_logs_recues_total{job="mirador"}`
	if inst := v.Get("instance"); inst != "" {
		if !reValeurVariable.MatchString(inst) {
			q.w.WriteHeader(http.StatusBadRequest)
			ecrireCourbe(q, jsonCourbe{Erreur: "machine invalide"})
			return
		}
		sel = `mirador_logs_recues_total{job="mirador", instance="` + inst + `"}`
	}
	expr := `60 * sum by (instance) (rate(` + sel + `[$__rate_interval]))`
	c.ecrireCourbeSimple(q, Requete{ID: "A", Expr: expr, Legende: "{{instance}}"}, "lignes/min", d)
}

// ecrireCourbeSimple : JSON d'une seule requête, sans filtre de tableau, avec
// la raison d'un résultat vide.
func (c *Console) ecrireCourbeSimple(q *req, rq Requete, unite string, d time.Duration) {
	ctx, rs := q.r.Context(), []Requete{rq}
	donnees := c.courbe(ctx, rs, unite, nil, d, q.t)
	c.expliquerCourbe(ctx, q.l, &donnees, rs, nil, d, q.t)
	ecrireCourbe(q, donnees)
}

// courbe : séries alignées sur une même suite d'instants (format uPlot).
func (c *Console) courbe(ctx context.Context, rs []Requete, unite string, vals map[string]string, d time.Duration, t time.Time) jsonCourbe {
	out := jsonCourbe{Unite: unite}
	if c.lecteur == nil {
		out.Erreur = "métriques indisponibles"
		return out
	}
	pas := pasPour(d)
	fin := t.Truncate(pas)
	debut := fin.Add(-d)
	// Gardée 10 s, sauf pour un compte limité (SPEC § 523).
	var cle string
	if perimetreDe(ctx) == nil {
		cle = cleCourbe(rs, unite, vals, debut, fin, pas, d)
		if g, ok := c.courbes.lire(cle); ok {
			return g
		}
	}
	n := int(d/pas) + 1
	out.X = make([]int64, n)
	for i := range out.X {
		out.X[i] = debut.Add(time.Duration(i) * pas).Unix()
	}
	for _, rq := range rs {
		courbes, pasReel, err := c.lecteur.Plage(ctx, substituer(rq.Expr, vals, pas, d), debut, fin, pas)
		if err != nil {
			out.Erreur = err.Error()
			return out
		}
		if pasReel != pas {
			out.Erreur = "pas agrandi"
		}
		sort.Slice(courbes, func(i, j int) bool { return nomSerie(courbes[i].Etiquettes) < nomSerie(courbes[j].Etiquettes) })
		// Grand parc (SPEC § 141) : trop de séries, on garde celles qui
		// montent le plus haut (charge, mémoire, débit), puis l'ordre des noms.
		if reste := seriesParCourbeMax - len(out.Series); len(courbes) > reste && reste > 0 {
			sens := 1
			extreme := func(cb alertes.Courbe) float64 { return extremeSerie(cb.V, sens) }
			sort.SliceStable(courbes, func(i, j int) bool {
				if sens < 0 {
					return extreme(courbes[i]) < extreme(courbes[j])
				}
				return extreme(courbes[i]) > extreme(courbes[j])
			})
			out.Erreur = fmt.Sprintf("%d séries sur %s : les plus critiques ; filtrer pour voir les autres", seriesParCourbeMax, nombreLisible(len(courbes)+len(out.Series)))
			courbes = courbes[:reste]
			sort.Slice(courbes, func(i, j int) bool { return nomSerie(courbes[i].Etiquettes) < nomSerie(courbes[j].Etiquettes) })
		}
		for _, cb := range courbes {
			if len(out.Series) >= seriesParCourbeMax {
				out.Erreur = fmt.Sprintf("%d séries au plus affichées : filtrer", seriesParCourbeMax)
				break
			}
			s := jsonSerie{Nom: legende(rq.Legende, etiquettesSansSecret(cb.Etiquettes).Get, nomSerie(cb.Etiquettes)), V: make([]*float64, n)}
			valeurs := make([]float64, n) // une réservation par série, pas une par point (SPEC § 451)
			for i, ts := range cb.T {
				k := int((ts/1000 - out.X[0]) / int64(pas/time.Second))
				if k >= 0 && k < n && !math.IsNaN(cb.V[i]) && !math.IsInf(cb.V[i], 0) {
					valeurs[k] = cb.V[i]
					s.V[k] = &valeurs[k]
				}
			}
			out.Series = append(out.Series, s)
			if m := cb.Etiquettes.Get("instance"); m != "" && !slices.Contains(out.instances, m) {
				out.instances = append(out.instances, m)
			}
		}
	}
	if cle != "" {
		c.courbes.garder(cle, out)
	}
	return out
}

// barresMax : barres affichées au plus dans un panneau « barres ».
const barresMax = 60

// sensCritique : +1 si une valeur haute est grave (seuils qui vont vers
// « erreur » en montant, cas par défaut), -1 si c'est une valeur basse
// (ex. jours restants d'un certificat).
func sensCritique(seuils []Seuil) int {
	grav := map[string]int{"ok": 0, "info": 1, "attention": 2, "erreur": 3}
	if len(seuils) < 2 {
		return 1
	}
	premier, dernier := grav[seuils[0].Couleur], grav[seuils[len(seuils)-1].Couleur]
	if premier > dernier {
		return -1
	}
	return 1
}

// extremeSerie : sommet (sens +1) ou creux (sens -1) d'une série, NaN ignorés.
func extremeSerie(v []float64, sens int) float64 {
	out := math.NaN()
	for _, x := range v {
		if math.IsNaN(x) || math.IsInf(x, 0) {
			continue
		}
		if math.IsNaN(out) || (sens >= 0 && x > out) || (sens < 0 && x < out) {
			out = x
		}
	}
	if math.IsNaN(out) {
		if sens < 0 {
			return math.Inf(1)
		}
		return math.Inf(-1)
	}
	return out
}

// garderCritiques : au plus barresMax barres, les plus critiques d'abord.
func garderCritiques(barres []vueBarre, seuils []Seuil) ([]vueBarre, string) {
	n := len(barres)
	if n <= barresMax {
		return barres, ""
	}
	sens := sensCritique(seuils)
	sort.SliceStable(barres, func(i, j int) bool {
		if sens < 0 {
			return barres[i].Valeur < barres[j].Valeur
		}
		return barres[i].Valeur > barres[j].Valeur
	})
	return barres[:barresMax], fmt.Sprintf("%d sur %s : les plus critiques d'abord", barresMax, nombreLisible(n))
}
