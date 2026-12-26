// SPDX-License-Identifier: GPL-3.0-or-later

package messagerie

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// Détail d'une analyse (SPEC § 412) : gardé, relu, expliqué, puis effacé.
func TestAnalyses(t *testing.T) {
	f, s, regler := banc(t)
	regler(Reglage{Adresse: "essai", Cle: cleEssai, Jours: 30})
	maintenant := time.Now().Truncate(time.Second)
	T := maintenant.Unix()
	f.ligne(T-60, "4BCD12: client=mx[192.0.2.25]")
	f.ligne(T-60, "4BCD12: message-id=<m1@example.com>")
	f.analyse(T-60, "m1@example.com", "a@example.com", "alice@example.org", "reject", 10011.3, "unknown")
	f.rspamd[0]["sender_mime"] = "Affiche@autre.example"
	sym := map[string]any{
		"MAILCOW_INTERNAL_ALIAS": map[string]any{"score": 9999},
		"DMARC_POLICY_ALLOW":     map[string]any{"score": -0.5, "description": "DMARC permit policy", "options": []string{"example.com", "reject"}},
		"BIZARRE":                map[string]any{"score": "0.1", "description": []int{1}, "options": map[string]any{}},
		"BAD_SUBJ_1":             map[string]any{"score": 1, "options": []string{"secret du sujet"}},
	}
	for i := range 100 {
		sym[fmt.Sprintf("NUL_%03d", i)] = map[string]any{"score": 0}
		sym[fmt.Sprintf("PEU_%03d", i)] = map[string]any{"score": 0.01, "options": []string{strings.Repeat("x", 500), "", "2", "3", "4", "5", "6"}}
	}
	f.rspamd[0]["symbols"] = sym
	tour := func() {
		t.Helper()
		if err := s.Tour(t.Context(), maintenant, true); err != nil {
			t.Fatal(err)
		}
	}
	tour()
	lire := func() *Analyse {
		t.Helper()
		var id int64
		if err := s.DB.QueryRow(`SELECT id FROM messages WHERE msgid = 'm1@example.com'`).Scan(&id); err != nil {
			t.Fatal(err)
		}
		a, err := s.Analyse(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	verifier := func(quand string) {
		t.Helper()
		a := lire()
		if a == nil || a.Ecrit != "Affiche@autre.example" || len(a.Regles) != maxCompte+maxSansEffet || a.Regles[0].Nom != "MAILCOW_INTERNAL_ALIAS" {
			t.Fatalf("%s : %+v", quand, a)
		}
		if r, ok := a.Regle("DMARC_POLICY_ALLOW"); !ok || r.Texte != "DMARC permit policy" || strings.Join(r.Trouve, "|") != "example.com|reject" {
			t.Errorf("%s : %+v", quand, r)
		}
		if r, ok := a.Regle("BIZARRE"); !ok || r.Score != 0.1 || r.Trouve != nil {
			t.Errorf("%s : %+v", quand, r)
		}
		if r, _ := a.Regle("PEU_000"); len(r.Trouve) != maxOptions-1 || len(r.Trouve[0]) > 170 {
			t.Errorf("%s : %d %d", quand, len(r.Trouve), len(r.Trouve[0]))
		}
	}
	verifier("première lecture")
	// Message lu par une version plus ancienne : complété une fois.
	if _, err := s.DB.Exec(`DELETE FROM analyses; DELETE FROM regles; DELETE FROM lecture WHERE cle = 'detail'`); err != nil {
		t.Fatal(err)
	}
	tour()
	verifier("complété")
	n := len(f.demandes)
	tour()
	if x := strings.Join(f.demandes[n:], " "); strings.Count(x, "rspamd-history/1000") > 1 {
		t.Error("relu en entier :", x)
	}
	// Sans les sujets : ce qu'une règle y a trouvé part aussi.
	if r, _ := lire().Regle("BAD_SUBJ_1"); len(r.Trouve) != 1 {
		t.Error(r)
	}
	regler(Reglage{Adresse: "essai", Cle: cleEssai, Jours: 30, SansSujet: true})
	tour()
	if a := lire(); a != nil {
		t.Error("sujet gardé", a)
	}
	x := analyse{Symboles: symboles{"BAD_SUBJ_1": {Score: 1, Options: textes{"secret"}}}}
	if d := x.detail(true); d.Regles[0].Trouve != nil {
		t.Error(d)
	}
	// Une semaine, même si les messages restent un mois.
	if err := ecrireAnalyse(t.Context(), s.DB, 1, T-60, x.detail(true)); err != nil {
		t.Fatal(err)
	}
	for jours, voulu := range map[int]int{8: 0} {
		if err := purger(t.Context(), s.DB, maintenant.AddDate(0, 0, jours), 30); err != nil {
			t.Fatal(err)
		}
		var n, m int
		if err := s.DB.QueryRow(`SELECT (SELECT count(*) FROM analyses), (SELECT count(*) FROM messages)`).Scan(&n, &m); err != nil || n != voulu || m != 1 {
			t.Error(jours, n, m, err)
		}
	}
}

func TestActivite(t *testing.T) {
	_, s, _ := banc(t)
	T := int64(1_798_000_000)
	for _, x := range []string{
		`INSERT INTO messages(t, ip, etat) VALUES (?1, '192.0.2.25', 'livre'), (?1, '192.0.2.25', 'rejete'), (?1 - 9*86400, '192.0.2.25', 'rejete'), (?1, '192.0.2.26', 'rejete')`,
		`INSERT INTO refus(jour, ip, motif, expediteur, vers, n, dernier) VALUES (?1 / 86400, '192.0.2.25', 'a', '', '', 4, ?1), (?1 / 86400, '192.0.2.25', 'b', '', '', 1, ?1)`,
		`INSERT INTO echecs(t, compte, ip, service) VALUES (?1, 'a', '192.0.2.25', 'imap'), (?1, 'a', '192.0.2.25', 'smtp'), (?1, 'b', '192.0.2.25', 'smtp'), (?1, '', '192.0.2.25', 'smtp')`,
		`INSERT INTO blocages(t, reseau, motif, jusqua) VALUES (?1 - 5, '192.0.2.25/32', '', 0), (?1, '192.0.2.0/24', '', 0)`,
	} {
		if _, err := s.DB.Exec(x, T); err != nil {
			t.Fatal(err)
		}
	}
	a, err := s.Activite(t.Context(), "192.0.2.25", time.Unix(T-7*86400, 0))
	if voulu := (ActiviteIP{2, 1, 5, 4, 2, 1, T - 5}); err != nil || a != voulu {
		t.Errorf("%+v %v", a, err)
	}
}

// Stalwart : SPF et DMARC ratés, dits avec les mêmes noms que Rspamd.
func TestControlesStalwart(t *testing.T) {
	_, s, regler := banc(t)
	regler(Reglage{Genre: Stalwart, Adresse: "https://mail.example.org", Cle: cleEssai})
	c, err := os.ReadFile("testdata/stalwart_evenements.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Recevoir(t.Context(), time.Date(2026, 12, 25, 20, 30, 0, 0, time.UTC), "s", Signer("s", c), c); err != nil {
		t.Fatal(err)
	}
	var id int64
	if err := s.DB.QueryRow(`SELECT id FROM messages WHERE expediteur = 'client@example.net' ORDER BY id LIMIT 1`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	a, err := s.Analyse(t.Context(), id)
	if _, spf := a.Regle("R_SPF_NA"); err != nil || !spf {
		t.Errorf("%+v %v", a, err)
	}
	if _, dmarc := a.Regle("DMARC_NA"); !dmarc {
		t.Errorf("%+v", a)
	}
}

// La page ouverte fait lire plus souvent, puis plus.
func TestRegarder(t *testing.T) {
	var s Suivi
	t0 := time.Unix(1_798_000_000, 0)
	if s.regarde(t0) {
		t.Error("personne ne regarde")
	}
	if s.Regarder(t0); !s.regarde(t0.Add(rythmeVu)) || s.regarde(t0.Add(time.Minute)) {
		t.Error("durée")
	}
}

func FuzzAnalyse(f *testing.F) {
	f.Add(`{"symbols":{"A":{"score":"1e400","options":["x"],"description":5},"B":{"score":0}},"sender_mime":"<a@b>"}`)
	f.Fuzz(func(t *testing.T, s string) {
		var a analyse
		if json.Unmarshal([]byte(s), &a) != nil {
			return
		}
		if d := a.detail(false); d != nil {
			if len(d.Regles) > maxCompte+maxSansEffet {
				t.Error(len(d.Regles))
			}
			if _, err := json.Marshal(d); err != nil {
				t.Error(err)
			}
		}
	})
}
