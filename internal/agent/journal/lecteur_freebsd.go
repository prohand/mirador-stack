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

func (l *Lecteur) passage(depuisFin bool, debut time.Time, traiter func(*Entree)) error {
	f, err := os.Open(l.suivi.chemin)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	var inode uint64
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		inode = st.Ino
	}
	lignes, err := l.suivi.lire(f, inode, info.Size(), depuisFin)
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
	l.curseurEcrit, l.ecritLe = c, time.Now()
	l.mu.Unlock()
	tmp := l.opt.FichierCurseur + ".tmp"
	if err := os.WriteFile(tmp, []byte(c+"\n"), 0o600); err != nil {
		l.opt.Journal.Warn("position du syslog non enregistrée", "erreur", err)
		return
	}
	if err := os.Rename(tmp, l.opt.FichierCurseur); err != nil {
		l.opt.Journal.Warn("position du syslog non enregistrée", "erreur", err)
	}
}
