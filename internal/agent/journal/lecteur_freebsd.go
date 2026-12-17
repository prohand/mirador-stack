// SPDX-License-Identifier: GPL-3.0-or-later

package journal

// Logs de FreeBSD (SPEC § 175) : /var/log/messages, suivi toutes les 2 s
// (voir fichier.go). Lisible par tout compte avec les droits par défaut
// (0644, newsyslog.conf) : l'agent n'a pas besoin de root.

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// FichierSyslog : fichier lu sous FreeBSD.
const FichierSyslog = "/var/log/messages"

// Lecteur suit le fichier de syslog et transmet les entrées à une fonction.
type Lecteur struct {
	opt   Options
	suivi suiviFichier

	mu           sync.Mutex
	curseur      string
	curseurEcrit string
	ecritLe      time.Time

	// Compteurs pour les métriques internes (mêmes noms que sous Linux).
	Lignes     atomic.Uint64
	Illisibles atomic.Uint64
	Relances   atomic.Uint64 // fichier illisible (absent, droits)
	Anciennes  atomic.Uint64
}

// NewLecteur prépare le lecteur et relit la position enregistrée.
func NewLecteur(opt Options) *Lecteur {
	if opt.Commande == "" {
		opt.Commande = FichierSyslog // tests : autre fichier
	}
	if opt.AgeMax == 0 {
		opt.AgeMax = 12 * time.Hour
	}
	if opt.Journal == nil {
		opt.Journal = slog.Default()
	}
	l := &Lecteur{opt: opt, suivi: suiviFichier{chemin: opt.Commande}}
	if brut, err := os.ReadFile(opt.FichierCurseur); err == nil { // #nosec G304 -- chemin de la configuration
		if c := string(bytes.TrimSpace(brut)); l.suivi.reprendre(c) {
			l.curseur, l.curseurEcrit = c, c
		}
	}
	return l
}

// Tourner lit le fichier toutes les 2 s jusqu'à l'arrêt du contexte.
func (l *Lecteur) Tourner(ctx context.Context, traiter func(*Entree)) {
	depuisFin := l.curseur == ""
	debut := time.Now()
	defer l.suivi.fermer()
	signale := false
	for ctx.Err() == nil {
		if err := l.passage(depuisFin, debut, traiter); err != nil {
			l.Relances.Add(1)
			if !signale {
				l.opt.Journal.Warn("fichier de syslog illisible", "fichier", l.suivi.chemin, "erreur", err)
				signale = true
			}
		} else {
			depuisFin, signale = false, false
		}
		l.EnregistrerCurseur(false)
		select {
		case <-ctx.Done():
		case <-time.After(2 * time.Second):
		}
	}
	l.EnregistrerCurseur(true)
}

// inodeFichier : numéro d'inode d'un fichier ouvert (0 si inconnu).
func inodeFichier(info os.FileInfo) uint64 {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return st.Ino
	}
	return 0
}

func (l *Lecteur) passage(depuisFin bool, debut time.Time, traiter func(*Entree)) error {
	// Fichier gardé ouvert d'un passage à l'autre : à la rotation, la fin
	// de l'ancien est lue avant le nouveau (revue du 16/12, voir passer).
	lignes, err := l.suivi.passer(inodeFichier, depuisFin)
	if err != nil {
		return err
	}
	maintenant := time.Now()
	var e Entree
	for _, ligne := range lignes {
		if !analyserSyslog(ligne, maintenant, &e) {
			l.Illisibles.Add(1)
			continue
		}
		// Reprise après un long arrêt : pas plus de AgeMax en arrière.
		if e.Temps.Before(debut.Add(-l.opt.AgeMax)) {
			l.Anciennes.Add(1)
			continue
		}
		l.Lignes.Add(1)
		traiter(&e)
	}
	l.mu.Lock()
	l.curseur = l.suivi.curseur()
	l.mu.Unlock()
	return nil
}

// periodeCurseur : la position est écrite sur disque au plus toutes les 5 min.
const periodeCurseur = 5 * time.Minute

// EnregistrerCurseur écrit la position si elle a changé et si 5 minutes sont
// passées (ou toujours, avec force, à l'arrêt). Écriture atomique.
func (l *Lecteur) EnregistrerCurseur(force bool) {
	l.mu.Lock()
	c := l.curseur
	if c == "" || c == l.curseurEcrit || (!force && time.Since(l.ecritLe) < periodeCurseur) {
		l.mu.Unlock()
		return
	}
	// Prochain essai dans 5 min (ou à l'arrêt) même si celui-ci échoue.
	l.ecritLe = time.Now()
	l.mu.Unlock()
	if err := ecrireCurseur(l.opt.FichierCurseur, c); err != nil {
		l.opt.Journal.Warn("position du syslog non enregistrée", "erreur", err)
		return
	}
	// Revue du 16/12, SPEC § 230.3 : retenue comme écrite seulement après
	// le renommage réussi (voir ecrireCurseur).
	l.mu.Lock()
	l.curseurEcrit = c
	l.mu.Unlock()
}
