// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"time"
)

// Règles fournies par mirador (SPEC.md § 4.6 bis et § 17.3), posées une seule
// fois : une règle que l'utilisateur supprime ne revient pas au redémarrage.
// Les métriques mirador_* sont écrites par le serveur lui-même chaque minute
// (paquet interne), sous instance="mirador-server".

// ReglesMirador : règles par défaut.
func ReglesMirador() []Regle {
	m := func(r Regle) Regle {
		r.Origine, r.Active = "mirador", true
		if r.Intervalle == 0 {
			r.Intervalle = Duree(time.Minute)
		}
		return r
	}
	return []Regle{
		m(Regle{Nom: "OomKiller", Groupe: "hote", Intervalle: Duree(30 * time.Second),
			Expr:        exprOomKiller,
			Gravite:     Critique,
			Resume:      resumeOomKiller,
			Description: descrOomKiller,
			Note:        "SPEC § 4.6 bis : activée par défaut"}),
		// Paquets (demande du 12/11) : mises à jour de sécurité qui attendent.
		// « Pour » de 3 jours : le temps normal de les appliquer.
		m(Regle{Nom: "MisesAJourSecuriteEnAttente", Groupe: "hote", Intervalle: Duree(5 * time.Minute),
			Expr:    `max by (instance) (apt_upgrades_security_pending) > 0`,
			Pour:    Duree(72 * time.Hour),
			Gravite: Avertissement,
			Resume:  "{{ $value | humanize }} mise(s) à jour de sécurité attendent depuis plus de 3 jours sur {{ $labels.instance }}",
			Description: "Compté par l'agent avec « apt-get -s upgrade » (simulation, rien n'est installé). " +
				"Appliquer les mises à jour (apt upgrade), puis redémarrer si demandé.",
			Note: "Demande du 12/11 : réglable (délai, gravité) dans Règles"}),
		// Matériel (SPEC § 19) : ces métriques n'existent que sur les machines où
		// l'élément a été validé dans l'interface ; ailleurs, la règle ne voit rien.
		m(Regle{Nom: "PoolZfsDegrade", Groupe: "materiel",
			Expr:        `node_zfs_zpool_state{state="online"} == 0`,
			Pour:        Duree(2 * time.Minute),
			Gravite:     Critique,
			Resume:      "Le pool ZFS {{ $labels.zpool }} de {{ $labels.instance }} n'est plus ONLINE",
			Description: "État lu dans /proc/spl/kstat/zfs. Voir « zpool status » sur la machine : disque en panne ou retiré.",
			Note:        "SPEC § 19"}),
		m(Regle{Nom: "RaidLogicielDegrade", Groupe: "materiel",
			Expr:        `node_md_degraded > 0`,
			Pour:        Duree(2 * time.Minute),
			Gravite:     Critique,
			Resume:      "La grappe RAID {{ $labels.device }} de {{ $labels.instance }} a {{ $value | humanize }} disque(s) manquant(s)",
			Description: "Valeur de /sys/block/mdX/md/degraded. Voir /proc/mdstat sur la machine.",
			Note:        "SPEC § 19"}),
		m(Regle{Nom: "VentilateurArrete", Groupe: "materiel",
			Expr:        `node_hwmon_fan_rpm == 0 and max_over_time(node_hwmon_fan_rpm[1d]) > 0`,
			Pour:        Duree(10 * time.Minute),
			Gravite:     Avertissement,
			Resume:      "Le ventilateur {{ $labels.sensor }} ({{ $labels.chip }}) de {{ $labels.instance }} est à l'arrêt",
			Description: "Il tournait dans les dernières 24 h. Un capteur non branché (toujours à 0) ne déclenche rien.",
			Note:        "SPEC § 19"}),
		// Cartes de gestion iDRAC, iLO, Redfish, IPMI (SPEC § 199), lues par
		// un collecteur.
		m(Regle{Nom: "BmcSanteDegradee", Groupe: "materiel", Intervalle: Duree(time.Minute),
			Expr:        `max by (instance, partie) (mirador_bmc_sante) == 1`,
			Pour:        Duree(10 * time.Minute),
			Gravite:     Avertissement,
			Resume:      "Carte de gestion de {{ $labels.instance }} : avertissement ({{ $labels.partie }})",
			Description: "Santé signalée par la carte (iDRAC, iLO…). Détail : fiche de l'équipement, bloc « Matériel », et journal de la carte.",
			Note:        "SPEC § 199"}),
		m(Regle{Nom: "BmcSanteCritique", Groupe: "materiel", Intervalle: Duree(time.Minute),
			Expr:        `max by (instance, partie) (mirador_bmc_sante) >= 2`,
			Pour:        Duree(5 * time.Minute),
			Gravite:     Critique,
			Resume:      "Carte de gestion de {{ $labels.instance }} : état critique ({{ $labels.partie }})",
			Description: "Santé signalée par la carte (iDRAC, iLO…). Détail : fiche de l'équipement, bloc « Matériel », et journal de la carte.",
			Note:        "SPEC § 199"}),
		m(Regle{Nom: "BmcCapteurEnPanne", Groupe: "materiel", Intervalle: Duree(time.Minute),
			Expr:        `mirador_bmc_capteur_sante >= 2`,
			Pour:        Duree(5 * time.Minute),
			Gravite:     Critique,
			Resume:      "{{ $labels.instance }} : {{ $labels.type }} « {{ $labels.capteur }} » en panne ou critique",
			Description: "Bloc d'alimentation, ventilateur ou température signalé critique par la carte de gestion.",
			Note:        "SPEC § 199"}),
		m(Regle{Nom: "BmcInjoignable", Groupe: "materiel", Intervalle: Duree(time.Minute),
			Expr:        `up{job="bmc"} == 0`,
			Pour:        Duree(15 * time.Minute),
			Gravite:     Avertissement,
			Resume:      "Carte de gestion de {{ $labels.instance }} illisible",
			Description: "Le collecteur n'arrive plus à lire la carte (cause : page du collecteur, carte « Cartes de gestion »).",
			Note:        "SPEC § 199"}),
		// Schéma réseau, vue physique (SPEC § 214.6) : port d'un équipement
		// relevé en SNMP retombé sous sa vitesse habituelle. Sans relevé
		// SNMP, la règle ne voit rien.
		m(Regle{Nom: "LienPlusLent", Groupe: "collecteurs", Intervalle: Duree(5 * time.Minute),
			Expr:    exprLienPlusLent,
			Pour:    Duree(15 * time.Minute),
			Gravite: Avertissement,
			Resume:  "Port {{ $labels.ifName }} de {{ $labels.instance }} à {{ $value }} Mbit/s, plus lent que d'habitude",
			Description: "La vitesse négociée du port (ifHighSpeed, relevé SNMP) est plus basse que la plus haute " +
				"des 7 derniers jours, port branché : câble abîmé, prise mal enfoncée, appareil retombé en " +
				"100 Mbit/s. Après 7 jours, la nouvelle vitesse devient l'habitude et l'alerte s'arrête. Que " +
				"faire : changer le câble ou la prise ; le lien est en orange dans le schéma réseau (vue physique).",
			Note: "SPEC § 214.6"}),
		// Schéma réseau, hébergement (SPEC § 214.8) : instantané ESXi ou
		// point de contrôle Hyper-V gardé plus de 7 jours. Valeur : son âge
		// en secondes. Sans ESXi ni Hyper-V lus, la règle ne voit rien.
		m(Regle{Nom: "InstantaneAncien", Groupe: "hebergement", Intervalle: Duree(15 * time.Minute),
			Expr: `(time() - max by (instance, id) (mirador_invite_instantane_plus_ancien_horodatage)) ` +
				`* on (instance, id) group_left (nom, type, plateforme) topk by (instance, id) (1, mirador_invite_info) > 7 * 86400`,
			Gravite: Avertissement,
			Resume:  "{{ $labels.nom }} sur {{ $labels.instance }} garde un instantané depuis {{ $value | humanizeDuration }}",
			Description: "Un instantané (ESXi) ou point de contrôle (Hyper-V) n'est pas une sauvegarde : tant qu'il " +
				"existe, chaque écriture de la VM va dans un fichier à part qui grossit sans fin et la ralentit ; " +
				"il peut remplir la banque de données. Que faire : le supprimer (ou le fusionner) une fois le " +
				"changement validé ; un point de contrôle de « récupération » laissé par un logiciel de sauvegarde " +
				"se supprime aussi.",
			Note: "SPEC § 214.8"}),
		// Proxmox par l'agent (SPEC § 23.7) : invités lus dans les cgroups,
		// noms par l'assistant root. Sans nœud Proxmox, ces règles ne voient rien.
		m(Regle{Nom: "ProxmoxInviteCpuSature", Groupe: "proxmox",
			Expr: `max by (instance, id, type) (rate(mirador_pve_invite_cpu_secondes_total[5m])) ` +
				`/ max by (instance, id, type) (mirador_pve_invite_coeurs) ` +
				`* on (instance, id) group_left (nom) ` + infoInviteUnique + ` > 0.95`,
			Pour:    Duree(15 * time.Minute),
			Gravite: Avertissement,
			Resume:  "{{ $labels.nom }} ({{ $labels.id }}) sur {{ $labels.instance }} utilise {{ $value | humanizePercentage }} de ses cœurs depuis 15 min",
			Description: "Temps CPU de l'invité (cgroup) rapporté aux cœurs configurés. Ajouter des cœurs, ou chercher " +
				"le processus en cause dans l'invité.",
			Note: "SPEC § 23.7"}),
		m(Regle{Nom: "ProxmoxConteneurMemoireSaturee", Groupe: "proxmox",
			Expr: `max by (instance, id, type) (mirador_pve_invite_memoire_octets{type="lxc"}) ` +
				`/ max by (instance, id, type) (mirador_pve_invite_memoire_max_octets{type="lxc"}) ` +
				`* on (instance, id) group_left (nom) ` + infoInviteUnique + ` > 0.95`,
			Pour:    Duree(15 * time.Minute),
			Gravite: Avertissement,
			Resume:  "Le conteneur {{ $labels.nom }} ({{ $labels.id }}) sur {{ $labels.instance }} utilise {{ $value | humanizePercentage }} de sa mémoire",
			Description: "Mémoire du cgroup sans le cache inactif, rapportée à la mémoire configurée : le noyau va " +
				"tuer des processus dans le conteneur (OOM). Seulement les LXC : pour une VM, la mémoire vue de " +
				"l'hôte ne dit pas si l'invité manque de mémoire (installer l'agent dans la VM).",
			Note: "SPEC § 23.7"}),
		m(Regle{Nom: "ProxmoxListeInvitesIndisponible", Groupe: "proxmox", Intervalle: Duree(5 * time.Minute),
			Expr: `count by (instance) (mirador_pve_invite_en_marche) ` +
				`unless on (instance) count by (instance) (mirador_pve_invite_info)`,
			Pour:    Duree(30 * time.Minute),
			Gravite: Avertissement,
			Resume:  "{{ $labels.instance }} : invités en marche, mais pas de liste ni de noms (assistant root)",
			Description: "L'assistant root ne lit pas /etc/pve : trop ancien (relancer le script, ou attendre sa mise " +
				"à jour automatique), ou erreur (voir root.json, champ « erreurs »). Les tableaux n'ont alors pas les noms.",
			Note: "SPEC § 23.7"}),
		// Cluster Proxmox (SPEC § 408) : ce que voit chaque nœud ; une seule
		// alerte par cluster. Un nœud sans quorum voit tous les autres hors
		// ligne : son avis sur eux est écarté.
		m(Regle{Nom: "ProxmoxQuorumPerdu", Groupe: "proxmox",
			Expr:    `count by (cluster) (mirador_pve_cluster_quorum == 0)`,
			Pour:    Duree(2 * time.Minute),
			Gravite: Critique,
			Resume:  "Cluster Proxmox {{ $labels.cluster }} : quorum perdu sur {{ $value }} nœud(s)",
			Description: "Trop de nœuds manquent : /etc/pve passe en lecture seule, plus aucune VM ne démarre, et avec la haute disponibilité " +
				"les nœuds concernés redémarrent. Que faire : rallumer les nœuds arrêtés, vérifier le réseau entre eux ; « pvecm status » dit qui manque.",
			Note: "SPEC § 408"}),
		m(Regle{Nom: "ProxmoxNoeudHorsCluster", Groupe: "proxmox",
			Expr:    `min by (cluster, noeud) (mirador_pve_noeud_en_ligne and on (instance) mirador_pve_cluster_quorum == 1) == 0`,
			Pour:    Duree(10 * time.Minute),
			Gravite: Avertissement,
			Resume:  "Le nœud {{ $labels.noeud }} est sorti du cluster Proxmox {{ $labels.cluster }}",
			Description: "Les autres nœuds ne le voient plus : machine arrêtée, réseau du cluster coupé, ou service corosync arrêté. " +
				"Un nœud de moins rapproche de la perte du quorum. Sur ce nœud : « systemctl status corosync pve-cluster ».",
			Note: "SPEC § 408"}),
		m(Regle{Nom: "ProxmoxReplicationEnEchec", Groupe: "proxmox",
			Expr: `max by (instance, id, cible) (mirador_pve_replication_echecs) ` +
				`* on (instance, id) group_left (nom) ` + infoInviteUnique + ` > 1`,
			Pour:    Duree(5 * time.Minute),
			Gravite: Avertissement,
			Resume:  "La réplication de {{ $labels.nom }} ({{ $labels.id }}) vers {{ $labels.cible }} échoue depuis {{ $value }} essais",
			Description: "La copie sur l'autre nœud vieillit : en cas de panne, les derniers changements seraient perdus. " +
				"Raison exacte : dans Proxmox, l'invité, « Réplication », bouton « Journal ». Causes courantes : nœud cible éteint, stockage plein.",
			Note: "SPEC § 408"}),
		// DHCP (SPEC § 409) : place dans les plages de Leazone, et serveurs
		// qui répondent alors que personne ne les a confirmés.
		m(Regle{Nom: "DhcpPlagePresquePleine", Groupe: "reseau", Intervalle: Duree(5 * time.Minute),
			Expr:    exprPlaceDHCP + ` > 0.9 < 1`,
			Pour:    Duree(30 * time.Minute),
			Gravite: Avertissement,
			Resume:  "Plage DHCP {{ $labels.nom }} ({{ $labels.reseau }}) presque pleine : {{ $value | humanizePercentage }} des adresses prises",
			Description: "Bientôt, un appareil qui se branche n'aura plus d'adresse. Que faire : agrandir la plage, ou raccourcir la durée des baux " +
				"(réseau d'invités, téléphones qui changent d'adresse). Page IPAM : qui tient les adresses.",
			Note: "SPEC § 409"}),
		m(Regle{Nom: "DhcpPlagePleine", Groupe: "reseau", Intervalle: Duree(5 * time.Minute),
			Expr:    exprPlaceDHCP + ` >= 1`,
			Pour:    Duree(10 * time.Minute),
			Gravite: Critique,
			Resume:  "Plage DHCP {{ $labels.nom }} ({{ $labels.reseau }}) pleine",
			Description: "Toutes les adresses sont données : un nouvel appareil n'aura pas de réseau. Agrandir la plage, ou raccourcir la durée des baux. " +
				"Beaucoup de baux d'un coup, avec des adresses MAC au hasard : peut-être une attaque.",
			Note: "SPEC § 409"}),
		m(Regle{Nom: "DhcpServeurInconnu", Groupe: "reseau",
			Expr: `max by (instance, collecteur, serveur, interface, passerelle, dns) (mirador_dhcp_serveur_vu) ` +
				`unless on (collecteur, serveur) ` + MetriqueDHCPConnu +
				` unless on (collecteur, serveur) last_over_time(mirador_dhcp_serveur_leazone[2h])`,
			Gravite: Critique,
			Resume:  "Serveur DHCP inconnu sur le réseau : {{ $labels.serveur }} (vu par {{ $labels.collecteur }}, {{ $labels.interface }})",
			Description: "Il distribue des adresses avec la passerelle {{ $labels.passerelle }} et le DNS {{ $labels.dns }} : les appareils qui l'écoutent perdent " +
				"le réseau, ou passent par lui. Souvent une box ou un routeur Wi-Fi branché par erreur, parfois une attaque. " +
				"Si c'est le vôtre : page IPAM, « C'est le mien ». Sinon : retrouver sa prise avec son adresse MAC et le débrancher.",
			Note: "SPEC § 409"}),
		// Certificat du syslog d'un collecteur (SPEC § 23.14) : renouvelé
		// seul 30 jours avant l'échéance ; alerte s'il reste moins de 14 jours
		// (moins pour un certificat court, SPEC § 391) ou si le dernier essai a
		// échoué.
		m(Regle{Nom: "CertificatSyslogBientotExpire", Groupe: "collecteurs", Intervalle: Duree(15 * time.Minute),
			Expr:        exprCertificatSyslog,
			Pour:        Duree(time.Hour),
			Gravite:     Avertissement,
			Resume:      resumeCertificatSyslog,
			Description: descrCertificatSyslog,
			Note:        "SPEC § 23.14"}),
		m(Regle{Nom: "CertificatSyslogRenouvellementEchoue", Groupe: "collecteurs", Intervalle: Duree(15 * time.Minute),
			Expr:    `mirador_collecteur_certificat_echec == 1`,
			Pour:    Duree(time.Hour),
			Gravite: Avertissement,
			Resume:  "{{ $labels.instance }} : certificat du syslog non obtenu (ACME / deSEC)",
			Description: "Dernier essai en échec (jeton deSEC, zone, nom du certificat, Let's Encrypt) : le message est sur " +
				"la page du collecteur. Nouvel essai toutes les 6 h, ou « Renouveler maintenant ».",
			Note: "SPEC § 23.14"}),
		// Services attendus par un modèle de surveillance (SPEC § 24.7) : un
		// service en échec ou arrêté est déjà signalé par les règles des
		// services ; ici, le service n'existe pas (pas installé, désinstallé,
		// ou nom faux dans le modèle).
		m(Regle{Nom: "ServiceDuModeleAbsent", Groupe: "modeles", Intervalle: Duree(5 * time.Minute),
			Expr: `max by (instance, name, modele) (mirador_modele_service) ` +
				`unless on (instance, name) node_systemd_unit_state`,
			Pour:    Duree(15 * time.Minute),
			Gravite: Avertissement,
			Resume:  "{{ $labels.name }} (modèle {{ $labels.modele }}) n'existe pas sur {{ $labels.instance }}",
			Description: "Le modèle attend ce service, mais l'agent ne le voit pas : service pas installé ou " +
				"désinstallé, ou nom faux dans la liste du modèle (Machines › Modèles). Aussi si la collecte systemd " +
				"est coupée pour cette machine.",
			Note: "SPEC § 24.7"}),
		// Sondes de services (SPEC § 48) : HTTP, TCP, ping, DNS, depuis le
		// collecteur ou le serveur. Deux essais ratés de suite, quel que soit
		// le rythme de la sonde (SPEC § 244) : compté dans l'expression.
		m(Regle{Nom: "SondeEnEchec", Groupe: "sondes", Intervalle: Duree(30 * time.Second),
			Expr:        ExprSondeEnEchec,
			Gravite:     Critique,
			Resume:      resumeSondeEnEchec,
			Description: descrSondeEnEchec}),
		m(Regle{Nom: "SondeLente", Groupe: "sondes",
			Expr:        ExprSondeLente,
			Pour:        Duree(5 * time.Minute),
			Gravite:     Avertissement,
			Resume:      "Sonde {{ $labels.sonde }} lente depuis 5 min ({{ $labels.cible }})",
			Description: "Le service répond, mais plus lentement que le seuil réglé pour la sonde (page Sondes)."}),
		// Certificat du site d'une sonde HTTPS (SPEC § 81) : seulement si la
		// case est cochée sur la sonde (le nombre de jours vient d'elle).
		m(Regle{Nom: "SondeCertificatBientotExpire", Groupe: "sondes", Intervalle: Duree(15 * time.Minute),
			Expr:        ExprSondeCertificat,
			Pour:        Duree(time.Hour),
			Gravite:     Avertissement,
			Resume:      resumeSondeCertificat,
			Description: descrSondeCertificat,
			Note:        "SPEC § 81"}),
		// Applications (SPEC § 50, appelées « services » jusqu'au 19/11,
		// § 65) : état calculé chaque minute par le serveur. La série et son
		// étiquette gardent le nom « service » (interne).
		m(Regle{Nom: "ApplicationEnPanne", Groupe: "services",
			Expr:        `max by (service) (mirador_service_etat) == 2`,
			Pour:        Duree(2 * time.Minute),
			Gravite:     Critique,
			Resume:      textesApplication["ApplicationEnPanne"][0],
			Description: textesApplication["ApplicationEnPanne"][1]}),
		m(Regle{Nom: "ApplicationDegradee", Groupe: "services",
			Expr:        `max by (service) (mirador_service_etat) == 1`,
			Pour:        Duree(10 * time.Minute),
			Gravite:     Avertissement,
			Resume:      textesApplication["ApplicationDegradee"][0],
			Description: textesApplication["ApplicationDegradee"][1]}),
		// Tâches planifiées suivies (SPEC § 80) : timers systemd, conteneurs
		// ponctuels, sauvegardes Proxmox, signal « ping ». Gravité choisie
		// par tâche : une règle par gravité.
		m(Regle{Nom: "TacheEnEchec", Groupe: "taches",
			Expr:        exprTacheEchec,
			Gravite:     Avertissement,
			Resume:      resumeTacheEchec,
			Description: descrTacheEchec}),
		m(Regle{Nom: "TacheEnEchecCritique", Groupe: "taches",
			Expr:        exprTacheEchecCritique,
			Gravite:     Critique,
			Resume:      resumeTacheEchec,
			Description: descrTacheEchec}),
		m(Regle{Nom: "TacheEnRetard", Groupe: "taches",
			Expr:        exprTacheRetard,
			Gravite:     Avertissement,
			Resume:      resumeTacheRetard,
			Description: descrTacheRetard}),
		m(Regle{Nom: "TacheEnRetardCritique", Groupe: "taches",
			Expr:        exprTacheRetardCritique,
			Gravite:     Critique,
			Resume:      resumeTacheRetard,
			Description: descrTacheRetard}),
		// Sauvegardes Proxmox VE en échec (SPEC § 201) : active d'office, sans
		// avoir à « suivre » la tâche. Une alerte par VM / conteneur en échec
		// (étiquettes vm, nom) ; travail en échec sans détail par VM
		// (stockage injoignable…) : une alerte pour le travail. Tâche suivie :
		// rien ici, TacheEnEchec* parle déjà (pas de doublon).
		m(Regle{Nom: "SauvegardeProxmoxEnEchec", Groupe: "taches",
			Expr:    ExprSauvegardeProxmoxEnEchec,
			Gravite: Critique,
			Resume:  "Sauvegarde Proxmox en échec sur {{ $labels.instance }}{{ if $labels.vm }} : {{ $labels.vm }} {{ $labels.nom }}{{ else }} ({{ $labels.tache }}){{ end }}",
			Description: "La dernière sauvegarde vzdump a échoué. Cause et historique : Tâches planifiées. " +
				"L'alerte se ferme à la prochaine sauvegarde réussie."}),
		// Proxmox Backup Server (SPEC § 198) : groupe (vm/100, ct/105…) sans
		// nouvelle sauvegarde depuis 36 h. Au-delà de 8 jours, le groupe est
		// pris pour abandonné (VM supprimée) : plus d'alerte, il reste
		// visible sur la fiche du PBS.
		m(Regle{Nom: "SauvegardePBSAncienne", Groupe: "taches", Intervalle: Duree(5 * time.Minute),
			Expr: `(time() - mirador_pbs_groupe_derniere_timestamp_seconds) > 36 * 3600 ` +
				`and (time() - mirador_pbs_groupe_derniere_timestamp_seconds) < 8 * 86400`,
			Pour:    Duree(30 * time.Minute),
			Gravite: Avertissement,
			Resume:  "Pas de sauvegarde de {{ $labels.groupe }} depuis {{ $value | humanizeDuration }} sur {{ $labels.instance }} (datastore {{ $labels.datastore }})",
			Description: "Dernier instantané complet du groupe dans le datastore Proxmox Backup Server, lu par l'agent du PBS. " +
				"Sauvegarde hebdomadaire : allonger le seuil avec « Régler », ou désactiver la règle."}),
		// Veeam Backup & Replication et Commvault (SPEC § 257), lus par un
		// collecteur : serveur illisible, dépôt presque plein ou hors ligne.
		// Les travaux eux-mêmes sont des tâches (règles des tâches suivies).
		m(Regle{Nom: "SauvegardeAPIIllisible", Groupe: "taches", Intervalle: Duree(time.Minute),
			Expr:        `up{job="sauvegardes_api"} == 0`,
			Pour:        Duree(30 * time.Minute),
			Gravite:     Avertissement,
			Resume:      "Serveur de sauvegarde {{ $labels.instance }} ({{ $labels.logiciel }}) illisible",
			Description: "Le collecteur n'arrive plus à lire l'API du serveur de sauvegarde : les travaux ne sont plus suivis (cause : page du collecteur, carte « Serveurs de sauvegarde »).",
			Note:        "SPEC § 257"}),
		m(Regle{Nom: "DepotSauvegardePlein", Groupe: "taches", Intervalle: Duree(5 * time.Minute),
			Expr: `mirador_depot_octets{type="libre"} / ignoring (type) mirador_depot_octets{type="total"} < 0.1 ` +
				`and ignoring (type) mirador_depot_octets{type="total"} > 0`,
			Pour:        Duree(30 * time.Minute),
			Gravite:     Avertissement,
			Resume:      "Dépôt {{ $labels.depot }} de {{ $labels.instance }} presque plein ({{ $value | humanizePercentage }} libres)",
			Description: "Place libre du dépôt (Veeam) ou du pool de stockage (Commvault), lue par l'API du serveur de sauvegarde. Plein, les prochaines sauvegardes échouent.",
			Note:        "SPEC § 257"}),
		m(Regle{Nom: "DepotSauvegardeHorsLigne", Groupe: "taches", Intervalle: Duree(5 * time.Minute),
			Expr:        `mirador_depot_en_ligne == 0`,
			Pour:        Duree(15 * time.Minute),
			Gravite:     Critique,
			Resume:      "Dépôt {{ $labels.depot }} de {{ $labels.instance }} hors ligne",
			Description: "Le serveur de sauvegarde voit le dépôt (ou le pool) hors ligne : les sauvegardes qui y vont échouent.",
			Note:        "SPEC § 257"}),
		// Anomalies des tâches suivies (SPEC § 95) : durée bien plus longue
		// que d'habitude, tâche qui tourne trop longtemps, sauvegarde d'une
		// VM bien plus petite que la fois d'avant.
		m(Regle{Nom: "TacheAnormale", Groupe: "taches",
			Expr:        `mirador_tache_anomalie == 1`,
			Gravite:     Avertissement,
			Resume:      "Tâche {{ $labels.tache }} sur {{ $labels.instance }} : {{ $labels.quoi }}",
			Description: "La dernière exécution sort de l'habitude (durée 3 fois plus longue, ou sauvegarde d'une VM 2 fois plus petite que la fois d'avant). Détail : Tâches planifiées."}),
		// Habitudes (SPEC § 190) : CPU, mémoire, réseau ou disque bien
		// au-dessus de ce qui est habituel à cette heure-ci (14 derniers
		// jours) ; réseau bien en dessous. Séries écrites par le serveur
		// (mirador_habitude_*) ; rien avant ~5 jours d'historique. Gravité
		// « info » : un écart à l'habitude n'est pas une panne.
		m(Regle{Nom: "Inhabituel", Groupe: "hote",
			Expr:    `max by (instance, mesure) (mirador_habitude_valeur) > on (instance, mesure) max by (instance, mesure) (mirador_habitude_haut)`,
			Pour:    Duree(30 * time.Minute),
			Gravite: Info,
			Resume:  "{{ $labels.mesure }} inhabituel pour cette heure-ci sur {{ $labels.instance }}",
			Description: "Moyenne des 15 dernières minutes bien au-dessus de ce qui est habituel à cette heure-ci " +
				"(14 derniers jours). Zone grise des courbes CPU et Mémoire de la fiche machine : l'habitude. " +
				"Voir aussi « Changements avant l'alerte »."}),
		m(Regle{Nom: "InhabituelBas", Groupe: "hote",
			Expr:    `min by (instance, mesure) (mirador_habitude_valeur) < on (instance, mesure) min by (instance, mesure) (mirador_habitude_bas)`,
			Pour:    Duree(30 * time.Minute),
			Gravite: Info,
			Resume:  "{{ $labels.mesure }} inhabituellement bas pour cette heure-ci sur {{ $labels.instance }}",
			Description: "Trafic réseau sous le quart de son niveau habituel le plus bas à cette heure-ci " +
				"(14 derniers jours) : service arrêté, lien coupé ?"}),
		// VM ou conteneur d'un nœud Proxmox qu'aucun travail de sauvegarde
		// planifié ne couvre (SPEC § 95, lu par l'assistant root ; seulement
		// sur un nœud qui a au moins un travail de sauvegarde).
		m(Regle{Nom: "VMSansSauvegarde", Groupe: "taches",
			Expr:        ExprVMSansSauvegarde, // sauf les invités exclus dans l'interface (retour du 25/11)
			Pour:        Duree(2 * time.Hour),
			Gravite:     Avertissement,
			Resume:      "{{ $labels.id }} {{ $labels.nom }} n'est dans aucune sauvegarde planifiée ({{ $labels.instance }})",
			Description: "Aucun travail de Datacenter › Sauvegarde ne couvre cette VM ou ce conteneur (ni « tout », ni sa liste, ni son pool). L'ajouter à un travail ; s'il n'a pas à l'être (le PBS lui-même…), « Ne pas surveiller » sur cette alerte ou dans Sauvegardes › Couverture."}),
		// Machine muette (SPEC § 167) : posée pour toute installation (avant,
		// seulement par l'import des règles de l'ancienne stack). Même
		// expression que la règle importée corrigée (SPEC § 45) : alerte en
		// 1 à 2 minutes, et toujours ouverte après 24 h sans aucune donnée.
		// Une base qui a déjà « AgentMuet » (import) la garde telle quelle.
		m(Regle{Nom: "AgentMuet", Groupe: "hote", Intervalle: Duree(30 * time.Second),
			Expr:        ExprAgentMuet, // seuil de deux relevés (SPEC § 245)
			Gravite:     Critique,
			Resume:      resumeAgentMuet,
			Description: descrAgentMuet,
			Note:        "SPEC § 167 : posée par défaut pour toutes les installations"}),
		m(Regle{Nom: "SauvegardeTropAncienne", Groupe: "mirador",
			Expr:    `time() - mirador_sauvegarde_derniere_reussie_timestamp_seconds > 26 * 3600`,
			Pour:    Duree(10 * time.Minute),
			Gravite: Avertissement,
			Resume:  "Dernière sauvegarde réussie il y a {{ $value | humanizeDuration }}",
			Description: "Une sauvegarde est planifiée chaque nuit, et aucune n'a réussi depuis. Voir la commande " +
				"« sauvegardes » du serveur."}),
		m(Regle{Nom: "SauvegardeEnEchec", Groupe: "mirador",
			Expr:    `mirador_sauvegarde_derniere_en_echec == 1`,
			Gravite: Avertissement,
			Resume:  "La dernière sauvegarde a échoué",
			Description: "Le détail de l'erreur est dans l'historique (commande « sauvegardes »). L'alerte se termine " +
				"à la prochaine sauvegarde réussie."}),
		m(Regle{Nom: "SauvegardeIllisible", Groupe: "mirador",
			Expr:    `mirador_sauvegarde_illisible == 1`,
			Gravite: Critique,
			Resume:  "La dernière sauvegarde de Mirador ne se relit pas",
			Description: "Chaque semaine, Mirador relit en entier sa dernière sauvegarde. Celle-ci est abîmée : elle ne pourrait pas être restaurée. " +
				"Vérifier le disque du serveur (smartctl, journal du noyau), puis lancer « Sauvegarder maintenant ». La nouvelle est relue aussitôt : " +
				"l'alerte se ferme si elle est bonne.",
			Note: "SPEC § 520"}),
		m(Regle{Nom: "CopieDistanteIllisible", Groupe: "mirador",
			Expr:    `mirador_sauvegarde_copie_illisible == 1`,
			Gravite: Critique,
			Resume:  "La copie de sauvegarde sur {{ $labels.destination }} ne se relit pas",
			Description: "Une fois par mois, Mirador télécharge et relit sa dernière copie distante. Celle-ci est abîmée ou absente : " +
				"elle ne servirait à rien si le serveur était perdu. Vérifier la destination (disque, place, règle qui efface les fichiers), puis lancer " +
				"« Sauvegarder maintenant ». La nouvelle copie est relue aussitôt : l'alerte se ferme si elle est bonne.",
			Note: "SPEC § 532"}),
		m(Regle{Nom: "ListeBlocagePlusLue", Groupe: "mirador",
			Expr:    `mirador_blocage_lecture_retard == 1`,
			Gravite: Avertissement,
			Resume:  "{{ $labels.lecteur }} ne lit plus la liste de blocage",
			Description: "Aucune lecture depuis au moins 3 h (ou 4 fois son rythme habituel). Le pare-feu garde l'ancienne liste. " +
				"Sur un VPS : systemctl status mirador-blocage.service. Machine arrêtée pour de bon : « Ne plus suivre » dans " +
				"Flux bloqués › Liste de blocage.",
			Note: "SPEC § 326"}),
		m(Regle{Nom: "ServeurDisqueSeRemplitVite", Groupe: "mirador", Intervalle: Duree(5 * time.Minute),
			Expr:        exprServeurDisque,
			Pour:        Duree(30 * time.Minute),
			Gravite:     Avertissement,
			Resume:      resumeServeurDisque,
			Description: descrServeurDisque}),
		m(Regle{Nom: "HorlogeDecalee", Groupe: "mirador",
			Expr:    `abs(mirador_machine_decalage_horloge_secondes) > 60`,
			Pour:    Duree(10 * time.Minute),
			Gravite: Avertissement,
			Resume:  "L'horloge de {{ $labels.instance }} est décalée de {{ $value | humanizeDuration }}",
			Description: "Écart mesuré à chaque envoi de l'agent. Au-delà de 10 min, les données sont refusées. " +
				"Vérifier NTP (timedatectl) sur la machine."}),
		// Avant l'écart (SPEC § 410) : la machine ne reçoit plus l'heure.
		m(Regle{Nom: "HeureNonSynchronisee", Groupe: "mirador",
			Expr:    exprHeure,
			Pour:    Duree(30 * time.Minute),
			Gravite: Avertissement,
			Resume:  resumeHeure, Description: descrHeure,
			Note: "SPEC § 410 et 426"}),
		m(Regle{Nom: "MiseAJourAgentEchouee", Groupe: "mirador",
			Expr:    `mirador_machine_maj_echec == 1`,
			Pour:    Duree(30 * time.Minute), // SPEC § 61 : pas d'alerte pour une vérification ratée une fois
			Gravite: Avertissement,
			Resume:  "La mise à jour de l'agent a échoué sur {{ $labels.instance }} (version {{ $labels.version }})",
			Description: "L'agent est revenu à sa version précédente. Cette version ne sera pas retentée sur cette " +
				"machine."}),
		// Agent ou collecteur qui s'arrête tout seul (SPEC § 559) : la série
		// n'existe que sur les machines touchées.
		m(Regle{Nom: "AgentPlanteEnBoucle", Groupe: "mirador",
			Expr:        `mirador_machine_agent_arrets_heure >= 3`,
			Gravite:     Avertissement,
			Resume:      "{{ $labels.programme }} s'arrête sans cesse sur {{ $labels.instance }} ({{ $value | humanize }} fois en 1 h)",
			Description: "Personne ne l'a demandé. Il attend 5 minutes avant chaque nouvel essai : pendant ce temps, la machine n'est plus surveillée. La cause est sur la fiche de la machine, onglet Activité.",
			Note:        "SPEC § 559"}),
		// Expiration des noms de domaine (demande du 27/11) : une alerte par
		// domaine principal, 30 jours puis 7 jours avant.
		m(Regle{Nom: "DomaineExpireBientot", Groupe: "securite", Intervalle: Duree(time.Hour),
			Expr:        exprDomaineExpire,
			Gravite:     Avertissement,
			Resume:      resumeDomaineExpire,
			Description: descrDomaineExpire,
			Note:        "Demande du 27/11"}),
		m(Regle{Nom: "DomaineExpireTresBientot", Groupe: "securite", Intervalle: Duree(time.Hour),
			Expr:        `(max by (domaine) (last_over_time(mirador_domaine_expiration_timestamp_seconds[2h])) - time()) / 86400 < 7`,
			Gravite:     Critique,
			Resume:      resumeDomaineExpire,
			Description: "Tous les sous-domaines (sites, messagerie) s'arrêteront à l'expiration. Renouveler tout de suite.",
			Note:        "Demande du 27/11"}),
		// Contrats, licences, abonnements écrits à la main (SPEC § 500) : la
		// série n'existe que du jour du rappel à 7 jours après la date.
		m(Regle{Nom: "EcheanceProche", Groupe: "mirador", Intervalle: Duree(time.Hour),
			Expr:    `min by (nom, genre) (last_over_time(mirador_echeance_proche_jours[10m]))`,
			Gravite: Avertissement,
			Resume:  "Échéance de « {{ $labels.nom }} » {{ if lt $value 1.0 }}arrivée{{ else }}dans {{ $value | humanize }} jour(s){{ end }}",
			Description: "Contrat, licence ou abonnement écrit à la main sur la page Échéances. Une fois renouvelé, y mettre la nouvelle date : " +
				"l'alerte se ferme toute seule.",
			Note: "SPEC § 500"}),
		// Événements de sécurité (jusqu'aux alertes sur les logs) : la série est
		// écrite par le serveur pendant 24 h (ou une heure). Quand elle
		// s'arrête, l'événement est passé : l'alerte se ferme, même si la
		// machine est muette (Absence, revue du 25/12). Règles déjà en base :
		// voir reglesEvenement.
		// Connexion SSH depuis une adresse nouvelle (demande du 27/11) : série
		// écrite par le serveur 24 h, ou jusqu'à « C'est moi » sur l'alerte.
		m(Regle{Nom: "SshAdresseNouvelle", Groupe: "securite", Absence: AbsenceFermer,
			Expr:    `max by (instance, adresse, utilisateur) (mirador_ssh_adresse_nouvelle) == 1`,
			Gravite: Avertissement,
			Resume:  "Connexion SSH depuis une adresse nouvelle sur {{ $labels.instance }} : {{ $labels.utilisateur }} depuis {{ $labels.adresse }}",
			Description: "Adresse publique jamais vue sur cette machine depuis 90 jours (lue par l'agent dans le journal de sshd). " +
				"Si c'est vous : « C'est moi » sur l'alerte. Sinon : vérifier les connexions (last, journalctl -u ssh).",
			Note: "Demande du 27/11 : adresses du LAN ignorées"}),
		// Mot de passe trouvé ? (SPEC § 343) : une adresse rate au moins
		// 10 connexions sur le parc, puis entre.
		m(Regle{Nom: "SshReussiApresEchecs", Groupe: "securite", Absence: AbsenceFermer,
			Expr:    `max by (instance, adresse, utilisateur) (mirador_ssh_reussi_apres_echecs) >= 10`,
			Gravite: Critique,
			Resume:  "SSH : {{ $labels.adresse }} est entrée sur {{ $labels.instance }} ({{ $labels.utilisateur }}) après {{ $value | humanize }} essais ratés",
			Description: "Cette adresse a raté beaucoup de connexions SSH sur le parc, aujourd'hui ou hier, puis une a réussi : " +
				"mot de passe peut-être trouvé. Si c'est vous : « C'est moi » sur l'alerte. Sinon : couper la session, " +
				"changer le mot de passe du compte, regarder ce qui a été fait (last, journalctl -u ssh).",
			Note: "SPEC § 343 : adresses du LAN et adresses connues ignorées"}),
		// Failles déjà exploitées (SPEC § 344) : seulement si « Failles
		// corrigées par les mises à jour » est activé (Réglages › Fonctions).
		// L'alerte se ferme dès que plus aucune mise à jour de sécurité
		// n'attend, sans attendre le tour suivant (une heure).
		m(Regle{Nom: "FailleExploiteeACorriger", Groupe: "securite", Intervalle: Duree(5 * time.Minute),
			Expr:    `max by (instance) (mirador_cve_exploitees) > 0 and on (instance) max by (instance) (apt_upgrades_security_pending) > 0`,
			Pour:    Duree(time.Hour), // le temps des mises à jour automatiques
			Gravite: Avertissement,
			Resume:  "{{ $value | humanize }} faille(s) déjà utilisée(s) par des attaquants à corriger sur {{ $labels.instance }}",
			Description: "Une mise à jour en attente corrige une faille de la liste publique de la CISA (failles réellement exploitées). " +
				"À installer en premier : page de la machine, onglet Système, bloc Paquets.",
			Note: "SPEC § 344"}),
		// Comptes et droits, lus dans les logs (SPEC § 345) ; série tenue 24 h.
		m(Regle{Nom: "CompteModifie", Groupe: "securite", Absence: AbsenceFermer,
			Expr:    `max by (instance, detail) (mirador_cyber_changement{type="compte"}) == 1`,
			Gravite: Avertissement,
			Resume:  "{{ $labels.detail }} ({{ $labels.instance }})",
			Description: "Lu dans les logs de la machine (useradd, userdel, passwd). Les comptes de service créés par les paquets " +
				"ne sont pas signalés. Si ce n'est ni vous ni un outil d'installation : regarder qui était connecté (last).",
			Note: "SPEC § 345"}),
		m(Regle{Nom: "DroitsAdminDonnes", Groupe: "securite", Absence: AbsenceFermer,
			Expr:    `max by (instance, detail) (mirador_cyber_changement{type="droits"}) == 1`,
			Gravite: Avertissement,
			Resume:  "Droits d'administration : {{ $labels.detail }} ({{ $labels.instance }})",
			Description: "Un compte a reçu de quoi devenir root (groupes sudo, wheel, docker, lxd, libvirt, disk…, ou UID 0). " +
				"Si ce n'est pas vous : le retirer du groupe (gpasswd -d compte groupe) et regarder ce qu'il a fait.",
			Note: "SPEC § 345"}),
		m(Regle{Nom: "SudoRefuse", Groupe: "securite", Absence: AbsenceFermer,
			Expr: `max by (instance, utilisateur) (mirador_cyber_sudo_refus{motif="interdit"}) >= 1 or ` +
				`max by (instance, utilisateur) (mirador_cyber_sudo_refus{motif="mot_de_passe"}) >= 6`,
			Gravite: Avertissement,
			Resume:  "sudo refusé à {{ $labels.utilisateur }} sur {{ $labels.instance }} ({{ $value | humanize }} essai(s) dans l'heure)",
			Description: "Compte sans droit sudo, commande pas permise, ou six mots de passe faux dans l'heure. Un compte de service " +
				"(www-data…) qui essaie sudo : programme sans doute détourné.",
			Note: "SPEC § 345"}),
		// Fichiers sensibles (SPEC § 346) : empreintes envoyées par l'agent.
		m(Regle{Nom: "FichierSensibleModifie", Groupe: "securite", Absence: AbsenceFermer,
			Expr:    `max by (instance, detail) (mirador_cyber_changement{type="fichier"}) == 1`,
			Gravite: Avertissement,
			Resume:  "{{ $labels.detail }} ({{ $labels.instance }})",
			Description: "Comptes, clés SSH autorisées, droits sudo, réglages du serveur SSH, mots de passe (PAM), ou un dossier choisi par vous. Si ce n'est ni vous ni une mise à jour : " +
				"comparer avec une sauvegarde, et retirer ce qui n'a rien à y faire.",
			Note: "SPEC § 346"}),
		m(Regle{Nom: "TacheSystemeModifiee", Groupe: "securite", Absence: AbsenceFermer,
			Expr:    `max by (instance, detail) (mirador_cyber_changement{type="tache"}) == 1`,
			Gravite: Info,
			Resume:  "{{ $labels.detail }} ({{ $labels.instance }})",
			Description: "Tâche cron, service systemd ou fichier lancé au démarrage. Un logiciel installé ou mis à jour en pose parfois. " +
				"Si ce n'est ni vous ni une mise à jour : lire le fichier, un intrus s'en sert pour garder un accès.",
			Note: "SPEC § 366"}),
		// Traces de piratage (SPEC § 512) : vues par l'assistant root.
		m(Regle{Nom: "TraceDePiratage", Groupe: "securite", Absence: AbsenceFermer,
			Expr:    `max by (instance, genre, detail) (mirador_cyber_trace{genre!="efface"}) == 1`,
			Gravite: Avertissement,
			Resume:  "{{ $labels.detail }} ({{ $labels.instance }})",
			Description: "Peut-être une trace de piratage. Regarder ce que c'est avant d'arrêter ou d'effacer quoi que ce soit. " +
				"Normal chez vous : page Cybersécurité, « C'est voulu » ; l'alerte se ferme et ne revient plus.",
			Note: "SPEC § 512"}),
		m(Regle{Nom: "ProgrammeEfface", Groupe: "securite", Absence: AbsenceFermer,
			Expr:    `max by (instance, genre, detail) (mirador_cyber_trace{genre="efface"}) == 1`,
			Pour:    Duree(time.Hour),
			Gravite: Info,
			Resume:  "{{ $labels.detail }} ({{ $labels.instance }})",
			Description: "Souvent une mise à jour qui a déplacé le programme : le redémarrer. " +
				"Sinon, quelqu'un a effacé son fichier après l'avoir lancé.",
			Note: "SPEC § 512"}),
		m(Regle{Nom: "DroitsRootNouveau", Groupe: "securite", Absence: AbsenceFermer,
			Expr:    `max by (instance, detail) (mirador_cyber_changement{type="suid"}) == 1`,
			Gravite: Avertissement,
			Resume:  "{{ $labels.detail }} ({{ $labels.instance }})",
			Description: "Celui qui lance ce fichier devient root (droit « SUID »). Un paquet installé en pose parfois. " +
				"Si ce n'est pas le cas : « chmod u-s fichier », puis chercher qui l'a posé.",
			Note: "SPEC § 512"}),
		m(Regle{Nom: "PortInternetNouveau", Groupe: "securite",
			Expr:    `max by (adresse, port, service) (mirador_cyber_port_internet) == 1`,
			Gravite: Avertissement,
			Resume:  "Nouveau port joignable depuis Internet : {{ $labels.adresse }}, tcp/{{ $labels.port }} {{ $labels.service }}",
			Description: "Le serveur Mirador a pu s'y connecter, alors que ce port n'était pas ouvert au test d'avant. " +
				"Si ce n'est pas voulu : le fermer sur le pare-feu ou la box. Détail : page Cybersécurité, onglet Vu d'Internet.",
			Note: "SPEC § 367"}),
		m(Regle{Nom: "AdresseSurListeNoire", Groupe: "securite",
			Expr:    `max by (adresse) (mirador_cyber_adresse_listee) > 0`,
			Gravite: Avertissement,
			Resume:  "Votre adresse {{ $labels.adresse }} est sur une liste noire",
			Description: "Souvent le signe d'une machine piratée qui envoie du spam ; vos mails risquent d'être refusés. " +
				"Quelle liste, et où demander le retrait : page Cybersécurité, onglet Vu d'Internet. Trouver la cause avant de demander.",
			Note: "SPEC § 372"}),
		m(Regle{Nom: "DomaineServeursDNS", Groupe: "securite",
			Expr:    `max by (domaine) (mirador_domaine_ns_change) > 0`,
			Gravite: Critique,
			Resume:  "Les serveurs DNS de {{ $labels.domaine }} ont changé",
			Description: "Qui tient les serveurs DNS tient le domaine : site, mails, certificats. Avant et maintenant : page Domaines. " +
				"Si ce n'est pas vous : se connecter tout de suite chez le bureau d'enregistrement, remettre les bons serveurs, changer le mot de passe et activer la double authentification.",
			Note: "SPEC § 394 ; reste affichée 24 h"}),
		m(Regle{Nom: "DomaineRegistre", Groupe: "securite",
			Expr:    `max by (domaine, quoi) (mirador_domaine_registre_change) > 0`,
			Gravite: Critique,
			Resume:  "Registre du domaine {{ $labels.domaine }} : {{ $labels.quoi }}",
			Description: "Un domaine transféré ailleurs est perdu : site, mails, certificats. Détail : page Domaines. " +
				"Si ce n'est pas vous : se connecter tout de suite chez le bureau d'enregistrement, refuser le transfert, changer le mot de passe et remettre le verrou.",
			Note: "SPEC § 470 ; reste affichée 24 h"}),
		m(Regle{Nom: "DomaineAdresse", Groupe: "securite",
			Expr:    `max by (domaine) (mirador_domaine_adresse_change) > 0`,
			Gravite: Avertissement,
			Resume:  "Un site de {{ $labels.domaine }} mène à une adresse inconnue",
			Description: "Toutes les adresses d'un site ont changé, vers une qui n'est à aucune de vos machines. Souvent un nouvel hébergeur ou un CDN. " +
				"Si ce n'est pas vous, les visiteurs sont peut-être envoyés vers une copie du site : vérifier le DNS et son mot de passe. Avant et maintenant : page Domaines.",
			Note: "SPEC § 470 ; reste affichée 24 h"}),
		m(Regle{Nom: "CertificatInconnu", Groupe: "securite",
			Expr:    `max by (domaine, autorite) (mirador_certificat_inconnu) > 0`,
			Gravite: Avertissement,
			Resume:  "Certificat créé pour {{ $labels.domaine }} par {{ $labels.autorite }}, jamais vue pour ce domaine",
			Description: "Lu dans les journaux publics des certificats. Souvent un hébergeur ou un CDN qu'on vient d'ajouter. " +
				"Sinon, quelqu'un a pu se faire passer pour votre domaine : vérifier le DNS, puis demander à l'autorité d'annuler le certificat. Détail : page Domaines.",
			Note: "SPEC § 395 ; reste affichée 24 h, rien tant que la fonction est éteinte"}),
		// Messagerie (SPEC § 375 à 381) : séries absentes tant que rien n'est
		// réglé.
		m(Regle{Nom: "MailEnvoiInhabituel", Groupe: "securite",
			Expr:    `max by (serveur, compte) (mirador_mail_envoyes_heure) > 100`,
			Gravite: Avertissement,
			Resume:  "Beaucoup de mails envoyés par {{ $labels.compte }} : {{ $value }} destinataires en une heure",
			Description: "Si ce n'est ni une lettre d'information ni un programme connu, le mot de passe de cette boîte est sans doute volé : " +
				"le changer sur le serveur de messagerie. Détail : page Messagerie. Seuil réglable dans la règle.",
			Note: "SPEC § 375"}),
		m(Regle{Nom: "MailPicEnvoi", Groupe: "securite",
			Expr:    `max by (serveur, compte) (mirador_mail_pic) > 0`,
			Gravite: Avertissement,
			Resume:  "{{ $labels.compte }} envoie bien plus que d'habitude : {{ $value }} destinataires en une heure",
			Description: "Au moins trois fois sa plus grosse heure de la semaine. Si la personne ne l'explique pas, son mot de passe est sans doute volé : " +
				"le changer, et vider ses messages de la file. Détail : page Messagerie, onglet Protection.",
			Note: "SPEC § 378"}),
		m(Regle{Nom: "MailMotDePasseVole", Groupe: "securite",
			Expr:    `max by (serveur, compte, adresse) (mirador_mail_suspect) > 0`,
			Gravite: Critique,
			Resume:  "Boîte {{ $labels.compte }} : mot de passe peut-être volé",
			Description: "{{ $value }} mots de passe refusés, puis une ouverture réussie depuis {{ $labels.adresse }}, jamais vue pour cette boîte. " +
				"Demander à la personne ; sinon changer son mot de passe et vérifier ses règles de transfert. Détail : page Messagerie, onglet Protection.",
			Note: "SPEC § 378 ; reste affichée 24 h"}),
		m(Regle{Nom: "MailAttaque", Groupe: "securite",
			Expr:    `max by (serveur) (mirador_mail_attaque) > 0`,
			Gravite: Avertissement,
			Resume:  "{{ $labels.serveur }} : {{ $value }} mots de passe refusés en une heure, bien plus que d'habitude",
			Description: "Au moins 50 en une heure, et trois fois la plus grosse heure de la semaine d'avant. " +
				"Voir d'où ça vient, quelles boîtes sont visées, et bloquer : page Messagerie, onglet Protection.",
			Note: "SPEC § 486 ; reste affichée 24 h ; rien les deux premiers jours"}),
		m(Regle{Nom: "MailTransfertNouveau", Groupe: "securite",
			Expr:    `max by (serveur, compte, vers) (mirador_mail_transfert) > 0`,
			Gravite: Avertissement,
			Resume:  "{{ $labels.compte }} transfère maintenant ses mails à {{ $labels.vers }}",
			Description: "Une règle de tri de cette boîte envoie une copie dehors, à une adresse jamais vue. Demander à la personne : c'est ce que fait un pirate " +
				"après un vol de mot de passe. Sinon, changer son mot de passe et retirer la règle. Détail : page Messagerie, onglet Protection.",
			Note: "SPEC § 479 ; reste affichée 24 h ; rien la première semaine"}),
		m(Regle{Nom: "MailDNSChange", Groupe: "securite",
			Expr:        exprMailDNSChange,
			Gravite:     Info,
			Resume:      resumeMailDNSChange,
			Description: descrMailDNSChange,
			Note:        "SPEC § 378 ; reste affichée 24 h"}),
		m(Regle{Nom: "MailDMARCEchec", Groupe: "messagerie",
			Expr:    `max by (domaine) (mirador_mail_dmarc_echecs) > 0`,
			Gravite: Avertissement,
			Resume:  "Mails de {{ $labels.domaine }} envoyés par vos serveurs et recalés : {{ $value }}",
			Description: "D'après les rapports DMARC des trois derniers jours, ni SPF ni DKIM ne passent : ces mails finissent en indésirables ou sont refusés. " +
				"Quelle machine : page Messagerie, onglet Rapports.",
			Note: "SPEC § 381"}),
		m(Regle{Nom: "MailNomInverse", Groupe: "messagerie",
			Expr:    `max by (serveur, adresse) (mirador_mail_nom_inverse) > 0`,
			Gravite: Avertissement,
			Resume:  "{{ $labels.adresse }} n'a pas de bon nom inverse ({{ $labels.serveur }})",
			Description: "Gmail et d'autres refusent les mails d'une adresse sans nom inverse (PTR). À régler chez l'hébergeur de l'adresse, " +
				"pas dans votre DNS : lui donner le nom {{ $labels.serveur }}. Ensuite : page Domaines, « Relire maintenant ». Détail : page Messagerie, onglet État.",
			Note: "SPEC § 475"}),
		m(Regle{Nom: "MailCertificatExpire", Groupe: "messagerie",
			Expr:    `min by (serveur) (mirador_mail_certificat_bientot)`,
			Gravite: Avertissement,
			Resume:  "Certificat des ports mail de {{ $labels.serveur }} : {{ $value }} jours restants",
			Description: "Une fois expiré, les logiciels de messagerie ne se connectent plus. Le renouveler, puis relancer Postfix et Dovecot : " +
				"sans cela ils servent encore l'ancien. Ensuite : page Domaines, « Relire maintenant ». Quel port : page Messagerie, onglet État.",
			Note: "SPEC § 475 ; 14 jours avant, moins pour un certificat de quelques jours"}),
		// Tunnels Pangolin (SPEC § 411). Un serveur muet garde ses derniers
		// tunnels connus : une alerte en cours ne se ferme pas toute seule.
		m(Regle{Nom: "TunnelCoupe", Groupe: "reseau",
			Expr: `max by (serveur, site) (mirador_pangolin_tunnel) == 0`, Pour: Duree(5 * time.Minute),
			Gravite: Critique,
			Resume:  "Tunnel coupé vers {{ $labels.site }} ({{ $labels.serveur }})",
			Description: "Pangolin ne voit plus ce site depuis 5 minutes : ce qu'il publie n'est plus joignable de l'extérieur. " +
				"Sur le site : machine allumée, accès à Internet, et client Newt (ou WireGuard) en marche.",
			Note: "SPEC § 411"}),
		m(Regle{Nom: "PangolinIllisible", Groupe: "reseau",
			Expr: `max by (serveur) (mirador_pangolin_joignable) == 0`, Pour: Duree(15 * time.Minute),
			Gravite:     Avertissement,
			Resume:      "Le serveur Pangolin {{ $labels.serveur }} ne répond plus à Mirador",
			Description: "L'état de ses tunnels n'est plus connu. Raison exacte : page Tunnels. Serveur arrêté, API éteinte, ou clé retirée.",
			Note:        "SPEC § 411"}),
		// CrowdSec (SPEC § 504).
		m(Regle{Nom: "CrowdsecIllisible", Groupe: "securite",
			Expr: `max by (serveur) (mirador_crowdsec_joignable) == 0`, Pour: Duree(15 * time.Minute),
			Gravite: Avertissement,
			Resume:  "CrowdSec {{ $labels.serveur }} ne répond plus à Mirador",
			Description: "Ses alertes et ses bannissements ne sont plus à jour ici, et un CrowdSec arrêté ne détecte plus rien. " +
				"Raison exacte : page CrowdSec. Service arrêté, compte supprimé, ou adresse changée.",
			Note: "SPEC § 504"}),
		m(Regle{Nom: "CrowdsecSansAlerte", Groupe: "securite",
			Expr: `max by (serveur) (mirador_crowdsec_silence) > 0`, Pour: Duree(15 * time.Minute),
			Gravite: Avertissement,
			Resume:  "CrowdSec {{ $labels.serveur }} répond, mais ne détecte plus rien depuis un jour",
			Description: "D'habitude il y a au moins dix alertes par jour. Souvent, il ne lit plus les logs : fichier déplacé, conteneur recréé, agent arrêté. " +
				"Sur chaque machine : « cscli metrics » (les lignes lues doivent monter), et « cscli machines list » sur le serveur central.",
			Note: "SPEC § 504"}),
		m(Regle{Nom: "CrowdsecPic", Groupe: "securite",
			Expr:    `max by (serveur) (mirador_crowdsec_alertes_heure) > 30 and max by (serveur) (mirador_crowdsec_alertes_heure) > 5 * max by (serveur) (mirador_crowdsec_alertes_habitude)`,
			Gravite: Avertissement,
			Resume:  "Pic d'attaques : {{ $value }} alertes en une heure sur CrowdSec {{ $labels.serveur }}",
			Description: "Plus de cinq fois la moyenne des sept derniers jours. CrowdSec bannit déjà ces adresses : vérifier que les sites répondent, " +
				"et regarder quel scénario et quelle machine sont visés (page CrowdSec).",
			Note: "SPEC § 504"}),
		m(Regle{Nom: "MailIllisible", Groupe: "messagerie",
			Expr: `max by (serveur) (mirador_mail_joignable) == 0`, Pour: Duree(15 * time.Minute),
			Gravite:     Avertissement,
			Resume:      "Le serveur de messagerie {{ $labels.serveur }} ne répond plus à Mirador",
			Description: "Raison exacte : page Messagerie. Clé de l'API retirée, adresse du serveur Mirador plus autorisée, ou serveur arrêté.",
			Note:        "SPEC § 375"}),
		m(Regle{Nom: "MailFileAttente", Groupe: "messagerie",
			Expr: `max by (serveur) (mirador_mail_file_differes) > 20`, Pour: Duree(30 * time.Minute),
			Gravite: Avertissement,
			Resume:  "Mails en attente sur {{ $labels.serveur }} : {{ $value }} ne partent pas",
			Description: "Les serveurs d'en face les refusent pour l'instant, ou ne répondent pas. Raison de chacun : page Messagerie, onglet File d'attente. " +
				"Causes courantes : adresse sur une liste noire, port 25 fermé par l'hébergeur, envoi de spam par une boîte piratée.",
			Note: "SPEC § 375"}),
		m(Regle{Nom: "MailBoitePleine", Groupe: "messagerie",
			Expr: `max by (serveur, boite) (mirador_mail_boite_ratio) >= 0.95`, Pour: Duree(10 * time.Minute),
			Gravite:     Avertissement,
			Resume:      "Boîte mail presque pleine : {{ $labels.boite }}",
			Description: "Sa limite est presque atteinte : bientôt, ses mails seront refusés. Faire de la place ou augmenter la limite sur le serveur de messagerie.",
			Note:        "SPEC § 375"}),
		// Bases de données (SPEC § 406) : PostgreSQL et MySQL / MariaDB lus par
		// leur exporteur. Sans base suivie, ces règles ne voient rien.
		m(Regle{Nom: "BaseInjoignable", Groupe: "bases",
			Expr: exprBaseInjoignable, Pour: Duree(2 * time.Minute),
			Gravite: Critique,
			Resume:  "La base de données « {{ $labels.job }} » de {{ $labels.instance }} ne répond plus",
			Description: "L'exporteur répond, mais n'arrive plus à lire la base : service arrêté, disque plein, plus de connexion libre, " +
				"ou mot de passe du compte de supervision changé. Que faire : état du service sur la machine, puis son journal.",
			Note: "SPEC § 406"}),
		m(Regle{Nom: "BaseConnexionsPresquePleines", Groupe: "bases",
			Expr:    exprBaseConnexions,
			Pour:    Duree(5 * time.Minute),
			Gravite: Avertissement,
			Resume:  "Base « {{ $labels.job }} » de {{ $labels.instance }} : connexions presque toutes prises ({{ $value | humanizePercentage }})",
			Description: "Une fois la limite atteinte, les applications reçoivent une erreur. Causes courantes : application qui ne ferme pas ses connexions, " +
				"requête lente qui bloque les autres. Que faire : regarder qui est connecté, puis régler l'application ; augmenter max_connections prend de la mémoire.",
			Note: "SPEC § 406"}),
		m(Regle{Nom: "BaseCopieArretee", Groupe: "bases",
			Expr: `min by (instance, job, master_host, source_host, connection_name, channel_name) ` +
				`({__name__=~"mysql_slave_status_(slave|replica)_(io|sql)_running"}) < 1`,
			Pour:    Duree(5 * time.Minute),
			Gravite: Critique,
			Resume:  "La copie MySQL « {{ $labels.job }} » de {{ $labels.instance }} est arrêtée",
			Description: "Elle ne suit plus la base principale : ses données vieillissent, et elle ne pourra pas prendre le relais. " +
				"Raison exacte : « SHOW REPLICA STATUS » (Last_IO_Error, Last_SQL_Error) sur cette machine.",
			Note: "SPEC § 406"}),
		m(Regle{Nom: "BaseCopieEnRetard", Groupe: "bases",
			Expr: `max by (instance, job) (pg_replication_lag_seconds) > 300 and on (instance, job) pg_replication_is_replica == 1 ` +
				`or max by (instance, job) ({__name__=~"mysql_slave_status_seconds_behind_(master|source)"}) > 300`,
			Pour:    Duree(5 * time.Minute),
			Gravite: Avertissement,
			Resume:  "La copie « {{ $labels.job }} » de {{ $labels.instance }} a {{ $value | humanizeDuration }} de retard",
			Description: "Ses données datent : grosse écriture en cours, disque ou réseau trop lent, ou copie PostgreSQL qui ne joint plus la base principale. " +
				"Copie retardée exprès : augmenter le seuil de cette règle, ou l'exclure.",
			Note: "SPEC § 406"}),
		m(Regle{Nom: "BaseTransactionOubliee", Groupe: "bases",
			Expr:    `max by (instance, job, datname, usename) (pg_stat_activity_max_tx_duration{state=~"idle in transaction.*"}) > 1800`,
			Pour:    Duree(5 * time.Minute),
			Gravite: Avertissement,
			Resume:  "Base {{ $labels.datname }} de {{ $labels.instance }} : transaction oubliée depuis {{ $value | humanizeDuration }}",
			Description: "Une application (compte {{ $labels.usename }}) a ouvert une transaction et ne fait plus rien : les lignes touchées restent bloquées " +
				"et les tables gonflent. Que faire : régler l'application, ou idle_in_transaction_session_timeout dans PostgreSQL.",
			Note: "SPEC § 406"}),
		m(Regle{Nom: "BaseGrossitVite", Groupe: "bases",
			Expr: `(max by (instance, job, datname) (pg_database_size_bytes) - max by (instance, job, datname) (pg_database_size_bytes offset 1d)) > 2e9 ` +
				`and max by (instance, job, datname) (pg_database_size_bytes) > 1.5 * max by (instance, job, datname) (pg_database_size_bytes offset 1d)`,
			Pour:    Duree(30 * time.Minute),
			Gravite: Avertissement,
			Resume:  "La base {{ $labels.datname }} de {{ $labels.instance }} a pris {{ $value | humanize1024 }}o en un jour",
			Description: "Plus de la moitié de sa taille d'hier. Causes courantes : import, journal d'une application jamais vidé, " +
				"nettoyage (VACUUM) bloqué par une transaction oubliée. Que faire : chercher la table qui grossit avant que le disque soit plein. " +
				"Import voulu : rien à faire, l'alerte se ferme le lendemain.",
			Note: "SPEC § 423"}),
		// Redis, Valkey et MongoDB (SPEC § 431).
		m(Regle{Nom: "RedisPresquePlein", Groupe: "bases",
			Expr: `max by (instance, job) (redis_memory_used_bytes) / (max by (instance, job) (redis_memory_max_bytes) > 0) > 0.9 ` +
				`and on (instance, job) redis_instance_info{maxmemory_policy="noeviction"}`,
			Pour:    Duree(5 * time.Minute),
			Gravite: Critique,
			Resume:  "Redis « {{ $labels.job }} » de {{ $labels.instance }} : mémoire prise à {{ $value | humanizePercentage }}",
			Description: "Sa limite (maxmemory) est presque atteinte et sa politique est « noeviction » : une fois plein, il refuse toute écriture. " +
				"Que faire : augmenter maxmemory, chercher les clés sans date de fin, ou choisir une politique qui efface les plus vieilles si c'est un simple cache.",
			Note: "SPEC § 431"}),
		m(Regle{Nom: "RedisEcritureRatee", Groupe: "bases",
			Expr:    `min by (instance, job) ({__name__=~"redis_rdb_last_bgsave_status|redis_aof_last_write_status"}) == 0`,
			Pour:    Duree(5 * time.Minute),
			Gravite: Critique,
			Resume:  "Redis « {{ $labels.job }} » de {{ $labels.instance }} n'arrive plus à écrire sur le disque",
			Description: "Sa dernière sauvegarde a échoué. Avec le réglage habituel, il refuse alors les écritures des applications (« MISCONF »). " +
				"Causes courantes : disque plein, droits du dossier, mémoire insuffisante pour la copie. Que faire : journal de Redis, puis place sur le disque.",
			Note: "SPEC § 431"}),
		m(Regle{Nom: "CopieRedisCoupee", Groupe: "bases",
			Expr:    `max by (instance, job, master_host) (redis_master_link_up) == 0`,
			Pour:    Duree(5 * time.Minute),
			Gravite: Critique,
			Resume:  "La copie Redis « {{ $labels.job }} » de {{ $labels.instance }} ne joint plus {{ $labels.master_host }}",
			Description: "Elle garde ses anciennes données et ne pourra pas prendre le relais sans perte. " +
				"Que faire : vérifier que le principal tourne, le réseau entre les deux, et le mot de passe (masterauth).",
			Note: "SPEC § 431"}),
		m(Regle{Nom: "MembreMongoAbsent", Groupe: "bases",
			Expr:    `min by (instance, job, member_idx) (mongodb_members_health) == 0`,
			Pour:    Duree(5 * time.Minute),
			Gravite: Critique,
			Resume:  "MongoDB : le membre {{ $labels.member_idx }} ne répond plus (vu par {{ $labels.instance }})",
			Description: "Le groupe de copies a perdu un membre. S'il n'en reste plus la majorité, plus personne n'accepte d'écriture. " +
				"Que faire : état du service sur ce membre, puis « rs.status() » dans mongosh.",
			Note: "SPEC § 431"}),
		m(Regle{Nom: "CopieMongoEnRetard", Groupe: "bases",
			Expr:    ExprRetardMongo + ` > 300`,
			Pour:    Duree(5 * time.Minute),
			Gravite: Avertissement,
			Resume:  "La copie MongoDB « {{ $labels.job }} » de {{ $labels.instance }} a {{ $value | humanizeDuration }} de retard",
			Description: "Grosse écriture en cours, disque ou réseau trop lent. Trop en retard, elle devra tout recopier. " +
				"Copie retardée exprès (secondaryDelaySecs) : augmenter le seuil de cette règle, ou l'exclure.",
			Note: "SPEC § 431"}),
		// SQLite et DuckDB (SPEC § 427).
		m(Regle{Nom: "FichierBaseGrossitVite", Groupe: "bases",
			Expr: `(max by (instance, conteneur, chemin) (mirador_base_fichier_octets) - max by (instance, conteneur, chemin) (mirador_base_fichier_octets offset 1d)) > 2e9 ` +
				`and max by (instance, conteneur, chemin) (mirador_base_fichier_octets) > 1.5 * max by (instance, conteneur, chemin) (mirador_base_fichier_octets offset 1d)`,
			Pour:    Duree(30 * time.Minute),
			Gravite: Avertissement,
			Resume:  "La base {{ $labels.chemin }} de {{ $labels.instance }} a pris {{ $value | humanize1024 }}o en un jour",
			Description: "Base SQLite ou DuckDB : plus de la moitié de sa taille d'hier. Causes courantes : import, historique jamais nettoyé. " +
				"Que faire : régler la durée de conservation dans l'application avant que le disque soit plein. Import voulu : rien à faire, l'alerte se ferme le lendemain.",
			Note: "SPEC § 427"}),
		m(Regle{Nom: "JournalBaseGonfle", Groupe: "bases",
			Expr: `max by (instance, conteneur, chemin) (mirador_base_fichier_journal_octets) > 1e9 ` +
				`and max by (instance, conteneur, chemin) (mirador_base_fichier_journal_octets) > 0.5 * max by (instance, conteneur, chemin) (mirador_base_fichier_octets)`,
			Pour:    Duree(6 * time.Hour),
			Gravite: Avertissement,
			Resume:  "Le journal de la base {{ $labels.chemin }} de {{ $labels.instance }} fait {{ $value | humanize1024 }}o",
			Description: "Le journal (fichier -wal de SQLite, .wal de DuckDB) devrait être vidé régulièrement dans la base. Depuis 6 heures il reste énorme : " +
				"un programme garde sans doute une lecture ouverte. Que faire : redémarrer proprement l'application. Ne jamais effacer ce fichier à la main : il contient des données.",
			Note: "SPEC § 427"}),
		// Idées de SIEM (SPEC § 352 à 360) : séries écrites par le serveur
		// d'après ses événements de sécurité, tenues 24 h (sauf les rafales
		// et les logs : une heure au plus).
		m(Regle{Nom: "SuiteSuspecte", Groupe: "securite", Absence: AbsenceFermer,
			Expr:    `max by (instance, adresse, utilisateur, raison, detail) (mirador_cyber_suite) > 0`,
			Gravite: Critique,
			Resume:  "{{ $labels.instance }} : connexion suspecte de {{ $labels.utilisateur }} depuis {{ $labels.adresse }}, puis {{ $labels.detail }}",
			Description: "Connexion inhabituelle ({{ $labels.raison }}) suivie dans l'heure d'un changement sensible (compte, droits, fichier surveillé, " +
				"journal effacé) ou d'un appel vers une adresse malveillante. Page Cybersécurité, onglet Chronologie : tout ce qui s'est passé. " +
				"Si c'est vous : « C'est moi » sur l'alerte. Sinon : couper la machine du réseau et changer les mots de passe.",
			Note: "SPEC § 353"}),
		m(Regle{Nom: "SshHeureInhabituelle", Groupe: "securite", Absence: AbsenceFermer,
			Expr:    `max by (instance, utilisateur, adresse) (mirador_cyber_horaire) == 1`,
			Gravite: Avertissement,
			Resume:  "SSH à une heure inhabituelle : {{ $labels.utilisateur }} sur {{ $labels.instance }} depuis {{ $labels.adresse }}",
			Description: "Ce compte ne se connecte jamais à cette heure-ci sur cette machine (60 derniers jours, au moins 10 jours de connexions). " +
				"Si c'est vous : rien à faire, l'heure est retenue.",
			Note: "SPEC § 358"}),
		m(Regle{Nom: "SortieSuspecte", Groupe: "securite", Absence: AbsenceFermer,
			Expr:    `max by (instance, adresse, detail) (mirador_cyber_sortie) == 1`,
			Gravite: Avertissement,
			Resume:  "Connexion vers une adresse malveillante : {{ $labels.adresse }} ({{ $labels.detail }}), vue par {{ $labels.instance }}",
			Description: "Une machine du réseau a appelé une adresse des listes Spamhaus DROP ou Feodo Tracker (réseaux de criminels, serveurs de " +
				"commande). Trouver la machine d'après l'adresse de départ, puis le programme (ss -tnp). Le partage de fichiers entre " +
				"particuliers peut aussi en appeler une par hasard.",
			Note: "SPEC § 357 : listes à activer dans Réglages › Fonctions, flux sortants à journaliser"}),
		m(Regle{Nom: "FichierSensibleExpose", Groupe: "securite", Absence: AbsenceFermer,
			Expr:    `max by (instance, detail) (mirador_cyber_web_servi) == 1`,
			Gravite: Avertissement,
			Resume:  "Fichier sensible peut-être lisible depuis Internet : {{ $labels.detail }} ({{ $labels.instance }})",
			Description: "Le serveur web a répondu « 200 » à une demande de fichier qui contient souvent des mots de passe (.env, .git, copie de " +
				"base…). Ouvrir l'adresse dans un navigateur privé : si le contenu s'affiche, bloquer le fichier et changer les secrets qu'il contient. " +
				"Si c'est une page de connexion ou d'accueil : fausse alerte, rien à faire.",
			Note: "SPEC § 355 : sites qui répondent la même page à tout écartés"}),
		m(Regle{Nom: "AttaquesWeb", Groupe: "securite", Absence: AbsenceFermer,
			Expr:    `max by (instance, adresse) (mirador_cyber_web_attaques) >= 50`,
			Gravite: Info,
			Resume:  "{{ $value | humanize }} requêtes d'attaque en une heure sur {{ $labels.instance }} depuis {{ $labels.adresse }}",
			Description: "Recherche de failles (injection SQL, fichiers cachés, pages d'administration…), lue dans les journaux du serveur web. " +
				"Courant sur Internet : à bloquer si l'adresse insiste (page Adresse IP).",
			Note: "SPEC § 355"}),
		m(Regle{Nom: "SshAttaque", Groupe: "securite", Absence: AbsenceFermer,
			Expr:    `max by (instance) (mirador_cyber_ssh_attaque) > 0`,
			Gravite: Avertissement,
			Resume:  "{{ $value }} connexions SSH ratées en une heure sur {{ $labels.instance }}, bien plus que d'habitude",
			Description: "Au moins 100 en une heure, et trois fois la plus grosse heure de la semaine d'avant. Voir d'où ça vient et bloquer : " +
				"page Cybersécurité, onglet Attaques. Le plus sûr : SSH par clé seulement, ou ouvert à vos adresses seulement.",
			Note: "SPEC § 516 ; reste affichée 24 h ; rien les deux premiers jours"}),
		m(Regle{Nom: "SshAttaqueLente", Groupe: "securite", Absence: AbsenceFermer,
			Expr:    `max by (instance) (mirador_cyber_ssh_lente) > 0`,
			Gravite: Avertissement,
			Resume:  "{{ $value }} adresses différentes ont raté SSH dans la journée sur {{ $labels.instance }}, bien plus que d'habitude",
			Description: "Peu d'essais par adresse, pour passer inaperçu : bloquer les adresses une par une ne suffit pas. Au moins 100 adresses en un jour, " +
				"et trois fois le plus gros jour de la semaine d'avant. Le plus sûr : SSH par clé seulement, ou ouvert à vos adresses seulement.",
			Note: "SPEC § 517 ; jours UTC ; se ferme à la fin du lendemain ; pas envoyée en plus de SshAttaque"}),
		m(Regle{Nom: "WindowsConnexionsRatees", Groupe: "securite", Absence: AbsenceFermer,
			Expr:    `max by (instance, adresse) (mirador_cyber_win_rates) >= 20`,
			Gravite: Avertissement,
			Resume:  "{{ $value | humanize }} connexions Windows ratées en une heure sur {{ $labels.instance }} (adresse : {{ $labels.adresse }})",
			Description: "Lu dans le journal de sécurité de Windows (événement 4625). Mot de passe essayé en boucle, ou service avec un ancien " +
				"mot de passe. « - » : essai fait sur la machine elle-même.",
			Note: "SPEC § 359"}),
		m(Regle{Nom: "BlocageInefficace", Groupe: "securite", Absence: AbsenceFermer,
			Expr:    `max by (instance, adresse) (mirador_cyber_blocage_inefficace) >= 20`,
			Gravite: Avertissement,
			Resume:  "{{ $labels.adresse }} est bloquée mais arrive toujours sur {{ $labels.instance }} : {{ $value | humanize }} essais en une heure",
			Description: "Compté à partir de 20 min après le blocage. Vérifier que cette machine lit la liste (Flux bloqués, Liste de blocage), ou que " +
				"CrowdSec y a un « bouncer ». Site derrière Cloudflare ou un tunnel : le pare-feu ne voit pas cette adresse, la bloquer là-bas.",
			Note: "SPEC § 609"}),
		m(Regle{Nom: "JournalSecuriteEfface", Groupe: "securite", Absence: AbsenceFermer,
			Expr:    `max by (instance, utilisateur) (mirador_cyber_win_journal_vide) == 1`,
			Gravite: Critique,
			Resume:  "Journal de sécurité de Windows effacé sur {{ $labels.instance }} par {{ $labels.utilisateur }}",
			Description: "Presque jamais voulu : un attaquant l'efface pour cacher ses traces. Les événements déjà envoyés sont toujours dans Mirador " +
				"(Cybersécurité, onglet Chronologie).",
			Note: "SPEC § 359"}),
		// Alertes sur les logs, écrites dans l'interface (SPEC § 354) : une
		// règle par gravité ; le seuil est déjà vérifié par le serveur.
		alerteLogs("AlerteLogsCritique", "critical", Critique),
		alerteLogs("AlerteLogs", "warning", Avertissement),
		alerteLogs("AlerteLogsInfo", "info", Info),
		// Nouveau port en écoute (demande du 27/11) : désactivée par défaut
		// (bavarde pendant une installation) ; le changement est noté dans
		// tous les cas (page machine › Changements). Machine qui n'avait aucun
		// port relevé la veille : ignorée.
		func() Regle {
			r := m(Regle{Nom: "NouveauPortEnEcoute", Groupe: "securite", Intervalle: Duree(5 * time.Minute),
				Expr: `(max by (instance, port, adresse) (last_over_time(mirador_port_ecoute[10m])) unless ` +
					`max by (instance, port, adresse) (last_over_time(mirador_port_ecoute[1d] offset 15m))) ` +
					`and on (instance) max by (instance) (last_over_time(mirador_port_ecoute[1d] offset 15m))`,
				Gravite: Info,
				Resume:  "Nouveau port en écoute sur {{ $labels.instance }} : tcp/{{ $labels.port }}",
				Description: "Relevé par l'agent dans /proc/net/tcp (toutes les 5 min). Si ce n'est pas une installation " +
					"voulue : voir quel programme écoute (ss -ltnp) sur la machine.",
				Note: "Demande du 27/11 : désactivée par défaut, le changement est toujours noté"})
			r.Active = false
			return r
		}(),
		m(Regle{Nom: "ServeurDisquePresquePlein", Groupe: "mirador",
			Expr:        `mirador_disque_libre_octets / mirador_disque_total_octets < 0.10`,
			Pour:        Duree(10 * time.Minute),
			Gravite:     Critique,
			Resume:      "Disque des données de mirador-server : {{ $value | humanizePercentage }} libre",
			Description: "Réduire la rétention ou le plafond de stockage, ou agrandir le disque du VPS."}),
		m(Regle{Nom: "EvaluationAlertesLente", Groupe: "mirador",
			Expr:    `mirador_alertes_duree_cycle_secondes > 10`,
			Pour:    Duree(15 * time.Minute),
			Gravite: Avertissement,
			Resume:  "L'évaluation des règles d'alerte prend {{ $value | humanize }} s par minute",
			Description: "Une règle lit trop de données (fenêtre longue sur beaucoup de séries). Voir la " +
				"commande « regles » (durée par règle)."}),
		// Revue de sécurité du 28/11 (H1) : une règle en erreur ne sonne plus
		// jamais, sans rien dire. Le compteur était écrit chaque minute
		// (interne.go) mais aucune règle ne le lisait : panne silencieuse.
		m(Regle{Nom: "ReglesEnErreur", Groupe: "mirador",
			Expr:        exprReglesEnErreur,
			Pour:        Duree(10 * time.Minute),
			Gravite:     Avertissement,
			Resume:      resumeReglesEnErreur,
			Description: descrReglesEnErreur}),
		// Revue du 29/11 : nouvelles mesures de l'agent (0.6.36) et points
		// écartés par le serveur. Sans série (agent plus ancien), rien ne sonne.
		m(Regle{Nom: "DisqueLent", Groupe: "hote", Intervalle: Duree(time.Minute),
			Expr:    exprDisqueLent,
			Pour:    Duree(15 * time.Minute),
			Gravite: Avertissement,
			Resume:  "Disque {{ $labels.device }} lent sur {{ $labels.instance }} : {{ $value | humanizeDuration }} par opération",
			Description: "Temps moyen d'une lecture ou écriture (/proc/diskstats) trop long pendant 15 min. " +
				"Souvent un disque qui fatigue (voir SMART), un NAS ou un stockage réseau saturé, ou une sauvegarde " +
				"lourde. Que faire : regarder la page de la machine (onglet Disques) et smartctl -a."}),
		// Steal (SPEC § 540) : 5 min au-dessus de 10 %, fin sous 5 %.
		m(Regle{Nom: "ProcesseurPrisParHebergeur", Groupe: "hote", Intervalle: Duree(time.Minute),
			Expr:        exprProcesseurPris,
			Pour:        Duree(5 * time.Minute),
			Gravite:     Avertissement,
			MargeRetour: 5,
			Resume:      "{{ $value | entier }} % du processeur de {{ $labels.instance }} pris par l'hébergeur",
			Description: "Ce temps est retiré à la machine par l'hyperviseur (« steal ») : ses programmes n'y sont pour rien et tout ralentit. " +
				"VPS : l'hébergeur a trop de clients sur le même serveur, ou limite votre offre. Que faire : lui envoyer ce chiffre et l'heure " +
				"(« sar -u », colonne %steal) et demander une autre machine physique. VM chez vous : trop de processeurs virtuels sur l'hyperviseur.",
			Note: "SPEC § 540 : réglable (seuil, délai, gravité) dans Règles"}),
		m(Regle{Nom: "ConntrackPresquePlein", Groupe: "hote", Intervalle: Duree(time.Minute),
			Expr:    `node_nf_conntrack_entries / node_nf_conntrack_entries_limit > 0.8`,
			Pour:    Duree(5 * time.Minute),
			Gravite: Avertissement,
			Resume:  "Table des connexions suivies de {{ $labels.instance }} remplie à {{ $value | humanizePercentage }}",
			Description: "Table pleine : le noyau jette les nouvelles connexions (« nf_conntrack: table full » dans " +
				"le journal). Fréquent sur un hôte Docker ou un VPS attaqué. Que faire : voir qui ouvre autant de " +
				"connexions (conntrack -L | head), ou agrandir net.netfilter.nf_conntrack_max."}),
		m(Regle{Nom: "DescripteursPresqueEpuises", Groupe: "hote", Intervalle: Duree(time.Minute),
			Expr:    `node_filefd_allocated / node_filefd_maximum > 0.8`,
			Pour:    Duree(10 * time.Minute),
			Gravite: Avertissement,
			Resume:  "{{ $labels.instance }} utilise {{ $value | humanizePercentage }} des fichiers ouverts permis",
			Description: "Au-delà, les programmes ne peuvent plus ouvrir de fichier ni de connexion (« Too many open " +
				"files »). Souvent une fuite dans un programme. Que faire : trouver lequel (ls /proc/*/fd | wc -l par " +
				"processus) et le redémarrer."}),
		// Bande passante (demande du 30/11) : un conteneur qui échange plus de
		// 50 Mbit/s (reçu + envoyé) pendant 30 min. Séries envoyées par
		// l'agent 0.6.37 et plus ; sans elles, la règle ne voit rien.
		// Désactivée par défaut (comme NouveauPortEnEcoute) : un conteneur de
		// sauvegarde ou de téléchargement le fait normalement.
		func() Regle {
			r := m(Regle{Nom: "ConteneurTresBavard", Groupe: "hote", Intervalle: Duree(time.Minute),
				Expr: `(sum by (instance, name) (rate(node_docker_container_network_receive_bytes_total[5m]))` +
					` + sum by (instance, name) (rate(node_docker_container_network_transmit_bytes_total[5m]))) * 8 > 50e6`,
				Pour:    Duree(30 * time.Minute),
				Gravite: Avertissement,
				Resume:  "Le conteneur {{ $labels.name }} de {{ $labels.instance }} échange {{ $value | humanize }}bit/s depuis 30 min",
				Description: "Reçu + envoyé par le conteneur. Normal pour une " +
					"sauvegarde ou un téléchargement ; sinon, voir la page Bande passante et les logs du conteneur.",
				Note: "Demande du 30/11 : désactivée par défaut ; seuil réglable dans Règles"})
			r.Active = false
			return r
		}(),
		// Trafic web (SPEC § 219, lot 3) : séries envoyées par les agents
		// seulement si le module est coché (§ 219.8) ; éteint, les règles
		// ne voient rien. Mode TCP (HAProxy) et « autre » : hors du calcul
		// des erreurs.
		m(Regle{Nom: "TraficWebErreurs", Groupe: "web",
			Expr: `(sum by (instance, site, serveur) (rate(mirador_web_requetes_total{classe="5xx"}[5m]))` +
				` / sum by (instance, site, serveur) (rate(mirador_web_requetes_total{classe=~"[2-5]xx"}[5m]))) * 100 > 5` +
				` and on (instance, site, serveur) sum by (instance, site, serveur) (rate(mirador_web_requetes_total{classe=~"[2-5]xx"}[5m])) >= 1`,
			Pour:    Duree(5 * time.Minute),
			Gravite: Avertissement,
			Resume:  "Le site {{ $labels.site }} ({{ $labels.instance }}) répond {{ $value | humanize }} % d'erreurs 5xx",
			Description: "Trop de réponses 5xx pendant 5 min (au moins 1 requête par seconde). Voir les requêtes " +
				"en erreur (bouton en haut de l'alerte, page Trafic web › Requêtes HTTP) et les logs de l'application derrière le proxy."}),
		m(Regle{Nom: "TraficWebLent", Groupe: "web",
			Expr: `histogram_quantile(0.95, sum by (instance, site, serveur, le) (rate(mirador_web_duree_secondes_bucket[10m]))) > 0.8` +
				` and on (instance, site, serveur) sum by (instance, site, serveur) (rate(mirador_web_duree_secondes_count[10m])) * 60 >= 10`,
			Pour:    Duree(10 * time.Minute),
			Gravite: Avertissement,
			Resume:  "Le site {{ $labels.site }} ({{ $labels.instance }}) est lent : p95 à {{ $value | humanizeDuration }}",
			Description: "95 % des requêtes répondent en moins de cette durée, depuis 10 min (au moins " +
				"10 requêtes par minute). Seulement si le journal d'accès donne la durée."}),
		// Silence : comparé à la veille ; seulement si l'agent envoie encore
		// l'état de ses sources (agent arrêté : autre alerte ; machine exclue
		// ou module décoché : rien).
		// Retour du 15/12 (SPEC § 223) : un site peu visité (~22 requêtes par
		// quart d'heure, en rafales) sonnait puis se résolvait 5 min après.
		// Maintenant : seulement si hier, d'une heure avant à une heure
		// après, aucun quart d'heure n'était vide (trafic continu : un
		// silence est alors anormal), et après 15 min d'attente (silence de
		// 30 min au moins). Une seule requête suffit à dire « pas muet »
		// (> 0,5 : increase extrapole, 1 requête peut donner 0,9).
		m(Regle{Nom: "TraficWebSilence", Groupe: "web", Intervalle: Duree(5 * time.Minute),
			Expr:        exprTraficWebSilence,
			Pour:        Duree(15 * time.Minute),
			Gravite:     Avertissement,
			Resume:      resumeTraficWebSilence,
			Description: descrTraficWebSilence}),
		m(Regle{Nom: "TraficWebScan", Groupe: "web",
			Expr:    `max by (instance, adresse) (mirador_web_4xx_adresse_max) > 200`,
			Gravite: Info,
			Resume:  "Balayage possible vers {{ $labels.instance }} : {{ $value | humanize }} réponses 4xx en 5 min pour {{ $labels.adresse }}",
			Description: "Une seule adresse reçoit beaucoup de réponses 4xx (pages inexistantes, accès refusés) : " +
				"souvent un robot qui cherche des failles. Adresse « - » : non gardée (réglage du trafic web)."}),
		m(Regle{Nom: "JournalAccesIllisible", Groupe: "web",
			Expr:    `max by (instance, source) (mirador_web_source_info{etat="illisible"}) == 1`,
			Pour:    Duree(30 * time.Minute),
			Gravite: Info,
			Resume:  "Journal d'accès illisible sur {{ $labels.instance }} : {{ $labels.source }}",
			Description: "Plus de 10 % des lignes ne sont pas reconnues depuis 30 min : format personnalisé ? Voir la " +
				"page Trafic web › Sources, carte « À corriger » (« Ne plus lire » pour arrêter)."}),
		m(Regle{Nom: "PointsEcartes", Groupe: "mirador", Intervalle: Duree(5 * time.Minute),
			Expr:    `sum by (instance, raison) (increase(mirador_machine_points_ecartes_total[15m])) > 0`,
			Pour:    Duree(15 * time.Minute),
			Gravite: Info,
			Resume:  "Des mesures de {{ $labels.instance }} sont écartées par le serveur ({{ $labels.raison }})",
			Description: "Raison « futur » : l'horloge de la machine est en avance. Raison « ancien » : mesures de " +
				"plus de 24 h (longue coupure, ou horloge en retard). Que faire : vérifier NTP (timedatectl) sur la " +
				"machine ; après une longue coupure, l'alerte se termine seule."}),
		// Webhooks entrants (SPEC § 256) : alertes envoyées par d'autres
		// outils (Uptime Kuma, HetrixTools, Alertmanager, JSON).
		// La gravité vient du message (ou du réglage du webhook) : une règle
		// par gravité. La série passe à 0 à la fin annoncée par l'outil.
		m(regleEntrante("WebhookEntrantCritique", Critique)),
		m(regleEntrante("WebhookEntrant", Avertissement)),
		m(regleEntrante("WebhookEntrantInfo", Info)),
		// Intégrations (SPEC § 256) : une source réglée qui est en erreur ou
		// ne donne plus de nouvelles depuis 15 min (Leazone, UniFi, NetFlow,
		// SNMP, exporteurs…). Pas les sources déjà couvertes par une règle
		// (agents : AgentMuet ; cartes de gestion : BmcInjoignable…).
		m(Regle{Nom: "IntegrationEnErreur", Groupe: "mirador", Intervalle: Duree(2 * time.Minute),
			Expr:    `max by (integration, nom) (mirador_integration_etat) >= 1`,
			Pour:    Duree(15 * time.Minute),
			Gravite: Avertissement,
			Resume:  "Intégration {{ $labels.nom }} en erreur ou sans nouvelles depuis 15 min",
			Description: "Une source de données réglée ne répond plus (jeton refusé, adresse injoignable, " +
				"rien reçu). Que faire : ouvrir Configuration › Intégrations, la carte dit la cause et où la régler."}),
	}
}

