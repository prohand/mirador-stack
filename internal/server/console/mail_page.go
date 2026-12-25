// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"cmp"
	"context"
	"encoding/csv"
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
	maxCSVMail    = 10_000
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
	"bounced": {"", "pas livré", "erreur"}, "expired": {"", "abandonné", "erreur"}, "deliverable": {"", "adresse valable", "ok"}, "undeliverable": {"", "adresse refusée", "erreur"},
	"retire": {"", "retiré de la file", "erreur"}}

// sensMail : d'où vient un message. La clé est aussi celle du filtre.
var sensMail = []etatMail{{mailcow.Recu, "reçu", ""}, {mailcow.Envoye, "envoyé", "info"}, {mailcow.Interne, "interne", ""}}

type ligneMail struct {
	*mailcow.Message
	E, S etatMail
}

func ligneMailDe(m *mailcow.Message) ligneMail {
	l := ligneMail{Message: m, E: etatMailDe(m.Etat)}
	for _, x := range sensMail {
		if x.Cle == m.Sens {
			l.S = x
		}
	}
	return l
}

// Vers : premier destinataire, tel que l'expéditeur l'a écrit (alias), Autres :
// combien d'autres.
func (l ligneMail) Vers() string {
	if len(l.Dest) == 0 {
		return ""
	}
	return cmp.Or(l.Dest[0].Alias, l.Dest[0].Adresse)
}
func (l ligneMail) Autres() int { return len(l.Dest) - 1 }

// Bilan : bandeau du message, ce qui lui est arrivé.
type bilanMail struct{ Classe, Titre, Raison string }

func bilanMailDe(lg i18n.Langue, m *mailcow.Message) (b bilanMail) {
	b.Classe = etatMailDe(m.Etat).Classe
	raison := func(statuts ...string) string {
		for _, d := range m.Dest {
			if slices.Contains(statuts, d.Statut) {
				return d.Reponse
			}
		}
		return ""
	}
	livre := func() string {
		switch {
		case len(m.Dest) > 1:
			return i18n.Tf(lg, "Livré à %d destinataires", max(len(m.Dest), m.NbDest))
		case len(m.Dest) == 1 && m.Dest[0].Dossier != "":
			return i18n.Tf(lg, "Livré dans le dossier « %s »", m.Dest[0].Dossier)
		case m.Sens == mailcow.Envoye:
			return i18n.T(lg, "Accepté par le serveur du destinataire")
		}
		return i18n.T(lg, "Livré dans la boîte")
	}
	switch m.Etat {
	case mailcow.Livre:
		b.Titre = livre()
	case mailcow.Spam:
		b.Titre, b.Raison = livre(), i18n.T(lg, "marqué comme indésirable")
	case mailcow.Attente:
		b.Titre, b.Raison = i18n.T(lg, "En attente, mailcow réessaie seul"), raison("deferred")
	case mailcow.Echec:
		b.Titre, b.Raison = i18n.T(lg, "Pas livré"), raison("bounced", "expired", "undeliverable", "retire")
	case mailcow.Rejete:
		b.Titre, b.Raison = i18n.T(lg, "Refusé"), m.Raison
	case mailcow.Reporte:
		b.Titre, b.Raison = i18n.T(lg, "Remis à plus tard : l'expéditeur doit réessayer"), m.Raison
	default:
		b.Titre = i18n.T(lg, "En cours")
	}
	return b
}

type destMail struct {
	mailcow.Destinataire
	E etatMail
}

// journalMail : ligne de journal, avec son programme court (« postfix »).
type journalMail struct {
	mailcow.Ligne
	Famille string
}

// choixMail : un choix de la colonne de filtres, avec son nombre.
type choixMail struct {
	etatMail
	N    int
	Lien string
	Pris bool
}

type groupeMail struct {
	Nom   string
	Choix []choixMail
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
	Groupes   []groupeMail
	Total     int
	CSV       string
	Ouvert    int64 // message montré à droite
	Panneau   bool  // fragment de la page, avec son titre
	Bilan     bilanMail
	Journal   []journalMail
	Familles  []string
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

// parametres : filtres de la page, l'un d'eux remplacé.
func (d donneesMail) parametres(quoi, valeur string) string {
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
		return ""
	}
	return "?" + v.Encode()
}

func (d donneesMail) lien(quoi, valeur string) string { return cheminMail + d.parametres(quoi, valeur) }

