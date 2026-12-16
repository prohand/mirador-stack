// SPDX-License-Identifier: GPL-3.0-or-later

package notif

import (
	"context"
	"strings"
	"time"
	"unicode"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
)

// Extraits de logs dans les messages (SPEC.md § 41, idée reprise de Beszel
// le 17/11 : idée seulement, aucun code repris).
//
// Quand un service échoue, qu'un conteneur va mal ou que le noyau tue un
// processus faute de mémoire, le message contient les dernières lignes de
// logs de ce service ou de ce conteneur : la cause se lit sur le téléphone,
// sans ouvrir l'interface.
//
// Règles simples :
//   - seulement pour une alerte **nouvelle** d'un message d'alerte (pas les
//     rappels, ni les fins, ni le message d'un site injoignable) ;
//   - 3 alertes au plus par message, 5 lignes au plus par alerte, 160
//     caractères au plus par ligne ;
//   - la recherche est choisie d'après les étiquettes de l'alerte (voir
//     requeteExtrait) ; sans correspondance, rien n'est ajouté ;
//   - les logs sont déjà masqués par l'agent (mots de passe, jetons) avant
//     d'arriver au serveur ; le réglage « sans_extraits_logs » coupe tout.
//
// Coût : une recherche de logs par alerte nouvelle concernée (quelques
// blocs lus grâce à l'index par machine et par unité), bornée à 3 s par
// message. Rien en base.

// Bornes des extraits.
const (
	ExtraitLignes     = 5
	extraitLongueur   = 160
	extraitAlertesMax = 3
	extraitAvant      = 10 * time.Minute // logs lus depuis le début de la condition, moins ce délai
	extraitDureeMax   = 3 * time.Second  // pour toutes les recherches d'un message
	extraitPeriodeMax = 24 * time.Hour   // une alerte très ancienne : seulement les dernières 24 h
	suffixeService    = ".service"
)

// RequeteExtrait : quels logs chercher pour une alerte.
type RequeteExtrait struct {
	Champs     map[string]string // égalités exactes : host, unit, container
	Mots       string            // mots entiers tous présents (vide : tous)
	Debut, Fin time.Time
}

// ChercheurLogs : renvoie au plus n lignes, les plus récentes d'abord, déjà
// mises en forme (« 15:04:05 message »). Fourni par le serveur.
type ChercheurLogs func(ctx context.Context, r RequeteExtrait, n int) ([]string, error)

// requeteExtrait : la recherche qui correspond à l'alerte, ou faux.
//   - étiquette name en « .service » (règles des services systemd) : logs
//     de cette unité sur la machine ;
//   - étiquette name sans « .service » (règles des conteneurs Docker) : logs
//     de ce conteneur sur la machine ;
//   - OomKiller : lignes du noyau « Out of memory: Killed process … ».
func requeteExtrait(a *alertes.Alerte, t time.Time) (RequeteExtrait, bool) {
	hote := a.Machine()
	if hote == "" {
		return RequeteExtrait{}, false
	}
	debut := a.Debut.Add(-extraitAvant)
	if a.Debut.IsZero() || t.Sub(debut) > extraitPeriodeMax {
		debut = t.Add(-extraitPeriodeMax)
	}
	r := RequeteExtrait{Champs: map[string]string{"host": hote}, Debut: debut, Fin: t}
	nom := a.Etiquettes.Get("name")
	switch {
	case a.Regle == "OomKiller":
		r.Mots = "killed memory"
	case strings.HasSuffix(nom, suffixeService):
		r.Champs["unit"] = nom
	case nom != "":
		r.Champs["container"] = nom
	default:
		return RequeteExtrait{}, false
	}
	return r, true
}

// nettoyerLigne : une ligne courte, sans caractère de contrôle (pas de
// retour à la ligne qui casserait le message).
func nettoyerLigne(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, strings.TrimSpace(s))
	if r := []rune(s); len(r) > extraitLongueur {
		s = string(r[:extraitLongueur-1]) + "…"
	}
	return s
}

