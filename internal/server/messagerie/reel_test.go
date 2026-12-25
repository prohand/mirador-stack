// SPDX-License-Identifier: GPL-3.0-or-later

package messagerie

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/base"
	"mirador-stack/internal/server/secrets"
)

// Réponses d'un vrai mailcow 2026-12a et d'un vrai Stalwart 1.3.2, installés
// pour l'essai avec des boîtes inventées (SPEC § 378 et 379).

func fichier(t testing.TB, nom string, v any) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", nom))
	if err == nil {
		err = json.Unmarshal(b, v)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func TestVraiMailcow(t *testing.T) {
	f, s, regler := banc(t)
	var r map[string]json.RawMessage
	fichier(t, "mailcow_reponses.json", &r)
	for nom, b := range r {
		x := strings.ReplaceAll(nom, "_", "/")
		if p, ok := strings.CutPrefix(x, "logs/"); ok {
			p, _, _ = strings.Cut(p, "/")
			var l []map[string]any
			if json.Unmarshal(b, &l) == nil {
				slices.Reverse(l)
			}
			switch p {
			case "postfix":
				f.postfix = l
			case "dovecot":
				f.dovecot = l
			case "rspamd-history":
				f.rspamd = l
			default:
				f.reponses["logs/"+p] = string(b)
			}
			continue
		}
		f.reponses[x] = string(b)
	}
	regler(Reglage{Adresse: "essai", Cle: cleEssai})
	// Alice est suivie depuis deux jours, d'ailleurs.
	fin := time.Unix(1798229600, 0)
	if _, err := s.DB.Exec(`INSERT INTO origines VALUES ('alice@example.org', '198.51.100.4', 'imap', ?1, ?1, 3), ('bruno@example.org', '198.51.100.4', 'imap', ?1, ?1, 3)`, fin.Add(-48*time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`INSERT INTO lecture VALUES ('serveur', ?)`, s.lieu(t)); err != nil {
		t.Fatal(err)
	}
	if err := s.Tour(t.Context(), fin, true); err != nil {
		t.Fatal(err)
	}
	e := s.Etat()
	if len(e.Partiels) != 0 || e.SansDossiers || e.SansConnexions {
		t.Errorf("il manque : %v %v %v", e.Partiels, e.SansDossiers, e.SansConnexions)
	}
	if len(e.Alias) != 2 || e.Alias[0].Adresse != "@example.com" || strings.Join(e.Alias[1].Vers, ",") != "alice@example.org,bruno@example.org" {
		t.Errorf("alias : %+v", e.Alias)
	}
	if len(e.Limites) != 1 || e.Limites[0] != (Limite{"bruno@example.org", "2/h"}) {
		t.Errorf("limites : %+v", e.Limites)
	}
	if e.NbDiffere != 1 || e.NbQuarant != 3 || e.Quarant[0].ID != "3" || len(e.Boites) != 2 || e.Domaines["example.org"].Selecteur != "dkim" {
		t.Errorf("état : %+v", e)
	}
	debut := fin.Add(-24 * time.Hour)
	l, _ := s.Suspects(t.Context(), debut)
	if len(l) != 1 || l[0].Compte != "alice@example.org" || l[0].IP != "203.0.113.50" || l[0].Essais < 3 {
		t.Errorf("suspects : %+v", l)
	}
	k, total, err := s.EchecsCnx(t.Context(), debut, 10)
	if err != nil || total < 15 || len(k) < 2 || !strings.Contains(k[0].Services, "imap") {
		t.Errorf("ratés : %d %+v %v", total, k, err)
	}
	b, _ := s.Blocages(t.Context(), debut, 10)
	if len(b) != 1 || b[0].Reseau != "203.0.113.77" || b[0].Jusqua-b[0].T != 1800 {
		t.Errorf("blocages : %+v", b)
	}
	if x, _ := s.Freins(t.Context(), debut, 10); len(x) != 1 || x[0].N != 2 || x[0].Compte != "bruno@example.org" {
		t.Errorf("freins : %+v", x)
	}
	if x, _ := s.Appareils(t.Context(), 10); len(x) != 0 { // connexion refusée (403)
		t.Errorf("appareils : %+v", x)
	}
	if x := resume(t, s, Filtre{}); !strings.Contains(x, "livre alice@example.org>alice@example.org sent,bruno@example.org sent") || !strings.Contains(x, "attente alice@example.org>client@dehors.invalid deferred") {
		t.Error(x)
	}
}

func (s *Suivi) lieu(t testing.TB) string {
	r, err := LireReglage(t.Context(), s.Reglages, s.ID)
	if err != nil {
		t.Fatal(err)
	}
	return r.Adresse
}

func TestAppareilsWebmail(t *testing.T) {
	_, s, _ := banc(t)
	if err := s.ecriture(t.Context(), func(l *lot) error {
		for i, m := range []string{`[61]: 203.0.113.50 "POST /SOGo/Microsoft-Server-ActiveSync?Cmd=Sync&User=alice%40example.org&DeviceId=APPL1&DeviceType=iPhone HTTP/1.1" 200 12/0 0.002 - - 0 - 11`,
			`[61]: 203.0.113.50 "POST /SOGo/Microsoft-Server-ActiveSync?Cmd=Ping&User=alice@example.org&DeviceId=APPL1&DeviceType=iPhone HTTP/1.1" 200 1 - 0`,
			`[61]: 203.0.113.50 "POST /SOGo/Microsoft-Server-ActiveSync?Cmd=Ping&User=bruno@example.org&DeviceId=X&DeviceType=z HTTP/1.1" 403 1 - 0`,
			`[61]: 203.0.113.50 "GET /x"`} {
			l.sogo(ligneLog{T: nombre(1000 + i), Message: m})
		}
		return l.err
	}); err != nil {
		t.Fatal(err)
	}
	if x, err := s.Appareils(t.Context(), 10); err != nil || fmt.Sprint(x) != "[{alice@example.org APPL1 iPhone 1000 1001}]" {
		t.Errorf("%v %v", x, err)
	}
}

// fauxStalwart répond aux appels JMAP avec de vrais objets.
type fauxStalwart struct {
	objets map[string]json.RawMessage
	recus  []string // appels d'écriture
	droits []string
	refus  string
}

func (f *fauxStalwart) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer "+cleEssai {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if r.URL.Path == "/api/account" {
		_ = json.NewEncoder(w).Encode(map[string]any{"permissions": f.droits, "edition": "community"})
		return
	}
	var q struct {
		Appels [][]json.RawMessage `json:"methodCalls"`
	}
	b, _ := io.ReadAll(r.Body)
	if json.Unmarshal(b, &q) != nil || r.URL.Path != "/jmap/" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	var out [][]any
	for _, a := range q.Appels {
		var nom string
		_ = json.Unmarshal(a[0], &nom)
		genre, verbe, _ := strings.Cut(strings.TrimPrefix(nom, "x:"), "/")
		switch {
		case verbe == "query":
			out = append(out, []any{nom, map[string]any{"ids": []string{"x"}}, a[2]})
		case verbe == "set":
			f.recus = append(f.recus, genre+" "+string(a[1]))
			if f.refus != "" {
				out = append(out, []any{nom, json.RawMessage(f.refus), a[2]})
				continue
			}
			out = append(out, []any{nom, map[string]any{}, a[2]})
		case f.objets[genre] == nil:
			out = append(out, []any{"error", map[string]string{"type": "unknownMethod", "description": nom}, a[2]})
		default:
			out = append(out, []any{nom, f.objets[genre], a[2]})
		}
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"methodResponses": out})
}

