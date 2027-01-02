// SPDX-License-Identifier: GPL-3.0-or-later

package messagerie

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/server/heuresure"
)

// Lecture d'un serveur mailcow par son API.

func (s *Suivi) lireMailcow(ctx context.Context, t time.Time, r Reglage) error {
	if s.Etat().Domaines == nil { // pour savoir ce qui est interne
		if err := s.lireDomaines(ctx); err != nil {
			s.Journal.Debug("messagerie : domaines", "erreur", err)
		}
	}
	if err := s.lireMessages(ctx, r.SansSujet); err != nil {
		return err
	}
	if err := s.lireFile(ctx); err != nil {
		return err
	}
	s.annexes(ctx, t, []annexe{
		{"quarantaine", false, func(ctx context.Context) error { return s.lireQuarantaine(ctx, r.SansSujet) }},
		{"conteneurs", false, s.lireConteneurs},
		{"adresses bloquées", false, s.lireBannis},
		{"téléphones", false, s.lireAppareils},
		{"limites d'envoi", false, s.lireFreins},
		{"version", true, s.lireVersion},
		{"boîtes", true, s.lireBoites},
		{"alias", true, s.lireAlias},
		{"limites réglées", true, s.lireLimites},
		{"domaines", true, s.lireDomaines},
	})
	return nil
}

// remonter : lit de plus en plus loin jusqu'à rejoindre ce qui est déjà lu.
// date : 0 pour une ligne à ignorer. Une ligne venue du futur l'est aussi :
// tout ce qui suit semblerait déjà lu.
func remonter[T any](ctx context.Context, c *Client, chemin string, tailles []string, depuis int64, date func(T) int64) (l []T, err error) {
	futur := heuresure.Maintenant().Unix() + avanceMax
	for _, n := range tailles {
		var brutes []json.RawMessage
		if err := c.lire(ctx, chemin+"/"+n, &brutes); err != nil {
			return nil, err
		}
		l = make([]T, 0, len(brutes))
		for _, b := range brutes {
			var x T
			if json.Unmarshal(b, &x) != nil { // une ligne bizarre n'arrête pas tout
				continue
			}
			if d := date(x); d > 0 && d <= futur {
				l = append(l, x)
			}
		}
		if len(brutes) == 0 || len(l) > 0 && date(l[len(l)-1]) < depuis {
			return l, nil
		}
	}
	return l, nil
}

func (s *Suivi) lireMessages(ctx context.Context, sansSujet bool) error {
	cp, err := lireCurseur(ctx, s.DB, "postfix")
	if err != nil {
		return err
	}
	cr, err := lireCurseur(ctx, s.DB, "rspamd")
	if err != nil {
		return err
	}
	cd, err := lireCurseur(ctx, s.DB, "dovecot")
	if err != nil {
		return err
	}
	cn, err := lireCurseur(ctx, s.DB, "netfilter")
	if err != nil {
		return err
	}
	date := func(l ligneLog) int64 {
		if l.Programme == "postfix/postqueue" { // écrites dans un autre fuseau, et sans intérêt
			return 0
		}
		return int64(l.T)
	}
	var lu lecture
	// Connexions ratées et blocages : peuvent manquer (clé, version).
	var errCnx error
	if lu.netfilter, errCnx = remonter(ctx, s.client, "logs/netfilter", []string{"200", "2000", "9999"}, cn.T, date); errCnx != nil {
		s.Journal.Debug("messagerie : connexions ratées", "erreur", errCnx)
	}
	// Dovecot en premier : tout message qu'il range est alors déjà dans les
	// lignes de Postfix, lues après. En panne : il ne manque que les dossiers.
	var errDovecot error
	if lu.dovecot, errDovecot = remonter(ctx, s.client, "logs/dovecot", []string{"300", "2000", "9999"}, cd.T, date); errDovecot != nil {
		s.Journal.Debug("messagerie : dossiers d'arrivée", "erreur", errDovecot)
	}
	s.poser(func(e *Etat) { e.SansDossiers, e.SansConnexions = errDovecot != nil, errCnx != nil })
	// mailcow garde 10 000 lignes de Postfix et 1 000 analyses.
	lu.postfix, err = remonter(ctx, s.client, "logs/postfix", []string{"300", "2000", "9999"}, cp.T, date)
	if err != nil {
		return err
	}
	lu.rspamd, err = remonter(ctx, s.client, "logs/rspamd-history", []string{"30", "200", "1000"}, cr.T-retardAnalyse, func(a analyse) int64 { return int64(a.T) })
	if err != nil {
		return err
	}
	if err := ecrire(ctx, s.DB, lu, sansSujet, s.Etat().Domaines, s.annoncer); err != nil {
		return err
	}
	// Une seule fois : le détail des messages lus par une version plus ancienne.
	if c, err := lireCurseur(ctx, s.DB, "detail"); err != nil || c.T > 0 {
		return err
	}
	var brutes []json.RawMessage
	if err := s.client.lire(ctx, "logs/rspamd-history/1000", &brutes); err != nil {
		s.Journal.Debug("messagerie : détail des analyses", "erreur", err)
		return nil
	}
	var l []analyse
	for _, b := range brutes {
		var a analyse
		if json.Unmarshal(b, &a) == nil {
			l = append(l, a)
		}
	}
	return completer(ctx, s.DB, l, sansSujet)
}

