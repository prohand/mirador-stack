// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/ipam"
)

// Adresses IP (IPAM, demande du 08/12, maquette validée, SPEC § 158) :
//   - /adresses : chiffres, sous-réseaux et occupation, « À regarder »,
//     état des sources, recherche ;
//   - /adresses/reseau?p=… : plan du sous-réseau, liste filtrable, notes ;
//   - /reglages/adresses-ip : activer, sources, délais (administrateurs).
//
// Désactivé (défaut) : les deux pages répondent 404 et l'entrée du menu
// disparaît ; seuls les réglages restent (pour l'activer). Comptes en
// lecture : tout voir ; administrateurs : notes et réglages.

func (c *Console) routesIpam() {
	c.mux.HandleFunc("GET /adresses", c.lecture(c.pageIpam))
	c.mux.HandleFunc("GET /adresses/reseau", c.lecture(c.pageIpamReseau))
	c.mux.HandleFunc("POST /adresses/note", c.admin(c.postIpamNote))
	c.mux.HandleFunc("GET /reglages/adresses-ip", c.lecture(c.pageIpamReglages))
	c.mux.HandleFunc("POST /reglages/adresses-ip", c.admin(c.postIpamReglages))
}

// ipamActif : réglage gardé en mémoire (lu une fois, puis à chaque
// enregistrement) : l'entrée du menu est calculée à chaque page.
func (c *Console) ipamActif(ctx context.Context) bool {
	switch c.ipamCourant.Load() {
	case 1:
		return false
	case 2:
		return true
	}
	actif := ipam.Actif(ctx, c.db)
	c.retenirIpam(actif)
	return actif
}

func (c *Console) retenirIpam(actif bool) {
	v := int32(1)
	if actif {
		v = 2
	}
	c.ipamCourant.Store(v)
}

// --- Page « Adresses IP » ---------------------------------------------------------------

type ligneReseauIpam struct {
	Prefixe, Lien, Nom, Site string
	IPv6                     bool
	Pct                      int
	Classe                   string // ok, attention, erreur (jauge)
	Utilisees                string // « 62 / 254 », « 38 vues »
	Libres                   string
	Inconnues, Conflits      int
}

type ligneAdresseIpam struct {
	IP, Ancre, Nom, Machine, MAC, Iface, VuePar, Derniere, Note string
	Conflit, Inconnue, Libre                                    bool
}

type signalIpam struct {
	Classe, Etiquette, Texte, Lien string
}

type donneesIpam struct {
	Desactive  bool
	Resume     ipam.Resume
	Reseaux    []ligneReseauIpam
	Hors       int // adresses dans aucun sous-réseau connu
	Signaux    []signalIpam
	Etat       ipam.Etat
	EtatDepuis string
	Reglages   ipam.Reglages
	Sites      []string
	Site, Q    string
	Resultats  []ligneAdresseIpam
	Cherche    bool
}

func (c *Console) pageIpam(q *req) {
	ctx := q.r.Context()
	reg, err := ipam.Lire(ctx, c.db)
	if err != nil || !reg.Actif {
		c.rendreCode(q, http.StatusNotFound, "ipam", "Adresses IP", "ipam", donneesIpam{Desactive: true})
		return
	}
	d := donneesIpam{Reglages: reg, Etat: ipam.LireEtat(ctx, c.db)}
	if d.Etat.Le > 0 {
		d.EtatDepuis = depuis(d.Etat.Le * 1000)
	}
	u := q.r.URL.Query()
	d.Site, d.Q = strings.TrimSpace(u.Get("site")), strings.TrimSpace(u.Get("q"))
	if len(d.Q) > 100 {
		d.Q = d.Q[:100]
	}
	donnees, err := ipam.Charger(ctx, c.db, reg, q.t)
	if err != nil {
		c.journal.Error("adresses IP : lecture", "erreur", err)
		c.rendreCode(q, http.StatusServiceUnavailable, "ipam", "Adresses IP", "ipam", donneesIpam{})
		return
	}
	d.Sites = donnees.Sites()
	d.Resume = donnees.Resume()
	for _, r := range donnees.Reseaux(d.Site) {
		d.Reseaux = append(d.Reseaux, ligneReseau(r))
	}
	d.Hors = len(donnees.HorsReseau())
	for _, s := range donnees.ARegarder() {
		x := signalIpam{Texte: s.Texte}
		if s.Lien != "" {
			x.Lien = "/adresses/reseau?p=" + url.QueryEscape(s.Lien)
		}
		switch s.Genre {
		case "conflit":
			x.Classe, x.Etiquette = "erreur", "conflit"
		case "plein":
			x.Classe, x.Etiquette = "attention", "presque plein"
		default:
			x.Classe, x.Etiquette = "info", "changé"
		}
		d.Signaux = append(d.Signaux, x)
	}
	if d.Q != "" {
		d.Cherche = true
		for _, a := range donnees.Chercher(d.Q) {
			d.Resultats = append(d.Resultats, ligneAdresse(a, q.t))
		}
	}
	c.rendre(q, "ipam", "Adresses IP", "ipam", d)
}

