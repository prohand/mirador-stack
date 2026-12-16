// SPDX-License-Identifier: GPL-3.0-or-later

package notif

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/alertes"
)

// Bouton « Ouvrir » refusé par Telegram (adresse privée) : le message part
// quand même, sans le lien mais avec « Acquitter » (SPEC § 224.14).
func TestBoutonLienRefuse(t *testing.T) {
	var envois []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		envois = append(envois, string(b))
		if strings.Contains(string(b), `"url"`) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"ok":false,"description":"Bad Request: BUTTON_URL_INVALID"}`)
			return
		}
		_, _ = io.WriteString(w, `{"ok":true,"result":{}}`)
	}))
	defer srv.Close()
	tg := &telegram{api: srv.URL, jeton: "jeton-de-test", chat: "-1001234", acquitter: true, client: srv.Client()}
	a := alertes.Alerte{ID: 7, Regle: "CpuEleve", Gravite: alertes.Critique, Etat: alertes.Active}
	m := &Message{Le: time.Now(), Gravite: alertes.Critique, Type: TypeAlerte, Actives: []alertes.Alerte{a}}
	if err := tg.Envoyer(context.Background(), m, Mise{Lien: "http://192.168.1.10:8443"}); err != nil {
		t.Fatal(err)
	}
	if len(envois) != 2 {
		t.Fatalf("%d envoi(s), 2 attendus", len(envois))
	}
	var corps struct {
		Clavier struct {
			Lignes [][]map[string]string `json:"inline_keyboard"`
		} `json:"reply_markup"`
	}
	if err := json.Unmarshal([]byte(envois[1]), &corps); err != nil {
		t.Fatal(err)
	}
	if len(corps.Clavier.Lignes) != 1 || len(corps.Clavier.Lignes[0]) != 2 || corps.Clavier.Lignes[0][1]["callback_data"] != "sil:7" {
		t.Errorf("clavier du 2e envoi : %v", corps.Clavier.Lignes)
	}
}
