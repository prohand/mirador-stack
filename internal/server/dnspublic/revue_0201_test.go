// SPDX-License-Identifier: GPL-3.0-or-later

package dnspublic

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"path/filepath"
	"testing"
	"time"

	"mirador-stack/internal/server/base"
)

// Serveurs de mails sans réponse du DNS une fois : Mirador croyait que le
// domaine ne recevait rien, et conseillait de refuser tous ses mails.
func TestMXMuetPasDeMauvaisConseil(t *testing.T) {
	const d = "example.org"
	f := &fauxDNS{noms: map[string][]string{"mx:" + d: {"mail.example.org."}}}
	s := &Suivi{DNS: f}
	t0 := time.Now()
	lire := func(avant Domaine, dt time.Duration) Domaine {
		x, _ := s.domaine(t.Context(), d, Cle{}, avant, t0.Add(dt)).garder(avant, t0.Add(dt))
		return x
	}
	conseils := func(x Domaine) string {
		a, _ := x.Proposer(d, "SPF", Cle{})
		b, _ := x.Proposer(d, "DMARC", Cle{})
		return a.Valeur + " | " + b.Valeur
	}
	avant := lire(Domaine{}, 0)
	bon := conseils(avant)
	f.noms["mx:"+d] = []string{"panne"}
	muet := lire(avant, time.Hour)
	if !muet.Recoit || conseils(muet) != bon {
		t.Errorf("reçoit %v ; %q, attendu %q", muet.Recoit, conseils(muet), bon)
	}
	// Jamais lu : on ne sait pas, donc pas de « -all » ni de « reject ».
	if x := lire(Domaine{}, 0); conseils(x) != " | v=DMARC1; p=none; rua=mailto:postmaster@example.org" {
		t.Errorf("jamais lu : %q", conseils(x))
	}
	// Réponse claire « aucun serveur » : le conseil reste possible, et reste
	// si le DNS se tait ensuite.
	delete(f.noms, "mx:"+d)
	sans := lire(avant, 2*time.Hour)
	const ferme = "v=spf1 -all | v=DMARC1; p=reject"
	if sans.Recoit || conseils(sans) != ferme {
		t.Errorf("sans messagerie : %v %q", sans.Recoit, conseils(sans))
	}
	f.noms["mx:"+d] = []string{"panne"}
	if x := lire(sans, 3*time.Hour); conseils(x) != ferme {
		t.Errorf("sans messagerie, puis muet : %q", conseils(x))
	}
}

// Connexion coupée juste après la bannière : ce n'est pas un serveur sans
// chiffrement.
func TestServeurMailQuiCoupe(t *testing.T) {
	repondre := ""
	s := &Suivi{DNS: &fauxDNS{}, Port: func(context.Context, string, string) (net.Conn, error) {
		ici, la := net.Pipe()
		go func() {
			defer la.Close()
			fmt.Fprint(la, "220 mx ESMTP\r\n")
			b := make([]byte, 100)
			for range 2 {
				if _, err := la.Read(b); err != nil || repondre == "" {
					return
				}
				fmt.Fprint(la, repondre)
			}
		}()
		return ici, nil
	}}
	for _, x := range [][2]string{{"", portMuet}, {"421 trop de connexions\r\n", portMuet}, {"250 mx\r\n", "ne propose pas de chiffrement"}} {
		repondre = x[0]
		if c := s.certificat(t.Context(), "mail.example.org", "25", time.Now()); c.Texte != x[1] {
			t.Errorf("réponse %q : %q, attendu %q", x[0], c.Texte, x[1])
		}
	}
}

// Plus de domaines que la limite : tout le DNS était relu à chaque passage.
func TestTropDeDomainesPasDeRelecture(t *testing.T) {
	ctx, dossier := t.Context(), t.TempDir()
	db, err := base.Ouvrir(filepath.Join(dossier, "mirador.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := base.Migrer(ctx, db, filepath.Join(dossier, "copies")); err != nil {
		t.Fatal(err)
	}
	f, mail := &fauxDNS{noms: map[string][]string{}}, map[string]Cle{}
	for i := range 2*MaxDomaines + 20 {
		mail[fmt.Sprintf("d%03d.example.org", i)] = Cle{}
	}
	s := &Suivi{DB: db, Journal: slog.New(slog.DiscardHandler), DNS: f, Adresses: func(context.Context) ([]string, error) { return nil, nil },
		Messagerie: func(context.Context) map[string]Cle { return mail }, Serveurs: func(context.Context) []string { return []string{"mail.example.org"} }}
	t0 := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	if err := s.Tour(ctx, t0, true); err != nil {
		t.Fatal(err)
	}
	f.n = 0
	if err := s.Tour(ctx, t0.Add(10*time.Minute), false); err != nil {
		t.Fatal(err)
	}
	if f.n > 0 {
		t.Errorf("%d questions au DNS, 10 min après", f.n)
	}
	if l, cles, _ := s.Domaines(ctx); len(l) != 2*MaxDomaines || len(cles) != len(l) {
		t.Errorf("%d domaines, %d clés", len(l), len(cles))
	}
}

// Nom surveillé avant d'avoir une adresse : sa première adresse n'est pas un
// détournement. Un nom retiré puis revenu ailleurs, ou un alias repris, si.
func TestPremiereAdressePasUnDetournement(t *testing.T) {
	const n = "cloud.example.org"
	f := &fauxDNS{noms: map[string][]string{}}
	perdu := false
	s := &Suivi{DNS: f, Alias: func(context.Context, string) (string, bool, error) {
		if perdu {
			return "parti.example", true, nil
		}
		return "", false, nil
	}}
	t0 := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	var r Domaine
	tour := func(jour int, adresses ...string) int {
		f.noms[n] = adresses
		h, c, _ := s.hotes(t.Context(), []nomHote{{n, true}}, r, false, t0.AddDate(0, 0, jour))
		r = Domaine{Hotes: h, Changements: append(r.Changements, c...)}
		return len(r.Detournes(func(string) bool { return false }))
	}
	if tour(0) != 0 || tour(1, "203.0.113.7") != 0 || len(r.Changements) != 0 {
		t.Errorf("première adresse signalée : %+v", r.Changements)
	}
	if tour(2) != 0 || tour(3, "198.51.100.1") != 1 {
		t.Errorf("retiré puis revenu ailleurs : pas signalé : %+v", r.Changements)
	}
	r, perdu = Domaine{}, true
	tour(4)
	perdu = false
	if tour(5, "198.51.100.1") != 1 {
		t.Errorf("alias perdu puis repris : pas signalé : %+v", r)
	}
}
