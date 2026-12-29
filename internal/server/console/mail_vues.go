// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"errors"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/messagerie"
)

// Onglets « Protection » et « Boîtes » de la messagerie (SPEC § 378).

const (
	recent   = 7 * 24 * time.Hour
	lignesMx = 50
)

type protectionMail struct {
	Transferts []messagerie.Transfert // vers l'extérieur, 90 jours (SPEC § 479)
	Envois     []messagerie.Envoi
	Pics       []messagerie.Pic
	Refus      []messagerie.Refus
	NbRefus    int
	Suspects   []messagerie.Suspect
	Echecs     []messagerie.EchecCnx
	NbEchecs   int
	Visees     []viseeMail // SPEC § 485
	Visee      string      // boîte ouverte par un chiffre de Visees
	Essayeurs  []messagerie.EchecCnx
	Blocages   []messagerie.Blocage
	Freins     []messagerie.Frein
	Hebergeurs map[string]string // par adresse
	ABloquer   string            // déjà écrite dans le formulaire
}

// Bloquee : déjà dans la liste du serveur.
func (d donneesMail) Bloquee(ip string) bool {
	return slices.ContainsFunc(d.E.Bannis, func(b messagerie.Banni) bool { return b.Reseau == ip })
}

// Service : nom lisible.
func (d donneesMail) Service(s string) string {
	var out []string
	for x := range strings.SplitSeq(s, ",") {
		if n := map[string]string{"smtp": "SMTP", "imap": "IMAP", "pop3": "POP3", "webmail": "webmail", "submission": "SMTP", "managesieve": "Sieve", "jmap": "JMAP", "http": "web"}[x]; n != "" {
			x = n
		}
		if !slices.Contains(out, x) {
			out = append(out, x)
		}
	}
	return strings.Join(out, ", ")
}

// Recent : transfert apparu dans la semaine, comme les suspects.
func (d donneesMail) Recent(x messagerie.Transfert) bool {
	return x.Nouveau && x.Premier >= time.Now().Add(-recent).Unix()
}

// viseeMail : une boîte dont on essaie le mot de passe.
type viseeMail struct {
	messagerie.Visee
	Boite   bool // elle existe
	Inconnu bool // ni boîte ni alias : nom inventé
}

const viseesMax = 10

// LienVisee : les adresses qui essaient cette boîte (SPEC § 543).
func (d donneesMail) LienVisee(compte string) string {
	return d.LienVue("protection") + "&visee=" + url.QueryEscape(compte) + "#visee"
}

func viseesMail(ctx context.Context, d *donneesMail, debut time.Time) ([]viseeMail, error) {
	l, err := d.suivi.Visees(ctx, debut, viseesMax)
	out := make([]viseeMail, len(l))
	for i, x := range l {
		out[i].Visee = x
		out[i].Boite = slices.ContainsFunc(d.E.Boites, func(b messagerie.Boite) bool { return strings.EqualFold(b.Adresse, x.Compte) })
		// Alias pas lus (Stalwart), liste illisible, nom sans domaine : rien d'affirmé.
		out[i].Inconnu = !out[i].Boite && d.Mailcow && len(d.E.Boites) > 0 && !slices.Contains(d.E.Partiels, "boîtes") && !slices.Contains(d.E.Partiels, "alias") && strings.Contains(x.Compte, "@") &&
			!slices.ContainsFunc(d.E.Alias, func(a messagerie.Alias) bool {
				return strings.EqualFold(a.Adresse, x.Compte) || strings.HasPrefix(a.Adresse, "@") && strings.HasSuffix(x.Compte, strings.ToLower(a.Adresse))
			})
	}
	return out, err
}

