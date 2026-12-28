// SPDX-License-Identifier: GPL-3.0-or-later

package messagerie

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Connexions aux boîtes (SPEC § 378) : réussies, ratées, adresses bloquées,
// téléphones synchronisés, limites d'envoi atteintes.

const schemaConnexions = `
CREATE TABLE IF NOT EXISTS echecs (             -- mots de passe refusés
	id      INTEGER PRIMARY KEY,
	t       INTEGER NOT NULL,
	compte  TEXT NOT NULL,
	ip      TEXT NOT NULL,
	service TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS echecs_compte ON echecs(compte, t);
CREATE INDEX IF NOT EXISTS echecs_t ON echecs(t);
CREATE TABLE IF NOT EXISTS origines (           -- d'où chaque boîte est ouverte
	compte  TEXT NOT NULL,
	ip      TEXT NOT NULL,
	service TEXT NOT NULL,
	premier INTEGER NOT NULL,
	dernier INTEGER NOT NULL,
	n       INTEGER NOT NULL,
	PRIMARY KEY (compte, ip, service)
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS suspects (           -- mot de passe peut-être volé
	id      INTEGER PRIMARY KEY,
	t       INTEGER NOT NULL,
	compte  TEXT NOT NULL,
	ip      TEXT NOT NULL,
	service TEXT NOT NULL,
	essais  INTEGER NOT NULL                    -- ratés dans l'heure d'avant
);
CREATE TABLE IF NOT EXISTS transferts (         -- règle de tri qui envoie dehors
	compte  TEXT NOT NULL,
	vers    TEXT NOT NULL,
	premier INTEGER NOT NULL,
	dernier INTEGER NOT NULL,
	n       INTEGER NOT NULL,
	nouveau INTEGER NOT NULL,                   -- 1 : pas là pendant l'apprentissage
	PRIMARY KEY (compte, vers)
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS blocages (
	id     INTEGER PRIMARY KEY,
	t      INTEGER NOT NULL,
	reseau TEXT NOT NULL,
	motif  TEXT NOT NULL,
	jusqua INTEGER NOT NULL                     -- 0 : sans fin connue
);
CREATE INDEX IF NOT EXISTS blocages_t ON blocages(t);
CREATE TABLE IF NOT EXISTS appareils (          -- ActiveSync
	compte   TEXT NOT NULL,
	appareil TEXT NOT NULL,
	genre    TEXT NOT NULL,
	premier  INTEGER NOT NULL,
	dernier  INTEGER NOT NULL,
	PRIMARY KEY (compte, appareil)
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS evenements (         -- déjà reçus de Stalwart
	empreinte INTEGER PRIMARY KEY,
	t         INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS evenements_t ON evenements(t);
CREATE TABLE IF NOT EXISTS freins (             -- limite d'envoi atteinte
	id     INTEGER PRIMARY KEY,
	t      INTEGER NOT NULL,
	compte TEXT NOT NULL,
	regle  TEXT NOT NULL,
	ip     TEXT NOT NULL
);
`

const (
	fenetreEssais = 3600 // s
	essaisMemeIP  = 3
	essaisPartout = 10
	reculOrigine  = 86400 // une boîte suivie depuis un jour au moins
	maxEchecs     = 50_000
	maxOrigines   = 50_000
	maxBlocages   = 20_000
	maxAppareils  = 5_000
	joursAppareil = 90
)

// connexion : une ouverture de boîte, ou un refus.
type connexion struct {
	t                   int64
	compte, ip, service string
	ok                  bool
}

// Le début de la ligne compte : la suite peut citer un inconnu (numéro d'un
// message, nom de compte essayé), qui imiterait une autre ligne.
var (
	reOuverture = regexp.MustCompile(`^(imap|pop3|managesieve|submission)-login: (?:Login|Logged in): user=<([^>]+)>.*?\brip=([0-9A-Fa-f.:]+)`)
	reMauvais   = regexp.MustCompile(`^auth(?:-worker\(\d+\))?: (?:conn unix:[^:]*: )?(?:auth-worker<\d+>: )?(?:lua|sql)\(([^,)]+),([0-9A-Fa-f.:]+)(,<[^>]*>)?\): (?:Password mismatch|unknown user)`)
	reWebmail   = regexp.MustCompile(`^\[\d+\]: [^']{0,80}SOGoRootPage[^']{0,10} successful login from '(?:[0-9A-Fa-f.:]+, )*([0-9A-Fa-f.:]+)' for user '([^']+)'`)
	reRegleBan  = regexp.MustCompile(`^([0-9A-Fa-f.:]+) matched rule id \S+ \((.*)\)$`)
	reCompteRef = regexp.MustCompile(`(?:Login failed for user|Invalid password for|for user) '?([^\s']+)'?`)
	reServiceKO = regexp.MustCompile(`with service (\w+)`)
	reBan       = regexp.MustCompile(`^Banning ([0-9A-Fa-f.:/]+) for (\d+) minutes`)
	reListe     = regexp.MustCompile(`^Added host/network ([0-9A-Fa-f.:/]+) to (?:denylist|blacklist)`)
	reAppareil  = regexp.MustCompile(`/Microsoft-Server-ActiveSync\?(\S+) HTTP/[0-9.]+" 2`)
)