// regleEntrante : règle des alertes reçues par webhook, pour une gravité.
func regleEntrante(nom, gravite string) Regle {
	return Regle{Nom: nom, Groupe: "entrants", Intervalle: Duree(30 * time.Second),
		Expr:    `mirador_webhook_alerte{gravite="` + gravite + `"} == 1`,
		Gravite: gravite,
		Absence: AbsenceFermer, // la série vient du serveur : elle disparaît quand l'outil annonce la fin, machine muette ou non
		Resume:  "{{ $labels.titre }}",
		Description: "Alerte reçue par le webhook entrant « {{ $labels.webhook }} »{{ if $labels.source }} " +
			"(source : {{ $labels.source }}){{ end }}. Elle se termine quand l'outil annonce la fin. " +
			"Détail et derniers messages : Configuration › Intégrations."}
}

// exprLienPlusLent : vitesse du port sous son maximum des 7 derniers
// jours, port branché (ifOperStatus 1). Une vitesse nulle (port en train
// de négocier) ne compte pas.
const exprLienPlusLent = `ifHighSpeed > 0 and ifHighSpeed < max_over_time(ifHighSpeed[7d]) ` +
	`and on (instance, ifIndex) ifOperStatus == 1`

// infoInviteUnique : une seule série mirador_pve_invite_info par invité
// (machine, id), pour le côté « un » d'un group_left (revue du 28/11, H1) :
// deux séries pour le même invité (envoi forgé, ou renommage d'une VM
// pendant 5 min) mettaient la règle en erreur pour tout le parc. topk garde
// les étiquettes de la série choisie (dont « nom ») : résultat inchangé
// dans le cas normal.
// exprPlaceDHCP : part prise de chaque plage DHCP (relevé toutes les 5 à 30 min).
const exprPlaceDHCP = `max by (instance, reseau, nom) (last_over_time(mirador_dhcp_etendue_prises[35m])) ` +
	`/ max by (instance, reseau, nom) (last_over_time(mirador_dhcp_etendue_adresses[35m]))`

