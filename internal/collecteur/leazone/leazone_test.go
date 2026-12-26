// SPDX-License-Identifier: GPL-3.0-or-later

package leazone

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/agent/metrics"
)

const jeton = "lz_abcdefgh_jetondetest0123456789" // #nosec G101 -- faux jeton de test

// Réponses au format de l'API de Leazone (schémas Scope et Lease).
const (
	etendues = `{"items":[
{"id":"s1","name":"20 - Invités","vlanId":20,"network":"192.168.20.0/24","rangeStart":"192.168.20.100","rangeEnd":"192.168.20.199",
 "exclusions":[{"start":"192.168.20.150","end":"192.168.20.155"}],"usage":{"size":94,"used":3}},
{"id":"s2","name":"LAN","vlanId":null,"network":"192.168.1.7/24","rangeStart":"192.168.1.100","rangeEnd":"pas une IP"},
{"id":"s3","name":"cassée","network":"n'importe quoi"}]}`
	baux = `{"items":[
{"scopeId":"s1","scopeName":"20 - Invités","vlanId":20,"ip":"192.168.20.101","mac":"AA:BB:CC:00:11:22","hostname":"telephone-de-paul","state":"bound","reserved":false},
{"scopeId":"s1","vlanId":20,"ip":"192.168.20.102","mac":"aa-bb-cc-00-11-33","hostname":"","state":"offered","reserved":false},
{"scopeId":"s2","vlanId":null,"ip":"192.168.1.10","mac":"aa:bb:cc:00:11:44","hostname":"imprimante\u0007 du bureau avec un nom vraiment beaucoup trop long pour une étiquette","state":"offered","reserved":true},
{"scopeId":"s2","ip":"192.168.1.11","mac":"00:00:00:00:00:00","state":"bound"},
{"scopeId":"s2","ip":"pas une IP","mac":"aa:bb:cc:00:11:55","state":"bound"},
{"scopeId":"s2","ip":"192.168.1.12","mac":"aa:bb:cc:00:11:66","state":"expired","reserved":false},
{"scopeId":"s2","ip":"192.168.1.10","mac":"aa:bb:cc:00:11:77","state":"bound"}]}`
)

// TestMain : le faux Leazone écoute sur la boucle locale, refusée en vrai :
// contrôle LAN retiré, sauf dans TestHorsLAN.
func TestMain(m *testing.M) {
	controleLAN = nil
	os.Exit(m.Run())
}

// faux : faux serveur Leazone (TLS, certificat fait maison). Il refuse un
// autre jeton et toute méthode autre que GET. Sans /vlans (Leazone ancien).
func faux(t testing.TB, scopes, leases string) *httptest.Server {
	return fauxVLANs(t, scopes, leases, "")
}

