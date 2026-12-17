// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/traficweb"
)

// Erreurs 5xx gardées 24 h (SPEC § 219.17) : la réponse dit toujours si
// le serveur les garde ; rien n'est rangé tant que le réglage est coupé.
func TestRecevoirErreursWeb(t *testing.T) {
	b := nouveauBanc(t)
	token, _ := TokenManuel(ctx, b.db, "web1", "admin", t0)
	envoyer := func(e protocole.TraficWebErreurs) (int, string) {
		corps, _ := json.Marshal(e)
		w := b.requete(http.MethodPost, protocole.CheminTraficWebErreurs, token, corps, "")
		return w.Code, w.Header().Get(protocole.EnteteWebErreurs)
	}
	ligne := func(dt time.Duration, client string) protocole.DirectLigne {
		return protocole.DirectLigne{T: t0.Add(dt).UnixMilli(), Site: "a.example.org", Methode: "GET", Chemin: "/api/x", Code: 502,
			Duree: 0.2, Octets: 120, Client: client, Logiciel: "Firefox"}
	}
	gardees := func() int {
		var n int
		if err := b.db.QueryRow(`SELECT count(*) FROM trafic_web_erreur`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	un := protocole.TraficWebErreurs{Lignes: []protocole.DirectLigne{ligne(-time.Minute, "198.51.100.7")}}
	// Module coupé, puis réglage coupé (défaut) : « 0 », rien gardé.
	if code, h := envoyer(un); code != http.StatusNoContent || h != "0" || gardees() != 0 {
		t.Fatalf("module coupé : HTTP %d, %q, %d", code, h, gardees())
	}
	if _, err := b.db.Exec(`INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES ('modules', '{"actifs":["trafic_web"]}', 0, 'test')`); err != nil {
		t.Fatal(err)
	}
	if code, h := envoyer(un); code != http.StatusNoContent || h != "0" || gardees() != 0 {
		t.Fatalf("réglage coupé : HTTP %d, %q, %d", code, h, gardees())
	}
	ecrire := func(r traficweb.Reglages) {
		brut, _ := json.Marshal(r)
		if _, err := b.db.Exec(`INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, ?, 0, 'test')
			ON CONFLICT(cle) DO UPDATE SET valeur = excluded.valeur`, traficweb.Cle, string(brut)); err != nil {
			t.Fatal(err)
		}
	}
	r := traficweb.Defaut()
	r.Erreurs24h = true
	ecrire(r)
	// Question (corps vide) : « 1 ».
	if code, h := envoyer(protocole.TraficWebErreurs{}); code != http.StatusNoContent || h != "1" {
		t.Fatalf("question : HTTP %d, %q", code, h)
	}
	// Lignes : rangées ; trop vieille ou dans le futur : ignorée.
	e := protocole.TraficWebErreurs{Lignes: []protocole.DirectLigne{ligne(-time.Minute, "198.51.100.7"), ligne(-25*time.Hour, "x"),
		ligne(time.Hour, "y")}, Perdues: 3}
	if code, h := envoyer(e); code != http.StatusNoContent || h != "1" || gardees() != 1 {
		t.Fatalf("rangées : HTTP %d, %q, %d", code, h, gardees())
	}
	ls, perdues, err := traficweb.ListerErreurs(ctx, b.db, 0, "", t0, 10, nil, nil)
	if err != nil || len(ls) != 1 || perdues != 3 || ls[0].Machine != "web1" || ls[0].Client != "198.51.100.7" || ls[0].Code != 502 {
		t.Fatalf("lues : %+v, %d, %v", ls, perdues, err)
	}
	// Adresses « masquées » côté serveur, agent pas encore à jour : masquées
	// à la réception (SPEC § 230.2).
	r.Adresses = traficweb.AdressesMasquees
	ecrire(r)
	envoyer(protocole.TraficWebErreurs{Lignes: []protocole.DirectLigne{ligne(-30*time.Second, "203.0.113.9")}})
	ls, _, _ = traficweb.ListerErreurs(ctx, b.db, 0, "", t0, 10, nil, nil)
	for _, l := range ls {
		if l.Client == "203.0.113.9" {
			t.Fatalf("adresse entière gardée en mode masqué : %+v", ls)
		}
	}
	// Adresses « aucune » : retirées à la réception.
	r.Adresses = traficweb.AdressesAucune
	ecrire(r)
	envoyer(un)
	ls, _, _ = traficweb.ListerErreurs(ctx, b.db, 0, "", t0, 10, nil, nil)
	if len(ls) != 3 || ls[0].Client != "" && ls[1].Client != "" {
		t.Fatalf("sans adresses : %+v", ls)
	}
	// Refus : code pas 5xx, trop de lignes, sans token.
	mauvais := un
	mauvais.Lignes = []protocole.DirectLigne{ligne(-time.Minute, "")}
	mauvais.Lignes[0].Code = 404
	if code, _ := envoyer(mauvais); code != http.StatusBadRequest {
		t.Errorf("404 accepté : HTTP %d", code)
	}
	trop := protocole.TraficWebErreurs{}
	for range protocole.ErreursWebLignes + 1 {
		trop.Lignes = append(trop.Lignes, ligne(-time.Minute, ""))
	}
	if code, _ := envoyer(trop); code != http.StatusBadRequest {
		t.Errorf("trop de lignes : HTTP %d", code)
	}
	if w := b.requete(http.MethodPost, protocole.CheminTraficWebErreurs, "", []byte(`{}`), ""); w.Code != http.StatusUnauthorized {
		t.Errorf("sans token : %d", w.Code)
	}
	// Détail coupé : « 0 », plus rien gardé.
	r.SansDetail = true
	ecrire(r)
	if code, h := envoyer(un); code != http.StatusNoContent || h != "0" {
		t.Fatalf("détail coupé : HTTP %d, %q", code, h)
	}
}
