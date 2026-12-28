// SPDX-License-Identifier: GPL-3.0-or-later

package messagerie

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"mirador-stack/internal/server/base"
	"mirador-stack/internal/server/secrets"
)

func TestLirePostfix(t *testing.T) {
	for l, voulu := range map[string]string{
		"4BCD12EF: client=mx.example.com[192.0.2.25]":                                               "1 4BCD12EF ip=192.0.2.25",
		"4BCD12EF: client=unknown[2001:db8::7], sasl_method=PLAIN, sasl_username=alice@example.org": "1 4BCD12EF ip=2001:db8::7 compte=alice@example.org",
		"4BCD12EF: message-id=<a.b@example.com>":                                                    "2 4BCD12EF msgid=a.b@example.com",
		"4BCD12EF: from=<bob@example.com>, size=1848, nrcpt=1 (queue active)":                       "3 4BCD12EF de=bob@example.com taille=1848 nb=1",
		"4BCD12EF: from=<>, size=5, nrcpt=1 (queue active)":                                         "3 4BCD12EF taille=5 nb=1",
		"4BCD12EF: from=<bob@example.com>, status=expired, returned to sender":                      "7 4BCD12EF de=bob@example.com",
		"4BCD12EF: to=<alice@example.org>, orig_to=<contact@example.org>, relay=dovecot[172.22.1.250]:24, delay=0.52, delays=0.4/0/0/0.12, dsn=2.0.0, status=sent (250 2.0.0 <alice@example.org> x Saved)":    "4 4BCD12EF vers=alice@example.org alias=contact@example.org sent dovecot[172.22.1.250]:24 0.52 (250 2.0.0 <alice@example.org> x Saved)",
		"4BCD12EF: to=<x@example.net>, relay=none, delay=30, delays=0/0/30/0, dsn=4.4.1, status=deferred (connect to mx.example.net[192.0.2.9]:25: Connection timed out)":                                     "4 4BCD12EF vers=x@example.net deferred none 30 (connect to mx.example.net[192.0.2.9]:25: Connection timed out)",
		"4BCD12EF: milter-reject: END-OF-MESSAGE from mx.example.com[192.0.2.25]: 5.7.1 Spam message rejected; from=<s@example.com> to=<alice@example.org> proto=ESMTP helo=<mx>":                             "5 4BCD12EF ip=192.0.2.25 de=s@example.com vers=alice@example.org (5.7.1 Spam message rejected)",
		"NOQUEUE: reject: RCPT from unknown[192.0.2.66]: 554 5.7.1 <z@example.com>: Recipient address rejected: Access denied; from=<s@example.com> to=<z@example.com> proto=ESMTP helo=<x>":                  "6 ip=192.0.2.66 de=s@example.com vers=z@example.com (554 5.7.1 <z@example.com>: Recipient address rejected: Access denied)",
		"NOQUEUE: reject: RCPT from [192.0.2.66]:4242: 550 5.7.1 Service unavailable; client [192.0.2.66] blocked using zen.spamhaus.org; from=<s@example.com>, to=<z@example.com>, proto=ESMTP, helo=<host>": "6 ip=192.0.2.66 de=s@example.com vers=z@example.com (550 5.7.1 Service unavailable)",
		"4XtY5z2BcdFgHjK: message-id=<long@example.com>": "2 4XtY5z2BcdFgHjK msgid=long@example.com",
		"4BCD12EF: removed": "8 4BCD12EF",
		"4BCD12EF: reject: RCPT from mx[192.0.2.66]: 550 5.1.1 <z@example.com>: inconnu; from=<s@example.com> to=<z@example.com> proto=ESMTP helo=<x>": "6 4BCD12EF ip=192.0.2.66 de=s@example.com vers=z@example.com (550 5.1.1 <z@example.com>: inconnu)",
		"warning: hostname x does not resolve to address 192.0.2.1":                                                                                    "",
		"connect from unknown[192.0.2.1]":      "",
		"DEFACE: message-id=<mot@example.com>": "",
		"4BCD12EF: to=<x":                      "",
	} {
		e, ok := lirePostfix(l)
		var p []string
		for _, x := range [][2]string{{"", e.qid}, {"ip=", e.ip}, {"compte=", e.compte}, {"msgid=", e.msgid}, {"de=", e.de}, {"vers=", e.vers}, {"alias=", e.alias}, {"", e.statut}, {"", e.relais}} {
			if x[1] != "" {
				p = append(p, x[0]+x[1])
			}
		}
		if e.taille > 0 {
			p = append(p, "taille="+strconv.FormatInt(e.taille, 10))
		}
		if e.nbDest > 0 {
			p = append(p, "nb="+strconv.Itoa(e.nbDest))
		}
		if e.delai > 0 {
			p = append(p, fmt.Sprint(e.delai))
		}
		if e.reponse != "" {
			p = append(p, "("+e.reponse+")")
		}
		got := ""
		if ok {
			got = strings.Join(append([]string{strconv.Itoa(e.genre)}, p...), " ")
		}
		if got != voulu {
			t.Errorf("%s\n reçu  %s\n voulu %s", l, got, voulu)
		}
	}
	if m := motifRefus("554 5.7.1 <z@example.com>: Recipient address rejected: Access denied"); m != "554 5.7.1 Recipient address rejected: Access denied" {
		t.Error(m)
	}
}

func TestLireDovecot(t *testing.T) {
	for m, v := range map[string]rangement{
		"lmtp(a@example.org)<79690><+FuxMYy>: sieve: msgid=<x/pull/6@example.com>: fileinto action: stored mail into mailbox 'INBOX/Travail'": {"a@example.org", "x/pull/6@example.com", "INBOX/Travail"},
		"lmtp(a@example.org)<1><b>: sieve: msgid=<x@y>: stored mail into mailbox 'INBOX'":                                                     {"a@example.org", "x@y", "INBOX"},
		"lmtp(a@example.org)<1><b>: msgid=<x@y>: saved mail to Junk":                                                                          {"a@example.org", "x@y", "Junk"},
		"lmtp(a@example.org)<1><b>: sieve: msgid=<x@y>: redirect action: forwarded to <z@example.net>":                                        {"a@example.org", "x@y", ""},
		"imap(a@example.org)<1><b>: Logged out in=1 out=2":                                                                                    {},
		"lmtp(1): Connect from 172.22.1.2":                                                                                                    {},
	} {
		if r, ok := lireDovecot(m); r != v || ok != (v.boite != "") {
			t.Errorf("%s : %+v %v", m, r, ok)
		}
	}
}

