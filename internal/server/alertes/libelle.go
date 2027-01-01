// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Libellé lisible d'une règle d'alerte (SPEC § 73) : le nom technique
// « MiseAJourAgentEchouee » devient « Mise à jour de l'agent échouée ».
// Affichage seulement : le nom technique reste l'identifiant (filtres,
// liens, export YAML, notifications) et s'affiche en infobulle.
//
// 1. Libellés écrits à la main pour les règles connues (défauts mirador
//    et règles courantes de l'import vmalert).
// 2. Sinon : le nom est coupé aux majuscules, mis en minuscules, et les
//    mots connus reprennent leurs accents (« echouee » → « échouée ») ou
//    leur écriture (« cpu » → « CPU », « opnsense » → « OPNsense »).

// libellesRegles : règles dont la découpe automatique ne donne pas une
// phrase naturelle.
var libellesRegles = map[string]string{ // #nosec G101 -- « MailMotDePasseVole » est un nom de règle, pas un mot de passe
	// Cybersécurité (SPEC § 343 à 346).
	"SshReussiApresEchecs":                 "SSH réussi après des échecs",
	"FailleExploiteeACorriger":             "Faille déjà exploitée à corriger",
	"CompteModifie":                        "Compte créé, supprimé ou modifié",
	"DroitsAdminDonnes":                    "Droits d'administration donnés",
	"SudoRefuse":                           "sudo refusé",
	"FichierSensibleModifie":               "Fichier sensible modifié",
	"TacheSystemeModifiee":                 "Tâche ou service modifié",
	"TraceDePiratage":                      "Trace de piratage possible",
	"ProgrammeEfface":                      "Programme dont le fichier a disparu",
	"DroitsRootNouveau":                    "Nouveau fichier avec les droits root",
	"PortInternetNouveau":                  "Nouveau port ouvert sur Internet",
	"AdresseSurListeNoire":                 "Adresse sur une liste noire",
	"MailEnvoiInhabituel":                  "Beaucoup de mails envoyés",
	"TunnelCoupe":                          "Tunnel coupé",
	"PangolinIllisible":                    "Serveur Pangolin muet",
	"CrowdsecIllisible":                    "CrowdSec muet",
	"CrowdsecSansAlerte":                   "CrowdSec ne détecte plus rien",
	"CrowdsecPic":                          "Pic d'attaques vu par CrowdSec",
	"MailIllisible":                        "Serveur de messagerie muet",
	"MailPicEnvoi":                         "Envois de mails inhabituels",
	"MailTransfertNouveau":                 "Nouveau transfert de mails vers l'extérieur",
	"SshAttaqueLente":                      "Attaque lente sur SSH",
	"SauvegardeIllisible":                  "Sauvegarde de Mirador illisible",
	"CopieDistanteIllisible":               "Copie distante de Mirador illisible",
	"SshAttaque":                           "Attaque sur SSH",
	"MailAttaque":                          "Attaque sur la messagerie",
	"MailMotDePasseVole":                   "Boîte mail peut-être piratée",
	"MailDNSChange":                        "DNS d'un domaine changé",
	"EcheanceProche":                       "Échéance bientôt (contrat, licence…)",
	"DomaineServeursDNS":                   "Serveurs DNS d'un domaine changés",
	"DomaineRegistre":                      "Domaine peut-être transféré",
	"DomaineAdresse":                       "Adresse d'un site changée",
	"BaseInjoignable":                      "Base de données injoignable",
	"BaseConnexionsPresquePleines":         "Connexions à la base presque toutes prises",
	"BaseCopieArretee":                     "Copie de la base arrêtée",
	"BaseCopieEnRetard":                    "Copie de la base en retard",
	"BaseGrossitVite":                      "Base qui grossit vite",
	"FichierBaseGrossitVite":               "Base qui grossit vite (fichier)",
	"JournalBaseGonfle":                    "Journal de base jamais vidé",
	"RedisPresquePlein":                    "Redis presque plein",
	"RedisEcritureRatee":                   "Redis n'écrit plus sur le disque",
	"CopieRedisCoupee":                     "Copie Redis coupée",
	"MembreMongoAbsent":                    "Membre MongoDB perdu",
	"CopieMongoEnRetard":                   "Copie MongoDB en retard",
	"BaseTransactionOubliee":               "Transaction oubliée dans la base",
	"CertificatInconnu":                    "Certificat inconnu pour un domaine",
	"MailDMARCEchec":                       "Mails recalés par DMARC",
	"MailFileAttente":                      "Mails en attente",
	"MailBoitePleine":                      "Boîte mail presque pleine",
	"MailNomInverse":                       "Serveur mail sans nom inverse",
	"MailCertificatExpire":                 "Certificat des ports mail",
	"SuiteSuspecte":                        "Suite d'actions suspecte",
	"SshHeureInhabituelle":                 "SSH à une heure inhabituelle",
	"SortieSuspecte":                       "Connexion vers une adresse malveillante",
	"FichierSensibleExpose":                "Fichier sensible exposé sur le web",
	"AttaquesWeb":                          "Attaques web",
	"WindowsConnexionsRatees":              "Connexions Windows ratées",
	"AdresseBloqueePasse":                  "Adresse bloquée qui passe encore",
	"NouveauPortEnEcoute":                  "Nouveau port en écoute",
	"JournalSecuriteEfface":                "Journal de sécurité effacé",
	"AlerteLogsCritique":                   "Alerte sur les logs (critique)",
	"AlerteLogs":                           "Alerte sur les logs",
	"AlerteLogsInfo":                       "Alerte sur les logs (info)",
	"AgentMuet":                            "Agent muet",
	"ListeBlocagePlusLue":                  "Liste de blocage plus lue",
	"MiseAJourAgentEchouee":                "Mise à jour de l'agent échouée",
	"AgentPlanteEnBoucle":                  "Agent qui s'arrête sans cesse",
	"MisesAJourSecuriteEnAttente":          "Mises à jour de sécurité en attente",
	"OomKiller":                            "Processus tué (manque de mémoire)",
	"ConteneurTueParOOM":                   "Conteneur tué (manque de mémoire)",
	"ServiceDuModeleAbsent":                "Service du modèle absent",
	"ServeurDisqueSeRemplitVite":           "Disque du serveur : se remplit vite",
	"ServeurDisquePresquePlein":            "Disque du serveur presque plein",
	"EvaluationAlertesLente":               "Évaluation des alertes lente",
	"ReglesEnErreur":                       "Règles d'alerte en erreur",
	"DisqueLent":                           "Disque lent",
	"ProcesseurPrisParHebergeur":           "Processeur pris par l'hébergeur",
	"ConntrackPresquePlein":                "Table des connexions presque pleine",
	"DescripteursPresqueEpuises":           "Fichiers ouverts presque épuisés",
	"ConteneurTresBavard":                  "Conteneur très bavard (réseau)",
	"TraficWebErreurs":                     "Site web : trop d'erreurs 5xx",
	"TraficWebLent":                        "Site web lent",
	"TraficWebSilence":                     "Site web silencieux",
	"TraficWebScan":                        "Balayage d'un site web",
	"JournalAccesIllisible":                "Journal d'accès illisible",
	"PointsEcartes":                        "Mesures écartées par le serveur",
	"SauvegardeTropAncienne":               "Sauvegarde trop ancienne",
	"ProxmoxInviteCpuSature":               "Proxmox : CPU d'un invité saturé",
	"ProxmoxConteneurMemoireSaturee":       "Proxmox : mémoire d'un conteneur saturée",
	"DhcpPlagePresquePleine":               "Plage DHCP presque pleine",
	"DhcpPlagePleine":                      "Plage DHCP pleine",
	"DhcpServeurInconnu":                   "Serveur DHCP inconnu sur le réseau",
	"HeureNonSynchronisee":                 "Horloge plus mise à l'heure",
	"ProxmoxQuorumPerdu":                   "Proxmox : quorum du cluster perdu",
	"ProxmoxNoeudHorsCluster":              "Proxmox : nœud sorti du cluster",
	"ProxmoxReplicationEnEchec":            "Proxmox : réplication en échec",
	"ProxmoxListeInvitesIndisponible":      "Proxmox : liste des invités indisponible",
	"CertificatSyslogBientotExpire":        "Certificat syslog bientôt expiré",
	"SondeCertificatBientotExpire":         "Certificat d'un site bientôt expiré",
	"CertificatSyslogRenouvellementEchoue": "Renouvellement du certificat syslog échoué",
	"IoDisqueSature":                       "Disque saturé (entrées / sorties)",
	"LoadAverageEleve":                     "Charge système élevée",
	"SynologyMiseAJourDSM":                 "Synology : mise à jour DSM disponible",
	"UnifiMiseAJourDisponible":             "UniFi : mise à jour disponible",
	"TacheEnEchec":                         "Tâche planifiée en échec",
	"TacheEnEchecCritique":                 "Tâche planifiée en échec (critique)",
	"TacheEnRetard":                        "Tâche planifiée en retard",
	"TacheEnRetardCritique":                "Tâche planifiée en retard (critique)",
	"TacheAnormale":                        "Tâche planifiée inhabituelle",
	"Inhabituel":                           "Inhabituel pour cette heure-ci",
	"InhabituelBas":                        "Inhabituellement bas pour cette heure-ci",
	"VMSansSauvegarde":                     "VM sans sauvegarde planifiée",
	"Watchdog":                             "Watchdog (test de la chaîne d'alerte)",
	"OpnsenseRedemarre":                    "OPNsense a redémarré",
	"UnifiEquipementRedemarre":             "UniFi : équipement redémarré",
	"ConteneurMemoireSaturee":              "Mémoire du conteneur saturée",
	"CollecteCertificatsMuette":            "Collecte des certificats muette",
	"PhysiqueSecteursEnAttente":            "Disque : secteurs illisibles",
	"PhysiqueErreursDisque":                "Disque : nouvelles erreurs non corrigées",
	"PhysiqueReserveBasse":                 "SSD : réserve presque finie",
	"DisqueSaturationPrevue":               "Disque bientôt plein (prévision)",
	// Noms découpés illisibles ou non traduits (revue du 22/12, SPEC § 285).
	"OnduleurReseauSurBatterie":     "Onduleur sur batterie",
	"OnduleurReseauBatterieFaible":  "Onduleur : batterie presque vide",
	"OnduleurReseauAlarme":          "Onduleur : alarme",
	"OnduleurReseauSurcharge":       "Onduleur trop chargé",
	"OnduleurReseauAutonomieCourte": "Onduleur : autonomie trop courte",
	"OnduleurReseauSansProtection":  "Onduleur en mode détourné (bypass)",
	"OnduleurReseauInjoignable":     "Onduleur injoignable",
	"BmcSanteDegradee":              "Carte de gestion : santé dégradée",
	"BmcSanteCritique":              "Carte de gestion : santé critique",
	"BmcInjoignable":                "Carte de gestion injoignable",
	"LienPlusLent":                  "Lien réseau plus lent que d'habitude",
	"InstantaneAncien":              "Instantané ancien",
	"SauvegardePBSAncienne":         "Sauvegarde PBS ancienne",
	"SauvegardeAPIIllisible":        "Serveur de sauvegarde illisible",
	"DepotSauvegardePlein":          "Dépôt de sauvegarde presque plein",
	"DepotSauvegardeHorsLigne":      "Dépôt de sauvegarde hors ligne",
	"WebhookEntrantCritique":        "Alerte critique reçue par webhook",
	"WebhookEntrantInfo":            "Information reçue par webhook",
	"IntegrationEnErreur":           "Intégration en erreur",
	"FreeBSDCpuEleve":               "FreeBSD : CPU élevé",
	"FreeBSDChargeElevee":           "FreeBSD : charge élevée",
	"FreeBSDMemoireFaible":          "FreeBSD : mémoire faible",
	"FreeBSDDisqueFaible":           "FreeBSD : disque presque plein",
	"FreeBSDInodesFaibles":          "FreeBSD : inodes presque épuisés",
	"FreeBSDDisqueBientotPlein":     "FreeBSD : disque bientôt plein",
	"FreeBSDErreursReseau":          "FreeBSD : erreurs réseau",
	"FreeBSDRedemarre":              "FreeBSD : a redémarré",
	"FreeBSDTraficAnormal":          "FreeBSD : trafic anormal",
	// Règles des modèles : « Linux charge élevée », « Cert expire bientôt »,
	// « Port ferme » s'affichaient sans deux-points ni accents (SPEC § 564).
	"BmcCapteurEnPanne":              "Carte de gestion : capteur en panne",
	"CertCollecteMuette":             "Certificats : plus de relevé",
	"CertExpireBientot":              "Certificat expire bientôt",
	"CertExpireTresBientot":          "Certificat expire très bientôt",
	"CertIllisibles":                 "Certificats illisibles",
	"DockerConteneurTueOOM":          "Docker : conteneur tué (manque de mémoire)",
	"DockerDemonInjoignable":         "Docker ne répond plus",
	"DossierSauvegardeAbsent":        "Dossier de sauvegarde absent",
	"DossierSauvegardeVide":          "Dossier de sauvegarde vide",
	"HoteInjoignable":                "Hôte injoignable",
	"LinuxChargeElevee":              "Linux : charge élevée",
	"LinuxCpuEleve":                  "Linux : CPU élevé",
	"LinuxDisqueBientotPlein":        "Linux : disque bientôt plein",
	"LinuxDisqueFaible":              "Linux : disque presque plein",
	"LinuxErreursReseau":             "Linux : erreurs réseau",
	"LinuxInodesFaibles":             "Linux : inodes presque épuisés",
	"LinuxIoDisqueSature":            "Linux : disque saturé (entrées / sorties)",
	"LinuxMemoireFaible":             "Linux : mémoire faible",
	"LinuxPareFeuOuvert":             "Linux : pare-feu ouvert",
	"LinuxRedemarre":                 "Linux : a redémarré",
	"LinuxServiceAutoArrete":         "Linux : service automatique arrêté",
	"LinuxServiceEnBoucle":           "Linux : service qui redémarre en boucle",
	"LinuxServiceEnEchec":            "Linux : service en échec",
	"LinuxSwapIntensif":              "Linux : swap très utilisé",
	"LinuxTraficAnormal":             "Linux : trafic anormal",
	"LinuxTraficSortantEleve":        "Linux : trafic sortant élevé",
	"NasAlimentationEnPanne":         "NAS : alimentation en panne",
	"NasDisqueAvertissement":         "NAS : disque à surveiller",
	"NasDisqueChaud":                 "NAS : disque trop chaud",
	"NasDisqueCritique":              "NAS : disque en mauvais état",
	"NasInjoignable":                 "NAS injoignable",
	"NasMiseAJourDSM":                "NAS : mise à jour DSM disponible",
	"NasNouveauxSecteursDefectueux":  "NAS : nouveaux secteurs défectueux",
	"NasOnduleurSurBatterie":         "NAS : onduleur sur batterie",
	"NasSystemeEnPanne":              "NAS : système en panne",
	"NasTemperatureElevee":           "NAS : température élevée",
	"NasVentilateurHS":               "NAS : ventilateur en panne",
	"NasVolumeDegrade":               "NAS : volume dégradé",
	"NasVolumeEnReparation":          "NAS : volume en réparation",
	"NasVolumePlein":                 "NAS : volume plein",
	"NasVolumePresquePlein":          "NAS : volume presque plein",
	"PhysiqueDisqueChaud":            "Disque : trop chaud",
	"PhysiqueSecteursRealloues":      "Disque : secteurs remplacés",
	"PhysiqueSmartEnEchec":           "Disque : contrôle SMART en échec",
	"PhysiqueTemperatureElevee":      "Machine : température élevée",
	"PortFerme":                      "Port fermé",
	"RaidGrappeDegradee":             "Grappe RAID dégradée",
	"ReseauCpuEleve":                 "Réseau : CPU élevé",
	"ReseauEquipementDeconnecte":     "Réseau : équipement déconnecté",
	"ReseauEquipementRedemarre":      "Réseau : équipement redémarré",
	"ReseauErreursPort":              "Réseau : erreurs sur un port",
	"ReseauMemoireSaturee":           "Réseau : mémoire saturée",
	"ReseauMiseAJourDisponible":      "Réseau : mise à jour disponible",
	"ReseauTemperatureElevee":        "Réseau : température élevée",
	"ResolutionDNSEchouee":           "Résolution DNS échouée",
	"RouteurCpuEleve":                "Routeur : CPU élevé",
	"RouteurDisquePlein":             "Routeur : disque plein",
	"RouteurDisquePresquePlein":      "Routeur : disque presque plein",
	"RouteurErreursInterface":        "Routeur : erreurs sur une interface",
	"RouteurEtatsAnormaux":           "Routeur : trop d'états d'un coup",
	"RouteurLatenceElevee":           "Routeur : latence élevée",
	"RouteurMemoireFaible":           "Routeur : mémoire faible",
	"RouteurPertesPaquets":           "Routeur : pertes de paquets",
	"RouteurRedemarre":               "Routeur : a redémarré",
	"RouteurSwapUtilise":             "Routeur : swap utilisé",
	"RouteurTableEtatsPleine":        "Routeur : table d'états pleine",
	"RouteurTableEtatsPresquePleine": "Routeur : table d'états presque pleine",
	"SshAdresseNouvelle":             "SSH depuis une nouvelle adresse",
	"WebCertificatExpire":            "Serveur web : certificat expire bientôt",
	"WebInjoignable":                 "Serveur web injoignable",
	"WebLent":                        "Serveur web lent",
	"ZfsPoolDegrade":                 "Pool ZFS dégradé",
	"WindowsCpuEleve":                "Windows : CPU élevé",
	"WindowsMemoireFaible":           "Windows : mémoire faible",
	"WindowsMemoireEngagee":          "Windows : mémoire engagée élevée",
	"WindowsDisqueFaible":            "Windows : disque presque plein",
	"WindowsDisqueBientotPlein":      "Windows : disque bientôt plein",
	"WindowsServiceAutoArrete":       "Windows : service automatique arrêté",
	"WindowsErreursReseau":           "Windows : erreurs réseau",
	"WindowsRedemarre":               "Windows : a redémarré",
	"WindowsTraficAnormal":           "Windows : trafic anormal",
}

