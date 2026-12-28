// SPDX-License-Identifier: GPL-3.0-or-later

package messagerie

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/base"
	"mirador-stack/internal/server/secrets"
)

// Défauts trouvés à la relecture (SPEC § 383).

const refusSMTP = "auth-worker(154): conn unix:auth-worker (pid=153,uid=401): auth-worker<18>: lua(alice@example.org,198.51.100.9): Password mismatch (SHA1 of given password: 000000)"

// Mot de passe volé et utilisé pour envoyer : les refus (Dovecot) et la
// réussite (Postfix) arrivent dans la même lecture.
func TestVolParSMTP(t *testing.T) {
	f, s, regler := banc(t)
	regler(Reglage{Adresse: "essai", Cle: cleEssai})
	t0 := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	T := t0.Unix()
	var refus []MotRefuse // pour le direct (SPEC § 510) : une fois chacun
	s.ApresRefus = func(r MotRefuse) { refus = append(refus, r) }
	f.rangement(T-3*86400, "imap-login: Login: user=<alice@example.org>, method=PLAIN, rip=203.0.113.50, session=<x>")
	if err := s.Tour(t.Context(), t0, true); err != nil {
		t.Fatal(err)
	}
	for i := range int64(4) {
		f.rangement(T+i, refusSMTP)
	}
	f.ligne(T+10, "4BCD12EF: client=unknown[198.51.100.9], sasl_method=PLAIN, sasl_username=alice@example.org")
	if err := s.Tour(t.Context(), t0.Add(time.Minute), true); err != nil {
		t.Fatal(err)
	}
	if l, err := s.Suspects(t.Context(), t0.Add(-time.Hour)); err != nil || len(l) != 1 || l[0].IP != "198.51.100.9" || l[0].Service != "smtp" {
		t.Errorf("%+v %v", l, err)
	}
	if err := s.Tour(t.Context(), t0.Add(2*time.Minute), true); err != nil {
		t.Fatal(err)
	}
	if len(refus) != 4 || refus[0].IP != "198.51.100.9" || refus[0].Le.Unix() != T {
		t.Errorf("refus annoncés : %+v", refus)
	}
}

// Des lignes mal datées ne cachent pas les autres.
func TestLignesMalDatees(t *testing.T) {
	f, s, regler := banc(t)
	regler(Reglage{Adresse: "essai", Cle: cleEssai})
	t0 := time.Now().Add(-time.Hour).Truncate(time.Second)
	T := t0.Unix()
	mal := func(t int64) {
		f.ligne(t, "4BCD0000: to=<x@example.net>, x")
		f.postfix[len(f.postfix)-1]["program"] = "postfix/postqueue"
	}
	un := func(i int) {
		f.ligne(T+int64(i), fmt.Sprintf("4BCD%04X: client=mx.example.com[192.0.2.25]", i))
	}
	un(1)
	if err := s.Tour(t.Context(), t0, true); err != nil {
		t.Fatal(err)
	}
	for i := 2; i <= 500; i++ {
		if i == 201 {
			mal(T - 3600) // la plus vieille d'une page de 300
		}
		un(i)
	}
	f.ligne(time.Now().Unix()+7200, "4BCDFFFF: client=mx.example.com[192.0.2.25]") // le futur
	mal(time.Now().Unix() + 3600)
	compter := func(voulu int) {
		t.Helper()
		var n int
		if err := s.DB.QueryRow(`SELECT count(*) FROM messages`).Scan(&n); err != nil || n != voulu {
			t.Errorf("%d messages, voulu %d (%v)", n, voulu, err)
		}
	}
	if err := s.Tour(t.Context(), t0.Add(10*time.Minute), true); err != nil {
		t.Fatal(err)
	}
	compter(500)
	un(501)
	if err := s.Tour(t.Context(), t0.Add(20*time.Minute), true); err != nil {
		t.Fatal(err)
	}
	compter(501)
}

