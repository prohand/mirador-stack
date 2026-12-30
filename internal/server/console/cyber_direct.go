// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/attaques"
	"mirador-stack/internal/server/auth"
	"mirador-stack/internal/server/fluxbloques"
)

// Grand écran « Attaques en direct » (SPEC § 510) : la carte, les derniers
// événements et les chiffres de l'heure. Deux sources, toutes deux en mémoire :
//   - les blocages des pare-feu (paquet fluxbloques), dès leur arrivée ;
//   - les essais qui ont passé le pare-feu (paquet attaques). CrowdSec et la
//     messagerie sont lus chaque minute : leurs lignes ont l'heure de
//     l'attaque, pas celle de la lecture.
//
// Le navigateur n'écrit que du texte (textContent) ; statique/attaques-direct.js.

const cheminAttaquesDirect = "/cybersecurity/live"

const (
	barresDirect   = 30 // de 2 minutes
	premiersDirect = 12 // lignes envoyées à l'ouverture
	rythmeCompteur = 10 * time.Second
)

type tuileDirect struct{ Cle, Nom string }

type donneesDirect struct {
	Tuiles       []tuileDirect
	Contours     []paysVue
	Couleurs     map[string]string // code → classe
	PaysZoom     []string
	Zone         [4]float64
	Bord, Grille string
	Maison       [2]float64
	Centres      string
	Barres       []struct{}
}

// nomsTuiles : plus courts que ceux de la page, lus de loin.
var nomsTuiles = map[string]string{"flux": "Arrêtées par le pare-feu", attaques.Messagerie: "Messagerie", attaques.SSH: "SSH",
	attaques.Web: "Sites web", attaques.CrowdSec: "CrowdSec", attaques.Mirador: "Mirador"}

func (c *Console) pageAttaquesDirect(q *req) {
	ctx := q.r.Context()
	d := donneesDirect{Contours: carteMondeL(q.l, nil), Couleurs: c.fondDuDirect(ctx, q.t).Pays, PaysZoom: paysDuZoom, Zone: zoneEurope, Bord: bordCarte, Grille: grilleCarte,
		Maison: c.maisonCarte(ctx), Centres: centresJSON, Barres: make([]struct{}, barresDirect)}
	for _, g := range append([]string{"flux"}, attaques.Genres...) {
		// Une source pas branchée n'a pas de case : un zéro ferait croire
		// que tout est calme.
		switch {
		case g == attaques.Messagerie && (c.opt.Messagerie == nil || !c.opt.Messagerie.Regle()),
			g == attaques.CrowdSec && !c.crowdsecActif(),
			g == attaques.Web && !c.traficWebActif() && c.opt.Attaques.ParMinute(g) == [60]int{}:
			continue
		}
		d.Tuiles = append(d.Tuiles, tuileDirect{g, q.T(nomsTuiles[g])})
	}
	q.w.Header().Set("Cache-Control", "no-store")
	c.gab(q.l).executer(q.w, http.StatusOK, "attaques-direct", Page{Titre: q.T("Attaques en direct"), Utilisateur: q.u.Nom, CSRF: q.s.CSRF,
		Version: c.opt.Version, D: d})
}

// ligneAttaque : ce que reçoit la page.
type ligneAttaque struct {
	Heure   string `json:"h"`
	Pays    string `json:"p"`
	Drapeau string `json:"d"`
	IP      string `json:"ip"`
	Quoi    string `json:"q"`
	Lieu    string `json:"l"`
	Passe   bool   `json:"x"` // a passé le pare-feu
	N       int    `json:"n"`
	Fiche   string `json:"f,omitempty"` // lien vers la fiche de l'adresse
	le      time.Time
}

func ligneBlocage(l i18n.Langue, e fluxbloques.Evenement) ligneAttaque {
	x := ligneFilDe(e)
	quoi := i18n.T(l, "Arrêtée") + " · " + e.Port
	if x.Service != "" {
		quoi += " (" + i18n.T(l, x.Service) + ")"
	}
	return ligneAttaque{Heure: x.Heure, Pays: e.Pays, Drapeau: drapeau(e.Pays), IP: e.IP, Fiche: lienFiche(true, e.IP), Quoi: quoi, Lieu: e.PareFeu, N: e.N, le: time.UnixMilli(e.T)}
}

func (c *Console) lignePassee(l i18n.Langue, e attaques.Evenement) ligneAttaque {
	pays := paysDeTexte(c, e.IP)
	x := ligneAttaque{Heure: e.Le.In(fuseau.Load()).Format("15:04:05"), Pays: pays, Drapeau: drapeau(pays), IP: e.IP, Fiche: lienFiche(true, e.IP), Lieu: e.Lieu, Passe: true, N: e.N, le: e.Le}
	switch e.Genre {
	case attaques.Messagerie:
		x.Quoi = i18n.T(l, "Mot de passe de messagerie refusé")
	case attaques.SSH:
		x.Quoi = i18n.T(l, "Connexion SSH ratée")
	case attaques.Web:
		x.Quoi = i18n.T(l, "Attaque web")
		if t := titresAttaque[e.Detail]; t != "" && e.Detail != "" {
			x.Quoi += " · " + i18n.T(l, t)
		}
	case attaques.CrowdSec:
		if x.Quoi = i18n.T(l, "Alerte CrowdSec"); e.Banni {
			x.Quoi = i18n.T(l, "Bannie par CrowdSec")
		}
		x.Quoi += " · " + i18n.T(l, scenarioCS(e.Detail))
	case attaques.Mirador:
		x.Quoi = i18n.T(l, "Connexion à Mirador refusée")
	}
	return x
}

