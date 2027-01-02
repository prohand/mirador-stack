// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"maps"
	"math"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/changements"
)

// Annotations des courbes d'une machine (SPEC § 31) : alertes de la période
// (bandes de couleur) et événements (redémarrage, nouvelle version de
// l'agent, changements faits dans l'interface pour cette machine).

// bandeAlerte : une alerte sur la période (secondes Unix).
type bandeAlerte struct {
	Debut   int64  `json:"debut"`
	Fin     int64  `json:"fin"`
	Nom     string `json:"nom"`
	Gravite string `json:"gravite"`
}

// evenementCourbe : un événement ponctuel.
type evenementCourbe struct {
	T   int64  `json:"t"`
	Nom string `json:"nom"`
	// ev : événement du journal d'origine (vide sinon), pour réécrire Nom
	// dans une autre langue (SPEC § 159).
	ev *evenement
}

// annotationsCourbe : jointes aux données d'une courbe d'une seule machine.
type annotationsCourbe struct {
	Alertes    []bandeAlerte     `json:"alertes,omitempty"`
	Evenements []evenementCourbe `json:"evenements,omitempty"`
	// Derniere : heure de la dernière donnée reçue de la machine (secondes
	// Unix, 0 = inconnue), pour la pastille « il y a 25 s ».
	Derniere int64 `json:"derniere,omitempty"`
}

// cacheAnnotations : une machine, une période → annotations (30 s) ; toutes
// les courbes d'une page demandent les mêmes.
type cacheAnnotations struct {
	mu   sync.Mutex
	tout map[string]entreeAnnotations
}

type entreeAnnotations struct {
	a      *annotationsCourbe
	expire time.Time
}

const maxEvenements = 20

// annotationsMachineL : comme annotationsMachine, noms des événements
// dans la langue l (SPEC § 159 ; « Redémarrage » → « Reboot »). Le cache
// garde le français : la traduction est faite sur une copie. Les noms des
// alertes sont des noms de règles (jamais traduits).
func (c *Console) annotationsMachineL(ctx context.Context, instance string, debut, fin time.Time, l i18n.Langue) *annotationsCourbe {
	return traduireAnnotations(c.annotationsMachine(ctx, instance, debut, fin), l)
}

// traduireAnnotations : copie des annotations, noms des événements dans la
// langue l (le cache garde le français).
func traduireAnnotations(a *annotationsCourbe, l i18n.Langue) *annotationsCourbe {
	if a == nil || l == i18n.FR {
		return a
	}
	copie := *a
	copie.Evenements = make([]evenementCourbe, len(a.Evenements))
	for i, e := range a.Evenements {
		if e.ev != nil {
			e.Nom = e.ev.TexteL(l)
		} else if v, ok := strings.CutPrefix(e.Nom, "Agent "); ok {
			e.Nom = i18n.T(l, "Agent") + " " + v // « Agent 0.6.2 » : la version reste telle quelle
		} else {
			e.Nom = i18n.Message(l, e.Nom)
		}
		copie.Evenements[i] = e
	}
	return &copie
}

