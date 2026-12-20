// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/ipam"
)

// Aspect du schéma réseau (SPEC § 254, idées prises de vantage, rien de
// copié) : épaisseur des câbles selon la vitesse, machines muettes en
// rouge, couleur par VLAN, panneau « Réseaux », adresse IP et barres CPU
// et mémoire sur les boîtes. Tout reste calculé par le serveur : le
// gabarit n'écrit que du SVG avec des classes CSS (CSP inchangée).

// chargeMachine : dernière mesure d'une machine, en % (-1 : inconnue).
type chargeMachine struct{ cpu, mem float64 }

// noterMuettes : machines approuvées sans nouvelles depuis delaiMuette
// (la même règle que la liste des machines). Elles comptent comme en
// alerte : point rouge, boîte rouge.
func (e *etatsAlertes) noterMuettes(ms []flotte.InfoMachine, t time.Time) {
	e.muettes = map[string]bool{}
	for _, m := range ms {
		if m.Statut == "approuvee" && t.Sub(time.Unix(m.VuLe, 0)) > delaiMuette {
			e.muettes[m.Nom] = true
			e.machines[m.Nom] = 2
		}
	}
}

// ipsMachines : adresse de chaque machine du parc dans l'IPAM, la plus
// récente, IPv4 d'abord (plus courte à lire).
func ipsMachines(d *ipam.Donnees) map[string]string {
	out := map[string]string{}
	if d == nil {
		return out
	}
	type vue struct {
		ip    netip.Addr
		quand time.Time
	}
	meilleure := map[string]vue{}
	for _, a := range d.Toutes() {
		if a.Machine == "" || a.Libre {
			continue
		}
		v, ok := meilleure[a.Machine]
		switch {
		case !ok,
			a.IP.Is4() && !v.ip.Is4(),
			a.IP.Is4() == v.ip.Is4() && a.Derniere.After(v.quand):
			meilleure[a.Machine] = vue{a.IP, a.Derniere}
		}
	}
	for m, v := range meilleure {
		out[m] = v.ip.String()
	}
	return out
}

// lireCharges : CPU et mémoire de toutes les machines (les expressions de
// la liste des machines : agents, OPNsense, SNMP). Deux requêtes, gardées
// 20 s dans le cache des requêtes.
func (c *Console) lireCharges(ctx context.Context, t time.Time) map[string]chargeMachine {
	out := map[string]chargeMachine{}
	lire := func(expr string, f func(*chargeMachine, float64)) {
		c.lireEchantillons(ctx, t, expr, func(e map[string]string, v float64) {
			ch, ok := out[e["instance"]]
			if !ok {
				ch = chargeMachine{-1, -1}
			}
			f(&ch, max(0, min(100, v)))
			out[e["instance"]] = ch
		})
	}
	lire(exprCPU, func(ch *chargeMachine, v float64) { ch.cpu = v })
	lire(exprMemoire, func(ch *chargeMachine, v float64) { ch.mem = v })
	return out
}

// classeVitesse : épaisseur d'un câble selon sa vitesse (Mbit/s).
func classeVitesse(mbps float64) string {
	switch {
	case mbps <= 0:
		return ""
	case mbps <= 100:
		return "v100"
	case mbps <= 1000:
		return "v1g"
	case mbps < 10000:
		return "v25g"
	}
	return "v10g"
}

// --- Couleurs des VLAN -------------------------------------------------------------------

// nbCouleursVLAN : couleurs de la palette (classes vl0 à vl5). Elles
// évitent le bleu de mirador (sélection), le vert, l'orange et le rouge
// (états).
const nbCouleursVLAN = 6

// paletteVLAN : couleur de chaque VLAN, choisie toute seule : les VLAN
// connus (IPAM, ports des switchs) sont triés et prennent les couleurs
// dans l'ordre. Deux VLAN ont la même couleur seulement au-delà de 6.
type paletteVLAN struct {
	rang map[int]int
	// noms : « Maison » et premier sous-réseau IPv4 de chaque VLAN (IPAM).
	noms     map[int]string
	prefixes map[int]string
}

