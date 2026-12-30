// SPDX-License-Identifier: GPL-3.0-or-later

// Package dockerlogs suit les logs des conteneurs Docker par le proxy de
// socket en lecture seule (SPEC.md § 6.5), comme loki.source.docker d'Alloy.
//
// Fonctionnement :
//   - toutes les 30 s, la liste des conteneurs en marche est relue ;
//   - un flux « logs?follow=1 » est ouvert par conteneur (une goroutine
//     chacun, petit tampon) ;
//   - un flux coupé (redémarrage du conteneur, coupure du proxy) est rouvert
//     à partir de la dernière ligne reçue, sans doublon ;
//   - au premier passage, on part de « maintenant » : pas de relecture du passé ;
//   - un conteneur apparu ensuite est lu depuis son démarrage (ou depuis la
//     passe précédente, si elle est plus récente) : ses premières lignes ne
//     sont pas perdues (revue du 16/12, SPEC § 230).
//
// Rien n'est écrit sur le disque. Seules des requêtes GET sont envoyées.
package dockerlogs

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mirador-stack/internal/gardien"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Traiter reçoit chaque ligne : heure, message, conteneur, flux (stdout/stderr).
type Traiter func(temps time.Time, msg, conteneur, flux string)

// Suiveur suit les logs de tous les conteneurs en marche.
type Suiveur struct {
	base       string
	client     *http.Client
	traiter    Traiter
	journal    *slog.Logger
	periode    time.Duration
	maintenant func() time.Time

	// Garder : conteneurs à suivre (nil : tous). Trafic web (SPEC § 219) :
	// seulement les serveurs web, d'après leur image.
	Garder func(image, nom string) bool

	mu     sync.Mutex
	actifs map[string]context.CancelFunc // id → arrêt du flux
	depuis map[string]time.Time          // id → heure de la dernière ligne lue
	passe  time.Time                     // début de la passe précédente réussie (zéro : aucune)
}

// NewSuiveur crée le suiveur. adresse : comme le collecteur Docker
// (http://127.0.0.1:PORT ou unix:///chemin), déjà validée.
func NewSuiveur(adresse string, traiter Traiter, j *slog.Logger) (*Suiveur, error) {
	u, err := url.Parse(adresse)
	if err != nil {
		return nil, err
	}
	transport := &http.Transport{
		MaxIdleConnsPerHost:   4,
		ResponseHeaderTimeout: 15 * time.Second,
		IdleConnTimeout:       time.Minute,
	}
	s := &Suiveur{traiter: traiter, journal: j, periode: 30 * time.Second, maintenant: time.Now,
		actifs: map[string]context.CancelFunc{}, depuis: map[string]time.Time{}}
	switch u.Scheme {
	case "http":
		s.base = strings.TrimRight(adresse, "/")
	case "unix":
		chemin := u.Path
		transport.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", chemin)
		}
		s.base = "http://docker"
	default:
		return nil, fmt.Errorf("adresse Docker %q : http:// ou unix:// attendu", adresse)
	}
	// Pas de délai global : un flux de logs dure tant que le conteneur tourne.
	s.client = &http.Client{Transport: transport}
	return s, nil
}

// Tourner suit les conteneurs jusqu'à l'arrêt du contexte.
func (s *Suiveur) Tourner(ctx context.Context) {
	t := time.NewTicker(s.periode)
	defer t.Stop()
	for {
		if err := s.synchroniser(ctx); err != nil {
			s.journal.Debug("liste des conteneurs indisponible", "erreur", err)
		}
		select {
		case <-ctx.Done():
			s.toutArreter()
			return
		case <-t.C:
		}
	}
}

// synchroniser ouvre un flux pour chaque nouveau conteneur et ferme ceux des
// conteneurs disparus.
func (s *Suiveur) synchroniser(ctx context.Context) error {
	debut := s.maintenant()
	ctxListe, annuler := context.WithTimeout(ctx, 10*time.Second)
	defer annuler()
	liste, err := s.Lister(ctxListe)
	if err != nil {
		return err
	}
	vus := make(map[string]bool, len(liste))
	s.mu.Lock()
	defer s.mu.Unlock()
	precedente := s.passe
	s.passe = debut
	for _, c := range liste {
		nom := c.Nom
		if s.Garder != nil && !s.Garder(c.Image, nom) {
			continue // pas suivi : son flux éventuel est fermé plus bas
		}
		vus[c.ID] = true
		if _, actif := s.actifs[c.ID]; actif {
			continue
		}
		nouveau := false
		if _, connu := s.depuis[c.ID]; !connu {
			if precedente.IsZero() {
				s.depuis[c.ID] = debut // premier passage : pas de relecture du passé
			} else {
				// Conteneur apparu depuis la passe précédente (revue du 16/12,
				// SPEC § 230) : avant, il partait de « maintenant » et ses
				// premières lignes (jusqu'à 30 s) étaient perdues. Il part de
				// la passe précédente ; suivre avance au démarrage du
				// conteneur s'il est plus récent (pas de relecture d'une
				// exécution précédente du même conteneur).
				s.depuis[c.ID] = precedente
				nouveau = true
			}
		}
		ctxFlux, arret := context.WithCancel(ctx)
		s.actifs[c.ID] = arret
		go s.suivre(ctxFlux, c.ID, nom, nouveau)
	}
	for id, arret := range s.actifs {
		if !vus[id] {
			arret()
			delete(s.actifs, id)
		}
	}
	// Conteneurs disparus, flux déjà fini ou non : leur reprise est oubliée
	// (relecture du 21/11 : une entrée restait par conteneur éphémère,
	// « docker run --rm » d'un cron, sans fin).
	for id := range s.depuis {
		if !vus[id] {
			delete(s.depuis, id)
		}
	}
	return nil
}

