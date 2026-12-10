// SPDX-License-Identifier: GPL-3.0-or-later

package veille

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"mirador-stack/internal/protocole"
)

// recueil : événements signalés par le veilleur (tests).
type recueil struct {
	mu sync.Mutex
	l  []protocole.EvenementAgent
}

func (r *recueil) noter(e protocole.EvenementAgent) { r.mu.Lock(); r.l = append(r.l, e); r.mu.Unlock() }
func (r *recueil) liste() []protocole.EvenementAgent {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]protocole.EvenementAgent(nil), r.l...)
}

func evt(action, nom, code string) string {
	return fmt.Sprintf(`{"Type":"container","Action":%q,"Actor":{"ID":"abc","Attributes":{"name":%q,"exitCode":%q,"image":"x","com.docker.compose.project":"p"}},"time":1}`,
		action, nom, code)
}

// Conteneurs vus en direct (SPEC § 185) : panne (code non nul sans arrêt
// demandé, OOM, santé en échec) ou simple changement (démarrage, arrêt
// normal ou demandé, de nouveau sain) ; le reste ignoré ; seulement les
// changements ; nom vérifié.
func TestTraiterDocker(t *testing.T) {
	r := &recueil{}
	v := &Veilleur{Signaler: r.noter}
	flux := strings.Join([]string{
		evt("die", "postgres", "137"),
		evt("die", "postgres", "137"), // même action d'affilée : ignorée
		evt("start", "postgres", ""),
		evt("kill", "postgres", ""), // docker stop : arrêt demandé
		evt("die", "postgres", "143"),
		evt("start", "postgres", ""), // relancé aussitôt : vu aussi
		evt("die", "sauvegarde", "0"),
		evt("oom", "web", ""),
		evt("health_status: unhealthy", "web", ""),
		evt("health_status: healthy", "web", ""),
		evt("exec_create: sh -c secret", "web", ""), // jamais demandé, jamais signalé
		evt("die", "../etc", "1"),                   // nom invalide
		`{"Type":"network","Action":"die","Actor":{"Attributes":{"name":"x"}}}`,
		`pas du json`,
		"",
	}, "\n")
	if err := v.lireEvenements(strings.NewReader(flux)); err == nil {
		t.Fatal("fin du flux non signalée")
	}
	attendu := []protocole.EvenementAgent{
		{Type: protocole.EvenementDocker, Objet: "postgres", Texte: "code 137"},
		{Type: protocole.EvenementDockerEtat, Objet: "postgres", Texte: protocole.TexteDockerDemarre},
		{Type: protocole.EvenementDockerEtat, Objet: "postgres", Texte: "code 143"},
		{Type: protocole.EvenementDockerEtat, Objet: "postgres", Texte: protocole.TexteDockerDemarre},
		{Type: protocole.EvenementDockerEtat, Objet: "sauvegarde", Texte: "code 0"},
		{Type: protocole.EvenementDocker, Objet: "web", Texte: protocole.TexteDockerOOM},
		{Type: protocole.EvenementDocker, Objet: "web", Texte: protocole.TexteDockerMalade},
		{Type: protocole.EvenementDockerEtat, Objet: "web", Texte: protocole.TexteDockerSain},
	}
	recus := r.liste()
	if len(recus) != len(attendu) {
		t.Fatalf("%d événements, %d attendus : %+v", len(recus), len(attendu), recus)
	}
	for i, a := range attendu {
		if recus[i].Type != a.Type || recus[i].Objet != a.Objet || recus[i].Texte != a.Texte {
			t.Errorf("événement %d : %+v, attendu %+v", i, recus[i], a)
		}
		e := recus[i]
		if err := e.Valider(); err != nil {
			t.Errorf("événement %d refusé par le serveur : %v", i, err)
		}
	}
}

// Ligne démesurée : sautée, la mémoire ne grandit pas, la suite est lue.
func TestEvenementTropLong(t *testing.T) {
	r := &recueil{}
	v := &Veilleur{Signaler: r.noter}
	long := `{"Type":"container","Action":"die","Actor":{"Attributes":{"name":"a","x":"` + strings.Repeat("x", 200<<10) + `"}}}`
	_ = v.lireEvenements(strings.NewReader(long + "\n" + evt("die", "b", "2") + "\n"))
	if l := r.liste(); len(l) != 1 || l[0].Objet != "b" {
		t.Errorf("après une ligne trop longue : %+v", l)
	}
}

