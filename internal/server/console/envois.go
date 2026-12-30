// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"database/sql"
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Historique des envois (page Alertes › Envois). SPEC § 182 (revue de
// l'interface du 10/12, A11) : la page lisait les 300 derniers envois AVEC
// le texte de chaque message (jusqu'à 4 Kio chacun, soit plus d'un Mio de
// page) sans le dire, sans filtre ni page suivante. Maintenant :
//
//   - 300 envois par page, annoncés comme tels, pages suivantes et
//     précédentes (curseur sur le numéro, comme les alertes) ;
//   - filtres « canal » et « statut » ;
//   - le texte d'un message n'est lu qu'au clic sur « Voir » :
//     GET /deliveries/{id}, fragment dans le panneau de détail (a
//     data-panneau de mirador.js), page complète sans JavaScript. Même
//     protection que la page (compte connecté, rôle lecture au moins ;
//     page fermée aux comptes limités à un site ou à un groupe).

// envoisParPage : envois montrés par page.
const envoisParPage = 300

// statutsEnvoi : valeurs de la colonne statut (migration 0006).
var statutsEnvoi = []string{"ok", "echec", "ombre", "en_file"}

// ligneEnvoi : un envoi, sans son texte (AvecTexte : il en a un).
type ligneEnvoi struct {
	ID                                   int64
	Le                                   time.Time
	Canal, Groupe, Gravite, Type, Statut string
	Nb                                   int
	Duree                                time.Duration
	Secours                              bool
	Erreur                               string
	AvecTexte                            bool
}

// filtreEnvois : filtres et curseur de la page.
type filtreEnvois struct {
	Canal, Statut string
	Avant, Apres  int64 // numéros plus petits que Avant / plus grands que Apres
	Limite        int
}

// lireEnvois : envois du plus récent au plus ancien, sans leur texte.
func lireEnvois(ctx context.Context, db *sql.DB, f filtreEnvois) ([]ligneEnvoi, error) {
	if f.Limite <= 0 || f.Limite > envoisParPage {
		f.Limite = envoisParPage
	}
	q := `SELECT id, le, canal, groupe, gravite, type, nb, statut, duree_ms, secours, erreur, length(texte) > 0 FROM envois WHERE 1 = 1`
	var args []any
	apres := f.Apres > 0 && f.Avant <= 0
	if f.Avant > 0 {
		q += ` AND id < ?`
		args = append(args, f.Avant)
	}
	if apres {
		q += ` AND id > ?`
		args = append(args, f.Apres)
	}
	if f.Canal != "" {
		q += ` AND canal = ?`
		args = append(args, f.Canal)
	}
	if f.Statut != "" {
		q += ` AND statut = ?`
		args = append(args, f.Statut)
	}
	ordre := ` ORDER BY id DESC LIMIT ?`
	if apres {
		ordre = ` ORDER BY id ASC LIMIT ?` // les plus proches, remises dans l'ordre plus bas
	}
	rows, err := db.QueryContext(ctx, q+ordre, append(args, f.Limite)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ligneEnvoi
	for rows.Next() {
		var e ligneEnvoi
		var le, d, sec int64
		if err := rows.Scan(&e.ID, &le, &e.Canal, &e.Groupe, &e.Gravite, &e.Type, &e.Nb, &e.Statut, &d, &sec, &e.Erreur, &e.AvecTexte); err != nil {
			return nil, err
		}
		e.Le, e.Duree, e.Secours = time.UnixMilli(le), time.Duration(d)*time.Millisecond, sec == 1
		out = append(out, e)
	}
	if apres {
		slices.Reverse(out)
	}
	return out, rows.Err()
}

// canauxEnvois : canaux présents dans l'historique (choix du filtre).
func canauxEnvois(ctx context.Context, db *sql.DB) []string {
	rows, err := db.QueryContext(ctx, `SELECT DISTINCT canal FROM envois ORDER BY canal LIMIT 50`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var c string
		if rows.Scan(&c) == nil {
			out = append(out, c)
		}
	}
	return out
}

type donneesEnvois struct {
	Envois              []ligneEnvoi
	Filtre              filtreEnvois
	Canaux, Statuts     []string
	Precedent, Suivant  int64        // curseurs « ← Plus récents » / « Plus anciens → »
	Requete             template.URL // filtres (liens de pagination)
	PremierePage, Plein bool
	ParPage             int
}

func (c *Console) pageEnvois(q *req) {
	v := q.r.URL.Query()
	f := filtreEnvois{Canal: strings.TrimSpace(v.Get("canal")), Statut: v.Get("statut"), Limite: envoisParPage}
	if !slices.Contains(statutsEnvoi, f.Statut) {
		f.Statut = ""
	}
	if len(f.Canal) > 64 {
		f.Canal = ""
	}
	f.Avant, _ = strconv.ParseInt(v.Get("avant"), 10, 64)
	if f.Avant <= 0 {
		f.Apres, _ = strconv.ParseInt(v.Get("apres"), 10, 64)
	}
	d := donneesEnvois{Filtre: f, Canaux: canauxEnvois(q.r.Context(), c.db), Statuts: statutsEnvoi, ParPage: envoisParPage}
	es, err := lireEnvois(q.r.Context(), c.db, f)
	if err != nil {
		c.flash(q, "", err.Error())
	}
	d.Envois = es
	d.Plein = len(es) == f.Limite
	if len(es) > 0 {
		if d.Plein || f.Apres > 0 {
			d.Suivant = es[len(es)-1].ID
		}
		if f.Avant > 0 || (f.Apres > 0 && d.Plein) {
			d.Precedent = es[0].ID
		}
	}
	d.PremierePage = f.Avant <= 0 && f.Apres <= 0
	qs := url.Values{}
	if f.Canal != "" {
		qs.Set("canal", f.Canal)
	}
	if f.Statut != "" {
		qs.Set("statut", f.Statut)
	}
	d.Requete = template.URL(qs.Encode()) // #nosec G203 -- url.Values.Encode : tout est encodé
	c.rendre(q, "envois", "Historique des envois", "alertes", d)
}

// envoiTexte : un envoi et son message (panneau « Voir »).
type envoiTexte struct {
	ID          int64
	Le          time.Time
	Canal, Type string
	Texte       string
}

// pageEnvoi : texte d'un envoi. Fragment pour le panneau de détail
// (X-Requested-With: mirador), sinon page complète.
func (c *Console) pageEnvoi(q *req) {
	id, err := strconv.ParseInt(q.r.PathValue("id"), 10, 64)
	var e envoiTexte
	var le int64
	if err == nil {
		err = c.db.QueryRowContext(q.r.Context(), `SELECT id, le, canal, type, texte FROM envois WHERE id = ?`, id).
			Scan(&e.ID, &le, &e.Canal, &e.Type, &e.Texte)
	}
	if err != nil {
		if q.r.Header.Get("X-Requested-With") == "mirador" {
			http.NotFound(q.w, q.r)
			return
		}
		c.rendreCode(q, http.StatusNotFound, "introuvable", "Envoi introuvable", "alertes", nil)
		return
	}
	e.Le = time.UnixMilli(le)
	if q.r.Header.Get("X-Requested-With") == "mirador" {
		q.w.Header().Set("Cache-Control", "no-store")
		c.gab(q.l).executer(q.w, http.StatusOK, "envoi-fragment", Page{Admin: q.admin(), D: e})
		return
	}
	c.rendre(q, "envoi-page", "Envoi n° "+strconv.FormatInt(e.ID, 10), "alertes", e) // traduit par rendre (modèle « Envoi n° %d »)
}