// Conteneur : un conteneur en marche, tel que la liste de l'API le donne.
type Conteneur struct {
	ID, Nom, Image string
	Montages       []Montage
}

// Montage : dossier de l'hôte monté dans le conteneur.
type Montage struct {
	Source, Destination string
}

// Lister : conteneurs en marche (identifiant valide seulement), nom sans
// « / » ; montages compris (trafic web : journaux écrits dans un volume).
func (s *Suiveur) Lister(ctx context.Context) ([]Conteneur, error) {
	var liste []struct {
		ID     string   `json:"Id"`
		Names  []string `json:"Names"`
		Image  string   `json:"Image"`
		Mounts []struct {
			Source      string `json:"Source"`
			Destination string `json:"Destination"`
		} `json:"Mounts"`
	}
	if err := s.get(ctx, "/containers/json", &liste); err != nil {
		return nil, err
	}
	out := make([]Conteneur, 0, len(liste))
	for _, c := range liste {
		if !idValide(c.ID) {
			continue
		}
		x := Conteneur{ID: c.ID, Nom: c.ID[:12], Image: c.Image}
		if len(c.Names) > 0 {
			x.Nom = strings.TrimPrefix(c.Names[0], "/")
		}
		for _, m := range c.Mounts {
			x.Montages = append(x.Montages, Montage{Source: m.Source, Destination: m.Destination})
		}
		out = append(out, x)
	}
	return out, nil
}

// Un identifiant Docker : 64 caractères hexadécimaux.
func idValide(id string) bool {
	if len(id) != 64 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func (s *Suiveur) toutArreter() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, arret := range s.actifs {
		arret()
		delete(s.actifs, id)
	}
}

// suivre lit le flux d'un conteneur et le rouvre s'il se coupe. nouveau :
// conteneur apparu depuis la passe précédente (lu depuis son démarrage).
func (s *Suiveur) suivre(ctx context.Context, id, nom string, nouveau bool) {
	defer gardien.Rattraper("logs des conteneurs") // rouvert à la prochaine passe
	defer func() {
		s.mu.Lock()
		if arret := s.actifs[id]; arret != nil && ctx.Err() == nil {
			// Le flux s'est arrêté seul (conteneur arrêté, proxy coupé) : la
			// prochaine synchronisation le rouvrira à partir de la dernière ligne.
			arret()
			delete(s.actifs, id)
		}
		s.mu.Unlock()
	}()
	var detail struct {
		Config struct {
			Tty bool `json:"Tty"`
		} `json:"Config"`
		State struct {
			StartedAt string `json:"StartedAt"` // lu à part : illisible, ignoré
		} `json:"State"`
	}
	ctxDet, annuler := context.WithTimeout(ctx, 10*time.Second)
	err := s.get(ctxDet, "/containers/"+id+"/json", &detail)
	annuler()
	if err != nil {
		return
	}
	if nouveau {
		// Départ = le plus récent de la passe précédente et du démarrage.
		s.mu.Lock()
		demarre, err := time.Parse(time.RFC3339Nano, detail.State.StartedAt)
		if d, ok := s.depuis[id]; ok && err == nil && demarre.After(d) {
			s.depuis[id] = demarre
		}
		s.mu.Unlock()
	}
	if err := s.lireFlux(ctx, id, nom, detail.Config.Tty); err != nil && ctx.Err() == nil {
		s.journal.Debug("flux de logs coupé", "conteneur", nom, "erreur", err)
	}
}

