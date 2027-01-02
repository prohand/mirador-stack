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
	"mirador-stack/internal/server/attaques"
	"mirador-stack/internal/server/base"
	"mirador-stack/internal/server/changements"
	"mirador-stack/internal/server/crowdsec"
	"mirador-stack/internal/server/cyber"
	"mirador-stack/internal/server/fluxbloques"
	"mirador-stack/internal/server/logalertes"
	"mirador-stack/internal/server/malveillants"
	"mirador-stack/internal/server/messagerie"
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
	// Une attaque sur SSH (SPEC § 516).
	ssh, err := fluxbloques.NouveauxEchecsSSH(ctx, db, muet)
	if err != nil {
		t.Fatal(err)
	}
	s.flux = &fluxbloques.Flux{SSH: ssh}
	h := t0.Unix() / 3600 * 3600
	if _, err := db.Exec(`UPDATE ssh_heures SET heure = ?1 - 3*86400 WHERE machine = ''; INSERT INTO ssh_heures(heure, machine, n) VALUES (?1, 'vps', 300), (?1, 'web', 20)`, h); err != nil {
		t.Fatal(err)
	}
	if m = lire(); m[cyber.MetriqueSSH] != "instance vps|" {
		t.Errorf("attaque sur SSH : %q", m[cyber.MetriqueSSH])
	}
	if _, err := db.Exec(`WITH RECURSIVE k(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM k WHERE i < 130)
		INSERT INTO ssh_echecs(jour, ip, machine, n) SELECT ?, '45.1.1.' || i, 'web', 2 FROM k`, t0.Unix()/86400*86400); err != nil {
		t.Fatal(err)
	}
	if m = lire(); m[cyber.MetriqueSSHLente] != "instance web|" {
		t.Errorf("attaque lente : %q", m[cyber.MetriqueSSHLente])
	}
	// « C'est moi » : la suite se ferme.
	if _, err := db.Exec(`INSERT INTO ssh_connues(prefixe, par, le) VALUES ('203.0.113.7/32', 'web:admin', 0)`); err != nil {
		t.Fatal(err)
	}
	if m = lire(); m[cyber.MetriqueSuite] != "" {
		t.Errorf("suite d'une adresse connue : %q", m[cyber.MetriqueSuite])
	}
}

// Ce qui arrive au grand écran (SPEC § 510) : les essais reçus par un service,
// pas les balayages arrêtés par le pare-feu, ni ce qu'on a fait à la main.
func TestAttaquesDirectSources(t *testing.T) {
	t0 := time.Now()
	s := &Serveur{evenements: &cyber.Evenements{}, attaques: attaques.Nouveau(nil)}
	s.apresAttaquesWeb("web", []protocole.AttaqueWeb{{Genre: "sql", Site: "x.example", Chemin: "/", Code: 403, Client: "198.51.100.9", N: 80}, {Genre: "sql", Client: "192.168.1.4", N: 3}}, t0)
	s.apresRefusMail(messagerie.MotRefuse{Serveur: "Mailcow", IP: "198.51.100.10", Service: "smtp", Le: t0})
	alerte := func(id int64, scenario string, simulee bool) crowdsec.Alerte {
		return crowdsec.Alerte{ID: id, T: t0.Unix(), Fin: t0.Unix(), Scenario: scenario, Machine: "vps", Valeur: "198.51.100.11", Simulee: simulee, Bannie: true}
	}
	s.apresAlertesCrowdsec([]crowdsec.Alerte{alerte(1, "crowdsecurity/ssh-bf", false), alerte(2, "crowdsecurity/ssh-bf", true),
		alerte(3, "crowdsecurity/iptables-scan-multi_ports", false), alerte(4, "manual 'ban' from 'admin'", false), alerte(5, "mirador : bannie à la main", false), alerte(1, "crowdsecurity/ssh-bf", false)})
	l, _ := s.attaques.Depuis(0, 10)
	if len(l) != 3 || l[0].Genre != attaques.Web || l[0].N != 80 || l[1].Genre != attaques.Messagerie || l[2].Genre != attaques.CrowdSec || !l[2].Banni {
		t.Errorf("%+v", l)
	}
}
