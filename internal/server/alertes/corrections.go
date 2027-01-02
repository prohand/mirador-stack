// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"context"
	"database/sql"
	"strings"
	"time"
)

// Corrections d'expressions connues (SPEC.md § 45).
//
// Certaines règles reprises de vmalert ont un défaut qu'on ne voit qu'à
// l'usage. Leur expression exacte est remplacée par une version corrigée :
//   - à l'import d'un fichier vmalert (convertir) ;
//   - au démarrage du serveur, pour les règles déjà en base (CorrigerRegles).
// Seule l'expression d'origine, au caractère près (espaces mis à part), est
// remplacée : une règle déjà modifiée par l'utilisateur n'est pas touchée.

// MetriqueDerniereReception : heure (secondes Unix) des dernières métriques
// reçues de chaque machine, écrite chaque minute par le serveur (interne.go).
const MetriqueDerniereReception = "mirador_machine_derniere_metrique_timestamp_seconds"

type correction struct {
	nouvelle, note string
}

// correctionsExpr : expression d'origine (espaces réduits) → correction.
var correctionsExpr = map[string]correction{
	// CertificatSyslogBientotExpire (SPEC § 391) : « moins de 14 jours » sonnait
	// toute la vie d'un certificat court (autorité interne : souvent 24 h). La
	// limite est donnée par le serveur, d'après la durée du certificat : 14
	// jours comme avant pour Let's Encrypt (90 jours).
	"(mirador_collecteur_certificat_fin_timestamp_seconds - time()) / 86400 < 14": {
		nouvelle: exprCertificatSyslog,
		note:     "expression corrigée par Mirador (SPEC § 391) : limite adaptée à la durée du certificat",
	},
	// AgentMuet (défaut vu le 18/11, coupure du 16/11) : lag() ne voit que
	// les points des dernières 24 h. Après 24 h sans aucune donnée, la série
	// sort de la fenêtre, lag() ne renvoie plus rien et l'alerte se ferme
	// toute seule, machine toujours muette (faux « Résolu », fin de coupure
	// fausse). Correction : au-delà de 23 h, on lit l'heure des dernières
	// métriques tenue par le serveur, qui ne sort jamais de la fenêtre.
	//   - 1re partie inchangée : alerte en 1 à 2 minutes, comme avant ;
	//   - 2e partie : prend le relais avant la fin de la 1re (1 h de marge),
	//     mêmes étiquettes ({instance}) donc la même alerte continue ;
	//   - machine qui répond : 2e partie fausse (dernière réception < 2 min).
	// Coût : une série par machine, un point par minute ; rien à relire sur 24 h.
	"min by (instance) (lag(node_uname_info[1d])) > 60": {
		nouvelle: ExprAgentMuet,
		note:     "expression corrigée par Mirador (SPEC § 45, § 245) : l'alerte ne se ferme plus seule après 24 h sans données, seuil adapté au rythme d'envoi",
	},
	normaliserExpr(exprBaseInjoignable406): {nouvelle: exprBaseInjoignable, note: noteBases431},
	normaliserExpr(exprBaseConnexions406):  {nouvelle: exprBaseConnexions, note: noteBases431},
	normaliserExpr(exprAgentMuet45): {
		nouvelle: ExprAgentMuet,
		note:     noteAgentMuet245,
	},
	// Revue de sécurité du 28/11 (H1) : règles Proxmox par défaut, côté
	// « un » du group_left rendu unique (infoInviteUnique). Avant : deux
	// séries mirador_pve_invite_info pour le même invité mettaient la règle
	// en erreur pour tout le parc.
	`max by (instance, id, type) (rate(mirador_pve_invite_cpu_secondes_total[5m])) / max by (instance, id, type) (mirador_pve_invite_coeurs) * on (instance, id) group_left (nom) mirador_pve_invite_info > 0.95`: {
		nouvelle: `max by (instance, id, type) (rate(mirador_pve_invite_cpu_secondes_total[5m])) / max by (instance, id, type) (mirador_pve_invite_coeurs) * on (instance, id) group_left (nom) ` + infoInviteUnique + ` > 0.95`,
		note:     noteDoublons,
	},
	`max by (instance, id, type) (mirador_pve_invite_memoire_octets{type="lxc"}) / max by (instance, id, type) (mirador_pve_invite_memoire_max_octets{type="lxc"}) * on (instance, id) group_left (nom) mirador_pve_invite_info > 0.95`: {
		nouvelle: `max by (instance, id, type) (mirador_pve_invite_memoire_octets{type="lxc"}) / max by (instance, id, type) (mirador_pve_invite_memoire_max_octets{type="lxc"}) * on (instance, id) group_left (nom) ` + infoInviteUnique + ` > 0.95`,
		note:     noteDoublons,
	},
	// TraficWebSilence (retour du 15/12, SPEC § 223) : un site peu visité,
	// en rafales, sonnait puis se résolvait 5 min après.
	exprTraficWebSilence090: {
		nouvelle: exprTraficWebSilence,
		note:     noteTraficWebSilence,
	},
	normaliserExpr(exprTraficWebSilence460): {nouvelle: exprTraficWebSilence,
		note: "expression corrigée par Mirador (retour du 27/12) : le lieu de la machine n'est plus pris pour un site web"},
	// Sondes (retour du 19/12, SPEC § 244) : voir ExprSondeEnEchec.
	ExprSondeEnEchec1912:    {nouvelle: ExprSondeEnEchec, note: noteSondes1912},
	exprSondeLente1912:      {nouvelle: ExprSondeLente, note: noteSondes1912},
	exprSondeCertificat1912: {nouvelle: ExprSondeCertificat, note: noteSondes1912},
	normaliserExpr(exprServeurDisque506): {nouvelle: exprServeurDisque,
		note: "expression corrigée par Mirador (SPEC § 506) : une seule grosse écriture ne fait plus d'alerte, le disque doit se remplir pendant 6 heures"},
	exprDisqueLent0636: {
		nouvelle: exprDisqueLent,
		note:     "expression corrigée par Mirador (retour du 29/11) : disques entiers seulement, plus une alerte par partition",
	},
}

