// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"time"
)

// « Bloquer dans mirador » depuis la messagerie (SPEC § 484) : l'adresse va
// dans la liste de blocage, lue par les pare-feu et les VPS. Donc partout :
// refusé si un utilisateur s'est déjà connecté depuis ce réseau.

const bloquerMirador = "mirador" // champ « faire »

// listeMail : la liste de blocage, vue de la messagerie.
type listeMail struct {
	Prete        bool // allumée, avec une adresse de lecture
	Sur          bool // assez de connexions réussies vues pour juger
	bloquees     map[string]bool
	Utilisateurs map[string]string // adresse → boîte ouverte de là
}

func (r ReglageBlocage) prete() bool { return r.Actif && r.Jeton != "" }

// utilisateursMail : sur tous les serveurs de messagerie. sur : celui de la
// page a assez de recul et ses connexions sont lisibles.
func (c *Console) utilisateursMail(ctx context.Context, d *donneesMail, ips []string, t time.Time) (map[string]string, bool, error) {
	out, sur := map[string]string{}, false
	for _, s := range c.opt.Messagerie.Liste() {
		m, ok, err := s.Utilisateurs(ctx, ips, t)
		if err != nil {
			return nil, false, err
		}
		if s.ID == d.R.ID {
			sur = ok && !d.E.SansConnexions
		}
		for ip, compte := range m {
			out[ip] = compte
		}
	}
	return out, sur, nil
}

func (c *Console) listeMail(q *req, d *donneesMail, ips []string) (err error) {
	ctx, l := q.r.Context(), &d.L
	if l.Utilisateurs, l.Sur, err = c.utilisateursMail(ctx, d, ips, q.t); err != nil {
		return err
	}
	if l.Prete = c.lireBlocage(ctx).prete(); !l.Prete {
		return nil
	}
	liste, err := c.listeBlocage(ctx, q.t)
	if err != nil { // déjà dans le journal ; la page reste lisible, sans ce bouton
		l.Prete = false
		return nil
	}
	l.bloquees = map[string]bool{}
	for _, x := range ips {
		a, err := netip.ParseAddr(x)
		if err != nil {
			continue
		}
		_, dedans := slices.BinarySearch(liste.Publiees, a.Unmap().String())
		l.bloquees[x] = dedans || slices.ContainsFunc(liste.Plages, func(p netip.Prefix) bool { return p.Contains(a.Unmap()) })
	}
	return nil
}

// DansMirador : déjà dans la liste de blocage.
func (d donneesMail) DansMirador(ip string) bool { return d.L.bloquees[ip] }

// PeutMirador : proposé seulement si l'adresse n'est à personne de connu.
func (d donneesMail) PeutMirador(ip string) bool {
	a, err := netip.ParseAddr(ip)
	return err == nil && a.Unmap().IsGlobalUnicast() && !a.Unmap().IsPrivate() &&
		d.L.Prete && d.L.Sur && !d.L.bloquees[ip] && d.L.Utilisateurs[ip] == "" && d.AVous[ip] == ""
}

// Cochable : l'un ou l'autre des deux blocages est possible.
func (d donneesMail) Cochable(ip string) bool { return d.PeutBloquer(ip) || d.PeutMirador(ip) }

// bloquerPartout : tout ou rien. Vérifié à nouveau ici : la page a pu rester
// ouverte. Les protections de la liste (machines, adresses autorisées, SSH
// connues, « jamais bloquées ») s'ajoutent, dans confirmerBlocage.
func (c *Console) bloquerPartout(q *req, d *donneesMail, cibles []string) error {
	ctx := q.r.Context()
	if len(cibles) == 0 {
		return errors.New("rien de choisi")
	}
	if err := c.pasVousMail(q, cibles); err != nil {
		return err
	}
	connues, sur, err := c.utilisateursMail(ctx, d, cibles, q.t)
	if err != nil {
		return err
	}
	if !sur {
		return errors.New("pas encore une semaine de connexions réussies vues : mirador ne peut pas dire si c'est un de vos utilisateurs")
	}
	for _, ip := range cibles {
		if compte := connues[ip]; compte != "" {
			return fmt.Errorf("%s : %s s'est déjà connecté depuis ce réseau, rien n'est bloqué dans mirador", ip, compte)
		}
	}
	c.verrouBlocage.Lock()
	defer c.verrouBlocage.Unlock()
	r, err := c.lireBlocageSur(ctx)
	if err != nil {
		return err
	}
	if !r.prete() {
		return errors.New("liste de blocage désactivée (Flux bloqués › Liste de blocage)")
	}
	return c.confirmerBlocage(ctx, q, r, cibles, nil, "auto")
}
