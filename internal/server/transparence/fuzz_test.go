// SPDX-License-Identifier: GPL-3.0-or-later

package transparence

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

// reponseFixe : ce que répondrait le service, quelle que soit la question.
type reponseFixe []byte

func (b reponseFixe) RoundTrip(q *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(b)), Request: q}, nil
}

// FuzzEmissions : réponse abîmée de Cert Spotter (SPEC § 554).
func FuzzEmissions(f *testing.F) {
	f.Add([]byte(`[{"id":"12","dns_names":["www.example.org","*.example.org","autre.test"],"issuer":{"friendly_name":"Let's Encrypt","name":"C=US, O=Let's Encrypt"},"not_before":"2027-01-10T00:00:00Z","not_after":"2027-04-10T00:00:00Z"}]`))
	f.Add([]byte(`[{"id":"18446744073709551616"}]`))
	f.Add([]byte(`[null,{"id":"1","issuer":null,"dns_names":null}]`))
	f.Fuzz(func(t *testing.T, b []byte) {
		s := &Suivi{Client: &http.Client{Transport: reponseFixe(b)}, URL: "https://ct.example"}
		l, err := s.demander(t.Context(), "example.org", "")
		if err != nil {
			return
		}
		le := time.Unix(1_800_000_000, 0)
		x := Domaine{Appris: le.Unix()}
		x.ajouter("example.org", l, le)
		if len(x.Nouveaux) > maxNouveaux || len(x.Noms) > maxNoms {
			t.Fatalf("trop : %d %d", len(x.Nouveaux), len(x.Noms))
		}
		for _, n := range x.Noms {
			if n != "example.org" && !strings.HasSuffix(n, ".example.org") {
				t.Fatalf("nom d'un autre domaine : %q", n)
			}
		}
		if _, err := json.Marshal(x); err != nil {
			t.Fatal(err)
		}
	})
}
