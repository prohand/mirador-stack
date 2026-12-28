// SPDX-License-Identifier: GPL-3.0-or-later

package messagerie

import (
	"testing"
	"time"
)

// Transferts vers l'extérieur (SPEC § 479) : une semaine d'apprentissage, puis
// chaque nouvelle adresse une seule fois.
func TestTransferts(t *testing.T) {
	f, s, regler := banc(t)
	regler(Reglage{Adresse: "essai", Cle: cleEssai, Jours: 30})
	t0 := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	tri := func(q time.Time, boite, vers string) {
		f.rangement(q.Unix(), "lmtp("+boite+")<1><a>: sieve: msgid=<inconnu@example.com>: redirect action: forwarded to <"+vers+">")
	}
	tour := func(q time.Time, attendus, nouveaux int) []Transfert {
		t.Helper()
		if err := s.Tour(t.Context(), q, true); err != nil {
			t.Fatal(err)
		}
		tous, err := s.Transferts(t.Context(), q.AddDate(0, 0, -90), false)
		n, err2 := s.Transferts(t.Context(), q.Add(-24*time.Hour), true)
		if err != nil || err2 != nil || len(tous) != attendus || len(n) != nouveaux {
			t.Fatalf("%s : %+v %+v %v %v", q, tous, n, err, err2)
		}
		return n
	}
	jour := 24 * time.Hour
	tour(t0, 0, 0) // vos domaines sont connus
	tri(t0.Add(-time.Hour), "alice@example.org", "Alice@perso.example")
	tri(t0.Add(time.Minute), "alice@example.org", "bob@example.org") // à l'intérieur
	tour(t0.Add(2*time.Minute), 1, 0)
	tour(t0.Add(3*time.Minute), 1, 0)
	if l, _ := s.Transferts(t.Context(), t0.AddDate(0, 0, -1), false); l[0].N != 1 || l[0].Vers != "alice@perso.example" {
		t.Error("compté une fois :", l)
	}
	tri(t0.Add(8*jour), "alice@example.org", "alice@perso.example") // déjà connu
	tri(t0.Add(8*jour), "alice@example.org", "voleur@pirate.example")
	if l := tour(t0.Add(8*jour+time.Minute), 2, 1); l[0].Vers != "voleur@pirate.example" || l[0].Compte != "alice@example.org" {
		t.Error(l)
	}
	tri(t0.Add(10*jour), "alice@example.org", "voleur@pirate.example")
	tour(t0.Add(10*jour+time.Minute), 2, 0) // l'alerte ne revient pas
}

func TestGraphiques(t *testing.T) {
	_, s, _ := banc(t)
	const T, pas = 1_800_000_000, 3600
	if _, err := s.DB.Exec(`INSERT INTO lecture(cle, valeur) VALUES ('domaines', '{"example.org":{}}')`); err != nil {
		t.Fatal(err)
	}
	for i, x := range []struct {
		t                    int64
		sens, etat, de, vers string
		delai                float64
	}{
		{T, Recu, Livre, "a@loin.example", "alice@example.org", 1},
		{T + 1, Recu, Attente, "a@loin.example", "alice@example.org", 1},
		{T + 2, Recu, Spam, "a@pub.example", "alice@example.org", 1},
		{T + 3, Recu, Rejete, "a@pub.example", "alice@example.org", 0},
		{T + pas, Envoye, Livre, "alice@example.org", "b@Loin.example", 2},
		{T + pas, Envoye, Livre, "alice@example.org", "c@autre.example", 30},
		{T + pas, Interne, Livre, "alice@example.org", "bob@example.org", 1},
		{T - 1, Recu, Livre, "a@loin.example", "alice@example.org", 1},
		{T + 2*pas, Recu, Livre, "a@loin.example", "alice@example.org", 1},
	} {
		if _, err := s.DB.Exec(`INSERT INTO messages(id, t, sens, etat, expediteur, qid, msgid) VALUES (?, ?, ?, ?, ?, ?, ?)`, i+1, x.t, x.sens, x.etat, x.de, i, i); err != nil {
			t.Fatal(err)
		}
		if _, err := s.DB.Exec(`INSERT INTO destinataires(message, adresse, statut, delai, t) VALUES (?, ?, 'sent', ?, ?)`, i+1, x.vers, x.delai, x.t); err != nil {
			t.Fatal(err)
		}
	}
	v, err := s.Volumes(t.Context(), T, T+2*pas, pas)
	if err != nil || len(v) != 2 || v[0] != (Volume{Recus: 2, Indesirables: 1, Refuses: 1}) || v[1] != (Volume{Envoyes: 2, Internes: 1}) {
		t.Errorf("%+v %v", v, err)
	}
	d, err := s.Delais(t.Context(), T, T+2*pas, pas)
	if err != nil || len(d) != 2 || d[0].N != 0 || d[1] != (Delai{2, 2, 30}) {
		t.Errorf("%+v %v", d, err)
	}
	e, err := s.Echanges(t.Context(), time.Unix(T, 0), 10)
	if err != nil || len(e) != 2 || e[0] != (Echange{"loin.example", 2, 1}) || e[1] != (Echange{"autre.example", 0, 1}) {
		t.Errorf("%+v %v", e, err)
	}
	if n, err := s.Essais(t.Context(), T, T+2*pas, pas); err != nil || len(n) != 2 {
		t.Error(n, err)
	}
}
