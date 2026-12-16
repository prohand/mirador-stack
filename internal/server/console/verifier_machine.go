// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/flotte"
)

// « Vérifier maintenant » d'une machine (SPEC § 127, maquettes validées le
// 25/11) : sur la page d'une alerte et dans le bloc Services (lignes en
// échec). Le serveur réveille l'agent ; l'agent fait un relevé complet et
// relance l'assistant root (rien n'est lancé de plus que d'habitude) ; les
// alertes sont réévaluées 6 s puis 25 s après. La page montre l'attente,
// puis le résultat (relevé reçu après la demande).

// attenteVerif : délai minimal avant de montrer un résultat (relevé reçu,
// alertes réévaluées à 6 s).
const attenteVerif = 8 * time.Second

// vueVerif : bouton et état de la dernière vérification d'une machine.
type vueVerif struct {
	Machine  string
	Possible bool   // l'agent sait le faire (CapaciteVerifier)
	Pourquoi string // sinon : texte du bouton grisé
	Etat     string // "" (rien de récent), "attente", "sans-reponse", "fait"
	Il       string // « il y a 12 s »
	Recu     string // heure du relevé reçu après la demande
}

// EnAttente : la page se recharge seule (data-recharger).
func (v *vueVerif) EnAttente() bool { return v != nil && v.Etat == "attente" }

// verifMachineL : nil pour une machine sans agent (envoi direct,
// équipement) ou un collecteur. Pourquoi dans la langue l (SPEC § 159) ;
// Il reste en français (valeur, traduite par les résultats ci-dessous).
func (c *Console) verifMachineL(m flotte.InfoMachine, t time.Time, l i18n.Langue) *vueVerif {
	if m.Version == "" || m.Type == "collecteur" {
		return nil
	}
	v := &vueVerif{Machine: m.Nom, Possible: flotte.ACapacite(m.Capacites, protocole.CapaciteVerifier)}
	if !v.Possible {
		v.Pourquoi = i18n.T(l, "agent à mettre à jour (0.6.19 ou plus)")
	}
	d := flotte.VerificationDe(m.ID)
	if d.IsZero() || t.Sub(d) > 10*time.Minute || t.Before(d) {
		return v
	}
	v.Il = "il y a " + dureeLisible(t.Sub(d).Round(time.Second))
	if t.Sub(d) < 2*time.Second {
		v.Il = "à l'instant"
	}
	var recu int64
	if c.opt.Ingestion != nil {
		recu, _ = c.opt.Ingestion.DerniereReception(m.ID)
	}
	// Relevé demandé reçu (après l'accusé de l'agent) et règles évaluées
	// depuis (SPEC § 184) : le résultat est sûr, sans attendre 8 s.
	releve := flotte.ReleveVerifDe(m.ID)
	var evalue time.Time
	if c.opt.Alertes != nil {
		evalue = c.opt.Alertes.EvalueLe()
	}
	switch {
	case !releve.IsZero() && !evalue.Before(releve):
		v.Etat = "fait"
		v.Recu = releve.In(fuseau.Load()).Format("15:04:05")
	case recu >= d.Unix() && t.Sub(d) >= attenteVerif: // agent sans accusé, ou réveil perdu
		v.Etat = "fait"
		v.Recu = time.Unix(recu, 0).In(fuseau.Load()).Format("15:04:05")
	case t.Sub(d) < 30*time.Second:
		v.Etat = "attente"
	default:
		v.Etat = "sans-reponse"
	}
	return v
}

// resultatVerification : bandeau du résultat (Classe : ok, attention, info).
type resultatVerification struct {
	Classe, Titre, Texte string
	Recharger            bool
}

// resultatServices : résultat pour le bloc Services (services encore en
// échec après le relevé).
func resultatServices(v *vueVerif, echecs []string) *resultatVerification {
	return resultatServicesL(i18n.FR, v, echecs)
}

// resultatServicesL : resultatServices dans la langue l (SPEC § 159).
func resultatServicesL(l i18n.Langue, v *vueVerif, echecs []string) *resultatVerification {
	if v == nil || v.Etat == "" {
		return nil
	}
	il := i18n.Valeur(l, v.Il) // « il y a 12 s » → « 12 s ago »
	switch v.Etat {
	case "attente":
		return &resultatVerification{Classe: "info", Titre: i18n.Tf(l, "Vérification demandée %s", il),
			Texte: i18n.T(l, "l'agent relit ses services ; la page se met à jour seule"), Recharger: true}
	case "sans-reponse":
		return &resultatVerification{Classe: "attention", Titre: i18n.Tf(l, "Pas de réponse de l'agent (%s)", il),
			Texte: i18n.T(l, "il se vérifiera à son rythme habituel (1 min)")}
	}
	if len(echecs) == 0 {
		return &resultatVerification{Classe: "ok", Titre: i18n.Tf(l, "Vérifié %s : plus aucun service en échec", il),
			Texte: i18n.Tf(l, "relevé reçu à %s", v.Recu)}
	}
	return &resultatVerification{Classe: "attention", Titre: i18n.Tf(l, "Vérifié %s : %s toujours en échec", il, strings.Join(echecs, ", ")),
		Texte: i18n.Tf(l, "relevé reçu à %s · voir ses logs pour la cause", v.Recu)}
}

