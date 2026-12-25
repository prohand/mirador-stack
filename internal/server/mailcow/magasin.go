// SPDX-License-Identifier: GPL-3.0-or-later

package mailcow

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"hash/fnv"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Base à part (mail.db), hors sauvegardes : ces données personnelles sont
// effacées après quelques jours et restent dans mailcow.
const schema = `
CREATE TABLE IF NOT EXISTS messages (
	id         INTEGER PRIMARY KEY,
	t          INTEGER NOT NULL,             -- s, premier signe du message
	qid        TEXT    NOT NULL DEFAULT '',  -- numéro de file Postfix
	msgid      TEXT    NOT NULL DEFAULT '',
	expediteur TEXT    NOT NULL DEFAULT '',
	sujet      TEXT    NOT NULL DEFAULT '',
	taille     INTEGER NOT NULL DEFAULT 0,
	ip         TEXT    NOT NULL DEFAULT '',
	compte     TEXT    NOT NULL DEFAULT '',  -- vide : message reçu
	score      REAL    NOT NULL DEFAULT 0,
	seuil      REAL    NOT NULL DEFAULT 0,
	action     TEXT    NOT NULL DEFAULT '',  -- vide : pas vu par Rspamd
	symboles   TEXT    NOT NULL DEFAULT '',  -- JSON
	raison     TEXT    NOT NULL DEFAULT '',
	etat       TEXT    NOT NULL,
	sens       TEXT    NOT NULL DEFAULT 'recu'
);
CREATE INDEX IF NOT EXISTS messages_t ON messages(t, etat, sens, compte);
CREATE INDEX IF NOT EXISTS messages_qid ON messages(qid) WHERE qid != '';
CREATE INDEX IF NOT EXISTS messages_msgid ON messages(msgid) WHERE msgid != '';
CREATE TABLE IF NOT EXISTS destinataires (
	message INTEGER NOT NULL,
	adresse TEXT    NOT NULL,
	statut  TEXT    NOT NULL DEFAULT '',     -- sent, deferred, bounced, expired
	relais  TEXT    NOT NULL DEFAULT '',
	reponse TEXT    NOT NULL DEFAULT '',
	delai   REAL    NOT NULL DEFAULT 0,
	t       INTEGER NOT NULL,
	alias   TEXT    NOT NULL DEFAULT '',     -- adresse écrite par l'expéditeur
	dossier TEXT    NOT NULL DEFAULT '',     -- où la boîte l'a rangé
	PRIMARY KEY (message, adresse)
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS lignes (            -- journaux d'un message
	id        INTEGER PRIMARY KEY,
	message   INTEGER NOT NULL,
	t         INTEGER NOT NULL,
	programme TEXT    NOT NULL,
	texte     TEXT    NOT NULL
);
CREATE INDEX IF NOT EXISTS lignes_message ON lignes(message);
CREATE TABLE IF NOT EXISTS refus (             -- refusés avant lecture
	jour       INTEGER NOT NULL,
	ip         TEXT    NOT NULL,
	motif      TEXT    NOT NULL,
	expediteur TEXT    NOT NULL,             -- du dernier
	vers       TEXT    NOT NULL,
	n          INTEGER NOT NULL,
	dernier    INTEGER NOT NULL,
	PRIMARY KEY (jour, ip, motif)
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS lecture (cle TEXT PRIMARY KEY, valeur TEXT NOT NULL) WITHOUT ROWID;
`

const (
	maxMessages = 200_000 // au-delà, les plus vieux partent
	maxRefus    = 20_000
	maxDest     = 100 // destinataires gardés par message
	maxSymboles = 12
	maxLignes   = 300_000 // lignes de journal, 7 jours au plus
	parMessage  = 200     // par message et par lecture
	joursLignes = 7
	rapproche   = 15 * 60 // s : lignes d'un même message
)

// États d'un message.
const (
	Livre   = "livre"
	Spam    = "spam"    // livré dans les indésirables
	Attente = "attente" // le serveur d'en face n'en veut pas encore
	Echec   = "echec"   // renvoyé à l'expéditeur
	Rejete  = "rejete"  // refusé par Rspamd
	Reporte = "reporte" // « revenez plus tard » (liste grise)
	EnCours = "encours"
)

