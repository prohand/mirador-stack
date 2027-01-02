// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"mirador-stack/internal/server/notif"
)

// Adresses de Mirador lui-même, jamais bloquées (SPEC § 625) : bloquées, les
// machines qui lisent la liste ne le joindraient plus, donc ne liraient plus la
// liste corrigée. Les noms publics (adresse de l'interface et adresse
// d'ingestion) sont cherchés dans le DNS en tâche de fond ; les pages ne
// regardent que la mémoire, elles n'attendent jamais le DNS.
type adressesMirador struct {
	mu        sync.Mutex
	hotes     []string
	lues      time.Time
	connues   map[string][]netip.Addr // par nom, dernière réponse
	vuSur     string                  // nom tapé par un administrateur sur la page de la liste
	essaiRate bool
}

const miradorToutes = 10 * time.Minute // entre deux recherches ; une minute après un échec

// noter : nom sous lequel un administrateur ouvre la page de la liste. Sert
// quand aucune adresse n'est réglée : c'est celui que la page donne aux VPS.
func (a *adressesMirador) noter(hote string) {
	a.mu.Lock()
	a.vuSur = hote
	a.mu.Unlock()
}

// toutes : adresses connues en ce moment (aucune : comme avant la § 625).
func (a *adressesMirador) toutes() (out []netip.Addr) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, l := range a.connues {
		out = append(out, l...)
	}
	return out
}

// BoucleAdressesMirador : un regard par minute, une recherche toutes les 10 min.
func (c *Console) BoucleAdressesMirador(ctx context.Context) {
	tic := time.NewTicker(time.Minute)
	defer tic.Stop()
	for {
		c.tourAdressesMirador(ctx, c.maintenant())
		select {
		case <-ctx.Done():
			return
		case <-tic.C:
		}
	}
}

func (c *Console) tourAdressesMirador(ctx context.Context, t time.Time) {
	if !c.lireBlocage(ctx).Actif && !c.crowdsecActif() {
		return // rien à protéger : pas de question au DNS
	}
	noms := []string{lireInterface(ctx, c.db).Ingestion}
	if r, err := notif.LireReglages(ctx, c.db); err == nil {
		noms = append(noms, r.Lien)
	}
	s := &c.adressesMirador
	s.mu.Lock()
	var hotes []string
	for _, n := range append(noms, s.vuSur) {
		if h := hoteSeul(n); h != "" && !slices.Contains(hotes, h) {
			hotes = append(hotes, h)
		}
	}
	// Une date future (horloge corrigée) ne bloque pas la recherche.
	age := t.Sub(s.lues)
	if slices.Equal(hotes, s.hotes) && age >= 0 && age < miradorToutes && !s.essaiRate {
		s.mu.Unlock()
		return
	}
	s.hotes, s.lues = hotes, t
	avant := s.connues
	s.mu.Unlock()

	apres, rate := map[string][]netip.Addr{}, false
	for _, h := range hotes {
		l, err := adressesDeHote(ctx, h)
		if err != nil || len(l) == 0 {
			rate = true
			l = avant[h] // la dernière réponse vaut mieux que rien
		}
		apres[h] = l
	}
	s.mu.Lock()
	change := len(avant) != len(apres)
	for h, l := range apres {
		change = change || !slices.Equal(l, avant[h])
	}
	s.connues, s.essaiRate = apres, rate
	s.mu.Unlock()
	if change {
		c.blocage.oublier() // liste recalculée à la prochaine lecture
	}
}

// hoteSeul : « https://mirador.exemple.fr:443/x » → « mirador.exemple.fr ».
func hoteSeul(adresse string) string {
	if _, suite, ok := strings.Cut(adresse, "://"); ok {
		adresse = suite
	}
	adresse, _, _ = strings.Cut(adresse, "/")
	return strings.ToLower(sansPort(adresse))
}
