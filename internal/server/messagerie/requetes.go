// SPDX-License-Identifier: GPL-3.0-or-later

package messagerie

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Filtre de la page Messagerie.
type Filtre struct {
	Debut, Fin int64    // s ; Fin 0 : maintenant
	Texte      string   // adresse, sujet, numéro, IP
	Etats      []string // un de ceux-là ; vide : tous
	Sens       string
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
	if len(f.Etats) > 0 {
		m := make([]any, len(f.Etats))
		for i, e := range f.Etats {
			m[i] = e
		}
		plus("etat IN (?"+strings.Repeat(", ?", len(m)-1)+")", m...)
	}
	if f.Sens != "" {
		plus("sens = ?", f.Sens)
	}
	if f.Compte != "" {
		plus("compte = ?", f.Compte)
	}
	for _, mot := range strings.Fields(f.Texte) { // tous les mots
		m := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(strings.Trim(mot, "<>")) + "%"
		plus(`(expediteur LIKE ? ESCAPE '\' OR sujet LIKE ? ESCAPE '\' OR msgid LIKE ? ESCAPE '\' OR qid LIKE ? ESCAPE '\' OR ip LIKE ? ESCAPE '\' OR compte LIKE ? ESCAPE '\'
			OR EXISTS (SELECT 1 FROM destinataires WHERE message = id AND (adresse LIKE ? ESCAPE '\' OR alias LIKE ? ESCAPE '\')))`, m, m, m, m, m, m, m, m)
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
	T                                 int64
	Livres, Autres, Refuses, Inconnus int
}

func (t Tranche) Total() int { return t.Livres + t.Autres + t.Refuses + t.Inconnus }

// Comptages : ce que chaque choix donnerait, les autres filtres gardés.
type Comptages struct {
	Etats, Sens                       map[string]int
	Durees                            []int // une par durée demandée
	TousEtats, TousSens, SurLaPeriode int
	Tranches                          []Tranche // alignées sur le début du filtre
}

// Compter : durees : débuts des périodes proposées, de la plus courte à la
// plus longue. Le filtre peut avoir ses propres dates. Une seule lecture de la
// base pour tous les nombres de la page.
func (s *Suivi) Compter(ctx context.Context, f Filtre, durees []int64, fin, pas int64) (c Comptages, err error) {
	c = Comptages{Etats: map[string]int{}, Sens: map[string]int{}, Durees: make([]int, len(durees)), Tranches: make([]Tranche, max(1, (fin-f.Debut+pas-1)/pas))}
	for i := range c.Tranches {
		c.Tranches[i].T = f.Debut + int64(i)*pas
	}
	tout := f
	tout.Etats, tout.Sens, tout.Debut, tout.Fin = nil, "", min(f.Debut, durees[len(durees)-1]), 0
	ou, args := tout.ou()
	// Rang de la période la plus courte qui contient le message, puis tranche.
	rang, debuts := "CASE", []any{}
	for i, d := range durees {
		rang += " WHEN t >= ? THEN " + strconv.Itoa(i)
		debuts = append(debuts, d)
	}
	rang += " ELSE " + strconv.Itoa(len(durees))
	rows, err := s.DB.QueryContext(ctx, `SELECT `+rang+` END, CASE WHEN t >= ? AND t < ? THEN (t - ?) / ? ELSE -1 END, etat, sens, count(*) FROM messages `+ou+` GROUP BY 1, 2, 3, 4`,
		slices.Concat(debuts, []any{f.Debut, fin, f.Debut, pas}, args)...) // #nosec G202 -- conditions écrites dans ce paquet, valeurs en paramètres
	if err != nil {
		return c, err
	}
	defer rows.Close()
	for rows.Next() {
		var rang, i, n int
		var etat, sens string
		if err := rows.Scan(&rang, &i, &etat, &sens, &n); err != nil {
			return c, err
		}
		bonEtat, bonSens := len(f.Etats) == 0 || slices.Contains(f.Etats, etat), f.Sens == "" || f.Sens == sens
		if bonEtat && bonSens {
			for j := rang; j < len(durees); j++ {
				c.Durees[j] += n
			}
		}
		if i < 0 { // hors de la période choisie
			continue
		}
		if bonSens {
			c.Etats[etat] += n
			c.TousEtats += n
		}
		if bonEtat {
			c.Sens[sens] += n
			c.TousSens += n
		}
		if !bonEtat || !bonSens {
			continue
		}
		c.SurLaPeriode += n
		if i < len(c.Tranches) {
			switch etat {
			case Livre:
				c.Tranches[i].Livres += n
			case Rejete, Echec:
				c.Tranches[i].Refuses += n
			case Inconnu:
				c.Tranches[i].Inconnus += n
			default:
				c.Tranches[i].Autres += n
			}
		}
	}
	return c, rows.Err()
}

// Lignes de journal d'un message, dans l'ordre.
func (s *Suivi) Lignes(ctx context.Context, id int64) (l []Ligne, err error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT t, programme, texte FROM lignes WHERE message = ? ORDER BY t, id LIMIT 500`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var x Ligne
		if err := rows.Scan(&x.T, &x.Programme, &x.Texte); err != nil {
			return nil, err
		}
		l = append(l, x)
	}
	return l, rows.Err()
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
	rows, err := s.DB.QueryContext(ctx, `SELECT compte, count(*), sum(max(nb_dest, 1)),
		sum(etat = 'echec'), max(t), ip, count(DISTINCT ip) FROM messages WHERE t >= ? AND compte != '' GROUP BY compte ORDER BY 3 DESC, 1 LIMIT ?`, debut.Unix(), limite)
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
