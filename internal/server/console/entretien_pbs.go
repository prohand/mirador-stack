// SPDX-License-Identifier: GPL-3.0-or-later

package console

// Entretien des datastores Proxmox Backup Server (SPEC § 627) : vérification
// des copies, élagage (prune) et nettoyage (garbage collection), dans
// Sauvegardes › Stockage. Tout vient des tâches PBS que l'agent lit déjà.

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/taches"
)

// Élagage : souvent chaque jour, chaque mois au plus lent.
const elagageAncien = 35 * 24 * time.Hour

var seuilsEntretien = map[string]time.Duration{
	taches.EntretienVerif: verifAncienne, taches.EntretienElagage: elagageAncien, taches.EntretienGC: gcAncien,
}

var ordreEntretien = []string{taches.EntretienVerif, taches.EntretienElagage, taches.EntretienGC}

var nomsEntretien = map[string]string{
	taches.EntretienVerif: "Vérification", taches.EntretienElagage: "Élagage (prune)", taches.EntretienGC: "Nettoyage (garbage collector)",
}

// ligneEntretien : un travail d'entretien d'un datastore.
type ligneEntretien struct {
	Machine, Datastore, Genre string
	Quoi                      string // « Vérification »
	Sous                      string // « travail v-1a2b », « 14 VM ou conteneurs »
	Source, Nom, Cle          string // tâche à ouvrir ou à suivre
	Reunie                    bool   // plusieurs tâches en une ligne
	Suivie                    bool
	manuel                    bool // « verify principal », sans travail planifié
	Fin                       time.Time
	Duree                     time.Duration
	Code                      int
	Ancien                    bool
	Puces                     []puceTache
	Abimees                   []string // copies que la vérification a refusées
	Frise                     []caseFriseTache
	Reglage                   taches.Tache // réglages de départ de « Suivre »
}

// Classe, Etat : pastille de la ligne.
func (l ligneEntretien) Classe() string {
	switch {
	case l.Code != 0:
		return "erreur"
	case l.Ancien:
		return "attention"
	}
	return "ok"
}

func (l ligneEntretien) Etat() string {
	return map[string]string{"erreur": "en échec", "attention": "ancien", "ok": "OK"}[l.Classe()]
}

// bilanEntretien : le pire état d'un genre, pour la ligne de l'onglet
// Sauvegardes.
type bilanEntretien struct {
	Quoi, Classe, Etat string
	Fin                time.Time
}