func ligneReseau(r ipam.Reseau) ligneReseauIpam {
	l := ligneReseauIpam{Prefixe: r.Prefixe.String(), Lien: "/adresses/reseau?p=" + url.QueryEscape(r.Prefixe.String()),
		Nom: r.Nom, Site: r.Site, IPv6: r.Taille < 0, Pct: r.Pct, Libres: r.PremieresLibres,
		Inconnues: r.Inconnues, Conflits: r.Conflits}
	switch {
	case r.Taille < 0:
		l.Utilisees = strconv.Itoa(r.Utilisees) + " " + accorder(r.Utilisees, "vue(s)")
	default:
		l.Utilisees = strconv.Itoa(r.Utilisees) + " / " + strconv.Itoa(r.Taille)
	}
	switch {
	case r.Plein:
		l.Classe = "erreur"
	case r.Pct >= 75:
		l.Classe = "attention"
	default:
		l.Classe = "ok"
	}
	return l
}

// vuePar : sources d'une adresse, en clair.
func vuePar(s int) string {
	var p []string
	if s&ipam.SourceAgent != 0 {
		p = append(p, "agent")
	}
	if s&ipam.SourceUniFi != 0 {
		p = append(p, "UniFi (appareil)")
	}
	return strings.Join(p, ", ")
}

func ligneAdresse(a ipam.Adresse, t time.Time) ligneAdresseIpam {
	l := ligneAdresseIpam{IP: a.IP.String(), Ancre: "a-" + strings.NewReplacer(".", "-", ":", "-").Replace(a.IP.String()),
		Nom: a.Nom, Machine: a.Machine, MAC: a.MAC, Iface: a.Iface, VuePar: vuePar(a.Sources), Note: a.Note,
		Conflit: a.Conflit, Inconnue: a.Inconnue(), Libre: a.Libre}
	if t.Sub(a.Derniere) < 10*time.Minute {
		l.Derniere = "à l'instant"
	} else {
		l.Derniere = depuis(a.Derniere.UnixMilli())
	}
	return l
}

// --- Page d'un sous-réseau ----------------------------------------------------------

// celluleIpam : une case du plan (IPv4, /22 à /30).
type celluleIpam struct {
	Classe, Titre, Lien string
}

type donneesIpamReseau struct {
	Prefixe, Nom, NomTrouve, Note, Site string
	Autres                              bool // « adresses hors sous-réseau »
	IPv6                                bool
	Reseau                              ligneReseauIpam
	Cellules                            []celluleIpam
	SansPlan                            string // pourquoi il n'y a pas de plan
	Filtres                             []lienPeriode
	Filtre                              string
	Lignes                              []ligneAdresseIpam
	Libres                              []string // plages libres (filtre « libres »)
	Total                               int
	Page, Pages                         int
	Precedente, Suivante                string
	Retour                              string // adresse de cette page (retour après une note)
}

