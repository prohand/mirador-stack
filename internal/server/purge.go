// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"mirador-stack/internal/server/trafic"
	"mirador-stack/internal/server/traficweb"
)

// purgerTables : ménage par âge des petites tables qui n'en avaient pas
// (relecture du 21/11, SPEC § 116). Une fois par jour, avec la purge de
// l'historique des alertes.
//   - hist : conservation de l'historique (alertes, envois ; 180 j par défaut) ;
//   - donnees : la plus longue conservation des métriques et des logs.
//
// Renvoie le nombre de lignes retirées.
func purgerTables(ctx context.Context, db *sql.DB, t time.Time, hist, donnees time.Duration) (int64, error) {
	// Garde-fou : une durée nulle (réglage illisible) effacerait tout.
	if hist < 24*time.Hour || donnees < 24*time.Hour {
		return 0, nil
	}
	avant := t.Add(-hist).Unix()
	// Silences et maintenances sont écrits en millisecondes
	// (comparés en secondes, ils n'étaient jamais purgés).
	avantMs := t.Add(-hist).UnixMilli()
	requetes := []struct {
		sql  string
		args []any
	}{
		// Silences finis ou annulés.
		{`DELETE FROM silences WHERE fin < ? OR (annule_le > 0 AND annule_le < ?)`, []any{avantMs, avantMs}},
		// Maintenances ponctuelles finies (les récurrentes restent).
		{`DELETE FROM maintenances WHERE recurrence = '' AND fin > 0 AND fin < ?`, []any{avantMs}},
		// Jetons d'installation expirés et jamais liés à une machine.
		{`DELETE FROM jetons_enrolement WHERE expire_le < ? AND machine_id IS NULL`, []any{avant}},
		// Tokens remplacés dont le délai de grâce est fini (SPEC § 196) :
		// déjà refusés, notés révoqués pour être effacés plus tard.
		{`UPDATE tokens SET revoque_le = expire_le WHERE expire_le > 0 AND expire_le < ? AND revoque_le = 0`, []any{t.Unix()}},
		// Tokens d'agent révoqués.
		{`DELETE FROM tokens WHERE revoque_le > 0 AND revoque_le < ?`, []any{avant}},
		// Notes d'incident (l'incident, une alerte, part avec l'historique).
		{`DELETE FROM notes_incidents WHERE le < ?`, []any{avant}},
		{`DELETE FROM suivi_incidents WHERE le < ?`, []any{avant}},
		// Historique des sauvegardes (la dernière réussie reste toujours).
		{`DELETE FROM sauvegardes WHERE statut IN ('ok', 'echec') AND fin > 0 AND fin < ?
			AND id != (SELECT coalesce(max(id), 0) FROM sauvegardes WHERE statut = 'ok')`, []any{avant}},
		// Ancien nom d'une machine renommée : oublié quand plus aucune
		// donnée ne le porte (sinon chaque graphique le cherchait encore).
		// Le nom redevient libre : ce qui reste écrit dessous (alertes gardées
		// plus longtemps) n'est pas à la prochaine machine qui le prendra
		// (flotte.CoupuresNoms, revue du 02/01).
		{`INSERT INTO noms_supprimes(nom, le) SELECT nom, jusqu_a * 1000 FROM noms_anciens WHERE jusqu_a < ?
			ON CONFLICT (nom) DO UPDATE SET le = max(le, excluded.le)`, []any{t.Add(-donnees).Unix()}},
		{`DELETE FROM noms_anciens WHERE jusqu_a < ?`, []any{t.Add(-donnees).Unix()}},
		// Bande passante par adresse (demande du 30/11) : détail par minute
		// 26 h, agrégats par heure 30 j (durées propres, indépendantes des
		// réglages ; le détail est aussi taillé à chaque heure reçue).
		{`DELETE FROM trafic_minute WHERE debut < ?`, []any{t.Add(-trafic.GardeMinutes).Unix()}},
		{`DELETE FROM trafic_heure WHERE heure < ?`, []any{t.Add(-trafic.GardeHeures).Unix()}},
		// Trafic web, classements horaires (SPEC § 219, lot 3) : 30 j.
		// Classements du trafic web : effacés avec leur ligne « site-heure ».
		{`DELETE FROM trafic_web_heure_site WHERE heure < ?`, []any{t.Add(-traficweb.GardeHeures).Unix()}},
		{`DELETE FROM trafic_web_jour WHERE jour < ?`, []any{t.Add(-traficweb.GardeHeures - 24*time.Hour).Unix()}},
		// Trafic web, erreurs 5xx (SPEC § 219.17) : 24 h.
		{`DELETE FROM trafic_web_erreur WHERE t < ?`, []any{t.Add(-traficweb.GardeErreurs).UnixMilli()}},
		{`DELETE FROM trafic_web_erreur_perdues WHERE heure < ?`, []any{t.Add(-traficweb.GardeErreurs - time.Hour).Unix()}},
	}
	var total int64
	for _, r := range requetes {
		res, err := db.ExecContext(ctx, r.sql, r.args...)
		if err != nil {
			return total, err
		}
		if strings.HasPrefix(r.sql, "INSERT") {
			continue // rien de retiré
		}
		n, _ := res.RowsAffected()
		total += n
	}
	return total, nil
}