// periodesMail : de la plus courte à la plus longue.
var periodesMail = []struct {
	Cle, Nom string
	Duree    int64 // s
}{{"1h", "1 heure", 3600}, {"24h", "24 heures", 86400}, {"7j", "7 jours", 7 * 86400}, {"30j", "30 jours", 30 * 86400}}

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
	if d.E.SansDossiers {
		d.E.Partiels = append(slices.Clone(d.E.Partiels), "dossiers d'arrivée")
	}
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

// filtreMail lit les filtres de l'adresse. debuts : un par période proposée.
func (c *Console) filtreMail(q *req, d *donneesMail) (f mailcow.Filtre, debuts []int64, fin int64) {
	v := q.r.URL.Query()
	court := func(k string, n int) string {
		s := strings.TrimSpace(v.Get(k))
		if len(s) > n {
			return ""
		}
		return s
	}
	connu := func(k string, l []etatMail) string {
		if slices.ContainsFunc(l, func(e etatMail) bool { return e.Cle == v.Get(k) }) {
			return v.Get(k)
		}
		return ""
	}
	d.F = filtresMail{Periode: "24h", Texte: court("q", 200), Etat: connu("etat", etatsMail), Sens: connu("sens", sensMail), Compte: court("compte", 254)}
	d.F.Avant, _ = strconv.ParseInt(v.Get("avant"), 10, 64)
	d.Filtre = d.F.Texte+d.F.Etat+d.F.Sens+d.F.Compte != ""
	fin = (q.t.Unix()/60 + 1) * 60
	f = mailcow.Filtre{Debut: fin - 86400, Texte: d.F.Texte, Etat: d.F.Etat, Sens: d.F.Sens, Compte: d.F.Compte, Avant: d.F.Avant, Max: parPageMail}
	for _, p := range periodesMail {
		if p.Cle == "30j" && d.R.Jours <= 7 { // rien d'aussi vieux
			break
		}
		if p.Cle == v.Get("periode") {
			d.F.Periode, f.Debut = p.Cle, fin-p.Duree
		}
		debuts = append(debuts, fin-p.Duree)
	}
	return f, debuts, fin
}

