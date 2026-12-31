// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"strconv"
	"sync"
	"time"

	"mirador-stack/internal/gardien"
	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/fluxbloques"
)

// Liste des tableaux en cartes (maquette validée le 26/11) : pour chaque
// tableau, ses trois premiers chiffres (choix du 26/11, à la place d'une
// petite courbe étirée qui grossissait le moindre écart), son état (chiffres
// en attention ou en erreur) et ce qu'il couvre (le filtre qui a le plus de
// valeurs). Calculé au plus une fois par 5 min et par tableau, en fond : la page
// n'attend pas (SPEC § 331).

const dureeResumeTableau = 5 * time.Minute

// resumeTableau : ce qu'une carte de la liste affiche.
type resumeTableau struct {
	Chiffres    []chiffreCarte // trois premiers chiffres du tableau
	Etat        string         // « 2 points à regarder », « tout va bien », vide
	ClasseEtat  string         // attention, erreur, ok
	Couvre      string         // « Machine : 26 », vide
	AvecDonnees bool           // au moins une valeur d'un filtre, ou un chiffre
	expire      time.Time
	// Pour la traduction (SPEC § 159) : nombre de chiffres à regarder,
	// titre du filtre et nombre de valeurs (« Machine : 26 »).
	pb          int
	couvreTitre string
	couvreNb    int
}

// traduireResume : textes d'une carte dans la langue demandée (le résumé
// gardé en cache reste en français, partagé par tous). fourni : tableau
// livré avec mirador (ses titres sont traduits) ; sinon titres et textes
// sont ceux de l'utilisateur, seules les valeurs mises en forme changent.
func traduireResume(l i18n.Langue, r resumeTableau, fourni bool) resumeTableau {
	if l != i18n.EN {
		return r
	}
	tr := func(s string) string {
		if fourni {
			return i18n.T(l, s)
		}
		return s
	}
	ch := make([]chiffreCarte, len(r.Chiffres))
	for i, x := range r.Chiffres {
		ch[i] = chiffreCarte{Titre: tr(x.Titre), Texte: i18n.Valeur(l, tr(x.Texte)), Couleur: x.Couleur}
	}
	r.Chiffres = ch
	switch {
	case r.pb > 0:
		r.Etat = accorderTexteL(l, i18n.Tf(l, "%d point(s) à regarder", r.pb))
	case r.Etat != "":
		r.Etat = i18n.T(l, r.Etat)
	}
	if r.Couvre != "" {
		r.Couvre = tr(r.couvreTitre) + ": " + strconv.Itoa(r.couvreNb)
	}
	return r
}

// chiffreCarte : un chiffre clé sur la carte d'un tableau.
type chiffreCarte struct {
	Titre, Texte, Couleur string
}

// chiffresCarte : nombre de chiffres montrés sur une carte.
const chiffresCarte = 3

type cacheResumes struct {
	mu   sync.Mutex
	tout map[string]resumeTableau
	// Calcul en fond (SPEC § 331) : enCours est fermé à la fin du calcul (nil :
	// aucun) ; rates : heure du dernier calcul qui n'a pas abouti.
	enCours    chan struct{}
	rates      map[string]time.Time
	flux       *resumeFluxCarte // carte « Flux bloqués »
	fluxExpire time.Time
}

const (
	// attenteResumesDefaut : la page attend les chiffres au plus ce temps, puis
	// s'affiche avec ceux qu'elle a (SPEC § 331).
	attenteResumesDefaut = 500 * time.Millisecond
	// ageMaxResume : au-delà, un ancien chiffre n'est plus montré en attendant.
	ageMaxResume = time.Hour
	// pauseResumeRate : délai avant de refaire un calcul qui n'a pas abouti.
	pauseResumeRate = time.Minute
	delaiResumes    = 2 * time.Minute // tous les calculs d'un passage
	// cleFluxCarte : la carte « Flux bloqués » dans rates (pas un nom de tableau).
	cleFluxCarte   = "/flux"
	dureeFluxCarte = time.Minute
)

// resumeVu : résumé déjà calculé, même un peu ancien ; aJour : rien à attendre
// (valable, ou calcul raté il y a peu).
func (c *Console) resumeVu(nom string, t time.Time) (r resumeTableau, connu, aJour bool) {
	x := &c.resumesTab
	x.mu.Lock()
	defer x.mu.Unlock()
	r, connu = x.tout[nom]
	aJour = connu && t.Before(r.expire) || x.rateRecent(nom, t)
	if connu && !t.Before(r.expire.Add(ageMaxResume)) {
		return resumeTableau{}, false, aJour
	}
	return r, connu, aJour
}

