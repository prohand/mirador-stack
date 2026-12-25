// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/dnspublic"
	"mirador-stack/internal/server/mailcow"
	"mirador-stack/internal/server/secrets"
)

// Page « Messagerie » (SPEC § 375) : les mails passés par un serveur mailcow,
// sa file d'attente, sa quarantaine et ce qu'il bloque. Lecture seule : rien
// n'est changé dans mailcow. Administrateurs seulement (adresses et sujets).

const (
	cheminMail         = "/mail"
	cheminMailReglages = "/mail?vue=reglages"

	parPageMail   = 50
	boitesMontres = 30
)

var ongletsMail = []ongletCyber{{"", "Messages"}, {"file", "File d'attente"}, {"quarantaine", "Quarantaine"},
	{"protection", "Protection"}, {"etat", "État"}, {"reglages", "Réglages"}}

// etatMail : état d'un message, avec son nom et sa couleur.
type etatMail struct{ Cle, Nom, Classe string }

var etatsMail = []etatMail{{mailcow.Livre, "livré", "ok"}, {mailcow.Spam, "indésirable", "attention"},
	{mailcow.Attente, "en attente", "attention"}, {mailcow.Rejete, "refusé", "erreur"}, {mailcow.Echec, "pas livré", "erreur"},
	{mailcow.Reporte, "remis à plus tard", ""}, {mailcow.EnCours, "en cours", ""}}

func etatMailDe(cle string) etatMail {
	for _, e := range etatsMail {
		if e.Cle == cle {
			return e
		}
	}
	return etatMail{Cle: cle, Nom: cle}
}

// statutsMail : réponses de Postfix pour un destinataire.
var statutsMail = map[string]etatMail{"sent": {"", "livré", "ok"}, "deferred": {"", "en attente", "attention"},
	"bounced": {"", "pas livré", "erreur"}, "expired": {"", "abandonné", "erreur"}, "deliverable": {"", "adresse valable", "ok"}, "undeliverable": {"", "adresse refusée", "erreur"}}

type ligneMail struct {
	*mailcow.Message
	E etatMail
}

// Vers : premier destinataire, Autres : combien d'autres.
func (l ligneMail) Vers() string {
	if len(l.Dest) == 0 {
		return ""
	}
	return l.Dest[0].Adresse
}
func (l ligneMail) Autres() int { return len(l.Dest) - 1 }

type destMail struct {
	mailcow.Destinataire
	E etatMail
}

type tuileMail struct {
	etatMail
	N    int
	Lien string
}

type filtresMail struct {
	Periode, Texte, Etat, Sens, Compte string
	Avant                              int64
}

type domaineMail struct {
	Nom string
	dnspublic.Domaine
	Connu bool
}

type donneesMail struct {
	Vue     string
	Onglets []ongletCyber
	Pret    bool // un serveur est réglé
	R       mailcow.Reglage
	E       mailcow.Etat
	Lu      int64 // dernière lecture réussie

	F         filtresMail
	Periodes  []string
	Etats     []etatMail
	Tuiles    []tuileMail
	Total     int
	Lignes    []ligneMail
	Dessin    histogramme
	Suite     string // page suivante
	Filtre    bool
	Refus     []mailcow.Refus
	NbRefus   int
	Envois    []mailcow.Envoi
	Boites    []mailcow.Boite
	NbBoites  int
	Domaines  []domaineMail
	Un        ligneMail
	Dest      []destMail
	LienLogs  string
	JoursMax  int
	Arretes   int // conteneurs arrêtés
	AvecSujet bool
}

func (d donneesMail) lien(quoi, valeur string) string {
	v := url.Values{}
	for k, x := range map[string]string{"q": d.F.Texte, "etat": d.F.Etat, "sens": d.F.Sens, "compte": d.F.Compte, "periode": d.F.Periode} {
		if k == quoi {
			x = valeur
		}
		if x != "" && !(k == "periode" && x == "24h") {
			v.Set(k, x)
		}
	}
	if quoi == "avant" {
		v.Set(quoi, valeur)
	}
	if len(v) == 0 {
		return cheminMail
	}
	return cheminMail + "?" + v.Encode()
}

