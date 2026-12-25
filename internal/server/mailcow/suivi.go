// SPDX-License-Identifier: GPL-3.0-or-later

package mailcow

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"mirador-stack/internal/server/secrets"
)

// CleReglage : table reglages. UsageCle : lie la clé chiffrée à ce réglage.
const (
	CleReglage = "mailcow"
	UsageCle   = "mailcow.cle_api"

	JoursDefaut, JoursMax = 7, 30
)

// Reglage : un serveur mailcow.
type Reglage struct {
	Actif     bool   `json:"actif"`
	Adresse   string `json:"adresse"`
	Cle       string `json:"cle"` // chiffrée
	Jours     int    `json:"jours"`
	SansSujet bool   `json:"sans_sujet,omitempty"`
}

// LireReglage : vide si jamais réglé.
func LireReglage(ctx context.Context, db *sql.DB) (r Reglage, err error) {
	var brut string
	err = db.QueryRowContext(ctx, `SELECT valeur FROM reglages WHERE cle = ?`, CleReglage).Scan(&brut)
	if errors.Is(err, sql.ErrNoRows) {
		return Reglage{Jours: JoursDefaut}, nil
	}
	if err == nil {
		err = json.Unmarshal([]byte(brut), &r)
	}
	if r.Jours < 1 || r.Jours > JoursMax {
		r.Jours = JoursDefaut
	}
	return r, err
}

// EnFile : message qui attend dans la file.
type EnFile struct {
	File, Qid, Expediteur, Dest, Raison string
	NbDest                              int
	Arrive, Taille                      int64
}

// EnQuarantaine : message gardé à part par mailcow.
type EnQuarantaine struct {
	Qid, Sujet, Expediteur, Dest, Action string
	Score                                float64
	Virus                                bool
	Le                                   int64
}

// Conteneur de mailcow.
type Conteneur struct {
	Nom, Etat, Image string
	Demarre          time.Time
}

// Banni : adresse bloquée par le filtre de mailcow.
type Banni struct {
	Reseau, Jusqua string
	Permanent      bool
}

// Boite : remplissage et dernière connexion.
type Boite struct {
	Adresse     string
	Pourcent    int // -1 : sans limite
	Octets      int64
	Messages    int
	Active      bool
	DerniereCnx int64
}

// CleDKIM d'un domaine.
type CleDKIM struct{ Selecteur, Publique string }

// Etat : dernière lecture de ce qui n'a pas d'historique (en mémoire).
type Etat struct {
	Le         time.Time // dernière lecture réussie
	Essai      time.Time
	Erreur     string // de la dernière lecture ; vide : réussie
	Version    string
	Disque     string // « 66% »
	DisqueLibr string // « 65G / 105G »
	File       []EnFile
	NbFile     int
	NbDiffere  int
	PlusVieux  int64 // arrivée du plus vieux message différé
	Quarant    []EnQuarantaine
	NbQuarant  int
	Conteneurs []Conteneur
	Bannis     []Banni
	Boites     []Boite
	Domaines   map[string]CleDKIM
	// Partiels : lectures annexes en échec (la page dit ce qui manque).
	Partiels     []string
	SansDossiers bool // journal de Dovecot illisible
}

const (
	maxFile      = 500
	maxQuarant   = 500
	maxBannis    = 500
	maxBoites    = 2000
	maxDomaines  = 50
	rythme       = time.Minute
	rythmeMoyen  = 5 * time.Minute
	rythmeLent   = time.Hour
	attenteEchec = 5 * time.Minute
)

// Suivi : la boucle, la base et l'état.
type Suivi struct {
	DB       *sql.DB // mail.db
	Reglages *sql.DB // mirador.db
	Cle      []byte  // clé des secrets
	Journal  *slog.Logger
	HTTP     *http.Client // tests

	mu      sync.Mutex
	etat    Etat
	regle   atomic.Bool
	tour    sync.Mutex // une lecture à la fois
	reveil  chan struct{}
	reveil1 sync.Once

	moyen, lent, echec time.Time
	enService          string // adresse lue la dernière fois
	client             *Client
	cleClient          string
	purge              time.Time
	sujetsOublies      bool
}

// Ouvrir crée les tables au besoin.
func (s *Suivi) Ouvrir(ctx context.Context) error {
	if _, err := s.DB.ExecContext(ctx, schema); err != nil {
		return err
	}
	r, err := LireReglage(ctx, s.Reglages)
	s.regle.Store(r.Adresse != "")
	return err
}

func (s *Suivi) canal() chan struct{} {
	s.reveil1.Do(func() { s.reveil = make(chan struct{}, 1) })
	return s.reveil
}

