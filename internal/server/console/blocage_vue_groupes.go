// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"cmp"
	"context"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"time"

	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/geoip"
)

// Onglet « Liste de blocage », suite (SPEC § 328) : adresses rangées par
// hébergeur, recherche d'une adresse, paquets bloqués par jour.

// groupeBlocage : adresses à confirmer d'un même hébergeur.
type groupeBlocage struct {
	Nom    string // vide : les autres, une seule adresse chacune
	N, SSH int
	Mail   int
	Lignes []adresseProposee
	Pays   []string // drapeaux du titre, 5 au plus (SPEC § 455)
	Part   int      // barre : part du groupe le plus bloqué
}

// grouperParReseau : rien si aucun hébergeur n'a au moins deux adresses.
func grouperParReseau(l []adresseProposee) []groupeBlocage {
	parAS := map[uint32]*groupeBlocage{}
	for _, x := range l {
		g := parAS[x.Reseau.AS]
		if g == nil {
			g = &groupeBlocage{Nom: x.Reseau.Nom}
			parAS[x.Reseau.AS] = g
		}
		g.Lignes = append(g.Lignes, x)
	}
	var out []groupeBlocage
	reste := groupeBlocage{}
	for as, g := range parAS {
		if as == 0 || g.Nom == "" || len(g.Lignes) < 2 {
			reste.Lignes = append(reste.Lignes, g.Lignes...)
			continue
		}
		out = append(out, *g)
	}
	if len(out) == 0 {
		return nil
	}
	slices.SortFunc(out, func(a, b groupeBlocage) int {
		return cmp.Or(cmp.Compare(len(b.Lignes), len(a.Lignes)), cmp.Compare(a.Nom, b.Nom))
	})
	if len(reste.Lignes) > 0 {
		slices.SortFunc(reste.Lignes, func(a, b adresseProposee) int {
			return cmp.Or(cmp.Compare(b.N+b.SSH+b.Mail, a.N+a.SSH+a.Mail), cmp.Compare(a.IP, b.IP))
		})
		out = append(out, reste)
	}
	for i := range out {
		for _, x := range out[i].Lignes {
			out[i].N += x.N
			out[i].SSH += x.SSH
			out[i].Mail += x.Mail
			if x.Pays != "" && len(out[i].Pays) < 5 && !slices.Contains(out[i].Pays, x.Pays) {
				out[i].Pays = append(out[i].Pays, x.Pays)
			}
		}
	}
	return out
}

// partsBlocage : longueur des barres d'une liste, de 1 à 100 ; la plus bloquée
// fait 100. Zéro blocage (vue en SSH seulement) : pas de barre.
func partsBlocage[T any](l []T, champ func(*T) (n int, part *int)) {
	haut := 0
	for i := range l {
		n, _ := champ(&l[i])
		haut = max(haut, n)
	}
	for i := range l {
		if n, part := champ(&l[i]); n > 0 {
			*part = max(1, n*100/haut)
		}
	}
}

// rechercheBlocage : « cette adresse est-elle bloquée ? »
type rechercheBlocage struct {
	Texte, Erreur    string
	Etat             string // bloquee, plage, protegee, attente, non
	IP, Plage, Pays  string
	Par, Raison      string
	Jusqu            int64
	Toujours         bool
	Reseau           geoip.Reseau
	PareFeux, N, SSH int
	Mail             int    // mots de passe de messagerie refusés (SPEC § 485)
	Reussie          string // connexion SSH réussie sur cette machine
	Boite            string // ouverte avec succès depuis ce réseau
	CS               bool   // bannie par CrowdSec (SPEC § 504)
}