// nouvellePalette : VLAN de l'IPAM et ceux vus sur les ports.
func nouvellePalette(d *ipam.Donnees, ports []int) *paletteVLAN {
	p := &paletteVLAN{rang: map[int]int{}, noms: map[int]string{}, prefixes: map[int]string{}}
	var ids []int
	ajouter := func(v int) {
		if v > 0 && !slices.Contains(ids, v) {
			ids = append(ids, v)
		}
	}
	if d != nil {
		for _, r := range d.Reseaux("") {
			if r.VLAN <= 0 {
				continue
			}
			ajouter(r.VLAN)
			if p.noms[r.VLAN] == "" {
				p.noms[r.VLAN] = r.Nom
			}
			if p.prefixes[r.VLAN] == "" || (r.Prefixe.Addr().Is4() && !strings.Contains(p.prefixes[r.VLAN], ".")) {
				p.prefixes[r.VLAN] = r.Prefixe.String()
			}
		}
	}
	for _, v := range ports {
		ajouter(v)
	}
	slices.Sort(ids)
	for i, v := range ids {
		p.rang[v] = i
	}
	return p
}

// classe : « vl3 » ; "" pour un VLAN inconnu ou absent.
func (p *paletteVLAN) classe(vlan int) string {
	if p == nil {
		return ""
	}
	r, ok := p.rang[vlan]
	if !ok {
		return ""
	}
	return "vl" + strconv.Itoa(r%nbCouleursVLAN)
}

// libelle : « VLAN 10 · Maison ».
func (p *paletteVLAN) libelle(vlan int) string {
	if n := p.noms[vlan]; n != "" {
		return fmt.Sprintf("VLAN %d · %s", vlan, n)
	}
	return fmt.Sprintf("VLAN %d", vlan)
}

// vlansPorts : VLAN vus sur les ports des switchs (requête légère : un
// échantillon par VLAN), pour que la palette soit la même dans toutes les
// vues.
func (c *Console) vlansPorts(ctx context.Context, t time.Time) []int {
	var out []int
	c.lireEchantillons(ctx, t, `max by (vlan) (last_over_time(mirador_topo_port_vlan[15m]))`, func(e map[string]string, _ float64) {
		if v, err := strconv.Atoi(e["vlan"]); err == nil && v > 0 && len(out) < 4094 {
			out = append(out, v)
		}
	})
	return out
}

// --- Panneau « Réseaux » ------------------------------------------------------------------

// panneauDessin : la légende des couleurs, dessinée dans le SVG (elle part
// avec les exports) sous le schéma.
type panneauDessin struct {
	X, Y, L, H float64
	Titre      string
	Lignes     []lignePanneau
}

// lignePanneau : une couleur, son nom, son sous-réseau.
type lignePanneau struct {
	X, Y, L        float64
	Classe         string
	Nom, Prefixe   string
	NX, PX, CX, CY float64
}

// ajouterPanneau : panneau « RÉSEAUX » en bas du dessin, sur plusieurs
// colonnes ; trunk : ligne « trunk : plusieurs VLAN » en plus.
func ajouterPanneau(q *req, d *dessinSchema, pal *paletteVLAN, vlans []int, trunk bool) {
	if pal == nil || len(vlans) == 0 && !trunk {
		return
	}
	const (
		marge  = 20.0
		lCol   = 280.0
		hLigne = 18.0
	)
	parLigne := max(1, int((d.L-2*marge-20)/lCol))
	n := len(vlans)
	if trunk {
		n++
	}
	lignes := (n + parLigne - 1) / parLigne
	pa := &panneauDessin{X: marge, Y: d.H + 6, L: d.L - 2*marge, Titre: q.T("RÉSEAUX")}
	pa.H = 36 + float64(lignes)*hLigne + 4
	ajouter := func(i int, classe, nom, prefixe string) {
		x := pa.X + 12 + float64(i%parLigne)*lCol
		y := pa.Y + 40 + float64(i/parLigne)*hLigne
		pa.Lignes = append(pa.Lignes, lignePanneau{X: x, Y: y, L: lCol - 20, Classe: classe,
			Nom: abreger(nom, 30), Prefixe: prefixe, CX: x, CY: y - 9, NX: x + 22, PX: x + lCol - 24})
	}
	for i, v := range vlans {
		ajouter(i, pal.classe(v), pal.libelle(v), pal.prefixes[v])
	}
	if trunk {
		ajouter(len(vlans), "trunk", q.T("trunk : plusieurs VLAN"), "")
	}
	d.Panneau = pa
	d.H = pa.Y + pa.H + 10
}

