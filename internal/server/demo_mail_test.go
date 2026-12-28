// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/crowdsec"
	"mirador-stack/internal/server/crowdsec/fausselapi"
	"mirador-stack/internal/server/messagerie"
	"mirador-stack/internal/server/pangolin"
	"mirador-stack/internal/server/rapportsmail"
	"mirador-stack/internal/server/secrets"
	"mirador-stack/internal/server/stockage"
)

// mailDemo : un faux mailcow et un faux Stalwart, données inventées (SPEC § 375,
// 379 à 381).
func mailDemo(t *testing.T, s *Serveur) {
	now := time.Now().Unix()
	r := rand.New(rand.NewPCG(3, 75))
	type m = map[string]any
	var postfix, rspamd, file, quarantaine, dovecot []m
	perdu := false // lignes que mailcow n'avait plus (SPEC § 413)
	ligne := func(q int64, f string, a ...any) {
		if perdu {
			return
		}
		postfix = append(postfix, m{"time": q, "program": "postfix/" + programme(f), "priority": "info", "message": fmt.Sprintf(f, a...)})
	}
	dossiers := []string{"INBOX", "INBOX/Travail", "INBOX/Factures", "INBOX"}
	boites := []string{"alice@example.org", "bob@example.org", "contact@example.org", "factures@example.net"}
	dehors := []string{"marie@example.com", "lettre@boutique.example", "support@fournisseur.example", "no-reply@banque.example"}
	sujets := []string{"Compte rendu de la réunion de jeudi", "Votre facture de décembre", "Re: devis pour le nouveau serveur", "Confirmation de commande", "Photos des vacances"}
	pubs := []string{"Vous avez gagné un téléphone", "Votre colis est bloqué, payez 1,99 €", "Dernier rappel avant fermeture de votre compte"}
	for i := range 420 {
		perdu = i >= 365 && i < 378
		q := now - int64(7*24*3600) + int64(i)*1430 + int64(r.IntN(900))
		qid, id := fmt.Sprintf("4%05XC%03X", r.IntN(1<<20), i), fmt.Sprintf("%d.%d@example.com", q, i)
		de, vers, compte, sujet, action, score, ip := dehors[r.IntN(4)], boites[r.IntN(4)], "", sujets[r.IntN(5)], "no action", r.Float64()*4-1, fmt.Sprintf("198.51.100.%d", 10+r.IntN(30))
		sorte := r.IntN(20)
		switch {
		case sorte < 6: // envoyé
			de, vers, compte, ip = boites[min(r.IntN(8), 3)], dehors[r.IntN(4)], "x", "203.0.113.4"
			compte = de
			ligne(q, "%s: client=box[%s], sasl_method=PLAIN, sasl_username=%s", qid, ip, compte)
			if sorte < 2 { // d'une boîte à une autre
				vers = boites[(slices.Index(boites, de)+1)%4]
			}
		case sorte < 9:
			de, sujet, action, score, ip = fmt.Sprintf("promo%d@spam.example", i), pubs[r.IntN(3)], "reject", 15+r.Float64()*12, fmt.Sprintf("203.0.113.%d", 100+r.IntN(50))
		case sorte < 11:
			de, sujet, action, score = "offres@boutique.example", pubs[r.IntN(3)], "add header", 8+r.Float64()*5
		}
		if compte == "" {
			ligne(q, "%s: client=mx.example.com[%s]", qid, ip)
		}
		ecrit := de
		if action == "add header" {
			ecrit = "service@banque.example"
		}
		if i%29 == 0 && action == "reject" { // alias réservé à l'interne
			score += 9999
		}
		ligne(q, "%s: message-id=<%s>", qid, id)
		rspamd = append(rspamd, m{"unix_time": q, "score": score, "required_score": 15, "action": action, "ip": ip, "user": compte, "sender_smtp": de, "rcpt_smtp": []string{vers},
			"subject": sujet, "message-id": id, "size": 2000 + r.IntN(90000), "symbols": symbolesDemo(score, action, ip), "sender_mime": ecrit})
		if action == "reject" {
			ligne(q+1, "%s: milter-reject: END-OF-MESSAGE from mx.example.com[%s]: 5.7.1 Spam message rejected; from=<%s> to=<%s> proto=ESMTP helo=<mx>", qid, ip, de, vers)
			quarantaine = append(quarantaine, m{"id": i, "qid": qid, "subject": sujet, "virus_flag": i % 40 / 39, "score": score, "rcpt": vers, "sender": de, "action": "reject", "created": q})
			continue
		}
		ligne(q+1, "%s: from=<%s>, size=%d, nrcpt=1 (queue active)", qid, de, 2000+r.IntN(90000))
		switch {
		case sorte >= 2 && compte != "" && i > 405:
			raison := "connect to mx.example.com[198.51.100.25]:25: Connection timed out"
			ligne(q+31, "%s: to=<%s>, relay=none, delay=30, delays=0/0/30/0, dsn=4.4.1, status=deferred (%s)", qid, vers, raison)
			file = append(file, m{"queue_name": "deferred", "queue_id": qid, "arrival_time": q, "message_size": 4200, "sender": de, "recipients": []string{vers + " (" + raison + ")"}})
		case sorte >= 2 && compte != "" && i%37 == 0:
			ligne(q+2, "%s: to=<%s>, relay=mx.example.com[198.51.100.25]:25, delay=1.4, delays=0/0/1/0.4, dsn=5.1.1, status=bounced (host said: 550 5.1.1 User unknown)", qid, vers)
		case sorte >= 2 && compte != "":
			ligne(q+2, "%s: to=<%s>, relay=mx.example.com[198.51.100.25]:25, delay=%.1f, delays=0/0/1/0.4, dsn=2.0.0, status=sent (250 2.0.0 Ok)", qid, vers, []float64{0.8, 1.4, 2.1, 1.1, 6.5, 1.7}[i%6]+float64(i%5)/10)
		default:
			boite, origine := vers, ""
			if vers == "contact@example.org" {
				boite, origine = "alice@example.org", "orig_to=<contact@example.org>, "
			}
			ligne(q+2, "%s: to=<%s>, %srelay=dovecot[fd4d:6d61::11]:24, delay=0.6, delays=0.5/0/0/0.1, dsn=2.0.0, status=sent (250 2.0.0 <%s> Saved)", qid, boite, origine, boite)
			dossier := dossiers[r.IntN(4)]
			if action == "add header" {
				dossier = "Junk"
			}
			if i%9 == 4 && action != "add header" { // règles de tri (SPEC § 477)
				suite := []string{"redirect action: forwarded to <bureau@archives.example>", "discard action: Marked message to be discarded if not explicitly delivered (discard action)"}[i%2]
				dovecot = append(dovecot, m{"time": q + 2, "program": "dovecot", "priority": "info", "message": fmt.Sprintf("lmtp(%s)<%d><+Fux%d>: sieve: msgid=<%s>: %s", boite, 700+i, i, id, suite)})
				ligne(q+2, "%s: removed", qid)
				continue
			}
			dovecot = append(dovecot, m{"time": q + 2, "program": "dovecot", "priority": "info", "message": fmt.Sprintf("lmtp(%s)<%d><+Fux%d>: sieve: msgid=<%s>: fileinto action: stored mail into mailbox '%s'", boite, 700+i, i, id, dossier)})
		}
		ligne(q+2, "%s: removed", qid)
	}
	perdu = false
	for i := range 90 {
		ligne(now-86400+int64(i)*900, "NOQUEUE: reject: RCPT from unknown[203.0.113.%d]: 554 5.7.1 <x@example.org>: Recipient address rejected: Access denied; from=<a@spam.example> to=<x@example.org> proto=ESMTP helo=<x>", 160+r.IntN(6))
	}
	// Connexions : habituelles, essais ratés, puis un mot de passe trouvé.
	dov := func(q int64, f string, a ...any) {
		dovecot = append(dovecot, m{"time": q, "program": "dovecot", "priority": "info", "message": fmt.Sprintf(f, a...)})
	}
	ouvre := func(q int64, u, ip string) {
		dov(q, "imap-login: Login: user=<%s>, method=PLAIN, rip=%s, lip=172.22.1.250, mpid=%d, TLS, session=<x%d>", u, ip, q%9000, q)
	}
	for i := range int64(60) {
		ouvre(now-6*86400+i*8600, boites[i%2], fmt.Sprintf("198.51.100.%d", 5+i%2))
	}
	for i := range int64(140) {
		dov(now-3*86400+i*1700, "auth: lua(%s,203.0.113.%d): Password mismatch", boites[i%3], 200+i%9)
	}
	for i := range int64(130) { // un nom inventé, assez d'essais pour « À confirmer » (SPEC § 485)
		dov(now-20*3600+i*20, "auth: lua(admin@example.org,45.155.205.9): Password mismatch")
	}
	for i := range int64(6) {
		dov(now-5400+i*20, "auth: lua(bob@example.org,192.0.2.77,<s%d>): Password mismatch", i)
	}
	ouvre(now-5200, "bob@example.org", "192.0.2.77")
	slices.SortStableFunc(dovecot, func(a, b m) int { return int(a["time"].(int64) - b["time"].(int64)) })
	var sogo, netfilter []m
	for i := range int64(20) {
		sogo = append(sogo, m{"time": now - i*3600, "message": `[61]: 198.51.100.5 "POST /SOGo/Microsoft-Server-ActiveSync?Cmd=Sync&User=alice%40example.org&DeviceId=APPL7F2&DeviceType=iPhone HTTP/1.1" 200 12/0 0.002 - - 0 - 11`})
		netfilter = append(netfilter, m{"time": now - i*21000, "priority": "crit", "message": fmt.Sprintf("Banning 203.0.113.%d/32 for 30 minutes", 200+i%9)})
	}
	slices.SortStableFunc(postfix, func(a, b m) int { return int(a["time"].(int64) - b["time"].(int64)) })
	slices.Reverse(postfix) // la plus récente d'abord
	slices.Reverse(rspamd)
	slices.Reverse(dovecot)
	conteneurs := m{}
	for _, n := range []string{"postfix", "dovecot", "rspamd", "clamd", "nginx", "php-fpm", "mysql", "redis", "sogo", "unbound", "netfilter", "acme"} {
		conteneurs[n+"-mailcow"] = m{"container": n + "-mailcow", "state": "running", "started_at": time.Now().Add(-9 * 24 * time.Hour).Format(time.RFC3339), "image": "ghcr.io/mailcow/" + n + ":2026.11"}
	}
	reponses := map[string]any{
		"status/version": m{"version": "2026-11"}, "logs/sogo": sogo, "logs/netfilter": netfilter,
		"alias/all":        []m{{"address": "contact@example.org", "goto": "alice@example.org", "active": 1}, {"address": "compta@example.org", "goto": "bob@example.org,alice@example.org", "active": 1}, {"address": "ancien@example.org", "goto": "bob@example.org", "active": 0}, {"address": "atelier@example.org", "goto": "bob@example.org", "active": 1}, {"address": "comptable@example.org", "goto": "alice@example.org,cabinet@comptable.example", "active": 1}},
		"alias-domain/all": []m{{"alias_domain": "example.com", "target_domain": "example.org", "active": 1}}, "rl-domain/all": m{}, "rl-mbox/all": []m{{"mailbox": "contact@example.org", "value": "50", "frame": "h"}},
		"mailq/all": file, "quarantine/all": quarantaine, "status/containers": conteneurs,
		"status/vmail": m{"used": "65G", "total": "105G", "used_percent": "62%"},
		"fail2ban":     m{"perm_bans": []m{{"network": "203.0.113.128/28"}}, "active_bans": []m{{"network": "203.0.113.161/32", "banned_until": "00h 27m 08s"}}},
		"mailbox/all": []m{{"username": "alice@example.org", "active": 1, "quota": 5 << 30, "quota_used": 4900 << 20, "messages": 18240, "last_imap_login": now - 300, "attributes": m{"imap_access": "0", "pop3_access": "0", "smtp_access": "0", "sieve_access": "0", "tls_enforce_in": "1", "tls_enforce_out": "1"}},
			{"username": "bob@example.org", "active": 1, "quota": 5 << 30, "quota_used": 1200 << 20, "messages": 3120, "last_imap_login": now - 8000, "attributes": m{"imap_access": "1", "pop3_access": "0", "smtp_access": "1", "sieve_access": "1", "tls_enforce_in": "0", "tls_enforce_out": "1"}},
			{"username": "contact@example.org", "active": 1, "quota": 0, "quota_used": 310 << 20, "messages": 940, "last_imap_login": 0},
			{"username": "lea@example.org", "active": 1, "quota": 5 << 30, "quota_used": 800 << 20, "messages": 2110, "last_imap_login": now - 90000},
			{"username": "ancien-projet@example.org", "active": 1, "quota": 1 << 30, "quota_used": 40 << 20, "messages": 212, "last_imap_login": now - 200*86400}},
		"domain/all":       []m{{"domain_name": "example.org", "active": 1}, {"domain_name": "example.net", "active": 1}},
		"dkim/example.org": m{"pubkey": "MIIB", "dkim_selector": "dkim"}, "dkim/example.net": m{"pubkey": "MIIC", "dkim_selector": "dkim"},
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		chemin := strings.TrimPrefix(r.URL.Path, "/api/v1/get/")
		if r.Method == http.MethodPost { // actions : tout est accepté, rien ne change
			_, _ = w.Write([]byte(`[{"type":"success","log":[],"msg":["object_modified","x"]}]`))
			return
		}
		if strings.HasPrefix(chemin, "logs/") {
			chemin = chemin[:strings.LastIndexByte(chemin, '/')]
		}
		var v any
		switch chemin {
		case "logs/postfix":
			v = postfix
		case "logs/dovecot":
			v = dovecot
		case "logs/rspamd-history":
			v = rspamd
		default:
			v = reponses[chemin]
		}
		_ = json.NewEncoder(w).Encode(v)
	}))
	t.Cleanup(srv.Close)
	stw := httptest.NewTLSServer(stalwartDemo(t))
	t.Cleanup(stw.Close)
	s.mail.HTTP = srv.Client() // même certificat d'essai pour les deux
	s.mail.Publiee = func(context.Context, string) (string, error) { return "2026-12a", nil }
	chiffrer := func(usage, cle string) string {
		x, err := secrets.Chiffrer(s.mail.Cle, usage, cle)
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	b, _ := json.Marshal([]messagerie.Reglage{
		{ID: "1", Genre: messagerie.Mailcow, Nom: "mail.example.org", Adresse: srv.URL, Cle: chiffrer(messagerie.UsageCle("1"), "demo"), CleAction: chiffrer(messagerie.UsageAction("1"), "demo-w"), Jours: 30},
		{ID: "2", Genre: messagerie.Stalwart, Nom: "Stalwart", Adresse: stw.URL, Cle: chiffrer(messagerie.UsageCle("2"), "demo"), Secret: chiffrer(messagerie.UsageSecret("2"), "demo-s"), Jours: 7}})
	if _, err := s.db.Exec(`INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, ?, ?, 'demo')`, messagerie.CleReglage, string(b), now); err != nil {
		t.Fatal(err)
	}
	ici := time.Now()
	if err := s.mail.Tour(t.Context(), ici, true); err != nil {
		t.Fatal(err)
	}
	// Un transfert apparu avant-hier (SPEC § 479) : la démonstration n'a pas de semaine d'apprentissage.
	if _, err := s.mail.Un("1").DB.Exec(`UPDATE transferts SET nouveau = 1, premier = ?, n = 2 WHERE compte = 'bob@example.org'`, now-20*3600); err != nil {
		t.Fatal(err)
	}
	// Utilisateurs connus depuis plus d'une semaine, et l'un d'eux qui se trompe (SPEC § 484).
	if _, err := s.mail.Un("1").DB.Exec(`DELETE FROM origines WHERE ip LIKE '203.0.113.%';
		UPDATE origines SET premier = premier - 9 * 86400;
		UPDATE lecture SET valeur = valeur - 9 * 86400 WHERE cle = 'debut';
		INSERT INTO origines(compte, ip, service, premier, dernier, n) VALUES ('bob@example.org', '185.220.4.30', 'imap', ?1, ?1, 1),
			('bob@example.org', '45.143.203.30', 'imap', ?1, ?1, 1); -- même réseau qu'une adresse publiée
		INSERT INTO echecs(t, compte, ip, service) VALUES (?1, 'alice@example.org', '198.51.100.22', 'imap'), (?1 + 5, 'alice@example.org', '198.51.100.22', 'imap')`, now-7200); err != nil {
		t.Fatal(err)
	}
	// Une adresse qui insiste partout (SPEC § 487).
	for i := range 64 {
		if _, err := s.mail.Un("1").DB.Exec(`INSERT INTO echecs(t, compte, ip, service) VALUES (?, ?, '198.51.100.77', 'smtp')`, now-int64(3000+i*130), []string{"contact@example.org", "alice@example.org", "admin"}[i%3]); err != nil {
			t.Fatal(err)
		}
	}
	// Ce que mirador aurait relevé (SPEC § 482).
	passe := []stockage.Serie{}
	serie := func(nom, cle, valeur string, f func(h int) float64) {
		x := stockage.Serie{Labels: []stockage.Label{{Nom: "__name__", Valeur: nom}}}
		if cle != "" {
			x.Labels = append(x.Labels, stockage.Label{Nom: cle, Valeur: valeur})
		}
		x.Labels = append(x.Labels, stockage.Label{Nom: "instance", Valeur: InstanceServeur}, stockage.Label{Nom: "job", Valeur: "mirador"}, stockage.Label{Nom: "serveur", Valeur: "mail.example.org"})
		for h := 8 * 24 * 6; h > 0; h-- { // toutes les dix minutes
			x.Points = append(x.Points, stockage.Point{T: ici.Add(-time.Duration(h) * 10 * time.Minute).UnixMilli(), V: f(h)})
		}
		passe = append(passe, x)
	}
	serie("mirador_mail_file_differes", "", "", func(h int) float64 { return float64(max(0, 9-(h%170))) })
	serie("mirador_mail_boite_ratio", "boite", "alice@example.org", func(h int) float64 { return 0.957 - float64(h)/12000 })
	serie("mirador_mail_boite_ratio", "boite", "bob@example.org", func(h int) float64 { return 0.234 - float64(h/144)/200 })
	if s.met != nil { // nil : un test sans métriques
		if err := s.met.Ecrire(t.Context(), passe); err != nil {
			t.Fatal(err)
		}
	}
	corps := evenementsDemo(t, ici)
	if err := s.mail.Un("2").Recevoir(t.Context(), ici, "demo-s", messagerie.Signer("demo-s", corps), corps); err != nil {
		t.Fatal(err)
	}
	if _, err := s.mail.Un("2").DB.Exec(`DELETE FROM origines WHERE ip LIKE '203.0.113.%'`); err != nil {
		t.Fatal(err)
	}
	_, _ = s.db.Exec(`INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES ('dns_public.domaines', '["example.com"]', ?1, 'demo'), ('dns_public.resultats', ?2, ?1, 'mirador')`, now,
		fmt.Sprintf(`{"edition":8,"le":%[1]d,"serveurs":{"mail.example.org":{"adresses":{"203.0.113.7":{"etat":"ok","texte":"le bon nom","detail":"mail.example.org"},"2001:db8::7":{"etat":"erreur","texte":"aucun nom : des mails seront refusés"}},
			"ports":{"25":{"texte":"pas de réponse depuis mirador"},"465":{"etat":"ok","texte":"valable","debut":%[2]d,"fin":%[3]d},"587":{"etat":"ok","texte":"valable","debut":%[2]d,"fin":%[3]d},"993":{"etat":"ok","texte":"valable","debut":%[2]d,"fin":%[4]d}}}},"envoi":{"203.0.113.8":{"etat":"ok","texte":"valable","detail":"relais.example.org"}},"adresses":{"203.0.113.7":{"listes":[{"nom":"Spamhaus","sens":"envoi de spam"},{"nom":"PSBL"}]},"203.0.113.8":{}},"muettes":["SpamCop"],"domaines":{
		"example.org":{"recoit":true,"hotes":{"example.org":{"adresses":["198.51.100.40"],"vu":%[1]d},"www.example.org":{"adresses":["198.51.100.40"],"vu":%[1]d},"cloud.example.org":{"adresses":["2001:db8::7","203.0.113.7"],"alias":"vps.example.net","vu":%[1]d},"nas.example.org":{"interne":true,"vu":%[1]d},"blog.example.org":{"alias":"mon-blog.pages.example","perdu":true,"vu":%[1]d}},"releve":{"MX":"mail.example.org","NS":"ns1.autre-hebergeur.example, ns2.autre-hebergeur.example"},"spf":{"etat":"ok","texte":"en place","detail":"v=spf1 mx -all"},"dkim":{"etat":"ok","texte":"clé publiée, la même que sur le serveur"},"autoconfig":{"etat":"ok","texte":"mène à votre serveur","detail":"203.0.113.7"},"autodiscover":{"etat":"ok","texte":"écrit dans le DNS (SRV)","detail":"mail.example.org"},"dmarc":{"etat":"attention","texte":"surveille seulement (« p=none ») : passer à « quarantine » puis « reject »","detail":"v=DMARC1; p=none; rua=mailto:postmaster@example.org"},"mta_sts":{"etat":"ok","texte":"en place"},"tls_rpt":{"texte":"absent (facultatif)"},"dane":{"texte":"absent"},"dnssec":{"etat":"ok","texte":"signé"},"caa":{"etat":"ok","texte":"autorités limitées","detail":"letsencrypt.org","vu":%[1]d},"changements":[{"le":%[1]d,"quoi":"NS","avant":"ns1.example.net, ns2.example.net","apres":"ns1.autre-hebergeur.example, ns2.autre-hebergeur.example"},{"le":%[1]d,"quoi":"SPF","avant":"v=spf1 mx ~all","apres":"v=spf1 mx -all"},{"le":%[1]d,"quoi":"Adresse","avant":"203.0.113.7","apres":"198.51.100.40","hotes":["example.org","www.example.org"]}]},
		"example.net":{"recoit":true,"autoconfig":{"texte":"absent (facultatif)"},"autodiscover":{"texte":"absent (facultatif)"},"releve":{"NS":"ns1.example.net, ns2.example.net"},"spf":{"etat":"attention","texte":"incomplet : finir par « ~all » ou « -all »","detail":"v=spf1 mx"},"dkim":{"etat":"erreur","texte":"la clé du DNS n'est pas celle du serveur de messagerie : signatures refusées"},"dmarc":{"etat":"attention","texte":"absent : les faux mails en votre nom ne sont pas refusés"},"caa":{"texte":"absent : toutes les autorités peuvent","vu":%[1]d}},
		"example.com":{"recoit":true,"tls_rpt":{"texte":"absent (facultatif)"},"releve":{"NS":"a.dns.example, b.dns.example"},"spf":{"etat":"ok","texte":"en place"},"dkim":{"texte":"aucune clé aux noms courants : à vérifier chez votre hébergeur de mails"},"dmarc":{"etat":"ok","texte":"les faux mails sont refusés","detail":"v=DMARC1; p=reject"},"caa":{"texte":"absent : toutes les autorités peuvent","vu":%[1]d}}}}`, now-3600, now-85*86400, now+72*86400, now+5*86400))
	// Certificats publics et images Docker (SPEC § 395 et 400), déjà lus : la
	// démonstration n'appelle personne dehors.
	if s.certificats != nil {
		s.certificats.URL = "http://127.0.0.1:1"
		s.images.Client = &http.Client{Transport: sansReseau{}}
	}
	_, _ = s.db.Exec(`INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES ('interface', '{"certificats":true,"images_docker":true}', ?, 'admin')
		ON CONFLICT(cle) DO UPDATE SET valeur = json_set(valeur, '$.certificats', json('true'), '$.images_docker', json('true'))`, now)
	_, _ = s.db.Exec(`INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES ('transparence.resultats', ?2, ?1, 'mirador'), ('images.resultats', ?3, ?1, 'mirador')`, now,
		fmt.Sprintf(`{"example.org":{"le":%[1]d,"essai":%[1]d,"appris":1,"autorites":["Let's Encrypt","Google Trust Services"],"nouveaux":[{"id":"2","vu":%[1]d,"fin":%[2]d,"autorite":"Google Trust Services","noms":["example.org","*.example.org"],"raison":"autorité jamais vue pour ce domaine"},
			{"id":"3","vu":%[1]d,"fin":%[2]d,"autorite":"Let's Encrypt","noms":["photos.example.org"],"raison":"nom jamais vu"}]},"example.net":{"le":%[1]d,"essai":%[1]d,"appris":1,"autorites":["Let's Encrypt"]},"example.com":{"le":%[1]d,"essai":%[1]d,"appris":1}}`, now-7200, now+80*86400),
		fmt.Sprintf(`{"traefik:v3.1":{"le":%[1]d,"essai":%[1]d,"connues":["sha256:neuf"],"archs":["*"]},"redis:7.2-alpine":{"le":%[1]d,"essai":%[1]d,"connues":["sha256:neuf"],"archs":["*"]}}`, now-3600))
	for i, x := range []string{"example.org", "example.net", "example.com"} {
		registre := []string{`{"bureau":"Autre Bureau","etats":["pending transfer"],"cree":1262304000,"changements":[{"le":%[1]d,"quoi":"bureau d'enregistrement changé","avant":"Bureau Un SAS","apres":"Autre Bureau"},{"le":%[1]d,"quoi":"verrou de transfert retiré"}]}`,
			`{"bureau":"Bureau Un SAS","etats":["client transfer prohibited"],"cree":1420070400}`, `{"bureau":"Bureau Un SAS","etats":["active"],"cree":1577836800}`}[i]
		_, _ = s.db.Exec(`INSERT OR REPLACE INTO domaines(nom, sous, expire, verifie_le, erreur, registre) VALUES (?, 'www, cloud', ?, ?, '', ?)`, x, now+int64(20+150*i)*86400, now-3600, strings.ReplaceAll(registre, "%[1]d", strconv.FormatInt(now-3600, 10)))
	}
	_, _ = s.db.Exec(`INSERT INTO domaines_notes(nom, prix, renouvellement, responsable, note, par, le) VALUES ('example.org', 1250, 'auto', 'Léa', 'Facture au nom de l''association.', 'admin', ?1), ('example.net', 1499, 'manuel', '', '', 'admin', ?1)`, now)
	_, _ = s.db.Exec(`UPDATE domaines SET expire = 0, erreur = 'date d''expiration non publiée par le registre' WHERE nom = 'example.com'`)
	rapportsDemo(t, s, ici)
	// Boîte des rapports (SPEC § 473), lue il y a une minute.
	_, _ = s.db.Exec(`INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, '{"hote":"mail.example.org","port":993,"compte":"rapports@example.org","dossier":"INBOX","cadence":1440,"sans_demarrage":true}', ?, 'admin')`, rapportsmail.CleReglage, now)
	_, _ = s.rapports.DB.Exec(`INSERT OR REPLACE INTO lecture(cle, valeur) VALUES ('releve', ?)`, now-60)
	if s.pangolin != nil {
		tunnelsDemo(t, s, now)
	}
	if s.crowdsec != nil {
		crowdsecDemo(t, s, now)
	}
}

