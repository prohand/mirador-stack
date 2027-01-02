// SPDX-License-Identifier: GPL-3.0-or-later

package rapportsmail

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/netip"
	"slices"
	"strings"
	"time"

	"mirador-stack/internal/server/heuresure"
)

const (
	Garde = 90 * 24 * time.Hour
	// En tout : une boîte ouverte à tous ne remplit pas le disque.
	maxRapports = 20_000
	maxDisque   = 200 << 20
	maxEcartes  = 1000
)

const schema = `
CREATE TABLE IF NOT EXISTS rapports(
	id INTEGER PRIMARY KEY, genre TEXT NOT NULL, organisme TEXT NOT NULL, numero TEXT NOT NULL, domaine TEXT NOT NULL,
	debut INTEGER NOT NULL, fin INTEGER NOT NULL, politique TEXT NOT NULL DEFAULT '', recu INTEGER NOT NULL,
	UNIQUE(genre, domaine, organisme, numero));
CREATE INDEX IF NOT EXISTS rapports_fin ON rapports(fin);
CREATE TABLE IF NOT EXISTS sources(
	rapport INTEGER NOT NULL REFERENCES rapports(id) ON DELETE CASCADE, ip TEXT NOT NULL, n INTEGER NOT NULL,
	dkim INTEGER NOT NULL, spf INTEGER NOT NULL, sort TEXT NOT NULL, de TEXT NOT NULL, signe TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS sources_rapport ON sources(rapport);
CREATE TABLE IF NOT EXISTS liaisons(
	rapport INTEGER NOT NULL REFERENCES rapports(id) ON DELETE CASCADE, genre TEXT NOT NULL, mx TEXT NOT NULL,
	reussies INTEGER NOT NULL, ratees INTEGER NOT NULL, echecs TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS liaisons_rapport ON liaisons(rapport);
CREATE TABLE IF NOT EXISTS ecartes(domaine TEXT NOT NULL, ip TEXT NOT NULL, par TEXT NOT NULL, le INTEGER NOT NULL, PRIMARY KEY(domaine, ip)) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS lecture(cle TEXT PRIMARY KEY, valeur TEXT NOT NULL);
`

// Garder écrit les rapports de vos domaines. autres : ceux d'un domaine
// inconnu.
func (s *Suivi) Garder(ctx context.Context, t time.Time, l []*Rapport) (neufs, autres int, err error) {
	neufs, autres, _, err = s.garder(ctx, t, l)
	return neufs, autres, err
}

// garder : laisses, ceux qui ne sont pas dans la base (trop vieux, date
// fausse, plus de place) ; leur message ne doit pas être effacé.
func (s *Suivi) garder(ctx context.Context, t time.Time, l []*Rapport) (neufs, autres, laisses int, err error) {
	if len(l) == 0 {
		return 0, 0, 0, nil
	}
	s.ecrit.Lock()
	defer s.ecrit.Unlock()
	permis, err := s.domaines(ctx)
	if err != nil {
		return 0, 0, 0, err
	}
	plein, err := s.plein(ctx)
	if err != nil {
		return 0, 0, 0, err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, 0, 0, err
	}
	defer tx.Rollback() //nolint:errcheck // sans effet après Commit
	var total int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM rapports`).Scan(&total); err != nil {
		return 0, 0, 0, err
	}
	for _, r := range l {
		if !r.nettoyer() || r.Fin > t.Add(48*time.Hour).Unix() || r.Fin < t.Add(-Garde).Unix() || plein || total+neufs >= maxRapports {
			laisses++
			continue
		}
		if !aVous(permis, r.Domaine) {
			autres++
			continue
		}
		x, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO rapports(genre, organisme, numero, domaine, debut, fin, politique, recu) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			r.Genre, r.Organisme, r.Numero, r.Domaine, r.Debut, r.Fin, r.Politique, t.Unix())
		if err != nil {
			return 0, 0, 0, err
		}
		if n, _ := x.RowsAffected(); n == 0 {
			continue
		}
		neufs++
		id, err := x.LastInsertId()
		if err != nil {
			return 0, 0, 0, err
		}
		for _, y := range r.Sources {
			if _, err := tx.ExecContext(ctx, `INSERT INTO sources VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, id, y.IP, y.N, y.DKIM, y.SPF, y.Sort, y.De, y.Signe); err != nil {
				return 0, 0, 0, err
			}
		}
		for _, y := range r.Liaisons {
			b, err := json.Marshal(y.Echecs)
			if err != nil {
				return 0, 0, 0, err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO liaisons VALUES (?, ?, ?, ?, ?, ?)`, id, y.Genre, y.MX, y.Reussies, y.Ratees, string(b)); err != nil {
				return 0, 0, 0, err
			}
		}
	}
	return neufs, autres, laisses, tx.Commit()
}

// plein : plus de place ; les rapports suivants ne sont pas gardés.
func (s *Suivi) plein(ctx context.Context) (bool, error) {
	var pages, vides, taille, n int64
	err := s.DB.QueryRowContext(ctx, `SELECT (SELECT page_count FROM pragma_page_count), (SELECT freelist_count FROM pragma_freelist_count),
		(SELECT page_size FROM pragma_page_size), (SELECT count(*) FROM rapports)`).Scan(&pages, &vides, &taille, &n)
	return (pages-vides)*taille > maxDisque || n >= maxRapports, err
}

// domaines : les vôtres. N'importe qui peut écrire à cette boîte : un rapport
// sur un autre domaine est ignoré.
func (s *Suivi) domaines(ctx context.Context) ([]string, error) {
	if s.Domaines == nil {
		return nil, nil
	}
	return s.Domaines(ctx)
}

func aVous(l []string, d string) bool {
	return slices.ContainsFunc(l, func(x string) bool { return d == x || strings.HasSuffix(d, "."+x) })
}

func (s *Suivi) purger(ctx context.Context, t time.Time) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM rapports WHERE fin < ?`, heuresure.PourPurger(t).Add(-Garde).Unix())
	return err
}

