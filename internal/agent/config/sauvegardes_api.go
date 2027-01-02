// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"fmt"
	"strings"
	"time"

	"mirador-stack/internal/totp"
)

// Logiciels de sauvegarde lus par le collecteur avec leur API REST (SPEC
// § 257) : clé « sauvegardes_api » de la configuration du collecteur,
// réglée dans l'interface (page du collecteur, onglet Collecte). Lecture
// seule : travaux (dernier résultat, heures, message d'échec) et dépôts
// (capacité, place libre). Jamais d'action : ni lancement, ni arrêt, ni
// réglage ; le compte demandé n'a que des droits de lecture.
//
//   - Veeam Backup & Replication (v12 et plus) : API REST du serveur de
//     sauvegarde, port 9419, rôle « Backup Viewer » ;
//   - Commvault : API REST du Command Center (Web Server), rôle « View » ;
//   - Synology (SPEC § 628) : Hyper Backup et Active Backup for Business, par
//     l'API web de DSM (port 5001). DSM ne montre ces travaux qu'à un compte
//     du groupe « administrators » : seule exception à la règle des droits de
//     lecture. Le collecteur n'appelle que des lectures.

// Logiciels connus.
const (
	LogicielVeeam     = "veeam"
	LogicielCommvault = "commvault"
	LogicielSynology  = "synology"
)

// SauvegardeAPI : un serveur de sauvegarde à lire.
type SauvegardeAPI struct {
	Machine     string `json:"machine"`  // équipement rattaché (instance)
	Logiciel    string `json:"logiciel"` // veeam, commvault ou synology
	Adresse     string `json:"adresse"`  // https://hôte-du-LAN[:port]
	Utilisateur string `json:"utilisateur"`
	// MotDePasse : chiffré sur le serveur, déchiffré à l'envoi au collecteur.
	MotDePasse string `json:"mot_de_passe"`
	// Empreinte : SHA-256 (hexadécimal) du certificat. Vide : certificat
	// fait maison accepté (le premier vu est gardé) ; l'interface propose
	// d'épingler celui vu par le collecteur.
	Empreinte  string `json:"empreinte,omitempty"`
	Intervalle Duree  `json:"intervalle,omitempty"` // 2 à 60 min (défaut 5 min)
	// Cle2FA : Synology seulement, facultatif. Clé de la double
	// authentification du compte DSM (base32) : le collecteur calcule le code
	// à chaque connexion. Chiffrée sur le serveur comme le mot de passe.
	Cle2FA string `json:"cle_2fa,omitempty"`
}

// Bornes des serveurs de sauvegarde.
const (
	// CapaciteSauvegardesAPI : annoncée par un collecteur qui comprend la
	// clé « sauvegardes_api » (un plus ancien refuserait sa configuration).
	CapaciteSauvegardesAPI = "sauvegardes_api"
	MaxSauvegardesAPI      = 10
	// CapaciteSynology : collecteur qui lit aussi Synology (SPEC § 628). Le
	// serveur ne lui envoie ces entrées, et la clé « cle_2fa », que s'il
	// l'annonce.
	CapaciteSynology               = "sauv-synology"
	IntervalleSauvegardesAPIDefaut = 5 * time.Minute
)

// LogicielConnu : veeam, commvault ou synology.
func LogicielConnu(l string) bool {
	return l == LogicielVeeam || l == LogicielCommvault || l == LogicielSynology
}

// NomLogiciel : nom affiché.
func NomLogiciel(l string) string {
	switch l {
	case LogicielVeeam:
		return "Veeam Backup & Replication"
	case LogicielCommvault:
		return "Commvault"
	case LogicielSynology:
		return "Synology"
	}
	return l
}

// validerSauvegardesAPI : équipements rattachés, adresses du LAN,
// identifiants. Mêmes règles que les hôtes VMware ; les messages ne
// recopient jamais le mot de passe.
func validerSauvegardesAPI(ss []SauvegardeAPI, connus map[string]bool) error {
	if len(ss) > MaxSauvegardesAPI {
		return fmt.Errorf("serveurs de sauvegarde : %d au plus", MaxSauvegardesAPI)
	}
	vus := map[string]bool{}
	for _, s := range ss {
		quoi := "serveur de sauvegarde " + s.Machine
		switch {
		case !reNomEquipement.MatchString(s.Machine) || (len(connus) > 0 && !connus[s.Machine]):
			return fmt.Errorf("serveur de sauvegarde : %q n'est pas un équipement rattaché à ce collecteur (le rattacher d'abord : bloc « Équipements relevés » de la page du collecteur)", s.Machine)
		case vus[s.Machine+"\x00"+s.Logiciel]:
			return fmt.Errorf("%s : en double (un logiciel par équipement)", quoi)
		case !LogicielConnu(s.Logiciel):
			return fmt.Errorf("%s : logiciel inconnu (veeam, commvault ou synology)", quoi)
		case s.Intervalle != 0 && (time.Duration(s.Intervalle) < 2*time.Minute || time.Duration(s.Intervalle) > time.Hour):
			return fmt.Errorf("%s : intervalle de 2 à 60 min", quoi)
		case !texteBmc(s.Utilisateur, longueurMaxIdentBmc):
			return fmt.Errorf("%s : utilisateur de 1 à %d caractères", quoi, longueurMaxIdentBmc)
		case s.Empreinte != "" && !reEmpreinte.MatchString(s.Empreinte):
			return fmt.Errorf("%s : empreinte SHA-256 en hexadécimal (64 caractères)", quoi)
		}
		if strings.HasPrefix(s.MotDePasse, PrefixeSecretChiffre) {
			if len(s.MotDePasse) > tailleMaxSecretChiffre {
				return fmt.Errorf("%s : mot de passe invalide", quoi)
			}
		} else if !texteBmc(s.MotDePasse, longueurMaxSecretBmc) {
			return fmt.Errorf("%s : mot de passe de 1 à %d caractères", quoi, longueurMaxSecretBmc)
		}
		switch {
		case s.Cle2FA == "":
		case s.Logiciel != LogicielSynology:
			return fmt.Errorf("%s : clé 2FA pour Synology seulement", quoi)
		case strings.HasPrefix(s.Cle2FA, PrefixeSecretChiffre):
			if len(s.Cle2FA) > tailleMaxSecretChiffre {
				return fmt.Errorf("%s : clé 2FA invalide", quoi)
			}
		case len(s.Cle2FA) > longueurMaxSecretBmc || totp.Verifier(s.Cle2FA) != nil:
			return fmt.Errorf("%s : clé 2FA illisible (lettres A à Z et chiffres 2 à 7)", quoi)
		}
		// Même forme qu'une adresse Redfish : https://hôte[:port] du LAN.
		if _, err := AdresseRedfish(s.Adresse); err != nil {
			return fmt.Errorf("%s : %w", quoi, err)
		}
		vus[s.Machine+"\x00"+s.Logiciel] = true
	}
	return nil
}
