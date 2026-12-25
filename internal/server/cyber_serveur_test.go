// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"log/slog"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/base"
	"mirador-stack/internal/server/changements"
	"mirador-stack/internal/server/cyber"
	"mirador-stack/internal/server/logalertes"
	"mirador-stack/internal/server/malveillants"
)

// Du signalement d'un agent aux séries des règles (SPEC § 352 à 358).
func TestSuiteCyber(t *testing.T) {
	muet, ctx := slog.New(slog.DiscardHandler), context.Background()
	db, err := base.Ouvrir(filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := base.Migrer(ctx, db, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	d := t.TempDir()
	if err := os.WriteFile(filepath.Join(d, "malveillants-a.txt"), []byte("203.0.113.0/24\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t0 := time.Now().Truncate(time.Second)
	s := &Serveur{db: db, journal: muet, evenements: &cyber.Evenements{DB: db, Journal: muet}, logAlertes: &logalertes.Suivi{},
		malveillants: &malveillants.Liste{Dossier: d, Client: http.DefaultClient, Journal: muet, Sources: []malveillants.Source{{Cle: "a", Nom: "Liste A", Sortie: true}}}}
	arret, stop := context.WithCancel(ctx)
	stop()
	s.malveillants.Boucle(arret, func() bool { return true }) // relit le fichier, sans rien télécharger
	if !s.malveillants.Actives() {
		t.Fatal("liste pas relue")
	}
	s.apresSSH(ctx, "vps", protocole.EvenementAgent{Objet: "203.0.113.7", Texte: "admin · publickey"}, t0)
	s.apresSSH(ctx, "vps", protocole.EvenementAgent{Objet: "192.168.1.5", Texte: "admin · publickey"}, t0) // locale
	s.apresSortie("fw", protocole.FluxBloque{IP: netip.MustParseAddr("203.0.113.9"), Proto: "tcp", Port: 443, N: 3, Source: netip.MustParseAddr("192.168.1.60")}, t0)
	s.apresSortie("fw", protocole.FluxBloque{IP: netip.MustParseAddr("198.51.100.9"), Proto: "tcp", Port: 443, N: 3}, t0)
	s.apresAttaquesWeb("web", []protocole.AttaqueWeb{{Genre: "sql", Site: "x.example", Chemin: "/", Code: 403, Client: "198.51.100.9", N: 80},
		{Genre: "fichier", Site: "x.example", Chemin: "/.env", Code: 200, Client: "198.51.100.9", N: 1, Servi: true}}, t0)
	if _, err := db.Exec(`INSERT INTO changements(machine, le, type, detail) VALUES ('vps', ?, ?, 'Compte créé : bob')`, t0.Add(time.Minute).Unix(), changements.Compte); err != nil {
		t.Fatal(err)
	}
	lire := func() map[string]string {
		out := map[string]string{}
		s.ajoutsCyber(ctx, t0.Add(2*time.Minute), func(nom string, _ float64, etq ...string) { out[nom] += strings.Join(etq, " ") + "|" })
		return out
	}
	m := lire()
	for nom, veut := range map[string]string{
		cyber.MetriqueSuite:     "instance vps adresse 203.0.113.7 utilisateur admin raison adresse malveillante connue detail Compte créé : bob|",
		cyber.MetriqueSortie:    "instance fw adresse 203.0.113.9 detail 192.168.1.60 → tcp/443 · Liste A|",
		cyber.MetriqueWebServi:  "instance web detail x.example/.env|",
		cyber.MetriqueWebRafale: "instance web adresse 198.51.100.9|",
	} {
		if m[nom] != veut {
			t.Errorf("%s : %q, attendu %q", nom, m[nom], veut)
		}
	}
	// « C'est moi » : la suite se ferme.
	if _, err := db.Exec(`INSERT INTO ssh_connues(prefixe, par, le) VALUES ('203.0.113.7/32', 'web:admin', 0)`); err != nil {
		t.Fatal(err)
	}
	if m = lire(); m[cyber.MetriqueSuite] != "" {
		t.Errorf("suite d'une adresse connue : %q", m[cyber.MetriqueSuite])
	}
}
