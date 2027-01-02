// SPDX-License-Identifier: GPL-3.0-or-later

package dnspublic

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"slices"
	"strings"
	"time"

	"golang.org/x/net/dns/dnsmessage"
	"golang.org/x/net/publicsuffix"
)

// Adresse de chaque site (SPEC § 470) : le domaine, « www » et ses
// sous-domaines connus. Un site dont l'adresse change sans vous a peut-être été
// détourné ; un alias vers un nom disparu peut être repris par n'importe qui.

const (
	maxHotes          = 40 // par domaine
	maxChangesAdresse = 5  // ne chassent jamais un changement de serveurs DNS
	gardeReseau       = 60 * 24 * time.Hour
	maxReseaux        = 64
	silencesDeSuite   = 3

	// QuoiAdresse : nom de ce changement.
	QuoiAdresse = "Adresse"
)

// Hote : un nom, et vers quoi il pointe.
type Hote struct {
	Adresses []string `json:"adresses,omitempty"`
	Alias    string   `json:"alias,omitempty"` // CNAME
	Perdu    bool     `json:"perdu,omitempty"` // l'alias mène à un nom qui n'existe pas
	Interne  bool     `json:"interne,omitempty"`
	Vu       int64    `json:"vu"`
	// Reseaux déjà vus, et le dernier jour : un gros hébergeur répond avec une
	// adresse voisine d'un jour à l'autre, ce n'est pas un changement.
	Reseaux map[string]int64 `json:"reseaux,omitempty"`
}

// Noms connus par ailleurs, pour savoir quoi demander.
type Noms struct {
	Sondes      []string
	Certificats []string // publics : souvent de vieux noms, gardés s'ils existent encore
}

// Alias : vers quel nom mène celui-ci ; vide : pas un alias. perdu : le nom au
// bout n'existe pas.
type Alias func(ctx context.Context, nom string) (cible string, perdu bool, err error)

type nomHote struct {
	nom string
	sur bool // à montrer même sans adresse
}

// Remplace : aucune des anciennes adresses ne reste. Une adresse de plus, ou
// un site retiré, ne ressemble pas à un détournement.
func (c Changement) Remplace() bool {
	if c.Apres == "" {
		return false
	}
	avant := strings.Split(c.Avant, ", ")
	return !slices.ContainsFunc(strings.Split(c.Apres, ", "), func(a string) bool { return slices.Contains(avant, a) })
}

// Inconnues : adresses arrivées avec ce changement, sauf les vôtres. Vide :
// rien à craindre (site déplacé sur une de vos machines).
func (c Changement) Inconnues(siennes func(string) bool) (out []string) {
	if c.Quoi != QuoiAdresse || !c.Remplace() {
		return nil
	}
	for _, a := range strings.Split(c.Apres, ", ") {
		if !siennes(a) {
			out = append(out, a)
		}
	}
	return out
}

// Detournes : changements d'adresse à regarder, le plus récent de chaque site
// et encore vrais.
func (d Domaine) Detournes(siennes func(string) bool) (out []Changement) {
	vus := map[string]bool{}
	for i := len(d.Changements) - 1; i >= 0; i-- {
		c := d.Changements[i]
		if c.Quoi != QuoiAdresse {
			continue
		}
		var hotes []string
		for _, h := range c.Hotes {
			if !vus[h] && strings.Join(d.Hotes[h].Adresses, ", ") != c.Avant {
				hotes = append(hotes, h)
			}
			vus[h] = true
		}
		if c.Hotes = hotes; len(hotes) > 0 && len(c.Inconnues(siennes)) > 0 {
			out = append(out, c)
		}
	}
	return out
}

