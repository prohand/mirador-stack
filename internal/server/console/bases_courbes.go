// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/server/alertes"
)

// Courbes interactives de la page Bases de données (SPEC § 443) : une par
// base, la même mesure et la même période pour toutes, dessinées par
// graphes.js. Un zoom ou le curseur sur l'une agit sur toutes.

// periodesBases : 30 jours, pour voir une base grossir.
var periodesBases = []periodeTW{
	{Cle: "1h", Nom: "1 h", Duree: time.Hour, Pas: time.Minute},
	{Cle: "24h", Nom: "24 h", Duree: 24 * time.Hour, Pas: 10 * time.Minute},
	{Cle: "7j", Nom: "7 j", Duree: 7 * 24 * time.Hour, Pas: time.Hour},
	{Cle: "30j", Nom: "30 j", Duree: 30 * 24 * time.Hour, Pas: 6 * time.Hour},
}

// mesuresBases : ce qu'une courbe peut montrer.
var mesuresBases = []lienTWChoix{{Cle: "activite", Nom: "Activité"}, {Cle: "connexions", Nom: "Connexions"}, {Cle: "memoire", Nom: "Mémoire"}, {Cle: "taille", Nom: "Taille"}}

// lienTWChoix : un choix en haut de la page.
type lienTWChoix struct {
	Cle, Nom, Lien string
	Actif          bool
}

const (
	courbesDansPage = 24 // au-delà, chaque courbe se demande seule à l'approche de l'écran
	semaine         = 7 * 24 * time.Hour
)

// choixBases : mesure et période demandées, et les liens pour en changer.
func choixBases(v url.Values) (mesure string, p periodeTW, mesures, periodes []lienTWChoix) {
	mesure, p = "activite", periodesBases[1]
	for _, m := range mesuresBases {
		if m.Cle == v.Get("courbe") {
			mesure = m.Cle
		}
	}
	for _, x := range periodesBases {
		if x.Cle == v.Get("periode") {
			p = x
		}
	}
	lien := func(m, periode string) string {
		return cheminBases + "?" + url.Values{"courbe": {m}, "periode": {periode}}.Encode() + "#bases"
	}
	for _, m := range mesuresBases {
		m.Lien, m.Actif = lien(m.Cle, p.Cle), m.Cle == mesure
		mesures = append(mesures, m)
	}
	for _, x := range periodesBases {
		periodes = append(periodes, lienTWChoix{Cle: x.Cle, Nom: x.Nom, Lien: lien(mesure, x.Cle), Actif: x.Cle == p.Cle})
	}
	return mesure, p, mesures, periodes
}

// famille : ce qui lit la base ; sert aussi de paramètre dans l'adresse.
func (b baseSuivie) famille() string {
	switch {
	case b.Postgres():
		return "postgres"
	case b.Redis():
		return "redis"
	case b.Mongo():
		return "mongodb"
	}
	return "mysql"
}

