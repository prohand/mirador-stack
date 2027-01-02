// SPDX-License-Identifier: GPL-3.0-or-later

package messagerie

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strings"
	"time"

	"mirador-stack/internal/server/heuresure"
)

// Détail d'une analyse antispam (SPEC § 412) : toutes les règles essayées,
// avec ce qu'elles ont trouvé. Gardé à part et sept jours seulement, comme les
// lignes de journal : c'est dix fois plus gros que le message lui-même.

const schemaAnalyses = `
CREATE TABLE IF NOT EXISTS analyses (
	message INTEGER PRIMARY KEY,
	t       INTEGER NOT NULL,
	detail  TEXT    NOT NULL                    -- JSON
);
CREATE INDEX IF NOT EXISTS analyses_t ON analyses(t);
CREATE TABLE IF NOT EXISTS regles (             -- une fois par règle, pas par message
	nom   TEXT PRIMARY KEY,
	texte TEXT NOT NULL
) WITHOUT ROWID;
`

const (
	maxAnalyses  = 50_000
	maxCompte    = 40 // règles qui ont compté, par message
	maxSansEffet = 80 // les autres
	maxOptions   = 5  // par règle
	maxRegles    = 5_000
)

// Regle antispam appliquée à un message.
type Regle struct {
	Nom    string   `json:"n"`
	Score  float64  `json:"s,omitempty"`
	Trouve []string `json:"o,omitempty"` // domaine, adresse, part de ressemblance…
	Texte  string   `json:"-"`           // explication de Rspamd, en anglais
}

// Analyse : détail gardé sept jours.
type Analyse struct {
	Ecrit  string  `json:"de,omitempty"` // expéditeur montré au lecteur
	Regles []Regle `json:"r,omitempty"`  // les plus lourdes d'abord ; une règle sans effet a un score de 0
}

// Regle : celle de ce nom, si elle a été appliquée.
func (a *Analyse) Regle(nom string) (Regle, bool) {
	if a != nil {
		if i := slices.IndexFunc(a.Regles, func(r Regle) bool { return r.Nom == nom }); i >= 0 {
			return a.Regles[i], true
		}
	}
	return Regle{}, false
}

func poids(s float64) float64 { return math.Abs(s) }

// detail : sansSujet : ce qu'une règle sur le sujet a trouvé n'est pas gardé.
func (a *analyse) detail(sansSujet bool) *Analyse {
	if len(a.Symboles) == 0 {
		return nil
	}
	d := &Analyse{Ecrit: nettoyer(strings.Trim(a.DeEcrit, "<> "), 254)}
	for nom, x := range a.Symboles {
		r := Regle{Nom: nettoyer(nom, 60), Score: float64(x.Score)}
		if math.IsNaN(r.Score) || math.IsInf(r.Score, 0) || r.Nom == "" {
			continue
		}
		if !sansSujet || !strings.Contains(strings.ToUpper(nom), "SUBJ") {
			for _, o := range x.Options[:min(len(x.Options), maxOptions)] {
				if o = nettoyer(o, 160); o != "" {
					r.Trouve = append(r.Trouve, o)
				}
			}
		}
		d.Regles = append(d.Regles, r)
	}
	slices.SortFunc(d.Regles, func(x, y Regle) int {
		switch {
		case poids(x.Score) > poids(y.Score):
			return -1
		case poids(x.Score) < poids(y.Score):
			return 1
		}
		return strings.Compare(x.Nom, y.Nom)
	})
	n := slices.IndexFunc(d.Regles, func(r Regle) bool { return r.Score == 0 })
	if n < 0 {
		n = len(d.Regles)
	}
	d.Regles = slices.Concat(d.Regles[:min(n, maxCompte)], d.Regles[n:min(len(d.Regles), n+maxSansEffet)])
	return d
}

func ecrireAnalyse(ctx context.Context, q executeur, message, t int64, d *Analyse) error {
	b, err := json.Marshal(d)
	if err == nil {
		_, err = q.ExecContext(ctx, `INSERT OR REPLACE INTO analyses(message, t, detail) VALUES (?, ?, ?)`, message, t, string(b))
	}
	return err
}

// expliquer : garde l'explication de chaque règle, une fois.
func expliquer(ctx context.Context, q executeur, textes map[string]string) error {
	for nom, texte := range textes {
		if _, err := q.ExecContext(ctx, `INSERT INTO regles(nom, texte) SELECT ?, ? WHERE (SELECT count(*) FROM regles) < ?
			ON CONFLICT(nom) DO UPDATE SET texte = excluded.texte WHERE texte != excluded.texte`, nom, texte, maxRegles); err != nil {
			return err
		}
	}
	return nil
}

