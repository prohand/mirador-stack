// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"cmp"
	"context"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
)

// Page « Disques » (SPEC § 491) : tous les disques du parc, les plus fatigués
// d'abord. Rien de neuf n'est mesuré : SMART vient des agents (relu toutes
// les 30 min), l'état des disques des NAS Synology du relevé SNMP.

const (
	cheminDisques      = "/disks"
	fenetreDisques     = "2h"
	gardeDisques       = "7d" // disque en veille : dernières valeurs connues
	gardeDisquesDuree  = 7 * unJour
	tempDisqueMax      = 55 // °C, comme l'alerte fournie
	reserveDisqueBasse = 20 // %
	reserveDisqueFinie = 10
)

// Attributs SMART envoyés par l'agent.
const (
	smartRealloues  = "Reallocated_Sector_Ct"
	smartAttente    = "Current_Pending_Sector"
	smartIllisibles = "Offline_Uncorrectable"
	smartNonCorrige = "Reported_Uncorrect"
	smartCable      = "UDMA_CRC_Error_Count"
)

// raisonDisque : pourquoi un disque est signalé. Un code et un nombre : le
// rapport du mois les garde et les écrit dans la langue du lecteur.
type raisonDisque struct {
	Code string `json:"code"`
	N    int    `json:"n,omitempty"`
}

func (r raisonDisque) texte(l i18n.Langue) string {
	switch r.Code {
	case "smart":
		return i18n.T(l, "SMART annonce une panne")
	case "nas-panne":
		return i18n.T(l, "le NAS le dit en panne")
	case "nas-critique":
		return i18n.T(l, "le NAS le dit critique")
	case "nas-avertit":
		return i18n.T(l, "le NAS avertit")
	case "attente":
		return i18n.Tf(l, "%d %s en attente", r.N, accorderL(l, r.N, "secteur(s)"))
	case "erreurs":
		return i18n.Tf(l, "%d %s", r.N, accorderL(l, r.N, "erreur(s) non corrigée(s)"))
	case "realloues-hausse":
		return i18n.Tf(l, "+%d %s en 28 jours", r.N, accorderL(l, r.N, "secteur(s) remplacé(s)"))
	case "realloues":
		return i18n.Tf(l, "%d %s, sans hausse", r.N, accorderL(l, r.N, "secteur(s) remplacé(s)"))
	case "reserve":
		return i18n.Tf(l, "réserve à %d %%", r.N)
	case "vie":
		return i18n.Tf(l, "durée de vie restante : %d %%", r.N)
	case "chaud":
		return i18n.Tf(l, "chaud : %d °C", r.N)
	case "cable":
		return i18n.Tf(l, "+%d %s de câble en 28 jours", r.N, accorderL(l, r.N, "erreur(s)"))
	}
	return ""
}

// disqueParc : un disque. -1 : valeur inconnue.
type disqueParc struct {
	Machine, Nom, Modele string
	NAS                  bool
	// Etat : erreur (en panne), attention (à remplacer), info (à surveiller),
	// ok.
	Etat     string
	Raisons  []raisonDisque
	Textes   []string // raisons, dans la langue de la page
	Temp     float64
	Secondes float64 // en marche
	Reserve  float64 // réserve d'un SSD NVMe, ou vie restante (NAS), en %
	Defauts  float64 // secteurs remplacés, ou défectueux (NAS)
	Attente  float64
	Erreurs  float64

	// Dort : rien lu depuis deux heures (en veille, machine éteinte, disque
	// retiré) ; ses dernières valeurs connues restent montrées une semaine.
	Dort bool

	santeKO, nasPanne, nasCritique, nasAvertit bool
	hausse, cable, crc                         float64
}

func (d disqueParc) Ennui() bool { return d.Etat == "erreur" || d.Etat == "attention" }

// LibelleEtat : le mot de la pastille.
func (d disqueParc) LibelleEtat() string {
	return map[string]string{"erreur": "en panne", "attention": "à remplacer", "info": "à surveiller"}[d.Etat]
}

// Annees : temps de marche, en années (moins d'un an : en mois).
func (d disqueParc) Annees() float64 { return d.Secondes / (365.25 * 86400) }
func (d disqueParc) Mois() int       { return int(d.Secondes / (30.4 * 86400)) }

// Peripherique : pour les commandes ; vide si le nom sort de l'ordinaire.
func (d disqueParc) Peripherique() string {
	if d.NAS || d.Nom == "" || strings.Trim(strings.ToLower(d.Nom), "abcdefghijklmnopqrstuvwxyz0123456789") != "" {
		return ""
	}
	return "/dev/" + d.Nom
}

