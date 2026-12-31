// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/flotte"
)

// Panneau de détail au clic (SPEC.md § 42.4, idée reprise de Beszel le
// 17/11 : idée seulement, aucun code repris). Un clic sur une tuile
// « En ce moment » de la page machine ouvre un panneau à droite : processeur
// par cœur, mémoire détaillée, disques, réseau par interface.
//
// GET /machines/{nom}/detail/{quoi} : fragment HTML quand la page le demande
// (en-tête X-Requested-With: mirador), sinon une page complète (lien ouvert
// dans un nouvel onglet, navigateur sans JavaScript). Rien de nouveau n'est
// collecté. Coût : 3 à 6 requêtes instantanées par ouverture.

// ligneDetail : une ligne du panneau (barre si Pct >= 0).
type ligneDetail struct {
	Nom, Texte string
	Pct        int
	Classe     string
}

type blocDetail struct {
	Titre, Note string
	Lignes      []ligneDetail
}

type vueDetail struct {
	Machine, Quoi, Titre, Resume string
	Blocs                        []blocDetail
	Onglets                      []ongletDetail
}

type ongletDetail struct {
	Quoi, Titre string
	Actif       bool
}

var detailsMachine = []ongletDetail{{"cpu", "Processeur", false}, {"memoire", "Mémoire", false},
	{"disques", "Disques", false}, {"reseau", "Réseau", false}}

// interfacesIgnorees : comme les tableaux (boucle locale, ponts et veth Docker).
const interfacesIgnorees = `device!~"lo|veth.*|docker.*|br-.*|virbr.*|tap.*|fwbr.*|fwpr.*|fwln.*"`

func (c *Console) detailMachine(q *req) {
	m, ok := c.machine(q)
	quoi := q.r.PathValue("quoi")
	valide := false
	for _, o := range detailsMachine {
		valide = valide || o.Quoi == quoi
	}
	// Collecteur : il envoie les mêmes séries node_* que l'agent pour sa
	// propre machine, sous son nom (instance = son nom, job
	// mirador-collector) : le panneau s'affiche comme pour un agent (SPEC
	// § 182 (revue de l'interface du 10/12) : les tuiles « En ce moment »
	// d'un collecteur menaient à une page 404).
	if !ok || !valide || (m.Type != "agent" && m.Type != "collecteur") || !reValeurVariable.MatchString(m.Nom) {
		if ok { // machine connue, détail qui n'existe pas (ou plus)
			c.introuvable(q, "Détail introuvable", "machines", "Ce détail n'existe pas pour cette machine, ou l'adresse est fausse.",
				lienAide{"/machines/" + url.PathEscape(m.Nom), "Retour à la machine"})
			return
		}
		c.introuvable(q, "Machine introuvable", "machines", "")
		return
	}
	d := c.vueDetailMachine(q.r.Context(), m, quoi, q.t, q.l)
	if q.r.Header.Get("X-Requested-With") == "mirador" {
		q.w.Header().Set("Cache-Control", "no-store")
		c.afficher(q, http.StatusOK, "detail-machine-fragment", Page{D: d})
		return
	}
	// Titre « Processeur de nas » : traduit par rendre (le catalogue a
	// « Processeur de %s »…).
	c.rendre(q, "detail-machine-page", d.Titre+" de "+m.Nom, "machines", d)
}

