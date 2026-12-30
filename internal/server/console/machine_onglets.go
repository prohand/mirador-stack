// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"strconv"
	"strings"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
)

// Fiche machine simplifiée (demande du 21/12, SPEC § 261) :
//   - un seul chiffre par onglet, avec une bulle qui dit ce qu'il compte
//     (avant : deux ou trois pastilles de couleur sans explication,
//     « Système 2 1 ») ;
//   - des tuiles en tête de « Vue d'ensemble » (alertes, paquets, tâches,
//     à valider) qui mènent au bon onglet, à la place de la ligne
//     « À faire » sous le titre et du résumé des tâches en double.
// Tout est calculé à partir des blocs déjà lus pour la page : aucune
// requête de plus.

// pastilleOnglet : le chiffre d'un onglet. N = 0 : pas de pastille.
type pastilleOnglet struct {
	N      int
	Classe string // "erreur" (au moins un problème grave) ou "attention"
	Titre  string // bulle : le détail du compte, parties séparées par « · »
}

// ajouter : une partie du compte (n éléments, grave ou non, texte de la bulle).
func (p *pastilleOnglet) ajouter(n int, grave bool, texte string) {
	if n <= 0 {
		return
	}
	p.N += n
	if grave {
		p.Classe = "erreur"
	} else if p.Classe == "" {
		p.Classe = "attention"
	}
	if p.Titre != "" {
		p.Titre += " · "
	}
	p.Titre += texte
}

// ongletsMachine : les chiffres des onglets de la fiche machine.
type ongletsMachine struct {
	Vue, Web, Activite, Systeme, Liens, Reglages pastilleOnglet
}

// ongletsMachineL : chiffres et bulles dans la langue l.
func ongletsMachineL(d *donneesMachine, l i18n.Langue) ongletsMachine {
	var o ongletsMachine
	tf := func(n int, texte string) string { return i18n.Pluriel(l, float64(n), i18n.Tf(l, texte, n)) }
	if d.Maj.Echec != "" {
		o.Vue.ajouter(1, true, i18n.T(l, "mise à jour en échec"))
	}
	if m := d.Materiel; m != nil {
		o.Vue.ajouter(m.NbProblemes, true, tf(m.NbProblemes, "%d problème(s) matériel(s)"))
	}
	if w := d.TraficWeb; w != nil {
		o.Web.ajouter(w.ACorriger, false, tf(w.ACorriger, "%d source(s) à corriger"))
	}
	if n := len(d.Alertes); n > 0 {
		o.Activite.ajouter(n, alertesGraves(d.Alertes), tf(n, "%d alerte(s) en cours"))
	}
	if c := d.Coupures; c != nil {
		o.Activite.ajouter(c.NbRecentes, false, tf(c.NbRecentes, "%d coupure(s) d'envoi en 24 h"))
	}
	if i := d.ErreursAgent; i != nil {
		o.Activite.ajouter(i.NbRecents, false, tf(i.NbRecents, "%d erreur(s) de l'agent en 24 h"))
	}
	if s := d.Services; s != nil {
		o.Systeme.ajouter(s.NbEchec, true, tf(s.NbEchec, "%d service(s) en échec"))
	}
	if t := d.Taches; t != nil {
		o.Systeme.ajouter(t.NbProbleme, true, tf(t.NbProbleme, "%d tâche(s) planifiée(s) en échec ou en retard"))
	}
	if p := d.Paquets; p != nil {
		o.Systeme.ajouter(p.NbSecurite, false, tf(p.NbSecurite, "%d paquet(s) de sécurité"))
	}
	if p := d.PBS; p != nil {
		o.Systeme.ajouter(p.NbRetard, false, tf(p.NbRetard, "%d sauvegarde(s) PBS en retard"))
	}
	if x := d.Cluster; x != nil {
		o.Systeme.ajouter(x.NbProbleme, true, tf(x.NbProbleme, "%d problème(s) dans le cluster Proxmox"))
	}
	if e := d.Echeances; e != nil && e.Support.Passee() {
		o.Systeme.ajouter(1, false, i18n.T(l, "système sans support"))
	} else if e != nil && e.Support.Proche() {
		o.Systeme.ajouter(1, false, i18n.T(l, "fin de support proche"))
	}
	if s := d.Sondes; s != nil {
		o.Liens.ajouter(s.NbEchec, true, tf(s.NbEchec, "%d sonde(s) en échec"))
	}
	if d.IPv6 != nil && d.IPv6.Ouverte {
		o.Reglages.ajouter(1, true, i18n.T(l, "IPv6 joignable depuis Internet ?"))
	}
	if d.Agent {
		o.Reglages.ajouter(d.Surv.NbAValider, false, tf(d.Surv.NbAValider, "%d élément(s) à valider"))
		o.Reglages.ajouter(d.Modeles.Proposes, false, tf(d.Modeles.Proposes, "%d modèle(s) détecté(s)"))
	}
	return o
}

