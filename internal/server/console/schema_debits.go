// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"fmt"
	"html/template"
	"maps"
	"math"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Onglet « Débits (direct) » du schéma réseau (maquette validée le 13/12,
// SPEC § 214.7) : le même arbre que la vue physique, chaque lien coloré
// selon son occupation et étiqueté avec ses débits ; la page se recharge
// en fond toutes les 30 s, 15 min au plus (comme le direct de la page
// Bande passante, SPEC § 97 : une page oubliée ne garde pas la session
// ouverte).
//
// Aucune donnée nouvelle, seulement des compteurs d'octets déjà relevés :
//   - ports des switchs en SNMP (ifHCInOctets/ifHCOutOctets ; ifInOctets/
//     ifOutOctets en SNMP v1) ;
//   - ports des équipements UniFi (unpoller_device_port_*_bytes_total) ;
//   - carte de la route par défaut des machines à agent
//     (node_network_*_bytes_total) : appareils sans compteur de switch
//     (derrière un switch non géré) et WAN du routeur.
//
// Débit = irate sur 5 min : les deux derniers relevés (30 s à 10 min selon
// le réglage du collecteur). Sens : « ↓ » vers l'appareil (en descendant
// l'arbre), « ↑ » vers son parent ; pour Internet, ↓ = reçu par le WAN.

const (
	directDebitsSec = 30      // rechargement de la page (secondes)
	directDebitsMax = 15 * 60 // coupure du direct (secondes)
	maxListeDebits  = 15      // « Liens les plus chargés »
	seuilCharge     = 0.5     // occupation : orange à partir de 50 %
	seuilSature     = 0.8     // rouge à partir de 80 %
	maxCartesDebits = 300     // machines lues par leur carte réseau
)

// Requêtes : débits en bit/s, une valeur par port.
const (
	exprDebitSNMPEntree  = `max by (instance, ifIndex) (8 * irate(ifHCInOctets[5m]) or 8 * irate(ifInOctets[5m]))`
	exprDebitSNMPSortie  = `max by (instance, ifIndex) (8 * irate(ifHCOutOctets[5m]) or 8 * irate(ifOutOctets[5m]))`
	exprDebitUniFiEntree = `max by (name, port_num) (8 * irate(unpoller_device_port_receive_bytes_total[5m]))`
	exprDebitUniFiSortie = `max by (name, port_num) (8 * irate(unpoller_device_port_transmit_bytes_total[5m]))`
)

// filtreInstances : valeur PromQL (chaîne entre guillemets) d'une
// expression régulière qui accepte exactement ces noms.
func filtreInstances(noms []string) string {
	q := make([]string, len(noms))
	for i, n := range noms {
		q[i] = regexp.QuoteMeta(n)
	}
	return strconv.Quote(strings.Join(q, "|"))
}

// principales : interfaces de la route par défaut des machines du filtre,
// avec l'étiquette « device » des métriques des cartes.
func principales(filtre string) string {
	return `label_replace(last_over_time(mirador_adresse_info{principale="1", instance=~` + filtre + `}[15m]), "device", "$1", "interface", "(.+)")`
}

// exprCarte : métrique de la carte de la route par défaut, par machine.
func exprCarte(metrique, filtre string) string {
	return `max by (instance) (8 * irate(` + metrique + `{instance=~` + filtre + `}[5m]) and on (instance, device) ` + principales(filtre) + `)`
}

// exprVitesseCarte : vitesse de cette carte (octets/s), si l'agent la donne.
func exprVitesseCarte(filtre string) string {
	return `max by (instance) (node_network_speed_bytes{instance=~` + filtre + `} and on (instance, device) ` + principales(filtre) + `)`
}

// wanDebits : débit Internet, lu sur la carte de la route par défaut du
// routeur (machine à agent : OPNsense, pfSense, Linux…).
type wanDebits struct {
	racine    *appareilPhys // routeur racine de son arbre
	routeur   string
	bas, haut float64 // bit/s
	vitesse   float64 // Mbit/s (0 : inconnue)
	ok        bool
}

// occupation : part du lien utilisée (-1 : vitesse inconnue).
func (w wanDebits) occupation() float64 {
	if !w.ok || w.vitesse <= 0 {
		return -1
	}
	return max(w.bas, w.haut) / (w.vitesse * 1e6)
}

// lireDebits : débits de chaque lien de l'arbre (et du WAN).
func (c *Console) lireDebits(ctx context.Context, t time.Time, p *physique) []wanDebits {
	// Compteurs des ports : entrée, sortie (vues par le port ; -1 : absent).
	cpt := map[string]*[2]float64{}
	noter := func(cle string, i int, v float64) {
		x := cpt[cle]
		if x == nil {
			x = &[2]float64{-1, -1}
			cpt[cle] = x
		}
		x[i] = v
	}
	snmp, unifi := false, false
	for _, l := range p.liens {
		l.occ = -1
		for _, k := range []string{l.cptA, l.cptB} {
			snmp = snmp || strings.HasPrefix(k, "s:")
			unifi = unifi || strings.HasPrefix(k, "u:")
		}
	}
	if snmp {
		for i, expr := range []string{exprDebitSNMPEntree, exprDebitSNMPSortie} {
			c.lireEchantillons(ctx, t, expr, func(e map[string]string, v float64) { noter("s:"+e["instance"]+"\x00"+e["ifIndex"], i, v) })
		}
	}
	if unifi {
		for i, expr := range []string{exprDebitUniFiEntree, exprDebitUniFiSortie} {
			c.lireEchantillons(ctx, t, expr, func(e map[string]string, v float64) {
				// Membre d'un LAG : ajouté au port maître (débit de l'agrégat).
				num, _ := p.lag.port(e["name"], e["port_num"])
				if num != e["port_num"] {
					k := "u:" + e["name"] + "\x00" + num
					if x := cpt[k]; x != nil && x[i] >= 0 {
						v += x[i]
					}
					noter(k, i, v)
					return
				}
				if x := cpt["u:"+e["name"]+"\x00"+num]; x != nil && x[i] >= 0 {
					v += x[i] // un membre déjà lu
				}
				noter("u:"+e["name"]+"\x00"+num, i, v)
			})
		}
	}
	complet := func(k string) *[2]float64 {
		if x := cpt[k]; x != nil && x[0] >= 0 && x[1] >= 0 {
			return x
		}
		return nil
	}
	// Liens de l'arbre : port du côté du parent (sortie = vers l'enfant),
	// sinon port du côté de l'enfant (entrée = vers l'enfant).
	var sansCompteur []*appareilPhys
	for _, a := range p.appareils {
		l := a.lien
		if a.parent == nil || l == nil {
			continue
		}
		cp, ce := l.cptA, l.cptB
		if l.a != a.parent {
			cp, ce = ce, cp
		}
		if x := complet(cp); x != nil {
			l.bas, l.haut, l.aDebit, l.cleDebit = x[1], x[0], true, cp
		} else if x := complet(ce); x != nil {
			l.bas, l.haut, l.aDebit, l.cleDebit, l.inverse = x[0], x[1], true, ce, true
		} else if a.machine != "" && (!infra(a.genre) || a.genre == genreHote) && len(sansCompteur) < maxCartesDebits {
			sansCompteur = append(sansCompteur, a)
		}
	}
	// Cartes des machines à agent : appareils sans compteur, et WAN de
	// chaque routeur racine (un par site en général).
	var routeurs []*appareilPhys
	for _, r := range p.racines {
		if r.genre == genreRouteur && r.machine != "" {
			routeurs = append(routeurs, r)
		}
	}
	var noms []string
	for _, a := range sansCompteur {
		noms = append(noms, a.machine)
	}
	for _, r := range routeurs {
		noms = append(noms, r.machine)
	}
	// Machines en accès Internet direct (VPS) : leur carte est leur WAN.
	for i, m := range p.directes {
		if i >= maxCartesDebits {
			break
		}
		noms = append(noms, m.Nom)
	}
	cartes := map[string]*[3]float64{} // machine → reçu, envoyé (bit/s), vitesse (Mbit/s)
	carte := func(m string) *[3]float64 {
		x := cartes[m]
		if x == nil {
			x = &[3]float64{-1, -1, 0}
			cartes[m] = x
		}
		return x
	}
	if len(noms) > 0 {
		f := filtreInstances(noms)
		for i, m := range []string{"node_network_receive_bytes_total", "node_network_transmit_bytes_total"} {
			c.lireEchantillons(ctx, t, exprCarte(m, f), func(e map[string]string, v float64) { carte(e["instance"])[i] = v })
		}
		c.lireEchantillons(ctx, t, exprVitesseCarte(f), func(e map[string]string, v float64) {
			if v > 0 {
				carte(e["instance"])[2] = v * 8 / 1e6
			}
		})
	}
	for _, a := range sansCompteur {
		if x := cartes[a.machine]; x != nil && x[0] >= 0 && x[1] >= 0 {
			l := a.lien
			l.bas, l.haut, l.aDebit, l.cleDebit, l.inverse = x[0], x[1], true, "a:"+a.machine, true
			if l.vitesse == 0 {
				l.vitesse = x[2]
			}
		}
	}
	p.liensDirects = map[string]*lienPhys{}
	for _, m := range p.directes {
		l := &lienPhys{occ: -1, cleDebit: "a:" + m.Nom, inverse: true}
		if x := cartes[m.Nom]; x != nil && x[0] >= 0 && x[1] >= 0 {
			l.bas, l.haut, l.aDebit, l.vitesse = x[0], x[1], true, x[2]
		}
		p.liensDirects[m.Nom] = l
	}
	for _, l := range slices.Concat(p.liens, slices.Collect(maps.Values(p.liensDirects))) {
		if l.aDebit && l.vitesse > 0 {
			l.occ = max(l.bas, l.haut) / (l.vitesse * 1e6)
		}
	}
	var ws []wanDebits
	for _, r := range routeurs {
		w := wanDebits{racine: r, routeur: r.nom}
		if x := cartes[r.machine]; x != nil && x[0] >= 0 && x[1] >= 0 {
			w.bas, w.haut, w.vitesse, w.ok = x[0], x[1], x[2], true
		}
		ws = append(ws, w)
	}
	return ws
}

// wanDe : WAN mesuré du routeur racine r (nil : aucun).
func wanDe(ws []wanDebits, r *appareilPhys) *wanDebits {
	for i := range ws {
		if ws[i].racine == r {
			return &ws[i]
		}
	}
	return nil
}

// niveauOcc : classe CSS d'une occupation (vide : inconnue).
func niveauOcc(occ float64) string {
	switch {
	case occ < 0:
		return ""
	case occ >= seuilSature:
		return "occ-r"
	case occ >= seuilCharge:
		return "occ-o"
	}
	return "occ-v"
}

// pastilleOcc : classe de pastille d'une occupation.
func pastilleOcc(occ float64) string {
	switch niveauOcc(occ) {
	case "occ-r":
		return "erreur"
	case "occ-o":
		return "attention"
	}
	return "ok"
}

// pctOcc : « 87 % ».
func pctOcc(occ float64) string {
	return strconv.Itoa(int(math.Round(occ*100))) + " %"
}

// debitCourt : « 312 M », « 1,2 G », « 0,4 M » (bit/s).
func (q *req) debitCourt(bps float64) string {
	m := bps / 1e6
	switch {
	case m >= 1000:
		return q.V(virgule(strconv.FormatFloat(math.Round(m/100)/10, 'f', -1, 64))) + " G"
	case m >= 10:
		return strconv.FormatFloat(math.Round(m), 'f', 0, 64) + " M"
	case m >= 0.05:
		return q.V(virgule(strconv.FormatFloat(math.Round(m*10)/10, 'f', -1, 64))) + " M"
	}
	return "0 M"
}

// fleches : « ↓ 312 M ↑ 41 M ».
func (q *req) fleches(bas, haut float64) string {
	return "↓ " + q.debitCourt(bas) + " ↑ " + q.debitCourt(haut)
}

// insecable : « ↓ 127 M ↑ 21 M » ne se coupe qu'entre ses deux moitiés
// (espaces insécables entre flèche, nombre et unité).
func insecable(s string) string {
	m := strings.Fields(s)
	if len(m) != 6 {
		return s
	}
	return strings.Join(m[:3], "\u00a0") + " " + strings.Join(m[3:], "\u00a0")
}

// chiffresDebits : cases du haut de l'onglet.
func (c *Console) chiffresDebits(q *req, p *physique, ws []wanDebits) []chiffreSchema {
	satures, charges := 0, 0
	var plus *appareilPhys
	for _, a := range p.appareils {
		l := a.lien
		if a.parent == nil || l == nil || !l.aDebit {
			continue
		}
		switch {
		case l.occ >= seuilSature:
			satures++
		case l.occ >= seuilCharge:
			charges++
		}
		if plus == nil || max(l.bas, l.haut) > max(plus.lien.bas, plus.lien.haut) {
			plus = a
		}
	}
	internet := chiffreSchema{Titre: q.T("Internet"), Valeur: "—", Bas: q.T("débit inconnu : il faut l'agent sur le routeur")}
	// Plusieurs accès (un routeur par site) : la somme, et combien.
	var w wanDebits
	mesures := 0
	for _, x := range ws {
		if x.ok {
			mesures++
			w.bas += x.bas
			w.haut += x.haut
			w.vitesse += x.vitesse
			w.routeur, w.ok = x.routeur, true
		}
	}
	if mesures > 1 {
		internet.Valeur = insecable(q.fleches(w.bas, w.haut))
		internet.Bas = accorderTexteL(q.l, q.Tf("%d accès Internet", mesures))
		if n := len(ws) - mesures; n > 0 {
			internet.Bas += " · " + accorderTexteL(q.l, q.Tf("%d sans mesure", n))
		}
	} else if w.ok {
		internet.Valeur, internet.Bas = insecable(q.fleches(w.bas, w.haut)), q.Tf("WAN de %s", w.routeur)
		if occ := w.occupation(); occ >= 0 {
			internet.Bas += " · " + q.Tf("%s de %sbit/s", pctOcc(occ), q.vitesseCourte(w.vitesse))
		}
		if cl := pastilleOcc(w.occupation()); w.occupation() >= seuilCharge {
			internet.Classe = cl
		}
	}
	cs := []chiffreSchema{
		internet,
		{Titre: q.T("Liens saturés"), Valeur: strconv.Itoa(satures), Bas: q.T("plus de 80 % du lien")},
		{Titre: q.T("Liens chargés"), Valeur: strconv.Itoa(charges), Bas: q.T("de 50 à 80 % du lien")},
		{Titre: q.T("Plus gros débit"), Valeur: "—", Bas: q.T("aucun débit relevé")},
	}
	if satures > 0 {
		cs[1].Classe = "erreur"
	}
	if charges > 0 {
		cs[2].Classe = "attention"
	}
	if plus != nil {
		cs[3].Valeur = plus.nom
		port, _ := plus.lien.portDe(plus.parent)
		cs[3].Bas = q.debitCourt(max(plus.lien.bas, plus.lien.haut)) + "bit/s · " + strings.TrimSpace(port+" "+plus.parent.nom)
	}
	return cs
}

// voletDebits : sans choix, les liens les plus chargés ; sinon le détail
// de la vue physique, avec le débit et sa courbe de la dernière heure.
func (c *Console) voletDebits(q *req, e etatSchema, p *physique, etats etatsAlertes) *voletSchema {
	if e.sel == "" {
		return c.liensCharges(q, e, p)
	}
	v := c.voletPhysique(q, e, p, etats)
	if v == nil {
		return nil
	}
	cle, _ := strings.CutPrefix(e.sel, "p:")
	if nom, ok := strings.CutPrefix(e.sel, "m:"); ok {
		cle = "m:" + nom
	}
	a := p.parCle[cle]
	var l *lienPhys
	switch {
	case a != nil && a.parent != nil && a.lien != nil && a.lien.aDebit:
		l = a.lien
	case a == nil && p.liensDirects[strings.TrimPrefix(cle, "m:")] != nil && p.liensDirects[strings.TrimPrefix(cle, "m:")].aDebit:
		l = p.liensDirects[strings.TrimPrefix(cle, "m:")] // accès Internet direct
	default:
		return v
	}
	ld := ligneVolet{Nom: q.T("Débit"), Valeur: "↓ " + q.debitCourt(l.bas) + "bit/s ↑ " + q.debitCourt(l.haut) + "bit/s"}
	if l.occ >= 0 {
		ld.Pastille, ld.Classe = q.Tf("%s du lien", pctOcc(l.occ)), pastilleOcc(l.occ)
	}
	i := slices.IndexFunc(v.Lignes, func(x ligneVolet) bool { return x.Nom == q.T("Branché sur") || x.Nom == q.T("Accès") })
	v.Lignes = slices.Insert(v.Lignes, i+1, ld)
	v.Courbe = c.courbeDebit(q.r.Context(), q, l)
	if v.Courbe != "" {
		v.CourbeLegende = q.T("↓ vers l'appareil · ↑ vers son parent · pointillés : 80 % du lien")
	}
	v.Boutons = append(v.Boutons, choixSchema{Nom: q.T("Voir dans Bande passante"), Lien: "/bandwidth"})
	return v
}

// liensCharges : liens mesurés, du plus chargé au moins chargé.
func (c *Console) liensCharges(q *req, e etatSchema, p *physique) *voletSchema {
	v := &voletSchema{Titre: q.T("Liens les plus chargés"),
		Sous: q.T("Occupation à l'instant, du plus chargé au moins chargé. Cliquer pour le détail et la courbe.")}
	var as []*appareilPhys
	for _, a := range p.appareils {
		if a.parent != nil && a.lien != nil && a.lien.aDebit {
			as = append(as, a)
		}
	}
	if len(as) == 0 {
		v.Sous = q.T("Aucun débit relevé pour l'instant : il faut le relevé SNMP des switchs, le contrôleur UniFi ou l'agent sur les machines.")
		return v
	}
	sort.SliceStable(as, func(i, j int) bool {
		x, y := as[i].lien, as[j].lien
		if x.occ != y.occ {
			return x.occ > y.occ
		}
		return max(x.bas, x.haut) > max(y.bas, y.haut)
	})
	v.ListeTitre = accorderTexteL(q.l, q.Tf("Liens mesurés (%d)", len(as)))
	for i, a := range as {
		if i >= maxListeDebits {
			v.Plus = accorderTexteL(q.l, q.Tf("+ %d autre(s)", len(as)-maxListeDebits))
			break
		}
		port, _ := a.lien.portDe(a.parent)
		el := elementVolet{A: a.nom, B: portCourt(port), B2: q.fleches(a.lien.bas, a.lien.haut), Lien: e.lien("p:"+a.cle, "")}
		if a.lien.occ >= 0 {
			el.Pastille, el.Classe = pctOcc(a.lien.occ), pastilleOcc(a.lien.occ)
		}
		v.Liste = append(v.Liste, el)
	}
	v.Boutons = []choixSchema{{Nom: q.T("Ouvrir Bande passante"), Lien: "/bandwidth"}}
	return v
}

// exprsDebit : requêtes des débits « bas » et « haut » d'un lien (une
// seule série chacune), pour sa courbe.
func exprsDebit(l *lienPhys) (bas, haut string, ok bool) {
	var entree, sortie string
	switch {
	case strings.HasPrefix(l.cleDebit, "s:"):
		inst, idx, _ := strings.Cut(l.cleDebit[2:], "\x00")
		sel := `{instance=` + strconv.Quote(inst) + `, ifIndex=` + strconv.Quote(idx) + `}`
		entree = `max(8 * irate(ifHCInOctets` + sel + `[5m]) or 8 * irate(ifInOctets` + sel + `[5m]))`
		sortie = `max(8 * irate(ifHCOutOctets` + sel + `[5m]) or 8 * irate(ifOutOctets` + sel + `[5m]))`
	case strings.HasPrefix(l.cleDebit, "u:"):
		nom, port, _ := strings.Cut(l.cleDebit[2:], "\x00")
		sel := `{name=` + strconv.Quote(nom) + `, port_num=` + strconv.Quote(port) + `}`
		agr := "max"
		if len(l.lagPorts) > 1 { // LAG : somme des ports
			sel, agr = `{name=`+strconv.Quote(nom)+`, port_num=~`+filtreInstances(l.lagPorts)+`}`, "sum"
		}
		entree = agr + `(8 * irate(unpoller_device_port_receive_bytes_total` + sel + `[5m]))`
		sortie = agr + `(8 * irate(unpoller_device_port_transmit_bytes_total` + sel + `[5m]))`
	case strings.HasPrefix(l.cleDebit, "a:"):
		f := filtreInstances([]string{l.cleDebit[2:]})
		entree = exprCarte("node_network_receive_bytes_total", f)
		sortie = exprCarte("node_network_transmit_bytes_total", f)
	default:
		return "", "", false
	}
	if l.inverse {
		return entree, sortie, true
	}
	return sortie, entree, true
}

// courbeDebit : débits de la dernière heure (une valeur par minute),
// dessinés par le serveur : deux traits, 80 % du lien en pointillés. Que
// des nombres et des classes fixes (CSP : aucun style en ligne).
func (c *Console) courbeDebit(ctx context.Context, q *req, l *lienPhys) template.HTML {
	exprBas, exprHaut, ok := exprsDebit(l)
	if !ok || c.lecteur == nil {
		return ""
	}
	debut := q.t.Add(-time.Hour)
	lire := func(expr string) ([]int64, []float64) {
		cs, _, err := c.lecteur.Plage(ctx, expr, debut, q.t, time.Minute)
		if err != nil || len(cs) == 0 {
			return nil, nil
		}
		return cs[0].T, cs[0].V
	}
	tb, vb := lire(exprBas)
	th, vh := lire(exprHaut)
	if len(vb) < 2 && len(vh) < 2 {
		return ""
	}
	const L, H, m = 300.0, 80.0, 3.0
	haut := 0.0
	for _, v := range slices.Concat(vb, vh) {
		if !math.IsNaN(v) && !math.IsInf(v, 0) {
			haut = max(haut, v)
		}
	}
	seuil := -1.0
	if l.vitesse > 0 {
		seuil = seuilSature * l.vitesse * 1e6
		haut = max(haut, seuil)
	}
	if haut <= 0 {
		haut = 1
	}
	haut *= 1.08
	d0, dt := debut.UnixMilli(), float64(time.Hour/time.Millisecond)
	x := func(t int64) float64 { return float64(t-d0) / dt * L }
	y := func(v float64) float64 { return m + (H-2*m)*(1-v/haut) }
	trait := func(ts []int64, vs []float64, classe string) string {
		var pts []string
		for i, v := range vs {
			if i < len(ts) && !math.IsNaN(v) && !math.IsInf(v, 0) {
				pts = append(pts, fmt.Sprintf("%.1f,%.1f", x(ts[i]), y(v)))
			}
		}
		if len(pts) < 2 {
			return ""
		}
		return `<polyline class="` + classe + `" points="` + strings.Join(pts, " ") + `"/>`
	}
	var b strings.Builder
	fmt.Fprintf(&b, `<svg class="sr-courbe" viewBox="0 0 %.0f %.0f" role="img" aria-label="%s">`, L, H, template.HTMLEscapeString(q.T("Débit de la dernière heure")))
	if seuil > 0 {
		fmt.Fprintf(&b, `<line class="seuil" x1="0" x2="%.0f" y1="%.1f" y2="%.1f"/>`, L, y(seuil), y(seuil))
	}
	b.WriteString(trait(th, vh, "haut"))
	b.WriteString(trait(tb, vb, "bas"))
	b.WriteString(`</svg>`)
	return template.HTML(b.String()) // #nosec G203 -- nombres et classes fixes ; texte échappé
}