// rateRecent : ce calcul a échoué il y a moins d'une minute (sous x.mu).
func (x *cacheResumes) rateRecent(cle string, t time.Time) bool {
	le, ok := x.rates[cle]
	return ok && t.Before(le.Add(pauseResumeRate))
}

// fluxVu : comme resumeVu, pour la carte « Flux bloqués ».
func (c *Console) fluxVu(t time.Time) (f *resumeFluxCarte, aJour bool) {
	x := &c.resumesTab
	x.mu.Lock()
	defer x.mu.Unlock()
	aJour = x.flux != nil && t.Before(x.fluxExpire) || x.rateRecent(cleFluxCarte, t)
	if !t.Before(x.fluxExpire.Add(ageMaxResume)) {
		return nil, aJour
	}
	return x.flux, aJour
}

// preparerResumes lance en fond le calcul des chiffres périmés (un seul calcul
// à la fois pour tout le serveur) et l'attend un court instant. Avant, la page
// faisait une soixantaine de lectures avant de s'afficher (SPEC § 331).
func (c *Console) preparerResumes(ctx context.Context, tableaux []*Tableau, t time.Time) {
	flux := false
	if c.opt.Flux != nil {
		_, aJour := c.fluxVu(t)
		flux = !aJour
	}
	var aFaire []*Tableau
	for _, x := range tableaux {
		if _, _, aJour := c.resumeVu(x.Nom, t); !aJour {
			aFaire = append(aFaire, x)
		}
	}
	if !flux && len(aFaire) == 0 {
		return
	}
	c.resumesTab.mu.Lock()
	fin := c.resumesTab.enCours
	if fin == nil {
		fin = make(chan struct{})
		c.resumesTab.enCours = fin
		// Contexte à part : une page quittée n'arrête pas le calcul des autres,
		// et il ne prend pas les places de lecture du compte.
		ctx := alertes.PourCompte(sansPerimetre(context.WithoutCancel(ctx)), 0)
		go func() {
			defer gardien.Rattraper("résumés des tableaux")
			c.calculerResumes(ctx, aFaire, flux, t, fin)
		}()
	}
	c.resumesTab.mu.Unlock()
	attente := time.NewTimer(c.attenteResumes)
	defer attente.Stop()
	select {
	case <-fin:
	case <-attente.C:
	case <-ctx.Done():
	}
}

func (c *Console) calculerResumes(ctx context.Context, tableaux []*Tableau, flux bool, t time.Time, fin chan struct{}) {
	ctx, stop := context.WithTimeout(ctx, delaiResumes)
	defer stop()
	defer func() {
		c.resumesTab.mu.Lock()
		c.resumesTab.enCours = nil
		c.resumesTab.mu.Unlock()
		close(fin)
	}()
	if flux {
		c.noterResume(cleFluxCarte, c.calculerFluxCarte(ctx, t), t)
	}
	for _, x := range tableaux {
		_, complet := c.resumeDe(ctx, x, t)
		c.noterResume(x.Nom, complet, t)
	}
}

// noterResume retient un calcul qui n'a pas abouti : la page ne le redemande
// pas en boucle.
func (c *Console) noterResume(cle string, abouti bool, t time.Time) {
	x := &c.resumesTab
	x.mu.Lock()
	defer x.mu.Unlock()
	if abouti {
		delete(x.rates, cle)
		return
	}
	if x.rates == nil || len(x.rates) > 200 {
		x.rates = map[string]time.Time{}
	}
	x.rates[cle] = t
}

// calculerFluxCarte : chiffres de la carte « Flux bloqués » sur 24 h.
func (c *Console) calculerFluxCarte(ctx context.Context, t time.Time) bool {
	b, err := c.opt.Flux.Entrants.Bilan(ctx, t.Add(-24*time.Hour), t, fluxbloques.Filtre{}, 24)
	if err != nil {
		return false
	}
	f := &resumeFluxCarte{Total: b.Total, Pays: b.NbPays}
	if len(b.Ports) > 0 && b.Ports[0].Nom != fluxbloques.Autres {
		f.Port = b.Ports[0].Nom
	}
	c.resumesTab.mu.Lock()
	c.resumesTab.flux, c.resumesTab.fluxExpire = f, t.Add(dureeFluxCarte)
	c.resumesTab.mu.Unlock()
	return true
}

