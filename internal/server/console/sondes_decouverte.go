// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/ipam"
	essais "mirador-stack/internal/sondes"
)

// Services trouvés sur le LAN par les collecteurs (SPEC § 197) : bloc de la
// page Sondes, proposés en sondes en un clic.
//
// Coût à l'ouverture (admin seulement) : une requête instantanée sur
// mirador_decouverte_port (une série par port ouvert, un point par jour)
// et une lecture des noms de l'IPAM pour les adresses trouvées.
//
// Au clic, rien du formulaire n'est cru : la liste est recalculée et seules
// les clés cochées qui y figurent sont ajoutées (la cible, le collecteur
// et la machine viennent des mesures, pas du navigateur).

// MaxDecouvertes : propositions montrées au plus (les autres sont comptées).
const MaxDecouvertes = 200

// protocoleDecouvert : protocole proposé pour un port de la liste fixe du
// collecteur (internal/collecteur/decouverte) ; « tcp » sinon.
var protocoleDecouvert = map[int]string{
	22: "ssh", 80: "http", 443: "https", 5000: "http", 5001: "https", 8006: "https", 8007: "https",
	8080: "http", 8123: "http", 8443: "https", 9443: "https",
}

type propositionDecouverte struct {
	propositionSonde
	Cle        string // « collecteur|adresse|port » (relue au retour)
	Adresse    string
	Appareil   string // machine du parc ou nom IPAM, sinon vide
	Machine    string // machine du parc (sonde rangée sous elle)
	Collecteur string
}

type vueDecouverte struct {
	Lignes []propositionDecouverte
	Caches int  // au-delà de MaxDecouvertes
	Deja   int  // déjà couvertes par une sonde (pas montrées)
	Coupee bool // réglage coupé (lien vers Réglages › IPAM)
}

// decouvertes : propositions (déjà couvertes retirées), triées par
// adresse puis port. nil sans mesures.
func (c *Console) decouvertes(ctx context.Context, t time.Time) *vueDecouverte {
	v := &vueDecouverte{}
	if reg, err := ipam.Lire(ctx, c.db); err == nil {
		v.Coupee = !reg.Decouverte
	}
	if c.lecteur == nil {
		return v
	}
	ech, err := c.instantParc(ctx, `max by (instance, adresse, port) (last_over_time(mirador_decouverte_port[2d]))`, t)
	if err != nil || len(ech) == 0 {
		return v
	}
	type trouve struct {
		col  string
		a    netip.Addr
		port int
	}
	var ts []trouve
	vues := map[string]bool{} // adresse|port : un seul collecteur
	for _, e := range ech {
		a, err1 := netip.ParseAddr(e.Etiquettes.Get("adresse"))
		p, err2 := strconv.Atoi(e.Etiquettes.Get("port"))
		col := e.Etiquettes.Get("instance")
		if err1 != nil || err2 != nil || p < 1 || p > 65535 || col == "" || !ipam.Privee(a) {
			continue
		}
		ts = append(ts, trouve{col, a, p})
	}
	sort.Slice(ts, func(i, j int) bool {
		if c := ts[i].a.Compare(ts[j].a); c != 0 {
			return c < 0
		}
		if ts[i].port != ts[j].port {
			return ts[i].port < ts[j].port
		}
		return ts[i].col < ts[j].col
	})
	liste, _ := flotte.LireSondes(ctx, c.db)
	cibles, pris := map[string]bool{}, map[string]bool{}
	for _, s := range liste {
		pris[s.Nom] = true
		cibles[cleCible(s.Type, s.Cible)] = true
	}
	adresses := make([]netip.Addr, 0, len(ts))
	for _, x := range ts {
		adresses = append(adresses, x.a)
	}
	noms := c.nomsDecouverts(ctx, adresses)
	for _, x := range ts {
		k := x.a.String() + "|" + strconv.Itoa(x.port)
		if vues[k] {
			continue
		}
		vues[k] = true
		n := noms[x.a]
		appareil := n.machine
		if appareil == "" {
			appareil = n.nom
		}
		base := appareil
		if base == "" {
			base = x.a.String()
		}
		proto := protocoleDecouvert[x.port]
		if proto == "" {
			proto = "tcp"
		}
		pr := proposer(base, x.a.String(), x.port, proto)
		if cibles[cleCible(typeDeValeur(pr.Valeur), pr.Cible)] {
			v.Deja++
			continue
		}
		if len(v.Lignes) >= MaxDecouvertes {
			v.Caches++
			continue
		}
		pr.nomLibre(base, x.a.String(), pris)
		v.Lignes = append(v.Lignes, propositionDecouverte{propositionSonde: pr, Cle: x.col + "|" + k,
			Adresse: x.a.String(), Appareil: appareil, Machine: n.machine, Collecteur: x.col})
	}
	return v
}

type nomAdresse struct{ machine, nom string }

// nomsDecouverts : machine du parc ou nom connu de l'IPAM pour chaque
// adresse (vide si l'IPAM ne la connaît pas). Une requête par lot de 100.
func (c *Console) nomsDecouverts(ctx context.Context, as []netip.Addr) map[netip.Addr]nomAdresse {
	out := map[netip.Addr]nomAdresse{}
	for debut := 0; debut < len(as); debut += 100 {
		lot := as[debut:min(debut+100, len(as))]
		args := make([]any, len(lot))
		for i, a := range lot {
			args[i] = a.String()
		}
		rows, err := c.db.QueryContext(ctx, `SELECT adresse, machine, nom FROM ipam_adresses WHERE adresse IN (?`+
			strings.Repeat(",?", len(lot)-1)+`) ORDER BY derniere`, args...) // #nosec G202 -- seulement des « ? »
		if err != nil {
			return out
		}
		for rows.Next() {
			var s, m, n string
			if rows.Scan(&s, &m, &n) != nil {
				continue
			}
			if a, err := netip.ParseAddr(s); err == nil {
				// Trié par « derniere » : le plus récent l'emporte ; une
				// machine du parc n'est jamais remplacée par un simple nom.
				if old := out[a]; old.machine != "" && m == "" {
					continue
				}
				out[a] = nomAdresse{m, n}
			}
		}
		_ = rows.Close()
	}
	return out
}

// ajouterDecouvertes : action « decouverte » de la page Sondes.
func (c *Console) ajouterDecouvertes(ctx context.Context, q *req, liste []essais.Sonde) ([]essais.Sonde, int, error) {
	cochees := map[string]bool{}
	for _, k := range q.r.PostForm["d"] {
		cochees[k] = true
	}
	if len(cochees) == 0 {
		return nil, 0, errors.New("rien à ajouter (cocher un service trouvé)")
	}
	machines := map[string]bool{}
	for _, m := range c.nomsMachines(ctx) {
		machines[m] = true
	}
	n := 0
	for _, p := range c.decouvertes(ctx, q.t).Lignes {
		if !cochees[p.Cle] {
			continue
		}
		parts := strings.SplitN(p.Valeur, "|", 4)
		if len(parts) != 4 {
			continue
		}
		s := essais.Sonde{Type: parts[0], Cible: parts[1], Nom: parts[2], NonVerifie: parts[3] == "true", Depuis: p.Collecteur}
		if machines[p.Machine] {
			s.Machine = p.Machine
		}
		liste = append(liste, s)
		n++
	}
	if n == 0 {
		return nil, 0, fmt.Errorf("services cochés introuvables (déjà ajoutés, ou plus vus depuis 2 jours)")
	}
	return liste, n, nil
}
