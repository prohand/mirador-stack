// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"mirador-stack/internal/server/traficweb"
)

// Classements horaires de la page « Trafic web » (SPEC § 219, lot 3) :
// chemins, clients, pays, logiciels et codes les plus vus sur la période,
// d'après les classements d'une heure envoyés par les agents (gardés
// 30 jours). Une seule lecture SQLite par ouverture de page.

// entreeClassTW : une ligne d'un classement.
type entreeClassTW struct {
	Nom, Drapeau, N string
	Lien            string // page Requêtes HTTP, avec ce filtre (SPEC § 543)
	Scan            bool   // client : rien que des réponses 4xx
	Client          bool   // adresse d'un client : en lien vers sa fiche
}

// listeClassTW : un classement (chemins, clients…).
type listeClassTW struct {
	Titre    string
	Entrees  []entreeClassTW
	Remarque string
}

// classementsTW : carte « Classements ».
type classementsTW struct {
	Titre  string // période lue (« dernière heure complète : 14:00–15:00 »)
	Listes []listeClassTW
	Vide   bool
	Erreur string
	// Carte du monde des requêtes par pays (SPEC § 242) ; nil : aucun pays.
	Monde *carteTWVue
	// LienPays : page Requêtes HTTP, à compléter par le code du pays.
	LienPays string
}

// filtresClassTW : filtre de la page Requêtes HTTP qui correspond à une liste.
var filtresClassTW = map[int]string{traficweb.ListeChemins: "chemin", traficweb.ListeClients: "client", traficweb.ListePays: "pays",
	traficweb.ListeLogiciels: "logiciel", traficweb.ListeCodes: "codes"}

// parListeTW : lignes montrées par classement.
const parListeTW = 10

// heuresTW : heures lues pour une période. 15 min et 1 h : la dernière
// heure complète (l'heure en cours n'est envoyée qu'une fois finie).
func heuresTW(p periodeTW, t time.Time) (debut, fin time.Time) {
	fin = t.Truncate(time.Hour)
	if p.Duree <= time.Hour {
		return fin.Add(-time.Hour), fin
	}
	return fin.Add(-p.Duree), fin
}

// cacheClassementsTW : classements de 7 et 30 jours, gardés 5 minutes
// (SPEC § 625). Leur calcul relit jusqu'à un million de lignes, et les agents
// n'envoient leurs classements qu'une fois par heure.
type cacheClassementsTW struct {
	mu   sync.Mutex
	tout map[string]entreeClassementsTW
}

type entreeClassementsTW struct {
	c      traficweb.ClassementsPeriode
	expire time.Time
}

const (
	dureeClassementsTW = 5 * time.Minute
	// 30 Ko au plus chacun (40 lignes et 300 pays) : 1 Mo en tout.
	classementsTWMax = 32
)

// lire : comme traficweb.LireJours. Période, machine, site, serveur et
// périmètre du compte font partie de la clé : rien n'est servi à une autre
// page. Le verrou est tenu pendant le calcul : dix onglets n'en font qu'un.
func (k *cacheClassementsTW) lire(ctx context.Context, db *sql.DB, debut, fin time.Time, f traficweb.FiltreHeures, n int) (traficweb.ClassementsPeriode, error) {
	cle := fmt.Sprintf("%s|%d|%d|%d|%d|%q|%q", perimetreDe(ctx).cle(), debut.Unix(), fin.Unix(), n, f.Machine, f.Site, f.Serveur)
	k.mu.Lock()
	defer k.mu.Unlock()
	t := time.Now()
	if e, ok := k.tout[cle]; ok && t.Before(e.expire) {
		return e.c, nil
	}
	c, err := traficweb.LireJours(ctx, db, debut, fin, f, n)
	if err != nil {
		return c, err
	}
	maps.DeleteFunc(k.tout, func(_ string, e entreeClassementsTW) bool { return !t.Before(e.expire) })
	if k.tout == nil || len(k.tout) >= classementsTWMax {
		k.tout = map[string]entreeClassementsTW{}
	}
	k.tout[cle] = entreeClassementsTW{c: c, expire: t.Add(dureeClassementsTW)}
	return c, nil
}

// oublier : données effacées ou adresses masquées, tout est à relire.
func (k *cacheClassementsTW) oublier() {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.tout = nil
}

