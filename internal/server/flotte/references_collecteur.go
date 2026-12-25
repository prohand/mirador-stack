// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Relevés des collecteurs : la clé « collecteur » de la configuration cite
// chaque équipement par son NOM (snmp, unifi, leazone, vsphere, bmc,
// exporteurs, sauvegardes_api, sondes de certificats, émetteurs syslog,
// exportateurs NetFlow). Avant la revue du 25/12, ce nom ne suivait pas un
// renommage : configCollecteur retirait alors le relevé, sans rien dire, et
// l'équipement n'était plus surveillé.
//
// Tous ces relevés ont la même forme : un objet avec un champ « machine ».
// Le document est donc parcouru en entier, sans liste de clés à tenir à
// jour : un nouveau genre de relevé suivra tout seul.

// changerReleve : que faire d'un relevé ? autres : noms cités dans la même
// liste. Renvoie le nom à écrire, et faux pour retirer le relevé.
type changerReleve func(nom string, autres []string) (string, bool)

// parcourirReleves applique f à chaque relevé. Renvoie le document changé,
// faux si l'objet lui-même est à retirer, et vrai si quelque chose a changé.
func parcourirReleves(v any, autres []string, f changerReleve) (sortie any, garder, change bool) {
	switch x := v.(type) {
	case map[string]any:
		if nom, ok := x["machine"].(string); ok {
			nouveau, garde := f(nom, autres)
			if !garde {
				return nil, false, true
			}
			if nouveau != nom {
				x["machine"], change = nouveau, true
			}
		}
		for k, e := range x {
			s, garde, c := parcourirReleves(e, nil, f)
			if !c {
				continue
			}
			change = true
			if l, liste := s.([]any); !garde || liste && len(l) == 0 {
				delete(x, k) // plus rien à relever : clé retirée, comme dans l'interface
			} else {
				x[k] = s
			}
		}
		return x, true, change
	case []any:
		noms := nomsReleves(x)
		var garde []any
		for _, e := range x {
			s, ok, c := parcourirReleves(e, noms, f)
			change = change || c
			if ok {
				garde = append(garde, s)
			}
		}
		if !change {
			return x, true, false
		}
		return garde, true, true
	}
	return v, true, false
}

func nomsReleves(l []any) (noms []string) {
	for _, e := range l {
		if m, _ := e.(map[string]any); m != nil {
			if n, ok := m["machine"].(string); ok {
				noms = append(noms, n)
			}
		}
	}
	return noms
}

// suivreReleve : la machine « ancien » s'appelle « nouveau » (vide : elle est
// supprimée). Reste d'une vieille machine déjà nommée « nouveau » dans la
// même liste : remplacé, sinon le relevé serait en double et le collecteur
// refuserait toute sa configuration.
func suivreReleve(ancien, nouveau string) changerReleve {
	return func(nom string, autres []string) (string, bool) {
		switch {
		case nom == ancien:
			return nouveau, nouveau != ""
		case nouveau != "" && nom == nouveau && slices.Contains(autres, ancien):
			return nom, false
		}
		return nom, true
	}
}

// configsCollecteur : portée → configuration, pour celles qui ont une clé
// « collecteur ». Nombres gardés tels quels. Document abîmé : laissé
// (signalé ailleurs).
func configsCollecteur(ctx context.Context, q lecteurLignes) (map[string]map[string]any, error) {
	rows, err := q.QueryContext(ctx, `SELECT cle, valeur FROM reglages WHERE cle LIKE ? AND instr(valeur, '"collecteur"') > 0`, prefixeConfig+"%")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]map[string]any{}
	for rows.Next() {
		var cle, v string
		if err := rows.Scan(&cle, &v); err != nil {
			return nil, err
		}
		var d map[string]any
		dec := json.NewDecoder(strings.NewReader(v))
		dec.UseNumber()
		if dec.Decode(&d) == nil && d["collecteur"] != nil {
			out[strings.TrimPrefix(cle, prefixeConfig)] = d
		}
	}
	return out, rows.Err()
}

// lecteurLignes : la base ou une transaction.
type lecteurLignes interface {
	QueryContext(ctx context.Context, sql string, args ...any) (*sql.Rows, error)
}