func bancStalwart(t testing.TB) (*fauxStalwart, *Suivi) {
	t.Helper()
	_, s, regler := banc(t)
	f := &fauxStalwart{droits: DroitsLecture}
	fichier(t, "stalwart_objets.json", &f.objets)
	srv := httptest.NewTLSServer(f)
	t.Cleanup(srv.Close)
	s.HTTP = srv.Client()
	regler(Reglage{Genre: Stalwart, Adresse: srv.URL, Cle: cleEssai})
	return f, s
}

func TestVraiStalwart(t *testing.T) {
	f, s := bancStalwart(t)
	ctx, fin := t.Context(), time.Date(2026, 12, 25, 20, 30, 0, 0, time.UTC)
	if err := s.Tour(ctx, fin, true); err != nil {
		t.Fatal(err)
	}
	e := s.Etat()
	if len(e.Partiels) != 0 || e.Version != "community" || len(e.Boites) != 4 || len(e.Alias) != 1 || e.Alias[0].Adresse != "contact@example.org" || e.Alias[0].Vers[0] != "alice@example.org" ||
		!strings.HasPrefix(e.Domaines["example.org"].Selecteur, "v1-rsa-") || len(e.Bannis) != 1 || e.Bannis[0].Reseau != "203.0.113.9" || e.Bannis[0].Fin == 0 {
		t.Errorf("état : %+v", e)
	}
	corps, err := os.ReadFile("testdata/stalwart_evenements.json")
	if err != nil {
		t.Fatal(err)
	}
	const secret = "un secret d'essai"
	for _, x := range []string{"", "AAAA", Signer("autre", corps)} {
		if err := s.Recevoir(ctx, fin, secret, x, corps); !errors.Is(err, ErrSignature) {
			t.Errorf("signature %q : %v", x, err)
		}
	}
	if err := s.Recevoir(ctx, fin, "", Signer("", corps), corps); !errors.Is(err, ErrSignature) {
		t.Errorf("sans secret : %v", err)
	}
	for range 2 { // le deuxième est le même, renvoyé
		if err := s.Recevoir(ctx, fin, secret, Signer(secret, corps), corps); err != nil {
			t.Fatal(err)
		}
	}
	if x := resume(t, s, Filtre{}); !strings.Contains(x, "livre client@example.net>alice@example.org sent") || !strings.Contains(x, "livre alice@example.org>alice@example.org sent,bruno@example.org sent") ||
		!strings.Contains(x, "echec alice@example.org>client@dehors.invalid bounced") {
		t.Error(x)
	}
	l, _, err := s.Lister(ctx, Filtre{Max: 50})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range l {
		if m.Expediteur == "client@example.net" && (m.IP != "203.0.113.50" || m.Sens != Recu || m.Dest[0].Dossier != "INBOX" || m.MsgID == "" || m.Taille == 0) ||
			m.Expediteur == "alice@example.org" && (m.Compte != "alice@example.org" || m.Sens == Recu) {
			t.Errorf("%+v", m)
		}
		if len(m.Dest) == 2 && m.Dest[0].Alias != "contact@example.org" {
			t.Errorf("alias perdu : %+v", m.Dest)
		}
		if x, _ := s.Lignes(ctx, m.ID); len(x) == 0 {
			t.Errorf("sans ligne : %+v", m)
		}
	}
	if _, n, _ := s.EchecsCnx(ctx, fin.Add(-time.Hour), 10); n != 3 {
		t.Errorf("ratés : %d", n)
	}
	if x, n, _ := s.ListeRefus(ctx, fin.Add(-time.Hour), 10); n != 2 {
		t.Errorf("refus : %+v", x)
	}
	// Suite inventée d'après le code de Stalwart : indésirable refusé, reporté
	// puis livré, bannissement, très vieux et illisible.
	ev := func(type_, donnees string) string {
		return `{"id":"1","createdAt":"2026-12-25T20:29:00Z","type":"` + type_ + `","data":` + donnees + `}`
	}
	envoi := `{"events":[` + strings.Join([]string{
		ev("smtp.mail-from", `{"spanId":7,"from":"pub@example.com","remoteIp":"203.0.113.8"}`), ev("smtp.rcpt-to", `{"spanId":7,"to":"bruno@example.org"}`),
		ev("spam.classify", `{"spanId":7,"queueId":70,"result":"reject","reason":"trop"}`),
		ev("queue.authenticated-message-queued", `{"spanId":8,"queueId":80,"from":"alice@example.org","to":["x@example.net"],"size":5}`),
		ev("delivery.rcpt-to-rejected", `{"spanId":9,"queueId":80,"to":["x@example.net"],"code":450,"details":"plus tard"}`), ev("queue.rescheduled", `{"spanId":9,"queueId":80,"to":["x@example.net"]}`),
		ev("security.scan-ban", `{"remoteIp":"203.0.113.8"}`), ev("smtp.mail-from", `{}`), ev("queue.rescheduled", `{"queueId":999}`), ev("inconnu", `{}`), ev("message-ingest.spam", `{"queueId":-3}`),
		strings.Replace(ev("auth.failed", `{"remoteIp":"203.0.113.8","accountName":"vieux"}`), "2026-12-25", "2026-12-01", 1),
	}, ",") + `]}`
	if err := s.Recevoir(ctx, fin, secret, Signer(secret, []byte(envoi)), []byte(envoi)); err != nil {
		t.Fatal(err)
	}
	x := resume(t, s, Filtre{})
	if !strings.Contains(x, "rejete pub@example.com>bruno@example.org") || !strings.Contains(x, "attente alice@example.org>x@example.net deferred") {
		t.Error(x)
	}
	if b, _ := s.Blocages(ctx, fin.Add(-time.Hour), 9); len(b) != 1 || b[0].Motif != "exploration" {
		t.Errorf("%+v", b)
	}
	if err := s.Recevoir(ctx, fin, secret, Signer(secret, []byte("[")), []byte("[")); !errors.Is(err, ErrEnvoi) {
		t.Error(err)
	}
	// Droits de la clé.
	f.droits = []string{"authenticate"}
	if _, err := NouveauJMAP(s.lieu(t), cleEssai, s.HTTP).Version(ctx); err == nil || !strings.Contains(err.Error(), "droits") {
		t.Error(err)
	}
	if _, err := NouveauJMAP(s.lieu(t), "fausse", s.HTTP).Version(ctx); err == nil || !strings.Contains(err.Error(), "refusée") || strings.Contains(err.Error(), "fausse") {
		t.Error(err)
	}
}

