// SPDX-License-Identifier: GPL-3.0-or-later

package crowdsec

import (
	"database/sql/driver"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"modernc.org/sqlite"
)

// Recherche écrite (SPEC § 505), la même pour les alertes (en SQL) et les
// bannissements (en mémoire) :
//
//	ssh lyon                     les deux mots
//	pays:FR scenario=moi/ssh     contient, ou exactement
//	-machine:mail  evenements>50 sauf, et des nombres ou des dates
//	pays:(FR OU DE) ET (a OU b)  choix et parenthèses
//
// Les valeurs ne sont jamais écrites dans le SQL : toujours en paramètres.

const (
	maxRecherche = 500 // caractères
	maxTermes    = 40
	maxFond      = 10 // parenthèses l'une dans l'autre
)

// Lieu : où l'on cherche.
type Lieu int

const (
	DansAlertes Lieu = 1 << iota
	DansBans
)

type genreChamp int

const (
	champTexte genreChamp = iota
	champNombre
	champDate
	champOuiNon
	champDecision // dans les alertes : une de ses décisions
)

type champRecherche struct {
	noms  []string // le premier est celui de l'aide
	genre genreChamp
	sql   string // colonne des alertes
	lieu  Lieu
}

// champsRecherche : noms en français, puis en anglais (ceux de CrowdSec).
var champsRecherche = []champRecherche{
	{[]string{"adresse", "ip", "address", "range", "plage"}, champTexte, "valeur", DansAlertes | DansBans},
	{[]string{"scenario", "scénario"}, champTexte, "scenario", DansAlertes | DansBans},
	{[]string{"pays", "country"}, champTexte, "pays", DansAlertes | DansBans},
	{[]string{"hebergeur", "hébergeur", "reseau", "réseau", "as", "provider"}, champTexte, "reseau", DansAlertes | DansBans},
	{[]string{"machine"}, champTexte, "machine", DansAlertes | DansBans},
	{[]string{"serveur", "server", "instance"}, champTexte, "", DansAlertes | DansBans},
	{[]string{"mesure", "action", "type"}, champDecision, "genre", DansAlertes | DansBans},
	{[]string{"origine", "origin"}, champDecision, "origine", DansAlertes | DansBans},
	{[]string{"date", "debut", "début", "start"}, champDate, "t", DansAlertes | DansBans},
	{[]string{"fin", "end"}, champDate, "", DansBans},
	{[]string{"cible", "target", "site"}, champTexte, "cible", DansAlertes},
	{[]string{"message"}, champTexte, "message", DansAlertes},
	{[]string{"evenements", "événements", "events"}, champNombre, "n", DansAlertes},
	{[]string{"bannie", "banned"}, champOuiNon, "bannie", DansAlertes},
	{[]string{"simulee", "simulée", "sim"}, champOuiNon, "simulee", DansAlertes},
}

// colonnesMot : où cherche un mot seul.
var colonnesMot = []string{"valeur", "scenario", "machine", "reseau", "cible", "message"}

// Contexte : ce que la recherche ne peut pas savoir seule.
type Contexte struct {
	Lieu     Lieu
	Fuseau   *time.Location
	Serveurs map[int64]string          // numéro → nom
	Pays     func(nom string) []string // « allemagne » → DE
}

// Requete comprise ; nil : tout.
type Requete struct {
	racine noeud
}

type noeud struct {
	op      rune // '&', '|', '!', 't' (terme)
	fils    []noeud
	champ   *champRecherche // nil : un mot seul
	cmp     string          // ":" "=" ">" ">=" "<" "<="
	texte   string
	nombre  int64
	jusqu   int64 // date « : » : jusqu'à la fin du jour
	valeurs []string
	numeros []int64
}

type lecteurRecherche struct {
	k    Contexte
	s    string
	n    int // termes
	fond int
}

