// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"slices"
	"strings"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
)

// Graphiques vides expliqués (SPEC § 284) : « Aucune donnée » ne disait pas
// si la machine est éteinte, si la période est trop courte, si la machine
// n'a pas ce matériel, ou si tout va bien.

// originesMesures : ce qu'il faut pour qu'une mesure existe, par début de nom.
var originesMesures = []struct{ debut, texte string }{
	{"node_hwmon_", "Une machine virtuelle ou un conteneur n'a pas de capteurs."},
	{"node_thermal_", "Une machine virtuelle ou un conteneur n'a pas de capteurs."},
	{"smartctl_", "Il faut un vrai disque (pas celui d'une machine virtuelle) et l'assistant root de l'agent."},
	{"node_docker_", "Il faut Docker sur la machine, et son relevé dans l'agent."},
	{"node_zfs_", "Il faut un pool ZFS sur la machine."},
	{"node_pressure_", "Il faut un noyau Linux qui mesure la pression (PSI)."},
	{"mirador_pve_", "Vient seulement d'un nœud Proxmox VE."},
	{"unpoller_", "Relevé par un collecteur, sur un contrôleur UniFi."},
	{"ssl_cert", "Il faut au moins un certificat suivi."},
	{"mirador_logs_recues_total", "Il faut l'envoi des logs dans l'agent."},
}

// expliquerVide : pourquoi ces requêtes ne donnent rien sur [debut, t], en
// une ou deux phrases dans la langue l ; vide si on ne sait pas dire. arrive :
// les mesures sont bien là, c'est la condition qui ne trouve rien.
func (c *Console) expliquerVide(ctx context.Context, l i18n.Langue, rs []Requete, vals map[string]string, d time.Duration, debut, t time.Time) (raison string, arrive bool) {
	if c.lecteur == nil || len(rs) == 0 {
		return "", false
	}
	// La première requête suffit : celles d'un même graphique vont ensemble.
	v := c.lecteur.PourquoiVide(ctx, substituer(rs[0].Expr, vals, pasPour(d), d), debut, t)
	if v.Cause == alertes.VideInconnu {
		return "", false
	}
	// Une machine hors du périmètre du compte n'est jamais nommée.
	if !perimetreDe(ctx).voit(v.Machine) {
		v.Machine = ""
	}
	// Machine muette depuis avant la période : c'est la vraie raison, même si
	// une vieille valeur est encore lisible (« rien à signaler » serait faux).
	if v.Machine != "" {
		if vu := c.vuLe(ctx, v.Machine); vu > 0 && time.Unix(vu, 0).Before(debut) {
			return i18n.Tf(l, "%s ne répond plus depuis le %s.", v.Machine, dateMsFR(vu*1000)), false
		}
	}
	if v.Cause == alertes.VideFiltre {
		return i18n.T(l, "Les mesures arrivent, mais aucune ne remplit la condition."), true
	}
	if v.Cause == alertes.VideAncien {
		s := i18n.Tf(l, "Dernière mesure reçue le %s.", dateMsFR(v.Derniere.UnixMilli()))
		if p := periodeQuiCouvre(t.Sub(v.Derniere)); p != "" && t.Sub(debut) > delaiMuette {
			s += " " + i18n.Tf(l, "Elle se voit sur %s.", i18n.Valeur(l, dureeFr(p)))
		}
		return s, false
	}
	var s string
	switch {
	case v.Cause == alertes.VideJamais:
		s = i18n.T(l, "Aucune machine n'envoie cette mesure.")
	case v.Machine != "":
		s = i18n.Tf(l, "%s n'envoie pas cette mesure, d'autres machines oui.", v.Machine)
	default:
		s = i18n.T(l, "Mesure reçue, mais pas avec ce filtre.")
	}
	if o := origineMesure(v); o != "" {
		return s + " " + i18n.T(l, o), false
	}
	if desc := descriptionMetriqueL(l, v.Mesure); desc != "" {
		s += " " + i18n.Tf(l, "Mesure attendue : %s.", desc)
	}
	return s, false
}

func origineMesure(v alertes.Vide) string {
	if v.SNMP {
		return "Relevé par un collecteur, en SNMP."
	}
	for _, o := range originesMesures {
		if strings.HasPrefix(v.Mesure, o.debut) {
			return o.texte
		}
	}
	return ""
}

// periodeQuiCouvre : la plus courte période proposée qui remonte à age.
func periodeQuiCouvre(age time.Duration) string {
	for _, p := range periodesProposees {
		if d, err := lirePeriode(p); err == nil && d >= age {
			return p
		}
	}
	return ""
}

// vuLe : dernière donnée reçue d'une machine (s Unix), 0 si inconnue.
func (c *Console) vuLe(ctx context.Context, nom string) int64 {
	var vu int64
	if err := c.db.QueryRowContext(ctx, `SELECT COALESCE(vu_le, 0) FROM machines WHERE nom = ?`, nom).Scan(&vu); err != nil {
		return 0
	}
	return vu
}

// expliquerCourbe : pose la raison d'une courbe sans aucun point.
func (c *Console) expliquerCourbe(ctx context.Context, l i18n.Langue, j *jsonCourbe, rs []Requete, vals map[string]string, d time.Duration, t time.Time) {
	if j.Erreur != "" {
		return
	}
	for _, s := range j.Series {
		if slices.ContainsFunc(s.V, func(v *float64) bool { return v != nil }) {
			return
		}
	}
	// Séries sans aucune valeur (0/0) : un cadre vide sans un mot avant.
	j.Series = nil
	j.Vide, _ = c.expliquerVide(ctx, l, rs, vals, d, t.Add(-d), t)
}

// expliquerPanneaux : raison des chiffres, barres et tableaux vides d'une
// page (les courbes disent la leur dans leur JSON).
func (c *Console) expliquerPanneaux(ctx context.Context, l i18n.Langue, rs []vueRangee, vals map[string]string, d time.Duration, t time.Time) {
	for ri := range rs {
		for pi := range rs[ri].Panneaux {
			p := &rs[ri].Panneaux[pi] // #nosec G602 -- ri et pi viennent des range juste au-dessus
			if p.Erreur == "" && p.Courbe == "" && len(p.Chiffres)+len(p.Barres)+len(p.Lignes) == 0 {
				raison, arrive := c.expliquerVide(ctx, l, p.P.Requetes, vals, d, t.Add(-delaiMuette), t)
				// « Unités en échec » vide, et la mesure arrive : tout va bien.
				if p.RienASignaler = arrive && p.P.VideOk; !p.RienASignaler {
					p.Vide = raison
				}
			}
		}
	}
}
