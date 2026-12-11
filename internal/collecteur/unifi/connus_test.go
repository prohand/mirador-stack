// SPDX-License-Identifier: GPL-3.0-or-later

package unifi

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/agent/metrics"
)

// connus : réponse de « rest/user » du faux contrôleur : un appareil hors
// ligne nommé (l'aspirateur), un client sans nom, un client nommé connecté.
const connus = `{"meta":{"rc":"ok"},"data":[
{"_id":"1","mac":"8c:51:09:00:00:58","name":"Aspirateur Robot","oui":"IEEE Registration Authority","is_wired":false,"noted":true},
{"_id":"2","mac":"bb:09","hostname":"sans-alias"},
{"_id":"3","mac":"bb:03","name":"Imprimante bureau","noted":true}]}`

var (
	appelsConnus  atomic.Int32 // lectures de « rest/user » par le faux contrôleur
	connusEnPanne atomic.Bool  // « rest/user » répond HTTP 500
)

// connusDuLot : séries mirador_unifi_client_connu du lot (nom → MAC).
func connusDuLot(b *metrics.Batch) map[string]string {
	out := map[string]string{}
	for k := range points(b) {
		if !strings.HasPrefix(k, "mirador_unifi_client_connu|") {
			continue
		}
		var nom, mac string
		for _, champ := range strings.Split(k, "|")[1:] {
			if v, ok := strings.CutPrefix(champ, "name="); ok {
				nom = v
			}
			if v, ok := strings.CutPrefix(champ, "mac="); ok {
				mac = v
			}
		}
		out[nom] = mac
	}
	return out
}

// SPEC § 187 : les clients connus nommés (connectés ou non) sont envoyés,
// sans les clients sans alias ; la liste n'est relue qu'après rythmeConnus ;
// une erreur sur « rest/user » ne fait pas échouer le relevé.
func TestClientsConnus(t *testing.T) {
	appelsConnus.Store(0)
	connusEnPanne.Store(false)
	t.Cleanup(func() { connusEnPanne.Store(false) })
	srv := controleur(t, true)
	cfg := config.UniFi{Machine: "unifi", Adresse: srv.URL, Empreinte: empreinte(srv), CleAPI: "cle-api-de-test-0123456789"}
	c := Nouveau(cfg)
	releve := func() *metrics.Batch {
		b := metrics.NewBatch(64, nil)
		b.Reset(0)
		if err := c.Releve(context.Background(), b); err != nil {
			t.Fatal(err)
		}
		return b
	}
	n := connusDuLot(releve())
	if len(n) != 2 || n["Aspirateur Robot"] != "8c:51:09:00:00:58" || n["Imprimante bureau"] != "bb:03" {
		t.Fatalf("clients connus : %v", n)
	}
	// Deuxième relevé : liste gardée, pas relue, toujours envoyée.
	if n := connusDuLot(releve()); len(n) != 2 || appelsConnus.Load() != 1 {
		t.Fatalf("2e relevé : %v, %d lectures", n, appelsConnus.Load())
	}
	// Liste trop ancienne et contrôleur en panne sur « rest/user » : relevé
	// réussi, ancienne liste gardée.
	for s, v := range c.connus {
		v.le = v.le.Add(-rythmeConnus - time.Second)
		c.connus[s] = v
	}
	connusEnPanne.Store(true)
	if n := connusDuLot(releve()); len(n) != 2 || appelsConnus.Load() != 2 {
		t.Fatalf("en panne : %v, %d lectures", n, appelsConnus.Load())
	}
	// Premier relevé d'un collecteur neuf avec la panne : rien, sans erreur.
	c = Nouveau(cfg)
	if n := connusDuLot(releve()); len(n) != 0 {
		t.Fatalf("panne au premier relevé : %v", n)
	}
}

// Bornes : seuls les éléments nommés sont gardés, au plus maxConnus.
func TestClientsConnusBornes(t *testing.T) {
	var sb strings.Builder
	sb.WriteString(`{"data":[`)
	for i := range maxConnus + 500 {
		if i > 0 {
			sb.WriteString(",")
		}
		sb.WriteString(`{"mac":"aa:bb:cc:00:00:01","name":"n"},{"mac":"aa:bb:cc:00:00:02"}`)
	}
	sb.WriteString(`]}`)
	var l []ClientConnu
	if err := lireData(json.NewDecoder(strings.NewReader(sb.String())), &l, maxConnusLus, func(u ClientConnu) bool { return u.Nom != "" }); err != nil {
		t.Fatal(err)
	}
	if len(l) != maxConnus+500 {
		t.Fatalf("gardés : %d", len(l))
	}
	b := metrics.NewBatch(64, nil)
	b.Reset(0)
	Ajouter(b, "default", Donnees{Connus: l})
	if b.Len() != maxConnus {
		t.Fatalf("séries : %d, attendu %d", b.Len(), maxConnus)
	}
}

// Coût d'une lecture de « rest/user » (SPEC § 187) : 5 000 clients connus
// (≈ 1 Mio de JSON), dont 2 000 nommés gardés.
func BenchmarkClientsConnus(b *testing.B) {
	var sb strings.Builder
	sb.WriteString(`{"data":[`)
	for i := range 5000 {
		if i > 0 {
			sb.WriteString(",")
		}
		nom := ""
		if i%5 < 2 {
			nom = `"name":"Appareil nommé",`
		}
		sb.WriteString(`{"_id":"5f0000000000000000000000",` + nom + `"mac":"aa:bb:cc:00:00:01","oui":"Fabricant","hostname":"hote","is_wired":false,"first_seen":1700000000,"last_seen":1765000000,"usergroup_id":"","noted":true}`)
	}
	sb.WriteString(`]}`)
	corps := sb.String()
	b.SetBytes(int64(len(corps)))
	b.ReportAllocs()
	for b.Loop() {
		var l []ClientConnu
		if err := lireData(json.NewDecoder(strings.NewReader(corps)), &l, maxConnusLus, func(u ClientConnu) bool { return u.Nom != "" }); err != nil || len(l) != 2000 {
			b.Fatal(err, len(l))
		}
	}
}