// valsTous : chaque filtre du tableau sur « tous » (vide), comme une page
// ouverte sans choix : $instance… sont remplacés par « .* ».
func valsTous(t *Tableau) map[string]string {
	vals := map[string]string{}
	for _, v := range t.Variables {
		vals[v.Nom] = ""
	}
	return vals
}

// resumeDe : résumé d'un tableau, depuis le cache si possible ; complet : calcul
// allé au bout.
func (c *Console) resumeDe(ctx context.Context, t *Tableau, maintenant time.Time) (r resumeTableau, complet bool) {
	c.resumesTab.mu.Lock()
	if r, ok := c.resumesTab.tout[t.Nom]; ok && maintenant.Before(r.expire) {
		c.resumesTab.mu.Unlock()
		return r, true
	}
	c.resumesTab.mu.Unlock()
	r, complet = c.calculerResume(ctx, t, maintenant)
	if !complet { // page quittée ou serveur occupé : pas gardé (SPEC § 317)
		return r, false
	}
	r.expire = maintenant.Add(dureeResumeTableau)
	c.resumesTab.mu.Lock()
	if c.resumesTab.tout == nil || len(c.resumesTab.tout) > 200 {
		c.resumesTab.tout = map[string]resumeTableau{}
	}
	c.resumesTab.tout[t.Nom] = r
	c.resumesTab.mu.Unlock()
	return r, true
}

func (c *Console) calculerResume(ctx context.Context, t *Tableau, maintenant time.Time) (r resumeTableau, complet bool) {
	if c.lecteur == nil {
		return r, true
	}
	complet = true
	vals := valsTous(t)
	// Ce qu'il couvre : le filtre qui a le plus de valeurs sur 1 jour
	// (« Machine : 26 » plutôt que « Site : 1 »).
	meilleur := 0
	for _, v := range t.Variables {
		if expr, err := requeteVariable(v.Requete, vals); err == nil {
			if ech, err := c.instant(ctx, expr, maintenant); err == nil && len(ech) > 0 && len(ech) >= meilleur {
				meilleur = len(ech)
				r.Couvre = v.Titre + " : " + strconv.Itoa(len(ech))
				r.couvreTitre, r.couvreNb = v.Titre, len(ech)
				r.AvecDonnees = true
			}
		}
	}
	// État : chiffres en attention ou en erreur (comme le sommaire du tableau).
	pas, d := pasPour(24*time.Hour), 24*time.Hour
	nbChiffres, pb, grave := 0, 0, false
	for ri := range t.Rangees {
		for pi := range t.Rangees[ri].Panneaux {
			p := &t.Rangees[ri].Panneaux[pi]
			if p.Type != PanneauChiffre {
				continue
			}
			vp := vuePanneau{P: p}
			if err := c.remplirPanneau(ctx, &vp, vals, pas, d, maintenant); err != nil {
				if lecturePassagere(ctx, err) {
					complet = false
				}
				continue
			}
			for _, v := range vp.Chiffres {
				nbChiffres++
				if len(r.Chiffres) < chiffresCarte && v.Texte != "" {
					titre := p.Titre
					if len(vp.Chiffres) > 1 && v.Legende != "" {
						titre = v.Legende
					}
					r.Chiffres = append(r.Chiffres, chiffreCarte{Titre: titre, Texte: v.Texte, Couleur: v.Couleur})
				}
				r.AvecDonnees = r.AvecDonnees || (v.Texte != "" && !v.zeroCalcule)
				switch v.Couleur {
				case "erreur":
					pb++
					grave = true
				case "attention":
					pb++
				}
			}
		}
	}
	switch {
	case pb > 0:
		r.Etat, r.ClasseEtat = accorderTexte(strconv.Itoa(pb)+" point(s) à regarder"), "attention"
		r.pb = pb
		if grave {
			r.ClasseEtat = "erreur"
		}
	case r.AvecDonnees && nbChiffres > 0 && complet && ctx.Err() == nil:
		r.Etat, r.ClasseEtat = "tout va bien", "ok"
	}
	return r, complet && ctx.Err() == nil
}