// Demander : lecture dans la foulée (réglage changé).
func (s *Suivi) Demander() {
	select {
	case s.canal() <- struct{}{}:
	default:
	}
}

// Etat : copie de la dernière lecture.
func (s *Suivi) Etat() Etat {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.etat
}

// ClesDKIM : domaines de mailcow, pour la vérification du DNS.
func (s *Suivi) ClesDKIM() map[string]CleDKIM { return s.Etat().Domaines }

func (s *Suivi) Boucle(ctx context.Context) {
	t := time.NewTicker(rythme)
	defer t.Stop()
	attente := time.NewTimer(20 * time.Second) // le démarrage d'abord
	defer attente.Stop()
	for {
		force := false
		select {
		case <-ctx.Done():
			return
		case <-attente.C:
		case <-t.C:
		case <-s.canal():
			force = true
		}
		if err := s.Tour(ctx, time.Now(), force); err != nil && ctx.Err() == nil {
			s.Journal.Warn("messagerie mailcow", "erreur", err)
		}
	}
}

// Essayer : réglage saisi, avant de l'enregistrer.
func (s *Suivi) Essayer(ctx context.Context, adresse, cle string) (string, error) {
	return NouveauClient(adresse, cle, s.HTTP).Version(ctx)
}

// Tour : une lecture.
func (s *Suivi) Tour(ctx context.Context, t time.Time, force bool) error {
	s.tour.Lock()
	defer s.tour.Unlock()
	r, err := LireReglage(ctx, s.Reglages)
	if err != nil {
		return err
	}
	if r.Adresse != s.enService {
		// Serveur retiré ou changé : rien de l'ancien ne reste. Au démarrage,
		// l'adresse d'avant est relue dans la base.
		var avant string
		if err := s.DB.QueryRowContext(ctx, `SELECT valeur FROM lecture WHERE cle = 'serveur'`).Scan(&avant); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if avant != r.Adresse {
			if err := vider(ctx, s.DB); err != nil {
				return err
			}
			if _, err := s.DB.ExecContext(ctx, `INSERT OR REPLACE INTO lecture(cle, valeur) VALUES ('serveur', ?)`, r.Adresse); err != nil {
				return err
			}
		}
		s.enService, s.moyen, s.lent, s.echec, s.client = r.Adresse, time.Time{}, time.Time{}, time.Time{}, nil
		s.poser(func(e *Etat) { *e = Etat{} })
	}
	if t.Sub(s.purge) >= time.Hour || t.Before(s.purge) {
		s.purge = t
		if err := purger(ctx, s.DB, t, r.Jours); err != nil {
			return err
		}
	}
	if r.SansSujet && !s.sujetsOublies {
		if err := oublierSujets(ctx, s.DB); err != nil {
			return err
		}
	}
	s.sujetsOublies = r.SansSujet
	if !r.Actif || r.Adresse == "" {
		s.poser(func(e *Etat) { *e = Etat{} })
		s.moyen, s.lent, s.client = time.Time{}, time.Time{}, nil
		return nil
	}
	if force {
		s.moyen, s.lent, s.echec = time.Time{}, time.Time{}, time.Time{}
	}
	if d := t.Sub(s.echec); d >= 0 && d < attenteEchec-rythme/2 {
		return nil
	}
	err = s.lire(ctx, t, r)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	s.poser(func(e *Etat) {
		e.Essai, e.Erreur = t, ""
		if err != nil {
			e.Erreur = err.Error()
			return
		}
		e.Le = t
	})
	s.echec = time.Time{}
	if err != nil {
		s.echec = t
	}
	return err
}

func (s *Suivi) poser(f func(*Etat)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f(&s.etat)
}

