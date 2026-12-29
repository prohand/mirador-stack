// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"fmt"
	"html"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/stockage"
	"mirador-stack/internal/server/stockage/journaux"
)

// Une alerte venue d'un journal mène à ses lignes dans la page Logs (SPEC § 425).
func TestLogsDeLAlerte(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "web1", "web2")
	m := b.h.maintenant()
	jx, err := journaux.Ouvrir(journaux.Options{Dossier: t.TempDir(), Maintenant: b.h.maintenant})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = jx.Fermer() })
	b.c.opt.Logs = jx
	ligne := func(il time.Duration, hote, conteneur, msg string) stockage.Ligne {
		return stockage.Ligne{T: m.Add(-il).UnixMilli(), Msg: msg, Champs: map[string]string{"host": hote, "job": "docker", "container": conteneur}}
	}
	if err := jx.Ecrire(context.Background(), []stockage.Ligne{
		ligne(50*time.Minute, "web1", "nginx", `198.51.100.9 "GET /.env" 404`), // avant l'alerte : c'est elle qui compte
		ligne(5*time.Hour, "web1", "nginx", `198.51.100.9 "GET /trop-vieux" 404`),
		ligne(20*time.Minute, "web2", "nginx", `198.51.100.9 "GET /autre-machine" 404`),
		ligne(25*time.Minute, "web1", "appli", "paiement refusé"),
		ligne(30*time.Minute, "web1", "", "Connection closed by invalid user admin 198.51.100.7 port 4022 [preauth]"),
		ligne(30*time.Minute, "web1", "", "Accepted publickey for root from 192.0.2.1 port 5022 ssh2"),
		ligne(26*time.Hour, "web1", "", "Connection closed by invalid user trop-vieux 198.51.100.7 port 4022 [preauth]"),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.c.db.Exec(`INSERT INTO alertes_logs(nom, requete, seuil, minutes, gravite, actif, par, modifie_le) VALUES ('Paiements', 'q=paiement', 1, 5, 'warning', 1, 'web:admin', 0)`); err != nil {
		t.Fatal(err)
	}
	c, _ := b.premierAdmin("admin", mdpAdmin)
	page := func(regle, etiquettes string) string {
		r, err := b.c.db.Exec(`INSERT INTO alertes(regle, etiquettes, gravite, etat, debut, active_le) VALUES (?1, ?2, 'info', 'active', ?3, ?3)`,
			regle, etiquettes, m.Add(-20*time.Minute).UnixMilli())
		if err != nil {
			t.Fatal(err)
		}
		id, _ := r.LastInsertId()
		_, x, _ := b.get(c, fmt.Sprintf("/alerts/%d", id))
		return x
	}
	reLien := regexp.MustCompile(`href="(/logs\?[^"]*de=[^"]*)"`)
	for _, x := range []struct{ nom, regle, etiquettes, texte, attendu string }{
		{"attaques web", "AttaquesWeb", `{"instance":"web1","adresse":"198.51.100.9"}`, "Logs qui ont déclenché l", "/.env"},
		{"alerte sur les logs", "AlerteLogs", `{"instance":"web1","nom":"Paiements","duree":"5 min"}`, "Logs qui ont déclenché l", "paiement"},
		{"attaque SSH", "SshAttaque", `{"instance":"web1"}`, "Connexions SSH ratées dans les logs", "port 4022"},
		{"attaque SSH lente", "SshAttaqueLente", `{"instance":"web1"}`, "Connexions SSH ratées dans les logs", "port 4022"},
	} {
		p := page(x.regle, x.etiquettes)
		l := reLien.FindStringSubmatch(p)
		if l == nil || !strings.Contains(p, x.texte) {
			t.Errorf("%s : pas de lien", x.nom)
			continue
		}
		code, logs, _ := b.get(c, html.UnescapeString(l[1]))
		if code != 200 || !strings.Contains(logs, x.attendu) || strings.Contains(logs, "trop-vieux") || strings.Contains(logs, "autre-machine") || strings.Contains(logs, "Accepted publickey") {
			t.Errorf("%s : lignes de %s", x.nom, l[1])
		}
		if v, _ := url.ParseQuery(strings.TrimPrefix(html.UnescapeString(l[1]), "/logs?")); v.Get("host") != "web1" {
			t.Errorf("%s : machine %q", x.nom, v.Get("host"))
		}
	}
	// Journal lu sur place : on le dit, sans lien vers une page vide.
	if p := page("AttaquesWeb", `{"instance":"web1","adresse":"203.0.113.50"}`); reLien.MatchString(p) || !strings.Contains(p, "Lignes d'origine absentes") {
		t.Error("aucune ligne gardée : mention absente, ou lien vers une page vide")
	}
	// Rien à voir avec un journal, règle supprimée, adresse illisible : rien.
	for _, x := range [][2]string{{"DisquePlein", `{"instance":"web1"}`}, {"PortSurInternet", `{"adresse":"198.51.100.9"}`},
		{"AlerteLogs", `{"instance":"web1","nom":"Supprimée"}`}, {"AttaquesWeb", `{"instance":"web1","adresse":"-"}`}, {"AttaquesWeb", `{"instance":"web1","adresse":"x\" y"}`}} {
		if p := page(x[0], x[1]); reLien.MatchString(p) || strings.Contains(p, "origine absentes") {
			t.Errorf("%v : lien vers les logs", x)
		}
	}
}
