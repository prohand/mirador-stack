// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/modeles"
)

// Revue du 25/12, n° 27 : les checks que le système de l'agent ne permet pas
// ne lui sont pas envoyés ; l'ETag suit ce qui est envoyé.
func TestChecksSelonSysteme(t *testing.T) {
	b := nouveauBanc(t)
	token, _ := TokenManuel(ctx, b.db, "srv", "admin", t0)
	id, err := IDMachine(ctx, b.db, "srv")
	if err != nil {
		t.Fatal(err)
	}
	portee := fmt.Sprintf("machine:%d", id)
	definir := func(modele string, listes map[string][]string) {
		t.Helper()
		if err := modeles.Definir(ctx, b.db, portee, modele, modeles.EtatActif, nil, listes, "admin", t0); err != nil {
			t.Fatal(err)
		}
	}
	definir("sauvegarde", map[string][]string{"fichiers": {"/srv/sauvegardes/*.tar.gz"}, "dossiers": {"/srv/sauvegardes"}})
	definir("ports", map[string][]string{"cibles": {"127.0.0.1:5432"}})
	lire := func(capacites string) (types, etag string) {
		t.Helper()
		rep := b.requete(http.MethodGet, protocole.CheminConfig, token, nil, "", protocole.EnteteCapacites, capacites)
		var doc struct {
			Checks []config.Check `json:"checks"`
		}
		if err := json.Unmarshal(rep.Body.Bytes(), &doc); rep.Code != http.StatusOK || err != nil {
			t.Fatalf("%d %s : %v", rep.Code, rep.Body, err)
		}
		var l []string
		for _, c := range doc.Checks {
			l = append(l, c.Type)
		}
		return strings.Join(l, " "), rep.Header().Get("ETag")
	}
	linux, etagLinux := lire(protocole.Capacites)
	windows, etagWindows := lire(protocole.CapacitesWindows)
	freebsd, etagFreeBSD := lire(protocole.CapacitesFreeBSD)
	if windows != "tcp" {
		t.Errorf("Windows : %q", windows)
	}
	for _, s := range []string{linux, freebsd} {
		if !strings.Contains(s, "fichier") || !strings.Contains(s, "dossier") || !strings.Contains(s, "tcp") {
			t.Errorf("Linux %q, FreeBSD %q", linux, freebsd)
		}
	}
	if etagLinux == "" || etagWindows == etagLinux || etagWindows == "" {
		t.Errorf("ETag : Linux %s, Windows %s, FreeBSD %s", etagLinux, etagWindows, etagFreeBSD)
	}
	if rep := b.requete(http.MethodGet, protocole.CheminConfig, token, nil, "", protocole.EnteteCapacites, protocole.CapacitesWindows,
		"If-None-Match", etagWindows); rep.Code != http.StatusNotModified {
		t.Errorf("même configuration : code %d, 304 attendu", rep.Code)
	}
}

func TestSystemeAgent(t *testing.T) {
	for capacites, attendu := range map[string]string{
		"": "linux", protocole.Capacites: "linux", protocole.CapacitesWindows: "windows", protocole.CapacitesFreeBSD: "freebsd",
		protocole.CapaciteCollecteur + "," + protocole.CapaciteChecks: "linux", protocole.CapaciteSurveillance: "linux",
	} {
		if s := systemeAgent(capacites); s != attendu {
			t.Errorf("%q : %s, attendu %s", capacites, s, attendu)
		}
	}
}