var periodesMail = map[string]time.Duration{"1h": time.Hour, "24h": 24 * time.Hour, "7j": 7 * 24 * time.Hour, "30j": 30 * 24 * time.Hour}

func (c *Console) baseMail(q *req) (d donneesMail, ok bool) {
	if c.opt.Mailcow == nil {
		http.NotFound(q.w, q.r)
		return d, false
	}
	var err error
	if d.R, err = mailcow.LireReglage(q.r.Context(), c.db); err != nil {
		c.journal.Error("messagerie : réglage", "erreur", err)
	}
	d.R.Cle = "" // jamais dans une page
	d.Pret, d.E, d.JoursMax, d.AvecSujet = d.R.Adresse != "", c.opt.Mailcow.Etat(), mailcow.JoursMax, !d.R.SansSujet
	if !d.E.Le.IsZero() {
		d.Lu = d.E.Le.Unix()
	}
	d.Onglets = ongletsMail
	return d, true
}

// pageMail : GET /mail.
func (c *Console) pageMail(q *req) {
	d, ok := c.baseMail(q)
	if !ok {
		return
	}
	v := q.r.URL.Query()
	d.Vue = v.Get("vue")
	if !slices.ContainsFunc(ongletsMail, func(o ongletCyber) bool { return o.Cle == d.Vue }) {
		d.Vue = ""
	}
	if !d.Pret {
		d.Vue = "reglages" // rien à montrer
	}
	ctx, err := q.r.Context(), error(nil)
	switch d.Vue {
	case "":
		err = c.messagesMail(q, &d)
	case "protection":
		if d.Refus, d.NbRefus, err = c.opt.Mailcow.ListeRefus(ctx, q.t.Add(-7*24*time.Hour), 50); err == nil {
			d.Envois, err = c.opt.Mailcow.Envois(ctx, q.t.Add(-24*time.Hour), 50)
		}
	case "etat":
		d.NbBoites, d.Boites = len(d.E.Boites), d.E.Boites
		if len(d.Boites) > boitesMontres && v.Get("boites") != "toutes" {
			d.Boites = d.Boites[:boitesMontres]
		}
		for _, x := range d.E.Conteneurs {
			if x.Etat != "running" {
				d.Arretes++
			}
		}
		d.Domaines = c.domainesMail(ctx, d.E)
	}
	if err != nil {
		c.journal.Error("messagerie", "erreur", err)
		http.Error(q.w, q.T("Erreur interne : voir les logs du serveur."), http.StatusInternalServerError)
		return
	}
	c.rendre(q, "mail", "Messagerie", "mail", d)
}

func (c *Console) domainesMail(ctx context.Context, e mailcow.Etat) (out []domaineMail) {
	r, err := dnspublic.Lire(ctx, c.db)
	if err != nil {
		c.journal.Warn("messagerie : domaines", "erreur", err)
	}
	for nom := range e.Domaines {
		x, connu := r.Domaines[nom]
		out = append(out, domaineMail{nom, x, connu})
	}
	slices.SortFunc(out, func(a, b domaineMail) int { return strings.Compare(a.Nom, b.Nom) })
	return out
}