// motsRegles : écriture des mots une fois le nom découpé et mis en
// minuscules (accents, sigles, marques).
var motsRegles = map[string]string{
	// accents
	"a": "à", "arrete": "arrêté", "arretee": "arrêtée",
	"bientot": "bientôt", "decalee": "décalée", "decale": "décalé",
	"deconnecte": "déconnecté", "defectueux": "défectueux",
	"degrade": "dégradé", "degradee": "dégradée", "echec": "échec",
	"echoue": "échoué", "echouee": "échouée", "eleve": "élevé", "elevee": "élevée",
	"equipement": "équipement", "equipements": "équipements",
	"etat": "état", "etats": "états", "evaluation": "évaluation",
	"memoire": "mémoire",
	"sante":   "santé", "instantane": "instantané", "depot": "dépôt", "engagee": "engagée",
	"modele": "modèle", "prevue": "prévue", "realloues": "réalloués",
	"redemarrage": "redémarrage", "redemarre": "redémarre",
	"reparation": "réparation", "reseau": "réseau", "saturee": "saturée",
	"sature": "saturé", "securite": "sécurité", "systeme": "système",
	"temperature": "température", "tres": "très", "tue": "tué",
	"utilise": "utilisé", "detecte": "détecté", "degradation": "dégradation",
	"donnees": "données", "delai": "délai", "hote": "hôte", "resolution": "résolution", "ferme": "fermé",
	// SPEC § 259.1 : libellés montrés sur la page Intégrations.
	"integration": "intégration", "invite": "invité", "invites": "invités",
	// sigles et marques
	"bmc": "BMC", "pbs": "PBS", "api": "API",
	"cpu": "CPU", "dns": "DNS", "dsm": "DSM", "hs": "HS", "http": "HTTP",
	"https": "HTTPS", "oom": "OOM", "raid": "RAID", "smart": "SMART",
	"ssl": "SSL", "tcp": "TCP", "tls": "TLS", "ups": "UPS", "vpn": "VPN",
	"nas": "NAS", "ssh": "SSH", "cert": "certificat",
	"zfs": "ZFS", "io": "E/S",
	"docker": "Docker", "opnsense": "OPNsense", "proxmox": "Proxmox",
	"synology": "Synology", "unifi": "UniFi", "systemd": "systemd",
	"pve": "Proxmox",
}

