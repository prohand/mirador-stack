// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"time"

	"mirador-stack/internal/server/geoip"
)

// Plages de la liste de blocage (SPEC § 325) : plusieurs adresses insistantes
// du même réseau, un /24 (IPv4) ou un /64 (IPv6). Toujours à confirmer : une
// plage bloque aussi des voisins qui n'ont rien fait.
const (
	minAdressesPlage = 3 // adresses insistantes du même réseau pour le proposer
	maxPlagesVues    = 20
	maxPlages        = 100
	// maxLignesBlocage : lignes d'une lecture sans « plages=1 » (scripts déjà
	// installés : 5 000 au plus, sinon ils refusent toute la liste).
	maxLignesBlocage = 4900
)

// plageProposee : un réseau à confirmer.
type plageProposee struct {
	Plage    string
	Nb, N    int      // adresses insistantes, blocages en tout
	SSH      int      // connexions SSH ratées en tout
	Mail     int      // mots de passe de messagerie refusés en tout
	Boite    string   // ouverte avec succès depuis ce réseau (SPEC § 485)
	Exemples []string // 4 adresses au plus
	Machine  string   // une machine dit avoir une adresse dedans
	// Pour l'affichage seulement : pays (code), hébergeur, blocages passés.
	Pays   string
	Reseau geoip.Reseau
	Deja   int
	Part   int // barre : part de la plus bloquée, 1 à 100 (SPEC § 455)
}

// plageDe : le réseau d'une adresse (/24 ou /64).
func plageDe(a netip.Addr) netip.Prefix {
	bits := 24
	if a.Is6() {
		bits = 64
	}
	p, _ := a.Prefix(bits)
	return p
}

// lirePlage : un /24 IPv4 ou un /64 IPv6 public, écrit normalement.
func lirePlage(texte string) (netip.Prefix, error) {
	p, err := netip.ParsePrefix(strings.TrimSpace(texte))
	if err != nil || p.Addr().Is4In6() || p != plageDe(p.Addr()) || !p.Addr().IsGlobalUnicast() {
		return netip.Prefix{}, errors.New("plage attendue : un /24 en IPv4 ou un /64 en IPv6")
	}
	return p, nil
}

// plagesValables : plages confirmées encore valables et sans adresse
// protégée. Une seule adresse protégée dedans : la plage n'est plus publiée.
func plagesValables(r ReglageBlocage, garde *gardeBlocage, t time.Time) (out []netip.Prefix, ecartees int) {
	for _, x := range r.Plages {
		p, err := lirePlage(x.IP)
		if err != nil || x.Jusqu <= t.Unix() || slices.Contains(out, p) {
			continue
		}
		if garde.touche(p) {
			ecartees++
			continue
		}
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b netip.Prefix) int { return a.Addr().Compare(b.Addr()) })
	return out, ecartees
}

// comptePlages : adresses insistantes par réseau.
type comptePlages map[netip.Prefix]*plageProposee

func (c comptePlages) noter(a netip.Addr, x adresseProposee) {
	p := plageDe(a)
	v := c[p]
	if v == nil {
		v = &plageProposee{Plage: p.String()}
		c[p] = v
	}
	v.Nb++
	v.N += x.N
	v.SSH += x.SSH
	v.Mail += x.Mail
	v.Boite = cmp.Or(v.Boite, x.Boite) // même réseau : même réponse pour toutes
	if len(v.Exemples) < 4 {
		v.Exemples = append(v.Exemples, a.String())
	}
}

// proposees : réseaux avec assez d'adresses, sans adresse protégée, les plus
// bloqués d'abord.
func (c comptePlages) proposees(garde *gardeBlocage) []plageProposee {
	var out []plageProposee
	for p, v := range c {
		if v.Nb < minAdressesPlage || garde.touche(p) {
			continue
		}
		var noms []string
		for a, nom := range garde.annoncees {
			if p.Contains(a) && !slices.Contains(noms, nom) {
				noms = append(noms, nom)
			}
		}
		slices.Sort(noms)
		v.Machine = strings.Join(noms, ", ")
		out = append(out, *v)
	}
	slices.SortFunc(out, func(a, b plageProposee) int {
		return cmp.Or(cmp.Compare(b.N+b.SSH+b.Mail, a.N+a.SSH+a.Mail), cmp.Compare(a.Plage, b.Plage))
	})
	return out[:min(len(out), maxPlagesVues)]
}

// verifierPlage : plage à confirmer, sans adresse protégée ni celle de
// l'administrateur qui clique.
func verifierPlage(q *req, garde *gardeBlocage, texte string) (netip.Prefix, error) {
	p, err := lirePlage(texte)
	if err != nil {
		return p, err
	}
	if q.ip.IsValid() && p.Contains(q.ip.Unmap()) {
		return p, errors.New("votre adresse est dans cette plage : jamais bloquée")
	}
	if slices.ContainsFunc(garde.mirador, p.Contains) {
		return p, errors.New("l'adresse de Mirador est dans cette plage : bloquée, vos machines ne le joindraient plus")
	}
	if garde.touche(p) {
		return p, errors.New("une adresse protégée est dans cette plage : jamais bloquée")
	}
	return p, nil
}

// confirmerBlocage : adresses et plages cochées. Une seule refusée : rien
// n'est enregistré.
func (c *Console) confirmerBlocage(ctx context.Context, q *req, r ReglageBlocage, ips, plages []string, duree string) error {
	if n := len(ips) + len(plages); n == 0 || n > maxProposees+maxPlagesVues {
		return errors.New("cocher les adresses à confirmer (100 au plus)")
	}
	garde, err := c.jamaisBloquees(ctx, r, q.t)
	if err != nil {
		return err
	}
	if err := c.refuserUtilisateurs(q, slices.Concat(ips, plages)); err != nil {
		return err
	}
	for _, ip := range ips {
		a, err := verifierAjout(q, garde, ip)
		if err != nil {
			return fmt.Errorf("%.45s : %w", ip, err)
		}
		if err := r.bloquer(&r.Ajouts, a.String(), q.qui(), duree, q.t, maxAjoutsBlocage); err != nil {
			return err
		}
	}
	for _, x := range plages {
		p, err := verifierPlage(q, garde, x)
		if err != nil {
			return fmt.Errorf("%.45s : %w", x, err)
		}
		if err := r.bloquer(&r.Plages, p.String(), q.qui(), duree, q.t, maxPlages); err != nil {
			return err
		}
	}
	return c.ecrireBlocage(ctx, r, q.qui(), "blocage_ajout", q.ip.String(), q.t)
}

// lignesBlocage : la liste publiée. Avec plages (« ?plages=1 », demandé par le
// script des VPS) : les réseaux sont écrits tels quels. Sans : un script plus
// ancien refuserait toute la liste, un /24 est donc écrit adresse par adresse,
// tant qu'il reste de la place, et un /64 est laissé de côté.
func lignesBlocage(l listeCalculee, plages bool) string {
	var b strings.Builder
	n := len(l.Publiees)
	for _, p := range l.Plages {
		if plages {
			b.WriteString(p.String() + "\n")
			continue
		}
		if !p.Addr().Is4() || n+256 > maxLignesBlocage {
			continue
		}
		n += 256
		for a := p.Addr(); p.Contains(a); a = a.Next() {
			b.WriteString(a.String() + "\n")
		}
	}
	for _, a := range l.Publiees {
		b.WriteString(a + "\n")
	}
	return b.String()
}
