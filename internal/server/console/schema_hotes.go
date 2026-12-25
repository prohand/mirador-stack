// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"net/netip"
	"sort"
	"strings"

	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/ipam"
)

// Vue physique : VM et conteneurs rangés sous leur hôte, ports partagés,
// machines en accès Internet direct (retour du 13/12, SPEC § 217).
//
// Un switch (UniFi surtout) voit les VM d'un hôte Proxmox sur le port de
// cet hôte : chaque VM était dessinée sur ce port, avec le débit du port
// entier (celui de l'hôte). Maintenant :
//   - un invité connu (vue Hébergement : Proxmox, libvirt, Hyper-V…) est
//     rangé sous son hôte ; son débit est celui de sa propre carte (agent),
//     sinon aucun ;
//   - sur un port qui porte plusieurs appareils, le débit du port n'est
//     donné qu'une fois : à l'hôte (les adresses de VM passent dessous), ou
//     à un switch non géré déduit (plusieurs appareils physiques).

// genreHote : machine qui porte des VM ou des conteneurs. Elle forme
// l'arbre (ses invités sont dessinés dessous).
const genreHote = "hote"

// invitesPhys : qui tourne sur quel hôte.
type invitesPhys struct {
	hoteDe  map[string]string // machine du parc invitée → machine hôte
	hoteNom map[string]string // nom d'un invité sans agent (cleNom) → hôte
	hoteMac map[string]string // adresse MAC d'un invité sans agent → hôte (SPEC § 241)
}

// lireInvitesPhys : invités de la vue Hébergement (mêmes requêtes, gardées
// 20 s dans le cache), reliés aux machines du parc par l'adresse MAC de
// leurs cartes (sûr, SPEC § 241), sinon par le nom.
func (c *Console) lireInvitesPhys(ctx context.Context, q *req, p *physique) invitesPhys {
	iv := invitesPhys{hoteDe: map[string]string{}, hoteNom: map[string]string{}, hoteMac: map[string]string{}}
	invs := c.lireInvites(ctx, q)
	parMac := machinesParMac(invs, p.macParc)
	enMarche := map[string]bool{} // machine dont l'invité choisi est en marche
	doublons := map[string]bool{}
	macsDoubles := map[string]bool{}
	parMacDeja := map[string]bool{} // l'adresse MAC passe avant le nom
	for _, nom := range parMac {
		parMacDeja[nom] = true
	}
	for _, inv := range invs {
		if _, ok := p.machines[inv.hote]; !ok {
			continue
		}
		// Par l'adresse MAC : la machine qui tourne dedans, même nommée
		// autrement dans l'hyperviseur.
		if nom := parMac[inv]; nom != "" {
			if iv.hoteDe[nom] == "" || !enMarche[nom] && inv.enMarche {
				iv.hoteDe[nom], enMarche[nom] = inv.hote, inv.enMarche
			}
			continue
		}
		// Adresses d'un invité sans agent : l'appareil vu par le switch
		// (table des MAC, UniFi) passera sous l'hôte.
		for _, m := range inv.macs {
			if h, deja := iv.hoteMac[m]; deja && h != inv.hote {
				macsDoubles[m] = true
			}
			iv.hoteMac[m] = inv.hote
		}
		k := cleNom(inv.nom)
		if k == "" {
			continue
		}
		if nom := p.parNom.trouver(inv.nom); nom != "" {
			// Deux invités de ce nom : la machine tourne dans celui qui est
			// en marche (comme dans la vue Hébergement).
			if nom != inv.hote && !parMacDeja[nom] && (iv.hoteDe[nom] == "" || !enMarche[nom] && inv.enMarche) {
				iv.hoteDe[nom], enMarche[nom] = inv.hote, inv.enMarche
			}
			continue
		}
		if h, deja := iv.hoteNom[k]; deja && h != inv.hote {
			doublons[k] = true // même nom sur deux hôtes : on ne devine pas
		}
		iv.hoteNom[k] = inv.hote
	}
	for k := range doublons {
		delete(iv.hoteNom, k)
	}
	for m := range macsDoubles {
		delete(iv.hoteMac, m)
	}
	return iv
}