var filtresIpam = []struct{ Cle, Texte string }{
	{"", "Toutes"}, {"inconnues", "Inconnues"}, {"conflits", "Conflits"}, {"anciennes", "Pas vues depuis 7 j"}, {"libres", "Libres"},
}

func (c *Console) pageIpamReseau(q *req) {
	ctx := q.r.Context()
	reg, err := ipam.Lire(ctx, c.db)
	if err != nil || !reg.Actif {
		c.rendreCode(q, http.StatusNotFound, "ipam", "Adresses IP", "ipam", donneesIpam{Desactive: true})
		return
	}
	u := q.r.URL.Query()
	d := donneesIpamReseau{Filtre: u.Get("f")}
	var as []ipam.Adresse
	var prefixe netip.Prefix
	if u.Get("p") == "autres" {
		d.Autres, d.Prefixe, d.Nom = true, "autres", "Adresses hors sous-réseau"
		donnees, err := ipam.Charger(ctx, c.db, reg, q.t)
		if err != nil {
			c.retour(q, "/adresses", err, "")
			return
		}
		as = donnees.HorsReseau()
	} else {
		p, err := netip.ParsePrefix(u.Get("p"))
		if err != nil {
			c.rendreCode(q, http.StatusNotFound, "introuvable", "Introuvable", "ipam", nil)
			return
		}
		det, err := ipam.LireDetail(ctx, c.db, reg, p, q.t)
		if errors.Is(err, ipam.ErrInconnu) {
			c.rendreCode(q, http.StatusNotFound, "introuvable", "Introuvable", "ipam", nil)
			return
		}
		if err != nil {
			c.retour(q, "/adresses", err, "")
			return
		}
		prefixe, as = p, det.Adresses
		d.Prefixe, d.Nom, d.NomTrouve, d.Note, d.Site = p.String(), det.Nom, det.NomTrouve, det.Note, det.Site
		d.IPv6, d.Reseau = !p.Addr().Is4(), ligneReseau(det.Reseau)
		d.Cellules, d.SansPlan = plan(p, as)
	}
	base := url.Values{"p": {d.Prefixe}}
	for _, f := range filtresIpam {
		if f.Cle == "libres" && (d.Autres || d.IPv6) {
			continue
		}
		v := url.Values{"p": {d.Prefixe}}
		if f.Cle != "" {
			v.Set("f", f.Cle)
		}
		d.Filtres = append(d.Filtres, lienPeriode{Texte: f.Texte, URL: "/adresses/reseau?" + v.Encode(), Actif: f.Cle == d.Filtre})
	}
	if d.Filtre != "" {
		base.Set("f", d.Filtre)
	}
	d.Retour = "/adresses/reseau?" + base.Encode()
	if d.Filtre == "libres" && prefixe.IsValid() {
		d.Libres = plagesLibres(prefixe, as, 50)
		c.rendre(q, "ipam-reseau", d.Nom, "ipam", d)
		return
	}
	var gardees []ipam.Adresse
	for _, a := range as {
		garder := true
		switch d.Filtre {
		case "inconnues":
			garder = a.Inconnue() && !a.Libre
		case "conflits":
			garder = a.Conflit
		case "anciennes":
			garder = q.t.Sub(a.Derniere) > 7*24*time.Hour
		}
		if garder {
			gardees = append(gardees, a)
		}
	}
	d.Total = len(gardees)
	d.Pages = max(1, (d.Total+ipam.ParPage-1)/ipam.ParPage)
	d.Page, _ = strconv.Atoi(u.Get("page"))
	d.Page = min(max(d.Page, 1), d.Pages)
	debut := (d.Page - 1) * ipam.ParPage
	for _, a := range gardees[debut:min(d.Total, debut+ipam.ParPage)] {
		d.Lignes = append(d.Lignes, ligneAdresse(a, q.t))
	}
	if d.Page > 1 {
		base.Set("page", strconv.Itoa(d.Page-1))
		d.Precedente = "/adresses/reseau?" + base.Encode()
	}
	if d.Page < d.Pages {
		base.Set("page", strconv.Itoa(d.Page+1))
		d.Suivante = "/adresses/reseau?" + base.Encode()
	}
	c.rendre(q, "ipam-reseau", d.Nom, "ipam", d)
}

