// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/auth"
	"mirador-stack/internal/server/base"
	"mirador-stack/internal/server/messagerie"
	"mirador-stack/internal/server/rapportsmail"
)

// Page « Messagerie » (SPEC § 375) : réglage, lecture, recherche, retrait.
func TestPageMail(t *testing.T) {
	b := nouveauBanc(t)
	const cle, cleW = "CLE-ESSAI-0001", "CLE-ESSAI-W002"
	var ecrits []string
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
		"logs/rspamd-history": fmt.Sprintf(`[{"unix_time":%d,"score":18.5,"required_score":15,"action":"reject","ip":"203.0.113.25","user":"unknown","sender_smtp":"pub@example.com","rcpt_smtp":["alice@example.org"],"subject":"<script>gagné</script>","message-id":"m1@example.com","size":100,"sender_mime":"Banque@banque.example","symbols":{"BAYES_SPAM":{"score":5.1,"options":["100.00%%"]},"MAILCOW_INTERNAL_ALIAS":{"score":9999},"REGLE_RARE":{"score":0.2,"description":"Rare <i>rule</i>"},"R_SPF_FAIL":{"score":0,"options":["-all"]},"R_DKIM_NA":{"score":0},"RBL_SPAMHAUS_CSS":{"score":2},"DBL_SPAM":{"score":3}}}]`, T-200),
		"alias/all":           "[]", "alias-domain/all": "[]", "logs/dovecot": "[]", "logs/sogo": "[]", "logs/netfilter": "[]",
		"mailq/all":         fmt.Sprintf(`[{"queue_name":"deferred","queue_id":"BBBB22","arrival_time":%d,"message_size":1848,"sender":"alice@example.org","recipients":["x@example.net (délai dépassé)"]}]`, T-100),
		"quarantine/all":    fmt.Sprintf(`[{"qid":"Q1","subject":"Colis","virus_flag":1,"score":15.4,"rcpt":"alice@example.org","sender":"s@example.com","action":"reject","created":%d}]`, T-300),
		"status/containers": `{"dovecot-mailcow":{"container":"dovecot-mailcow","state":"running","image":"dovecot:2"},"unbound-mailcow":{"container":"unbound-mailcow","state":"exited"}}`,
		"status/vmail":      `{"used":"65G","total":"105G","used_percent":"66%"}`,
		"mailbox/all":       `[{"username":"alice@example.org","active":1,"quota":1000,"quota_used":960,"messages":12,"attributes":{"imap_access":"1","smtp_access":"0","tls_enforce_out":"1"}}]`,
		"domain/all":        `[{"domain_name":"example.org","active":1}]`,
		"dkim/example.org":  `{"pubkey":"MIIB","dkim_selector":"dkim"}`,
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.Header.Get("X-API-Key") == cleW {
			corps, _ := io.ReadAll(r.Body)
			ecrits = append(ecrits, strings.TrimPrefix(r.URL.Path, "/api/v1/")+" "+string(corps))
			fmt.Fprint(w, `[{"type":"success","log":[],"msg":["object_modified","x"]}]`)
			return
		}
		if r.Method == http.MethodPost {
			w.WriteHeader(http.StatusForbidden)
			fmt.Fprint(w, `{"type":"error","msg":"API read/write access denied"}`)
			return
		}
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
	s := b.messagerie(t, srv)
	efface := ""
	s.Effacer = func(id string) error { efface = id; return nil }
	c, secret := b.premierAdmin("admin", mdpAdmin)
	page := func(u string) string { t.Helper(); _, x, _ := b.get(c, u); return x }
	poster := func(v url.Values) string {
		t.Helper()
		if l, _ := messagerie.LireReglages(t.Context(), b.c.db); len(l) > 0 && !v.Has("serveur") {
			v.Set("serveur", l[0].ID)
		}
		v.Set("csrf", b.csrf(c, cheminMailReglages))
		b.post(c, cheminMail, v)
		return page(cheminMailReglages)
	}
	pageContient(t, page("/mail"), []string{"Ajouter un serveur"}, []string{`<nav class="onglets onglets-cyber"`, "Retirer"})
	pageContient(t, page("/"), nil, []string{`href="/mail"`})
	enr := func(adresse, cle string) url.Values {
		return url.Values{"action": {"enregistrer"}, "genre": {"mailcow"}, "adresse": {adresse}, "cle_api": {cle}, "jours": {"7"}, "sujets": {"1"}}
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
	pageContient(t, page("/mail"), []string{"pub@example.com", "&lt;script&gt;gagné", "alice@example.org", "x@example.net", "18,5", "refusé", "en attente", "mail-histo", `data-message="1"`, "Choisir un message", `href="/mail.csv"`}, []string{"<script>gagné"})
	pageContient(t, page("/mail?sens=envoye"), []string{"x@example.net"}, []string{"pub@example.com"})
	_, csv, _ := b.get(c, "/mail.csv?etat=rejete")
	pageContient(t, csv, []string{"\ufeffDate;Sens;De;À", "pub@example.com", "<script>gagné", ";18,5;"}, []string{"x@example.net"})
	pageContient(t, page("/mail?message=2&etat=rejete"), []string{`class="mail-colonnes ouverte"`, `class="mail-titre"`, `aria-current="true"><b class="mail-de">`}, []string{"Choisir un message", "<script>gagné"})
	pageContient(t, page("/mail?message=99"), []string{"Choisir un message"}, nil)
	pageContient(t, page("/mail?q=rien"), []string{"Aucun message avec ces filtres"}, []string{"pub@example.com"})
	pageContient(t, page("/mail?vue=file"), []string{"délai dépassé", "x@<wbr>example.<wbr>net"}, nil)
	pageContient(t, page("/mail?vue=quarantaine"), []string{"Colis", "virus", srv.URL + "/quarantine"}, nil)
	pageContient(t, page("/mail?vue=protection"), []string{`href="/address?ip=203.0.113.66"`, "Recipient address rejected: Access denied", "Liste illisible", `href="/mail?compte=alice%40example.org"`}, nil)
	pageContient(t, page("/mail?vue=etat"), []string{"unbound-mailcow", "1 arrêté", "66 %", "vérification en attente", "adresses bloquées"}, nil)
	pageContient(t, page("/mail?vue=boites"), []string{"96 %", "<s>SMTP</s>", "</span>IMAP</span>", "TLS exigé pour envoyer", "Protocole barré", "alice@example.org", "Allumer les actions"}, []string{"Couper l'envoi", "boites=toutes"})
	pageContient(t, page("/mail?vue=boites&boite=alice%40example.org"), []string{"30 jours", "203.0.113.4", "SMTP"}, nil)
	pageContient(t, page("/mail?etat=rejete&etat=attente"), []string{"pub@example.com", "x@example.net"}, nil)
	jour := b.h.maintenant().In(fuseau.Load()).Format("2006-01-02")
	pageContient(t, page("/mail?du="+jour+"&au="+jour), []string{"pub@example.com", `value="` + jour + `"`}, nil)
	pageContient(t, page("/mail?du=2020-01-01&au=2020-01-02"), []string{"Aucun message"}, []string{"pub@example.com"})
	pageContient(t, page("/integrations"), []string{"mailcow", "1 en attente"}, nil)
	var trouve int
	for i := 1; i <= 2; i++ {
		x := page(fmt.Sprintf("/mail/message/%d", i))
		if strings.Contains(x, "BAYES_SPAM") {
			trouve++
			pageContient(t, x, []string{"&lt;script&gt;gagné", "m1@example.com", `href="/address?ip=203.0.113.25"`}, []string{"<script>gagné"})
			pageContient(t, x, []string{`for="mail-p-antispam"`, `id="mail-p-securite"`, "est passé</h3>", "Reçu de", "Antispam : score 18,5, refus à partir de 15,0", // onglets (SPEC § 412)
				"MAILCOW_INTERNAL_ALIAS", "&#43;9999,00", "Alias réservé à vos boîtes", "Rare &lt;i&gt;rule&lt;/i&gt;", "100.00%", "Règles sans effet sur le score : 2",
				`<b>SPF</b> <span class="pastille erreur">échoué</span>`, `<b>DKIM</b> <span class="pastille ">pas signé</span>`, `<b>DMARC</b> <span class="pastille ">pas dit</span>`,
				"Banque@banque.example", `<a class="mail-qui" href="/mail?periode=7j&amp;q=pub%40example.com"`, "Sur des listes noires",
				// Un lien listé n'accuse pas l'adresse (SPEC § 468).
				"Liens et domaines du message</h3>\n<p class=\"message attention\">Sur des listes noires : <code>DBL_SPAM</code></p>", "Sur des listes noires : <code>RBL_SPAMHAUS_CSS</code></p>"}, []string{"Aucune attaque vue", "Bloquer cette adresse", "<i>rule"})
		} else {
			trouve++
			pageContient(t, x, []string{"&lt;b&gt;délai", "BBBB22", "Envoyé par la boîte", "En attente, le serveur réessaie seul", `BBBB22: client=box[<a class="fiche-ip" href="/address?ip=203.0.113.4">203.0.113.4</a>]`}, []string{"<b>délai"})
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
	// La page ouverte redemande sa liste, avec ses filtres ; pas les pages plus anciennes.
	pageContient(t, page("/mail?etat=rejete"), []string{`data-rafraichir="/fragments/mail?etat=rejete" data-intervalle="15"`}, nil)
	pageContient(t, page("/mail?avant=1"), nil, []string{"data-rafraichir=\"/fragments/mail"})
	pageContient(t, page("/fragments/mail?etat=rejete"), []string{"pub@example.com", `<span class="pastille erreur">refusé</span> <span class="pastille ">reçu</span> <span class="pastille erreur">spam</span>`, "<template data-mail-nombres>", "&lt;script&gt;gagné"}, []string{"<html", "x@example.net", "<script>", "data-rafraichir"})
	pageContient(t, page("/mail?vue=protection&bloquer=203.0.113.25"), nil, []string{`value="203.0.113.25"`}) // actions éteintes : pas de formulaire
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
	// Actions : éteintes, puis allumées avec une clé qui peut écrire.
	agir := func(faire, cible string) string {
		return poster(url.Values{"action": {"agir"}, "faire": {faire}, "cible": {cible}})
	}
	liberer := url.Values{"action": {"agir"}, "faire": {"q-liberer"}, "cible": {"1"}}
	b.post(c, "/admin-mode/exit", url.Values{"csrf": {b.csrf(c, cheminMailReglages)}})
	pageContient(t, poster(liberer), []string{"code 2FA demandé"}, nil)
	b.post(c, "/admin-mode/open", url.Values{"csrf": {b.csrf(c, cheminMailReglages)}, "code": {b.code(secret)}})
	pageContient(t, agir("q-liberer", "1"), []string{"ctions éteintes"}, nil)
	pageContient(t, poster(url.Values{"action": {"cle_action"}, "cle_ecriture": {cle}}), []string{"lecture seule"}, []string{"Éteindre et supprimer"})
	pageContient(t, poster(url.Values{"action": {"cle_action"}, "cle_ecriture": {cleW}}), []string{"ctions allumées", "Éteindre et supprimer"}, []string{cleW})
	pageContient(t, page("/mail?vue=protection&bloquer=203.0.113.25"), []string{`value="203.0.113.25"`}, nil)
	pageContient(t, page("/mail?vue=protection&bloquer=%22%3E%3Cb%3E"), []string{`id="ml-bloquer"`}, []string{`"><b>`})
	pageContient(t, page("/mail?vue=file"), []string{`name="faire" value="f-relancer"`, `name="cible" value="BBBB22"`}, nil)
	ecrits = nil
	pageContient(t, agir("f-effacer", "BBBB22"), []string{"1 message supprimé de la file"}, nil)
	pageContient(t, agir("f-effacer", "ZZZZ"), nil, []string{"effacé de la file"})
	pageContient(t, agir("bloquer", "203.0.113.66"), []string{"1 adresse bloquée"}, nil)
	pageContient(t, agir("bloquer", "127.0.0.1"), nil, []string{"adresse bloquée"})
	// Plusieurs d'un coup (SPEC § 483) : une seule demande au serveur, et rien
	// du tout si l'une d'elles est la vôtre.
	avant := len(ecrits)
	pageContient(t, poster(url.Values{"action": {"agir"}, "faire": {"bloquer"}, "cible": {"203.0.113.71", "203.0.113.72"}}), []string{"2 adresses bloquées"}, nil)
	pageContient(t, poster(url.Values{"action": {"agir"}, "faire": {"bloquer"}, "cible": {"203.0.113.73", "127.0.0.1"}}), nil, []string{"adresses bloquées"})
	pageContient(t, poster(url.Values{"action": {"agir"}, "faire": {"bloquer"}}), []string{"ien de choisi"}, nil)
	if x := strings.Join(ecrits[avant:], "|"); x != `edit/fail2ban {"attr":{"action":"blacklist"},"items":["203.0.113.71/32","203.0.113.72/32"]}` {
		t.Error(x)
	}
	ecrits = ecrits[:avant]
	// Depuis l'onglet Graphiques : on y revient, sur la même période.
	l, _ := messagerie.LireReglages(t.Context(), b.c.db)
	for periode, voulu := range map[string]string{"24h": "24h", "<x>": "7j"} {
		_, _, h := b.post(c, cheminMail, url.Values{"csrf": {b.csrf(c, cheminMailReglages)}, "serveur": {l[0].ID}, "action": {"agir"}, "faire": {"bloquer"}, "cible": {"203.0.113.74"}, "retour": {"graphiques"}, "periode": {periode}})
		if x := h.Get("Location"); x != "/mail?periode="+voulu+"&vue=graphiques" {
			t.Error("retour :", x)
		}
	}
	ecrits = ecrits[:avant]
	// Sous le graphique : les plus insistantes ; la vôtre n'a ni bouton ni case.
	for ip, n := range map[string]int{"203.0.113.80": 3, "127.0.0.1": 2, "192.0.2.80": 1} {
		for range n {
			if _, err := s.Un("1").DB.Exec(`INSERT INTO echecs(t, compte, ip, service) VALUES (?, 'alice@example.org', ?, 'imap')`, T-60, ip); err != nil {
				t.Fatal(err)
			}
		}
	}
	pageContient(t, page("/mail?vue=graphiques&periode=24h"), []string{"Adresses les plus insistantes", "Blocage fait par mailcow, pour ce serveur de messagerie seulement", "Bloquer 203.0.113.80 dans mailcow ?", `form="ml-une" name="cible" value="203.0.113.80"`, `name="periode" value="24h"`, `title="votre adresse en ce moment">à vous`}, []string{`name="cible" value="127.0.0.1"`})
	pageContient(t, page("/mail?vue=protection"), []string{`<input type="checkbox" name="cible" value="203.0.113.80"`, `form="ml-une" name="cible" value="203.0.113.80"`, "Bloquer dans mailcow", "allumer la liste de blocage"}, []string{`name="cible" value="127.0.0.1"`})
	// Dans mirador (SPEC § 484) : liste allumée, une semaine de recul, et jamais
	// un utilisateur connu.
	partout := func(ips ...string) string {
		t.Helper()
		return poster(url.Values{"action": {"agir"}, "faire": {"mirador"}, "cible": ips})
	}
	origine := func(ip string, il int64) {
		t.Helper()
		if _, err := s.Un("1").DB.Exec(`INSERT INTO origines(compte, ip, service, premier, dernier, n) VALUES ('alice@example.org', ?, 'imap', ?, ?, 1)`, ip, T-il, T); err != nil {
			t.Fatal(err)
		}
	}
	origine("198.51.100.4", 86400)
	pageContient(t, partout("192.0.2.80"), []string{"as encore une semaine"}, nil)
	origine("198.51.100.5", 9*86400)
	pageContient(t, partout("192.0.2.80"), []string{"iste de blocage désactivée"}, nil)
	rb := blocageDefaut()
	rb.Actif, rb.Jeton = true, strings.Repeat("a", 64)
	if err := b.c.ecrireBlocage(t.Context(), rb, "admin", "blocage_reglages", "127.0.0.1", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	pageContient(t, page("/mail?vue=protection"), []string{`name="faire" value="mirador"`, ">réseau d'un utilisateur<", `<input type="checkbox" name="cible" value="192.0.2.80"`}, []string{"allumer la liste de blocage"})
	pageContient(t, partout("192.0.2.80", "198.51.100.77"), []string{"rien n&#39;est bloqué dans Mirador"}, nil)
	pageContient(t, partout("192.0.2.80", "127.0.0.1"), nil, []string{"bloquées dans Mirador"})
	pageContient(t, partout("192.0.2.80", "9.9.9.9"), []string{"protégée"}, nil)
	pageContient(t, partout(), []string{"ien de choisi"}, nil)
	if x := b.c.lireBlocage(t.Context()).Ajouts; len(x) != 0 {
		t.Error("bloquées quand même :", x)
	}
	pageContient(t, partout("192.0.2.80"), []string{"1 adresse bloquée dans Mirador"}, nil)
	if x := b.c.lireBlocage(t.Context()).Ajouts; len(x) != 1 || x[0].IP != "192.0.2.80" || len(ecrits) != avant {
		t.Error("ajout :", x, len(ecrits), avant)
	}
	pageContient(t, page("/mail?vue=protection"), []string{">bloquée dans Mirador<"}, nil)
	// Boîtes visées (SPEC § 485) : la vraie, et un nom inventé.
	if _, err := s.Un("1").DB.Exec(`INSERT INTO echecs(t, compte, ip, service) VALUES (?, 'inventee@example.org', '192.0.2.90', 'imap')`, T-50); err != nil {
		t.Fatal(err)
	}
	pageContient(t, page("/mail?vue=protection"), []string{"Boîtes les plus visées, 7 jours", `<a href="/mail?compte=alice%40example.org">alice@example.org</a></td>`, `org <span class="pastille">n'existe pas<`}, []string{`alice@example.org</a> <span`})
	// La liste de blocage, elle, propose ces adresses et protège aussi vos
	// utilisateurs (SPEC § 485).
	for _, ip := range []string{"192.0.2.91", "198.51.100.9"} {
		for range 25 {
			if _, err := s.Un("1").DB.Exec(`INSERT INTO echecs(t, compte, ip, service) VALUES (?, 'alice@example.org', ?, 'imap')`, T-40, ip); err != nil {
				t.Fatal(err)
			}
		}
	}
	b.c.blocage.oublier()
	pageContient(t, page("/blocked-flows?vue=blocage"), []string{`name="ip" value="192.0.2.91"`, "Mots de passe refusés</th>", `name="min_mail"`}, []string{`name="ip" value="198.51.100.9"`, `name="utilisateur"`})
	pageContient(t, page("/address?ip=198.51.100.9"), []string{"alice@example.org se connecte de là", `name="utilisateur" value="1" required`, "25 mots de passe de messagerie refusés"}, nil)
	bloquer := func(action, champ, v, force string) int {
		t.Helper()
		b.post(c, "/blocked-flows/block", url.Values{"csrf": {b.csrf(c, cheminMailReglages)}, "action": {action}, champ: {v}, "duree": {"auto"}, "utilisateur": {force}})
		r := b.c.lireBlocage(t.Context())
		return len(r.Ajouts) + len(r.Plages)
	}
	for _, x := range []struct {
		action, champ, v, force string
		n                       int
	}{{"confirmer", "ip", "198.51.100.9", "", 1}, {"ajouter", "ip", "198.51.100.9", "", 1}, {"confirmer", "plage", "198.51.100.0/24", "", 1}, {"confirmer", "ip", "198.51.100.9", "1", 2}, {"confirmer", "ip", "192.0.2.91", "", 3}} {
		if n := bloquer(x.action, x.champ, x.v, x.force); n != x.n {
			t.Errorf("%+v : %d", x, n)
		}
	}
	// Déjà publiée, et du réseau d'un utilisateur : dit en haut (SPEC § 486).
	b.c.blocage.oublier()
	pageContient(t, page("/blocked-flows?vue=blocage"), []string{"1 adresse publiée sur le réseau d'un de vos utilisateurs", `<details class="bl-publiees" open>`, `title="alice@example.org se connecte de là"`}, nil)
	// Un compte de mirador est protégé comme une boîte.
	if err := auth.EnregistrerConfiance(t.Context(), b.c.db, auth.Confiance{Empreinte: strings.Repeat("a", 64), UtilisateurID: 1, CreeLe: b.h.maintenant(), VuLe: b.h.maintenant(), Adresse: "192.0.2.200"}); err != nil {
		t.Fatal(err)
	}
	if m, err := b.c.reseauxUtilisateurs(t.Context(), []string{"192.0.2.91", "192.0.2.0/24", "198.18.0.1"}); err != nil || len(m) != 2 || !strings.HasSuffix(m["192.0.2.91"], " (Mirador)") {
		t.Error("compte de Mirador :", m, err)
	}
	// Résumé de la semaine : la vraie boîte, jamais un nom écrit par un inconnu.
	if x := b.c.ligneResumeMail(t.Context(), b.h.maintenant().AddDate(0, 0, -7), b.h.maintenant(), i18n.FR); !strings.Contains(x, "mots de passe refusés, surtout pour alice@example.org") {
		t.Error("résumé :", x)
	}

	pageContient(t, agir("tout-casser", "1"), []string{"ction inconnue"}, nil)
	// Page restée ouverte sur un serveur retiré depuis : rien ne part ailleurs.
	pageContient(t, poster(url.Values{"action": {"agir"}, "serveur": {"9"}, "faire": {"f-effacer"}, "cible": {"BBBB22"}}), []string{"erveur introuvable"}, []string{"effacé de la file"})
	if x := strings.Join(ecrits, "|"); x != `delete/mailq ["BBBB22"]|edit/fail2ban {"attr":{"action":"blacklist"},"items":["203.0.113.66/32"]}` {
		t.Error(x)
	}
	if err := b.c.db.QueryRow(`SELECT count(*) FROM audit WHERE action IN ('mail_f_effacer', 'mail_bloquer', 'mail_actions_allumees')`).Scan(&n); err != nil || n < 3 {
		t.Errorf("audit : %d %v", n, err)
	}
	if err := b.c.db.QueryRow(`SELECT (SELECT count(*) FROM reglages WHERE valeur LIKE '%' || ?1 || '%') + (SELECT count(*) FROM audit WHERE (avant || apres || objet) LIKE '%' || ?1 || '%')`, cleW).Scan(&n); err != nil || n != 0 {
		t.Errorf("clé d'écriture en clair : %d %v", n, err)
	}
	// Même adresse deux fois ; l'adresse change : la clé d'écriture ne suit pas.
	double := enr(srv.URL, cle)
	double.Set("serveur", "")
	pageContient(t, poster(double), []string{"déjà suivi"}, nil)
	pageContient(t, poster(url.Values{"action": {"sans_actions"}}), []string{"ctions éteintes"}, []string{"Éteindre et supprimer"})
	pageContient(t, poster(url.Values{"action": {"retirer"}}), []string{"Ajouter un serveur"}, []string{"Ne plus suivre"})
	if len(s.Liste()) != 0 || efface != "1" {
		t.Error("base gardée", efface)
	}
	// Réservée aux administrateurs.
	lecteur := b.connecterLecture(t)
	for _, u := range []string{"/mail", "/mail/message/1", "/mail.csv", "/fragments/mail"} {
		if code, _, _ := b.get(lecteur, u); code != http.StatusForbidden {
			t.Errorf("%s ouverte à un compte lecture : %d", u, code)
		}
	}
}

// Stalwart (SPEC § 379) : commande montrée une seule fois, envois signés reçus
// hors session, refusés sinon.
func TestPageMailStalwart(t *testing.T) {
	b := nouveauBanc(t)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/account" {
			_ = json.NewEncoder(w).Encode(map[string]any{"permissions": messagerie.DroitsLecture, "edition": "community"})
			return
		}
		fmt.Fprint(w, `{"methodResponses":[]}`)
	}))
	defer srv.Close()
	p := b.messagerie(t, srv)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	poster := func(v url.Values) string {
		t.Helper()
		v.Set("csrf", b.csrf(c, cheminMailReglages))
		_, x, _ := b.post(c, cheminMail, v)
		return x
	}
	poster(url.Values{"action": {"enregistrer"}, "genre": {"stalwart"}, "adresse": {srv.URL}, "cle_api": {"CLE-0001"}, "jours": {"7"}, "nom": {"Mon Stalwart"}})
	_, x, _ := b.get(c, cheminMailReglages)
	pageContient(t, x, []string{"erveur Stalwart community enregistré", "Mon Stalwart", "Recevoir les événements", "sysQueuedMessageGet", "à faire"}, []string{"CLE-0001", "Quarantaine</a>", "Garder aussi les sujets"})
	corps := fmt.Sprintf(`{"events":[{"id":"1","createdAt":%q,"type":"auth.failed","data":{"remoteIp":"203.0.113.9","accountName":"alice@example.org"}}]}`, b.h.maintenant().UTC().Format(time.RFC3339))
	envoyer := func(chemin, signature string) int {
		t.Helper()
		r, _ := http.NewRequest(http.MethodPost, b.srv.URL+chemin, strings.NewReader(corps))
		r.Header.Set("X-Signature", signature)
		rep, err := b.client().Do(r)
		if err != nil {
			t.Fatal(err)
		}
		_ = rep.Body.Close()
		return rep.StatusCode
	}
	if n := envoyer("/hook/messagerie/1", messagerie.Signer("", []byte(corps))); n != http.StatusUnauthorized {
		t.Error("sans clé créée :", n)
	}
	x = poster(url.Values{"action": {"secret"}, "serveur": {"1"}})
	secret := trouver(t, regexp.MustCompile(`&#34;secret&#34;:&#34;([A-Za-z0-9_-]{43})&#34;`), x)
	pageContient(t, x, []string{"À coller une fois", "/hook/messagerie/1", "auth.failed"}, nil)
	if _, x, _ := b.get(c, cheminMailReglages); strings.Contains(x, secret) || !strings.Contains(x, "rien reçu") {
		t.Error("clé de signature montrée deux fois")
	}
	for _, y := range []struct {
		chemin, signature string
		voulu             int
	}{
		{"/hook/messagerie/1", "", 401}, {"/hook/messagerie/1", messagerie.Signer("autre", []byte(corps)), 401},
		{"/hook/messagerie/2", messagerie.Signer(secret, []byte(corps)), 401}, {"/hook/messagerie/", "x", 401},
		{"/hook/messagerie/1", messagerie.Signer(secret, []byte(corps)), 204},
	} {
		if n := envoyer(y.chemin, y.signature); n != y.voulu {
			t.Errorf("%s %q : %d", y.chemin, y.signature, n)
		}
	}
	if _, n, err := p.Un("1").EchecsCnx(t.Context(), b.h.maintenant().Add(-time.Hour), 5); n != 1 || err != nil {
		t.Error("essai raté pas noté", n, err)
	}
	// Un envoi qui traîne ne prend qu'une place, et pas longtemps.
	rendre, ok := b.c.placesMail.prendre(t.Context(), "a")
	court, fin := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer fin()
	if _, deux := b.c.placesMail.prendre(court, "a"); !ok || deux {
		t.Error("deux places pour la même adresse")
	}
	if autre, ok := b.c.placesMail.prendre(t.Context(), "b"); !ok {
		t.Error("une autre adresse attend")
	} else {
		autre()
	}
	rendre()
	if len(b.c.placesMail.pris) != 0 {
		t.Error("place pas rendue")
	}
	pageContient(t, poster(url.Values{"action": {"agir"}, "serveur": {"1"}, "faire": {"boite-couper"}, "cible": {"alice@example.org"}}), nil, []string{"nvoi coupé pour"})
}