// vueDetailMachine : le panneau dans la langue l (SPEC § 159). Les titres
// des onglets restent en français (clés, traduites par le gabarit) ; le
// reste est écrit dans la langue.
func (c *Console) vueDetailMachine(ctx context.Context, m flotte.InfoMachine, quoi string, t time.Time, l i18n.Langue) vueDetail {
	d := vueDetail{Machine: m.Nom, Quoi: quoi}
	// v : valeur mise en forme (« 1,2 Go ») écrite dans la langue.
	v := func(s string) string { return i18n.Valeur(l, s) }
	for _, o := range detailsMachine {
		o.Actif = o.Quoi == quoi
		if o.Actif {
			d.Titre = o.Titre
		}
		d.Onglets = append(d.Onglets, o)
	}
	i := `instance="` + m.Nom + `"`
	lignes := func(expr, etiquette, unite string, pct func(v float64) (int, string)) []ligneDetail {
		ech, err := c.instant(ctx, expr, t)
		if err != nil {
			return nil
		}
		var out []ligneDetail
		for _, e := range ech {
			if math.IsNaN(e.Valeur) || math.IsInf(e.Valeur, 0) {
				continue
			}
			x := ligneDetail{Nom: e.Etiquettes.Get(etiquette), Texte: v(formater(e.Valeur, unite, &un)), Pct: -1}
			if pct != nil {
				x.Pct, x.Classe = pct(e.Valeur)
			}
			out = append(out, x)
		}
		return out
	}
	une := func(expr string) (float64, bool) {
		ech, err := c.instant(ctx, expr, t)
		if err != nil || len(ech) == 0 || math.IsNaN(ech[0].Valeur) {
			return 0, false
		}
		return ech[0].Valeur, true
	}
	barre := func(seuil float64) func(float64) (int, string) {
		return func(v float64) (int, string) { return pctBarre(v), classeSeuil(v, seuil) }
	}
	switch quoi {
	case "cpu":
		coeurs := lignes(`100 * (1 - rate(node_cpu_seconds_total{`+i+`, mode="idle"}[5m]))`, "cpu", "percent", barre(90))
		sort.Slice(coeurs, func(a, b int) bool { return numeroCoeur(coeurs[a].Nom) < numeroCoeur(coeurs[b].Nom) })
		for k := range coeurs {
			coeurs[k].Nom = i18n.Tf(l, "Cœur %s", coeurs[k].Nom)
		}
		if moy, ok := une(`100 * (1 - avg(rate(node_cpu_seconds_total{` + i + `, mode="idle"}[5m])))`); ok {
			d.Resume = accorderTexteL(l, i18n.Tf(l, "%d cœur(s) · moyenne %s sur 5 min", len(coeurs), v(formater(moy, "percent", &un))))
		}
		if l5, ok := une(`node_load5{` + i + `}`); ok && len(coeurs) > 0 {
			d.Resume += i18n.Tf(l, " · charge %s (%s par cœur)", v(formater(l5, "", &un)), v(formater(l5/float64(len(coeurs)), "", &un)))
		}
		d.Blocs = append(d.Blocs, blocDetail{Titre: i18n.T(l, "Par cœur (5 dernières minutes)"), Lignes: coeurs})
		modes := lignes(`100 * sum by (mode) (rate(node_cpu_seconds_total{`+i+`, mode!="idle"}[5m]))`+
			` / scalar(count(node_cpu_seconds_total{`+i+`, mode="idle"}))`, "mode", "percent", nil)
		for k := range modes {
			modes[k].Nom = nomModeCPU(l, modes[k].Nom)
		}
		sort.Slice(modes, func(a, b int) bool { return modes[a].Nom < modes[b].Nom })
		d.Blocs = append(d.Blocs, blocDetail{Titre: i18n.T(l, "Répartition du temps"), Lignes: modes})
		if g := c.gourmands(ctx, m, t); g != nil && len(g.CPU) > 0 {
			b := blocDetail{Titre: i18n.T(l, "Conteneurs les plus gourmands"), Note: i18n.T(l, "part de toute la machine")}
			for _, x := range g.CPU {
				b.Lignes = append(b.Lignes, ligneDetail{Nom: x.Nom, Texte: v(x.Texte), Pct: x.Pct})
			}
			d.Blocs = append(d.Blocs, b)
		}
	case "memoire":
		total, ok := une(`node_memory_MemTotal_bytes{` + i + `}`)
		if !ok || total <= 0 {
			break
		}
		part := func(v float64) (int, string) { return pctBarre(100 * v / total), "ok" }
		var b blocDetail
		b.Titre = i18n.Tf(l, "Mémoire vive (%s)", v(formater(total, "bytes", &un)))
		ajouter := func(nom, expr string) {
			if x, ok := une(expr); ok {
				p, cl := part(x)
				b.Lignes = append(b.Lignes, ligneDetail{Nom: nom, Texte: v(formater(x, "bytes", &un)), Pct: p, Classe: cl})
			}
		}
		ajouter(i18n.T(l, "Utilisée par les programmes"), `node_memory_MemTotal_bytes{`+i+`} - node_memory_MemAvailable_bytes{`+i+`}`)
		ajouter(i18n.T(l, "Cache des fichiers (rendu au besoin)"), `node_memory_Cached_bytes{`+i+`} + node_memory_Buffers_bytes{`+i+`}`)
		ajouter(i18n.T(l, "Disponible"), `node_memory_MemAvailable_bytes{`+i+`}`)
		if dispo, ok := une(`node_memory_MemAvailable_bytes{` + i + `}`); ok {
			d.Resume = i18n.Tf(l, "%s utilisée · %s disponibles", v(formater(100*(1-dispo/total), "percent", &un)), v(formater(dispo, "bytes", &un)))
		}
		d.Blocs = append(d.Blocs, b)
		if st, ok := une(`node_memory_SwapTotal_bytes{` + i + `}`); ok && st > 0 {
			if sl, ok := une(`node_memory_SwapFree_bytes{` + i + `}`); ok {
				p := 100 * (st - sl) / st
				d.Blocs = append(d.Blocs, blocDetail{Titre: i18n.Tf(l, "Swap (%s)", v(formater(st, "bytes", &un))),
					Lignes: []ligneDetail{{Nom: i18n.T(l, "Utilisé"), Texte: v(formater(st-sl, "bytes", &un)), Pct: pctBarre(p), Classe: classeSeuil(p, 50)}}})
			}
		}
		if g := c.gourmands(ctx, m, t); g != nil && len(g.Memoire) > 0 {
			b := blocDetail{Titre: i18n.T(l, "Conteneurs les plus gourmands")}
			for _, x := range g.Memoire {
				b.Lignes = append(b.Lignes, ligneDetail{Nom: x.Nom, Texte: v(x.Texte), Pct: x.Pct})
			}
			d.Blocs = append(d.Blocs, b)
		}
	case "disques":
		pleins := lignes(`100 * (1 - node_filesystem_avail_bytes{`+i+`, `+fsIgnoresMaintenant+`} / node_filesystem_size_bytes{`+i+`, `+fsIgnoresMaintenant+`})`,
			"mountpoint", "percent", barre(90))
		sort.Slice(pleins, func(a, b int) bool { return pleins[a].Nom < pleins[b].Nom })
		d.Blocs = append(d.Blocs, blocDetail{Titre: i18n.T(l, "Place utilisée par point de montage"), Lignes: pleins})
		lec := lignes(`rate(node_disk_read_bytes_total{`+i+`}[5m])`, "device", "Bps", nil)
		ecr := lignes(`rate(node_disk_written_bytes_total{`+i+`}[5m])`, "device", "Bps", nil)
		occ := lignes(`100 * rate(node_disk_io_time_seconds_total{`+i+`}[5m])`, "device", "percent", barre(90))
		d.Blocs = append(d.Blocs, blocDetail{Titre: i18n.T(l, "Par disque (5 dernières minutes)"), Note: i18n.T(l, "barre : temps où le disque est occupé"),
			Lignes: fusionner(l, occ, lec, ecr)})
		if len(pleins) > 0 {
			d.Resume = strconv.Itoa(len(pleins)) + " " + i18n.Pluriel(l, float64(len(pleins)), i18n.T(l, "point(s) de montage")) + " · " +
				strconv.Itoa(len(occ)) + " " + i18n.Pluriel(l, float64(len(occ)), i18n.T(l, "disque(s)"))
		}
	case "reseau":
		rx := lignes(`8 * rate(node_network_receive_bytes_total{`+i+`, `+interfacesIgnorees+`}[5m])`, "device", "bps", nil)
		tx := lignes(`8 * rate(node_network_transmit_bytes_total{`+i+`, `+interfacesIgnorees+`}[5m])`, "device", "bps", nil)
		err := lignes(`rate(node_network_receive_errs_total{`+i+`, `+interfacesIgnorees+`}[5m]) + rate(node_network_transmit_errs_total{`+i+`, `+interfacesIgnorees+`}[5m])`+
			` + rate(node_network_receive_drop_total{`+i+`, `+interfacesIgnorees+`}[5m])`, "device", "pps", nil)
		b := blocDetail{Titre: i18n.T(l, "Par interface (5 dernières minutes)"), Note: i18n.T(l, "reçu · envoyé")}
		envoye := map[string]string{}
		for _, x := range tx {
			envoye[x.Nom] = x.Texte
		}
		for _, x := range rx {
			b.Lignes = append(b.Lignes, ligneDetail{Nom: x.Nom, Texte: x.Texte + " · " + envoye[x.Nom], Pct: -1})
		}
		sort.Slice(b.Lignes, func(x, y int) bool { return b.Lignes[x].Nom < b.Lignes[y].Nom })
		d.Blocs = append(d.Blocs, b)
		var pertes []ligneDetail
		for _, x := range err {
			if !strings.HasPrefix(x.Texte, "0 ") {
				pertes = append(pertes, x)
			}
		}
		if len(pertes) > 0 {
			d.Blocs = append(d.Blocs, blocDetail{Titre: i18n.T(l, "Erreurs et paquets perdus"), Lignes: pertes})
		}
		d.Resume = strconv.Itoa(len(b.Lignes)) + " " + i18n.Pluriel(l, float64(len(b.Lignes)), i18n.T(l, "interface(s)"))
	}
	return d
}

