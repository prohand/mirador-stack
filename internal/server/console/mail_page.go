// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"cmp"
	"context"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/dnspublic"
	"mirador-stack/internal/server/messagerie"
)

// Page « Messagerie » (SPEC § 375) : les mails passés par un serveur mailcow,
// sa file d'attente, sa quarantaine et ce qu'il bloque. Lecture seule : rien
// n'est changé dans messagerie. Administrateurs seulement (adresses et sujets).

const (
	cheminMail         = "/mail"
	cheminMailReglages = "/mail?vue=reglages"

	parPageMail   = 50
	boitesMontres = 50
	maxCSVMail    = 10_000
)

var ongletsMail = []ongletCyber{{"", "Messages"}, {"graphiques", "Graphiques"}, {"file", "File d'attente"}, {"quarantaine", "Quarantaine"},
	{"protection", "Protection"}, {"boites", "Boîtes"}, {"rapports", "Rapports"}, {"etat", "État"}, {"reglages", "Réglages"}}

// etatMail : état d'un message, avec son nom et sa couleur.
type etatMail struct{ Cle, Nom, Classe string }

var etatsMail = []etatMail{{messagerie.Livre, "livré", "ok"}, {messagerie.Spam, "indésirable", "attention"},
	{messagerie.Attente, "en attente", "attention"}, {messagerie.Rejete, "refusé", "erreur"}, {messagerie.Echec, "pas livré", "erreur"},
	{messagerie.Reporte, "remis à plus tard", ""}, {messagerie.EnCours, "en cours", ""}, {messagerie.Inconnu, "suite inconnue", ""}}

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
var sensMail = []etatMail{{messagerie.Recu, "reçu", ""}, {messagerie.Envoye, "envoyé", "info"}, {messagerie.Interne, "interne", ""}}

type ligneMail struct {
	*messagerie.Message
	E, S etatMail
}

func ligneMailDe(m *messagerie.Message) ligneMail {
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

func bilanMailDe(lg i18n.Langue, m *messagerie.Message) (b bilanMail) {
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
		case m.Sens == messagerie.Envoye:
			return i18n.T(lg, "Accepté par le serveur du destinataire")
		}
		return i18n.T(lg, "Livré dans la boîte")
	}
	switch m.Etat {
	case messagerie.Livre:
		b.Titre = livre()
	case messagerie.Spam:
		b.Titre, b.Raison = livre(), i18n.T(lg, "marqué comme indésirable")
	case messagerie.Attente:
		b.Titre, b.Raison = i18n.T(lg, "En attente, le serveur réessaie seul"), raison("deferred")
	case messagerie.Echec:
		b.Titre, b.Raison = i18n.T(lg, "Pas livré"), raison("bounced", "expired", "undeliverable", "retire")
	case messagerie.Rejete:
		b.Titre, b.Raison = i18n.T(lg, "Refusé"), m.Raison
	case messagerie.Reporte:
		b.Titre, b.Raison = i18n.T(lg, "Remis à plus tard : l'expéditeur doit réessayer"), m.Raison
	case messagerie.Inconnu:
		b.Titre, b.Raison = i18n.T(lg, "Suite inconnue"), i18n.T(lg, "Le journal du serveur ne dit rien de plus : ce mail date sans doute d'avant la première lecture de Mirador.")
	default:
		b.Titre = i18n.T(lg, "En cours")
	}
	return b
}

type destMail struct {
	messagerie.Destinataire
	E      etatMail
	Suites []suiteMail // règles de tri de la boîte (SPEC § 477)
}

// journalMail : ligne de journal, avec son programme court (« postfix »).
type journalMail struct {
	messagerie.Ligne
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
	Periode, Texte, Sens, Compte string
	Etats                        []string // plusieurs à la fois
	Du, Au                       string   // dates choisies (période « dates »)
	Avant                        int64
}

type domaineMail struct {
	Nom string
	dnspublic.Domaine
	Connu bool
}

// serveurMail : un choix en haut de la page.
type serveurMail struct {
	ID, Nom, Genre, Lien string
	Pris, EnPanne        bool
}