// tunnelsDemo : deux serveurs Pangolin inventés (SPEC § 411), un tunnel coupé.
func tunnelsDemo(t *testing.T, s *Serveur, now int64) {
	listes := map[string]string{
		"maison": `{"siteId":1,"name":"Bureau","type":"newt","online":true,"newtVersion":"1.9.0","megabytesIn":48210,"megabytesOut":7312,"exitNodeName":"vps-paris","resourceCount":9},
			{"siteId":2,"name":"Atelier","type":"newt","online":false,"newtVersion":"1.8.1","megabytesIn":911,"megabytesOut":120,"exitNodeName":"vps-paris","resourceCount":2},
			{"siteId":3,"name":"Vacances","type":"newt","online":false,"resourceCount":0},{"siteId":4,"name":"Sur le serveur","type":"local","resourceCount":3}`,
		"association": `{"siteId":1,"name":"Local associatif","type":"wireguard","online":true,"megabytesIn":230,"megabytesOut":41,"exitNodeName":"vps-lyon","resourceCount":1}`,
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		org, _, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/v1/org/"), "/")
		_, _ = fmt.Fprintf(w, `{"data":{"sites":[%s],"pagination":{"total":4}}}`, listes[org])
	}))
	t.Cleanup(srv.Close)
	s.pangolin.HTTP = srv.Client()
	var l []pangolin.Reglage
	for i, x := range [][2]string{{"VPS Paris", "maison"}, {"VPS Lyon", "association"}} {
		id := strconv.Itoa(i + 1)
		cle, err := secrets.Chiffrer(s.pangolin.Cle, pangolin.UsageCle(id), "demo")
		if err != nil {
			t.Fatal(err)
		}
		l = append(l, pangolin.Reglage{ID: id, Nom: x[0], Adresse: srv.URL, Org: x[1], Cle: cle})
	}
	b, _ := json.Marshal(l)
	if _, err := s.db.Exec(`INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, ?, ?, 'demo')`, pangolin.CleReglage, string(b), now); err != nil {
		t.Fatal(err)
	}
	if err := s.pangolin.Tour(t.Context(), time.Unix(now, 0)); err != nil {
		t.Fatal(err)
	}
}