// plan : une case par adresse d'un sous-réseau IPv4 de /22 à /30 (1 024
// cases au plus).
func plan(p netip.Prefix, as []ipam.Adresse) ([]celluleIpam, string) {
	if !p.Addr().Is4() {
		return nil, "Pas de plan pour un réseau IPv6 (trop d'adresses) : la liste montre celles qui ont été vues."
	}
	if p.Bits() < 22 {
		return nil, "Pas de plan au-dessus de 1 024 adresses : la liste montre celles qui ont été vues."
	}
	etat := map[netip.Addr]ipam.Adresse{}
	conflit := map[netip.Addr]bool{}
	for _, a := range as {
		if a.Conflit {
			conflit[a.IP] = true
		}
		if e, ok := etat[a.IP]; !ok || a.Derniere.After(e.Derniere) {
			etat[a.IP] = a
		}
	}
	p = p.Masked()
	n := 1 << (32 - p.Bits())
	out := make([]celluleIpam, 0, n)
	a := p.Addr()
	for i := 0; i < n; i, a = i+1, a.Next() {
		cl := celluleIpam{Titre: a.String() + " : libre"}
		switch e, vu := etat[a]; {
		case p.Bits() <= 30 && (i == 0 || i == n-1):
			cl.Classe, cl.Titre = "r", a.String()+" : réseau / diffusion"
		case conflit[a]:
			cl.Classe, cl.Titre = "x", a.String()+" : conflit"
		case vu && !e.Libre && e.Machine != "":
			cl.Classe, cl.Titre = "m", a.String()+" : "+e.Machine
		case vu && !e.Libre && e.Nom != "":
			cl.Classe, cl.Titre = "c", a.String()+" : "+e.Nom
		case vu && !e.Libre:
			cl.Classe, cl.Titre = "v", a.String()+" : inconnu"
		}
		if _, vu := etat[a]; vu {
			cl.Lien = "#a-" + strings.ReplaceAll(a.String(), ".", "-")
		}
		out = append(out, cl)
	}
	return out, ""
}

// plagesLibres : plages d'adresses libres (« 192.168.10.63 à .99 (37) »),
// n au plus.
func plagesLibres(p netip.Prefix, as []ipam.Adresse, n int) []string {
	if !p.Addr().Is4() {
		return nil
	}
	prises := map[netip.Addr]bool{}
	for _, a := range as {
		if !a.Libre {
			prises[a.IP] = true
		}
	}
	p = p.Masked()
	premiere := p.Addr()
	total := 1 << (32 - p.Bits())
	derniere := premiere
	for i := 1; i < total; i++ {
		derniere = derniere.Next()
	}
	if p.Bits() <= 30 {
		premiere, derniere = premiere.Next(), derniere.Prev()
	}
	var out []string
	for a := premiere; a.IsValid() && a.Compare(derniere) <= 0 && len(out) < n; a = a.Next() {
		if prises[a] {
			continue
		}
		fin, k := a, 1
		for b := a.Next(); b.IsValid() && b.Compare(derniere) <= 0 && !prises[b]; b = b.Next() {
			fin, k = b, k+1
		}
		if fin == a {
			out = append(out, a.String())
		} else {
			out = append(out, a.String()+" à "+fin.String()+" ("+strconv.Itoa(k)+")")
		}
		a = fin
	}
	return out
}

// --- Notes ------------------------------------------------------------------------------

