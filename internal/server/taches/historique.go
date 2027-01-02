// SPDX-License-Identifier: GPL-3.0-or-later

package taches

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"sort"
	"strings"
	"sync"
	"time"

	"mirador-stack/internal/durees"
	"mirador-stack/internal/server/heuresure"
)

// Historique des exécutions (SPEC § 95, demande du 20/11) : le serveur note
// chaque minute la dernière exécution de chaque tâche (table
// taches_executions, 60 lignes au plus par tâche). Il en tire :
//   - la frise des dernières exécutions ;
//   - la durée habituelle (médiane) : « durée anormale », « tourne trop longtemps » ;
//   - la taille habituelle de chaque VM sauvegardée : « taille en baisse ».

// GardeesParTache : exécutions gardées par tâche.
const GardeesParTache = 60

// Execution : une exécution terminée.
type Execution struct {
	Debut, Fin time.Time
	Code       int
	Octets     float64            // sauvegardes : total écrit
	VMs        map[string]float64 // sauvegardes : octets par VM réussie
}

// Duree : durée de l'exécution (0 : début inconnu).
func (e Execution) Duree() time.Duration {
	if e.Debut.IsZero() || e.Fin.Before(e.Debut) {
		return 0
	}
	return e.Fin.Sub(e.Debut)
}

// Noteur : note les nouvelles exécutions. Il retient la dernière fin notée
// de chaque tâche : une exécution déjà vue ne coûte aucune écriture.
type Noteur struct {
	// Apres : une tâche suivie vient de finir (pages ouvertes, SPEC § 527).
	// machine est vide pour un signal curl. Peut être nil.
	Apres func(machine string)

	mu       sync.Mutex
	vues     map[string]int64
	menageLe time.Time
	places   map[string]placePrise // place prise par émetteur (place.go) ; nil : pas encore lue
}

// OubliApres : une tâche sans exécution depuis ce temps a disparu (timer
// systemd jetable, conteneur ponctuel retiré…) : son historique est effacé
// (relecture du 21/11 : il restait pour toujours). Même durée que
// l'historique des alertes.
const OubliApres = 180 * 24 * time.Hour

// Oublier : efface l'historique des tâches sans exécution depuis
// OubliApres, en base et en mémoire.
func (n *Noteur) Oublier(ctx context.Context, db *sql.DB, t time.Time) error {
	limite := t.Add(-OubliApres).Unix()
	// Fins dans le futur, notées avant le § 307 : jamais effacées sinon.
	if _, err := db.ExecContext(ctx, `DELETE FROM taches_executions WHERE fin > ?`, t.Add(toleranceFin).Unix()); err != nil {
		return err
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM taches_executions WHERE cle IN (
		SELECT cle FROM taches_executions GROUP BY cle HAVING max(fin) < ?)`, limite); err != nil {
		return err
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	for cle, fin := range n.vues {
		if fin < limite {
			delete(n.vues, cle)
		}
	}
	n.places = nil // relues au prochain besoin
	n.menageLe = t
	return nil
}

// Noter : enregistre la dernière exécution d'une tâche si elle est nouvelle.
func (n *Noteur) Noter(ctx context.Context, db *sql.DB, cle string, r Releve) error {
	return n.NoterDe(ctx, db, cle, r, "", nil)
}

// machineDe : machine d'une clé d'agent (voir CleAgent), vide pour un signal curl.
func machineDe(cle string) string {
	machine, _, ok := strings.Cut(cle, "|")
	if !ok {
		return ""
	}
	return machine
}

// NoterDe : comme Noter, pour une tâche envoyée par emetteur (agent ou
// collecteur), dont la place est limitée (SPEC § 307). suivie : tâches à ne
// jamais effacer. emetteur vide : pas de limite (tâche créée à la main).
func (n *Noteur) NoterDe(ctx context.Context, db *sql.DB, cle string, r Releve, emetteur string, suivie func(string) bool) error {
	if r.Fin.IsZero() || cle == "" || r.Fin.After(heuresure.Maintenant().Add(toleranceFin)) {
		return nil
	}
	fin := r.Fin.Unix()
	n.mu.Lock()
	if n.vues == nil {
		n.vues = map[string]int64{}
	}
	vue, connue := n.vues[cle]
	deja := vue == fin
	menage := time.Since(n.menageLe) > 24*time.Hour
	n.mu.Unlock()
	if menage {
		if err := n.Oublier(ctx, db, heuresure.Maintenant()); err != nil {
			return err
		}
	}
	if deja {
		return nil
	}
	var debut int64
	if !r.Debut.IsZero() && !r.Debut.After(r.Fin) {
		debut = r.Debut.Unix()
	}
	var total float64
	vms := map[string]float64{}
	for _, v := range r.VMs {
		if v.OK && v.Octets > 0 && len(vms) < 300 && len(v.ID) <= maxNomVM {
			vms[v.ID] = v.Octets
		}
		total += v.Ecrit()
	}
	if len(r.VMs) == 0 && r.AvecOctets { // signal curl avec octets= (SPEC § 236)
		total = r.Octets
	}
	brut := ""
	if len(vms) > 0 {
		b, _ := json.Marshal(vms)
		brut = string(b)
	}
	res, err := db.ExecContext(ctx, `INSERT OR IGNORE INTO taches_executions(cle, fin, debut, code, octets, vms, emetteur) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		cle, fin, debut, r.Code, total, brut, emetteur)
	if err != nil {
		return err
	}
	// Déjà en base (mirador vient de redémarrer) ou pas suivie : rien à annoncer.
	if nb, _ := res.RowsAffected(); nb > 0 && n.Apres != nil && (suivie == nil || suivie(cle)) {
		n.Apres(machineDe(cle))
	}
	// Au plus GardeesParTache lignes pour cette tâche.
	if _, err := db.ExecContext(ctx, `DELETE FROM taches_executions WHERE cle = ? AND fin < (
		SELECT fin FROM taches_executions WHERE cle = ? ORDER BY fin DESC LIMIT 1 OFFSET ?)`, cle, cle, GardeesParTache-1); err != nil {
		return err
	}
	n.mu.Lock()
	n.vues[cle] = fin
	n.mu.Unlock()
	if emetteur == "" {
		return nil
	}
	return n.compterPlace(ctx, db, emetteur, !connue, len(cle)+len(brut)+octetsParLigne, suivie)
}