// lireFlux ouvre « /logs?follow=1 » à partir de la dernière ligne lue.
func (s *Suiveur) lireFlux(ctx context.Context, id, nom string, tty bool) error {
	s.mu.Lock()
	depuis := s.depuis[id]
	s.mu.Unlock()
	q := url.Values{}
	q.Set("follow", "1")
	q.Set("stdout", "1")
	q.Set("stderr", "1")
	q.Set("timestamps", "1")
	q.Set("since", strconv.FormatFloat(float64(depuis.UnixNano())/1e9, 'f', 9, 64))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.base+"/containers/"+id+"/logs?"+q.Encode(), nil)
	if err != nil {
		return err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	lire := bufio.NewReaderSize(resp.Body, 16<<10)
	ligne := func(brut []byte, flux string) {
		t, msg, ok := couperHorodatage(brut)
		if !ok {
			return
		}
		// Une ligne déjà vue (reprise après coupure : Docker renvoie aussi la
		// ligne de l'heure « since ») n'est pas renvoyée. Revue du 16/12,
		// SPEC § 230 : la comparaison se fait avec le point de reprise
		// (depuis), pas avec la dernière ligne lue : sinon une ligne de
		// stderr un peu plus ancienne que la ligne de stdout d'avant, ou
		// deux lignes à la même heure, étaient jetées en cours de lecture.
		if !t.After(depuis) {
			return
		}
		s.mu.Lock()
		if t.After(s.depuis[id]) {
			s.depuis[id] = t // reprise à la ligne la plus récente
		}
		s.mu.Unlock()
		s.traiter(t, msg, nom, flux)
	}
	if tty {
		return lireBrut(lire, ligne)
	}
	return lireMultiplexe(lire, ligne)
}

// tailleMaxTrame : une trame plus grosse est jetée (protection mémoire).
const tailleMaxTrame = 1 << 20

// lireMultiplexe lit le format « multiplexé » de Docker (conteneur sans TTY) :
// en-tête de 8 octets [flux, 0, 0, 0, taille sur 4 octets], puis le contenu.
func lireMultiplexe(r *bufio.Reader, ligne func([]byte, string)) error {
	var entete [8]byte
	var contenu []byte
	for {
		if _, err := io.ReadFull(r, entete[:]); err != nil {
			return finFlux(err)
		}
		taille := binary.BigEndian.Uint32(entete[4:])
		flux := "stdout"
		if entete[0] == 2 {
			flux = "stderr"
		}
		if taille > tailleMaxTrame {
			if _, err := io.CopyN(io.Discard, r, int64(taille)); err != nil {
				return finFlux(err)
			}
			continue
		}
		if cap(contenu) < int(taille) {
			contenu = make([]byte, taille)
		}
		contenu = contenu[:taille]
		if _, err := io.ReadFull(r, contenu); err != nil {
			return finFlux(err)
		}
		// Lignes passées sur place, sans copie (relecture perf du 27/11 :
		// string + Split + []byte copiaient chaque ligne 3 fois). La
		// fonction ligne ne garde pas l'octet reçu (couperHorodatage copie).
		reste := bytes.TrimRight(contenu, "\n")
		for {
			l, suite, encore := bytes.Cut(reste, []byte("\n"))
			ligne(l, flux)
			if !encore {
				break
			}
			reste = suite
		}
	}
}

// lireBrut lit un flux de conteneur avec TTY : simples lignes (tout en stdout).
//
// Ligne plus longue que le tampon (relecture du 21/11) : le début est gardé
// (avec l'horodatage de Docker en tête), la suite jusqu'à la fin de ligne est
// jetée ; avant, toute la ligne était perdue.
// tailleMaxLigneTTY : début gardé d'une ligne longue (le message est encore
// coupé plus loin, à la taille maximale d'un log).
const tailleMaxLigneTTY = 64 << 10

func lireBrut(r *bufio.Reader, ligne func([]byte, string)) error {
	var l []byte
	for {
		morceau, err := r.ReadSlice('\n')
		if place := tailleMaxLigneTTY - len(l); place > 0 {
			l = append(l, morceau[:min(place, len(morceau))]...)
		}
		if err == bufio.ErrBufferFull {
			continue // ligne pas finie
		}
		if len(l) > 0 {
			ligne(bytes.TrimRight(l, "\r\n"), "stdout") // sur place, sans copie
		}
		l = l[:0]
		if err != nil {
			return finFlux(err)
		}
	}
}

func finFlux(err error) error {
	if errors.Is(err, io.EOF) || errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}

// couperHorodatage sépare « 2026-11-08T10:00:00.123456789Z message ».
func couperHorodatage(b []byte) (time.Time, string, bool) {
	i := bytes.IndexByte(b, ' ')
	if i <= 0 {
		return time.Time{}, "", false
	}
	t, err := time.Parse(time.RFC3339Nano, string(b[:i]))
	if err != nil {
		return time.Time{}, "", false
	}
	return t, string(b[i+1:]), true
}

// tailleMaxReponse borne une réponse JSON de l'API.
const tailleMaxReponse = 4 << 20

func (s *Suiveur) get(ctx context.Context, chemin string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.base+chemin, nil)
	if err != nil {
		return err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("API Docker %s : HTTP %d", chemin, resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, tailleMaxReponse)).Decode(v)
}

// Suivis renvoie le nombre de flux ouverts (métrique interne).
func (s *Suiveur) Suivis() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.actifs)
}
