// SPDX-License-Identifier: GPL-3.0-or-later

package domaines

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"testing"
	"time"
	"unicode/utf8"
)

// reponseFixe : ce que répondrait le service, quelle que soit la question.
type reponseFixe []byte

func (b reponseFixe) RoundTrip(q *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(b)), Request: q}, nil
}

// FuzzRDAP : réponse abîmée d'un registre (SPEC § 554). Ni plantage, ni texte
// sans fin, et ce qui est gardé en base se relit.
func FuzzRDAP(f *testing.F) {
	f.Add([]byte(`{"events":[{"eventAction":"expiration","eventDate":"2027-03-01T00:00:00Z"},{"eventAction":"registration","eventDate":"2010-01-01T00:00:00Z"}],
		"status":["client transfer prohibited"],"entities":[{"roles":["registrar"],"publicIds":[{"type":"IANA Registrar ID","identifier":"433"}],"vcardArray":["vcard",[["version",{},"text","4.0"],["fn",{},"text","OVH"]]]}]}`))
	f.Add([]byte(`{"events":null,"status":{"a":1},"entities":[{"roles":["registrar"],"vcardArray":["vcard",[["fn",{},"text",7],[]]]},null,3]}`))
	f.Add([]byte(`{"services":[[["org"],["https://rdap.example/"]],[[],[]],[["fr"]]]}`))
	f.Fuzz(func(t *testing.T, b []byte) {
		s := &Suivi{Client: &http.Client{Transport: reponseFixe(b)}, Maintenant: func() time.Time { return time.Unix(1_800_000_000, 0) }}
		_, _ = s.serveur(t.Context(), "example.org") // annuaire de l'IANA
		s.serveurs, s.annuaireLe = map[string]string{"org": "https://rdap.example/"}, s.Maintenant()
		_, r, _ := s.lire(t.Context(), "example.org")
		if r == nil {
			return
		}
		avant := Registre{Bureau: "OVH", BureauID: "433", Etats: []string{"client transfer prohibited"}}
		x := r.comparer(avant, true, s.Maintenant())
		if len(x.Etats) > maxEtats || utf8.RuneCountInString(x.Bureau) > 101 || len(x.Changements) > maxChangements {
			t.Fatalf("trop long : %+v", x)
		}
		_, _, _ = x.Recents(), x.Verrouille(), x.Suspendu()
		g, err := json.Marshal(x)
		var y Registre
		if err != nil || json.Unmarshal(g, &y) != nil {
			t.Fatalf("illisible une fois gardé : %s %v", g, err)
		}
	})
}
