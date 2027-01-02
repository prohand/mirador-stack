// SPDX-License-Identifier: GPL-3.0-or-later

package crowdsec

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/server/heuresure"
)

// Base à part (crowdsec.db), hors des sauvegardes de mirador : tout vient de
// CrowdSec. Il n'en garde lui-même que 7 jours par défaut.
const (
	Garde       = 90 * 24 * time.Hour
	gardeDetail = 30 * 24 * time.Hour // événements d'une alerte
	maxAlertes  = 100_000
	maxActives  = 20_000 // bannissements en cours gardés en mémoire
	maxParAlrt  = 2_000  // décisions gardées pour une alerte (listes importées)
	maxDetail   = 8 << 10
	maxEvts     = 10
)

// Un numéro d'alerte ou de décision contient celui de son CrowdSec : deux
// CrowdSec comptent chacun depuis 1. Le premier garde ses numéros tels quels.
const parServeur = 1 << 40

// numeros : premier et dernier numéros d'un CrowdSec.
func numeros(serveur int64) (bas, haut int64) {
	bas = (serveur - 1) * parServeur
	return bas, bas + parServeur - 1
}

func serveurDe(id int64) int64 { return id/parServeur + 1 }

// cleDe : clé de la table « lecture ».
func cleDe(quoi string, serveur int64) string { return quoi + "." + strconv.FormatInt(serveur, 10) }

const schema = `
CREATE TABLE IF NOT EXISTS alertes(
	id INTEGER PRIMARY KEY, t INTEGER NOT NULL, fin INTEGER NOT NULL, scenario TEXT NOT NULL, message TEXT NOT NULL, machine TEXT NOT NULL,
	portee TEXT NOT NULL, valeur TEXT NOT NULL, pays TEXT NOT NULL, reseau TEXT NOT NULL, n INTEGER NOT NULL, simulee INTEGER NOT NULL,
	bannie INTEGER NOT NULL, detail TEXT NOT NULL, cible TEXT NOT NULL DEFAULT '');
CREATE INDEX IF NOT EXISTS alertes_t ON alertes(t);
CREATE INDEX IF NOT EXISTS alertes_valeur ON alertes(valeur, t);
CREATE TABLE IF NOT EXISTS decisions(
	id INTEGER PRIMARY KEY, alerte INTEGER NOT NULL, debut INTEGER NOT NULL, fin INTEGER NOT NULL, genre TEXT NOT NULL, portee TEXT NOT NULL,
	valeur TEXT NOT NULL, origine TEXT NOT NULL, scenario TEXT NOT NULL, levee INTEGER NOT NULL DEFAULT 0);
CREATE INDEX IF NOT EXISTS decisions_fin ON decisions(fin);
CREATE INDEX IF NOT EXISTS decisions_alerte ON decisions(alerte);
CREATE INDEX IF NOT EXISTS decisions_valeur ON decisions(valeur);
CREATE TABLE IF NOT EXISTS lecture(cle TEXT PRIMARY KEY, valeur TEXT NOT NULL);
`

// Alerte vue par CrowdSec.
type Alerte struct {
	ID                int64
	T, Fin            int64 // premier et dernier événement (s)
	Scenario, Message string
	Machine           string
	Portee, Valeur    string // Ip, Range… et l'adresse
	Pays, Reseau      string
	Cible             string // site ou service visé
	N                 int
	Simulee, Bannie   bool // Bannie : une décision a été prise
	Detail            Detail
	Decisions         []Decision
}

// Serveur : numéro du CrowdSec d'où elle vient.
func (a Alerte) Serveur() int64 { return serveurDe(a.ID) }

// Detail : ce qui a déclenché l'alerte.
type Detail struct {
	Contexte   []Info      `json:"c,omitempty"`
	Evenements []Evenement `json:"e,omitempty"`
}

type Evenement struct {
	Le    int64  `json:"t"`
	Infos []Info `json:"i"`
}

type Info struct {
	Cle    string `json:"k"`
	Valeur string `json:"v"`
}

