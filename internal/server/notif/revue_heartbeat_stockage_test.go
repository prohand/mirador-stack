// SPDX-License-Identifier: GPL-3.0-or-later

package notif

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"mirador-stack/internal/server/alertes"
)

// Revue du 29/11 (S3) : les règles s'évaluent encore, mais le serveur
// n'écrit plus rien (disque plein) : le heartbeat doit s'arrêter pour que
// le service externe prévienne.
func TestRevueHeartbeatStockageEnPanne(t *testing.T) {
	ctx := context.Background()
	db := baseTest(t)
	var appels atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { appels.Add(1) }))
	defer srv.Close()
	horloge := time.Now()
	r := ReglagesDefaut()
	r.Canaux.ReseauPrive = true
	r.Canaux.Heartbeat = &Heartbeat{Actif: true, URL: "https://hetrix.example.org/x", Intervalle: alertes.Duree(time.Minute)}
	if err := EcrireReglages(ctx, db, r, cleTest, "test", horloge); err != nil {
		t.Fatal(err)
	}
	r2, _ := LireReglages(ctx, db)
	r2.Canaux.Heartbeat.URL, _ = chiffrerTest(srv.URL)
	if err := EcrireReglages(ctx, db, r2, cleTest, "test", horloge); err != nil {
		t.Fatal(err)
	}
	panne := ""
	p, err := NouveauPostier(ctx, OptionsPostier{DB: db, Cle: cleTest, Maintenant: func() time.Time { return horloge },
		DerniereEvaluationOK: func() time.Time { return horloge },
		PanneStockage:        func(time.Time) string { return panne }})
	if err != nil {
		t.Fatal(err)
	}
	p.Tour(ctx)
	if appels.Load() != 1 {
		t.Fatalf("%d appel(s), 1 attendu", appels.Load())
	}
	panne = "écriture des logs en échec depuis 4 min"
	horloge = horloge.Add(2 * time.Minute)
	p.Tour(ctx)
	if _, _, e := p.Etat(); appels.Load() != 1 || !strings.Contains(e, "suspendu") || !strings.Contains(e, "logs") {
		t.Fatalf("heartbeat non suspendu : %d %q", appels.Load(), e)
	}
	panne = ""
	horloge = horloge.Add(2 * time.Minute)
	p.Tour(ctx)
	if appels.Load() != 2 {
		t.Fatalf("heartbeat non repris : %d", appels.Load())
	}
}
