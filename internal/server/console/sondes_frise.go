// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"fmt"
	"html"
	"html/template"
	"math"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/server/alertes"
	essais "mirador-stack/internal/sondes"
)

// Page Sondes (SPEC § 339, idées vues dans l'application Kuma Alert) :
// barre des 24 dernières heures sous chaque sonde, et filtre par étiquette.

// heuresFrise : une case par heure, la dernière finit maintenant.
const heuresFrise = 24

// seuilHeurePanne : part d'essais réussis sous laquelle l'heure est rouge.
const seuilHeurePanne = 0.5

// friseSonde : part d'essais réussis (0 à 1) par heure ; NaN : aucun essai.
type friseSonde [heuresFrise]float64

// frisesSondes : une lecture pour toutes les sondes, par cleSonde. Heures
// comptées depuis maintenant (comme la dispo sur 24 h), pas à l'horloge :
// la dernière case était vide à chaque début d'heure. Rend aussi la fin de
// la première case.
func (c *Console) frisesSondes(ctx context.Context, t time.Time) (map[string]*friseSonde, time.Time) {
	fin := t.Truncate(time.Minute)
	debut := fin.Add(-(heuresFrise - 1) * time.Hour)
	out := map[string]*friseSonde{}
	if c.lecteur == nil {
		return out, debut
	}
	cs, pas, err := c.lecteur.PlageParc(ctx, `avg by (instance, sonde) (avg_over_time(mirador_sonde_succes[1h]))`, debut, fin, time.Hour)
	if err != nil || pas != time.Hour {
		return out, debut
	}
	for _, cb := range cs {
		out[cleSonde(cb.Etiquettes.Get("instance"), cb.Etiquettes.Get("sonde"))] = friseDe(cb, debut)
	}
	return out, debut
}

func friseDe(cb alertes.Courbe, debut time.Time) *friseSonde {
	f := &friseSonde{}
	for i := range f {
		f[i] = math.NaN()
	}
	for j, ms := range cb.T {
		if i := (ms - debut.UnixMilli()) / time.Hour.Milliseconds(); i >= 0 && i < heuresFrise {
			f[i] = cb.V[j]
		}
	}
	return f
}

// dessinFrise : la barre, en un seul dessin (quatre tracés au plus, au lieu
// de 24 éléments par sonde : page légère avec des centaines de sondes). La
// hauteur dit la même chose que la couleur : plus l'heure est mauvaise,
// plus la case est haute. debut : fin de la première case.
func dessinFrise(q *req, f *friseSonde, debut time.Time) template.HTML {
	if f == nil {
		return ""
	}
	const hauteur = 12
	var traces [4]strings.Builder // ok, quelques échecs, en panne, sans essai
	var ennuis []string
	vides := 0
	for i, v := range f {
		sorte, h := 0, 9
		switch {
		case math.IsNaN(v):
			sorte, h = 3, 3
			vides++
		case v < seuilHeurePanne:
			sorte, h = 2, 12
		case v < 0.9999:
			sorte, h = 1, 11
		}
		if sorte == 1 || sorte == 2 {
			a := debut.Add(time.Duration(i) * time.Hour).In(Fuseau())
			ennuis = append(ennuis, q.Tf("%s à %s : %s", a.Add(-time.Hour).Format("15:04"), a.Format("15:04"),
				q.V(virgule(strconv.FormatFloat(100*v, 'f', dispoDecimales(v), 64))+" %")))
		}
		fmt.Fprintf(&traces[sorte], "M%d %dh4v%dh-4z", i*5, hauteur-h, h)
	}
	if vides == heuresFrise {
		return ""
	}
	texte := q.T("24 h : aucun essai raté")
	if n := len(ennuis); n > 0 {
		reste := ""
		if n > 6 { // les 6 plus récentes
			ennuis, reste = ennuis[n-6:], " · …"
		}
		texte = q.Tf("Heures avec des essais ratés : %s", strings.Join(ennuis, " · ")+reste)
	}
	if vides > 0 {
		texte += " · " + q.Tf("%d h sans essai", vides)
	}
	var b strings.Builder
	fmt.Fprintf(&b, `<svg class="frise-24h" viewBox="0 0 %d %d" preserveAspectRatio="none" role="img" aria-label="%[3]s"><title>%[3]s</title>`,
		heuresFrise*5-1, hauteur, html.EscapeString(texte))
	for i, classe := range []string{"ok", "deg", "pan", "vide"} {
		if traces[i].Len() > 0 {
			fmt.Fprintf(&b, `<path class="%s" d="%s"/>`, classe, traces[i].String())
		}
	}
	b.WriteString(`</svg>`)
	return template.HTML(b.String()) // #nosec G203 -- nombres calculés ici, texte échappé
}

// puceEtiquette : une étiquette proposée en filtre au-dessus de la liste.
type puceEtiquette struct {
	Cle, Valeur string
	Nb          int
	Active      bool
	Lien        string // ajoute le filtre, ou l'enlève s'il est actif
}

// maxPucesEtiquettes : au-delà, les moins portées ne sont pas proposées.
const maxPucesEtiquettes = 20

// etiquettesSonde : étiquettes de la sonde et celles de sa machine ; à clé
// égale, celle de la sonde gagne.
func etiquettesSonde(toutes map[string]map[string]string, s essais.Sonde) map[string]string {
	siennes := toutes["s:"+s.Nom]
	if s.Machine == "" || len(toutes["m:"+s.Machine]) == 0 {
		return siennes
	}
	out := map[string]string{}
	for k, v := range toutes["m:"+s.Machine] {
		out[k] = v
	}
	for k, v := range siennes {
		out[k] = v
	}
	return out
}

// pucesEtiquettes : les plus portées d'abord, celle choisie toujours là.
func (d *donneesSondes) pucesEtiquettes(nb map[[2]string]int) []puceEtiquette {
	var out []puceEtiquette
	for kv, n := range nb {
		p := puceEtiquette{Cle: kv[0], Valeur: kv[1], Nb: n, Active: d.Etiquette == kv[0]+"="+kv[1]}
		p.Lien = d.Vers("etiquette", kv[0]+"="+kv[1])
		if p.Active {
			p.Lien = d.Vers("etiquette", "")
		}
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Active != b.Active {
			return a.Active
		}
		if a.Nb != b.Nb {
			return a.Nb > b.Nb
		}
		return a.Cle+"="+a.Valeur < b.Cle+"="+b.Valeur
	})
	return out[:min(len(out), maxPucesEtiquettes)]
}

// Vers : adresse de la page avec un filtre changé (cle : « filtre »,
// « etiquette » ou « vue » ; valeur vide : enlevé), les autres gardés.
func (d donneesSondes) Vers(cle, valeur string) string {
	v := url.Values{}
	poser := func(k, x string) {
		if k == cle {
			x = valeur
		}
		if x != "" {
			v.Set(k, x)
		}
	}
	filtre := d.Etat
	if d.Probleme {
		filtre = "probleme"
	}
	vue := d.Vue
	if d.VueAuto {
		vue = ""
	}
	poser("filtre", filtre)
	poser("q", d.Q)
	poser("etiquette", d.Etiquette)
	poser("vue", vue)
	if len(v) == 0 {
		return "/probes"
	}
	return "/probes?" + v.Encode()
}
