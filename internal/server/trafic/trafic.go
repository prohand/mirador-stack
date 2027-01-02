// SPDX-License-Identifier: GPL-3.0-or-later

// Package trafic : bande passante par adresse (demande du 30/11).
//
// OPNsense envoie un résumé NetFlow au collecteur du LAN, qui additionne
// les octets par minute et n'envoie au serveur que les plus grosses lignes
// (protocole.TraficResume). Le serveur les range dans SQLite (migration
// 0042), pas dans la base des métriques : des milliers d'adresses Internet
// différentes y feraient des milliers de séries.
//
// Rangement (coût mesuré dans trafic_test.go) :
//   - trafic_minute : le détail, gardé GardeMinutes (26 h). Sert à la vue
//     « 1 h » et à refaire l'heure d'une fenêtre renvoyée (le serveur
//     accepte une fenêtre jusqu'à 24 h après).
//   - trafic_heure : par heure, refaite depuis le détail à chaque fenêtre
//     reçue (au plus ParHeure lignes par genre), gardée GardeHeures (30 j).
//     Sert aux vues « 24 h » et « 7 j » : 168 heures × 300 lignes au plus
//     par exportateur, au lieu de 10 080 minutes × 150 lignes.
//
// Pourquoi pas directement par heure (additionné) : une fenêtre renvoyée
// doit REMPLACER la précédente, pas s'y ajouter. Le détail de la minute
// permet de la retirer proprement ; l'heure est refaite à partir de lui.
package trafic

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"time"

	"mirador-stack/internal/protocole"
)

// Durées de conservation et bornes.
const (
	// GardeMinutes : détail par minute. 24 h de renvoi accepté + l'heure
	// entière de la plus vieille fenêtre acceptée + marge.
	GardeMinutes = 26 * time.Hour
	// GardeHeures : agrégats par heure.
	GardeHeures = 30 * 24 * time.Hour
	// ParHeure : lignes gardées par genre et par heure (les plus grosses).
	ParHeure = 100
	// AgeMax, AvanceMax : fenêtres acceptées (horloge du collecteur).
	AgeMax    = 24 * time.Hour
	AvanceMax = 2 * time.Minute
	// detailMax : au-delà de cette durée, la lecture se fait par heure.
	detailMax = 2 * time.Hour
)

// Genres en base (entier : moins de place que le texte).
const (
	GenreLAN      = 0
	GenreInternet = 1
	GenreService  = 2
)

// genreDe : genre du protocole → entier en base.
func genreDe(g string) (int, bool) {
	switch g {
	case protocole.TraficLAN:
		return GenreLAN, true
	case protocole.TraficInternet:
		return GenreInternet, true
	case protocole.TraficService:
		return GenreService, true
	}
	return 0, false
}

// Magasin : lecture et écriture des résumés dans la base principale.
type Magasin struct {
	DB *sql.DB
}

// ErrFenetre : fenêtre hors de la période acceptée (trop vieille ou dans le futur).
var ErrFenetre = errors.New("fenêtre trop vieille (plus de 24 h) ou dans le futur")

// VerifierHeure : la fenêtre est-elle acceptable à l'instant t ?
func VerifierHeure(r *protocole.TraficResume, t time.Time) error {
	debut := time.Unix(r.Debut, 0)
	if debut.After(t.Add(AvanceMax)) || debut.Before(t.Add(-AgeMax)) {
		return ErrFenetre
	}
	return nil
}

