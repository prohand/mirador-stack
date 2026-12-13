// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// Schéma réseau (SPEC § 214) : éléments du dessin. Le serveur calcule la
// place de chaque élément ; le gabarit (pages/schema.html) n'écrit que du
// SVG avec des classes CSS (aucun style en ligne : CSP inchangée).
//
// Unités : celles du viewBox (largeur fixe schemaLargeur) ; le navigateur
// met le dessin à l'échelle de la carte.

const (
	schemaLargeur = 940.0
	hNoeud        = 48.0 // hauteur d'un nœud (hôte, site)
	hFeuille      = 34.0 // hauteur d'une feuille (VM, conteneur)
	pasFeuille    = 42.0 // d'une feuille à la suivante
	hPuce         = 22.0
	pasPuce       = 27.0
)

// dessinSchema : tout ce que le gabarit dessine, dans l'ordre (les liens
// d'abord, sous les nœuds).
type dessinSchema struct {
	L, H    float64
	Aide    string // aria-label du dessin
	Liens   []lienDessin
	Nuages  []nuageDessin
	Zones   []zoneDessin
	Cadres  []cadreDessin
	Groupes []groupeDessin
	Noeuds  []noeudDessin
	Puces   []puceDessin
	Textes  []texteDessin // petites étiquettes (ports et vitesse d'un lien)
}

// texteDessin : petit texte posé sur le dessin.
type texteDessin struct {
	X, Y          float64
	Texte, Classe string
}

// lienDessin : un trait (chemin SVG).
type lienDessin struct{ D, Classe string }

// nuageDessin : « Internet ».
type nuageDessin struct {
	X, Y  float64
	Texte string
}

// D : contour du nuage centré en (X, Y).
func (n nuageDessin) D() string {
	x, y := n.X, n.Y
	return fmt.Sprintf("M%.0f %.0f C%.0f %.0f %.0f %.0f %.0f %.0f C%.0f %.0f %.0f %.0f %.0f %.0f C%.0f %.0f %.0f %.0f %.0f %.0f C%.0f %.0f %.0f %.0f %.0f %.0f Z",
		x-46, y+14, x-66, y+14, x-66, y-10, x-44, y-10,
		x-40, y-28, x-12, y-30, x-2, y-16,
		x+8, y-30, x+40, y-26, x+42, y-6,
		x+64, y-6, x+64, y+14, x+44, y+14)
}

// TY : ligne de base du texte du nuage.
func (n nuageDessin) TY() float64 { return n.Y + 5 }

// zoneDessin : cadre pointillé avec un titre (« Sans VM ni conteneur »).
type zoneDessin struct {
	X, Y, L, H float64
	Titre      string
}

func (z zoneDessin) TX() float64 { return z.X + 12 }
func (z zoneDessin) TY() float64 { return z.Y + 20 }

// cadreDessin : un sous-réseau (vue logique).
type cadreDessin struct {
	X, Y, L, H         float64
	Titre, Sous, Pct   string
	JaugePct           int // -1 : pas de jauge (IPv6, adresses publiques)
	Classe, Lien, Aide string
}

func (c cadreDessin) TX() float64     { return c.X + 12 }
func (c cadreDessin) TitreY() float64 { return c.Y + 20 }
func (c cadreDessin) SousY() float64  { return c.Y + 35 }
func (c cadreDessin) PctX() float64   { return c.X + c.L - 12 }
func (c cadreDessin) JaugeY() float64 { return c.Y + 42 }
func (c cadreDessin) JaugeL() float64 { return c.L - 24 }

// JaugeV : longueur de la partie remplie de la jauge.
func (c cadreDessin) JaugeV() float64 {
	return (c.L - 24) * float64(max(0, min(100, c.JaugePct))) / 100
}

// groupeDessin : cadre pointillé qui regroupe des puces (conteneurs d'une VM).
type groupeDessin struct {
	X, Y, L, H float64
	Titre      string
}

func (g groupeDessin) TX() float64 { return g.X + 12 }
func (g groupeDessin) TY() float64 { return g.Y + 17 }

// noeudDessin : un nœud (site, hôte) ou une feuille (VM, conteneur) si Petit.
type noeudDessin struct {
	X, Y, L, H    float64
	Icone         string // symbole du menu (#i-…)
	Nom, Sous     string
	Aide          string // texte complet au survol
	Point, Classe string // point : ok, att, err, gris, "" ; classe : choisi, panne, arret
	Lien          string
	Petit         bool
}

func (n noeudDessin) rayon() float64 {
	if n.Petit {
		return 11
	}
	return 14
}

// CX, CY : centre de la pastille de l'icône.
func (n noeudDessin) CX() float64 { return n.X + 8 + n.rayon() }
func (n noeudDessin) CY() float64 { return n.Y + n.H/2 }
func (n noeudDessin) R() float64  { return n.rayon() }