// Etats : dans l'ordre des filtres.
var Etats = []string{Livre, Spam, Attente, Echec, Rejete, Reporte, EnCours}

// Sens d'un message.
const (
	Recu    = "recu"
	Envoye  = "envoye"
	Interne = "interne" // d'une de vos boîtes à une autre
)

// Symbole : règle de Rspamd qui a compté.
type Symbole struct {
	Nom   string  `json:"n"`
	Score float64 `json:"s"`
}

// Destinataire d'un message.
type Destinataire struct {
	Adresse, Statut, Relais, Reponse string
	Delai                            float64
	T                                int64
	Alias, Dossier                   string
}

// Ligne de journal d'un message.
type Ligne struct {
	T                int64
	Programme, Texte string
}

// Message : tout ce qu'on sait de lui, sauf son contenu.
type Message struct {
	ID                                        int64
	T                                         int64
	Qid, MsgID, Expediteur, Sujet, IP, Compte string
	Taille                                    int64
	Score, Seuil                              float64
	Action, Raison, Etat, Sens                string
	Symboles                                  []Symbole
	Dest                                      []Destinataire

	supprime bool
	lignes   []Ligne // pas encore écrites
	absorbe  []int64 // messages fondus dans celui-ci
}

func (m *Message) dest(adresse string, t int64) *Destinataire {
	for i := range m.Dest {
		if strings.EqualFold(m.Dest[i].Adresse, adresse) {
			return &m.Dest[i]
		}
	}
	if len(m.Dest) >= maxDest || adresse == "" {
		return nil
	}
	m.Dest = append(m.Dest, Destinataire{Adresse: nettoyer(adresse, 254), T: t})
	return &m.Dest[len(m.Dest)-1]
}

func (m *Message) etat() string {
	var envoyes, attente, rates int
	for _, d := range m.Dest {
		switch d.Statut {
		case "sent":
			envoyes++
		case "deferred":
			attente++
		case "bounced", "expired", "undeliverable":
			rates++
		}
	}
	switch {
	case m.Action == "reject" || m.Raison != "" && !strings.HasPrefix(m.Raison, "4"):
		return Rejete
	case rates > 0:
		return Echec
	case attente > 0:
		return Attente
	case envoyes > 0 && (m.Action == "add header" || m.Action == "rewrite subject"):
		return Spam
	case envoyes > 0:
		return Livre
	case m.Raison != "" || m.Action == "soft reject" || m.Action == "greylist":
		return Reporte
	}
	return EnCours
}

func domaine(adresse string) string {
	return strings.ToLower(adresse[strings.LastIndexByte(adresse, '@')+1:])
}

// sens : domaines : ceux de mailcow. Un expéditeur sans connexion n'est des
// vôtres que s'il vient du réseau interne : sinon, n'importe qui peut écrire
// votre adresse.
func (m *Message) sens(domaines map[string]CleDKIM) string {
	if m.Compte == "" {
		ip, err := netip.ParseAddr(m.IP)
		if _, nous := domaines[domaine(m.Expediteur)]; !nous || err != nil || !ip.IsPrivate() && !ip.IsLoopback() {
			return Recu
		}
	}
	for _, d := range m.Dest {
		if _, nous := domaines[domaine(d.Adresse)]; !nous && !strings.HasPrefix(d.Relais, "dovecot") {
			return Envoye
		}
	}
	if len(m.Dest) == 0 {
		return Envoye
	}
	return Interne
}

// analyse : une ligne de /get/logs/rspamd-history.
type analyse struct {
	T        nombre   `json:"unix_time"`
	Score    nombre   `json:"score"`
	Seuil    nombre   `json:"required_score"`
	Action   string   `json:"action"`
	IP       string   `json:"ip"`
	Compte   string   `json:"user"`
	De       string   `json:"sender_smtp"`
	DeEcrit  string   `json:"sender_mime"`
	Vers     []string `json:"rcpt_smtp"`
	Sujet    string   `json:"subject"`
	MsgID    string   `json:"message-id"`
	Taille   nombre   `json:"size"`
	Symboles map[string]struct {
		Score nombre `json:"score"`
	} `json:"symbols"`
}

