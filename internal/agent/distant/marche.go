// SPDX-License-Identifier: GPL-3.0-or-later

package distant

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode"

	"mirador-stack/internal/gardien"
	"mirador-stack/internal/marche"
	"mirador-stack/internal/protocole"
	"mirador-stack/internal/version"
)

// Marche : arrêts imprévus et erreurs de l'agent ou du collecteur (SPEC
// § 557 à 559). Au démarrage, elle retrouve pourquoi le programme s'était
// arrêté ; en marche, elle reçoit les erreurs rattrapées par le gardien. Le
// tout part au serveur après un battement.
type Marche struct {
	journal *slog.Logger
	suivi   *marche.Suivi // nil : dossier absent (essai à la main)

	mu      sync.Mutex
	attente []protocole.Incident
	sans    bool // le serveur ne connaît pas ces messages
}

// ageRenvoi : arrêts redits à chaque démarrage (la réponse a pu se perdre) ;
// le serveur ignore ceux qu'il connaît déjà.
const ageRenvoi = 24 * time.Hour

// OuvrirMarche installe le gardien du programme et note son démarrage dans
// dossier (celui du programme, jamais créé ici).
func OuvrirMarche(dossier string, journal *slog.Logger) *Marche {
	m := &Marche{journal: journal}
	g := &gardien.Gardien{Journal: journal, Prevenir: func(i gardien.Incident) {
		m.noter(protocole.Incident{Cause: protocole.IncidentTache, Le: i.Le.Unix(), Tache: i.Tache, Detail: i.Erreur, Version: version.Version})
	}}
	g.Installer()
	if err := marche.NoterPlantages(dossier); err != nil {
		journal.Debug("suivi des arrêts indisponible", "erreur", err)
		return m
	}
	t := time.Now()
	s, arret, err := marche.OuvrirAgent(dossier, version.Version, t)
	if err != nil {
		journal.Debug("suivi des arrêts indisponible", "erreur", err)
	}
	m.suivi = s
	if arret != nil && arret.Imprevu() {
		journal.Warn("le programme s'était arrêté sans qu'on le demande", "cause", arret.Cause, "detail", arret.Detail,
			"le", time.Unix(arret.Le, 0).Format(time.DateTime))
	}
	l := s.Arrets() // le plus récent d'abord
	for i := len(l) - 1; i >= 0; i-- {
		if a := l[i]; a.Imprevu() && t.Sub(time.Unix(a.Repris, 0)) < ageRenvoi {
			m.noter(protocole.Incident{Cause: a.Cause, Le: a.Le, Repris: a.Repris, Detail: a.Detail, Version: a.Version})
		}
	}
	return m
}

func (m *Marche) noter(i protocole.Incident) {
	i.Tache, i.Detail = uneLigne(i.Tache, 120), uneLigne(i.Detail, 300)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.attente = append(m.attente, i); len(m.attente) > protocole.MaxIncidents {
		m.attente = append([]protocole.Incident(nil), m.attente[len(m.attente)-protocole.MaxIncidents:]...)
	}
}

// uneLigne : ce que le serveur accepte (caractères visibles, n au plus).
func uneLigne(s string, n int) string {
	s = strings.Map(func(r rune) rune {
		if r == unicode.ReplacementChar || !unicode.IsPrint(r) {
			return ' '
		}
		return r
	}, s)
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// Arreter : arrêt demandé (mise à jour, configuration, systemctl stop).
func (m *Marche) Arreter() {
	if m == nil || m.suivi == nil {
		return
	}
	if err := m.suivi.Arreter(time.Now()); err != nil {
		m.journal.Debug("suivi des arrêts", "erreur", err)
	}
}

// Patienter (SPEC § 558) : le programme plante en boucle. Il dit pourquoi au
// serveur, puis attend 5 minutes avant de reprendre : sans cette pause,
// systemd ne le relance plus après 5 démarrages en 5 minutes. Pas pendant
// l'essai d'une nouvelle version : là, ce sont ces 5 démarrages qui remettent
// la précédente. Faux : arrêt demandé pendant l'attente.
func (m *Marche) Patienter(ctx context.Context, l *Lien, enEssai bool) bool {
	return m.patienter(ctx, l, enEssai, m.suivi.Pause(time.Now()))
}

func (m *Marche) patienter(ctx context.Context, l *Lien, enEssai bool, pause time.Duration) bool {
	if pause <= 0 || enEssai {
		return true
	}
	m.journal.Error("arrêts répétés : pause avant de reprendre", "attente", pause.String())
	if l != nil {
		l.Marche = m
		l.envoyerMarche(ctx)
	}
	t := time.NewTimer(pause)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// envoyerMarche : après un battement réussi, ce qui n'est pas encore dit.
func (l *Lien) envoyerMarche(ctx context.Context) {
	m := l.Marche
	if m == nil {
		return
	}
	m.mu.Lock()
	liste := append([]protocole.Incident(nil), m.attente...)
	sans := m.sans
	m.mu.Unlock()
	if len(liste) == 0 || sans {
		return
	}
	corps, err := json.Marshal(protocole.Marche{Incidents: liste})
	if err != nil {
		return
	}
	ctx, annuler := context.WithTimeout(ctx, 10*time.Second)
	defer annuler()
	resp, _, err := l.requete(ctx, http.MethodPost, protocole.CheminMarche, corps,
		map[string]string{"Content-Type": "application/json"}, 1<<10)
	if err != nil {
		l.Journal.Debug("arrêts non envoyés", "erreur", err)
		return
	}
	switch resp.StatusCode {
	case http.StatusNoContent:
	case http.StatusNotFound: // serveur d'avant le § 559
		m.mu.Lock()
		m.sans = true
		m.mu.Unlock()
	case http.StatusBadRequest:
		l.Journal.Warn("arrêts refusés par le serveur", "nombre", len(liste))
	default:
		l.Journal.Debug("arrêts non envoyés", "statut", resp.StatusCode)
		return // redits au prochain battement
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	// Retirés par valeur : la liste a pu changer pendant l'envoi.
	partis := map[protocole.Incident]bool{}
	for _, i := range liste {
		partis[i] = true
	}
	reste := m.attente[:0]
	for _, i := range m.attente {
		if !partis[i] {
			reste = append(reste, i)
		}
	}
	m.attente = reste
}