type donneesMail struct {
	Vue      string
	Onglets  []ongletCyber
	Pret     bool // un serveur est réglé
	Eteinte  bool // éteinte par son interrupteur
	R        messagerie.Reglage
	E        messagerie.Etat
	Lu       int64 // dernière lecture réussie
	Serveurs []serveurMail
	suivi    *messagerie.Suivi
	Mailcow  bool
	Actions  bool // clé d'écriture saisie
	NomGenre string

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
	Un        ligneMail
	Dest      []destMail
	LienLogs  string
	JoursMax  int
	Arretes   int // conteneurs arrêtés
	AvecSujet bool
	Domaines  []domaineMail
	Changes   []changementDNS // du DNS de ces domaines, 30 jours

	X        detailMail // onglets du message ouvert
	Fragment bool       // la liste seule, redemandée par la page

	P protectionMail
	B boitesMail
	G reglagesMail
	T rapportsMail
	Q quarantaineMail
	V []serveurVu // onglet État (SPEC § 475)
	// OngletEtat : ce qui est à corriger dans l'onglet État (SPEC § 596).
	OngletEtat pastilleOnglet
	// Envoi : adresses qui envoient vraiment (§ 480) ; Auto : § 481.
	Envoi []adresseVue
	Auto  []reglageAuto
	H     graphiquesMail // SPEC § 482
	// AVous : adresses que mirador ne propose pas de bloquer, avec leur nom (§ 483).
	AVous map[string]string
	L     listeMail // SPEC § 484
}

type changementDNS struct {
	dnspublic.Changement
	Domaine string
}

func (d donneesMail) valeurs() url.Values {
	v := url.Values{}
	if len(d.Serveurs) > 1 {
		v.Set("serveur", d.R.ID)
	}
	return v
}

// LienVue : un autre onglet, pour le même serveur.
func (d donneesMail) LienVue(vue string) string {
	v := d.valeurs()
	if vue != "" {
		v.Set("vue", vue)
	}
	return avecValeurs(cheminMail, v)
}

func avecValeurs(chemin string, v url.Values) string {
	if len(v) == 0 {
		return chemin
	}
	return chemin + "?" + v.Encode()
}

// LienMessage : la page d'un message.
func (d donneesMail) LienMessage(id int64) string {
	return avecValeurs("/mail/message/"+strconv.FormatInt(id, 10), d.valeurs())
}

// parametres : filtres de la page, l'un d'eux remplacé.
func (d donneesMail) parametres(quoi string, valeur ...string) url.Values {
	v := d.valeurs()
	for k, x := range map[string][]string{"q": {d.F.Texte}, "etat": d.F.Etats, "sens": {d.F.Sens}, "compte": {d.F.Compte}, "periode": {d.F.Periode}, "du": {d.F.Du}, "au": {d.F.Au}} {
		if k == quoi {
			x = valeur
		}
		if quoi == "periode" && (k == "du" || k == "au") || len(x) == 0 || x[0] == "" || k == "periode" && x[0] == "24h" {
			continue
		}
		v[k] = x
	}
	if quoi == "avant" {
		v[quoi] = valeur
	}
	return v
}

func (d donneesMail) lien(quoi string, valeur ...string) string {
	return avecValeurs(cheminMail, d.parametres(quoi, valeur...))
}

// lienEtat : l'état est ajouté au choix, ou retiré s'il y est déjà.
func (d donneesMail) lienEtat(cle string) string {
	var l []string
	for _, e := range etatsMail { // toujours le même ordre
		if slices.Contains(d.F.Etats, e.Cle) != (e.Cle == cle) {
			l = append(l, e.Cle)
		}
	}
	return d.lien("etat", l...)
}

// periodesMail : de la plus courte à la plus longue.
var periodesMail = []struct {
	Cle, Nom string
	Duree    int64 // s
}{{"1h", "1 heure", 3600}, {"24h", "24 heures", 86400}, {"7j", "7 jours", 7 * 86400}, {"30j", "30 jours", 30 * 86400}}

