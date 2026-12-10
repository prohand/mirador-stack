// SPDX-License-Identifier: GPL-3.0-or-later

package auth

import (
	"testing"
	"time"
)

// Revue du 10/12 (SPEC § 181) : plafond de sessions par compte et éviction
// qui ne pénalise pas les autres comptes.

// Un compte qui se reconnecte sans fin ne garde que SessionsParCompteMax
// sessions complètes ; les plus anciennes de CE compte partent.
func TestSessionsPlafondParCompte(t *testing.T) {
	m := NouveauMagasin()
	t0 := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	admin := m.Creer(&Session{UtilisateurID: 1, Etape: EtapeComplet}, t0)
	var premiere string
	for i := 0; i < 3*SessionsParCompteMax; i++ {
		id := m.Creer(&Session{UtilisateurID: 2, Etape: EtapeComplet}, t0.Add(time.Duration(i+1)*time.Second))
		if i == 0 {
			premiere = id
		}
	}
	n := 0
	for _, s := range m.Lister() {
		if s.UtilisateurID == 2 {
			n++
		}
	}
	if n != SessionsParCompteMax {
		t.Fatalf("%d sessions pour le compte 2, attendu %d", n, SessionsParCompteMax)
	}
	if m.Lire(premiere) != nil {
		t.Error("la plus ancienne session du compte 2 est restée")
	}
	if m.Lire(admin) == nil {
		t.Error("la session de l'admin a été fermée")
	}
	// Même plafond quand la session devient complète par Renouveler
	// (connexion par code, passkey, connexion unique).
	for i := 0; i < 5; i++ {
		id := m.Creer(&Session{UtilisateurID: 2, Etape: EtapeCode}, t0.Add(time.Hour))
		m.Renouveler(EmpreinteDe(id), t0.Add(time.Hour), func(s *Session) { s.Etape = EtapeComplet })
	}
	n = 0
	for _, s := range m.Lister() {
		if s.UtilisateurID == 2 {
			n++
		}
	}
	if n != SessionsParCompteMax {
		t.Fatalf("après Renouveler : %d sessions, attendu %d", n, SessionsParCompteMax)
	}
}

// Magasin plein : une session incomplète part d'abord, puis une session du
// compte le plus représenté ; jamais la session (même ancienne) d'un compte
// qui n'en a qu'une.
func TestEvictionPrefereLeCompteLePlusRepresente(t *testing.T) {
	m := NouveauMagasin()
	t0 := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	// L'admin : la session la moins récemment vue de toutes.
	admin := m.Creer(&Session{UtilisateurID: 1, Etape: EtapeComplet}, t0)
	// Une session « avant le code », plus récente.
	partielle := m.Creer(&Session{UtilisateurID: 7, Etape: EtapeCode}, t0.Add(time.Minute))
	// Le reste du magasin : des comptes de 19 sessions chacun.
	u := int64(100)
	for len(m.tout) < sessionsMax {
		for i := 0; i < SessionsParCompteMax-1 && len(m.tout) < sessionsMax; i++ {
			m.Creer(&Session{UtilisateurID: u, Etape: EtapeComplet}, t0.Add(time.Hour))
		}
		u++
	}
	m.Creer(&Session{UtilisateurID: 3, Etape: EtapeComplet}, t0.Add(2*time.Hour))
	if m.Lire(partielle) != nil {
		t.Error("la session incomplète aurait dû partir la première")
	}
	if m.Lire(admin) == nil {
		t.Fatal("la session de l'admin a été évincée")
	}
	// Plus de session incomplète : une session d'un compte à 19 sessions part.
	m.Creer(&Session{UtilisateurID: 4, Etape: EtapeComplet}, t0.Add(3*time.Hour))
	if m.Lire(admin) == nil {
		t.Fatal("la session de l'admin a été évincée (2)")
	}
	if len(m.tout) != sessionsMax {
		t.Errorf("magasin : %d sessions", len(m.tout))
	}
}

// Un changement de rôle ferme les sessions du compte (génération + 1) ; le
// même rôle redonné ne ferme rien.
func TestChangementDeRoleFermeLesSessions(t *testing.T) {
	ctx, _, maintenant := baseTest(t)
	db := dbTest
	if err := CreerUtilisateur(ctx, db, "lea", RoleLecture, "une autre phrase de passe", "test", "", maintenant()); err != nil {
		t.Fatal(err)
	}
	avant, _ := LireUtilisateur(ctx, db, "lea")
	if err := DefinirRole(ctx, db, "lea", RoleLecture, "test", "", maintenant()); err != nil {
		t.Fatal(err)
	}
	if u, _ := LireUtilisateur(ctx, db, "lea"); u.Generation != avant.Generation {
		t.Error("même rôle : sessions fermées pour rien")
	}
	if err := DefinirRole(ctx, db, "lea", RoleAdmin, "test", "", maintenant()); err != nil {
		t.Fatal(err)
	}
	if u, _ := LireUtilisateur(ctx, db, "lea"); u.Generation != avant.Generation+1 || u.Role != RoleAdmin {
		t.Errorf("promotion : génération %d → %d (rôle %s)", avant.Generation, u.Generation, u.Role)
	}
}