// UX, UY, UL : place du symbole dans la pastille.
func (n noeudDessin) UL() float64 { return n.rayon() * 1.15 }
func (n noeudDessin) UX() float64 { return n.CX() - n.UL()/2 }
func (n noeudDessin) UY() float64 { return n.CY() - n.UL()/2 }

// TX : début des textes ; NomY, SousY : leurs lignes de base.
func (n noeudDessin) TX() float64 { return n.CX() + n.rayon() + 8 }
func (n noeudDessin) NomY() float64 {
	if n.Petit {
		return n.Y + 15
	}
	return n.Y + n.H/2 - 3
}
func (n noeudDessin) SousY() float64 {
	if n.Petit {
		return n.Y + 27
	}
	return n.Y + n.H/2 + 12
}

// PX, PY, PR : point d'état (coin haut droit).
func (n noeudDessin) PX() float64 { return n.X + n.L - 11 }
func (n noeudDessin) PY() float64 { return n.Y + 11 }
func (n noeudDessin) PR() float64 {
	if n.Petit {
		return 3.8
	}
	return 4.5
}

// puceDessin : une ligne courte (adresse, conteneur) : nom à gauche, fin à droite.
type puceDessin struct {
	X, Y, L                      float64
	Nom, Fin, Aide, Classe, Lien string
}

func (p puceDessin) TX() float64 { return p.X + 9 }
func (p puceDessin) TY() float64 { return p.Y + 15 }
func (p puceDessin) FX() float64 { return p.X + p.L - 9 }
func (p puceDessin) H() float64  { return hPuce }

// abreger : texte coupé à n caractères (« … » à la fin).
func abreger(s string, n int) string {
	if n < 2 {
		n = 2
	}
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return strings.TrimSpace(string(r[:n-1])) + "…"
}

// largeurTexte : largeur approchée d'un texte (px) pour une police de taille
// donnée (moyenne des caractères d'Inter).
func largeurTexte(s string, taille float64) float64 {
	return float64(utf8.RuneCountInString(s)) * taille * 0.56
}

// noeud : un nœud ou une feuille, textes coupés à sa largeur.
func noeud(x, y, l float64, petit bool, icone, nom, sous, point, classe, lien string) noeudDessin {
	n := noeudDessin{X: x, Y: y, L: l, H: hNoeud, Icone: icone, Point: point, Classe: classe, Lien: lien, Petit: petit}
	tNom, tSous := 12.5, 10.5
	if petit {
		n.H, tNom, tSous = hFeuille, 11.5, 10
	}
	place := x + l - n.TX() - 16 // le point d'état à droite
	n.Nom = abreger(nom, int(place/(tNom*0.6)))
	n.Sous = abreger(sous, int(place/(tSous*0.56)))
	n.Aide = nom
	if sous != "" {
		n.Aide += " — " + sous
	}
	return n
}

// puce : une puce, nom coupé pour laisser la place à la fin.
func puce(x, y, l float64, nom, fin, classe, lien string) puceDessin {
	place := l - 18 - largeurTexte(fin, 11) - 8
	p := puceDessin{X: x, Y: y, L: l, Nom: abreger(nom, int(place/(11*0.6))), Fin: fin, Classe: classe, Lien: lien, Aide: nom}
	if fin != "" {
		p.Aide += " " + fin
	}
	return p
}

// bus : traits d'un parent (x0, y0) vers des enfants dont le haut est en
// (xs[i], yEnfants) : descente, barre horizontale à yBus, descentes.
func bus(x0, y0, yBus, yEnfants float64, xs []float64, classe func(i int) string) []lienDessin {
	if len(xs) == 0 {
		return nil
	}
	lo, hi := x0, x0
	for _, x := range xs {
		lo, hi = min(lo, x), max(hi, x)
	}
	out := []lienDessin{{D: fmt.Sprintf("M%.1f %.1f V%.1f", x0, y0, yBus)}}
	if hi > lo {
		out = append(out, lienDessin{D: fmt.Sprintf("M%.1f %.1f H%.1f", lo, yBus, hi)})
	}
	for i, x := range xs {
		c := ""
		if classe != nil {
			c = classe(i)
		}
		out = append(out, lienDessin{D: fmt.Sprintf("M%.1f %.1f V%.1f", x, yBus, yEnfants), Classe: c})
	}
	return out
}

// tronc : trait vertical à gauche d'une liste de feuilles, avec une branche
// vers chacune (ys : haut de chaque feuille, de hauteur h).
func tronc(x, y0 float64, ys []float64, h float64, classes []string) []lienDessin {
	if len(ys) == 0 {
		return nil
	}
	out := []lienDessin{{D: fmt.Sprintf("M%.1f %.1f V%.1f", x, y0, ys[len(ys)-1]+h/2)}}
	for i, y := range ys {
		l := lienDessin{D: fmt.Sprintf("M%.1f %.1f H%.1f", x, y+h/2, x+16)}
		if i < len(classes) {
			l.Classe = classes[i] // couleur de chaque branche (onglet Débits)
		}
		out = append(out, l)
	}
	return out
}
