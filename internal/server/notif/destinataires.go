// SPDX-License-Identifier: GPL-3.0-or-later

package notif

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/mail"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"mirador-stack/internal/server/alertes"
)

// Destinataires par site ou par groupe (SPEC § 205, grand parc, 12/12 :
// « l'équipe de Lyon ne reçoit que les alertes de Lyon »).
//
// Un destinataire est prévenu EN PLUS des canaux habituels, et seulement
// pour les alertes des machines de son site ou de son groupe. Rien ne
// change pour le canal principal : il reçoit toujours tout, donc aucune
// alerte ne se perd si un destinataire est mal réglé.
//
// Le destinataire passe par un canal déjà réglé (même bot Telegram, même
// serveur d'e-mail, même serveur ntfy) ; seule la destination change :
// conversation Telegram, adresse(s) e-mail, sujet ntfy. Les secrets ne
// partent donc jamais vers une autre adresse que celle déjà réglée.
//
// Envoi au mieux : pas de bascule ni de file d'attente (le canal habituel
// a déjà les siennes) ; chaque envoi, réussi ou non, est noté dans
// l'historique des envois (« email → site:lyon »).

// Destinataire : personnes prévenues en plus pour un site ou un groupe.
type Destinataire struct {
	Cible   string `json:"cible"`   // site:X ou groupe:X
	Canal   string `json:"canal"`   // telegram, email, ntfy
	Adresse string `json:"adresse"` // conversation Telegram, adresse(s) e-mail, sujet ntfy
	Note    string `json:"note,omitempty"`
}

// DestinatairesMax : assez pour un grand parc (un ou deux par site).
const DestinatairesMax = 100

// CanauxDestinataires : canaux qui peuvent porter un destinataire.
var CanauxDestinataires = []string{NomTelegram, NomEmail, NomNtfy}

var (
	reCibleDest = regexp.MustCompile(`^(site|groupe):[A-Za-z0-9][A-Za-z0-9._-]{0,62}$`)
	reChatTG    = regexp.MustCompile(`^(-?[0-9]{1,20}|@[A-Za-z][A-Za-z0-9_]{4,31})$`)
	reSujetNtfy = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
)

// adressesEmail : « a@x, b@y » → liste (10 au plus).
func adressesEmail(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' || r == ' ' || r == '\n' || r == '\r' || r == '\t' })
}

// Valider : cible, canal et adresse au bon format (sans contacter qui que
// ce soit).
func (d *Destinataire) Valider() error {
	d.Cible, d.Adresse, d.Note = strings.TrimSpace(d.Cible), strings.TrimSpace(d.Adresse), strings.TrimSpace(d.Note)
	if !reCibleDest.MatchString(d.Cible) {
		return fmt.Errorf("destinataire : cible %q invalide (site:nom ou groupe:nom)", d.Cible)
	}
	if len(d.Note) > 100 {
		return errors.New("destinataire : note de 100 caractères au plus")
	}
	switch d.Canal {
	case NomTelegram:
		if !reChatTG.MatchString(d.Adresse) {
			return errors.New("destinataire Telegram : identifiant de conversation (-100…) ou @canal")
		}
	case NomEmail:
		l := adressesEmail(d.Adresse)
		if len(l) == 0 || len(l) > 10 {
			return errors.New("destinataire mail : 1 à 10 adresses")
		}
		for _, a := range l {
			if _, err := mail.ParseAddress(a); err != nil || len(a) > 254 {
				return fmt.Errorf("destinataire mail : adresse %q invalide", a)
			}
		}
		d.Adresse = strings.Join(l, ", ")
	case NomNtfy:
		if !reSujetNtfy.MatchString(d.Adresse) {
			return errors.New("destinataire ntfy : nom du sujet (lettres, chiffres, - et _)")
		}
	default:
		return fmt.Errorf("destinataire : canal %q (telegram, email ou ntfy)", d.Canal)
	}
	return nil
}

// validerDestinataires : chacun, sans doublon, borné.
func validerDestinataires(l []Destinataire) error {
	if len(l) > DestinatairesMax {
		return fmt.Errorf("%d destinataires au plus", DestinatairesMax)
	}
	vus := map[string]bool{}
	for i := range l {
		if err := l[i].Valider(); err != nil {
			return err
		}
		k := l[i].Cible + "\x00" + l[i].Canal + "\x00" + l[i].Adresse
		if vus[k] {
			return fmt.Errorf("destinataire en double : %s %s", l[i].Cible, l[i].Adresse)
		}
		vus[k] = true
	}
	return nil
}

