// SPDX-License-Identifier: GPL-3.0-or-later

package distant

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/protocole"
)

// Direct (SPEC § 97), côté agent : l'en-tête de la configuration lance les
// relevés ; ils partent chaque seconde jusqu'à « 0 » ; l'agent dit au
// serveur qu'il est déjà en direct.
func TestBoucleDirect(t *testing.T) {
	var envois atomic.Int32
	var actif atomic.Value
	actif.Store("")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case protocole.CheminConfig:
			actif.Store(r.Header.Get(protocole.EnteteDirectActif))
			w.Header().Set(protocole.EnteteDirect, "30")
			w.WriteHeader(http.StatusNotModified)
		case protocole.CheminDirect:
			var d protocole.Direct
			if err := json.NewDecoder(r.Body).Decode(&d); err != nil || d.CPU != 12.5 || r.Header.Get("Authorization") != "Bearer t" {
				t.Errorf("relevé reçu : %+v, %v", d, err)
			}
			reste := "5"
			if envois.Add(1) >= 3 {
				reste = "0" // plus personne ne regarde
			}
			w.Header().Set(protocole.EnteteDirect, reste)
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer srv.Close()
	l := &Lien{Cfg: config.Agent{Serveur: srv.URL}, Token: "t", Client: srv.Client(), Journal: slog.New(slog.NewTextHandler(io.Discard, nil)),
		releveDirect: func(time.Time) protocole.Direct { return protocole.Direct{CPU: 12.5} }}
	r := &Recuperateur{URL: srv.URL + protocole.CheminConfig, Token: "t", Client: srv.Client(), DirectActif: l.enDirect.Load}
	if _, err := r.Recuperer(context.Background()); err != ErrInchange || r.Direct != 30 {
		t.Fatalf("direct lu : %d (%v)", r.Direct, err)
	}
	l.enDirect.Store(true)
	fini := make(chan struct{})
	go func() { l.boucleDirect(context.Background()); close(fini) }()
	_, _ = r.Recuperer(context.Background())
	if actif.Load() != "1" {
		t.Error("l'agent en direct ne le dit pas au serveur")
	}
	select {
	case <-fini:
	case <-time.After(10 * time.Second):
		t.Fatal("le direct ne s'arrête pas sur « 0 »")
	}
	if n := envois.Load(); n != 3 || l.enDirect.Load() {
		t.Errorf("%d relevés, en direct : %v", n, l.enDirect.Load())
	}
}

// Serveur qui ne connaît pas le direct (404) : arrêt après 3 essais.
func TestBoucleDirectAncienServeur(t *testing.T) {
	var envois atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		envois.Add(1)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	l := &Lien{Cfg: config.Agent{Serveur: srv.URL}, Token: "t", Client: srv.Client(), Journal: slog.New(slog.NewTextHandler(io.Discard, nil)),
		releveDirect: func(time.Time) protocole.Direct { return protocole.Direct{} }}
	l.enDirect.Store(true)
	l.boucleDirect(context.Background())
	if n := envois.Load(); n != 3 || l.enDirect.Load() {
		t.Errorf("%d essais (3 attendus avant l'arrêt)", n)
	}
}

// Relecture du 21/11 : le délai d'essai d'une mise à jour est compté depuis
// son début, pas depuis le dernier redémarrage.
func TestResteEssai(t *testing.T) {
	debut := time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		maintenant time.Time
		attendu    time.Duration
	}{
		{debut.Add(3 * time.Minute), 7 * time.Minute},
		{debut.Add(12 * time.Minute), 0},
		{debut.Add(-time.Hour), 10 * time.Minute}, // horloge reculée : au plus le délai
	} {
		if r := resteEssai(debut, 10*time.Minute, c.maintenant); r != c.attendu {
			t.Errorf("%v : %v, attendu %v", c.maintenant.Sub(debut), r, c.attendu)
		}
	}
	if resteEssai(time.Time{}, 10*time.Minute, debut) != 10*time.Minute {
		t.Error("essai sans date : délai complet attendu")
	}
}

