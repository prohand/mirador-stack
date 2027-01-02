// SPDX-License-Identifier: GPL-3.0-or-later

package messagerie

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"hash/fnv"
	"maps"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/server/heuresure"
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
	sens       TEXT    NOT NULL DEFAULT 'recu',
	nb_dest    INTEGER NOT NULL DEFAULT 0    -- destinataires, même au-delà des cent gardés
);
CREATE INDEX IF NOT EXISTS messages_t ON messages(t, etat, sens, compte);
CREATE INDEX IF NOT EXISTS messages_qid ON messages(qid) WHERE qid != '';
CREATE INDEX IF NOT EXISTS messages_msgid ON messages(msgid) WHERE msgid != '';
CREATE INDEX IF NOT EXISTS messages_encours ON messages(t) WHERE etat = 'encours';
CREATE TABLE IF NOT EXISTS destinataires (
	message INTEGER NOT NULL,
	adresse TEXT    NOT NULL,
	statut  TEXT    NOT NULL DEFAULT '',     -- sent, deferred, bounced, expired, retire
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
	// Une analyse est datée du début de l'examen et écrite à la fin : une lente
	// (antivirus, DNS) arrive après des plus récentes.
	retardAnalyse = 120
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
	// Inconnu : passé par l'antispam, puis plus rien. Le plus souvent, un mail
	// d'avant la première lecture, dont mailcow n'avait plus les lignes de
	// Postfix (SPEC § 413).
	Inconnu = "inconnu"
)

// sansNouvelle : au-delà, un message « en cours » ne l'est plus.
const sansNouvelle = time.Hour

// Etats : dans l'ordre des filtres.
var Etats = []string{Livre, Spam, Attente, Echec, Rejete, Reporte, EnCours, Inconnu}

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
	NbDest                                    int
	Dest                                      []Destinataire

	supprime bool
	lignes   []Ligne // pas encore écrites
	absorbe  []int64 // messages fondus dans celui-ci
	detail   *Analyse
}