// DisqueLent (retour du 29/11) : l'agent mesure le disque ET ses
// partitions (sda, sda1, sda3…). Une partition lente faisait sonner la
// règle deux fois (sda et sda3). Seuls les disques entiers sont gardés :
// partitions sdXN, vdXN, xvdXN, hdXN et nvme…pN, mmcblk…pN écartées.
// PromQL ancre l'expression régulière : « sda » ne correspond pas.
const filtreDisquesEntiers = `device!~"(sd|vd|xvd|hd)[a-z]+[0-9]+|(nvme[0-9]+n[0-9]+|mmcblk[0-9]+)p[0-9]+"`

// exprDisqueLent : latence moyenne par opération au-dessus de 200 ms,
// seulement si le disque travaille (plus d'une opération par seconde).
const exprDisqueLent = `(rate(node_disk_read_time_seconds_total{` + filtreDisquesEntiers + `}[5m])` +
	` + rate(node_disk_write_time_seconds_total{` + filtreDisquesEntiers + `}[5m]))` +
	` / (rate(node_disk_reads_completed_total{` + filtreDisquesEntiers + `}[5m])` +
	` + rate(node_disk_writes_completed_total{` + filtreDisquesEntiers + `}[5m]))` +
	` > 0.2 and (rate(node_disk_reads_completed_total{` + filtreDisquesEntiers + `}[5m])` +
	` + rate(node_disk_writes_completed_total{` + filtreDisquesEntiers + `}[5m])) > 1`

// exprDisqueLent0636 : expression posée par la 0.6.36 (partitions
// comprises), corrigée au démarrage si l'utilisateur ne l'a pas modifiée.
const exprDisqueLent0636 = `(rate(node_disk_read_time_seconds_total[5m]) + rate(node_disk_write_time_seconds_total[5m]))` +
	` / (rate(node_disk_reads_completed_total[5m]) + rate(node_disk_writes_completed_total[5m]))` +
	` > 0.2 and (rate(node_disk_reads_completed_total[5m]) + rate(node_disk_writes_completed_total[5m])) > 1`

// noteDoublons : note des règles corrigées le 28/11 (revue de sécurité, H1).
const noteDoublons = "expression corrigée par Mirador (revue du 28/11) : une série en double envoyée par une machine ne met plus la règle en erreur"

// correctionsPour : règles mirador posées sans durée « pendant » alors
// qu'il en faut une (expression d'origine → durée et note). Appliqué
// seulement si la règle n'a toujours aucune durée (pas modifiée).
var correctionsPour = map[string]struct {
	pour Duree
	note string
}{
	// MiseAJourAgentEchouee (vu le 19/11, pbs1) : un agent signale
	// aussi « vérification impossible » (HTTP 502 du proxy pendant un
	// redémarrage du serveur) ; corrigé au prochain essai, 15 min après.
	// 30 min : une coupure courte ne fait plus d'alerte ; un vrai échec
	// (retour arrière) dure, lui, jusqu'à la version suivante.
	"mirador_machine_maj_echec == 1": {Duree(30 * time.Minute),
		"durée « pendant » ajoutée par Mirador (SPEC § 61) : une vérification ratée une fois ne fait plus d'alerte"},
	// TraficWebSilence (SPEC § 223) : clé = expression déjà corrigée
	// (correctionsExpr passe avant) ; note déjà posée avec l'expression.
	normaliserExpr(exprTraficWebSilence): {Duree(15 * time.Minute), ""},
}

