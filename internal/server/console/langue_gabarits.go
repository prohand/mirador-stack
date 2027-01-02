// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"fmt"
	"html"
	"html/template"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/i18n"
)

// fonctions : fonctions des gabarits dans une langue (SPEC § 159).
//
// Dans les gabarits :
//   - {{t "Texte en français"}} : texte traduit (le français sert de clé) ;
//   - {{tf "%d machine(s) muette(s)" .N}} : avec des valeurs, accordé ;
//   - {{t .Titre}} : texte venu du code (traduit s'il est au catalogue) ;
//   - {{langue}} : « fr » ou « en » (attribut lang de la page).
//
// En anglais, les fonctions de mise en forme (durées, tailles, nombres,
// dates relatives) écrivent à l'anglaise (i18n.Valeur).
func fonctions(l i18n.Langue) template.FuncMap {
	f := fonctionsFR()
	f["langue"] = func() string { return string(l) }
	f["manifeste"] = func() string { return adresseManifeste(l) }
	f["docs"] = func(chemin string) string { return AdresseDocs + cheminDocs(l, chemin) }
	// t accepte aussi un texte déjà passé par t ({{template "vide" (t "…")}}
	// puis {{t .}} dans le morceau) : il n'est ni retraduit de travers ni
	// échappé deux fois.
	f["t"] = func(v any) template.HTML {
		switch x := v.(type) {
		case template.HTML:
			return x
		case string:
			return texteSur(i18n.Message(l, x))
		case fmt.Stringer:
			return texteSur(i18n.Message(l, x.String()))
		case nil:
			return ""
		}
		return texteSur(i18n.Message(l, fmt.Sprint(v)))
	}
	f["tf"] = func(format string, args ...any) template.HTML {
		for i, a := range args {
			// Un texte déjà traduit ({{tf "…" (t .X)}}) : repris tel quel,
			// sans l'échapper une seconde fois.
			if h, ok := a.(template.HTML); ok {
				args[i] = html.UnescapeString(string(h))
			}
		}
		return texteSur(accorderTexteL(l, i18n.Tf(l, format, args...)))
	}
	f["accord"] = func(n any, texte string) template.HTML {
		if l != i18n.EN {
			return texteSur(accorder(n, texte))
		}
		v, _ := strconv.ParseFloat(fmt.Sprint(n), 64)
		return texteSur(i18n.Pluriel(l, v, i18n.T(l, texte)))
	}
	if l == i18n.FR {
		return f
	}
	// nomAlerte : libellé d'une règle fournie dans la langue (« Disque
	// plein » → « Disk full ») ; celui d'une règle écrite par l'utilisateur
	// reste tel quel (pas au catalogue).
	f["nomAlerte"] = func(nom string) string { return i18n.T(l, libelleRegle(nom)) }
	f["ficheDe"] = func(v any) template.HTML { return ficheDe(l, v) }
	f["ficheMachine"] = func(nom string) template.HTML { return ficheMachine(l, nom) }
	f["cibleTexte"] = func(c cibleClaire) string { return c.EnTexte(l) }
	f["reglesEnClair"] = func(noms []string) string { return titresRegles(l, noms) }
	f["message"] = func(s string) string { return i18n.Message(l, s) }
	// motTechnique : modèles de masquage, sortes de sauvegarde, canaux…
	f["motTechnique"] = func(m string) string { return i18n.T(l, motTechnique(m)) }
	f["quiLisible"] = func(q string) string {
		if q == "demo" {
			return "demo"
		}
		return quiLisible(q)
	}
	f["scenarioCS"] = func(s string) string { return i18n.T(l, scenarioCS(s)) }
	// nomPays : « DE » → « Germany (DE) ».
	f["nomPays"] = func(code string) string {
		if n, ok := nomsPaysEN[code]; ok {
			return n + " (" + code + ")"
		}
		return code
	}
	v := func(s string) string { return i18n.Valeur(l, s) }
	// Fonctions qui rendent une valeur mise en forme : même calcul, écrit à
	// l'anglaise.
	for _, nom := range []string{"dateS", "dateMs", "date", "heure", "heureLog", "depuisS", "depuisMs", "duree",
		"taille", "tailleOctets", "pct", "decimale", "decimaleSigne", "score", "nombre", "arrondi", "tailleDF", "enGo", "moisAnnee", "dureeFr", "secondes",
		"minutes", "heures", "mio", "entier", "valeur", "valeurCourte"} {
		ancienne, ok := f[nom]
		if !ok {
			continue
		}
		switch fn := ancienne.(type) {
		case func(int64) string:
			f[nom] = func(x int64) string { return v(fn(x)) }
		case func(time.Time) string:
			f[nom] = func(x time.Time) string { return v(fn(x)) }
		case func(time.Duration) string:
			f[nom] = func(x time.Duration) string { return v(fn(x)) }
		case func(float64) string:
			f[nom] = func(x float64) string { return v(fn(x)) }
		case func(int) string:
			f[nom] = func(x int) string { return v(fn(x)) }
		case func(string) string:
			f[nom] = func(x string) string { return v(fn(x)) }
		case func(any) string:
			f[nom] = func(x any) string { return v(fn(x)) }
		}
	}
	f["ecartTaille"] = func(n *int64) string { return v(ecartTaille(n)) }
	f["dureeC"] = func(x any) string { return v(dureeCourte(x)) }
	f["quandS"] = func(x int64) template.HTML { return quand(x*1000, v(depuis(x*1000)), v(dateMsFR(x*1000))) }
	f["quandMs"] = func(x int64) template.HTML { return quand(x, v(depuis(x)), v(dateMsFR(x))) }
	f["sansIlYA"] = func(s string) string {
		return strings.TrimSuffix(strings.TrimPrefix(s, "il y a "), " ago")
	}
	return f
}

// texteSur : texte traduit prêt pour la page. Seuls &, < et > sont
// échappés : l'apostrophe et le « + » restent tels quels, comme le texte
// écrit directement dans un gabarit (sinon « l'alerte » deviendrait
// « l&#39;alerte » dans le code de la page). Dans un attribut, html/template
// échappe en plus les guillemets (texte « HTML » normalisé) : rien ne peut
// sortir de l'attribut.
func texteSur(s string) template.HTML {
	return template.HTML(echapperTexte.Replace(s)) // #nosec G203 -- &, < et > échappés ; dans un attribut, html/template échappe le reste
}

var echapperTexte = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

// docsAnglais : page anglaise de chaque page française de docs/ (mêmes
// ancres « <a id> » des deux côtés).
var docsAnglais = map[string]string{
	"aide.md":                    "en/help.md",
	"administration-serveur.md":  "en/server-administration.md",
	"agents.md":                  "en/agents.md",
	"demarrage-rapide.md":        "en/quickstart.md",
	"distribution.md":            "en/distribution.md",
	"freebsd.md":                 "en/freebsd.md",
	"interface-web.md":           "en/web-interface.md",
	"proxy-inverse.md":           "en/reverse-proxy.md",
	"sauvegarde-restauration.md": "en/backup-restore.md",
	"traduction.md":              "en/translation.md",
	"windows.md":                 "en/windows.md",
}

// cheminDocs : lien « En savoir plus » dans la langue de l'interface (page
// française si elle n'a pas de traduction).
func cheminDocs(l i18n.Langue, chemin string) string {
	if l != i18n.EN {
		return chemin
	}
	page, ancre, _ := strings.Cut(chemin, "#")
	en, ok := docsAnglais[page]
	if !ok {
		return chemin
	}
	if ancre != "" {
		return en + "#" + ancre
	}
	return en
}
