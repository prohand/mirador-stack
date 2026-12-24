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
	"sync"
	"time"

	"mirador-stack/internal/server/ingestion"
)

// Onglet « Liste de blocage » (Flux bloqués, SPEC § 323) : où en
// est la mise en place, qui lit la liste, ce qui est publié et protégé.

// lireExclus : « Jamais bloquées », une ou plusieurs adresses par ligne ; ce
// qui suit un « # » est une note. Toutes les lignes fausses sont dites.
func lireExclus(texte string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	var fausses []string
	for i, ligne := range strings.Split(texte, "\n") {
		adresses, _, _ := strings.Cut(ligne, "#")
		p, err := ingestion.LireIPs(adresses)
		if err != nil {
			fausses = append(fausses, fmt.Sprintf("%d (%.60s)", i+1, strings.TrimSpace(adresses)))
			continue
		}
		out = append(out, p...)
	}
	switch n := len(fausses); {
	case n > 5:
		return nil, fmt.Errorf("adresses jamais bloquées, lignes à corriger : %s… (%d en tout)", strings.Join(fausses[:5], ", "), n)
	case n > 0:
		return nil, fmt.Errorf("adresses jamais bloquées, lignes à corriger : %s", strings.Join(fausses, ", "))
	}
	return out, nil
}

// lecteursBlocage : dernière lecture de la liste, par adresse, depuis le
// démarrage du serveur. En mémoire seulement : 50 adresses au plus.
type lecteursBlocage struct {
	mu   sync.Mutex
	tout map[netip.Addr]time.Time
}

const maxLecteursBlocage = 50

func (l *lecteursBlocage) noter(a netip.Addr, t time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.tout == nil {
		l.tout = map[netip.Addr]time.Time{}
	}
	l.tout[a.Unmap()] = t
	if len(l.tout) > maxLecteursBlocage {
		var vieille netip.Addr
		for x, le := range l.tout {
			if !vieille.IsValid() || le.Before(l.tout[vieille]) {
				vieille = x
			}
		}
		delete(l.tout, vieille)
	}
}

// oublier : adresse de lecture changée, les anciens lecteurs ne lisent plus.
func (l *lecteursBlocage) oublier() {
	l.mu.Lock()
	l.tout = nil
	l.mu.Unlock()
}

// lecteurVu : qui lit la liste. Une lecture de plus de 3 h est en retard
// (OPNsense : toutes les heures ; script des VPS : toutes les 15 min).
type lecteurVu struct {
	Nom, IP string
	Le      int64
	Retard  bool
}

const retardLectureBlocage = 3 * time.Hour

func (l *lecteursBlocage) vus(machines []adresseConnue, t time.Time) []lecteurVu {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []lecteurVu
	for a, le := range l.tout {
		v := lecteurVu{IP: a.String(), Le: le.Unix(), Retard: t.Sub(le) > retardLectureBlocage}
		var noms []string
		for _, m := range machines {
			if m.Prefixe.Contains(a) && !slices.Contains(noms, m.Nom) {
				noms = append(noms, m.Nom)
			}
		}
		if len(noms) <= 3 { // beaucoup de machines derrière la même adresse : l'adresse seule
			v.Nom = strings.Join(noms, ", ")
		}
		out = append(out, v)
	}
	slices.SortFunc(out, func(a, b lecteurVu) int { return cmp.Or(cmp.Compare(b.Le, a.Le), cmp.Compare(a.IP, b.IP)) })
	return out
}

// vueBlocage : la carte.
type vueBlocage struct {
	R            ReglageBlocage
	Nb, Ecartees int
	Base         string // début de l'adresse de lecture
	ParAgents    bool   // Base est l'adresse des agents (SPEC § 324)
	Erreur       bool   // liste pas calculable en ce moment
	Etapes       []etapeCert
	Lecteurs     []lecteurVu
	Publiees     []publieeVue
	Proposees    []adresseProposee // à confirmer
	Plages       []plageProposee   // à confirmer (SPEC § 325)
	NbPlages     int               // publiées
	Protegees    []protegeeVue
}

// publieeVue : une adresse publiée. Par vide : publiée sans confirmation.
type publieeVue struct {
	IP, Pays, Par string
	Jusqu         int64
}

// protegeeVue : adresses d'une machine, protégées sans rien régler.
type protegeeVue struct{ Nom, Adresses string }

const maxPublieesVues = 500