func (s *Suivi) valeur(ctx context.Context, cle string) (v string, err error) {
	err = s.DB.QueryRowContext(ctx, `SELECT valeur FROM lecture WHERE cle = ?`, cle).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return v, err
}

func (s *Suivi) noter(ctx context.Context, cle, v string) error {
	_, err := s.DB.ExecContext(ctx, `INSERT OR REPLACE INTO lecture(cle, valeur) VALUES (?, ?)`, cle, v)
	return err
}

// --- Ce que montre la page -------------------------------------------------------

// Bilan d'un domaine.
type Bilan struct {
	Domaine                string
	Politique              string // la plus récente
	N, Bons                int    // messages ; ceux qui passent DMARC
	Rapports               int
	Organismes             []string
	Dernier                int64
	Sources                []Provenance
	NbSources              int
	NbEchecs               int // adresses dont au moins un message échoue
	TLSReussies, TLSRatees int
	RapportsTLS            int
	EchecsTLS              []EchecTLS
	PremierRapport         int64
	VousRatez              bool // une de vos adresses a des messages recalés
	// Ecartes : adresses que l'administrateur ne compte plus (SPEC § 476).
	Ecartes []Provenance
}

// Taux de messages qui passent, en %.
func (b Bilan) Taux() int { return Taux(b.Bons, b.N) }

// TauxTLS : connexions chiffrées, en %.
func (b Bilan) TauxTLS() int { return Taux(b.TLSReussies, b.TLSReussies+b.TLSRatees) }

// Taux de bons sur n, en % ; 100 : vraiment tous.
func Taux(bons, n int) int {
	if n == 0 {
		return 0
	}
	if bons < n {
		return min(99, bons*100/n)
	}
	return 100
}

// Provenance : une adresse, sur la période.
type Provenance struct {
	IP                 string
	N, Bons, DKIM, SPF int
	Refuses            int // mis de côté ou refusés par le destinataire
	Signe              string
	Dernier            int64
	Ecartee            bool // pas comptée
}

// Etat : passe, en partie, ou pas du tout.
func (p Provenance) Etat() string {
	switch p.Bons {
	case p.N:
		return "ok"
	case 0:
		return "erreur"
	}
	return "attention"
}

