// SPDX-License-Identifier: GPL-3.0-or-later

// Package entrants : webhooks entrants (SPEC § 256). D'autres outils de
// supervision (Uptime Kuma, HetrixTools, Alertmanager, tout outil qui
// envoie du JSON) envoient leurs alertes à mirador, qui les montre
// et les notifie comme les siennes.
//
// Sécurité :
//   - un message ne fait qu'ouvrir ou fermer une alerte : jamais de
//     commande, jamais de réglage changé ;
//   - chaque webhook a son jeton (144 bits, gardé haché, montré une fois) ;
//   - corps limité (64 Ko, 100 alertes), débit limité (300 messages par
//     minute et par webhook, par la console), textes coupés et nettoyés.
//
// Coût : une ligne par alerte ouverte, 50 messages gardés par webhook ;
// une série par alerte (écrite chaque minute et à la réception).
package entrants

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Webhook : un webhook entrant réglé.
type Webhook struct {
	ID        int64
	Nom       string
	Format    string
	Gravite   string        // critical, warning, info : quand le message n'en dit rien
	FinAuto   time.Duration // fin d'une alerte que l'outil ne termine pas (0 = jamais)
	Actif     bool
	CreeLe    time.Time
	CreePar   string
	Recus     int64
	Refuses   int64
	DernierLe time.Time // dernier message accepté (zéro : jamais)
	Ouvertes  int       // alertes ouvertes (Lister)
}

// FinAutoDefaut : fin automatique d'une alerte sans message de fin.
const FinAutoDefaut = time.Hour

// Gravités possibles (mêmes valeurs que le moteur d'alertes).
var Gravites = []string{"critical", "warning", "info"}

// Erreurs.
var (
	ErrInconnu   = errors.New("webhook inconnu")
	ErrNomPris   = errors.New("ce nom est déjà pris")
	ErrNomVide   = errors.New("nom vide")
	ErrFormat    = errors.New("format inconnu")
	ErrGravite   = errors.New("gravité inconnue")
	ErrInactif   = errors.New("webhook désactivé")
	ErrNomLong   = errors.New("nom trop long (60 caractères au plus)")
	ErrFinAuto   = errors.New("fin automatique : de 5 min à 7 jours, ou jamais")
	ErrJetonVide = errors.New("jeton absent")
)

// Verifier : réglages acceptables.
func Verifier(w Webhook) error {
	w.Nom = strings.TrimSpace(w.Nom)
	switch {
	case w.Nom == "":
		return ErrNomVide
	case len([]rune(w.Nom)) > 60:
		return ErrNomLong
	case !FormatConnu(w.Format):
		return ErrFormat
	case !graviteConnue(w.Gravite):
		return ErrGravite
	case w.FinAuto != 0 && (w.FinAuto < 5*time.Minute || w.FinAuto > 7*24*time.Hour):
		return ErrFinAuto
	}
	return nil
}

func graviteConnue(g string) bool {
	for _, x := range Gravites {
		if x == g {
			return true
		}
	}
	return false
}

// Empreinte : SHA-256 du jeton (seule forme gardée en base).
func Empreinte(jeton string) string {
	e := sha256.Sum256([]byte(jeton))
	return hex.EncodeToString(e[:])
}

func nouveauJeton() (string, error) {
	b := make([]byte, 18) // 144 bits, comme les jetons des tâches « ping »
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// Creer : nouveau webhook. Renvoie son numéro et son jeton en clair (montré
// une seule fois).
func Creer(ctx context.Context, db *sql.DB, w Webhook, qui string, t time.Time) (int64, string, error) {
	w.Nom = strings.TrimSpace(w.Nom)
	if err := Verifier(w); err != nil {
		return 0, "", err
	}
	jeton, err := nouveauJeton()
	if err != nil {
		return 0, "", err
	}
	r, err := db.ExecContext(ctx, `INSERT INTO webhooks_entrants(nom, format, gravite, fin_auto, jeton, actif, cree_le, cree_par)
		VALUES (?, ?, ?, ?, ?, 1, ?, ?)`, w.Nom, w.Format, w.Gravite, int64(w.FinAuto/time.Second), Empreinte(jeton), t.Unix(), qui)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") && strings.Contains(err.Error(), "nom") {
			return 0, "", ErrNomPris
		}
		return 0, "", err
	}
	id, err := r.LastInsertId()
	return id, jeton, err
}