// LireRequete comprend une recherche. L'erreur est à montrer telle quelle.
func LireRequete(texte string, k Contexte) (*Requete, error) {
	texte = strings.TrimSpace(texte)
	if texte == "" {
		return nil, nil
	}
	if len([]rune(texte)) > maxRecherche {
		return nil, errors.New("recherche trop longue : 500 caractères au plus")
	}
	if k.Fuseau == nil {
		k.Fuseau = time.UTC
	}
	l := &lecteurRecherche{k: k, s: texte}
	x, err := l.ou(nil, "")
	if err != nil {
		return nil, err
	}
	if l.espaces(); l.s != "" {
		return nil, errors.New("recherche : parenthèse fermée sans avoir été ouverte")
	}
	return &Requete{x}, nil
}

func (l *lecteurRecherche) espaces() { l.s = strings.TrimLeftFunc(l.s, unicode.IsSpace) }

// motCle : OU, ET, SAUF, en capitales, suivis d'une espace ou d'une parenthèse.
func (l *lecteurRecherche) motCle(mots ...string) bool {
	l.espaces()
	for _, m := range mots {
		if r, ok := strings.CutPrefix(l.s, m); ok && (r == "" || r[0] == '(' || r[0] == ')' || unicode.IsSpace(rune(r[0]))) {
			l.s = r
			return true
		}
	}
	return false
}

func (l *lecteurRecherche) ou(champ *champRecherche, cmp string) (noeud, error) {
	if l.fond++; l.fond > maxFond {
		return noeud{}, errors.New("recherche : trop de parenthèses l'une dans l'autre")
	}
	defer func() { l.fond-- }()
	r := noeud{op: '|'}
	for {
		x, err := l.et(champ, cmp)
		if err != nil {
			return x, err
		}
		if r.fils = append(r.fils, x); !l.motCle("OU", "OR") {
			break
		}
	}
	if len(r.fils) == 1 {
		return r.fils[0], nil
	}
	return r, nil
}

func (l *lecteurRecherche) et(champ *champRecherche, cmp string) (noeud, error) {
	r := noeud{op: '&'}
	for {
		for l.motCle("ET", "AND") {
			if len(r.fils) == 0 {
				return r, errors.New("recherche : il manque quelque chose avant ET ou OU")
			}
		}
		l.espaces()
		if l.s == "" || l.s[0] == ')' || strings.HasPrefix(l.s, "OU ") || strings.HasPrefix(l.s, "OR ") || l.s == "OU" || l.s == "OR" {
			break
		}
		x, err := l.terme(champ, cmp)
		if err != nil {
			return x, err
		}
		r.fils = append(r.fils, x)
	}
	switch len(r.fils) {
	case 0:
		return r, errors.New("recherche : il manque quelque chose à côté de OU, ou entre les parenthèses")
	case 1:
		return r.fils[0], nil
	}
	return r, nil
}

func (l *lecteurRecherche) terme(champ *champRecherche, cmp string) (noeud, error) {
	if l.n++; l.n > maxTermes {
		return noeud{}, errors.New("recherche : quarante mots au plus")
	}
	non := func(x noeud, err error) (noeud, error) { return noeud{op: '!', fils: []noeud{x}}, err }
	if l.motCle("SAUF", "NON", "NOT") {
		if l.espaces(); l.s == "" {
			return noeud{}, errors.New("recherche : il manque quelque chose après SAUF")
		}
		return non(l.terme(champ, cmp))
	}
	if r, ok := strings.CutPrefix(l.s, "-"); ok && r != "" && !unicode.IsSpace(rune(r[0])) {
		l.s = r
		return non(l.terme(champ, cmp))
	}
	if l.s[0] == '(' {
		return l.parenthese(champ, cmp)
	}
	if champ == nil {
		c, op, reste, err := l.debutChamp()
		if err != nil {
			return noeud{}, err
		}
		if c != nil {
			l.s = reste
			nie := op == "<>" || op == "!="
			if nie {
				op = "="
			}
			var x noeud
			if strings.HasPrefix(l.s, "(") {
				x, err = l.parenthese(c, op)
			} else {
				var v string
				if v, err = l.valeur(); err == nil {
					x, err = l.comparer(c, op, v)
				}
			}
			if nie {
				return non(x, err)
			}
			return x, err
		}
	}
	v, err := l.valeur()
	if err != nil {
		return noeud{}, err
	}
	if champ != nil {
		return l.comparer(champ, cmp, v)
	}
	return noeud{op: 't', texte: v}, nil
}