// correctionsPourRemplacee : durée « pendant » d'une règle de mirador
// changée (expression corrigée → durée d'avant, nouvelle durée). Appliqué
// seulement quand l'expression vient d'être corrigée et que la règle garde la
// durée d'avant (pas modifiée par l'utilisateur).
var correctionsPourRemplacee = map[string]struct{ avant, apres Duree }{
	// SondeEnEchec (SPEC § 244) : « deux essais ratés de suite » est dans
	// l'expression ; 1 min de plus retardait l'alerte d'un essai.
	normaliserExpr(ExprSondeEnEchec): {Duree(time.Minute), 0},
}

// noteTraficWebSilence : note de la correction du 15/12 (SPEC § 223).
const noteTraficWebSilence = "règle corrigée par Mirador (retour du 15/12) : plus d'alerte pour un site peu visité ; " +
	"silence de 30 min, seulement si le trafic d'hier était continu"

// AgentMuet (revue du 19/12, SPEC § 245) : le seuil fixe de 60 s faisait
// clignoter l'alerte pour un agent réglé à 1 min (lag jusqu'à 60 s + délai
// d'envoi). Le seuil est maintenant de deux relevés, 60 s au moins, d'après
// le rythme que l'agent annonce (mirador_agent_intervalle_secondes).
//   - 1re partie : machine qui annonce son rythme (agents à jour) ;
//   - 2e partie : ancien agent, sans ce rythme : 60 s comme avant ;
//   - 3e partie : muette depuis plus de 14 min (recouvre la fin des deux
//     premières, rythme sorti de la fenêtre de 15 min), jusqu'à 24 h ;
//   - 4e partie : au-delà de 23 h, heure des dernières métriques tenue par
//     le serveur (SPEC § 45).
//
// Mêmes étiquettes ({instance}) partout : une seule alerte continue. Coût :
// les deux premières parties ne lisent que 15 min ; la 3e lit 24 h comme
// avant (mesures : SPEC § 245).
const (
	exprAgentMuet45 = "min by (instance) (lag(node_uname_info[1d])) > 60\nor on (instance)\nmax by (instance) (time() - " +
		MetriqueDerniereReception + ") > 82800"
	// MetriqueIntervalleAgent : rythme d'envoi annoncé par l'agent (secondes).
	MetriqueIntervalleAgent = "mirador_agent_intervalle_secondes"
	ExprAgentMuet           = "min by (instance) (lag(node_uname_info[15m]))\n" +
		"  > on (instance) clamp_min(2 * max by (instance) (last_over_time(" + MetriqueIntervalleAgent + "[15m])), 60)\n" +
		"or on (instance)\n" +
		"min by (instance) (lag(node_uname_info[15m])) > 60\n" +
		"  unless on (instance) max by (instance) (last_over_time(" + MetriqueIntervalleAgent + "[15m]))\n" +
		"or on (instance)\n" +
		"min by (instance) (lag(node_uname_info[1d])) > 840\n" +
		"or on (instance)\n" +
		"max by (instance) (time() - " + MetriqueDerniereReception + ") > 82800"
	noteAgentMuet245 = "expression corrigée par Mirador (SPEC § 245) : seuil de deux relevés manqués, d'après le rythme d'envoi de la machine"
	descrAgentMuet45 = "Aucune donnée depuis plus d'une minute : agent arrêté, machine éteinte ou lien coupé. " +
		"Les alertes moins graves de la machine sont mises en sourdine pendant ce temps."
	descrAgentMuet = "Aucune donnée depuis deux relevés (1 minute au moins) : agent arrêté, machine éteinte ou lien coupé. " +
		"Les alertes moins graves de la machine sont mises en sourdine pendant ce temps."
	resumeAgentMuet = "{{ $labels.instance }} ne remonte plus de métriques"
)