// Decision : un bannissement, ou une autre mesure (captcha…).
type Decision struct {
	ID, Alerte     int64
	Debut, Fin     int64
	Genre          string // ban, captcha…
	Portee, Valeur string
	Origine        string // crowdsec, cscli, console, cscli-import
	Scenario       string
	Levee          bool // retirée avant sa fin
	// Lus avec l'alerte :
	Pays, Reseau, Machine string
}

// Serveur : numéro du CrowdSec qui l'a prise.
func (d Decision) Serveur() int64 { return serveurDe(d.ID) }

// infosUtiles : seules gardées, dans cet ordre. Le reste répète l'alerte.
var infosUtiles = []string{"service", "log_type", "target_fqdn", "http_verb", "http_path", "http_status", "http_user_agent", "target_user", "username", "user",
	"method", "method_name", "uri", "target_uri", "rule_name", "rules_hit", "msg", "message", "machine", "datasource_path", "datasource_type"}

// Informations dites par l'alerte elle-même : pas recopiées de son contexte.
func infos(l metas) (out []Info) {
	for _, cle := range infosUtiles {
		for _, x := range l {
			if v := nettoyer(x.Valeur, 300); x.Cle == cle && v != "" && v != "[]" && v != "null" {
				out = append(out, Info{cle, v})
				break
			}
		}
	}
	return out
}

// convertir : une alerte reçue d'un CrowdSec, textes nettoyés. ok faux :
// inutilisable.
func convertir(a *alerteLAPI, serveur int64, t time.Time) (x Alerte, ok bool) {
	bas, _ := numeros(serveur)
	debut, fin := lireDate(a.Debut), lireDate(a.Fin)
	if debut == 0 {
		debut = lireDate(a.Cree)
	}
	if a.ID <= 0 || a.ID >= parServeur || debut == 0 {
		return x, false
	}
	x = Alerte{ID: bas + a.ID, T: min(debut, t.Unix()), Fin: max(fin, debut), Scenario: nettoyer(a.Scenario, maxTexte), Message: nettoyer(a.Message, 300), Machine: nettoyer(a.Machine, maxTexte),
		Portee: nettoyer(a.Source.Portee, 40), Valeur: adresseUnie(nettoyer(a.Source.Valeur, maxTexte)), Pays: paysSur(a.Source.Pays), Reseau: nettoyer(a.Source.ASNom, maxTexte),
		N: max(a.N, 0), Simulee: a.Simulee, Bannie: len(a.Decisions) > 0}
	if x.Reseau == "" && a.Source.AS != "" && a.Source.AS != "0" {
		x.Reseau = "AS" + nettoyer(a.Source.AS, 12)
	}
	for _, m := range a.Metas { // contexte ajouté par l'administrateur de CrowdSec
		if v := nettoyer(strings.Trim(m.Valeur, `[]`), 300); v != "" && len(x.Detail.Contexte) < 12 {
			x.Detail.Contexte = append(x.Detail.Contexte, Info{nettoyer(m.Cle, 40), v})
		}
	}
	for _, e := range a.Evenements {
		x.Detail.Evenements = append(x.Detail.Evenements, Evenement{lireDate(e.Le), infos(e.Metas)})
	}
	x.Cible = cibleDe(x.Detail)
	for _, d := range a.Decisions {
		duree, err := time.ParseDuration(d.Duree)
		if d.ID <= 0 || d.ID >= parServeur || err != nil {
			continue
		}
		x.Decisions = append(x.Decisions, Decision{ID: bas + d.ID, Alerte: bas + a.ID, Debut: max(lireDate(a.Cree), x.T), Fin: t.Add(duree).Unix(), Genre: nettoyer(d.Type, 40), Portee: nettoyer(d.Portee, 40),
			Valeur: adresseUnie(nettoyer(d.Valeur, maxTexte)), Origine: nettoyer(d.Origine, 40), Scenario: nettoyer(d.Scenario, maxTexte)})
	}
	return x, true
}

// cibleDe : le site visé, sinon le service (ssh, smtp…).
func cibleDe(d Detail) string {
	for _, cle := range []string{"target_fqdn", "service"} {
		for _, e := range d.Evenements {
			for _, x := range e.Infos {
				if x.Cle == cle {
					return nettoyer(x.Valeur, maxTexte)
				}
			}
		}
		for _, x := range d.Contexte {
			if x.Cle == cle {
				return nettoyer(strings.Trim(x.Valeur, `"`), maxTexte)
			}
		}
	}
	return ""
}