// Règles de tri (SPEC § 477) : textes de Dovecot (Pigeonhole).
func TestSuites(t *testing.T) {
	var l []Ligne
	for _, x := range []string{
		"lmtp(Alice@example.org)<1><a>: sieve: msgid=<x@y>: redirect action: forwarded to <z@example.net>",
		"lmtp(alice@example.org)<1><b>: sieve: msgid=<x@y>: redirect action: forwarded to <z@example.net>",
		"lmtp(alice@example.org)<1><b>: sieve: msgid=<x@y>: vacation action: sent vacation response to <s@example.com>",
		"lmtp(bob@example.org)<1><c>: sieve: msgid=<x@y>: discard action: Marked message to be discarded if not explicitly delivered (discard action)",
		"lmtp(eve@example.org)<1><d>: sieve: msgid=<x@y>: discard action: Marked message to be discarded if not explicitly delivered (discard action)",
		"lmtp(eve@example.org)<1><d>: sieve: msgid=<x@y>: fileinto action: stored mail into mailbox 'Travail'",
		"lmtp(luc@example.org)<1><e>: sieve: msgid=<x@y>: reject action: rejected message from <s@example.com> (reject)",
		"lmtp(max@example.org)<1><f>: sieve: msgid=<x@y>: failed to store into mailbox 'INBOX': Quota exceeded (mailbox for user is full)",
		"lmtp(eve@example.org)<1><g>: sieve: msgid=<x@y>: stored mail into mailbox 'forwarded to <z@example.net>'",
		"lmtp(zoe@example.org)<1><h>: sieve: msgid=<x@y>: forwarded to z@example.net", // sans chevrons, vu dans de vieux journaux
		"AAAA11: removed",
	} {
		l = append(l, Ligne{Texte: x})
	}
	m := Suites(l)
	for a, voulu := range map[string]string{
		"alice@example.org":        "[{transfere z@example.net} {absence s@example.com}]",
		"Alice+achats@example.org": "[{transfere z@example.net} {absence s@example.com}]",
		"bob@example.org":          "[{jete }]",
		"zoe@example.org":          "[{transfere z@example.net}]",
		"eve@example.org":          "[]",
		"luc@example.org":          "[{refuse }]",
		"max@example.org":          "[{pasrange 'INBOX': Quota exceeded (mailbox for user is full)}]",
	} {
		if got := fmt.Sprint(SuitesDe(m, a)); got != voulu {
			t.Errorf("%s : %s", a, got)
		}
	}
}

func FuzzLireDovecot(f *testing.F) {
	f.Add("lmtp(a)<1>: msgid=<x>: saved mail to B")
	f.Fuzz(func(_ *testing.T, s string) { lireDovecot(s); Suites([]Ligne{{Texte: s}}) })
}

func FuzzLirePostfix(f *testing.F) {
	f.Add("4BCD12EF: to=<a>, relay=b, delay=1, status=sent (x)")
	f.Add("NOQUEUE: reject: RCPT from [::1]:1: 5; from=<a>, to=<b>")
	f.Fuzz(func(_ *testing.T, s string) { lirePostfix(s) })
}

// faux : un mailcow d'essai, réponses comme dans sa documentation.
type faux struct {
	mu       sync.Mutex
	postfix  []map[string]any // la plus vieille d'abord
	rspamd   []map[string]any
	dovecot  []map[string]any
	reponses map[string]string
	demandes []string
	cle      string
}

func (f *faux) ligne(t int64, m string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.postfix = append(f.postfix, map[string]any{"time": strconv.FormatInt(t, 10), "program": "postfix/x", "priority": "info", "message": m})
}

func (f *faux) rangement(t int64, m string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.dovecot = append(f.dovecot, map[string]any{"time": strconv.FormatInt(t, 10), "program": "dovecot", "priority": "info", "message": m})
}

func (f *faux) analyse(t int64, id, de, vers, action string, score float64, compte string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rspamd = append(f.rspamd, map[string]any{"unix_time": t, "score": score, "required_score": 15, "action": action, "ip": "192.0.2.25", "user": compte,
		"sender_smtp": de, "sender_mime": de, "rcpt_smtp": strings.Split(vers, ","), "subject": "Objet de " + id, "message-id": id, "size": 1000,
		"symbols": map[string]any{"BAYES_SPAM": map[string]any{"name": "BAYES_SPAM", "score": score}, "NUL": map[string]any{"score": 0}}})
}

