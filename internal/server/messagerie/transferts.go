// SPDX-License-Identifier: GPL-3.0-or-later

package messagerie

import (
	"context"
	"strings"
	"time"
)

// Transferts vers l'extérieur (SPEC § 479) : une règle de tri qui envoie les
// mails d'une boîte à une adresse d'un autre domaine. Un pirate en ajoute
// souvent une. Lus dans les journaux de Dovecot (mailcow).

const (
	apprendreTransferts = 7 * 86400 // s : ceux d'avant ne sont pas nouveaux
	joursTransfert      = 400       // une boîte calme n'est pas « nouvelle » chaque mois
	maxTransferts       = 5000
)

// transfert : retient une ligne « forwarded to » vers un autre domaine.
func (l *lot) transfert(x ligneLog) {
	if l.err != nil || len(l.domaines) == 0 { // vos domaines pas encore connus
		return
	}
	m := reDovecot.FindStringSubmatch(x.Message)
	if m == nil {
		return
	}
	y := suitesDovecot[0].re.FindStringSubmatch(m[3])
	if y == nil {
		return
	}
	compte, vers := strings.ToLower(nettoyer(m[1], 254)), strings.ToLower(nettoyer(y[1], 254))
	if _, nous := l.domaines[domaine(vers)]; nous || !strings.Contains(vers, "@") {
		return
	}
	// « transferts » : première lecture de ce serveur avec cette fonction.
	_, l.err = l.tx.ExecContext(l.ctx, `INSERT INTO transferts(compte, vers, premier, dernier, n, nouveau) VALUES (?1, ?2, ?3, ?3, 1,
			?3 > ?4 + coalesce((SELECT CAST(valeur AS INTEGER) FROM lecture WHERE cle = 'transferts'), ?3))
		ON CONFLICT(compte, vers) DO UPDATE SET n = n + 1, premier = min(premier, excluded.premier), dernier = max(dernier, excluded.dernier)`,
		compte, vers, int64(x.T), apprendreTransferts)
}

// Transfert d'une boîte vers l'extérieur.
type Transfert struct {
	Compte, Vers     string
	Premier, Dernier int64
	N                int
	Nouveau          bool
}

// Transferts vus depuis debut, les plus récemment apparus d'abord. nouveaux :
// seulement ceux apparus depuis debut, après l'apprentissage.
func (s *Suivi) Transferts(ctx context.Context, debut time.Time, nouveaux bool) ([]Transfert, error) {
	return s.lireTransferts(ctx, `CASE WHEN ? THEN nouveau AND premier >= ? ELSE dernier >= ? END`, nouveaux, debut.Unix(), debut.Unix())
}

// TransfertsDe : ceux d'une boîte, en minuscules.
func (s *Suivi) TransfertsDe(ctx context.Context, compte string, debut time.Time) ([]Transfert, error) {
	return s.lireTransferts(ctx, `compte = ? AND dernier >= ?`, compte, debut.Unix())
}

func (s *Suivi) lireTransferts(ctx context.Context, ou string, args ...any) (l []Transfert, err error) {
	err = s.lignes(ctx, func(scan func(...any) error) error {
		var x Transfert
		if err := scan(&x.Compte, &x.Vers, &x.Premier, &x.Dernier, &x.N, &x.Nouveau); err != nil {
			return err
		}
		l = append(l, x)
		return nil
	}, `SELECT compte, vers, premier, dernier, n, nouveau FROM transferts
		WHERE `+ou+` ORDER BY premier DESC, compte LIMIT 100`, args...)
	return l, err
}