// refusDovecot : mot de passe refusé, pour une boîte ou pour envoyer (Postfix
// demande à Dovecot, sans numéro de session).
func refusDovecot(l ligneLog) (c connexion, ok bool) {
	x := reMauvais.FindStringSubmatch(l.Message)
	if x == nil {
		return c, false
	}
	c = connexion{t: int64(l.T), compte: x[1], ip: x[2], service: "smtp"}
	if x[3] != "" {
		c.service = "imap"
	}
	return c, true
}

// ouverture : ligne de Dovecot. Le webmail se connecte depuis l'intérieur :
// ses adresses privées ne disent rien.
func ouverture(l ligneLog) (c connexion, ok bool) {
	x := reOuverture.FindStringSubmatch(l.Message)
	if x == nil {
		return c, false
	}
	return connexion{int64(l.T), x[2], x[3], x[1], true}, publique(x[3])
}

func publique(ip string) bool {
	a, err := netip.ParseAddr(ip)
	return err == nil && !a.IsPrivate() && !a.IsLoopback() && !a.IsLinkLocalUnicast() && !a.IsUnspecified()
}

// refusConnexion : ligne de netfilter, qui cite celle du service. Celles des
// boîtes (« MAILCOWAUTH ») sont déjà dans le journal de Dovecot, qui a aussi
// les adresses que netfilter ne surveille pas.
func refusConnexion(l ligneLog) (c connexion, ok bool) {
	x := reRegleBan.FindStringSubmatch(l.Message)
	if x == nil {
		return c, false
	}
	c = connexion{t: int64(l.T), ip: x[1], service: "?"}
	if y := reCompteRef.FindStringSubmatch(x[2]); y != nil {
		c.compte = y[1]
	}
	switch y := reServiceKO.FindStringSubmatch(x[2]); {
	case y != nil:
		c.service = strings.ToLower(y[1])
	case strings.HasPrefix(x[2], "mailcow UI"):
		c.service = "interface"
	case strings.Contains(x[2], "SOGo"):
		c.service = "webmail"
	case strings.Contains(x[2], "SMTP") || strings.Contains(x[2], "SASL"):
		c.service = "smtp"
	}
	return c, true
}

// connexion : écrit, et repère un mot de passe sans doute volé : plusieurs
// essais ratés, puis une ouverture depuis une adresse jamais vue.
func (l *lot) connexion(c connexion) {
	c.compte, c.ip, c.service = strings.ToLower(nettoyer(c.compte, 254)), nettoyer(c.ip, 45), nettoyer(c.service, 20)
	if l.err != nil || surveillance(c.compte) {
		return
	}
	if !c.ok {
		_, l.err = l.tx.ExecContext(l.ctx, `INSERT INTO echecs(t, compte, ip, service) VALUES (?, ?, ?, ?)`, c.t, c.compte, c.ip, c.service)
		l.refus = append(l.refus, c)
		return
	}
	if c.compte == "" || !publique(c.ip) {
		return
	}
	connue, recul, err := l.origineConnue(c)
	if err != nil {
		l.err = err
		return
	}
	if !connue && recul {
		var memes, tous int
		if l.err = l.tx.QueryRowContext(l.ctx, `SELECT coalesce(sum(ip = ?), 0), count(*) FROM echecs WHERE compte = ? AND t BETWEEN ? AND ?`,
			c.ip, c.compte, c.t-fenetreEssais, c.t).Scan(&memes, &tous); l.err != nil {
			return
		}
		if memes >= essaisMemeIP || tous >= essaisPartout {
			if _, l.err = l.tx.ExecContext(l.ctx, `INSERT INTO suspects(t, compte, ip, service, essais) VALUES (?, ?, ?, ?, ?)`, c.t, c.compte, c.ip, c.service, tous); l.err != nil {
				return
			}
		}
	}
	_, l.err = l.tx.ExecContext(l.ctx, `INSERT INTO origines(compte, ip, service, premier, dernier, n) VALUES (?, ?, ?, ?4, ?4, 1)
		ON CONFLICT(compte, ip, service) DO UPDATE SET n = n + 1, premier = min(premier, excluded.premier), dernier = max(dernier, excluded.dernier)`, c.compte, c.ip, c.service, c.t)
}

