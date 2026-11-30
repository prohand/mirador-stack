// SPDX-License-Identifier: GPL-3.0-or-later

package netflow

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"mirador-stack/internal/protocole"
)

// resumeTest : un résumé valable de la minute n.
func resumeTest(n int64) protocole.TraficResume {
	return protocole.TraficResume{Debut: 1_800_000_000 - 1_800_000_000%60 + 60*n, Duree: 60, Exportateur: "fw",
		Lignes: []protocole.TraficLigne{{Genre: "lan", Cle: "192.168.1.20", Recu: 10, Envoye: 2},
			{Genre: "internet", Cle: "93.184.216.34", Local: "192.168.1.20", Recu: 10, Envoye: 2},
			{Genre: "service", Cle: "tcp/443", Recu: 10, Envoye: 2}}}
}

// Envoi : POST JSON avec le token sur CheminTrafic, résumé valable pour le
// serveur ; 5xx gardé et réessayé ; 4xx jeté et compté.
func TestEnvoi(t *testing.T) {
	var mu sync.Mutex
	var recus []protocole.TraficResume
	var code atomic.Int32
	code.Store(http.StatusServiceUnavailable)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != protocole.CheminTrafic || r.Header.Get("Authorization") != "Bearer jeton-essai" ||
			r.Header.Get("Content-Type") != "application/json" || r.Header.Get(protocole.EnteteHeure) == "" {
			http.Error(w, "requête inattendue", http.StatusTeapot)
			return
		}
		corps, _ := io.ReadAll(io.LimitReader(r.Body, protocole.MaxTaillePosteTrafic+1))
		var x protocole.TraficResume
		dec := json.NewDecoder(bytes.NewReader(corps))
		dec.DisallowUnknownFields()
		if len(corps) > protocole.MaxTaillePosteTrafic || dec.Decode(&x) != nil || x.Valider() != nil {
			http.Error(w, "résumé invalide", http.StatusBadRequest)
			return
		}
		if c := int(code.Load()); c != http.StatusNoContent {
			http.Error(w, "pas maintenant", c)
			return
		}
		mu.Lock()
		recus = append(recus, x)
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	e := &Expediteur{URL: srv.URL + protocole.CheminTrafic, Token: "jeton-essai", Client: srv.Client(), AttenteMin: 20 * time.Millisecond}
	ctx, fin := context.WithCancel(context.Background())
	defer fin()
	go e.Tourner(ctx)

	// Serveur en panne : gardé, réessayé.
	e.Ajouter(resumeTest(0))
	attendre(t, func() bool { return e.Echecs.Load() >= 2 })
	if e.EnFile() != 1 {
		t.Fatalf("%d résumés en file pendant la panne", e.EnFile())
	}
	// Retour du serveur : parti.
	code.Store(http.StatusNoContent)
	e.Ajouter(resumeTest(1))
	attendre(t, func() bool { return e.Envoyes.Load() == 2 })
	mu.Lock()
	if len(recus) != 2 || recus[0].Debut >= recus[1].Debut || recus[1].Lignes[1].Local != "192.168.1.20" {
		t.Errorf("reçus : %+v", recus)
	}
	mu.Unlock()
	// Invalide (refusé avant l'envoi, le serveur dirait 400) : jeté et
	// compté, la file continue.
	mauvais := resumeTest(2)
	mauvais.Lignes = append(mauvais.Lignes, protocole.TraficLigne{Genre: "lan", Cle: "8.8.8.8"}) // publique en « lan »
	e.Ajouter(mauvais)
	e.Ajouter(resumeTest(3))
	attendre(t, func() bool { return e.Envoyes.Load() == 3 && e.Rejetes.Load() == 1 })
	code.Store(http.StatusNotFound) // serveur sans cette adresse
	e.Ajouter(resumeTest(4))
	attendre(t, func() bool { return e.Rejetes.Load() == 2 && e.EnFile() == 0 })
	// Token refusé (401) : gardé (comme les autres envois du collecteur).
	code.Store(http.StatusUnauthorized)
	echecs := e.Echecs.Load()
	e.Ajouter(resumeTest(5))
	attendre(t, func() bool { return e.Echecs.Load() > echecs })
	if e.EnFile() != 1 || e.Rejetes.Load() != 2 {
		t.Errorf("401 : %d en file, %d rejetés", e.EnFile(), e.Rejetes.Load())
	}
}

// File bornée : serveur injoignable, au plus MaxFile résumés gardés, le
// plus ancien jeté et compté.
func TestFileBornee(t *testing.T) {
	e := &Expediteur{URL: "http://127.0.0.1:1/x"}
	for i := int64(0); i < MaxFile+3; i++ {
		e.Ajouter(resumeTest(i))
	}
	if e.EnFile() != MaxFile || e.Perdus.Load() != 3 {
		t.Fatalf("%d en file, %d perdus", e.EnFile(), e.Perdus.Load())
	}
	if r, _ := e.premier(); r.Debut != resumeTest(3).Debut {
		t.Error("le plus ancien n'a pas été jeté")
	}
}