func (c *Console) protectionMail(q *req, d *donneesMail) (err error) {
	ctx, s, p := q.r.Context(), d.suivi, &d.P
	debut := q.t.Add(-recent)
	if a, err := netip.ParseAddr(q.r.URL.Query().Get("bloquer")); err == nil && a.Zone() == "" {
		p.ABloquer = a.String()
	}
	for _, f := range []func() error{
		func() (err error) { p.Refus, p.NbRefus, err = s.ListeRefus(ctx, debut, lignesMx); return },
		func() (err error) { p.Envois, err = s.Envois(ctx, q.t.Add(-24*time.Hour), lignesMx); return },
		func() (err error) { p.Pics, err = s.Pics(ctx, q.t); return },
		func() (err error) { p.Suspects, err = s.Suspects(ctx, debut); return },
		func() (err error) { p.Transferts, err = s.Transferts(ctx, q.t.AddDate(0, 0, -90), false); return },
		func() (err error) { p.Echecs, p.NbEchecs, err = s.EchecsCnx(ctx, debut, lignesMx); return },
		func() (err error) { p.Visees, err = viseesMail(ctx, d, debut); return },
		func() (err error) { p.Blocages, err = s.Blocages(ctx, debut, lignesMx); return },
		func() (err error) { p.Freins, err = s.Freins(ctx, debut, lignesMx); return },
	} {
		if err := f(); err != nil {
			return err
		}
	}
	var ips []string
	for _, x := range p.Echecs {
		ips = append(ips, x.IP)
	}
	if v := q.r.URL.Query().Get("visee"); v != "" && len(v) <= 320 {
		l, err := s.EssaisBoite(ctx, v, debut, lignesMx)
		if err != nil {
			return err
		}
		p.Visee, p.Essayeurs = v, l
		for _, x := range l {
			ips = append(ips, x.IP)
		}
	}
	for _, x := range p.Suspects {
		ips = append(ips, x.IP)
	}
	for _, x := range p.Refus {
		ips = append(ips, x.IP)
	}
	p.Hebergeurs, d.AVous = c.nomsReseaux(ips), c.aVousMail(q)
	return c.listeMail(q, d, ips)
}

// nomsReseaux : hébergeur de chaque adresse, s'il est connu.
func (c *Console) nomsReseaux(ips []string) map[string]string {
	out := map[string]string{}
	for ip, r := range c.reseauxDe(ips) {
		out[ip] = r.Nom
	}
	return out
}

// boiteMail : une boîte, son remplissage et son activité.
type boiteMail struct {
	messagerie.Boite
	messagerie.Stat
	Connue bool // encore sur le serveur
}

type boitesMail struct {
	Boites, Alias  []boiteMail
	NbBoites       int
	Periode        string
	Periodes       []choixMail
	Une            string // boîte ouverte
	Origines       []messagerie.Origine
	Appareils      []messagerie.Appareil
	VersAlias      map[string]string
	Dehors         map[string]bool // alias livré ailleurs que chez vous (SPEC § 490)
	SansMouvement  int             // alias qui n'ont rien reçu
	Limites        []messagerie.Limite
	LienToutes     string
	NomsHebergeurs map[string]string
}

func (c *Console) boitesMail(q *req, d *donneesMail) error {
	ctx, v, b := q.r.Context(), q.r.URL.Query(), &d.B
	b.Periode = "7j"
	debut := q.t.Add(-recent)
	lien := func(k, x string) string {
		w := d.valeurs()
		w.Set("vue", "boites")
		if x != "" {
			w.Set(k, x)
		}
		return avecValeurs(cheminMail, w)
	}
	for _, p := range periodesMail[1:] {
		if p.Cle == "30j" && d.R.Jours <= 7 {
			break
		}
		if p.Cle == v.Get("periode") {
			b.Periode, debut = p.Cle, q.t.Add(-time.Duration(p.Duree)*time.Second)
		}
		b.Periodes = append(b.Periodes, choixMail{etatMail: etatMail{Nom: p.Nom, Cle: p.Cle}, Lien: lien("periode", p.Cle)})
	}
	for i := range b.Periodes {
		b.Periodes[i].Pris = b.Periodes[i].Cle == b.Periode
	}
	stats, alias, err := d.suivi.Statistiques(ctx, debut, 5000)
	if err != nil {
		return err
	}
	par := map[string]messagerie.Stat{}
	for _, x := range stats {
		par[x.Adresse] = x
	}
	for _, x := range d.E.Boites { // les plus pleines d'abord
		b.Boites = append(b.Boites, boiteMail{x, par[strings.ToLower(x.Adresse)], true})
	}
	if len(d.E.Boites) == 0 { // liste illisible : ce que les messages disent
		for _, x := range stats {
			b.Boites = append(b.Boites, boiteMail{messagerie.Boite{Adresse: x.Adresse, Pourcent: -1, Active: true}, x, false})
		}
	}
	if b.NbBoites = len(b.Boites); b.NbBoites > boitesMontres && v.Get("boites") != "toutes" {
		b.Boites, b.LienToutes = b.Boites[:boitesMontres], lien("boites", "toutes")
	}
	recus := map[string]messagerie.Stat{}
	for _, x := range alias {
		recus[x.Adresse] = x
	}
	b.VersAlias, b.Dehors = map[string]string{}, map[string]bool{}
	nous := map[string]bool{}
	if len(d.E.Domaines) > 0 {
		nous = c.domainesInternes()
	}
	for _, a := range d.E.Alias {
		x := recus[a.Adresse]
		b.VersAlias[a.Adresse] = nomsCourts(a.Vers)
		b.Dehors[a.Adresse] = a.Actif && len(nous) > 0 && slices.ContainsFunc(a.Vers, func(v string) bool { return messagerie.Dehors(v, nous) })
		if x.Recus == 0 && !strings.HasPrefix(a.Adresse, "@") {
			b.SansMouvement++
		}
		b.Alias = append(b.Alias, boiteMail{messagerie.Boite{Adresse: a.Adresse, Active: a.Actif}, x, true})
	}
	slices.SortStableFunc(b.Alias, func(x, y boiteMail) int { return y.Recus - x.Recus })
	b.Alias = b.Alias[:min(len(b.Alias), 200)]
	b.Limites = d.E.Limites[:min(len(d.E.Limites), 100)]
	if b.Appareils, err = d.suivi.Appareils(ctx, 200); err != nil {
		return err
	}
	if x := v.Get("boite"); x != "" && len(x) <= 254 {
		b.Une = x
		if b.Origines, err = d.suivi.Origines(ctx, x, q.t.Add(-30*24*time.Hour), 100); err != nil {
			return err
		}
		var ips []string
		for _, o := range b.Origines {
			ips = append(ips, o.IP)
		}
		b.NomsHebergeurs = c.nomsReseaux(ips)
		b.Appareils = slices.DeleteFunc(b.Appareils, func(a messagerie.Appareil) bool { return a.Compte != x })
	}
	return nil
}