// origineConnue : déjà vue pour cette boîte (même réseau : /24 ou /64, un
// téléphone change souvent d'adresse). recul : la boîte est suivie depuis
// assez longtemps pour juger.
func (l *lot) origineConnue(c connexion) (connue, recul bool, err error) {
	rows, err := l.tx.QueryContext(l.ctx, `SELECT ip, min(premier) FROM origines WHERE compte = ? GROUP BY ip`, c.compte)
	if err != nil {
		return false, false, err
	}
	defer rows.Close()
	r := Reseau(c.ip)
	for rows.Next() {
		var ip string
		var premier int64
		if err := rows.Scan(&ip, &premier); err != nil {
			return false, false, err
		}
		connue = connue || Reseau(ip) == r
		recul = recul || premier <= c.t-reculOrigine
	}
	return connue, recul, rows.Err()
}

// Reseau : le /24 ou le /64 d'une adresse.
func Reseau(ip string) string {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return ip
	}
	n := 24
	if a = a.Unmap(); a.Is6() {
		n = 64
	}
	p, err := a.Prefix(n)
	if err != nil {
		return ip
	}
	return p.String()
}

// netfilter : refus et blocages.
func (l *lot) netfilter(x ligneLog) {
	if c, ok := refusConnexion(x); ok {
		if !strings.Contains(x.Message, "MAILCOWAUTH") {
			l.connexion(c)
		}
		return
	}
	t := int64(x.T)
	if b := reBan.FindStringSubmatch(x.Message); b != nil {
		n, _ := strconv.ParseInt(b[2], 10, 32)
		l.blocage(t, b[1], "trop d'essais ratés", t+n*60)
	} else if b := reListe.FindStringSubmatch(x.Message); b != nil {
		l.blocage(t, b[1], "ajoutée à la liste", 0)
	}
}

func (l *lot) blocage(t int64, r, motif string, jusqua int64) {
	if l.err == nil {
		_, l.err = l.tx.ExecContext(l.ctx, `INSERT INTO blocages(t, reseau, motif, jusqua) VALUES (?, ?, ?, ?)`, t, seule(nettoyer(r, 50)), motif, jusqua)
	}
}

// seule : une adresse seule, sans « /32 ».
func seule(r string) string { return strings.TrimSuffix(strings.TrimSuffix(r, "/32"), "/128") }

// sogo : webmail et téléphones (ActiveSync).
func (l *lot) sogo(x ligneLog) {
	if l.err != nil {
		return
	}
	if y := reWebmail.FindStringSubmatch(x.Message); y != nil {
		l.connexion(connexion{int64(x.T), y[2], y[1], "webmail", true})
		return
	}
	y := reAppareil.FindStringSubmatch(x.Message)
	if y == nil {
		return
	}
	v, _ := url.ParseQuery(y[1]) // une partie illisible n'empêche pas le reste
	compte, id := strings.ToLower(nettoyer(v.Get("User"), 254)), nettoyer(v.Get("DeviceId"), 64)
	if compte == "" || id == "" {
		return
	}
	_, l.err = l.tx.ExecContext(l.ctx, `INSERT INTO appareils(compte, appareil, genre, premier, dernier) VALUES (?, ?, ?, ?4, ?4)
		ON CONFLICT(compte, appareil) DO UPDATE SET genre = excluded.genre, premier = min(premier, excluded.premier), dernier = max(dernier, excluded.dernier)`, compte, id, nettoyer(v.Get("DeviceType"), 40), int64(x.T))
}

// frein : une ligne de /get/logs/ratelimited.
type frein struct {
	T      nombre `json:"time"`
	Compte string `json:"user"`
	De     string `json:"from"`
	Regle  string `json:"rl_name"`
	IP     string `json:"ip"`
	Qid    string `json:"qid"`
}