// alertesGraves : au moins une alerte critique.
func alertesGraves(l []resumeAlerte) bool {
	for _, a := range l {
		if a.Gravite == alertes.Critique {
			return true
		}
	}
	return false
}

// resumeVueL : tuiles en tête de « Vue d'ensemble ». Toujours la tuile des
// alertes ; paquets et tâches quand la machine les envoie ; « À valider »
// pour une machine avec agent ; IPv6 seulement si elle semble joignable.
func resumeVueL(d *donneesMachine, l i18n.Langue) []tuileSysteme {
	var out []tuileSysteme
	out = append(out, tuileAlertesL(d, l))
	if d.Paquets != nil {
		out = append(out, tuilePaquetsL(d.Paquets, l))
	}
	if t, ok := tuileTachesL(d.Taches, l); ok {
		out = append(out, t)
	}
	if d.Agent {
		n := d.Surv.NbAValider + d.Modeles.Proposes
		t := tuileSysteme{Titre: i18n.T(l, "À valider"), Ancre: "surveillance", Valeur: i18n.T(l, "rien")}
		if n > 0 {
			t.Valeur, t.Classe = i18n.Pluriel(l, float64(n), i18n.Tf(l, "%d élément(s)", n)), "avert"
			var parts []string
			if d.Surv.NbAValider > 0 {
				parts = append(parts, i18n.Tf(l, "%d à valider", d.Surv.NbAValider))
			}
			if p := d.Modeles.Proposes; p > 0 {
				parts = append(parts, i18n.Pluriel(l, float64(p), i18n.Tf(l, "%d modèle(s) détecté(s)", p)))
				if d.Surv.NbAValider == 0 {
					t.Ancre = "modeles"
				}
			}
			t.Note = strings.Join(parts, " · ")
		}
		out = append(out, t)
	}
	if d.IPv6 != nil && d.IPv6.Ouverte {
		out = append(out, tuileSysteme{Titre: i18n.T(l, "IPv6 globale"), Valeur: i18n.T(l, "joignable ?"),
			Note: i18n.T(l, "pare-feu IPv6 ouvert"), Classe: "critique", Ancre: "ipv6"})
	}
	return out
}

// tuileAlertesL : alertes en cours, par gravité ; mène à la liste (onglet
// « Activité »), ou à l'onglet s'il n'y en a pas.
func tuileAlertesL(d *donneesMachine, l i18n.Langue) tuileSysteme {
	t := tuileSysteme{Titre: i18n.T(l, "Alertes en cours"), Ancre: "activite", Valeur: i18n.T(l, "aucune")}
	if n := len(d.Alertes); n > 0 {
		crit := 0
		for _, a := range d.Alertes {
			if a.Gravite == alertes.Critique {
				crit++
			}
		}
		t.Valeur, t.Ancre, t.Classe = strconv.Itoa(n), "alertes", "avert"
		switch {
		case crit == n:
			t.Note, t.Classe = i18n.Pluriel(l, float64(crit), i18n.Tf(l, "%d critique(s)", crit)), "critique"
		case crit > 0:
			t.Note, t.Classe = i18n.Pluriel(l, float64(crit), i18n.Tf(l, "dont %d critique(s)", crit)), "critique"
		default:
			t.Note = i18n.Pluriel(l, float64(n), i18n.T(l, "avertissement(s)"))
		}
	}
	if p := len(d.Prises); p > 0 {
		if t.Note != "" {
			t.Note += " · "
		}
		t.Note += i18n.Pluriel(l, float64(p), i18n.Tf(l, "%d prise(s) en charge", p))
	}
	return t
}
