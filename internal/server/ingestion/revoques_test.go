// SPDX-License-Identifier: GPL-3.0-or-later

package ingestion

import (
	"bytes"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Revue du 29/11 (A6) : 10 agents révoqués derrière la même IP (NAT) ne
// font plus refuser l'agent valide de ce site ; un attaquant qui essaie
// des tokens au hasard depuis cette IP reste limité ; une ligne au journal
// par IP toutes les 5 min au plus.
func TestRevoquesDerriereNAT(t *testing.T) {
	var journal bytes.Buffer
	b := nouveauBanc(t, func(o *Options) { o.Journal = slog.New(slog.NewTextHandler(&journal, nil)) })
	const nat = "203.0.113.50"
	var revoques []string
	for i := 0; i < 10; i++ {
		id := 100 + i
		tok := "token-de-test-revoque-nat-" + strconv.Itoa(i)
		revoques = append(revoques, tok)
		if _, err := b.db.Exec(`INSERT INTO machines(id, nom, statut, type, cree_le) VALUES (?, ?, 'approuvee', 'agent', 1)`, id, "ancien-"+strconv.Itoa(i)); err != nil {
			t.Fatal(err)
		}
		e := Empreinte(tok)
		if _, err := b.db.Exec(`INSERT INTO tokens(machine_id, empreinte, cree_le, revoque_le) VALUES (?, ?, 1, 5)`, id, e[:]); err != nil {
			t.Fatal(err)
		}
	}
	corps := requeteSimple(reception.UnixMilli())
	// Chaque agent révoqué réessaie 3 fois : 30 refus depuis l'IP du NAT
	// (avant : 10 suffisaient à bloquer toute l'IP).
	for essai := 0; essai < 3; essai++ {
		for _, tok := range revoques {
			if c := b.metriques(tok, corps, "ip", nat); c != http.StatusUnauthorized && c != http.StatusTooManyRequests {
				t.Fatalf("agent révoqué : %d", c)
			}
		}
	}
	// Machine pas encore approuvée : même traitement (token connu).
	if c := b.metriques(tokenAttente, corps, "ip", nat); c != http.StatusUnauthorized && c != http.StatusTooManyRequests {
		t.Fatalf("machine en attente : %d", c)
	}
	// L'agent valide du site passe.
	if c := b.metriques(tokenPC, corps, "ip", nat); c != http.StatusNoContent {
		t.Fatalf("agent valide derrière le NAT : %d", c)
	}
	// Les révoqués ont leur propre budget (10) : ils finissent en 429.
	if c := b.metriques(revoques[0], corps, "ip", nat); c != http.StatusTooManyRequests {
		t.Errorf("agent révoqué après 31 refus : %d, attendu 429", c)
	}
	// Une seule ligne au journal pour ces 32 refus.
	if n := strings.Count(journal.String(), "ip="+nat); n != 1 {
		t.Errorf("lignes au journal pour l'IP : %d, attendu 1\n%s", n, journal.String())
	}

	// Attaquant depuis la même IP : 10 tokens au hasard, puis bloqué
	// (même son 11e essai, et l'IP entière, comme avant).
	for i := 0; i < 10; i++ {
		if c := b.metriques("token-au-hasard-0123456789-"+strconv.Itoa(i), corps, "ip", nat); c != http.StatusUnauthorized {
			t.Fatalf("essai %d : %d", i, c)
		}
	}
	if c := b.metriques("token-au-hasard-0123456789-x", corps, "ip", nat); c != http.StatusTooManyRequests {
		t.Errorf("force brute non limitée : %d", c)
	}
	if n := strings.Count(journal.String(), "ip="+nat); n != 1 {
		t.Errorf("lignes au journal : %d, attendu 1", n)
	}
	// 5 min plus tard : une nouvelle ligne, avec le nombre de refus non écrits.
	b.heure = b.heure.Add(5 * time.Minute)
	if c := b.metriques(revoques[1], corps, "ip", nat); c != http.StatusUnauthorized {
		t.Errorf("après 5 min : %d", c)
	}
	if !strings.Contains(journal.String(), "refus_depuis_derniere_ligne=42") {
		t.Errorf("compte des refus : %s", journal.String())
	}
}
