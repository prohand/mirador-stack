// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"encoding/json"
	"net/http"
	"net/netip"
	"testing"
	"time"

	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/traficweb"
)

// Classements horaires du trafic web (SPEC § 219, lot 3) : reçus,
// vérifiés, rangés ; rien gardé si le module est coupé ou la machine
// exclue.
func TestRecevoirHeuresWeb(t *testing.T) {
	b := nouveauBanc(t)
	b.f.opt.Pays = func() func(netip.Addr) string {
		return func(a netip.Addr) string {
			if netip.MustParsePrefix("198.51.100.0/24").Contains(a) {
				return "FR"
			}
			return ""
		}
	}
	token, _ := TokenManuel(ctx, b.db, "web1", "admin", t0)
	id := idMachine(t, b, "web1")
	heure := t0.Add(-time.Hour).Unix() // heure finie
	envoi := func(h int64, pays bool) protocole.TraficWebHeure {
		return protocole.TraficWebHeure{Heure: h, Sites: []protocole.TraficWebHeureSite{{Site: "a.example.org", Serveur: "nginx", Requetes: 10,
			Clients: []protocole.DirectCompte{{Nom: "198.51.100.7", N: 10}}, Codes: []protocole.DirectCompte{{Nom: "200", N: 10}}, PaysSeulement: pays}}}
	}
	envoyer := func(h protocole.TraficWebHeure) int {
		corps, _ := json.Marshal(h)
		return b.requete(http.MethodPost, protocole.CheminTraficWebHeure, token, corps, "").Code
	}
	lire := func() traficweb.ClassementsPeriode {
		c, err := traficweb.LireHeures(ctx, b.db, t0.Add(-48*time.Hour), t0, traficweb.FiltreHeures{}, 10)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	// Module décoché (par défaut) : accepté, rien gardé.
	if code := envoyer(envoi(heure, false)); code != http.StatusNoContent {
		t.Fatalf("module coupé : HTTP %d", code)
	}
	if !lire().Vide() {
		t.Fatal("rangé alors que le module est coupé")
	}
	if _, err := b.db.Exec(`INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES ('modules', '{"actifs":["trafic_web"]}', 0, 'test')`); err != nil {
		t.Fatal(err)
	}
	if code := envoyer(envoi(heure, false)); code != http.StatusNoContent {
		t.Fatalf("classements : HTTP %d", code)
	}
	c := lire()
	if c.Requetes != 10 || len(c.Listes[traficweb.ListeClients]) != 1 || len(c.Listes[traficweb.ListePays]) != 1 || c.Listes[traficweb.ListePays][0].Nom != "FR" {
		t.Fatalf("rangé : %+v", c)
	}
	// Refus : heure en cours, trop vieille, pas ronde, corps invalide,
	// champ inconnu, sans token.
	for nom, h := range map[string]int64{"en cours": t0.Unix(), "trop vieille": t0.Add(-30 * time.Hour).Unix(), "pas ronde": heure + 60} {
		if code := envoyer(envoi(h, false)); code != http.StatusBadRequest {
			t.Errorf("%s : HTTP %d", nom, code)
		}
	}
	mauvais := envoi(heure, false)
	mauvais.Sites[0].Clients[0].Nom = "<script>"
	if code := envoyer(mauvais); code != http.StatusBadRequest {
		t.Errorf("client pas une adresse : HTTP %d", code)
	}
	if w := b.requete(http.MethodPost, protocole.CheminTraficWebHeure, token, []byte(`{"heure":3600,"sites":[],"x":1}`), ""); w.Code != http.StatusBadRequest {
		t.Errorf("champ inconnu : %d", w.Code)
	}
	if w := b.requete(http.MethodPost, protocole.CheminTraficWebHeure, "", []byte(`{}`), ""); w.Code != http.StatusUnauthorized {
		t.Errorf("sans token : %d", w.Code)
	}
	// Réglage « adresses non gardées » côté serveur : clients jamais
	// gardés, même si l'agent (pas encore à jour de sa configuration) les
	// envoie.
	if _, err := b.db.Exec(`INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES ('trafic_web', ?, 0, 'test')`,
		`{"adresses":"aucune"}`); err != nil {
		t.Fatal(err)
	}
	if r, err := traficweb.Lire(ctx, b.db); err != nil || r.Adresses != traficweb.AdressesAucune {
		t.Fatalf("réglage : %+v %v", r, err)
	}
	if code := envoyer(envoi(heure-3600, false)); code != http.StatusNoContent {
		t.Fatalf("HTTP %d", code)
	}
	if c := lire(); c.Requetes != 20 || len(c.Listes[traficweb.ListeClients]) != 1 || c.Listes[traficweb.ListeClients][0].N != 10 {
		t.Fatalf("adresses non gardées : %+v", c.Listes[traficweb.ListeClients])
	}
	// Machine exclue : rien gardé.
	if _, err := b.db.Exec(`UPDATE reglages SET valeur = ? WHERE cle = 'trafic_web'`, `{"machines_exclues":[`+itoa(id)+`]}`); err != nil {
		t.Fatal(err)
	}
	if code := envoyer(envoi(heure-2*3600, false)); code != http.StatusNoContent {
		t.Fatalf("HTTP %d", code)
	}
	if c := lire(); c.Requetes != 20 {
		t.Fatalf("machine exclue rangée : %+v", c)
	}
}