func (l *lot) frein(f frein) {
	if l.err == nil {
		_, l.err = l.tx.ExecContext(l.ctx, `INSERT INTO freins(t, compte, regle, ip) VALUES (?, ?, ?, ?)`, int64(f.T), strings.ToLower(nettoyer(premierPas(f.Compte, f.De), 254)), nettoyer(f.Regle, 60), nettoyer(f.IP, 45))
	}
}

func premierPas(a, b string) string {
	if a == "" || a == "unknown" {
		return b
	}
	return a
}

// lireAppareils, lireFreins : toutes les cinq minutes (mailcow).
func (s *Suivi) lireAppareils(ctx context.Context) error {
	return ajouterLignes(ctx, s, "sogo", []string{"500", "3000", "9999"}, func(x ligneLog) (int64, uint64) { return int64(x.T), empreinte(x.Programme, x.Message) }, (*lot).sogo)
}

func (s *Suivi) lireFreins(ctx context.Context) error {
	return ajouterLignes(ctx, s, "ratelimited", []string{"100", "2000"}, func(x frein) (int64, uint64) { return int64(x.T), empreinte(x.Compte, x.De, x.Qid, x.Regle) }, (*lot).frein)
}

// ajouterLignes : lit un journal de mailcow à partir de ce qui est déjà lu.
func ajouterLignes[T any](ctx context.Context, s *Suivi, nom string, tailles []string, cle func(T) (int64, uint64), ajouter func(*lot, T)) error {
	c, err := lireCurseur(ctx, s.DB, nom)
	if err != nil {
		return err
	}
	l, err := remonter(ctx, s.client, "logs/"+nom, tailles, c.T, func(x T) int64 { t, _ := cle(x); return t })
	if err != nil || len(l) == 0 {
		return err
	}
	return s.ecriture(ctx, func(lo *lot) error {
		for i := len(l) - 1; i >= 0; i-- {
			if t, h := cle(l[i]); c.prendre(t, h) {
				ajouter(lo, l[i])
			}
		}
		return errors.Join(lo.err, ecrireCurseur(ctx, lo.tx, nom, c))
	})
}

// ecriture : une transaction hors du suivi des messages.
func (s *Suivi) ecriture(ctx context.Context, f func(*lot) error) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // sans effet après Commit
	l := &lot{ctx: ctx, tx: tx, parQid: map[string]*Message{}}
	if err := f(l); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.annoncer(l.refus)
	return nil
}

// MotRefuse : un mot de passe refusé. Sans le nom de la boîte : il est choisi par
// l'inconnu, et c'est parfois un mot de passe tapé au mauvais endroit.
type MotRefuse struct {
	Serveur, IP, Service string
	Le                   time.Time
}

// annoncer : refus écrits, pour le direct (SPEC § 510).
func (s *Suivi) annoncer(l []connexion) {
	if s.ApresRefus == nil || len(l) == 0 {
		return
	}
	nom := s.Etat().Nom
	for _, c := range l {
		s.ApresRefus(MotRefuse{nom, c.ip, c.service, time.Unix(c.t, 0)})
	}
}

func ecrireCurseur(ctx context.Context, q executeur, cle string, c curseur) error {
	b, err := json.Marshal(c)
	if err == nil {
		_, err = q.ExecContext(ctx, `INSERT OR REPLACE INTO lecture(cle, valeur) VALUES (?, ?)`, cle, string(b))
	}
	return err
}

// --- Lecture pour les pages ----------------------------------------------------

// Suspect : ouverture d'une boîte après des essais ratés, d'ailleurs.
type Suspect struct {
	T                   int64
	Compte, IP, Service string
	Essais              int
}

// Suspects depuis debut, les plus récents d'abord.
func (s *Suivi) Suspects(ctx context.Context, debut time.Time) (l []Suspect, err error) {
	err = s.lignes(ctx, func(scan func(...any) error) error {
		var x Suspect
		if err := scan(&x.T, &x.Compte, &x.IP, &x.Service, &x.Essais); err != nil {
			return err
		}
		l = append(l, x)
		return nil
	}, `SELECT max(t), compte, ip, service, max(essais) FROM suspects WHERE t >= ? GROUP BY compte, ip ORDER BY 1 DESC LIMIT 100`, debut.Unix())
	return l, err
}

// EchecCnx : essais ratés d'une adresse.
type EchecCnx struct {
	IP         string
	N, Comptes int
	Exemple    string // compte visé
	Services   string
	Dernier    int64
}