// hote : hôte d'un appareil ("" : pas un invité connu).
func (iv invitesPhys) hote(a *appareilPhys) string {
	if a.machine != "" {
		return iv.hoteDe[a.machine]
	}
	if h := iv.hoteMac[a.mac]; h != "" && a.mac != "" {
		return h
	}
	return iv.hoteNom[cleNom(a.nom)]
}

// lienEntre : le lien entre a et b (nil : aucun).
func (p *physique) lienEntre(a, b *appareilPhys) *lienPhys {
	for _, l := range p.liens {
		if (l.a == a && l.b == b) || (l.a == b && l.b == a) {
			return l
		}
	}
	return nil
}

// autreBout : l'autre appareil du lien.
func (l *lienPhys) autreBout(x *appareilPhys) *appareilPhys {
	if l.a == x {
		return l.b
	}
	return l.a
}

// retirer : enlève un lien du modèle.
func (p *physique) retirer(l *lienPhys) {
	for i, x := range p.liens {
		if x == l {
			p.liens = append(p.liens[:i], p.liens[i+1:]...)
			return
		}
	}
}

// devenirHote : l'appareil porte des invités (un équipement d'infrastructure
// qui en porte garde son genre).
func devenirHote(h *appareilPhys) {
	if !infra(h.genre) {
		h.genre = genreHote
	}
}

// rangerInvites : chaque invité connu passe sous son hôte. Le lien vers
// le switch où il était vu (port de l'hôte) est rendu à l'hôte s'il n'en a
// pas, sinon retiré : le port et son débit sont ceux de l'hôte.
func (p *physique) rangerInvites(iv invitesPhys) {
	if len(iv.hoteDe) == 0 && len(iv.hoteNom) == 0 && len(iv.hoteMac) == 0 {
		return
	}
	// Ordre stable : appareils dans l'ordre où ils ont été vus.
	for _, a := range append([]*appareilPhys(nil), p.appareils...) {
		nomH := iv.hote(a)
		if nomH == "" || nomH == a.machine {
			continue
		}
		h := p.appareilMachine(nomH)
		if h == a {
			continue
		}
		for _, l := range append([]*lienPhys(nil), p.liens...) {
			if l.a != a && l.b != a {
				continue
			}
			sw := l.autreBout(a)
			if sw == h || !(sw.gere || infra(sw.genre)) || sw.genre == genreHote {
				continue // l'hôte lui-même, ou ce qui est branché sur l'invité
			}
			if p.lienEntre(h, sw) == nil {
				// L'hôte n'était vu qu'à travers ses invités : il prend le port.
				if l.a == a {
					l.a = h
				} else {
					l.b = h
				}
				continue
			}
			p.retirer(l)
		}
		devenirHote(h)
		if a.genre == genreInconnu {
			a.genre = genreServeur // VM connue de l'hôte : pas un appareil inconnu
		}
		p.relier(h, "", a, "", 0, "hote", false, false)
	}
	p.placerInvitesSeuls(iv)
}

// marquerPareFeux : les machines qui envoient les mesures d'un pare-feu
// (pf_entries : OPNsense ou pfSense par Telegraf, SPEC § 23.10) sont des
// routeurs : la passerelle, en haut de l'arbre avec Internet au-dessus.
// Sans branchement connu, la passerelle est dessinée seule (Internet →
// elle) et son volet dit comment la relier. Une passerelle qui est une VM
// reste sous son hôte (c'est là qu'elle tourne).
func (c *Console) marquerPareFeux(ctx context.Context, q *req, p *physique, iv invitesPhys) {
	c.lireEchantillons(ctx, q.t, `count by (instance) (last_over_time(pf_entries[15m]))`, func(e map[string]string, _ float64) {
		nom := e["instance"]
		if _, ok := p.machines[nom]; !ok || iv.hoteDe[nom] != "" {
			return
		}
		a := p.appareilMachine(nom)
		if a.genre == genreServeur || a.genre == genreInconnu || a.genre == genreHote {
			a.genre = genreRouteur
		}
	})
}