// resultatAlerte : résultat pour la page d'une alerte (fermée ou non).
func resultatAlerte(v *vueVerif, enCours bool, quoi string) *resultatVerification {
	return resultatAlerteL(i18n.FR, v, enCours, quoi)
}

// resultatAlerteL : resultatAlerte dans la langue l (SPEC § 159) ; quoi
// (résumé de l'alerte) est traduit s'il est au catalogue.
func resultatAlerteL(l i18n.Langue, v *vueVerif, enCours bool, quoi string) *resultatVerification {
	if v == nil || v.Etat == "" {
		return nil
	}
	il := i18n.Valeur(l, v.Il)
	switch v.Etat {
	case "attente":
		return &resultatVerification{Classe: "info", Titre: i18n.Tf(l, "Vérification demandée %s", il),
			Texte: i18n.Tf(l, "l'agent de %s fait un relevé ; la page se met à jour seule", v.Machine), Recharger: true}
	case "sans-reponse":
		return &resultatVerification{Classe: "attention", Titre: i18n.Tf(l, "Pas de réponse de l'agent (%s)", il),
			Texte: i18n.T(l, "il se vérifiera à son rythme habituel (1 min)")}
	}
	if !enCours {
		return &resultatVerification{Classe: "ok", Titre: i18n.T(l, "Réparé : alerte fermée"),
			Texte: i18n.Tf(l, "relevé de %s reçu à %s", v.Machine, v.Recu)}
	}
	return &resultatVerification{Classe: "attention", Titre: i18n.Tf(l, "Toujours en cours : %s", i18n.Message(l, quoi)),
		Texte: i18n.Tf(l, "relevé de %s reçu à %s · l'alerte se fermera seule une fois réparé", v.Machine, v.Recu)}
}

// etatVerification : état de la dernière « Vérifier maintenant » d'une
// machine, en JSON, pour le script de la page Alertes (SPEC § 184). Le
// script le lit chaque seconde pendant l'attente (30 s au plus), puis
// recharge la liste une seule fois : bien moins cher que de recharger la
// liste (mini-courbes) chaque seconde. Admin seulement, comme le bouton.
func (c *Console) etatVerification(q *req) {
	m, ok := c.machine(q)
	if !ok {
		repondreJSON(q.w, http.StatusNotFound, map[string]string{"etat": ""})
		return
	}
	v := c.verifMachineL(m, q.t, q.l)
	r := map[string]string{"etat": ""}
	if v == nil {
		repondreJSON(q.w, http.StatusOK, r)
		return
	}
	r["etat"] = v.Etat
	switch v.Etat {
	case "fait":
		restantes := 0
		for _, a := range c.alertesEnCours(m.Nom) {
			if a.Etat != "en_attente" {
				restantes++
			}
		}
		r["classe"] = "ok"
		r["message"] = q.Tf("%s vérifiée (relevé reçu à %s) : plus aucune alerte en cours", m.Nom, v.Recu)
		if restantes > 0 {
			r["classe"] = "attention"
			r["message"] = accorderTexteL(q.l, q.Tf("%s vérifiée (relevé reçu à %s) : %d alerte(s) toujours en cours", m.Nom, v.Recu, restantes))
		}
	case "sans-reponse":
		r["classe"] = "attention"
		r["message"] = q.Tf("Pas de réponse de l'agent de %s : il se vérifiera à son rythme habituel (1 min)", m.Nom)
	}
	repondreJSON(q.w, http.StatusOK, r)
}

// prochainControle : compte à rebours « prochain contrôle dans 42 s » d'une
// ligne de la page Alertes (SPEC § 184, demande du 10/12) : prochaine
// évaluation de la règle par le moteur, et son intervalle pour que la page
// continue seule (sans requête) une fois l'échéance passée.
type prochainControle struct {
	Dans, Tous int    // secondes restantes, intervalle de la règle (secondes)
	Texte      string // texte affiché avant le script (« dans 42 s »)
	// Intervalle : rythme réel de la règle (page d'une alerte, SPEC § 224.5).
	Intervalle time.Duration
}

// prochainDe : nil si le moteur ne connaît pas la règle.
func (c *Console) prochainDe(regle string, t time.Time) *prochainControle {
	if c.opt.Alertes == nil {
		return nil
	}
	p, iv := c.opt.Alertes.ProchainControle(regle)
	if p.IsZero() || iv <= 0 {
		return nil
	}
	dans := max(0, int(p.Sub(t).Round(time.Second)/time.Second))
	return &prochainControle{Dans: dans, Tous: int(iv / time.Second), Texte: texteDans(dans), Intervalle: iv}
}

// texteDans : « 42 s », « 2 min 05 s », « 1 h 00 » (même forme que le script).
func texteDans(s int) string {
	switch {
	case s < 60:
		return strconv.Itoa(s) + " s"
	case s < 3600:
		return fmt.Sprintf("%d min %02d s", s/60, s%60)
	}
	return fmt.Sprintf("%d h %02d", s/3600, s%3600/60)
}
