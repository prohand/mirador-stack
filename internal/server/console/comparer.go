// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/flotte"
)

// Page « Comparer » (SPEC § 499) : deux machines côte à côte. Tout vient de
// ce que mirador sait déjà ; les différences sont marquées.

const (
	cheminComparer   = "/compare"
	comparerListeMax = 60 // noms par liste « seulement sur… »
)

type ligneComparee struct {
	Nom, A, B string
	Different bool
	Technique bool // nom de réglage, écrit tel quel
}

// listesComparees : ce qui n'est que d'un côté.
type listesComparees struct {
	Titre        string
	SeulA, SeulB []string
	PlusA, PlusB int
	Communs      int
}

func (l listesComparees) Pareil() bool { return len(l.SeulA)+len(l.SeulB) == 0 }

type blocCompare struct {
	Titre, Note string
	Lignes      []ligneComparee
}

type vueComparer struct {
	Machines    []string
	A, B        string
	Meme        bool
	Inconnue    bool // nom demandé absent (ou hors du périmètre)
	Blocs       []blocCompare
	Listes      []listesComparees
	Differences int
	Incomplet   bool
}

func (c *Console) pageComparer(q *req) {
	ctx, lectures := suivreLectures(q.r.Context())
	v := vueComparer{}
	par := map[string]flotte.InfoMachine{}
	ms, err := c.machines(ctx) // déjà limitées au périmètre du compte
	c.lectureRatee(ctx, "comparer", err)
	for _, m := range ms {
		if m.Type == "agent" && m.Statut == "approuvee" && m.Version != "" && reValeurVariable.MatchString(m.Nom) {
			par[m.Nom] = m
			v.Machines = append(v.Machines, m.Nom)
		}
	}
	slices.SortFunc(v.Machines, comparerNaturel)
	choix := func(cle string) string {
		n := q.r.URL.Query().Get(cle)
		if _, ok := par[n]; !ok {
			v.Inconnue = v.Inconnue || n != ""
			return ""
		}
		return n
	}
	v.A, v.B = choix("a"), choix("b")
	if v.Meme = v.A != "" && v.A == v.B; v.A != "" && v.B != "" && !v.Meme {
		c.comparer(ctx, q, &v, par[v.A], par[v.B])
	}
	v.Incomplet = lectures.ratee.Load()
	c.rendre(q, "comparer", "Comparer deux machines", "machines", v)
}

