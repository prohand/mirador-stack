// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// Exporteurs Prometheus lus par le collecteur (SPEC § 178) : clé « prom »
// de la configuration du collecteur, réglée dans l'interface (page du
// collecteur, onglet Collecte). Le collecteur lit la page /metrics d'un
// exporteur du LAN (node_exporter, windows_exporter, exporteur d'une
// application…) et envoie ses séries sous le nom d'un équipement rattaché.
// Lecture seule : un GET, jamais de commande.

// Exporteur : une page de métriques à lire.
type Exporteur struct {
	Machine string `json:"machine"` // équipement rattaché (instance)
	// Adresse : http(s)://hôte-du-LAN[:port][/chemin][?requête].
	Adresse string `json:"adresse"`
	// Nom : étiquette « job » des séries (ex. node, windows, postgres).
	Nom string `json:"nom"`
	// Jeton : jeton « Bearer » facultatif (https seulement), chiffré sur le
	// serveur, déchiffré à l'envoi au collecteur.
	Jeton string `json:"jeton,omitempty"`
	// Empreinte : SHA-256 (hexadécimal) du certificat, pour un certificat
	// fait maison ; vide = certificat vérifié normalement.
	Empreinte  string `json:"empreinte,omitempty"`
	Intervalle Duree  `json:"intervalle,omitempty"` // 15 s à 10 min (défaut 60 s)
	// Garder : expression régulière des noms de métriques gardés (vide :
	// toutes, dans la limite de MaxSeriesExporteur).
	Garder string `json:"garder,omitempty"`
}

// Bornes des exporteurs.
const (
	// CapaciteExporteurs : annoncée par un collecteur qui comprend la clé
	// « prom » (un plus ancien refuserait toute sa configuration).
	CapaciteExporteurs        = "prom"
	MaxExporteurs             = 20
	IntervalleExporteurDefaut = 60 * time.Second
	// MaxSeriesExporteur : séries gardées par lecture (au-delà : coupé,
	// compté dans mirador_exporteur_series_coupees). Le serveur garde ses
	// propres quotas (5 000 séries par machine, 2 000 par nom).
	MaxSeriesExporteur = 2000
)

var (
	reNomExporteur    = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)
	reCheminExporteur = regexp.MustCompile(`^[A-Za-z0-9._~/%-]*$`)
	reRequeteExporte  = regexp.MustCompile(`^[A-Za-z0-9._~%=&+:,-]*$`)
	// jobsReserves : job des relevés propres de mirador (le serveur s'y fie).
	jobsReserves = map[string]bool{"snmp": true, "unifi": true, "leazone": true, "sondes": true, "certificats": true,
		"netflow": true, "mirador-collector": true, "mirador-agent": true, "syslog": true}
)

// AdresseExporteur : adresse découpée et contrôlée (LAN, sans identifiant).
func AdresseExporteur(s string) (*url.URL, error) {
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errors.New("adresse http(s)://hôte[:port]/chemin attendue")
	}
	if u.User != nil || u.Fragment != "" || u.Opaque != "" {
		return nil, errors.New("adresse sans identifiant ni « # »")
	}
	if !reCheminExporteur.MatchString(u.EscapedPath()) || !reRequeteExporte.MatchString(u.RawQuery) {
		return nil, errors.New("chemin ou requête avec des caractères refusés")
	}
	if _, err := hoteDuLAN(u.Host, true); err != nil {
		return nil, err
	}
	return u, nil
}

// validerExporteurs : équipements rattachés, adresses du LAN, noms.
// Les messages ne recopient jamais le jeton.
func validerExporteurs(es []Exporteur, connus map[string]bool) error {
	if len(es) > MaxExporteurs {
		return fmt.Errorf("exporteurs : %d au plus", MaxExporteurs)
	}
	vus := map[string]bool{}
	for _, e := range es {
		quoi := "exporteur " + e.Nom + " de " + e.Machine
		switch {
		case !reNomEquipement.MatchString(e.Machine) || (len(connus) > 0 && !connus[e.Machine]):
			return fmt.Errorf("exporteur : %q n'est pas un équipement rattaché à ce collecteur (le rattacher d'abord : bloc « Équipements relevés » de la page du collecteur)", e.Machine)
		case !reNomExporteur.MatchString(e.Nom):
			return errors.New("exporteur : nom (job) de 1 à 32 caractères : minuscules, chiffres, « _ » et « - »")
		case jobsReserves[e.Nom]:
			return fmt.Errorf("exporteur : le nom « %s » est réservé à mirador", e.Nom)
		case vus[e.Machine+"\x00"+e.Nom]:
			return fmt.Errorf("%s : en double", quoi)
		case e.Intervalle != 0 && (time.Duration(e.Intervalle) < 15*time.Second || time.Duration(e.Intervalle) > 10*time.Minute):
			return fmt.Errorf("%s : intervalle de 15 s à 10 min", quoi)
		case len(e.Garder) > 200:
			return fmt.Errorf("%s : filtre trop long (200 caractères au plus)", quoi)
		}
		u, err := AdresseExporteur(e.Adresse)
		if err != nil {
			return fmt.Errorf("%s : %w", quoi, err)
		}
		if e.Garder != "" {
			// Compilé seul d'abord : « a)|(.* » ne sortirait pas des ancres.
			if _, err := regexp.Compile(e.Garder); err != nil {
				return fmt.Errorf("%s : filtre des métriques invalide", quoi)
			}
			if _, err := regexp.Compile("^(?:" + e.Garder + ")$"); err != nil {
				return fmt.Errorf("%s : filtre des métriques invalide", quoi)
			}
		}
		if e.Empreinte != "" && (u.Scheme != "https" || !reEmpreinte.MatchString(e.Empreinte)) {
			return fmt.Errorf("%s : empreinte SHA-256 en hexadécimal (64 caractères), en https seulement", quoi)
		}
		if e.Jeton != "" {
			// Jeton en clair sur le réseau : refusé.
			if u.Scheme != "https" {
				return fmt.Errorf("%s : jeton seulement en https", quoi)
			}
			if strings.HasPrefix(e.Jeton, PrefixeSecretChiffre) {
				if len(e.Jeton) > tailleMaxSecretChiffre {
					return fmt.Errorf("%s : jeton invalide", quoi)
				}
			} else if len(e.Jeton) > 4096 || strings.ContainsAny(e.Jeton, " \t\r\n") {
				return fmt.Errorf("%s : jeton invalide", quoi)
			}
		}
		vus[e.Machine+"\x00"+e.Nom] = true
	}
	return nil
}
