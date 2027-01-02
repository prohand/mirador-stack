// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"mirador-stack/internal/server/heuresure"
	"mirador-stack/internal/server/logalertes"
)

// Page « Alertes sur les logs » (SPEC § 354) : une recherche de la page Logs,
// un nombre de lignes et une durée.

type alerteLogs struct {
	ID       int64
	Nom      string
	Requete  string
	Filtres  []string // ce que cherche la recherche, en clair
	Seuil    int
	Minutes  int
	Gravite  string
	Actif    bool
	Par      string
	Le       int64
	Atteinte []logalertes.Depassement
}

type donneesAlertesLogs struct {
	Alertes []alerteLogs
	Modif   *alerteLogs // formulaire : nouvelle (ID 0) ou à modifier
	Durees  []int
	Max     int
}

var dureesAlerteLogs = []int{1, 5, 10, 15, 30, 60}

// requeteAlerte : la recherche sans ce qui ne filtre rien (période, tri…).
// Une recherche vide ferait une alerte sur toutes les lignes : refusée.
func requeteAlerte(brut string) (string, filtresLogs, error) {
	s, err := nettoyerRequete(brut)
	if err != nil {
		return "", filtresLogs{}, err
	}
	v, _ := url.ParseQuery(s)
	for _, k := range []string{"periode", "replier", "limite", "vue", "tri"} {
		v.Del(k)
	}
	f, err := lireFiltresLogs(v, heuresure.Maintenant())
	if err == nil && len(f.Champs) == 0 && f.Mots == "" && f.Contient == "" {
		err = errors.New("recherche vide : choisir d'abord une machine, un niveau ou un mot dans la page Logs")
	}
	return v.Encode(), f, err
}

// requeteNouvelleAlerte : pour une alerte créée ou changée, refuse aussi un
// texte sans aucun mot (« --- », « !!! ») : la recherche l'ignore, et l'alerte
// portait sur toutes les lignes (revue du 02/01). Une alerte déjà enregistrée
// ainsi continue (requeteAlerte).
func requeteNouvelleAlerte(brut string) (string, filtresLogs, error) {
	s, f, err := requeteAlerte(brut)
	if err == nil && f.Mots != "" && len(motsDe(f.Mots)) == 0 {
		err = errors.New("texte cherché : au moins un mot, ou des signes entre guillemets")
	}
	return s, f, err
}

// enClair : les filtres d'une recherche, pour l'affichage.
func (f filtresLogs) enClair() (out []string) {
	if f.Recherche != "" {
		out = append(out, f.Recherche)
	}
	for _, ch := range champsLogs {
		if x := f.Champs[ch.Nom]; x != "" {
			if len(f.Variantes[ch.Nom]) > 0 && ch.Nom == "level" {
				x += "+"
			}
			out = append(out, ch.Nom+"="+x)
		}
		for _, x := range f.Exclus[ch.Nom] {
			out = append(out, ch.Nom+"≠"+x)
		}
	}
	for _, x := range f.Sans {
		out = append(out, "−"+x.Texte)
	}
	return out
}

func (c *Console) listerAlertesLogs(ctx context.Context) ([]alerteLogs, error) {
	var out []alerteLogs
	err := c.parcourirLignes(ctx, `SELECT id, nom, requete, seuil, minutes, gravite, actif, par, modifie_le FROM alertes_logs ORDER BY nom`, nil,
		func(lire func(...any) error) error {
			var a alerteLogs
			err := lire(&a.ID, &a.Nom, &a.Requete, &a.Seuil, &a.Minutes, &a.Gravite, &a.Actif, &a.Par, &a.Le)
			if _, f, e := requeteAlerte(a.Requete); e == nil {
				a.Filtres = f.enClair()
			}
			a.Par = strings.TrimPrefix(a.Par, "web:")
			out = append(out, a)
			return err
		})
	return out, err
}

// ChargerAlertesLogs donne les alertes actives au suivi des lignes reçues
// (démarrage, puis après chaque changement ; changee : recherche modifiée,
// ses compteurs repartent de zéro).
func (c *Console) ChargerAlertesLogs(ctx context.Context, changee int64) error {
	if c.opt.LogAlertes == nil {
		return nil
	}
	l, err := c.listerAlertesLogs(ctx)
	if err != nil {
		return err
	}
	var rs []logalertes.Regle
	for _, a := range l {
		if !a.Actif {
			continue
		}
		_, f, err := requeteAlerte(a.Requete)
		if err != nil {
			c.journal.Warn("alerte sur les logs illisible : laissée", "nom", a.Nom, "erreur", err)
			continue
		}
		rs = append(rs, logalertes.Regle{ID: a.ID, Nom: a.Nom, Gravite: a.Gravite, Seuil: a.Seuil, Minutes: a.Minutes, Requete: f.requete(0)})
	}
	c.opt.LogAlertes.Definir(rs, func(id int64) bool { return id != changee })
	return nil
}

