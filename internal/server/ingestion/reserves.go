// SPDX-License-Identifier: GPL-3.0-or-later

package ingestion

import "strings"

// Noms de métriques réservés au serveur (revue de sécurité du 28/11, H1).
//
// Le serveur écrit lui-même des séries mirador_* dans sa base (interne.go :
// seuils des modèles, expiration des domaines, état des applications,
// adresses SSH nouvelles, sauvegardes…). Les règles d'alerte les lisent.
// Une machine (token volé, agent modifié) qui envoyait une série du même
// nom pouvait fausser ces règles (fausse date d'expiration d'un domaine,
// faux état d'une application) ou les mettre en erreur pour tout le parc
// (seuil en double côté « un » d'un group_left).
//
// Ces noms sont donc refusés pour les agents et les collecteurs, comptés,
// et signalés dans le journal. La liste est vérifiée par un test contre
// tous les noms mirador_* émis par l'agent, le collecteur et les sondes :
// un nom légitime d'agent n'y tombe jamais.

// prefixesReserves : familles entières écrites par le serveur seul.
var prefixesReserves = []string{
	"mirador_alertes_",               // moteur d'alertes
	"mirador_blocage_",               // lecteurs de la liste de blocage (SPEC § 326)
	"mirador_canal_",                 // canaux de notification
	"mirador_collecteur_certificat_", // certificat du syslog (le collecteur envoie mirador_collecteur_syslog_*)
	"mirador_cve_",                   // failles exploitées à corriger (SPEC § 344)
	"mirador_cyber_",                 // comptes, droits, fichiers sensibles (SPEC § 345)
	"mirador_disque_",                // disque des données du serveur
	"mirador_domaine_",               // expiration des noms de domaine
	"mirador_element_",               // étiquettes libres
	"mirador_heartbeat_",             // battement de cœur des notifications
	"mirador_pangolin_",              // tunnels Pangolin (SPEC § 411)
	"mirador_crowdsec_",              // CrowdSec (SPEC § 504)
	"mirador_mail_",                  // messagerie mailcow (SPEC § 375)
	"mirador_machine_",               // décalage d'horloge, mise à jour, modèles, dernière réception
	"mirador_modele_",                // seuils et services attendus des modèles
	"mirador_regles_",                // règles en erreur
	"mirador_sauvegarde_",            // sauvegardes du serveur
	"mirador_serveur_",               // charge du serveur
	"mirador_go_",                    // ramasse-miettes du serveur (SPEC § 237)
	"mirador_conteneur_",             // mémoire du conteneur du serveur (SPEC § 335)
	"mirador_service_",               // état des applications (SPEC § 50)
	"mirador_ssh_",                   // adresses SSH nouvelles (l'agent envoie mirador_logs_ssh_*)
	"mirador_webhook_",               // alertes des webhooks entrants (SPEC § 256)
	"mirador_integration_",           // état des intégrations (SPEC § 256)
}

// nomsReservesServeur : noms isolés écrits par le serveur, dans des familles
// que l'agent utilise aussi (mirador_tache_*, mirador_logs_*,
// mirador_processus_*, mirador_pve_invite_*).
var nomsReservesServeur = map[string]bool{
	"mirador_base_octets":                      true,
	"mirador_certificat_inconnu":               true, // certificats publics
	"mirador_dhcp_connu":                       true, // SPEC § 409
	"mirador_ecritures_echec_total":            true, // revue du 29/11 (S3)
	"mirador_file_notifications":               true,
	"mirador_ingestion_refus_503_total":        true, // revue du 29/11 (S3)
	"mirador_logs_blocs_abimes_total":          true, // revue du 29/11 (S3)
	"mirador_logs_lignes_perdues_total":        true, // revue du 29/11 (S1)
	"mirador_logs_motifs":                      true,
	"mirador_logs_recues_total":                true,
	"mirador_metriques_octets":                 true,
	"mirador_points_recus_total":               true,
	"mirador_points_rejetes_total":             true,
	"mirador_processus_anon_octets":            true,
	"mirador_processus_rss_octets":             true,
	"mirador_pve_invite_exclue":                true,
	"mirador_tache_anomalie":                   true,
	"mirador_habitude_valeur":                  true, // habitudes (SPEC § 190)
	"mirador_habitude_haut":                    true,
	"mirador_habitude_bas":                     true,
	"mirador_tache_echeance_timestamp_seconds": true,
	"mirador_tache_sauvegarde":                 true, // SPEC § 236
	"mirador_tache_suivie":                     true,
}

// nomReserve : la métrique est-elle écrite par le serveur seul ? Coût : une
// comparaison de préfixe (les noms hors mirador_* sortent tout de suite).
func nomReserve(nom string) bool { return NomReserve(nom) }

// NomReserve : pareil, pour les règles « sans mesure » (SPEC § 276) : ces
// séries viennent du serveur et peuvent manquer quand tout va bien.
func NomReserve(nom string) bool {
	if !strings.HasPrefix(nom, "mirador_") {
		return false
	}
	if nomsReservesServeur[nom] {
		return true
	}
	for _, p := range prefixesReserves {
		if strings.HasPrefix(nom, p) {
			return true
		}
	}
	return false
}

// prefixesCollecteur : relevés que seuls les collecteurs (et le serveur)
// font : sondes, étendues et VLAN du serveur DHCP, ping de l'IPAM, UniFi. Un
// agent ou un équipement qui envoie une telle série est refusé (SPEC § 319).
var prefixesCollecteur = []string{
	"mirador_sonde_",
	"mirador_dhcp_etendue_",
	"mirador_dhcp_vlan_",
	"mirador_dhcp_serveur_", // serveurs DHCP qui répondent (SPEC § 409)
	"mirador_dhcp_recherche_",
	"mirador_ipam_ping_",
	"mirador_unifi_",
}

// refuse : nom que cette machine n'a pas le droit d'envoyer.
func refuse(m Machine, nom string) bool {
	if !strings.HasPrefix(nom, "mirador_") {
		return false
	}
	if m.Type != "collecteur" {
		for _, p := range prefixesCollecteur {
			if strings.HasPrefix(nom, p) {
				return true
			}
		}
	}
	return nomReserve(nom)
}
