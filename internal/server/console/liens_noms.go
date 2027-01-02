// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"bytes"
	"context"
	"fmt"
	"html"
	"html/template"
	"regexp"
	"strings"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/domaines"
)

// Noms de machines et de domaines écrits dans une page : un lien vers leur
// fiche (SPEC § 563).
//
//	{{nomMachine .Machine}}  le nom, en lien vers la machine
//	{{motsMachines .Liste}}  plusieurs noms : « web1, web2 et 3 autres »
//	{{nomDomaine .Nom}}      le nom, en lien vers le domaine
//	{{ficheMachine .Machine}}  juste l'icône, à côté d'un nom dont le clic sert
//	                           déjà (filtre)
//
// Le gabarit ne vérifie rien : un nom sans fiche (équipement cité par un log,
// machine supprimée, domaine pas suivi) redevient du texte avant l'envoi de la
// page (garderNoms). Une page qui ne donne pas la liste des noms (page de
// statut, écran mural) n'a que du texte.

// classeNom : marque de ces liens, comme classeFiche.
const classeNom = `<a class="lien-nom`

func lienNom(lien, nom string) template.HTML {
	if nom == "" {
		return ""
	}
	return template.HTML(classeNom + `" href="` + html.EscapeString(lien) + `">` + html.EscapeString(nom) + `</a>`) // #nosec G203 -- lien et nom échappés
}

// nomMachine : v peut être un nom d'un autre type (une étiquette, par exemple).
func nomMachine(v any) template.HTML {
	if v == nil {
		return ""
	}
	nom := fmt.Sprint(v)
	if h, ok := v.(template.HTML); ok { // déjà traduit et échappé par {{t}}
		nom = html.UnescapeString(string(h))
	}
	return lienNom(lienMachine(nom), nom)
}

// reNomMachine : un mot qui peut être un nom de machine.
var reNomMachine = regexp.MustCompile(`[A-Za-z0-9][A-Za-z0-9._-]*`)

// motsMachines : une liste de noms (« web1, web2 et 4 autres »). Chaque mot est
// essayé ; ceux qui ne sont pas une machine redeviennent du texte.
func motsMachines(v any) template.HTML {
	s, _ := v.(string)
	if l, ok := v.([]string); ok {
		s = strings.Join(l, ", ")
	}
	var out strings.Builder
	fin := 0
	for _, m := range reNomMachine.FindAllStringIndex(s, -1) {
		out.WriteString(html.EscapeString(s[fin:m[0]]))
		out.WriteString(string(nomMachine(s[m[0]:m[1]])))
		fin = m[1]
	}
	return template.HTML(out.String() + html.EscapeString(s[fin:])) // #nosec G203 -- chaque morceau est échappé
}

// ficheMachine : l'icône vers la machine, sur le modèle de ficheDe.
func ficheMachine(l i18n.Langue, nom string) template.HTML {
	if nom == "" {
		return ""
	}
	aide := html.EscapeString(i18n.Tf(l, "Fiche de la machine %s", nom))
	return template.HTML(classeNom + ` fiche-icone" href="` + html.EscapeString(lienMachine(nom)) + `" title="` + aide + `" aria-label="` + aide + // #nosec G203 -- nom et texte échappés
		`"><svg class="icone" aria-hidden="true"><use href="#i-machines"></use></svg></a>`)
}

func nomDomaine(nom string) template.HTML { return lienNom(lienDomaine(nom), nom) }

// valeurEtiquette : valeur d'une étiquette d'alerte, avec le lien vers la
// fiche de ce qu'elle nomme (un nom sans fiche redevient du texte à l'envoi).
func valeurEtiquette(e etiquette) template.HTML {
	switch e.Nom {
	case "instance", "machine", "host", "collecteur":
		return nomMachine(e.Valeur)
	case "domaine":
		return nomDomaine(e.Valeur)
	}
	return avecFiches(e.Valeur)
}

// garderNoms : enlève les liens dont la fiche n'existe pas. connus : adresses
// des fiches ; lue seulement si la page a de ces liens. nil : aucun lien.
func garderNoms(page []byte, connus func(domaine bool) map[string]bool) []byte {
	listes := map[bool]map[string]bool{}
	return retirerLiens(page, classeNom, func(balise []byte) (lien, texte bool) {
		texte = !bytes.HasPrefix(balise[len(classeNom):], []byte(" fiche-icone"))
		if connus == nil {
			return false, texte
		}
		_, x, _ := bytes.Cut(balise, []byte(` href="`))
		x, _, _ = bytes.Cut(x, []byte(`"`))
		cible := html.UnescapeString(string(x))
		domaine := strings.HasPrefix(cible, cheminDomaines)
		if _, lue := listes[domaine]; !lue {
			listes[domaine] = connus(domaine)
		}
		return listes[domaine][cible], texte
	})
}

// retirerLiens : dans une page, chaque lien qui commence par marque est gardé,
// remplacé par son texte, ou enlevé en entier. Ces liens sont écrits par nos
// fonctions : rien d'autre que du texte ou une icône dedans.
func retirerLiens(page []byte, marque string, garder func(balise []byte) (lien, texte bool)) []byte {
	debut, fin := []byte(marque), []byte("</a>")
	if !bytes.Contains(page, debut) {
		return page
	}
	out := make([]byte, 0, len(page))
	for {
		i := bytes.Index(page, debut)
		if i < 0 {
			return append(out, page...)
		}
		out = append(out, page[:i]...)
		page = page[i:]
		j, k := bytes.IndexByte(page, '>'), bytes.Index(page, fin)
		if j < 0 || k < j {
			return append(out, page...)
		}
		lien, texte := garder(page[:j])
		switch {
		case lien:
			out = append(out, page[:k+len(fin)]...)
		case texte:
			out = append(out, page[j+1:k]...)
		}
		page = page[k+len(fin):]
	}
}

// fichesConnues : adresses des fiches que ce compte peut ouvrir.
func (c *Console) fichesConnues(ctx context.Context, domaine bool) map[string]bool {
	out := map[string]bool{}
	if !domaine {
		for nom := range c.machinesConnues(ctx) {
			out[lienMachine(nom)] = true
		}
		return out
	}
	if ds, err := domaines.Lister(ctx, c.db); err == nil {
		for _, d := range ds {
			out[lienDomaine(d.Nom)] = true
		}
	}
	for _, d := range c.vueMails(ctx).Domaines {
		out[lienDomaine(d.Nom)] = true
	}
	delete(out, cheminDomaines) // nom sans domaine principal
	return out
}

// afficher : écrit une page ou un morceau de page pour ce compte. Admin,
// Limite et la liste des noms sont remplis ici : les oublier ferait perdre
// des liens.
func (c *Console) afficher(q *req, code int, nom string, p Page) {
	ctx := q.r.Context()
	p.Admin, p.Limite = q.admin(), perimetreDe(ctx) != nil
	p.fiches = func(domaine bool) map[string]bool { return c.fichesConnues(ctx, domaine) }
	c.gab(q.l).executer(q.w, code, nom, p)
}