func (l *lecteurRecherche) parenthese(champ *champRecherche, cmp string) (noeud, error) {
	l.s = l.s[1:]
	x, err := l.ou(champ, cmp)
	if err != nil {
		return x, err
	}
	if l.espaces(); l.s == "" {
		return x, errors.New("recherche : parenthèse pas fermée")
	}
	l.s = l.s[1:]
	return x, nil
}

// debutChamp : « champ: », « champ>= »… Une adresse IPv6 ou une adresse web
// n'est pas un champ.
func (l *lecteurRecherche) debutChamp() (*champRecherche, string, string, error) {
	i := strings.IndexFunc(l.s, func(r rune) bool { return !unicode.IsLetter(r) && r != '_' })
	if i <= 0 {
		return nil, "", "", nil
	}
	nom, reste := strings.ToLower(l.s[:i]), l.s[i:]
	op := ""
	for _, x := range []string{"<>", "!=", ">=", "<=", ":", "=", ">", "<"} {
		if strings.HasPrefix(reste, x) {
			op = x
			break
		}
	}
	if op == "" {
		return nil, "", "", nil
	}
	mot, _, _ := strings.Cut(l.s, " ")
	if _, err := netip.ParsePrefix(mot); err == nil || strings.HasPrefix(reste, "://") {
		return nil, "", "", nil
	}
	if _, err := netip.ParseAddr(mot); err == nil {
		return nil, "", "", nil
	}
	for i := range champsRecherche {
		c := &champsRecherche[i]
		if !slices.Contains(c.noms, nom) {
			continue
		}
		if c.lieu&l.k.Lieu == 0 {
			return nil, "", "", fmt.Errorf("recherche : « %s » n'existe pas dans cette liste", raccourcir(nom))
		}
		return c, op, reste[len(op):], nil
	}
	return nil, "", "", fmt.Errorf("recherche : champ inconnu « %s » ; mettre le texte entre guillemets s'il contient « : » ou « = »", raccourcir(nom))
}

func raccourcir(s string) string {
	if r := []rune(s); len(r) > 30 {
		return string(r[:29]) + "…"
	}
	return s
}

// valeur : jusqu'à une espace ou une parenthèse, ou entre guillemets.
func (l *lecteurRecherche) valeur() (string, error) {
	if r, ok := strings.CutPrefix(l.s, `"`); ok {
		v, reste, ferme := strings.Cut(r, `"`)
		if !ferme {
			return "", errors.New("recherche : guillemet pas fermé")
		}
		l.s = reste
		return v, nil
	}
	i := strings.IndexFunc(l.s, func(r rune) bool { return unicode.IsSpace(r) || r == '(' || r == ')' })
	if i < 0 {
		i = len(l.s)
	}
	v := l.s[:i]
	if v == "" {
		return "", errors.New("recherche : il manque une valeur après « : » ou « = »")
	}
	l.s = l.s[i:]
	return v, nil
}

func (l *lecteurRecherche) comparer(c *champRecherche, op, v string) (x noeud, err error) {
	x = noeud{op: 't', champ: c, cmp: op, texte: v}
	ordre := op[0] == '<' || op[0] == '>'
	switch c.genre {
	case champNombre:
		if x.nombre, err = strconv.ParseInt(v, 10, 64); err != nil {
			return x, fmt.Errorf("recherche : « %s » n'est pas un nombre", raccourcir(v))
		}
		return x, nil
	case champDate:
		var jour bool
		if x.nombre, jour, err = lireJour(v, l.k.Fuseau); err != nil {
			return x, fmt.Errorf("recherche : « %s » n'est pas une date (2026-12-24, ou 2026-12-24T18:00)", raccourcir(v))
		}
		x.jusqu = x.nombre + 59
		if jour {
			x.jusqu = time.Unix(x.nombre, 0).In(l.k.Fuseau).AddDate(0, 0, 1).Unix() - 1
		}
		return x, nil
	case champOuiNon:
		switch strings.ToLower(v) {
		case "oui", "yes", "true", "1", "simulated":
			x.nombre = 1
		case "non", "no", "false", "0", "live":
		default:
			return x, fmt.Errorf("recherche : oui ou non attendu, pas « %s »", raccourcir(v))
		}
		if ordre {
			return x, errors.New("recherche : < et > servent aux nombres et aux dates")
		}
		return x, nil
	}
	if ordre {
		return x, errors.New("recherche : < et > servent aux nombres et aux dates")
	}
	switch c.noms[0] {
	case "serveur":
		x.numeros = []int64{}
		for id, nom := range l.k.Serveurs {
			if egalOuContient(nom, op, v) {
				x.numeros = append(x.numeros, id)
			}
		}
	case "pays":
		if len(v) == 2 {
			x.valeurs = []string{strings.ToUpper(v)}
		} else if v != "" && l.k.Pays != nil {
			x.valeurs = append([]string{"?"}, l.k.Pays(v)...) // « ? » : aucun pays de ce nom
		}
	}
	return x, nil
}