// annotationsMachine : alertes et événements d'une machine sur [debut, fin].
func (c *Console) annotationsMachine(ctx context.Context, instance string, debut, fin time.Time) *annotationsCourbe {
	if instance == "" || !reValeurVariable.MatchString(instance) {
		return nil
	}
	p := perimetreDe(ctx)
	debut = p.depuisVisible(instance, debut)
	cle := p.cle() + instance + "|" + strconv.FormatInt(debut.Unix()/60, 10) + "|" + strconv.FormatInt(fin.Unix()/60, 10)
	c.annot.mu.Lock()
	if e, ok := c.annot.tout[cle]; ok && fin.Before(e.expire) {
		c.annot.mu.Unlock()
		return e.a
	}
	c.annot.mu.Unlock()
	out := &annotationsCourbe{}
	// Alertes de la machine.
	if as, err := alertes.HistoriquePeriode(ctx, c.db, debut, fin, 2000); err == nil {
		noms := c.nomsDe(instance) // avec ses anciens noms, comme la courbe
		for _, a := range as {
			if !slices.Contains(noms, a.Machine()) || !p.voitAlerte(&a) {
				continue
			}
			f := a.Fin
			if f.IsZero() || f.After(fin) {
				f = fin
			}
			out.Alertes = append(out.Alertes, bandeAlerte{Debut: a.ActiveLe.Unix(), Fin: f.Unix(), Nom: a.Regle, Gravite: a.Gravite})
		}
	}
	if c.lecteur != nil {
		i := `instance="` + instance + `"`
		pas := pasPour(fin.Sub(debut))
		// Dernière donnée : le relevé d'information de l'agent part à chaque envoi.
		if ech, err := c.lecteur.Instant(ctx, `max(timestamp(mirador_agent_info{`+i+`}))`, fin); err == nil && len(ech) == 1 && !math.IsNaN(ech[0].Valeur) {
			out.Derniere = int64(ech[0].Valeur)
		}
		// Redémarrages : heures de démarrage relevées qui tombent dans la période.
		if cs, _, err := c.lecteur.Plage(ctx, `max(node_boot_time_seconds{`+i+`})`, debut, fin, pas); err == nil {
			vus := map[int64]bool{}
			for _, cb := range cs {
				for _, v := range cb.V {
					t := int64(math.Round(v))
					if !math.IsNaN(v) && t >= debut.Unix() && t <= fin.Unix() && !vus[t/60] {
						vus[t/60] = true
						out.Evenements = append(out.Evenements, evenementCourbe{T: t, Nom: "Redémarrage"})
					}
				}
			}
		}
		// Nouvelle version de l'agent : première apparition dans la période.
		if cs, _, err := c.lecteur.Plage(ctx, `max by (version) (mirador_agent_info{`+i+`})`, debut, fin, pas); err == nil && len(cs) > 1 {
			for _, cb := range cs {
				for k, v := range cb.V {
					if !math.IsNaN(v) {
						if t := cb.T[k] / 1000; t > debut.Add(pas).Unix() {
							out.Evenements = append(out.Evenements, evenementCourbe{T: t, Nom: "Agent " + cb.Etiquettes.Get("version")})
						}
						break
					}
				}
			}
		}
	}
	// Réglages faits pour la machine, changements repérés (paquets, noyau,
	// conteneurs ; redémarrages et agent sont lus ci-dessus) et maintenances :
	// lus dans le journal d'événements (SPEC § 53).
	for _, e := range c.journalEvenements(ctx, filtreEvenements{Debut: debut, Fin: fin, Machine: instance, SansAuto: true, Max: 4 * maxEvenements,
		Types: map[string]bool{evReglage: true, evChangement: true, evMaintenance: true, evCarnet: true}}) {
		if e.Type == evChangement && (strings.HasPrefix(e.Texte, "Redémarrage") || strings.HasPrefix(e.Texte, "Agent")) {
			continue
		}
		e := e
		out.Evenements = append(out.Evenements, evenementCourbe{T: e.Le.Unix(), Nom: e.Texte, ev: &e})
	}
	sort.Slice(out.Evenements, func(a, b int) bool { return out.Evenements[a].T < out.Evenements[b].T })
	if len(out.Evenements) > maxEvenements {
		out.Evenements = out.Evenements[len(out.Evenements)-maxEvenements:]
	}
	if ctx.Err() != nil { // page quittée : résultat incomplet, pas gardé (SPEC § 317)
		return out
	}
	c.annot.mu.Lock()
	if c.annot.tout == nil || len(c.annot.tout) > 500 {
		c.annot.tout = map[string]entreeAnnotations{}
	}
	c.annot.tout[cle] = entreeAnnotations{a: out, expire: fin.Add(30 * time.Second)}
	c.annot.mu.Unlock()
	return out
}

// Repères des courbes de plusieurs machines (SPEC § 188) : les changements
// repérés (paquets, noyau, conteneurs, redémarrages, agent) des machines
// présentes dans la courbe, « web1 — 14 paquets mis à jour ». Une requête
// sur la table changements (index sur le), limitée aux machines de la
// courbe (50 au plus, seriesParCourbeMax) ; gardée 30 s comme les autres.
// Pas les bandes d'alerte : sur 20 machines, elles couvriraient la courbe.
const maxMachinesParc = seriesParCourbeMax