func (a *analyse) symboles() (l []Symbole) {
	for n, s := range a.Symboles {
		if s.Score != 0 {
			l = append(l, Symbole{nettoyer(n, 60), float64(s.Score)})
		}
	}
	slices.SortFunc(l, func(x, y Symbole) int { // les plus lourds d'abord
		ax, ay := max(x.Score, -x.Score), max(y.Score, -y.Score)
		switch {
		case ax > ay:
			return -1
		case ax < ay:
			return 1
		}
		return strings.Compare(x.Nom, y.Nom)
	})
	return l[:min(len(l), maxSymboles)]
}

// curseur : dernière seconde lue, et les lignes déjà prises dans cette
// seconde (d'autres peuvent encore y arriver).
type curseur struct {
	T    int64    `json:"t"`
	Vues []uint64 `json:"vues,omitempty"`
}

func empreinte(parts ...string) uint64 {
	h := fnv.New64a()
	for _, p := range parts {
		_, _ = h.Write([]byte(p))
		_, _ = h.Write([]byte{0})
	}
	return h.Sum64()
}

// prendre : la ligne est-elle nouvelle ? Appelé de la plus vieille à la plus
// récente.
func (c *curseur) prendre(t int64, e uint64) bool {
	switch {
	case t < c.T || t == c.T && slices.Contains(c.Vues, e):
		return false
	case t > c.T:
		c.T, c.Vues = t, nil
	}
	c.Vues = append(c.Vues, e)
	return true
}

func lireCurseur(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, cle string) (c curseur, err error) {
	var brut string
	err = q.QueryRowContext(ctx, `SELECT valeur FROM lecture WHERE cle = ?`, cle).Scan(&brut)
	if errors.Is(err, sql.ErrNoRows) {
		return c, nil
	}
	if err == nil {
		err = json.Unmarshal([]byte(brut), &c)
	}
	return c, err
}

// lot : une écriture, en une transaction. Les messages touchés sont gardés en
// mémoire jusqu'à la fin.
type lot struct {
	ctx       context.Context
	tx        *sql.Tx
	sansSujet bool
	domaines  map[string]CleDKIM
	parQid    map[string]*Message
	touches   []*Message
	err       error
}

const colonnes = `id, t, qid, msgid, expediteur, sujet, taille, ip, compte, score, seuil, action, symboles, raison, etat, sens`