// crowdsecDemo : un CrowdSec inventé (SPEC § 504), 90 jours d'alertes.
func crowdsecDemo(t *testing.T, s *Serveur, now int64) {
	faux := &fausselapi.Serveur{Blanches: map[string]string{"198.51.100.0/28": "Adresses du bureau", "2001:db8:ffff::/48": "VPN"}}
	srv := httptest.NewTLSServer(faux)
	t.Cleanup(srv.Close)
	s.crowdsec.HTTP = srv.Client()
	ici := time.Unix(now, 0)
	scenarios := []string{"crowdsecurity/http-probing", "crowdsecurity/ssh-bf", "crowdsecurity/http-crawl-non_statics", "crowdsecurity/ssh-slow-bf", "crowdsecurity/http-sensitive-files", "crowdsecurity/http-cve-2021-41773", "crowdsecurity/postfix-spam"}
	pays := []string{"NL", "US", "CN", "DE", "RU", "BR", "FR", "SG"}
	reseaux := []string{"HEBERGEUR-EXEMPLE", "Nuage Exemple SARL", "Exemple Telecom", "DATACENTER EXEMPLE BV"}
	machines := []string{"traefik", "vps-paris", "mail"}
	for i := range 900 {
		a := fausselapi.Alerte{T: ici.Add(-time.Duration(i*i) * 9 * time.Second), Scenario: scenarios[(i*i+i/7)%len(scenarios)], Machine: machines[i%3], Valeur: fmt.Sprintf("203.0.113.%d", 1+(i*i)%97), Pays: pays[(i*i)%97%len(pays)], AS: reseaux[(i*i)%97%len(reseaux)], N: 5 + i%40, Simulee: i%50 == 49}
		if i%31 == 30 {
			a.Valeur = fmt.Sprintf("2001:db8:%x::%x", i, i%9)
		}
		if strings.Contains(a.Scenario, "ssh") {
			a.Evenements = []map[string]string{{"log_type": "ssh_failed-auth", "service": "ssh", "target_user": "root"}, {"log_type": "ssh_failed-auth", "service": "ssh", "target_user": "admin"}}
		} else if strings.Contains(a.Scenario, "postfix") {
			a.Evenements = []map[string]string{{"log_type": "postfix", "service": "smtp", "message": "554 5.7.1 Relay access denied"}}
		} else {
			site := []string{"www.example.org", "nuage.example.org", "photos.example.org"}[i*i%11%3]
			a.Evenements = []map[string]string{{"http_path": "/.env", "http_status": "404", "http_verb": "GET", "http_user_agent": "Mozilla/5.0 (compatible; exemple)", "target_fqdn": site}, {"http_path": "/wp-login.php?redirect_to=https%3A%2F%2Fwww.example.org%2Fwp-admin%2F", "http_status": "404", "http_verb": "GET", "target_fqdn": site}}
		}
		if i%3 > 0 && !a.Simulee {
			a.Decisions = []fausselapi.Decision{{Origine: "crowdsec", Scenario: a.Scenario, Fin: a.T.Add(4 * time.Hour)}}
		}
		faux.Ajouter(a)
	}
	for i := range 14 { // une machine qui ne dit plus rien, un scénario nouveau, une adresse jamais bannie
		faux.Ajouter(fausselapi.Alerte{T: ici.Add(-9*24*time.Hour - time.Duration(i)*5*time.Hour), Scenario: "crowdsecurity/ssh-bf", Machine: "vps-lyon", Valeur: "203.0.113.200", Pays: "VN", AS: "Exemple Telecom", N: 6})
		faux.Ajouter(fausselapi.Alerte{T: ici.Add(-time.Duration(i) * 97 * time.Minute), Scenario: "crowdsecurity/http-wordpress-scan", Machine: "traefik", Valeur: "192.0.2.41", Pays: "IN", AS: "Nuage Exemple SARL", N: 9 + i,
			Evenements: []map[string]string{{"http_path": "/xmlrpc.php", "http_status": "404", "http_verb": "POST", "target_fqdn": "www.example.org"}}})
	}
	for i := range 9 { // déjà connue de la page Attaques
		faux.Ajouter(fausselapi.Alerte{T: ici.Add(-time.Duration(i+1) * time.Hour), Scenario: "crowdsecurity/postfix-spam", Machine: "mail", Valeur: "45.155.205.9", Pays: "RU", AS: "HEBERGEUR-EXEMPLE", N: 12,
			Decisions: []fausselapi.Decision{{Origine: "crowdsec", Scenario: "crowdsecurity/postfix-spam", Fin: ici.Add(20 * time.Hour)}}})
	}
	faux.Ajouter(fausselapi.Alerte{T: ici.Add(-26 * time.Hour), Scenario: "manual 'ban' from 'localhost'", Machine: "traefik", Valeur: "198.51.100.128/25", Portee: "Range", N: 1,
		Decisions: []fausselapi.Decision{{Origine: "cscli", Scenario: "mirador : insiste depuis des mois", Fin: ici.Add(29 * 24 * time.Hour)}}})
	mdp, err := crowdsec.Chiffrer(s.crowdsec.Cle, fausselapi.MotDePasse)
	if err != nil {
		t.Fatal(err)
	}
	// Un deuxième, à la maison, et les mesures du premier.
	maison := &fausselapi.Serveur{}
	srv2 := httptest.NewTLSServer(maison)
	t.Cleanup(srv2.Close)
	for i := range 40 {
		a := fausselapi.Alerte{T: ici.Add(-time.Duration(i*i) * 7 * time.Minute), Scenario: scenarios[i%4], Machine: "nas", Valeur: fmt.Sprintf("198.51.100.%d", 30+i%23), Pays: pays[i%5], AS: reseaux[i%3], N: 4 + i}
		if i%2 == 0 {
			a.Decisions = []fausselapi.Decision{{Fin: a.T.Add(24 * time.Hour), Genre: []string{"ban", "captcha"}[i/2%2]}}
		}
		maison.Ajouter(a)
	}
	mesures := func(k int) string {
		var b strings.Builder
		for _, x := range []struct {
			source, genre     string
			lues, ok, versees int
		}{{"/var/log/traefik/access.log", "traefik", 48210, 48180, 9120}, {"/var/log/auth.log", "syslog", 1830, 1204, 640}, {"mailcowdockerized-postfix-mailcow-1", "docker", 7421, 6890, 410}, {"/var/log/nginx/vieux-site.log", "nginx", 912, 0, 0}} {
			for _, y := range []struct {
				nom string
				n   int
			}{{"cs_parser_hits_total", x.lues}, {"cs_parser_hits_ok_total", x.ok}, {"cs_parser_hits_ko_total", x.lues - x.ok}} {
				fmt.Fprintf(&b, "%s{source=%q,type=%q} %d\n", y.nom, x.source, x.genre, y.n*k)
			}
			fmt.Fprintf(&b, "cs_bucket_poured_total{name=\"crowdsecurity/ssh-bf\",source=%q,type=%q} %d\n", x.source, x.genre, x.versees*k)
		}
		b.WriteString("cs_parser_hits_total{source=\"/var/log/ancien.log\",type=\"syslog\"} 310\n")
		for i, x := range scenarios {
			fmt.Fprintf(&b, "cs_bucket_overflowed_total{name=%q} %d\ncs_bucket_poured_total{name=%q} %d\ncs_buckets{name=%q} %d\ncs_bucket_underflowed_total{name=%q} %d\n", x, (9-i)*k, x, (900-i*97)*k, x, i%3, x, (200-i*20)*k)
		}
		for i, x := range []string{"crowdsecurity/traefik-logs", "crowdsecurity/sshd-logs", "crowdsecurity/postfix-logs", "crowdsecurity/geoip-enrich"} {
			fmt.Fprintf(&b, "cs_node_hits_total{name=%q} %d\ncs_node_hits_ok_total{name=%q} %d\ncs_node_hits_ko_total{name=%q} %d\n", x, (40000>>(2*i))*k, x, (38000>>(2*i))*k, x, (2000>>(2*i))*k)
		}
		for i, x := range []string{"traefik-bouncer", "cs-firewall-bouncer-vps-paris", "cs-firewall-bouncer-mail"} {
			fmt.Fprintf(&b, "cs_lapi_bouncer_requests_total{bouncer=%q,method=\"GET\",route=\"/v1/decisions/stream\"} %d\n", x, (360-i*90)*k)
		}
		for i, x := range []string{"traefik", "vps-paris", "mail", "vps-lyon"} {
			fmt.Fprintf(&b, "cs_lapi_machine_requests_total{machine=%q} %d\ncs_machines_last_heartbeat_timestamp{machine=%q} %d\n", x, 60*k, x, now-int64(20+i*i*i*9000))
		}
		fmt.Fprintf(&b, "cs_appsec_reqs_total{appsec_engine=\"appsec\",source=\"127.0.0.1:7422\"} %d\ncs_appsec_block_total{appsec_engine=\"appsec\",source=\"127.0.0.1:7422\"} %d\n", 5210*k, 37*k)
		fmt.Fprintf(&b, "cs_appsec_rule_hits{rule_name=\"crowdsecurity/vpatch-env-access\"} %d\n", 21*k)
		fmt.Fprintf(&b, "cs_active_decisions{action=\"ban\",origin=\"CAPI\",reason=\"ssh:bruteforce\"} 15212\ncs_active_decisions{action=\"ban\",origin=\"crowdsec\",reason=\"crowdsecurity/ssh-bf\"} 14\ncs_capi_last_pull_timestamp %d\n", now-3100)
		return b.String()
	}
	faux.Mesures = mesures(3)
	b, _ := json.Marshal(crowdsec.Config{Dernier: 2, Serveurs: []crowdsec.Reglage{
		{ID: 1, Nom: "bureau", Adresse: srv.URL, Compte: fausselapi.Compte, MotDePasse: mdp, Mesures: []string{srv.URL + "/metrics"}},
		{ID: 2, Nom: "maison", Adresse: srv2.URL, Compte: fausselapi.Compte, MotDePasse: mdp}}})
	if _, err := s.db.Exec(`INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, ?, ?, 'demo')`, crowdsec.CleReglage, string(b), now); err != nil {
		t.Fatal(err)
	}
	for i := range 32 { // l'historique remonte trois jours par lecture
		quand := ici
		if i == 0 { // un relevé d'il y a une heure
			quand = ici.Add(-time.Hour)
		}
		if i == 1 {
			faux.Mu.Lock()
			faux.Mesures = mesures(4)
			faux.Mu.Unlock()
		}
		if err := s.crowdsec.Tour(t.Context(), quand); err != nil {
			t.Fatal(err)
		}
	}
}