func (c *Console) annotationsParc(ctx context.Context, instances []string, debut, fin time.Time) *annotationsCourbe {
	var garder []string
	for _, m := range instances {
		if m != "" && reValeurVariable.MatchString(m) && perimetreDe(ctx).voit(m) {
			garder = append(garder, m)
		}
	}
	if len(garder) == 0 || len(garder) > maxMachinesParc {
		return nil
	}
	sort.Strings(garder)
	h := fnv.New64a()
	for _, m := range garder {
		_, _ = h.Write([]byte(m + "\n"))
	}
	cle := "parc|" + strconv.FormatUint(h.Sum64(), 36) + "|" + strconv.FormatInt(debut.Unix()/60, 10) + "|" + strconv.FormatInt(fin.Unix()/60, 10)
	c.annot.mu.Lock()
	if e, ok := c.annot.tout[cle]; ok && fin.Before(e.expire) {
		c.annot.mu.Unlock()
		return e.a
	}
	c.annot.mu.Unlock()
	out := &annotationsCourbe{}
	args := []any{debut.Unix(), fin.Unix()}
	for _, m := range garder {
		args = append(args, m)
	}
	args = append(args, maxEvenements)
	// #nosec G202 -- seulement des « ? » ajoutés ; valeurs passées en paramètres
	rows, err := c.db.QueryContext(ctx, `SELECT machine, le, type, detail FROM changements WHERE le BETWEEN ? AND ? AND machine IN (?`+
		strings.Repeat(",?", len(garder)-1)+`) ORDER BY le DESC LIMIT ?`, args...)
	if err != nil {
		return nil
	}
	for rows.Next() {
		var x changements.Changement
		var le int64
		if rows.Scan(&x.Machine, &le, &x.Type, &x.Detail) != nil {
			continue
		}
		x.Le = time.Unix(le, 0)
		e := evenement{Le: x.Le, Type: evChangement, Objet: x.Machine, Machine: x.Machine}.avecTexte(
			nouveauTexteEv("%s — %s : %s", donnee(x.Machine), texteMirador(changements.Titre(x.Type)), texteMirador(x.Resume())))
		out.Evenements = append(out.Evenements, evenementCourbe{T: le, Nom: e.Texte, ev: &e})
	}
	c.lectureIncomplete(rows.Err(), "annotationsParc")
	_ = rows.Close()
	sort.Slice(out.Evenements, func(a, b int) bool { return out.Evenements[a].T < out.Evenements[b].T })
	if len(out.Evenements) == 0 {
		out = nil // rien à montrer : pas de bloc « annotations » vide
	}
	if ctx.Err() != nil { // page quittée : résultat incomplet, pas gardé (SPEC § 317)
		return out
	}
	c.annot.mu.Lock()
	if c.annot.tout == nil || len(c.annot.tout) > 500 {
		c.annot.tout = map[string]entreeAnnotations{}
	}
	c.annot.tout[cle] = entreeAnnotations{a: out, expire: fin.Add(30 * time.Second)}
	c.annot.mu.Unlock()
	return out
}

// Prévision des disques (SPEC § 31) : jours avant d'être plein, d'après la
// pente de la place libre sur 7 jours ; seulement si moins de 30 jours.
// Pente sur 7 jours moins 1 heure (167 h) : la lecture reste dans la base
// brute (gardée 7 jours par défaut). La place libre actuelle est lue à part
// (base brute). Grand parc (SPEC § 141) : une requête rend au plus 2 000
// séries ; au-delà (~500 machines), la prévision tombait en erreur sans
// bruit. Le parc est découpé en paquets d'au plus seriesParPaquet disques.
// Résultat (échec compris) gardé 10 minutes.
const (
	exprLibreDisque = `node_filesystem_avail_bytes{%s}`
	exprPenteDisque = `-deriv(node_filesystem_avail_bytes{%s}[167h]) > 0` // octets perdus par seconde
	// exprHistoriqueDisque : disque déjà suivi il y a 3 jours (une mesure
	// entre 3 et 4 jours en arrière suffit : machine éteinte quelques heures,
	// prévision gardée). Retour du 09/12 : « music : plein dans 2 j » avec
	// 59 Go libres sur /opt/music, juste après une grosse copie sur un disque
	// suivi depuis moins d'un jour : la pente « 7 jours » et celle du dernier
	// jour lisaient les mêmes points et la copie passait pour une tendance.
	// Requête à part (et pas « and ») : un « and » lit deux fois les séries
	// et dépasse la limite de 2 000 d'un paquet de 1 500 disques.
	exprHistoriqueDisque = `last_over_time(node_filesystem_avail_bytes{%s}[24h] offset 72h)`
	// Pente du dernier jour (retour du 26/11) : sup « plein dans 15 j » le
	// lendemain de 2,4 Go libérés (journal réduit), à cause d'une hausse
	// ponctuelle dans la semaine. Le disque doit perdre de la place sur 7 j
	// ET sur le dernier jour ; on retient la pente la plus lente.
	exprPenteDisqueJour = `-deriv(node_filesystem_avail_bytes{%s}[24h]) > 0`
	// exprDisquesParMachine : nombre de disques de chaque machine (découpage).
	exprDisquesParMachine = `count by (instance) (node_filesystem_avail_bytes{%s})`
	seriesParPaquet       = 1500 // < 2 000 séries rendues au plus par requête
)

