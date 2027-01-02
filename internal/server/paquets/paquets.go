// SPDX-License-Identifier: GPL-3.0-or-later

// Package paquets retient depuis quand chaque paquet attend sa mise à jour
// sur chaque machine (onglet « Mises à jour système », colonne « En attente
// depuis », SPEC § 233).
//
// L'agent envoie déjà la liste des paquets à mettre à jour
// (apt_upgrade_package{package, from, to, security}, 200 au plus par
// machine) ; il ne dit pas depuis quand. Le serveur relit cette liste toutes
// les 10 minutes et note en base l'heure où il voit un paquet pour la
// première fois. Une ligne disparaît quand le paquet est mis à jour (sa
// version installée change ou il quitte la liste).
//
// Machine jamais relevée (machine neuve, ou tout le parc juste après la
// mise à jour de mirador) : la date vient de l'historique des métriques
// (7 jours, au pas de 30 min) plutôt que « à l'instant » ; un paquet déjà
// là au début de cet historique est marqué « au moins » (« 7 j ou plus »).
//
// Coût (mesuré, SPEC § 233) : une requête sur les séries des paquets toutes
// les 10 min, une lecture de la table, quelques écritures quand la liste
// change. Mirador n'installe jamais rien : lecture seule des machines.
package paquets

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/heuresure"
)

// Periode : un tour toutes les 10 minutes.
const Periode = 10 * time.Minute

// Historique : profondeur de la recherche de date d'une machine neuve.
const Historique = 7 * 24 * time.Hour

// pasHistorique : précision de cette recherche (une demi-heure).
const pasHistorique = 30 * time.Minute

// maxRattrapages : machines neuves datées par l'historique à chaque tour
// (les autres attendent le tour suivant). Borne le travail au premier
// démarrage sur un grand parc : 20 machines × 200 paquets × 336 pas.
const maxRattrapages = 20

// maxRates : lectures ratées de suite avant de dater « à l'instant » : une
// erreur passagère ne fausse plus la date pour toujours (SPEC § 281.5).
const maxRates = 3

// Lecteur : requêtes instantanées sur les métriques.
type Lecteur interface {
	Instant(ctx context.Context, expr string, t time.Time) ([]alertes.Echantillon, error)
}

// Suivi : le tour périodique.
type Suivi struct {
	DB      *sql.DB
	Lecteur Lecteur
	// Machines : noms des machines approuvées (ménage des machines
	// supprimées ou renommées hors de l'interface). Nil : pas de ménage.
	Machines func(ctx context.Context) ([]string, error)
	Journal  *slog.Logger
	// rates : lectures de l'historique ratées de suite, par machine neuve.
	rates map[string]int
}

