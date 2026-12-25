// SPDX-License-Identifier: GPL-3.0-or-later

package notif

import (
	"strings"
	"testing"
	"time"
)

// n° 2 : un silence posé sur une alerte (page, bouton Telegram, action de
// groupe) taisait aussi les autres alertes de la même règle sur la machine,
// ou toutes les applications. Il doit viser l'objet précis, et continuer de
// couvrir la même alerte quand elle revient avec une autre valeur.
func TestSilenceViseLAlerte(t *testing.T) {
	t0 := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		nom, regle     string
		visee          []string
		revient, autre []string // la même plus tard (couverte) ; une autre (pas couverte)
		instance       string
	}{
		{"sonde", "SondeEnEchec", []string{"sonde", "Site A", "type", "http", "cible", "https://a.exemple.org"},
			[]string{"sonde", "Site A", "type", "http", "cible", "https://a.exemple.org/etat"},
			[]string{"sonde", "Site B", "type", "http", "cible", "https://b.exemple.org"}, "collecteur"},
		{"application", "ApplicationEnPanne", []string{"service", "Photos"}, []string{"service", "Photos"}, []string{"service", "Courriel"}, ""},
		{"tâche", "TacheEnEchec", []string{"source", "systemd", "tache", "sauve"}, []string{"source", "systemd", "tache", "sauve"},
			[]string{"source", "systemd", "tache", "purge"}, "srv1"},
		{"adresse", "SuiteSuspecte", []string{"adresse", "203.0.113.5", "utilisateur", "root", "raison", "liste", "detail", "ssh"},
			[]string{"adresse", "203.0.113.5", "utilisateur", "root", "raison", "liste, heure", "detail", "ssh, sudo"},
			[]string{"adresse", "203.0.113.9", "utilisateur", "root", "raison", "liste", "detail", "ssh"}, "srv1"},
		{"compte modifié : le détail seul la reconnaît", "CompteModifie", []string{"detail", "compte alice ajouté"},
			[]string{"detail", "compte alice ajouté"}, []string{"detail", "compte intrus ajouté"}, "srv1"},
		{"mise à jour ratée", "MiseAJourAgentEchouee", []string{"version", "1.2.3"}, []string{"version", "1.2.4"}, nil, "srv1"},
		{"webhook", "WebhookEntrantCritique", []string{"webhook", "Grafana", "cle", "k1", "titre", "3 erreurs", "gravite", "critical", "job", "mirador"},
			[]string{"webhook", "Grafana", "cle", "k1", "titre", "5 erreurs", "gravite", "critical", "job", "mirador"},
			[]string{"webhook", "Grafana", "cle", "k2", "titre", "3 erreurs", "gravite", "critical", "job", "mirador"}, "srv1"},
		{"port de commutateur", "LienPlusLent", []string{"ifName", "Gi0/1", "ifIndex", "3", "job", "snmp", "site", "lyon"},
			[]string{"ifName", "Gi0/1", "ifIndex", "7", "job", "snmp", "site", "paris"},
			[]string{"ifName", "Gi0/2", "ifIndex", "4", "job", "snmp", "site", "lyon"}, "sw1"},
		{"site web", "TraficWebErreurs", []string{"site", "a.exemple.org", "serveur", "nginx"}, []string{"site", "a.exemple.org", "serveur", "nginx"},
			[]string{"site", "b.exemple.org", "serveur", "nginx"}, "web1"},
		{"disque", "DisquePlein", []string{"mountpoint", "/", "device", "sda1"}, []string{"mountpoint", "/", "device", "sda1"},
			[]string{"mountpoint", "/home", "device", "sda2"}, "srv1"},
	} {
		a := alerte(1, c.regle, "warning", c.instance, t0, c.visee...)
		sel := SelecteurAlerte(&a)
		fs, err := LireSelecteur(sel)
		if err != nil {
			t.Fatalf("%s : %v", c.nom, err)
		}
		if !correspond(fs, a.Etiquettes) {
			t.Errorf("%s : %s ne couvre pas l'alerte", c.nom, sel)
		}
		if b := alerte(2, c.regle, "critical", c.instance, t0, c.revient...); !correspond(fs, b.Etiquettes) {
			t.Errorf("%s : %s ne couvre plus la même alerte revenue (%s)", c.nom, sel, b.Etiquettes)
		}
		if c.autre == nil {
			continue
		}
		if b := alerte(3, c.regle, "warning", c.instance, t0, c.autre...); correspond(fs, b.Etiquettes) {
			t.Errorf("%s : %s tait aussi %s", c.nom, sel, b.Etiquettes)
		}
	}
}

// n° 2 : une adresse avec identifiants ou jeton n'est jamais écrite dans un
// silence, qui vise quand même ce seul test ; une étiquette énorme ne le
// fait pas refuser.
func TestSilenceSansSecret(t *testing.T) {
	t0 := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	check := func(cible, nom string) (string, func(cible, nom string) bool) {
		a := alerte(1, "SiteInjoignable", "critical", "web1", t0, "type", "web", "cible", cible, "nom", nom)
		sel := SelecteurAlerte(&a)
		fs, err := LireSelecteur(sel)
		if err != nil {
			t.Fatal(err)
		}
		return sel, func(cible, nom string) bool {
			b := alerte(2, "SiteInjoignable", "critical", "web1", t0, "type", "web", "cible", cible, "nom", nom)
			return correspond(fs, b.Etiquettes)
		}
	}
	sel, couvre := check("https://moi:pass-invente@a.exemple.org/etat?cle=jeton-invente", "moi:pass-invente@a.exemple.org/etat_cle_jeton-invente")
	if strings.Contains(sel, "invente") || strings.Contains(sel, "moi") {
		t.Errorf("secret dans le silence : %s", sel)
	}
	if !couvre("https://moi:pass-invente@a.exemple.org/etat?cle=jeton-invente", "x") || couvre("https://b.exemple.org/etat", "b.exemple.org/etat") {
		t.Errorf("mauvaise cible : %s", sel)
	}
	a := alerte(1, "X", "warning", "srv1", t0, "nom", "court", "zone", strings.Repeat("z", TailleMaxSelecteur))
	if _, err := LireSelecteur(SelecteurAlerte(&a)); err != nil {
		t.Errorf("étiquette énorme : %v", err)
	}
}