// filtreDisques : systèmes de fichiers réels (comme les barres d'occupation).
const filtreDisques = `instance=~"$instance", fstype!~"tmpfs|overlay|squashfs|ramfs|nsfs|fuse.lxcfs"`

const joursPrevision = 30

// pleinDans : « plein dans 18 j » (vide au-delà de 30 jours ou sans pente).
func pleinDans(jours float64) string {
	return pleinDansL(i18n.FR, jours)
}

// pleinDansL : pleinDans dans la langue l (« full in 18 d »).
func pleinDansL(l i18n.Langue, jours float64) string {
	switch {
	case math.IsNaN(jours) || math.IsInf(jours, 0) || jours < 0 || jours >= joursPrevision:
		return ""
	case jours < 1:
		return i18n.T(l, "plein dans moins d'un jour")
	}
	return i18n.Tf(l, "plein dans %.0f j", jours)
}

// previsionsDisques : instance|point de montage → jours, pour le filtre donné.
func (c *Console) previsionsDisques(ctx context.Context, filtre string, t time.Time) map[string]float64 {
	// Cache par périmètre (compte limité, SPEC § 176) : calcul filtré.
	cle := perimetreDe(ctx).cle() + filtre
	c.prevDisques.mu.Lock()
	e, ok := c.prevDisques.tout[cle]
	c.prevDisques.mu.Unlock()
	switch {
	case ok && t.Before(e.expire):
		return e.v
	case ok && t.Before(e.expire.Add(ancienPrevision)): // gros parc : une seconde de calcul (SPEC § 618)
		c.refaireDerriere(ctx, "disques "+cle, func(ctx context.Context) { c.calculerPrevisionsDisques(ctx, cle, filtre, t) })
		return e.v
	}
	return c.calculerPrevisionsDisques(ctx, cle, filtre, t)
}

// ancienPrevision : une prévision périmée depuis moins longtemps est encore
// montrée pendant que la nouvelle se calcule.
const ancienPrevision = 3 * time.Hour

func (c *Console) calculerPrevisionsDisques(ctx context.Context, cle, filtre string, t time.Time) map[string]float64 {
	out := map[string]float64{}
	parMachine, err := c.instantParc(ctx, fmt.Sprintf(exprDisquesParMachine, filtre), t)
	for _, f := range paquetsDisques(parMachine, err) {
		err = errors.Join(err, c.previsionsPaquet(ctx, filtre+f, t, out))
	}
	err = errors.Join(err, c.sansCachesS3(ctx, t, out))
	if lecturePassagere(ctx, err) {
		return out // incomplet : pas gardé pour les autres (SPEC § 317)
	}
	c.prevDisques.mu.Lock()
	if c.prevDisques.tout == nil || len(c.prevDisques.tout) > 100 {
		c.prevDisques.tout = map[string]entreePrevision{}
	}
	c.prevDisques.tout[cle] = entreePrevision{v: out, expire: t.Add(10 * time.Minute)}
	c.prevDisques.mu.Unlock()
	return out
}

