// SPDX-License-Identifier: GPL-3.0-or-later

package cyber

import "strings"

// Type d'attaque (SPEC § 514) : le classement public MITRE ATT&CK, version 20.
// Seuls les numéros viennent de là ; noms et explications sont écrits ici.
// ATT&CK® est une marque de The MITRE Corporation.
//
// Un type dit à quoi l'alerte RESSEMBLE, pas qu'une attaque a eu lieu.

// EtapeAttaque : à quel moment d'une attaque on se trouve (« tactique »).
type EtapeAttaque struct{ ID, Nom string }

// EtapesAttaque : dans l'ordre d'une attaque.
var EtapesAttaque = []EtapeAttaque{
	{"TA0043", "Repérage"},
	{"TA0042", "Préparation"},
	{"TA0001", "Entrée"},
	{"TA0003", "Installation durable"},
	{"TA0004", "Prise de droits"},
	{"TA0005", "Dissimulation"},
	{"TA0112", "Défenses coupées"},
	{"TA0006", "Vol de mots de passe"},
	{"TA0009", "Collecte"},
	{"TA0011", "Contact avec l'attaquant"},
}

// TypeAttaque : une technique.
type TypeAttaque struct{ ID, Etape, Nom string }

// Lien : la fiche publique, en anglais.
func (t TypeAttaque) Lien() string {
	return "https://attack.mitre.org/techniques/" + strings.Replace(t.ID, ".", "/", 1) + "/"
}

// NomEtape : « Entrée ».
func (t TypeAttaque) NomEtape() string {
	for _, e := range EtapesAttaque {
		if e.ID == t.Etape {
			return e.Nom
		}
	}
	return ""
}

var (
	typeRobots     = TypeAttaque{"T1595", "TA0043", "Recherche de failles par un robot"}
	typeNomPris    = TypeAttaque{"T1584.001", "TA0042", "Nom de domaine détourné"}
	typeDNSPris    = TypeAttaque{"T1584.002", "TA0042", "Serveur DNS détourné"}
	typeCertificat = TypeAttaque{"T1588.004", "TA0042", "Certificat obtenu par un autre"}
	typeCompte     = TypeAttaque{"T1078", "TA0001", "Vrai compte utilisé par un autre"}
	typeFaille     = TypeAttaque{"T1190", "TA0001", "Faille d'un service ouvert"}
	typeAcces      = TypeAttaque{"T1133", "TA0001", "Accès à distance ouvert"}
	typeNvCompte   = TypeAttaque{"T1136", "TA0003", "Compte créé"}
	typeCompteMod  = TypeAttaque{"T1098", "TA0003", "Compte ou droits changés"}
	typeCleSSH     = TypeAttaque{"T1098.004", "TA0003", "Clé SSH ajoutée"}
	typeTache      = TypeAttaque{"T1053", "TA0003", "Tâche programmée"}
	typeService    = TypeAttaque{"T1543.002", "TA0003", "Service ajouté au démarrage"}
	typeTerminal   = TypeAttaque{"T1546.004", "TA0003", "Commande cachée au lancement du terminal"}
	typeSuid       = TypeAttaque{"T1548.001", "TA0004", "Fichier qui donne les droits root"}
	typeSudo       = TypeAttaque{"T1548.003", "TA0004", "Droits root par sudo"}
	typeBiblio     = TypeAttaque{"T1574.006", "TA0005", "Bibliothèque forcée dans les programmes"}
	typeMemoire    = TypeAttaque{"T1620", "TA0005", "Programme lancé sans fichier"}
	typeEfface     = TypeAttaque{"T1070.004", "TA0005", "Fichier supprimé pour ne pas être vu"}
	typeJournal    = TypeAttaque{"T1685.005", "TA0112", "Journal effacé"}
	typePareFeu    = TypeAttaque{"T1686", "TA0112", "Pare-feu ouvert ou arrêté"}
	typePAM        = TypeAttaque{"T1556.003", "TA0112", "Vérification du mot de passe modifiée"}
	typeEssais     = TypeAttaque{"T1110", "TA0006", "Mots de passe essayés en série"}
	typeSecrets    = TypeAttaque{"T1552.001", "TA0006", "Mot de passe trouvé dans un fichier"}
	typeTransfert  = TypeAttaque{"T1114.003", "TA0009", "Mails copiés dehors"}
	typeOutil      = TypeAttaque{"T1105", "TA0011", "Outil apporté sur la machine"}
	typeContact    = TypeAttaque{"T1071", "TA0011", "Échange avec un serveur d'attaquant"}
)

