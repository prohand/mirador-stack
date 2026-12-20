// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"fmt"
	"strconv"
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
	hNoeud        = 56.0 // hauteur d'un nœud (hôte, site) : onglet, ligne, barres
	hFeuille      = 34.0 // hauteur d'une feuille (VM, conteneur)
	pasFeuille    = 42.0 // d'une feuille à la suivante
	// hFeuilleBarres : feuille avec ses barres CPU et mémoire.
	hFeuilleBarres = 48.0
	hPuce          = 22.0
	pasPuce        = 27.0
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
	Textes  []texteDessin  // petites étiquettes (ports et vitesse d'un lien)
	Panneau *panneauDessin // couleurs des VLAN (SPEC § 254.1), nil : aucun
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
	// Couleur : classe de la couleur du VLAN (vl0…, SPEC § 254.1) : bande en
	// haut du cadre et bord teinté ; "" : sans VLAN.
	Couleur string
}

// Bande : bande de couleur en haut du cadre (coins du haut arrondis).
func (c cadreDessin) Bande() string {
	x, y, l := c.X+0.5, c.Y+0.5, c.L-1
	return fmt.Sprintf("M%.1f %.1fa9.5 9.5 0 0 1 9.5 -9.5H%.1fa9.5 9.5 0 0 1 9.5 9.5V%.1fH%.1fZ", x, y+9.5, x+l-9.5, y+5, x)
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

// noeudDessin : un nœud (site, hôte, switch) ou une feuille (VM,
// conteneur) si Petit. Forme reprise de l'idée de vantage (SPEC § 254.8) :
// un onglet de titre (icône, nom, point d'état), puis l'adresse IP et le
// sous-titre, puis les barres CPU et mémoire quand elles sont connues.
type noeudDessin struct {
	X, Y, L, H    float64
	Icone         string // symbole du menu (#i-…)
	Nom, Sous     string
	IP            string // adresse (police à chasse fixe) ; "" : aucune
	Aide          string // texte complet au survol
	Point, Classe string // point : ok, att, err, gris, "" ; classe : choisi, panne, arret
	Lien          string
	Petit         bool
	Barres        []barreDessin
	// Alertes : nombre d'alertes en cours, en pastille à gauche du point
	// (SPEC § 255.6) ; "" : aucune.
	Alertes     string
	sousComplet string // sous-titre avant coupe
}

// noterAlertes : pastille du nombre d'alertes (au plus « 99+ ») ; le nom
// est raccourci d'autant s'il touche la pastille.
func (n *noeudDessin) noterAlertes(nb int) {
	if nb <= 0 {
		return
	}
	n.Alertes = strconv.Itoa(nb)
	if nb > 99 {
		n.Alertes = "99+"
	}
	place := n.AX() - 6 - n.TX()
	n.Nom = abreger(n.Nom, int(place/(12.5*0.6)))
}

// AW, AX, AY, AT : largeur et place de la pastille, et de son chiffre.
func (n noeudDessin) AW() float64  { return 8 + float64(len(n.Alertes))*6 }
func (n noeudDessin) AX() float64  { return n.PX() - n.PR() - 5 - n.AW() }
func (n noeudDessin) AY() float64  { return n.PY() - 6.5 }
func (n noeudDessin) AT() float64  { return n.AX() + n.AW()/2 }
func (n noeudDessin) ATY() float64 { return n.AY() + 9.6 }

// hTete : hauteur de l'onglet de titre.
func (n noeudDessin) hTete() float64 {
	if n.Petit {
		return 18
	}
	return 22
}

// Tete : contour de l'onglet (coins du haut arrondis comme la boîte).
func (n noeudDessin) Tete() string {
	r := 10.0
	if n.Petit {
		r = 8
	}
	x, y, l, h := n.X+0.6, n.Y+0.6, n.L-1.2, n.hTete()
	return fmt.Sprintf("M%.1f %.1fV%.1fa%.1f %.1f 0 0 1 %.1f %.1fH%.1fa%.1f %.1f 0 0 1 %.1f %.1fV%.1fZ",
		x, y+h, y+r, r, r, r, -r, x+l-r, r, r, r, r, y+h)
}

// UX, UY, UL : place de l'icône dans l'onglet.
func (n noeudDessin) UL() float64 {
	if n.Petit {
		return 12
	}
	return 14
}
func (n noeudDessin) UX() float64 { return n.X + 8 }
func (n noeudDessin) UY() float64 { return n.Y + (n.hTete()-n.UL())/2 }

// TX : début du nom ; NomY : sa ligne de base.
func (n noeudDessin) TX() float64 { return n.UX() + n.UL() + 6 }
func (n noeudDessin) NomY() float64 {
	if n.Petit {
		return n.Y + 13
	}
	return n.Y + 15.5
}

// LX, LY : ligne sous l'onglet (adresse IP puis sous-titre).
func (n noeudDessin) LX() float64 { return n.X + 10 }
func (n noeudDessin) LY() float64 {
	corps := n.H - n.hTete()
	if len(n.Barres) > 0 {
		corps -= 14
	}
	return n.Y + n.hTete() + corps/2 + 3.5
}

// SX : début du sous-titre (après l'adresse IP).
func (n noeudDessin) SX() float64 {
	if n.IP == "" {
		return n.LX()
	}
	return n.LX() + largeurMono(n.IP, tailleIP(n.Petit)) + 8
}

// PX, PY, PR : point d'état (dans l'onglet, à droite).
func (n noeudDessin) PX() float64 { return n.X + n.L - 11 }
func (n noeudDessin) PY() float64 { return n.Y + n.hTete()/2 }
func (n noeudDessin) PR() float64 {
	if n.Petit {
		return 3.8
	}
	return 4.5
}

// tailleIP : taille de la police des adresses.
func tailleIP(petit bool) float64 {
	if petit {
		return 9.5
	}
	return 10
}

// largeurMono : largeur d'un texte en police à chasse fixe.
func largeurMono(s string, taille float64) float64 {
	return float64(utf8.RuneCountInString(s)) * taille * 0.6
}

// puceDessin : une ligne courte (adresse, conteneur) : nom à gauche, fin à droite.
type puceDessin struct {
	X, Y, L                      float64
	Nom, Fin, Aide, Classe, Lien string
	// Point : point d'état à gauche (ok, att, err, gris ; "" : aucun) ;
	// Mono : la fin est une adresse (police à chasse fixe, SPEC § 254.5).
	Point string
	Mono  bool
}

func (p puceDessin) TX() float64 {
	if p.Point != "" {
		return p.X + 19
	}
	return p.X + 9
}
func (p puceDessin) PX() float64 { return p.X + 10 }
func (p puceDessin) PY() float64 { return p.Y + hPuce/2 }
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
	tNom := 12.5
	if petit {
		n.H, tNom = hFeuille, 11.5
	}
	place := x + l - n.TX() - 16 // le point d'état à droite
	n.Nom = abreger(nom, int(place/(tNom*0.6)))
	n.Aide = nom
	if sous != "" {
		n.Aide += " — " + sous
	}
	n.Sous, n.sousComplet = sous, sous
	n.couperSous()
	return n
}

