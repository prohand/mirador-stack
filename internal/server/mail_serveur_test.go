// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"log/slog"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/base"
	"mirador-stack/internal/server/messagerie"
	"mirador-stack/internal/server/rapportsmail"
)

// Des serveurs de messagerie aux règles d'alerte (SPEC § 375 à 381) : chaque
// règle trouve sa série, avec les étiquettes qu'elle lit.
func TestSeriesMail(t *testing.T) {
	ctx, muet := t.Context(), slog.New(slog.DiscardHandler)
	db, err := base.Ouvrir(filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := base.Migrer(ctx, db, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	s := &Serveur{db: db, journal: muet}
	s.cfg.Donnees = t.TempDir()
	s.mail = s.ouvrirMessagerie(make([]byte, 32), muet)
	t.Cleanup(func() { _ = s.mail.Fermer() })
	dbr, err := base.Ouvrir(s.chemin("mail-rapports.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = dbr.Close() })
	s.rapports = &rapportsmail.Suivi{DB: dbr, Reglages: s.db, Cle: s.mail.Cle, Journal: muet, Domaines: func(context.Context) ([]string, error) { return []string{"example.org", "example.net"}, nil }}
	if err := s.rapports.Ouvrir(ctx); err != nil {
		t.Fatal(err)
	}
	lire := func() map[string][][]string {
		out := map[string][][]string{}
		(&interne{s: s}).ajoutsMail(ctx, time.Now(), func(nom string, _ float64, etq ...string) { out[nom] = append(out[nom], etq) })
		return out
	}
	if n := len(lire()); n > 0 {
		t.Error("séries sans rien de réglé :", n)
	}
	mailDemo(t, s)
	m := lire()
	if len(m["mirador_mail_joignable"]) != 2 {
		t.Error("deux serveurs attendus :", m["mirador_mail_joignable"])
	}
	if l := m["mirador_mail_suspect"]; len(l) != 1 || strings.Join(l[0], " ") != "compte bob@example.org adresse 192.0.2.77 serveur mail.example.org" {
		t.Error("mot de passe volé :", l)
	}
	if l := m["mirador_mail_attaque"]; len(l) != 1 || strings.Join(l[0], " ") != "serveur mail.example.org" {
		t.Error("attaque :", l)
	}
	if l := m["mirador_mail_transfert"]; len(l) != 1 || strings.Join(l[0], " ") != "compte bob@example.org vers bureau@archives.example serveur mail.example.org" {
		t.Error("nouveau transfert :", l)
	}
	re, vues := regexp.MustCompile(`^(?:max|min) by \(([^)]*)\) \((mirador_mail_\w+)\)`), 0
	for _, r := range alertes.ReglesMirador() {
		x := re.FindStringSubmatch(r.Expr)
		if x == nil {
			continue
		}
		vues++
		if x[2] == "mirador_mail_pic" || x[2] == "mirador_mail_dmarc_echecs" { // rien de tel dans la démonstration
			continue
		}
		if len(m[x[2]]) == 0 {
			t.Error(r.Nom, ": pas de série", x[2])
			continue
		}
		for _, e := range strings.Split(x[1], ", ") {
			if !slices.Contains(m[x[2]][0], e) {
				t.Errorf("%s : étiquette %s absente de %v", r.Nom, e, m[x[2]][0])
			}
		}
	}
	if vues != 12 {
		t.Error("règles de messagerie vues :", vues)
	}
}

// Serveur de messagerie muet : ses derniers chiffres restent, sinon « boîte
// pleine » et « file d'attente » étaient annoncées résolues (SPEC § 468).
func TestSeriesMailServeurMuet(t *testing.T) {
	e := messagerie.Etat{Nom: "mail", Essai: time.Now(), Le: time.Now(), Erreur: "refusé", NbDiffere: 12,
		Boites: []messagerie.Boite{{Adresse: "a@example.org", Pourcent: 97, Active: true}}}
	lire := func() map[string]float64 {
		m := map[string]float64{}
		chiffresServeurMail(e, func(nom string, v float64, _ ...string) { m[nom] = v })
		return m
	}
	if m := lire(); m["mirador_mail_joignable"] != 0 || m["mirador_mail_file_differes"] != 12 || m["mirador_mail_boite_ratio"] != 0.97 {
		t.Errorf("%v", m)
	}
	e.Le = time.Time{} // jamais lu : rien n'est inventé
	if m := lire(); len(m) != 1 {
		t.Errorf("%v", m)
	}
}
