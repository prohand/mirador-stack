// SPDX-License-Identifier: GPL-3.0-or-later

package messagerie

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/secrets"
)

func TestReseauABloquer(t *testing.T) {
	for s, voulu := range map[string]string{"203.0.113.7": "203.0.113.7/32", " 203.0.113.7/24 ": "203.0.113.0/24", "2001:db8::1": "2001:db8::1/128", "::ffff:203.0.113.7": "203.0.113.7/32",
		"10.0.0.1": "", "127.0.0.1": "", "0.0.0.0/0": "", "203.0.0.0/8": "", "::/0": "", "fe80::1%eth0": "", "x": "", "": "", "192.168.1.0/24": "", "2001:db8::/20": "", "::ffff:10.0.0.0/104": ""} {
		p, err := ReseauABloquer(s)
		if voulu == "" && err == nil || voulu != "" && (err != nil || p.String() != voulu) {
			t.Errorf("%q : %v %v", s, p, err)
		}
	}
}

// Actions de mailcow : une clé de lecture ne peut rien, et seulement ce que la
// page a montré.
func TestAgirMailcow(t *testing.T) {
	_, s, regler := banc(t)
	const cleEcrire = "CLE-ECRITURE-0001"
	var recus []string
	reponse := `[{"type":"success","log":[],"msg":["object_modified","x"]}]`
	noire := "203.0.113.9/32\n198.51.100.0/24"
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			if strings.HasSuffix(r.URL.Path, "/fail2ban") {
				_ = json.NewEncoder(w).Encode(map[string]any{"ban_time": 1800, "ban_time_increment": true, "max_ban_time": 10000, "netban_ipv4": 32, "netban_ipv6": 128, "max_attempts": 5, "retry_window": 600, "manage_external": 1, "whitelist": "mail.example.org", "blacklist": noire})
				return
			}
			fmt.Fprint(w, `{}`)
			return
		}
		if r.Header.Get("X-API-Key") != cleEcrire {
			w.WriteHeader(http.StatusForbidden)
			fmt.Fprint(w, `{"type":"error","msg":"API read/write access denied"}`)
			return
		}
		b, _ := io.ReadAll(r.Body)
		recus = append(recus, strings.TrimPrefix(r.URL.Path, "/api/v1/")+" "+string(b))
		fmt.Fprint(w, reponse)
	}))
	defer srv.Close()
	s.HTTP = srv.Client()
	r := Reglage{ID: "1", Genre: Mailcow, Adresse: srv.URL, Cle: cleEssai}
	regler(r)
	ctx := t.Context()
	s.poser(func(e *Etat) {
		e.File = []EnFile{{Qid: "AAAA1"}}
		e.Quarant = []EnQuarantaine{{ID: "3"}}
		e.Bannis = []Banni{{Reseau: "203.0.113.9"}, {Reseau: "198.51.100.8"}}
		e.Boites = []Boite{{Adresse: "alice@example.org"}}
	})
	if err := s.Agir(ctx, QLiberer, []string{"3"}); err != ErrSansCle {
		t.Error("sans clé :", err)
	}
	p := &Parc{HTTP: s.HTTP}
	if err := p.EssayerAction(ctx, r, cleEssai); err == nil || !strings.Contains(err.Error(), "lecture seule") {
		t.Error("clé de lecture :", err)
	}
	if err := p.EssayerAction(ctx, r, cleEcrire); err != nil {
		t.Error("clé d'écriture :", err)
	}
	poserCleAction(t, s, cleEcrire)
	for _, x := range []struct {
		action, cible, voulu string
	}{
		{QLiberer, "3", `edit/qitem {"attr":{"action":"release"},"items":["3"]}`},
		{QLegitime, "3", `edit/qitem {"attr":{"action":"learnham"},"items":["3"]}`},
		{QSpam, "3", `edit/qitem {"attr":{"action":"learnspam"},"items":["3"]}`},
		{QEffacer, "3", `delete/qitem ["3"]`},
		{QEffacer, "4", ""},
		{FRelancer, "AAAA1", `edit/mailq {"attr":{"action":"deliver"},"items":["AAAA1"]}`},
		{FRetenir, "AAAA1", `edit/mailq {"attr":{"action":"hold"},"items":["AAAA1"]}`},
		{FReprendre, "AAAA1", `edit/mailq {"attr":{"action":"unhold"},"items":["AAAA1"]}`},
		{FEffacer, "AAAA1", `delete/mailq ["AAAA1"]`},
		{FEffacer, "ALL", ""},
		{FTout, "", `edit/mailq {"attr":{"action":"flush"},"items":["all"]}`},
		{Bloquer, "203.0.113.66", `edit/fail2ban {"attr":{"action":"blacklist"},"items":["203.0.113.66/32"]}`},
		{Bloquer, "10.1.1.1", ""},
		{Debloquer, "198.51.100.8", `edit/fail2ban {"attr":{"action":"unban"},"items":["198.51.100.8/32"]}`},
		{BoiteCouper, "alice@example.org", `edit/mailbox {"attr":{"smtp_access":"0"},"items":["alice@example.org"]}`},
		{BoiteRendre, "alice@example.org", `edit/mailbox {"attr":{"smtp_access":"1"},"items":["alice@example.org"]}`},
		{BoiteCouper, "bruno@example.org", ""},
		{"super_delete", "AAAA1", ""},
	} {
		s.poser(func(e *Etat) {
			e.File, e.Quarant = []EnFile{{Qid: "AAAA1"}}, []EnQuarantaine{{ID: "3"}}
			e.Boites = []Boite{{Adresse: "alice@example.org"}}
		})
		recus = nil
		err := s.Agir(ctx, x.action, []string{x.cible})
		if x.voulu == "" && (err == nil || len(recus) > 0) || x.voulu != "" && (err != nil || strings.Join(recus, "|") != x.voulu) {
			t.Errorf("%s %s : %v %v", x.action, x.cible, err, recus)
		}
	}
	// Liste noire : le reste des réglages est rendu tel quel.
	recus = nil
	s.poser(func(e *Etat) { e.Bannis = []Banni{{Reseau: "203.0.113.9", Permanent: true}} })
	if err := s.Agir(ctx, Debloquer, []string{"203.0.113.9"}); err != nil || len(recus) != 2 ||
		recus[0] != `edit/fail2ban {"attr":{"ban_time":1800,"ban_time_increment":"1","blacklist":"198.51.100.0/24","manage_external":"1","max_attempts":5,"max_ban_time":10000,"netban_ipv4":32,"netban_ipv6":128,"retry_window":600,"whitelist":"mail.example.org"},"items":["none"]}` {
		t.Errorf("liste noire : %v %v", err, recus)
	}
	if slices.ContainsFunc(s.Etat().Bannis, func(b Banni) bool { return b.Reseau == "203.0.113.9" }) {
		t.Error("toujours montrée")
	}
	// mailcow répond 200 même quand il refuse.
	reponse = `[{"type":"danger","log":[],"msg":["network_host_invalid","203.0.113.66"]}]`
	if err := s.Agir(ctx, Bloquer, []string{"203.0.113.66"}); err == nil || !strings.Contains(err.Error(), "network_host_invalid") {
		t.Error("refus :", err)
	}
	for _, x := range []string{`[]`, `oups`, `{}`} {
		if reponse = x; s.Agir(ctx, Bloquer, []string{"203.0.113.66"}) == nil {
			t.Error("rien fait, mais réussi :", x)
		}
	}
	if err := s.Agir(ctx, Bloquer, slices.Repeat([]string{"203.0.113.66"}, maxCibles+1)); err == nil {
		t.Error("trop de cibles")
	}
}