func (f *faux) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	chemin := strings.TrimPrefix(r.URL.Path, "/api/v1/get/")
	f.demandes = append(f.demandes, r.Method+" "+chemin)
	if r.Header.Get("X-API-Key") != f.cle {
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"type":"error","msg":"authentication failed"}`)
		return
	}
	renvoyer := func(l []map[string]any) {
		n, _ := strconv.Atoi(chemin[strings.LastIndexByte(chemin, '/')+1:])
		l = slices.Clone(l[max(0, len(l)-n):])
		slices.Reverse(l)
		if len(l) == 0 {
			fmt.Fprint(w, "{}")
			return
		}
		_ = json.NewEncoder(w).Encode(l)
	}
	switch {
	case strings.HasPrefix(chemin, "logs/postfix/"):
		renvoyer(f.postfix)
	case strings.HasPrefix(chemin, "logs/rspamd-history/"):
		renvoyer(f.rspamd)
	case strings.HasPrefix(chemin, "logs/dovecot/"):
		renvoyer(f.dovecot)
	default:
		if i := strings.LastIndexByte(chemin, '/'); strings.HasPrefix(chemin, "logs/") {
			if x, ok := f.reponses[chemin[:i]]; ok {
				fmt.Fprint(w, x)
				return
			}
		}
		if x, ok := f.reponses[chemin]; ok {
			fmt.Fprint(w, x)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}
}

const cleEssai = "CLE-ESSAI-0001"

func banc(t testing.TB) (*faux, *Suivi, func(Reglage)) {
	t.Helper()
	f := &faux{cle: cleEssai, reponses: map[string]string{
		"status/version":    `{"version":"2026-11"}`,
		"logs/netfilter":    `{}`,
		"logs/sogo":         `{}`,
		"logs/ratelimited":  `{}`,
		"alias/all":         `{}`,
		"alias-domain/all":  `{}`,
		"rl-mbox/all":       `{}`,
		"rl-domain/all":     `{}`,
		"mailq/all":         `[{"queue_name":"deferred","queue_id":"B98C6260CA1","arrival_time":1000,"message_size":1848,"sender":"a@example.org","recipients":["b@example.com (connect to mx.example.com[192.0.2.25]:25: Connection timed out)"]},{"queue_name":"active","queue_id":"B98C6260CA2","arrival_time":"2000","message_size":1,"sender":"watchdog@invalid","recipients":[]}]`,
		"quarantine/all":    `[{"id":33,"qid":"8224615004C1","subject":"Vous avez gagné","virus_flag":0,"score":15.48,"rcpt":"alice@example.org","sender":"s@example.com","action":"reject","created":1762768034,"notified":1}]`,
		"status/containers": `{"dovecot-mailcow":{"type":"info","container":"dovecot-mailcow","state":"running","started_at":"2026-11-10T11:00:51.541059812Z","image":"ghcr.io/mailcow/dovecot:2.3"},"unbound-mailcow":{"container":"unbound-mailcow","state":"exited"}}`,
		"status/vmail":      `{"type":"info","disk":"/dev/sda1","used":"65G","total":"105G","used_percent":"66%"}`,
		"fail2ban":          `{"ban_time":1800,"perm_bans":[{"network":"198.51.100.0/24","ip":"198.51.100.0"}],"active_bans":[{"queued_for_unban":0,"network":"203.0.113.7/32","ip":"203.0.113.7","banned_until":"00h 27m 08s"}]}`,
		"mailbox/all":       `[{"username":"alice@example.org","active":1,"quota":1000,"quota_used":"960","messages":12,"last_imap_login":1700,"last_smtp_login":"0"},{"username":"bob@example.org","active":1,"quota":0,"quota_used":5,"messages":1}]`,
		"domain/all":        `[{"domain_name":"example.org","active":1},{"domain_name":"vieux.example.org","active":0}]`,
		"dkim/example.org":  `{"pubkey":"MIIBabc","length":"2048","dkim_txt":"v=DKIM1;k=rsa;t=s;s=email;p=MIIBabc","dkim_selector":"dkim","privkey":""}`,
	}}
	srv := httptest.NewTLSServer(f)
	t.Cleanup(srv.Close)
	d := t.TempDir()
	reglages, err := base.Ouvrir(filepath.Join(d, "mirador.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reglages.Close() })
	if _, err := base.Migrer(t.Context(), reglages, filepath.Join(d, "copies")); err != nil {
		t.Fatal(err)
	}
	db, err := base.Ouvrir(filepath.Join(d, "mail.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	cle := []byte(strings.Repeat("k", 32))
	s := &Suivi{ID: "1", DB: db, Reglages: reglages, Cle: cle, Journal: slog.New(slog.DiscardHandler), HTTP: srv.Client()}
	s.HTTP.CheckRedirect = clientHTTP().CheckRedirect
	if err := s.Ouvrir(t.Context()); err != nil {
		t.Fatal(err)
	}
	regler := func(r Reglage) {
		r.ID = "1"
		if r.Adresse == "essai" {
			r.Adresse = srv.URL
		}
		if r.Cle, err = secrets.Chiffrer(cle, UsageCle(r.ID), r.Cle); err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal([]Reglage{r})
		if _, err := reglages.Exec(`INSERT OR REPLACE INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, ?, 0, 'test')`, CleReglage, string(b)); err != nil {
			t.Fatal(err)
		}
	}
	return f, s, regler
}

func resume(t *testing.T, s *Suivi, f Filtre) string {
	t.Helper()
	f.Max = cmpMax(f.Max, 50)
	l, encore, err := s.Lister(context.Background(), f)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, m := range slices.Backward(l) {
		var d []string
		for _, x := range m.Dest {
			d = append(d, strings.TrimSpace(x.Adresse+" "+x.Statut))
		}
		out = append(out, fmt.Sprintf("%s %s>%s [%s]", m.Etat, m.Expediteur, strings.Join(d, ","), m.Qid))
	}
	if encore {
		out = append(out, "…")
	}
	return strings.Join(out, "\n")
}

func cmpMax(a, b int) int {
	if a > 0 {
		return a
	}
	return b
}

func TestSuivi(t *testing.T) {
	f, s, regler := banc(t)
	ctx := t.Context()
	t0 := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	T := t0.Unix()
	tour := func(dt time.Duration) {
		t.Helper()
		if err := s.Tour(ctx, t0.Add(dt), false); err != nil {
			t.Fatal(err)
		}
	}
	voulu := func(quoi, got, v string) {
		t.Helper()
		if got != v {
			t.Errorf("%s :\n%s\n--- voulu\n%s", quoi, got, v)
		}
	}
	tour(0) // rien de réglé : rien n'est demandé
	if len(f.demandes) != 0 {
		t.Fatalf("demandé sans réglage : %v", f.demandes)
	}
	regler(Reglage{Adresse: "essai", Cle: cleEssai})
	recu := func(dt int64, qid, id string) {
		f.ligne(T+dt, qid+": client=mx.example.com[192.0.2.25]")
		f.ligne(T+dt, qid+": message-id=<"+id+">")
	}
	// Reçu par un alias, livré.
	recu(1, "AAAA11", "m1@example.com")
	f.analyse(T+2, "m1@example.com", "bob@example.com", "contact@example.org", "no action", 1.5, "unknown")
	f.ligne(T+2, "AAAA11: from=<bob@example.com>, size=2000, nrcpt=1 (queue active)")
	f.ligne(T+3, "AAAA11: to=<alice@example.org>, orig_to=<contact@example.org>, relay=dovecot[172.22.1.250]:24, delay=1, delays=1/0/0/0, dsn=2.0.0, status=sent (250 2.0.0 Saved)")
	f.ligne(T+3, "AAAA11: removed")
	f.rangement(T+2, "imap-login: Login: user=<alice@example.org>, method=PLAIN, rip=198.51.100.4, session=<x>")
	f.rangement(T+3, "lmtp(alice@example.org)<796><+Fux/x>: sieve: msgid=<m1@example.com>: fileinto action: stored mail into mailbox 'INBOX/L'été'")
	f.rangement(T+3, "lmtp(autre@example.org)<796><+Fux/x>: sieve: msgid=<m1@example.com>: stored mail into mailbox 'AILLEURS'")
	// Refusé par Rspamd.
	recu(10, "BBBB22", "m2@example.com")
	f.analyse(T+11, "m2@example.com", "s@example.com", "alice@example.org", "reject", 22, "unknown")
	f.ligne(T+11, "BBBB22: milter-reject: END-OF-MESSAGE from mx.example.com[192.0.2.25]: 5.7.1 Spam message rejected; from=<s@example.com> to=<alice@example.org> proto=ESMTP helo=<mx>")
	// Envoyé, en attente chez l'un, livré chez l'autre.
	f.ligne(T+20, "CCCC33: client=box[198.51.100.4], sasl_method=PLAIN, sasl_username=alice@example.org")
	f.ligne(T+20, "CCCC33: message-id=<m3@example.org>")
	f.analyse(T+20, "m3@example.org", "alice@example.org", "x@example.net,y@example.net", "no action", 0, "alice@example.org")
	f.ligne(T+21, "CCCC33: from=<alice@example.org>, size=900, nrcpt=2 (queue active)")
	f.ligne(T+22, "CCCC33: to=<x@example.net>, relay=mx[192.0.2.9]:25, delay=2, delays=1/0/0/1, dsn=2.0.0, status=sent (250 ok)")
	f.ligne(T+22, "CCCC33: to=<y@example.net>, relay=none, delay=2, delays=1/0/0/1, dsn=4.4.1, status=deferred (connection timed out)")
	// Indésirable, sans identifiant de message.
	f.ligne(T+30, "DDDD44: client=mx.example.com[192.0.2.25]")
	f.ligne(T+30, "DDDD44: message-id=<>")
	f.ligne(T+31, "DDDD44: from=<pub@example.com>, size=5, nrcpt=1 (queue active)")
	f.analyse(T+31, "undef", "pub@example.com", "alice@example.org", "add header", 9, "unknown")
	f.ligne(T+32, "DDDD44: to=<alice@example.org>, relay=dovecot[172.22.1.250]:24, delay=1, delays=1/0/0/0, dsn=2.0.0, status=sent (250 Saved)")
	// Surveillance de mailcow, liste grise, refus à l'entrée.
	interne := func(dt int64, qid, id string) { // la surveillance part de mailcow lui-même
		f.ligne(T+dt, qid+": client=watchdog[172.22.1.9]")
		f.ligne(T+dt, qid+": message-id=<"+id+">")
	}
	interne(40, "EEEE55", "w@x")
	f.ligne(T+40, "EEEE55: from=<watchdog@invalid>, size=1, nrcpt=1 (queue active)")
	f.ligne(T+40, "EEEE55: to=<watchdog@localhost>, relay=local, delay=0, delays=0/0/0/0, dsn=2.0.0, status=sent (discarded)")
	f.analyse(T+41, "z", "watchdog@localhost", "null@localhost", "no action", 0, "unknown")
	f.rspamd[len(f.rspamd)-1]["ip"] = "172.22.1.9"
	recu(50, "FFFF66", "m6@example.com")
	f.ligne(T+50, "FFFF66: milter-reject: END-OF-MESSAGE from mx.example.com[192.0.2.25]: 4.7.1 Try again later; from=<g@example.com> to=<alice@example.org> proto=ESMTP helo=<mx>")
	// Livraison sans début, et surveillance envoyée ailleurs : ignorées.
	f.ligne(T+55, "ABAB99: to=<x@example.net>, relay=mx[192.0.2.9]:25, delay=2, delays=1/0/0/1, dsn=2.0.0, status=sent (250 ok)")
	interne(56, "ACAC99", "w2@x")
	f.ligne(T+56, "ACAC99: from=<watchdog@invalid>, size=1, nrcpt=1 (queue active)")
	f.ligne(T+57, "ACAC99: to=<admin@example.org>, relay=dovecot, delay=0, delays=0/0/0/0, dsn=2.0.0, status=sent (250 Saved)")
	for i := range 3 {
		f.ligne(T+60, fmt.Sprintf("NOQUEUE: reject: RCPT from unknown[192.0.2.66]: 554 5.7.1 <u%d@example.org>: Recipient address rejected: Access denied; from=<s@example.com> to=<u%d@example.org> proto=ESMTP helo=<x>", i, i))
	}
	const liste1 = `livre bob@example.com>alice@example.org sent [AAAA11]