// fusionner : une ligne par disque (barre d'occupation, lecture · écriture).
func fusionner(l i18n.Langue, occ, lec, ecr []ligneDetail) []ligneDetail {
	lu, e := map[string]string{}, map[string]string{}
	for _, x := range lec {
		lu[x.Nom] = x.Texte
	}
	for _, x := range ecr {
		e[x.Nom] = x.Texte
	}
	out := make([]ligneDetail, 0, len(occ))
	for _, o := range occ {
		var parts []string
		if v := lu[o.Nom]; v != "" {
			parts = append(parts, i18n.Tf(l, "lu %s", v))
		}
		if v := e[o.Nom]; v != "" {
			parts = append(parts, i18n.Tf(l, "écrit %s", v))
		}
		o.Texte = strings.Join(append(parts, i18n.Tf(l, "occupé %s", o.Texte)), " · ")
		out = append(out, o)
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Nom < out[b].Nom })
	return out
}

// nomModeCPU : modes du noyau, dans la langue l.
func nomModeCPU(l i18n.Langue, m string) string {
	switch m {
	case "user":
		return i18n.T(l, "Programmes (user)")
	case "system":
		return i18n.T(l, "Noyau (system)")
	case "iowait":
		return i18n.T(l, "Attente des disques (iowait)")
	case "irq", "softirq":
		return i18n.Tf(l, "Interruptions (%s)", m)
	case "steal":
		return i18n.T(l, "Pris par l'hyperviseur (steal)")
	case "nice":
		return i18n.T(l, "Programmes de basse priorité (nice)")
	}
	return m
}

func numeroCoeur(s string) int {
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' {
			return 1 << 30
		}
		n = n*10 + int(r-'0')
	}
	return n
}