// stalwartDemo répond avec les objets d'un vrai Stalwart 1.3.2 d'essai.
func stalwartDemo(t *testing.T) http.Handler {
	b, err := os.ReadFile("messagerie/testdata/stalwart_objets.json")
	if err != nil {
		t.Fatal(err)
	}
	var objets map[string]json.RawMessage
	if err := json.Unmarshal(b, &objets); err != nil {
		t.Fatal(err)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/account" {
			_ = json.NewEncoder(w).Encode(map[string]any{"permissions": append(slices.Clone(messagerie.DroitsLecture), messagerie.DroitsAction...), "edition": "community"})
			return
		}
		var q struct {
			Appels [][]json.RawMessage `json:"methodCalls"`
		}
		_ = json.NewDecoder(r.Body).Decode(&q)
		var out [][]any
		for _, a := range q.Appels {
			nom := strings.Trim(string(a[0]), `"`)
			genre, verbe, _ := strings.Cut(strings.TrimPrefix(nom, "x:"), "/")
			var v any = map[string]any{"ids": []string{"x"}}
			if verbe == "get" {
				v = objets[genre]
			}
			out = append(out, []any{nom, v, a[2]})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"methodResponses": out})
	})
}

// evenementsDemo : ceux du Stalwart d'essai, ramenés à il y a une heure.
func evenementsDemo(t *testing.T, ici time.Time) []byte {
	b, err := os.ReadFile("messagerie/testdata/stalwart_evenements.json")
	if err != nil {
		t.Fatal(err)
	}
	var e struct {
		Events []map[string]any `json:"events"`
	}
	if err := json.Unmarshal(b, &e); err != nil {
		t.Fatal(err)
	}
	recul := time.Duration(0)
	for i, x := range e.Events {
		le, err := time.Parse(time.RFC3339, x["createdAt"].(string))
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			recul = ici.Add(-40 * time.Minute).Sub(le) // dans la dernière heure, même sur une machine lente
		}
		x["createdAt"] = le.Add(recul).UTC().Format(time.RFC3339)
	}
	b, _ = json.Marshal(e)
	return b
}

