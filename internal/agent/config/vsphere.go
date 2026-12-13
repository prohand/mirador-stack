// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"fmt"
	"strings"
	"time"
)

// Hôtes VMware ESXi (ou vCenter) lus par le collecteur avec l'API vSphere
// (SPEC § 214.8) : clé « vsphere » de la configuration du collecteur,
// réglée dans l'interface (page du collecteur, onglet Collecte). Lecture
// seule : VM (état, processeurs, mémoire, système, outils invité,
// instantanés), hôte (processeur, mémoire) et banques de données. Jamais
// d'action : le compte demandé a le rôle « Lecture seule » (Read-only).

// VSphere : un hôte ESXi (ou un vCenter) à lire.
type VSphere struct {
	Machine     string `json:"machine"` // équipement rattaché (instance)
	Adresse     string `json:"adresse"` // https://hôte-du-LAN[:port]
	Utilisateur string `json:"utilisateur"`
	// MotDePasse : chiffré sur le serveur, déchiffré à l'envoi au collecteur.
	MotDePasse string `json:"mot_de_passe"`
	// Empreinte : SHA-256 (hexadécimal) du certificat. Vide : certificat
	// non vérifié (certificat fait maison d'ESXi) ; l'interface propose
	// d'épingler celui vu par le collecteur.
	Empreinte  string `json:"empreinte,omitempty"`
	Intervalle Duree  `json:"intervalle,omitempty"` // 1 à 15 min (défaut 2 min)
}

// Bornes des hôtes vSphere.
const (
	// CapaciteVSphere : annoncée par un collecteur qui comprend la clé
	// « vsphere » (un plus ancien refuserait toute sa configuration).
	CapaciteVSphere         = "vsphere"
	MaxVSphere              = 20
	IntervalleVSphereDefaut = 2 * time.Minute
)

// validerVSphere : équipements rattachés, adresses du LAN, identifiants.
// Mêmes règles que les cartes de gestion ; les messages ne recopient
// jamais le mot de passe.
func validerVSphere(vs []VSphere, connus map[string]bool) error {
	if len(vs) > MaxVSphere {
		return fmt.Errorf("hôtes VMware : %d au plus", MaxVSphere)
	}
	vus := map[string]bool{}
	for _, v := range vs {
		quoi := "hôte VMware " + v.Machine
		switch {
		case !reNomEquipement.MatchString(v.Machine) || (len(connus) > 0 && !connus[v.Machine]):
			return fmt.Errorf("hôte VMware : %q n'est pas un équipement rattaché à ce collecteur (le rattacher d'abord : bloc « Équipements relevés » de la page du collecteur)", v.Machine)
		case vus[v.Machine]:
			return fmt.Errorf("%s : en double (un hôte par équipement)", quoi)
		case v.Intervalle != 0 && (time.Duration(v.Intervalle) < time.Minute || time.Duration(v.Intervalle) > 15*time.Minute):
			return fmt.Errorf("%s : intervalle de 1 à 15 min", quoi)
		case !texteBmc(v.Utilisateur, longueurMaxIdentBmc):
			return fmt.Errorf("%s : utilisateur de 1 à %d caractères", quoi, longueurMaxIdentBmc)
		case v.Empreinte != "" && !reEmpreinte.MatchString(v.Empreinte):
			return fmt.Errorf("%s : empreinte SHA-256 en hexadécimal (64 caractères)", quoi)
		}
		if strings.HasPrefix(v.MotDePasse, PrefixeSecretChiffre) {
			if len(v.MotDePasse) > tailleMaxSecretChiffre {
				return fmt.Errorf("%s : mot de passe invalide", quoi)
			}
		} else if !texteBmc(v.MotDePasse, longueurMaxSecretBmc) {
			return fmt.Errorf("%s : mot de passe de 1 à %d caractères", quoi, longueurMaxSecretBmc)
		}
		// Même forme qu'une adresse Redfish : https://hôte[:port] du LAN.
		if _, err := AdresseRedfish(v.Adresse); err != nil {
			return fmt.Errorf("%s : %w", quoi, err)
		}
		vus[v.Machine] = true
	}
	return nil
}
