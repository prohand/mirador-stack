// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strings"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/ipam"
)

const cleParefeu = "parefeu" // réglage de lecture des blocages (console, SPEC § 136)

// Ce qui est rangé sous le NOM d'une machine et doit la suivre quand elle
// est renommée, ou partir avec elle (revue du 21/12, SPEC § 274). Avant,
// après un renommage : tâche suivie « Jamais reçue » (fausse alerte de
// retard, et ses échecs n'étaient plus signalés), « sauf pour » oublié,
// VM exclue de nouveau en alerte, adresses SSH connues oubliées…

// tachesDuNom : tâches lues par l'agent et leurs exécutions, rangées sous la
// clé « machine|source|nom ». Une clé « ping|<numéro> » n'a qu'une barre :
// la seconde barre est exigée, au cas où une machine s'appellerait « ping ».
const conditionCleTache = `substr(cle, 1, length(?1) + 1) = ?1 || '|' AND instr(substr(cle, length(?1) + 2), '|') > 0`

func renommerParNom(ctx context.Context, tx *sql.Tx, ancien, nouveau string) error {
	// OR REPLACE : reste d'une ancienne machine du nouveau nom, remplacé.
	for _, r := range []string{
		`UPDATE OR REPLACE taches_executions SET cle = ?2 || substr(cle, length(?1) + 1) WHERE ` + conditionCleTache,
		`UPDATE taches_executions SET emetteur = ?2 WHERE emetteur = ?1`,
		`UPDATE OR REPLACE taches SET cle = ?2 || substr(cle, length(?1) + 1) WHERE source != 'ping' AND ` + conditionCleTache,
		`UPDATE taches SET machine = ?2 WHERE machine = ?1`,
		`UPDATE OR REPLACE ssh_adresses SET machine = ?2 WHERE machine = ?1`,
		`UPDATE OR REPLACE ssh_connues SET machine = ?2 WHERE machine = ?1`,
		// Oublié jusqu'au § 278 : la fiche renommée perdait ses changements.
		`UPDATE changements SET machine = ?2 WHERE machine = ?1`,
		`UPDATE OR REPLACE cyber_points SET machine = ?2 WHERE machine = ?1`,
		`UPDATE OR REPLACE cyber_evenements SET machine = ?2 WHERE machine = ?1`,
		`UPDATE OR REPLACE ssh_habitudes SET machine = ?2 WHERE machine = ?1`,
	} {
		if _, err := tx.ExecContext(ctx, r, ancien, nouveau); err != nil {
			return err
		}
	}
	if err := recherchesDuNom(ctx, tx, ancien, nouveau); err != nil {
		return err
	}
	// Relevés des collecteurs et déploiement en cours (revue du 25/12).
	if err := relevesDuNom(ctx, tx, ancien, nouveau); err != nil {
		return err
	}
	if err := RenommerVagues(ctx, tx, "machine", ancien, nouveau); err != nil {
		return err
	}
	// Applications (SPEC § 50) : l'élément suit la machine renommée. À la
	// suppression, l'application reste telle que l'utilisateur l'a écrite.
	return reecrireReglage(ctx, tx, "services_metier", func(l *[]map[string]json.RawMessage) bool {
		return renommerComposants(*l, ancien, nouveau)
	})
}

// recherchesDuNom : alertes sur les logs et recherches de logs enregistrées.
// Leur adresse cite la machine (« host=web1 », « sans=host:web1 »). Oublié
// jusqu'à la revue du 02/01 : après un renommage, l'alerte ne trouvait plus
// rien, sans le dire.
func recherchesDuNom(ctx context.Context, tx *sql.Tx, ancien, nouveau string) error {
	for _, x := range []struct{ lire, ecrire string }{
		{`SELECT id, requete FROM alertes_logs`, `UPDATE alertes_logs SET requete = ? WHERE id = ?`},
		{`SELECT id, requete FROM recherches_logs`, `UPDATE recherches_logs SET requete = ? WHERE id = ?`},
	} {
		changees, err := requetesDuNom(ctx, tx, x.lire, ancien, nouveau)
		if err != nil {
			return err
		}
		for id, r := range changees {
			if _, err := tx.ExecContext(ctx, x.ecrire, r, id); err != nil {
				return err
			}
		}
	}
	return nil
}

// requetesDuNom : numéro → adresse réécrite, seulement celles qui changent.
func requetesDuNom(ctx context.Context, tx *sql.Tx, lire, ancien, nouveau string) (map[int64]string, error) {
	rows, err := tx.QueryContext(ctx, lire)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]string{}
	for rows.Next() {
		var id int64
		var requete string
		if err := rows.Scan(&id, &requete); err != nil {
			return nil, err
		}
		v, err := url.ParseQuery(requete)
		if err != nil {
			continue // illisible : laissée telle quelle
		}
		change := false
		for cle, prefixe := range map[string]string{"host": "", "sans": "host:"} {
			for i, val := range v[cle] {
				if val == prefixe+ancien {
					v[cle][i], change = prefixe+nouveau, true
				}
			}
		}
		if change {
			out[id] = v.Encode()
		}
	}
	return out, rows.Err()
}