// expressionsRegles : suites de mots à réécrire après la découpe.
var expressionsRegles = []struct{ de, vers string }{
	{"pare feu", "pare-feu"},
	{"load average", "charge système"},
	{"pertes paquets", "pertes de paquets"},
	{"erreurs interface", "erreurs d'interface"},
	{"erreurs port", "erreurs de port"},
	{"table états", "table d'états"},
}

// marquesRegles : un nom qui commence par une marque devient
// « Marque : reste » (« OPNsense : CPU élevé »), sauf si le reste tient en
// un mot (« OPNsense muet »).
var marquesRegles = map[string]bool{
	"Docker": true, "OPNsense": true, "Proxmox": true, "Synology": true, "UniFi": true,
}

// Libelle rend le libellé lisible d'une règle d'alerte.
func Libelle(nom string) string {
	if l, ok := libellesRegles[nom]; ok {
		return l
	}
	mots := couperNom(nom)
	if len(mots) == 0 {
		return nom
	}
	for i, m := range mots {
		bas := strings.ToLower(m)
		if v, ok := motsRegles[bas]; ok {
			mots[i] = v
		} else if estSigle(m) {
			mots[i] = m // sigle inconnu (« NAS ») : gardé tel quel
		} else {
			mots[i] = bas
		}
	}
	texte := strings.Join(mots, " ")
	if len(mots) > 2 && marquesRegles[mots[0]] {
		texte = mots[0] + " : " + strings.Join(mots[1:], " ")
	}
	for _, e := range expressionsRegles {
		texte = strings.ReplaceAll(texte, e.de, e.vers)
	}
	return majuscule(texte)
}

