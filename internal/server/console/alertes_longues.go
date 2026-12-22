// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"net/url"
	"sort"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
)

// Alertes ouvertes depuis longtemps (SPEC § 281) : une alerte qui dure des
// jours n'est plus lue, et elle cache la prochaine panne de la même règle.
// Rien n'est fermé tout seul : mirador la montre à part, avec les liens
// pour en finir (régler la règle, sortir la machine de la règle).

// joursAlerteLongue : même durée que les silences longs (SPEC § 224.16).
const joursAlerteLongue = 7

// Longue : vraie alerte (pas « en attente ») ouverte depuis 7 jours ou plus.
func (r resumeAlerte) Longue() bool { return r.Etat == "active" && r.Jours >= joursAlerteLongue }

// oubliee : longue, et rien ne la ramènera d'elle-même. Un silence, une
// maintenance ou une prise en charge avec une fin s'arrêtent seuls ; une
// prise en charge « jusqu'à la fin de l'alerte », non.
func (r resumeAlerte) oubliee() bool {
	return r.Longue() && r.Sourdine == "" && (!r.Acquittee || r.AcquitteeJusqua == "")
}

// joursOuverte : jours entiers depuis le début.
func joursOuverte(debut, t time.Time) int {
	if debut.IsZero() || t.Before(debut) {
		return 0
	}
	return int(t.Sub(debut).Hours() / 24)
}

// alerteLongue : une ligne du bloc, avec de quoi en finir.
type alerteLongue struct {
	resumeAlerte
	LienRegler, Regler string // modèle ou règle ; vides si la règle n'existe plus
	LienSauf           string // « Ne plus alerter pour cette machine »
}

// alertesOubliees : les plus anciennes d'abord.
func alertesOubliees(listes ...[]resumeAlerte) []resumeAlerte {
	var out []resumeAlerte
	for _, rs := range listes {
		for _, r := range rs {
			if r.oubliee() {
				out = append(out, r)
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Depuis < out[j].Depuis })
	return out
}

// alertesLongues : alertesOubliees et leurs liens de réglage. La base n'est
// lue que s'il y en a.
func (c *Console) alertesLongues(ctx context.Context, l i18n.Langue, listes ...[]resumeAlerte) []alerteLongue {
	rs := alertesOubliees(listes...)
	if len(rs) == 0 {
		return nil
	}
	regles := map[string]alertes.Regle{}
	if xs, err := alertes.ListerRegles(ctx, c.db); err == nil {
		for _, x := range xs {
			regles[x.Nom] = x
		}
	}
	machines := c.sitesMachines(ctx) // machines connues (visibles du compte)
	out := make([]alerteLongue, 0, len(rs))
	for _, r := range rs {
		a := alerteLongue{resumeAlerte: r}
		if rg, ok := regles[r.Regle]; ok {
			a.LienRegler, a.Regler = lienRegler(l, rg)
			if _, connue := machines[r.Machine]; connue {
				a.LienSauf = "/rules/except/" + url.PathEscape(rg.Nom) + "?ajouter=" + url.QueryEscape(r.Machine)
			}
		}
		out = append(out, a)
	}
	return out
}

// lienRegler : page où régler une règle (son modèle, ou elle-même) et le
// texte du lien (« Régler … »).
func lienRegler(l i18n.Langue, r alertes.Regle) (lien, quoi string) {
	if m, lien := modeleDeRegle(r); m != nil {
		return lien, i18n.Tf(l, "seuils du modèle « %s »", i18n.Message(l, m.Titre))
	}
	return "/rules/edit/" + url.PathEscape(r.Nom), i18n.T(l, "la règle")
}

// ligneResumeLongues : résumé de la semaine.
func (c *Console) ligneResumeLongues(l i18n.Langue) string {
	rs, _ := separerMasquees(c.alertesEnCours(""))
	var noms []string
	for _, r := range alertesOubliees(rs) {
		n := i18n.Message(l, libelleRegle(r.Regle))
		if r.Machine != "" {
			n = r.Machine + " · " + n
		}
		noms = append(noms, n+" "+i18n.Tf(l, "%d j", r.Jours))
	}
	return ligneRapport(l, "⏳ Alertes ouvertes depuis 7 jours ou plus :", noms)
}