// Modifier : nom, gravité par défaut, fin automatique, actif (le format ne
// change pas : l'outil envoie toujours le même corps). Désactivé : ses
// alertes ouvertes se terminent (SPEC § 274 : leur message de fin serait
// refusé, elles restaient ouvertes pour toujours).
func Modifier(ctx context.Context, db *sql.DB, w Webhook, t time.Time) error {
	w.Nom = strings.TrimSpace(w.Nom)
	if err := Verifier(w); err != nil {
		return err
	}
	r, err := db.ExecContext(ctx, `UPDATE webhooks_entrants SET nom = ?, gravite = ?, fin_auto = ?, actif = ? WHERE id = ?`,
		w.Nom, w.Gravite, int64(w.FinAuto/time.Second), w.Actif, w.ID)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return ErrNomPris
		}
		return err
	}
	if n, _ := r.RowsAffected(); n == 0 {
		return ErrInconnu
	}
	if !w.Actif {
		_, err = db.ExecContext(ctx, `UPDATE webhooks_entrants_alertes SET ferme_le = ? WHERE webhook_id = ? AND ferme_le = 0`, t.Unix(), w.ID)
	}
	return err
}

// Terminer : fin d'une alerte ouverte, demandée à la main (message de fin
// perdu, sonde supprimée dans l'outil). ErrInconnu si elle n'est plus ouverte.
func Terminer(ctx context.Context, db *sql.DB, id int64, cle string, t time.Time) error {
	r, err := db.ExecContext(ctx, `UPDATE webhooks_entrants_alertes SET ferme_le = ? WHERE webhook_id = ? AND cle = ? AND ferme_le = 0`, t.Unix(), id, cle)
	if err != nil {
		return err
	}
	if n, _ := r.RowsAffected(); n == 0 {
		return ErrInconnu
	}
	return nil
}

// NouveauJeton : remplace le jeton (l'ancien est refusé aussitôt).
func NouveauJeton(ctx context.Context, db *sql.DB, id int64) (string, error) {
	jeton, err := nouveauJeton()
	if err != nil {
		return "", err
	}
	r, err := db.ExecContext(ctx, `UPDATE webhooks_entrants SET jeton = ? WHERE id = ?`, Empreinte(jeton), id)
	if err != nil {
		return "", err
	}
	if n, _ := r.RowsAffected(); n == 0 {
		return "", ErrInconnu
	}
	return jeton, nil
}

// Supprimer : le webhook, ses alertes (fermées par le moteur au tour
// suivant : leur série disparaît) et ses messages.
func Supprimer(ctx context.Context, db *sql.DB, id int64) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, q := range []string{`DELETE FROM webhooks_entrants_alertes WHERE webhook_id = ?`,
		`DELETE FROM webhooks_entrants_recus WHERE webhook_id = ?`,
		`DELETE FROM webhooks_entrants_machines WHERE webhook_id = ?`} {
		if _, err := tx.ExecContext(ctx, q, id); err != nil {
			return err
		}
	}
	r, err := tx.ExecContext(ctx, `DELETE FROM webhooks_entrants WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := r.RowsAffected(); n == 0 {
		return ErrInconnu
	}
	return tx.Commit()
}

const colonnes = `w.id, w.nom, w.format, w.gravite, w.fin_auto, w.actif, w.cree_le, w.cree_par, w.recus, w.refuses, w.dernier_le,
	(SELECT count(*) FROM webhooks_entrants_alertes a WHERE a.webhook_id = w.id AND a.ferme_le = 0)`

func lireLigne(s interface{ Scan(...any) error }) (Webhook, error) {
	var w Webhook
	var fin, cree, dernier int64
	err := s.Scan(&w.ID, &w.Nom, &w.Format, &w.Gravite, &fin, &w.Actif, &cree, &w.CreePar, &w.Recus, &w.Refuses, &dernier, &w.Ouvertes)
	w.FinAuto, w.CreeLe = time.Duration(fin)*time.Second, time.Unix(cree, 0)
	if dernier > 0 {
		w.DernierLe = time.Unix(dernier, 0)
	}
	return w, err
}

// Lister : tous les webhooks, par nom.
func Lister(ctx context.Context, db *sql.DB) ([]Webhook, error) {
	rows, err := db.QueryContext(ctx, `SELECT `+colonnes+` FROM webhooks_entrants w ORDER BY w.nom COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var l []Webhook
	for rows.Next() {
		w, err := lireLigne(rows)
		if err != nil {
			return nil, err
		}
		l = append(l, w)
	}
	return l, rows.Err()
}