// fauxVLANs : comme faux, avec la réponse de /vlans (vide : 404).
func fauxVLANs(t testing.TB, scopes, leases, vlans string) *httptest.Server {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+jeton {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/v1/dhcp/scopes":
			_, _ = w.Write([]byte(scopes))
		case "/api/v1/dhcp/leases":
			_, _ = w.Write([]byte(leases))
		case "/api/v1/vlans":
			if vlans == "" {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_, _ = w.Write([]byte(vlans))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func empreinte(srv *httptest.Server) string {
	h := sha256.Sum256(srv.Certificate().Raw)
	return hex.EncodeToString(h[:])
}

func points(b *metrics.Batch) map[string]float64 {
	out := map[string]float64{}
	for _, s := range b.Samples[:b.Len()] {
		k := s.Name
		for _, l := range s.Labels[:s.N] {
			k += "|" + l.Name + "=" + l.Value
		}
		out[k] = s.Value
	}
	return out
}

func TestReleveLeazone(t *testing.T) {
	srv := faux(t, etendues, baux)
	cfg := config.Leazone{Machine: "dhcp1", Adresse: srv.URL, Jeton: jeton, Empreinte: empreinte(srv)}
	b := metrics.NewBatch(16, nil)
	b.Reset(0)
	if err := Releve(context.Background(), cfg, b); err != nil {
		t.Fatal(err)
	}
	p := points(b)
	attendus := []string{
		"mirador_dhcp_etendue_info|reseau=192.168.20.0/24|nom=20 - Invités|vlan=20|debut=192.168.20.100|fin=192.168.20.199",
		// Préfixe ramené au réseau, VLAN null, fin illisible : vide.
		"mirador_dhcp_etendue_info|reseau=192.168.1.0/24|nom=LAN|vlan=|debut=192.168.1.100|fin=",
		// MAC en minuscules.
		"mirador_dhcp_bail_info|adresse=192.168.20.101|mac=aa:bb:cc:00:11:22|nom=telephone-de-paul|etendue=192.168.20.0/24|vlan=20|reserve=false",
		// Réservation (offert mais réservé) : gardée ; nom nettoyé, coupé à 64.
		"mirador_dhcp_bail_info|adresse=192.168.1.10|mac=aa:bb:cc:00:11:44|nom=imprimante du bureau avec un nom vraiment beaucoup trop long pou|etendue=192.168.1.0/24|vlan=|reserve=true",
		// Une adresse donnée dans la plage de 100 (SPEC § 409).
		"mirador_dhcp_etendue_prises|reseau=192.168.20.0/24|nom=20 - Invités",
	}
	if n := p["mirador_dhcp_etendue_adresses|reseau=192.168.20.0/24|nom=20 - Invités"]; n != 100 {
		t.Errorf("taille de la plage : %v", n)
	}
	for _, a := range attendus {
		if p[a] != 1 {
			t.Errorf("absent : %s", a)
		}
	}
	// Écartés : offert non réservé, expiré, MAC nulle, IP illisible, réseau
	// illisible, second bail de la même adresse.
	if len(p) != len(attendus)+1 {
		t.Errorf("%d séries (attendu %d) : %v", len(p), len(attendus)+1, p)
	}
}

// Liste nue (sans « items ») acceptée aussi.
func TestListeNue(t *testing.T) {
	srv := faux(t, `[{"id":"s1","name":"x","network":"10.0.0.0/24"}]`, `[]`)
	b := metrics.NewBatch(4, nil)
	b.Reset(0)
	if err := Releve(context.Background(), config.Leazone{Adresse: srv.URL, Jeton: jeton, Empreinte: empreinte(srv)}, b); err != nil {
		t.Fatal(err)
	}
	if b.Len() != 1 {
		t.Fatalf("%d séries", b.Len())
	}
}

// Erreurs : jamais le jeton dedans ; certificat différent de l'empreinte,
// jeton refusé, redirection non suivie, réponse trop grande, illisible.
func TestErreursSansJeton(t *testing.T) {
	ctx := context.Background()
	srv := faux(t, etendues, baux)
	redir := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, srv.URL+r.URL.Path, http.StatusFound)
	}))
	defer redir.Close()
	enorme := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"items":[`))
		ligne := []byte(`{"id":"s","name":"` + strings.Repeat("x", 1000) + `","network":"10.0.0.0/24"},`)
		for range tailleMaxReponse/len(ligne) + 10 {
			_, _ = w.Write(ligne)
		}
		_, _ = w.Write([]byte(`{}]}`))
	}))
	defer enorme.Close()
	illisible := faux(t, `{"items":{"pas":"une liste"}}`, baux)
	for nom, cas := range map[string]struct {
		cfg     config.Leazone
		attendu string
	}{
		"empreinte":  {config.Leazone{Adresse: srv.URL, Jeton: jeton, Empreinte: strings.Repeat("ab", 32)}, "empreinte épinglée"},
		"sans CA":    {config.Leazone{Adresse: srv.URL, Jeton: jeton}, "certificate"},
		"jeton":      {config.Leazone{Adresse: srv.URL, Jeton: "lz_autre_jetonrefuse0123456789", Empreinte: empreinte(srv)}, "jeton refusé"},
		"redirigé":   {config.Leazone{Adresse: redir.URL, Jeton: jeton, Empreinte: empreinte(redir)}, "HTTP 302"},
		"trop grand": {config.Leazone{Adresse: enorme.URL, Jeton: jeton, Empreinte: empreinte(enorme)}, "trop grande"},
		"illisible":  {config.Leazone{Adresse: illisible.URL, Jeton: jeton, Empreinte: empreinte(illisible)}, "illisible"},
		"chiffré":    {config.Leazone{Adresse: srv.URL, Jeton: config.PrefixeSecretChiffre + "jetondetest", Empreinte: empreinte(srv)}, "non déchiffré"},
	} {
		b := metrics.NewBatch(4, nil)
		b.Reset(0)
		err := Releve(ctx, cas.cfg, b)
		if err == nil || !strings.Contains(err.Error(), cas.attendu) {
			t.Errorf("%s : %v", nom, err)
			continue
		}
		if strings.Contains(err.Error(), "jetondetest") || strings.Contains(err.Error(), "jetonrefuse") {
			t.Errorf("%s : jeton dans l'erreur : %v", nom, err)
		}
		if b.Len() != 0 {
			t.Errorf("%s : %d séries malgré l'erreur", nom, b.Len())
		}
	}
}

// L'adresse réellement jointe doit être du LAN, même donnée par un nom
// (ici « localhost », la boucle locale).
func TestHorsLAN(t *testing.T) {
	controleLAN = config.ControleLAN
	defer func() { controleLAN = nil }()
	srv := faux(t, etendues, baux)
	adresse := strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)
	b := metrics.NewBatch(4, nil)
	err := Releve(context.Background(), config.Leazone{Adresse: adresse, Jeton: jeton, Empreinte: empreinte(srv)}, b)
	if err == nil || !strings.Contains(err.Error(), "hors du LAN refusée") {
		t.Fatalf("boucle locale acceptée : %v", err)
	}
}

// Tourner : un lot par relevé, instance = équipement, job="leazone", up.
func TestTourner(t *testing.T) {
	srv := faux(t, etendues, baux)
	ctx, fin := context.WithCancel(context.Background())
	var lots []*metrics.Batch
	Tourner(ctx, config.Leazone{Machine: "dhcp1", Adresse: srv.URL, Jeton: jeton, Empreinte: empreinte(srv)}, func(b *metrics.Batch) {
		lots = append(lots, b)
		fin()
	}, nil)
	if len(lots) != 1 {
		t.Fatalf("%d lots", len(lots))
	}
	b := lots[0]
	if fmt.Sprint(b.Common) != "[{instance dhcp1} {job leazone}]" || points(b)["up"] != 1 || b.Len() != 8 {
		t.Errorf("lot : %v %v", b.Common, points(b))
	}
}

// Coût : analyse de 500 baux et 30 étendues (réponses déjà reçues).
func BenchmarkAnalyse(b *testing.B) {
	var e, l []map[string]any
	for i := range 30 {
		e = append(e, map[string]any{"id": fmt.Sprint("s", i), "name": fmt.Sprint("Étendue ", i), "vlanId": i + 1,
			"network": fmt.Sprintf("10.0.%d.0/24", i), "rangeStart": fmt.Sprintf("10.0.%d.100", i), "rangeEnd": fmt.Sprintf("10.0.%d.250", i),
			"exclusions": []any{}, "usage": map[string]any{"size": 150, "used": 17}})
	}
	for i := range 500 {
		l = append(l, map[string]any{"scopeId": fmt.Sprint("s", i%30), "scopeName": "x", "vlanId": i%30 + 1,
			"ip": fmt.Sprintf("10.0.%d.%d", i%30, 100+i/30), "mac": fmt.Sprintf("AA:BB:CC:00:%02X:%02X", i/256, i%256),
			"clientId": "01aabbcc", "hostname": fmt.Sprint("poste-", i), "state": "bound", "starts": "2026-12-08T10:00:00Z",
			"ends": "2026-12-09T10:00:00Z", "circuitId": "", "remoteId": "", "giaddr": "", "reserved": i%10 == 0, "dnsName": nil})
	}
	be, _ := json.Marshal(map[string]any{"items": e})
	bl, _ := json.Marshal(map[string]any{"items": l})
	lot := metrics.NewBatch(600, nil)
	b.ReportAllocs()
	for b.Loop() {
		var et []Etendue
		var ba []Bail
		if err := lireListe(json.NewDecoder(strings.NewReader(string(be))), math.MaxInt, func(x Etendue) { et = append(et, x) }); err != nil {
			b.Fatal(err)
		}
		if err := lireListe(json.NewDecoder(strings.NewReader(string(bl))), math.MaxInt, func(x Bail) { ba = append(ba, x) }); err != nil {
			b.Fatal(err)
		}
		lot.Reset(0)
		Ajouter(lot, et, ba)
		if lot.Len() != 530 {
			b.Fatalf("%d séries", lot.Len())
		}
	}
}

// Cluster (SPEC § 164) : principal arrêté → lu sur le secours
// (mirador_leazone_serveur = 1, cause du principal envoyée) ; tous arrêtés
// → up = 0 et cause du principal.
func TestTournerSecours(t *testing.T) {
	secours := faux(t, etendues, baux)
	principal := faux(t, etendues, baux)
	adressePrincipal, empPrincipal := principal.URL, empreinte(principal)
	principal.Close() // en panne : connexion refusée
	cfg := config.Leazone{Machine: "dhcp1", Adresse: adressePrincipal, Jeton: jeton, Empreinte: empPrincipal,
		Secours: []config.LeazoneSecours{{Adresse: secours.URL, Empreinte: empreinte(secours)}}}
	ctx, fin := context.WithCancel(context.Background())
	var lots []*metrics.Batch
	Tourner(ctx, cfg, func(b *metrics.Batch) { lots = append(lots, b); fin() }, nil)
	if len(lots) != 1 {
		t.Fatalf("%d lots", len(lots))
	}
	p := points(lots[0])
	if p["up"] != 1 || p["mirador_leazone_serveur"] != 1 || p["mirador_releve_erreur|motif="+MotifRefuse] == 0 || lots[0].Len() != 9 {
		t.Errorf("lu sur le secours attendu : %v", p)
	}
	// Tous en panne : up=0 et cause du principal.
	secours.Close()
	ctx, fin = context.WithCancel(context.Background())
	lots = nil
	Tourner(ctx, cfg, func(b *metrics.Batch) { lots = append(lots, b); fin() }, nil)
	p = points(lots[0])
	if p["up"] != 0 || p["mirador_dhcp_bail_info|adresse=192.168.20.101|mac=aa:bb:cc:00:11:22|nom=telephone-de-paul|etendue=192.168.20.0/24|vlan=20|reserve=false"] != 0 {
		t.Errorf("tout en panne : %v", p)
	}
	trouve := false
	for k := range p {
		trouve = trouve || k == "mirador_releve_erreur|motif="+MotifRefuse
	}
	if !trouve {
		t.Errorf("cause du principal absente : %v", p)
	}
}

// Principal en état : le secours n'est jamais interrogé.
func TestPrincipalDAbord(t *testing.T) {
	principal := faux(t, etendues, baux)
	appels := 0
	secours := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { appels++ }))
	defer secours.Close()
	cfg := config.Leazone{Machine: "dhcp1", Adresse: principal.URL, Jeton: jeton, Empreinte: empreinte(principal),
		Secours: []config.LeazoneSecours{{Adresse: secours.URL, Empreinte: empreinte(secours)}}}
	ctx, fin := context.WithCancel(context.Background())
	var lots []*metrics.Batch
	Tourner(ctx, cfg, func(b *metrics.Batch) { lots = append(lots, b); fin() }, nil)
	p := points(lots[0])
	if appels != 0 || p["up"] != 1 || p["mirador_leazone_serveur"] != 0 || lots[0].Len() != 8 {
		t.Errorf("principal d'abord : %d appel(s) au secours, %v", appels, p)
	}
}

// VLAN du serveur (SPEC § 166) : une série par VLAN et par réseau de ses
// interfaces ; lien local, adresse seule, VLAN hors bornes et réseau en
// double écartés ; nom vide gardé vide.
func TestVLANs(t *testing.T) {
	const vlans = `{"items":[
{"id":"a","vlanId":40,"name":"Caméras","interfaces":[{"name":"vlan40","parent":"ens18","addresses":["192.168.40.251/24","fe80::be24:11ff:fe5d:a6af/64"],"dhcpEnabled":false}],"scopes":[]},
{"id":null,"vlanId":45,"name":"","interfaces":[{"name":"vlan45","addresses":["192.168.45.251/24","192.168.45.10/32"]}],"scopes":[]},
{"id":null,"vlanId":30,"name":"MAIN","interfaces":[{"name":"vlan30","addresses":["192.168.30.251/24","fdfd:9ce7:d5fe:4961:be24:11ff:fe5d:a6af/64"]}]},
{"id":null,"vlanId":46,"name":"double","interfaces":[{"name":"vlan46","addresses":["192.168.45.252/24"]}]},
{"id":null,"vlanId":5000,"name":"hors bornes","interfaces":[{"name":"x","addresses":["10.9.9.1/24"]}]}],
"untaggedScopes":[]}`
	srv := fauxVLANs(t, etendues, baux, vlans)
	cfg := config.Leazone{Machine: "dhcp1", Adresse: srv.URL, Jeton: jeton, Empreinte: empreinte(srv)}
	b := metrics.NewBatch(16, nil)
	b.Reset(0)
	if err := Releve(context.Background(), cfg, b); err != nil {
		t.Fatal(err)
	}
	p := points(b)
	attendus := []string{
		"mirador_dhcp_vlan_info|reseau=192.168.40.0/24|nom=Caméras|vlan=40",
		"mirador_dhcp_vlan_info|reseau=192.168.45.0/24|nom=|vlan=45",
		"mirador_dhcp_vlan_info|reseau=192.168.30.0/24|nom=MAIN|vlan=30",
		"mirador_dhcp_vlan_info|reseau=fdfd:9ce7:d5fe:4961::/64|nom=MAIN|vlan=30",
	}
	n := 0
	for k := range p {
		if strings.HasPrefix(k, "mirador_dhcp_vlan_info") {
			n++
		}
	}
	for _, a := range attendus {
		if p[a] != 1 {
			t.Errorf("absent : %s", a)
		}
	}
	if n != len(attendus) {
		t.Errorf("%d séries VLAN (attendu %d) : %v", n, len(attendus), p)
	}
	// Étendues et baux toujours là.
	if p["mirador_dhcp_etendue_info|reseau=192.168.20.0/24|nom=20 - Invités|vlan=20|debut=192.168.20.100|fin=192.168.20.199"] != 1 {
		t.Error("étendues perdues avec /vlans")
	}
}

// Coût (SPEC § 166) : 100 VLAN de 2 adresses chacun (réponse déjà reçue).
func BenchmarkVLANs(b *testing.B) {
	var items []map[string]any
	for i := range 100 {
		items = append(items, map[string]any{"id": nil, "vlanId": i + 1, "name": fmt.Sprint("VLAN ", i+1),
			"interfaces": []any{map[string]any{"name": fmt.Sprint("vlan", i+1), "parent": "ens18", "dhcpEnabled": false,
				"addresses": []string{fmt.Sprintf("10.%d.0.251/24", i), "fe80::1/64"}}}, "scopes": []any{}})
	}
	brut, _ := json.Marshal(map[string]any{"items": items, "untaggedScopes": []any{}})
	lot := metrics.NewBatch(128, nil)
	b.ReportAllocs()
	for b.Loop() {
		var v []VLAN
		if err := lireListe(json.NewDecoder(strings.NewReader(string(brut))), math.MaxInt, func(x VLAN) { v = append(v, x) }); err != nil {
			b.Fatal(err)
		}
		lot.Reset(0)
		AjouterVLANs(lot, v)
		if lot.Len() != 100 {
			b.Fatalf("%d séries", lot.Len())
		}
	}
}
