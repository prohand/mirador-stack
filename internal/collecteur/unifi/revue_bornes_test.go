// SPDX-License-Identifier: GPL-3.0-or-later

package unifi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/agent/metrics"
)

// listeVide : « {"data":[{},{},…]} » d'environ taille octets.
func listeVide(taille int) []byte {
	corps := make([]byte, 0, taille+16)
	corps = append(corps, `{"data":[`...)
	for len(corps) < taille {
		corps = append(corps, "{},"...)
	}
	return append(corps, "{}]}"...)
}

// tas : tas vivant après un ménage complet.
func tas() uint64 {
	var m runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}

// SPEC § 181 (revue du 10/12) : 16 Mio de « {} » donnaient 5,59 millions
// de clients gardés (~2,9 Gio de tas) avant la borne de Ajouter. Mesuré
// le 10/12 avant correction : 838 Mio gardés, 5 245 Mio alloués ; après :
// 1 000 clients gardés, 0,7 Mio alloués.
func TestDataEnormeBornee(t *testing.T) {
	taille := 16 << 20
	if avecCourse {
		taille = 1 << 20 // -race : ~70 fois plus lent, allocations gonflées
	}
	corps := listeVide(taille)
	var m0, m1 runtime.MemStats
	avant := tas()
	runtime.ReadMemStats(&m0)
	var clients []ClientUniFi
	err := lireData(json.NewDecoder(bytes.NewReader(corps)), &clients, maxClients, nil)
	runtime.ReadMemStats(&m1)
	// Une seule mesure : deux appels à tas() pouvaient donner une 2e valeur
	// plus grande que la 1re, et la soustraction (non signée) faisait le
	// tour (CI du 10/12 : « 17592186044416 Mio gardés »).
	apres := tas()
	garde := apres - min(apres, avant)
	runtime.KeepAlive(clients)
	if err != nil || len(clients) != maxClients {
		t.Fatalf("err=%v, %d clients", err, len(clients))
	}
	alloue := m1.TotalAlloc - m0.TotalAlloc
	t.Logf("16 Mio de « {} » : %.2f Mio gardés, %.2f Mio alloués", float64(garde)/(1<<20), float64(alloue)/(1<<20))
	if garde > 2<<20 || alloue > 4<<20 && !avecCourse {
		t.Errorf("tas : %.1f Mio gardés, %.1f Mio alloués", float64(garde)/(1<<20), float64(alloue)/(1<<20))
	}
}

// Un seul appareil aux listes énormes (ports, températures, radios) :
// listes coupées dès le décodage (avant : 98 Mio gardés pour 1 million de
// ports dans 3 Mio de JSON).
func TestAppareilEnormeBorne(t *testing.T) {
	var corps []byte
	corps = append(corps, `{"data":[{"name":"gros","state":1,"port_table":[`...)
	n := 1_000_000
	if avecCourse {
		n = 50_000
	}
	for i := 0; i < n; i++ {
		corps = append(corps, "{},"...)
	}
	corps = append(corps, `{}],"temperatures":[`...)
	for i := 0; i < n/2; i++ {
		corps = append(corps, `{"name":"t"},`...)
	}
	corps = append(corps, `{}],"radio_table_stats":[`...)
	for i := 0; i < n/2; i++ {
		corps = append(corps, "{},"...)
	}
	corps = append(corps, `{}]}]}`...)
	avant := tas()
	var appareils []Appareil
	err := lireData(json.NewDecoder(bytes.NewReader(corps)), &appareils, maxAppareils, nil)
	apres := tas() // une seule mesure (voir TestDataEnormeBornee)
	garde := apres - min(apres, avant)
	runtime.KeepAlive(appareils)
	if err != nil || len(appareils) != 1 {
		t.Fatalf("err=%v, %d appareils", err, len(appareils))
	}
	a := appareils[0]
	if len(a.Ports) != maxPorts || len(a.Temperatures) != maxTemperatures || len(a.Radios) != maxRadios || a.Temperatures[0].Nom != "t" {
		t.Fatalf("listes : %d ports, %d températures, %d radios", len(a.Ports), len(a.Temperatures), len(a.Radios))
	}
	t.Logf("appareil de %.1f Mio : %.2f Mio gardés", float64(len(corps))/(1<<20), float64(garde)/(1<<20))
	if garde > 2<<20 {
		t.Errorf("tas : %.1f Mio gardés", float64(garde)/(1<<20))
	}
}

// Sites et points bornés : 200 sites de 300 appareils à 64 ports (petite
// réponse, énormément de séries) ne dépassent ni 50 sites ni
// maxPointsReleve (à un appareil près).
func TestReleveSitesEtPointsBornes(t *testing.T) {
	for _, lourd := range []bool{false, true} {
		releveBorne(t, lourd)
	}
}

