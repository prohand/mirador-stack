// SPDX-License-Identifier: GPL-3.0-or-later

package bmc

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"

	"github.com/bougou/go-ipmi/pkg/types"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/agent/metrics"
)

// Réponses d'une carte façon iDRAC 9 (raccourcies).
var pagesRedfish = map[string]string{
	"/redfish/v1/Systems": `{"Members":[{"@odata.id":"/redfish/v1/Systems/System.Embedded.1"}]}`,
	"/redfish/v1/Systems/System.Embedded.1": `{"Manufacturer":"Dell Inc.","Model":"PowerEdge R740","PowerState":"On",
		"Status":{"Health":"OK","HealthRollup":"Warning","State":"Enabled"},
		"ProcessorSummary":{"Status":{"Health":"OK","HealthRollup":"OK"}},"MemorySummary":{"Status":{"HealthRollup":"OK"}}}`,
	"/redfish/v1/Chassis": `{"Members":[{"@odata.id":"/redfish/v1/Chassis/System.Embedded.1"},{"@odata.id":"https://ailleurs.example/redfish/v1/Chassis/X"}]}`,
	"/redfish/v1/Chassis/System.Embedded.1": `{"Thermal":{"@odata.id":"/redfish/v1/Chassis/System.Embedded.1/Thermal"},
		"Power":{"@odata.id":"/redfish/v1/Chassis/System.Embedded.1/Power"}}`,
	"/redfish/v1/Chassis/System.Embedded.1/Thermal": `{"Temperatures":[
		{"Name":"CPU1 Temp","ReadingCelsius":54,"Status":{"Health":"OK","State":"Enabled"}},
		{"Name":"CPU2 Temp","ReadingCelsius":null,"Status":{"State":"Absent"}},
		{"Name":"Inlet Temp","ReadingCelsius":23,"Status":{"Health":"OK","State":"Enabled"}}],
		"Fans":[{"Name":"Fan1A","Reading":7560,"ReadingUnits":"RPM","Status":{"Health":"OK","State":"Enabled"}},
		{"FanName":"Fan2A","Reading":0,"ReadingUnits":"RPM","Status":{"Health":"Critical","State":"Enabled"}},
		{"Name":"Fan3","Reading":40,"ReadingUnits":"Percent","Status":{"Health":"OK","State":"Enabled"}}]}`,
	"/redfish/v1/Chassis/System.Embedded.1/Power": `{"PowerControl":[{"PowerConsumedWatts":182}],
		"PowerSupplies":[{"Name":"PS1 Status","Status":{"Health":"OK","State":"Enabled"}},
		{"Name":"PS2 Status","Status":{"Health":"Critical","State":"Enabled"}}]}`,
	"/redfish/v1/Managers":                  `{"Members":[{"@odata.id":"/redfish/v1/Managers/iDRAC.Embedded.1"}]}`,
	"/redfish/v1/Managers/iDRAC.Embedded.1": `{"Model":"14G Monolithic","FirmwareVersion":"7.00.00.171"}`,
}

// carteTest : fausse carte Redfish en TLS ; mdp : mot de passe accepté.
func carteTest(t *testing.T, mdp string, demandes *atomic.Int32) (*httptest.Server, config.Bmc) {
	t.Helper()
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if demandes != nil {
			demandes.Add(1)
		}
		u, p, ok := r.BasicAuth()
		if !ok || u != "lecture" || p != mdp {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		page, ok := pagesRedfish[r.URL.Path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, page)
	}))
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.StartTLS()
	t.Cleanup(srv.Close)
	ancien := controleLAN
	controleLAN = func(string, string, syscall.RawConn) error { return nil }
	t.Cleanup(func() { controleLAN = ancien })
	return srv, config.Bmc{Machine: "r740-idrac", Protocole: config.ProtocoleRedfish, Adresse: srv.URL, Utilisateur: "lecture", MotDePasse: mdp}
}

func empreinteDe(srv *httptest.Server) string {
	h := sha256.Sum256(srv.Certificate().Raw)
	return hex.EncodeToString(h[:])
}