const infoInviteUnique = `topk by (instance, id) (1, mirador_pve_invite_info)`

const cleDefautsPoses = "alertes.defauts_poses"

// PoserDefauts ajoute les règles mirador jamais posées (une seule fois chacune).
func PoserDefauts(ctx context.Context, db *sql.DB, maintenant time.Time) (int, error) {
	return PoserRegles(ctx, db, maintenant, ReglesMirador())
}

// PoserRegles ajoute les règles fournies (mirador, modèles de surveillance)
// jamais posées : une règle supprimée par l'utilisateur ne revient pas.
func PoserRegles(ctx context.Context, db *sql.DB, maintenant time.Time, fournies []Regle) (int, error) {
	poses := map[string]bool{}
	var v string
	err := db.QueryRowContext(ctx, `SELECT valeur FROM reglages WHERE cle = ?`, cleDefautsPoses).Scan(&v)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	if v != "" {
		var noms []string
		if err := json.Unmarshal([]byte(v), &noms); err != nil {
			return 0, err
		}
		for _, n := range noms {
			poses[n] = true
		}
	}
	// Règle déjà posée sous son ancien nom (§ 65) : posée aussi sous le
	// nouveau (supprimée par l'utilisateur, elle ne revient pas).
	for _, x := range reglesRenommees {
		if poses[x.ancien] {
			poses[x.nouveau] = true
		}
	}
	existantes, err := ListerRegles(ctx, db)
	if err != nil {
		return 0, err
	}
	deja := map[string]bool{}
	for _, r := range existantes {
		deja[r.Nom] = true
	}
	var nouvelles []Regle
	for _, r := range fournies {
		if !poses[r.Nom] && !deja[r.Nom] {
			nouvelles = append(nouvelles, r)
		}
		poses[r.Nom] = true
	}
	n := 0
	if len(nouvelles) > 0 {
		if n, err = Enregistrer(ctx, db, nouvelles, "mirador", maintenant); err != nil {
			return 0, err
		}
	}
	noms := make([]string, 0, len(poses))
	for k := range poses {
		noms = append(noms, k)
	}
	sort.Strings(noms)
	brut, _ := json.Marshal(noms)
	if string(brut) == v {
		// Rien de nouveau, rien à écrire : avant, cette écriture faite à
		// chaque démarrage empêchait le serveur de repartir disque plein
		// (SPEC § 625).
		return n, nil
	}
	_, err = db.ExecContext(ctx, `INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, ?, ?, 'mirador')
		ON CONFLICT(cle) DO UPDATE SET valeur = excluded.valeur, modifie_le = excluded.modifie_le`,
		cleDefautsPoses, string(brut), maintenant.Unix())
	return n, err
}