func (m *Message) dest(adresse string, t int64) *Destinataire {
	adresse = nettoyer(adresse, 254)
	for i := range m.Dest {
		if strings.EqualFold(m.Dest[i].Adresse, adresse) {
			return &m.Dest[i]
		}
	}
	if len(m.Dest) >= maxDest || adresse == "" {
		return nil
	}
	m.Dest = append(m.Dest, Destinataire{Adresse: adresse, T: t})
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
		case "bounced", "expired", "undeliverable", "retire":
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

// sens : domaines : ceux du serveur. Un expéditeur sans connexion n'est des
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
		if _, nous := domaines[domaine(d.Adresse)]; !nous && !strings.HasPrefix(d.Relais, "dovecot") && d.Relais != relaisLocal {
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
	Vers     textes   `json:"rcpt_smtp"`
	Sujet    string   `json:"subject"`
	MsgID    string   `json:"message-id"`
	Taille   nombre   `json:"size"`
	Symboles symboles `json:"symbols"`
}

// textes, symboles : Rspamd écrit une table vide « [] » ou « {} », et un texte
// seul à la place d'une liste. Rien de tout cela n'arrête la lecture.
type textes []string

func (l *textes) UnmarshalJSON(b []byte) error {
	*l = nil
	var un string
	if json.Unmarshal(b, (*[]string)(l)) != nil {
		if *l = nil; json.Unmarshal(b, &un) == nil && un != "" {
			*l = textes{un}
		}
	}
	return nil
}

type symboles map[string]struct {
	Score   nombre `json:"score"`
	Texte   textes `json:"description"`
	Options textes `json:"options"`
}

func (m *symboles) UnmarshalJSON(b []byte) error {
	var x map[string]struct {
		Score   nombre `json:"score"`
		Texte   textes `json:"description"`
		Options textes `json:"options"`
	}
	if json.Unmarshal(b, &x) != nil {
		x = nil
	}
	*m = x
	return nil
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
	// Recentes : empreinte et heure, quand les lignes n'arrivent pas dans
	// l'ordre (Rspamd).
	Recentes map[uint64]int64 `json:"recentes,omitempty"`
}

// prendreRetard : comme prendre, pour une ligne en retard de retardAnalyse au plus.
func (c *curseur) prendreRetard(t int64, e uint64) bool {
	if _, vue := c.Recentes[e]; vue || t < c.T-retardAnalyse {
		return false
	}
	if c.Recentes == nil {
		c.Recentes = map[uint64]int64{}
	}
	c.T, c.Recentes[e] = max(c.T, t), t
	return true
}

// oublier : ce qui ne peut plus revenir.
func (c *curseur) oublier() {
	maps.DeleteFunc(c.Recentes, func(_ uint64, t int64) bool { return t < c.T-retardAnalyse })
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
	textes    map[string]string // explication des règles
	touches   []*Message
	refus     []connexion // mots de passe refusés, pour le direct
	err       error
}

const colonnes = `id, t, qid, msgid, expediteur, sujet, taille, ip, compte, score, seuil, action, symboles, raison, etat, sens, nb_dest`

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
		if err := rows.Scan(&m.ID, &m.T, &m.Qid, &m.MsgID, &m.Expediteur, &m.Sujet, &m.Taille, &m.IP, &m.Compte, &m.Score, &m.Seuil, &m.Action, &sym, &m.Raison, &m.Etat, &m.Sens, &m.NbDest); err != nil {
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

// charger : messages de la base, sauf ceux déjà en mémoire.
func (l *lot) charger(suite string, args ...any) []*Message {
	if l.err != nil {
		return nil
	}
	ms, err := lireMessages(l.ctx, l.tx, suite, args...)
	if err != nil {
		l.err = err
		return nil
	}
	ms = slices.DeleteFunc(ms, func(m *Message) bool { // déjà en mémoire, peut-être changé
		return slices.ContainsFunc(l.touches, func(x *Message) bool { return x.ID == m.ID })
	})
	for _, m := range ms {
		if l.err = lireDest(l.ctx, l.tx, m); l.err != nil {
			return nil
		}
	}
	return ms
}

// prendre : message venu de la base, réécrit à la fin.
func (l *lot) prendre(m *Message) *Message {
	if m.ID == 0 || slices.Contains(l.touches, m) {
		return m
	}
	l.touches = append(l.touches, m)
	if x := l.parQid[m.Qid]; m.Qid != "" && (x == nil || x.ID < m.ID && x.ID != 0) {
		l.parQid[m.Qid] = m // ses lignes suivantes, sans relire la base
	}
	return m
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
		if ms := l.charger(`WHERE qid = ? AND t > ? ORDER BY id DESC LIMIT 1`, qid, t-10*86400); len(ms) > 0 {
			m = l.prendre(ms[0])
		}
	}
	return m
}

func proche(a, b int64) bool { return a-b <= rapproche && b-a <= rapproche }

// postfix : applique une ligne.
func (l *lot) postfix(t int64, e evenement) {
	switch e.genre {
	case evRefus:
		if surveillance(e.de) && !publique(e.ip) {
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
	if e.genre == evVers || e.genre == evExpire || e.genre == evDe || e.genre == evRetire {
		// Suite d'un message dont le début n'a pas été lu (trop vieux, ou
		// surveillance de mailcow) : rien à en dire. « from= » revient à chaque
		// nouvel essai de Postfix, pendant cinq jours.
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
			if a := l.chercher(t, func(x *Message) bool { return x.Qid == "" && x.MsgID == id },
				func(x *Message) int { return ecart(m.IP, x.IP, m.T, x.T, true) }, `qid = '' AND msgid = ?`, id); a != nil {
				m.fusionner(a)
			}
		}
	case evDe:
		if surveillance(e.de) && !publique(m.IP) { // venu d'ailleurs : quelqu'un l'imite
			m.supprime = true
			return
		}
		if m.Expediteur == "" {
			m.Expediteur = nettoyer(e.de, 254)
		}
		m.Taille, m.NbDest = max(m.Taille, e.taille), max(m.NbDest, e.nbDest)
	case evVers:
		e.vers, e.alias = nettoyer(e.vers, 254), nettoyer(e.alias, 254)
		if e.alias != "" && !strings.EqualFold(e.alias, e.vers) { // l'alias laisse la place à la boîte
			m.Dest = slices.DeleteFunc(m.Dest, func(d Destinataire) bool { return d.Statut == "" && strings.EqualFold(d.Adresse, e.alias) })
		}
		if d := m.dest(e.vers, t); d != nil {
			if d.Alias == "" && !strings.EqualFold(e.alias, e.vers) {
				d.Alias = e.alias
			}
			d.Statut, d.Relais, d.Reponse, d.Delai, d.T = e.statut, nettoyer(e.relais, 200), nettoyer(e.reponse, 400), e.delai, t
		}
	case evRejet:
		m.Raison, m.IP = nettoyer(e.reponse, 400), e.ip
		if m.Expediteur == "" {
			m.Expediteur = nettoyer(e.de, 254)
		}
		m.dest(e.vers, t)
	case evExpire, evRetire: // abandonné ; ou retiré de la file à la main
		for i := range m.Dest {
			if m.Dest[i].Statut == "deferred" {
				m.Dest[i].Statut, m.Dest[i].T = map[int]string{evExpire: "expired", evRetire: "retire"}[e.genre], t
			}
		}
	}
}

// chercher : parmi les messages qui conviennent, en mémoire et dans la base,
// celui du plus petit rang, puis le plus proche dans le temps.
func (l *lot) chercher(t int64, convient func(*Message) bool, rang func(*Message) int, ou string, args ...any) *Message {
	var trouve *Message
	for _, m := range slices.Concat(l.touches, l.charger(`WHERE `+ou+` AND t BETWEEN ? AND ? ORDER BY abs(t - ?) LIMIT 10`, append(args, t-rapproche, t+rapproche, t)...)) {
		if m.supprime || !proche(m.T, t) || !convient(m) {
			continue
		}
		if trouve == nil || cmp.Or(cmp.Compare(rang(m), rang(trouve)), cmp.Compare(abs(m.T-t), abs(trouve.T-t))) < 0 {
			trouve = m
		}
	}
	if trouve == nil || l.err != nil {
		return nil
	}
	return l.prendre(trouve)
}

// ecart entre un message et une analyse du même Message-ID. Un mail transféré
// ou envoyé en deux fois repasse avec le même : l'adresse d'où il vient
// d'abord, puis l'ordre (arrivée, puis analyse), puis un destinataire commun.
func ecart(ip, ipAnalyse string, t, tAnalyse int64, commun bool) (n int) {
	if ip != ipAnalyse {
		n += 4
	}
	if t > tAnalyse {
		n += 2
	}
	if !commun {
		n++
	}
	return n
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
	m.Taille, m.T, m.NbDest = max(m.Taille, a.Taille), min(m.T, a.T), max(m.NbDest, a.NbDest)
	for _, d := range a.Dest {
		m.dest(d.Adresse, d.T)
	}
	m.lignes = append(m.lignes, a.lignes...)
	if a.detail != nil {
		m.detail = a.detail
	}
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
	l.transfert(x)
	t, id := int64(x.T), nettoyer(r.msgid, 300)
	boite := nettoyer(r.boite, 254)
	pour := func(m *Message) (d *Destinataire) {
		for i := range m.Dest {
			switch {
			case strings.EqualFold(m.Dest[i].Adresse, boite):
				return &m.Dest[i]
			case d == nil && strings.EqualFold(sansMot(m.Dest[i].Adresse), boite):
				d = &m.Dest[i]
			}
		}
		return d
	}
	var m *Message
	for _, y := range slices.Backward(l.touches) {
		if !y.supprime && y.Qid != "" && y.MsgID == id && pour(y) != nil {
			m = y
			break
		}
	}
	if m == nil {
		ms := l.charger(`WHERE qid != '' AND msgid = ? AND t > ? ORDER BY t DESC LIMIT 20`, id, t-10*86400)
		i := slices.IndexFunc(ms, func(x *Message) bool { return pour(x) != nil })
		if i < 0 {
			return
		}
		m = l.prendre(ms[i])
	}
	if d := pour(m); d != nil && r.dossier != "" {
		d.Dossier = nettoyer(r.dossier, 200)
	}
	m.garder(x)
}

// sansMot : « alice+achats@example.org » arrive dans la boîte
// « alice@example.org ».
func sansMot(adresse string) string {
	avant, apres, ok := strings.Cut(adresse, "+")
	i := strings.LastIndexByte(apres, '@')
	if !ok || avant == "" || i < 0 {
		return adresse
	}
	return avant + apres[i:]
}

// rspamd : applique une analyse.
func (l *lot) rspamd(a analyse) {
	if !publique(a.IP) && (surveillance(a.De) || surveillance(a.DeEcrit) || slices.ContainsFunc(a.Vers, surveillance)) {
		return
	}
	t := int64(a.T)
	id := nettoyer(strings.Trim(a.MsgID, "<> "), 300)
	if id == "undef" {
		id = ""
	}
	if a.Sujet == "unknown" { // mail sans sujet
		a.Sujet = ""
	}
	de, ip := nettoyer(a.De, 254), nettoyer(a.IP, 45)
	rang := func(x *Message) int {
		return ecart(x.IP, ip, x.T, t, slices.ContainsFunc(a.Vers, func(v string) bool {
			return slices.ContainsFunc(x.Dest, func(d Destinataire) bool { return strings.EqualFold(d.Adresse, v) || strings.EqualFold(d.Alias, v) })
		}))
	}
	var m *Message
	if id != "" {
		m = l.chercher(t, func(x *Message) bool { return x.Action == "" && x.MsgID == id }, rang, `action = '' AND msgid = ?`, id)
	} else { // sans identifiant : même expéditeur, même adresse
		m = l.chercher(t, func(x *Message) bool {
			return x.Action == "" && x.MsgID == "" && x.IP == ip && strings.EqualFold(x.Expediteur, de)
		}, rang, `action = '' AND msgid = '' AND ip = ? AND expediteur = ? COLLATE NOCASE`, ip, de)
	}
	if m == nil {
		m = l.nouveau(t)
		m.MsgID = id
	}
	m.Score, m.Seuil, m.Action, m.Symboles = float64(a.Score), float64(a.Seuil), nettoyer(a.Action, 30), a.symboles()
	if m.Action == "" {
		m.Action = "no action"
	}
	m.detail = a.detail(l.sansSujet)
	a.textes(l.textes)
	if !l.sansSujet {
		m.Sujet = nettoyer(a.Sujet, 200)
	}
	if m.Expediteur == "" {
		m.Expediteur = de
	}
	if m.IP == "" {
		m.IP = ip
	}
	if m.Compte == "" && a.Compte != "unknown" {
		m.Compte = nettoyer(a.Compte, 254)
	}
	m.Taille, m.NbDest = max(m.Taille, int64(a.Taille)), max(m.NbDest, len(a.Vers))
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
		r, err := l.tx.ExecContext(l.ctx, `INSERT OR REPLACE INTO messages(`+colonnes+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			id, m.T, m.Qid, m.MsgID, m.Expediteur, m.Sujet, m.Taille, m.IP, m.Compte, m.Score, m.Seuil, m.Action, sym, m.Raison, m.etat(), m.sens(l.domaines), max(m.NbDest, len(m.Dest)))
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
			if _, err := l.tx.ExecContext(l.ctx, `INSERT OR REPLACE INTO destinataires(message, adresse, statut, relais, reponse, delai, t, alias, dossier) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				m.ID, d.Adresse, d.Statut, d.Relais, d.Reponse, d.Delai, d.T, d.Alias, d.Dossier); err != nil {
				return err
			}
		}
		for _, id := range m.absorbe {
			for _, r := range []string{`UPDATE lignes SET message = ? WHERE message = ?`, `UPDATE OR REPLACE analyses SET message = ? WHERE message = ?`} {
				if _, err := l.tx.ExecContext(l.ctx, r, m.ID, id); err != nil {
					return err
				}
			}
		}
		if m.detail != nil {
			if err := ecrireAnalyse(l.ctx, l.tx, m.ID, m.T, m.detail); err != nil {
				return err
			}
		}
		for _, x := range m.lignes {
			if _, err := l.tx.ExecContext(l.ctx, `INSERT INTO lignes(message, t, programme, texte) VALUES (?, ?, ?, ?)`, m.ID, x.T, x.Programme, x.Texte); err != nil {
				return err
			}
		}
	}
	return expliquer(l.ctx, l.tx, l.textes)
}

func rangSupprime(m *Message) int {
	if m.supprime {
		return 1
	}
	return 0
}

func (l *lot) effacer(id int64) error {
	for _, r := range []string{`DELETE FROM destinataires WHERE message = ?`, `DELETE FROM lignes WHERE message = ?`, `DELETE FROM analyses WHERE message = ?`, `DELETE FROM messages WHERE id = ?`} {
		if _, err := l.tx.ExecContext(l.ctx, r, id); err != nil {
			return err
		}
	}
	return nil
}

// lecture : lignes reçues, de la plus récente à la plus vieille.
type lecture struct {
	netfilter, postfix, dovecot []ligneLog
	rspamd                      []analyse
}

type executeur interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

// ecrire : les connexions ratées d'abord (une réussie se juge d'après elles),
// puis Postfix, Rspamd et Dovecot. refus : mots de passe refusés, une fois écrits.
func ecrire(ctx context.Context, db *sql.DB, lu lecture, sansSujet bool, domaines map[string]CleDKIM, refus func([]connexion)) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // sans effet après Commit
	curseurs := map[string]*curseur{}
	for _, cle := range []string{"netfilter", "postfix", "rspamd", "dovecot"} {
		c, err := lireCurseur(ctx, tx, cle)
		if err != nil {
			return err
		}
		curseurs[cle] = &c
	}
	l := &lot{ctx: ctx, tx: tx, sansSujet: sansSujet, domaines: domaines, parQid: map[string]*Message{}, textes: map[string]string{}}
	// Deux lignes identiques dans la même seconde (deux refus) : la deuxième
	// n'est pas la première relue.
	nouvelles := func(cle string, lignes []ligneLog, f func(ligneLog)) {
		fois := map[uint64]int{}
		for _, x := range slices.Backward(lignes) {
			h := empreinte(strconv.FormatInt(int64(x.T), 10), x.Programme, x.Message)
			if fois[h]++; curseurs[cle].prendre(int64(x.T), h+uint64(fois[h]-1)) { // #nosec G115 -- jamais négatif
				f(x)
			}
		}
	}
	nouvelles("netfilter", lu.netfilter, l.netfilter)
	// Un envoi réussi (Postfix) se juge d'après les refus notés par Dovecot.
	var dovecot []ligneLog
	nouvelles("dovecot", lu.dovecot, func(x ligneLog) {
		if c, ok := refusDovecot(x); ok {
			l.connexion(c)
			return
		}
		dovecot = append(dovecot, x)
	})
	nouvelles("postfix", lu.postfix, func(x ligneLog) {
		if e, ok := lirePostfix(x.Message); ok {
			l.postfix(int64(x.T), e)
			if e.genre == evDebut && e.compte != "" {
				l.connexion(connexion{int64(x.T), e.compte, e.ip, "smtp", true})
			}
		}
		l.garder(x)
	})
	for _, a := range slices.Backward(lu.rspamd) {
		if curseurs["rspamd"].prendreRetard(int64(a.T), empreinte(a.MsgID, a.De, a.IP, strings.Join(a.Vers, ","), strconv.FormatFloat(float64(a.Score), 'g', -1, 64))) {
			l.rspamd(a)
		}
	}
	for _, x := range dovecot {
		if c, ok := ouverture(x); ok {
			l.connexion(c)
			continue
		}
		l.dovecot(x)
	}
	curseurs["rspamd"].oublier()
	if err := l.finir(); err != nil {
		return err
	}
	for cle, c := range curseurs {
		if err := ecrireCurseur(ctx, tx, cle, *c); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	refus(l.refus)
	return nil
}

// vieillir : « en cours » depuis trop longtemps. Une ligne en retard remet
// l'état juste (Message.etat).
func vieillir(ctx context.Context, db *sql.DB, t time.Time) error {
	_, err := db.ExecContext(ctx, `UPDATE messages SET etat = 'inconnu' WHERE etat = 'encours' AND t < ?`, t.Add(-sansNouvelle).Unix())
	return err
}

// purger : au-delà de la durée gardée, et au-delà du nombre.
func purger(ctx context.Context, db *sql.DB, t time.Time, jours int) error {
	t = heuresure.PourPurger(t)
	avant := t.AddDate(0, 0, -jours).Unix()
	for _, r := range []struct {
		sql string
		arg any
	}{
		{`DELETE FROM messages WHERE t < ?`, avant},
		{`DELETE FROM messages WHERE id <= (SELECT coalesce(max(id), 0) FROM messages) - ?`, maxMessages},
		{`DELETE FROM destinataires WHERE message NOT IN (SELECT id FROM messages) AND ? != 0`, 1},
		{`DELETE FROM analyses WHERE message NOT IN (SELECT id FROM messages) AND ? != 0`, 1},
		{`DELETE FROM analyses WHERE t < ?`, max(avant, t.AddDate(0, 0, -joursLignes).Unix())},
		{`DELETE FROM analyses WHERE message IN (SELECT message FROM analyses ORDER BY t DESC LIMIT -1 OFFSET ?)`, maxAnalyses},
		{`DELETE FROM lignes WHERE t < ?`, max(avant, t.AddDate(0, 0, -joursLignes).Unix())},
		{`DELETE FROM lignes WHERE id <= (SELECT coalesce(max(id), 0) FROM lignes) - ?`, maxLignes},
		{`DELETE FROM lignes WHERE message NOT IN (SELECT id FROM messages) AND ? != 0`, 1},
		{`DELETE FROM refus WHERE dernier < ?`, avant},
		{`DELETE FROM refus WHERE (jour, ip, motif) IN (SELECT jour, ip, motif FROM refus ORDER BY dernier DESC LIMIT -1 OFFSET ?)`, maxRefus},
		{`DELETE FROM echecs WHERE t < ?`, avant},
		{`DELETE FROM echecs WHERE id <= (SELECT coalesce(max(id), 0) FROM echecs) - ?`, maxEchecs},
		{`DELETE FROM origines WHERE dernier < ?`, t.AddDate(0, 0, -JoursMax).Unix()}, // pour reconnaître une adresse
		{`DELETE FROM origines WHERE (compte, ip, service) IN (SELECT compte, ip, service FROM origines ORDER BY dernier DESC LIMIT -1 OFFSET ?)`, maxOrigines},
		{`DELETE FROM transferts WHERE dernier < ?`, t.AddDate(0, 0, -joursTransfert).Unix()},
		{`DELETE FROM transferts WHERE (compte, vers) IN (SELECT compte, vers FROM transferts ORDER BY dernier DESC LIMIT -1 OFFSET ?)`, maxTransferts},
		{`DELETE FROM suspects WHERE t < ?`, t.AddDate(0, 0, -JoursMax).Unix()},
		{`DELETE FROM blocages WHERE t < ?`, t.AddDate(0, 0, -JoursMax).Unix()},
		{`DELETE FROM blocages WHERE id <= (SELECT coalesce(max(id), 0) FROM blocages) - ?`, maxBlocages},
		{`DELETE FROM appareils WHERE dernier < ?`, t.AddDate(0, 0, -joursAppareil).Unix()},
		{`DELETE FROM appareils WHERE (compte, appareil) IN (SELECT compte, appareil FROM appareils ORDER BY dernier DESC LIMIT -1 OFFSET ?)`, maxAppareils},
		{`DELETE FROM evenements WHERE t < ?`, t.Unix() - reculEnvois - avanceMax},
		{`DELETE FROM freins WHERE t < ?`, avant},
		{`DELETE FROM freins WHERE id <= (SELECT coalesce(max(id), 0) FROM freins) - ?`, maxRefus},
	} {
		if _, err := db.ExecContext(ctx, r.sql, r.arg); err != nil {
			return err
		}
	}
	return nil
}

// oublierSujets : « garder aussi les sujets » décoché, ceux déjà écrits partent.
func oublierSujets(ctx context.Context, db *sql.DB) error {
	_, err := db.ExecContext(ctx, `UPDATE messages SET sujet = '' WHERE sujet != ''; DELETE FROM lignes WHERE texte LIKE '%header subject%'; DELETE FROM analyses WHERE detail LIKE '%SUBJ%'`)
	return err
}

// vider : serveur retiré ou changé.
func vider(ctx context.Context, db *sql.DB) error {
	_, err := db.ExecContext(ctx, `DELETE FROM messages; DELETE FROM destinataires; DELETE FROM lignes; DELETE FROM refus; DELETE FROM lecture;
		DELETE FROM echecs; DELETE FROM origines; DELETE FROM suspects; DELETE FROM transferts; DELETE FROM blocages; DELETE FROM appareils; DELETE FROM freins; DELETE FROM evenements; DELETE FROM analyses`)
	return err
}