// correctionsTextes : résumé et description d'une règle de mirador
// réécrits (SPEC § 223), seulement si la règle a l'expression corrigée
// (une expression de l'utilisateur garde ses textes) ; chacun n'est
// remplacé que s'il est encore celui d'origine.
var correctionsTextes = map[string]struct{ expr, resumeAvant, resume, descrAvant, descr string }{
	"TraficWebSilence": {exprTraficWebSilence, resumeTraficWebSilence090, resumeTraficWebSilence, descrTraficWebSilence090, descrTraficWebSilence},
	"SondeEnEchec":     {ExprSondeEnEchec, resumeSondeEnEchec0712, resumeSondeEnEchec, descrSondeEnEchec0712, descrSondeEnEchec},
	"OomKiller":        {exprOomKiller, resumeOomKiller0160, resumeOomKiller, descrOomKiller, descrOomKiller},
	"AgentMuet":        {ExprAgentMuet, resumeAgentMuet, resumeAgentMuet, descrAgentMuet45, descrAgentMuet},
	"CertificatSyslogBientotExpire": {exprCertificatSyslog, resumeCertificatSyslog0201, resumeCertificatSyslog,
		descrCertificatSyslog0351, descrCertificatSyslog},
	"MailDNSChange":                {exprMailDNSChange, resumeMailDNSChange, resumeMailDNSChange, descrMailDNSChange378, descrMailDNSChange},
	"DomaineExpireBientot":         {exprDomaineExpire, resumeDomaineExpire, resumeDomaineExpire, descrDomaineExpire470, descrDomaineExpire}, // SPEC § 472
	"SondeCertificatBientotExpire": {ExprSondeCertificat, resumeSondeCertificat0201, resumeSondeCertificat, descrSondeCertificat, descrSondeCertificat},
	"ServeurDisqueSeRemplitVite":   {exprServeurDisque, resumeServeurDisque, resumeServeurDisque, descrServeurDisque506, descrServeurDisque},
	"HeureNonSynchronisee":         {exprHeure, resumeHeure, resumeHeure, descrHeure410, descrHeure},
	// Pages déplacées dans le menu (SPEC § 452).
	"TacheEnEchec":          {exprTacheEchec, resumeTacheEchec, resumeTacheEchec, descrTacheEchec452, descrTacheEchec},
	"TacheEnEchecCritique":  {exprTacheEchecCritique, resumeTacheEchec, resumeTacheEchec, descrTacheEchec452, descrTacheEchec},
	"TacheEnRetard":         {exprTacheRetard, resumeTacheRetard, resumeTacheRetard, descrTacheRetard452, descrTacheRetard},
	"TacheEnRetardCritique": {exprTacheRetardCritique, resumeTacheRetard, resumeTacheRetard, descrTacheRetard452, descrTacheRetard},
	"ReglesEnErreur":        {exprReglesEnErreur, resumeReglesEnErreur, resumeReglesEnErreur, descrReglesEnErreur452, descrReglesEnErreur},
}

// expireDans : fin du résumé d'un certificat ou d'un domaine (revue du 02/01).
// Avant : « expire dans {{ $value | humanize }} jours », qui donnait « 333.3m
// jours » à 8 h de la fin, et un nombre négatif après.
const expireDans = "{{ if gt $value 0.0 }}expire dans {{ $value | jours }}{{ else }}a expiré{{ end }}"

// Certificat du site d'une sonde (SPEC § 81) ; « 0201 » : texte d'avant.
const (
	resumeSondeCertificat0201 = "Le certificat de {{ $labels.cible }} expire dans {{ $value | humanize }} jours"
	resumeSondeCertificat     = "Le certificat de {{ $labels.cible }} " + expireDans
	descrSondeCertificat      = "Certificat du site lu par la sonde {{ $labels.sonde }} : le renouveler (Let's Encrypt, " +
		"hébergeur…). Une valeur négative : déjà expiré."
)

// Disque du serveur (SPEC § 506). Une droite tracée sur 6 h suit un saut
// unique : 1 Go écrit d'un coup (image Docker, copie de sauvegarde) annonçait un
// disque plein avec 17 Go libres. Chacune des trois tranches de 2 h doit
// donc se remplir aussi, à la moitié de ce rythme au moins : un saut n'est que
// dans une seule, un vrai remplissage est dans les trois.
// « 506 » : l'expression et le texte d'avant.
const (
	exprServeurDisque506 = `predict_linear(mirador_disque_libre_octets[6h], 3 * 24 * 3600) < 0`
	exprServeurDisque    = exprServeurDisque506 +
		"\n  and predict_linear(mirador_disque_libre_octets[2h], 6 * 24 * 3600) < 0" +
		"\n  and predict_linear(mirador_disque_libre_octets[2h] offset 2h, 6 * 24 * 3600) < 0" +
		"\n  and predict_linear(mirador_disque_libre_octets[2h] offset 4h, 6 * 24 * 3600) < 0"
	resumeServeurDisque   = "Au rythme des 6 dernières heures, le disque du serveur sera plein dans moins de 3 jours"
	descrServeurDisque506 = "Le disque se remplit plus vite que prévu (brief, conservation des données). Vérifier la page " +
		"« Conservation des données » : plafonds de taille, volume de logs par jour."
	descrServeurDisque = "Le disque se remplit sans arrêt depuis 6 heures. La page « Conservation des données » dit si c'est Mirador " +
		"ou « Autres fichiers ». Pour ces derniers, sur le serveur : docker system df (images et cache) et journalctl --disk-usage."
)

