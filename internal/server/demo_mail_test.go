// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/mailcow"
	"mirador-stack/internal/server/secrets"
)

// mailDemo : un faux serveur mailcow, données inventées (SPEC § 375).
func mailDemo(t *testing.T, s *Serveur) {
	now := time.Now().Unix()
	r := rand.New(rand.NewPCG(3, 75))
	type m = map[string]any
	var postfix, rspamd, file, quarantaine, dovecot []m
	ligne := func(q int64, f string, a ...any) {
		postfix = append(postfix, m{"time": q, "program": "postfix/" + programme(f), "priority": "info", "message": fmt.Sprintf(f, a...)})
	}
	dossiers := []string{"INBOX", "INBOX/Travail", "INBOX/Factures", "INBOX"}
	boites := []string{"alice@example.org", "bob@example.org", "contact@example.org", "factures@example.net"}
	dehors := []string{"marie@example.com", "lettre@boutique.example", "support@fournisseur.example", "no-reply@banque.example"}
	sujets := []string{"Compte rendu de la réunion de jeudi", "Votre facture de décembre", "Re: devis pour le nouveau serveur", "Confirmation de commande", "Photos des vacances"}
	pubs := []string{"Vous avez gagné un téléphone", "Votre colis est bloqué, payez 1,99 €", "Dernier rappel avant fermeture de votre compte"}
	for i := range 420 {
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
		ligne(q, "%s: message-id=<%s>", qid, id)
		rspamd = append(rspamd, m{"unix_time": q, "score": score, "required_score": 15, "action": action, "ip": ip, "user": compte, "sender_smtp": de, "rcpt_smtp": []string{vers},
			"subject": sujet, "message-id": id, "size": 2000 + r.IntN(90000), "symbols": m{"BAYES_SPAM": m{"score": score * .4}, "DMARC_POLICY_ALLOW": m{"score": -.5}, "RCVD_IN_DNSBL": m{"score": max(0, score*.3)}}})
		if action == "reject" {
			ligne(q+1, "%s: milter-reject: END-OF-MESSAGE from mx.example.com[%s]: 5.7.1 Spam message rejected; from=<%s> to=<%s> proto=ESMTP helo=<mx>", qid, ip, de, vers)
			quarantaine = append(quarantaine, m{"qid": qid, "subject": sujet, "virus_flag": i % 40 / 39, "score": score, "rcpt": vers, "sender": de, "action": "reject", "created": q})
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
			ligne(q+2, "%s: to=<%s>, relay=mx.example.com[198.51.100.25]:25, delay=1.4, delays=0/0/1/0.4, dsn=2.0.0, status=sent (250 2.0.0 Ok)", qid, vers)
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
			dovecot = append(dovecot, m{"time": q + 2, "program": "dovecot", "priority": "info", "message": fmt.Sprintf("lmtp(%s)<%d><+Fux%d>: sieve: msgid=<%s>: fileinto action: stored mail into mailbox '%s'", boite, 700+i, i, id, dossier)})
		}
		ligne(q+2, "%s: removed", qid)
	}
	for i := range 90 {
		ligne(now-86400+int64(i)*900, "NOQUEUE: reject: RCPT from unknown[203.0.113.%d]: 554 5.7.1 <x@example.org>: Recipient address rejected: Access denied; from=<a@spam.example> to=<x@example.org> proto=ESMTP helo=<x>", 160+r.IntN(6))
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
		"status/version": m{"version": "2026-11"}, "mailq/all": file, "quarantine/all": quarantaine, "status/containers": conteneurs,
		"status/vmail": m{"used": "65G", "total": "105G", "used_percent": "62%"},
		"fail2ban":     m{"perm_bans": []m{{"network": "203.0.113.128/28"}}, "active_bans": []m{{"network": "203.0.113.161/32", "banned_until": "00h 27m 08s"}}},
		"mailbox/all": []m{{"username": "alice@example.org", "active": 1, "quota": 5 << 30, "quota_used": 4900 << 20, "messages": 18240, "last_imap_login": now - 300},
			{"username": "bob@example.org", "active": 1, "quota": 5 << 30, "quota_used": 1200 << 20, "messages": 3120, "last_imap_login": now - 8000},
			{"username": "contact@example.org", "active": 1, "quota": 0, "quota_used": 310 << 20, "messages": 940, "last_imap_login": 0}},
		"domain/all":       []m{{"domain_name": "example.org", "active": 1}, {"domain_name": "example.net", "active": 1}},
		"dkim/example.org": m{"pubkey": "MIIB", "dkim_selector": "dkim"}, "dkim/example.net": m{"pubkey": "MIIC", "dkim_selector": "dkim"},
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		chemin := strings.TrimPrefix(r.URL.Path, "/api/v1/get/")
		var v any
		switch {
		case strings.HasPrefix(chemin, "logs/postfix/"):
			v = postfix
		case strings.HasPrefix(chemin, "logs/dovecot/"):
			v = dovecot
		case strings.HasPrefix(chemin, "logs/rspamd-history/"):
			v = rspamd
		default:
			v = reponses[chemin]
		}
		_ = json.NewEncoder(w).Encode(v)
	}))
	t.Cleanup(srv.Close)
	s.mail.HTTP = srv.Client()
	cle, err := secrets.Chiffrer(s.mail.Cle, mailcow.UsageCle, "demo")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(mailcow.Reglage{Actif: true, Adresse: srv.URL, Cle: cle, Jours: 30})
	if _, err := s.db.Exec(`INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, ?, ?, 'demo')`, mailcow.CleReglage, string(b), now); err != nil {
		t.Fatal(err)
	}
	s.mail.Prevenir(true)
	if err := s.mail.Tour(t.Context(), time.Now(), true); err != nil {
		t.Fatal(err)
	}
	_, _ = s.db.Exec(`INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES ('dns_public.domaines', '["example.com"]', ?1, 'demo'), ('dns_public.resultats', ?2, ?1, 'mirador')`, now,
		fmt.Sprintf(`{"le":%d,"adresses":{"203.0.113.7":{"listes":[{"nom":"Spamhaus","sens":"envoi de spam"},{"nom":"PSBL"}]},"203.0.113.8":{}},"muettes":["SpamCop"],"domaines":{
		"example.org":{"spf":{"etat":"ok","texte":"en place","detail":"v=spf1 mx -all"},"dkim":{"etat":"ok","texte":"clé publiée, la même que dans mailcow"},"dmarc":{"etat":"attention","texte":"surveille seulement (« p=none ») : passer à « quarantine » puis « reject »"}},
		"example.net":{"spf":{"etat":"attention","texte":"incomplet : finir par « ~all » ou « -all »"},"dkim":{"etat":"erreur","texte":"la clé du DNS n'est pas celle de mailcow : signatures refusées"},"dmarc":{"etat":"attention","texte":"absent : les faux mails en votre nom ne sont pas refusés"}},
		"example.com":{"spf":{"etat":"ok","texte":"en place"},"dkim":{"texte":"aucune clé aux noms courants : à vérifier chez votre hébergeur de mails"},"dmarc":{"etat":"ok","texte":"les faux mails sont refusés"}}}}`, now-3600))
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
