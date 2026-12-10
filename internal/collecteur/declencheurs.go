// SPDX-License-Identifier: GPL-3.0-or-later

package collecteur

import (
	"log/slog"
	"sync"
	"time"
)

// EcartDeclenchement : « Vérifier maintenant » d'une même sonde fait une
// fois par minute au plus (SPEC § 181, revue du 10/12) : un serveur
// compromis ne peut plus interroger le LAN en boucle par ce bouton (le
// rythme réglé d'une sonde est de 30 s au moins).
const EcartDeclenchement = time.Minute

// Declencheurs : « Vérifier maintenant » d'une sonde (SPEC § 108). Le
// serveur donne des noms de sondes ; seules celles déjà dans la
// configuration du collecteur ont un canal : un autre nom est ignoré (rien
// d'autre ne peut être lancé à distance).
type Declencheurs struct {
	mu       sync.Mutex
	canaux   map[string]chan struct{}
	derniers map[string]time.Time // dernier essai demandé, par sonde
	Journal  *slog.Logger
	// Maintenant : horloge (tests) ; nil : time.Now.
	Maintenant func() time.Time
}

// Canal : signal de la sonde nom (créé au besoin). Sur un Declencheurs nil
// (essais, ou ancien appel) : nil, c'est-à-dire jamais de signal.
func (d *Declencheurs) Canal(nom string) <-chan struct{} {
	if d == nil {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.canaux == nil {
		d.canaux = map[string]chan struct{}{}
	}
	if d.canaux[nom] == nil {
		d.canaux[nom] = make(chan struct{}, 1)
	}
	return d.canaux[nom]
}

// Declencher : essai tout de suite des sondes connues parmi noms, une
// fois par EcartDeclenchement au plus pour chacune (demande trop
// rapprochée : ignorée). Carte bornée par les sondes connues.
func (d *Declencheurs) Declencher(noms []string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	maintenant := time.Now()
	if d.Maintenant != nil {
		maintenant = d.Maintenant()
	}
	for _, nom := range noms {
		ch := d.canaux[nom]
		if ch == nil {
			continue // sonde inconnue de ce collecteur
		}
		if dernier, ok := d.derniers[nom]; ok && maintenant.Sub(dernier) < EcartDeclenchement && !maintenant.Before(dernier) {
			continue // trop tôt
		}
		if d.derniers == nil {
			d.derniers = map[string]time.Time{}
		}
		d.derniers[nom] = maintenant
		select {
		case ch <- struct{}{}:
			if d.Journal != nil {
				d.Journal.Info("essai de sonde demandé", "sonde", nom)
			}
		default: // déjà demandé, pas encore fait
		}
	}
}