// Tâches planifiées et règles en erreur : chemin des pages d'aujourd'hui
// (SPEC § 452) ; « 452 » : texte d'avant.
const (
	exprTacheEchec          = `mirador_tache_code != 0 and on (instance, source, tache) mirador_tache_suivie{gravite="warning"}`
	exprTacheEchecCritique  = `mirador_tache_code != 0 and on (instance, source, tache) mirador_tache_suivie{gravite="critical"}`
	exprTacheRetard         = `mirador_tache_echeance_timestamp_seconds{gravite="warning"} < time()`
	exprTacheRetardCritique = `mirador_tache_echeance_timestamp_seconds{gravite="critical"} < time()`
	resumeTacheEchec        = "Tâche {{ $labels.tache }} en échec sur {{ $labels.instance }} (code {{ $value }})"
	resumeTacheRetard       = "Tâche {{ $labels.tache }} en retard sur {{ $labels.instance }}"
	descrTacheEchec452      = "La dernière exécution de la tâche planifiée a échoué. Détail et historique : Sondes › Tâches planifiées."
	descrTacheEchec         = "La dernière exécution de la tâche planifiée a échoué. Détail et historique : Infrastructure › Tâches planifiées, ou Sauvegardes si c'en est une."
	descrTacheRetard452     = "La tâche planifiée n'a pas tourné à temps (fréquence attendue et marge : Sondes › Tâches planifiées)."
	descrTacheRetard        = "La tâche planifiée n'a pas tourné à temps (fréquence attendue et marge : Infrastructure › Tâches planifiées, ou Sauvegardes si c'en est une)."
	exprReglesEnErreur      = `max(mirador_regles_en_erreur) > 0`
	resumeReglesEnErreur    = "{{ $value | humanize }} règle(s) d'alerte en erreur : elles ne peuvent plus sonner"
	suiteReglesEnErreur     = " (ou la commande « regles ») pour voir quelles règles sont en erreur et le message de PromQL. " +
		"Souvent une expression modifiée à la main, ou des séries en double envoyées par une machine (token volé, agent modifié) : vérifier la machine citée."
	descrReglesEnErreur452 = "Que faire : ouvrir Alertes › Règles" + suiteReglesEnErreur
	descrReglesEnErreur    = "Que faire : ouvrir Configuration › Règles" + suiteReglesEnErreur
)

// HeureNonSynchronisee : Windows en plus (SPEC § 426).
const (
	exprHeure     = `min by (instance) (mirador_heure_synchronisee) == 0`
	resumeHeure   = "{{ $labels.instance }} ne met plus son horloge à l'heure"
	descrHeure410 = "Le système n'a plus reçu l'heure exacte depuis environ 9 h, ou jamais depuis son démarrage : l'horloge va dériver peu à peu " +
		"(codes à usage unique refusés, certificats, cluster, journaux mal datés). Que faire : « timedatectl », puis vérifier le service " +
		"(chrony, systemd-timesyncd ou ntpd) et que la machine joint son serveur de temps (port UDP 123)."
	descrHeure = "Le système n'a plus reçu l'heure exacte depuis environ 9 h (Windows : un jour), ou jamais depuis son démarrage, ou sa mise à l'heure est désactivée. " +
		"L'horloge va dériver peu à peu (codes à usage unique refusés, certificats, cluster, journaux mal datés). Que faire : « timedatectl » " +
		"(Windows : « w32tm /query /status »), puis vérifier le service de temps et que la machine joint son serveur (port UDP 123)."
)

// MailDNSChange (SPEC § 403) : ces changements sont page Domaines depuis le
// § 393, et le CAA (qui peut créer un certificat) est suivi aussi.
const (
	exprMailDNSChange     = `max by (domaine, quoi) (mirador_mail_dns_change) > 0`
	resumeMailDNSChange   = "DNS du domaine {{ $labels.domaine }} changé : {{ $labels.quoi }}"
	descrMailDNSChange378 = "Ce que l'enregistrement disait avant et dit maintenant : page Messagerie, onglet État. " +
		"Si personne ne l'a changé, l'accès au DNS du domaine est peut-être volé."
	descrMailDNSChange = "Ce que l'enregistrement disait avant et dit maintenant : page Domaines. " +
		"Si personne ne l'a changé, l'accès au DNS du domaine est peut-être volé."
)

// CertificatSyslogBientotExpire (SPEC § 391).
const (
	exprCertificatSyslog = `(mirador_collecteur_certificat_fin_timestamp_seconds - time()) / 86400 ` +
		`< on (instance) group_left () max by (instance) (mirador_collecteur_certificat_alerte_secondes) / 86400`
	resumeCertificatSyslog0201 = "Le certificat du syslog de {{ $labels.instance }} expire dans {{ $value | humanize }} jours"
	resumeCertificatSyslog     = "Le certificat du syslog de {{ $labels.instance }} " + expireDans
	descrCertificatSyslog0351  = "Le renouvellement automatique (30 jours avant) n'a pas réussi : voir la page du collecteur " +
		"(Certificat du syslog), puis « Renouveler maintenant »."
	descrCertificatSyslog = "Le renouvellement automatique (30 jours avant, ou au dernier tiers de la durée d'un certificat court) " +
		"n'a pas réussi : voir la page du collecteur (Certificat du syslog), puis « Renouveler maintenant »."
)

// OomKiller (SPEC § 239, retour du 18/12) : « 1.315 processus » ; le
// nombre est maintenant arrondi (fonction entier). La description ne
// change pas.
const (
	exprOomKiller       = `increase(node_vmstat_oom_kill[5m]) > 0`
	resumeOomKiller0160 = "Le noyau a tué {{ $value | humanize }} processus par manque de mémoire sur {{ $labels.instance }}"
	resumeOomKiller     = "Le noyau a tué {{ $value | entier }} processus par manque de mémoire sur {{ $labels.instance }}"
	descrOomKiller      = "Compteur oom_kill du noyau (/proc/vmstat). Le processus tué est écrit dans le journal " +
		"(« Out of memory: Killed process »)."
)