func (c *Console) comparer(ctx context.Context, q *req, v *vueComparer, a, b flotte.InfoMachine) {
	noms := [2]string{a.Nom, b.Nom}
	filtre := `instance=~"` + echapperPromQL(regexp.QuoteMeta(a.Nom)+"|"+regexp.QuoteMeta(b.Nom)) + `"`
	lire := func(expr string, f func(cote int, e alertes.Echantillon)) {
		es, err := c.instant(ctx, expr, q.t)
		c.lectureRatee(ctx, "comparer", err)
		for _, e := range es {
			if i := slices.Index(noms[:], e.Etiquettes.Get("instance")); i >= 0 && !math.IsNaN(e.Valeur) && !math.IsInf(e.Valeur, 0) {
				f(i, e)
			}
		}
	}
	// deux : la valeur de chaque machine, mise en forme ; "" : pas connue.
	deux := func(expr string, texte func(float64) string) (out [2]string) {
		lire(expr, func(i int, e alertes.Echantillon) { out[i] = texte(e.Valeur) })
		return out
	}
	ajouter := func(bl *blocCompare, nom string, x [2]string, marquer bool) {
		if x[0] == "" && x[1] == "" {
			return
		}
		l := ligneComparee{Nom: nom, A: x[0], B: x[1], Different: marquer && x[0] != x[1]}
		// Écrit en toutes lettres : un tiret est caché au téléphone.
		l.A, l.B = premierTexte(l.A, q.T("pas connu")), premierTexte(l.B, q.T("pas connu"))
		v.Differences += b2i(l.Different)
		bl.Lignes = append(bl.Lignes, l)
	}

	// Système et matériel : les mêmes valeurs que l'inventaire.
	var inv [2]inventaireMachine
	parc, _ := c.inventaireParc(ctx, q.t, q.l)
	for _, x := range parc {
		if i := slices.Index(noms[:], x.Machine); i >= 0 {
			inv[i] = x
		}
	}
	coeurs := func(n int) string {
		if n == 0 {
			return ""
		}
		return strconv.Itoa(n)
	}
	entier := func(f float64) string { return strconv.Itoa(int(f)) }
	ouiNon := func(f float64) string {
		if f > 0 {
			return q.T("oui")
		}
		return q.T("non")
	}
	sys := blocCompare{Titre: "Système et matériel"}
	for _, l := range []struct {
		nom  string
		a, b string
	}{
		{"Système", inv[0].Systeme, inv[1].Systeme}, {"Noyau", inv[0].Noyau, inv[1].Noyau}, {"Architecture", inv[0].Architecture, inv[1].Architecture},
		{"Matériel", inv[0].Materiel(), inv[1].Materiel()}, {"BIOS", inv[0].BIOS, inv[1].BIOS}, {"Processeur", inv[0].Processeur, inv[1].Processeur},
		{"Cœurs", coeurs(inv[0].Coeurs), coeurs(inv[1].Coeurs)}, {"Mémoire", inv[0].Memoire, inv[1].Memoire},
		{"Agent", a.Version, b.Version}, {"Site", a.Site, b.Site}, {"Environnement", a.Env, b.Env}, {"Groupe", a.Groupe, b.Groupe},
	} {
		ajouter(&sys, l.nom, [2]string{l.a, l.b}, true)
	}
	ajouter(&sys, "Docker ou Podman", func() (x [2]string) {
		lire(`last_over_time(mirador_conteneurs_moteur_info{`+filtre+`}[15m])`, func(i int, e alertes.Echantillon) {
			x[i] = strings.TrimSpace(e.Etiquettes.Get("moteur") + " " + e.Etiquettes.Get("version"))
		})
		return x
	}(), true)
	ajouter(&sys, "Mises à jour en attente", deux(`max by (instance) (last_over_time(apt_upgrades_pending{`+filtre+`}[2h]))`, entier), true)
	ajouter(&sys, "Redémarrage nécessaire", deux(`max by (instance) (last_over_time(node_reboot_required{`+filtre+`}[2h]))`, ouiNon), true)

	// Usage : jamais « différent », deux charges ne sont jamais égales.
	usage := blocCompare{Titre: "Usage sur 7 jours", Note: "Moyenne, sauf mention contraire."}
	pct := func(f float64) string { return fmt.Sprintf("%.0f %%", f) }
	debit := func(f float64) string { return debitLisibleL(q.l, f) }
	for _, l := range []struct {
		nom, expr string
		texte     func(float64) string
	}{
		{"Processeur", `100 * (1 - avg by (instance) (rate(node_cpu_seconds_total{` + filtre + `, mode="idle"}[7d])))`, pct},
		{"Mémoire utilisée", `100 * (1 - max by (instance) (avg_over_time(node_memory_MemAvailable_bytes{` + filtre + `}[7d])) / max by (instance) (node_memory_MemTotal_bytes{` + filtre + `}))`, pct},
		{"Mémoire, au plus fort", `100 * (1 - max by (instance) (min_over_time(node_memory_MemAvailable_bytes{` + filtre + `}[7d])) / max by (instance) (node_memory_MemTotal_bytes{` + filtre + `}))`, pct},
		{"Disque le plus plein, maintenant", `max by (instance) (100 * (1 - node_filesystem_avail_bytes{` + filtre + `, ` + fsIgnoresMaintenant + `} / node_filesystem_size_bytes{` + filtre + `, ` + fsIgnoresMaintenant + `}))`, pct},
		{"Réseau reçu", `sum by (instance) (rate(node_network_receive_bytes_total{` + filtre + `, ` + interfacesPhysiques + `}[7d]))`, debit},
		{"Réseau envoyé", `sum by (instance) (rate(node_network_transmit_bytes_total{` + filtre + `, ` + interfacesPhysiques + `}[7d]))`, debit},
		{"Disques, lecture", `sum by (instance) (rate(node_disk_read_bytes_total{` + filtre + `, ` + disquesEntiers + `}[7d]))`, debit},
		{"Disques, écriture", `sum by (instance) (rate(node_disk_written_bytes_total{` + filtre + `, ` + disquesEntiers + `}[7d]))`, debit},
		{"Allumée depuis", `time() - max by (instance) (node_boot_time_seconds{` + filtre + `})`, func(f float64) string { return q.V(dureeLisible(time.Duration(f) * time.Second)) }},
	} {
		ajouter(&usage, l.nom, deux(l.expr, l.texte), false)
	}
	for _, bl := range []blocCompare{sys, usage} {
		if len(bl.Lignes) > 0 {
			v.Blocs = append(v.Blocs, bl)
		}
	}

	// Listes : services, conteneurs, ports.
	liste := func(titre, expr string, nom func(alertes.Echantillon) string) {
		var e [2]map[string]bool
		e[0], e[1] = map[string]bool{}, map[string]bool{}
		lire(expr, func(i int, x alertes.Echantillon) {
			if n := nom(x); n != "" {
				e[i][n] = true
			}
		})
		if len(e[0])+len(e[1]) == 0 {
			return
		}
		l := listesComparees{Titre: titre}
		l.SeulA, l.PlusA = seulement(e[0], e[1])
		l.SeulB, l.PlusB = seulement(e[1], e[0])
		l.Communs = len(e[0]) - len(l.SeulA) - l.PlusA
		v.Differences += len(l.SeulA) + l.PlusA + len(l.SeulB) + l.PlusB
		v.Listes = append(v.Listes, l)
	}
	liste("Services lancés au démarrage", `node_systemd_unit_enabled_active{`+filtre+`}`, func(e alertes.Echantillon) string {
		if n := e.Etiquettes.Get("name"); !serviceDeBase(n) {
			return n
		}
		return ""
	})
	liste("Conteneurs et leur image", `node_docker_container_info{`+filtre+`} and on (instance, name) `+alertes.ExprConteneurs(filtre), func(e alertes.Echantillon) string {
		return e.Etiquettes.Get("name") + " · " + e.Etiquettes.Get("image")
	})
	if !q.admin() {
		return // ports et réglages : comme sur le reste du site, pas pour tous
	}
	liste("Ports ouverts à tout le réseau", `max by (instance, port) (last_over_time(mirador_port_ecoute{`+filtre+`, adresse="*"}[15m]))`, func(e alertes.Echantillon) string {
		return "tcp/" + e.Etiquettes.Get("port")
	})
	if bl := c.reglagesDifferents(ctx, q, a, b); len(bl.Lignes) > 0 {
		v.Differences += len(bl.Lignes)
		v.Blocs = append(v.Blocs, bl)
	}
}