// mesureBase : titre, unité et expression d'une courbe. etq : étiquettes de
// la base (« instance="…",job="…" ») ou rien pour toutes ; pas : écart entre
// deux points. Expression vide : l'exporteur ne donne pas cette mesure.
func mesureBase(famille, mesure, etq string, pas time.Duration) (titre, unite, expr string) {
	const par = "sum by (instance, job) "
	s := func(d time.Duration) string { return strconv.Itoa(int(d/time.Second)) + "s" }
	sel := func(nom, plus string) string { return nom + "{" + strings.Trim(etq+","+plus, ",") + "}" }
	// Relevés toutes les 30 s à 10 min selon le réglage : 5 min suffisent en
	// général, 30 sinon.
	debit := func(nom string) string {
		x := sel(nom, "")
		return par + "(rate(" + x + "[" + s(max(pas, 5*time.Minute)) + "]) or rate(" + x + "[" + s(max(pas, 30*time.Minute)) + "]))"
	}
	dernier := func(x string) string { return par + "(last_over_time(" + x + "[15m]))" }
	// Connexions : le plus haut entre deux points, sinon une pointe de
	// quelques minutes disparaît sur 7 jours.
	pointe := func(x string) string {
		if pas < 10*time.Minute {
			return dernier(x)
		}
		return par + "(max_over_time(" + x + "[" + s(max(pas, 15*time.Minute)) + "]))"
	}
	gain := func(nom string) string {
		return par + "(increase(" + sel(nom, "") + "[" + s(max(pas, 30*time.Minute)) + "]))"
	}
	switch famille + " " + mesure {
	case "postgres activite":
		return "Transactions par seconde", "/s", debit("pg_stat_database_xact_commit")
	case "mysql activite":
		return "Requêtes par seconde", "/s", debit("mysql_global_status_queries")
	case "redis activite":
		return "Commandes par seconde", "/s", debit("redis_commands_processed_total")
	case "mongodb activite":
		return "Opérations par seconde", "/s", debit("mongodb_op_counters_total")
	case "postgres connexions":
		return "Connexions ouvertes", "nombre", pointe(sel("pg_stat_database_numbackends", ""))
	case "mysql connexions":
		return "Connexions ouvertes", "nombre", pointe(sel("mysql_global_status_threads_connected", ""))
	case "redis connexions":
		return "Connexions ouvertes", "nombre", pointe(sel("redis_connected_clients", ""))
	case "mongodb connexions":
		return "Connexions ouvertes", "nombre", pointe(sel("mongodb_connections", `state="current"`))
	case "postgres memoire":
		lus := gain("pg_stat_database_blks_hit")
		return "Lu en mémoire", "percentunit", lus + " / (" + lus + " + " + gain("pg_stat_database_blks_read") + ")"
	case "mysql memoire":
		return "Lu en mémoire", "percentunit", "clamp_min(1 - " + gain("mysql_global_status_innodb_buffer_pool_reads") + " / " + gain("mysql_global_status_innodb_buffer_pool_read_requests") + ", 0)"
	case "redis memoire":
		return "Mémoire prise", "bytes", dernier(sel("redis_memory_used_bytes", ""))
	case "mongodb memoire":
		return "Mémoire prise", "bytes", dernier(sel("mongodb_ss_wt_cache_bytes_currently_in_the_cache", ""))
	case "postgres taille":
		return "Taille", "bytes", dernier(sel("pg_database_size_bytes", ""))
	case "mongodb taille":
		return "Taille", "bytes", dernier(sel("mongodb_dbstats_totalSize", ""))
	}
	return "Taille", "bytes", ""
}

// exprLimite : maximum de connexions ou de mémoire, tracé en rouge quand la
// courbe s'en approche.
func exprLimite(famille, mesure, etq string) string {
	d := func(nom, plus string) string {
		return "max by (instance, job) (last_over_time(" + nom + "{" + strings.Trim(etq+","+plus, ",") + "}" + fenetreBases + "))"
	}
	switch famille + " " + mesure {
	case "postgres connexions":
		return d("pg_settings_max_connections", "")
	case "mysql connexions":
		return d("mysql_global_variables_max_connections", "")
	case "redis connexions":
		return d("redis_config_maxclients", "")
	case "mongodb connexions":
		return d("mongodb_connections", `state="current"`) + " + " + d("mongodb_connections", `state="available"`)
	case "redis memoire":
		return d("redis_memory_max_bytes", "")
	case "mongodb memoire":
		return d("mongodb_ss_wt_cache_maximum_bytes_configured", "")
	}
	return ""
}

// limite d'une base déjà lue, comme exprLimite.
func (b baseSuivie) limite(mesure string) float64 {
	switch {
	case mesure == "connexions":
		return b.Max
	case mesure == "memoire" && !b.SQL():
		return b.MemMax
	}
	return 0
}

// pointsBase : valeurs posées sur la grille ; rien si la courbe est vide.
func pointsBase(grille []int64, cb alertes.Courbe, decalage time.Duration) (l []*float64) {
	n := 0
	l = make([]*float64, len(grille))
	for i, t := range cb.T {
		if k, ok := slices.BinarySearch(grille, t+decalage.Milliseconds()); ok && !math.IsNaN(cb.V[i]) && !math.IsInf(cb.V[i], 0) {
			v, _ := strconv.ParseFloat(strconv.FormatFloat(cb.V[i], 'g', 6, 64), 64)
			l[k] = &v
			n++
		}
	}
	if n == 0 {
		return nil
	}
	return l
}

func jsonBase(titre, unite string, grille []int64, points []*float64, limite float64) jsonCourbe {
	j := jsonCourbe{Unite: unite, X: secondesTW(grille), Series: []jsonSerie{{Nom: titre, V: points, Couleur: "--accent"}}}
	if limite > 0 {
		j.Seuil = &limite
	}
	return j
}