// SondeEnEchec (SPEC § 224.9) : « Sonde X en échec (-) » quand la sonde n'a
// pas de cible à part (le « - » du collecteur) ; la raison est maintenant
// jointe au message et à la page de l'alerte (mirador_sonde_erreur).
//
// Retour du 19/12 (SPEC § 244) : une sonde peut être réglée jusqu'à 1 h
// entre deux essais, mais les règles lisaient la dernière valeur des 5
// dernières minutes. Une sonde à 10 min sonnait au premier échec, se
// résolvait 5 min plus tard (série disparue), puis sonnait de nouveau ; la
// règle du certificat (« pendant 1 h ») ne sonnait jamais. Maintenant :
//   - les règles lisent la dernière valeur des 65 dernières minutes ;
//   - SondeEnEchec suit le nombre d'essais ratés de suite envoyé par la
//     sonde (mirador_sonde_echecs_suite) : deux de suite, quel que soit le
//     rythme, sans durée « pendant » ;
//   - collecteur d'avant ce compteur : aucun succès depuis 100 s (environ
//     deux essais ratés au rythme d'une minute, comme avant).
//
// Les séries d'une sonde changée (ancienne cible) sont écartées par le
// moteur (SondeConnue).
const (
	ExprSondeEnEchec = `max by (instance, sonde, type, cible) (last_over_time(mirador_sonde_echecs_suite[65m])) >= 2` +
		` or (max by (instance, sonde, type, cible) (max_over_time(mirador_sonde_succes[100s])) == 0` +
		` unless on (instance, sonde) last_over_time(mirador_sonde_echecs_suite[65m]))`
	// ExprSondeEnEchec1912 : expression d'avant le 19/12 (corrigée au démarrage).
	ExprSondeEnEchec1912 = `max by (instance, sonde, type, cible) (mirador_sonde_succes) == 0`
	ExprSondeLente       = `max by (instance, sonde, type, cible) (last_over_time(mirador_sonde_lente[65m])) == 1`
	exprSondeLente1912   = `max by (instance, sonde, type, cible) (mirador_sonde_lente) == 1`
	ExprSondeCertificat  = `(max by (instance, sonde, cible) (last_over_time(mirador_sonde_certificat_fin_timestamp_seconds[65m])) - time()) / 86400` +
		` < max by (instance, sonde, cible) (last_over_time(mirador_sonde_certificat_alerte_jours[65m]))`
	exprSondeCertificat1912 = `(max by (instance, sonde, cible) (mirador_sonde_certificat_fin_timestamp_seconds) - time()) / 86400` +
		` < max by (instance, sonde, cible) (mirador_sonde_certificat_alerte_jours)`
	noteSondes1912 = "expression corrigée par Mirador (retour du 19/12, SPEC § 244) : sondes réglées à plus de 5 min entre deux essais"
)

const (
	resumeSondeEnEchec0712 = "Sonde {{ $labels.sonde }} en échec ({{ $labels.cible }})"
	resumeSondeEnEchec     = `Sonde {{ $labels.sonde }} en échec{{ if and $labels.cible (ne $labels.cible "-") }} ({{ $labels.cible }}){{ end }}`
	descrSondeEnEchec0712  = "L'essai ne passe plus (pas de réponse, mauvais code, contenu attendu absent…). " +
		"La raison est sur la page Sondes. Faite depuis {{ $labels.instance }}."
	descrSondeEnEchec = "L'essai ne passe plus (pas de réponse, mauvais code, contenu attendu absent…) : " +
		"la raison exacte est donnée dans le message et sur la page de l'alerte. Faite depuis {{ $labels.instance }}."
)

const (
	exprDomaineExpire       = `(max by (domaine) (last_over_time(mirador_domaine_expiration_timestamp_seconds[2h])) - time()) / 86400 < 30`
	resumeDomaineExpire0201 = "Le nom de domaine {{ $labels.domaine }} expire dans {{ $value | humanize }} jours"
	resumeDomaineExpire     = "Le nom de domaine {{ $labels.domaine }} " + expireDans
	descrDomaineExpire470   = "Date lue chez le registre (RDAP) une fois par jour. Renouveler le domaine chez le bureau " +
		"d'enregistrement, ou vérifier le renouvellement automatique."
	descrDomaineExpire = "Date lue une fois par jour chez le registre (RDAP), ou écrite dans les notes du domaine. Renouveler le domaine " +
		"chez le bureau d'enregistrement, ou vérifier le renouvellement automatique."
)