func lireJour(s string, f *time.Location) (t int64, jour bool, err error) {
	for _, m := range []string{"2006-01-02", "02/01/2006"} {
		if x, err := time.ParseInLocation(m, s, f); err == nil {
			return x.Unix(), true, nil
		}
	}
	for _, m := range []string{"2006-01-02T15:04", "2006-01-02T15:04:05"} {
		if x, err := time.ParseInLocation(m, s, f); err == nil {
			return x.Unix(), false, nil
		}
	}
	x, err := time.Parse(time.RFC3339, s)
	return x.Unix(), false, err
}

// minuscule : comme SQLite, sans toucher aux lettres accentuées.
func minuscule(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + 32
		}
		return r
	}, s)
}

func egalOuContient(s, op, v string) bool {
	if op == ":" && v != "" {
		return strings.Contains(minuscule(s), minuscule(v))
	}
	return minuscule(s) == minuscule(v)
}

// dansPlage : une plage couvre une adresse, dans un sens ou dans l'autre.
func dansPlage(valeur, cherchee string) bool {
	lire := func(s string) (netip.Prefix, bool) {
		if p, err := netip.ParsePrefix(s); err == nil {
			return p.Masked(), true
		}
		a, err := netip.ParseAddr(s)
		if err != nil {
			return netip.Prefix{}, false
		}
		a = a.Unmap()
		return netip.PrefixFrom(a, a.BitLen()), true
	}
	a, ok1 := lire(valeur)
	b, ok2 := lire(cherchee)
	return ok1 && ok2 && a.Overlaps(b)
}

func estAdresse(s string) bool {
	_, e1 := netip.ParseAddr(s)
	_, e2 := netip.ParsePrefix(s)
	return e1 == nil || e2 == nil
}

func init() {
	sqlite.MustRegisterDeterministicScalarFunction("cs_dans", 2, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		a, _ := args[0].(string)
		b, _ := args[1].(string)
		return dansPlage(a, b), nil
	})
}

// --- En SQL, pour les alertes --------------------------------------------------------------

func (r *Requete) sql() (string, []any) {
	var args []any
	return r.racine.sql(&args), args
}

func motifLike(s string) string {
	return "%" + strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(s) + "%"
}