func paysSur(s string) string {
	if len(s) == 2 && s[0] >= 'A' && s[0] <= 'Z' && s[1] >= 'A' && s[1] <= 'Z' {
		return s
	}
	return ""
}

// adresseUnie : une adresse toujours écrite de la même façon.
func adresseUnie(s string) string {
	if a, err := netip.ParseAddr(s); err == nil {
		return a.Unmap().WithZone("").String()
	}
	if p, err := netip.ParsePrefix(s); err == nil {
		return p.Masked().String()
	}
	return s
}

// lireDate : RFC 3339, ou la forme de Go (« 2026-12-28 10:00:00 +0000 UTC »)
// que CrowdSec emploie pour les événements.
func lireDate(s string) int64 {
	for _, f := range []string{time.RFC3339Nano, "2006-01-02 15:04:05.999999999 -0700 MST", "2006-01-02 15:04:05.999999999 -0700"} {
		if x, err := time.Parse(f, s); err == nil {
			if x.Unix() < 0 {
				return 0
			}
			return x.Unix()
		}
	}
	return 0
}

// detailTexte : écrit en base, plafonné en retirant les plus vieux événements.
func detailTexte(d Detail) string {
	for {
		b, err := json.Marshal(d)
		if err != nil {
			return ""
		}
		if len(b) <= maxDetail {
			return string(b)
		}
		if len(d.Evenements) > 0 {
			d.Evenements = d.Evenements[1:]
			continue
		}
		d.Contexte = nil
	}
}