func (s *Suivi) lireFile(ctx context.Context) error {
	var l []struct {
		File   string   `json:"queue_name"`
		Qid    string   `json:"queue_id"`
		Arrive nombre   `json:"arrival_time"`
		Taille nombre   `json:"message_size"`
		De     string   `json:"sender"`
		Vers   []string `json:"recipients"`
	}
	if err := s.client.lire(ctx, "mailq/all", &l); err != nil {
		return err
	}
	var out []EnFile
	differes, vieux := 0, int64(0)
	for _, x := range l {
		if surveillance(x.De) {
			continue
		}
		f := EnFile{File: nettoyer(x.File, 20), Qid: nettoyer(x.Qid, 30), Expediteur: nettoyer(x.De, 254), Arrive: int64(x.Arrive), Taille: int64(x.Taille), NbDest: len(x.Vers)}
		if len(x.Vers) > 0 { // « adresse (raison) »
			a, raison, _ := strings.Cut(x.Vers[0], " (")
			f.Dest, f.Raison = nettoyer(a, 254), nettoyer(strings.TrimSuffix(raison, ")"), 400)
		}
		if x.File == "deferred" {
			differes++
			if vieux == 0 || f.Arrive < vieux {
				vieux = f.Arrive
			}
		}
		out = append(out, f)
	}
	slices.SortFunc(out, func(a, b EnFile) int { return cmp.Or(cmp.Compare(a.Arrive, b.Arrive), cmp.Compare(a.Qid, b.Qid)) })
	n := len(out)
	s.poser(func(e *Etat) {
		e.File, e.NbFile, e.NbDiffere, e.PlusVieux = out[:min(n, maxFile)], n, differes, vieux
	})
	return nil
}

func (s *Suivi) lireQuarantaine(ctx context.Context, sansSujet bool) error {
	type fiche struct {
		ID     nombre `json:"id"`
		Qid    string `json:"qid"`
		Sujet  string `json:"subject"`
		Virus  nombre `json:"virus_flag"`
		Score  nombre `json:"score"`
		Vers   string `json:"rcpt"`
		De     string `json:"sender"`
		Action string `json:"action"`
		Le     nombre `json:"created"`
	}
	var l []fiche
	if err := s.client.lire(ctx, "quarantine/all", &l); err != nil {
		return err
	}
	out := make([]EnQuarantaine, 0, min(len(l), maxQuarant))
	slices.SortFunc(l, func(a, b fiche) int { return cmp.Compare(b.Le, a.Le) })
	for _, x := range l[:min(len(l), maxQuarant)] {
		q := EnQuarantaine{ID: strconv.Itoa(int(x.ID)), Qid: nettoyer(x.Qid, 30), Expediteur: nettoyer(x.De, 254), Dest: nettoyer(x.Vers, 254), Action: nettoyer(x.Action, 30), Score: float64(x.Score), Virus: x.Virus > 0, Le: int64(x.Le)}
		if !sansSujet {
			q.Sujet = nettoyer(x.Sujet, 200)
		}
		out = append(out, q)
	}
	s.poser(func(e *Etat) { e.Quarant, e.NbQuarant = out, len(l) })
	return nil
}

