// SPDX-License-Identifier: GPL-3.0-or-later

package webtrafic

import (
	"sync"
	"sync/atomic"
	"time"

	"mirador-stack/internal/protocole"
)

// Erreurs 5xx gardées 24 h (SPEC § 219.17) : seulement quand le serveur l'a
// demandé (réglage coupé par défaut) et que le détail n'est pas coupé.
// Entre deux envois (un battement), 200 lignes au plus : les premières de
// la série (le début d'une panne est le plus utile), les autres sont
// seulement comptées. Mêmes protections que le direct : chemin sans
// paramètres, identifiants remplacés, masquage des logs, adresse selon le
// réglage « Adresses des clients ».
type erreurs5xx struct {
	actif   atomic.Bool
	mu      sync.Mutex
	lignes  []protocole.DirectLigne
	perdues int
}

// ajouter : une réponse 5xx (appelé seulement si actif).
func (e *erreurs5xx) ajouter(r *Requete, o *Options, t time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.lignes) >= protocole.ErreursWebLignes {
		e.perdues++
		return
	}
	e.lignes = append(e.lignes, protocole.DirectLigne{T: t.UnixMilli(), Site: siteDe(r), Methode: methodeDirect(r.Methode),
		Chemin: cheminDirect(r.Chemin, o.Masquer), Code: r.Code, Duree: r.Duree, Octets: r.Envoye,
		Client: adresseClient(r.IP, o.Adresses), Logiciel: familleLogiciel(r.Logiciel), Origine: r.Origine, DureeApp: r.DureeApp})
}

// GarderErreurs : réponse du serveur (« garder les 5xx » ou non). Coupé :
// ce qui attendait est oublié.
func (l *Lecteur) GarderErreurs(oui bool) {
	oui = oui && !l.opt.SansDetail
	l.err.actif.Store(oui)
	if !oui {
		l.err.mu.Lock()
		l.err.lignes, l.err.perdues = nil, 0
		l.err.mu.Unlock()
	}
}

// Erreurs5xx : les 5xx à envoyer, retirées de la mémoire (une panne d'envoi
// les perd, comme le direct).
func (l *Lecteur) Erreurs5xx() protocole.TraficWebErreurs {
	l.err.mu.Lock()
	defer l.err.mu.Unlock()
	e := protocole.TraficWebErreurs{Lignes: l.err.lignes, Perdues: l.err.perdues}
	l.err.lignes, l.err.perdues = nil, 0
	return e
}
