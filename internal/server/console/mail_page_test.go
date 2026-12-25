// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"mirador-stack/internal/server/base"
	"mirador-stack/internal/server/mailcow"
)

// Page « Messagerie » (SPEC § 375) : réglage, lecture, recherche, retrait.
func TestPageMail(t *testing.T) {
	b := nouveauBanc(t)
	const cle = "CLE-ESSAI-0001"
	T := b.h.maintenant().Unix()
	ligne := func(dt int64, m string) string {
		return fmt.Sprintf(`{"time":"%d","program":"postfix/x","priority":"info","message":%q}`, T+dt, m)
	}
	reponses := map[string]string{
		"status/version": `{"version":"2026-11"}`,
		"logs/postfix": "[" + strings.Join([]string{ // la plus récente d'abord
			ligne(-10, "NOQUEUE: reject: RCPT from unknown[203.0.113.66]: 554 5.7.1 <z@example.org>: Recipient address rejected: Access denied; from=<s@example.com> to=<z@example.org> proto=ESMTP helo=<x>"),
			ligne(-98, "BBBB22: to=<x@example.net>, relay=none, delay=2, delays=1/0/0/1, dsn=4.4.1, status=deferred (<b>délai</b> dépassé)"),
			ligne(-100, "BBBB22: message-id=<m2@example.org>"),
			ligne(-100, "BBBB22: client=box[203.0.113.4], sasl_method=PLAIN, sasl_username=alice@example.org"),
		}, ",") + "]",
		"logs/rspamd-history": fmt.Sprintf(`[{"unix_time":%d,"score":18.5,"required_score":15,"action":"reject","ip":"203.0.113.25","user":"unknown","sender_smtp":"pub@example.com","rcpt_smtp":["alice@example.org"],"subject":"<script>gagné</script>","message-id":"m1@example.com","size":100,"symbols":{"BAYES_SPAM":{"score":5.1}}}]`, T-200),
		"mailq/all":           fmt.Sprintf(`[{"queue_name":"deferred","queue_id":"BBBB22","arrival_time":%d,"message_size":1848,"sender":"alice@example.org","recipients":["x@example.net (délai dépassé)"]}]`, T-100),
		"quarantine/all":      fmt.Sprintf(`[{"qid":"Q1","subject":"Colis","virus_flag":1,"score":15.4,"rcpt":"alice@example.org","sender":"s@example.com","action":"reject","created":%d}]`, T-300),
		"status/containers":   `{"dovecot-mailcow":{"container":"dovecot-mailcow","state":"running","image":"dovecot:2"},"unbound-mailcow":{"container":"unbound-mailcow","state":"exited"}}`,
		"status/vmail":        `{"used":"65G","total":"105G","used_percent":"66%"}`,
		"mailbox/all":         `[{"username":"alice@example.org","active":1,"quota":1000,"quota_used":960,"messages":12}]`,
		"domain/all":          `[{"domain_name":"example.org","active":1}]`,
		"dkim/example.org":    `{"pubkey":"MIIB","dkim_selector":"dkim"}`,
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-API-Key") != cle {
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, `{"type":"error","msg":"authentication failed"}`)
			return
		}
		chemin := strings.TrimPrefix(r.URL.Path, "/api/v1/get/")
		if strings.HasPrefix(chemin, "logs/") {
			chemin = chemin[:strings.LastIndexByte(chemin, '/')]
		}
		if x, ok := reponses[chemin]; ok {
			fmt.Fprint(w, x)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	db, err := base.Ouvrir(filepath.Join(t.TempDir(), "mail.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := &mailcow.Suivi{DB: db, Reglages: b.c.db, Cle: cleTest, Journal: b.c.journal, HTTP: srv.Client()}
	if err := s.Ouvrir(t.Context()); err != nil {
		t.Fatal(err)
	}
	b.c.opt.Mailcow = s
	c, _ := b.premierAdmin("admin", mdpAdmin)
	page := func(u string) string { t.Helper(); _, x, _ := b.get(c, u); return x }
	poster := func(v url.Values) string {
		t.Helper()
		v.Set("csrf", b.csrf(c, cheminMailReglages))
		b.post(c, cheminMail, v)
		return page(cheminMailReglages)
	}
	pageContient(t, page("/mail"), []string{"Adresse de mailcow"}, []string{`<nav class="onglets onglets-cyber"`, "Retirer"})
	pageContient(t, page("/"), nil, []string{`href="/mail"`})
	enr := func(adresse, cle string) url.Values {
		return url.Values{"action": {"enregistrer"}, "adresse": {adresse}, "cle_api": {cle}, "jours": {"7"}, "sujets": {"1"}}
	}
	for _, x := range []struct{ adresse, cle, voulu string }{
		{"http://mail.example.org", cle, "https"}, {srv.URL, "", "lé de l&#39;API à saisir"}, {srv.URL, "a b", "chiffres et tirets"}, {srv.URL, "FAUSSE-CLE", "authentication failed"},
	} {
		pageContient(t, poster(enr(x.adresse, x.cle)), []string{x.voulu}, []string{"FAUSSE-CLE", "Ne plus suivre"})
	}
	pageContient(t, poster(enr(srv.URL, cle)), []string{"2026-11 enregistré", "Ne plus suivre", "vide = garder", `href="/mail"`}, []string{cle})
	pageContient(t, poster(enr("https://autre.example.org", "")), []string{"dresse changée"}, nil)
	pageContient(t, poster(enr(srv.URL, "")), []string{"2026-11 enregistré"}, nil)
	pageContient(t, page("/mail"), []string{"Première lecture dans la minute"}, nil)
	if err := s.Tour(t.Context(), b.h.maintenant(), true); err != nil {
		t.Fatal(err)
	}
	pageContient(t, page("/mail"), []string{"pub@example.com", "&lt;script&gt;gagné", "alice@example.org", "x@example.net", "18.5", "refusé", "en attente", "mail-histo", `data-message="1"`, "Choisir un message", `href="/mail.csv"`}, []string{"<script>gagné"})
	pageContient(t, page("/mail?sens=envoye"), []string{"x@example.net"}, []string{"pub@example.com"})
	_, csv, _ := b.get(c, "/mail.csv?etat=rejete")
	pageContient(t, csv, []string{"date,sens,de,a", "pub@example.com", "<script>gagné", "18.5"}, []string{"x@example.net"})
	pageContient(t, page("/mail?message=2&etat=rejete"), []string{`class="mail-colonnes ouverte"`, `class="mail-titre"`, `aria-current="true"><b class="mail-de">`}, []string{"Choisir un message", "<script>gagné"})
	pageContient(t, page("/mail?message=99"), []string{"Choisir un message"}, nil)
	pageContient(t, page("/mail?q=rien"), []string{"Aucun message avec ces filtres"}, []string{"pub@example.com"})
	pageContient(t, page("/mail?vue=file"), []string{"délai dépassé", "x@example.net"}, nil)
	pageContient(t, page("/mail?vue=quarantaine"), []string{"Colis", "virus", srv.URL + "/quarantine"}, nil)
	pageContient(t, page("/mail?vue=protection"), []string{`href="/address?ip=203.0.113.66"`, "Recipient address rejected: Access denied", "Liste illisible", `href="/mail?compte=alice%40example.org"`}, nil)
	pageContient(t, page("/mail?vue=etat"), []string{"unbound-mailcow", "1 arrêté", "66%", "96 %", "vérification en attente", "adresses bloquées"}, nil)
	pageContient(t, page("/integrations"), []string{"mailcow", "1 en attente"}, nil)
	var trouve int
	for i := 1; i <= 2; i++ {
		x := page(fmt.Sprintf("/mail/message/%d", i))
		if strings.Contains(x, "BAYES_SPAM") {
			trouve++
			pageContient(t, x, []string{"&lt;script&gt;gagné", "m1@example.com", `href="/address?ip=203.0.113.25"`}, []string{"<script>gagné"})
		} else {
			trouve++
			pageContient(t, x, []string{"&lt;b&gt;délai", "BBBB22", "Envoyé par la boîte", "En attente, mailcow réessaie seul", "BBBB22: client=box[203.0.113.4]"}, []string{"<b>délai"})
		}
	}
	r, _ := http.NewRequest(http.MethodGet, b.srv.URL+"/mail/message/2", nil)
	r.Header.Set("X-Requested-With", "mirador")
	rep, err := c.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	brut, _ := io.ReadAll(rep.Body)
	_ = rep.Body.Close()
	pageContient(t, string(brut), []string{`class="mail-titre"`, `class="mail-bilan erreur"`, "&lt;script&gt;gagné"}, []string{"<html", "<script>"})
	if code, _, _ := b.get(c, "/mail/message/99"); trouve != 2 || code != http.StatusNotFound {
		t.Error("messages", trouve, code)
	}
	var n int
	if err := b.c.db.QueryRow(`SELECT count(*) FROM audit WHERE (avant || apres || objet) LIKE '%' || ? || '%'`, cle).Scan(&n); err != nil || n != 0 {
		t.Errorf("clé dans l'audit : %d %v", n, err)
	}
	if err := b.c.db.QueryRow(`SELECT count(*) FROM reglages WHERE valeur LIKE '%' || ? || '%'`, cle).Scan(&n); err != nil || n != 0 {
		t.Errorf("clé en clair : %d %v", n, err)
	}
	pageContient(t, poster(url.Values{"action": {"retirer"}}), []string{"Adresse de mailcow"}, []string{"Ne plus suivre"})
	if err := s.Tour(t.Context(), b.h.maintenant(), true); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT count(*) FROM messages`).Scan(&n); err != nil || n != 0 {
		t.Errorf("messages gardés : %d %v", n, err)
	}
	// Réservée aux administrateurs.
	lecteur := b.connecterLecture(t)
	for _, u := range []string{"/mail", "/mail/message/1", "/mail.csv"} {
		if code, _, _ := b.get(lecteur, u); code != http.StatusForbidden {
			t.Errorf("%s ouverte à un compte lecture : %d", u, code)
		}
	}
}