// releveBorne : lourd, 300 appareils de 64 ports par site ; sinon un seul
// petit appareil par site.
func releveBorne(t *testing.T, lourd bool) {
	var sites strings.Builder
	sites.WriteString(`{"data":[`)
	for i := 0; i < 200; i++ {
		if i > 0 {
			sites.WriteByte(',')
		}
		fmt.Fprintf(&sites, `{"name":"s%d"}`, i)
	}
	sites.WriteString(`]}`)
	var app strings.Builder
	app.WriteString(`{"data":[`)
	n := 1
	if lourd {
		n = 300
	}
	for i := 0; i < n; i++ {
		if i > 0 {
			app.WriteByte(',')
		}
		fmt.Fprintf(&app, `{"name":"a%d","state":1,"port_table":[%s{}]}`, i, strings.Repeat("{},", 63))
	}
	app.WriteString(`]}`)
	lus := map[string]bool{}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/proxy/network/api/self/sites":
			_, _ = w.Write([]byte(sites.String()))
		case strings.HasSuffix(r.URL.Path, "/stat/device"):
			lus[r.URL.Path] = true
			_, _ = w.Write([]byte(app.String()))
		default:
			_, _ = w.Write([]byte(`{"data":[]}`))
		}
	}))
	defer srv.Close()
	cfg := config.UniFi{Machine: "unifi", Adresse: srv.URL, Empreinte: empreinte(srv), CleAPI: "cle-api-de-test-0123456789"}
	b := metrics.NewBatch(64, nil)
	b.Reset(0)
	if err := Releve(context.Background(), cfg, b); err != nil {
		t.Fatal(err)
	}
	vus := map[string]bool{}
	for _, s := range b.Samples {
		for _, l := range s.Labels[:s.N] {
			if l.Name == "site_name" {
				vus[l.Value] = true
			}
		}
	}
	// Un appareil de 64 ports : 10 + 64 × 7 points au plus.
	if b.Len() > maxPointsReleve+10+64*8 || len(vus) > maxSites || len(lus) > maxSites {
		t.Errorf("%d points, %d sites écrits, %d sites lus", b.Len(), len(vus), len(lus))
	}
	if !lourd && (len(vus) != maxSites || len(lus) != maxSites) {
		t.Errorf("%d sites écrits, %d lus : %d attendus", len(vus), len(lus), maxSites)
	}
	t.Logf("lourd=%v : %d points, %d sites écrits, %d sites lus", lourd, b.Len(), len(vus), len(lus))
}

// Échec au milieu d'un relevé : rien de ce relevé ne reste dans le lot
// (comportement d'avant la lecture site par site).
func TestReleveEchecSansReste(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/proxy/network/api/self/sites":
			_, _ = w.Write([]byte(`{"data":[{"name":"a"},{"name":"b"}]}`))
		case strings.HasPrefix(r.URL.Path, "/proxy/network/api/s/b/"):
			w.WriteHeader(http.StatusInternalServerError)
		default:
			_, _ = w.Write([]byte(`{"data":[{"subsystem":"wlan"}]}`))
		}
	}))
	defer srv.Close()
	cfg := config.UniFi{Machine: "unifi", Adresse: srv.URL, Empreinte: empreinte(srv), CleAPI: "cle-api-de-test-0123456789"}
	b := metrics.NewBatch(64, nil)
	b.Reset(0)
	// Un site lu sur deux : ses mesures restent, l'autre est nommé (SPEC § 625).
	err := Releve(context.Background(), cfg, b)
	if err == nil || !strings.Contains(err.Error(), "pas lu(s) : b") || b.Len() == 0 {
		t.Fatalf("err=%v, %d points", err, b.Len())
	}
	for _, x := range b.Samples {
		for _, l := range x.Labels {
			if l.Value == "b" {
				t.Fatalf("mesure du site en erreur : %v", x)
			}
		}
	}
	// Aucun site lu : rien dans le lot.
	cfg.Sites = []string{"b"}
	b.Reset(0)
	if err := Releve(context.Background(), cfg, b); err == nil || b.Len() != 0 {
		t.Fatalf("err=%v, %d points restés", err, b.Len())
	}
}

// Session expirée : refusée partout, une seule nouvelle connexion, tout est
// relu sans double. Un site refusé au compte ne coûte aucune connexion.
func TestSessionExpireeOuSiteRefuse(t *testing.T) {
	var connexions int
	var valable, refuseB bool
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/":
			w.WriteHeader(http.StatusOK)
		case strings.HasSuffix(r.URL.Path, "/login"):
			connexions++
			valable = true
		case !valable, refuseB && strings.HasPrefix(r.URL.Path, "/proxy/network/api/s/b/"):
			w.WriteHeader(http.StatusUnauthorized)
		default:
			_, _ = w.Write([]byte(`{"data":[{"subsystem":"wlan"}]}`))
		}
	}))
	defer srv.Close()
	c := Nouveau(config.UniFi{Machine: "unifi", Adresse: srv.URL, Empreinte: empreinte(srv), Utilisateur: "lecture", MotDePasse: "essai", Sites: []string{"a", "b"}})
	releve := func() (int, error) {
		b := metrics.NewBatch(64, nil)
		b.Reset(0)
		err := c.Releve(t.Context(), b)
		return b.Len(), err
	}
	n, err := releve()
	if err != nil || n == 0 || connexions != 1 {
		t.Fatalf("premier relevé : %d points, %d connexions, %v", n, connexions, err)
	}
	valable = false
	if m, err := releve(); err != nil || m != n || connexions != 2 {
		t.Fatalf("session expirée : %d points (attendu %d), %d connexions, %v", m, n, connexions, err)
	}
	refuseB = true
	for range 3 {
		if m, err := releve(); err == nil || m != n/2 || connexions != 2 {
			t.Fatalf("site refusé : %d points (attendu %d), %d connexions, %v", m, n/2, connexions, err)
		}
	}
}