// Boucle : premier tour une minute après le démarrage (les agents ont eu
// le temps d'envoyer), puis toutes les 10 minutes, jusqu'à l'arrêt.
func (s *Suivi) Boucle(ctx context.Context) {
	if s.Journal == nil {
		s.Journal = slog.New(slog.DiscardHandler)
	}
	attente := time.NewTimer(time.Minute)
	defer attente.Stop()
	select {
	case <-ctx.Done():
		return
	case <-attente.C:
	}
	t := time.NewTicker(Periode)
	defer t.Stop()
	for {
		if err := s.Tour(ctx, heuresure.Maintenant()); err != nil && ctx.Err() == nil {
			s.Journal.Warn("paquets en attente : tour", "erreur", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// MachinesParLot : machines lues par requête. L'agent envoie 200 paquets
// au plus par machine : 10 × 200 = 2 000 séries, la limite du lecteur.
const MachinesParLot = 10

// ParMachine : paquets lus au plus par machine (ce qu'un agent envoie).
const ParMachine = 200

// Lots : sélecteurs PromQL {instance=~"a|b|…"} couvrant les noms donnés,
// par paquets de n machines. Aucun nom : aucun sélecteur (rien à lire).
func Lots(noms []string, n int) []string {
	noms = slices.Clone(noms)
	slices.Sort(noms)
	var out []string
	for len(noms) > 0 {
		k := min(n, len(noms))
		motifs := make([]string, k)
		for i, nom := range noms[:k] {
			motifs[i] = regexp.QuoteMeta(nom)
		}
		out = append(out, fmt.Sprintf(`{instance=~%q}`, strings.Join(motifs, "|")))
		noms = noms[k:]
	}
	return out
}

// cle : un paquet d'une machine (nom, version installée).
type cle struct{ paquet, avant string }

// Tour : relevé à l'instant t.
func (s *Suivi) Tour(ctx context.Context, t time.Time) error {
	// Machines approuvées d'abord : la liste des paquets est lue par lots
	// de machines (le lecteur refuse plus de 2 000 séries par requête, et un
	// parc de 50 machines × 50 paquets en a déjà 2 500).
	var approuvees map[string]bool
	var noms []string
	if s.Machines != nil {
		var err error
		noms, err = s.Machines(ctx)
		if err != nil {
			return fmt.Errorf("liste des machines : %w", err)
		}
		approuvees = make(map[string]bool, len(noms))
		for _, n := range noms {
			approuvees[n] = true
		}
	}
	var ech []alertes.Echantillon
	selecteurs := []string{""} // sans liste (tests) : une seule requête
	if approuvees != nil {
		selecteurs = Lots(noms, MachinesParLot)
	}
	for _, sel := range selecteurs {
		e, err := s.Lecteur.Instant(ctx, `max by (instance, package, from, security) (last_over_time(apt_upgrade_package`+sel+`[15m]))`, t)
		if err != nil {
			return fmt.Errorf("lecture des paquets : %w", err)
		}
		ech = append(ech, alertes.ParMachine(e, ParMachine)...)
	}
	vus := map[string]map[cle]bool{} // machine → paquet → sécurité
	for _, e := range ech {
		inst, p := e.Etiquettes.Get("instance"), e.Etiquettes.Get("package")
		if inst == "" || p == "" {
			continue
		}
		if vus[inst] == nil {
			vus[inst] = map[cle]bool{}
		}
		vus[inst][cle{p, e.Etiquettes.Get("from")}] = e.Etiquettes.Get("security") == "1"
	}
	// Machines à jour (relevé récent, aucun paquet, aucun nouveau) : leurs
	// lignes partent. Une machine muette ou un agent qui n'envoie que le
	// nombre ne sont dans aucune liste : leurs lignes restent.
	ajour := map[string]bool{}
	if e, err := s.Lecteur.Instant(ctx, `max by (instance) (last_over_time(apt_upgrades_pending[3h])) == 0
		unless on (instance) max by (instance) (last_over_time(apt_upgrades_new_pending[3h])) > 0`, t); err == nil {
		for _, x := range e {
			if inst := x.Etiquettes.Get("instance"); inst != "" && vus[inst] == nil {
				ajour[inst] = true
			}
		}
	}
	connus, suivis, err := s.lireEtat(ctx)
	if err != nil {
		return err
	}
	// Machines neuves : dates tirées de l'historique (hors transaction :
	// lecture des métriques, peut prendre un peu de temps).
	dates := map[string]map[cle]datee{}
	essais := 0
	for inst := range vus {
		if suivis[inst] || essais >= maxRattrapages || (approuvees != nil && !approuvees[inst]) {
			continue
		}
		essais++
		d, ok := s.historique(ctx, inst, t)
		if !ok {
			if s.rates == nil {
				s.rates = map[string]int{}
			}
			if s.rates[inst]++; s.rates[inst] < maxRates {
				continue // relue au prochain tour
			}
		}
		delete(s.rates, inst)
		dates[inst] = d
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // sans effet après Commit
	ajouter := func(m string, k cle, sec bool, d datee) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO paquets_attente(machine, paquet, avant, securite, premier_vu, au_moins)
			VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT(machine, paquet, avant) DO UPDATE SET securite = excluded.securite`,
			m, k.paquet, k.avant, b01(sec), d.le, b01(d.auMoins))
		return err
	}
	suivre := func(m string) error {
		_, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO paquets_suivis(machine, depuis) VALUES (?, ?)`, m, t.Unix())
		return err
	}
	for inst, liste := range vus {
		if approuvees != nil && !approuvees[inst] {
			continue // machine supprimée : ses séries vivent encore 15 min
		}
		if !suivis[inst] {
			d, ok := dates[inst]
			if !ok {
				continue // datée à un prochain tour (grand parc)
			}
			for k, sec := range liste {
				dk, ok := d[k]
				if !ok {
					dk = datee{le: t.Unix()}
				}
				if err := ajouter(inst, k, sec, dk); err != nil {
					return err
				}
			}
			if err := suivre(inst); err != nil {
				return err
			}
			continue
		}
		avant := connus[inst]
		for k, sec := range liste {
			if old, ok := avant[k]; ok && old == sec {
				continue
			}
			if _, ok := avant[k]; ok {
				// Devenu (ou n'est plus) de sécurité : date gardée.
				if _, err := tx.ExecContext(ctx, `UPDATE paquets_attente SET securite = ? WHERE machine = ? AND paquet = ? AND avant = ?`,
					b01(sec), inst, k.paquet, k.avant); err != nil {
					return err
				}
				continue
			}
			if err := ajouter(inst, k, sec, datee{le: t.Unix()}); err != nil {
				return err
			}
		}
		for k := range avant {
			if _, ok := liste[k]; !ok {
				if _, err := tx.ExecContext(ctx, `DELETE FROM paquets_attente WHERE machine = ? AND paquet = ? AND avant = ?`,
					inst, k.paquet, k.avant); err != nil {
					return err
				}
			}
		}
	}
	for inst := range ajour {
		if approuvees != nil && !approuvees[inst] {
			continue
		}
		if len(connus[inst]) > 0 {
			if _, err := tx.ExecContext(ctx, `DELETE FROM paquets_attente WHERE machine = ?`, inst); err != nil {
				return err
			}
		}
		// À jour : les prochains paquets seront datés à leur arrivée.
		if !suivis[inst] {
			if err := suivre(inst); err != nil {
				return err
			}
		}
	}
	// Ménage : machines qui ne sont plus approuvées.
	if approuvees != nil {
		oublier := map[string]bool{}
		for m := range connus {
			if !approuvees[m] {
				oublier[m] = true
			}
		}
		for m := range suivis {
			if !approuvees[m] {
				oublier[m] = true
			}
		}
		for m := range oublier {
			if err := Oublier(ctx, tx, m); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

// datee : date d'un paquet tirée de l'historique.
type datee struct {
	le      int64 // s Unix
	auMoins bool  // déjà là au début de l'historique lu
}

// historique : première apparition de chaque paquet d'une machine dans les
// 7 derniers jours (au pas de 30 min). Faux : lecture ratée.
func (s *Suivi) historique(ctx context.Context, inst string, t time.Time) (map[cle]datee, bool) {
	out := map[cle]datee{}
	expr := fmt.Sprintf(`min by (package, from) (min_over_time(timestamp(apt_upgrade_package{instance=%q})[%s:%s]))`,
		inst, dureeProm(Historique), dureeProm(pasHistorique))
	ech, err := s.Lecteur.Instant(ctx, expr, t)
	if err != nil {
		if s.Journal != nil {
			s.Journal.Warn("paquets en attente : historique", "machine", inst, "erreur", err)
		}
		return out, false
	}
	limite := t.Add(-Historique + pasHistorique).Unix() // au début de l'historique lu
	for _, e := range ech {
		if math.IsNaN(e.Valeur) || e.Valeur <= 0 {
			continue
		}
		le := int64(e.Valeur)
		if le > t.Unix() {
			le = t.Unix()
		}
		out[cle{e.Etiquettes.Get("package"), e.Etiquettes.Get("from")}] = datee{le: le, auMoins: le <= limite}
	}
	return out, true
}

// dureeProm : durée au format PromQL (« 168h », « 30m »).
func dureeProm(d time.Duration) string {
	if d%time.Hour == 0 {
		return fmt.Sprintf("%dh", d/time.Hour)
	}
	return fmt.Sprintf("%dm", d/time.Minute)
}

// lireEtat : lignes en base (machine → paquet → sécurité) et machines suivies.
func (s *Suivi) lireEtat(ctx context.Context) (map[string]map[cle]bool, map[string]bool, error) {
	connus := map[string]map[cle]bool{}
	rows, err := s.DB.QueryContext(ctx, `SELECT machine, paquet, avant, securite FROM paquets_attente`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var m, p, a string
		var sec int
		if err := rows.Scan(&m, &p, &a, &sec); err != nil {
			return nil, nil, err
		}
		if connus[m] == nil {
			connus[m] = map[cle]bool{}
		}
		connus[m][cle{p, a}] = sec == 1
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	suivis := map[string]bool{}
	r2, err := s.DB.QueryContext(ctx, `SELECT machine FROM paquets_suivis`)
	if err != nil {
		return nil, nil, err
	}
	defer r2.Close()
	for r2.Next() {
		var m string
		if err := r2.Scan(&m); err != nil {
			return nil, nil, err
		}
		suivis[m] = true
	}
	return connus, suivis, r2.Err()
}

// Executeur : base ou transaction.
type Executeur interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// Oublier : efface tout ce qui est noté pour une machine (supprimée).
func Oublier(ctx context.Context, x Executeur, machine string) error {
	if _, err := x.ExecContext(ctx, `DELETE FROM paquets_attente WHERE machine = ?`, machine); err != nil {
		return err
	}
	_, err := x.ExecContext(ctx, `DELETE FROM paquets_suivis WHERE machine = ?`, machine)
	return err
}

// Attente : depuis quand un paquet attend.
type Attente struct {
	Depuis   time.Time
	AuMoins  bool // déjà là au début de l'historique lu : « 7 j ou plus »
	Securite bool
}

// Cle : un paquet d'une machine, pour la lecture.
type Cle struct{ Machine, Paquet, Avant string }

// Lire : les paquets en attente notés, d'une machine (machine non vide) ou
// de tout le parc.
func Lire(ctx context.Context, db *sql.DB, machine string) (map[Cle]Attente, error) {
	q := `SELECT machine, paquet, avant, securite, premier_vu, au_moins FROM paquets_attente`
	var args []any
	if machine != "" {
		q += ` WHERE machine = ?`
		args = append(args, machine)
	}
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[Cle]Attente{}
	for rows.Next() {
		var k Cle
		var sec, auMoins int
		var le int64
		if err := rows.Scan(&k.Machine, &k.Paquet, &k.Avant, &sec, &le, &auMoins); err != nil {
			return nil, err
		}
		out[k] = Attente{Depuis: time.Unix(le, 0), AuMoins: auMoins == 1, Securite: sec == 1}
	}
	return out, rows.Err()
}

// PlusAncienneSecurite : la mise à jour de sécurité qui attend depuis le
// plus longtemps (machines données ; vide : tout le parc). ok faux : aucune.
func PlusAncienneSecurite(ctx context.Context, db *sql.DB, machines []string) (Attente, bool, error) {
	q := `SELECT premier_vu, au_moins FROM paquets_attente WHERE securite = 1`
	var args []any
	if len(machines) > 0 {
		q += ` AND machine IN (?` + strings.Repeat(`, ?`, len(machines)-1) + `)` // #nosec G202 -- que des « ? » ; noms passés en paramètres
		for _, m := range machines {
			args = append(args, m)
		}
	}
	q += ` ORDER BY premier_vu LIMIT 1`
	var le int64
	var auMoins int
	err := db.QueryRowContext(ctx, q, args...).Scan(&le, &auMoins)
	if err == sql.ErrNoRows {
		return Attente{}, false, nil
	}
	if err != nil {
		return Attente{}, false, err
	}
	return Attente{Depuis: time.Unix(le, 0), AuMoins: auMoins == 1, Securite: true}, true, nil
}

func b01(b bool) int {
	if b {
		return 1
	}
	return 0
}
