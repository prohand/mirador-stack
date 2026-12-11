// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"testing"
	"time"

	"mirador-stack/internal/protocole"
)

// Coupures d'envoi (SPEC § 195) : reçues, notées une seule fois, validées,
// listées, oubliées avec la machine.
func TestCoupuresEnvoi(t *testing.T) {
	b := nouveauBanc(t)
	token, _ := TokenManuel(ctx, b.db, "pc", "admin", t0)
	id := idMachine(t, b, "pc")
	coupure := protocole.Coupure{Debut: t0.Add(-40 * time.Minute).Unix(), Fin: t0.Add(-7 * time.Minute).Unix(),
		Causes: []string{protocole.CauseDelai, protocole.CausePasserelle}, HTTP: 502, Echecs: 12}
	envoyer := func(c ...protocole.Coupure) int {
		corps, _ := json.Marshal(protocole.Coupures{Coupures: c})
		return b.requete(http.MethodPost, protocole.CheminCoupures, token, corps, "").Code
	}
	if code := envoyer(coupure); code != http.StatusNoContent {
		t.Fatalf("coupure : HTTP %d", code)
	}
	// Réponse perdue, l'agent renvoie : pas de doublon.
	if code := envoyer(coupure); code != http.StatusNoContent {
		t.Fatalf("renvoi : HTTP %d", code)
	}
	liste, err := ListerCoupures(ctx, b.db, id, t0.Add(-24*time.Hour), 10)
	if err != nil || len(liste) != 1 {
		t.Fatalf("coupures : %+v %v", liste, err)
	}
	if c := liste[0]; !c.Debut.Equal(time.Unix(coupure.Debut, 0)) || c.Fin.Sub(c.Debut) != 33*time.Minute ||
		!slices.Equal(c.Causes, coupure.Causes) || c.HTTP != 502 || c.Echecs != 12 {
		t.Errorf("coupure lue : %+v", c)
	}
	// Refusées : cause inconnue, dates à l'envers, trop vieille, futur,
	// trop nombreuses, champ inconnu.
	mauvaises := []protocole.Coupure{
		{Debut: coupure.Debut, Fin: coupure.Fin, Causes: []string{"rm -rf /"}, Echecs: 1},
		{Debut: coupure.Fin, Fin: coupure.Debut, Causes: []string{protocole.CauseDNS}, Echecs: 1},
		{Debut: t0.Add(-40 * 24 * time.Hour).Unix(), Fin: t0.Add(-39 * 24 * time.Hour).Unix(), Causes: []string{protocole.CauseDNS}, Echecs: 1},
		{Debut: t0.Unix(), Fin: t0.Add(time.Hour).Unix(), Causes: []string{protocole.CauseDNS}, Echecs: 1},
		{Debut: coupure.Debut, Fin: coupure.Fin, Causes: []string{"dns", "delai", "tls", "proxy"}, Echecs: 1},
		{Debut: coupure.Debut, Fin: coupure.Fin, Causes: []string{protocole.CauseDNS}, Echecs: 0},
	}
	for _, m := range mauvaises {
		if code := envoyer(m); code != http.StatusBadRequest {
			t.Errorf("%+v acceptée : %d", m, code)
		}
	}
	if code := envoyer(); code != http.StatusBadRequest {
		t.Errorf("liste vide acceptée : %d", code)
	}
	trop := make([]protocole.Coupure, protocole.MaxCoupures+1)
	for i := range trop {
		trop[i] = protocole.Coupure{Debut: t0.Add(-time.Duration(100-i) * time.Minute).Unix(), Fin: t0.Add(-time.Duration(99-i) * time.Minute).Unix(),
			Causes: []string{protocole.CauseDNS}, Echecs: 1}
	}
	if code := envoyer(trop...); code != http.StatusBadRequest {
		t.Errorf("%d coupures acceptées : %d", len(trop), code)
	}
	if w := b.requete(http.MethodPost, protocole.CheminCoupures, token, []byte(`{"coupures":[],"x":1}`), ""); w.Code != http.StatusBadRequest {
		t.Errorf("champ inconnu : %d", w.Code)
	}
	if w := b.requete(http.MethodPost, protocole.CheminCoupures, "", []byte(`{}`), ""); w.Code != http.StatusUnauthorized {
		t.Errorf("sans token : %d", w.Code)
	}
	// 100 par machine au plus : les plus anciennes partent.
	for lot := range 6 {
		var l []protocole.Coupure
		for i := range protocole.MaxCoupures {
			n := lot*protocole.MaxCoupures + i
			l = append(l, protocole.Coupure{Debut: t0.Add(-time.Duration(2000-2*n) * time.Minute).Unix(),
				Fin: t0.Add(-time.Duration(1999-2*n) * time.Minute).Unix(), Causes: []string{protocole.CauseDNS}, Echecs: 1})
		}
		if code := envoyer(l...); code != http.StatusNoContent {
			t.Fatalf("lot %d : %d", lot, code)
		}
	}
	var n int
	_ = b.db.QueryRow(`SELECT count(*) FROM coupures_envoi WHERE machine_id = ?`, id).Scan(&n)
	if n != coupuresParMachine {
		t.Errorf("%d coupures gardées, %d attendues", n, coupuresParMachine)
	}
	// Machine supprimée : coupures oubliées.
	if err := Supprimer(ctx, b.db, "pc", "admin", t0); err != nil {
		t.Fatal(err)
	}
	_ = b.db.QueryRow(`SELECT count(*) FROM coupures_envoi`).Scan(&n)
	if n != 0 {
		t.Errorf("%d coupures restées après la suppression", n)
	}
}

func idMachine(t *testing.T, b *banc, nom string) int64 {
	t.Helper()
	var id int64
	if err := b.db.QueryRow(`SELECT id FROM machines WHERE nom = ?`, nom).Scan(&id); err != nil {
		t.Fatal(fmt.Errorf("machine %s : %w", nom, err))
	}
	return id
}