// Enregistrer range une fenêtre d'un exportateur (machine_id). Une fenêtre
// déjà reçue pour (exportateur, début) est REMPLACÉE (renvoi du collecteur
// après une réponse perdue), puis l'heure qui la contient est refaite.
// Le résumé doit avoir été validé (Valider, VerifierHeure).
func (m *Magasin) Enregistrer(ctx context.Context, exportateur int64, r *protocole.TraficResume) error {
	tx, err := m.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // sans effet après Commit
	if _, err := tx.ExecContext(ctx, `DELETE FROM trafic_minute WHERE machine_id = ? AND debut = ?`, exportateur, r.Debut); err != nil {
		return err
	}
	ins, err := tx.PrepareContext(ctx, `INSERT INTO trafic_minute(machine_id, debut, genre, cle, local, recu, envoye) VALUES (?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer ins.Close()
	for _, l := range r.Lignes {
		g, ok := genreDe(l.Genre)
		if !ok || (l.Recu == 0 && l.Envoye == 0) {
			continue // ligne vide : rien à garder
		}
		// #nosec G115 -- bornés par Valider (2^44 au plus)
		if _, err := ins.ExecContext(ctx, exportateur, r.Debut, g, l.Cle, l.Local, int64(l.Recu), int64(l.Envoye)); err != nil {
			return err
		}
	}
	heure := r.Debut - r.Debut%3600
	if err := refaireHeure(ctx, tx, exportateur, heure); err != nil {
		return err
	}
	// Ménage du détail de cet exportateur, une fois par heure (la clé
	// primaire commence par machine_id : rapide). La purge du jour
	// (purge.go) s'occupe des exportateurs qui n'envoient plus rien.
	if r.Debut%3600 == 0 {
		limite := r.Debut - int64(GardeMinutes/time.Second)
		if _, err := tx.ExecContext(ctx, `DELETE FROM trafic_minute WHERE machine_id = ? AND debut < ?`, exportateur, limite); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// refaireHeure : l'heure d'un exportateur recalculée depuis le détail.
// Les ParHeure plus grosses lignes de chaque genre sont gardées ; « local »
// vient de la minute où la ligne a le plus échangé (SQLite : une colonne
// nue avec un seul max() prend la valeur de la ligne de ce max).
func refaireHeure(ctx context.Context, tx *sql.Tx, exportateur, heure int64) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM trafic_heure WHERE machine_id = ? AND heure = ?`, exportateur, heure); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO trafic_heure(machine_id, heure, genre, cle, local, recu, envoye)
		SELECT ?, ?, genre, cle, local, r, e FROM (
			SELECT genre, cle, local, max(recu + envoye) AS pic, sum(recu) AS r, sum(envoye) AS e,
				row_number() OVER (PARTITION BY genre ORDER BY sum(recu) + sum(envoye) DESC, cle) AS rang
			FROM trafic_minute WHERE machine_id = ? AND debut >= ? AND debut < ?
			GROUP BY genre, cle)
		WHERE rang <= ?`, exportateur, heure, exportateur, heure, heure+3600, ParHeure)
	return err
}

// adresseMax : longueur d'une adresse, au plus (IPv6 contenant une IPv4).
const adresseMax = 45

// RetirerAdressesLongues efface les lignes dont une adresse est trop longue
// (IPv6 suivie d'une zone de plusieurs Kio), rangées avant que Valider ne
// refuse les zones. Renvoie le nombre de lignes retirées.
//
// Le parcours suit la clé primaire, un exportateur et une heure à la fois :
// chaque ligne est lue une seule fois, et un DELETE ne garde en mémoire que
// les clés d'une heure (60 résumés de 64 Kio au plus). Ce qui est retiré le
// reste si le parcours est interrompu.
func (m *Magasin) RetirerAdressesLongues(ctx context.Context) (int64, error) {
	var total int64
	// Le détail d'abord : une heure refaite pendant ou après le parcours ne
	// peut plus y reprendre une adresse longue. octet_length et pas length,
	// qui s'arrête au premier octet nul.
	for _, r := range []struct{ suivante, retirer string }{
		{`SELECT machine_id, debut FROM trafic_minute WHERE (machine_id, debut) >= (?, ?) ORDER BY machine_id, debut LIMIT 1`,
			`DELETE FROM trafic_minute WHERE machine_id = ? AND debut >= ? AND debut < ? AND (octet_length(cle) > ? OR octet_length(local) > ?)`},
		{`SELECT machine_id, heure FROM trafic_heure WHERE (machine_id, heure) >= (?, ?) ORDER BY machine_id, heure LIMIT 1`,
			`DELETE FROM trafic_heure WHERE machine_id = ? AND heure >= ? AND heure < ? AND (octet_length(cle) > ? OR octet_length(local) > ?)`},
	} {
		var machine, debut int64 // où reprendre le parcours
		for {
			err := m.DB.QueryRowContext(ctx, r.suivante, machine, debut).Scan(&machine, &debut)
			if errors.Is(err, sql.ErrNoRows) {
				break // table finie
			}
			if err != nil {
				return total, err
			}
			fin := debut - debut%3600 + 3600
			res, err := m.DB.ExecContext(ctx, r.retirer, machine, debut, fin, adresseMax, adresseMax)
			if err != nil {
				return total, err
			}
			n, _ := res.RowsAffected()
			total += n
			debut = fin
		}
	}
	return total, nil
}

// Ligne : une adresse ou un service sur la période demandée.
type Ligne struct {
	Cle, Local   string
	Recu, Envoye uint64
}

// Total : reçu + envoyé.
func (l Ligne) Total() uint64 { return l.Recu + l.Envoye }

// Bilan : les plus grosses lignes de chaque genre sur une période.
type Bilan struct {
	LAN, Internet, Services []Ligne
	// Debut, Fin : période réellement lue (par heure, elle commence au
	// début de la première heure) ; sert au calcul du débit moyen.
	Debut, Fin time.Time
	// Exportateurs : nombre d'exportateurs qui ont envoyé sur la période.
	Exportateurs int
}

// Vide : rien reçu sur la période.
func (b Bilan) Vide() bool { return len(b.LAN)+len(b.Internet)+len(b.Services) == 0 }

// Lire : les nMax plus grosses lignes de chaque genre sur [fin - duree, fin],
// tous exportateurs (site vide) ou ceux d'un site. Jusqu'à 2 h : détail par
// minute ; au-delà : par heure (la période commence au début d'une heure).
func (m *Magasin) Lire(ctx context.Context, fin time.Time, duree time.Duration, site string, nMax int) (Bilan, error) {
	b := Bilan{Fin: fin}
	table, colonne := "trafic_minute", "debut"
	debut := fin.Add(-duree).Truncate(time.Minute)
	if duree > detailMax {
		table, colonne = "trafic_heure", "heure"
		// L'heure entamée au début compte en entier : la période lue fait
		// un peu plus que demandé (24 h 30 au pire pour « 24 h ») ; le
		// débit moyen est calculé sur la période réellement lue.
		debut = fin.Add(-duree).Truncate(time.Hour)
	}
	b.Debut = debut
	// Une seule lecture, groupée par genre et clé ; « local » vient de la
	// ligne la plus grosse (colonne nue avec max()).
	// #nosec G202 -- table et colonne choisies ci-dessus, jamais saisies
	rows, err := m.DB.QueryContext(ctx, `SELECT t.genre, t.cle, t.local, max(t.recu + t.envoye), sum(t.recu), sum(t.envoye)
		FROM `+table+` t JOIN machines m ON m.id = t.machine_id
		WHERE t.`+colonne+` >= ? AND t.`+colonne+` <= ? AND (? = '' OR m.site = ?)
		GROUP BY t.genre, t.cle`, debut.Unix(), fin.Unix(), site, site)
	if err != nil {
		return b, err
	}
	defer rows.Close()
	for rows.Next() {
		var g int
		var pic, r, e int64
		var l Ligne
		if err := rows.Scan(&g, &l.Cle, &l.Local, &pic, &r, &e); err != nil {
			return b, err
		}
		l.Recu, l.Envoye = uint64(max(r, 0)), uint64(max(e, 0)) // #nosec G115 -- positifs
		switch g {
		case GenreLAN:
			l.Local = ""
			b.LAN = append(b.LAN, l)
		case GenreInternet:
			b.Internet = append(b.Internet, l)
		case GenreService:
			l.Local = ""
			b.Services = append(b.Services, l)
		}
	}
	if err := rows.Err(); err != nil {
		return b, err
	}
	// Compte à part : deux pare-feu peuvent n'avoir aucune adresse ni aucun
	// service en commun (revue du 2/1). Une recherche dans l'index par machine.
	// #nosec G202 -- table et colonne choisies ci-dessus, jamais saisies
	if err := m.DB.QueryRowContext(ctx, `SELECT count(*) FROM machines m WHERE (? = '' OR m.site = ?) AND EXISTS (
		SELECT 1 FROM `+table+` t WHERE t.machine_id = m.id AND t.`+colonne+` >= ? AND t.`+colonne+` <= ?)`,
		site, site, debut.Unix(), fin.Unix()).Scan(&b.Exportateurs); err != nil {
		return b, err
	}
	b.LAN, b.Internet, b.Services = plusGros(b.LAN, nMax), plusGros(b.Internet, nMax), plusGros(b.Services, nMax)
	return b, nil
}

// plusGros : les n plus grosses lignes, du plus gros au plus petit.
func plusGros(ls []Ligne, n int) []Ligne {
	sort.Slice(ls, func(i, j int) bool {
		if ls[i].Total() != ls[j].Total() {
			return ls[i].Total() > ls[j].Total()
		}
		return ls[i].Cle < ls[j].Cle
	})
	if n > 0 && len(ls) > n {
		ls = ls[:n:n]
	}
	return ls
}

// Exportateur : identifiant de la machine « nom » si elle est un équipement
// approuvé rattaché à ce collecteur (même règle que pour les métriques : un
// collecteur ne parle que pour les équipements que l'admin lui a
// rattachés, SPEC § 23.13). false sinon.
func (m *Magasin) Exportateur(ctx context.Context, collecteur int64, nom string) (int64, bool, error) {
	var id int64
	err := m.DB.QueryRowContext(ctx, `SELECT m.id FROM equipements_collecteur e JOIN machines m ON m.id = e.machine_id
		WHERE e.collecteur_id = ? AND m.nom = ? AND m.statut = 'approuvee' AND m.type != 'collecteur'`, collecteur, nom).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	return id, err == nil, err
}