// ajouterExtraits (hors verrou) : remplit m.Extraits pour les alertes
// nouvelles du message. Une erreur de recherche n'empêche jamais l'envoi.
func (g *Aiguilleur) ajouterExtraits(ctx context.Context, m *Message, r *Reglages, t time.Time) {
	if g.opt.Logs == nil || r.SansExtraitsLogs || m.Type != TypeAlerte || m.Site != "" || m.Nouvelles == 0 {
		return
	}
	ctx, fin := context.WithTimeout(ctx, extraitDureeMax)
	defer fin()
	n := 0
	for i := 0; i < m.Nouvelles && i < len(m.Actives) && n < extraitAlertesMax; i++ {
		a := &m.Actives[i]
		req, ok := requeteExtrait(a, t)
		if !ok {
			continue
		}
		n++
		lignes, err := g.opt.Logs(ctx, req, ExtraitLignes)
		if err != nil {
			g.opt.Journal.Warn("notifications : extrait de logs", "alerte", a.Regle, "machine", a.Machine(), "erreur", err)
			continue
		}
		if len(lignes) == 0 {
			continue
		}
		propres := make([]string, 0, len(lignes))
		for k := len(lignes) - 1; k >= 0; k-- { // ordre chronologique dans le message
			if l := nettoyerLigne(lignes[k]); l != "" {
				propres = append(propres, l)
			}
		}
		if m.Extraits == nil {
			m.Extraits = map[uint64][]string{}
		}
		m.Extraits[a.Etiquettes.Hash()] = propres
	}
}

// ajouterChangements (hors verrou) : dernier changement de la machine avant
// chaque alerte nouvelle du message (SPEC § 47).
//
// l : langue des messages (SPEC § 159) ; le texte du changement est traduit
// s'il est au catalogue.
func (g *Aiguilleur) ajouterChangements(ctx context.Context, m *Message, l i18n.Langue) {
	if g.opt.Changement == nil || m.Type != TypeAlerte || m.Site != "" || m.Nouvelles == 0 {
		return
	}
	for i := 0; i < m.Nouvelles && i < len(m.Actives) && i < extraitAlertesMax; i++ {
		a := &m.Actives[i]
		debut := a.Debut
		if debut.IsZero() {
			debut = a.ActiveLe
		}
		if a.Machine() == "" || debut.IsZero() {
			continue
		}
		quand, texte, ok := g.opt.Changement(ctx, a.Machine(), debut)
		if !ok {
			continue
		}
		if m.Changements == nil {
			m.Changements = map[uint64]string{}
		}
		ecart := debut.Sub(quand).Round(time.Minute)
		avant := i18n.T(l, "juste avant")
		if ecart >= time.Minute {
			avant = i18n.Valeur(l, strings.TrimSuffix(dureeCourte(ecart), " 0s")) + " " + i18n.T(l, "avant")
		}
		m.Changements[a.Etiquettes.Hash()] = avant + deuxPoints(l) + i18n.Message(l, texte)
	}
}

// ajouterRaisons (hors verrou) : raison précise des alertes en cours du
// message (SPEC § 224.9), nouvelles ou rappelées : 3 au plus, chacune
// bornée par la fonction fournie (lecture d'une série en mémoire).
func (g *Aiguilleur) ajouterRaisons(ctx context.Context, m *Message) {
	if g.opt.Raison == nil || m.Site != "" {
		return
	}
	for i := 0; i < len(m.Actives) && i < extraitAlertesMax; i++ {
		a := &m.Actives[i]
		texte := nettoyerLigne(g.opt.Raison(ctx, a))
		if texte == "" {
			continue
		}
		if m.Raisons == nil {
			m.Raisons = map[uint64]string{}
		}
		m.Raisons[a.Etiquettes.Hash()] = texte
	}
}

// ajouterRecurrences (hors verrou) : combien de fois la même alerte (même
// règle, même machine) est passée en alerte ces 7 derniers jours, pour
// les nouvelles et les fins du message (SPEC § 224.15). 3 alertes de
// chaque sorte au plus ; une requête par alerte (index sur active_le).
func (g *Aiguilleur) ajouterRecurrences(ctx context.Context, m *Message, t time.Time) {
	if g.opt.DB == nil || m.Site != "" {
		return
	}
	compter := func(a *alertes.Alerte) {
		if a.Machine() == "" {
			return
		}
		n, err := alertes.CompterRecentes(ctx, g.opt.DB, a.Regle, a.Machine(), t.Add(-7*24*time.Hour), a.ID)
		if err != nil {
			return
		}
		if n == 0 {
			return
		}
		if m.Fois == nil {
			m.Fois = map[uint64]int{}
		}
		m.Fois[a.Etiquettes.Hash()] = n
	}
	for i := 0; i < m.Nouvelles && i < len(m.Actives) && i < extraitAlertesMax; i++ {
		compter(&m.Actives[i])
	}
	for i := 0; i < len(m.Resolues) && i < extraitAlertesMax; i++ {
		compter(&m.Resolues[i])
	}
}