rejete s@example.com>alice@example.org [BBBB22]
attente alice@example.org>x@example.net sent,y@example.net deferred [CCCC33]
spam pub@example.com>alice@example.org sent [DDDD44]
reporte g@example.com>alice@example.org [FFFF66]`
	tour(time.Minute)
	voulu("premier tour", resume(t, s, Filtre{}), liste1)
	tour(2 * time.Minute) // mêmes lignes : rien ne double
	voulu("deuxième tour", resume(t, s, Filtre{}), liste1)
	refus, total, err := s.ListeRefus(ctx, t0, 10)
	if err != nil || total != 3 || len(refus) != 1 || refus[0].Motif != "554 5.7.1 Recipient address rejected: Access denied" || refus[0].N != 3 {
		t.Errorf("refus : %+v %d %v", refus, total, err)
	}
	m, _ := s.Un(ctx, 1)
	if m == nil || m.Sens != Recu || m.Dest[0].Alias != "contact@example.org" || m.Dest[0].Dossier != "INBOX/L'été" || m.Sujet != "Objet de m1@example.com" || m.Score != 1.5 || len(m.Symboles) != 1 || m.Dest[0].Relais != "dovecot[172.22.1.250]:24" || m.Compte != "" || m.IP != "192.0.2.25" || m.Taille != 2000 {
		t.Errorf("détail : %+v", m)
	}
	lignes, err := s.Lignes(ctx, 1)
	if err != nil || len(lignes) != 6 || lignes[0].Texte != "AAAA11: client=mx.example.com[192.0.2.25]" || lignes[4].Texte != "AAAA11: removed" || lignes[5].Programme != "dovecot" {
		t.Errorf("lignes : %+v %v", lignes, err)
	}
	// D'une boîte à une autre ; script du réseau interne ; adresse imitée.
	f.ligne(T+58, "ABCD01: client=box[198.51.100.4], sasl_method=PLAIN, sasl_username=alice@example.org")
	f.ligne(T+58, "ABCD01: from=<alice@example.org>, size=900, nrcpt=1 (queue active)")
	f.ligne(T+58, "ABCD01: to=<bob@example.org>, relay=dovecot[fd4d::11]:24, delay=1, delays=1/0/0/0, dsn=2.0.0, status=sent (250 Saved)")
	for q, ip := range map[string]string{"ABCD02": "172.22.1.1", "ABCD03": "192.0.2.25"} {
		f.ligne(T+59, q+": client=x["+ip+"]")
		f.ligne(T+59, q+": from=<cron@example.org>, size=900, nrcpt=1 (queue active)")
		f.ligne(T+59, q+": to=<x@example.net>, relay=none, delay=1, delays=1/0/0/0, dsn=4.0.0, status=deferred (x)")
	}
	f.mu.Lock()
	neuves := slices.Clone(f.postfix[len(f.postfix)-9:])
	f.mu.Unlock()
	l := &lot{ctx: ctx, domaines: map[string]CleDKIM{"example.org": {}}, parQid: map[string]*Message{}}
	if l.tx, err = s.DB.Begin(); err != nil {
		t.Fatal(err)
	}
	for _, x := range neuves {
		if e, ok := lirePostfix(x["message"].(string)); ok {
			l.postfix(T+59, e)
		}
	}
	for q, sens := range map[string]string{"ABCD01": Interne, "ABCD02": Envoye, "ABCD03": Recu} {
		if got := l.parQid[q].sens(l.domaines); got != sens {
			t.Errorf("sens %s : %s, voulu %s", q, got, sens)
		}
	}
	_ = l.tx.Rollback()
	f.mu.Lock()
	f.postfix = f.postfix[:len(f.postfix)-9]
	f.mu.Unlock()
	// Même seconde que la dernière ligne lue ; livré après l'attente ; analyse
	// lue avant la ligne de Postfix ; numéro de file resservi.
	f.ligne(T+60, "CCCC33: to=<y@example.net>, relay=mx[192.0.2.9]:25, delay=40, delays=1/0/0/1, dsn=2.0.0, status=sent (250 ok)")
	f.analyse(T+70, "m7@example.com", "tard@example.com", "alice@example.org", "no action", 0, "unknown")
	recu(4000, "AAAA11", "m8@example.com")
	tour(3 * time.Minute)
	recu(71, "AAAB77", "m7@example.com")
	f.mu.Lock() // lignes dans l'ordre du temps, comme en vrai
	f.postfix = f.postfix[:len(f.postfix)-2]
	f.mu.Unlock()
	f.ligne(T+4001, "AAAB77: message-id=<m7@example.com>")
	f.ligne(T+4002, "AAAA11: to=<alice@example.org>, relay=dovecot, delay=1, delays=1/0/0/0, dsn=2.0.0, status=sent (250 Saved)")
	tour(4 * time.Minute)
	voulu("envoyé", resume(t, s, Filtre{Sens: Envoye}), "livre alice@example.org>x@example.net sent,y@example.net sent [CCCC33]")
	voulu("numéro resservi", resume(t, s, Filtre{Debut: T + 3999}), "livre >alice@example.org sent [AAAA11]\nencours > [AAAB77]") // trop loin de l'analyse (plus de 15 min)
	voulu("recherche", resume(t, s, Filtre{Texte: "objet M3"}), "livre alice@example.org>x@example.net sent,y@example.net sent [CCCC33]")
	voulu("destinataire", resume(t, s, Filtre{Texte: "y@example.net"}), "livre alice@example.org>x@example.net sent,y@example.net sent [CCCC33]")
	voulu("signe %", resume(t, s, Filtre{Texte: "%"}), "")
	voulu("état", resume(t, s, Filtre{Etats: []string{Rejete}}), "rejete s@example.com>alice@example.org [BBBB22]")
	voulu("page", resume(t, s, Filtre{Max: 1}), "encours > [AAAB77]\n…")
	voulu("alias", resume(t, s, Filtre{Texte: "contact@example.org"}), "livre bob@example.com>alice@example.org sent [AAAA11]")
	c, err := s.Compter(ctx, Filtre{Debut: T}, []int64{T + 3600, T, T - 9999}, T+7200, 3600)
	if tr := c.Tranches; err != nil || len(tr) != 2 || c.Etats[Livre] != 3 || tr[0].Livres != 2 || tr[0].Refuses != 1 || tr[1].Livres != 1 ||
		c.TousEtats != 8 || c.TousSens != 8 || c.SurLaPeriode != 8 || c.Sens[Envoye] != 1 || !slices.Equal(c.Durees, []int{2, 8, 8}) {
		t.Errorf("comptes : %+v %v", c, err)
	}
	c, err = s.Compter(ctx, Filtre{Debut: T, Etats: []string{Livre}, Sens: Envoye}, []int64{T + 3600, T}, T+7200, 3600)
	if err != nil || c.TousEtats != 1 || c.TousSens != 3 || c.Sens[Recu] != 2 || c.SurLaPeriode != 1 || !slices.Equal(c.Durees, []int{0, 1}) {
		t.Errorf("comptes filtrés : %+v %v", c, err)
	}
	envois, err := s.Envois(ctx, t0, 10)
	if err != nil || len(envois) != 1 || envois[0].Compte != "alice@example.org" || envois[0].Dest != 2 {
		t.Errorf("envois : %+v %v", envois, err)
	}
	e := s.Etat()
	if e.Erreur != "" || e.Version != "2026-11" || e.NbFile != 1 || e.PlusVieux != 1000 || e.File[0].Raison != "connect to mx.example.com[192.0.2.25]:25: Connection timed out" ||
		e.NbQuarant != 1 || e.Conteneurs[0].Nom != "unbound-mailcow" || e.Disque != "66%" || len(e.Bannis) != 2 || e.Bannis[0].Reseau != "203.0.113.7" ||
		e.Boites[0].Pourcent != 96 || e.Boites[1].Pourcent != -1 || e.Boites[0].DerniereCnx != 1700 || len(e.Domaines) != 1 || e.Domaines["example.org"].Selecteur != "dkim" || len(e.Partiels) != 0 {
		t.Errorf("état : %+v", e)
	}
	for _, d := range f.demandes {
		if !strings.HasPrefix(d, "GET ") {
			t.Errorf("autre chose qu'une lecture : %s", d)
		}
	}
	// Conservation, puis retrait.
	if err := purger(ctx, s.DB, time.Unix(T+3999, 0).AddDate(0, 0, 7), 7); err != nil {
		t.Fatal(err)
	}
	voulu("purge", resume(t, s, Filtre{}), "livre >alice@example.org sent [AAAA11]\nencours > [AAAB77]")
	var n int
	if err := s.DB.QueryRow(`SELECT count(*) FROM destinataires`).Scan(&n); err != nil || n != 1 {
		t.Errorf("destinataires gardés : %d %v", n, err)
	}
	if err := s.DB.QueryRow(`SELECT count(*) FROM lignes WHERE message NOT IN (SELECT id FROM messages)`).Scan(&n); err != nil || n != 0 {
		t.Errorf("lignes orphelines : %d %v", n, err)
	}
}

func TestEchecs(t *testing.T) {
	f, s, regler := banc(t)
	ctx, t0 := t.Context(), time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	regler(Reglage{Adresse: "essai", Cle: "mauvaise", SansSujet: true})
	if err := s.Tour(ctx, t0, false); err == nil || !strings.Contains(s.Etat().Erreur, "authentication failed") || strings.Contains(s.Etat().Erreur, "mauvaise") {
		t.Fatalf("mauvaise clé : %v", err)
	}
	n := len(f.demandes)
	if err := s.Tour(ctx, t0.Add(time.Minute), false); err != nil || len(f.demandes) != n {
		t.Errorf("redemandé tout de suite après un refus : %v", err)
	}
	regler(Reglage{Adresse: "essai", Cle: cleEssai, SansSujet: true})
	delete(f.reponses, "fail2ban")
	f.analyse(t0.Unix(), "a@b", "x@example.com", "y@example.org", "no action", 0, "unknown")
	if err := s.Tour(ctx, t0.Add(2*time.Minute), true); err != nil {
		t.Fatal(err)
	}
	if e := s.Etat(); e.Erreur != "" || strings.Join(e.Partiels, ",") != "adresses bloquées" || e.Quarant[0].Sujet != "" {
		t.Errorf("état : %+v", e)
	}
	if m, _ := s.Un(ctx, 1); m == nil || m.Sujet != "" {
		t.Errorf("sujet gardé : %+v", m)
	}
	// Une redirection n'emporte pas la clé.
	ailleurs := 0
	b := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { ailleurs++ }))
	defer b.Close()
	a := httptest.NewTLSServer(http.RedirectHandler(b.URL, http.StatusFound))
	defer a.Close()
	h := a.Client()
	h.CheckRedirect = clientHTTP().CheckRedirect
	if _, err := NouveauClient(a.URL, "x", h).Version(ctx); err == nil || ailleurs != 0 {
		t.Errorf("redirection suivie : %v", err)
	}
	if _, err := NouveauClient("https://127.0.0.1", "x", nil).Version(ctx); err == nil || !strings.Contains(err.Error(), "refusée") {
		t.Errorf("adresse interne : %v", err)
	}
	for v, voulu := range map[string]string{"mail.example.org": "https://mail.example.org", "https://Mail.example.org:8443/admin?x=1": "https://mail.example.org:8443", "http://mail.example.org": "", "https://a:b@mail.example.org": "", "": ""} {
		if got, err := Adresse(v); got != voulu || (err == nil) != (voulu != "") {
			t.Errorf("%q : %q %v", v, got, err)
		}
	}
	if x := nettoyer("a\u202eb\x00c\nd", 10); x != "abc d" {
		t.Errorf("nettoyer : %q", x)
	}
}

// Tour ordinaire (300 lignes, 30 analyses, rien de neuf) et premier tour.
func BenchmarkTour(b *testing.B) {
	f, s, regler := banc(b)
	regler(Reglage{Adresse: "essai", Cle: cleEssai})
	t0 := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	for i := range 2000 {
		q, id := fmt.Sprintf("A%05X", i), fmt.Sprintf("m%d@example.com", i)
		t := t0.Unix() - 20000 + int64(i)*10
		f.ligne(t, q+": client=mx.example.com[192.0.2.25]")
		f.ligne(t, q+": message-id=<"+id+">")
		f.ligne(t, q+": from=<bob@example.com>, size=2000, nrcpt=1 (queue active)")
		f.ligne(t+1, q+": to=<alice@example.org>, relay=dovecot, delay=1, delays=1/0/0/0, dsn=2.0.0, status=sent (250 Saved)")
		f.analyse(t, id, "bob@example.com", "alice@example.org", "no action", 1, "unknown")
	}
	debut := time.Now()
	if err := s.Tour(b.Context(), t0, false); err != nil {
		b.Fatal(err)
	}
	premier := float64(time.Since(debut).Milliseconds())
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		if err := s.Tour(b.Context(), t0.Add(time.Duration(i+1)*time.Second), false); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportMetric(premier, "ms/premier")
}

// Relecture du 25/12 : cas qui bloquaient la lecture ou trompaient la page.
func TestRelecture(t *testing.T) {
	const client, clef = ": client=mx.example.com[192.0.2.25]", "example.org"
	livre := func(q, a string) string {
		return q + ": to=<" + a + ">, relay=dovecot[172.22.1.250]:24, delay=1, delays=1/0/0/0, dsn=2.0.0, status=sent (250 Saved)"
	}
	attend := func(q, a string) string {
		return q + ": to=<" + a + ">, relay=none, delay=1, delays=1/0/0/0, dsn=4.0.0, status=deferred (plus tard)"
	}
	preparer := func(t *testing.T) (*faux, *Suivi, func(), int64) {
		f, s, regler := banc(t)
		regler(Reglage{Adresse: "essai", Cle: cleEssai})
		t0, n := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC), 0
		return f, s, func() {
			t.Helper()
			n++
			if err := s.Tour(t.Context(), t0.Add(time.Duration(n)*time.Minute), false); err != nil {
				t.Fatal(err)
			}
		}, t0.Unix()
	}
	verifier := func(t *testing.T, s *Suivi, voulu string) {
		t.Helper()
		if got := resume(t, s, Filtre{}); got != voulu {
			t.Errorf("reçu\n%s\n--- voulu\n%s", got, voulu)
		}
	}
	t.Run("adresse trop longue ou avec un caractère retiré", func(t *testing.T) {
		f, s, tour, T := preparer(t)
		longue := strings.Repeat("a", 300) + "@example.net"
		f.ligne(T, "AAAA11"+client)
		for _, a := range []string{longue, "z\u200b@example.net"} {
			f.ligne(T+1, attend("AAAA11", a))
			f.ligne(T+2, attend("AAAA11", a))
		}
		tour()
		if m, _ := s.Un(t.Context(), 1); m == nil || len(m.Dest) != 2 {
			t.Errorf("%+v", m)
		}
	})
	t.Run("analyse lente", func(t *testing.T) {
		f, s, tour, T := preparer(t)
		f.ligne(T, "AAAA11"+client)
		f.ligne(T, "AAAA11: message-id=<lent@example.com>")
		f.ligne(T+9, livre("AAAA11", "alice@example.org"))
		f.analyse(T+3, "vite@example.com", "b@example.com", "alice@example.org", "no action", 1, "unknown")
		tour()
		f.analyse(T+1, "lent@example.com", "pub@example.com", "alice@example.org", "add header", 9, "unknown")
		tour()
		tour()
		verifier(t, s, "spam pub@example.com>alice@example.org sent [AAAA11]\nencours b@example.com>alice@example.org []")
		if c, _ := lireCurseur(t.Context(), s.DB, "rspamd"); len(c.Recentes) != 2 {
			t.Errorf("%+v", c)
		}
	})
	t.Run("transféré : même Message-ID, deux analyses", func(t *testing.T) {
		f, s, tour, T := preparer(t)
		f.ligne(T, "AAAA11"+client)
		f.ligne(T+4, "AAAA11: message-id=<x@example.com>")
		f.ligne(T+6, livre("AAAA11", "alice+achats@example.org"))
		f.ligne(T+6, "BBBB22: client=dovecot[172.22.1.250]")
		f.ligne(T+6, "BBBB22: message-id=<x@example.com>")
		f.ligne(T+8, "BBBB22: to=<a@example.net>, relay=mx[192.0.2.9]:25, delay=2, delays=1/0/0/1, dsn=2.0.0, status=sent (250 ok)")
		f.rangement(T+6, "lmtp(alice@example.org)<1><a>: sieve: msgid=<x@example.com>: fileinto action: stored mail into mailbox 'Junk'")
		tour()
		f.analyse(T+5, "x@example.com", "pub@example.com", "alice+achats@example.org", "add header", 9, "unknown")
		f.mu.Lock()
		f.rspamd = append(f.rspamd, map[string]any{"unix_time": T + 6, "score": 0, "action": "no action", "ip": "172.22.1.250", "sender_smtp": "pub@example.com",
			"rcpt_smtp": []string{"a@example.net"}, "subject": "unknown", "message-id": "x@example.com", "symbols": []any{}})
		f.mu.Unlock()
		tour()
		verifier(t, s, "spam pub@example.com>alice+achats@example.org sent [AAAA11]\nlivre pub@example.com>a@example.net sent [BBBB22]")
		if m, _ := s.Un(t.Context(), 1); m == nil || m.Dest[0].Dossier != "Junk" {
			t.Errorf("dossier : %+v", m)
		}
		if m, _ := s.Un(t.Context(), 2); m == nil || m.Sujet != "" || m.Score != 0 {
			t.Errorf("%+v", m)
		}
	})
	t.Run("lignes bizarres", func(t *testing.T) {
		f, s, tour, T := preparer(t)
		f.mu.Lock()
		f.rspamd = append(f.rspamd, map[string]any{"unix_time": T, "action": "no action", "sender_smtp": "a@example.com", "rcpt_smtp": map[string]any{}, "message-id": "vide@x", "symbols": []any{}},
			map[string]any{"unix_time": T + 1, "action": []int{1}}, map[string]any{"unix_time": T + 2, "action": "no action", "sender_smtp": "b@example.com", "rcpt_smtp": "seul@example.org", "message-id": "seul@x"})
		f.mu.Unlock()
		tour()
		verifier(t, s, "encours a@example.com> []\nencours b@example.com>seul@example.org []")
	})
	t.Run("un mail à 500 personnes", func(t *testing.T) {
		f, s, tour, T := preparer(t)
		f.ligne(T, "AAAA11: client=box[198.51.100.4], sasl_method=PLAIN, sasl_username=alice@example.org")
		f.ligne(T, "AAAA11: from=<alice@example.org>, size=900, nrcpt=500 (queue active)")
		for i := range 150 {
			f.ligne(T+1, attend("AAAA11", fmt.Sprintf("u%d@example.net", i)))
		}
		tour()
		l, err := s.Envois(t.Context(), time.Unix(T, 0), 1)
		if err != nil || len(l) != 1 || l[0].Dest != 500 || l[0].N != 1 {
			t.Errorf("%+v %v", l, err)
		}
	})
	t.Run("nouvel essai d'un vieux message, puis retrait de la file", func(t *testing.T) {
		f, s, tour, T := preparer(t)
		f.ligne(T, "AAAA11: from=<alice@example.org>, size=900, nrcpt=1 (queue active)")
		f.ligne(T+1, attend("AAAA11", "x@example.net"))
		f.ligne(T+2, "BBBB22"+client)
		f.ligne(T+3, livre("BBBB22", "a@example.org"))
		f.ligne(T+4, attend("BBBB22", "b@example.net"))
		tour()
		verifier(t, s, "attente >a@example.org sent,b@example.net deferred [BBBB22]")
		f.ligne(T+5, "BBBB22: removed")
		tour()
		verifier(t, s, "echec >a@example.org sent,b@example.net retire [BBBB22]")
	})
	t.Run("deux refus identiques dans la même seconde", func(t *testing.T) {
		f, s, tour, T := preparer(t)
		const refus = "NOQUEUE: reject: RCPT from unknown[192.0.2.66]: 554 5.7.1 non; from=<s@example.com> to=<u@example.org> proto=ESMTP helo=<x>"
		f.ligne(T, refus)
		f.ligne(T, refus)
		tour()
		f.ligne(T, refus)
		tour()
		tour()
		if _, n, _ := s.ListeRefus(t.Context(), time.Unix(T, 0), 9); n != 3 {
			t.Errorf("%d refus", n)
		}
	})
	t.Run("sujets oubliés, clé DKIM illisible", func(t *testing.T) {
		f, s, regler := banc(t)
		t0 := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
		f.reponses["domain/all"] = `[{"domain_name":"casse.example.net","active":1},{"domain_name":"example.org","active":1}]`
		f.ligne(t0.Unix(), "AAAA11"+client)
		f.ligne(t0.Unix(), "AAAA11: warning: header Subject: secret from mx; from=<a@example.com>")
		f.analyse(t0.Unix(), "a@b", "x@example.com", "y@example.org", "no action", 0, "unknown")
		for i, sans := range []bool{false, true} {
			regler(Reglage{Adresse: "essai", Cle: cleEssai, SansSujet: sans})
			if err := s.Tour(t.Context(), t0.Add(time.Duration(i+1)*time.Minute), true); err != nil {
				t.Fatal(err)
			}
			var n int
			if err := s.DB.QueryRow(`SELECT (SELECT count(*) FROM messages WHERE sujet != '') + (SELECT count(*) FROM lignes WHERE texte LIKE '%secret%')`).Scan(&n); err != nil || (n > 0) == sans {
				t.Errorf("sans sujets %v : %d %v", sans, n, err)
			}
		}
		if e := s.Etat(); len(e.Domaines) != 2 || e.Domaines[clef].Publique != "MIIBabc" || !slices.Contains(e.Partiels, "domaines") {
			t.Errorf("%+v", e)
		}
	})
}

// « En cours » ne dure pas : au-delà d'une heure sans nouvelle, la suite est
// inconnue. Une ligne en retard remet l'état juste (SPEC § 413).
func TestSansNouvelle(t *testing.T) {
	f, s, regler := banc(t)
	regler(Reglage{Adresse: "essai", Cle: cleEssai, Jours: 30})
	t0 := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	f.analyse(t0.Unix(), "vieux@b", "x@example.com", "alice@example.org", "no action", 0, "unknown")
	tour := func(d time.Duration, voulu string) {
		t.Helper()
		if err := s.Tour(t.Context(), t0.Add(d), true); err != nil {
			t.Fatal(err)
		}
		if r := resume(t, s, Filtre{}); r != voulu {
			t.Errorf("après %v : %s", d, r)
		}
	}
	tour(time.Minute, "encours x@example.com>alice@example.org []")
	tour(59*time.Minute, "encours x@example.com>alice@example.org []")
	tour(2*time.Hour, "inconnu x@example.com>alice@example.org []")
	c, err := s.Compter(t.Context(), Filtre{Debut: t0.Add(-time.Hour).Unix()}, []int64{t0.Add(-time.Hour).Unix()}, t0.Add(3*time.Hour).Unix(), 3600)
	if err != nil || c.Etats[Inconnu] != 1 || c.Tranches[1].Inconnus != 1 || c.Tranches[1].Total() != 1 {
		t.Errorf("%+v %v", c, err)
	}
	f.ligne(t0.Unix(), "AAAA11: client=mx[192.0.2.25]")
	f.ligne(t0.Unix(), "AAAA11: message-id=<vieux@b>")
	f.ligne(t0.Unix()+1, "AAAA11: to=<alice@example.org>, relay=dovecot, delay=1, delays=1/0/0/0, dsn=2.0.0, status=sent (ok)")
	tour(2*time.Hour+time.Minute, "livre x@example.com>alice@example.org sent [AAAA11]")
}

// SPEC § 466 : droits en texte ou en nombre ; absents ou « [] » : rien montré.
func TestAccesBoite(t *testing.T) {
	for in, attendu := range map[string]string{
		`{"imap_access":"1","pop3_access":"0","smtp_access":1,"sieve_access":0,"tls_enforce_in":"1","passwd_update":"2026-12-25"}`: "[{IMAP true} {POP3 false} {SMTP true} {Sieve false}] true false",
		`{"smtp_access":"0","tls_enforce_out":"1"}`: "[{SMTP false}] false true",
		`[]`: "[] false false", ``: "[] false false", `null`: "[] false false",
	} {
		var b Boite
		b.lireAcces(json.RawMessage(in))
		if s := fmt.Sprint(b.Acces, b.TLSRecu, b.TLSEnvoi); s != attendu {
			t.Errorf("%s : %s", in, s)
		}
	}
}
