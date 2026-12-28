// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"cmp"
	"context"
	"errors"
	"math"
	"slices"
	"strings"
	"time"

	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/ipam"
)

// Page IPAM : serveurs DHCP qui répondent sur le réseau, et place dans les
// plages (SPEC § 409).
//
// Coût : trois requêtes instantanées à l'ouverture de la page.

type vueDHCP struct {
	Serveurs   []serveurDHCP
	Recherches []rechercheDHCP
	NbInconnus int
}

type serveurDHCP struct {
	Collecteur, Serveur, Interface, Passerelle, DNS string
	Etat                                            string // « inconnu », « confirme », « leazone »
}

// rechercheDHCP : ce que dit un collecteur qui cherche.
type rechercheDHCP struct {
	Collecteur string
	Le         time.Time
	Vus        int
	Echecs     []string // « eth0 : port 68 déjà pris »
}

var motifsDHCP = map[string]string{
	"port":  "le port 68 est tenu par un autre programme",
	"droit": "refusé par le système",
	"autre": "demande pas envoyée",
}

// dhcpDe : nil si aucun collecteur ne cherche (option --dhcp pas posée), ou
// si la lecture a raté (notée dans le suivi : la page le dit, SPEC § 468).
func (c *Console) dhcpDe(ctx context.Context, q *req) *vueDHCP {
	if c.lecteur == nil {
		return nil
	}
	ech, err := c.instant(ctx, `{__name__=~"mirador_dhcp_(serveur_vu|recherche_.+)"} or max by (__name__, collecteur, serveur) (last_over_time(mirador_dhcp_serveur_leazone[2h]))`, q.t)
	if err != nil {
		return nil
	}
	type cle struct{ collecteur, serveur string }
	leazone := map[cle]bool{}
	recherches := map[string]*rechercheDHCP{}
	lire := func(col string) *rechercheDHCP {
		if recherches[col] == nil {
			recherches[col] = &rechercheDHCP{Collecteur: col}
		}
		return recherches[col]
	}
	v := &vueDHCP{}
	for _, e := range ech {
		et := e.Etiquettes
		col := et.Get("collecteur")
		switch et.Get("__name__") {
		case "mirador_dhcp_serveur_vu":
			v.Serveurs = append(v.Serveurs, serveurDHCP{Collecteur: col, Serveur: et.Get("serveur"), Interface: et.Get("interface"),
				Passerelle: et.Get("passerelle"), DNS: et.Get("dns"), Etat: "inconnu"})
			lire(col).Vus++
		case "mirador_dhcp_recherche_timestamp_seconds":
			lire(col).Le = time.Unix(int64(e.Valeur), 0)
		case "mirador_dhcp_recherche_echec":
			r := lire(col)
			r.Echecs = append(r.Echecs, et.Get("interface")+q.T(" : ")+q.T(motifsDHCP[et.Get("motif")]))
		default: // série de Leazone
			leazone[cle{col, et.Get("serveur")}] = true
		}
	}
	if len(recherches) == 0 {
		return nil
	}
	connus, err := ipam.LireDHCPConnus(ctx, c.db)
	if err != nil { // sinon un serveur confirmé passerait pour inconnu
		c.lectureRatee(ctx, "serveurs DHCP confirmés", err)
		return nil
	}
	for i := range v.Serveurs {
		s := &v.Serveurs[i]
		switch {
		case slices.ContainsFunc(connus, func(x ipam.DHCPConnu) bool { return x.Collecteur == s.Collecteur && x.Serveur == s.Serveur }):
			s.Etat = "confirme"
		case leazone[cle{s.Collecteur, s.Serveur}]:
			s.Etat = "leazone"
		default:
			v.NbInconnus++
		}
	}
	// Inconnus d'abord.
	slices.SortFunc(v.Serveurs, func(a, b serveurDHCP) int {
		if (a.Etat == "inconnu") != (b.Etat == "inconnu") {
			if a.Etat == "inconnu" {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Collecteur+" "+a.Interface+" "+a.Serveur, b.Collecteur+" "+b.Interface+" "+b.Serveur)
	})
	for _, r := range recherches {
		slices.Sort(r.Echecs)
		v.Recherches = append(v.Recherches, *r)
	}
	slices.SortFunc(v.Recherches, func(a, b rechercheDHCP) int { return strings.Compare(a.Collecteur, b.Collecteur) })
	return v
}

// placeDHCP : remplissage d'une plage.
type placeDHCP struct {
	Prises, Total, Pct int
	Classe             string // « attention », « erreur », vide
}

// seuilDHCP : même seuil que la règle DhcpPlagePresquePleine.
const seuilDHCP = 90

// placesDHCP : réseau → place dans sa plage DHCP (Leazone). Deux sites peuvent
// avoir le même réseau : chaque plage est calculée à part, la plus remplie est
// montrée (SPEC § 468).
func (c *Console) placesDHCP(ctx context.Context, t time.Time) map[string]placeDHCP {
	out := map[string]placeDHCP{}
	if c.lecteur == nil {
		return out
	}
	ech, err := c.instant(ctx, `max by (__name__, instance, reseau, nom) (last_over_time({__name__=~"mirador_dhcp_etendue_(adresses|prises)"}[35m]))`, t)
	if err != nil {
		return out
	}
	type cle struct{ instance, reseau, nom string }
	plages := map[cle]placeDHCP{}
	for _, e := range ech {
		if math.IsNaN(e.Valeur) || e.Valeur < 0 || e.Valeur > 1<<32 {
			continue
		}
		k := cle{e.Etiquettes.Get("instance"), e.Etiquettes.Get("reseau"), e.Etiquettes.Get("nom")}
		p := plages[k]
		if e.Etiquettes.Get("__name__") == "mirador_dhcp_etendue_adresses" {
			p.Total = int(e.Valeur)
		} else {
			p.Prises = int(e.Valeur)
		}
		plages[k] = p
	}
	for k, p := range plages {
		if p.Total <= 0 {
			continue
		}
		p.Pct = min(100*p.Prises/p.Total, 100)
		switch {
		case p.Prises >= p.Total:
			p.Classe = "erreur"
		case 100*p.Prises > seuilDHCP*p.Total:
			p.Classe = "attention"
		}
		// La plus remplie ; à égalité la plus grande (ordre de la table sans effet).
		vu, deja := out[k.reseau]
		if !deja || cmp.Or(cmp.Compare(int64(p.Prises)*int64(vu.Total), int64(vu.Prises)*int64(p.Total)), cmp.Compare(p.Total, vu.Total)) > 0 {
			out[k.reseau] = p
		}
	}
	return out
}

// signauxDHCP : lignes de « À regarder ».
func signauxDHCP(q *req, v *vueDHCP, reseaux []ligneReseauIpam) (out []signalIpam) {
	if v != nil {
		for _, s := range v.Serveurs {
			if s.Etat == "inconnu" {
				out = append(out, signalIpam{Classe: "erreur", Etiquette: "DHCP inconnu", Lien: "#dhcp",
					Texte: q.Tf("%s distribue des adresses, vu par %s", s.Serveur, s.Collecteur)})
			}
		}
	}
	for _, r := range reseaux {
		if r.Place.Classe != "" {
			out = append(out, signalIpam{Classe: r.Place.Classe, Etiquette: "plage DHCP", Lien: r.Lien,
				Texte: q.Tf("%s : %d adresses prises sur %d", premierTexte(r.Nom, r.Prefixe), r.Place.Prises, r.Place.Total)})
		}
	}
	return out
}

// postIpamDHCP : « C'est le mien » (action=connu) ou « Ne plus confirmer ».
func (c *Console) postIpamDHCP(q *req) {
	f := champs{q}
	ctx := q.r.Context()
	const retour = "/ipam#dhcp"
	x := ipam.DHCPConnu{Collecteur: f.texte("collecteur"), Serveur: f.texte("serveur"), Qui: q.qui(), Le: q.t.Unix()}
	connu := f.texte("action") == "connu"
	if ms, err := c.machines(ctx); err != nil || !slices.ContainsFunc(ms, func(m flotte.InfoMachine) bool { return m.Nom == x.Collecteur && m.Type == "collecteur" }) {
		c.retour(q, retour, errors.Join(err, errors.New("collecteur inconnu")), "")
		return
	}
	avant, err := ipam.LireDHCPConnus(ctx, c.db)
	if err != nil {
		c.retour(q, retour, err, "")
		return
	}
	apres, change, err := ipam.ChangerDHCPConnu(avant, x, connu)
	if err != nil || !change {
		c.retour(q, retour, err, "rien à changer")
		return
	}
	action, fait := "ipam_dhcp_connu", "serveur DHCP confirmé"
	if !connu {
		action, fait = "ipam_dhcp_oublie", "serveur DHCP plus confirmé"
	}
	tx, err := c.db.BeginTx(ctx, nil)
	if err == nil {
		err = errors.Join(ipam.EcrireDHCPConnus(ctx, tx, apres, q.qui(), q.t),
			Auditer(ctx, tx, q.qui(), action, x.Collecteur+" "+x.Serveur, "", "", q.ip.String(), q.t))
		if err == nil {
			err = tx.Commit()
		} else {
			_ = tx.Rollback()
		}
	}
	c.retour(q, retour, err, fait)
}
