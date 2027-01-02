// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
)

// Machines exclues d'une règle (« sauf pour », SPEC § 202, demande du
// 11/12 : « une règle peut-elle être désactivée pour un seul hôte ? »).
//
// La liste est rangée à part de la règle (réglage « alertes.sauf ») : elle
// vaut aussi pour les règles livrées, importées et gérées par un modèle,
// que le modèle réécrit sans la perdre. Le moteur ignore les séries dont
// l'étiquette instance est dans la liste ; le PromQL de la règle ne
// change pas. Pas de durée limite (à la différence d'un silence).
//
// « groupe:X » et « site:X » (retour du 12/12) excluent un groupe ou un
// site entier, sans figer la liste : une machine ajoutée plus tard au
// groupe est exclue aussi, une machine qui en sort est de nouveau
// surveillée. Le moteur relit le site et le groupe des machines toutes
// les 10 s, seulement si une règle a une telle exclusion.

const cleSauf = "alertes.sauf"

// Bornes : assez pour un parc de PME, et la liste reste petite en mémoire.
const (
	SaufMaxParRegle = 200
	saufMaxRegles   = 500
	saufTailleNom   = 200 // une instance peut être une URL ou ip:port
)

// LireSauf : règle → machines exclues (vide si aucune).
func LireSauf(ctx context.Context, db ligneLisible) (map[string][]string, error) {
	var v string
	err := db.QueryRowContext(ctx, `SELECT valeur FROM reglages WHERE cle = ?`, cleSauf).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return map[string][]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	m := map[string][]string{}
	if err := json.Unmarshal([]byte(v), &m); err != nil {
		return nil, fmt.Errorf("liste des machines exclues abîmée : %w", err)
	}
	return m, nil
}

// NettoyerSauf : noms retenus (espaces retirés, doublons et lignes vides
// enlevés, triés) ou erreur si un nom est invalide.
func NettoyerSauf(noms []string) ([]string, error) {
	var out []string
	for _, n := range noms {
		n = strings.TrimSpace(n)
		if n == "" || slices.Contains(out, n) {
			continue
		}
		if len(n) > saufTailleNom || strings.IndexFunc(n, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }) >= 0 {
			return nil, fmt.Errorf("nom de machine %q invalide (sans espace, %d caractères au plus)", borner(n, 40), saufTailleNom)
		}
		if genre, v, ok := CibleSauf(n); ok && !reNomCible.MatchString(v) {
			return nil, fmt.Errorf("%s %q invalide", genre, borner(v, 40))
		}
		out = append(out, n)
	}
	if len(out) > SaufMaxParRegle {
		return nil, fmt.Errorf("%d machines exclues au plus par règle", SaufMaxParRegle)
	}
	slices.Sort(out)
	return out, nil
}

// ReglerSauf remplace la liste des machines exclues d'une règle (vide :
// plus aucune). Audit avec l'avant / l'après ; le compteur « regles » est
// augmenté pour que le moteur relise la liste.
func ReglerSauf(ctx context.Context, db *sql.DB, regle string, machines []string, qui string, t time.Time) error {
	if !reNom.MatchString(regle) {
		return errors.New("nom de règle invalide")
	}
	machines, err := NettoyerSauf(machines)
	if err != nil {
		return err
	}
	// Lecture dans la transaction : deux pages qui règlent deux règles en
	// même temps ne s'effacent pas l'une l'autre (revue du 02/01).
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // sans effet après Commit
	m, err := LireSauf(ctx, tx)
	if err != nil {
		return err
	}
	avant := strings.Join(m[regle], ", ")
	if len(machines) == 0 {
		delete(m, regle)
	} else {
		if _, ok := m[regle]; !ok && len(m) >= saufMaxRegles {
			return fmt.Errorf("%d règles avec exclusions au plus", saufMaxRegles)
		}
		m[regle] = machines
	}
	apres := strings.Join(machines, ", ")
	if avant == apres {
		return nil // rien ne change : pas de ligne d'audit
	}
	b, _ := json.Marshal(m)
	if _, err := tx.ExecContext(ctx, `INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, ?, ?, ?)
		ON CONFLICT(cle) DO UPDATE SET valeur = excluded.valeur, modifie_le = excluded.modifie_le, modifie_par = excluded.modifie_par`,
		cleSauf, string(b), t.Unix(), qui); err != nil {
		return err
	}
	if err := audit(ctx, tx, t.Unix(), qui, "regle_sauf", regle, avant, apres); err != nil {
		return err
	}
	if err := Incrementer(ctx, tx, "regles"); err != nil {
		return err
	}
	return tx.Commit()
}