func (c *Console) chercherBlocage(ctx context.Context, q *req, r ReglageBlocage, l listeCalculee, texte string) *rechercheBlocage {
	texte = strings.TrimSpace(texte)
	if texte == "" {
		return nil
	}
	v := &rechercheBlocage{Texte: fmt.Sprintf("%.60s", texte)}
	a, err := netip.ParseAddr(texte)
	if err != nil || a.Zone() != "" {
		v.Erreur = "adresse IP entière attendue"
		return v
	}
	a = a.Unmap()
	v.CS = c.crowdsecActif() && c.opt.Crowdsec.Active(a.String(), q.t) != nil
	v.IP, v.Pays = a.String(), paysDeTexte(c, a.String())
	if e := c.etatReseaux(); e.Prete {
		v.Reseau = c.opt.Reseaux.NomsReseaux([]netip.Addr{a})[a]
	}
	fin := func(ajouts []AjoutBlocage, cle string) {
		for _, x := range ajouts {
			if x.IP == cle && x.Jusqu > q.t.Unix() {
				v.Par, v.Jusqu, v.Toujours = x.Par, x.Jusqu, x.Jusqu >= toujoursBlocage
			}
		}
	}
	i := slices.IndexFunc(l.Plages, func(p netip.Prefix) bool { return p.Contains(a) })
	raison, err := c.raisonProtegee(ctx, r, a)
	if err != nil {
		v.Erreur = "recherche impossible en ce moment"
		c.journal.Warn("liste de blocage : recherche", "erreur", err)
		return v
	}
	switch {
	case slices.Contains(l.Publiees, v.IP):
		v.Etat = "bloquee"
		fin(r.Ajouts, v.IP)
	case i >= 0:
		v.Etat, v.Plage = "plage", l.Plages[i].String()
		fin(r.Plages, v.Plage)
	case raison != "":
		v.Etat = "protegee"
		if q.admin() {
			v.Raison = q.T(raison)
		}
	case slices.ContainsFunc(l.Proposees, func(x adresseProposee) bool { return x.IP == v.IP }):
		v.Etat = "attente"
	default:
		v.Etat = "non"
	}
	debut := q.t.Add(-time.Duration(r.Jours) * unJour)
	if f := c.opt.Flux; f != nil {
		if f.Entrants != nil {
			if x, err := f.Entrants.Adresse(ctx, v.IP, debut, q.t); err == nil {
				v.PareFeux, v.N = x.PareFeux, int(x.N)
			}
		}
		if f.SSH != nil {
			if x, err := f.SSH.Insistantes(ctx, debut, 1, 1, v.IP); err == nil && len(x) == 1 {
				v.SSH = x[0].N
			}
		}
	}
	if c.opt.Messagerie != nil {
		for _, s := range c.opt.Messagerie.Liste() {
			if x, err := s.Activite(ctx, v.IP, debut); err == nil {
				v.Mail += x.Essais
			}
		}
	}
	if q.admin() {
		v.Reussie = c.sshReussies(ctx)[a]
		boites, err := c.reseauxUtilisateurs(ctx, []string{v.IP})
		c.lectureRatee(ctx, "liste de blocage : utilisateurs de la messagerie", err)
		v.Boite = boites[v.IP]
	}
	return v
}

// raisonProtegee : pourquoi cette adresse n'est jamais bloquée (vide : elle
// peut l'être). Mêmes sources que jamaisBloquees.
func (c *Console) raisonProtegee(ctx context.Context, r ReglageBlocage, a netip.Addr) (string, error) {
	if flotte.AdresseLocale(a) {
		return "réseau local", nil
	}
	if resolveursPublics[a] {
		return "résolveur DNS public", nil
	}
	contient := func(l []netip.Prefix) bool {
		return slices.ContainsFunc(l, func(p netip.Prefix) bool { return p.Contains(a) })
	}
	machines, err := c.adressesMachines(ctx)
	if err != nil {
		return "", err
	}
	for _, m := range machines {
		if m.Prefixe.Contains(a) {
			return "machine", nil
		}
	}
	if exclus, err := lireExclus(r.Exclus); err != nil {
		return "", err
	} else if contient(exclus) {
		return "liste « Jamais bloquées »", nil
	}
	if r.Hetrix {
		l, err := c.hetrix(ctx)
		if err != nil {
			return "", err
		}
		if slices.Contains(l.IPs, a) {
			return "sonde HetrixTools", nil
		}
	}
	if contient(c.securite.Load().prefixes()) {
		return "adresse autorisée dans Réglages › Sécurité", nil
	}
	cs, err := flotte.ListerSSHConnues(ctx, c.db)
	if err != nil {
		return "", err
	}
	for _, x := range cs {
		if x.Prefixe.Contains(a) {
			return "adresse SSH connue", nil
		}
	}
	return "", nil
}

// sshReussies : adresses avec une connexion SSH réussie depuis 90 jours, et
// une des machines. Montré à côté de l'adresse : soit c'est quelqu'un de chez
// vous, soit il faut regarder de près.
func (c *Console) sshReussies(ctx context.Context) map[netip.Addr]string {
	out := map[netip.Addr]string{}
	rows, err := c.db.QueryContext(ctx, `SELECT adresse, min(machine) FROM ssh_adresses GROUP BY adresse LIMIT 20000`)
	if err != nil {
		c.journal.Warn("liste de blocage : connexions SSH", "erreur", err)
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var ip, machine string
		if rows.Scan(&ip, &machine) != nil {
			break
		}
		if a, err := netip.ParseAddr(ip); err == nil {
			out[a.Unmap()] = machine
		}
	}
	return out
}

// barreJour : paquets bloqués un jour, pour le graphique (hauteur en % de
// joursBilan : le plus haut vaut 100).
type barreJour struct {
	X, Y, H int
	Jour    string // AAAA-MM-JJ (UTC)
	N       int
}

const joursBilan = 30

// barresJours : 30 barres, la plus récente à droite. nil : rien de bloqué.
func barresJours(paquets map[string]int64, t time.Time) []barreJour {
	return barresN(paquets, t, joursBilan)
}

func barresN(paquets map[string]int64, t time.Time, jours int) []barreJour {
	out := make([]barreJour, jours)
	haut := 0
	for i := range out {
		j := t.UTC().AddDate(0, 0, i-jours+1)
		n := int(paquets[j.Format(time.DateOnly)])
		out[i] = barreJour{X: i * 10, Jour: j.Format(time.DateOnly), N: n}
		haut = max(haut, n)
	}
	if haut == 0 {
		return nil
	}
	for i, b := range out {
		if b.N > 0 {
			out[i].H = max(2, int(float64(b.N)/float64(haut)*100))
			out[i].Y = 100 - out[i].H
		}
	}
	return out
}