// Retour du 25/11 : l'arrêt du direct après 3 échecs est écrit au journal,
// avec la raison.
func TestBoucleDirectArretJournal(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer srv.Close()
	var journal strings.Builder
	l := &Lien{Cfg: config.Agent{Serveur: srv.URL}, Token: "t", Client: srv.Client(), Journal: slog.New(slog.NewTextHandler(&journal, nil)),
		releveDirect: func(time.Time) protocole.Direct { return protocole.Direct{} }}
	l.enDirect.Store(true)
	l.boucleDirect(context.Background())
	if s := journal.String(); !strings.Contains(s, "direct arrêté après 3 échecs") || !strings.Contains(s, "HTTP 502") {
		t.Errorf("journal : %s", s)
	}
}

// Mode « réseau seulement » (page Bande passante, demande du 30/11) : le
// serveur le dit dans la configuration et dans chaque réponse ; l'agent
// n'envoie alors que le réseau. Quand le serveur repasse au relevé complet
// (une page de la machine s'ouvre), la seconde du passage n'envoie encore
// que le réseau et sert de point de départ au relevé complet.
func TestBoucleDirectReseau(t *testing.T) {
	var envois atomic.Int32
	var corps []bool // relevé « réseau seulement » ?
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case protocole.CheminConfig:
			w.Header().Set(protocole.EnteteDirect, "30")
			w.Header().Set(protocole.EnteteDirectMode, protocole.DirectModeReseau)
			w.WriteHeader(http.StatusNotModified)
		case protocole.CheminDirect:
			var d protocole.Direct
			_ = json.NewDecoder(r.Body).Decode(&d)
			mu.Lock()
			corps = append(corps, d.Reseau)
			mu.Unlock()
			n := envois.Add(1)
			if n <= 2 {
				w.Header().Set(protocole.EnteteDirectMode, protocole.DirectModeReseau)
			}
			reste := "5"
			if n >= 5 {
				reste = "0"
			}
			w.Header().Set(protocole.EnteteDirect, reste)
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer srv.Close()
	var nComplet, nReseau atomic.Int32
	l := &Lien{Cfg: config.Agent{Serveur: srv.URL}, Token: "t", Client: srv.Client(), Journal: slog.New(slog.NewTextHandler(io.Discard, nil)),
		releveDirect: func(time.Time) protocole.Direct { nComplet.Add(1); return protocole.Direct{CPU: 1} },
		releveReseau: func(time.Time) protocole.Direct { nReseau.Add(1); return protocole.Direct{NetRecu: 1, Reseau: true} }}
	r := &Recuperateur{URL: srv.URL + protocole.CheminConfig, Token: "t", Client: srv.Client(), DirectActif: l.enDirect.Load}
	if _, err := r.Recuperer(context.Background()); err != ErrInchange || r.Direct != 30 || !r.DirectReseau {
		t.Fatalf("configuration : direct %d, réseau %v (%v)", r.Direct, r.DirectReseau, err)
	}
	l.directReseau.Store(r.DirectReseau)
	l.enDirect.Store(true)
	l.boucleDirect(context.Background())
	mu.Lock()
	defer mu.Unlock()
	// 3 secondes en réseau seulement, la seconde du passage (réseau), puis le complet.
	if fmt.Sprint(corps) != "[true true true true false]" {
		t.Errorf("relevés envoyés (réseau seulement ?) : %v", corps)
	}
	// Réseau : départ + 4 secondes ; complet : point de départ + 1 seconde.
	if nReseau.Load() != 5 || nComplet.Load() != 2 {
		t.Errorf("relevés faits : %d réseau, %d complets", nReseau.Load(), nComplet.Load())
	}
}

// Ancien serveur (sans l'en-tête du mode) : relevé complet, comme avant ;
// le relevé « réseau seulement » n'est jamais fait.
func TestBoucleDirectSansMode(t *testing.T) {
	var envois atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reste := "5"
		if envois.Add(1) >= 2 {
			reste = "0"
		}
		w.Header().Set(protocole.EnteteDirect, reste)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	l := &Lien{Cfg: config.Agent{Serveur: srv.URL}, Token: "t", Client: srv.Client(), Journal: slog.New(slog.NewTextHandler(io.Discard, nil)),
		releveDirect: func(time.Time) protocole.Direct { return protocole.Direct{CPU: 1} },
		releveReseau: func(time.Time) protocole.Direct {
			t.Error("relevé réseau seulement sans le demander")
			return protocole.Direct{}
		}}
	l.enDirect.Store(true)
	l.boucleDirect(context.Background())
	if envois.Load() != 2 {
		t.Errorf("%d relevés", envois.Load())
	}
}

