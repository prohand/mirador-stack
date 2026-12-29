// SPDX-License-Identifier: GPL-3.0-or-later

package protocole

import (
	"errors"
	"math"
	"slices"
	"strings"
	"unicode"
)

// Mode « direct » de la page d'une machine (SPEC § 97, demande du 20/11) :
// quand quelqu'un regarde la page, l'agent envoie un petit relevé chaque
// seconde (CPU, mémoire, réseau, disques, processus les plus gourmands).
//
// L'agent n'ouvre toujours aucun port :
//   - le serveur répond à la demande de configuration gardée ouverte
//     (SPEC § 22) avec l'en-tête X-Mirador-Direct : secondes restantes ;
//   - l'agent envoie alors un relevé par seconde (POST CheminDirect) ; chaque
//     réponse redonne les secondes restantes (0 : arrêt).
// Rien n'est exécuté : l'agent lit /proc, comme pour ses métriques.

const (
	// EnteteDirect : secondes de direct restantes (réponse du serveur).
	EnteteDirect = "X-Mirador-Direct"
	// EnteteDirectActif : l'agent envoie déjà ses relevés (« 1 ») : le
	// serveur n'a pas besoin de le réveiller.
	EnteteDirectActif = "X-Mirador-Direct-Actif"
	// EnteteDirectMode : ce que le serveur demande pendant le direct (réponse
	// à la configuration et à chaque relevé). DirectModeReseau : seulement
	// le réseau (page Bande passante, demande du 30/11) ; absent ou autre
	// valeur : relevé complet (comme avant). Compatibilité : un ancien
	// serveur ne l'envoie jamais (relevé complet) ; un ancien agent l'ignore
	// (relevé complet, dont le serveur ne garde que le réseau).
	EnteteDirectMode = "X-Mirador-Direct-Mode"
	DirectModeReseau = "reseau"
	// DirectModeWeb : la page Trafic web regarde (SPEC § 219, lot 2) : le
	// relevé porte aussi le trafic web de la seconde (Direct.Web). Les modes
	// se combinent, séparés par des virgules (« reseau,web »,
	// « complet,web ») ; « web » seul : réseau seulement + trafic web.
	// Un ancien agent (qui compare à « reseau ») envoie un relevé complet.
	DirectModeWeb     = "web"
	DirectModeComplet = "complet"
	// DirectModeConteneurs : la page Conteneurs regarde (SPEC § 526) : le
	// relevé porte aussi le processeur et la mémoire de chaque conteneur.
	// Toujours envoyé avec « reseau » ou « complet » : un ancien agent ignore
	// le mot, et n'envoie rien de plus.
	DirectModeConteneurs = "conteneurs"
	// DirectMaxConteneurs : conteneurs envoyés au plus par relevé.
	DirectMaxConteneurs = 200
	// TailleMaxDirectConteneurs : relevé avec 200 conteneurs.
	TailleMaxDirectConteneurs = 40 << 10
	// VersionDirectConteneurs : premier agent qui sait le faire. Pas de
	// capacité : l'en-tête est à sa limite de 100 caractères.
	VersionDirectConteneurs = "0.52.0"
	// CapaciteDirect : l'agent sait faire le direct.
	CapaciteDirect = "direct"
	// DirectMaxProcessus : processus envoyés au plus par relevé.
	DirectMaxProcessus = 10
	// TailleMaxDirect : taille d'un relevé (octets).
	TailleMaxDirect = 8 << 10
	// TailleMaxDirectWeb : relevé avec le trafic web (50 lignes au plus).
	TailleMaxDirectWeb = 48 << 10
)

// LireModeDirect : ce que demande l'en-tête EnteteDirectMode. Vide (ancien
// serveur, page d'une machine) : relevé complet.
func LireModeDirect(v string) (reseau, web bool) {
	if v == "" {
		return false, false
	}
	complet := false
	for _, m := range strings.Split(v, ",") {
		switch strings.TrimSpace(m) {
		case DirectModeReseau, DirectModeConteneurs:
			reseau = true
		case DirectModeWeb:
			web = true
		case DirectModeComplet:
			complet = true
		}
	}
	if complet {
		return false, web
	}
	return reseau || web, web
}

// LireModeConteneurs : la page Conteneurs regarde aussi.
func LireModeConteneurs(v string) bool {
	return slices.ContainsFunc(strings.Split(v, ","), func(m string) bool { return strings.TrimSpace(m) == DirectModeConteneurs })
}