// classementsHeuresTW : lit et met en forme les classements de la période
// et des filtres (machine, serveur, site).
func (c *Console) classementsHeuresTW(q *req, d *donneesTW, p periodeTW) *classementsTW {
	k := &classementsTW{}
	if d.SansDetail {
		return nil // réglage « Chemins, adresses et requêtes » coupé : rien n'est rangé
	}
	ctx := q.r.Context()
	f := traficweb.FiltreHeures{Site: d.Site, Serveur: d.Serveur}
	if d.Machine != "" {
		ms, err := c.machines(ctx)
		if err != nil {
			k.Erreur = err.Error()
			return k
		}
		for _, m := range ms {
			if m.Nom == d.Machine {
				f.Machine = m.ID
			}
		}
		if f.Machine == 0 {
			k.Vide = true // machine inconnue : rien
			return k
		}
	}
	debut, fin := heuresTW(p, q.t)
	loc := fuseau.Load()
	lire := traficweb.LireHeures
	switch {
	case p.Duree <= time.Hour:
		k.Titre = q.Tf("dernière heure complète : %s–%s", debut.In(loc).Format("15:04"), fin.In(loc).Format("15:04"))
	case p.Duree > 24*time.Hour:
		// 7 et 30 j : cumuls par jour (7 lignes par entrée au lieu de 168).
		t := q.t.In(loc)
		debut = time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc).AddDate(0, 0, 1-int(p.Duree/unJour))
		lire = c.classementsTW.lire
		k.Titre = q.Tf("%d derniers jours, aujourd'hui compris", int(p.Duree/unJour))
	default:
		k.Titre = q.Tf("sur %s", q.V(p.Nom))
	}
	cp, err := lire(ctx, c.db, debut, fin, f, parListeTW)
	if err != nil {
		k.Erreur = q.T("classements illisibles")
		return k
	}
	if cp.Vide() {
		k.Vide = true
		return k
	}
	pays := c.paysTW(ctx)
	requetes := d.Onglet.LienRequetes + "?"
	if strings.Contains(d.Onglet.LienRequetes, "?") {
		requetes = d.Onglet.LienRequetes + "&"
	}
	ajout := func(titre string, liste int, remarque string, ligne func(x traficweb.Classement) entreeClassTW) {
		l := listeClassTW{Titre: titre, Remarque: remarque}
		for _, x := range cp.Listes[liste] {
			e := ligne(x)
			if f := filtresClassTW[liste]; f != "" && x.Nom != "" && x.Nom != "autres" && x.Nom != "?" {
				e.Lien = requetes + f + "=" + url.QueryEscape(x.Nom)
			}
			e.N = q.nombreTW(float64(x.N))
			l.Entrees = append(l.Entrees, e)
		}
		k.Listes = append(k.Listes, l)
	}
	simple := func(x traficweb.Classement) entreeClassTW { return entreeClassTW{Nom: x.Nom} }
	ajout(q.T("Chemins"), traficweb.ListeChemins, "", simple)
	if d.Adresses != traficweb.AdressesAucune {
		ajout(q.T("Clients"), traficweb.ListeClients, q.T("⚠ : rien que des réponses 4xx (balayage possible)."),
			func(x traficweb.Classement) entreeClassTW {
				e := entreeClassTW{Nom: x.Nom, Client: true, Scan: x.N > 0 && x.E4xx >= x.N}
				if pays != nil {
					e.Drapeau = pays(x.Nom)
				}
				return e
			})
	}
	remPays := ""
	if pays == nil {
		remPays = q.T("Pays : activer la GeoIP (Réglages › Fonctions).")
	}
	ajout(q.T("Pays"), traficweb.ListePays, remPays, func(x traficweb.Classement) entreeClassTW {
		return entreeClassTW{Nom: x.Nom, Drapeau: drapeau(x.Nom)}
	})
	k.LienPays = requetes + "pays="
	k.Monde = carteHeuresTW(q.l, cp.Pays, c.maisonCarte(ctx), func(code string) string { return k.LienPays + code })
	ajout(q.T("Logiciels"), traficweb.ListeLogiciels, "", simple)
	ajout(q.T("Codes"), traficweb.ListeCodes, "", simple)
	return k
}

// postMasquerTW : « Masquer aussi l'historique » (SPEC § 219.10) : les
// adresses déjà gardées dans les classements suivent le réglage « Adresses
// des clients » (masquées ou effacées). Administrateur, confirmation,
// audit.
func (c *Console) postMasquerTW(q *req) {
	ctx := q.r.Context()
	var n int64
	reg, err := traficweb.Lire(ctx, c.db)
	switch {
	case err != nil:
	case q.r.PostFormValue("confirmer") != "1":
		err = errors.New(q.T("cocher la case de confirmation"))
	case reg.Adresses == traficweb.AdressesEntieres:
		err = errors.New(q.T("réglage « entières » : rien à masquer"))
	default:
		if err = c.verifierCode(q); err != nil {
			break
		}
		n, err = traficweb.MasquerClients(ctx, c.db, reg.Adresses)
		c.classementsTW.oublier() // même en erreur : une partie peut être faite
		if err == nil {
			err = Auditer(ctx, c.db, q.qui(), "masquer_historique_trafic_web", "trafic_web_heure",
				"", reg.Adresses+" ("+strconv.FormatInt(n, 10)+")", q.ip.String(), q.t)
		}
	}
	vers := retourTW(q) + "#detail" // carte du réglage
	c.retour(q, vers, err, q.Tf("historique des adresses mis au réglage : %d lignes changées", n))
}
