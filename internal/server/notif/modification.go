// SPDX-License-Identifier: GPL-3.0-or-later

package notif

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/prometheus/prometheus/model/labels"

	"mirador-stack/internal/server/alertes"
)

// Modification d'un élément de sourdine déjà posé (demande du 13/12,
// SPEC § 215). Mêmes contrôles qu'à l'ajout (fonctions communes de
// ecriture.go) ; l'auteur d'origine est gardé ; l'audit garde la version
// d'avant et celle d'après. Avant : annuler ou supprimer, puis recréer.

// ErrIntrouvable : élément inconnu, ou silence annulé ou fini.
var ErrIntrouvable = errors.New("élément introuvable (supprimé, annulé ou fini)")

// LireSilence : un silence en vigueur ou à venir (ni annulé, ni fini).
func LireSilence(ctx context.Context, db *sql.DB, id int64, t time.Time) (Silence, error) {
	var x Silence
	var d, f int64
	err := db.QueryRowContext(ctx, `SELECT id, selecteur, debut, fin, auteur, commentaire FROM silences
		WHERE id = ? AND annule_le = 0 AND fin > ?`, id, ms(t)).Scan(&x.ID, &x.Selecteur, &d, &f, &x.Auteur, &x.Commentaire)
	if errors.Is(err, sql.ErrNoRows) {
		return x, ErrIntrouvable
	}
	x.Debut, x.Fin = depuisMs(d), depuisMs(f)
	return x, err
}

// ModifierSilence : nouveau sélecteur, début, durée et commentaire d'un
// silence en vigueur ou à venir.
func ModifierSilence(ctx context.Context, db *sql.DB, id int64, selecteur string, debut time.Time, duree time.Duration,
	qui, commentaire string, t time.Time) error {
	if err := verifierSilence(selecteur, duree, commentaire); err != nil {
		return err
	}
	return ecrire(ctx, db, "sourdine", func(tx *sql.Tx) error {
		var avantSel, avantCom string
		var d, f int64
		err := tx.QueryRowContext(ctx, `SELECT selecteur, debut, fin, commentaire FROM silences
			WHERE id = ? AND annule_le = 0 AND fin > ?`, id, ms(t)).Scan(&avantSel, &d, &f, &avantCom)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrIntrouvable
		}
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE silences SET selecteur = ?, debut = ?, fin = ?, commentaire = ? WHERE id = ?`,
			selecteur, ms(debut), ms(debut.Add(duree)), commentaire, id); err != nil {
			return err
		}
		return auditer(ctx, tx, qui, "silence_modifie", strconv.FormatInt(id, 10),
			texteSilence(avantSel, depuisMs(d), depuisMs(f), avantCom),
			texteSilence(selecteur, debut, debut.Add(duree), commentaire), t)
	})
}

func texteSilence(sel string, debut, fin time.Time, com string) string {
	return fmt.Sprintf("%s du %s au %s : %s", sel, debut.UTC().Format(time.RFC3339), fin.UTC().Format(time.RFC3339), com)
}

// LireMaintenance : une maintenance par son numéro.
func LireMaintenance(ctx context.Context, db *sql.DB, id int64) (Maintenance, error) {
	ms, err := ListerMaintenances(ctx, db)
	if err != nil {
		return Maintenance{}, err
	}
	for _, m := range ms {
		if m.ID == id {
			return m, nil
		}
	}
	return Maintenance{}, ErrIntrouvable
}

// ModifierMaintenance : nouvelle cible, fenêtre (ponctuelle ou récurrente)
// et commentaire.
func ModifierMaintenance(ctx context.Context, db *sql.DB, id int64, c string, debut, fin time.Time, rec *Recurrence,
	qui, commentaire string, t time.Time) error {
	recTxt, debut, fin, err := preparerMaintenance(c, debut, fin, rec, commentaire)
	if err != nil {
		return err
	}
	return ecrire(ctx, db, "sourdine", func(tx *sql.Tx) error {
		var avCible, avRec, avCom string
		var d, f int64
		err := tx.QueryRowContext(ctx, `SELECT cible, debut, fin, recurrence, commentaire FROM maintenances WHERE id = ?`, id).
			Scan(&avCible, &d, &f, &avRec, &avCom)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrIntrouvable
		}
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE maintenances SET cible = ?, debut = ?, fin = ?, recurrence = ?, commentaire = ? WHERE id = ?`,
			c, ms(debut), ms(fin), recTxt, commentaire, id); err != nil {
			return err
		}
		return auditer(ctx, tx, qui, "maintenance_modifiee", strconv.FormatInt(id, 10),
			texteMaintenance(avCible, depuisMs(d), depuisMs(f), avRec, avCom),
			texteMaintenance(c, debut, fin, recTxt, commentaire), t)
	})
}

func texteMaintenance(c string, debut, fin time.Time, rec, com string) string {
	if rec != "" {
		return c + " " + rec + " " + com
	}
	return fmt.Sprintf("%s du %s au %s %s", c, debut.UTC().Format(time.RFC3339), fin.UTC().Format(time.RFC3339), com)
}

