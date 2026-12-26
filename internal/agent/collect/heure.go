// SPDX-License-Identifier: GPL-3.0-or-later

package collect

import (
	"sync"
	"time"

	"mirador-stack/internal/agent/metrics"
)

// Heure : la machine reçoit-elle encore l'heure exacte ? (SPEC § 410)
//
//	mirador_heure_synchronisee : 1 oui, 0 non
//
// La réponse vient de systemd-timedated (« System clock synchronized » de
// timedatectl), quel que soit le service : chrony, systemd-timesyncd, ntpd…
// Le noyau passe à « non » environ 9 h après la dernière mise à l'heure :
// l'horloge n'a alors dérivé que d'une seconde ou deux.
//
// Demandé toutes les 15 min, à part (timedated peut mettre du temps à
// démarrer) ; la dernière réponse est renvoyée à chaque passage. Sans
// systemd : rien n'est envoyé, donc aucune alerte.
type Heure struct {
	lire       func() (bool, error)
	maintenant func() time.Time

	mu       sync.Mutex
	enCours  bool
	derniere time.Time // dernière demande
	lu       time.Time // dernière réponse
	ok       bool
}

const (
	periodeHeure = 15 * time.Minute
	// ageMaxHeure : réponse plus vieille (timedated en panne) : plus envoyée.
	ageMaxHeure = time.Hour
)

// Nom identifie le collecteur dans les journaux.
func (h *Heure) Nom() string { return "heure" }

// Lent : au rythme lent.
func (h *Heure) Lent() bool { return true }

// Collecter envoie la dernière réponse, et en demande une nouvelle au besoin.
func (h *Heure) Collecter(b *metrics.Batch) error {
	t := h.maintenant()
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.enCours && (h.derniere.IsZero() || t.Sub(h.derniere) >= periodeHeure || t.Before(h.derniere)) {
		h.enCours, h.derniere = true, t
		go h.demander(t)
	}
	if age := t.Sub(h.lu); !h.lu.IsZero() && age >= 0 && age < ageMaxHeure {
		b.Add("mirador_heure_synchronisee", bool01(h.ok))
	}
	return nil
}

func (h *Heure) demander(t time.Time) {
	ok, err := h.lire()
	h.mu.Lock()
	defer h.mu.Unlock()
	h.enCours = false
	if err == nil { // pas de systemd, pas de D-Bus : silence voulu
		h.ok, h.lu = ok, t
	}
}