// canauxPour : copie des canaux avec seulement celui du destinataire, sa
// destination remplacée. Erreur si ce canal n'est pas réglé et actif.
func canauxPour(c Canaux, d Destinataire) (*Canaux, error) {
	out := Canaux{ReseauPrive: c.ReseauPrive, Echecs: c.Echecs, Retours: c.Retours}
	switch d.Canal {
	case NomTelegram:
		if c.Telegram == nil || !c.Telegram.Actif {
			return nil, errors.New("Telegram n'est pas réglé (Réglages › Notifications)")
		}
		t := *c.Telegram
		t.Chat, t.Acquitter, t.Acquitteurs = d.Adresse, false, nil // bouton « Acquitter » : groupe principal seulement
		out.Telegram = &t
	case NomEmail:
		if c.Email == nil || !c.Email.Actif {
			return nil, errors.New("le mail n'est pas réglé (Réglages › Notifications)")
		}
		e := *c.Email
		e.A = adressesEmail(d.Adresse)
		out.Email = &e
	case NomNtfy:
		if c.Ntfy == nil || !c.Ntfy.Actif {
			return nil, errors.New("ntfy n'est pas réglé (Réglages › Notifications)")
		}
		u, err := url.Parse(c.Ntfy.URL)
		if err != nil || u.Host == "" {
			return nil, errors.New("ntfy : adresse du serveur illisible")
		}
		// Même serveur (et même jeton), autre sujet.
		u.Path, u.RawPath, u.RawQuery, u.Fragment = "/"+d.Adresse, "", "", ""
		n := *c.Ntfy
		n.URL = u.String()
		out.Ntfy = &n
	default:
		return nil, fmt.Errorf("canal %q", d.Canal)
	}
	return &out, nil
}

// appartenance : machine → « site:X », « groupe:Y » (table des machines). Un
// équipement sans site est sur celui du collecteur qui le relève, comme pour
// les silences et les dépendances (groupesEtSites) : avant, les alertes d'un
// switch n'arrivaient pas au destinataire de son site (revue du 25/12).
func appartenance(ctx context.Context, db *sql.DB) (map[string][]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT m.nom, CASE WHEN m.site != '' THEN m.site ELSE COALESCE(c.site, '') END, m.groupe
		FROM machines m LEFT JOIN equipements_collecteur e ON e.machine_id = m.id LEFT JOIN machines c ON c.id = e.collecteur_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]string{}
	for rows.Next() {
		var nom, site, groupe string
		if err := rows.Scan(&nom, &site, &groupe); err != nil {
			return nil, err
		}
		if site != "" {
			out[nom] = append(out[nom], "site:"+site)
		}
		if groupe != "" {
			out[nom] = append(out[nom], "groupe:"+groupe)
		}
	}
	return out, rows.Err()
}

// pourCible : copie du message avec seulement les alertes des machines de
// la cible ; nil s'il n'en reste aucune (ou message de mirador lui-même).
func (m *Message) pourCible(cible string, app map[string][]string) *Message {
	if m.Systeme != "" {
		return nil
	}
	garde := func(a *alertes.Alerte) bool {
		inst := a.Etiquettes.Get("instance")
		if inst == "" {
			inst = a.Machine()
		}
		return slices.Contains(app[inst], cible)
	}
	c := *m
	c.Actives, c.Resolues, c.Nouvelles = nil, nil, 0
	for i := range m.Actives {
		if garde(&m.Actives[i]) {
			c.Actives = append(c.Actives, m.Actives[i])
			if i < m.Nouvelles {
				c.Nouvelles++
			}
		}
	}
	for i := range m.Resolues {
		if garde(&m.Resolues[i]) {
			c.Resolues = append(c.Resolues, m.Resolues[i])
		}
	}
	if len(c.Actives) == 0 && len(c.Resolues) == 0 {
		return nil
	}
	// Gravité : la plus haute des alertes gardées.
	c.Gravite = alertes.Info
	for _, as := range [][]alertes.Alerte{c.Actives, c.Resolues} {
		for _, a := range as {
			if rang(a.Gravite) < rang(c.Gravite) {
				c.Gravite = a.Gravite
			}
		}
	}
	// Cause racine qui cite un conteneur d'une machine hors de la cible (ou
	// une ligne de ses logs) : retirée (SPEC § 316).
	c.Causes = nil
	for cle, x := range m.Causes {
		if slices.ContainsFunc(x.machines, func(mach string) bool { return !slices.Contains(app[mach], cible) }) {
			continue
		}
		if c.Causes == nil {
			c.Causes = map[string]Cause{}
		}
		c.Causes[cle] = x
	}
	// Machines dépendantes tues : comptées pour tout le groupe, pas pour
	// la cible ; la ligne n'aurait pas de sens ici.
	c.Dependantes = 0
	return &c
}