// typesRegles : règle d'alerte → type. SansType dit pourquoi les autres
// règles « securite » n'en ont pas.
var typesRegles = map[string]TypeAttaque{
	"SshAdresseNouvelle": typeCompte, "SshHeureInhabituelle": typeCompte, "SshReussiApresEchecs": typeEssais, "SuiteSuspecte": typeCompte,
	"CompteModifie": typeNvCompte, "DroitsAdminDonnes": typeCompteMod, "SudoRefuse": typeSudo, "FichierSensibleModifie": typeCompteMod,
	"TacheSystemeModifiee": typeTache, "TraceDePiratage": typeOutil, "ProgrammeEfface": typeEfface, "DroitsRootNouveau": typeSuid,
	"PortInternetNouveau": typeAcces, "NouveauPortEnEcoute": typeAcces, "FailleExploiteeACorriger": typeFaille,
	"SortieSuspecte": typeContact, "FichierSensibleExpose": typeSecrets, "AttaquesWeb": typeFaille, "CrowdsecPic": typeRobots, "TraficWebScan": typeRobots,
	"WindowsConnexionsRatees": typeEssais, "JournalSecuriteEfface": typeJournal,
	"MailEnvoiInhabituel": typeCompte, "MailPicEnvoi": typeCompte, "MailMotDePasseVole": typeCompte, "MailAttaque": typeEssais, "SshAttaque": typeEssais, "SshAttaqueLente": typeEssais, "MailTransfertNouveau": typeTransfert,
	"MailDNSChange": typeDNSPris, "DomaineServeursDNS": typeDNSPris, "DomaineAdresse": typeDNSPris, "DomaineRegistre": typeNomPris, "CertificatInconnu": typeCertificat,
}

// SansType : règles « securite » qui ne ressemblent à aucune attaque.
var SansType = map[string]string{
	"DomaineExpireBientot":     "échéance",
	"DomaineExpireTresBientot": "échéance",
	"AdresseSurListeNoire":     "conséquence, pas une attaque",
	"AdresseBloqueePasse":      "blocage à vérifier",
	"CrowdsecIllisible":        "panne de lecture",
	"CrowdsecSansAlerte":       "panne de lecture",
}

// typesTraces : genre de trace (SPEC § 512).
var typesTraces = map[string]TypeAttaque{TraceTmp: typeOutil, TraceMemoire: typeMemoire, TraceEfface: typeEfface,
	TracePreload: typeBiblio, TraceRoot: typeNvCompte, TraceSuid: typeSuid}

// TypeDeRegle : type d'une alerte ; étiquettes : pour préciser (fichier
// touché, genre de trace). Faux : aucun.
func TypeDeRegle(regle string, etiquette func(nom string) string) (TypeAttaque, bool) {
	if strings.HasPrefix(regle, "ParefeuInput") {
		return typePareFeu, true
	}
	t, ok := typesRegles[regle]
	if !ok || etiquette == nil {
		return t, ok
	}
	switch regle {
	case "TraceDePiratage":
		if x, ok := typesTraces[etiquette("genre")]; ok {
			return x, true
		}
	case "FichierSensibleModifie":
		return typeFichier(etiquette("detail"), t), true
	case "TacheSystemeModifiee":
		return typeDeTache(etiquette("detail"), t), true
	case "CompteModifie":
		return typeDuCompte(etiquette("detail")), true
	}
	return t, true
}

// TypeDeChangement : type d'un changement (chronologie).
func TypeDeChangement(genre, detail string) (TypeAttaque, bool) {
	switch genre {
	case "compte":
		return typeDuCompte(detail), true
	case "droits":
		return typeCompteMod, true
	case "fichier":
		return typeFichier(detail, typeCompteMod), true
	case "tache":
		return typeDeTache(detail, typeTache), true
	case "suid":
		return typeSuid, true
	case "port":
		return typeAcces, true
	}
	return TypeAttaque{}, false
}

// typesEvenements : événements de la chronologie. Une connexion ou un sudo
// réussis n'ont pas de type : c'est la vie normale d'une machine.
var typesEvenements = map[string]TypeAttaque{SSHRate: typeEssais, WinRate: typeEssais, WinVerrou: typeEssais, SudoRefuse: typeSudo,
	Entree: typeCompte, Horaire: typeCompte, WebAttaque: typeFaille, WebServi: typeSecrets, Sortie: typeContact, JournalVide: typeJournal}

// TypeDEvenement : type d'un événement.
func TypeDEvenement(typ string) (TypeAttaque, bool) {
	t, ok := typesEvenements[typ]
	return t, ok
}

func typeDuCompte(detail string) TypeAttaque {
	if strings.Contains(detail, "créé") {
		return typeNvCompte
	}
	return typeCompteMod
}

func typeFichier(detail string, defaut TypeAttaque) TypeAttaque {
	a := func(l ...string) bool {
		for _, x := range l {
			if strings.Contains(detail, x) {
				return true
			}
		}
		return false
	}
	switch {
	case a("authorized_keys", "/.ssh/"):
		return typeCleSSH
	case a("/etc/pam.d/"):
		return typePAM
	case a("/etc/sudoers"):
		return typeSudo
	case a("/etc/ssh/"):
		return typeAcces
	case a("/etc/profile", "/etc/bash", "/etc/zsh", "/etc/environment", "/root/."):
		return typeTerminal
	}
	return defaut
}

func typeDeTache(detail string, defaut TypeAttaque) TypeAttaque {
	switch {
	case strings.Contains(detail, "ld.so.preload"):
		return typeBiblio
	case strings.Contains(detail, "/systemd/") || strings.Contains(detail, "rc.local"):
		return typeService
	}
	return defaut
}