// juger : raisons et état, du plus grave au plus léger.
func (d *disqueParc) juger() {
	ajouter := func(etat, code string, n float64) {
		d.Raisons = append(d.Raisons, raisonDisque{code, int(math.Round(n))})
		if rangDisque(etat) < rangDisque(d.Etat) {
			d.Etat = etat
		}
	}
	d.Etat, d.Raisons = "ok", nil
	switch {
	case d.santeKO:
		ajouter("erreur", "smart", 0)
	case d.nasPanne:
		ajouter("erreur", "nas-panne", 0)
	case d.nasCritique:
		ajouter("erreur", "nas-critique", 0)
	case d.nasAvertit:
		ajouter("attention", "nas-avertit", 0)
	}
	if d.Attente > 0 {
		ajouter("attention", "attente", d.Attente)
	}
	if d.Erreurs > 0 {
		ajouter("attention", "erreurs", d.Erreurs)
	}
	switch {
	case d.hausse > 0:
		ajouter("attention", "realloues-hausse", d.hausse)
	case d.Defauts > 0:
		ajouter("info", "realloues", d.Defauts)
	}
	if d.Reserve >= 0 && d.Reserve < reserveDisqueBasse {
		code, etat := "reserve", "attention"
		if d.NAS {
			code = "vie"
		}
		if d.Reserve < reserveDisqueFinie && !d.NAS {
			etat = "erreur"
		}
		ajouter(etat, code, d.Reserve)
	}
	if d.cable > 0 {
		ajouter("info", "cable", d.cable)
	}
	if d.Temp > tempDisqueMax {
		ajouter("info", "chaud", d.Temp)
	}
}

func rangDisque(etat string) int {
	switch etat {
	case "erreur":
		return 0
	case "attention":
		return 1
	case "info":
		return 2
	}
	return 3
}

// lireDisques : état des disques à l'instant t. Cinq requêtes et une liste au
// plus ; les requêtes sont gardées 20 s par le cache de la console.
func (c *Console) lireDisques(ctx context.Context, t time.Time) []disqueParc {
	par := map[string]*disqueParc{}
	anciens := c.anciensNoms()
	// creer : la requête dit quels disques sont là ; sinon elle complète ceux
	// déjà vus (un disque retiré depuis ne revient pas par le passé).
	lire := func(expr, etiquette string, creer, nas bool, f func(d *disqueParc, e alertes.Echantillon)) {
		ech, _ := c.instantParc(ctx, expr, t) // lecture ratée : notée par instantParc
		for _, e := range ech {
			m, nom := e.Etiquettes.Get("instance"), e.Etiquettes.Get(etiquette)
			if m == "" || nom == "" || anciens[m] != "" || math.IsNaN(e.Valeur) || math.IsInf(e.Valeur, 0) {
				continue
			}
			cle := m + "\x00" + nom
			d := par[cle]
			if d == nil {
				if !creer {
					continue
				}
				d = &disqueParc{Machine: m, Nom: nom, NAS: nas, Temp: -1, Secondes: -1, Reserve: -1, Defauts: -1, Attente: -1, Erreurs: -1}
				par[cle] = d
			}
			f(d, e)
		}
	}
	// Attributs utiles seulement : un disque en donne une vingtaine. Le premier,
	// vide, garde les autres mesures, qui n'ont pas cette étiquette.
	const unParDisque = `smartctl_device_smart_status|smartctl_device_temperature|smartctl_device_power_on_seconds|smartctl_device_available_spare`
	const series = `__name__=~"` + unParDisque + `|smartctl_device_attribute", ` +
		`attribute_name=~"|` + smartRealloues + `|` + smartAttente + `|` + smartIllisibles + `|` + smartNonCorrige + `|` + smartCable + `"`
	smart := func(d *disqueParc, e alertes.Echantillon) {
		switch v := e.Valeur; e.Etiquettes.Get("__name__") {
		case "smartctl_device_smart_status":
			d.santeKO = v == 0
		case "smartctl_device_temperature":
			d.Temp = v
		case "smartctl_device_power_on_seconds":
			d.Secondes = v
		case "smartctl_device_available_spare":
			d.Reserve = v
		default:
			switch e.Etiquettes.Get("attribute_name") {
			case smartRealloues:
				d.Defauts = v
			case smartAttente:
				d.Attente = v
			case smartCable:
				d.crc = v
			case smartIllisibles, smartNonCorrige: // souvent les mêmes : le plus haut des deux
				d.Erreurs = max(d.Erreurs, v)
			}
		}
	}
	lire(`last_over_time({`+series+`}[`+fenetreDisques+`])`, "device", true, false, smart)
	// L'agent ne réveille pas un disque qui dort : plus aucune mesure. Ses
	// dernières valeurs sont cherchées pour lui seul : relire une semaine pour
	// tous les disques prenait des secondes sur un gros parc (SPEC § 618).
	// Liste sans les attributs : ils font les deux tiers des séries, et un
	// disque qui en donne donne aussi son état, sa température ou son âge (§ 625).
	if filtre := c.disquesEndormis(ctx, `__name__=~"`+unParDisque+`"`, par, t); filtre != "" {
		lus := maps.Clone(par)
		lire(`last_over_time({`+series+filtre+`}[`+gardeDisques+`])`, "device", true, false, func(d *disqueParc, e alertes.Echantillon) {
			if lus[d.Machine+"\x00"+d.Nom] != nil {
				return // réveillé : un autre disque du même nom dort ailleurs
			}
			smart(d, e)
			d.Dort, d.Temp = true, -1 // la température d'avant ne dit plus rien
		})
	}
	lire(`last_over_time({job="snmp", __name__=~"diskModel|diskStatus|diskHealthStatus|diskTemperature|diskBadSector|diskRemainLife"}[`+fenetreDisques+`])`,
		"diskID", true, true, func(d *disqueParc, e alertes.Echantillon) {
			switch v := e.Valeur; e.Etiquettes.Get("__name__") {
			case "diskModel":
				d.Modele = strings.TrimSpace(e.Etiquettes.Get("diskModel"))
			case "diskStatus":
				d.nasPanne = v >= 4
			case "diskHealthStatus":
				d.nasCritique, d.nasAvertit = v >= 3, v == 2
			case "diskTemperature":
				d.Temp = v
			case "diskBadSector":
				d.Defauts = v
			case "diskRemainLife":
				d.Reserve = v // -1 : pas un SSD
			}
		})
	if len(par) == 0 {
		return nil
	}
	// Hausse : valeur d'il y a 28 jours (moins que les 30 gardés par défaut,
	// sinon la valeur de départ serait déjà effacée). Disque plus récent, ou remplacé
	// depuis (valeur plus basse) : pas de hausse.
	// Un jour entier : un disque en veille à cette heure-là n'a rien donné.
	const avant = `[24h] offset 28d)`
	lire(`last_over_time(smartctl_device_attribute{attribute_name=~"`+smartRealloues+`|`+smartCable+`"}`+avant, "device", false, false, func(d *disqueParc, e alertes.Echantillon) {
		if e.Etiquettes.Get("attribute_name") == smartCable {
			d.cable = max(d.crc-e.Valeur, 0)
		} else {
			d.hausse = max(d.Defauts-e.Valeur, 0)
		}
	})
	lire(`last_over_time(diskBadSector{job="snmp"}`+avant, "diskID", false, true, func(d *disqueParc, e alertes.Echantillon) { d.hausse = max(d.Defauts-e.Valeur, 0) })

	l := make([]disqueParc, 0, len(par))
	for _, d := range par {
		d.juger()
		l = append(l, *d)
	}
	slices.SortFunc(l, func(a, b disqueParc) int {
		return cmp.Or(cmp.Compare(rangDisque(a.Etat), rangDisque(b.Etat)), comparerNaturel(a.Machine, b.Machine), comparerNaturel(a.Nom, b.Nom))
	})
	return l
}