// compteurDirect : une case du bas.
type compteurDirect struct {
	Total  string            `json:"t"`
	Barres [barresDirect]int `json:"b"` // hauteur, de 0 à 100
}

func compteurDe(l i18n.Langue, minutes [60]int) (x compteurDirect) {
	total, plus := 0, 0
	for i, n := range minutes {
		x.Barres[i/2] += n
		total += n
		plus = max(plus, x.Barres[i/2])
	}
	for i, n := range x.Barres {
		if n > 0 {
			x.Barres[i] = max(4, n*100/plus)
		}
	}
	x.Total = i18n.Valeur(l, nombreLisible(total))
	return x
}

// chiffresDirect : les compteurs de l'heure. Serveur démarré depuis moins d'une
// heure : la page dit depuis quand.
func (c *Console) chiffresDirect(l i18n.Langue, t time.Time) map[string]any {
	cs := map[string]compteurDirect{}
	if f := c.opt.Flux; f != nil && f.Entrants != nil {
		var m [60]int
		avant, enCours := f.Entrants.ParMinute(59)
		copy(m[:], avant)
		m[59] = enCours
		cs["flux"] = compteurDe(l, m)
	}
	for _, g := range attaques.Genres {
		cs[g] = compteurDe(l, c.opt.Attaques.ParMinute(g))
	}
	periode := i18n.T(l, "dernière heure")
	if d := c.opt.Attaques.Debut(); t.Sub(d) < time.Hour {
		periode = i18n.Tf(l, "depuis %s", d.In(fuseau.Load()).Format("15:04"))
	}
	return map[string]any{"c": cs, "p": periode, "h": t.In(fuseau.Load()).Format("15:04")}
}

// attaquesDirect : le flux (text/event-stream), regroupé au plus une fois par
// seconde. Mêmes places que « Flux bloqués » en direct.
func (c *Console) attaquesDirect(q *req) {
	liberer, ok := placeFlux(q, c.placesFluxDirect)
	if !ok {
		return
	}
	defer liberer()
	if nbFluxDirect.Add(1) > maxFluxDirect {
		nbFluxDirect.Add(-1)
		http.Error(q.w, q.T("trop de pages en direct"), http.StatusTooManyRequests)
		return
	}
	defer nbFluxDirect.Add(-1)
	h := q.w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	rc := http.NewResponseController(q.w)
	envoyer := func(nom string, v any) bool {
		b, err := json.Marshal(v)
		if err != nil {
			return false
		}
		_ = rc.SetWriteDeadline(time.Now().Add(delaiEcritFlux))
		if _, err := io.WriteString(q.w, "event: "+nom+"\ndata: "+string(b)+"\n\n"); err != nil {
			return false
		}
		return rc.Flush() == nil
	}
	q.w.WriteHeader(http.StatusOK)

	// À l'ouverture : les dernières lignes, pour ne pas partir d'un écran vide.
	var flux, passe int64
	lire := func(n int) (l []ligneAttaque, s1, s2 <-chan struct{}) {
		if f := c.opt.Flux; f != nil && f.Entrants != nil {
			var ev []fluxbloques.Evenement
			ev, s1 = f.Entrants.Depuis(flux, n)
			for _, e := range ev {
				flux = e.ID
				l = append(l, ligneBlocage(q.l, e))
			}
		}
		var ev []attaques.Evenement
		ev, s2 = c.opt.Attaques.Depuis(passe, n)
		for _, e := range ev {
			passe = e.ID
			l = append(l, c.lignePassee(q.l, e))
		}
		slices.SortStableFunc(l, func(a, b ligneAttaque) int { return a.le.Compare(b.le) })
		return l, s1, s2
	}
	debut, s1, s2 := lire(premiersDirect)
	if !envoyer("avant", debut) || !envoyer("fond", c.fondDuDirect(q.r.Context(), c.maintenant())) || !envoyer("chiffres", c.chiffresDirect(q.l, c.maintenant())) {
		return
	}
	fin := time.NewTimer(dureeFluxDirect)
	defer fin.Stop()
	chiffres, fond := time.NewTicker(rythmeCompteur), time.NewTicker(dureeFondDirect)
	defer chiffres.Stop()
	defer fond.Stop()
	valable := c.gardeFlux(q)
	for {
		if !valable() {
			envoyer("fin", map[string]string{"raison": "session"})
			return
		}
		select {
		case <-q.r.Context().Done():
			return
		case <-fin.C:
			envoyer("fin", map[string]string{}) // la page rouvre le flux
			return
		case <-chiffres.C:
			// Page affichée (le navigateur ferme le flux d'un onglet caché) :
			// la session reste ouverte, comme avec l'écran mural, jusqu'à la
			// durée maximale réglée.
			c.sessions.Modifier(q.s.Empreinte, func(s *auth.Session) { s.Vue = c.maintenant() })
			if !envoyer("chiffres", c.chiffresDirect(q.l, c.maintenant())) {
				return
			}
			continue
		case <-fond.C:
			if !envoyer("fond", c.fondDuDirect(q.r.Context(), c.maintenant())) {
				return
			}
			continue
		case <-s1:
		case <-s2:
		}
		// Une rafale : un seul envoi par seconde.
		select {
		case <-q.r.Context().Done():
			return
		case <-time.After(time.Second):
		}
		var l []ligneAttaque
		if l, s1, s2 = lire(50); len(l) > 0 && !envoyer("lignes", l) {
			return
		}
	}
}
