// SPDX-License-Identifier: GPL-3.0-or-later

package protocole

import (
	"errors"
	"math"
)

// Trafic web en direct (SPEC § 219, lot 2) : pendant qu'une page Trafic web
// regarde la machine, chaque relevé du direct porte ce que l'agent a lu
// dans la seconde : compteurs par site, petits classements de la seconde
// et 50 lignes au plus pour le défilé (échantillon au-delà). Jamais écrit
// dans la base : le serveur le garde 60 s en mémoire (le détail : 10 s).

// Bornes d'un relevé web.
const (
	DirectWebSites   = 20  // sites par relevé (les plus actifs)
	DirectWebListe   = 10  // entrées par classement
	DirectWebLignes  = 50  // lignes du défilé (page Requêtes : DirectRequetesLignes)
	DirectWebTexte   = 64  // site, client, logiciel…
	DirectWebChemin  = 200 // chemin (sans « ? », identifiants masqués)
	DirectWebNbSeaux = 9   // seaux de durée (mêmes bornes que les compteurs)
	DirectWebNbLongs = 3   // seaux au-delà de 2,5 s (SPEC § 445)
	DirectWebClasses = 6   // 2xx, 3xx, 4xx, 5xx, autre, tcp
)

// DirectWebBornes : bornes hautes des seaux de durée (secondes), les mêmes
// que les compteurs par minute ; le 9e seau va au-delà (+Inf).
var DirectWebBornes = [DirectWebNbSeaux - 1]float64{0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5}

// DirectWebBornesLongues : suite des bornes, au-delà de 2,5 s (SPEC § 445).
// À part dans le direct (DirectWebSite.Longs) : un ancien agent ou un ancien
// serveur garde le même 9e seau, sans se tromper de borne.
var DirectWebBornesLongues = [DirectWebNbLongs]float64{5, 10, 30}

// DirectWeb : trafic web d'une seconde.
type DirectWeb struct {
	// Vues : requêtes lues pendant la seconde (Lignes en est un échantillon
	// quand il y en a plus de DirectWebLignes).
	Vues  int             `json:"vues"`
	Sites []DirectWebSite `json:"sites,omitempty"`
	// Classements de la seconde (DirectWebListe au plus chacun).
	Chemins   []DirectCompte `json:"chemins,omitempty"`
	Clients   []DirectCompte `json:"clients,omitempty"`
	Logiciels []DirectCompte `json:"logiciels,omitempty"`
	Methodes  []DirectCompte `json:"methodes,omitempty"`
	Codes     []DirectCompte `json:"codes,omitempty"`
	Lignes    []DirectLigne  `json:"lignes,omitempty"`
	// SansDetail : chemins, adresses et défilé coupés (réglage) ;
	// SansAdresses : adresses non gardées (seulement le logiciel).
	SansDetail   bool `json:"sans_detail,omitempty"`
	SansAdresses bool `json:"sans_adresses,omitempty"`
	// Page Requêtes (SPEC § 219.16) : Requetes : les lignes sont celles qui
	// passent le filtre Filtre (texte de FiltreDirect, vide : toutes), 200
	// au plus ; Retenues : requêtes de la seconde qui le passent (plus que
	// len(Lignes) : échantillon). Absents (ancien agent) : 50 lignes au
	// hasard parmi toutes.
	Requetes bool   `json:"requetes,omitempty"`
	Filtre   string `json:"filtre,omitempty"`
	Retenues int    `json:"retenues,omitempty"`
}

// DirectWebSite : un site pendant la seconde.
type DirectWebSite struct {
	Site    string                `json:"site"`
	Serveur string                `json:"serveur"`
	Classes [DirectWebClasses]int `json:"classes"` // requêtes par famille de code
	Envoye  int64                 `json:"envoye"`  // octets
	Seaux   [DirectWebNbSeaux]int `json:"seaux"`   // durées, non cumulées ; tout à 0 : durée inconnue
	// Longs : détail du dernier seau : de 2,5 à 5 s, de 5 à 10 s, de 10 à
	// 30 s ; le reste est au-delà. Absent : agent d'avant le § 445.
	Longs []int `json:"longs,omitempty"`
}

// DirectCompte : une entrée d'un classement.
type DirectCompte struct {
	Nom string `json:"nom"`
	N   int    `json:"n"`
	// E4xx : réponses 4xx (clients : une adresse qui ne reçoit que des 4xx
	// est marquée).
	E4xx int `json:"e4xx,omitempty"`
}

// DirectLigne : une requête du défilé.
type DirectLigne struct {
	T        int64   `json:"t"` // heure de l'agent (ms)
	Site     string  `json:"site"`
	Methode  string  `json:"methode,omitempty"`
	Chemin   string  `json:"chemin,omitempty"`
	Code     int     `json:"code"`
	Duree    float64 `json:"duree"` // secondes ; -1 : inconnue
	Octets   int64   `json:"octets"`
	Client   string  `json:"client,omitempty"`
	Logiciel string  `json:"logiciel,omitempty"`
	// Qui a répondu, et temps pris par l'application en secondes (SPEC
	// § 599) ; 0 : inconnu. Envoyés seulement à un serveur qui le demande
	// (EnteteWebOrigine) : un ancien refuserait tout le relevé.
	Origine  int     `json:"origine,omitempty"`
	DureeApp float64 `json:"duree_app,omitempty"`
}