// Rapports DMARC (SPEC § 381) : fichiers envoyés à la main, bilan et refus.
func TestPageRapports(t *testing.T) {
	b := nouveauBanc(t)
	b.messagerie(t, httptest.NewTLSServer(http.NotFoundHandler()))
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, x, _ := b.get(c, cheminRapports)
	pageContient(t, x, []string{"Où lire les rapports", "rua=mailto:rapports@example.org"}, []string{"Passent DMARC", "Réglages de la boîte"})
	brut, err := os.ReadFile("../rapportsmail/testdata/dmarc.xml")
	if err != nil {
		t.Fatal(err)
	}
	s := regexp.MustCompile(`<begin>\d+</begin>\s*<end>\d+</end>`).ReplaceAllString(string(brut), fmt.Sprintf("<begin>%d</begin><end>%d</end>", b.h.maintenant().Unix()-90000, b.h.maintenant().Unix()-3600))
	envoyer := func(fichiers ...string) string {
		t.Helper()
		var corps bytes.Buffer
		m := multipart.NewWriter(&corps)
		_ = m.WriteField("csrf", b.csrf(c, cheminRapports))
		for i, f := range fichiers {
			w, _ := m.CreateFormFile("fichier", fmt.Sprintf("<b>r%d.xml", i))
			_, _ = io.WriteString(w, f)
		}
		_ = m.Close()
		r, _ := http.NewRequest(http.MethodPost, b.srv.URL+"/mail/reports", &corps)
		r.Header.Set("Content-Type", m.FormDataContentType())
		r.Header.Set("Origin", b.srv.URL)
		rep, err := c.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		_ = rep.Body.Close()
		_, x, _ := b.get(c, cheminRapports)
		return x
	}
	pageContient(t, envoyer("pas un rapport"), []string{"&lt;b&gt;r0.xml", "message erreur"}, []string{"<b>r0"})
	pageContient(t, envoyer(s, "rien"), []string{"1 rapport ajouté", "Passent DMARC", "example.org", "Arrêtent les faux mails", "Messages par jour", `class="logs-histo mail-histo rapports-histo"`}, nil)
	pageContient(t, envoyer(s), []string{"0 rapport ajouté"}, nil)
	for _, v := range []url.Values{
		{"hote": {"127.0.0.1"}, "port": {"993"}, "compte": {"r@example.org"}, "mdp": {"secret-essai"}},
		{"hote": {"mail.example.org"}, "port": {"0"}, "compte": {"r@example.org"}, "mdp": {"secret-essai"}},
		{"hote": {"mail.example.org"}, "port": {"993"}, "compte": {"r\r\nX"}, "mdp": {"secret-essai"}},
		{"hote": {"mail.example.org"}, "port": {"993"}, "compte": {"r@example.org"}},
	} {
		v.Set("action", "rapports")
		v.Set("cadence", "60")
		v.Set("lot", "500")
		v.Set("csrf", b.csrf(c, cheminRapports))
		b.post(c, cheminMail, v)
		_, x, _ := b.get(c, cheminRapports)
		pageContient(t, x, []string{"message erreur"}, []string{"secret-essai", "Réglages de la boîte"})
	}
	lecteur := b.connecterLecture(t)
	if code, _, _ := b.post(lecteur, "/mail/reports", url.Values{}); code != http.StatusForbidden {
		t.Error("ouvert à un compte lecture", code)
	}
}