func poserCleAction(t *testing.T, s *Suivi, cle string) {
	t.Helper()
	l, err := LireReglages(t.Context(), s.Reglages)
	if err == nil {
		l[0].CleAction, err = secrets.Chiffrer(s.Cle, UsageAction(s.ID), cle)
	}
	b, _ := json.Marshal(l)
	if err == nil {
		_, err = s.Reglages.Exec(`UPDATE reglages SET valeur = ? WHERE cle = ?`, string(b), CleReglage)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func TestAgirStalwart(t *testing.T) {
	f, s := bancStalwart(t)
	ctx := t.Context()
	if err := s.Tour(ctx, time.Unix(1798229600, 0), true); err != nil {
		t.Fatal(err)
	}
	r, _ := LireReglage(ctx, s.Reglages, s.ID)
	p := &Parc{HTTP: s.HTTP}
	if err := p.EssayerAction(ctx, r, cleEssai); err == nil || !strings.Contains(err.Error(), "sysBlockedIpCreate") {
		t.Error("droits manquants pas dits :", err)
	}
	f.droits = append(slices.Clone(DroitsLecture), DroitsAction...)
	if err := p.EssayerAction(ctx, r, cleEssai); err != nil {
		t.Error(err)
	}
	poserCleAction(t, s, cleEssai)
	e := s.Etat()
	if len(e.File) == 0 || len(e.Bannis) == 0 {
		t.Fatalf("exemples vides : %+v", e)
	}
	qid, ip, id := e.File[0].Qid, e.Bannis[0].Reseau, e.Bannis[0].ID
	for _, x := range []struct {
		action, cible string
		voulu         []string
	}{
		{FRelancer, qid, []string{`QueuedMessage {"update":{"` + qid + `":{"nextRetry":"`}},
		{FTout, "", []string{`QueuedMessage {"update":{"`}},
		{FEffacer, qid, []string{`QueuedMessage {"destroy":["` + qid + `"]}`}},
		{Bloquer, "203.0.113.66", []string{`BlockedIp {"create":{"b0":{"address":"203.0.113.66","reason":"manual"}}}`, `Action {"create":{"a":{"@type":"ReloadBlockedIps"}}}`}},
		{Debloquer, ip, []string{`BlockedIp {"destroy":["` + id + `"]}`, `Action `}},
		{QLiberer, "1", nil}, {FRetenir, qid, nil}, {BoiteCouper, "alice@example.org", nil},
	} {
		f.recus = nil
		err := s.Agir(ctx, x.action, []string{x.cible})
		if (err != nil) != (x.voulu == nil) || len(f.recus) != len(x.voulu) {
			t.Errorf("%s : %v %v", x.action, err, f.recus)
			continue
		}
		for i, v := range x.voulu {
			if !strings.HasPrefix(f.recus[i], v) {
				t.Errorf("%s : %s", x.action, f.recus[i])
			}
		}
	}
	f.refus = `{"notDestroyed":{"x":{"type":"forbidden","description":"The message is being delivered or modified, retry later."}}}`
	if err := s.Agir(ctx, FEffacer, []string{qid}); err == nil {
		t.Error("refus de Stalwart tu")
	}
}

func TestStatistiques(t *testing.T) {
	_, s, _ := banc(t)
	fin := time.Unix(1798229600, 0)
	ajouter := func(id int, il int64, compte, etat, sens string, n int, dest, alias, statut string) {
		t.Helper()
		if _, err := s.DB.Exec(`INSERT INTO messages(id, t, compte, etat, sens, nb_dest) VALUES (?, ?, ?, ?, ?, ?)`, id, fin.Unix()-il, compte, etat, sens, n); err != nil {
			t.Fatal(err)
		}
		if _, err := s.DB.Exec(`INSERT INTO destinataires(message, adresse, alias, statut, t) VALUES (?, ?, ?, ?, ?)`, id, dest, alias, statut, fin.Unix()-il); err != nil {
			t.Fatal(err)
		}
	}
	ajouter(1, 100, "", "livre", "recu", 1, "alice@example.org", "contact@example.org", "sent")
	ajouter(2, 200, "", "livre", "recu", 1, "alice@example.org", "", "sent")
	ajouter(3, 300, "bruno@example.org", "echec", "envoye", 40, "x@example.net", "", "bounced")
	ajouter(4, 3*86400, "bruno@example.org", "livre", "envoye", 10, "x@example.net", "", "sent")
	ajouter(5, 400, "alice@example.org", "livre", "envoye", 40, "x@example.net", "", "sent")
	ajouter(6, 2*86400, "alice@example.org", "livre", "envoye", 30, "x@example.net", "", "sent")
	b, a, err := s.Statistiques(t.Context(), fin.Add(-24*time.Hour), 50)
	if err != nil || len(b) != 2 || b[0].Adresse != "alice@example.org" || b[0].Recus != 2 || b[0].Envoyes != 1 || b[1].Echecs != 1 || b[1].Dest != 40 {
		t.Errorf("boîtes : %+v %v", b, err)
	}
	if len(a) != 1 || a[0].Adresse != "contact@example.org" || a[0].Recus != 1 {
		t.Errorf("alias : %+v", a)
	}
	p, err := s.Pics(t.Context(), fin)
	if err != nil || len(p) != 1 || p[0] != (Pic{"bruno@example.org", 40, 10}) {
		t.Errorf("pics : %+v %v", p, err)
	}
	// Suivi depuis peu : l'habitude n'est pas connue.
	if _, err := s.DB.Exec(`DELETE FROM messages WHERE id IN (4, 6)`); err != nil {
		t.Fatal(err)
	}
	if p, _ := s.Pics(t.Context(), fin); len(p) != 0 {
		t.Errorf("pic sans recul : %+v", p)
	}
	n := 0
	s.Publiee = func(_ context.Context, depot string) (string, error) { n++; return "2026-12b", nil }
	s.poser(func(e *Etat) { e.Version = "2026-12a" })
	s.lireDerniere(t.Context(), fin, Mailcow)
	s.lireDerniere(t.Context(), fin.Add(time.Hour), Mailcow)
	if e := s.Etat(); n != 1 || !e.Retard() {
		t.Error("version publiée", n, e.Derniere)
	}
}