// Un inconnu qui choisit son numéro de message ou son nom de compte n'imite
// pas une autre ligne.
func TestLignesImitees(t *testing.T) {
	for m, ok := range map[string]bool{
		refusSMTP: true,
		"auth: lua(alice@example.org,198.51.100.9,<AbC>): unknown user":                                                      true,
		"lmtp(a@example.org)<1><b>: sieve: msgid=<lua(alice@example.org,198.51.100.9): Password mismatch@x>: stored mail":    false,
		"auth-worker(1): Error: lua(x,1.2.3.4): autre":                                                                       false,
		"imap(a@example.org)<1><b>: copy: box=INBOX, msgid=<auth: lua(alice@example.org,198.51.100.9): Password mismatch@x>": false,
	} {
		if _, x := refusDovecot(ligneLog{Message: m}); x != ok {
			t.Errorf("%v : %s", x, m)
		}
	}
	for m, ok := range map[string]bool{
		"[61]: SOGoRootPage successful login from '203.0.113.50' for user 'alice@example.org' - expire = -1  grace = -1":                                                     true,
		"[61]: <0x0x55dc[SOGoRootPage]> successful login from '203.0.113.50, 172.22.1.1' for user 'alice@example.org' - expire = -1":                                         true,
		"[61]: SOGoRootPage Login from '198.51.100.9' for user 'x SOGoRootPage successful login from '198.51.100.9' for user 'alice@example.org'' might not have worked - x": false,
	} {
		if reWebmail.MatchString(m) != ok {
			t.Errorf("%v : %s", !ok, m)
		}
	}
}

// Quelqu'un qui écrit au nom de la surveillance de mailcow se voit.
func TestFausseSurveillance(t *testing.T) {
	f, s, regler := banc(t)
	regler(Reglage{Adresse: "essai", Cle: cleEssai})
	t0 := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	f.ligne(t0.Unix(), "4BCD12EF: client=x[192.0.2.66]")
	f.ligne(t0.Unix(), "4BCD12EF: message-id=<a@b>")
	f.ligne(t0.Unix(), "4BCD12EF: from=<watchdog@localhost>, size=1, nrcpt=1 (queue active)")
	f.ligne(t0.Unix(), "4BCD12EF: to=<alice@example.org>, relay=dovecot, delay=0, delays=0/0/0/0, dsn=2.0.0, status=sent (250 Saved)")
	if err := s.Tour(t.Context(), t0, true); err != nil {
		t.Fatal(err)
	}
	if x := resume(t, s, Filtre{}); x != "livre watchdog@localhost>alice@example.org sent [4BCD12EF]" {
		t.Error(x)
	}
}

// Stalwart : un événement bizarre, et les mêmes renvoyés avec d'autres.
func TestEnvoisStalwart(t *testing.T) {
	_, s, regler := banc(t)
	regler(Reglage{Genre: Stalwart, Adresse: "https://mail.example.org", Cle: cleEssai})
	t0 := time.Date(2026, 12, 25, 20, 30, 0, 0, time.UTC)
	ev := func(id, compte string) string {
		return `{"id":"` + id + `","createdAt":"2026-12-25T20:29:00Z","type":"auth.failed","data":{"remoteIp":"203.0.113.8","accountName":"` + compte + `"}}`
	}
	bizarre := `{"id":"9","createdAt":"2026-12-25T20:29:00Z","type":"auth.failed","data":{"domain":["a","b"]}}`
	for _, l := range [][]string{{ev("1", "a")}, {ev("1", "a"), bizarre, ev("2", "b")}, {ev("2", "b")}, {ev("3", "b")}} {
		c := []byte(`{"events":[` + strings.Join(l, ",") + `]}`)
		if err := s.Recevoir(t.Context(), t0, "s", Signer("s", c), c); err != nil {
			t.Fatal(err)
		}
		s.mem = memoire{} // redémarrage
	}
	if _, n, err := s.EchecsCnx(t.Context(), t0.Add(-time.Hour), 9); n != 3 || err != nil {
		t.Error(n, err)
	}
	if err := purger(t.Context(), s.DB, t0.AddDate(0, 0, 4), 7); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := s.DB.QueryRow(`SELECT count(*) FROM evenements`).Scan(&n); n != 0 || err != nil {
		t.Error("déjà reçus, pas oubliés :", n, err)
	}
}

