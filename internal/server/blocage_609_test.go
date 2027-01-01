// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	srvconfig "mirador-stack/internal/server/config"
	"mirador-stack/internal/server/cyber"
)

// Attaques d'une adresse bloquée (SPEC § 609) : plus comptées dans leur règle ;
// ce qui passe encore 20 min après le blocage a la sienne.
func TestAttaquesAdresseBloquee(t *testing.T) {
	dir, ctx := t.TempDir(), t.Context()
	cle := filepath.Join(dir, "cle")
	_ = os.WriteFile(cle, []byte("AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=\n"), 0o400)
	cfg := srvconfig.Defaut()
	cfg.EcouteAgents, cfg.EcouteInterface = portLibre(t), portLibre(t)
	cfg.Donnees, cfg.FichierCle = filepath.Join(dir, "d"), cle
	s, err := Demarrer(ctx, cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Arreter()
	m := time.Now()
	ajout := func(ip string, il time.Duration) string {
		return fmt.Sprintf(`{"ip":%q,"jusqu":%d,"par":"test","depuis":%d}`, ip, m.Add(24*time.Hour).Unix(), m.Add(-il).Unix())
	}
	if _, err := s.db.Exec(`INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES ('flux.blocage', ?, 0, 'test')`,
		`{"actif":true,"min_pare_feux":2,"min_blocages":20,"jours":7,"ajouts":[`+ajout("45.1.1.1", 5*time.Minute)+`,`+ajout("45.1.1.2", 3*time.Hour)+`]}`); err != nil {
		t.Fatal(err)
	}
	noter := func(typ, ip, detail string, n int, il time.Duration) {
		s.evenements.Noter(cyber.Evenement{Type: typ, Machine: "web", Adresse: ip, Detail: detail, N: n, Dernier: m.Add(-il)})
	}
	noter(cyber.WebAttaque, "45.1.1.1", "sql · x.example/ · 404", 103, 15*time.Minute) // avant le blocage
	noter(cyber.WebAttaque, "45.1.1.2", "sql · x.example/ · 404", 60, 15*time.Minute)  // bloquée, mais passe
	noter(cyber.WinRate, "45.1.1.2", "", 25, 15*time.Minute)
	noter(cyber.WebAttaque, "45.1.1.3", "sql · x.example/ · 404", 70, 15*time.Minute) // pas bloquée
	vues := map[string]float64{}
	s.ajoutsCyber(ctx, m, func(nom string, v float64, etq ...string) {
		if nom == cyber.MetriqueWebRafale || nom == cyber.MetriqueWinRate || nom == cyber.MetriqueInefficace {
			vues[nom+" "+etq[3]] = v
		}
	})
	veut := map[string]float64{
		cyber.MetriqueWebRafale + " 45.1.1.1": 0, cyber.MetriqueInefficace + " 45.1.1.1": 0,
		cyber.MetriqueWebRafale + " 45.1.1.2": 0, cyber.MetriqueWinRate + " 45.1.1.2": 0, cyber.MetriqueInefficace + " 45.1.1.2": 85,
		cyber.MetriqueWebRafale + " 45.1.1.3": 70,
	}
	if fmt.Sprint(vues) != fmt.Sprint(veut) {
		t.Errorf("séries : %v\nattendu : %v", vues, veut)
	}
}
