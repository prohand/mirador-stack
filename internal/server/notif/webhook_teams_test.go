// SPDX-License-Identifier: GPL-3.0-or-later

package notif

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/alertes"
)

// SPEC § 167 : formats Microsoft Teams (carte adaptative) et Pushover
// (formulaire, clés dans le corps).
func TestWebhookTeamsPushover(t *testing.T) {
	var corps, typeCorps, auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		corps, typeCorps, auth = string(b), r.Header.Get("Content-Type"), r.Header.Get("Authorization")
	}))
	defer srv.Close()
	t0 := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	a := alerte(7, "DisquePresquePlein", "critical", "nas", t0.Add(-time.Hour), "mountpoint", "/")
	a.Resume = "voir [ici](https://piege.exemple) "
	m := &Message{Le: t0, Type: TypeAlerte, Gravite: "critical", Nouvelles: 1, Actives: []alertes.Alerte{a}}

	// Teams.
	wh := &webhook{url: srv.URL + "/workflows/x", format: FormatTeams, client: clientHTTP(true), prive: true}
	if err := wh.Envoyer(context.Background(), m, Mise{}); err != nil {
		t.Fatal(err)
	}
	var carte struct {
		Type        string
		Attachments []struct {
			ContentType string
			Content     struct {
				Type string
				Body []struct{ Text, Color string }
			}
		}
	}
	if err := json.Unmarshal([]byte(corps), &carte); err != nil {
		t.Fatal(err)
	}
	if carte.Type != "message" || len(carte.Attachments) != 1 || carte.Attachments[0].ContentType != "application/vnd.microsoft.card.adaptive" ||
		carte.Attachments[0].Content.Type != "AdaptiveCard" || len(carte.Attachments[0].Content.Body) != 2 {
		t.Fatalf("carte Teams : %s", corps)
	}
	b := carte.Attachments[0].Content.Body
	if b[0].Color != "Attention" || !strings.Contains(b[0].Text, "Disque presque plein") || strings.Contains(b[1].Text, "](") {
		t.Errorf("Teams : titre %q, texte %q (faux lien non cassé ?)", b[0].Text, b[1].Text)
	}

	// Pushover : formulaire, jeton et clé dans le corps, jamais en en-tête.
	wp := Webhook{Actif: true, URL: "https://api.pushover.net/1/messages.json", Format: FormatPushover, Secret: "mauvais"}
	if err := wp.valider(); err == nil {
		t.Error("secret Pushover mal formé accepté")
	}
	wp.Secret = strings.Repeat("a", 30) + ":" + strings.Repeat("u", 30)
	if err := wp.valider(); err != nil {
		t.Error(err)
	}
	if err := (&Webhook{Format: FormatPushover, URL: "https://api.pushover.net/1/autre"}).valider(); err == nil {
		t.Error("adresse Pushover sans /messages.json acceptée")
	}
	wh = &webhook{url: srv.URL + "/1/messages.json", format: FormatPushover, secret: wp.Secret, client: clientHTTP(true), prive: true}
	if err := wh.Envoyer(context.Background(), m, Mise{}); err != nil {
		t.Fatal(err)
	}
	v, err := url.ParseQuery(corps)
	if err != nil || typeCorps != "application/x-www-form-urlencoded" || auth != "" {
		t.Fatalf("Pushover : %v %q %q", err, typeCorps, auth)
	}
	if v.Get("token") != strings.Repeat("a", 30) || v.Get("user") != strings.Repeat("u", 30) || v.Get("priority") != "1" ||
		!strings.Contains(v.Get("title"), "Disque presque plein") || v.Get("message") == "" || len([]rune(v.Get("message"))) > 1024 {
		t.Errorf("Pushover : %v", v)
	}
}