func FuzzRecevoir(f *testing.F) {
	f.Add(`{"events":[{"createdAt":"2026-12-25T20:29:00Z","type":"queue.message-queued","data":{"queueId":1,"to":["a@b"],"spanId":2}}]}`)
	f.Add(`{"events":[{"createdAt":"2026-12-25T20:29:00Z","type":"delivery.dsn-success","data":{"queueId":1,"to":"a","hostname":{"type":"x","data":{"details":["y"]}}}}]}`)
	_, s, regler := banc(f)
	regler(Reglage{Genre: Stalwart, Adresse: "https://mail.example.org", Cle: cleEssai})
	t0 := time.Date(2026, 12, 25, 20, 30, 0, 0, time.UTC)
	f.Fuzz(func(t *testing.T, c string) {
		if err := s.Recevoir(context.Background(), t0, "s", Signer("s", []byte(c)), []byte(c)); err != nil && !errors.Is(err, ErrEnvoi) {
			t.Fatal(err)
		}
	})
}

func TestParc(t *testing.T) {
	_, un, _ := banc(t)
	d := t.TempDir()
	efface := []string{}
	p := &Parc{Reglages: un.Reglages, Cle: un.Cle, Journal: slog.New(slog.DiscardHandler), HTTP: un.HTTP,
		Base:    func(id string) (*sql.DB, error) { return base.Ouvrir(filepath.Join(d, "mail-"+id+".db")) },
		Effacer: func(id string) error { efface = append(efface, id); return nil }}
	t.Cleanup(func() { _ = p.Fermer() })
	adresse := ""
	{
		f := &fauxStalwart{droits: DroitsLecture}
		fichier(t, "stalwart_objets.json", &f.objets)
		srv := httptest.NewTLSServer(f)
		t.Cleanup(srv.Close)
		adresse, p.HTTP = srv.URL, srv.Client()
	}
	regler := func(ids ...string) {
		var l []Reglage
		for _, id := range ids {
			k, err := secrets.Chiffrer(p.Cle, UsageCle(id), cleEssai)
			if err != nil {
				t.Fatal(err)
			}
			l = append(l, Reglage{ID: id, Genre: Stalwart, Nom: "s" + id, Adresse: adresse, Cle: k})
		}
		b, _ := json.Marshal(l)
		if _, err := p.Reglages.Exec(`INSERT OR REPLACE INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, ?, 0, 'test')`, CleReglage, string(b)); err != nil {
			t.Fatal(err)
		}
	}
	noms := func() (s string) {
		for _, x := range p.Liste() {
			s += x.ID + " "
		}
		return s
	}
	if err := p.Tour(t.Context(), time.Now(), true); err != nil || p.Regle() {
		t.Errorf("sans serveur : %v %v", err, p.Regle())
	}
	regler("2", "10", "1")
	if err := p.Tour(t.Context(), time.Now(), true); err != nil || noms() != "1 2 10 " || !p.Regle() || p.Un("2") == nil || p.Un("3") != nil || p.Un("2").Etat().Version != "community" {
		t.Errorf("%q %v", noms(), err)
	}
	garde := p.Un("2")
	regler("2")
	if err := p.Synchroniser(t.Context()); err != nil || noms() != "2 " || p.Un("2") != garde || strings.Join(efface, " ") != "1 10" {
		t.Errorf("%q %v %v", noms(), err, efface)
	}
	if len(p.ClesDKIM()) != 1 || NouvelID([]Reglage{{ID: "9"}, {ID: "10"}}) != "11" {
		t.Error("clés DKIM ou numéro")
	}
}

// Rapports que Stalwart a lui-même analysés.
func TestRapportsStalwart(t *testing.T) {
	_, s := bancStalwart(t)
	p := &Parc{Reglages: s.Reglages, suivis: []*Suivi{s}}
	if l, err := p.Rapports(t.Context()); len(l) != 0 || err != nil {
		t.Error("avant la première lecture :", l, err)
	}
	if err := s.Tour(t.Context(), time.Unix(1798229600, 0), true); err != nil {
		t.Fatal(err)
	}
	l, err := p.Rapports(t.Context())
	if err != nil || len(l) != 3 {
		t.Fatal(len(l), err)
	}
	if r := l[0]; r.Domaine != "example.org" || r.Politique != "none" || len(r.Sources) != 2 || r.Fin != 1798156799 || r.Sources[0].N+r.Sources[1].N != 49 || r.Sources[0].DKIM == r.Sources[1].DKIM {
		t.Errorf("%+v", r)
	}
	if r := l[2]; len(r.Liaisons) != 1 || r.Liaisons[0].Ratees != 2 || r.Liaisons[0].Echecs[0].Raison != "certificate-expired" || r.Liaisons[0].MX != "mail.example.org" {
		t.Errorf("%+v", r)
	}
}
