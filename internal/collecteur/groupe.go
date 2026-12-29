// SPDX-License-Identifier: GPL-3.0-or-later

package collecteur

import (
	"log/slog"
	"sync"
	"time"

	"mirador-stack/internal/agent/envoi"
	"mirador-stack/internal/agent/metrics"
	"mirador-stack/internal/agent/remotewrite"
)

// Envois groupés (SPEC § 469). Avant, chaque relevé (une sonde, un équipement
// SNMP, un exporteur…) faisait sa propre requête vers mirador : 50 sondes à la
// minute, 50 requêtes. Les relevés de quelques secondes partent maintenant
// ensemble. Un WriteRequest est une liste de séries : deux messages mis bout à
// bout en font un seul, dans l'ordre.
const (
	attenteGroupe = 5 * time.Second
	// tailleGroupe : non compressée ; le serveur accepte 4 Mio.
	tailleGroupe = 512 << 10
	// dureePresse : après « Vérifier maintenant », chaque relevé part seul.
	dureePresse = 30 * time.Second
)

// Groupe réunit les relevés et les met dans la file d'envoi du collecteur.
type Groupe struct {
	file    *envoi.File
	journal *slog.Logger

	mu       sync.Mutex
	enc      remotewrite.Encoder
	brut     []byte // séries en attente, pas encore compressées
	points   int
	envoi    *time.Timer // nil : rien en attente
	presseLe time.Time
}

// NouveauGroupe : file est celle de l'agent intégré au collecteur.
func NouveauGroupe(file *envoi.File, journal *slog.Logger) *Groupe {
	return &Groupe{file: file, journal: journal}
}

// Envoyer ajoute un relevé. Il part dans les 5 s, ou tout de suite s'il dit
// une panne ou un retour : une alerte n'attend pas.
func (g *Groupe) Envoyer(b *metrics.Batch) {
	g.mu.Lock()
	defer g.mu.Unlock()
	avant := len(g.brut)
	g.brut = remotewrite.AppendWriteRequest(g.brut, b)
	if avant > 0 && len(g.brut) > tailleGroupe { // trop gros ensemble
		g.partir(g.brut[:avant], g.points)
		g.brut, g.points = append(g.brut[:0], g.brut[avant:]...), 0
	}
	g.points += b.Len()
	switch {
	case len(g.brut) >= tailleGroupe, enPanne(b), time.Since(g.presseLe) < dureePresse:
		g.vider()
	case g.envoi == nil:
		g.envoi = time.AfterFunc(attenteGroupe, g.Vider)
	}
}

// Presser : quelqu'un attend un résultat (« Vérifier maintenant »).
func (g *Groupe) Presser() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.presseLe = time.Now()
}

// Vider : ce qui attend part maintenant.
func (g *Groupe) Vider() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.vider()
}

// vider : verrou pris.
func (g *Groupe) vider() {
	if g.envoi != nil {
		g.envoi.Stop()
		g.envoi = nil
	}
	if len(g.brut) > 0 {
		g.partir(g.brut, g.points)
	}
	g.brut, g.points = g.brut[:0], 0
	if cap(g.brut) > 2*tailleGroupe { // agrandi par un gros exporteur : rendu
		g.brut = nil
	}
}

func (g *Groupe) partir(brut []byte, points int) {
	if !g.file.Ajouter(g.enc.Comprimer(g.file.Prendre(), brut)) {
		g.journal.Warn("lot d'équipements trop gros pour le tampon, abandonné", "points", points)
	}
}

// enPanne : sonde en échec ou revenue, équipement injoignable.
func enPanne(b *metrics.Batch) bool {
	if b.Urgent {
		return true
	}
	for i := range b.Samples {
		if s := &b.Samples[i]; s.Value == 0 && (s.Name == "up" || s.Name == "mirador_sonde_succes") {
			return true
		}
	}
	return false
}