// renommerComposants : « machine NOM » et « conteneur NOM/ct ».
func renommerComposants(services []map[string]json.RawMessage, ancien, nouveau string) bool {
	change := false
	for _, s := range services {
		var comp []map[string]any
		if json.Unmarshal(s["composants"], &comp) != nil {
			continue
		}
		touche := false
		for _, c := range comp {
			nom, _ := c["nom"].(string)
			switch c["sorte"] {
			case "machine":
				if nom == ancien {
					c["nom"], touche = nouveau, true
				}
			case "conteneur":
				if ct, ok := strings.CutPrefix(nom, ancien+"/"); ok {
					c["nom"], touche = nouveau+"/"+ct, true
				}
			}
		}
		if b, err := json.Marshal(comp); touche && err == nil {
			s["composants"], change = b, true
		}
	}
	return change
}

// reglagesDuNom : réglages JSON qui citent la machine par son nom ;
// nouveau vide : la machine est supprimée, ses entrées partent.
func reglagesDuNom(ctx context.Context, tx *sql.Tx, ancien, nouveau string) error {
	// Exclusions des règles (« sauf pour ») et VM exclues : le moteur relit.
	if err := alertes.SuivreMachine(ctx, tx, ancien, nouveau); err != nil {
		return err
	}
	// Étiquettes libres et objectifs de disponibilité : « m:NOM » et
	// « c:NOM/conteneur ».
	for _, cle := range []string{"etiquettes_elements", "objectifs_disponibilite"} {
		if err := reecrireReglage(ctx, tx, cle, func(m *map[string]json.RawMessage) bool {
			a := deplacerCles(*m, "m:"+ancien, "", prefixeOuVide("m:", nouveau))
			b := deplacerCles(*m, "c:"+ancien, "/", prefixeOuVide("c:", nouveau))
			return a || b
		}); err != nil {
			return err
		}
	}
	// Oubliés jusqu'à la revue du 25/12 : points de cybersécurité acceptés,
	// lecture du pare-feu, voisins exclus de l'IPAM, dépendances entre
	// conteneurs.
	if err := reecrireReglage(ctx, tx, CleCyberAcceptes, func(l *[]PointAccepte) bool { return suivreAcceptes(l, ancien, nouveau) }); err != nil {
		return err
	}
	if err := reecrireReglage(ctx, tx, cleParefeu, func(m *map[string]json.RawMessage) bool { return deplacerCles(*m, ancien, "", nouveau) }); err != nil {
		return err
	}
	if err := reecrireReglage(ctx, tx, ipam.Cle, func(r *map[string]json.RawMessage) bool { return suivreVoisinsExclus(*r, ancien, nouveau) }); err != nil {
		return err
	}
	if err := reecrireReglage(ctx, tx, ipam.CleDHCPConnus, func(l *[]ipam.DHCPConnu) bool { return ipam.SuivreDHCPConnus(l, ancien, nouveau) }); err != nil {
		return err
	}
	if err := depConteneursDuNom(ctx, tx, ancien, nouveau); err != nil {
		return err
	}
	// Couverture des sauvegardes : machines à ne pas surveiller, sauvegardées
	// à la main, sauvegardes détectées ignorées (« machine|source|nom ») et
	// essais de restauration (« machine|quoi »), endroits (« machine|… »).
	return reecrireReglage(ctx, tx, "sauvegardes_couverture", func(r *map[string]json.RawMessage) bool {
		change := false
		for champ, sep := range map[string]string{"exclus": "", "manuelles": "", "ignorees": "|", "essais": "|", "lieux": "|"} {
			var m map[string]json.RawMessage
			if json.Unmarshal((*r)[champ], &m) != nil || !deplacerCles(m, ancien, sep, nouveau) {
				continue
			}
			if b, err := json.Marshal(m); err == nil {
				(*r)[champ], change = b, true
			}
		}
		return change
	})
}

// DeplacerObjectif : l'objectif de disponibilité d'un élément renommé
// (« s:SONDE ») suit son nom.
func DeplacerObjectif(ctx context.Context, tx *sql.Tx, ancien, nouveau string) error {
	return reecrireReglage(ctx, tx, "objectifs_disponibilite", func(m *map[string]json.RawMessage) bool {
		return deplacerCles(*m, ancien, "", nouveau)
	})
}

func prefixeOuVide(prefixe, nom string) string {
	if nom == "" {
		return ""
	}
	return prefixe + nom
}

// deplacerCles : sep vide, la clé « ancien » ; sinon toutes les clés
// « ancien + sep + … ». nouveau vide : entrées retirées. Vrai si modifié.
func deplacerCles(m map[string]json.RawMessage, ancien, sep, nouveau string) bool {
	var cles []string
	for k := range m {
		if k == ancien && sep == "" || sep != "" && strings.HasPrefix(k, ancien+sep) {
			cles = append(cles, k)
		}
	}
	slices.Sort(cles)
	for _, k := range cles {
		v := m[k]
		delete(m, k)
		if nouveau != "" {
			m[nouveau+strings.TrimPrefix(k, ancien)] = v
		}
	}
	return len(cles) > 0
}

// reecrireReglage : lit un réglage JSON, le change avec f (vrai : modifié)
// et le réécrit. Absent ou illisible : laissé tel quel (signalé ailleurs).
func reecrireReglage[T any](ctx context.Context, tx *sql.Tx, cle string, f func(*T) bool) error {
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
	b, err := json.Marshal(x)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE reglages SET valeur = ? WHERE cle = ?`, string(b), cle)
	return err
}