// --- Barres CPU et mémoire ----------------------------------------------------------------

// barreDessin : une petite jauge (« CPU ▬▬ 31 % »), places calculées ici.
type barreDessin struct {
	Lab, Pct, Classe      string
	LX, Y, BX, BL, BV, PX float64
}

// BY : haut de la jauge.
func (b barreDessin) BY() float64 { return b.Y - 5 }

// barres : CPU et mémoire en bas d'une boîte (x, l : sa place ; y : ligne
// de base). Côte à côte si la boîte est large, sinon une seule (CPU).
func barres(x, y, l float64, ch chargeMachine) []barreDessin {
	var vals []struct {
		lab string
		v   float64
	}
	if ch.cpu >= 0 {
		vals = append(vals, struct {
			lab string
			v   float64
		}{"CPU", ch.cpu})
	}
	if ch.mem >= 0 {
		vals = append(vals, struct {
			lab string
			v   float64
		}{"MEM", ch.mem})
	}
	if len(vals) == 0 {
		return nil
	}
	w := (l - 20) / float64(len(vals))
	var out []barreDessin
	for i, v := range vals {
		bx := x + 10 + float64(i)*w
		bl := max(10, w-60)
		cl := ""
		switch {
		case v.v >= 90:
			cl = "tres"
		case v.v >= 75:
			cl = "haut"
		}
		out = append(out, barreDessin{Lab: v.lab, Pct: strconv.Itoa(int(v.v+0.5)) + " %", Classe: cl,
			LX: bx, Y: y, BX: bx + 24, BL: bl, BV: bl * v.v / 100, PX: bx + 24 + bl + 30})
	}
	return out
}

// chargeInvite : charge d'un invité vue par son hyperviseur ; à défaut,
// celle de la machine du parc qui tourne dedans.
func chargeInvite(inv *invite, etats etatsAlertes) chargeMachine {
	ch := chargeMachine{-1, -1}
	if inv.enMarche {
		if inv.cpu >= 0 {
			ch.cpu = max(0, min(100, inv.cpu*100))
		}
		if inv.memMax > 0 && inv.mem > 0 {
			ch.mem = max(0, min(100, 100*inv.mem/inv.memMax))
		}
	}
	if m, ok := etats.charge[inv.machine]; ok && inv.machine != "" {
		if ch.cpu < 0 {
			ch.cpu = m.cpu
		}
		if ch.mem < 0 {
			ch.mem = m.mem
		}
	}
	return ch
}

// --- Façade d'un switch -------------------------------------------------------------------

// facadeDessin : les ports d'un switch relevé en SNMP, comme sur sa face
// avant (SPEC § 254.6) : impairs en haut, pairs en bas, 12 colonnes au
// plus par bloc.
type facadeDessin struct {
	L, H  float64
	Ports []portFacade
	// Légende : seulement les couleurs présentes.
	Trunk, Acces, Allume, Eteint, Muet bool
}

// BL, BH : taille du boîtier (trait à l'intérieur du dessin).
func (f facadeDessin) BL() float64 { return f.L - 1 }
func (f facadeDessin) BH() float64 { return f.H - 1 }

// portFacade : un port (case de 22 × 16).
type portFacade struct {
	X, Y        float64
	Num, Classe string
	Aide        string
}

// TX, TY : place du numéro.
func (p portFacade) TX() float64 { return p.X + 11 }
func (p portFacade) TY() float64 { return p.Y + 11.5 }

