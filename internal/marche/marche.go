// SPDX-License-Identifier: GPL-3.0-or-later

// Package marche : savoir quand et pourquoi Mirador s'est arrêté (SPEC
// § 553). Docker relance le serveur en une seconde : sans trace, un plantage
// passe inaperçu.
//
// Un petit fichier (marche.json) dit si le serveur tourne. Sa date de
// modification est avancée chaque minute (l'heure seulement, rien n'est
// réécrit). Au démarrage suivant :
//   - « arrêté proprement » : mise à jour, docker stop… ;
//   - sinon, l'arrêt était imprévu ; l'heure est celle du fichier.
//
// La cause vient d'un second fichier (plantage.txt) où Go écrit lui-même sa
// trace avant de s'arrêter, même pour les erreurs qui ne se rattrapent pas.
//
// L'agent et le collecteur s'en servent aussi (SPEC § 557), par OuvrirAgent :
// ils n'avancent pas l'heure chaque minute (rien n'est écrit entre deux
// démarrages), et l'heure d'un arrêt sans trace est celle du retour.
package marche

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"time"
)

const (
	nomEtat      = "marche.json"
	nomPlantage  = "plantage.txt"         // écrit par Go si le serveur plante
	nomPrecedent = "plantage-dernier.txt" // celui d'avant, gardé pour le lire
	arretsMax    = 30
	tailleEtat   = 256 << 10
	taillePiste  = 64 << 10 // début de la trace, assez pour la cause
)

// Causes d'un arrêt.
const (
	Demande = "demande" // arrêt propre
	Maj     = "maj"     // arrêt propre, version différente ensuite
	Erreur  = "erreur"  // plantage, avec la trace de Go
	Machine = "machine" // la machine a redémarré sans prévenir
	Inconnu = "inconnu" // arrêté net : mémoire, docker kill…
)

// Arret : le serveur s'est arrêté, puis est revenu.
type Arret struct {
	Le      int64  `json:"le"`     // dernière marche connue (à une minute près si imprévu)
	Repris  int64  `json:"repris"` // démarrage suivant
	Cause   string `json:"cause"`
	Detail  string `json:"detail,omitempty"` // « panic: runtime error: … (server/cve.lire) »
	Version string `json:"version,omitempty"`
}

// Imprevu : personne n'a demandé cet arrêt.
func (a Arret) Imprevu() bool { return a.Cause != Demande && a.Cause != Maj }

// Duree : temps sans Mirador.
func (a Arret) Duree() time.Duration { return time.Duration(max(0, a.Repris-a.Le)) * time.Second }

type etat struct {
	Demarre  int64   `json:"demarre"`
	Arrete   int64   `json:"arrete,omitempty"` // arrêt propre
	Version  string  `json:"version"`
	Machine  string  `json:"machine,omitempty"` // démarrage de la machine (boot_id)
	Prevenu  int64   `json:"prevenu,omitempty"` // dernier message envoyé
	Arrets   []Arret `json:"arrets,omitempty"`  // le plus récent en dernier
	Silences int     `json:"silences,omitempty"`
}

// Suivi : la marche en cours.
type Suivi struct {
	dossier string
	mu      sync.Mutex
	e       etat
}

// fichierBoot : change à chaque démarrage de la machine, le même dans un
// conteneur.
var fichierBoot = "/proc/sys/kernel/random/boot_id"