// noteWebhook274 : la fin annoncée par l'outil était ignorée tant que la
// machine rattachée ne répondait pas (réglage « garder » par défaut).
const noteWebhook274 = "corrigée par Mirador (SPEC § 274) : la fin annoncée par l'outil ferme l'alerte même si la machine est muette"

// reglesEvenement : règles sur une série écrite par le serveur pour un
// événement passé → mesure lue. Avec le réglage « garder », l'alerte d'une
// machine éteinte ou supprimée du réseau restait ouverte pour toujours (« C'est
// moi » compris), alors que l'événement était passé (revue du 25/12).
var reglesEvenement = map[string]string{
	"SshAdresseNouvelle":      "mirador_ssh_adresse_nouvelle",
	"SshReussiApresEchecs":    "mirador_ssh_reussi_apres_echecs",
	"CompteModifie":           "mirador_cyber_changement",
	"DroitsAdminDonnes":       "mirador_cyber_changement",
	"SudoRefuse":              "mirador_cyber_sudo_refus",
	"FichierSensibleModifie":  "mirador_cyber_changement",
	"TacheSystemeModifiee":    "mirador_cyber_changement",
	"TraceDePiratage":         "mirador_cyber_trace",
	"ProgrammeEfface":         "mirador_cyber_trace",
	"DroitsRootNouveau":       "mirador_cyber_changement",
	"SuiteSuspecte":           "mirador_cyber_suite",
	"SshHeureInhabituelle":    "mirador_cyber_horaire",
	"SortieSuspecte":          "mirador_cyber_sortie",
	"FichierSensibleExpose":   "mirador_cyber_web_servi",
	"AttaquesWeb":             "mirador_cyber_web_attaques",
	"SshAttaque":              "mirador_cyber_ssh_attaque",
	"SshAttaqueLente":         "mirador_cyber_ssh_lente",
	"WindowsConnexionsRatees": "mirador_cyber_win_rates",
	"JournalSecuriteEfface":   "mirador_cyber_win_journal_vide",
	"AlerteLogsCritique":      "mirador_cyber_logs",
	"AlerteLogs":              "mirador_cyber_logs",
	"AlerteLogsInfo":          "mirador_cyber_logs",
}

// cleEvenements : correction faite (une seule fois par base) : « garder »
// choisi ensuite par l'utilisateur est respecté.
const cleEvenements = "alertes_evenements_fermer"

const noteEvenement = "corrigée par Mirador (revue du 25/12) : l'alerte se ferme quand l'événement est passé, même si la machine est muette"

// normaliserExpr : espaces et retours à la ligne réduits à un espace.
func normaliserExpr(expr string) string {
	return strings.Join(strings.Fields(expr), " ")
}

// corrigerExpr renvoie l'expression corrigée et la note, si l'expression
// est une de celles à corriger.
func corrigerExpr(expr string) (string, string, bool) {
	c, ok := correctionsExpr[normaliserExpr(expr)]
	if m := reConteneurArrete.FindStringSubmatch(normaliserExpr(expr)); m != nil {
		return ExprConteneurArrete(m[1]), noteConteneurArrete, true
	}
	return c.nouvelle, c.note, ok
}

