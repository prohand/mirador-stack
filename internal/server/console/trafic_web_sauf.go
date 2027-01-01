// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"errors"
	"maps"
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/protocole"
)

// Page « Requêtes HTTP » : les filtres de l'adresse, ce qu'on écarte
// (« tout sauf »), et les recherches enregistrées (SPEC § 602).

// etatRQ : les filtres de la page : ceux des agents, plus la machine et le
// pays (appliqué par le serveur seul, SPEC § 219.17).
type etatRQ struct {
	machine, pays string
	saufPays      string // pays écartés, séparés par des virgules
	vue24h        bool   // vue « Erreurs 5xx (24 h) »
	f             protocole.FiltreDirect
}

// lireEtatRQ : d'après l'adresse, chaque valeur revérifiée.
func lireEtatRQ(v url.Values) etatRQ {
	e := etatRQ{machine: filtreTW(v, "machine"), pays: lirePaysRQ(v), vue24h: v.Get("vue") == "24h", f: protocole.LireFiltreDirect(v)}
	var l []string
	for p := range strings.SplitSeq(strings.ToUpper(protocole.LireSauf(v["sauf_pays"], 2)), ",") {
		if drapeau(p) != "" {
			l = append(l, p)
		}
	}
	e.saufPays = strings.Join(l, ",")
	return e
}

func (e etatRQ) sauf() bool { return e.saufPays != "" || e.f.Sauf != protocole.SaufDirect{} }

// valeurs : les filtres sous forme d'adresse.
func (e etatRQ) valeurs() url.Values {
	v := e.f.Valeurs()
	for _, x := range [][2]string{{"machine", e.machine}, {"pays", e.pays}, {"sauf_pays", e.saufPays}} {
		if x[1] != "" {
			v.Set(x[0], x[1])
		}
	}
	if e.vue24h {
		v.Set("vue", "24h")
	}
	return v
}

func adresseRQ(v url.Values) string {
	if len(v) == 0 {
		return "/web-traffic/requests"
	}
	return "/web-traffic/requests?" + v.Encode()
}

// lien : adresse de la page avec un filtre changé (val "" : retiré).
func (e etatRQ) lien(cle, val string) string {
	v := e.valeurs()
	if cle != "" {
		if val == "" {
			v.Del(cle)
		} else {
			v.Set(cle, val)
		}
	}
	return adresseRQ(v)
}

// changerSauf : la liste « sauf » d'un champ, avec une valeur en plus ou en moins.
func changerSauf(v url.Values, cle, val string, ajouter bool) {
	l := strings.Split(v.Get("sauf_"+cle), ",")
	l = slices.DeleteFunc(l, func(x string) bool { return x == "" || x == val })
	if ajouter {
		l = append(l, val)
	}
	if len(l) == 0 {
		v.Del("sauf_" + cle)
		return
	}
	v.Set("sauf_"+cle, strings.Join(l, ","))
}

// paysVoulu : code du pays d'une ligne ("" : inconnu).
func paysVoulu(code, seul, sauf string) bool {
	if seul != "" && code != seul {
		return false
	}
	return sauf == "" || code == "" || !slices.Contains(strings.Split(sauf, ","), code)
}

// nomsQuiRQ : qui a répondu, tel qu'écrit dans la page.
var nomsQuiRQ = [protocole.NbOrigines]string{"", "application", "proxy seul", "pas de réponse"}

// puces : les filtres actifs, puis ce qu'on écarte.
func (e etatRQ) puces(q *req, logiciels [][2]string) (l []puceRQ) {
	vals := e.valeurs()
	texte := func(cle, val string) string {
		switch cle {
		case "codes":
			if val == "err" {
				return q.T("erreurs (4xx, 5xx)")
			}
		case "lent":
			return val + " ms"
		case "pays":
			return drapeau(val) + " " + val
		case "logiciel":
			for _, x := range logiciels {
				if x[0] == val {
					return x[1]
				}
			}
		case "qui":
			if i := slices.Index(protocole.NomsOrigines[:], val); i > 0 {
				return q.T(nomsQuiRQ[i])
			}
		}
		return val
	}
	noms := [][2]string{{"machine", q.T("machine")}, {"site", q.T("site")}, {"codes", q.T("codes")}, {"methode", q.T("méthode")},
		{"chemin", q.T("chemin")}, {"client", q.T("client")}, {"pays", q.T("Pays")}, {"logiciel", q.T("logiciel")}, {"lent", q.T("plus lent que")}, {"qui", q.T("réponse de")}}
	for _, x := range noms {
		val := vals.Get(x[0])
		if val == "" {
			continue
		}
		p := puceRQ{Nom: x[1], Valeur: texte(x[0], val), Retirer: e.lien(x[0], "")}
		if x[0] != "machine" && x[0] != "lent" && x[0] != "qui" && !strings.Contains(val, ",") && val != "/" {
			v := e.valeurs()
			v.Del(x[0])
			changerSauf(v, x[0], val, true)
			p.Inverser = adresseRQ(v)
		}
		l = append(l, p)
	}
	for _, x := range noms {
		for val := range strings.SplitSeq(vals.Get("sauf_"+x[0]), ",") {
			if val == "" {
				continue
			}
			sans := e.valeurs()
			changerSauf(sans, x[0], val, false)
			p := puceRQ{Nom: x[1], Valeur: texte(x[0], val), Retirer: adresseRQ(sans), Sauf: true}
			sans.Set(x[0], val)
			p.Inverser = adresseRQ(sans)
			l = append(l, p)
		}
	}
	return l
}