// relevesDuNom : les relevés suivent la machine renommée, ou partent avec
// elle (nouveau vide). Même transaction que le renommage.
func relevesDuNom(ctx context.Context, tx *sql.Tx, ancien, nouveau string) error {
	docs, err := configsCollecteur(ctx, tx)
	if err != nil {
		return err
	}
	for portee, d := range docs {
		col, _, change := parcourirReleves(d["collecteur"], nil, suivreReleve(ancien, nouveau))
		// Liste écrite à la main (commande « config ») : le serveur pose la
		// sienne, mais les contrôles d'un enregistrement lisent celle-ci.
		if m, _ := col.(map[string]any); m != nil {
			if l, _ := m["equipements"].([]any); slices.Contains(l, any(ancien)) {
				l = slices.DeleteFunc(l, func(x any) bool { return x == any(ancien) || x == any(nouveau) })
				if nouveau != "" {
					l = append(l, nouveau)
				}
				if m["equipements"], change = l, true; len(l) == 0 {
					delete(m, "equipements")
				}
			}
		}
		if !change {
			continue
		}
		d["collecteur"] = col
		b, err := json.Marshal(d)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE reglages SET valeur = ? WHERE cle = ?`, string(b), prefixeConfig+portee); err != nil {
			return err
		}
	}
	return nil
}

// compterReleves : relevés qui citent la machine (aperçu, SPEC § 278).
func compterReleves(ctx context.Context, db *sql.DB, nom string) (int, error) {
	docs, err := configsCollecteur(ctx, db)
	n := 0
	for _, d := range docs {
		parcourirReleves(d["collecteur"], nil, func(m string, _ []string) (string, bool) {
			if m == nom {
				n++
			}
			return m, true
		})
	}
	return n, err
}

var errRienAReparer = errors.New("rien à réparer")

// ReparerReleves : équipements renommés avant la revue du 25/12, dont les
// relevés portent encore l'ancien nom. Appelé au démarrage du serveur.
// Réparé seulement si c'est sans risque :
//   - aucune machine ne porte ce nom aujourd'hui, et il est bien l'ancien
//     nom d'une machine (table noms_anciens) ;
//   - la même liste n'a rien au nouveau nom (sinon le relevé a déjà été
//     ressaisi à la main : l'ancien reste de côté, sans effet) ;
//   - le document obtenu passe les contrôles d'un enregistrement ordinaire.
//
// Une ligne d'audit par configuration (par « mirador »). Renvoie les noms
// réparés, « ancien → nouveau ».
func ReparerReleves(ctx context.Context, db *sql.DB, maintenant time.Time) ([]string, error) {
	anciens, err := NomsAnciens(ctx, db)
	if err != nil || len(anciens) == 0 {
		return nil, err
	}
	ms, err := ListerMachines(ctx, db)
	if err != nil {
		return nil, err
	}
	for _, m := range ms {
		delete(anciens, m.Nom)
	}
	docs, err := configsCollecteur(ctx, db)
	if err != nil {
		return nil, err
	}
	var faits []string
	var errs []error
	for portee := range docs {
		var ici []string
		err := ModifierConfigSi(ctx, db, portee, func(d map[string]any) error {
			col, _, change := parcourirReleves(d["collecteur"], nil, func(nom string, autres []string) (string, bool) {
				nouveau := anciens[nom]
				if nouveau == "" || slices.Contains(autres, nouveau) {
					return nom, true
				}
				ici = append(ici, nom+" → "+nouveau)
				return nouveau, true
			})
			if !change {
				return errRienAReparer
			}
			d["collecteur"] = col
			return nil
		}, "mirador", maintenant)
		switch {
		case errors.Is(err, errRienAReparer):
		case err != nil:
			errs = append(errs, fmt.Errorf("portée %s : %w", portee, err))
		default:
			faits = append(faits, ici...)
		}
	}
	slices.Sort(faits)
	return slices.Compact(faits), errors.Join(errs...)
}

// --- Dépendances entre conteneurs (texte, une par ligne, SPEC § 220) -----------

const cleDepConteneurs = "dependances_conteneurs" // notif.CleDepConteneurs

// suivreDepConteneurs : « machine/conteneur -> machine/conteneur ». Mise en
// page et commentaires gardés. nouveau vide : les lignes qui citent la
// machine partent. n : lignes concernées.
func suivreDepConteneurs(texte, ancien, nouveau string) (sortie string, n int) {
	var out []string
	for _, l := range strings.Split(texte, "\n") {
		cote, fleche := []string{l}, ""
		if !strings.HasPrefix(strings.TrimSpace(l), "#") {
			for _, f := range []string{"->", "→"} {
				if a, b, ok := strings.Cut(l, f); ok {
					cote, fleche = []string{a, b}, f
					break
				}
			}
		}
		touche := false
		if fleche != "" {
			for i, c := range cote {
				nu := strings.TrimLeft(c, " \t")
				if reste, ok := strings.CutPrefix(nu, ancien+"/"); ok {
					cote[i], touche = c[:len(c)-len(nu)]+nouveau+"/"+reste, true
				}
			}
		}
		if touche {
			n++
			if nouveau == "" {
				continue
			}
			l = strings.Join(cote, fleche)
		}
		out = append(out, l)
	}
	return strings.Join(out, "\n"), n
}

func depConteneursDuNom(ctx context.Context, tx *sql.Tx, ancien, nouveau string) error {
	var v string
	err := tx.QueryRowContext(ctx, `SELECT valeur FROM reglages WHERE cle = ?`, cleDepConteneurs).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	s, n := suivreDepConteneurs(v, ancien, nouveau)
	if n == 0 {
		return nil
	}
	_, err = tx.ExecContext(ctx, `UPDATE reglages SET valeur = ? WHERE cle = ?`, s, cleDepConteneurs)
	return err
}

// --- Machines qui ne lisent pas leurs voisins (IPAM, SPEC § 163) ----------------

// suivreVoisinsExclus : le nom suit dans « voisins_exclus » (nouveau vide :
// retiré). Le reste du réglage n'est pas relu ni réécrit autrement.
func suivreVoisinsExclus(r map[string]json.RawMessage, ancien, nouveau string) bool {
	var l []string
	if !bytes.Contains(r["voisins_exclus"], []byte(ancien)) || json.Unmarshal(r["voisins_exclus"], &l) != nil || !slices.Contains(l, ancien) {
		return false
	}
	l = slices.DeleteFunc(l, func(n string) bool { return n == ancien || n == nouveau })
	if nouveau != "" {
		l = append(l, nouveau)
		slices.Sort(l)
	}
	b, err := json.Marshal(l)
	if err != nil {
		return false
	}
	r["voisins_exclus"] = b
	return true
}