// placerInvitesSeuls : invités du parc qu'aucun switch ne voit (LXC sur
// un pont, VM dont la MAC n'est pas relevée), sous leur hôte quand celui-ci
// est sur le schéma. Sinon ils restent en « Branchement inconnu ».
func (p *physique) placerInvitesSeuls(iv invitesPhys) {
	noms := make([]string, 0, len(iv.hoteDe))
	for n := range iv.hoteDe {
		noms = append(noms, n)
	}
	sort.Strings(noms)
	for _, n := range noms {
		h := p.parCle["m:"+iv.hoteDe[n]]
		if h == nil || p.parCle["m:"+n] != nil {
			continue // hôte absent du schéma, ou invité déjà placé
		}
		a := p.appareilMachine(n)
		devenirHote(h)
		p.relier(h, "", a, "", 0, "hote", false, false)
	}
}

// partagerPorts : un port de switch qui porte plusieurs appareils (UniFi
// donne à chaque client le port où il est appris). Le débit du port ne
// peut pas être donné à chacun :
//   - un hôte (VM rangées dessous, ou seule machine du parc physique du
//     port) prend le port ; les adresses de VM passent sous lui ;
//   - un téléphone IP et le poste branché sur sa prise : le poste passe sous
//     le téléphone ;
//   - un seul équipement d'infrastructure (routeur, switch, borne) sur le
//     port : il le prend, les autres adresses passent sous lui ;
//   - sinon un nœud déduit porte le port : switch non géré (appareils
//     physiques), ou hôte de VM sans agent (seulement des adresses de VM).
func (p *physique) partagerPorts(q *req) {
	type cote struct {
		sw  *appareilPhys
		cle string
	}
	par := map[cote][]*lienPhys{}
	var ordre []cote
	for _, l := range p.liens {
		for _, c := range []cote{{l.a, l.cptA}, {l.b, l.cptB}} {
			if c.cle == "" {
				continue
			}
			if par[c] == nil {
				ordre = append(ordre, c)
			}
			par[c] = append(par[c], l)
		}
	}
	sort.SliceStable(ordre, func(i, j int) bool { return ordre[i].cle < ordre[j].cle })
	for _, c := range ordre {
		ls := par[c]
		if len(ls) < 2 {
			continue
		}
		var hotes, physiques, virtuels []*appareilPhys
		for _, l := range ls {
			a := l.autreBout(c.sw)
			switch {
			case a.genre == genreHote:
				hotes = append(hotes, a)
			case infra(a.genre):
				physiques = append(physiques, a)
			case macVirtuelle(a.mac) && a.machine == "":
				virtuels = append(virtuels, a)
			default:
				physiques = append(physiques, a)
			}
		}
		// L'hôte du port : celui qui a déjà des invités, sinon la seule
		// machine du parc parmi les appareils physiques.
		var h *appareilPhys
		switch {
		case len(hotes) == 1:
			h = hotes[0]
		case len(hotes) == 0 && len(physiques) == 1 && physiques[0].machine != "" && physiques[0].genre != genreTelephone && len(virtuels) > 0:
			h = physiques[0]
			physiques = nil
		}
		if h != nil {
			for _, v := range virtuels {
				if l := p.lienEntre(c.sw, v); l != nil {
					p.retirer(l)
				}
				p.relier(h, "", v, "", 0, ls[0].source, true, false)
			}
			devenirHote(h)
			virtuels = nil
			if len(physiques) == 0 {
				continue // un seul appareil reste sur le port : l'hôte
			}
			physiques = append(physiques, h)
			if r := relaisTelephone(physiques); r != nil {
				p.passerSous(c.sw, r, physiques, ls[0].source)
				continue
			}
		} else {
			physiques = append(physiques, hotes...)
			// Le port mène à un équipement d'infrastructure (routeur,
			// switch ou borne géré, voisin LLDP) : les autres adresses vues
			// sur ce port sont derrière lui (ou sont à lui : adresse CARP,
			// autre interface). Pas de switch non géré inventé (retour du
			// 13/12 : le switch UniFi apparaissait sous un « Switch non
			// géré », sous fw, à cause d'une adresse de plus sur son LAG).
			r := relaisUnique(physiques)
			if r == nil { // téléphone IP et le poste branché sur sa prise
				r = relaisTelephone(physiques)
			}
			if r != nil {
				p.passerSous(c.sw, r, append(physiques, virtuels...), ls[0].source)
				continue
			}
		}
		// Plusieurs appareils restent sur le port : un nœud déduit le porte.
		nom, genre := q.T("Switch non géré"), genreNonGere
		if len(physiques) == 0 {
			nom, genre = q.T("Hôte de VM (déduit)"), genreHote
		}
		port, _ := ls[0].portDe(c.sw)
		ng := p.ajouter("ng:"+strings.ReplaceAll(c.cle, "\x00", "/"), nom, genre)
		ng.source = ls[0].source
		if genre == genreNonGere {
			p.nonGeres++
		}
		l0 := p.relier(c.sw, port, ng, "", ls[0].vitesse, ls[0].source, true, false)
		l0.noterCompteur(c.sw, c.cle)
		for _, a := range append(physiques, virtuels...) {
			if l := p.lienEntre(c.sw, a); l != nil {
				p.retirer(l)
			}
			p.relier(ng, "", a, "", 0, ls[0].source, true, false)
		}
	}
}