// ConteneurDirect : un conteneur pendant la seconde écoulée.
type ConteneurDirect struct {
	Nom     string  `json:"nom"`
	CPU     float64 `json:"cpu"` // % d'un cœur (peut dépasser 100)
	Memoire float64 `json:"mem"` // octets
}

// ProcessusDirect : un processus parmi les plus gourmands.
type ProcessusDirect struct {
	PID         int     `json:"pid"`
	Nom         string  `json:"nom"`
	Utilisateur string  `json:"util,omitempty"`
	CPU         float64 `json:"cpu"` // % d'un cœur (peut dépasser 100)
	Memoire     float64 `json:"mem"` // octets (mémoire résidente)
	// Groupe : VM, conteneur LXC ou Docker, d'après le cgroup (« VM 102 »,
	// « CT 200 », « docker 3f2a1b »).
	Groupe string `json:"groupe,omitempty"`
}

// Direct : un relevé (une seconde).
type Direct struct {
	T           int64             `json:"t"` // heure de l'agent (ms)
	CPU         float64           `json:"cpu"`
	Coeurs      int               `json:"coeurs"`
	Charge      float64           `json:"charge"`
	MemUtilisee float64           `json:"mem_utilisee"`
	MemTotale   float64           `json:"mem_totale"`
	NetRecu     float64           `json:"net_recu"` // octets/s
	NetEnvoye   float64           `json:"net_envoye"`
	DisqueLu    float64           `json:"disque_lu"` // octets/s
	DisqueEcrit float64           `json:"disque_ecrit"`
	Processus   []ProcessusDirect `json:"processus,omitempty"`
	// Reseau : relevé « réseau seulement » (NetRecu, NetEnvoye) : les autres
	// valeurs ne sont pas mesurées (0), à ne pas montrer sur la page d'une machine.
	Reseau bool `json:"reseau,omitempty"`
	// Web : trafic web de la seconde écoulée (mode « web » seulement).
	Web *DirectWeb `json:"web,omitempty"`
	// Conteneurs : mode « conteneurs » seulement.
	Conteneurs []ConteneurDirect `json:"conteneurs,omitempty"`
}

// Valider : bornes d'un relevé reçu (le serveur refuse au-delà) ; les noms
// sont gardés sur une ligne, sans caractère de contrôle, 64 caractères au plus.
func (d *Direct) Valider() error {
	nombres := []float64{d.CPU, d.Charge, d.MemUtilisee, d.MemTotale, d.NetRecu, d.NetEnvoye, d.DisqueLu, d.DisqueEcrit}
	for _, v := range nombres {
		if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 1e15 {
			return errors.New("valeur hors bornes")
		}
	}
	if d.CPU > 100 || d.Coeurs < 0 || d.Coeurs > 4096 || len(d.Processus) > DirectMaxProcessus || len(d.Conteneurs) > DirectMaxConteneurs {
		return errors.New("relevé hors bornes")
	}
	if d.Web != nil {
		if err := d.Web.Valider(); err != nil {
			return err
		}
	}
	for i := range d.Conteneurs {
		x := &d.Conteneurs[i]
		if math.IsNaN(x.CPU) || x.CPU < 0 || x.CPU > 409600 || math.IsNaN(x.Memoire) || x.Memoire < 0 || x.Memoire > 1e15 {
			return errors.New("conteneur hors bornes")
		}
		x.Nom = texteBorne(x.Nom, 128)
	}
	for i := range d.Processus {
		p := &d.Processus[i]
		if p.PID <= 0 || math.IsNaN(p.CPU) || p.CPU < 0 || p.CPU > 409600 || math.IsNaN(p.Memoire) || p.Memoire < 0 || p.Memoire > 1e15 {
			return errors.New("processus hors bornes")
		}
		p.Nom, p.Utilisateur, p.Groupe = texteDirect(p.Nom), texteDirect(p.Utilisateur), texteDirect(p.Groupe)
	}
	return nil
}

func texteDirect(s string) string { return texteBorne(s, 64) }

// texteBorne : une ligne, sans caractère de contrôle, n caractères au plus.
func texteBorne(s string, n int) string {
	s = strings.ToValidUTF8(s, "")
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	// Coupe après n caractères, en un seul passage (un texte géant envoyé
	// par un agent fautif ne coûte qu'une lecture).
	k := 0
	for i := range s {
		if k == n {
			s = s[:i]
			break
		}
		k++
	}
	return strings.TrimSpace(s)
}
