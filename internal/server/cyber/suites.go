// SPDX-License-Identifier: GPL-3.0-or-later

package cyber

import (
	"context"
	"database/sql"
	"math/bits"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Séries des nouvelles règles, écrites par le serveur (interne.go).
const (
	MetriqueSuite      = "mirador_cyber_suite"
	MetriqueHoraire    = "mirador_cyber_horaire"
	MetriqueSortie     = "mirador_cyber_sortie"
	MetriqueWebServi   = "mirador_cyber_web_servi"
	MetriqueWebRafale  = "mirador_cyber_web_attaques"
	MetriqueWinRate    = "mirador_cyber_win_rates"
	MetriqueInefficace = "mirador_cyber_blocage_inefficace"
	MetriqueWinVide    = "mirador_cyber_win_journal_vide"
	MetriqueLogs       = "mirador_cyber_logs"
	MetriqueSSH        = "mirador_cyber_ssh_attaque"
	MetriqueSSHLente   = "mirador_cyber_ssh_lente"
)

// --- Heures inhabituelles (SPEC § 358) ---------------------------------------------

// Un compte est « connu » après assez de jours : avant, tout est nouveau.
const (
	joursConnus     = 10 // jours différents avec au moins une connexion
	ancienneteMini  = 14 // jours entre la première connexion et aujourd'hui
	margeHeures     = 1  // heures voisines acceptées
	toutesLesHeures = 1<<24 - 1
)

func jourDe(t time.Time) int { return t.Year()*10000 + int(t.Month())*100 + t.Day() }

// elargir : chaque heure et ses voisines (23 h et 0 h se touchent).
func elargir(heures uint32) uint32 {
	for range margeHeures {
		heures |= heures<<1 | heures>>1 | heures>>23&1 | heures&1<<23
	}
	return heures & toutesLesHeures
}

// NoterHeure range la connexion et dit si son heure est inhabituelle pour ce
// compte sur cette machine. t : heure locale de l'interface.
func NoterHeure(ctx context.Context, db *sql.DB, machine, compte string, t time.Time) (bool, error) {
	if compte == "" {
		return false, nil
	}
	rows, err := db.QueryContext(ctx, `SELECT jour, heures FROM ssh_habitudes WHERE machine = ? AND compte = ? AND jour < ? AND jour >= ?`,
		machine, compte, jourDe(t), jourDe(t.Add(-gardeHabitudes)))
	if err != nil {
		return false, err
	}
	defer rows.Close()
	jours, premier, vues := 0, 0, uint32(0)
	for rows.Next() {
		var jour int
		var h uint32
		if err := rows.Scan(&jour, &h); err != nil {
			return false, err
		}
		if jours++; premier == 0 || jour < premier {
			premier = jour
		}
		vues |= h
	}
	if err := rows.Err(); err != nil {
		return false, err
	}
	_ = rows.Close()
	bit := uint32(1) << t.Hour()
	if _, err := db.ExecContext(ctx, `INSERT INTO ssh_habitudes(machine, compte, jour, heures) VALUES (?, ?, ?, ?)
		ON CONFLICT DO UPDATE SET heures = heures | excluded.heures`, machine, compte, jourDe(t), bit); err != nil {
		return false, err
	}
	if jours < joursConnus || premier > jourDe(t.AddDate(0, 0, -ancienneteMini)) || bits.OnesCount32(vues) == 0 {
		return false, nil
	}
	return elargir(vues)&bit == 0, nil
}

// --- Suites suspectes (SPEC § 353) -------------------------------------------------

// Raisons d'une connexion suspecte (détail d'un événement Entree).
const (
	RaisonNouvelle = "adresse nouvelle"
	RaisonEchecs   = "après beaucoup d'essais ratés"
	RaisonHoraire  = "heure inhabituelle"
	RaisonListe    = "adresse malveillante connue"
)

// fenetreSuite : temps laissé après l'entrée.
const fenetreSuite = time.Hour

// Suite : une connexion suspecte suivie d'un changement sensible.
type Suite struct {
	Machine, Adresse, Compte string
	Raisons                  string
	Etapes                   []string // ce qui a suivi, dans l'ordre
	Le                       time.Time
}

// Suites : celles dont l'entrée a moins de 24 heures. Une par machine et
// adresse ; 50 au plus.
func Suites(ctx context.Context, db *sql.DB, t time.Time) ([]Suite, error) {
	entrees, err := Lister(ctx, db, Filtre{Debut: t.Add(-24 * time.Hour), Fin: t, Types: []string{Entree}, Max: 200})
	if err != nil {
		return nil, err
	}
	slices.Reverse(entrees) // la plus ancienne d'abord : l'alerte ne change pas de texte
	var out []Suite
	vues := map[string]bool{}
	for _, e := range entrees {
		k := e.Machine + "\x00" + e.Adresse
		if vues[k] || len(out) >= 50 {
			continue
		}
		l, err := etapes(ctx, db, e)
		if err != nil {
			return nil, err
		}
		if len(l) == 0 {
			continue
		}
		vues[k] = true
		out = append(out, Suite{Machine: e.Machine, Adresse: e.Adresse, Compte: e.Compte, Raisons: e.Detail, Etapes: l, Le: e.Premier})
	}
	return out, nil
}

// etapes : changements sensibles de la machine dans l'heure après l'entrée.
func etapes(ctx context.Context, db *sql.DB, e Evenement) ([]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT texte FROM (
		SELECT le, detail AS texte FROM changements WHERE machine = ?1 AND type IN ('compte', 'droits', 'fichier', 'tache', 'suid') AND le BETWEEN ?2 AND ?3
		UNION ALL
		SELECT premiere, CASE type WHEN 'sortie' THEN 'Connexion vers une adresse malveillante : ' || adresse ELSE 'Journal de sécurité effacé' END
			FROM cyber_evenements WHERE machine = ?1 AND type IN ('sortie', 'journal_vide') AND seau >= ?2 - 600 AND premiere BETWEEN ?2 AND ?3)
		ORDER BY le LIMIT 10`, e.Machine, e.Premier.Unix(), e.Dernier.Add(fenetreSuite).Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out, rows.Err()
}

// EchecsRecents : connexions ratées d'une adresse sur une machine Windows.
func EchecsRecents(ctx context.Context, db *sql.DB, adresse string, debut time.Time) (n int, err error) {
	err = db.QueryRowContext(ctx, `SELECT coalesce(sum(n), 0) FROM cyber_evenements WHERE adresse = ? AND adresse != '' AND seau >= ? AND type = ?`,
		adresse, debut.Unix(), WinRate).Scan(&n)
	return n, err
}

// Somme : total par machine et par adresse d'un type depuis debut, à partir
// de mini.
func Somme(ctx context.Context, db *sql.DB, typ string, debut time.Time, mini, max int) ([]Evenement, error) {
	rows, err := db.QueryContext(ctx, `SELECT machine, adresse, sum(n) FROM cyber_evenements WHERE type = ? AND seau >= ?
		GROUP BY 1, 2 HAVING sum(n) >= ? ORDER BY 3 DESC, 1, 2 LIMIT ?`, typ, debut.Unix(), mini, max)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Evenement
	for rows.Next() {
		x := Evenement{Type: typ}
		if err := rows.Scan(&x.Machine, &x.Adresse, &x.N); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// DelaiBlocage : temps laissé aux machines pour relire la liste de blocage
// (toutes les 15 min) avant de dire que l'adresse passe encore.
const DelaiBlocage = 20 * time.Minute

// ApresBlocage : ce que l'adresse a encore fait sur la machine dans l'heure,
// une fois ce temps passé (SPEC § 609). Bannie par CrowdSec : les requêtes web
// refusées (403) sont celles que le proxy arrête, elles ne comptent pas ; une
// réponse inconnue non plus.
func ApresBlocage(ctx context.Context, db *sql.DB, typ, machine, adresse string, depuis, t time.Time, crowdsec bool) (n int, err error) {
	debut := depuis.Add(DelaiBlocage)
	if h := t.Add(-time.Hour); debut.Before(h) {
		debut = h
	}
	if debut.After(t) {
		return 0, nil
	}
	l, err := Details(ctx, db, typ, machine, adresse, debut, t, 1000)
	for _, x := range l {
		if crowdsec && typ == WebAttaque {
			code, err := strconv.Atoi(x.Detail[strings.LastIndex(x.Detail, " ")+1:])
			if err != nil || code == 0 || code == 403 {
				continue
			}
		}
		n += x.N
	}
	return n, err
}

// Details : ce qu'une adresse a fait sur une machine, par détail, les plus
// nombreux d'abord (SPEC § 382).
func Details(ctx context.Context, db *sql.DB, typ, machine, adresse string, debut, fin time.Time, max int) ([]Evenement, error) {
	rows, err := db.QueryContext(ctx, `SELECT detail, sum(n), min(premiere), max(derniere) FROM cyber_evenements
		WHERE type = ? AND machine = ? AND adresse = ? AND seau >= ? AND seau <= ? GROUP BY 1 ORDER BY 2 DESC, 1 LIMIT ?`,
		typ, machine, adresse, debut.Unix(), fin.Unix(), max)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Evenement
	for rows.Next() {
		x := Evenement{Type: typ, Machine: machine, Adresse: adresse}
		var p, d int64
		if err := rows.Scan(&x.Detail, &x.N, &p, &d); err != nil {
			return nil, err
		}
		x.Premier, x.Dernier = time.Unix(p, 0), time.Unix(d, 0)
		out = append(out, x)
	}
	return out, rows.Err()
}

// --- Journal de sécurité de Windows (SPEC § 359) -------------------------------------

// Ligne écrite par l'agent (journal/securite.go) :
// « [4625] evenement=echec compte=bob adresse=203.0.113.7 groupe=… par=… ».
// Les valeurs sont entre guillemets Go si elles contiennent autre chose que
// des lettres, chiffres et « .:_-@$ ».
func lireWindows(msg string) (map[string]string, bool) {
	_, reste, ok := strings.Cut(msg, "] ")
	if !ok || !strings.HasPrefix(reste, "evenement=") {
		return nil, false
	}
	out := map[string]string{}
	for reste != "" {
		nom, suite, ok := strings.Cut(reste, "=")
		if !ok || len(out) > 10 {
			return nil, false
		}
		if strings.HasPrefix(suite, `"`) {
			q, err := strconv.QuotedPrefix(suite)
			if err != nil {
				return nil, false
			}
			v, err := strconv.Unquote(q)
			if err != nil {
				return nil, false
			}
			out[nom], reste = v, strings.TrimPrefix(suite[len(q):], " ")
			continue
		}
		v, r, _ := strings.Cut(suite, " ")
		out[nom], reste = v, r
	}
	return out, true
}