// envoyerDestinataires : copie du message à chaque destinataire dont la
// cible a au moins une alerte dans le message (envoi au mieux, noté).
func (p *Postier) envoyerDestinataires(ctx context.Context, m *Message, r Reglages, loc *time.Location) {
	if len(r.Destinataires) == 0 || m.Systeme != "" {
		return
	}
	app, err := appartenance(ctx, p.opt.DB)
	if err != nil {
		p.opt.Journal.Warn("destinataires par site : lecture des machines", "erreur", err)
		return
	}
	// Envois à part, dans l'ordre pour chaque canal : un serveur de mail muet
	// ne retarde plus les autres alertes (SPEC § 625).
	var finis []chan struct{}
	lents := map[string]bool{}
	for _, d := range r.Destinataires {
		sous := m.pourCible(d.Cible, app)
		if sous == nil {
			continue
		}
		cle := "dest " + d.Canal
		if _, vu := lents[cle]; !vu {
			lents[cle] = p.aPart.occupee(cle)
		}
		fini := make(chan struct{})
		if !p.aPart.ajouter(cle, func() {
			defer close(fini)
			if p.vie.Err() == nil {
				_ = p.envoyerDestinataire(p.vie, d, sous, r, loc) // erreur déjà notée (journal, historique des envois)
			}
		}) {
			p.noterRefusAPart(ctx, d.Canal, d.Canal+" → "+d.Cible, sous)
			continue
		}
		if !lents[cle] { // message d'avant encore en cours : canal muet, on ne l'attend pas
			finis = append(finis, fini)
		}
	}
	limite := time.Now().Add(p.attente)
	for _, fini := range finis {
		if !patienter(ctx, fini, time.Until(limite)) {
			return // muet ou lent : la suite des envois continue à part
		}
	}
}

// envoyerDestinataire : un message à un destinataire, noté dans
// l'historique des envois.
func (p *Postier) envoyerDestinataire(ctx context.Context, d Destinataire, m *Message, r Reglages, loc *time.Location) error {
	nom := d.Canal + " → " + d.Cible
	t0 := time.Now()
	err := func() error {
		cn, err := canauxPour(r.Canaux, d)
		if err != nil {
			return err
		}
		canaux, err := p.opt.Fabrique(cn, p.opt.Cle)
		c := canaux[d.Canal]
		for k, x := range canaux {
			if k != d.Canal {
				fermerCanal(x)
			}
		}
		if c == nil {
			if err == nil {
				err = errors.New("canal indisponible")
			}
			return err
		}
		defer fermerCanal(c)
		ctxE, annuler := context.WithTimeout(ctx, delaiEnvoi(c))
		defer annuler()
		o := r.mise(loc, d.Canal)
		o.SansSon = r.auCalme(m, p.opt.Maintenant())
		return c.Envoyer(ctxE, m, o)
	}()
	statut, msgErr, err := issue(err)
	if err != nil {
		p.opt.Journal.Warn("envoi à un destinataire par site ou groupe", "destinataire", nom, "erreur", err)
	}
	if errNote := NoterEnvoi(ctx, p.opt.DB, Envoi{Le: p.opt.Maintenant(), Canal: nom, Groupe: m.groupeMontre(), Gravite: m.Gravite,
		Type: m.Type, Nb: m.Nb(), Statut: statut, Duree: time.Since(t0), Erreur: msgErr, Texte: Texte(m, r.mise(loc, d.Canal))}); errNote != nil {
		p.opt.Journal.Error("historique des envois", "erreur", errNote)
	}
	return err
}

// TesterDestinataire : message d'essai au destinataire n° i (page
// Notifications). Renvoie l'erreur d'envoi.
func (p *Postier) TesterDestinataire(ctx context.Context, i int) error {
	p.recharger(ctx)
	p.mu.Lock()
	r := p.reglages
	p.mu.Unlock()
	if i < 0 || i >= len(r.Destinataires) {
		return errors.New("destinataire inconnu (page rechargée entre-temps ?)")
	}
	d := r.Destinataires[i]
	loc, _ := time.LoadLocation(r.Fuseau)
	m := &Message{Le: p.opt.Maintenant(), Groupe: "test", Gravite: alertes.Info, Type: "test",
		Systeme: fmt.Sprintf("Test de Mirador : ce destinataire recevra les alertes de %s.", d.Cible)}
	return p.envoyerDestinataire(ctx, d, m, r, loc)
}