// messagerie : le parc de serveurs, bases dans un dossier d'essai.
func (b *banc) messagerie(t *testing.T, srv *httptest.Server) *messagerie.Parc {
	t.Helper()
	d := t.TempDir()
	ouvrir := func(nom string) (*sql.DB, error) { return base.Ouvrir(filepath.Join(d, nom)) }
	s := &messagerie.Parc{Reglages: b.c.db, Cle: cleTest, Journal: b.c.journal, HTTP: srv.Client(), Effacer: func(string) error { return nil },
		Base: func(id string) (*sql.DB, error) { return ouvrir("mail-" + id + ".db") }}
	t.Cleanup(func() { _ = s.Fermer() })
	db, err := ouvrir("rapports.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	r := &rapportsmail.Suivi{DB: db, Reglages: b.c.db, Cle: cleTest, Journal: b.c.journal,
		Domaines: func(context.Context) ([]string, error) { return []string{"example.org"}, nil }}
	if err := r.Ouvrir(t.Context()); err != nil {
		t.Fatal(err)
	}
	b.c.opt.Messagerie, b.c.opt.Rapports = s, r
	return s
}

// Dates à l'envers, ou très anciennes : corrigées plutôt qu'oubliées.
func TestDatesMail(t *testing.T) {
	t0 := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	jour := func(s string) int64 {
		x, _ := time.ParseInLocation("2006-01-02", s, fuseau.Load())
		return x.Unix()
	}
	c := &Console{}
	for _, x := range []struct{ du, au, debut, periode string }{
		{"2026-12-20", "2026-12-22", "2026-12-20", "dates"}, {"2026-12-22", "2026-12-20", "2026-12-20", "dates"}, {"2020-01-01", "", "2025-12-25", "dates"}, {"2026-13-01", "", "", "24h"},
	} {
		r, _ := http.NewRequest(http.MethodGet, "/mail?du="+x.du+"&au="+x.au, nil)
		d := donneesMail{}
		f, _, _ := c.filtreMail(&req{r: r, t: t0}, &d)
		if d.F.Periode != x.periode || x.debut != "" && f.Debut != jour(x.debut) {
			t.Errorf("%s au %s : %s, %s", x.du, x.au, d.F.Periode, time.Unix(f.Debut, 0))
		}
	}
}

