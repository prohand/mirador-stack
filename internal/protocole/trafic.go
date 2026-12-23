// SPDX-License-Identifier: GPL-3.0-or-later

package protocole

import (
	"errors"
	"fmt"
	"net/netip"
	"regexp"
)

// Bande passante par adresse (demande du 30/11, SPEC § 146).
//
// OPNsense envoie au collecteur du LAN un résumé de chaque connexion
// (NetFlow v9 ou v5). Le collecteur additionne les octets par minute et
// n'envoie au serveur que les plus grosses lignes de chaque genre : jamais
// le contenu des échanges, jamais la liste complète des connexions.
//
// Un résumé = une fenêtre d'une minute, au plus MaxLignesTraficGenre lignes
// par genre. Le serveur les range en base (pas dans la base des métriques :
// des milliers d'adresses Internet différentes y feraient des milliers de
// séries).

// CheminTrafic : résumé du trafic par adresse, POST JSON (TraficResume),
// réservé aux collecteurs.
const CheminTrafic = "/api/agent/v1/trafic"

// Genres d'une ligne de trafic.
const (
	TraficLAN      = "lan"      // Cle : adresse du réseau local
	TraficInternet = "internet" // Cle : adresse publique ; Local : adresse du LAN qui a le plus échangé avec elle
	TraficService  = "service"  // Cle : « tcp/443 », « udp/53 »…
)

// Bornes d'un résumé.
const (
	MaxLignesTraficGenre = 50              // lignes par genre et par fenêtre
	DureeFenetreTrafic   = 60              // secondes
	MaxOctetsTraficLigne = uint64(1) << 44 // 16 Tio dans la minute : au-delà, valeur absurde
	MaxTaillePosteTrafic = 64 << 10        // corps JSON accepté par le serveur
	MaxExportateur       = 64              // caractères du nom de l'exportateur
)

// TraficResume : une fenêtre d'une minute vue par un exportateur NetFlow.
type TraficResume struct {
	Debut       int64         `json:"debut"`       // secondes Unix, multiple de 60
	Duree       int           `json:"duree"`       // secondes (DureeFenetreTrafic)
	Exportateur string        `json:"exportateur"` // nom de l'équipement (machine mirador relevée par le collecteur)
	Lignes      []TraficLigne `json:"lignes"`
}

// TraficLigne : octets échangés par une adresse ou un service pendant la
// fenêtre, vus depuis le LAN : Recu = arrivé dans le LAN, Envoye = sorti.
type TraficLigne struct {
	Genre  string `json:"genre"`
	Cle    string `json:"cle"`
	Local  string `json:"local,omitempty"`
	Recu   uint64 `json:"recu"`
	Envoye uint64 `json:"envoye"`
}

var reServiceTrafic = regexp.MustCompile(`^(tcp|udp|icmp|autre)/[0-9]{1,5}$`)

// adresseTrafic lit une adresse sans zone. ParseAddr accepte n'importe quel
// texte après « % » (« fd00::1%… », sans limite de longueur), et ce texte
// serait rangé en base. Sans zone, une adresse fait 45 caractères au plus.
// Le collecteur n'envoie jamais de zone (NetFlow n'en transporte pas).
func adresseTrafic(s string) (netip.Addr, bool) {
	a, err := netip.ParseAddr(s)
	return a, err == nil && a.Zone() == ""
}

// Valider vérifie un résumé reçu (le serveur ne fait confiance à rien).
func (r *TraficResume) Valider() error {
	if r.Debut <= 0 || r.Debut%DureeFenetreTrafic != 0 {
		return errors.New("trafic : début de fenêtre invalide (multiple de 60 s attendu)")
	}
	if r.Duree != DureeFenetreTrafic {
		return fmt.Errorf("trafic : fenêtre de %d s (60 attendues)", r.Duree)
	}
	if r.Exportateur == "" || len(r.Exportateur) > MaxExportateur {
		return errors.New("trafic : nom d'exportateur vide ou trop long")
	}
	parGenre := map[string]int{}
	vus := map[string]bool{}
	for i, l := range r.Lignes {
		parGenre[l.Genre]++
		if parGenre[l.Genre] > MaxLignesTraficGenre {
			return fmt.Errorf("trafic : plus de %d lignes « %s »", MaxLignesTraficGenre, l.Genre)
		}
		if l.Recu > MaxOctetsTraficLigne || l.Envoye > MaxOctetsTraficLigne {
			return fmt.Errorf("trafic : ligne %d, nombre d'octets absurde", i+1)
		}
		cle := l.Genre + "|" + l.Cle
		if vus[cle] {
			return fmt.Errorf("trafic : ligne %d en double (%s)", i+1, l.Cle)
		}
		vus[cle] = true
		switch l.Genre {
		case TraficLAN:
			a, ok := adresseTrafic(l.Cle)
			if !ok || AdressePublique(a) || l.Local != "" {
				return fmt.Errorf("trafic : ligne %d, adresse du LAN invalide", i+1)
			}
		case TraficInternet:
			a, ok := adresseTrafic(l.Cle)
			if !ok || !AdressePublique(a) {
				return fmt.Errorf("trafic : ligne %d, adresse publique invalide", i+1)
			}
			if l.Local != "" {
				if b, ok := adresseTrafic(l.Local); !ok || AdressePublique(b) {
					return fmt.Errorf("trafic : ligne %d, adresse locale invalide", i+1)
				}
			}
		case TraficService:
			if !reServiceTrafic.MatchString(l.Cle) || l.Local != "" {
				return fmt.Errorf("trafic : ligne %d, service invalide (« tcp/443 » attendu)", i+1)
			}
		default:
			return fmt.Errorf("trafic : ligne %d, genre %q inconnu", i+1, l.Genre)
		}
	}
	return nil
}
