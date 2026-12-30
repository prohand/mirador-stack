// SPDX-License-Identifier: GPL-3.0-or-later

package cve

import (
	"bytes"
	"io"
	"net/http"
	"slices"
	"testing"
)

// reponseFixe : ce que répondrait le service, quelle que soit la question.
type reponseFixe []byte

func (b reponseFixe) RoundTrip(q *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(b)), Request: q}, nil
}

// FuzzOSV : réponses abîmées d'OSV et de la CISA (SPEC § 554).
func FuzzOSV(f *testing.F) {
	f.Add([]byte(`{"results":[{"vulns":[{"id":"DEBIAN-CVE-2024-0727"},{"id":"DSA-1"}]},{"next_page_token":"x"}]}`))
	f.Add([]byte(`{"severity":[{"type":"CVSS_V3","score":"CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:C/C:H/I:H/A:H"},{"type":"Ubuntu","score":"medium"}],"affected":[{"ecosystem_specific":{"urgency":"high**"}},null]}`))
	f.Add([]byte(`{"catalogVersion":"2026.12.30","vulnerabilities":[{"cveID":"CVE-2024-0727","dateAdded":"2026-01-02","knownRansomwareCampaignUse":"Known"}]}`))
	f.Fuzz(func(t *testing.T, b []byte) {
		s := &Suivi{Client: &http.Client{Transport: reponseFixe(b)}}
		k := Cle{Ecosysteme: "Debian:12", Paquet: "openssl", Avant: "1", Apres: "2"}
		corrigees, _, err := s.demanderLot(t.Context(), []Cle{k})
		if err == nil {
			for _, id := range corrigees[k] {
				if cveDe(id) == "" {
					t.Fatalf("pas une CVE : %q", id)
				}
			}
		}
		var d detailOSV
		if s.lire(t.Context(), "/v1/vulns/CVE-2024-0727", &d) == nil {
			if g, note := graviteDe(d); note < 0 || note > 10 || !slices.Contains([]string{"", Faible, Moyenne, Haute, Critique}, g) {
				t.Fatalf("gravité %q, note %v", g, note)
			}
		}
		if l, err := s.telechargerExploitees(t.Context()); err == nil {
			if len(l.Failles) == 0 || len(l.Failles) > maxExploitees || len(l.Version) > 32 {
				t.Fatalf("liste acceptée : %+v", l)
			}
		}
	})
}

// FuzzCVSS : la note reste entre 0 et 10, au dixième.
func FuzzCVSS(f *testing.F) {
	f.Add("CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H")
	f.Add("CVSS:3.0/AV:P/AC:H/PR:H/UI:R/S:C/C:N/I:N/A:L")
	f.Fuzz(func(t *testing.T, v string) {
		n, ok := ScoreCVSS3(v)
		if n < 0 || n > 10 || !ok && n != 0 {
			t.Fatalf("%q : %v %v", v, n, ok)
		}
	})
}
