// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"mirador-stack/internal/server/cyber"
	"mirador-stack/internal/server/malveillants"
)

// Listes publiques (SPEC § 356) : réglage coché, téléchargées, montrées dans
// les pages, puis effacées une fois le réglage décoché.
func TestListesMalveillantes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprintln(w, "203.0.113.7") }))
	defer srv.Close()
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "web1")
	l := &malveillants.Liste{Dossier: t.TempDir(), Client: srv.Client(), Journal: b.c.journal, Sources: []malveillants.Source{{Cle: "a", Nom: "Liste A", URL: srv.URL}}}
	b.c.opt.Malveillants = l
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(c, "/cybersecurity")
	pageContient(t, corps, []string{`value="module|malveillants"`}, nil)
	regler := func(v url.Values) {
		t.Helper()
		v.Set("csrf", b.csrf(c, "/settings/features"))
		b.post(c, "/settings/features", v)
	}
	regler(url.Values{"action": {"fonctions"}, "malveillants": {"on"}})
	if !b.c.MalveillantsActif() {
		t.Fatal("réglage pas gardé")
	}
	_, corps, _ = b.get(c, "/settings/features")
	pageContient(t, corps, []string{"pas encore téléchargée", `id="malveillants-detail"`}, nil)
	regler(url.Values{"action": {"malveillants"}})
	if !b.c.MalveillantsActif() {
		t.Error("« Télécharger maintenant » a changé les réglages")
	}
	l.Tour(t.Context(), time.Now(), b.c.MalveillantsActif())
	m := b.h.maintenant()
	e := &cyber.Evenements{DB: b.c.db, Journal: b.c.journal}
	e.Noter(cyber.Evenement{Type: cyber.SSHOK, Machine: "web1", Adresse: "203.0.113.7", Compte: "bob", Dernier: m})
	e.Ecrire(t.Context(), m)
	if _, err := b.c.db.Exec(`INSERT INTO ssh_adresses(machine, adresse, utilisateur, premiere, derniere) VALUES ('web1', '203.0.113.7', 'bob · publickey', ?1, ?1)`, m.Unix()); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"/cybersecurity?vue=chronologie", "/cybersecurity?vue=connexions", "/address?ip=203.0.113.7"} {
		_, corps, _ = b.get(c, p)
		pageContient(t, corps, []string{">malveillante</span>"}, nil)
	}
	_, corps, _ = b.get(c, "/settings/features")
	pageContient(t, corps, []string{">à jour</span>"}, nil)
	regler(url.Values{"action": {"fonctions"}})
	if l.Actives() || b.c.MalveillantsActif() {
		t.Error("listes gardées")
	}
}