// baseMail : le serveur choisi (« ?serveur= »), sinon le premier.
func (c *Console) baseMail(q *req) (d donneesMail, ok bool) {
	if c.opt.Messagerie == nil {
		c.fonctionAbsente(q, "mail")
		return d, false
	}
	l, err := messagerie.LireReglages(q.r.Context(), c.db)
	if err != nil {
		c.journal.Error("messagerie : réglage", "erreur", err)
	}
	demande := q.r.FormValue("serveur") // adresse, ou formulaire d'une action
	for i, r := range l {
		if i == 0 || r.ID == demande {
			d.R = r
		}
	}
	d.JoursMax = messagerie.JoursMax
	d.suivi = c.opt.Messagerie.Un(d.R.ID)
	d.Pret, d.Eteinte = d.suivi != nil, c.opt.Messagerie.Eteint()
	d.Mailcow, d.Actions, d.AvecSujet, d.NomGenre = d.R.Genre != messagerie.Stalwart, d.R.CleAction != "", !d.R.SansSujet, nomGenre(d.R.Genre)
	d.R.Cle, d.R.CleAction, d.R.Secret = "", "", "" // jamais dans une page
	if d.Pret {
		d.E = d.suivi.Etat()
	}
	for _, r := range l {
		x := serveurMail{ID: r.ID, Nom: r.Nom, Genre: nomGenre(r.Genre), Pris: r.ID == d.R.ID, Lien: cheminMail + "?" + url.Values{"serveur": {r.ID}}.Encode()}
		if s := c.opt.Messagerie.Un(r.ID); s != nil {
			x.EnPanne = s.Etat().Erreur != ""
		}
		d.Serveurs = append(d.Serveurs, x)
	}
	if d.E.SansDossiers {
		d.E.Partiels = append(slices.Clone(d.E.Partiels), "dossiers d'arrivée")
	}
	if d.E.SansConnexions {
		d.E.Partiels = append(slices.Clone(d.E.Partiels), "connexions")
	}
	if !d.E.Le.IsZero() {
		d.Lu = d.E.Le.Unix()
	}
	for _, o := range ongletsMail {
		if o.Cle != "quarantaine" || d.Mailcow { // Stalwart n'en a pas
			d.Onglets = append(d.Onglets, o)
		}
	}
	return d, true
}

func nomGenre(genre string) string {
	if genre == messagerie.Stalwart {
		return "Stalwart"
	}
	return "mailcow"
}

// pageMail : GET /mail.
func (c *Console) pageMail(q *req) {
	d, ok := c.baseMail(q)
	if !ok {
		return
	}
	d.Vue = q.r.URL.Query().Get("vue")
	if !slices.ContainsFunc(d.Onglets, func(o ongletCyber) bool { return o.Cle == d.Vue }) {
		d.Vue = ""
	}
	if !d.Pret && d.Vue != "rapports" {
		d.Vue = "reglages" // rien à montrer
	}
	ctx, err := q.r.Context(), error(nil)
	switch d.Vue {
	case "":
		err = c.messagesMail(q, &d)
	case "quarantaine":
		d.Q = quarantaineDe(q.r.URL.Query(), d.E.Quarant)
	case "graphiques":
		err = c.graphiquesMail(q, &d)
	case "protection":
		err = c.protectionMail(q, &d)
	case "boites":
		err = c.boitesMail(q, &d)
	case "rapports":
		err = c.rapportsMail(q, &d)
	case "reglages":
		err = c.reglagesMail(q, &d)
	case "etat":
		c.lireEtatMail(ctx, &d, q.t)
		for _, x := range d.Domaines {
			for _, y := range x.Changements {
				if y.Quoi == dnspublic.QuoiAdresse { // un site, pas un mail : page Domaines
					continue
				}
				d.Changes = append(d.Changes, changementDNS{y, x.Nom})
			}
		}
		slices.SortFunc(d.Changes, func(a, b changementDNS) int { return cmp.Compare(b.Le, a.Le) })
	}
	if err != nil {
		c.erreurMail(q, err)
		return
	}
	if d.Pret {
		x := d // les autres onglets ne montrent que le nombre
		if d.Vue != "etat" {
			c.lireEtatMail(ctx, &x, q.t)
		}
		d.OngletEtat = pastilleEtatMail(x, q.l)
	}
	c.rendre(q, "mail", "Messagerie", "mail", d)
}

func (c *Console) erreurMail(q *req, err error) {
	c.journal.Error("messagerie", "erreur", err)
	http.Error(q.w, q.T("Erreur interne : voir les logs du serveur."), http.StatusInternalServerError)
}

