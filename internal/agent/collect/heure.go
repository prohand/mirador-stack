// SPDX-License-Identifier: GPL-3.0-or-later

package collect

import (
	"sync"
	"time"

	"mirador-stack/internal/agent/metrics"
	"mirador-stack/internal/gardien"
)

// Heure : la machine reçoit-elle encore l'heure exacte, et de qui ?
// (SPEC § 410 et 426)
//
//	mirador_heure_synchronisee              1 oui, 0 non
//	mirador_heure_source_info{service, serveur}  1
//
// Linux : la réponse vient de systemd-timedated (« System clock
// synchronized » de timedatectl), quel que soit le service. Le noyau passe à
// « non » environ 9 h après la dernière mise à l'heure : l'horloge n'a alors
// dérivé que d'une seconde ou deux. Windows : service de temps (heure_windows.go).
//
// Demandé à part (la réponse peut mettre du temps), toutes les 15 min
// (Windows : une heure) ; la dernière réponse est renvoyée à chaque passage.
// État pas connu : rien n'est envoyé, donc aucune alerte.
type Heure struct {
	lire       func() (releveHeure, error)
	maintenant func() time.Time
	periode    time.Duration

	mu       sync.Mutex
	enCours  bool
	derniere time.Time // dernière demande
	lu       time.Time // dernière réponse
	r        releveHeure
}

// releveHeure : une réponse.
type releveHeure struct {
	EtatConnu, OK bool
	Service       string // systemd-timesyncd, chrony, ntpd, w32time ; vide : pas reconnu
	Serveur       string // vide : aucun serveur retenu
}

// ajouter les séries d'une réponse.
func (r releveHeure) ajouter(b *metrics.Batch) {
	if r.EtatConnu {
		b.Add("mirador_heure_synchronisee", bool01(r.OK))
	}
	switch {
	case r.Service == "":
	case r.Serveur == "":
		b.Add("mirador_heure_source_info", 1, metrics.L("service", r.Service))
	default:
		b.Add("mirador_heure_source_info", 1, metrics.L("serveur", r.Serveur), metrics.L("service", r.Service))
	}
}

// Nom identifie le collecteur dans les journaux.
func (h *Heure) Nom() string { return "heure" }

// Lent : au rythme lent.
func (h *Heure) Lent() bool { return true }

// Collecter envoie la dernière réponse, et en demande une nouvelle au besoin.
// Une réponse plus vieille que quatre périodes (service en panne) n'est plus envoyée.
func (h *Heure) Collecter(b *metrics.Batch) error {
	t := h.maintenant()
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.enCours && (h.derniere.IsZero() || t.Sub(h.derniere) >= h.periode || t.Before(h.derniere)) {
		h.enCours, h.derniere = true, t
		go h.demander(t)
	}
	if age := t.Sub(h.lu); !h.lu.IsZero() && age >= 0 && age < 4*h.periode {
		h.r.ajouter(b)
	}
	return nil
}

func (h *Heure) demander(t time.Time) {
	defer func() { // même après une erreur imprévue : redemandé au tour suivant
		h.mu.Lock()
		defer h.mu.Unlock()
		h.enCours = false
	}()
	defer gardien.Rattraper("relevé : heure")
	r, err := h.lire()
	h.mu.Lock()
	defer h.mu.Unlock()
	if err == nil { // pas de systemd, pas de D-Bus : silence voulu
		h.r, h.lu = r, t
	}
}