// Bilans depuis debut, le domaine le plus actif d'abord. sources : par domaine
// au plus. vous : vos adresses, regardées même au-delà.
func (s *Suivi) Bilans(ctx context.Context, debut time.Time, sources int, vous func(ip string) bool) (l []Bilan, err error) {
	par := map[string]*Bilan{}
	un := func(d string) *Bilan {
		if par[d] == nil {
			par[d] = &Bilan{Domaine: d}
		}
		return par[d]
	}
	err = s.lignes(ctx, func(scan func(...any) error) error {
		var d, g, o, p string
		var n int
		var der, prem int64
		if err := scan(&d, &g, &o, &p, &n, &prem, &der); err != nil {
			return err
		}
		b := un(d)
		if g == TLS {
			b.RapportsTLS += n
			return nil
		}
		if b.Rapports += n; der > b.Dernier || b.Politique == "" {
			b.Dernier, b.Politique = max(der, b.Dernier), cmp.Or(p, b.Politique)
		}
		if b.PremierRapport == 0 || prem < b.PremierRapport {
			b.PremierRapport = prem
		}
		if o != "" && !slices.Contains(b.Organismes, o) {
			b.Organismes = append(b.Organismes, o)
		}
		return nil
	}, `SELECT domaine, genre, organisme, politique, count(*), min(debut), max(fin) FROM rapports WHERE fin >= ? GROUP BY domaine, genre, organisme, politique ORDER BY max(fin) DESC`, debut.Unix())
	if err != nil {
		return nil, err
	}
	err = s.lignes(ctx, func(scan func(...any) error) error {
		var d string
		var p Provenance
		if err := scan(&d, &p.IP, &p.N, &p.Bons, &p.DKIM, &p.SPF, &p.Refuses, &p.Signe, &p.Dernier, &p.Ecartee); err != nil {
			return err
		}
		b := un(d)
		if p.Ecartee && !vous(p.IP) { // vos machines comptent toujours : à corriger
			b.Ecartes = append(b.Ecartes, p)
			return nil
		}
		b.N, b.Bons, b.NbSources = b.N+p.N, b.Bons+p.Bons, b.NbSources+1
		if p.Bons < p.N {
			b.NbEchecs++
		}
		b.VousRatez = b.VousRatez || p.Bons < p.N && vous(p.IP)
		if len(b.Sources) < sources {
			b.Sources = append(b.Sources, p)
		}
		return nil
	}, `SELECT r.domaine, x.ip, sum(x.n) AS n, sum(CASE WHEN x.dkim OR x.spf THEN x.n ELSE 0 END), sum(CASE WHEN x.dkim THEN x.n ELSE 0 END), sum(CASE WHEN x.spf THEN x.n ELSE 0 END),
		sum(CASE WHEN x.sort IN ('quarantine', 'reject') THEN x.n ELSE 0 END), max(x.signe), max(r.fin),
		EXISTS (SELECT 1 FROM ecartes e WHERE e.domaine = r.domaine AND e.ip = x.ip)
		FROM rapports r JOIN sources x ON x.rapport = r.id WHERE r.fin >= ? AND r.genre = 'dmarc' GROUP BY r.domaine, x.ip ORDER BY n DESC, x.ip`, debut.Unix())
	if err != nil {
		return nil, err
	}
	echecs := map[string]map[EchecTLS]int{}
	err = s.lignes(ctx, func(scan func(...any) error) error {
		var d, brut string
		var ok, ko int
		if err := scan(&d, &ok, &ko, &brut); err != nil {
			return err
		}
		b := un(d)
		b.TLSReussies, b.TLSRatees = b.TLSReussies+ok, b.TLSRatees+ko
		var e []EchecTLS
		if ko == 0 || json.Unmarshal([]byte(brut), &e) != nil {
			return nil
		}
		if echecs[d] == nil {
			echecs[d] = map[EchecTLS]int{}
		}
		for _, x := range e {
			echecs[d][EchecTLS{Raison: x.Raison, MX: x.MX}] += x.N
		}
		return nil
	}, `SELECT r.domaine, x.reussies, x.ratees, x.echecs FROM rapports r JOIN liaisons x ON x.rapport = r.id WHERE r.fin >= ? AND r.genre = 'tls'`, debut.Unix())
	if err != nil {
		return nil, err
	}
	for d, b := range par {
		for e, n := range echecs[d] {
			e.N = n
			b.EchecsTLS = append(b.EchecsTLS, e)
		}
		slices.SortFunc(b.EchecsTLS, func(a, b EchecTLS) int {
			return cmp.Or(b.N-a.N, strings.Compare(a.Raison, b.Raison), strings.Compare(a.MX, b.MX))
		})
		b.EchecsTLS = b.EchecsTLS[:min(len(b.EchecsTLS), 20)]
		l = append(l, *b)
	}
	slices.SortFunc(l, func(a, b Bilan) int { return cmp.Or(b.N-a.N, strings.Compare(a.Domaine, b.Domaine)) })
	return l, nil
}