// couperNom découpe « ServiceSystemdEnEchec » en [Service Systemd En
// Echec], « ConteneurTueParOOM » en [Conteneur Tue Par OOM],
// « disque_plein » en [disque plein]. Un sigle suivi d'un mot
// (« HTTPCode ») est coupé avant la dernière majuscule.
func couperNom(nom string) []string {
	var mots []string
	r := []rune(nom)
	debut := 0
	ajouter := func(fin int) {
		if fin > debut {
			mots = append(mots, string(r[debut:fin]))
		}
	}
	for i := 0; i < len(r); i++ {
		c := r[i]
		if c == '_' || c == '-' || c == ' ' {
			ajouter(i)
			debut = i + 1
			continue
		}
		if i == debut {
			continue
		}
		p := r[i-1]
		switch {
		// minuscule ou chiffre → majuscule : nouveau mot
		case unicode.IsUpper(c) && (unicode.IsLower(p) || unicode.IsDigit(p)):
			ajouter(i)
			debut = i
		// fin d'un sigle : « OOMKiller » → OOM | Killer
		case unicode.IsUpper(c) && unicode.IsUpper(p) && i+1 < len(r) && unicode.IsLower(r[i+1]):
			ajouter(i)
			debut = i
		}
	}
	ajouter(len(r))
	return mots
}

// estSigle : mot d'au moins deux lettres, toutes en majuscules.
func estSigle(m string) bool {
	n := 0
	for _, c := range m {
		if unicode.IsLetter(c) {
			if !unicode.IsUpper(c) {
				return false
			}
			n++
		}
	}
	return n >= 2
}

// majuscule : première lettre en majuscule.
func majuscule(s string) string {
	r, n := utf8.DecodeRuneInString(s)
	if r == utf8.RuneError {
		return s
	}
	return string(unicode.ToUpper(r)) + s[n:]
}