func (s *Suivi) lire(ctx context.Context, t time.Time, r Reglage) error {
	if s.client == nil || s.cleClient != r.Cle {
		cle, err := secrets.Dechiffrer(s.Cle, UsageCle, r.Cle)
		if err != nil {
			return errors.New("clé de l'API illisible : la saisir à nouveau")
		}
		s.client, s.cleClient = NouveauClient(r.Adresse, cle, s.HTTP), r.Cle
	}
	if s.Etat().Domaines == nil { // pour savoir ce qui est interne
		if err := s.lireDomaines(ctx); err != nil {
			s.Journal.Debug("messagerie mailcow : domaines", "erreur", err)
		}
	}
	if err := s.lireMessages(ctx, r.SansSujet); err != nil {
		return err
	}
	if err := s.lireFile(ctx); err != nil {
		return err
	}
	moyen, lent := t.Sub(s.moyen) >= rythmeMoyen, t.Sub(s.lent) >= rythmeLent
	if !moyen && !lent {
		return nil
	}
	// Le reste peut manquer sans empêcher de suivre les messages.
	garder := s.Etat().Partiels
	var partiels []string
	if !lent { // les échecs des lectures lentes restent montrés
		for _, p := range garder {
			if p == "boîtes" || p == "domaines" || p == "version" {
				partiels = append(partiels, p)
			}
		}
	}
	essayer := func(nom string, f func(context.Context) error) {
		if err := f(ctx); err != nil {
			partiels = append(partiels, nom)
			s.Journal.Debug("messagerie mailcow : lecture annexe", "quoi", nom, "erreur", err)
		}
	}
	if moyen {
		s.moyen = t
		essayer("quarantaine", func(ctx context.Context) error { return s.lireQuarantaine(ctx, r.SansSujet) })
		essayer("conteneurs", s.lireConteneurs)
		essayer("adresses bloquées", s.lireBannis)
	}
	if lent {
		s.lent = t
		essayer("version", s.lireVersion)
		essayer("boîtes", s.lireBoites)
		essayer("domaines", s.lireDomaines)
	}
	s.poser(func(e *Etat) { e.Partiels = partiels })
	return nil
}

// remonter : lit de plus en plus loin jusqu'à rejoindre ce qui est déjà lu.
func remonter[T any](ctx context.Context, c *Client, chemin string, tailles []string, depuis int64, date func(T) int64) (l []T, err error) {
	for _, n := range tailles {
		var brutes []json.RawMessage
		if err := c.lire(ctx, chemin+"/"+n, &brutes); err != nil {
			return nil, err
		}
		l = make([]T, 0, len(brutes))
		for _, b := range brutes {
			var x T
			if json.Unmarshal(b, &x) == nil { // une ligne bizarre n'arrête pas tout
				l = append(l, x)
			}
		}
		if len(l) == 0 || date(l[len(l)-1]) < depuis {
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
	date := func(l ligneLog) int64 { return int64(l.T) }
	var lu lecture
	// Dovecot en premier : tout message qu'il range est alors déjà dans les
	// lignes de Postfix, lues après. En panne : il ne manque que les dossiers.
	var errDovecot error
	if lu.dovecot, errDovecot = remonter(ctx, s.client, "logs/dovecot", []string{"300", "2000", "9999"}, cd.T, date); errDovecot != nil {
		s.Journal.Debug("messagerie mailcow : dossiers d'arrivée", "erreur", errDovecot)
	}
	s.poser(func(e *Etat) { e.SansDossiers = errDovecot != nil })
	// mailcow garde 10 000 lignes de Postfix et 1 000 analyses.
	lu.postfix, err = remonter(ctx, s.client, "logs/postfix", []string{"300", "2000", "9999"}, cp.T, date)
	if err != nil {
		return err
	}
	lu.rspamd, err = remonter(ctx, s.client, "logs/rspamd-history", []string{"30", "200", "1000"}, cr.T-retardAnalyse, func(a analyse) int64 { return int64(a.T) })
	if err != nil {
		return err
	}
	return ecrire(ctx, s.DB, lu, sansSujet, s.Etat().Domaines)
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
		q := EnQuarantaine{Qid: nettoyer(x.Qid, 30), Expediteur: nettoyer(x.De, 254), Dest: nettoyer(x.Vers, 254), Action: nettoyer(x.Action, 30), Score: float64(x.Score), Virus: x.Virus > 0, Le: int64(x.Le)}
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
	}
	var f struct {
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
			if len(out) < maxBannis {
				out = append(out, Banni{Reseau: nettoyer(strings.TrimSuffix(strings.TrimSuffix(b.Reseau, "/32"), "/128"), 50), Jusqua: nettoyer(b.Jusqua, 30), Permanent: x.perm})
			}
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
	}
	if err := s.client.lire(ctx, "mailbox/all", &l); err != nil {
		return err
	}
	var out []Boite
	for _, x := range l[:min(len(l), maxBoites)] {
		b := Boite{Adresse: nettoyer(x.Adresse, 254), Pourcent: -1, Octets: int64(x.Pris), Messages: int(x.Messages), Active: x.Active > 0,
			DerniereCnx: int64(max(x.IMAP, x.SMTP, x.POP3, x.SSO, x.SOGo))}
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
	s.poser(func(e *Etat) { e.Domaines = out })
	return errs
}

// Regle : un serveur est réglé (entrée du menu), sans lire la base.
func (s *Suivi) Regle() bool { return s.regle.Load() }

// Prevenir : réglage changé depuis l'interface.
func (s *Suivi) Prevenir(regle bool) {
	s.regle.Store(regle)
	s.Demander()
}