func (c *Console) messagesMail(q *req, d *donneesMail) error {
	ctx := q.r.Context()
	f, debuts, fin := c.filtreMail(q, d)
	debut, pas := f.Debut, (fin-f.Debut)/histoBarres
	l, encore, err := c.opt.Mailcow.Lister(ctx, f)
	if err != nil {
		return err
	}
	for _, m := range l {
		d.Lignes = append(d.Lignes, ligneMailDe(m))
	}
	if encore {
		d.Suite = d.lien("avant", strconv.FormatInt(l[len(l)-1].ID, 10))
	}
	n, err := c.opt.Mailcow.Compter(ctx, f, debuts, fin, pas)
	if err != nil {
		return err
	}
	d.Total, d.CSV = n.SurLaPeriode, "/mail.csv"+d.parametres("", "")
	etats := groupeMail{"État", []choixMail{{etatMail{Nom: "tous les messages"}, n.TousEtats, d.lien("etat", ""), d.F.Etat == ""}}}
	for i, e := range etatsMail {
		if i < 5 || n.Etats[e.Cle] > 0 || d.F.Etat == e.Cle {
			etats.Choix = append(etats.Choix, choixMail{e, n.Etats[e.Cle], d.lien("etat", e.Cle), d.F.Etat == e.Cle})
		}
	}
	sens := groupeMail{"Sens", []choixMail{{etatMail{Nom: "tous les sens"}, n.TousSens, d.lien("sens", ""), d.F.Sens == ""}}}
	for _, e := range sensMail {
		sens.Choix = append(sens.Choix, choixMail{e, n.Sens[e.Cle], d.lien("sens", e.Cle), d.F.Sens == e.Cle})
	}
	periodes := groupeMail{Nom: "Période"}
	for i, x := range n.Durees {
		p := periodesMail[i]
		periodes.Choix = append(periodes.Choix, choixMail{etatMail{Nom: p.Nom}, x, d.lien("periode", p.Cle), d.F.Periode == p.Cle})
	}
	d.Groupes = []groupeMail{etats, sens, periodes}
	if id, _ := strconv.ParseInt(q.r.URL.Query().Get("message"), 10, 64); id > 0 {
		trouve, err := c.unMessage(q, d, id)
		if err != nil {
			return err
		}
		if trouve {
			d.Ouvert, d.Panneau = id, true
		}
	}
	tr := n.Tranches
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

// Retour : la liste, sans le message ouvert.
func (d donneesMail) Retour() string { return d.lien("", "") }

// SansCompte : la liste, pour toutes les boîtes.
func (d donneesMail) SansCompte() string { return d.lien("compte", "") }

// LienCompte : ce qu'un compte a envoyé.
func (d donneesMail) LienCompte(compte string) string {
	return cheminMail + "?" + url.Values{"compte": {compte}}.Encode()
}

// unMessage remplit ce que le détail montre.
func (c *Console) unMessage(q *req, d *donneesMail, id int64) (bool, error) {
	ctx := q.r.Context()
	m, err := c.opt.Mailcow.Un(ctx, id)
	if err != nil || m == nil {
		return false, err
	}
	lignes, err := c.opt.Mailcow.Lignes(ctx, id)
	if err != nil {
		return false, err
	}
	d.Un, d.Bilan = ligneMailDe(m), bilanMailDe(q.l, m)
	for _, x := range m.Dest {
		e, connu := statutsMail[x.Statut]
		if !connu {
			e = etatMail{Nom: x.Statut}
		}
		d.Dest = append(d.Dest, destMail{x, e})
	}
	for _, x := range lignes {
		famille, _, _ := strings.Cut(x.Programme, "/")
		d.Journal = append(d.Journal, journalMail{x, famille})
		if !slices.Contains(d.Familles, famille) {
			d.Familles = append(d.Familles, famille)
		}
	}
	if m.Qid != "" {
		d.LienLogs = "/logs?" + url.Values{"q": {`"` + m.Qid + `"`}, "periode": {"7j"}}.Encode()
	}
	return true, nil
}

// pageMessage : GET /mail/message/{id}. Demandé par le script : le détail
// seul, pour la colonne de droite.
func (c *Console) pageMessage(q *req) {
	d, ok := c.baseMail(q)
	if !ok {
		return
	}
	id, _ := strconv.ParseInt(q.r.PathValue("id"), 10, 64)
	trouve, err := c.unMessage(q, &d, id)
	if err != nil {
		c.journal.Error("messagerie", "erreur", err)
	}
	if !trouve {
		http.NotFound(q.w, q.r)
		return
	}
	if q.r.Header.Get("X-Requested-With") == "mirador" {
		d.Panneau = true
		q.w.Header().Set("Cache-Control", "no-store")
		c.gab(q.l).executer(q.w, http.StatusOK, "mail-message-fragment", Page{D: d})
		return
	}
	c.rendre(q, "mail-message", "Message", "mail", d)
}

// csvMail : GET /mail.csv, les messages de la page avec les mêmes filtres.
func (c *Console) csvMail(q *req) {
	d, ok := c.baseMail(q)
	if !ok {
		return
	}
	f, _, _ := c.filtreMail(q, &d)
	f.Avant, f.Max = 0, maxCSVMail
	l, _, err := c.opt.Mailcow.Lister(q.r.Context(), f)
	if err != nil {
		c.journal.Error("messagerie", "erreur", err)
		http.Error(q.w, q.T("Erreur interne : voir les logs du serveur."), http.StatusInternalServerError)
		return
	}
	q.w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	q.w.Header().Set("Content-Disposition", `attachment; filename="mirador-messages.csv"`)
	q.w.Header().Set("Cache-Control", "no-store")
	w := csv.NewWriter(q.w)
	_ = w.Write([]string{"date", "sens", "de", "a", "boites", "sujet", "etat", "score", "taille", "ip", "dossiers", "numero", "message_id"})
	for _, m := range l {
		x := ligneMailDe(m)
		var vers, boites, dossiers []string
		for _, r := range m.Dest {
			vers, boites = append(vers, cmp.Or(r.Alias, r.Adresse)), append(boites, r.Adresse)
			if r.Dossier != "" {
				dossiers = append(dossiers, r.Dossier)
			}
		}
		_ = w.Write([]string{time.Unix(m.T, 0).In(fuseau.Load()).Format("2006-01-02 15:04:05"), q.T(x.S.Nom), csvSur(m.Expediteur), csvSur(strings.Join(vers, " ")), csvSur(strings.Join(boites, " ")),
			csvSur(m.Sujet), q.T(x.E.Nom), strconv.FormatFloat(m.Score, 'f', 1, 64), strconv.FormatInt(m.Taille, 10), m.IP, csvSur(strings.Join(dossiers, " | ")), m.Qid, csvSur(m.MsgID)})
	}
	w.Flush()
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
