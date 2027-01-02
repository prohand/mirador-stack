// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"mirador-stack/internal/server/crowdsec"
)

// Recherche écrite, recherches gardées et alertes effacées (SPEC § 505).

func (c *Console) nomsCrowdsec() map[int64]string {
	m := map[int64]string{}
	for _, e := range c.opt.Crowdsec.Etats() {
		m[e.ID] = e.Titre()
	}
	return m
}

// codesPays : « allemagne », « germany » ou un morceau du nom.
func codesPays(nom string) (l []string) {
	nom = strings.ToLower(nom)
	for _, noms := range []map[string]string{nomsPays, nomsPaysEN} {
		for code, x := range noms {
			if strings.Contains(strings.ToLower(x), nom) && !slices.Contains(l, code) {
				l = append(l, code)
			}
		}
	}
	return l
}

// chercherCrowdsec : comprend « q ». Une recherche fausse est dite, et ne montre
// rien plutôt que tout.
func (c *Console) chercherCrowdsec(q *req, d *donneesCrowdsec, lieu crowdsec.Lieu) {
	d.Texte = strings.TrimSpace(q.r.URL.Query().Get("q"))
	var err error
	if d.F.Requete, err = crowdsec.LireRequete(d.Texte, crowdsec.Contexte{Lieu: lieu, Fuseau: fuseau.Load(), Serveurs: c.nomsCrowdsec(), Pays: codesPays}); err != nil {
		d.ErrTexte = err.Error()
	}
	d.Requete = requeteCS(q.r.URL.Query()).Encode()
	if d.Recherches, err = c.recherchesCrowdsec(q.r.Context(), q.u.ID); err != nil {
		c.journal.Error("recherches de la page CrowdSec", "erreur", err)
	}
}

// parametresCS : gardés dans une recherche enregistrée.
var parametresCS = []string{"vue", "q", "periode", "bannies", "simulees", "ranger", "ip", "scenario", "machine", "pays", "reseau", "cible", "revenues", "origine", "fin", "serveur"}

func requeteCS(v url.Values) url.Values {
	w := url.Values{}
	for _, k := range parametresCS {
		if x := v.Get(k); x != "" {
			w.Set(k, x)
		}
	}
	return w
}

func (c *Console) recherchesCrowdsec(ctx context.Context, utilisateur int64) (l []raccourciLogs, err error) {
	rows, err := c.db.QueryContext(ctx, `SELECT id, nom, requete FROM recherches_crowdsec WHERE utilisateur_id = ? ORDER BY nom`, utilisateur)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		r := raccourciLogs{Perso: true}
		if err := rows.Scan(&r.ID, &r.Nom, &r.Lien); err != nil {
			return nil, err
		}
		r.Lien = cheminCrowdsec + "?" + r.Lien
		l = append(l, r)
	}
	return l, rows.Err()
}

// rechercheCrowdsec : garder ou supprimer une recherche. Préférence
// personnelle, comme pour les logs : ni code 2FA, ni audit.
func (c *Console) rechercheCrowdsec(q *req, f champs) (vers, fait string, err error) {
	ctx, vers := q.r.Context(), cheminCrowdsec+"?vue=alertes"
	brut, err := url.ParseQuery(f.texte("requete"))
	if err != nil {
		return vers, "", errors.New("recherche illisible")
	}
	v := requeteCS(brut)
	if x := v.Get("vue"); x != "alertes" && x != "bannissements" {
		return vers, "", errors.New("recherche illisible")
	}
	vers = lienCS(v)
	if f.texte("action") == "recherche-supprimer" {
		id, _ := strconv.ParseInt(f.texte("id"), 10, 64)
		res, err := c.db.ExecContext(ctx, `DELETE FROM recherches_crowdsec WHERE id = ? AND utilisateur_id = ?`, id, q.u.ID)
		if err != nil {
			return vers, "", err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return vers, "", errors.New("recherche inconnue")
		}
		return vers, "recherche supprimée", nil
	}
	nom := f.texte("nom")
	if nom == "" || utf8.RuneCountInString(nom) > nomRechercheMax || strings.ContainsAny(nom, "\r\n<>") {
		return vers, "", errors.New("nom de la recherche : 1 à 60 caractères")
	}
	if len(v.Encode()) > 2000 {
		return vers, "", errors.New("recherche trop longue")
	}
	// Même nom : la nouvelle remplace l'ancienne.
	res, err := c.db.ExecContext(ctx, `UPDATE recherches_crowdsec SET requete = ? WHERE utilisateur_id = ? AND nom = ?`, v.Encode(), q.u.ID, nom)
	if err != nil {
		return vers, "", err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		return vers, "recherche modifiée", nil
	}
	var n int
	if err := c.db.QueryRowContext(ctx, `SELECT count(*) FROM recherches_crowdsec WHERE utilisateur_id = ?`, q.u.ID).Scan(&n); err != nil {
		return vers, "", err
	}
	if n >= recherchesMax {
		return vers, "", errors.New("30 recherches enregistrées au plus : en supprimer une")
	}
	_, err = c.db.ExecContext(ctx, `INSERT INTO recherches_crowdsec(utilisateur_id, nom, requete, cree_le) VALUES (?, ?, ?, ?)`, q.u.ID, nom, v.Encode(), q.t.Unix())
	return vers, "recherche enregistrée", err
}

// effacerCrowdsec : alertes cochées, dans CrowdSec et dans mirador.
func (c *Console) effacerCrowdsec(q *req) (n int, err error) {
	var ids []int64
	for _, x := range q.r.PostForm["alerte"] {
		id, err := strconv.ParseInt(x, 10, 64)
		if err != nil || id <= 0 {
			return 0, errors.New("alerte inconnue")
		}
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return 0, errors.New("rien de coché")
	}
	if len(ids) > maxEffacer {
		return 0, errors.New("cent alertes au plus à la fois")
	}
	if err := c.verifierCode(q); err != nil {
		return 0, err
	}
	ctx, fin := context.WithTimeout(q.r.Context(), 45*time.Second)
	defer fin()
	// L'audit garde de quoi il s'agissait : l'alerte, elle, n'existera plus.
	var quoi []string
	for _, id := range ids {
		if a, err := c.opt.Crowdsec.Une(ctx, id); err == nil && a != nil {
			quoi = append(quoi, a.Valeur+" "+a.Scenario+" "+time.Unix(a.T, 0).In(fuseau.Load()).Format("2006-01-02 15:04"))
		}
	}
	n, err = c.opt.Crowdsec.Effacer(ctx, ids, q.t)
	if err != nil && n == 0 {
		return 0, err
	}
	apres := "fait"
	if err != nil {
		apres = strconv.Itoa(n) + " / " + strconv.Itoa(len(ids)) + " : " + err.Error()
	}
	return n, errors.Join(err, Auditer(context.WithoutCancel(ctx), c.db, q.qui(), "crowdsec_effacer", ciblesAudit(quoi), "", apres, q.ip.String(), q.t))
}