// Qui a répondu à une requête.
const (
	OrigineInconnue = iota
	OrigineApp      // l'application derrière le proxy
	OrigineProxy    // le proxy seul : pas de site à ce nom, accès refusé, redirection…
	OrigineMuette   // l'application n'a pas répondu, ou trop tard : le proxy l'a dit à sa place
	NbOrigines
)

// NomsOrigines : valeurs du filtre « qui » et de l'étiquette « origine ».
var NomsOrigines = [NbOrigines]string{"", "application", "proxy", "muette"}

const (
	// EnteteWebOrigine : « 1 » : le serveur comprend Origine et DureeApp.
	EnteteWebOrigine = "X-Mirador-Web-Origine"
	// DureeAppMin : temps nul dans le journal (nginx compte en
	// millisecondes) ; 0 veut dire « inconnu ».
	DureeAppMin = 1e-6
)

// SansOrigine : pour un serveur d'avant le § 599.
func SansOrigine(l []DirectLigne) {
	for i := range l {
		l[i].Origine, l[i].DureeApp = 0, 0
	}
}

// origineValide : bornes de ces deux champs.
func (l *DirectLigne) origineValide() bool {
	return l.Origine >= 0 && l.Origine < NbOrigines && l.DureeApp >= 0 && l.DureeApp <= 1e6
}

// Valider : bornes d'un relevé web reçu ; les textes sont nettoyés (une
// ligne, sans caractère de contrôle, longueur bornée).
func (w *DirectWeb) Valider() error {
	maxLignes := DirectWebLignes
	if w.Requetes {
		maxLignes = DirectRequetesLignes // page Requêtes (SPEC § 219.16)
	}
	if w.Vues < 0 || w.Vues > 10_000_000 || len(w.Sites) > DirectWebSites || len(w.Lignes) > maxLignes ||
		w.Retenues < 0 || w.Retenues > 10_000_000 || len(w.Filtre) > tailleMaxFiltre {
		return errors.New("relevé web hors bornes")
	}
	for i := range w.Sites {
		s := &w.Sites[i]
		if s.Envoye < 0 || s.Envoye > 1e15 {
			return errors.New("site hors bornes")
		}
		for _, n := range s.Classes {
			if n < 0 || n > 10_000_000 {
				return errors.New("site hors bornes")
			}
		}
		for _, n := range s.Seaux {
			if n < 0 || n > 10_000_000 {
				return errors.New("site hors bornes")
			}
		}
		if len(s.Longs) != 0 && len(s.Longs) != DirectWebNbLongs {
			return errors.New("site hors bornes")
		}
		longs := 0
		for _, n := range s.Longs {
			if n < 0 || n > s.Seaux[DirectWebNbSeaux-1] {
				return errors.New("site hors bornes")
			}
			longs += n
		}
		if longs > s.Seaux[DirectWebNbSeaux-1] {
			return errors.New("site hors bornes")
		}
		s.Site, s.Serveur = texteDirect(s.Site), texteDirect(s.Serveur)
	}
	for _, l := range []*[]DirectCompte{&w.Chemins, &w.Clients, &w.Logiciels, &w.Methodes, &w.Codes} {
		if len(*l) > DirectWebListe {
			return errors.New("classement trop long")
		}
		for i := range *l {
			c := &(*l)[i]
			if c.N < 0 || c.N > 10_000_000 || c.E4xx < 0 || c.E4xx > c.N {
				return errors.New("classement hors bornes")
			}
			if l == &w.Chemins {
				c.Nom = texteBorne(c.Nom, DirectWebChemin)
			} else {
				c.Nom = texteDirect(c.Nom)
			}
		}
	}
	for i := range w.Lignes {
		l := &w.Lignes[i]
		if l.Code < 0 || l.Code > 999 || math.IsNaN(l.Duree) || l.Duree < -1 || l.Duree > 1e6 || l.Octets < -1 || l.Octets > 1e15 || !l.origineValide() {
			return errors.New("ligne hors bornes")
		}
		l.Site, l.Methode, l.Client, l.Logiciel = texteDirect(l.Site), texteDirect(l.Methode), texteDirect(l.Client), texteDirect(l.Logiciel)
		l.Chemin = texteBorne(l.Chemin, DirectWebChemin)
	}
	if w.SansDetail { // rien de détaillé ne doit passer, même d'un agent fautif
		w.Chemins, w.Clients, w.Lignes = nil, nil, nil
	}
	if w.SansAdresses {
		w.Clients = nil
		for i := range w.Lignes {
			w.Lignes[i].Client = ""
		}
	}
	return nil
}