// entretiensPBS : une ligne par travail. Les tâches d'une seule VM (« prune
// principal:vm/100 », lancées par Proxmox VE après chaque sauvegarde) sont
// réunies en une ligne par datastore.
func entretiensPBS(q *req, dt donneesTaches, inv invitesPVE) []ligneEntretien {
	suivies := make(map[string]bool, len(dt.Suivies))
	for _, l := range dt.Suivies {
		suivies[l.T.Cle] = true
	}
	var out []ligneEntretien
	parVM := map[string][]*taches.Detectee{}
	for cle, x := range dt.det {
		genre, ds, ok := taches.MaintenancePBS(x.Nom)
		if x.Source != "pbs" || !ok || x.Releve.Fin.IsZero() {
			continue
		}
		typ, id, _ := strings.Cut(x.Nom, " ")
		_, suite, _ := strings.Cut(taches.Desechapper(id), ":")
		if suite != "" && (typ == "prune" || typ == "verify") {
			k := x.Machine + "\x00" + ds + "\x00" + genre
			parVM[k] = append(parVM[k], x)
			continue
		}
		r := x.Releve
		l := ligneEntretien{Machine: x.Machine, Datastore: ds, Genre: genre, Source: x.Source, Nom: x.Nom, Cle: cle, Suivie: suivies[cle], manuel: (typ == "prune" || typ == "verify") && !suivies[cle],
			Fin: r.Fin, Code: r.Code, Puces: pucesTacheL(q.l, r), Abimees: copiesAbimees(r.Erreurs, inv, x.Machine),
			Frise: friseTacheL(q.l, dt.hist[cle]), Reglage: reglageEntretien(x.Nom, dt.hist[cle])}
		if suite != "" {
			l.Sous = q.Tf("travail %s", strings.TrimPrefix(suite, ":"))
		}
		if !r.Debut.IsZero() && r.Fin.After(r.Debut) {
			l.Duree = r.Fin.Sub(r.Debut)
		}
		out = append(out, l)
	}
	for _, xs := range parVM {
		out = append(out, reunirEntretien(q, xs, inv))
	}
	// Trop vieux, alors qu'un autre travail du même genre tourne encore sur ce
	// datastore : ancien travail supprimé dans PBS, ou essai à la main.
	recent, dernier := map[string]bool{}, map[string]time.Time{}
	for i := range out {
		l := &out[i]
		l.Quoi = q.T(nomsEntretien[l.Genre])
		l.Ancien = q.t.Sub(l.Fin) > seuilsEntretien[l.Genre]
		k := l.Machine + "\x00" + l.Datastore + "\x00" + l.Genre
		if l.Fin.After(dernier[k]) {
			dernier[k] = l.Fin
		}
		if !l.Ancien {
			recent[k] = true
		}
	}
	garde := out[:0]
	for _, l := range out {
		// Lancé une fois à la main sur tout le datastore, puis refait depuis :
		// seul le plus récent compte.
		if l.manuel && l.Fin.Before(dernier[l.Machine+"\x00"+l.Datastore+"\x00"+l.Genre]) {
			continue
		}
		if !l.Ancien || l.Suivie || !recent[l.Machine+"\x00"+l.Datastore+"\x00"+l.Genre] {
			garde = append(garde, l)
		}
	}
	rang := map[string]int{"erreur": 0, "attention": 1, "ok": 2}
	rangGenre := map[string]int{}
	for i, g := range ordreEntretien {
		rangGenre[g] = i
	}
	sort.Slice(garde, func(i, j int) bool {
		a, b := garde[i], garde[j]
		if ra, rb := rang[a.Classe()], rang[b.Classe()]; ra != rb {
			return ra < rb // à regarder d'abord
		}
		if a.Machine != b.Machine {
			return comparerNaturel(a.Machine, b.Machine) < 0
		}
		if a.Datastore != b.Datastore {
			return comparerNaturel(a.Datastore, b.Datastore) < 0
		}
		if a.Genre != b.Genre {
			return rangGenre[a.Genre] < rangGenre[b.Genre]
		}
		return a.Cle < b.Cle
	})
	return garde
}

// reunirEntretien : les tâches d'une seule VM, en une ligne. Résultat et
// chiffres : celles du dernier passage (36 h avant la plus récente).
func reunirEntretien(q *req, xs []*taches.Detectee, inv invitesPVE) ligneEntretien {
	sort.Slice(xs, func(i, j int) bool {
		if !xs[i].Releve.Fin.Equal(xs[j].Releve.Fin) {
			return xs[i].Releve.Fin.After(xs[j].Releve.Fin)
		}
		return xs[i].Nom < xs[j].Nom
	})
	x := xs[0]
	genre, ds, _ := taches.MaintenancePBS(x.Nom)
	l := ligneEntretien{Machine: x.Machine, Datastore: ds, Genre: genre, Source: x.Source, Nom: x.Nom, Cle: x.Cle(), Reunie: true, Fin: x.Releve.Fin}
	n := 0
	var noms []string
	sommes, mini := map[string]int{}, map[string]bool{}
	var erreurs []string
	for _, x := range xs {
		r := x.Releve
		if l.Fin.Sub(r.Fin) > pbsRetard {
			break
		}
		n++
		if r.Code != 0 && l.Code == 0 {
			l.Code, l.Nom, l.Cle = r.Code, x.Nom, x.Cle() // l'erreur à ouvrir
		}
		erreurs = append(erreurs, r.Erreurs...)
		for _, i := range r.Resume {
			v, err := strconv.Atoi(strings.TrimPrefix(i.Valeur, "≥ "))
			if err != nil {
				continue // ces tâches ne donnent que des nombres
			}
			if _, vu := sommes[i.Nom]; !vu {
				noms = append(noms, i.Nom)
			}
			sommes[i.Nom] += v
			mini[i.Nom] = mini[i.Nom] || strings.HasPrefix(i.Valeur, "≥ ")
		}
	}
	var r taches.Releve
	for _, nom := range noms {
		v := strconv.Itoa(sommes[nom])
		if mini[nom] {
			v = "≥ " + v
		}
		r.Resume = append(r.Resume, taches.InfoReleve{Nom: nom, Valeur: v})
	}
	l.Puces, l.Abimees = pucesTacheL(q.l, r), copiesAbimees(erreurs, inv, x.Machine)
	l.Sous = q.Tf("VM par VM (%d au dernier passage)", n)
	return l
}