// CorrigerRegles applique les corrections aux règles déjà en base
// (démarrage du serveur). Renvoie le nombre de règles corrigées ; trace
// dans le journal d'audit (Enregistrer).
func CorrigerRegles(ctx context.Context, db *sql.DB, maintenant time.Time) (int, error) {
	regles, err := ListerRegles(ctx, db)
	if err != nil {
		return 0, err
	}
	var evenementsFaits bool
	if err := db.QueryRowContext(ctx, `SELECT count(*) > 0 FROM reglages WHERE cle = ?`, cleEvenements).Scan(&evenementsFaits); err != nil {
		return 0, err
	}
	var aCorriger []Regle
	ajouterNote := func(r *Regle, note string) {
		if r.Note == "" {
			r.Note = note
		} else {
			r.Note += " ; " + note
		}
	}
	majuscules := textesAvantMajuscule()
	fournies := map[string]Regle{}
	for _, r := range ReglesMirador() {
		fournies[r.Nom] = r
	}
	for _, r := range regles {
		corrigee := majusculeRegle(&r, majuscules) // d'abord : les notes sont comparées plus bas
		if nouvelle, note, ok := corrigerExpr(r.Expr); ok {
			r.Expr = nouvelle
			ajouterNote(&r, note)
			corrigee = true
		}
		// Seulement au passage où l'expression vient d'être corrigée : après,
		// « pendant 1 min » est un choix de l'utilisateur (SPEC § 274 : il
		// était remis à 0 à chaque démarrage du serveur).
		if c, ok := correctionsPourRemplacee[normaliserExpr(r.Expr)]; ok && corrigee && r.Pour == c.avant {
			r.Pour = c.apres
			corrigee = true
		}
		if c, ok := correctionsPour[normaliserExpr(r.Expr)]; ok && r.Pour == 0 {
			r.Pour = c.pour
			if c.note != "" {
				ajouterNote(&r, c.note)
			}
			corrigee = true
		}
		// Webhooks entrants (SPEC § 274) : une seule fois (la note le dit, avec
		// ou sans son renvoi au cahier des charges, SPEC § 535).
		if strings.HasPrefix(r.Nom, "WebhookEntrant") && strings.HasPrefix(r.Expr, `mirador_webhook_alerte{`) &&
			r.Absence == AbsenceGarder && !strings.Contains(NoteLisible(r.Note), NoteLisible(noteWebhook274)) {
			r.Absence = AbsenceFermer
			ajouterNote(&r, noteWebhook274)
			corrigee = true
		}
		// Événements de sécurité et alertes sur les logs. Une expression qui ne
		// lit plus la mesure d'origine est à l'utilisateur.
		if mesure := reglesEvenement[r.Nom]; !evenementsFaits && mesure != "" && r.Origine == "mirador" &&
			strings.Contains(r.Expr, mesure) && r.Absence == AbsenceGarder {
			r.Absence = AbsenceFermer
			ajouterNote(&r, noteEvenement)
			corrigee = true
		}
		if c, ok := correctionsTextes[r.Nom]; ok && normaliserExpr(r.Expr) == normaliserExpr(c.expr) {
			if r.Resume == c.resumeAvant {
				r.Resume, corrigee = c.resume, true
			}
			if r.Description == c.descrAvant {
				r.Description, corrigee = c.descr, true
			}
		}
		corrigee = corrigerTexteSeuil(&r, fournies) || corrigee // en dernier : l'expression est à jour
		if corrigee {
			aCorriger = append(aCorriger, r)
		}
	}
	n := 0
	if len(aCorriger) > 0 {
		if n, err = Enregistrer(ctx, db, aCorriger, "mirador", maintenant); err != nil {
			return n, err
		}
	}
	if !evenementsFaits {
		_, err = db.ExecContext(ctx, `INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, 'true', ?, 'mirador')`,
			cleEvenements, maintenant.Unix())
	}
	return n, err
}

// --- Règles renommées (SPEC § 65) -------------------------------------------------

// textesApplication : résumé et description des règles des applications.
var textesApplication = map[string][2]string{
	"ApplicationEnPanne": {"Application {{ $labels.service }} en panne",
		"Un élément « clé » de l'application a un problème (machine muette, conteneur arrêté ou non sain, " +
			"sonde en échec). Détail sur la page Applications."},
	"ApplicationDegradee": {"Application {{ $labels.service }} dégradée",
		"Un élément de l'application a un problème, mais l'application marche encore. Détail sur la page Applications."},
}

// reglesRenommees : ancien nom → nouveau, avec les textes d'origine (remplacés
// seulement s'ils n'ont pas été changés par l'utilisateur).
var reglesRenommees = []struct {
	ancien, nouveau               string
	resumeAvant, descriptionAvant string
}{
	{"ServiceEnPanne", "ApplicationEnPanne", "Service {{ $labels.service }} en panne",
		"Un élément « clé » du service a un problème (machine muette, conteneur arrêté ou non sain, sonde en échec). Détail sur la page Services."},
	{"ServiceDegrade", "ApplicationDegradee", "Service {{ $labels.service }} dégradé",
		"Un élément du service a un problème, mais le service marche encore. Détail sur la page Services."},
}

// RenommerRegles : règles déjà en base sous leur ancien nom (« Services »
// renommés « Applications » le 19/11) passées sous le nouveau, réglages de
// l'utilisateur gardés (activation, durée, gravité, expression). À appeler
// avant PoserDefauts (sinon la règle serait posée une seconde fois). Les
// alertes passées gardent l'ancien nom ; une alerte en cours est fermée et
// rouverte sous le nouveau nom au cycle suivant.
func RenommerRegles(ctx context.Context, db *sql.DB, maintenant time.Time) (int, error) {
	regles, err := ListerRegles(ctx, db)
	if err != nil {
		return 0, err
	}
	parNom := map[string]Regle{}
	for _, r := range regles {
		parNom[r.Nom] = r
	}
	n := 0
	for _, x := range reglesRenommees {
		r, ok := parNom[x.ancien]
		if _, deja := parNom[x.nouveau]; !ok || deja {
			continue
		}
		r.Nom = x.nouveau
		if r.Resume == x.resumeAvant {
			r.Resume = textesApplication[x.nouveau][0]
		}
		if r.Description == x.descriptionAvant {
			r.Description = textesApplication[x.nouveau][1]
		}
		note := "renommée par Mirador (SPEC § 65) : ancien nom " + x.ancien
		if r.Note == "" {
			r.Note = note
		} else {
			r.Note += " ; " + note
		}
		if _, err := Enregistrer(ctx, db, []Regle{r}, "mirador", maintenant); err != nil {
			return n, err
		}
		if err := Supprimer(ctx, db, x.ancien, "mirador", maintenant); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}