func (c *Console) postIpamNote(q *req) {
	f := champs{q}
	retour := f.texte("retour")
	if !strings.HasPrefix(retour, "/adresses") || strings.HasPrefix(retour, "//") || strings.ContainsAny(retour, "\\\r\n") {
		retour = "/adresses"
	}
	ctx := q.r.Context()
	if !ipam.Actif(ctx, c.db) {
		c.retour(q, "/reglages/adresses-ip", errors.New("adresses IP désactivées"), "")
		return
	}
	cle, err := ipam.CleNote(f.texte("genre"), f.texte("valeur"))
	if err != nil {
		c.retour(q, retour, err, "")
		return
	}
	note, err := ipam.NettoyerNote(f.texte("note"))
	if err != nil {
		c.retour(q, retour, err, "")
		return
	}
	avant := ipam.LireNote(ctx, c.db, cle) // avant la transaction (une seule connexion)
	if avant == note {
		c.retour(q, retour, nil, "note inchangée")
		return
	}
	tx, err := c.db.BeginTx(ctx, nil)
	if err == nil {
		err = errors.Join(ipam.EcrireNote(ctx, tx, cle, note, q.qui(), q.t),
			Auditer(ctx, tx, q.qui(), "ipam_note", cle, avant, note, q.ip.String(), q.t))
		if err == nil {
			err = tx.Commit()
		} else {
			_ = tx.Rollback()
		}
	}
	c.retour(q, retour, err, "note enregistrée")
}

// --- Réglages ---------------------------------------------------------------------------

type donneesIpamReglages struct {
	ipam.Reglages
	Etat       ipam.Etat
	EtatDepuis string
}

func (c *Console) pageIpamReglages(q *req) {
	ctx := q.r.Context()
	reg, err := ipam.Lire(ctx, c.db)
	if err != nil {
		c.flash(q, "", err.Error())
	}
	d := donneesIpamReglages{Reglages: reg, Etat: ipam.LireEtat(ctx, c.db)}
	if d.Etat.Le > 0 {
		d.EtatDepuis = depuis(d.Etat.Le * 1000)
	}
	c.rendre(q, "ipam-reglages", "Adresses IP", "reglages", d)
}

func (c *Console) postIpamReglages(q *req) {
	ctx := q.r.Context()
	f := champs{q}
	avant, _ := ipam.Lire(ctx, c.db) // avant la transaction (une seule connexion)
	r := ipam.Defaut()
	if f.texte("action") != "defaut" {
		var errs []error
		r = ipam.Reglages{Actif: f.coche("actif"), Agents: f.coche("agents"), UniFi: f.coche("unifi"),
			LibreJours: f.entier("libre_jours", &errs), PleinPct: f.entier("plein_pct", &errs), HistoriqueJours: f.entier("historique_jours", &errs)}
		if len(errs) > 0 {
			c.retour(q, "/reglages/adresses-ip", errors.Join(errs...), "")
			return
		}
	} else {
		r.Actif = avant.Actif // « Valeurs par défaut » n'active ni ne coupe
	}
	if err := r.Valider(); err != nil {
		c.retour(q, "/reglages/adresses-ip", err, "")
		return
	}
	b, _ := json.Marshal(r)
	a, _ := json.Marshal(avant)
	tx, err := c.db.BeginTx(ctx, nil)
	if err == nil {
		err = errors.Join(ecrireReglage(ctx, tx, ipam.Cle, string(b), q.qui(), q.t),
			Auditer(ctx, tx, q.qui(), "reglages_ipam", ipam.Cle, string(a), string(b), q.ip.String(), q.t))
		if err == nil {
			err = tx.Commit()
		} else {
			_ = tx.Rollback()
		}
	}
	if err == nil {
		c.retenirIpam(r.Actif)
		// Activé ou coupé : les agents relisent leur configuration tout de
		// suite (préfixe et MAC envoyés ou non).
		if r.Actif != avant.Actif {
			flotte.SignalerConfig()
		}
	}
	message := "réglages des adresses IP enregistrés"
	switch {
	case r.Actif && !avant.Actif:
		message = "adresses IP activées : premier relevé dans les 5 minutes"
	case !r.Actif && avant.Actif:
		message = "adresses IP désactivées : les agents n'envoient plus le préfixe ni la MAC"
	}
	c.retour(q, "/reglages/adresses-ip", err, message)
}
