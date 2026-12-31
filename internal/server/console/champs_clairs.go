// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"regexp"
	"strings"

	"mirador-stack/internal/i18n"
)

// Messages de refus avec le nom du champ écrit à l'écran (SPEC § 569) :
// « max_brut_go : nombre de Go » devient « Métriques brutes, plafond : nombre
// de Go ». Fait au moment d'afficher : le journal, la ligne de commande
// et les traductions gardent le nom technique.
var titresChamps = map[string]string{ // #nosec G101 -- libellés affichés, aucun secret
	// Réglages › Conservation.
	"brut": "Métriques brutes, durée", "agrege": "Métriques agrégées, durée", "logs": "Logs, durée", "audit": "Journal d'audit", "historique": "Alertes résolues et envois",
	"max_brut_go": "Métriques brutes, plafond", "max_agrege_go": "Métriques agrégées, plafond", "max_logs_go": "Logs, plafond",
	"max_brut": "Métriques brutes, plafond", "max_agrege": "Métriques agrégées, plafond", "max_logs": "Logs, plafond",
	// Réglages › IPAM.
	"ping_heures": "Scanner toutes les (heures)", "libre_jours": "Adresse libre si pas vue depuis",
	"plein_pct": "Sous-réseau « presque plein » à", "historique_jours": "Garder l'historique",
	// Flux bloqués.
	"min_pare_feux": "Bloquée si vue par", "min_blocages": "Nombre de blocages", "min_ssh": "Connexions SSH ratées",
	"min_mail": "Mots de passe de messagerie refusés", "jours": "Nombre de jours",
	// Alertes sur les logs, silences.
	"seuil": "Lignes, au moins", "minutes": "Durée en minutes", "regles_panne": "Règles qui veulent dire « machine en panne »",
	"regles_courant": "Règles qui veulent dire « onduleur sur batterie »",
	// Réglages › Notifications.
	"echecs": "Panne après", "retours": "Retour après", "verif_telegram": "Vérification Telegram", "verif_autres": "Vérification des autres",
	"grouper_par": "Regrouper par étiquettes", "lien": "Adresse de l'interface",
	"attente": "Attente avant le premier message", "rappel": "Rappel", "intervalle": "Écart entre deux messages", "escalade": "Escalade",
	"telegram.jeton": "Telegram, jeton du bot", "telegram.chat": "Telegram, groupe", "telegram.acquitter": "Telegram, bouton « Acquitter »",
	"telegram.acquitteurs": "Telegram, personnes autorisées à acquitter",
	"ntfy.url":             "ntfy, adresse du sujet", "ntfy.jeton": "ntfy, jeton",
	"email.serveur": "Mail, serveur SMTP", "email.securite": "Mail, sécurité", "email.de": "Mail, expéditeur", "email.a": "Mail, destinataires",
	"email.mot_de_passe": "Mail, mot de passe",
	"olvid.adresse":      "Olvid, adresse du daemon", "olvid.cle": "Olvid, clé client du bot", "olvid.discussion": "Olvid, numéro de discussion",
	"olvid.confirmation": "Olvid, attente de la confirmation d'envoi", "olvid_confirmation": "Olvid, attente de la confirmation d'envoi",
	"webhook.url": "Webhook, adresse", "webhook.secret": "Webhook, en-tête secret",
	"heartbeat.url": "Heartbeat, adresse", "heartbeat.intervalle": "Heartbeat, intervalle", "hb_intervalle": "Heartbeat, intervalle",
	// Réglages › Sauvegardes.
	"conserver": "Archives gardées", "sftp": "Copie SFTP", "sftp.hote": "SFTP, hôte:port", "sftp.empreinte_hote": "SFTP, empreinte de l'hôte",
	"sftp.cle_ssh": "SFTP, clé privée SSH", "s3": "Copie S3", "s3.adresse": "S3, adresse", "s3.prefixe": "S3, préfixe", "s3.secret": "S3, secret",
}

// reChampTechnique : « nom : » au début d'un message (« nom: » en anglais).
var reChampTechnique = regexp.MustCompile(`^([a-z][a-z0-9]*(?:[._][a-z0-9_]+)*)( ?: )`)

// graviteChamp : « rappel_critical » → le champ et sa gravité.
var graviteChamp = map[string]string{"_critical": "critique", "_warning": "avertissement", "_info": "info"}

// titreDuChamp : nom affiché d'un champ, vide s'il n'est pas connu.
func titreDuChamp(l i18n.Langue, k string) string {
	for fin, g := range graviteChamp {
		if base, ok := strings.CutSuffix(k, fin); ok && titresChamps[base] != "" {
			return i18n.T(l, titresChamps[base]) + ", " + i18n.T(l, g)
		}
	}
	if t := titresChamps[k]; t != "" {
		return i18n.T(l, t)
	}
	return ""
}

// champEnClair remplace le nom technique en tête d'une ligne par celui de l'écran.
func champEnClair(l i18n.Langue, ligne string) string {
	m := reChampTechnique.FindStringSubmatch(ligne)
	if m == nil {
		return ligne
	}
	t := titreDuChamp(l, m[1])
	if t == "" {
		return ligne
	}
	return t + m[2] + ligne[len(m[0]):]
}