// repartir : noms à demander pour chaque domaine suivi. Un nom compte pour le
// domaine suivi le plus court qui le contient, donc une seule fois.
func repartir(suivis []string, n Noms) map[string][]nomHote {
	out := map[string][]nomHote{}
	vus := map[string]bool{}
	ajouter := func(d, h string, sur bool) {
		if !vus[h] {
			vus[h] = true
			out[d] = append(out[d], nomHote{h, sur})
		}
	}
	for _, d := range suivis {
		ajouter(d, d, true)
	}
	for _, d := range suivis {
		if p, err := publicsuffix.EffectiveTLDPlusOne(d); err == nil && p == d && !slices.Contains(n.Sondes, "www."+d) {
			ajouter(d, "www."+d, false)
		}
	}
	ranger := func(l []string, sur bool) {
		l = slices.Clone(l)
		slices.Sort(l)
		for _, h := range l {
			h = strings.ToLower(strings.TrimSuffix(h, "."))
			choix := ""
			for _, d := range suivis {
				if strings.HasSuffix(h, "."+d) && (choix == "" || len(d) < len(choix)) {
					choix = d
				}
			}
			if choix != "" && !strings.ContainsAny(h, "*/ ") && len(h) <= 253 {
				ajouter(choix, h, sur)
			}
		}
	}
	ranger(n.Sondes, true)
	ranger(n.Certificats, false)
	return out
}

func reseauDe(a netip.Addr) string {
	bits := 24
	if a.Is6() {
		bits = 48
	}
	p, _ := a.Prefix(bits)
	return p.String()
}

// interne : réponse du DNS de la maison, pas celle du reste du monde.
func interne(a netip.Addr) bool {
	return a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast() || a.IsUnspecified() || cgnat.Contains(a)
}

var cgnat = netip.MustParsePrefix("100.64.0.0/10")

// lireHote : muet, le DNS n'a pas répondu ; existe : il y a une adresse ou un
// alias.
func (s *Suivi) lireHote(ctx context.Context, nom string, t time.Time) (h Hote, existe, muet bool) {
	c, fin := context.WithTimeout(ctx, delaiDNS)
	l, err := s.DNS.LookupHost(c, nom+".")
	fin()
	if err != nil && !absent(err) {
		return h, false, true
	}
	h.Vu, h.Reseaux = t.Unix(), map[string]int64{}
	for _, x := range l {
		a, err := netip.ParseAddr(x)
		if err != nil {
			continue
		}
		if a = a.Unmap().WithZone(""); interne(a) {
			h.Interne = true
			continue
		}
		if !slices.Contains(h.Adresses, a.String()) && len(h.Adresses) < 16 {
			h.Adresses = append(h.Adresses, a.String())
			h.Reseaux[reseauDe(a)] = t.Unix()
		}
	}
	h.Interne = h.Interne && len(h.Adresses) == 0
	slices.Sort(h.Adresses)
	if s.Alias != nil {
		if cible, perdu, err := s.Alias(ctx, nom); err == nil {
			h.Alias, h.Perdu = couper(cible, 253), perdu && len(l) == 0
		}
	}
	return h, len(l) > 0 || h.Alias != "", false
}

