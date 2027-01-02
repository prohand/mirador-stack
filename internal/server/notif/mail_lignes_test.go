// SPDX-License-Identifier: GPL-3.0-or-later

package notif

import (
	"bytes"
	"io"
	"mime"
	"mime/quotedprintable"
	"net/mail"
	"strings"
	"testing"
	"time"
)

// Une ligne trop longue (liste de 300 machines) était refusée ou coupée au
// milieu d'un mot par des serveurs de mail (998 octets au plus par ligne).
func TestMailLignesLongues(t *testing.T) {
	corps := "Alerte sur " + strings.Repeat("écran-é=1, ", 400) + "\nFin : 50 %\n.\nAprès le point"
	var b bytes.Buffer
	ecrireMail(&b, "mirador@exemple.org", []string{"<a@exemple.org>"}, "mail.exemple.org", "Accès refusé", corps, time.Date(2027, 1, 2, 9, 0, 0, 0, time.UTC))
	for l := range strings.SplitSeq(b.String(), "\r\n") {
		if len(l) > 200 || strings.ContainsAny(l, "\r\n") {
			t.Fatalf("ligne de %d octets : %.80q", len(l), l)
		}
	}
	m, err := mail.ReadMessage(&b)
	if err != nil {
		t.Fatal(err)
	}
	lu, err := io.ReadAll(quotedprintable.NewReader(m.Body))
	if err != nil || strings.ReplaceAll(string(lu), "\r\n", "\n") != corps+"\n" {
		t.Errorf("corps relu : %.120q… %v", lu, err)
	}
	if s, err := new(mime.WordDecoder).DecodeHeader(m.Header.Get("Subject")); err != nil || s != "Accès refusé" {
		t.Errorf("sujet %q %v", s, err)
	}
}