// EchecsCnx : adresses les plus insistantes, et le total.
func (s *Suivi) EchecsCnx(ctx context.Context, debut time.Time, limite int) (l []EchecCnx, total int, err error) {
	if err := s.DB.QueryRowContext(ctx, `SELECT count(*) FROM echecs WHERE t >= ?`, debut.Unix()).Scan(&total); err != nil {
		return nil, 0, err
	}
	err = s.lignes(ctx, func(scan func(...any) error) error {
		var x EchecCnx
		if err := scan(&x.IP, &x.N, &x.Comptes, &x.Exemple, &x.Services, &x.Dernier); err != nil {
			return err
		}
		l = append(l, x)
		return nil
	}, `SELECT ip, count(*), count(DISTINCT nullif(compte, '')), max(compte), group_concat(DISTINCT service), max(t) FROM echecs WHERE t >= ? GROUP BY ip ORDER BY 2 DESC, 6 DESC LIMIT ?`, debut.Unix(), limite)
	return l, total, err
}

// Blocage passé ou en cours.
type Blocage struct {
	T             int64
	Reseau, Motif string
	Jusqua        int64
	N             int // fois où cette adresse a été bloquée
}

// Blocages : une ligne par adresse, la plus récente d'abord.
func (s *Suivi) Blocages(ctx context.Context, debut time.Time, limite int) (l []Blocage, err error) {
	err = s.lignes(ctx, func(scan func(...any) error) error {
		var x Blocage
		if err := scan(&x.T, &x.Reseau, &x.Motif, &x.Jusqua, &x.N); err != nil {
			return err
		}
		l = append(l, x)
		return nil
	}, `SELECT max(t), reseau, motif, jusqua, count(*) FROM blocages WHERE t >= ? GROUP BY reseau ORDER BY 1 DESC LIMIT ?`, debut.Unix(), limite)
	return l, err
}

// Origine : adresse d'où une boîte est ouverte.
type Origine struct {
	Compte, IP, Services string
	Premier, Dernier     int64
	N                    int
}

// Origines d'une boîte, ou de toutes (compte vide), les plus récentes d'abord.
func (s *Suivi) Origines(ctx context.Context, compte string, debut time.Time, limite int) (l []Origine, err error) {
	err = s.lignes(ctx, func(scan func(...any) error) error {
		var x Origine
		if err := scan(&x.Compte, &x.IP, &x.Services, &x.Premier, &x.Dernier, &x.N); err != nil {
			return err
		}
		l = append(l, x)
		return nil
	}, `SELECT compte, ip, group_concat(service), min(premier), max(dernier), sum(n) FROM origines WHERE (? = '' OR compte = ?) AND dernier >= ? GROUP BY compte, ip ORDER BY 5 DESC LIMIT ?`, compte, compte, debut.Unix(), limite)
	return l, err
}

// Appareil synchronisé par ActiveSync.
type Appareil struct {
	Compte, ID, Genre string
	Premier, Dernier  int64
}

func (s *Suivi) Appareils(ctx context.Context, limite int) (l []Appareil, err error) {
	err = s.lignes(ctx, func(scan func(...any) error) error {
		var x Appareil
		if err := scan(&x.Compte, &x.ID, &x.Genre, &x.Premier, &x.Dernier); err != nil {
			return err
		}
		l = append(l, x)
		return nil
	}, `SELECT compte, appareil, genre, premier, dernier FROM appareils ORDER BY dernier DESC LIMIT ?`, limite)
	return l, err
}

// Frein : limite d'envoi atteinte.
type Frein struct {
	Compte, Regle string
	N             int
	Dernier       int64
}

func (s *Suivi) Freins(ctx context.Context, debut time.Time, limite int) (l []Frein, err error) {
	err = s.lignes(ctx, func(scan func(...any) error) error {
		var x Frein
		if err := scan(&x.Compte, &x.Regle, &x.N, &x.Dernier); err != nil {
			return err
		}
		l = append(l, x)
		return nil
	}, `SELECT compte, regle, count(*), max(t) FROM freins WHERE t >= ? GROUP BY compte, regle ORDER BY 3 DESC LIMIT ?`, debut.Unix(), limite)
	return l, err
}

// lignes : une question, une fonction par ligne.
func (s *Suivi) lignes(ctx context.Context, f func(scan func(...any) error) error, question string, args ...any) error {
	rows, err := s.DB.QueryContext(ctx, question, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := f(rows.Scan); err != nil {
			return err
		}
	}
	return rows.Err()
}