// seulement : éléments de a absents de b, et combien ne sont pas montrés.
func seulement(a, b map[string]bool) ([]string, int) {
	var out []string
	for n := range a {
		if !b[n] {
			out = append(out, n)
		}
	}
	slices.SortFunc(out, comparerNaturel)
	n := min(len(out), comparerListeMax)
	return out[:n], len(out) - n
}

// reglagesDifferents : réglages d'agent qui ne sont pas les mêmes. Ceux qui
// peuvent contenir une adresse à identifiant ou un motif privé sont laissés
// de côté (vérifications des modèles, collecteur, masquage personnel).
func (c *Console) reglagesDifferents(ctx context.Context, q *req, a, b flotte.InfoMachine) blocCompare {
	bl := blocCompare{Titre: "Réglages de l'agent qui diffèrent"}
	var r [2]map[string]json.RawMessage
	for i, m := range []flotte.InfoMachine{a, b} {
		cfg, err := flotte.ConfigEffective(ctx, c.db, m.ID)
		c.lectureRatee(ctx, "comparer", err)
		if err != nil {
			return bl
		}
		brut, _ := json.Marshal(cfg)
		_ = json.Unmarshal(brut, &r[i])
		for _, cle := range []string{"checks", "collecteur", "masquage", "masquage_perso", "logs_bruit"} {
			delete(r[i], cle)
		}
	}
	cles := map[string]bool{}
	for i := range r {
		for k := range maps.Keys(r[i]) {
			cles[k] = true
		}
	}
	for _, k := range slices.Sorted(maps.Keys(cles)) {
		if x, y := texteReglage(q, r[0][k]), texteReglage(q, r[1][k]); x != y {
			bl.Lignes = append(bl.Lignes, ligneComparee{Nom: k, A: x, B: y, Different: true, Technique: true})
		}
	}
	return bl
}

// texteReglage : valeur lisible, 200 caractères au plus.
func texteReglage(q *req, b json.RawMessage) string {
	switch string(b) {
	case "", "null":
		return q.T("par défaut")
	case "true":
		return q.T("oui")
	case "false":
		return q.T("non")
	case "[]", `""`:
		return q.T("rien")
	}
	var l []string
	if json.Unmarshal(b, &l) == nil {
		return couperUTF8(strings.Join(l, ", "), 200)
	}
	var s string
	if json.Unmarshal(b, &s) == nil {
		return couperUTF8(s, 200)
	}
	return couperUTF8(string(b), 200)
}