// ParJour : messages des rapports DMARC par jour (numéro du jour en temps
// universel, comme les rapports) : ceux qui passent, ceux qui échouent. Sans
// les adresses écartées ; vous : vos adresses, toujours comptées.
func (s *Suivi) ParJour(ctx context.Context, debut time.Time, vous []string) (map[int64][2]int, error) {
	siennes, err := json.Marshal(append([]string{}, vous...))
	if err != nil {
		return nil, err
	}
	out := map[int64][2]int{}
	err = s.lignes(ctx, func(scan func(...any) error) error {
		var j int64
		var x [2]int
		if err := scan(&j, &x[0], &x[1]); err != nil {
			return err
		}
		out[j] = x
		return nil
	}, `SELECT r.debut / 86400, sum(CASE WHEN x.dkim OR x.spf THEN x.n ELSE 0 END), sum(CASE WHEN x.dkim OR x.spf THEN 0 ELSE x.n END)
		FROM rapports r JOIN sources x ON x.rapport = r.id WHERE r.fin >= ? AND r.genre = 'dmarc'
		AND (x.ip IN (SELECT value FROM json_each(?)) OR NOT EXISTS (SELECT 1 FROM ecartes e WHERE e.domaine = r.domaine AND e.ip = x.ip)) GROUP BY 1`, debut.Unix(), string(siennes))
	return out, err
}

// Ecarter : cette adresse ne compte plus dans les nombres du domaine, ou y
// revient. Ses messages restent gardés et montrés à part.
func (s *Suivi) Ecarter(ctx context.Context, domaine, ip, par string, oui bool, t time.Time) error {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return errors.New("adresse inconnue")
	}
	ip = a.String()
	if !oui {
		_, err := s.DB.ExecContext(ctx, `DELETE FROM ecartes WHERE domaine = ? AND ip = ?`, domaine, ip)
		return err
	}
	var vue bool
	var n int
	if err := s.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM rapports r JOIN sources x ON x.rapport = r.id WHERE r.domaine = ? AND x.ip = ?), (SELECT count(*) FROM ecartes)`, domaine, ip).Scan(&vue, &n); err != nil {
		return err
	}
	switch {
	case !vue:
		return errors.New("adresse inconnue")
	case n >= maxEcartes:
		return errors.New("trop d'adresses déjà écartées")
	}
	_, err = s.DB.ExecContext(ctx, `INSERT OR IGNORE INTO ecartes(domaine, ip, par, le) VALUES (?, ?, ?, ?)`, domaine, ip, par, t.Unix())
	return err
}

// Vide : aucun rapport gardé.
func (s *Suivi) Vide(ctx context.Context) (bool, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM rapports)`).Scan(&n)
	return n == 0, err
}

// RatesDeVosServeurs : messages partis de vos adresses et recalés par DMARC,
// par domaine, d'après les rapports des trois derniers jours.
func (s *Suivi) RatesDeVosServeurs(ctx context.Context, t time.Time, adresses []string) (map[string]int, error) {
	if len(adresses) == 0 {
		return nil, nil
	}
	b, err := json.Marshal(adresses)
	if err != nil {
		return nil, err
	}
	out := map[string]int{}
	err = s.lignes(ctx, func(scan func(...any) error) error {
		var d string
		var n int
		if err := scan(&d, &n); err != nil {
			return err
		}
		out[d] = n
		return nil
	}, `SELECT r.domaine, sum(x.n) FROM rapports r JOIN sources x ON x.rapport = r.id
		WHERE r.fin >= ? AND r.genre = 'dmarc' AND NOT x.dkim AND NOT x.spf AND x.ip IN (SELECT value FROM json_each(?)) GROUP BY r.domaine`, t.Add(-72*time.Hour).Unix(), string(b))
	return out, err
}

// Expediteurs : lesquelles de ces adresses ont envoyé des mails de vos
// domaines, d'après les rapports.
func (s *Suivi) Expediteurs(ctx context.Context, debut time.Time, adresses []string) (l []string, err error) {
	if len(adresses) == 0 {
		return nil, nil
	}
	b, err := json.Marshal(adresses)
	if err != nil {
		return nil, err
	}
	err = s.lignes(ctx, func(scan func(...any) error) error {
		var a string
		if err := scan(&a); err != nil {
			return err
		}
		l = append(l, a)
		return nil
	}, `SELECT x.ip FROM rapports r JOIN sources x ON x.rapport = r.id
		WHERE r.fin >= ? AND r.genre = 'dmarc' AND x.ip IN (SELECT value FROM json_each(?)) GROUP BY x.ip ORDER BY sum(x.n) DESC, x.ip LIMIT 20`, debut.Unix(), string(b))
	return l, err
}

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