// Trafic web en direct (SPEC § 219, lot 2) : mode « web » de la
// configuration puis des réponses ; le bloc web part tant qu'il est
// demandé, puis la capture est arrêtée (aussi à la fin du direct).
func TestBoucleDirectWeb(t *testing.T) {
	var envois atomic.Int32
	var webs []bool
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case protocole.CheminConfig:
			w.Header().Set(protocole.EnteteDirect, "30")
			w.Header().Set(protocole.EnteteDirectMode, protocole.DirectModeWeb)
			w.WriteHeader(http.StatusNotModified)
		case protocole.CheminDirect:
			var d protocole.Direct
			_ = json.NewDecoder(r.Body).Decode(&d)
			mu.Lock()
			webs = append(webs, d.Web != nil && d.Web.Vues == 7)
			mu.Unlock()
			n := envois.Add(1)
			if n <= 2 {
				w.Header().Set(protocole.EnteteDirectMode, protocole.DirectModeWeb)
			}
			reste := "5"
			if n >= 4 {
				reste = "0"
			}
			w.Header().Set(protocole.EnteteDirect, reste)
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer srv.Close()
	var actif atomic.Bool
	var arrets atomic.Int32
	l := &Lien{Cfg: config.Agent{Serveur: srv.URL}, Token: "t", Client: srv.Client(), Journal: slog.New(slog.NewTextHandler(io.Discard, nil)),
		releveDirect: func(time.Time) protocole.Direct { return protocole.Direct{CPU: 1} },
		releveReseau: func(time.Time) protocole.Direct { return protocole.Direct{NetRecu: 1, Reseau: true} },
		Web: func(a bool) *protocole.DirectWeb {
			actif.Store(a)
			if !a {
				arrets.Add(1)
				return nil
			}
			return &protocole.DirectWeb{Vues: 7}
		}}
	r := &Recuperateur{URL: srv.URL + protocole.CheminConfig, Token: "t", Client: srv.Client(), DirectActif: l.enDirect.Load}
	if _, err := r.Recuperer(context.Background()); err != ErrInchange || !r.DirectWeb || !r.DirectReseau {
		t.Fatalf("configuration : web %v, réseau %v (%v)", r.DirectWeb, r.DirectReseau, err)
	}
	l.directReseau.Store(r.DirectReseau)
	l.directWeb.Store(r.DirectWeb)
	l.enDirect.Store(true)
	l.boucleDirect(context.Background())
	mu.Lock()
	defer mu.Unlock()
	if fmt.Sprint(webs) != "[true true true false]" {
		t.Errorf("blocs web envoyés : %v", webs)
	}
	if actif.Load() || arrets.Load() < 2 {
		t.Errorf("capture non arrêtée : actif %v, %d arrêt(s)", actif.Load(), arrets.Load())
	}
}