// Historiques : dernières exécutions des tâches demandées (les plus
// récentes d'abord), n au plus par tâche.
func Historiques(ctx context.Context, db *sql.DB, cles []string, n int) (map[string][]Execution, error) {
	out := map[string][]Execution{}
	if len(cles) == 0 {
		return out, nil
	}
	// Une petite lecture par clé, arrêtée à n lignes (SPEC § 625). Avant, tout
	// l'historique de toutes les tâches était relu, et une clé demandée deux
	// fois (tâche suivie et aussi détectée) pouvait compter double.
	st, err := db.PrepareContext(ctx, `SELECT fin, debut, code, octets, vms FROM taches_executions
		WHERE cle = ? ORDER BY fin DESC LIMIT ?`)
	if err != nil {
		return nil, err
	}
	defer st.Close()
	for _, cle := range cles {
		if _, lue := out[cle]; lue {
			continue
		}
		l, err := executionsDe(ctx, st, cle, n)
		if err != nil {
			return nil, err
		}
		out[cle] = l // vide gardée : pas relue si la clé revient
	}
	maps.DeleteFunc(out, func(_ string, l []Execution) bool { return len(l) == 0 })
	return out, nil
}

// executionsDe : les n dernières exécutions d'une tâche.
func executionsDe(ctx context.Context, st *sql.Stmt, cle string, n int) ([]Execution, error) {
	rows, err := st.QueryContext(ctx, cle, n)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Execution
	for rows.Next() {
		var vms string
		var fin, debut int64
		var e Execution
		if err := rows.Scan(&fin, &debut, &e.Code, &e.Octets, &vms); err != nil {
			return nil, err
		}
		e.Fin = time.Unix(fin, 0)
		if debut > 0 {
			e.Debut = time.Unix(debut, 0)
		}
		if vms != "" {
			_ = json.Unmarshal([]byte(vms), &e.VMs)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// Anomalie : quelque chose d'inhabituel dans la dernière exécution.
type Anomalie struct {
	Type  string // duree, encours, taille
	Court string // « Durée anormale »
	Texte string // « a duré 2 h 10, d'habitude 20 min »
}

// Seuils des anomalies.
const (
	minHistorique  = 3                // exécutions réussies nécessaires
	facteurDuree   = 3                // « anormale » : 3 fois la durée habituelle
	ecartDureeMin  = 5 * time.Minute  // … et au moins 5 min de plus
	ecartEnCoursMn = 30 * time.Minute // en cours : au moins 30 min de plus
	baisseTaille   = 0.5              // taille divisée par 2 ou plus
	tailleMinSuivi = 100 << 20        // VM de moins de 100 Mo : non comparées
)

// DureeHabituelle : médiane des durées des exécutions réussies précédant
// fin (20 dernières). Zéro : pas assez d'historique.
func DureeHabituelle(hist []Execution, fin time.Time) time.Duration {
	var ds []time.Duration
	for _, e := range hist {
		if (fin.IsZero() || e.Fin.Before(fin)) && e.Code == 0 && e.Duree() > 0 {
			ds = append(ds, e.Duree())
			if len(ds) == 20 {
				break
			}
		}
	}
	if len(ds) < minHistorique {
		return 0
	}
	sort.Slice(ds, func(i, j int) bool { return ds[i] < ds[j] })
	return ds[len(ds)/2]
}

// Anomalies : dernière exécution comparée aux précédentes.
func Anomalies(r Releve, hist []Execution, maintenant time.Time) []Anomalie {
	var out []Anomalie
	// En cours (début après la dernière fin) depuis trop longtemps.
	if !r.Debut.IsZero() && r.Debut.After(r.Fin) {
		if h := DureeHabituelle(hist, time.Time{}); h > 0 {
			en := maintenant.Sub(r.Debut)
			if en > facteurDuree*h && en-h >= ecartEnCoursMn {
				out = append(out, Anomalie{Type: "encours", Court: "Tourne trop longtemps",
					Texte: "en cours depuis " + durees.Texte(en) + ", d'habitude " + durees.Texte(h)})
			}
		}
	} else if !r.Fin.IsZero() && !r.Debut.IsZero() {
		// Dernière exécution beaucoup plus longue que d'habitude.
		if h := DureeHabituelle(hist, r.Fin); h > 0 {
			d := r.Fin.Sub(r.Debut)
			if d > facteurDuree*h && d-h >= ecartDureeMin {
				out = append(out, Anomalie{Type: "duree", Court: "Durée anormale",
					Texte: "a duré " + durees.Texte(d) + ", d'habitude " + durees.Texte(h)})
			}
		}
	}
	// Sauvegarde : VM beaucoup plus petite que la fois d'avant.
	var baisses []string
	for _, v := range r.VMs {
		if !v.OK || v.Octets <= 0 {
			continue
		}
		for _, e := range hist {
			if !e.Fin.Before(r.Fin) {
				continue
			}
			avant, ok := e.VMs[v.ID]
			if !ok {
				continue
			}
			if avant >= tailleMinSuivi && v.Octets < avant*baisseTaille {
				nom := v.ID
				if v.Nom != "" {
					nom += " " + v.Nom
				}
				baisses = append(baisses, nom+" : "+TailleTexte(avant)+" → "+TailleTexte(v.Octets))
			}
			break // comparée à la dernière sauvegarde réussie de cette VM
		}
	}
	// Sauvegarde sans détail par VM (signal curl avec octets=, SPEC § 236) :
	// total comparé à celui de la dernière exécution réussie.
	if len(r.VMs) == 0 && r.AvecOctets && r.Code == 0 {
		for _, e := range hist {
			if !e.Fin.Before(r.Fin) || e.Code != 0 {
				continue
			}
			if e.Octets >= tailleMinSuivi && r.Octets < e.Octets*baisseTaille {
				baisses = append(baisses, TailleTexte(e.Octets)+" → "+TailleTexte(r.Octets))
			}
			break
		}
	}
	if len(baisses) > 0 {
		t := strings.Join(baisses[:min(3, len(baisses))], " ; ")
		if len(baisses) > 3 {
			t += fmt.Sprintf(" (+%d)", len(baisses)-3)
		}
		out = append(out, Anomalie{Type: "taille", Court: "Taille en baisse", Texte: t})
	}
	return out
}

// AvecAnomalies : une tâche « OK » avec une anomalie passe « à surveiller ».
func AvecAnomalies(e Etat, a []Anomalie) Etat {
	e.Anomalies = a
	if len(a) > 0 && e.Classe == "ok" {
		e.Classe, e.Texte, e.Probleme = "attention", a[0].Court, true
	}
	return e
}

// TailleTexte : « 2,1 Go », « 300 Mo » (comme le reste de la console).
func TailleTexte(o float64) string {
	unites := []string{"o", "Ko", "Mo", "Go", "To"}
	i := 0
	for o >= 1024 && i < len(unites)-1 {
		o /= 1024
		i++
	}
	if o < 10 && i > 0 {
		return strings.Replace(fmt.Sprintf("%.1f %s", o, unites[i]), ".", ",", 1)
	}
	return fmt.Sprintf("%.0f %s", o, unites[i])
}
