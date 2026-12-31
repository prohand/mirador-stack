// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"math"
	"net/url"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
)

// Mise à l'heure des machines (NTP, SPEC § 410 et 426) : fiche de la
// machine et page Inventaire.

const metriquesHorloge = `mirador_heure_synchronisee|mirador_heure_source_info|mirador_machine_decalage_horloge_secondes`

// ecartHeure : au-delà, « décalée » (même seuil que l'alerte HorlogeDecalee).
const ecartHeure = time.Minute

// horlogeMachine : ce que l'on sait de l'heure d'une machine.
type horlogeMachine struct {
	Etat             string // « oui », « non », vide : pas su
	Service, Serveur string
	Ecart            time.Duration // avec l'heure du serveur mirador, temps d'envoi compris
	EcartConnu       bool
}

func (h *horlogeMachine) lire(e alertes.Echantillon) {
	switch e.Etiquettes.Get("__name__") {
	case "mirador_heure_synchronisee":
		h.Etat = "non"
		if e.Valeur == 1 {
			h.Etat = "oui"
		}
	case "mirador_heure_source_info":
		h.Service, h.Serveur = e.Etiquettes.Get("service"), e.Etiquettes.Get("serveur")
	case "mirador_machine_decalage_horloge_secondes":
		if math.Abs(e.Valeur) < 1e9 { // ni NaN, ni débordement
			h.Ecart, h.EcartConnu = time.Duration(e.Valeur*float64(time.Second)).Abs(), true
		}
	}
}

// Decalee : l'heure est déjà fausse.
func (h horlogeMachine) Decalee() bool { return h.EcartConnu && h.Ecart > ecartHeure }

// EcartVisible : moins d'une seconde se confond avec le temps d'envoi.
func (h horlogeMachine) EcartVisible() bool { return h.EcartConnu && h.Ecart >= time.Second }

// Vide : rien à montrer.
func (h horlogeMachine) Vide() bool { return h.Etat == "" && h.Service == "" && !h.EcartConnu }

// cle : le filtre auquel la machine répond (le plus grave d'abord).
func (h horlogeMachine) cle() string {
	switch {
	case h.Decalee():
		return "decalee"
	case h.Etat == "non":
		return "arretee"
	case h.Etat == "oui":
		return "bonne"
	}
	return "inconnue"
}

var libellesHeure = map[string]string{"decalee": "décalée", "arretee": "arrêtée", "bonne": "à l'heure", "inconnue": "pas lue"}

// Libelle : l'état, à traduire.
func (h horlogeMachine) Libelle() string { return libellesHeure[h.cle()] }

// Classe de la pastille.
func (h horlogeMachine) Classe() string {
	switch h.cle() {
	case "bonne":
		return "ok"
	case "inconnue":
		return ""
	}
	return "attention"
}

func (h horlogeMachine) csvEcart(l i18n.Langue) string {
	if !h.EcartConnu {
		return ""
	}
	return nombreTableur(l, h.Ecart.Seconds(), 1)
}

// filtreHeure : un état et son nombre de machines.
type filtreHeure struct {
	Libelle, Lien string
	N             int
	Actif         bool
}

// filtrerHeure compte les machines par état et garde celles de l'état
// choisi (vide ou inconnu : toutes). Un clic sur le filtre actif l'enlève.
func filtrerHeure(lignes []inventaireMachine, recherche, choix string) ([]inventaireMachine, []filtreHeure, string) {
	if libellesHeure[choix] == "" {
		choix = ""
	}
	nb := map[string]int{}
	var garde []inventaireMachine
	for _, x := range lignes {
		c := x.Horloge.cle()
		nb[c]++
		if choix == "" || c == choix {
			garde = append(garde, x)
		}
	}
	var fs []filtreHeure
	for _, c := range []string{"decalee", "arretee", "bonne", "inconnue"} {
		if nb[c] == 0 && c != choix {
			continue
		}
		v := url.Values{}
		if recherche != "" {
			v.Set("q", recherche)
		}
		if c != choix {
			v.Set("heure", c)
		}
		lien := "/inventory"
		if len(v) > 0 {
			lien += "?" + v.Encode()
		}
		fs = append(fs, filtreHeure{Libelle: libellesHeure[c], Lien: lien, N: nb[c], Actif: c == choix})
	}
	return garde, fs, choix
}