// hotes : adresses des sites du domaine, et ce qui a changé. Un nom vu pour la
// première fois est appris en silence. panne : le DNS n'a déjà rien répondu
// pour ce domaine, on ne demande plus rien.
func (s *Suivi) hotes(ctx context.Context, noms []nomHote, avant Domaine, panne bool, t time.Time) (out map[string]Hote, changes []Changement, enTrop int) {
	out = map[string]Hote{}
	silences := 0
	if panne {
		silences = silencesDeSuite
	}
	for i, n := range noms {
		if len(out) >= maxHotes {
			return out, changes, len(noms) - i
		}
		vieux, connu := avant.Hotes[n.nom]
		var h Hote
		existe, muet := false, true
		if silences < silencesDeSuite { // DNS en panne : inutile d'attendre tous les autres
			h, existe, muet = s.lireHote(ctx, n.nom, t)
		}
		if muet {
			silences++
			if connu && t.Sub(time.Unix(vieux.Vu, 0)) < gardeReponse {
				out[n.nom] = vieux
			}
			continue
		}
		silences = 0
		if !existe && !n.sur && !connu {
			continue
		}
		// Nom connu, mais jamais vu avec une adresse (service pas encore
		// ouvert) : sa première adresse est apprise en silence aussi. Sauf si
		// son alias menait à un nom perdu, que quelqu'un a pu reprendre.
		connu = connu && (len(vieux.Reseaux) > 0 || len(vieux.Adresses) > 0 || vieux.Perdu)
		neuf := false
		for r := range h.Reseaux {
			_, vu := vieux.Reseaux[r]
			neuf = neuf || !vu
		}
		for r, le := range vieux.Reseaux {
			if _, vu := h.Reseaux[r]; !vu && t.Sub(time.Unix(le, 0)) < gardeReseau && len(h.Reseaux) < maxReseaux {
				h.Reseaux[r] = le
			}
		}
		if parti := len(vieux.Adresses) > 0 && len(h.Adresses) == 0; connu && !vieux.Interne && !h.Interne && (neuf || parti) {
			a, b := strings.Join(vieux.Adresses, ", "), strings.Join(h.Adresses, ", ")
			if j := slices.IndexFunc(changes, func(c Changement) bool { return c.Avant == a && c.Apres == b }); j >= 0 {
				changes[j].Hotes = append(changes[j].Hotes, n.nom) // un serveur déménagé : une ligne, pas vingt
			} else {
				changes = append(changes, Changement{Le: t.Unix(), Quoi: QuoiAdresse, Avant: a, Apres: b, Hotes: []string{n.nom}})
			}
		}
		if existe || n.sur {
			out[n.nom] = h
		}
	}
	return out, changes, 0
}

// borner : les plus récents.
func borner(l []Changement) (out []Changement) {
	adresses, autres := 0, 0
	for i := len(l) - 1; i >= 0; i-- {
		n, au := &autres, maxChangements
		if l[i].Quoi == QuoiAdresse {
			n, au = &adresses, maxChangesAdresse
		}
		if *n++; *n <= au {
			out = append(out, l[i])
		}
	}
	slices.Reverse(out)
	return out
}

// AliasSysteme : demande aux serveurs DNS du système.
func AliasSysteme(ctx context.Context, nom string) (cible string, perdu bool, err error) {
	ctx, fin := context.WithTimeout(ctx, delaiDNS)
	defer fin()
	err = errors.New("aucun serveur DNS")
	for _, srv := range serveursDNS("/etc/resolv.conf", "/run/systemd/resolve/resolv.conf") {
		if cible, perdu, err = demanderAlias(ctx, &net.Dialer{}, srv, nom); err == nil {
			return cible, perdu, nil
		}
	}
	return "", false, err
}

func demanderAlias(ctx context.Context, d *net.Dialer, srv, nom string) (cible string, perdu bool, err error) {
	err = poser(ctx, d, srv, nom, dnsmessage.TypeA, true, func(b []byte, id [2]byte, n dnsmessage.Name) (coupe bool, err error) {
		cible, perdu, coupe, err = lireAlias(b, id, n)
		return coupe, err
	})
	return cible, perdu, err
}

// lireAlias : la réponse donne la suite des alias. « Ce nom n'existe pas » vaut
// pour le dernier (RFC 6604).
func lireAlias(b []byte, id [2]byte, nom dnsmessage.Name) (cible string, perdu, coupe bool, err error) {
	var p dnsmessage.Parser
	h, err := ouvrirReponse(&p, b, id, nom, dnsmessage.TypeA)
	if err != nil || h.Truncated {
		return "", false, h.Truncated, err
	}
	for {
		r, err := p.AnswerHeader()
		if errors.Is(err, dnsmessage.ErrSectionDone) {
			return cible, cible != "" && h.RCode == dnsmessage.RCodeNameError, false, nil
		}
		if err != nil {
			return "", false, false, errReponse
		}
		if r.Type != dnsmessage.TypeCNAME || cible != "" || !strings.EqualFold(r.Name.String(), nom.String()) {
			if err := p.SkipAnswer(); err != nil {
				return "", false, false, errReponse
			}
			continue
		}
		x, err := p.CNAMEResource()
		if err != nil {
			return "", false, false, errReponse
		}
		cible = strings.ToLower(strings.TrimSuffix(x.CNAME.String(), "."))
	}
}
