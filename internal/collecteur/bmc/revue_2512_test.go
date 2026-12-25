// SPDX-License-Identifier: GPL-3.0-or-later

package bmc

import (
	"context"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"syscall"
	"testing"

	"mirador-stack/internal/agent/config"
)

// Revue du 25/12, n° 53 : iLO 5 d'ancien firmware, « …/Systems » renvoyé
// vers « …/Systems/ ». La carte est lue ; toute autre redirection reste
// refusée, et les identifiants ne partent jamais vers un autre serveur.
func TestRedfishBarreFinale(t *testing.T) {
	ancien := controleLAN
	controleLAN = func(string, string, syscall.RawConn) error { return nil }
	defer func() { controleLAN = ancien }()
	ailleursVu := 0
	ailleurs := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { ailleursVu++ }))
	ailleurs.Config.ErrorLog = log.New(io.Discard, "", 0)
	ailleurs.StartTLS()
	defer ailleurs.Close()

	var vers func(r *http.Request) string // adresse donnée sans « / » final
	var chemins []string
	carte := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		chemins = append(chemins, r.URL.String())
		if _, mdp, _ := r.BasicAuth(); mdp != "secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if !strings.HasSuffix(r.URL.Path, "/") {
			w.Header().Set("Location", vers(r))
			w.WriteHeader(http.StatusPermanentRedirect)
			return
		}
		page := map[string]string{
			"/redfish/v1/Systems/":    `{"Members":[{"@odata.id":"/redfish/v1/Systems/1/"}]}`,
			"/redfish/v1/Systems/1/":  `{"Manufacturer":"HPE","Model":"ProLiant","PowerState":"On","Status":{"Health":"OK"}}`,
			"/redfish/v1/Chassis/":    `{"Members":[]}`,
			"/redfish/v1/Managers/":   `{"Members":[{"@odata.id":"/redfish/v1/Managers/1"}]}`,
			"/redfish/v1/Managers/1/": `{"Model":"iLO 5","FirmwareVersion":"1.30"}`,
		}[r.URL.Path]
		_, _ = io.WriteString(w, page)
	}))
	carte.Config.ErrorLog = log.New(io.Discard, "", 0)
	carte.StartTLS()
	defer carte.Close()
	lire := func() (*Releve, error) {
		chemins = nil
		l := NouveauRedfish(config.Bmc{Machine: "ilo", Protocole: config.ProtocoleRedfish, Adresse: carte.URL, Utilisateur: "lecture", MotDePasse: "secret"})
		defer l.Fermer()
		return l.Lire(context.Background())
	}

	for nom, f := range map[string]func(r *http.Request) string{
		"relative": func(r *http.Request) string { return r.URL.Path + "/" },
		"complète": func(r *http.Request) string { return "https://" + r.Host + r.URL.Path + "/" },
	} {
		vers = f
		if r, err := lire(); err != nil || r.Modele != "ProLiant" || r.Firmware != "iLO 5 1.30" {
			t.Errorf("%s : %+v, %v", nom, r, err)
		}
	}
	for nom, f := range map[string]func(r *http.Request) string{
		"autre hôte":          func(r *http.Request) string { return ailleurs.URL + r.URL.Path + "/" },
		"autre chemin":        func(r *http.Request) string { return "/autre" + r.URL.Path + "/" },
		"sans TLS":            func(r *http.Request) string { return "http://" + r.Host + r.URL.Path + "/" },
		"avec requête":        func(r *http.Request) string { return r.URL.Path + "/?x=1" },
		"identifiants":        func(r *http.Request) string { return "https://a:b@" + r.Host + r.URL.Path + "/" },
		"même adresse":        func(r *http.Request) string { return r.URL.Path },
		"deux « / » de suite": func(r *http.Request) string { return r.URL.Path + "//" },
	} {
		vers = f
		if _, err := lire(); err == nil || !strings.Contains(err.Error(), "HTTP 308") || len(chemins) != 1 {
			t.Errorf("%s : %v, demandes %v", nom, err, chemins)
		}
	}
	if ailleursVu != 0 {
		t.Errorf("%d demandes parties vers un autre serveur", ailleursVu)
	}
}