// Page Requêtes (SPEC § 219.16) : le mode « requetes » et le filtre de la
// configuration puis des réponses arrivent au lecteur ; le relevé peut
// porter 200 lignes ; à la fin du direct, plus de filtre.
func TestBoucleDirectRequetes(t *testing.T) {
	var envois atomic.Int32
	var lignes []int
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case protocole.CheminConfig:
			w.Header().Set(protocole.EnteteDirect, "30")
			w.Header().Set(protocole.EnteteDirectMode, "web,requetes")
			w.Header().Set(protocole.EnteteDirectFiltre, "codes=err")
			w.WriteHeader(http.StatusNotModified)
		case protocole.CheminDirect:
			var d protocole.Direct
			_ = json.NewDecoder(r.Body).Decode(&d)
			mu.Lock()
			if d.Web != nil {
				lignes = append(lignes, len(d.Web.Lignes))
			}
			mu.Unlock()
			n := envois.Add(1)
			reste := "5"
			if n == 1 {
				w.Header().Set(protocole.EnteteDirectMode, "web,requetes")
				w.Header().Set(protocole.EnteteDirectFiltre, "site=a.example.org")
			} else {
				w.Header().Set(protocole.EnteteDirectMode, protocole.DirectModeWeb) // la page Requêtes est fermée
			}
			if n >= 3 {
				reste = "0"
			}
			w.Header().Set(protocole.EnteteDirect, reste)
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer srv.Close()
	var filtres []string
	l := &Lien{Cfg: config.Agent{Serveur: srv.URL}, Token: "t", Client: srv.Client(), Journal: slog.New(slog.NewTextHandler(io.Discard, nil)),
		releveDirect: func(time.Time) protocole.Direct { return protocole.Direct{CPU: 1} },
		releveReseau: func(time.Time) protocole.Direct { return protocole.Direct{NetRecu: 1, Reseau: true} },
		Web: func(a bool) *protocole.DirectWeb {
			if !a {
				return nil
			}
			// 200 lignes aux chemins longs : plus que la limite d'avant (48 Kio).
			// Relevé sans le mode requetes quand le dernier filtre donné est nil.
			w := &protocole.DirectWeb{Vues: 300, Requetes: filtres[len(filtres)-1] != "nil", Retenues: 300}
			for i := 0; i < protocole.DirectRequetesLignes; i++ {
				w.Lignes = append(w.Lignes, protocole.DirectLigne{Site: "a.example.org", Chemin: "/" + strings.Repeat("x", 190), Code: 500, Duree: 0.1})
			}
			return w
		},
		FiltreWeb: func(f *protocole.FiltreDirect) {
			if f == nil {
				filtres = append(filtres, "nil")
			} else {
				filtres = append(filtres, f.Texte())
			}
		}}
	r := &Recuperateur{URL: srv.URL + protocole.CheminConfig, Token: "t", Client: srv.Client(), DirectActif: l.enDirect.Load}
	if _, err := r.Recuperer(context.Background()); err != ErrInchange || r.DirectFiltre == nil || r.DirectFiltre.Code != "err" {
		t.Fatalf("configuration : filtre %+v (%v)", r.DirectFiltre, err)
	}
	l.directWeb.Store(r.DirectWeb)
	l.directReseau.Store(r.DirectReseau)
	l.directFiltre.Store(r.DirectFiltre)
	l.enDirect.Store(true)
	l.boucleDirect(context.Background())
	mu.Lock()
	defer mu.Unlock()
	if got := strings.Join(filtres, " | "); got != "codes=err | site=a.example.org | nil | nil" {
		t.Errorf("filtres donnés au lecteur : %s", got)
	}
	// 1er et 2e envois : 200 lignes (limite du mode requetes) ; 3e : mode
	// web seul, limite d'avant : moins de lignes plutôt que rien.
	if len(lignes) != 3 || lignes[0] != protocole.DirectRequetesLignes || lignes[1] != protocole.DirectRequetesLignes || lignes[2] == 0 || lignes[2] >= protocole.DirectRequetesLignes {
		t.Errorf("lignes envoyées : %v", lignes)
	}
}

// Page Conteneurs (SPEC § 526) : relevés seulement quand le serveur le
// demande, arrêt dit à la fin.
func TestBoucleDirectConteneurs(t *testing.T) {
	var mu sync.Mutex
	var recus []int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var d protocole.Direct
		_ = json.NewDecoder(r.Body).Decode(&d)
		mu.Lock()
		recus = append(recus, len(d.Conteneurs))
		n := len(recus)
		mu.Unlock()
		w.Header().Set(protocole.EnteteDirectMode, map[int]string{1: "reseau,conteneurs"}[n])
		w.Header().Set(protocole.EnteteDirect, map[bool]string{true: "0", false: "5"}[n >= 3])
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	var dernier atomic.Bool
	nom := strings.Repeat("c", 64)
	l := &Lien{Cfg: config.Agent{Serveur: srv.URL}, Token: "t", Client: srv.Client(), Journal: slog.New(slog.NewTextHandler(io.Discard, nil)),
		releveDirect: func(time.Time) protocole.Direct { return protocole.Direct{CPU: 1} },
		releveReseau: func(time.Time) protocole.Direct { return protocole.Direct{Reseau: true} },
		Conteneurs: func(a bool) []protocole.ConteneurDirect {
			dernier.Store(a)
			if !a {
				return nil
			}
			out := make([]protocole.ConteneurDirect, protocole.DirectMaxConteneurs)
			for i := range out {
				out[i] = protocole.ConteneurDirect{Nom: nom, CPU: 1234.5, Memoire: 123456789012}
			}
			return out
		}}
	l.directReseau.Store(true)
	l.directConteneurs.Store(true)
	l.enDirect.Store(true)
	l.boucleDirect(context.Background())
	mu.Lock()
	defer mu.Unlock()
	if fmt.Sprint(recus) != "[200 200 0]" || dernier.Load() {
		t.Errorf("conteneurs envoyés : %v, encore actif %v", recus, dernier.Load())
	}
}