// Flux réel : GET /events filtré sur les conteneurs, reprise « since »
// après une coupure, relais qui refuse (403) : nouvel essai espacé.
func TestEcouterDocker(t *testing.T) {
	anciens := []time.Duration{repriseDocker, repriseRefus}
	repriseDocker, repriseRefus = 50*time.Millisecond, 50*time.Millisecond
	t.Cleanup(func() { repriseDocker, repriseRefus = anciens[0], anciens[1] })
	var mu sync.Mutex
	var requetes []string
	refus := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		mu.Lock()
		requetes = append(requetes, req.Method+" "+req.URL.Path+"?"+req.URL.RawQuery)
		r := refus
		refus = false
		mu.Unlock()
		if r {
			http.Error(w, "refusé", http.StatusForbidden)
			return
		}
		w.WriteHeader(http.StatusOK)
		fmt.Fprintln(w, evt("die", "postgres", "1"))
		w.(http.Flusher).Flush()
		// flux coupé tout de suite : l'agent le rouvre
	}))
	defer srv.Close()
	r := &recueil{}
	v := &Veilleur{Signaler: r.noter, Docker: srv.URL}
	v.Journal = slog.New(slog.DiscardHandler)
	ctx, arreter := context.WithTimeout(context.Background(), 2*time.Second)
	defer arreter()
	go v.ecouterDocker(ctx)
	for ctx.Err() == nil {
		mu.Lock()
		n := len(requetes)
		mu.Unlock()
		if n >= 3 && len(r.liste()) >= 1 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	arreter()
	mu.Lock()
	defer mu.Unlock()
	if len(requetes) < 3 {
		t.Fatalf("requêtes : %v", requetes)
	}
	for i, q := range requetes {
		if !strings.HasPrefix(q, "GET /events?") || !strings.Contains(q, "filters=") || !strings.Contains(q, "container") {
			t.Errorf("requête %q", q)
		}
		if i > 0 && !strings.Contains(q, "since=") {
			t.Errorf("reprise sans « since » : %q", q)
		}
	}
	if l := r.liste(); len(l) != 1 || l[0].Objet != "postgres" { // même panne dans la minute : une fois
		t.Errorf("événements : %+v", l)
	}
}

// Coût d'un événement Docker lu dans le flux (SPEC § 185).
func BenchmarkEvenementDocker(b *testing.B) {
	v := &Veilleur{Signaler: func(protocole.EvenementAgent) {}}
	ligne := evt("die", "postgres", "137") + "\n"
	flux := strings.Repeat(ligne, 1000)
	b.ReportAllocs()
	b.SetBytes(int64(len(flux)))
	for b.Loop() {
		v.conteneurs = nil // pas de limite par conteneur : mesure du pire
		_ = v.lireEvenements(strings.NewReader(flux))
	}
}

// Conteneur qui redémarre en boucle : 6 événements par minute au plus ;
// la minute suivante, de nouveau signalé. Un « kill » trop ancien (plus de
// 30 s) ne fait plus passer l'arrêt pour demandé.
func TestDockerEnBoucle(t *testing.T) {
	r := &recueil{}
	v := &Veilleur{Signaler: r.noter}
	t0 := time.Unix(6000, 0)
	for i := range 10 {
		v.traiterDocker(evenementTest("die", "boucle", "1"), t0.Add(time.Duration(i)*time.Second))
		v.traiterDocker(evenementTest("start", "boucle", ""), t0.Add(time.Duration(i)*time.Second))
	}
	if n := len(r.liste()); n != changementsParMinute {
		t.Errorf("%d événements dans la minute, %d attendus", n, changementsParMinute)
	}
	v.traiterDocker(evenementTest("die", "boucle", "1"), t0.Add(time.Minute))
	if n := len(r.liste()); n != changementsParMinute+1 {
		t.Errorf("minute suivante : %d événements", n)
	}
	v.traiterDocker(evenementTest("kill", "autre", ""), t0)
	v.traiterDocker(evenementTest("die", "autre", "137"), t0.Add(time.Minute))
	if l := r.liste(); l[len(l)-1].Type != protocole.EvenementDocker {
		t.Errorf("arrêt longtemps après un kill : %+v", l[len(l)-1])
	}
}

func evenementTest(action, nom, code string) evenementDocker {
	var e evenementDocker
	e.Type, e.Action = "container", action
	e.Actor.Attributes.Nom, e.Actor.Attributes.ExitCode = nom, code
	return e
}