// passerSous : les appareils vus sur le port de sw qui mène à r passent sous
// r (déduit).
func (p *physique) passerSous(sw, r *appareilPhys, as []*appareilPhys, source string) {
	for _, a := range as {
		if a == r {
			continue
		}
		if l := p.lienEntre(sw, a); l != nil {
			p.retirer(l)
		}
		p.relier(r, "", a, "", 0, source, true, false)
	}
}

// relaisTelephone : le téléphone IP d'un port où il n'y a que lui et au plus
// un autre appareil physique (le poste branché sur sa prise) ; nil sinon.
func relaisTelephone(as []*appareilPhys) *appareilPhys {
	if len(as) > 2 {
		return nil
	}
	var r *appareilPhys
	for _, a := range as {
		if a.genre != genreTelephone {
			continue
		}
		if r != nil {
			return nil
		}
		r = a
	}
	return r
}

// relaisUnique : le seul équipement d'infrastructure de la liste (routeur,
// switch, borne ; pas un hôte de VM ni un switch déjà déduit), nil s'il n'y
// en a aucun ou plusieurs (plusieurs : un vrai switch non géré entre eux).
func relaisUnique(as []*appareilPhys) *appareilPhys {
	var r *appareilPhys
	for _, a := range as {
		if !infra(a.genre) || a.genre == genreHote || a.genre == genreNonGere {
			continue
		}
		if r != nil {
			return nil
		}
		r = a
	}
	return r
}

// directes : machines sans branchement connu dont la route par défaut
// passe par une adresse IPv4 publique (VPS, machine chez un hébergeur,
// routeur sans relevé de switch) : accès Internet direct, pas un oubli.
func (c *Console) directes(ctx context.Context, q *req, sansLien []flotte.InfoMachine) (restent, directes []flotte.InfoMachine) {
	if len(sansLien) == 0 {
		return nil, nil
	}
	publique := map[string]bool{}
	c.lireEchantillons(ctx, q.t, `max by (instance, adresse) (last_over_time(mirador_adresse_info{principale="1"}[15m]))`, func(e map[string]string, _ float64) {
		if ip, err := netip.ParseAddr(e["adresse"]); err == nil && ip.Unmap().Is4() && !ipam.Privee(ip.Unmap()) && ip.IsGlobalUnicast() {
			publique[e["instance"]] = true
		}
	})
	for _, m := range sansLien {
		if publique[m.Nom] {
			directes = append(directes, m)
		} else {
			restent = append(restent, m)
		}
	}
	return restent, directes
}
