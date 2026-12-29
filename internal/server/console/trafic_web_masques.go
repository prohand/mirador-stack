// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
)

// « Masquer » une ligne de « À regarder » (Trafic web, SPEC § 542) : un site
// arrêté exprès, ou lent par nature. Réglage à part de ceux des agents, qui
// n'en ont pas besoin ; les alertes ne changent pas.

const (
	cleMasquesTW   = "trafic_web_masques"
	maxMasquesTW   = 500
	dureeMasqueTW  = 14 * unJour // site muet, écart avec la veille : plus vrai après
	tailleMasqueTW = 300         // octets, par nom
)

type masqueTW struct {
	Genre   string `json:"genre"` // muet, ecart, erreurs, lent
	Machine string `json:"machine"`
	Site    string `json:"site"`
	Serveur string `json:"serveur"`
	Le      int64  `json:"le"`
}

func (m masqueTW) memeLigne(x masqueTW) bool {
	return m.Genre == x.Genre && m.Machine == x.Machine && m.Site == x.Site && m.Serveur == x.Serveur
}

// fin : un site muet ou un écart reviennent d'eux-mêmes si ça recommence plus
// tard ; un site lent reste masqué jusqu'à « Remettre ».
func (m masqueTW) fin() int64 {
	if m.Genre == "muet" || m.Genre == "ecart" {
		return m.Le + int64(dureeMasqueTW/time.Second)
	}
	return 0
}

func (m masqueTW) actif(t time.Time) bool { return m.fin() == 0 || m.fin() > t.Unix() }

func masqueDeTW(l []masqueTW, x regarderTW, t time.Time) *masqueTW {
	i := slices.IndexFunc(l, func(m masqueTW) bool {
		return m.memeLigne(masqueTW{Genre: x.Genre, Machine: x.Machine, Site: x.Nom, Serveur: x.Serveur}) && m.actif(t)
	})
	if i < 0 {
		return nil
	}
	return &l[i]
}

func (c *Console) lireMasquesTW(ctx context.Context) (l []masqueTW) {
	if _, err := lireJSONReglage(ctx, c.db, cleMasquesTW, &l); err != nil {
		c.lectureRatee(ctx, "trafic web : lignes masquées", err)
	}
	return l
}

// postMasqueTW : POST /web-traffic/hide.
func (c *Console) postMasqueTW(q *req) {
	f := q.r.PostFormValue
	x := masqueTW{Genre: f("genre"), Machine: f("machine"), Site: f("site"), Serveur: f("serveur"), Le: q.t.Unix()}
	action, ok := f("action"), q.Tf("%s : masqué", x.Site)
	err := func() error {
		if !slices.Contains([]string{"muet", "ecart", "erreurs", "lent"}, x.Genre) || x.Machine == "" ||
			slices.ContainsFunc([]string{x.Machine, x.Site, x.Serveur}, func(s string) bool { return len(s) > tailleMasqueTW }) {
			return errors.New(q.T("formulaire incomplet"))
		}
		return c.dansTx(q.r.Context(), func(tx *sql.Tx) error {
			var s string
			err := tx.QueryRowContext(q.r.Context(), `SELECT valeur FROM reglages WHERE cle = ?`, cleMasquesTW).Scan(&s)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			var l []masqueTW
			if s != "" {
				if err := json.Unmarshal([]byte(s), &l); err != nil {
					return err
				}
			}
			l = slices.DeleteFunc(l, func(m masqueTW) bool { return !m.actif(q.t) || m.memeLigne(x) })
			journal := "remettre_trafic_web"
			if action == "masquer" {
				journal = "masquer_trafic_web"
				l = append(l, x)
				l = l[max(0, len(l)-maxMasquesTW):] // les plus vieux partent
			}
			val, err := json.Marshal(l)
			if err != nil {
				return err
			}
			if err := ecrireReglage(q.r.Context(), tx, cleMasquesTW, string(val), q.qui(), q.t); err != nil {
				return err
			}
			return Auditer(q.r.Context(), tx, q.qui(), journal, x.Machine, "", x.Genre+" "+x.Site, q.ip.String(), q.t)
		})
	}()
	if action != "masquer" {
		ok = q.Tf("%s : de nouveau montré", x.Site)
	}
	vers, _, _ := strings.Cut(retourTW(q), "#")
	c.retour(q, vers+"#a-regarder", err, ok)
}