// Trafic web, silence (SPEC § 219.13, revu le 15/12, SPEC § 223) : comparé
// à la veille ; seulement si l'agent envoie encore l'état de ses sources
// (agent arrêté : autre alerte ; machine exclue ou module décoché : rien).
// Retour du 15/12 : un site peu visité (~22 requêtes par quart d'heure, en
// rafales) sonnait puis se résolvait 5 min après. Maintenant : seulement si
// hier, d'une heure avant à une heure après, aucun quart d'heure n'était
// vide (trafic continu : un silence est alors anormal), et après 15 min
// d'attente (silence de 30 min au moins). Une seule requête suffit à dire
// « pas muet » (> 0,5 : increase extrapole, 1 requête peut donner 0,9).
const exprTraficWebSilence = `(sum by (instance, site, serveur) (increase(mirador_web_requetes_total{site!~"autres|-"}[15m] offset 1d)) > 15` +
	` unless on (instance, site, serveur) sum by (instance, site, serveur) (increase(mirador_web_requetes_total[15m])) > 0.5)` +
	` and on (instance, site, serveur) min_over_time((sum by (instance, site, serveur) ` +
	`(increase(mirador_web_requetes_total{site!~"autres|-"}[15m])))[2h:15m] offset 23h) > 0.5` +
	` and on (instance) max by (instance) (mirador_web_source_info)` +
	// Avant le 28/12, le lieu de la machine prenait la place du nom du site
	// (SPEC § 461) : ce faux site s'arrête à la mise à jour, sans alerte.
	` unless on (instance, site) max by (instance, site) (mirador_web_source_info)`

