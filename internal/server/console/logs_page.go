// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"encoding/json"
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"mirador-stack/internal/durees"
	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/motifs"
	"mirador-stack/internal/server/stockage"
	"mirador-stack/internal/server/stockage/journaux"
)

// Page « Logs » (SPEC § 18.5, refaite en § 33) : filtres rangés en
// pastilles, histogramme, lignes compactes et détail au clic, messages
// regroupés, contexte d'une ligne. Le contenu des logs vient des machines :
// toujours affiché comme du texte (html/template échappe tout ; le mode
// direct construit les lignes avec textContent).

const (
	lignesAnalyse   = 2000 // lignes lues pour l'histogramme et les regroupements
	autourMax       = 200  // lignes avant / après au plus (contexte)
	autourFenetre   = time.Hour
	exportMax       = 10_000
	exclusionsMax   = 10
	rechercheMaxLen = 200
	exclureMaxLen   = 500
)

// filtresLogs : la recherche lue dans l'adresse (page, direct, export).
type filtresLogs struct {
	Champs    map[string]string   // égalités (machine, source…)
	Variantes map[string][]string // niveaux « et plus grave », anciens noms
	Exclus    map[string][]string
	Mots      string
	Contient  string
	Sans      []exclusionTexte // champ « Exclure » (SPEC § 341)
	Recherche string           // champ « Rechercher » tel que tapé
	Periode   string
	Debut     int64 // millisecondes
	Fin       int64
	Perso     bool // période choisie par zoom (de, a)
}

// niveauxPlusGraves : « err+ » et « warning+ » du filtre Niveau.
var niveauxPlusGraves = map[string][]string{
	"err+":     niveauxErreur,
	"warning+": append(append([]string{}, niveauxAvertissement...), niveauxErreur...),
}

var titresNiveauGrave = map[string]string{"err+": "err et plus grave", "warning+": "warning et plus grave"}

// lireRecherche : « mots entiers » et "texte exact" entre guillemets.
func lireRecherche(s string) (mots, contient string) {
	var reste []string
	for {
		i := strings.IndexByte(s, '"')
		if i < 0 {
			break
		}
		j := strings.IndexByte(s[i+1:], '"')
		if j < 0 {
			break
		}
		if contient == "" {
			contient = s[i+1 : i+1+j]
		} else {
			reste = append(reste, s[i+1:i+1+j]) // un seul texte exact : les autres deviennent des mots
		}
		s = s[:i] + " " + s[i+2+j:]
	}
	reste = append(reste, strings.Fields(strings.ReplaceAll(s, `"`, " "))...)
	return strings.Join(reste, " "), strings.TrimSpace(contient)
}