// preparerSauf : raccourcis et champs cachés du formulaire. moi : l'adresse
// de qui regarde, telle que les lignes la montrent (masquée selon le réglage ;
// vide : pas d'adresses).
func (r *donneesRequetesTW) preparerSauf(q *req, e etatRQ, moi string) {
	vals := e.valeurs()
	r.Requete = vals.Encode()
	for _, k := range slices.Sorted(maps.Keys(vals)) {
		if k == "qui" || strings.HasPrefix(k, "sauf_") {
			r.Caches = append(r.Caches, [2]string{k, vals.Get(k)})
		}
	}
	proposer := func(nom, cle, val, seul string) {
		if val == "" || seul != "" || slices.Contains(strings.Split(vals.Get("sauf_"+cle), ","), val) {
			return
		}
		v := e.valeurs()
		changerSauf(v, cle, val, true)
		r.Raccourcis = append(r.Raccourcis, lienFlux{Nom: nom, Lien: adresseRQ(v)})
	}
	proposer(q.T("Sans les robots"), "logiciel", protocole.LogicielsRobots, e.f.Logiciel)
	if !r.SansClient {
		proposer(q.T("Sans mon adresse"), "client", moi, e.f.Client)
	}
}

// dureeRQ : « 1,24 s », « 42 ms », « < 1 ms », comme dans le direct.
func dureeRQ(q *req, s float64) string {
	switch {
	case s < 0:
		return "—"
	case s >= 1:
		t := strconv.FormatFloat(s, 'f', 2, 64) + " s"
		if q.l == i18n.FR {
			t = strings.Replace(t, ".", ",", 1)
		}
		return t
	case s > 0 && s < 0.0005:
		return "< 1 ms"
	}
	return strconv.Itoa(int(math.Round(s*1000))) + " ms"
}

// --- Recherches enregistrées ---------------------------------------------------------

func (c *Console) recherchesWeb(ctx context.Context, utilisateur int64) (l []raccourciLogs, err error) {
	rows, err := c.db.QueryContext(ctx, `SELECT id, nom, requete FROM recherches_web WHERE utilisateur_id = ? ORDER BY nom`, utilisateur)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		r := raccourciLogs{Perso: true}
		if err := rows.Scan(&r.ID, &r.Nom, &r.Lien); err != nil {
			return nil, err
		}
		v, _ := url.ParseQuery(r.Lien)
		r.Lien = adresseRQ(v)
		l = append(l, r)
	}
	return l, rows.Err()
}

// postRechercheWeb : garder ou supprimer une recherche. Préférence
// personnelle, comme pour les logs : ni code 2FA, ni audit.
func (c *Console) postRechercheWeb(q *req) {
	f := func(k string) string { return strings.TrimSpace(q.r.PostFormValue(k)) }
	brut, err := url.ParseQuery(f("requete"))
	if err != nil {
		c.retour(q, adresseRQ(nil), errors.New("recherche illisible"), "")
		return
	}
	v := lireEtatRQ(brut).valeurs()
	ok := "recherche enregistrée"
	if f("action") == "supprimer" {
		ok = "recherche supprimée"
		err = c.supprimerRechercheWeb(q, f("id"))
	} else {
		var modifiee bool
		if modifiee, err = c.garderRechercheWeb(q, f("nom"), v.Encode()); modifiee {
			ok = "recherche modifiée"
		}
	}
	c.retour(q, adresseRQ(v), err, ok)
}

func (c *Console) supprimerRechercheWeb(q *req, id string) error {
	n, _ := strconv.ParseInt(id, 10, 64)
	res, err := c.db.ExecContext(q.r.Context(), `DELETE FROM recherches_web WHERE id = ? AND utilisateur_id = ?`, n, q.u.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errors.New("recherche inconnue")
	}
	return nil
}

// garderRechercheWeb : même nom : la nouvelle remplace l'ancienne.
func (c *Console) garderRechercheWeb(q *req, nom, requete string) (modifiee bool, err error) {
	ctx := q.r.Context()
	switch {
	case nom == "" || utf8.RuneCountInString(nom) > nomRechercheMax || strings.ContainsAny(nom, "\r\n<>"):
		return false, errors.New("nom de la recherche : 1 à 60 caractères")
	case requete == "":
		return false, errors.New("aucun filtre à garder")
	case len(requete) > 2000:
		return false, errors.New("recherche trop longue")
	}
	res, err := c.db.ExecContext(ctx, `UPDATE recherches_web SET requete = ? WHERE utilisateur_id = ? AND nom = ?`, requete, q.u.ID, nom)
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		return true, nil
	}
	var n int
	if err := c.db.QueryRowContext(ctx, `SELECT count(*) FROM recherches_web WHERE utilisateur_id = ?`, q.u.ID).Scan(&n); err != nil {
		return false, err
	}
	if n >= recherchesMax {
		return false, errors.New("30 recherches enregistrées au plus : en supprimer une")
	}
	_, err = c.db.ExecContext(ctx, `INSERT INTO recherches_web(utilisateur_id, nom, requete, cree_le) VALUES (?, ?, ?, ?)`, q.u.ID, nom, requete, q.t.Unix())
	return false, err
}