func (c *Console) pageAlertesLogs(q *req) {
	ctx, v := q.r.Context(), q.r.URL.Query()
	d := donneesAlertesLogs{Durees: dureesAlerteLogs, Max: logalertes.MaxRegles}
	var err error
	if d.Alertes, err = c.listerAlertesLogs(ctx); err != nil {
		c.journal.Warn("alertes sur les logs", "erreur", err)
	}
	par := map[string][]logalertes.Depassement{}
	for _, x := range c.opt.LogAlertes.Depassements(q.t) {
		par[x.Regle] = append(par[x.Regle], x)
	}
	modifier, _ := strconv.ParseInt(v.Get("modifier"), 10, 64)
	for i := range d.Alertes {
		a := &d.Alertes[i]
		if a.Actif {
			a.Atteinte = par[a.Nom]
		}
		if a.ID == modifier {
			m := *a
			d.Modif = &m
		}
	}
	if brut := v.Get("requete"); brut != "" {
		req, f, err := requeteNouvelleAlerte(brut)
		if d.Modif != nil && req == d.Modif.Requete {
			err = nil // celle déjà enregistrée
		}
		if err != nil {
			c.retour(q, "/logs/alerts", err, "")
			return
		}
		if d.Modif == nil {
			d.Modif = &alerteLogs{Seuil: 10, Minutes: 5, Gravite: "warning"}
		}
		d.Modif.Requete, d.Modif.Filtres = req, f.enClair()
	}
	c.rendre(q, "logs-alertes", "Alertes sur les logs", "logs", d)
}

func (c *Console) postAlertesLogs(q *req) {
	ctx, f := q.r.Context(), champs{q}
	id, _ := strconv.ParseInt(f.texte("id"), 10, 64)
	vers, ok, changee := "/logs/alerts", "", int64(0)
	action := f.texte("action")
	nom, err := func() (string, error) {
		var nom, enPlace string
		if action != "ajouter" {
			if err := c.db.QueryRowContext(ctx, `SELECT nom, requete FROM alertes_logs WHERE id = ?`, id).Scan(&nom, &enPlace); err != nil {
				return "", errors.New("alerte inconnue")
			}
		}
		switch action {
		case "ajouter", "modifier":
			var errs []error
			seuil, minutes, gravite := f.entier("seuil", &errs), f.entier("minutes", &errs), f.texte("gravite")
			nom = f.texte("nom")
			req, _, err := requeteNouvelleAlerte(f.texte("requete"))
			if req != "" && req == enPlace {
				err = nil // recherche pas changée : le reste peut l'être
			}
			vers = "/logs/alerts?" + url.Values{"requete": {req}}.Encode()
			if action == "modifier" {
				vers += "&modifier=" + strconv.FormatInt(id, 10)
			}
			switch {
			case err != nil:
				vers = "/logs/alerts"
				return "", err
			case nom == "" || utf8.RuneCountInString(nom) > nomRechercheMax || strings.ContainsAny(nom, "\r\n<>{}"):
				return "", errors.New("nom de l'alerte : 1 à 60 caractères")
			case len(errs) > 0 || seuil < 1 || seuil > logalertes.MaxSeuil || !slices.Contains(dureesAlerteLogs, minutes):
				return "", errors.New("nombre de lignes : 1 à 1 000 000")
			case !slices.Contains([]string{"critical", "warning", "info"}, gravite):
				return "", errors.New("gravité inconnue")
			}
			var autre, n int64
			if err := c.db.QueryRowContext(ctx, `SELECT count(*), coalesce(max(CASE WHEN nom = ? THEN id END), 0) FROM alertes_logs`, nom).Scan(&n, &autre); err != nil {
				return "", err
			}
			if autre != 0 && autre != id {
				return "", errors.New("ce nom est déjà pris")
			}
			if action == "ajouter" {
				if n >= logalertes.MaxRegles {
					return "", errors.New("30 alertes sur les logs au plus : en supprimer une")
				}
				_, err = c.db.ExecContext(ctx, `INSERT INTO alertes_logs(nom, requete, seuil, minutes, gravite, par, modifie_le) VALUES (?, ?, ?, ?, ?, ?, ?)`,
					nom, req, seuil, minutes, gravite, q.qui(), q.t.Unix())
				ok = "alerte ajoutée : les lignes sont comptées à partir de maintenant"
			} else {
				_, err = c.db.ExecContext(ctx, `UPDATE alertes_logs SET nom = ?, requete = ?, seuil = ?, minutes = ?, gravite = ?, par = ?, modifie_le = ? WHERE id = ?`,
					nom, req, seuil, minutes, gravite, q.qui(), q.t.Unix(), id)
				ok, changee = "alerte modifiée", id
			}
			if err == nil {
				vers = "/logs/alerts"
			}
			return nom, err
		case "basculer":
			_, err := c.db.ExecContext(ctx, `UPDATE alertes_logs SET actif = 1 - actif, par = ?, modifie_le = ? WHERE id = ?`, q.qui(), q.t.Unix(), id)
			ok = "alerte mise en pause ou reprise"
			return nom, err
		case "supprimer":
			_, err := c.db.ExecContext(ctx, `DELETE FROM alertes_logs WHERE id = ?`, id)
			ok = "alerte supprimée"
			return nom, err
		}
		return "", errors.New("action inconnue")
	}()
	if err == nil {
		err = Auditer(ctx, c.db, q.qui(), "alerte_logs_"+action, nom, "", "", q.ip.String(), q.t)
	}
	if err == nil {
		err = c.ChargerAlertesLogs(ctx, changee)
	}
	c.retour(q, vers, err, ok)
}