func (c *Console) messagesMail(q *req, d *donneesMail) error {
	ctx, v := q.r.Context(), q.r.URL.Query()
	court := func(k string, n int) string {
		s := strings.TrimSpace(v.Get(k))
		if len(s) > n {
			return ""
		}
		return s
	}
	d.F = filtresMail{Periode: v.Get("periode"), Texte: court("q", 200), Etat: v.Get("etat"), Sens: v.Get("sens"), Compte: court("compte", 254)}
	d.F.Avant, _ = strconv.ParseInt(v.Get("avant"), 10, 64)
	if _, ok := periodesMail[d.F.Periode]; !ok {
		d.F.Periode = "24h"
	}
	if !slices.ContainsFunc(etatsMail, func(e etatMail) bool { return e.Cle == d.F.Etat }) {
		d.F.Etat = ""
	}
	if d.F.Sens != "recus" && d.F.Sens != "envoyes" {
		d.F.Sens = ""
	}
	d.Periodes, d.Etats = []string{"1h", "24h", "7j"}, etatsMail
	if d.R.Jours > 7 {
		d.Periodes = append(d.Periodes, "30j")
	}
	d.Filtre = d.F.Texte+d.F.Etat+d.F.Sens+d.F.Compte != ""
	duree := int64(periodesMail[d.F.Periode] / time.Second)
	pas := duree / histoBarres
	fin := (q.t.Unix()/60 + 1) * 60
	debut := fin - duree
	f := mailcow.Filtre{Debut: debut, Texte: d.F.Texte, Etat: d.F.Etat, Sens: d.F.Sens, Compte: d.F.Compte, Avant: d.F.Avant, Max: parPageMail}
	l, encore, err := c.opt.Mailcow.Lister(ctx, f)
	if err != nil {
		return err
	}
	for _, m := range l {
		d.Lignes = append(d.Lignes, ligneMail{m, etatMailDe(m.Etat)})
	}
	if encore {
		d.Suite = d.lien("avant", strconv.FormatInt(l[len(l)-1].ID, 10))
	}
	par, tr, err := c.opt.Mailcow.Comptes(ctx, f, fin, pas)
	if err != nil {
		return err
	}
	for _, n := range par {
		d.Total += n
	}
	for _, e := range etatsMail[:5] {
		d.Tuiles = append(d.Tuiles, tuileMail{e, par[e.Cle], d.lien("etat", e.Cle)})
	}
	compte := make([][3]int, histoBarres)
	for i, x := range tr[:min(len(tr), histoBarres)] {
		compte[i] = [3]int{x.Livres, x.Autres, x.Refuses}
	}
	lg := langueRequete(q.r)
	d.Dessin = dessinerHistogramme(lg, compte, debut*1000, fin*1000, fuseau.Load())
	for i := range d.Dessin.Barres { // « ligne(s), erreur(s) » : mots des logs
		b := &d.Dessin.Barres[i]
		quand, _, _ := strings.Cut(b.Titre, deuxPointsOutils(lg))
		b.Titre = quand + deuxPointsOutils(lg) + accorderTexteL(lg, i18n.Tf(lg, "%d livré(s)", b.Autres))
		if b.Avertissements > 0 {
			b.Titre += ", " + accorderTexteL(lg, i18n.Tf(lg, "%d indésirable(s) ou en attente", b.Avertissements))
		}
		if b.Erreurs > 0 {
			b.Titre += ", " + accorderTexteL(lg, i18n.Tf(lg, "%d refusé(s) ou pas livré(s)", b.Erreurs))
		}
	}
	return nil
}

// Tous : tuile qui retire le filtre d'état.
func (d donneesMail) Tous() string { return d.lien("etat", "") }

// LienCompte : ce qu'un compte a envoyé.
func (d donneesMail) LienCompte(compte string) string {
	return cheminMail + "?" + url.Values{"compte": {compte}}.Encode()
}

// pageMessage : GET /mail/message/{id}.
func (c *Console) pageMessage(q *req) {
	d, ok := c.baseMail(q)
	if !ok {
		return
	}
	id, _ := strconv.ParseInt(q.r.PathValue("id"), 10, 64)
	m, err := c.opt.Mailcow.Un(q.r.Context(), id)
	if err != nil {
		c.journal.Error("messagerie", "erreur", err)
	}
	if m == nil {
		http.NotFound(q.w, q.r)
		return
	}
	d.Un = ligneMail{m, etatMailDe(m.Etat)}
	for _, x := range m.Dest {
		e, connu := statutsMail[x.Statut]
		if !connu {
			e = etatMail{Nom: x.Statut}
		}
		d.Dest = append(d.Dest, destMail{x, e})
	}
	if m.Qid != "" {
		d.LienLogs = "/logs?" + url.Values{"q": {`"` + m.Qid + `"`}, "periode": {"7j"}}.Encode()
	}
	c.rendre(q, "mail-message", "Message", "mail", d)
}