// exprTraficWebSilence460 : la même sans la dernière ligne, posée avant le
// 28/12 (corrigée au démarrage si elle n'a pas été modifiée).
const exprTraficWebSilence460 = `(sum by (instance, site, serveur) (increase(mirador_web_requetes_total{site!~"autres|-"}[15m] offset 1d)) > 15` +
	` unless on (instance, site, serveur) sum by (instance, site, serveur) (increase(mirador_web_requetes_total[15m])) > 0.5)` +
	` and on (instance, site, serveur) min_over_time((sum by (instance, site, serveur) ` +
	`(increase(mirador_web_requetes_total{site!~"autres|-"}[15m])))[2h:15m] offset 23h) > 0.5` +
	` and on (instance) max by (instance) (mirador_web_source_info)`

const resumeTraficWebSilence = "Le site {{ $labels.site }} ({{ $labels.instance }}) ne reçoit plus de requêtes depuis 30 min"

const descrTraficWebSilence = "Hier à la même heure : {{ $value | printf \"%.0f\" }} requêtes en 15 min, sans quart d'heure vide " +
	"d'une heure avant à une heure après. Le site, le proxy ou le DNS est peut-être en panne, ou le " +
	"journal d'accès n'est plus écrit (rotation, conteneur recréé)."

// Textes et expression posés par la 0.9.0 (corrigés au démarrage s'ils
// n'ont pas été modifiés, corrections.go).
const (
	exprTraficWebSilence090 = `(sum by (instance, site, serveur) (increase(mirador_web_requetes_total{site!~"autres|-"}[15m] offset 1d)) > 15` +
		` unless on (instance, site, serveur) sum by (instance, site, serveur) (increase(mirador_web_requetes_total[15m])) >= 1)` +
		` and on (instance) max by (instance) (mirador_web_source_info)`
	resumeTraficWebSilence090 = "Le site {{ $labels.site }} ({{ $labels.instance }}) ne reçoit plus de requêtes depuis 15 min"
	descrTraficWebSilence090  = "Hier à la même heure : {{ $value | humanize }} requêtes en 15 min. Le site, le proxy ou le DNS " +
		"est peut-être en panne, ou le journal d'accès n'est plus écrit (rotation, conteneur recréé)."
)

// alerteLogs : règle qui porte les alertes sur les logs d'une gravité.
func alerteLogs(nom, gravite, sortie string) Regle {
	return Regle{Nom: nom, Groupe: "logs", Origine: "mirador", Active: true, Intervalle: Duree(time.Minute),
		Absence:     AbsenceFermer,
		Expr:        `max by (instance, nom, duree) (mirador_cyber_logs{gravite="` + gravite + `"}) > 0`,
		Gravite:     sortie,
		Resume:      "{{ $labels.nom }} : {{ $value | humanize }} ligne(s) en {{ $labels.duree }} sur {{ $labels.instance }}",
		Description: "Alerte sur les logs écrite dans l'interface (page Logs, « Alertes sur les logs »).",
		Note:        "SPEC § 354"}
}