// reNomCible : nom d'un site ou d'un groupe (mêmes règles que la page
// Sites, groupes et types).
var reNomCible = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,62}$`)

// CibleSauf : « groupe:X » → ("groupe", "X", true), de même « site:X ».
// Faux pour un nom de machine.
func CibleSauf(n string) (genre, valeur string, ok bool) {
	for _, g := range []string{"groupe", "site"} {
		if v, ok := strings.CutPrefix(n, g+":"); ok {
			return g, v, true
		}
	}
	return "", "", false
}

// avecCibles : la liste contient un groupe ou un site.
func avecCibles(l []string) bool {
	return slices.ContainsFunc(l, func(n string) bool { _, _, ok := CibleSauf(n); return ok })
}

// chargerCibles relit le site et le groupe des machines (nom → « site:X »,
// « groupe:Y »), seulement si une règle exclut un groupe ou un site.
// Erreur : l'ancienne table est gardée.
func (m *Moteur) chargerCibles(ctx context.Context) {
	m.mu.Lock()
	besoin := false
	for _, r := range m.regles {
		besoin = besoin || r.avecCibles
	}
	m.mu.Unlock()
	if !besoin || m.opt.DB == nil {
		m.mu.Lock()
		m.cibles = nil
		m.mu.Unlock()
		return
	}
	rows, err := m.opt.DB.QueryContext(ctx, `SELECT nom, site, groupe FROM machines`)
	if err != nil {
		m.opt.Journal.Warn("lecture des sites et groupes des machines", "erreur", err)
		return
	}
	defer rows.Close()
	cibles := map[string][]string{}
	for rows.Next() {
		var nom, site, groupe string
		if err := rows.Scan(&nom, &site, &groupe); err != nil {
			m.opt.Journal.Warn("lecture des sites et groupes des machines", "erreur", err)
			return
		}
		var l []string
		if site != "" {
			l = append(l, "site:"+site)
		}
		if groupe != "" {
			l = append(l, "groupe:"+groupe)
		}
		if l != nil {
			cibles[nom] = l
		}
	}
	if rows.Err() != nil {
		return
	}
	m.mu.Lock()
	if !maps.EqualFunc(m.cibles, cibles, slices.Equal) {
		m.cibles = cibles // remplacée d'un bloc, jamais modifiée ensuite
	}
	m.mu.Unlock()
}

// exclue : la machine est-elle exclue de la règle (par son nom, son site
// ou son groupe) ? sauf et cibles : copies prises sous le verrou.
func exclue(inst string, sauf map[string]bool, cibles map[string][]string) bool {
	if inst == "" || len(sauf) == 0 {
		return false
	}
	if sauf[inst] {
		return true
	}
	for _, c := range cibles[inst] {
		if sauf[c] {
			return true
		}
	}
	return false
}

// RenommerCibleSauf : un site ou un groupe renommé (ancienne et nouvelle
// cible « site:X », « groupe:X ») est remplacé dans les exclusions des
// règles, dans la transaction du renommage (revue du 16/12, SPEC § 230).
// En cas de fusion, le doublon est retiré. Renvoie le nombre de règles
// changées ; le moteur relit la liste (compteur « regles »).
func RenommerCibleSauf(ctx context.Context, tx *sql.Tx, ancienne, nouvelle string) (int, error) {
	var v string
	err := tx.QueryRowContext(ctx, `SELECT valeur FROM reglages WHERE cle = ?`, cleSauf).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	m := map[string][]string{}
	if err := json.Unmarshal([]byte(v), &m); err != nil {
		return 0, fmt.Errorf("liste des machines exclues abîmée : %w", err)
	}
	n := 0
	for regle, l := range m {
		i := slices.Index(l, ancienne)
		if i < 0 {
			continue
		}
		if slices.Contains(l, nouvelle) {
			l = slices.Delete(l, i, i+1)
		} else {
			l[i] = nouvelle
		}
		m[regle] = l
		n++
	}
	if n == 0 {
		return 0, nil
	}
	b, _ := json.Marshal(m)
	if _, err := tx.ExecContext(ctx, `UPDATE reglages SET valeur = ? WHERE cle = ?`, string(b), cleSauf); err != nil {
		return 0, err
	}
	return n, Incrementer(ctx, tx, "regles")
}

// SuivreMachine : une machine renommée garde ses exclusions (« sauf pour »
// et VM exclues de VMSansSauvegarde) ; nouveau vide : machine supprimée,
// ses exclusions partent (sinon une nouvelle machine du même nom serait
// muette sans raison). Dans la transaction du changement (SPEC § 274).
func SuivreMachine(ctx context.Context, tx *sql.Tx, ancien, nouveau string) error {
	if nouveau != "" {
		if _, err := RenommerCibleSauf(ctx, tx, ancien, nouveau); err != nil {
			return err
		}
	} else if err := changerReglage(ctx, tx, cleSauf, func(m *map[string][]string) bool {
		change := false
		for regle, l := range *m {
			reste := slices.DeleteFunc(slices.Clone(l), func(n string) bool { return n == ancien })
			switch {
			case len(reste) == len(l):
				continue
			case len(reste) == 0:
				delete(*m, regle)
			default:
				(*m)[regle] = reste
			}
			change = true
		}
		return change
	}); err != nil {
		return err
	}
	return changerReglage(ctx, tx, cleInvitesExclus, func(l *[]InviteExclu) bool {
		change := false
		if nouveau == "" {
			n := len(*l)
			*l = slices.DeleteFunc(*l, func(e InviteExclu) bool { return e.Machine == ancien })
			return len(*l) != n
		}
		for i := range *l {
			if (*l)[i].Machine == ancien {
				(*l)[i].Machine, change = nouveau, true
			}
		}
		return change
	})
}

// changerReglage : réglage JSON lu, changé par f (vrai : modifié), réécrit,
// et relu par le moteur. Absent ou abîmé : laissé tel quel.
func changerReglage[T any](ctx context.Context, tx *sql.Tx, cle string, f func(*T) bool) error {
	var v string
	err := tx.QueryRowContext(ctx, `SELECT valeur FROM reglages WHERE cle = ?`, cle).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var x T
	if json.Unmarshal([]byte(v), &x) != nil || !f(&x) {
		return nil
	}
	b, _ := json.Marshal(x)
	if _, err := tx.ExecContext(ctx, `UPDATE reglages SET valeur = ? WHERE cle = ?`, string(b), cle); err != nil {
		return err
	}
	return Incrementer(ctx, tx, "regles")
}

// CompterCibleSauf : règles qui excluent cette cible (« site:X »).
func CompterCibleSauf(ctx context.Context, db *sql.DB, cible string) int {
	m, err := LireSauf(ctx, db)
	if err != nil {
		return 0
	}
	n := 0
	for _, l := range m {
		if slices.Contains(l, cible) {
			n++
		}
	}
	return n
}