// PageIP : la page « Adresse IP » sait montrer cette adresse.
func (d donneesMail) PageIP(s string) bool {
	a, err := netip.ParseAddr(s)
	return err == nil && !a.IsPrivate() && !a.IsLoopback()
}

// postMail : POST /mail (réglages).
func (c *Console) postMail(q *req) {
	if c.opt.Mailcow == nil {
		http.NotFound(q.w, q.r)
		return
	}
	f := champs{q}
	switch f.texte("action") {
	case "relire":
		c.opt.Mailcow.Demander()
		c.retour(q, cheminMail, nil, "lecture demandée : résultat dans quelques secondes")
	case "enregistrer":
		version, err := c.reglerMail(q, f)
		ok := "serveur mailcow enregistré : première lecture dans la minute"
		if version != "" {
			ok = "serveur mailcow " + version + " enregistré : première lecture dans la minute"
		}
		c.retour(q, cheminMailReglages, err, ok)
	case "retirer":
		err := c.ecrireReglageAudite(q.r.Context(), mailcow.CleReglage, `{}`, "mailcow_retire", "", q)
		if err == nil {
			c.opt.Mailcow.Prevenir(false)
		}
		c.retour(q, cheminMailReglages, err, "serveur mailcow retiré : messages gardés ici effacés")
	default:
		c.retour(q, cheminMailReglages, errors.New("action inconnue"), "")
	}
}

func (c *Console) reglerMail(q *req, f champs) (version string, err error) {
	ctx := q.r.Context()
	avant, err := mailcow.LireReglage(ctx, c.db)
	if err != nil {
		return "", err
	}
	n := mailcow.Reglage{Actif: true, SansSujet: !f.coche("sujets"), Cle: avant.Cle}
	if n.Adresse, err = mailcow.Adresse(f.texte("adresse")); err != nil {
		return "", err
	}
	if n.Jours, err = strconv.Atoi(f.texte("jours")); err != nil || n.Jours < 1 || n.Jours > mailcow.JoursMax {
		return "", errors.New("conservation : entre 1 et 30 jours")
	}
	cle := f.texte("cle_api")
	switch {
	case len(cle) > 200 || strings.ContainsFunc(cle, func(r rune) bool { return r <= ' ' || r > '~' }):
		return "", errors.New("clé de l'API : lettres, chiffres et tirets seulement")
	case cle != "":
		if n.Cle, err = secrets.Chiffrer(c.opt.Cle, mailcow.UsageCle, cle); err != nil {
			return "", err
		}
	case avant.Cle == "":
		return "", errors.New("clé de l'API à saisir")
	case n.Adresse != avant.Adresse: // sinon elle partirait chez un autre
		return "", errors.New("adresse changée : saisir aussi la clé de l'API")
	default:
		if cle, err = secrets.Dechiffrer(c.opt.Cle, mailcow.UsageCle, avant.Cle); err != nil {
			return "", errors.New("clé de l'API illisible : la saisir à nouveau")
		}
	}
	essai, fin := context.WithTimeout(ctx, 20*time.Second)
	defer fin()
	if version, err = c.opt.Mailcow.Essayer(essai, n.Adresse, cle); err != nil {
		return "", err
	}
	b, err := json.Marshal(n) // #nosec G117 -- clé chiffrée
	if err == nil {
		err = c.ecrireReglageAudite(ctx, mailcow.CleReglage, string(b), "mailcow_regle", n.Adresse, q)
	}
	if err == nil {
		c.opt.Mailcow.Prevenir(true)
	}
	return version, err
}