// rapportsDemo : trente jours de rapports DMARC et TLS (SPEC § 381).
func rapportsDemo(t *testing.T, s *Serveur, ici time.Time) {
	var l []*rapportsmail.Rapport
	for j := range 30 {
		debut := ici.Add(-time.Duration(j+1) * 24 * time.Hour).Unix()
		for i, org := range []string{"google.com", "Enterprise Outlook", "Yahoo"} {
			for k, dom := range []string{"example.org", "example.net"} {
				r := &rapportsmail.Rapport{Genre: rapportsmail.DMARC, Organisme: org, Numero: fmt.Sprintf("%d-%d-%d", j, i, k), Domaine: dom, Debut: debut, Fin: debut + 86399, Politique: []string{"none", "quarantine"}[k],
					Sources: []rapportsmail.Source{{IP: "203.0.113.4", N: 12 + j%5, DKIM: true, SPF: true, Signe: dom, Sort: "none"}}}
				if j%4 == 0 {
					r.Sources = append(r.Sources, rapportsmail.Source{IP: fmt.Sprintf("198.51.100.%d", 60+j), N: 3, Sort: []string{"none", "quarantine"}[k]})
				}
				if j%3 == 0 && k == 0 {
					r.Sources = append(r.Sources, rapportsmail.Source{IP: "192.0.2.25", N: 5, SPF: true, Sort: "none"})
				}
				l = append(l, r)
			}
		}
		l = append(l, &rapportsmail.Rapport{Genre: rapportsmail.TLS, Organisme: "Google Inc.", Numero: fmt.Sprintf("t%d", j), Domaine: "example.org", Debut: debut, Fin: debut + 86399,
			Liaisons: []rapportsmail.Liaison{{MX: "mail.example.org", Reussies: 40, Ratees: j / 28, Echecs: []rapportsmail.EchecTLS{{Raison: "certificate-expired", N: j / 28}}}}})
	}
	if _, _, err := s.rapports.Garder(t.Context(), ici, l); err != nil {
		t.Fatal(err)
	}
}

