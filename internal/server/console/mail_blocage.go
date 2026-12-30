// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"time"

	"mirador-stack/internal/server/auth"
	"mirador-stack/internal/server/messagerie"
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
	Pays         map[string]string // code du pays, s'il est connu
}

func (r ReglageBlocage) prete() bool { return r.Actif && r.Jeton != "" }

// utilisateursMail : sur tous les serveurs de messagerie. sur : celui de la
// page a assez de recul et ses connexions sont lisibles.
func (c *Console) utilisateursMail(ctx context.Context, d *donneesMail, ips []string, t time.Time) (map[string]string, bool, error) {
	out, surs, err := c.utilisateursReseaux(ctx, ips, t)
	return out, surs[d.R.ID] && !d.E.SansConnexions, err
}

// utilisateursReseaux : adresses (ou /24, /64) d'où une boîte a été ouverte
// avec succès, ou d'où quelqu'un se sert de mirador (SPEC § 486). surs :
// serveurs de messagerie suivis depuis assez longtemps.
func (c *Console) utilisateursReseaux(ctx context.Context, ips []string, t time.Time) (out map[string]string, surs map[string]bool, err error) {
	out, surs = map[string]string{}, map[string]bool{}
	if len(ips) == 0 {
		return out, surs, nil
	}
	comptes, err := c.reseauxMirador(ctx)
	if err != nil {
		return nil, nil, err
	}
	for _, ip := range ips {
		if nom := comptes[messagerie.Reseau(ip)]; nom != "" {
			out[ip] = nom
		}
	}
	if c.opt.Messagerie == nil {
		return out, surs, nil
	}
	for _, s := range c.opt.Messagerie.Liste() {
		m, ok, err := s.Utilisateurs(ctx, ips, t)
		if err != nil {
			return nil, nil, err
		}
		surs[s.ID] = ok
		maps.Copy(out, m)
	}
	return out, surs, nil
}

// reseauxMirador : réseau → « lea (mirador) ». Sessions ouvertes et appareils
// restés connectés ; une session fermée n'est plus connue.
func (c *Console) reseauxMirador(ctx context.Context) (map[string]string, error) {
	out := map[string]string{}
	noter := func(adresse, nom string) {
		if a, err := netip.ParseAddr(adresse); err == nil && nom != "" {
			out[messagerie.Reseau(a.WithZone("").String())] = nom + " (Mirador)"
		}
	}
	appareils, err := auth.ListerConfiance(ctx, c.db)
	for _, a := range appareils {
		noter(a.Adresse, a.Nom)
	}
	for _, s := range c.sessions.Lister() {
		noter(s.Adresse, s.Nom)
	}
	return out, err
}

func (c *Console) reseauxUtilisateurs(ctx context.Context, ips []string) (map[string]string, error) {
	m, _, err := c.utilisateursReseaux(ctx, ips, c.maintenant())
	return m, err
}

// refuserUtilisateurs : pour toute la liste de blocage (SPEC § 485). La case
// « même le réseau d'un utilisateur » passe outre : un voleur peut être chez le
// même opérateur qu'une personne de chez vous.
func (c *Console) refuserUtilisateurs(q *req, ips []string) error {
	if q.r.PostFormValue("utilisateur") == "1" {
		return nil
	}
	m, err := c.reseauxUtilisateurs(q.r.Context(), ips)
	if err != nil {
		return err
	}
	for _, ip := range ips {
		if compte := m[ip]; compte != "" {
			return fmt.Errorf("%.45s : %s se connecte depuis ce réseau, rien n'est bloqué. Pour le faire quand même : « Bloquer même le réseau d'un utilisateur », sur la page de l'adresse ou dans la liste de blocage", ip, compte)
		}
	}
	return nil
}

// insistantsMail : mots de passe de messagerie refusés, par adresse.
func (c *Console) insistantsMail(ctx context.Context, debut time.Time, min int) (map[string]int, error) {
	out := map[string]int{}
	if c.opt.Messagerie == nil || min == 0 {
		return out, nil
	}
	for _, s := range c.opt.Messagerie.Liste() {
		m, err := s.Insistants(ctx, debut, min, maxBlocage)
		if err != nil {
			return nil, err
		}
		for ip, n := range m {
			out[ip] += n
		}
	}
	return out, nil
}

func (c *Console) listeMail(q *req, d *donneesMail, ips []string) (err error) {
	ctx, l := q.r.Context(), &d.L
	l.Pays = map[string]string{}
	for _, ip := range ips {
		l.Pays[ip] = paysDeTexte(c, ip)
	}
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
		l.bloquees[x] = liste.bloque(x)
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
		return errors.New("pas encore une semaine de connexions réussies vues : Mirador ne peut pas dire si c'est un de vos utilisateurs")
	}
	for _, ip := range cibles {
		if compte := connues[ip]; compte != "" {
			return fmt.Errorf("%s : %s s'est déjà connecté depuis ce réseau, rien n'est bloqué dans Mirador", ip, compte)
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
