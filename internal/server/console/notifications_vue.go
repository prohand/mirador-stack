// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"slices"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/notif"
)

// Page Notifications simplifiée (SPEC § 262) : les canaux réglés d'abord,
// les autres en petites cartes « Ajouter un canal » ; un guide tant que
// l'envoi n'est pas actif ; les réglages fins de « Quand prévenir » repliés.
// Rien n'est calculé en plus côté serveur : quelques comparaisons sur des
// réglages déjà lus pour la page.

// canalVue : un canal d'alerte tel qu'affiché (le heartbeat est à part :
// ce n'est pas un canal d'alerte).
type canalVue struct {
	Nom, Titre, Puce, Icone string
	Actif                   bool
	// Cache : module Olvid masqué et canal inactif. Le bloc reste dans le
	// formulaire (les valeurs enregistrées ne sont pas effacées, SPEC § 167).
	Cache bool
}

// guideNotif : les trois étapes pour commencer (affiché en mode ombre).
type guideNotif struct {
	Canal, Teste bool // étape 1 et 2 faites
}

// canauxVue : canaux réglés (actifs) d'abord, dans l'ordre habituel, puis
// les autres ; nbAjout compte les cartes « Ajouter » visibles.
func canauxVue(cn notif.Canaux, olvidCache bool) (liste []canalVue, nbRegles, nbAjout int) {
	tous := []canalVue{
		{Nom: notif.NomTelegram, Titre: "Telegram", Puce: "bleu", Icone: "envoi", Actif: cn.Telegram != nil && cn.Telegram.Actif},
		{Nom: notif.NomApplication, Titre: "Application (push)", Puce: "violet", Icone: "telephone", Actif: cn.Application != nil && cn.Application.Actif},
		{Nom: notif.NomEmail, Titre: "E-mail", Puce: "bleu", Icone: "courrier", Actif: cn.Email != nil && cn.Email.Actif},
		{Nom: notif.NomNtfy, Titre: "ntfy", Puce: "bleu", Icone: "eclair", Actif: cn.Ntfy != nil && cn.Ntfy.Actif},
		{Nom: notif.NomWebhook, Titre: "Webhook", Puce: "violet", Icone: "envoi", Actif: cn.Webhook != nil && cn.Webhook.Actif},
		{Nom: notif.NomOlvid, Titre: "Olvid", Puce: "vert", Icone: "cle", Actif: cn.Olvid != nil && cn.Olvid.Actif},
	}
	for _, x := range tous {
		if x.Actif {
			liste = append(liste, x)
			nbRegles++
		}
	}
	for _, x := range tous {
		if !x.Actif {
			x.Cache = x.Nom == notif.NomOlvid && olvidCache
			if !x.Cache {
				nbAjout++
			}
			liste = append(liste, x)
		}
	}
	return liste, nbRegles, nbAjout
}

// routageAvanceModifie : regroupement, escalade, étiquettes ou extraits de
// logs différents des valeurs par défaut ? Le bloc « Avancé » s'ouvre alors
// seul : un réglage changé ne reste pas caché.
func routageAvanceModifie(r, defaut notif.Reglages) bool {
	if r.SansExtraitsLogs || !slices.Equal(r.GrouperPar, defaut.GrouperPar) {
		return true
	}
	for _, g := range []string{alertes.Critique, alertes.Avertissement, alertes.Info} {
		a, d := r.Routes[g], defaut.Routes[g]
		if a.Intervalle != d.Intervalle || a.Escalade != d.Escalade {
			return true
		}
	}
	return false
}

// testReussi : un des derniers tests de canal a-t-il marché ?
func testReussi(tests []testCanal) bool {
	return slices.ContainsFunc(tests, func(t testCanal) bool { return t.Fait > 0 && t.Statut == "ok" })
}