func (s *Suivi) lireConteneurs(ctx context.Context) error {
	var m map[string]struct {
		Nom     string `json:"container"`
		Etat    string `json:"state"`
		Demarre string `json:"started_at"`
		Image   string `json:"image"`
	}
	if err := s.client.lire(ctx, "status/containers", &m); err != nil {
		return err
	}
	var out []Conteneur
	for cle, x := range m {
		c := Conteneur{Nom: nettoyer(cmp.Or(x.Nom, cle), 60), Etat: nettoyer(x.Etat, 20), Image: nettoyer(x.Image, 120)}
		c.Demarre, _ = time.Parse(time.RFC3339, x.Demarre)
		out = append(out, c)
	}
	slices.SortFunc(out, func(a, b Conteneur) int { // arrêtés d'abord
		return cmp.Or(cmp.Compare(rangEtat(a.Etat), rangEtat(b.Etat)), cmp.Compare(a.Nom, b.Nom))
	})
	var d struct {
		Pris  string `json:"used"`
		Total string `json:"total"`
		Part  string `json:"used_percent"`
	}
	err := s.client.lire(ctx, "status/vmail", &d)
	s.poser(func(e *Etat) {
		e.Conteneurs = out[:min(len(out), 100)]
		if e.Disque, e.DisqueLibr = nettoyer(d.Part, 10), ""; d.Total != "" {
			e.DisqueLibr = nettoyer(d.Pris+" / "+d.Total, 40)
		}
	})
	return err
}

func rangEtat(e string) int {
	if e == "running" {
		return 1
	}
	return 0
}

func (s *Suivi) lireBannis(ctx context.Context) error {
	type ban struct {
		Reseau string `json:"network"`
		Jusqua string `json:"banned_until"`
		Leve   nombre `json:"queued_for_unban"` // débloquée dans quelques secondes
	}
	var f struct {
		Noire      string          `json:"blacklist"`
		Permanents json.RawMessage `json:"perm_bans"`
		Actifs     json.RawMessage `json:"active_bans"`
	}
	if err := s.client.lire(ctx, "fail2ban", &f); err != nil {
		return err
	}
	var out []Banni
	for _, x := range []struct {
		brut json.RawMessage
		perm bool
	}{{f.Actifs, false}, {f.Permanents, true}} {
		var l []ban
		if json.Unmarshal(x.brut, &l) != nil { // absent, ou « {} » quand c'est vide
			continue
		}
		for _, b := range l {
			if len(out) < maxBannis && b.Leve == 0 {
				out = append(out, Banni{Reseau: seule(nettoyer(b.Reseau, 50)), Jusqua: nettoyer(b.Jusqua, 30), Permanent: x.perm})
			}
		}
	}
	for _, x := range strings.Fields(f.Noire) { // bloquées à la main
		r := seule(nettoyer(x, 50))
		i := slices.IndexFunc(out, func(b Banni) bool { return b.Reseau == r })
		switch {
		case i >= 0:
			out[i].Permanent, out[i].Jusqua = true, ""
		case len(out) < maxBannis:
			out = append(out, Banni{Reseau: r, Permanent: true})
		}
	}
	s.poser(func(e *Etat) { e.Bannis = out })
	return nil
}

func (s *Suivi) lireVersion(ctx context.Context) error {
	v, err := s.client.Version(ctx)
	if err == nil {
		s.poser(func(e *Etat) { e.Version = v })
	}
	return err
}