// sansCachesS3 : retire les prévisions des disques qui ne servent que de cache
// à un datastore PBS sur S3 (SPEC § 458). PBS remplit ce cache puis le vide
// lui-même : « pbs : disque plein dans 28 j » (retour du 27/12) était faux.
// L'agent ne donne pas le chemin du datastore : son disque est celui de la même
// machine qui a exactement la même taille (même calcul des deux côtés) ; s'il y
// en a plusieurs, celui dont la place libre est la plus proche. « / » garde sa
// prévision : il ne sert pas qu'au cache.
func (c *Console) sansCachesS3(ctx context.Context, t time.Time, out map[string]float64) error {
	if len(out) == 0 {
		return nil
	}
	s3, err := c.instantParc(ctx, `mirador_pbs_datastore_s3 == 1`, t)
	if err != nil || len(s3) == 0 {
		return err
	}
	noms := map[string]bool{} // machines avec un datastore sur S3
	for _, e := range s3 {
		noms[regexp.QuoteMeta(e.Etiquettes.Get("instance"))] = true
	}
	filtre := `instance=~` + strconv.Quote(strings.Join(slices.Sorted(maps.Keys(noms)), "|"))
	lire := func(expr, etiquette string) map[string]float64 {
		m := map[string]float64{}
		ech, e := c.instantParc(ctx, expr, t)
		err = errors.Join(err, e)
		for _, x := range ech {
			m[x.Etiquettes.Get("instance")+"|"+x.Etiquettes.Get(etiquette)] = x.Valeur
		}
		return m
	}
	totalDS := lire(`mirador_pbs_datastore_octets{type="total", `+filtre+`}`, "datastore")
	libreDS := lire(`mirador_pbs_datastore_octets{type="libre", `+filtre+`}`, "datastore")
	taille := lire(`node_filesystem_size_bytes{`+filtre+`}`, "mountpoint")
	libre := lire(`node_filesystem_avail_bytes{`+filtre+`}`, "mountpoint")
	for _, e := range s3 {
		inst := e.Etiquettes.Get("instance")
		ds := inst + "|" + e.Etiquettes.Get("datastore")
		cache, ecart := "", math.Inf(1)
		for k, v := range taille {
			if strings.HasPrefix(k, inst+"|") && v > 0 && v == totalDS[ds] {
				if d := math.Abs(libre[k] - libreDS[ds]); d < ecart {
					cache, ecart = k, d
				}
			}
		}
		if cache != "" && cache != inst+"|/" {
			delete(out, cache)
			delete(out, cache+prevInodes.suffixe)
		}
	}
	return err
}

type cachePrevisions struct {
	mu   sync.Mutex
	tout map[string]entreePrevision
}

type entreePrevision struct {
	v      map[string]float64
	expire time.Time
}

// pleinDansMachine : prévision la plus courte par machine (vue d'ensemble).
func pleinDansMachine(prev map[string]float64) map[string]disquePresse {
	out := map[string]disquePresse{}
	for k, j := range prev {
		d := disquePresse{jours: j}
		inst := k
		if i := strings.LastIndexByte(k, '|'); i >= 0 {
			inst, d.ou = k[:i], k[i+1:]
		}
		if v, ok := out[inst]; !ok || j < v.jours || j == v.jours && d.ou < v.ou {
			out[inst] = d
		}
	}
	return out
}

// disquePresse : le disque d'une machine qui sera plein le premier.
type disquePresse struct {
	jours float64
	ou    string // « /var », « /var (inodes) », « Volume 1 (RAID) »
}

// PleinTexte : « /mnt/data plein dans 12 j », dans la langue de l'utilisateur.
func (l *ligneParc) PleinTexte(lg i18n.Langue) string {
	return strings.TrimSpace(l.PleinOu + " " + i18n.Message(lg, l.PleinDans))
}

// paquetsDisques : filtres en plus (« , instance=~"a|b" ») qui découpent le
// parc en paquets d'au plus seriesParPaquet disques ; un seul filtre vide
// si le parc tient en une requête (ou si le décompte a échoué).
func paquetsDisques(parMachine []alertes.Echantillon, err error) []string {
	total := 0
	for _, e := range parMachine {
		total += int(e.Valeur)
	}
	if err != nil || total <= seriesParPaquet {
		return []string{""}
	}
	sort.Slice(parMachine, func(i, j int) bool {
		return parMachine[i].Etiquettes.Get("instance") < parMachine[j].Etiquettes.Get("instance")
	})
	var out []string
	var noms []string
	n := 0
	fermer := func() {
		if len(noms) > 0 {
			out = append(out, `, instance=~`+strconv.Quote(strings.Join(noms, "|")))
			noms, n = nil, 0
		}
	}
	for _, e := range parMachine {
		k := int(e.Valeur)
		if n+k > seriesParPaquet {
			fermer()
		}
		noms = append(noms, regexp.QuoteMeta(e.Etiquettes.Get("instance")))
		n += k
	}
	fermer()
	return out
}