// Lire : un webhook par son numéro.
func Lire(ctx context.Context, db *sql.DB, id int64) (Webhook, error) {
	w, err := lireLigne(db.QueryRowContext(ctx, `SELECT `+colonnes+` FROM webhooks_entrants w WHERE w.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return w, ErrInconnu
	}
	return w, err
}

// ParJeton : webhook de ce jeton (ErrInconnu sinon, ErrInactif s'il est
// désactivé). Le jeton n'est comparé que par son empreinte.
func ParJeton(ctx context.Context, db *sql.DB, jeton string) (Webhook, error) {
	if len(jeton) < 16 || len(jeton) > 64 {
		return Webhook{}, ErrInconnu
	}
	w, err := lireLigne(db.QueryRowContext(ctx, `SELECT `+colonnes+` FROM webhooks_entrants w WHERE w.jeton = ?`, Empreinte(jeton)))
	if errors.Is(err, sql.ErrNoRows) {
		return w, ErrInconnu
	}
	if err == nil && !w.Actif {
		return w, ErrInactif
	}
	return w, err
}

// --- Réception ------------------------------------------------------------------------

// Recu : un message reçu (« Derniers messages » de la page du webhook).
type Recu struct {
	Le     time.Time
	Statut int // code HTTP rendu
	Source string
	Resume string // ce que disait le message
	Effet  string // ce que mirador en a fait
}

// gardes : messages gardés par webhook.
const gardes = 50

// NoterRecu : ajoute un message reçu (et compte accepté ou refusé).
func NoterRecu(ctx context.Context, db *sql.DB, id int64, r Recu) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := noterRecuTx(ctx, tx, id, r); err != nil {
		return err
	}
	return tx.Commit()
}

func noterRecuTx(ctx context.Context, tx *sql.Tx, id int64, r Recu) error {
	if _, err := tx.ExecContext(ctx, `INSERT INTO webhooks_entrants_recus(webhook_id, le, statut, source, resume, effet) VALUES (?, ?, ?, ?, ?, ?)`,
		id, r.Le.Unix(), r.Statut, couper(r.Source, longueurSrc), couper(r.Resume, 300), couper(r.Effet, 200)); err != nil {
		return err
	}
	compte := `UPDATE webhooks_entrants SET refuses = refuses + 1 WHERE id = ?`
	args := []any{id}
	if r.Statut < 300 {
		compte = `UPDATE webhooks_entrants SET recus = recus + 1, dernier_le = ? WHERE id = ?`
		args = []any{r.Le.Unix(), id}
	}
	if _, err := tx.ExecContext(ctx, compte, args...); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM webhooks_entrants_recus WHERE webhook_id = ? AND id <= (
		SELECT id FROM webhooks_entrants_recus WHERE webhook_id = ? ORDER BY id DESC LIMIT 1 OFFSET ?)`, id, id, gardes)
	return err
}

// Recus : derniers messages d'un webhook, du plus récent au plus ancien.
func Recus(ctx context.Context, db *sql.DB, id int64, n int) ([]Recu, error) {
	rows, err := db.QueryContext(ctx, `SELECT le, statut, source, resume, effet FROM webhooks_entrants_recus
		WHERE webhook_id = ? ORDER BY id DESC LIMIT ?`, id, n)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var l []Recu
	for rows.Next() {
		var r Recu
		var le int64
		if err := rows.Scan(&le, &r.Statut, &r.Source, &r.Resume, &r.Effet); err != nil {
			return nil, err
		}
		r.Le = time.Unix(le, 0)
		l = append(l, r)
	}
	return l, rows.Err()
}

// Effets d'un message (colonne « Effet »).
const (
	EffetOuverte   = "alerte ouverte"
	EffetGardee    = "alerte toujours ouverte"
	EffetFermee    = "alerte terminée"
	EffetRien      = "rien : aucune alerte ouverte"
	EffetIgnore    = "ignoré"
	EffetEssai     = "essai reçu"
	EffetRefuse    = "refusé"
	EffetIllisible = "refusé : illisible"
	EffetTrop      = "refusé : trop d'alertes ouvertes"
	EffetSouvent   = "refusé : trop d'alertes en peu de temps"
)

// OuvertesMax : alertes ouvertes en même temps par webhook. Au-delà, une
// nouvelle est refusée et notée : un jeton volé ne peut pas remplir la base
// ni noyer les notifications (SPEC § 274).
const OuvertesMax = 500

// Ouvertures (nouvelle alerte, alerte rouverte, gravité changée) par webhook
// (SPEC § 303) : 1 000 d'avance, puis 500 par heure. Chacune écrit une ligne
// d'historique et une série : un jeton volé qui ouvre et ferme en boucle
// remplissait la base.
const (
	OuverturesReserve = 1000
	OuverturesHeure   = 500
)

// rangGravite : 0 pour la plus grave.
func rangGravite(g string) int {
	if i := slices.Index(Gravites, g); i >= 0 {
		return i
	}
	return len(Gravites)
}

// Appliquer : messages lus → alertes ouvertes, gardées ou terminées, et
// messages notés. Renvoie l'effet de chacun (même ordre) et vrai si une
// alerte a changé (le moteur est alors réveillé). credit : prend une
// ouverture du webhook, faux s'il n'en reste plus ; nil : pas de limite.
func Appliquer(ctx context.Context, db *sql.DB, w Webhook, ms []Message, t time.Time, credit func() bool) ([]string, bool, error) {
	if credit == nil {
		credit = func() bool { return true }
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = tx.Rollback() }()
	effets := make([]string, len(ms))
	change := false
	var ouvertes int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM webhooks_entrants_alertes WHERE webhook_id = ? AND ferme_le = 0`, w.ID).Scan(&ouvertes); err != nil {
		return nil, false, err
	}
	for i, m := range ms {
		var e string
		switch {
		case m.Ignorer:
			e = EffetIgnore + " : " + m.Raison
			if m.Cle == "essai" {
				e = EffetEssai
			}
		case m.Fin:
			r, err := tx.ExecContext(ctx, `UPDATE webhooks_entrants_alertes SET ferme_le = ?, vu_le = ?, texte = CASE WHEN ? != '' THEN ? ELSE texte END
				WHERE webhook_id = ? AND cle = ? AND ferme_le = 0`, t.Unix(), t.Unix(), m.Texte, m.Texte, w.ID, m.Cle)
			if err != nil {
				return nil, false, err
			}
			e = EffetRien
			if n, _ := r.RowsAffected(); n > 0 {
				e, change = EffetFermee, true
				ouvertes--
			}
		default:
			g := premier(m.Gravite, w.Gravite)
			var expire int64
			if m.SansFin && w.FinAuto > 0 {
				expire = t.Add(w.FinAuto).Unix()
			}
			var ferme int64
			var avant string
			err := tx.QueryRowContext(ctx, `SELECT ferme_le, gravite FROM webhooks_entrants_alertes WHERE webhook_id = ? AND cle = ?`, w.ID, m.Cle).Scan(&ferme, &avant)
			switch {
			case err == nil && ferme == 0: // déjà ouverte : mise à jour
				// Titre et source gardés : ils identifient l'alerte pour le
				// moteur. « CPU 91 % » puis « CPU 93 % » faisait une fausse fin
				// et une nouvelle notification à chaque message (SPEC § 274).
				// Gravité : une hausse passe toujours ; sans crédit, une baisse
				// attend (la plus grave reste affichée).
				if g != avant && !credit() && rangGravite(g) > rangGravite(avant) {
					g = avant
				}
				_, err = tx.ExecContext(ctx, `UPDATE webhooks_entrants_alertes SET gravite = ?, texte = ?, vu_le = ?, expire_le = ?
					WHERE webhook_id = ? AND cle = ?`, g, m.Texte, t.Unix(), expire, w.ID, m.Cle)
				e = EffetGardee
				change = true // la gravité peut avoir changé
			case (err == nil || errors.Is(err, sql.ErrNoRows)) && ouvertes >= OuvertesMax:
				e, err = EffetTrop, nil
			case (err == nil || errors.Is(err, sql.ErrNoRows)) && !credit():
				e, err = EffetSouvent, nil
			case err == nil || errors.Is(err, sql.ErrNoRows): // nouvelle (ou rouverte)
				_, err = tx.ExecContext(ctx, `INSERT INTO webhooks_entrants_alertes(webhook_id, cle, titre, source, gravite, texte, depuis, vu_le, expire_le, ferme_le)
					VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 0) ON CONFLICT(webhook_id, cle) DO UPDATE SET titre = excluded.titre, source = excluded.source,
					gravite = excluded.gravite, texte = excluded.texte, depuis = excluded.depuis, vu_le = excluded.vu_le,
					expire_le = excluded.expire_le, ferme_le = 0`, w.ID, m.Cle, m.Titre, m.Source, g, m.Texte, t.Unix(), t.Unix(), expire)
				e, change = EffetOuverte, true
				ouvertes++
			}
			if err != nil {
				return nil, false, err
			}
		}
		effets[i] = e
		resume := m.Titre
		if m.Texte != "" && m.Texte != m.Titre {
			resume += " : " + m.Texte
		}
		if err := noterRecuTx(ctx, tx, w.ID, Recu{Le: t, Statut: 200, Source: m.Source, Resume: resume, Effet: e}); err != nil {
			return nil, false, err
		}
	}
	return effets, change, tx.Commit()
}

// --- Alertes ---------------------------------------------------------------------------

// Alerte : une alerte reçue, ouverte ou fermée depuis peu.
type Alerte struct {
	Webhook     string // nom du webhook
	WebhookID   int64
	Cle, Titre  string
	Source      string
	Machine     string // machine du parc (choisie ou trouvée), "" sinon
	Gravite     string
	Texte       string
	Depuis, Vue time.Time
	Expire      time.Time // fin automatique (zéro : attendre la fin)
	Fermee      time.Time // zéro : ouverte
}

// gardeFermee : une alerte fermée reste écrite (série à 0) ce temps, pour
// que le moteur la ferme sans attendre que la série disparaisse (5 min).
const gardeFermee = 10 * time.Minute

// Nettoyer : ferme les alertes dont la fin automatique est passée, efface
// celles fermées depuis plus de 10 min. Renvoie vrai si une alerte a été
// fermée.
func Nettoyer(ctx context.Context, db *sql.DB, t time.Time) (bool, error) {
	r, err := db.ExecContext(ctx, `UPDATE webhooks_entrants_alertes SET ferme_le = expire_le
		WHERE ferme_le = 0 AND expire_le > 0 AND expire_le <= ?`, t.Unix())
	if err != nil {
		return false, err
	}
	n, _ := r.RowsAffected()
	_, err = db.ExecContext(ctx, `DELETE FROM webhooks_entrants_alertes WHERE ferme_le > 0 AND ferme_le < ?`, t.Add(-gardeFermee).Unix())
	return n > 0, err
}

// Alertes : alertes ouvertes et fermées depuis peu, machine résolue avec
// la liste des machines du parc (nil : pas de recherche).
func Alertes(ctx context.Context, db *sql.DB, machines []string) ([]Alerte, error) {
	rows, err := db.QueryContext(ctx, `SELECT w.nom, w.id, a.cle, a.titre, a.source, m.machine, a.gravite, a.texte,
		a.depuis, a.vu_le, a.expire_le, a.ferme_le
		FROM webhooks_entrants_alertes a JOIN webhooks_entrants w ON w.id = a.webhook_id
		LEFT JOIN webhooks_entrants_machines m ON m.webhook_id = a.webhook_id AND m.source = a.source
		ORDER BY a.ferme_le != 0, a.depuis DESC`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var l []Alerte
	for rows.Next() {
		var a Alerte
		var dep, vu, exp, fer int64
		var choix sql.NullString
		if err := rows.Scan(&a.Webhook, &a.WebhookID, &a.Cle, &a.Titre, &a.Source, &choix, &a.Gravite, &a.Texte, &dep, &vu, &exp, &fer); err != nil {
			return nil, err
		}
		a.Depuis, a.Vue = time.Unix(dep, 0), time.Unix(vu, 0)
		if exp > 0 {
			a.Expire = time.Unix(exp, 0)
		}
		if fer > 0 {
			a.Fermee = time.Unix(fer, 0)
		}
		a.Machine = choix.String
		// Aucun choix, ou machine choisie sortie du parc depuis : on cherche
		// d'après le nom.
		if !choix.Valid || machines != nil && choix.String != "" && !slices.Contains(machines, choix.String) {
			a.Machine = TrouverMachine(a.Source, machines)
		}
		l = append(l, a)
	}
	return l, rows.Err()
}

// TrouverMachine : machine du parc d'après le nom de la source. « nas »,
// « nas.lan », « nas · HTTPS », « NAS - ping » → nas. Le nom le plus long
// l'emporte (« pve1 » avant « pve »). "" si rien ne correspond.
func TrouverMachine(source string, machines []string) string {
	s := strings.ToLower(strings.TrimSpace(source))
	if s == "" {
		return ""
	}
	meilleur := ""
	for _, m := range machines {
		n := strings.ToLower(m)
		if n == "" || len(n) <= len(meilleur) || !strings.HasPrefix(s, n) {
			continue
		}
		if len(s) == len(n) || !lettreOuChiffre(s[len(n)]) {
			meilleur = m
		}
	}
	return meilleur
}

func lettreOuChiffre(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= '0' && b <= '9' || b == '_' || b >= 0x80
}

// --- Machines choisies -------------------------------------------------------------------

// Source : une source vue (sonde, hôte, client) et sa machine.
type Source struct {
	Nom     string
	Machine string // machine retenue
	Choisie bool   // choisie à la main (sinon trouvée d'après le nom)
}

// Sources : sources vues dans les messages gardés et les alertes d'un webhook.
func Sources(ctx context.Context, db *sql.DB, id int64, machines []string) ([]Source, error) {
	rows, err := db.QueryContext(ctx, `SELECT s.source, m.machine FROM (
			SELECT source FROM webhooks_entrants_recus WHERE webhook_id = ? AND source != ''
			UNION SELECT source FROM webhooks_entrants_alertes WHERE webhook_id = ? AND source != ''
			UNION SELECT source FROM webhooks_entrants_machines WHERE webhook_id = ?) s
		LEFT JOIN webhooks_entrants_machines m ON m.webhook_id = ? AND m.source = s.source
		ORDER BY s.source COLLATE NOCASE LIMIT 200`, id, id, id, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var l []Source
	for rows.Next() {
		var s Source
		var m sql.NullString
		if err := rows.Scan(&s.Nom, &m); err != nil {
			return nil, err
		}
		if m.Valid {
			s.Machine, s.Choisie = m.String, true
		} else {
			s.Machine = TrouverMachine(s.Nom, machines)
		}
		l = append(l, s)
	}
	return l, rows.Err()
}

// ChoisirMachine : machine d'une source ("" : aucune) ; auto vrai : retour
// à la recherche d'après le nom.
func ChoisirMachine(ctx context.Context, db *sql.DB, id int64, source, machine string, auto bool) error {
	source = strings.TrimSpace(source)
	if source == "" {
		return fmt.Errorf("source vide")
	}
	if auto {
		_, err := db.ExecContext(ctx, `DELETE FROM webhooks_entrants_machines WHERE webhook_id = ? AND source = ?`, id, source)
		return err
	}
	_, err := db.ExecContext(ctx, `INSERT INTO webhooks_entrants_machines(webhook_id, source, machine) VALUES (?, ?, ?)
		ON CONFLICT(webhook_id, source) DO UPDATE SET machine = excluded.machine`, id, couper(source, longueurSrc), machine)
	return err
}