// disquesEndormis : filtre des disques vus dans la semaine et absents de par ;
// vide s'il n'y en a pas.
func (c *Console) disquesEndormis(ctx context.Context, series string, par map[string]*disqueParc, t time.Time) string {
	if c.lecteur == nil {
		return ""
	}
	vus, err := c.lecteur.Series(ctx, `{`+series+`}`, t.Add(-gardeDisquesDuree), t)
	noterLecture(ctx, err)
	machines, noms := map[string]bool{}, map[string]bool{}
	for _, e := range vus {
		if m, d := e.Get("instance"), e.Get("device"); m != "" && d != "" && par[m+"\x00"+d] == nil {
			machines[regexp.QuoteMeta(m)], noms[regexp.QuoteMeta(d)] = true, true
		}
	}
	if len(noms) == 0 {
		return ""
	}
	liste := func(m map[string]bool) string { return strconv.Quote(strings.Join(slices.Sorted(maps.Keys(m)), "|")) }
	return `, instance=~` + liste(machines) + `, device=~` + liste(noms)
}

type vueDisques struct {
	Disques                    []disqueParc
	Panne, Remplacer, Regarder int
	Chaud                      *disqueParc // le plus chaud
	Vieux                      *disqueParc // le plus ancien
	NAS                        bool
	Incomplet                  bool
}

func (c *Console) pageDisques(q *req) {
	ctx, lectures := suivreLectures(q.r.Context())
	v := vueDisques{Disques: c.lireDisques(ctx, q.t)}
	for i := range v.Disques {
		d := &v.Disques[i]
		for _, r := range d.Raisons {
			d.Textes = append(d.Textes, r.texte(q.l))
		}
		switch d.Etat {
		case "erreur":
			v.Panne++
		case "attention":
			v.Remplacer++
		case "info":
			v.Regarder++
		}
		if d.Temp > 0 && (v.Chaud == nil || d.Temp > v.Chaud.Temp) {
			v.Chaud = d
		}
		if d.Secondes > 0 && (v.Vieux == nil || d.Secondes > v.Vieux.Secondes) {
			v.Vieux = d
		}
		v.NAS = v.NAS || d.NAS
	}
	v.Incomplet = lectures.ratee.Load()
	c.rendre(q, "disques", "Disques", "machines", v)
}