// programme de Postfix qui écrit cette ligne.
func programme(f string) string {
	switch {
	case strings.Contains(f, "message-id="), strings.Contains(f, "milter-reject"):
		return "cleanup"
	case strings.Contains(f, "from=<%s>, size"), strings.Contains(f, "removed"):
		return "qmgr"
	case strings.Contains(f, "relay=dovecot"):
		return "lmtp"
	case strings.Contains(f, "to=<"):
		return "smtp"
	}
	return "smtpd"
}

type sansReseau struct{}

func (sansReseau) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("démonstration : pas de réseau")
}

// symbolesDemo : les règles d'une analyse, comme mailcow les rend.
func symbolesDemo(score float64, action, ip string) map[string]any {
	type m = map[string]any
	l := m{"ARC_NA": m{"score": 0, "description": "ARC signature absent"}, "TO_DN_NONE": m{"score": 0, "description": "None of the recipients have display names"},
		"RCPT_COUNT_ONE": m{"score": 0, "description": "One recipient", "options": []string{"1"}}, "MIME_TRACE": m{"score": 0, "options": []string{"0:+", "1:+", "2:~"}},
		"ASN": m{"score": 0, "options": []string{"asn:64496, ipnet:" + ip + "/24, country:DE"}}, "RCVD_TLS_LAST": m{"score": 0, "description": "Last hop used encrypted transports"},
		"MIME_GOOD": m{"score": -.1, "description": "Known content-type", "options": []string{"multipart/alternative", "text/plain"}}}
	if action == "no action" {
		l["R_SPF_ALLOW"] = m{"score": -.2, "description": "SPF verification allows sending", "options": []string{"+a:mx.example.com"}}
		l["R_DKIM_ALLOW"] = m{"score": -.2, "description": "DKIM verification succeed", "options": []string{"example.com:s=2026"}}
		l["DMARC_POLICY_ALLOW"] = m{"score": -.5, "description": "DMARC permit policy", "options": []string{"example.com", "reject"}}
		l["BAYES_HAM"] = m{"score": score + .8, "description": "Message probably ham, probability:", "options": []string{"99.98%"}}
		return l
	}
	l["R_SPF_SOFTFAIL"] = m{"score": .5, "description": "SPF verification soft-failed", "options": []string{"~all"}}
	l["R_DKIM_NA"] = m{"score": 0, "description": "Missing DKIM signature"}
	l["DMARC_POLICY_QUARANTINE"] = m{"score": 1.5, "description": "DMARC quarantine policy", "options": []string{"banque.example : SPF not aligned (relaxed), No valid DKIM", "quarantine"}}
	l["RBL_SPAMHAUS_CSS"] = m{"score": 2, "description": "From address is listed in Spamhaus CSS", "options": []string{ip + ":from"}}
	l["RDNS_NONE"] = m{"score": 2, "description": "Cannot resolve reverse DNS for sender's IP"}
	if score > 9000 {
		l["MAILCOW_INTERNAL_ALIAS"] = m{"score": 9999}
		score -= 9999
	}
	l["BAYES_SPAM"] = m{"score": score - 5.9, "description": "Message probably spam, probability:", "options": []string{"100.00%"}}
	return l
}