// garder écrit un lot. Une alerte déjà connue n'est pas réécrite ; une
// décision ne l'est que si sa fin a changé (la durée est arrondie à la
// seconde, d'où les 90 s). Même numéro, autre alerte : la base de CrowdSec est
// repartie de zéro, la nouvelle remplace l'ancienne. Son début ne suffit pas à le
// dire : ramené à maintenant quand l'horloge de CrowdSec avance, il change à chaque
// lecture ; sa fin, gardée telle quelle, ne change pas (SPEC § 625).
func (s *Suivi) garder(ctx context.Context, l []Alerte, t time.Time) error {
	if len(l) == 0 {
		return nil
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	al, err := tx.PrepareContext(ctx, `INSERT INTO alertes(id, t, fin, scenario, message, machine, portee, valeur, pays, reseau, n, simulee, bannie, detail, cible)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET t = excluded.t, fin = excluded.fin, scenario = excluded.scenario, message = excluded.message,
		machine = excluded.machine, portee = excluded.portee, valeur = excluded.valeur, pays = excluded.pays, reseau = excluded.reseau, n = excluded.n,
		simulee = excluded.simulee, bannie = excluded.bannie, detail = excluded.detail, cible = excluded.cible
		WHERE (t != excluded.t AND fin != excluded.fin) OR scenario != excluded.scenario OR valeur != excluded.valeur OR bannie < excluded.bannie`)
	if err != nil {
		return err
	}
	defer al.Close()
	de, err := tx.PrepareContext(ctx, `INSERT INTO decisions(id, alerte, debut, fin, genre, portee, valeur, origine, scenario) VALUES (?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET alerte = excluded.alerte, debut = excluded.debut, fin = excluded.fin, genre = excluded.genre, portee = excluded.portee,
		valeur = excluded.valeur, origine = excluded.origine, scenario = excluded.scenario, levee = 0
		WHERE alerte != excluded.alerte OR valeur != excluded.valeur OR (abs(fin - excluded.fin) > 90 AND (levee = 0 OR excluded.fin > ?))`)
	if err != nil {
		return err
	}
	defer de.Close()
	var neuves []Alerte
	for _, a := range l {
		r, err := al.ExecContext(ctx, a.ID, a.T, a.Fin, a.Scenario, a.Message, a.Machine, a.Portee, a.Valeur, a.Pays, a.Reseau, a.N, a.Simulee, a.Bannie, detailTexte(a.Detail), a.Cible)
		if err != nil {
			return err
		}
		if n, err := r.RowsAffected(); err == nil && n > 0 {
			neuves = append(neuves, a)
		}
		if a.Simulee { // rien n'est banni
			continue
		}
		for _, d := range a.Decisions {
			if _, err := de.ExecContext(ctx, d.ID, d.Alerte, d.Debut, d.Fin, d.Genre, d.Portee, d.Valeur, d.Origine, d.Scenario, t.Unix()); err != nil {
				return err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.ecrites.Add(int64(len(neuves)))
	if len(neuves) > 0 && s.ApresAlertes != nil {
		s.ApresAlertes(neuves)
	}
	return nil
}

// DuPareFeu : scénario qui lit les refus d'un pare-feu (balayage de ports).
// L'adresse a donc été arrêtée, au contraire des autres scénarios.
func DuPareFeu(scenario string) bool {
	return strings.Contains(scenario, "scan-multi_ports") || strings.Contains(scenario, "iptables")
}

// prefixeMirador : début du scénario d'un bannissement fait depuis l'interface.
const prefixeMirador = "mirador : "

// ALaMain : bannissement décidé par quelqu'un (commande cscli, ou Mirador),
// pas une attaque vue.
func ALaMain(scenario string) bool {
	return strings.HasPrefix(scenario, "manual '") || strings.HasPrefix(scenario, prefixeMirador)
}

// leverAbsentes : bannissements que CrowdSec n'a plus. sauf : alertes dont
// toutes les décisions n'ont pas été gardées.
func (s *Suivi) leverAbsentes(ctx context.Context, serveur int64, vues, sauf map[int64]bool, t time.Time) error {
	bas, haut := numeros(serveur)
	actives, err := s.lireDecisions(ctx, `d.fin > ?1 AND d.levee = 0 AND d.id BETWEEN ?2 AND ?3`, t.Unix()+90, bas, haut)
	if err != nil {
		return err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, d := range actives {
		if vues[d.ID] || sauf[d.Alerte] {
			continue
		}
		if _, err := tx.ExecContext(ctx, `UPDATE decisions SET fin = ?, levee = 1 WHERE id = ?`, t.Unix(), d.ID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Suivi) lireDecisions(ctx context.Context, ou string, args ...any) (l []Decision, err error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT d.id, d.alerte, d.debut, d.fin, d.genre, d.portee, d.valeur, d.origine, d.scenario, d.levee,
		coalesce(a.pays, ''), coalesce(a.reseau, ''), coalesce(a.machine, '') FROM decisions d LEFT JOIN alertes a ON a.id = d.alerte
		WHERE `+ou+` ORDER BY d.debut DESC, d.id DESC LIMIT `+strconv.Itoa(maxActives), args...) // #nosec G202 -- conditions écrites ici
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var d Decision
		if err := rows.Scan(&d.ID, &d.Alerte, &d.Debut, &d.Fin, &d.Genre, &d.Portee, &d.Valeur, &d.Origine, &d.Scenario, &d.Levee, &d.Pays, &d.Reseau, &d.Machine); err != nil {
			return nil, err
		}
		l = append(l, d)
	}
	return l, rows.Err()
}

// purger : 90 jours, événements 30 jours, et un plafond.
func (s *Suivi) purger(ctx context.Context, t time.Time) (err error) {
	t = heuresure.PourPurger(t)
	for _, x := range []struct {
		sql string
		arg any
	}{
		{`DELETE FROM alertes WHERE t < ?`, t.Add(-Garde).Unix()},
		{`DELETE FROM alertes WHERE id IN (SELECT id FROM alertes ORDER BY t DESC, id DESC LIMIT -1 OFFSET ?)`, maxAlertes},
		{`UPDATE alertes SET detail = '' WHERE detail != '' AND t < ?`, t.Add(-gardeDetail).Unix()},
		{`DELETE FROM decisions WHERE fin < ?`, t.Add(-Garde).Unix()},
		{`DELETE FROM decisions WHERE fin < ? AND alerte NOT IN (SELECT id FROM alertes)`, t.Unix()},
	} {
		_, e := s.DB.ExecContext(ctx, x.sql, x.arg)
		err = errors.Join(err, e)
	}
	return err
}

func (s *Suivi) valeur(ctx context.Context, cle string) (v string, err error) {
	err = s.DB.QueryRowContext(ctx, `SELECT valeur FROM lecture WHERE cle = ?`, cle).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return v, err
}

func (s *Suivi) poser(ctx context.Context, cle, v string) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO lecture(cle, valeur) VALUES (?, ?) ON CONFLICT(cle) DO UPDATE SET valeur = excluded.valeur`, cle, v)
	return err
}

// vider : ce CrowdSec n'est plus suivi.
func (s *Suivi) vider(ctx context.Context, serveur int64) error {
	bas, haut := numeros(serveur)
	_, e1 := s.DB.ExecContext(ctx, `DELETE FROM alertes WHERE id BETWEEN ? AND ?`, bas, haut)
	_, e2 := s.DB.ExecContext(ctx, `DELETE FROM decisions WHERE id BETWEEN ? AND ?`, bas, haut)
	_, e3 := s.DB.ExecContext(ctx, `DELETE FROM lecture WHERE cle IN (?, ?)`, cleDe("lu", serveur), cleDe("histo", serveur))
	return errors.Join(e1, e2, e3)
}

// --- Lectures pour les pages ---------------------------------------------------------

// Filtre des alertes. Champ vide : tout.
type Filtre struct {
	Debut, Fin                      int64
	Serveur                         int64    // numéro du CrowdSec ; 0 : tous
	Requete                         *Requete // recherche écrite
	Scenario, Machine, Pays, Reseau string
	Valeur                          string // adresse exacte
	Bannies                         string // "oui", "non"
	Simulees                        bool   // aussi celles qui ne bannissent pas
	Cible                           string // site ou service visé
	Revenues                        bool   // après la fin d'un bannissement
}

func (f Filtre) ou() (string, []any) {
	c, args := []string{"1"}, []any{}
	et := func(sql string, a ...any) { c, args = append(c, sql), append(args, a...) }
	if f.Debut > 0 {
		et("t >= ?", f.Debut)
	}
	if f.Fin > 0 {
		et("t < ?", f.Fin)
	}
	for _, x := range [][2]string{{"scenario", f.Scenario}, {"machine", f.Machine}, {"pays", f.Pays}, {"reseau", f.Reseau}, {"valeur", f.Valeur}, {"cible", f.Cible}} {
		if x[1] != "" {
			et(x[0]+" = ?", x[1])
		}
	}
	if f.Serveur > 0 {
		bas, haut := numeros(f.Serveur)
		et("id BETWEEN ? AND ?", bas, haut)
	}
	if f.Requete != nil {
		x, a := f.Requete.sql()
		et(x, a...)
	}
	switch f.Bannies {
	case "oui":
		et("bannie = 1")
	case "non":
		et("bannie = 0")
	}
	if f.Revenues {
		et(`EXISTS (SELECT 1 FROM decisions d WHERE d.valeur = alertes.valeur AND d.levee = 0 AND d.fin < alertes.t)`)
	}
	if !f.Simulees {
		et("simulee = 0")
	}
	return strings.Join(c, " AND "), args
}

const colonnes = `id, t, fin, scenario, message, machine, portee, valeur, pays, reseau, n, simulee, bannie, detail, cible`

func lireAlerte(lire func(...any) error) (a Alerte, err error) {
	var detail string
	if err = lire(&a.ID, &a.T, &a.Fin, &a.Scenario, &a.Message, &a.Machine, &a.Portee, &a.Valeur, &a.Pays, &a.Reseau, &a.N, &a.Simulee, &a.Bannie, &detail, &a.Cible); err == nil && detail != "" {
		_ = json.Unmarshal([]byte(detail), &a.Detail) // écrit par nous
	}
	return a, err
}

// Alertes : les plus récentes d'abord.
func (s *Suivi) Alertes(ctx context.Context, f Filtre, saut, max int) (l []Alerte, err error) {
	ou, args := f.ou()
	rows, err := s.DB.QueryContext(ctx, `SELECT `+colonnes+` FROM alertes WHERE `+ou+` ORDER BY t DESC, id DESC LIMIT ? OFFSET ?`, append(args, max, saut)...) // #nosec G202 -- conditions écrites ici
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		a, err := lireAlerte(rows.Scan)
		if err != nil {
			return nil, err
		}
		l = append(l, a)
	}
	return l, rows.Err()
}

// Une alerte, avec ses décisions. nil : inconnue.
func (s *Suivi) Une(ctx context.Context, id int64) (*Alerte, error) {
	a, err := lireAlerte(s.DB.QueryRowContext(ctx, `SELECT `+colonnes+` FROM alertes WHERE id = ?`, id).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	a.Decisions, err = s.lireDecisions(ctx, `d.alerte = ?1`, id)
	return &a, err
}

// Total : alertes et adresses différentes.
func (s *Suivi) Total(ctx context.Context, f Filtre) (alertes, adresses, bannies int, err error) {
	ou, args := f.ou()
	err = s.DB.QueryRowContext(ctx, `SELECT count(*), count(DISTINCT valeur), coalesce(sum(bannie), 0) FROM alertes WHERE `+ou, args...).Scan(&alertes, &adresses, &bannies) // #nosec G202 -- conditions écrites ici
	return alertes, adresses, bannies, err
}

// Rang : une ligne de classement.
type Rang struct {
	Nom    string
	N      int
	Pays   string // adresses
	Reseau string
	Le     int64
}

var errClassement = errors.New("classement inconnu")

var classements = map[string]bool{"scenario": true, "machine": true, "pays": true, "reseau": true, "valeur": true, "cible": true}

// Classer : par scenario, machine, pays, reseau ou valeur (adresse).
func (s *Suivi) Classer(ctx context.Context, f Filtre, par string, nb int) (l []Rang, err error) {
	if !classements[par] {
		return nil, errClassement
	}
	ou, args := f.ou()
	rows, err := s.DB.QueryContext(ctx, `SELECT `+par+`, count(*), max(pays), max(reseau), max(t) FROM alertes WHERE `+ou+` AND `+par+` != ''
		GROUP BY 1 ORDER BY 2 DESC, 1 LIMIT ?`, append(args, nb)...) // #nosec G202 -- colonne de la liste ci-dessus
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var r Rang
		if err := rows.Scan(&r.Nom, &r.N, &r.Pays, &r.Reseau, &r.Le); err != nil {
			return nil, err
		}
		l = append(l, r)
	}
	return l, rows.Err()
}

// Tranche : alertes sans et avec bannissement.
type Tranche struct{ Sans, Avec int }

// ParTranche : n tranches de pas secondes depuis debut.
func (s *Suivi) ParTranche(ctx context.Context, f Filtre, debut, pas int64, n int) ([]Tranche, error) {
	out := make([]Tranche, n)
	f.Debut, f.Fin = debut, debut+pas*int64(n)
	ou, args := f.ou()
	rows, err := s.DB.QueryContext(ctx, `SELECT (t - ?) / ?, bannie, count(*) FROM alertes WHERE `+ou+` GROUP BY 1, 2`, append([]any{debut, pas}, args...)...) // #nosec G202 -- conditions écrites ici
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var i, nb int
		var bannie bool
		if err := rows.Scan(&i, &bannie, &nb); err != nil {
			return nil, err
		}
		if i < 0 || i >= n {
			continue
		}
		if bannie {
			out[i].Avec += nb
		} else {
			out[i].Sans += nb
		}
	}
	return out, rows.Err()
}

// Adresse : alertes d'une adresse et ses bannissements passés ou en cours.
func (s *Suivi) Adresse(ctx context.Context, ip string, debut time.Time, nb int) (total int, l []Alerte, ds []Decision, err error) {
	f := Filtre{Valeur: ip, Debut: debut.Unix(), Simulees: true}
	total, _, _, e1 := s.Total(ctx, f)
	l, e2 := s.Alertes(ctx, f, 0, nb)
	ds, e3 := s.lireDecisions(ctx, `d.valeur = ?1 AND d.fin >= ?2`, ip, debut.Unix())
	return total, l, ds, errors.Join(e1, e2, e3)
}

// --- Bannissements en cours, en mémoire --------------------------------------------

type indexActif struct {
	liste   []Decision
	parIP   map[string]int // rang dans liste
	plages  []plageActive
	comptes map[string]int // origine → nombre
}

type plageActive struct {
	p netip.Prefix
	i int
}

// plusForte : un bannissement passe avant un captcha, puis la fin la plus lointaine.
func plusForte(a, b Decision) bool {
	if (a.Genre == "ban") != (b.Genre == "ban") {
		return a.Genre == "ban"
	}
	return a.Fin > b.Fin
}

func indexer(l []Decision) *indexActif {
	x := &indexActif{liste: l, parIP: make(map[string]int, len(l)), comptes: map[string]int{}}
	for i, d := range l {
		x.comptes[d.Origine]++
		if _, err := netip.ParseAddr(d.Valeur); err == nil {
			if j, deja := x.parIP[d.Valeur]; !deja || plusForte(d, l[j]) {
				x.parIP[d.Valeur] = i
			}
		} else if p, err := netip.ParsePrefix(d.Valeur); err == nil {
			x.plages = append(x.plages, plageActive{p, i})
		}
	}
	return x
}

func (s *Suivi) relireActives(ctx context.Context, t time.Time) error {
	s.muIndex.Lock() // sinon une lecture plus vieille pourrait passer après
	defer s.muIndex.Unlock()
	l, err := s.lireDecisions(ctx, `d.fin > ?1 AND d.levee = 0`, t.Unix())
	if err != nil {
		return err
	}
	x := indexer(l)
	s.mu.Lock()
	s.actives = x
	s.mu.Unlock()
	return nil
}

func (s *Suivi) index() *indexActif {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.actives
}

// Actives : bannissements en cours, les plus récents d'abord.
func (s *Suivi) Actives(t time.Time) (l []Decision) {
	x := s.index()
	if x == nil || s.eteint.Load() {
		return nil
	}
	for _, d := range x.liste {
		if d.Fin > t.Unix() {
			l = append(l, d)
		}
	}
	return l
}

// Active : le bannissement en cours qui couvre cette adresse ou cette plage,
// seule ou par une plus grande. Un captcha ne compte que s'il n'y a pas de
// bannissement. nil : aucun.
func (s *Suivi) Active(ip string, t time.Time) *Decision {
	x := s.index()
	if x == nil || s.eteint.Load() {
		return nil
	}
	var r *Decision
	voir := func(i int) {
		d := x.liste[i]
		if d.Fin > t.Unix() && (r == nil || plusForte(d, *r)) {
			r = &d
		}
	}
	if pr, err := netip.ParsePrefix(ip); err == nil {
		pr = pr.Masked()
		for _, p := range x.plages {
			if p.p.Bits() <= pr.Bits() && p.p.Contains(pr.Addr()) {
				voir(p.i)
			}
		}
		return r
	}
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return nil
	}
	a = a.Unmap().WithZone("")
	if i, ok := x.parIP[a.String()]; ok && x.liste[i].Fin > t.Unix() {
		voir(i)
	} else if ok {
		// L'index garde une décision par adresse. Elle vient de finir : une
		// autre (captcha) court peut-être encore. Rare, une minute au plus.
		for j := range x.liste {
			if x.liste[j].Valeur == a.String() {
				voir(j)
			}
		}
	}
	for _, p := range x.plages {
		if p.p.Contains(a) {
			voir(p.i)
		}
	}
	return r
}

// BannieDepuis : début du plus ancien bannissement en cours sur cette adresse,
// seule ou par une plage (0 : aucun). Un captcha n'arrête pas l'adresse : il
// ne compte pas.
func (s *Suivi) BannieDepuis(a netip.Addr, t time.Time) (debut int64) {
	x := s.index()
	if x == nil || s.eteint.Load() || s.Active(a.String(), t) == nil {
		return 0
	}
	texte := a.String()
	plages := map[string]bool{}
	for _, p := range x.plages {
		if p.p.Contains(a) {
			plages[x.liste[p.i].Valeur] = true
		}
	}
	for _, d := range x.liste {
		if d.Genre == "ban" && d.Fin > t.Unix() && (d.Valeur == texte || plages[d.Valeur]) && (debut == 0 || d.Debut < debut) {
			debut = d.Debut
		}
	}
	return debut
}