// motsDe : mots entiers (même découpage que le moteur : lettres et chiffres).
func motsDe(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

func lireFiltresLogs(v url.Values, t time.Time) (filtresLogs, error) {
	f := filtresLogs{Champs: map[string]string{}, Periode: v.Get("periode")}
	for _, ch := range champsLogs {
		x := strings.TrimSpace(v.Get(ch.Nom))
		if x == "" {
			continue
		}
		if !reValeurChamp.MatchString(x) {
			return f, errors.New(ch.Titre + " : caractères non permis")
		}
		if ch.Nom == "level" {
			if graves, ok := niveauxPlusGraves[x]; ok {
				f.Champs["level"] = graves[0]
				f.Variantes = map[string][]string{"level": graves[1:]}
				continue
			}
		}
		f.Champs[ch.Nom] = x
	}
	for _, s := range v["sans"] {
		nom, val, ok := strings.Cut(s, ":")
		if !ok || !champConnu(nom) || !reValeurChamp.MatchString(val) {
			return f, errors.New("exclusion invalide")
		}
		if f.Exclus == nil {
			f.Exclus = map[string][]string{}
		}
		f.Exclus[nom] = append(f.Exclus[nom], val)
		if len(v["sans"]) > exclusionsMax {
			return f, errors.New("10 exclusions au plus")
		}
	}
	f.Recherche = strings.TrimSpace(v.Get("q"))
	f.Mots, f.Contient = lireRecherche(f.Recherche)
	// Anciennes adresses (raccourcis, liens enregistrés) : mots / contient.
	if m := strings.TrimSpace(v.Get("mots")); m != "" {
		f.Mots = strings.TrimSpace(f.Mots + " " + m)
		f.Recherche = strings.TrimSpace(f.Recherche + " " + m)
	}
	if c := strings.TrimSpace(v.Get("contient")); c != "" && f.Contient == "" {
		f.Contient = c
		f.Recherche = strings.TrimSpace(f.Recherche + ` "` + c + `"`)
	}
	if len(f.Recherche) > rechercheMaxLen {
		return f, errors.New("recherche : 200 caractères au plus")
	}
	if s := v.Get("exclure"); len(s) > exclureMaxLen {
		return f, errors.New("exclure : 500 caractères au plus")
	} else if f.Sans = lireExclusions(s); len(f.Sans) > exclusionsMax {
		return f, errors.New("10 exclusions au plus")
	}
	// Période : zoom (de, a en millisecondes) ou durée jusqu'à maintenant.
	de, _ := strconv.ParseInt(v.Get("de"), 10, 64)
	a, _ := strconv.ParseInt(v.Get("a"), 10, 64)
	if de > 0 && a > de && a-de <= int64(31*24*time.Hour/time.Millisecond) {
		f.Debut, f.Fin, f.Perso = de, a, true
		return f, nil
	}
	if f.Periode == "" {
		f.Periode = "1h"
	}
	f.Periode = periodeCourante(f.Periode)
	d, err := lirePeriode(f.Periode)
	if err != nil {
		return f, err
	}
	f.Debut, f.Fin = t.Add(-d).UnixMilli(), t.UnixMilli()
	return f, nil
}

func champConnu(nom string) bool {
	for _, ch := range champsLogs {
		if ch.Nom == nom {
			return true
		}
	}
	return false
}

// requete : la recherche pour le moteur.
func (f filtresLogs) requete(limite int) journaux.Requete {
	r := journaux.Requete{Debut: f.Debut, Fin: f.Fin, Champs: f.Champs, Variantes: copieVariantes(f.Variantes),
		Exclus: f.Exclus, Mots: f.Mots, Contient: f.Contient, Limite: limite}
	for _, x := range f.Sans {
		if x.Mot {
			r.SansMots = append(r.SansMots, x.Texte)
		} else {
			r.SansTextes = append(r.SansTextes, x.Texte)
		}
	}
	return r
}

func copieVariantes(m map[string][]string) map[string][]string {
	if m == nil {
		return nil
	}
	out := make(map[string][]string, len(m))
	for k, v := range m {
		out[k] = append([]string(nil), v...)
	}
	return out
}

// --- Vue ----------------------------------------------------------------------------

type champVue struct {
	Nom, Titre, Valeur       string
	LienFiltrer, LienExclure string // vides : champ pas filtrable
}

type ligneVue struct {
	T                                  int64
	Heure, Jour                        string // Jour : séparateur avant cette ligne
	Host, Job, Niveau, Origine, Classe string
	// Source : pastille « Système », « Docker », « Équipements » (§ 247).
	Source, ClasseSource string
	Flux                 string // « stderr » d'un conteneur (fluxLog)
	Segments             []segment
	Repetitions          int
	Champs               []champVue
	JSON                 string    // « Copier en JSON »
	JSONJoli             []segment // message JSON mis en forme et coloré (détail)
	LienAutour           string
	LienExclure          string // « Exclure ce message » (SPEC § 341), vide : rien à en tirer
	Cible                bool   // ligne visée par « Voir autour »
	// Lignes semblables qui se suivent (SPEC § 77) : la première porte le
	// groupe (GroupeN lignes de plus, jusqu'à GroupeJusqua, sur ces
	// machines) ; les suivantes ont Semblable = numéro du groupe.
	Groupe, Semblable int
	GroupeN           int
	GroupeJusqua      string
	GroupeMachines    string
}

// libelleNiveau : pastille d'un niveau (seulement erreur et avertissement ;
// une ligne normale n'en a pas, SPEC § 77).
func (l ligneVue) LibelleNiveau() string {
	switch l.Classe {
	case "err":
		return "Erreur"
	case "warn":
		return "Avert."
	}
	return ""
}

var reChiffres = regexp.MustCompile(`\d+`)

// replierSemblables : 3 lignes ou plus qui se suivent, même origine et même
// message aux chiffres près, le même jour → la première reste, les autres
// sont marquées (cachées par mirador.js, « tout voir » les montre).
func replierSemblables(ls []ligneVue) {
	cle := func(l ligneVue) string {
		return l.Origine + "|" + l.Job + "|" + reChiffres.ReplaceAllString(joindre(l.Segments), "#")
	}
	groupe := 0
	for i := 0; i < len(ls); {
		j := i + 1
		for j < len(ls) && ls[j].Jour == "" && cle(ls[j]) == cle(ls[i]) {
			j++
		}
		if j-i >= 3 {
			groupe++
			vus, machines := map[string]bool{}, []string{}
			for k := i; k < j; k++ {
				if h := ls[k].Host; h != "" && !vus[h] {
					vus[h] = true
					machines = append(machines, h)
				}
				if k > i {
					ls[k].Semblable = groupe
				}
			}
			if len(machines) > 6 {
				machines = append(machines[:6], "…")
			}
			ls[i].Groupe, ls[i].GroupeN, ls[i].GroupeJusqua, ls[i].GroupeMachines = groupe, j-i-1, ls[j-1].Heure, strings.Join(machines, ", ")
		}
		i = j
	}
}

type filtreNiveau struct {
	Titre, Lien string
	Court       string // libellé du téléphone (SPEC § 267), vide : Titre
	N           int    // -1 : nombre inconnu (autre filtre de niveau en cours)
	Actif       bool
}

type triGroupes struct {
	Code, Titre, Lien string
	Actif             bool
}

type pastilleFiltre struct {
	Titre, Valeur, Lien string
	Exclu               bool
}

type raccourciLogs struct {
	ID        int64
	Nom, Lien string
	Perso     bool
}

type vueAutour struct {
	Host, Heure   string
	Avant, Apres  int
	LienPlusAvant string
	LienPlusApres string
	LienRetour    string
	Lignes        []ligneVue
}

type donneesLogs struct {
	Machine champLog // filtres visibles
	Niveau  champLog
	// Propre : filtre propre à la source choisie, montré à côté de Machine
	// (Unité pour Système, Conteneur pour Docker, § 247) ; nil sinon.
	Propre       *champLog
	Sources      []ongletSource // Tout · Système · Docker · Équipements
	Autres       []champLog     // dans « Plus de filtres »
	Recherche    string
	Exclure      string   // champ « Exclure »
	Sans         []string // exclusions par champ, gardées par le formulaire
	Periode      string
	Periodes     []string
	Perso        bool
	PeriodePerso string
	Limite       int
	Replier      bool
	Vue, Tri     string
	Motif        string
	Pastilles    []pastilleFiltre
	LienEffacer  string
	Raccourcis   []raccourciLogs
	// Modif : recherche enregistrée en cours de modification
	// (?modifier_recherche=ID, SPEC § 216) ; gardée par le formulaire.
	Modif         *raccourciLogs
	Cherche       bool
	Lignes        []ligneVue
	NbTrouvees    int
	Tronque       bool
	Erreurs       int
	Avertis       int
	BlocsLus      int
	Duree         time.Duration
	DureeTexte    string // « 14 ms », « 1,2 s »
	Histo         carteHisto
	Suite         template.URL // adresse du compte de toute la période ; vide : déjà complet
	Groupes       []groupeLogs
	Tris          []triGroupes
	Apprentissage bool // registre des motifs de moins de 7 jours : pas encore de « nouveau »
	LienLignes    string
	// Filtres d'un clic (SPEC § 77) : tout, avertissements et erreurs, erreurs.
	FiltresNiveau  []filtreNiveau
	LienGroupes    string
	LienPlusAncien string
	Autour         *vueAutour
	// Requete : adresse de la recherche (enregistrer, exporter, direct).
	// template.URL : sans lui, html/template échappait « = » et « & » après
	// le « ? » d'un lien, et l'export sortait tous les logs (revue du 27/11).
	// Sûr : construite par url.Values.Encode (tout est encodé).
	Requete    template.URL
	PlusOuvert bool // « Plus de filtres » déplié (un de ces filtres est actif)
}

// raccourcisFixes : recherches proposées à tous.
var raccourcisFixes = []raccourciLogs{
	{Nom: "Erreurs système (24 h)", Lien: "/logs?job=journal&level=err%2B&periode=24h"},
	{Nom: "Erreurs Docker (24 h)", Lien: "/logs?job=docker&level=err%2B&periode=24h"},
	{Nom: "Manque de mémoire (7 j)", Lien: "/logs?q=%22out+of+memory%22&periode=7d"},
	{Nom: "Flux bloqués", Lien: "/blocked-flows"},
}

// lienLogsAvec : adresse de la page avec la recherche actuelle modifiée.
func lienLogsAvec(v url.Values, modif func(url.Values)) string {
	w := url.Values{}
	for k, x := range v {
		if k == "avant" || k == "autour" || k == "n_avant" || k == "n_apres" {
			continue
		}
		w[k] = append([]string(nil), x...)
	}
	modif(w)
	if s := w.Encode(); s != "" {
		return "/logs?" + s
	}
	return "/logs"
}

// titreChamp : « machine », « unité »… (pastilles, détail).
func titreChamp(nom string) string {
	for _, ch := range champsLogs {
		if ch.Nom == nom {
			return strings.ToLower(ch.Titre)
		}
	}
	return nom
}

// presenter : lignes affichées (séparateur par jour, détail, surlignage).
func presenter(ls []stockage.Ligne, v url.Values, f filtresLogs, replier bool, t time.Time, lg i18n.Langue) []ligneVue {
	loc := fuseau.Load()
	mots := motsDe(f.Mots)
	var out []ligneVue
	jourPrec := ""
	for _, l := range ls {
		o := origineLog(l.Champs)
		if n := len(out); replier && n > 0 && out[n-1].Host == l.Champs["host"] && out[n-1].Origine == o && strings.EqualFold(joindre(out[n-1].Segments), l.Msg) {
			out[n-1].Repetitions++
			continue
		}
		tl := time.UnixMilli(l.T).In(loc)
		x := ligneVue{T: l.T, Heure: tl.Format("15:04:05"), Host: l.Champs["host"], Job: l.Champs["job"], Niveau: l.Champs["level"],
			Origine: o, Classe: classeNiveau(l.Champs["level"]), Segments: colorer(surligner(l.Msg, mots, f.Contient)), Repetitions: 1}
		x.Source, x.ClasseSource = sourceLog(x.Job)
		x.Source = i18n.T(lg, x.Source)
		x.Flux = fluxLog(l.Champs)
		if j := libelleJourL(lg, tl, t); j != jourPrec {
			x.Jour, jourPrec = j, j
		}
		noms := make([]string, 0, len(l.Champs))
		for k := range l.Champs {
			noms = append(noms, k)
		}
		sort.Strings(noms)
		for _, k := range noms {
			cv := champVue{Nom: k, Titre: titreChamp(k), Valeur: l.Champs[k]}
			if champConnu(k) && reValeurChamp.MatchString(cv.Valeur) {
				val := cv.Valeur
				cle := k
				cv.LienFiltrer = lienLogsAvec(v, func(w url.Values) { w.Set(cle, val); w.Del("motif") })
				cv.LienExclure = lienLogsAvec(v, func(w url.Values) {
					if w.Get(cle) == val {
						w.Del(cle)
					}
					w.Add("sans", cle+":"+val)
				})
			}
			x.Champs = append(x.Champs, cv)
		}
		x.JSONJoli = jsonJoli(l.Msg)
		x.LienExclure = lienExclureMessage(v, f, motifs.Segments(l.Msg))
		if b, err := json.Marshal(map[string]any{"heure": tl.Format(time.RFC3339), "message": l.Msg, "champs": l.Champs}); err == nil {
			x.JSON = string(b)
		}
		if h := l.Champs["host"]; h != "" && reValeurChamp.MatchString(h) {
			x.LienAutour = "/logs?" + url.Values{"autour": {strconv.FormatInt(l.T, 10)}, "host": {h}}.Encode()
		}
		out = append(out, x)
	}
	return out
}

func joindre(segs []segment) string {
	var b strings.Builder
	for _, s := range segs {
		b.WriteString(s.Texte)
	}
	return b.String()
}

// pastilles : filtres actifs, chacun avec son lien « retirer ».
func pastilles(v url.Values, f filtresLogs) []pastilleFiltre {
	var out []pastilleFiltre
	for _, ch := range champsLogs {
		x := v.Get(ch.Nom)
		if x == "" {
			continue
		}
		val := x
		if t, ok := titresNiveauGrave[x]; ok {
			val = t
		}
		nom := ch.Nom
		out = append(out, pastilleFiltre{Titre: strings.ToLower(ch.Titre), Valeur: val, Lien: lienLogsAvec(v, func(w url.Values) { w.Del(nom) })})
	}
	for _, s := range v["sans"] {
		nom, val, _ := strings.Cut(s, ":")
		cible := s
		out = append(out, pastilleFiltre{Titre: "sans " + titreChamp(nom), Valeur: val, Exclu: true, Lien: lienLogsAvec(v, func(w url.Values) {
			var reste []string
			for _, y := range w["sans"] {
				if y != cible {
					reste = append(reste, y)
				}
			}
			w["sans"] = reste
		})})
	}
	for i, x := range f.Sans {
		titre := "sans texte"
		if x.Mot {
			titre = "sans mot"
		}
		out = append(out, pastilleFiltre{Titre: titre, Valeur: x.Texte, Exclu: true, Lien: lienLogsAvec(v, func(w url.Values) {
			w.Set("exclure", ecrireExclusions(slices.Delete(slices.Clone(f.Sans), i, i+1)))
			if w.Get("exclure") == "" {
				w.Del("exclure")
			}
		})})
	}
	if f.Mots != "" {
		out = append(out, pastilleFiltre{Titre: "mots", Valeur: f.Mots, Lien: lienLogsAvec(v, func(w url.Values) {
			_, c := lireRecherche(w.Get("q"))
			w.Del("mots")
			if c != "" {
				w.Set("q", `"`+c+`"`)
			} else {
				w.Del("q")
			}
		})})
	}
	if f.Contient != "" {
		out = append(out, pastilleFiltre{Titre: "texte", Valeur: f.Contient, Lien: lienLogsAvec(v, func(w url.Values) {
			m, _ := lireRecherche(w.Get("q"))
			w.Del("contient")
			if m != "" {
				w.Set("q", m)
			} else {
				w.Del("q")
			}
		})})
	}
	if f.Perso {
		loc := fuseau.Load()
		out = append(out, pastilleFiltre{Titre: "période", Valeur: time.UnixMilli(f.Debut).In(loc).Format("02/01 15:04") + " → " + time.UnixMilli(f.Fin).In(loc).Format("02/01 15:04"),
			Lien: lienLogsAvec(v, func(w url.Values) { w.Del("de"); w.Del("a") })})
	}
	if m := v.Get("motif"); m != "" {
		out = append(out, pastilleFiltre{Titre: "message type", Valeur: m, Lien: lienLogsAvec(v, func(w url.Values) { w.Del("motif") })})
	}
	return out
}

// traduirePastilles : titres des filtres actifs dans la langue de la page
// (les valeurs tapées ou lues dans les logs ne changent pas).
func traduirePastilles(l i18n.Langue, ps []pastilleFiltre) {
	if l == i18n.FR {
		return
	}
	for i := range ps {
		p := &ps[i]
		if nom, ok := strings.CutPrefix(p.Titre, "sans "); ok && p.Exclu {
			p.Titre = i18n.T(l, "sans") + " " + i18n.T(l, nom)
		} else {
			p.Titre = i18n.T(l, p.Titre)
		}
		for _, t := range titresNiveauGrave {
			if p.Valeur == t {
				p.Valeur = i18n.T(l, t)
			}
		}
	}
}

// jourL : séparateur de jour (« Aujourd'hui · lundi 08/12 ») dans une langue.
func jourL(l i18n.Langue, s string) string {
	if l == i18n.FR || s == "" {
		return s
	}
	for _, p := range []string{"Aujourd'hui", "Hier"} {
		if r, ok := strings.CutPrefix(s, p+" · "); ok {
			return i18n.T(l, p) + " · " + jourL(l, r)
		}
	}
	nom, reste, _ := strings.Cut(s, " ")
	return i18n.T(l, nom) + " " + reste
}

// traduireLignesLogs : séparateurs de jour et noms des champs du détail.
// Le contenu des lignes (message, valeurs) n'est jamais traduit.
func traduireLignesLogs(l i18n.Langue, ls []ligneVue) {
	if l == i18n.FR {
		return
	}
	for i := range ls {
		ls[i].Jour = jourL(l, ls[i].Jour)
		for k := range ls[i].Champs {
			ls[i].Champs[k].Titre = i18n.T(l, ls[i].Champs[k].Titre)
		}
	}
}

// parametresPageLogs : paramètres de la page, en plus des champs (champsLogs)
// et de « sans ».
var parametresPageLogs = []string{"q", "exclure", "mots", "contient", "periode", "de", "a", "limite", "replier", "vue", "tri", "motif",
	"avant", "autour", "n_avant", "n_apres", "modifier_recherche"}

// parametresLogs : les paramètres que la page connaît, une valeur par
// paramètre. Ils sont recopiés dans les liens de chaque ligne : un paramètre
// inconnu et très long y faisait des centaines de Mio (SPEC § 305).
// « sans » garde une valeur de trop : la page dit alors « trop d'exclusions ».
func parametresLogs(v url.Values) url.Values {
	w := url.Values{}
	garder := func(nom string) {
		if v.Has(nom) {
			w.Set(nom, v.Get(nom))
		}
	}
	for _, ch := range champsLogs {
		garder(ch.Nom)
	}
	for _, nom := range parametresPageLogs {
		garder(nom)
	}
	for _, nom := range []string{"vue", "tri", "periode", "replier"} { // mots courts
		if len(w.Get(nom)) > 32 {
			w.Del(nom)
		}
	}
	// « -mot » dans la recherche : rangé dans le champ « Exclure ».
	if q, sans := separerExclusions(w.Get("q")); len(sans) > 0 {
		w.Set("q", q)
		w.Set("exclure", strings.TrimSpace(w.Get("exclure")+" "+ecrireExclusions(sans)))
	}
	if s := v["sans"]; len(s) > 0 {
		w["sans"] = s[:min(len(s), exclusionsMax+1)]
	}
	return w
}

// periodeEnClair : « 02/01 15:04 → 15:30 » ; le jour de fin est écrit s'il
// est différent.
func periodeEnClair(debut, fin time.Time, loc *time.Location) string {
	debut, fin = debut.In(loc), fin.In(loc)
	format := "15:04"
	if debut.Format(time.DateOnly) != fin.Format(time.DateOnly) {
		format = "02/01 15:04"
	}
	return debut.Format("02/01 15:04") + " → " + fin.Format(format)
}

func (c *Console) pageLogs(q *req) {
	ctx := q.r.Context()
	v := parametresLogs(q.r.URL.Query())
	d := donneesLogs{Periodes: periodesLogs, Replier: v.Get("replier") != "non", Vue: v.Get("vue"), Tri: v.Get("tri"), Motif: v.Get("motif")}
	if d.Vue != "groupes" {
		d.Vue = "lignes"
	}
	d.Limite, _ = strconv.Atoi(v.Get("limite"))
	if d.Limite <= 0 || d.Limite > 2000 {
		d.Limite = 300
	}
	f, err := lireFiltresLogs(v, q.t)
	d.Recherche, d.Periode, d.Perso = f.Recherche, f.Periode, f.Perso
	d.Exclure, d.Sans = v.Get("exclure"), v["sans"]
	if f.Perso {
		d.PeriodePerso = periodeEnClair(time.UnixMilli(f.Debut), time.UnixMilli(f.Fin), fuseau.Load())
	}
	// Filtres et valeurs proposées.
	var machines []string
	if ms, e := c.machines(ctx); e == nil {
		for _, m := range ms {
			machines = append(machines, m.Nom)
		}
	}
	choix := c.choixLogs(ctx, machines)
	for _, ch := range champsLogs {
		x := strings.TrimSpace(v.Get(ch.Nom))
		cl := champLog{Nom: ch.Nom, Titre: q.T(ch.Titre), Valeur: x, Choix: avecValeur(choix[ch.Nom], x)}
		if ch.Nom == "level" {
			cl.Choix = choix["level"]
		}
		switch ch.Nom {
		case "host":
			d.Machine = cl
		case "level":
			d.Niveau = cl
			// Niveau précis (notice, info…) : son choix est dans « Plus de
			// filtres » ; les trois boutons de la barre (SPEC § 267) font le reste.
			if x != "" && x != "err+" && x != "warning+" {
				d.PlusOuvert = true
			}
		case champPropre(v.Get("job")):
			d.Propre = &cl
		default:
			d.Autres = append(d.Autres, cl)
			if x != "" {
				d.PlusOuvert = true
			}
		}
	}
	var vus []string
	if c.opt.Logs != nil && perimetreDe(ctx) == nil { // valeurs de tout le parc
		vus = c.opt.Logs.ValeursVues("job")
	}
	d.Sources = ongletsSources(v, vus, q.T)
	d.Pastilles = pastilles(v, f)
	traduirePastilles(q.l, d.Pastilles)
	if len(d.Pastilles) > 0 {
		d.LienEffacer = "/logs?periode=" + url.QueryEscape(f.Periode)
	}
	for _, r := range raccourcisFixes {
		r.Nom = q.T(r.Nom)
		d.Raccourcis = append(d.Raccourcis, r)
	}
	if perso, e := c.recherchesLogs(ctx, q.u.ID); e == nil {
		d.Raccourcis = append(d.Raccourcis, perso...)
		id, _ := strconv.ParseInt(v.Get("modifier_recherche"), 10, 64)
		for i := range perso {
			if perso[i].ID == id {
				d.Modif = &perso[i]
			}
		}
	}
	w := url.Values{}
	for k, x := range v {
		if k != "avant" && k != "autour" && k != "n_avant" && k != "n_apres" && k != "vue" && k != "tri" && k != "modifier_recherche" {
			w[k] = x
		}
	}
	d.Requete = template.URL(w.Encode()) // #nosec G203 -- url.Values.Encode : tout est encodé
	d.LienLignes = lienLogsAvec(v, func(w url.Values) { w.Del("vue"); w.Del("tri") })
	niv := v.Get("level")
	for _, x := range []struct {
		titre, valeur, court string
	}{{"Tout", "", ""}, {"Avertissements et erreurs", "warning+", "Avert. et erreurs"}, {"Erreurs", "err+", ""}} {
		val := x.valeur
		fn := filtreNiveau{Titre: q.T(x.titre), Actif: niv == val, N: -1,
			Lien: lienLogsAvec(v, func(w url.Values) { w.Set("level", val); w.Del("motif") })}
		if x.court != "" {
			fn.Court = q.T(x.court)
		}
		d.FiltresNiveau = append(d.FiltresNiveau, fn)
	}
	d.LienGroupes = lienLogsAvec(v, func(w url.Values) { w.Set("vue", "groupes"); w.Del("motif") })
	for _, t := range []triGroupes{{Code: "frequents", Titre: "Plus fréquents"}, {Code: "nouveaux", Titre: "Nouveaux d'abord"}, {Code: "rares", Titre: "Rares d'abord"}, {Code: "erreurs", Titre: "Erreurs d'abord"}} {
		tri := t.Code
		t.Titre = q.T(t.Titre)
		t.Lien = lienLogsAvec(v, func(w url.Values) { w.Set("vue", "groupes"); w.Set("tri", tri) })
		t.Actif = d.Tri == t.Code || (d.Tri == "" && t.Code == "frequents")
		d.Tris = append(d.Tris, t)
	}
	if err == nil && c.opt.Logs != nil {
		if a := v.Get("autour"); a != "" {
			d.Autour, err = c.autour(q, v, a)
		} else {
			err = c.chercherPourPage(q, v, f, &d)
		}
	}
	if err != nil {
		c.flash(q, "", err.Error())
	}
	c.rendre(q, "logs", "Logs", "logs", d)
}

// chercherPourPage : lignes, histogramme et regroupements.
func (c *Console) chercherPourPage(q *req, v url.Values, f filtresLogs, d *donneesLogs) error {
	r := f.requete(lignesAnalyse)
	if av, _ := strconv.ParseInt(v.Get("avant"), 10, 64); av > f.Debut && av <= f.Fin {
		r.Fin = av - 1 // « Charger plus ancien »
	}
	d.Cherche = true
	t0 := time.Now()
	res, err := c.chercherLogs(q.r.Context(), r)
	d.Duree = time.Since(t0).Round(time.Millisecond)
	d.DureeTexte = q.V(durees.Mesure(max(d.Duree, time.Millisecond).Seconds())) // jamais « 0 s »
	if err != nil {
		return err
	}
	ls := res.Lignes
	if d.Motif != "" {
		ls = lignesDuMotif(ls, d.Motif)
	}
	d.NbTrouvees, d.Tronque, d.BlocsLus = len(ls), res.Tronque, res.BlocsLus
	for _, l := range ls {
		switch classeNiveau(l.Champs["level"]) {
		case "err":
			d.Erreurs++
		case "warn":
			d.Avertis++
		}
	}
	for i, n := range nombresNiveaux(v.Get("level"), d.NbTrouvees, d.Avertis, d.Erreurs) {
		if i < len(d.FiltresNiveau) {
			d.FiltresNiveau[i].N = n
		}
	}
	d.Histo = carteHisto{Nb: d.NbTrouvees, Avertis: d.Avertis, Erreurs: d.Erreurs, Plus: res.Tronque, DureeTexte: d.DureeTexte, BlocsLus: res.BlocsLus,
		Dessin: calculerHistogrammeL(q.l, ls, r.Debut, r.Fin, fuseau.Load())}
	if res.Tronque {
		d.Histo.Partiel = d.NbTrouvees
		if d.Motif == "" { // un motif est cherché dans les lignes lues seulement
			d.Suite = "/data/log-histogram?" + d.Requete
		}
	}
	if d.Vue == "groupes" {
		reg := c.opt.Motifs
		if perimetreDe(q.r.Context()) != nil {
			reg = nil // « vu pour la première fois » est compté sur tout le parc (SPEC § 316)
		}
		d.Groupes = regrouperL(q.l, ls, d.Tri, r.Debut, r.Fin, reg, q.t)
		for i := range d.Groupes {
			d.Groupes[i].LienExclure = lienExclureMessage(v, f, d.Groupes[i].segments)
		}
		d.Apprentissage = c.opt.Motifs != nil && c.opt.Motifs.Apprentissage(q.t)
	}
	affichees := pageDeLogs(ls, d.Limite, res.Tronque)
	d.Lignes = presenter(affichees, v, f, d.Replier, q.t, q.l)
	traduireLignesLogs(q.l, d.Lignes)
	replierSemblables(d.Lignes)
	if len(affichees) > 0 && (len(ls) > len(affichees) || res.Tronque) {
		plusAncienne := affichees[len(affichees)-1].T
		d.LienPlusAncien = lienLogsAvec(v, func(w url.Values) { w.Set("avant", strconv.FormatInt(plusAncienne, 10)) })
	}
	return nil
}

// carteHisto : carte « Lignes trouvées dans le temps » (gabarit « logs-histo »).
type carteHisto struct {
	Nb, Avertis, Erreurs int
	Plus                 bool   // il y en a d'autres
	DureeTexte           string // recherche de la page ; vide pour le compte complet
	BlocsLus             int
	Partiel              int    // compté sur ce nombre de lignes seulement (0 : non)
	Depuis               string // compté depuis cette heure seulement (vide : tout)
	Niveaux              string // nombres des filtres de niveau, pour la page
	Dessin               histogramme
}

// nombresNiveaux : nombres des filtres d'un clic « Tout », « Avertissements et
// erreurs », « Erreurs » (-1 : pas connu avec le niveau en cours).
func nombresNiveaux(niveau string, nb, avertis, erreurs int) [3]int {
	switch niveau {
	case "":
		return [3]int{nb, erreurs + avertis, erreurs}
	case "warning+":
		return [3]int{-1, nb, erreurs}
	case "err+":
		return [3]int{-1, -1, nb}
	}
	return [3]int{-1, -1, -1}
}

// histogrammeLogs : la même carte, comptée sur toute la période (SPEC § 334).
// Demandée par la page une fois affichée, quand la recherche s'est arrêtée aux
// lignes les plus récentes.
func (c *Console) histogrammeLogs(q *req) {
	v := parametresLogs(q.r.URL.Query())
	f, err := lireFiltresLogs(v, q.t)
	if err != nil || c.opt.Logs == nil || v.Get("motif") != "" {
		q.w.WriteHeader(http.StatusBadRequest)
		return
	}
	r := f.requete(0)
	n, err := c.compterLogs(q.r.Context(), r)
	if err != nil {
		q.w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	d := carteHisto{Plus: !n.Complet, Dessin: dessinerHistogramme(q.l, n.Tranches, r.Debut, r.Fin, fuseau.Load())}
	for _, x := range n.Tranches {
		d.Nb, d.Avertis, d.Erreurs = d.Nb+x[0]+x[1]+x[2], d.Avertis+x[1], d.Erreurs+x[2]
	}
	if !n.Complet {
		d.Depuis = time.UnixMilli(n.Depuis).In(fuseau.Load()).Format("02/01 15:04")
	}
	var ns []string
	for _, x := range nombresNiveaux(v.Get("level"), d.Nb, d.Avertis, d.Erreurs) {
		t := ""
		if x >= 0 {
			t = nombreLisible(x)
			if d.Plus {
				t += "+"
			}
		}
		ns = append(ns, t)
	}
	d.Niveaux = strings.Join(ns, "|")
	c.afficher(q, http.StatusOK, "logs-histo-fragment", Page{D: d})
}

// pageDeLogs : limite lignes au plus, sans couper au milieu d'un horodatage.
// « Charger plus ancien » repart juste avant la dernière ligne montrée : les
// lignes de la même milliseconde (rafale, syslog daté à la seconde) étaient
// sautées sans un mot (revue du 22/12, SPEC § 285). Une page entière du même
// horodatage est gardée telle quelle : il faut bien avancer.
func pageDeLogs(ls []stockage.Ligne, limite int, tronque bool) []stockage.Ligne {
	n := min(len(ls), limite)
	if n == 0 || n == len(ls) && !tronque || n < len(ls) && ls[n].T != ls[n-1].T {
		return ls[:n]
	}
	k := n
	for k > 0 && ls[k-1].T == ls[n-1].T {
		k--
	}
	if k == 0 {
		return ls[:n]
	}
	return ls[:k]
}

// autour : lignes de la même machine avant et après une ligne (toutes
// sources, sans les autres filtres).
func (c *Console) autour(q *req, v url.Values, a string) (*vueAutour, error) {
	t, err := strconv.ParseInt(a, 10, 64)
	h := v.Get("host")
	if err != nil || t <= 0 || h == "" || !reValeurChamp.MatchString(h) {
		return nil, errors.New("contexte : ligne ou machine invalide")
	}
	nAvant, _ := strconv.Atoi(v.Get("n_avant"))
	nApres, _ := strconv.Atoi(v.Get("n_apres"))
	if nAvant <= 0 {
		nAvant = 20
	}
	if nApres <= 0 {
		nApres = 20
	}
	nAvant, nApres = min(nAvant, autourMax), min(nApres, autourMax)
	// Deux lectures (relecture du 21/11 : une seule lecture de ±1 h,
	// limitée aux lignes les plus récentes, perdait les lignes d'avant sur
	// une machine bavarde).
	//  - avant : les plus récentes avant t, donc les plus proches ;
	//  - après : fenêtre qui grandit (1 min, 4 min…) jusqu'à avoir assez
	//    de lignes ; si elle déborde, on garde la fenêtre précédente, lue
	//    en entier (les lignes les plus proches de t).
	champs := map[string]string{"host": h}
	res, err := c.chercherLogs(q.r.Context(), journaux.Requete{Debut: t - autourFenetre.Milliseconds(), Fin: t - 1, Champs: champs, Limite: nAvant})
	if err != nil {
		return nil, err
	}
	ls := res.Lignes
	lire := func(w time.Duration) (journaux.Resultat, error) {
		return c.chercherLogs(q.r.Context(), journaux.Requete{Debut: t, Fin: t + w.Milliseconds(), Champs: champs, Limite: lignesAnalyse})
	}
	w := time.Minute
	r, err := lire(w)
	// Machine très bavarde : la première minute déborde déjà, et seules ses
	// dernières lignes sont rendues, sans la ligne demandée. La fenêtre est
	// réduite jusqu'à tenir en entier (revue du 02/01).
	reduite := false
	for err == nil && r.Tronque && !r.Arrete && w > time.Millisecond {
		w, reduite = w/4, true
		r, err = lire(w)
	}
	if err != nil {
		return nil, err
	}
	apres := r.Lignes
	for !reduite && !r.Tronque && len(apres) <= nApres && w < autourFenetre {
		w = min(w*4, autourFenetre)
		if r, err = lire(w); err != nil {
			return nil, err
		}
		if !r.Tronque {
			apres = r.Lignes
		}
	}
	ls = append(ls, apres...)
	sort.SliceStable(ls, func(i, j int) bool { return ls[i].T < ls[j].T }) // du plus ancien au plus récent
	i := sort.Search(len(ls), func(k int) bool { return ls[k].T >= t })
	debut, fin := max(0, i-nAvant), min(len(ls), i+nApres+1)
	vue := &vueAutour{Host: h, Heure: time.UnixMilli(t).In(fuseau.Load()).Format("15:04:05"), Avant: nAvant, Apres: nApres,
		LienRetour: "/logs?" + url.Values{"host": {h}, "periode": {"24h"}}.Encode()}
	base := url.Values{"autour": {a}, "host": {h}}
	plus := func(nA, nP int) string {
		w := url.Values{}
		for k, x := range base {
			w[k] = x
		}
		w.Set("n_avant", strconv.Itoa(nA))
		w.Set("n_apres", strconv.Itoa(nP))
		return "/logs?" + w.Encode()
	}
	vue.LienPlusAvant, vue.LienPlusApres = plus(nAvant+20, nApres), plus(nAvant, nApres+20)
	vue.Lignes = presenter(ls[debut:fin], url.Values{"host": {h}, "periode": {"24h"}}, filtresLogs{}, false, q.t, q.l)
	traduireLignesLogs(q.l, vue.Lignes)
	for k := range vue.Lignes {
		vue.Lignes[k].Cible = vue.Lignes[k].T == t
	}
	return vue, nil
}