// Lecture Redfish : santé, alimentation, capteurs, consommation, firmware ;
// lien absolu jamais suivi ; empreinte relevée.
func TestRedfish(t *testing.T) {
	srv, cfg := carteTest(t, "secret", nil)
	l := NouveauRedfish(cfg)
	defer l.Fermer()
	r, err := l.Lire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if r.Modele != "PowerEdge R740" || r.Fabricant != "Dell Inc." || r.Firmware != "14G Monolithic 7.00.00.171" || r.Allume == nil || !*r.Allume {
		t.Errorf("identité : %+v", r)
	}
	if r.Sante["systeme"] != 1 || r.Sante["processeurs"] != 0 || r.Sante["memoire"] != 0 {
		t.Errorf("santé : %v", r.Sante)
	}
	if len(r.Temperatures) != 2 || r.Temperatures[0].Valeur != 54 || len(r.Ventilateurs) != 3 || r.Ventilateurs[1].Nom != "Fan2A" ||
		r.Ventilateurs[1].Sante != 2 || r.Ventilateurs[2].Unite != "pourcent" {
		t.Errorf("capteurs : %+v %+v", r.Temperatures, r.Ventilateurs)
	}
	if r.Puissance == nil || *r.Puissance != 182 || len(r.Alimentations) != 2 || r.Alimentations[1].Sante != 2 {
		t.Errorf("alimentation : %+v", r.Alimentations)
	}
	if r.Empreinte != empreinteDe(srv) {
		t.Error("empreinte non relevée")
	}
	// Séries.
	b := metrics.NewBatch(64, nil)
	r.Ajouter(b, cfg.Protocole)
	vus := map[string]float64{}
	for _, s := range b.Samples {
		k := s.Name
		for _, l := range s.Labels[:s.N] {
			k += "," + l.Name + "=" + l.Value
		}
		vus[k] = s.Value
	}
	for k, v := range map[string]float64{
		"mirador_bmc_allume": 1, "mirador_bmc_sante,partie=systeme": 1, "mirador_bmc_puissance_watts": 182,
		"mirador_bmc_temperature_celsius,capteur=CPU1 Temp": 54, "mirador_bmc_ventilateur,capteur=Fan1A,unite=rpm": 7560,
		"mirador_bmc_capteur_sante,type=ventilateur,capteur=Fan2A": 2, "mirador_bmc_capteur_sante,type=alimentation,capteur=PS2 Status": 2,
		"mirador_bmc_info,protocole=redfish,fabricant=Dell Inc.,modele=PowerEdge R740,firmware=14G Monolithic 7.00.00.171": 1,
		"mirador_bmc_certificat_info,empreinte=" + empreinteDe(srv):                                                        1,
	} {
		if got, ok := vus[k]; !ok || got != v {
			t.Errorf("%s = %v (présente : %v)", k, got, ok)
		}
	}
}

// Empreinte épinglée : la bonne passe, une autre est refusée ; mot de
// passe refusé ; mot de passe encore chiffré : rien n'est envoyé.
func TestRedfishRefus(t *testing.T) {
	var demandes atomic.Int32
	srv, cfg := carteTest(t, "secret", &demandes)
	cfg.Empreinte = empreinteDe(srv)
	if _, err := NouveauRedfish(cfg).Lire(context.Background()); err != nil {
		t.Fatalf("empreinte juste : %v", err)
	}
	cfg.Empreinte = strings.Repeat("0", 64)
	if _, err := NouveauRedfish(cfg).Lire(context.Background()); Motif(err) != "empreinte" {
		t.Errorf("empreinte fausse : %v", err)
	}
	cfg.Empreinte, cfg.MotDePasse = "", "faux"
	if _, err := NouveauRedfish(cfg).Lire(context.Background()); Motif(err) != "identifiants" {
		t.Errorf("mot de passe faux : %v", err)
	}
	avant := demandes.Load()
	cfg.MotDePasse = config.PrefixeSecretChiffre + "abc"
	if _, err := NouveauRedfish(cfg).Lire(context.Background()); Motif(err) != "secret" || demandes.Load() != avant {
		t.Errorf("secret chiffré : %v, %d demandes", err, demandes.Load()-avant)
	}
	// Chemins : rien hors de /redfish/v1, ni « .. ».
	r := NouveauRedfish(cfg).(*redfish)
	for _, c := range []string{"/autre", "/redfish/v1/../x", "/redfish/v1/x?y", "https://ailleurs/redfish/v1"} {
		if err := r.get(context.Background(), c, &struct{}{}); err != errReponse {
			t.Errorf("chemin %q accepté", c)
		}
	}
}