// previsionsPaquet : prévisions d'un paquet de machines, ajoutées à out.
// sourcePrevision : métrique de place libre et étiquette qui nomme l'objet
// (demande du 27/11 : inodes et volumes RAID du NAS, en plus des disques).
type sourcePrevision struct{ metrique, etiquette, suffixe string }

var (
	prevDisque = sourcePrevision{"node_filesystem_avail_bytes", "mountpoint", ""}
	prevInodes = sourcePrevision{"node_filesystem_files_free", "mountpoint", " (inodes)"}
	prevRAID   = sourcePrevision{"raidFreeSize", "raidName", " (RAID)"}
)

func (c *Console) previsionsPaquet(ctx context.Context, filtre string, t time.Time, out map[string]float64) error {
	return errors.Join(c.previsionsSource(ctx, prevDisque, filtre, t, out),
		c.previsionsSource(ctx, prevInodes, filtre, t, out))
}

// previsionsSource : jours avant « plein » pour une source ; clé
// « instance|objet » (+ suffixe : « /var (inodes) »).
func (c *Console) previsionsSource(ctx context.Context, src sourcePrevision, filtre string, t time.Time, out map[string]float64) error {
	cle := func(e alertes.Echantillon) string {
		return e.Etiquettes.Get("instance") + "|" + e.Etiquettes.Get(src.etiquette) + src.suffixe
	}
	expr := func(modele string) string {
		return strings.ReplaceAll(fmt.Sprintf(modele, filtre), "node_filesystem_avail_bytes", src.metrique)
	}
	pentes, err := c.instantParc(ctx, expr(exprPenteDisque), t)
	if err != nil {
		return err
	}
	jour, err := c.instantParc(ctx, expr(exprPenteDisqueJour), t)
	if err != nil {
		return err
	}
	penteJour := map[string]float64{}
	for _, e := range jour {
		penteJour[cle(e)] = e.Valeur
	}
	anciens, err := c.instantParc(ctx, expr(exprHistoriqueDisque), t)
	if err != nil {
		return err
	}
	suiviDepuis3j := map[string]bool{}
	for _, e := range anciens {
		suiviDepuis3j[cle(e)] = true
	}
	libres, err := c.instantParc(ctx, expr(exprLibreDisque), t)
	if err != nil {
		return err
	}
	libre := map[string]float64{}
	for _, e := range libres {
		libre[cle(e)] = e.Valeur
	}
	for _, e := range pentes {
		pj, perdJour := penteJour[cle(e)]
		if l, ok := libre[cle(e)]; ok && e.Valeur > 0 && perdJour && pj > 0 && suiviDepuis3j[cle(e)] {
			out[cle(e)] = l / min(e.Valeur, pj) / 86400
		}
	}
	return nil
}

// previsionsRAID : volumes RAID des NAS relevés en SNMP (Synology), gardé
// 10 minutes comme les disques.
func (c *Console) previsionsRAID(ctx context.Context, t time.Time) map[string]float64 {
	cle := perimetreDe(ctx).cle() + "raid" // par périmètre (SPEC § 176)
	c.prevDisques.mu.Lock()
	if e, ok := c.prevDisques.tout[cle]; ok && t.Before(e.expire) {
		c.prevDisques.mu.Unlock()
		return e.v
	}
	c.prevDisques.mu.Unlock()
	out := map[string]float64{}
	if err := c.previsionsSource(ctx, prevRAID, `job="snmp"`, t, out); lecturePassagere(ctx, err) {
		return out
	}
	c.prevDisques.mu.Lock()
	if c.prevDisques.tout == nil || len(c.prevDisques.tout) > 100 {
		c.prevDisques.tout = map[string]entreePrevision{}
	}
	c.prevDisques.tout[cle] = entreePrevision{v: out, expire: t.Add(10 * time.Minute)}
	c.prevDisques.mu.Unlock()
	return out
}

// fusionPrevisions : réunit deux tables de prévisions.
func fusionPrevisions(a, b map[string]float64) map[string]float64 {
	out := make(map[string]float64, len(a)+len(b))
	for k, v := range a {
		out[k] = v
	}
	for k, v := range b {
		out[k] = v
	}
	return out
}