// Pic d'envoi quand les messages ne sont gardés qu'un jour.
func TestPicGardeCourte(t *testing.T) {
	_, s, regler := banc(t)
	regler(Reglage{Adresse: "essai", Cle: cleEssai, Jours: 1})
	t0 := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	_ = s.Tour(t.Context(), t0.AddDate(0, 0, -5), true)
	if _, err := s.DB.Exec(`INSERT INTO messages(id, t, compte, etat, sens, nb_dest) VALUES (1, ?, 'alice@example.org', 'livre', 'envoye', 500)`, t0.Unix()-60); err != nil {
		t.Fatal(err)
	}
	if l, err := s.Pics(t.Context(), t0); err != nil || len(l) != 1 {
		t.Errorf("%+v %v", l, err)
	}
	if l, _ := s.Pics(t.Context(), t0.AddDate(0, 0, -4)); len(l) != 0 {
		t.Errorf("sans recul : %+v", l)
	}
}

// Un serveur qui ne répond plus se retire tout de suite, sans figer la page.
// Et ses domaines sont encore connus après un redémarrage.
func TestServeurLent(t *testing.T) {
	_, un, _ := banc(t)
	d := t.TempDir()
	bloque, arrive := make(chan struct{}), make(chan struct{}, 9)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		arrive <- struct{}{}
		select {
		case <-bloque:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(bloque)
	p := &Parc{Reglages: un.Reglages, Cle: un.Cle, Journal: slog.New(slog.DiscardHandler), HTTP: srv.Client(),
		Base:    func(id string) (*sql.DB, error) { return base.Ouvrir(filepath.Join(d, "mail-"+id+".db")) },
		Effacer: func(string) error { return nil }}
	t.Cleanup(func() { _ = p.Fermer() })
	regler := func(v string) {
		if _, err := p.Reglages.Exec(`INSERT OR REPLACE INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, ?, 0, 'test')`, CleReglage, v); err != nil {
			t.Fatal(err)
		}
	}
	k, _ := secrets.Chiffrer(p.Cle, UsageCle("1"), cleEssai)
	b, _ := json.Marshal([]Reglage{{ID: "1", Genre: Mailcow, Nom: "lent", Adresse: srv.URL, Cle: k}})
	regler(string(b))
	if err := p.Synchroniser(t.Context()); err != nil {
		t.Fatal(err)
	}
	s := p.Un("1")
	s.retenirDomaines(t.Context(), map[string]CleDKIM{"example.org": {"dkim", "MIIB"}})
	if _, err := s.DB.Exec(`INSERT INTO lecture VALUES ('serveur', ?)`, srv.URL); err != nil {
		t.Fatal(err)
	}
	if err := p.Fermer(); err != nil {
		t.Fatal(err)
	}
	if err := p.Synchroniser(t.Context()); err != nil {
		t.Fatal(err)
	}
	if s = p.Un("1"); len(p.ClesDKIM()) != 1 {
		t.Error("domaines oubliés au redémarrage")
	}
	fini := make(chan error)
	go func() { fini <- s.Tour(context.Background(), time.Now(), true) }()
	<-arrive
	if len(p.ClesDKIM()) != 1 {
		t.Error("domaines oubliés à la première lecture")
	}
	regler(`[]`)
	debut := time.Now()
	if err := p.Synchroniser(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := <-fini; err == nil {
		t.Error("lecture pas arrêtée")
	}
	if d := time.Since(debut); d > 3*time.Second || len(p.Liste()) != 0 {
		t.Errorf("retrait en %v", d)
	}
}
