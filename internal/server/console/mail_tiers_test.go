// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/rapportsmail"
)

// Serveurs vus d'Internet, règles de tri, quarantaine filtrée et adresses
// écartées des rapports (SPEC § 475 à 478).
func TestMailTiers(t *testing.T) {
	b := nouveauBanc(t)
	T := b.h.maintenant().Unix()
	ligne := func(dt int64, m string) string {
		return fmt.Sprintf(`{"time":"%d","program":"x","priority":"info","message":%q}`, T+dt, m)
	}
	q := func(id int, score float64, vers, de, sujet string) string {
		return fmt.Sprintf(`{"id":%d,"qid":"Q%d","subject":%q,"score":%g,"rcpt":%q,"sender":%q,"action":"reject","created":%d}`, id, id, sujet, score, vers, de, T-int64(id))
	}
	reponses := map[string]string{
		"status/version": `{"version":"2026-11"}`,
		"logs/postfix": "[" + strings.Join([]string{
			ligne(-97, "BBBB22: removed"),
			ligne(-98, "BBBB22: to=<alice@example.org>, relay=dovecot[172.22.1.250]:24, delay=2, delays=1/0/0/1, dsn=2.0.0, status=sent (250 2.0.0 Saved)"),
			ligne(-99, "BBBB22: from=<s@example.com>, size=900, nrcpt=1 (queue active)"),
			ligne(-100, "BBBB22: message-id=<m2@example.com>"),
			ligne(-100, "BBBB22: client=mx.example.com[203.0.113.4]")}, ",") + "]",
		"logs/dovecot":        "[" + ligne(-98, "lmtp(alice@example.org)<1><a>: sieve: msgid=<m2@example.com>: redirect action: forwarded to <voleur@example.net>") + "]",
		"quarantine/all":      "[" + q(1, 9, "alice@example.org", "a@example.com", "Colis") + "," + q(2, 22, "bob@example.net", "b@example.com", "Banque") + "," + q(3, 15, "alice@example.org", "c@example.com", "Impôts") + "]",
		"mailq/all":           "[]",
		"mailbox/all":         "[]",
		"logs/rspamd-history": "[]",
		"status/containers":   "{}",
		"domain/all":          `[{"domain_name":"example.org","active":1}]`,
		"dkim/example.org":    `{"pubkey":"MIIB","dkim_selector":"dkim"}`,
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
	c, _ := b.premierAdmin("admin", mdpAdmin)
	page := func(u string) string { t.Helper(); _, x, _ := b.get(c, u); return x }
	b.post(c, cheminMail, url.Values{"csrf": {b.csrf(c, cheminMailReglages)}, "action": {"enregistrer"}, "genre": {"mailcow"}, "adresse": {srv.URL}, "cle_api": {"CLE-ESSAI-0001"}, "jours": {"7"}, "sujets": {"1"}})
	if err := s.Tour(t.Context(), b.h.maintenant(), true); err != nil {
		t.Fatal(err)
	}

	// État : ce que le DNS et les ports ont dit.
	if _, err := b.c.db.Exec(`INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES ('dns_public.resultats', ?, 1, 'x')`,
		fmt.Sprintf(`{"edition":8,"envoi":{"203.0.113.8":{"etat":"erreur","texte":"aucun nom : des mails seront refusés"}},"le":%[1]d,"domaines":{"example.org":{"autoconfig":{"texte":"absent (facultatif)"},"autodiscover":{"etat":"ok","texte":"mène à votre serveur","detail":"203.0.113.7"},"releve":{"MX":"mail.example.org, relais.example.com"}}},"serveurs":{"mail.example.org":{"adresses":{"203.0.113.7":{"etat":"ok","texte":"le bon nom","detail":"mail.example.org"},"2001:db8::7":{"etat":"erreur","texte":"aucun nom : des mails seront refusés"}},
		"ports":{"25":{"texte":"pas de réponse depuis Mirador"},"465":{"etat":"ok","texte":"valable","debut":%[2]d,"fin":%[3]d},"993":{"etat":"ok","texte":"valable","debut":%[2]d,"fin":%[1]d}}}}}`, T-3600, T-80*86400, T+5*86400)); err != nil {
		t.Fatal(err)
	}
	pageContient(t, page("/mail?vue=etat"), []string{"Vu d'Internet</h2>", "2001:db8::7", "aucun nom : des mails seront refusés", "pas de réponse depuis Mirador", "expire bientôt", "expiré : les connexions",
		"Adresses qui envoient vos mails", "203.0.113.8", "Réglage automatique des logiciels", "autoconfig.example.org", ">Copier<",
		time.Unix(T+5*86400, 0).In(fuseau.Load()).Format("02/01/2006")}, []string{"relais.example.com"})

	// Le nombre à corriger se voit depuis tous les onglets (SPEC § 596) : trois
	// en rouge (adresse, certificat expiré, envoi), un en orange.
	for _, u := range []string{"/mail", "/mail?vue=etat"} {
		pageContient(t, page(u), []string{`<span class="pastille erreur" title="3 à corriger · 1 à revoir">4</span>`}, nil)
	}

	// Règle de tri : le bandeau ne dit pas « livré dans la boîte ».
	m := regexp.MustCompile(`/mail/message/\d+`).FindString(page("/mail"))
	pageContient(t, page(m), []string{"Accepté, puis transféré à voleur@example.net", "Règles de tri", "Accepté pour alice@example.org", "Règle de tri : transféré à"}, []string{"Livré dans la boîte", "Livré à alice@example.org"})

	// Transfert vers l'extérieur (SPEC § 479) : appris en silence.
	pageContient(t, page("/mail?vue=protection"), []string{"Transferts vers l'extérieur, 90 jours", "voleur@example.net"}, []string{">nouveau<"})

	// Graphiques (SPEC § 482).
	x := page("/mail?vue=graphiques&periode=24h")
	pageContient(t, x, []string{"par heure", `data-courbe="/data/mail?courbe=messages`, "Vos principaux correspondants", "example.com", "Les mêmes nombres en tableau"}, []string{"30 jours", "Boîtes les plus pleines"})
	for courbe, n := range map[string]int{"messages": 3, "filtres": 0, "essais": 0, "delai": 0, "file": 0} {
		code, corps, _ := b.get(c, "/data/mail?periode=24h&courbe="+courbe)
		var j jsonCourbe
		if err := json.Unmarshal([]byte(corps), &j); err != nil || code != 200 || len(j.Series) != n || j.Erreur != "" {
			t.Errorf("%s : %d %v %s", courbe, code, err, corps)
		}
		if courbe != "messages" || len(j.Series) != 3 {
			continue
		}
		total := 0.0
		for _, v := range j.Series[0].V {
			if v != nil {
				total += *v
			}
		}
		if len(j.X) != 25 || len(j.Series[0].V) != 25 || total != 1 || !j.Barres || j.Tranche != 3600 {
			t.Error("reçus :", corps)
		}
	}
	if _, corps, _ := b.get(c, "/data/mail?courbe=x"); !strings.Contains(corps, "courbe inconnue") {
		t.Error(corps)
	}

	// Quarantaine : cherchée et triée par le serveur.
	pageContient(t, page("/mail?vue=quarantaine"), []string{"Colis", "Banque", "Impôts", `<option value="example.net">`}, []string{"tout montrer"})
	x = page("/mail?vue=quarantaine&domaine=example.org&tri=score")
	pageContient(t, x, []string{"2 messages sur 3", "tout montrer", `<option value="score" selected>`}, []string{"Banque"})
	if strings.Index(x, "Impôts") > strings.Index(x, "Colis") {
		t.Error("pas trié par score")
	}
	pageContient(t, page("/mail?vue=quarantaine&q=BANQUE"), []string{"1 message sur 3", "Banque"}, []string{"Colis"})
	pageContient(t, page("/mail?vue=quarantaine&q=<script>&tri=x&domaine=y"), []string{"Aucun message ne correspond"}, []string{"<script>&", "Colis"})

	// Rapports : une adresse écartée ne compte plus, puis revient.
	brut, err := os.ReadFile("../rapportsmail/testdata/dmarc.xml")
	if err != nil {
		t.Fatal(err)
	}
	brut = regexp.MustCompile(`<begin>\d+</begin>\s*<end>\d+</end>`).ReplaceAll(brut, fmt.Appendf(nil, "<begin>%d</begin><end>%d</end>", T-90000, T-3600))
	l, err := rapportsmail.Fichier(brut)
	if err == nil {
		_, _, err = b.c.opt.Rapports.Garder(t.Context(), b.h.maintenant(), l)
	}
	if err != nil {
		t.Fatal(err)
	}
	pageContient(t, page(cheminRapports), []string{"85 %", "Ne plus compter"}, []string{"Compter à nouveau"})
	agir := func(action, ip string) string {
		b.post(c, cheminMail, url.Values{"csrf": {b.csrf(c, cheminRapports)}, "action": {action}, "domaine": {"example.org"}, "adresse": {ip}})
		return page(cheminRapports)
	}
	pageContient(t, agir("ecarter_rapport", "192.0.2.99"), []string{"message erreur", "85 %"}, []string{"Compter à nouveau"})
	pageContient(t, agir("ecarter_rapport", "198.51.100.66"), []string{"198.51.100.66 n&#39;est plus comptée", "100 %", "Mis à part : 1 adresse", "Compter à nouveau"}, []string{"85 %", `value="198.51.100.66" class="secondaire petit" data-confirmer`})
	pageContient(t, agir("recompter_rapport", "198.51.100.66"), []string{"85 %"}, []string{"Compter à nouveau"})
	lecteur := b.connecterLecture(t)
	if code, _, _ := b.post(lecteur, cheminMail, url.Values{"action": {"ecarter_rapport"}, "domaine": {"example.org"}, "adresse": {"198.51.100.66"}}); code != http.StatusForbidden {
		t.Error("ouvert à un compte lecture", code)
	}
	if code, _, _ := b.get(lecteur, "/data/mail?courbe=messages"); code != http.StatusForbidden {
		t.Error("graphiques ouverts à un compte lecture", code)
	}
}
