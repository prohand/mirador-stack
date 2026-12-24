// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"errors"
	"os"
	"regexp"
	"testing"
	"time"

	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/ingestion"
)

// Jeton d'enrôlement déjà utilisé (SPEC § 314) : plus de token après une
// révocation, ni plus d'une heure après la remise.
func TestJetonDejaUtilise(t *testing.T) {
	b := nouveauBanc(t)
	enroler := func(nom, ident, ip string) string {
		j, err := CreerJeton(ctx, b.db, 48*time.Hour, "admin", t0)
		if err != nil {
			t.Fatal(err)
		}
		b.enroler(t, j, ident, nom, ip)
		if err := Approuver(ctx, b.db, nom, false, "admin", t0); err != nil {
			t.Fatal(err)
		}
		if r := b.enroler(t, j, ident, nom, ip); r.Statut != protocole.Approuve {
			t.Fatalf("%s : %+v", nom, r)
		}
		return j
	}
	j := enroler("pc-a", idA, "198.51.100.4")
	if err := Revoquer(ctx, b.db, "pc-a", "admin", t0); err != nil {
		t.Fatal(err)
	}
	if r := b.enroler(t, j, idA, "pc-a", "198.51.100.4"); r.Statut != protocole.Refuse || r.Token != "" {
		t.Errorf("token redonné après la révocation : %s", r.Statut)
	}
	j = enroler("pc-b", idB, "198.51.100.5")
	if _, err := b.db.Exec(`UPDATE jetons_enrolement SET token_remis_le = token_remis_le - 3700`); err != nil {
		t.Fatal(err)
	}
	if r := b.enroler(t, j, idB, "pc-b", "198.51.100.5"); r.Statut != protocole.Refuse {
		t.Errorf("token redonné plus d'une heure après : %s", r.Statut)
	}
}

// Ancien token présenté alors que le nouveau sert déjà : signalé.
func TestRenouvellementDejaRemplace(t *testing.T) {
	b := nouveauBanc(t)
	ancien, err := TokenManuel(ctx, b.db, "pc", "admin", t0.Add(-100*24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.db.Exec(`UPDATE tokens SET expire_le = ?`, t0.Add(time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	if _, err := RenouvelerToken(ctx, b.db, 1, ingestion.Empreinte(ancien), "192.0.2.1", t0); !errors.Is(err, ErrDejaRemplace) {
		t.Errorf("%v", err)
	}
}

// Toute adresse fixe de l'interface sous /machines/ est un nom réservé.
func TestNomsReservesInterface(t *testing.T) {
	b, err := os.ReadFile("../console/pages.go")
	if err != nil {
		t.Fatal(err)
	}
	l := regexp.MustCompile(`(?:GET|POST) /machines/([a-z-]+)`).FindAllSubmatch(b, -1)
	if len(l) < 5 {
		t.Fatalf("adresses introuvables : %d", len(l))
	}
	for _, m := range l {
		if !NomReserve(string(m[1])) {
			t.Errorf("/machines/%s : nom de machine non réservé", m[1])
		}
	}
}