type lecteurSQL interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func lireMessages(ctx context.Context, q lecteurSQL, suite string, args ...any) (out []*Message, err error) {
	rows, err := q.QueryContext(ctx, `SELECT `+colonnes+` FROM messages `+suite, args...) // #nosec G202 -- suites écrites dans ce paquet, valeurs en paramètres
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		m, sym := &Message{}, ""
		if err := rows.Scan(&m.ID, &m.T, &m.Qid, &m.MsgID, &m.Expediteur, &m.Sujet, &m.Taille, &m.IP, &m.Compte, &m.Score, &m.Seuil, &m.Action, &sym, &m.Raison, &m.Etat, &m.Sens); err != nil {
			return nil, err
		}
		if sym != "" {
			_ = json.Unmarshal([]byte(sym), &m.Symboles) // écrit par nous
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func lireDest(ctx context.Context, q lecteurSQL, m *Message) error {
	rows, err := q.QueryContext(ctx, `SELECT adresse, statut, relais, reponse, delai, t, alias, dossier FROM destinataires WHERE message = ? ORDER BY adresse`, m.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var d Destinataire
		if err := rows.Scan(&d.Adresse, &d.Statut, &d.Relais, &d.Reponse, &d.Delai, &d.T, &d.Alias, &d.Dossier); err != nil {
			return err
		}
		m.Dest = append(m.Dest, d)
	}
	return rows.Err()
}

func (l *lot) charger(suite string, args ...any) *Message {
	if l.err != nil {
		return nil
	}
	ms, err := lireMessages(l.ctx, l.tx, suite, args...)
	if err != nil {
		l.err = err
		return nil
	}
	for _, m := range ms {
		for _, x := range l.touches { // déjà en mémoire, peut-être changé
			if x.ID == m.ID {
				return nil
			}
		}
		if l.err = lireDest(l.ctx, l.tx, m); l.err != nil {
			return nil
		}
		l.touches = append(l.touches, m)
		if x := l.parQid[m.Qid]; m.Qid != "" && (x == nil || x.ID < m.ID && x.ID != 0) {
			l.parQid[m.Qid] = m // ses lignes suivantes, sans relire la base
		}
		return m
	}
	return nil
}

func (l *lot) nouveau(t int64) *Message {
	m := &Message{T: t}
	l.touches = append(l.touches, m)
	return m
}

func (l *lot) deQid(qid string, t int64) *Message {
	m := l.connu(qid, t)
	if m == nil {
		m = l.nouveau(t)
		m.Qid = qid
	}
	l.parQid[qid] = m
	return m
}

// connu : message déjà vu ; nil sinon.
func (l *lot) connu(qid string, t int64) *Message {
	m := l.parQid[qid]
	if m == nil {
		// Un numéro court resservi des jours plus tard : dix jours au plus
		// (Postfix abandonne après cinq).
		m = l.charger(`WHERE qid = ? AND t > ? ORDER BY id DESC LIMIT 1`, qid, t-10*86400)
	}
	return m
}

func proche(a, b int64) bool { return a-b <= rapproche && b-a <= rapproche }

// postfix : applique une ligne.
func (l *lot) postfix(t int64, e evenement) {
	switch e.genre {
	case evRefus:
		if surveillance(e.de) {
			return
		}
		_, err := l.tx.ExecContext(l.ctx, `INSERT INTO refus(jour, ip, motif, expediteur, vers, n, dernier) VALUES (?, ?, ?, ?, ?, 1, ?)
			ON CONFLICT(jour, ip, motif) DO UPDATE SET n = n + 1, expediteur = excluded.expediteur, vers = excluded.vers, dernier = excluded.dernier`,
			t/86400, e.ip, motifRefus(e.reponse), nettoyer(e.de, 254), nettoyer(e.vers, 254), t)
		l.err = errors.Join(l.err, err)
		return
	case evDebut:
		m := l.deQid(e.qid, t)
		if (m.MsgID != "" || m.supprime) && t > m.T || !proche(t, m.T) { // numéro resservi
			m = l.nouveau(t)
			m.Qid = e.qid
			l.parQid[e.qid] = m
		}
		m.IP, m.Compte = e.ip, nettoyer(e.compte, 254)
		return
	}
	if e.genre == evVers && surveillance(e.vers) {
		return
	}
	var m *Message
	if e.genre == evVers || e.genre == evExpire {
		// Livraison d'un message dont le début n'a pas été lu (trop vieux, ou
		// surveillance de mailcow) : rien à en dire.
		if m = l.connu(e.qid, t); m == nil || m.supprime {
			return
		}
	} else {
		m = l.deQid(e.qid, t)
	}
	switch e.genre {
	case evMessageID:
		id := nettoyer(e.msgid, 300)
		if m.MsgID != "" && m.MsgID != id {
			m = l.nouveau(t)
			m.Qid = e.qid
			l.parQid[e.qid] = m
		}
		m.MsgID = id
		if id != "" && m.Action == "" {
			// Analyse de Rspamd arrivée avant : les deux n'en font qu'un.
			if a := l.chercher(t, func(x *Message) bool { return x.Qid == "" && x.MsgID == id }, `qid = '' AND msgid = ?`, id); a != nil {
				m.fusionner(a)
			}
		}
	case evDe:
		if surveillance(e.de) {
			m.supprime = true
			return
		}
		if m.Expediteur == "" {
			m.Expediteur = nettoyer(e.de, 254)
		}
		m.Taille = max(m.Taille, e.taille)
	case evVers:
		if e.alias != "" && !strings.EqualFold(e.alias, e.vers) { // l'alias laisse la place à la boîte
			m.Dest = slices.DeleteFunc(m.Dest, func(d Destinataire) bool { return d.Statut == "" && strings.EqualFold(d.Adresse, e.alias) })
		}
		if d := m.dest(e.vers, t); d != nil {
			if d.Alias == "" && !strings.EqualFold(e.alias, e.vers) {
				d.Alias = nettoyer(e.alias, 254)
			}
			d.Statut, d.Relais, d.Reponse, d.Delai, d.T = e.statut, nettoyer(e.relais, 200), nettoyer(e.reponse, 400), e.delai, t
		}
	case evRejet:
		m.Raison, m.IP = nettoyer(e.reponse, 400), e.ip
		if m.Expediteur == "" {
			m.Expediteur = nettoyer(e.de, 254)
		}
		m.dest(e.vers, t)
	case evExpire:
		for i := range m.Dest {
			if m.Dest[i].Statut == "deferred" {
				m.Dest[i].Statut, m.Dest[i].T = "expired", t
			}
		}
	}
}

// chercher : le message le plus proche dans le temps qui convient, en mémoire
// puis dans la base.
func (l *lot) chercher(t int64, convient func(*Message) bool, ou string, args ...any) *Message {
	var trouve *Message
	for _, m := range l.touches {
		if !m.supprime && proche(m.T, t) && convient(m) && (trouve == nil || abs(m.T-t) < abs(trouve.T-t)) {
			trouve = m
		}
	}
	if trouve != nil {
		return trouve
	}
	return l.charger(`WHERE `+ou+` AND t BETWEEN ? AND ? ORDER BY abs(t - ?) LIMIT 1`, append(args, t-rapproche, t+rapproche, t)...)
}

func abs(n int64) int64 { return max(n, -n) }

func (m *Message) fusionner(a *Message) {
	m.Score, m.Seuil, m.Action, m.Symboles, m.Sujet = a.Score, a.Seuil, a.Action, a.Symboles, a.Sujet
	if m.Expediteur == "" {
		m.Expediteur = a.Expediteur
	}
	if m.IP == "" {
		m.IP = a.IP
	}
	if m.Compte == "" {
		m.Compte = a.Compte
	}
	m.Taille, m.T = max(m.Taille, a.Taille), min(m.T, a.T)
	for _, d := range a.Dest {
		m.dest(d.Adresse, d.T)
	}
	m.lignes = append(m.lignes, a.lignes...)
	if a.ID != 0 {
		m.absorbe = append(m.absorbe, a.ID)
	}
	a.supprime = true
}

// garder : la ligne telle quelle, pour la page du message.
func (l *lot) garder(x ligneLog) {
	c := reQid.FindStringSubmatch(x.Message)
	if c == nil || !strings.ContainsAny(c[1], "0123456789") || l.sansSujet && strings.Contains(strings.ToLower(x.Message), "header subject") {
		return
	}
	if m := l.connu(c[1], int64(x.T)); m != nil {
		m.garder(x)
	}
}

func (m *Message) garder(x ligneLog) {
	if !m.supprime && len(m.lignes) < parMessage {
		m.lignes = append(m.lignes, Ligne{int64(x.T), nettoyer(x.Programme, 40), nettoyer(x.Message, 800)})
	}
}

// dovecot : ce que la boîte a fait du message. Le même Message-ID peut servir
// plusieurs fois (liste de diffusion) : la boîte doit être la bonne.
func (l *lot) dovecot(x ligneLog) {
	r, ok := lireDovecot(x.Message)
	if !ok {
		return
	}
	t, id := int64(x.T), nettoyer(r.msgid, 300)
	pour := func(m *Message) *Destinataire {
		for i := range m.Dest {
			if strings.EqualFold(m.Dest[i].Adresse, r.boite) {
				return &m.Dest[i]
			}
		}
		return nil
	}
	var m *Message
	for _, y := range slices.Backward(l.touches) {
		if !y.supprime && y.Qid != "" && y.MsgID == id && pour(y) != nil {
			m = y
			break
		}
	}
	if m == nil {
		if m = l.charger(`WHERE qid != '' AND msgid = ? AND t > ? AND EXISTS (SELECT 1 FROM destinataires WHERE message = id AND adresse = ? COLLATE NOCASE)
			ORDER BY t DESC LIMIT 1`, id, t-10*86400, nettoyer(r.boite, 254)); m == nil {
			return
		}
	}
	if d := pour(m); d != nil && r.dossier != "" {
		d.Dossier = nettoyer(r.dossier, 200)
	}
	m.garder(x)
}

// rspamd : applique une analyse.
func (l *lot) rspamd(a analyse) {
	if surveillance(a.De) || surveillance(a.DeEcrit) || slices.ContainsFunc(a.Vers, surveillance) {
		return
	}
	t := int64(a.T)
	id := nettoyer(strings.Trim(a.MsgID, "<> "), 300)
	if id == "undef" {
		id = ""
	}
	de := nettoyer(a.De, 254)
	var m *Message
	if id != "" {
		m = l.chercher(t, func(x *Message) bool { return x.Action == "" && x.MsgID == id }, `action = '' AND msgid = ?`, id)
	} else { // sans identifiant : même expéditeur, même adresse
		m = l.chercher(t, func(x *Message) bool {
			return x.Action == "" && x.MsgID == "" && x.IP == a.IP && strings.EqualFold(x.Expediteur, de)
		}, `action = '' AND msgid = '' AND ip = ? AND expediteur = ? COLLATE NOCASE`, a.IP, de)
	}
	if m == nil {
		m = l.nouveau(t)
		m.MsgID = id
	}
	m.Score, m.Seuil, m.Action, m.Symboles = float64(a.Score), float64(a.Seuil), nettoyer(a.Action, 30), a.symboles()
	if m.Action == "" {
		m.Action = "no action"
	}
	if !l.sansSujet {
		m.Sujet = nettoyer(a.Sujet, 200)
	}
	if m.Expediteur == "" {
		m.Expediteur = de
	}
	if m.IP == "" {
		m.IP = nettoyer(a.IP, 45)
	}
	if m.Compte == "" && a.Compte != "unknown" {
		m.Compte = nettoyer(a.Compte, 254)
	}
	m.Taille = max(m.Taille, int64(a.Taille))
	// Pas encore de ligne de livraison : destinataires annoncés.
	if !slices.ContainsFunc(m.Dest, func(d Destinataire) bool { return d.Statut != "" }) {
		for _, v := range a.Vers {
			m.dest(v, t)
		}
	}
}

func (l *lot) finir() error {
	if l.err != nil {
		return l.err
	}
	// Fondus en dernier : leurs lignes passent d'abord à celui qui les garde.
	slices.SortStableFunc(l.touches, func(a, b *Message) int { return rangSupprime(a) - rangSupprime(b) })
	for _, m := range l.touches {
		if m.supprime {
			if m.ID != 0 {
				if err := l.effacer(m.ID); err != nil {
					return err
				}
			}
			continue
		}
		sym := ""
		if len(m.Symboles) > 0 {
			b, err := json.Marshal(m.Symboles)
			if err != nil {
				return err
			}
			sym = string(b)
		}
		var id any
		if m.ID != 0 {
			id = m.ID
		}
		r, err := l.tx.ExecContext(l.ctx, `INSERT OR REPLACE INTO messages(`+colonnes+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			id, m.T, m.Qid, m.MsgID, m.Expediteur, m.Sujet, m.Taille, m.IP, m.Compte, m.Score, m.Seuil, m.Action, sym, m.Raison, m.etat(), m.sens(l.domaines))
		if err != nil {
			return err
		}
		if m.ID == 0 {
			if m.ID, err = r.LastInsertId(); err != nil {
				return err
			}
		} else if _, err := l.tx.ExecContext(l.ctx, `DELETE FROM destinataires WHERE message = ?`, m.ID); err != nil {
			return err
		}
		for _, d := range m.Dest {
			if _, err := l.tx.ExecContext(l.ctx, `INSERT INTO destinataires(message, adresse, statut, relais, reponse, delai, t, alias, dossier) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				m.ID, d.Adresse, d.Statut, d.Relais, d.Reponse, d.Delai, d.T, d.Alias, d.Dossier); err != nil {
				return err
			}
		}
		for _, id := range m.absorbe {
			if _, err := l.tx.ExecContext(l.ctx, `UPDATE lignes SET message = ? WHERE message = ?`, m.ID, id); err != nil {
				return err
			}
		}
		for _, x := range m.lignes {
			if _, err := l.tx.ExecContext(l.ctx, `INSERT INTO lignes(message, t, programme, texte) VALUES (?, ?, ?, ?)`, m.ID, x.T, x.Programme, x.Texte); err != nil {
				return err
			}
		}
	}
	return nil
}

func rangSupprime(m *Message) int {
	if m.supprime {
		return 1
	}
	return 0
}

func (l *lot) effacer(id int64) error {
	for _, r := range []string{`DELETE FROM destinataires WHERE message = ?`, `DELETE FROM lignes WHERE message = ?`, `DELETE FROM messages WHERE id = ?`} {
		if _, err := l.tx.ExecContext(l.ctx, r, id); err != nil {
			return err
		}
	}
	return nil
}

// lecture : lignes reçues, de la plus récente à la plus vieille.
type lecture struct {
	postfix, dovecot []ligneLog
	rspamd           []analyse
}

// ecrire : Postfix, puis Rspamd, puis Dovecot.
func ecrire(ctx context.Context, db *sql.DB, lu lecture, sansSujet bool, domaines map[string]CleDKIM) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // sans effet après Commit
	cp, err := lireCurseur(ctx, tx, "postfix")
	if err != nil {
		return err
	}
	cr, err := lireCurseur(ctx, tx, "rspamd")
	if err != nil {
		return err
	}
	cd, err := lireCurseur(ctx, tx, "dovecot")
	if err != nil {
		return err
	}
	l := &lot{ctx: ctx, tx: tx, sansSujet: sansSujet, domaines: domaines, parQid: map[string]*Message{}}
	for _, x := range slices.Backward(lu.postfix) {
		if !cp.prendre(int64(x.T), empreinte(x.Programme, x.Message)) {
			continue
		}
		if e, ok := lirePostfix(x.Message); ok {
			l.postfix(int64(x.T), e)
		}
		l.garder(x)
	}
	for _, a := range slices.Backward(lu.rspamd) {
		if cr.prendre(int64(a.T), empreinte(a.MsgID, a.De, a.IP, strings.Join(a.Vers, ","), strconv.FormatFloat(float64(a.Score), 'g', -1, 64))) {
			l.rspamd(a)
		}
	}
	for _, x := range slices.Backward(lu.dovecot) {
		if cd.prendre(int64(x.T), empreinte(x.Programme, x.Message)) {
			l.dovecot(x)
		}
	}
	if err := l.finir(); err != nil {
		return err
	}
	for cle, c := range map[string]curseur{"postfix": cp, "rspamd": cr, "dovecot": cd} {
		b, err := json.Marshal(c)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO lecture(cle, valeur) VALUES (?, ?)`, cle, string(b)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// purger : au-delà de la durée gardée, et au-delà du nombre.
func purger(ctx context.Context, db *sql.DB, t time.Time, jours int) error {
	avant := t.AddDate(0, 0, -jours).Unix()
	for _, r := range []struct {
		sql string
		arg any
	}{
		{`DELETE FROM messages WHERE t < ?`, avant},
		{`DELETE FROM messages WHERE id <= (SELECT coalesce(max(id), 0) FROM messages) - ?`, maxMessages},
		{`DELETE FROM destinataires WHERE message NOT IN (SELECT id FROM messages) AND ? != 0`, 1},
		{`DELETE FROM lignes WHERE t < ?`, max(avant, t.AddDate(0, 0, -joursLignes).Unix())},
		{`DELETE FROM lignes WHERE id <= (SELECT coalesce(max(id), 0) FROM lignes) - ?`, maxLignes},
		{`DELETE FROM lignes WHERE message NOT IN (SELECT id FROM messages) AND ? != 0`, 1},
		{`DELETE FROM refus WHERE dernier < ?`, avant},
		{`DELETE FROM refus WHERE (jour, ip, motif) IN (SELECT jour, ip, motif FROM refus ORDER BY dernier DESC LIMIT -1 OFFSET ?)`, maxRefus},
	} {
		if _, err := db.ExecContext(ctx, r.sql, r.arg); err != nil {
			return err
		}
	}
	return nil
}

// vider : serveur retiré ou changé.
func vider(ctx context.Context, db *sql.DB) error {
	_, err := db.ExecContext(ctx, `DELETE FROM messages; DELETE FROM destinataires; DELETE FROM lignes; DELETE FROM refus; DELETE FROM lecture`)
	return err
}
