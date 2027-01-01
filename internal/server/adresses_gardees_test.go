// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/base"
)

// Nettoyage au premier démarrage (SPEC § 304).
func TestNettoyerAdresses(t *testing.T) {
	ctx := context.Background()
	db, err := base.Ouvrir(filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := base.Migrer(ctx, db, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	ex := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	const cible = `https://u:SECRET@h/x?k=1\u0026t=SECRET`
	doc := `[{"nom":"Site","type":"http","cible":"` + cible + `","depuis":"serveur"}]`
	for i := 0; i < paquetAdresses+20; i++ { // plus d'un paquet
		ex(`INSERT INTO audit(le, qui, action, avant, apres) VALUES (1, 'admin', 'sondes', '[]', ?)`, doc)
	}
	ex(`INSERT INTO audit(le, qui, action, objet, apres) VALUES (1, 'admin', 'procedure', 'autre', 'https://wiki/?page=12')`)
	const etq = `{"alertname":"SondeEnEchec","cible":"https://u:SECRET@h/x?t=SECRET","sonde":"Site"}`
	ex(`INSERT INTO alertes(regle, etiquettes, gravite, etat, debut, resume, description, acquittee_par) VALUES ('SondeEnEchec', ?, 'critical', 'active', 1, 'en échec (https://u:SECRET@h/x?t=SECRET)', 'Voir https://u:SECRET@h/x?t=SECRET.', 'admin')`, etq)
	ex(`INSERT INTO alertes(regle, etiquettes, gravite, etat, debut, resume) VALUES ('Autre', '{"alertname":"Autre"}', 'info', 'resolue', 1, 'Voir https://wiki/?page=12')`)
	ex(`INSERT INTO envois(le, canal, groupe, gravite, type, statut, texte) VALUES (1, 'telegram', 'alertname=SondeEnEchec', 'critical', 'alerte', 'ok', '🔴 en échec (https://u:SECRET@h/x?t=SECRET)')`)

	n, err := nettoyerAdresses(ctx, db, time.Now())
	if err != nil || n != paquetAdresses+22 {
		t.Fatalf("%d lignes changées (%v), attendu %d", n, err, paquetAdresses+22)
	}
	lire := func(q string) (s string) {
		t.Helper()
		if err := db.QueryRow(q).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	if s := lire(`SELECT COUNT(*) FROM audit WHERE apres LIKE '%SECRET%' OR avant LIKE '%SECRET%'`); s != "0" {
		t.Errorf("audit : %s ligne(s) avec le secret", s)
	}
	if s := lire(`SELECT apres FROM audit WHERE id = 1`); s != strings.Replace(doc, cible, "https://h/x…", 1) {
		t.Errorf("audit abîmé : %s", s)
	}
	if s := lire(`SELECT resume || '|' || description || '|' || acquittee_par || '|' || etiquettes FROM alertes WHERE id = 1`); s != "en échec (https://h/x…)|Voir https://h/x….|admin|"+etq {
		t.Errorf("alerte : %s", s)
	}
	if s := lire(`SELECT texte FROM envois`); s != "🔴 en échec (https://h/x…)" {
		t.Errorf("envoi : %s", s)
	}
	// Sans rapport avec une sonde : pas touché.
	if s := lire(`SELECT apres FROM audit WHERE action = 'procedure'`) + lire(`SELECT resume FROM alertes WHERE id = 2`); s != "https://wiki/?page=12Voir https://wiki/?page=12" {
		t.Errorf("autres liens changés : %s", s)
	}
	// Une seule fois.
	ex(`UPDATE envois SET texte = 'https://h/?a=1'`)
	if n, err := nettoyerAdresses(ctx, db, time.Now()); n != 0 || err != nil {
		t.Errorf("refait : %d (%v)", n, err)
	}
}

// Secrets des réglages déjà gardés dans l'audit (SPEC § 313).
func TestNettoyerAudit(t *testing.T) {
	ctx := context.Background()
	db, err := base.Ouvrir(filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := base.Migrer(ctx, db, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	for _, l := range [][2]string{
		{"reglages_notifications", `{"mode":"actif","destinataires":[{"cible":"site:lyon","canal":"ntfy","adresse":"SECRET"},{"cible":"site:lyon","canal":"email","adresse":"a@example.org"}]}`},
		{"reglage_oidc", `{"client_id":"x","secret":"` + "chiffre:v1:" + `SECRET"}`},
		{"config_agent", `{"collecteur":{"snmp":[{"machine":"nas","communaute":"SECRET"}]}}`},
	} {
		if _, err := db.Exec(`INSERT INTO audit(le, qui, action, avant, apres) VALUES (1, 'admin', ?, '', ?)`, l[0], l[1]); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := nettoyerAdresses(ctx, db, time.Now()); err != nil || n != 3 {
		t.Fatalf("%d lignes (%v)", n, err)
	}
	var tout string
	if err := db.QueryRow(`SELECT group_concat(apres) FROM audit`).Scan(&tout); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(tout, "SECRET") || !strings.Contains(tout, "a@example.org") || !strings.Contains(tout, `"nas"`) {
		t.Errorf("audit : %s", tout)
	}
}

// Modèles personnels écrits entiers dans l'audit jusqu'à la 0.59 (SPEC § 592) :
// nettoyés même si les deux premiers nettoyages sont déjà faits.
func TestNettoyerAuditModeles(t *testing.T) {
	ctx := context.Background()
	db, err := base.Ouvrir(filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := base.Migrer(ctx, db, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if _, err := nettoyerAdresses(ctx, db, time.Now()); err != nil {
		t.Fatal(err)
	}
	for _, r := range []string{`DELETE FROM reglages WHERE cle = '` + cleModelesNettoyes + `'`,
		`INSERT INTO audit(le, qui, action, avant, apres) VALUES (1, 'admin', 'modele_perso', '{"cible":"https://h/x?t=SECRET"}', '{"cible":"https://h/y?t=SECRET"}')`} {
		if _, err := db.Exec(r); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := nettoyerAdresses(ctx, db, time.Now()); err != nil || n != 1 {
		t.Fatalf("%d ligne(s) changée(s) (%v), attendu 1", n, err)
	}
	var s string
	if err := db.QueryRow(`SELECT avant || apres FROM audit`).Scan(&s); err != nil || s != `{"cible":"https://h/x…"}{"cible":"https://h/y…"}` {
		t.Errorf("audit : %s (%v)", s, err)
	}
}