// maxPortsFacade : au-delà (châssis), la façade n'est pas dessinée.
const maxPortsFacade = 96

// genresPortPhysique : ifType des ports physiques (Ethernet sous ses noms
// successifs) ; "" : type non relevé, gardé.
var genresPortPhysique = map[string]bool{"": true, "6": true, "62": true, "69": true, "117": true}

// facadeSwitch : façade d'un appareil relevé en SNMP ; nil s'il n'a pas de
// ports relevés. État d'un port : ifOperStatus s'il est relevé (préréglage
// « interfaces »), sinon allumé si un câble connu y est branché.
func (c *Console) facadeSwitch(q *req, p *physique, a *appareilPhys, etats etatsAlertes) *facadeDessin {
	ports := p.ports[a.machine]
	if a.machine == "" || !a.gere || len(ports) == 0 {
		return nil
	}
	type port struct {
		idx string
		pr  *portReleve
		num int
	}
	var liste []port
	for idx, pr := range ports {
		if genresPortPhysique[pr.genre] {
			liste = append(liste, port{idx, pr, numeroPort(premierNonVide(pr.nom, idx))})
		}
	}
	if len(liste) == 0 || len(liste) > maxPortsFacade {
		return nil
	}
	slices.SortFunc(liste, func(x, y port) int {
		if x.num != y.num {
			return x.num - y.num
		}
		return strings.Compare(x.idx, y.idx)
	})
	// Ce qui est branché sur chaque port (nom du port → appareil).
	branche := map[string]*appareilPhys{}
	for _, en := range a.enfants {
		if moi, _ := en.lien.portDe(a); moi != "" {
			branche[moi] = en
		}
	}
	if a.parent != nil {
		if moi, _ := a.lien.portDe(a); moi != "" {
			branche[moi] = a.parent
		}
	}
	etatsPorts := map[string]int{}
	c.lireEchantillons(q.r.Context(), q.t, fmt.Sprintf(`max by (ifIndex) (ifOperStatus{instance=%q})`, a.machine), func(e map[string]string, v float64) {
		etatsPorts[e["ifIndex"]] = int(v)
	})
	const cols, pas, pasL = 12, 25.0, 21.0
	f := &facadeDessin{}
	for i, x := range liste {
		bloc, rang := i/(2*cols), i%(2*cols)
		col, ligne := rang/2, rang%2
		pf := portFacade{X: 8 + float64(col)*pas, Y: 8 + float64(bloc)*(2*pasL+10) + float64(ligne)*pasL, Num: strconv.Itoa(i + 1)}
		if x.num < 1<<30 {
			pf.Num = strconv.Itoa(x.num)
		}
		nom := premierNonVide(x.pr.nom, x.idx)
		en := branche[nom]
		allume := etatsPorts[x.idx] == 1 || (etatsPorts[x.idx] == 0 && en != nil)
		aide := []string{nom}
		switch {
		case en != nil && etats.muettes[en.machine]:
			pf.Classe, f.Muet = "muette", true
		case !allume:
			pf.Classe, f.Eteint = "eteint", true
		case x.pr.tagues > 0:
			pf.Classe, f.Trunk = "trunk", true
			aide = append(aide, q.T("trunk"))
		case etats.palette.classe(x.pr.vlan) != "":
			pf.Classe, f.Acces = "vlan "+etats.palette.classe(x.pr.vlan), true
		default:
			pf.Classe, f.Allume = "allume", true
		}
		if x.pr.vlan > 0 && x.pr.tagues == 0 {
			aide = append(aide, fmt.Sprintf("VLAN %d", x.pr.vlan))
		}
		if v := q.vitesseCourte(x.pr.vitesse); v != "" && allume {
			aide = append(aide, v)
		}
		if en != nil {
			aide = append(aide, en.nom)
		}
		pf.Aide = strings.Join(aide, " · ")
		f.Ports = append(f.Ports, pf)
		f.L = max(f.L, pf.X+22+8)
		f.H = max(f.H, pf.Y+16+8)
	}
	return f
}