func (c *Console) domainesMail(ctx context.Context, e messagerie.Etat) (out []domaineMail) {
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
func (c *Console) filtreMail(q *req, d *donneesMail) (f messagerie.Filtre, debuts []int64, fin int64) {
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
	d.F = filtresMail{Periode: "24h", Texte: court("q", 200), Sens: connu("sens", sensMail), Compte: court("compte", 254)}
	for _, e := range etatsMail {
		if slices.Contains(v["etat"], e.Cle) {
			d.F.Etats = append(d.F.Etats, e.Cle)
		}
	}
	d.F.Avant, _ = strconv.ParseInt(v.Get("avant"), 10, 64)
	d.Filtre = d.F.Texte+d.F.Sens+d.F.Compte != "" || len(d.F.Etats) > 0
	fin = (q.t.Unix()/60 + 1) * 60
	f = messagerie.Filtre{Debut: fin - 86400, Texte: d.F.Texte, Etats: d.F.Etats, Sens: d.F.Sens, Compte: d.F.Compte, Avant: d.F.Avant, Max: parPageMail}
	maintenant := fin
	jour1, jour2 := v.Get("du"), v.Get("au")
	if jour1 != "" && jour2 != "" && jour1 > jour2 { // à l'envers
		jour1, jour2 = jour2, jour1
	}
	if du, au, ok := datesMail(jour1, jour2, q.t); ok {
		d.F.Periode, d.F.Du, d.F.Au = "dates", jour1, jour2
		f.Debut, fin = du, min(au, maintenant)
		f.Fin = fin
	}
	for _, p := range periodesMail {
		if p.Cle == "30j" && d.R.Jours <= 7 { // rien d'aussi vieux
			break
		}
		if p.Cle == v.Get("periode") && d.F.Du == "" {
			d.F.Periode, f.Debut = p.Cle, maintenant-p.Duree
		}
		debuts = append(debuts, maintenant-p.Duree)
	}
	return f, debuts, fin
}

// datesMail : du premier jour au dernier, compris ; un seul des deux suffit.
// Un an au plus : rien d'aussi vieux n'est gardé.
func datesMail(du, au string, t time.Time) (debut, fin int64, ok bool) {
	if du == "" && au == "" {
		return 0, 0, false
	}
	z := fuseau.Load()
	lire := func(s string) (time.Time, bool) {
		x, err := time.ParseInLocation("2006-01-02", s, z)
		return x, err == nil && x.Year() > 2000 && x.Year() < 2200
	}
	a, okA := lire(du)
	b, okB := lire(au)
	switch {
	case du == "" && okB:
		a = b
	case au == "" && okA:
		b = t.In(z)
	case !okA || !okB:
		return 0, 0, false
	}
	debut, fin = a.Unix(), time.Date(b.Year(), b.Month(), b.Day()+1, 0, 0, 0, 0, z).Unix()
	debut = max(debut, fin-366*86400)
	return debut, fin, fin > debut && debut <= t.Unix()
}

func (c *Console) messagesMail(q *req, d *donneesMail) error {
	ctx := q.r.Context()
	f, debuts, fin := c.filtreMail(q, d)
	d.suivi.Regarder(q.t)
	debut, pas := f.Debut, max(1, (fin-f.Debut+histoBarres-1)/histoBarres)
	l, encore, err := d.suivi.Lister(ctx, f)
	if err != nil {
		return err
	}
	for _, m := range l {
		d.Lignes = append(d.Lignes, ligneMailDe(m))
	}
	if encore {
		d.Suite = d.lien("avant", strconv.FormatInt(l[len(l)-1].ID, 10))
	}
	n, err := d.suivi.Compter(ctx, f, debuts, fin, pas)
	if err != nil {
		return err
	}
	d.Total, d.CSV = n.SurLaPeriode, avecValeurs("/mail.csv", d.parametres(""))
	etats := groupeMail{"État", []choixMail{{etatMail{Nom: "tous les messages"}, n.TousEtats, d.lien("etat"), len(d.F.Etats) == 0}}}
	for i, e := range etatsMail {
		if pris := slices.Contains(d.F.Etats, e.Cle); i < 5 || n.Etats[e.Cle] > 0 || pris {
			etats.Choix = append(etats.Choix, choixMail{e, n.Etats[e.Cle], d.lienEtat(e.Cle), pris})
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
		compte[i] = [3]int{x.Livres, x.Autres + x.Inconnus, x.Refuses}
	}
	lg := langueRequete(q.r)
	d.Dessin = dessinerHistogramme(lg, compte, debut*1000, (debut+pas*histoBarres)*1000, fuseau.Load())
	for i := range d.Dessin.Barres { // « ligne(s), erreur(s) » : mots des logs
		b := &d.Dessin.Barres[i]
		quand, _, _ := strings.Cut(b.Titre, deuxPointsOutils(lg))
		b.Titre = quand + deuxPointsOutils(lg) + accorderTexteL(lg, i18n.Tf(lg, "%d livré(s)", b.Autres))
		if i < len(tr) && tr[i].Inconnus > 0 { // en gris, par-dessus
			b.YInconnu, b.HInconnu = b.YAvert, b.HAvert*float64(tr[i].Inconnus)/float64(b.Avertissements)
			b.Titre += ", " + accorderTexteL(lg, i18n.Tf(lg, "%d sans suite connue", tr[i].Inconnus))
			b.Avertissements -= tr[i].Inconnus
		}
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
func (d donneesMail) Retour() string { return d.lien("") }

// SansCompte : la liste, pour toutes les boîtes.
func (d donneesMail) SansCompte() string { return d.lien("compte") }

// LienCompte : ce qu'un compte a envoyé.
func (d donneesMail) LienCompte(compte string) string {
	v := d.valeurs()
	v.Set("compte", compte)
	return avecValeurs(cheminMail, v)
}

// LienAdresse : les autres messages de cette adresse, sur sept jours.
func (d donneesMail) LienAdresse(adresse string) string {
	v := d.valeurs()
	v.Set("q", adresse)
	v.Set("periode", "7j")
	return avecValeurs(cheminMail, v)
}

// unMessage remplit ce que le détail montre.
func (c *Console) unMessage(q *req, d *donneesMail, id int64) (bool, error) {
	ctx := q.r.Context()
	m, err := d.suivi.Un(ctx, id)
	if err != nil || m == nil {
		return false, err
	}
	lignes, err := d.suivi.Lignes(ctx, id)
	if err != nil {
		return false, err
	}
	d.Un, d.Bilan = ligneMailDe(m), bilanMailDe(q.l, m)
	suites := messagerie.Suites(lignes)
	if len(m.Dest) == 1 && m.Dest[0].Dossier == "" { // sinon « Livré dans la boîte », à tort
		d.Bilan = d.Bilan.apresTri(q.l, messagerie.SuitesDe(suites, m.Dest[0].Adresse))
	}
	for _, x := range m.Dest {
		e, connu := statutsMail[x.Statut]
		if !connu {
			e = etatMail{Nom: x.Statut}
		}
		sort := messagerie.SuitesDe(suites, x.Adresse)
		if x.Statut == "sent" && x.Dossier == "" && ailleurs(sort) {
			e = etatMail{Nom: "accepté"}
		}
		d.Dest = append(d.Dest, destMail{x, e, suitesMail(q.l, sort)})
	}
	for _, x := range lignes {
		famille, _, _ := strings.Cut(x.Programme, "/")
		d.Journal = append(d.Journal, journalMail{x, famille})
		if !slices.Contains(d.Familles, famille) {
			d.Familles = append(d.Familles, famille)
		}
	}
	if err := c.detailDe(q, d, m, lignes); err != nil {
		return false, err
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
	if !d.Pret {
		c.fonctionAbsente(q, "mail")
		return
	}
	id, _ := strconv.ParseInt(q.r.PathValue("id"), 10, 64)
	trouve, err := c.unMessage(q, &d, id)
	if err != nil {
		c.journal.Error("messagerie", "erreur", err)
	}
	if !trouve {
		c.introuvable(q, "Message introuvable", "mail", "Ce message n'est plus gardé par Mirador, ou l'adresse est fausse.", lienAide{cheminMail, "Messagerie"})
		return
	}
	if q.r.Header.Get("X-Requested-With") == "mirador" {
		d.Panneau = true
		q.w.Header().Set("Cache-Control", "no-store")
		c.afficher(q, http.StatusOK, "mail-message-fragment", Page{D: d})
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
	if !d.Pret {
		c.fonctionAbsente(q, "mail")
		return
	}
	f, _, _ := c.filtreMail(q, &d)
	f.Avant, f.Max = 0, maxCSVMail
	l, _, err := d.suivi.Lister(q.r.Context(), f)
	if err != nil {
		c.erreurMail(q, err)
		return
	}
	w := csvTableur(q, "mirador-messages.csv", "Date", "Sens", "De", "À", "Boîtes", "Sujet", "État", "Score", "Taille (octets)", "Adresse IP", "Dossiers", "Numéro", "Message-ID")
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
			csvSur(m.Sujet), q.T(x.E.Nom), nombreTableur(q.l, m.Score, 1), strconv.FormatInt(m.Taille, 10), csvSur(m.IP), csvSur(strings.Join(dossiers, " | ")), csvSur(m.Qid), csvSur(m.MsgID)})
	}
	w.Flush()
}

// PageIP : la page « Adresse IP » sait montrer cette adresse.
func (d donneesMail) PageIP(s string) bool {
	a, err := netip.ParseAddr(s)
	return err == nil && !a.IsPrivate() && !a.IsLoopback()
}
