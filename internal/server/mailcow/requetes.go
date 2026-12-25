// SPDX-License-Identifier: GPL-3.0-or-later

package mailcow

import (
	"context"
	"strings"
	"time"
)

// Filtre de la page Messagerie.
type Filtre struct {
	Debut, Fin int64  // s ; Fin 0 : maintenant
	Texte      string // adresse, sujet, numéro, IP
	Etat       string
	Sens       string // recus, envoyes
	Compte     string
	Avant      int64 // identifiant : page suivante
	Max        int
}

func (f Filtre) ou() (string, []any) {
	ou, args := []string{"t >= ?"}, []any{f.Debut}
	plus := func(s string, a ...any) { ou, args = append(ou, s), append(args, a...) }
	if f.Fin > 0 {
		plus("t < ?", f.Fin)
	}
	if f.Etat != "" {
		plus("etat = ?", f.Etat)
	}
	switch f.Sens {
	case "recus":
		plus("compte = ''")
	case "envoyes":
		plus("compte != ''")
	}
	if f.Compte != "" {
		plus("compte = ?", f.Compte)
	}
	for _, mot := range strings.Fields(f.Texte) { // tous les mots
		m := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(strings.Trim(mot, "<>")) + "%"
		plus(`(expediteur LIKE ? ESCAPE '\' OR sujet LIKE ? ESCAPE '\' OR msgid LIKE ? ESCAPE '\' OR qid LIKE ? ESCAPE '\' OR ip LIKE ? ESCAPE '\' OR compte LIKE ? ESCAPE '\'
			OR EXISTS (SELECT 1 FROM destinataires WHERE message = id AND adresse LIKE ? ESCAPE '\'))`, m, m, m, m, m, m, m)
	}
	return "WHERE " + strings.Join(ou, " AND "), args
}

// Lister : les plus récents d'abord ; encore : il y en a d'autres.
func (s *Suivi) Lister(ctx context.Context, f Filtre) (l []*Message, encore bool, err error) {
	ou, args := f.ou()
	if f.Avant > 0 {
		ou += ` AND (t, id) < (SELECT t, id FROM messages WHERE id = ?)`
		args = append(args, f.Avant)
	}
	if l, err = lireMessages(ctx, s.DB, ou+` ORDER BY t DESC, id DESC LIMIT ?`, append(args, f.Max+1)...); err != nil {
		return nil, false, err
	}
	if len(l) > f.Max {
		l, encore = l[:f.Max], true
	}
	for _, m := range l {
		if err := lireDest(ctx, s.DB, m); err != nil {
			return nil, false, err
		}
	}
	return l, encore, nil
}

// Un : un message ; nil s'il n'existe pas (ou plus).
func (s *Suivi) Un(ctx context.Context, id int64) (*Message, error) {
	l, err := lireMessages(ctx, s.DB, `WHERE id = ?`, id)
	if err != nil || len(l) == 0 {
		return nil, err
	}
	return l[0], lireDest(ctx, s.DB, l[0])
}

// Tranche : messages d'une durée.
type Tranche struct {
	T                       int64
	Livres, Autres, Refuses int
}

func (t Tranche) Total() int { return t.Livres + t.Autres + t.Refuses }

// Comptes par état, et dans le temps (pas en secondes, tranches alignées sur
// debut).
func (s *Suivi) Comptes(ctx context.Context, f Filtre, fin, pas int64) (parEtat map[string]int, tr []Tranche, err error) {
	f.Etat = ""
	ou, args := f.ou()
	parEtat = map[string]int{}
	tr = make([]Tranche, max(1, (fin-f.Debut+pas-1)/pas))
	for i := range tr {
		tr[i].T = f.Debut + int64(i)*pas
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT (t - ?) / ?, etat, count(*) FROM messages `+ou+` GROUP BY 1, 2`, append([]any{f.Debut, pas}, args...)...) // #nosec G202 -- conditions écrites dans ce paquet, valeurs en paramètres
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var i, n int
		var etat string
		if err := rows.Scan(&i, &etat, &n); err != nil {
			return nil, nil, err
		}
		parEtat[etat] += n
		if i >= 0 && i < len(tr) {
			switch etat {
			case Livre:
				tr[i].Livres += n
			case Rejete, Echec:
				tr[i].Refuses += n
			default:
				tr[i].Autres += n
			}
		}
	}
	return parEtat, tr, rows.Err()
}

// Envoi : ce qu'un compte a envoyé.
type Envoi struct {
	Compte      string
	N, Dest     int
	Echecs      int
	Dernier     int64
	DerniereIP  string
	NbAdresseIP int
}

// Envois : comptes qui ont envoyé depuis debut, les plus gros d'abord.
func (s *Suivi) Envois(ctx context.Context, debut time.Time, limite int) (l []Envoi, err error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT compte, count(*), coalesce(sum((SELECT count(*) FROM destinataires WHERE message = id)), 0),
		sum(etat = 'echec'), max(t), ip, count(DISTINCT ip) FROM messages WHERE t >= ? AND compte != '' GROUP BY compte ORDER BY 2 DESC, 1 LIMIT ?`, debut.Unix(), limite)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var e Envoi
		if err := rows.Scan(&e.Compte, &e.N, &e.Dest, &e.Echecs, &e.Dernier, &e.DerniereIP, &e.NbAdresseIP); err != nil {
			return nil, err
		}
		l = append(l, e)
	}
	return l, rows.Err()
}

// Refus : adresse refusée avant même d'envoyer son message.
type Refus struct {
	IP, Motif, Expediteur, Vers string
	N                           int
	Dernier                     int64
}

// ListeRefus : les plus insistantes d'abord, et le total.
func (s *Suivi) ListeRefus(ctx context.Context, debut time.Time, limite int) (l []Refus, total int, err error) {
	jour := debut.Unix() / 86400
	if err := s.DB.QueryRowContext(ctx, `SELECT coalesce(sum(n), 0) FROM refus WHERE jour >= ?`, jour).Scan(&total); err != nil {
		return nil, 0, err
	}
	// SQLite : avec max(), les autres colonnes viennent de la même ligne.
	rows, err := s.DB.QueryContext(ctx, `SELECT ip, motif, expediteur, vers, sum(n), max(dernier) FROM refus WHERE jour >= ? GROUP BY ip, motif ORDER BY 5 DESC, 6 DESC LIMIT ?`, jour, limite)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	for rows.Next() {
		var r Refus
		if err := rows.Scan(&r.IP, &r.Motif, &r.Expediteur, &r.Vers, &r.N, &r.Dernier); err != nil {
			return nil, 0, err
		}
		l = append(l, r)
	}
	return l, total, rows.Err()
}