func (c *Console) vueBlocageFlux(q *req, d *donneesFlux) {
	ctx := q.r.Context()
	r := c.lireBlocage(ctx)
	v := &vueBlocage{R: r}
	v.Base, v.ParAgents = c.baseBlocage(q)
	d.Blocage = v
	if !r.Actif {
		v.Etapes = etapesBlocage(q, r, nil)
		return
	}
	l, err := c.listeBlocage(ctx, r, q.t)
	v.Erreur = err != nil // détail déjà au journal
	v.Nb, v.Ecartees = len(l.Publiees), l.Ecartees
	for _, x := range l.Proposees {
		x.Pays = paysDeTexte(c, x.IP)
		v.Proposees = append(v.Proposees, x)
	}
	for _, x := range l.PlagesProposees {
		x.Pays = paysDeTexte(c, x.Exemples[0])
		v.Plages = append(v.Plages, x)
	}
	v.NbPlages = len(l.Plages)
	for _, p := range l.Plages {
		i := slices.IndexFunc(r.Plages, func(a AjoutBlocage) bool { return a.IP == p.String() })
		if i >= 0 {
			v.Publiees = append(v.Publiees, publieeVue{IP: p.String(), Pays: paysDeTexte(c, p.Addr().String()), Par: r.Plages[i].Par, Jusqu: r.Plages[i].Jusqu})
		}
	}
	ajouts := map[string]AjoutBlocage{}
	for _, a := range r.Ajouts {
		if ip, err := netip.ParseAddr(a.IP); err == nil && a.Jusqu > q.t.Unix() {
			ajouts[ip.Unmap().String()] = a
		}
	}
	for _, ip := range l.Publiees[:min(len(l.Publiees), maxPublieesVues)] {
		a := ajouts[ip]
		v.Publiees = append(v.Publiees, publieeVue{IP: ip, Pays: paysDeTexte(c, ip), Par: a.Par, Jusqu: a.Jusqu})
	}
	if !q.admin() {
		return // qui lit la liste et les adresses des machines : admins seulement
	}
	machines, err := c.adressesMachines(ctx)
	if err != nil {
		c.journal.Warn("liste de blocage : adresses des machines", "erreur", err)
	}
	v.Lecteurs = c.lecteursBlocage.vus(machines, q.t)
	for _, m := range machines {
		if a := m.Prefixe.Addr(); a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast() {
			continue // LAN : jamais bloqué, inutile de le montrer
		}
		texte := m.Prefixe.String()
		if m.Prefixe.IsSingleIP() {
			texte = m.Prefixe.Addr().String()
		}
		if n := len(v.Protegees); n > 0 && v.Protegees[n-1].Nom == m.Nom {
			if !strings.Contains(v.Protegees[n-1].Adresses+", ", texte+", ") {
				v.Protegees[n-1].Adresses += ", " + texte
			}
			continue
		}
		v.Protegees = append(v.Protegees, protegeeVue{Nom: m.Nom, Adresses: texte})
	}
	v.Etapes = etapesBlocage(q, r, v.Lecteurs)
}

// etapesBlocage : mise en place, montrée tant qu'il reste une étape.
func etapesBlocage(q *req, r ReglageBlocage, lecteurs []lecteurVu) []etapeCert {
	if r.Actif && r.Jeton != "" && len(lecteurs) > 0 {
		return nil
	}
	e := []etapeCert{
		{Titre: "Publier la liste", Etat: "fait"},
		{Titre: "Créer l'adresse de lecture", Etat: "fait"},
		{Titre: "La faire lire par OPNsense ou un VPS", Etat: "avenir"},
	}
	switch {
	case !r.Actif:
		e[0].Etat, e[0].Detail = "encours", "Cocher « Publier la liste » dans les réglages, puis enregistrer."
		e[1].Etat = "avenir"
	case r.Jeton == "":
		e[1].Etat, e[1].Detail = "encours", "Bouton « Créer l'adresse de lecture ». Elle est montrée une seule fois."
	default:
		e[2].Etat, e[2].Detail = "encours", "Aucune lecture depuis le démarrage du serveur. Voir « Comment l'utiliser »."
	}
	return e
}

// protegerBlocage : « C'est à moi » : les adresses cochées passent dans
// « Jamais bloquées », avec le nom de la machine qui les annonce s'il y en a un.
func (c *Console) protegerBlocage(ctx context.Context, q *req, r ReglageBlocage, ips []string) error {
	if len(ips) == 0 || len(ips) > maxProposees+maxPlagesVues {
		return errors.New("cocher les adresses à protéger (100 au plus)")
	}
	garde, err := c.jamaisBloquees(ctx, r, q.t)
	if err != nil {
		return err
	}
	deja, err := lireExclus(r.Exclus)
	if err != nil {
		return err
	}
	lignes := strings.TrimSpace(r.Exclus)
	for _, ip := range ips {
		// Une adresse entière, ou une plage proposée (SPEC § 325).
		p, err := lirePlage(ip)
		if err != nil {
			a, err := netip.ParseAddr(strings.TrimSpace(ip))
			if err != nil || a.Zone() != "" {
				return errors.New("adresse IP entière attendue")
			}
			a = a.Unmap()
			p = netip.PrefixFrom(a, a.BitLen())
		}
		if slices.ContainsFunc(deja, func(d netip.Prefix) bool { return d.Bits() <= p.Bits() && d.Contains(p.Addr()) }) {
			continue
		}
		deja = append(deja, p)
		if !p.IsSingleIP() {
			lignes += "\n" + p.String()
			continue
		}
		lignes += "\n" + p.Addr().String()
		if m := garde.annoncees[p.Addr()]; m != "" {
			lignes += " # " + m
		}
	}
	r.Exclus = strings.TrimSpace(lignes)
	return c.ecrireBlocage(ctx, r, q.qui(), "blocage_protection", q.ip.String(), q.t)
}

// adresseConnue : adresse d'où une machine parle au serveur.
type adresseConnue struct {
	Nom     string
	Prefixe netip.Prefix
}

// baseBlocage : début de l'adresse de lecture. L'adresse des agents si elle
// est réglée (Réglages › Interface) : les VPS la joignent déjà, et rien n'est
// à ouvrir sur l'interface. Sinon, l'interface.
func (c *Console) baseBlocage(q *req) (base string, parAgents bool) {
	if a := strings.TrimRight(lireInterface(q.r.Context(), c.db).Ingestion, "/"); strings.HasPrefix(a, "https://") {
		return a + "/api/agent", true
	}
	return "https://" + q.r.Host, false
}