// copiesAbimees : « vérification en échec : vm/101/2026-11-19T01:00:00Z »
// (écrit par l'agent) devient « VM 101 web », une fois par VM.
func copiesAbimees(erreurs []string, inv invitesPVE, machine string) []string {
	var out []string
	nb := map[string]int{}
	for _, e := range erreurs {
		id, ok := strings.CutPrefix(e, "vérification en échec : ")
		if !ok {
			continue
		}
		p := strings.Split(strings.TrimSpace(id), "/")
		nom := strings.TrimSpace(id)
		if len(p) >= 2 && p[1] != "" {
			switch p[0] {
			case "vm", "ct":
				nom = strings.ToUpper(p[0]) + " " + p[1]
				if x := inv.pour("pbs", machine, p[1]); len(x) == 1 && x[0].typ == p[0] && x[0].nom != "" {
					nom += " " + x[0].nom
				}
			case "host":
				nom = p[1]
			}
		}
		if nb[nom]++; nb[nom] == 1 {
			out = append(out, nom)
		}
	}
	for i, nom := range out {
		if nb[nom] > 1 {
			out[i] = nom + " (" + strconv.Itoa(nb[nom]) + ")"
		}
	}
	return out
}

// reglageEntretien : réglages de départ de « Suivre », d'après le rythme vu
// (chaque jour, chaque semaine, sinon chaque mois). Un seul passage connu :
// chaque semaine.
func reglageEntretien(nom string, h []taches.Execution) taches.Tache {
	t := tacheDetecteeDefaut("pbs", nom)
	t.Periode, t.Marge = 7*24*time.Hour, 24*time.Hour
	var ecart time.Duration
	var avant time.Time
	for _, e := range h {
		if !avant.IsZero() {
			ecart = max(ecart, e.Fin.Sub(avant).Abs())
		}
		avant = e.Fin
	}
	switch {
	case ecart == 0:
	case ecart <= 30*time.Hour:
		t.Periode, t.Marge = 24*time.Hour, 6*time.Hour
	case ecart > 8*24*time.Hour:
		t.Periode = 31 * 24 * time.Hour
	}
	return t
}

var (
	rePointPBS = regexp.MustCompile(`(\d)\.(\d)`)
	rePctPBS   = regexp.MustCompile(`(\d)%`)
	unitesPBS  = map[i18n.Langue]*strings.Replacer{
		i18n.FR: strings.NewReplacer(" KiB", " Ko", " MiB", " Mo", " GiB", " Go", " TiB", " To"),
		i18n.EN: strings.NewReplacer(" KiB", " KB", " MiB", " MB", " GiB", " GB", " TiB", " TB"),
	}
)

// valeurPBS : chiffre écrit par PBS, comme ailleurs dans Mirador :
// « 345.6 GiB (7.39%) » devient « 345,6 Go (7,39 %) ».
func valeurPBS(l i18n.Langue, v string) string {
	if r := unitesPBS[l]; r != nil {
		v = r.Replace(v)
	}
	if l == i18n.EN {
		return v
	}
	return rePctPBS.ReplaceAllString(rePointPBS.ReplaceAllString(v, "$1,$2"), "$1 %")
}

// bilansEntretien : un état par genre, le pire d'abord retenu.
func bilansEntretien(ls []ligneEntretien) []bilanEntretien {
	var out []bilanEntretien
	rang := map[string]int{"erreur": 2, "attention": 1, "ok": 0}
	for _, g := range ordreEntretien {
		var b bilanEntretien
		for _, l := range ls {
			if l.Genre != g {
				continue
			}
			if b.Quoi == "" || rang[l.Classe()] > rang[b.Classe] || (l.Classe() == b.Classe && l.Fin.After(b.Fin)) {
				b = bilanEntretien{Quoi: l.Quoi, Classe: l.Classe(), Etat: l.Etat(), Fin: l.Fin}
			}
		}
		if b.Quoi != "" {
			out = append(out, b)
		}
	}
	return out
}