// courbesBases : prépare la courbe de chaque base. Une lecture par moteur
// présent, pour toutes ses bases ; 7 et 30 jours, et les bases en trop :
// demandées une par une, à l'approche de l'écran.
func (c *Console) courbesBases(ctx context.Context, q *req, bases []baseSuivie, mesure string, p periodeTW) {
	fin := q.t.Truncate(p.Pas)
	debut := fin.Add(-p.Duree)
	grille := grilleTW(debut, fin, p.Pas)
	par, familles := map[string]*baseSuivie{}, map[string]bool{}
	for i := range bases {
		b := &bases[i]
		titre, _, expr := mesureBase(b.famille(), mesure, "", p.Pas)
		b.TitreCourbe = q.T(titre)
		if expr == "" {
			continue
		}
		w := url.Values{"machine": {b.Machine}, "job": {b.Job}, "moteur": {b.famille()}, "courbe": {mesure}, "periode": {p.Cle}}
		b.Courbe = &courbeTW{Adresse: "/data/databases?" + w.Encode(), Fin: p.Pas > time.Minute}
		if b.Courbe.Fin {
			b.Courbe.Rythme = int(p.Pas / time.Second)
		}
		if len(par) < courbesDansPage {
			par[b.Machine+"\x00"+b.Job] = b
			familles[b.famille()] = true
		}
	}
	if c.lecteur == nil || p.Duree > 24*time.Hour {
		return
	}
	for f := range familles {
		titre, unite, expr := mesureBase(f, mesure, "", p.Pas)
		courbes, _, err := c.lecteur.Plage(ctx, expr, debut, fin, p.Pas)
		if err != nil { // chaque courbe se demandera seule, et dira pourquoi
			continue
		}
		for _, cb := range courbes {
			b := par[cb.Etiquettes.Get("instance")+"\x00"+cb.Etiquettes.Get("job")]
			if b == nil || b.famille() != f {
				continue
			}
			if v := pointsBase(grille, cb, 0); v != nil {
				if x, err := json.Marshal(jsonBase(q.T(titre), unite, grille, v, b.limite(mesure))); err == nil {
					b.Courbe.JSON = string(x)
				}
			}
		}
	}
}

// donneesCourbeBase : GET /data/databases, la courbe d'une base en JSON.
// « de » et « a » : cette partie seulement, avec plus de points ;
// comparer=1 : la semaine d'avant en plus.
func (c *Console) donneesCourbeBase(q *req) {
	v, ctx := q.r.URL.Query(), q.r.Context()
	mesure, p, _, _ := choixBases(v)
	fin := q.t.Truncate(p.Pas)
	debut := fin.Add(-p.Duree)
	d, f, pas, zoom := zoomTW(v, p, debut, fin)
	etq := fmt.Sprintf(`instance="%s",job="%s"`, echapperPromQL(v.Get("machine")), echapperPromQL(v.Get("job")))
	titre, unite, expr := mesureBase(v.Get("moteur"), mesure, etq, pas)
	if v.Get("machine") == "" || expr == "" {
		q.w.WriteHeader(http.StatusNotFound)
		ecrireCourbe(q, jsonCourbe{Erreur: "courbe inconnue"})
		return
	}
	if c.lecteur == nil {
		ecrireCourbe(q, jsonCourbe{Erreur: "métriques indisponibles"})
		return
	}
	lire := func(decalage time.Duration) ([]alertes.Courbe, error) {
		l, _, err := c.lecteur.Plage(ctx, expr, d.Add(-decalage), f.Add(-decalage), pas)
		return l, err
	}
	cs, err := lire(0)
	if err != nil {
		ecrireCourbe(q, jsonCourbe{Erreur: err.Error()})
		return
	}
	grille := grilleTW(d, f, pas)
	var points []*float64
	if len(cs) == 1 && (!zoom || couvreTW(cs, grille)) {
		points = pointsBase(grille, cs[0], 0)
	}
	if points == nil {
		ecrireCourbe(q, jsonCourbe{Unite: unite, Vide: q.T("Aucun relevé de cette base sur la période.")})
		return
	}
	var limite float64
	if x := exprLimite(v.Get("moteur"), mesure, etq); x != "" {
		if l, err := c.instant(ctx, x, q.t); err == nil && len(l) == 1 {
			limite = l[0].Valeur
		}
	}
	j := jsonBase(q.T(titre), unite, grille, points, limite)
	if v.Get("comparer") == "1" && p.Duree <= semaine {
		if avant, err := lire(semaine); err == nil && len(avant) == 1 {
			j.Precedent = pointsBase(grille, avant[0], semaine)
		}
	}
	ecrireCourbe(q, j)
}
