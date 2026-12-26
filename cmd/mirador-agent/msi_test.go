// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const pemEssai = "-----BEGIN CERTIFICATE-----\nMIIB\n-----END CERTIFICATE-----\n"

// Installation par le MSI (SPEC § 170) : propriétés, fichier à côté du MSI,
// configuration gardée, contrôles.
func TestPreparerMSI(t *testing.T) {
	racine := t.TempDir()
	conf := filepath.Join(racine, "conf")
	etat := filepath.Join(conf, "donnees")
	partage := filepath.Join(racine, "partage")
	_ = os.MkdirAll(conf, 0o750)
	_ = os.MkdirAll(partage, 0o750)
	jeton := "mirador_enrol_" + strings.Repeat("a", 43)

	// Refus : pas de serveur, adresse http, jeton absent ou mal formé, nom invalide.
	for _, p := range []parametresMSI{
		{},
		{Serveur: "http://mirador.exemple", Jeton: jeton},
		{Serveur: "https://mirador.exemple"},
		{Serveur: "https://mirador.exemple", Jeton: "court"},
		{Serveur: "https://mirador.exemple", Jeton: jeton, Nom: "pas bon"},
		{Serveur: "https://mirador.exemple", Jeton: jeton, CA: filepath.Join(racine, "absent.pem")},
	} {
		if _, err := preparerMSI(p, conf, etat, "PC-01"); err == nil {
			t.Errorf("accepté à tort : %+v", p)
		}
	}

	// Propriétés : nom de l'ordinateur en minuscules, options.
	plan, err := preparerMSI(parametresMSI{Serveur: "https://mirador.exemple/", Jeton: jeton, Site: "siege", SansLogs: "1"}, conf, etat, "PC-01")
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range []string{"MIRADOR_NOM=pc-01\n", "MIRADOR_SITE=siege\n", "MIRADOR_SERVEUR=https://mirador.exemple\n", "MIRADOR_JOURNAL=non\n", "MIRADOR_METRIQUES=oui\n"} {
		if !strings.Contains(plan.conf, l) {
			t.Errorf("agent.conf sans %q :\n%s", l, plan.conf)
		}
	}
	if strings.Contains(plan.conf, jeton) || strings.Contains(plan.conf, "MIRADOR_CA") {
		t.Errorf("agent.conf :\n%s", plan.conf)
	}
	if err := plan.ecrire(conf, etat); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(etat, "jeton")); strings.TrimSpace(string(b)) != jeton {
		t.Fatalf("jeton : %q", b)
	}

	// Mise à jour du MSI sans propriété : configuration gardée.
	if plan, err := preparerMSI(parametresMSI{Source: filepath.Join(partage, "mirador-agent.msi")}, conf, etat, "PC-01"); err != nil || !plan.garder {
		t.Fatalf("mise à jour : %+v %v", plan, err)
	}

	// GPO : réglages et autorité à côté du MSI (BOM du Bloc-notes, CA relative).
	_ = os.WriteFile(filepath.Join(partage, "ca.pem"), []byte(pemEssai), 0o644)
	_ = os.WriteFile(filepath.Join(partage, FichierDeploiement), []byte("\uFEFF# déploiement\r\nMIRADOR_SERVEUR=https://mirador.exemple:8443\r\nMIRADOR_JETON="+jeton+"\r\nMIRADOR_ENV=poste\r\nMIRADOR_CA=ca.pem\r\nMIRADOR_PROXY=http://proxy.lan:3128\r\nMIRADOR_METRIQUES=non\r\n"), 0o644)
	_ = os.WriteFile(filepath.Join(etat, "token"), []byte("mirador_x\n"), 0o600) // déjà enrôlée
	plan, err = preparerMSI(parametresMSI{Source: filepath.Join(partage, "mirador-agent.msi")}, conf, etat, "PC-02")
	if err != nil {
		t.Fatal(err)
	}
	// Journaux : le choix en place (non) est gardé, le fichier n'en dit rien
	// (revue du 25/12, comme les scripts).
	for _, l := range []string{"MIRADOR_NOM=pc-01\n", "MIRADOR_ENV=poste\n", "MIRADOR_SITE=siege\n", "MIRADOR_SERVEUR=https://mirador.exemple:8443\n",
		"MIRADOR_CA=" + filepath.Join(conf, "ca.pem") + "\n", "MIRADOR_METRIQUES=non\n", "MIRADOR_JOURNAL=non\n", "MIRADOR_PROXY=http://proxy.lan:3128\n"} {
		if !strings.Contains(plan.conf, l) {
			t.Errorf("GPO : agent.conf sans %q :\n%s", l, plan.conf)
		}
	}
	if plan.jeton != "" || string(plan.ca) != pemEssai {
		t.Fatalf("GPO : jeton %q (token déjà là), ca %q", plan.jeton, plan.ca)
	}
	if err := plan.ecrire(conf, etat); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(conf, "ca.pem")); string(b) != pemEssai {
		t.Fatal("ca.pem non copiée")
	}
	// Réinstallation suivante sans CA : celle en place est gardée.
	plan, err = preparerMSI(parametresMSI{Serveur: "https://mirador.exemple", Jeton: jeton}, conf, etat, "PC-02")
	if err != nil || !strings.Contains(plan.conf, "MIRADOR_CA=") || plan.ca != nil {
		t.Fatalf("CA gardée : %v\n%s", err, plan.conf)
	}
	// Proxy (SPEC § 174) : gardé lui aussi ; une forme invalide (saut de
	// ligne : une clé de plus dans agent.conf) est refusée.
	if !strings.Contains(plan.conf, "MIRADOR_PROXY=http://proxy.lan:3128\n") {
		t.Fatalf("proxy non gardé :\n%s", plan.conf)
	}
	for _, mauvais := range []string{"http://proxy.lan:3128\nMIRADOR_MAJ_AUTO=oui", "ftp://proxy:21", "proxy.lan:3128"} {
		if _, err := preparerMSI(parametresMSI{Serveur: "https://mirador.exemple", Jeton: jeton, Proxy: mauvais}, conf, etat, "PC-02"); err == nil {
			t.Errorf("proxy %q accepté", mauvais)
		}
	}
}

// Le paquet MSI lance « -msi » : hors Windows, refus propre.
func TestLancerMSIHorsWindows(t *testing.T) {
	var so, se strings.Builder
	if code := lancer([]string{"-msi", "-option-inconnue"}, &so, &se); code != 2 {
		t.Fatalf("option inconnue : %d %s", code, se.String())
	}
}

// Identifiant calculé comme Windows : celui, connu, de TrustedInstaller.
func TestSidService(t *testing.T) {
	if s := sidService("TrustedInstaller"); s != "S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464" {
		t.Errorf("sidService : %s", s)
	}
}