func (s *Suivi) lireBoites(ctx context.Context) error {
	var l []struct {
		Adresse  string `json:"username"`
		Active   nombre `json:"active"`
		Quota    nombre `json:"quota"`
		Pris     nombre `json:"quota_used"`
		Messages nombre `json:"messages"`
		IMAP     nombre `json:"last_imap_login"`
		SMTP     nombre `json:"last_smtp_login"`
		POP3     nombre `json:"last_pop3_login"`
		SSO      nombre `json:"last_sso_login"`
		SOGo     nombre `json:"last_sogo_login"`
		Creee    any    `json:"created"` // « 2026-01-31 10:00:00 » ; absent des vieux mailcow
		// Pas lu directement : PHP écrit « [] » quand il est vide.
		Attributs json.RawMessage `json:"attributes"`
	}
	if err := s.client.lire(ctx, "mailbox/all", &l); err != nil {
		return err
	}
	var out []Boite
	for _, x := range l[:min(len(l), MaxBoites)] {
		b := Boite{Adresse: nettoyer(x.Adresse, 254), Pourcent: -1, Octets: int64(x.Pris), Messages: int(x.Messages), Active: x.Active > 0, SansLogin: x.Active == 2,
			DerniereCnx: int64(max(x.IMAP, x.SMTP, x.POP3, x.SSO, x.SOGo))}
		if s, ok := x.Creee.(string); ok {
			if t, err := time.Parse(time.DateTime, s); err == nil {
				b.CreeLe = max(t.Unix(), 0)
			}
		}
		b.lireAcces(x.Attributs)
		if x.Quota > 0 {
			b.Pourcent = int(float64(x.Pris) / float64(x.Quota) * 100)
		}
		out = append(out, b)
	}
	slices.SortFunc(out, func(a, b Boite) int {
		return cmp.Or(cmp.Compare(b.Pourcent, a.Pourcent), cmp.Compare(b.Octets, a.Octets), cmp.Compare(a.Adresse, b.Adresse))
	})
	s.poser(func(e *Etat) { e.Boites = out })
	return nil
}

// lireAcces : protocoles ouverts et TLS exigé. Droit absent : pas montré.
func (b *Boite) lireAcces(attributs json.RawMessage) {
	var a map[string]nombre
	if json.Unmarshal(attributs, &a) != nil {
		return
	}
	for _, p := range [][2]string{{"IMAP", "imap_access"}, {"POP3", "pop3_access"}, {"SMTP", "smtp_access"}, {"Sieve", "sieve_access"}} {
		if v, ok := a[p[1]]; ok {
			b.Acces = append(b.Acces, Acces{Nom: p[0], Ouvert: v == 1})
		}
	}
	b.TLSRecu, b.TLSEnvoi = a["tls_enforce_in"] == 1, a["tls_enforce_out"] == 1
}

func (s *Suivi) lireDomaines(ctx context.Context) error {
	var l []struct {
		Nom    string `json:"domain_name"`
		Active nombre `json:"active"`
	}
	if err := s.client.lire(ctx, "domain/all", &l); err != nil {
		return err
	}
	out, avant := map[string]CleDKIM{}, s.Etat().Domaines
	var errs error
	for _, d := range l {
		nom := strings.ToLower(d.Nom)
		if d.Active == 0 || nom == "" || len(out) >= maxDomaines {
			continue
		}
		var k struct {
			Selecteur string `json:"dkim_selector"`
			Publique  string `json:"pubkey"`
		}
		if err := s.client.lire(ctx, "dkim/"+url.PathEscape(nom), &k); err != nil { // le domaine compte quand même
			out[nom], errs = avant[nom], errors.Join(errs, err)
			if ctx.Err() != nil {
				return err
			}
			continue
		}
		out[nom] = CleDKIM{Selecteur: nettoyer(k.Selecteur, 63), Publique: k.Publique}
	}
	s.retenirDomaines(ctx, out)
	return errs
}