// couperSous : sous-titre coupé à la place laissée par l'adresse IP.
func (n *noeudDessin) couperSous() {
	tSous := 10.5
	if n.Petit {
		tSous = 10
	}
	n.Sous = couperMorceaux(n.Sous, int((n.X+n.L-10-n.SX())/(tSous*0.56)))
}

// couperMorceaux : garde les morceaux entiers (« VM 105 · 4 vCPU · … »)
// qui tiennent en n caractères, plutôt que couper au milieu d'un mot
// (SPEC § 255.4) ; le texte entier reste dans la bulle d'aide. Si même le
// premier morceau ne tient pas, il est abrégé.
func couperMorceaux(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	morceaux := strings.Split(s, " · ")
	garde := morceaux[0]
	for _, m := range morceaux[1:] {
		if utf8.RuneCountInString(garde+" · "+m) > n {
			break
		}
		garde += " · " + m
	}
	return abreger(garde, n)
}

// completer : adresse IP et barres CPU et mémoire (SPEC § 254.5). Une
// feuille avec des barres est plus haute (hFeuilleBarres).
func (n *noeudDessin) completer(ip string, ch chargeMachine, aCharge bool) {
	if ip != "" && largeurMono(ip, tailleIP(n.Petit)) < n.L-40 {
		n.IP = ip
		n.Aide += " — " + ip
	}
	n.Sous = n.sousComplet
	if aCharge {
		if n.Petit {
			n.H = hFeuilleBarres
		}
		n.Barres = barres(n.X, n.Y+n.H-6, n.L, ch)
		if len(n.Barres) == 0 && n.Petit {
			n.H = hFeuille
		}
	}
	n.couperSous()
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

// puceEtat : puce d'une machine avec son point d'état et son adresse
// à droite (SPEC § 254.4) ; fin : texte à la place de l'adresse ("" :
// l'adresse).
func puceEtat(x, y, l float64, nom, fin, point, ip, classe, lien string) puceDessin {
	mono := false
	if fin == "" && ip != "" {
		fin, mono = ip, true
	}
	place := l - 28 - largeurTexte(fin, 11) - 8
	if mono {
		place = l - 28 - largeurMono(fin, 10) - 8
	}
	p := puceDessin{X: x, Y: y, L: l, Nom: abreger(nom, int(place/(11*0.6))), Fin: fin, Classe: classe, Lien: lien, Aide: nom, Point: point, Mono: mono}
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