func (a *analyse) textes(l map[string]string) {
	for nom, x := range a.Symboles {
		if len(x.Texte) > 0 && x.Texte[0] != "" {
			l[nettoyer(nom, 60)] = nettoyer(x.Texte[0], 200)
		}
	}
}

// completer : messages lus avant que le détail soit gardé. mailcow a encore
// leurs analyses (les mille dernières).
func completer(ctx context.Context, db *sql.DB, l []analyse, sansSujet bool) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // sans effet après Commit
	explications := map[string]string{}
	for i := range l {
		a := &l[i]
		id, t := nettoyer(strings.Trim(a.MsgID, "<> "), 300), int64(a.T)
		d := a.detail(sansSujet)
		if d == nil || id == "" || id == "undef" {
			continue
		}
		var message int64
		err := tx.QueryRowContext(ctx, `SELECT id FROM messages WHERE msgid = ? AND action != '' AND abs(score - ?) < 0.01 AND t BETWEEN ? AND ?
			AND id NOT IN (SELECT message FROM analyses) ORDER BY abs(t - ?) LIMIT 1`, id, float64(a.Score), t-rapproche, t+rapproche, t).Scan(&message)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err == nil {
			err = ecrireAnalyse(ctx, tx, message, t, d)
		}
		if err != nil {
			return err
		}
		a.textes(explications)
	}
	if err := expliquer(ctx, tx, explications); err != nil {
		return err
	}
	if err := ecrireCurseur(ctx, tx, "detail", curseur{T: heuresure.Maintenant().Unix()}); err != nil {
		return err
	}
	return tx.Commit()
}

// Analyse d'un message ; nil : effacée, ou jamais vue.
func (s *Suivi) Analyse(ctx context.Context, id int64) (*Analyse, error) {
	var brut string
	err := s.DB.QueryRowContext(ctx, `SELECT detail FROM analyses WHERE message = ?`, id).Scan(&brut)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	a := &Analyse{}
	if err == nil {
		err = json.Unmarshal([]byte(brut), a)
	}
	if err != nil {
		return nil, err
	}
	noms, args := map[string]int{}, []any{}
	for i, r := range a.Regles {
		noms[r.Nom], args = i, append(args, r.Nom)
	}
	if len(args) == 0 {
		return a, nil
	}
	return a, s.lignes(ctx, func(scan func(...any) error) error {
		var nom, texte string
		if err := scan(&nom, &texte); err != nil {
			return err
		}
		if i, ok := noms[nom]; ok {
			a.Regles[i].Texte = texte
		}
		return nil
	}, `SELECT nom, texte FROM regles WHERE nom IN (?`+strings.Repeat(", ?", len(args)-1)+`)`, args...)
}

// ActiviteIP : ce qu'une adresse a fait sur ce serveur.
type ActiviteIP struct {
	Messages, Refuses int // messages lus, et ceux que l'antispam a refusés
	Avant             int // refusés avant lecture
	Essais, Comptes   int // mots de passe ratés, et boîtes visées
	Blocages          int
	DernierBlocage    int64
}

// Activite d'une adresse depuis debut.
func (s *Suivi) Activite(ctx context.Context, ip string, debut time.Time) (a ActiviteIP, err error) {
	d := debut.Unix()
	err = s.DB.QueryRowContext(ctx, `SELECT
		(SELECT count(*) FROM messages WHERE t >= ?1 AND ip = ?2),
		(SELECT count(*) FROM messages WHERE t >= ?1 AND ip = ?2 AND etat = 'rejete'),
		(SELECT coalesce(sum(n), 0) FROM refus WHERE jour >= ?1 / 86400 AND ip = ?2),
		(SELECT count(*) FROM echecs WHERE t >= ?1 AND ip = ?2),
		(SELECT count(DISTINCT nullif(compte, '')) FROM echecs WHERE t >= ?1 AND ip = ?2),
		(SELECT count(*) FROM blocages WHERE t >= ?1 AND reseau IN (?2, ?2 || '/32', ?2 || '/128')),
		(SELECT coalesce(max(t), 0) FROM blocages WHERE t >= ?1 AND reseau IN (?2, ?2 || '/32', ?2 || '/128'))`, d, ip).
		Scan(&a.Messages, &a.Refuses, &a.Avant, &a.Essais, &a.Comptes, &a.Blocages, &a.DernierBlocage)
	return a, err
}