func (x *noeud) sql(args *[]any) string {
	et := func(v ...any) { *args = append(*args, v...) }
	switch x.op {
	case '!':
		return "NOT " + x.fils[0].sql(args)
	case '&', '|':
		l := make([]string, len(x.fils))
		for i := range x.fils {
			l[i] = x.fils[i].sql(args)
		}
		return "(" + strings.Join(l, map[rune]string{'&': " AND ", '|': " OR "}[x.op]) + ")"
	}
	// Une colonne à comparer à un texte.
	texte := func(colonne string) string {
		if x.cmp == ":" && x.texte != "" || x.champ == nil {
			et(motifLike(x.texte))
			return colonne + ` LIKE ? ESCAPE '\'`
		}
		et(x.texte)
		return colonne + ` = ? COLLATE NOCASE`
	}
	if x.champ == nil {
		var l []string
		if estAdresse(x.texte) {
			et(x.texte)
			l = append(l, "cs_dans(valeur, ?)")
		}
		for _, c := range colonnesMot {
			l = append(l, texte(c))
		}
		return "(" + strings.Join(l, " OR ") + ")"
	}
	c := x.champ
	parmi := func(colonne string, n int) string {
		return colonne + " IN (" + strings.TrimSuffix(strings.Repeat("?,", n), ",") + ")"
	}
	switch {
	case c.genre == champNombre:
		et(x.nombre)
		return c.sql + map[string]string{":": " = ", "=": " = ", ">": " > ", ">=": " >= ", "<": " < ", "<=": " <= "}[x.cmp] + "?"
	case c.genre == champOuiNon:
		et(x.nombre)
		return c.sql + " = ?"
	case c.genre == champDate:
		switch x.cmp {
		case ">":
			et(x.jusqu)
			return c.sql + " > ?"
		case ">=":
			et(x.nombre)
			return c.sql + " >= ?"
		case "<":
			et(x.nombre)
			return c.sql + " < ?"
		case "<=":
			et(x.jusqu)
			return c.sql + " <= ?"
		}
		et(x.nombre, x.jusqu)
		return c.sql + " BETWEEN ? AND ?"
	case c.genre == champDecision:
		if x.texte == "" {
			return `NOT EXISTS (SELECT 1 FROM decisions d WHERE d.alerte = alertes.id)`
		}
		return `EXISTS (SELECT 1 FROM decisions d WHERE d.alerte = alertes.id AND ` + texte("d."+c.sql) + `)`
	case x.numeros != nil:
		if len(x.numeros) == 0 {
			return "0"
		}
		l := make([]string, len(x.numeros))
		for i, n := range x.numeros {
			bas, haut := numeros(n)
			et(bas, haut)
			l[i] = "id BETWEEN ? AND ?"
		}
		return "(" + strings.Join(l, " OR ") + ")"
	case x.valeurs != nil:
		for _, v := range x.valeurs {
			et(v)
		}
		return parmi(c.sql, len(x.valeurs))
	case c.sql == "valeur" && estAdresse(x.texte):
		et(x.texte)
		return "cs_dans(valeur, ?)"
	}
	return texte(c.sql)
}

// --- En mémoire, pour les bannissements en cours ------------------------------------------

// Garde : ce bannissement répond à la recherche.
func (r *Requete) Garde(d *Decision) bool { return r == nil || r.racine.garde(d) }

func (x *noeud) garde(d *Decision) bool {
	switch x.op {
	case '!':
		return !x.fils[0].garde(d)
	case '&':
		return !slices.ContainsFunc(x.fils, func(f noeud) bool { return !f.garde(d) })
	case '|':
		return slices.ContainsFunc(x.fils, func(f noeud) bool { return f.garde(d) })
	}
	if x.champ == nil {
		if estAdresse(x.texte) && dansPlage(d.Valeur, x.texte) {
			return true
		}
		return slices.ContainsFunc([]string{d.Valeur, d.Scenario, d.Machine, d.Reseau}, func(s string) bool { return egalOuContient(s, ":", x.texte) })
	}
	date := func(t int64) bool {
		switch x.cmp {
		case ">":
			return t > x.jusqu
		case ">=":
			return t >= x.nombre
		case "<":
			return t < x.nombre
		case "<=":
			return t <= x.jusqu
		}
		return t >= x.nombre && t <= x.jusqu
	}
	switch x.champ.noms[0] {
	case "date":
		return date(d.Debut)
	case "fin":
		return date(d.Fin)
	case "serveur":
		return slices.Contains(x.numeros, d.Serveur())
	case "pays":
		if x.valeurs != nil {
			return slices.Contains(x.valeurs, d.Pays)
		}
		return egalOuContient(d.Pays, x.cmp, x.texte)
	case "adresse":
		if estAdresse(x.texte) {
			return dansPlage(d.Valeur, x.texte)
		}
		return egalOuContient(d.Valeur, x.cmp, x.texte)
	}
	return egalOuContient(map[string]string{"scenario": d.Scenario, "hebergeur": d.Reseau, "machine": d.Machine, "mesure": d.Genre, "origine": d.Origine}[x.champ.noms[0]], x.cmp, x.texte)
}