func TestCiblesAudit(t *testing.T) {
	l := make([]string, 100)
	for i := range l {
		l[i] = fmt.Sprintf("203.0.113.%d", i)
	}
	if x := ciblesAudit(l); !strings.HasSuffix(x, "203.0.113.99") || len(strings.Split(x, ", ")) != 100 {
		t.Error(x)
	}
	if x := ciblesAudit([]string{strings.Repeat("a", 3999), "bb"}); !strings.HasSuffix(x, "… (2)") {
		t.Error(len(x))
	}
}

// Chaque règle expliquée en français l'est aussi en anglais (SPEC § 412).
func TestReglesMailTraduites(t *testing.T) {
	var l []string
	for _, x := range reglesMail {
		l = append(l, x)
	}
	for _, x := range controlesMail {
		l = append(l, x.Nom, x.Aide)
		for _, r := range x.Reponses {
			l = append(l, r.Resultat)
		}
	}
	for _, x := range l {
		if en := i18n.T(i18n.EN, x); en == x && x != "SPF" && x != "DKIM" && x != "DMARC" && x != "ARC" && x != "Antivirus" {
			t.Errorf("pas traduit : %s", x)
		}
	}
	for _, e := range messagerie.Etats { // aucun état sans nom
		if x := etatMailDe(e); x.Nom == e {
			t.Error(e)
		}
	}
	for nom, v := range map[string]bool{"RBL_SPAMHAUS_CSS": true, "SPAMHAUS_FAIL": false, "RCVD_IN_DNSWL_HI": false, "URIBL_BLACK": true, "BAYES_SPAM": false} {
		if listeNoire(nom) != v {
			t.Error(nom)
		}
	}
	if !memeMaison("mail.example.org", "example.org") || memeMaison("faux-example.org", "example.org") {
		t.Error("domaines voisins")
	}
}

// La liste qui s'actualise seule n'est pas une activité (SPEC § 412) : une page
// oubliée ouverte se déconnecte quand même.
func TestListeMailSansProlonger(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	b.messagerie(t, httptest.NewTLSServer(http.NotFoundHandler()))
	connecte := func(chemin string, pas time.Duration, n int) bool {
		t.Helper()
		code := 0
		for range n {
			b.h.avancer(pas)
			resp, _ := b.getAvec(c, chemin, "X-Requested-With", "mirador")
			code = resp.StatusCode
		}
		return code != http.StatusUnauthorized && code != http.StatusSeeOther
	}
	// Vraie activité : la session dure. Actualisations seules : elle finit.
	if !connecte("/mail", 5*time.Minute, 40) {
		t.Fatal("session perdue malgré l'activité")
	}
	if !connecte(cheminListeMail, time.Second, 1) {
		t.Fatal("la liste ne répond pas")
	}
	if connecte(cheminListeMail, 5*time.Minute, 40) {
		t.Error("l'actualisation prolonge la session")
	}
}