// LienBoite : d'où une boîte est ouverte.
func (d donneesMail) LienBoite(boite string) string {
	v := d.valeurs()
	v.Set("vue", "boites")
	v.Set("boite", boite)
	return avecValeurs(cheminMail, v) + "#connexions"
}

// volsMail : mots de passe sans doute volés, pour la page Cybersécurité et le
// résumé de la semaine.
func (c *Console) volsMail(ctx context.Context, debut time.Time) (l []suspectMail) {
	if c.opt.Messagerie == nil {
		return nil
	}
	for _, s := range c.opt.Messagerie.Liste() {
		x, err := s.Suspects(ctx, debut)
		c.lectureRatee(ctx, "messagerie : connexions suspectes", err)
		for _, y := range x {
			l = append(l, suspectMail{y, s.ID})
		}
	}
	return l
}

type suspectMail struct {
	messagerie.Suspect
	Serveur string
}

// ligneResumeMail : la messagerie, dans le résumé de la semaine.
func (c *Console) ligneResumeMail(ctx context.Context, debut, fin time.Time, l i18n.Langue) string {
	if c.opt.Messagerie == nil {
		return ""
	}
	var recus, envoyes, refuses, echecs, mdp, pire int
	var visee string
	for _, s := range c.opt.Messagerie.Liste() {
		d, f := debut.Unix(), fin.Unix()
		n, err := s.Compter(ctx, messagerie.Filtre{Debut: d}, []int64{d}, f, max(1, f-d))
		if err != nil {
			c.journal.Warn("résumé de la semaine : messagerie", "erreur", err)
			return ""
		}
		recus, envoyes = recus+n.Sens[messagerie.Recu]+n.Sens[messagerie.Interne], envoyes+n.Sens[messagerie.Envoye]
		refuses, echecs = refuses+n.Etats[messagerie.Rejete], echecs+n.Etats[messagerie.Echec]
		_, total, err := s.EchecsCnx(ctx, debut, 0)
		visees, err2 := s.Visees(ctx, debut, viseesMax)
		if err := errors.Join(err, err2); err != nil {
			c.journal.Warn("résumé de la semaine : mots de passe refusés", "erreur", err)
		}
		mdp += total
		boites := s.Etat().Boites
		for _, x := range visees { // une vraie boîte : le nom essayé est écrit par l'inconnu
			i := slices.IndexFunc(boites, func(b messagerie.Boite) bool { return strings.EqualFold(b.Adresse, x.Compte) })
			if i >= 0 && x.N > pire {
				pire, visee = x.N, boites[i].Adresse
			}
		}
	}
	if recus+envoyes == 0 {
		return ""
	}
	s := i18n.Tf(l, "✉️ Mails : %d reçus, %d envoyés, %d refusés", recus, envoyes, refuses)
	if echecs > 0 {
		s += i18n.Tf(l, ", %d pas livrés", echecs)
	}
	if mdp >= 10 { // moins : fautes de frappe
		s += " · " + i18n.Valeur(l, nombreLisible(mdp)) + " " + accorderL(l, mdp, "mot(s) de passe refusé(s)")
		if visee != "" {
			s += i18n.Tf(l, ", surtout pour %s", visee)
		}
	}
	if n := len(c.volsMail(ctx, debut)); n > 0 {
		s += " · " + strconv.Itoa(n) + " " + accorderL(l, n, "mot(s) de passe peut-être volé(s)")
	}
	return s
}