// ModifierInhibition : nouvelle source, cible, étiquettes égales et
// commentaire.
func ModifierInhibition(ctx context.Context, db *sql.DB, id int64, source, cibleSel string, egales []string,
	qui, commentaire string, t time.Time) error {
	eg, err := preparerInhibition(source, cibleSel, egales, commentaire)
	if err != nil {
		return err
	}
	return ecrire(ctx, db, "sourdine", func(tx *sql.Tx) error {
		var avS, avC, avE, avCom string
		err := tx.QueryRowContext(ctx, `SELECT source, cible, egales, commentaire FROM inhibitions WHERE id = ?`, id).
			Scan(&avS, &avC, &avE, &avCom)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrIntrouvable
		}
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE inhibitions SET source = ?, cible = ?, egales = ?, commentaire = ? WHERE id = ?`,
			source, cibleSel, eg, commentaire, id); err != nil {
			return err
		}
		return auditer(ctx, tx, qui, "inhibition_modifiee", strconv.FormatInt(id, 10),
			avS+" → "+avC+" "+avE+" "+avCom, source+" → "+cibleSel+" "+eg+" "+commentaire, t)
	})
}

// ModifierDependance : nouvel enfant, parent et commentaire.
func ModifierDependance(ctx context.Context, db *sql.DB, id int64, enfant, parent, qui, commentaire string, t time.Time) error {
	if err := verifierDependance(enfant, parent, commentaire); err != nil {
		return err
	}
	return ecrire(ctx, db, "sourdine", func(tx *sql.Tx) error {
		var avE, avP, avCom string
		err := tx.QueryRowContext(ctx, `SELECT enfant, parent, commentaire FROM dependances WHERE id = ?`, id).Scan(&avE, &avP, &avCom)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrIntrouvable
		}
		if err != nil {
			return err
		}
		if enfant != avE || parent != avP { // un simple commentaire reste modifiable
			if err := refuserBoucle(ctx, tx, id, enfant, parent); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE dependances SET enfant = ?, parent = ?, commentaire = ? WHERE id = ?`,
			enfant, parent, commentaire, id); err != nil {
			return err
		}
		return auditer(ctx, tx, qui, "dependance_modifiee", strconv.FormatInt(id, 10),
			avE+" dépend de "+avP+" "+avCom, enfant+" dépend de "+parent+" "+commentaire, t)
	})
}

// --- Aperçu : quelles alertes en cours une cible toucherait ----------------------------

// Viser : alertes de « actives » que la cible (machine:, groupe:, site: ou
// sélecteur ; selecteurSeul : sélecteur seulement, comme un silence)
// toucherait. Groupes et sites des machines lus en base (2 petites
// requêtes, seulement au clic sur « Aperçu »).
func Viser(ctx context.Context, db *sql.DB, texte string, selecteurSeul bool, actives []alertes.Alerte) ([]alertes.Alerte, error) {
	var c cible
	var err error
	if selecteurSeul {
		c.filtres, err = LireSelecteur(texte)
	} else {
		c, err = LireCible(texte)
	}
	if err != nil {
		return nil, err
	}
	groupes, sites := map[string]string{}, map[string]string{}
	if c.groupe != "" || c.site != "" {
		if groupes, sites, err = groupesEtSites(ctx, db); err != nil {
			return nil, err
		}
	}
	var out []alertes.Alerte
	for i := range actives {
		if c.touche(&actives[i], groupes, sites) {
			out = append(out, actives[i])
		}
	}
	return out, nil
}

// groupesEtSites : machine → groupe et machine → site (un équipement sans
// site prend celui de son collecteur, comme Charger).
func groupesEtSites(ctx context.Context, db *sql.DB) (map[string]string, map[string]string, error) {
	groupes, sites := map[string]string{}, map[string]string{}
	rows, err := db.QueryContext(ctx, `SELECT m.nom, m.groupe, CASE WHEN m.site != '' THEN m.site ELSE COALESCE(c.site, '') END
		FROM machines m LEFT JOIN equipements_collecteur e ON e.machine_id = m.id LEFT JOIN machines c ON c.id = e.collecteur_id`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var n, g, s string
		if err := rows.Scan(&n, &g, &s); err != nil {
			return nil, nil, err
		}
		if g != "" {
			groupes[n] = g
		}
		sites[n] = s // vide : machine connue, sans site
	}
	return groupes, sites, rows.Err()
}

// ViserInhibition (aperçu, SPEC § 216) : parmi les alertes en cours, les
// sources et celles que l'inhibition ferait taire (même logique que
// Preparer et RaisonAvec ; une alerte ne se tait jamais elle-même).
func ViserInhibition(source, cibleSel string, egales []string, actives []alertes.Alerte, sites map[string]string) (sources int, tues []alertes.Alerte, err error) {
	fs, err := LireSelecteur(source)
	if err != nil {
		return 0, nil, err
	}
	fc, err := LireSelecteur(cibleSel)
	if err != nil {
		return 0, nil, err
	}
	src := map[string][]labels.Labels{}
	for i := range actives {
		if a := &actives[i]; correspond(fs, a.Etiquettes) {
			sources++
			k := cleEgales(egales, a, sites)
			src[k] = append(src[k], a.Etiquettes)
		}
	}
	for i := range actives {
		a := &actives[i]
		if !correspond(fc, a.Etiquettes) {
			continue
		}
		for _, s := range src[cleEgales(egales, a, sites)] {
			if !labels.Equal(s, a.Etiquettes) {
				tues = append(tues, *a)
				break
			}
		}
	}
	return sources, tues, nil
}

// SitesMachines : site de chaque machine, pour ViserInhibition.
func SitesMachines(ctx context.Context, db *sql.DB) (map[string]string, error) {
	_, sites, err := groupesEtSites(ctx, db)
	return sites, err
}