// Une lecture : up, séries, durée ; en échec : motif et empreinte.
func TestTour(t *testing.T) {
	srv, cfg := carteTest(t, "secret", nil)
	var lots []*metrics.Batch
	dernier := ""
	if !tour(context.Background(), cfg, NouveauRedfish(cfg), func(b *metrics.Batch) { lots = append(lots, b) }, nil, &dernier) {
		t.Fatal("tour coupé")
	}
	cfg.MotDePasse = "faux"
	tour(context.Background(), cfg, NouveauRedfish(cfg), func(b *metrics.Batch) { lots = append(lots, b) }, nil, &dernier)
	valeur := func(b *metrics.Batch, nom string) (float64, string) {
		for _, s := range b.Samples {
			if s.Name == nom {
				lab := ""
				if s.N > 0 {
					lab = s.Labels[0].Value
				}
				return s.Value, lab
			}
		}
		return -1, ""
	}
	if v, _ := valeur(lots[0], "up"); v != 1 || lots[0].Common[1].Value != "bmc" || lots[0].Common[0].Value != "r740-idrac" {
		t.Errorf("lecture réussie : up %v", v)
	}
	if v, _ := valeur(lots[1], "up"); v != 0 {
		t.Error("échec : up 0 attendu")
	}
	if _, m := valeur(lots[1], "mirador_releve_erreur"); m != "identifiants" {
		t.Errorf("motif : %q", m)
	}
	if _, e := valeur(lots[1], "mirador_bmc_certificat_info"); e != empreinteDe(srv) {
		t.Error("empreinte absente en échec")
	}
}

// IPMI : capteurs à seuils, unités, santé globale.
func TestCapteursIPMI(t *testing.T) {
	capteur := func(nom string, typ types.SensorType, unite types.SensorUnitType, v float64, etat types.SensorThresholdStatus) *types.Sensor {
		s := &types.Sensor{Name: nom, SensorType: typ, Value: v, ReadingAvailable: true}
		s.SensorUnit.BaseUnit = unite
		s.Threshold.ThresholdStatus = etat
		return s
	}
	rel := &Releve{Sante: map[string]int{"refroidissement": 0}, Alimentations: []Mesure{{Nom: "châssis", Sante: 0}}}
	ajouterCapteursIPMI(rel, []*types.Sensor{
		capteur("Inlet Temp", types.SensorTypeTemperature, types.SensorUnitType_DegreesC, 24, types.SensorThresholdStatus_OK),
		capteur("CPU Temp", types.SensorTypeTemperature, types.SensorUnitType_DegreesC, 91, types.SensorThresholdStatus_UNC),
		capteur("FAN1", types.SensorTypeFan, types.SensorUnitType_RPM, 0, types.SensorThresholdStatus_LCR),
		capteur("Pwr Consumption", 0x0b, types.SensorUnitType_Watts, 140, types.SensorThresholdStatus_OK),
		nil,
		{Name: "absent", NotPresent: true},
	})
	if len(rel.Temperatures) != 2 || rel.Temperatures[1].Sante != 1 || len(rel.Ventilateurs) != 1 || rel.Ventilateurs[0].Sante != 2 ||
		rel.Puissance == nil || *rel.Puissance != 140 || rel.Sante["systeme"] != 2 {
		t.Errorf("relevé IPMI : %+v", rel)
	}
	if _, err := config.AdresseIPMI("10.0.0.5"); err != nil {
		t.Error(err)
	}
	if _, err := config.AdresseIPMI("ipmi.lan"); err == nil {
		t.Error("nom d'hôte accepté en IPMI")
	}
}

// Une panique pendant une lecture devient une erreur.
type paniqueur struct{}

func (paniqueur) Lire(context.Context) (*Releve, error) { panic("paquet mal formé") }
func (paniqueur) Fermer()                               {}

func TestPanique(t *testing.T) {
	if _, err := lireProtege(context.Background(), paniqueur{}); Motif(err) != "ipmi" {
		t.Errorf("panique : %v", err)
	}
}

// Noms en double : une série chacun.
func TestNomsUniques(t *testing.T) {
	ms := []Mesure{{Nom: "Fan"}, {Nom: "Fan"}, {Nom: ""}, {Nom: "Fan"}}
	nomsUniques(ms)
	if ms[1].Nom != "Fan (2)" || ms[2].Nom != "capteur" || ms[3].Nom != "Fan (3)" {
		t.Errorf("%+v", ms)
	}
}