func demarrageMachine() string {
	b, err := os.ReadFile(fichierBoot)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// NoterPlantages : Go écrit la trace d'un plantage dans le dossier, en plus
// du journal. À appeler avant tout le reste. Une trace déjà présente est
// mise de côté pour Ouvrir.
func NoterPlantages(dossier string) error {
	f := filepath.Join(dossier, nomPlantage)
	if i, err := os.Stat(f); err == nil && i.Size() > 0 {
		if err := os.Rename(f, filepath.Join(dossier, nomPrecedent)); err != nil {
			return err
		}
	}
	h, err := os.OpenFile(f, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600) // #nosec G304 -- dossier des données
	if err != nil {
		return err
	}
	return errors.Join(debug.SetCrashOutput(h, debug.CrashOptions{}), h.Close()) // Go garde sa propre copie du descripteur
}

// DerniereHeure : dernière heure où le programme marchait (zéro : inconnue).
// À lire avant Ouvrir.
func DerniereHeure(dossier string) time.Time {
	f := filepath.Join(dossier, nomEtat)
	i, err := os.Stat(f)
	if err != nil || i.Size() > tailleEtat {
		return time.Time{}
	}
	b, err := os.ReadFile(f) // #nosec G304 -- dossier des données
	var e etat
	if err != nil || json.Unmarshal(b, &e) != nil || e.Demarre <= 0 {
		return time.Time{}
	}
	if e.Arrete > 0 {
		return time.Unix(e.Arrete, 0)
	}
	return i.ModTime()
}

// Ouvrir note le démarrage. arret : l'arrêt qui vient de finir (nil au tout
// premier démarrage, ou après une restauration sans ce fichier).
func Ouvrir(dossier, version string, t time.Time) (*Suivi, *Arret, error) {
	return ouvrir(dossier, version, t, true)
}

// OuvrirAgent : comme Ouvrir, pour un programme qui n'appelle pas Vivant.
func OuvrirAgent(dossier, version string, t time.Time) (*Suivi, *Arret, error) {
	return ouvrir(dossier, version, t, false)
}

func ouvrir(dossier, version string, t time.Time, vivant bool) (*Suivi, *Arret, error) {
	s := &Suivi{dossier: dossier}
	f := filepath.Join(dossier, nomEtat)
	var avant etat
	connu, vu := false, time.Time{}
	if i, err := os.Stat(f); err == nil && i.Size() <= tailleEtat {
		if b, err := os.ReadFile(f); err == nil && json.Unmarshal(b, &avant) == nil && avant.Demarre > 0 { // #nosec G304 -- dossier des données
			connu, vu = true, i.ModTime()
		}
	}
	s.e = etat{Demarre: t.Unix(), Version: version, Machine: demarrageMachine(), Prevenu: avant.Prevenu, Arrets: avant.Arrets, Silences: avant.Silences}
	var arret *Arret
	if connu {
		a := Arret{Le: avant.Arrete, Repris: t.Unix(), Cause: Demande, Version: avant.Version}
		switch {
		case avant.Arrete > 0 && avant.Version != version:
			a.Cause = Maj
		case avant.Arrete == 0:
			// L'heure du fichier peut être fausse (restauration, horloge) :
			// jamais avant le démarrage, ni dans le futur.
			var trace time.Time
			a.Cause, a.Detail, trace = cause(dossier, avant, s.e.Machine)
			switch {
			case !trace.IsZero():
				vu = trace // l'heure exacte du plantage
			case !vivant:
				vu = t
			}
			a.Le = min(max(vu.Unix(), avant.Demarre), t.Unix())
		}
		arret = &a
		s.e.Arrets = append(s.e.Arrets, a)
		if n := len(s.e.Arrets) - arretsMax; n > 0 {
			s.e.Arrets = append([]Arret(nil), s.e.Arrets[n:]...)
		}
	}
	return s, arret, s.ecrire()
}

// cause d'un arrêt imprévu, et l'heure de sa trace s'il y en a une.
func cause(dossier string, avant etat, machine string) (string, string, time.Time) {
	f := filepath.Join(dossier, nomPrecedent)
	if i, err := os.Stat(f); err == nil && i.ModTime().Unix() >= avant.Demarre {
		if h, err := os.Open(f); err == nil { // #nosec G304 -- dossier des données
			defer func() { _ = h.Close() }()
			if d := premiereErreur(io.LimitReader(h, taillePiste)); d != "" {
				return Erreur, d, i.ModTime()
			}
		}
	}
	if avant.Machine != "" && machine != "" && avant.Machine != machine {
		return Machine, "", time.Time{}
	}
	return Inconnu, "", time.Time{}
}

// premiereErreur : la ligne « panic: … » de la trace et la première fonction
// de Mirador qui s'y trouve. Pour une erreur qui ne se rattrape pas, Go
// n'écrit ici que la trace (« goroutine 12 [running]: »), pas son texte.
//
// Le texte d'un panic qui n'est pas une erreur de Go n'est pas repris : il
// pourrait contenir une donnée lue. Il reste dans la trace, sur le serveur.
func premiereErreur(r io.Reader) string {
	l := bufio.NewScanner(r)
	l.Buffer(make([]byte, 4096), taillePiste)
	erreur := ""
	for l.Scan() {
		x := bytes.TrimSpace(l.Bytes())
		switch {
		case erreur == "" && bytes.HasPrefix(x, []byte("panic: runtime error: ")):
			erreur = borner(string(x), 160)
		case erreur == "" && bytes.HasPrefix(x, []byte("panic: ")):
			erreur = "panic"
		case erreur == "" && bytes.HasPrefix(x, []byte("goroutine ")):
			erreur = "fatal error"
		case erreur != "" && bytes.HasPrefix(x, []byte("mirador-stack/")):
			if i := bytes.LastIndexByte(x, '('); i > 0 {
				x = x[:i] // sans les valeurs
			}
			return erreur + " (" + borner(strings.TrimPrefix(string(x), "mirador-stack/internal/"), 120) + ")"
		}
	}
	return erreur
}

func borner(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

func (s *Suivi) ecrire() error {
	b, err := json.Marshal(s.e)
	if err != nil {
		return err
	}
	f := filepath.Join(s.dossier, nomEtat)
	if err := os.WriteFile(f+".tmp", b, 0o600); err != nil {
		return err
	}
	return os.Rename(f+".tmp", f)
}

// Vivant : toujours en marche à l'heure t (chaque minute).
func (s *Suivi) Vivant(t time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.e.Arrete > 0 {
		return nil
	}
	return os.Chtimes(filepath.Join(s.dossier, nomEtat), t, t)
}

// Arreter : arrêt demandé.
func (s *Suivi) Arreter(t time.Time) error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.e.Arrete = t.Unix()
	return s.ecrire()
}

// silenceMessage : un serveur qui plante en boucle n'envoie qu'un message
// par heure, avec le nombre d'arrêts passés sous silence.
const silenceMessage = time.Hour

// Annoncer : faut-il prévenir de cet arrêt imprévu ? tus : arrêts imprévus
// passés sous silence depuis le dernier message.
func (s *Suivi) Annoncer(t time.Time) (oui bool, tus int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if d := t.Sub(time.Unix(s.e.Prevenu, 0)); s.e.Prevenu > 0 && d >= 0 && d < silenceMessage {
		s.e.Silences++
		_ = s.ecrire()
		return false, s.e.Silences
	}
	tus = s.e.Silences
	s.e.Prevenu, s.e.Silences = t.Unix(), 0
	_ = s.ecrire()
	return true, tus
}

// Arrets : le plus récent d'abord.
func (s *Suivi) Arrets() []Arret {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Arret, 0, len(s.e.Arrets))
	for i := len(s.e.Arrets) - 1; i >= 0; i-- {
		out = append(out, s.e.Arrets[i])
	}
	return out
}

// Pauses d'un programme qui plante en boucle (SPEC § 558) : systemd ne le
// relance plus après 5 démarrages en 5 minutes. Au 3e arrêt imprévu en
// 5 minutes, il attend donc 5 minutes de lui-même avant de reprendre.
const (
	fenetrePause = 5 * time.Minute
	arretsPause  = 3
	DureePause   = 5 * time.Minute
)

// Pause : attente avant de reprendre (0 : aucune). Une panne de la machine ne
// compte pas : le programme n'y est pour rien.
func (s *Suivi) Pause(t time.Time) time.Duration {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, a := range s.e.Arrets {
		if d := t.Sub(time.Unix(a.Repris, 0)); a.Imprevu() && a.Cause != Machine && d >= 0 && d < fenetrePause {
			n++
		}
	}
	if n < arretsPause {
		return 0
	}
	return DureePause
}
