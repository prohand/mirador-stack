// SPDX-License-Identifier: GPL-3.0-or-later

package certsyslog

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// Nom du certificat changé : le premier passage voyait encore l'ancienne
// demande, notait un échec, et la bonne demande attendait 6 h.
func TestNomDuCertificatChange(t *testing.T) {
	ctx, db, t0 := t.Context(), baseTest(t), time.Now()
	nom, appels, h := "ancien.exemple.org", 0, t0
	g := &Gestionnaire{DB: db, Maintenant: func() time.Time { return h },
		Emetteur: emetteurFn(func(context.Context, string, []byte) (string, error) { appels++; return "", errors.New("refusé") }),
		NomDe:    func(context.Context, int64) (string, error) { return nom, nil }}
	demander := func(pour string) {
		t.Helper()
		csr, _ := csrTest(t, pour)
		if err := NoterCSR(ctx, db, 7, csr, h); err != nil {
			t.Fatal(err)
		}
	}
	demander(nom)
	g.Passer(ctx)
	if appels != 1 {
		t.Fatalf("%d appels", appels)
	}
	nom = "nouveau.exemple.org"
	for range 3 {
		h = h.Add(time.Minute)
		g.Passer(ctx)
	}
	if e, _ := LireEtat(ctx, db, 7); appels != 1 || !strings.Contains(e.Erreur, "ancien.exemple.org") {
		t.Errorf("ancienne demande : %d appels, erreur %q", appels, e.Erreur)
	}
	demander(nom)
	h = h.Add(time.Minute)
	g.Passer(ctx)
	if appels != 2 {
		t.Errorf("la bonne demande attend : %d appels", appels)
	}
	// Même nom, demande refaite à chaque démarrage : l'attente reste.
	for range 20 {
		h = h.Add(time.Minute)
		demander(nom)
		g.Passer(ctx)
	}
	if appels != 2 {
		t.Errorf("collecteur qui redémarre en boucle : %d appels à l'émetteur", appels)
	}
	h = h.Add(AttenteApresEchec)
	if g.Passer(ctx); appels != 3 {
		t.Errorf("après 6 h : %d appels", appels)
	}
}

// Base d'avant la correction : l'échec noté pour l'ancien nom n'est pas gardé.
func TestNomChangeEchecDejaNote(t *testing.T) {
	ctx, db, t0 := t.Context(), baseTest(t), time.Now()
	csr, _ := csrTest(t, "ancien.exemple.org")
	_ = NoterCSR(ctx, db, 7, csr, t0)
	if _, err := db.Exec(`UPDATE certificats_syslog SET essai_le = ?, erreur = 'x'`, t0.Unix()); err != nil {
		t.Fatal(err)
	}
	csr, _ = csrTest(t, "nouveau.exemple.org")
	_ = NoterCSR(ctx, db, 7, csr, t0)
	if e, _ := LireEtat(ctx, db, 7); e.EssaiLe != 0 || e.Erreur != "" {
		t.Errorf("%+v", e)
	}
}

// CSC qui n'annonce jamais la fin du retrait : la démarche se termine.
func TestNettoyageDNSSansFin(t *testing.T) {
	p, d := pasCSC, delaiNettoyage
	pasCSC, delaiNettoyage = time.Millisecond, 200*time.Millisecond
	t.Cleanup(func() { pasCSC, delaiNettoyage = p, d })
	retraits := 0
	csc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c := map[string]any{"status": "COMPLETED"}
		if r.Method == http.MethodPost {
			var x struct{ Edits []struct{ Action string } }
			_ = json.NewDecoder(r.Body).Decode(&x)
			id := "pose"
			if len(x.Edits) == 1 && x.Edits[0].Action == "PURGE" {
				retraits++
				id = "retrait"
			}
			w.WriteHeader(http.StatusCreated)
			c = map[string]any{"status": "SUCCESS", "links": map[string]string{"status": "https://x/zones/edits/status/" + id}}
		} else if strings.HasSuffix(r.URL.Path, "/retrait") {
			c["status"] = "PROPAGATING"
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"content": c})
	}))
	t.Cleanup(csc.Close)
	faux, db := nouveauFauxACME(t, func() string { return "" }), baseTest(t)
	if err := DefinirReglages(t.Context(), db, cleServeur, Saisie{Fournisseur: "csc", Domaine: "exemple.org", Annuaire: faux.srv.URL + "/dir",
		Identifiants: map[string]string{"cle_api": "a", "jeton": "b"}}, "admin", time.Now()); err != nil {
		t.Fatal(err)
	}
	pem, _ := csrTest(t, "syslog.exemple.org")
	req, _ := LireCSR(pem)
	a := &ACME{DB: db, Cle: cleServeur, BasesDNS: map[string]string{"csc": csc.URL}, ClientDNS: csc.Client(), Client: faux.srv.Client(), Attente: time.Millisecond}
	fini := make(chan error, 1)
	go func() { _, err := a.Obtenir(t.Context(), "syslog.exemple.org", req.Raw); fini <- err }()
	select {
	case <-fini:
	case <-time.After(15 * time.Second):
		t.Fatal("la démarche ne finit jamais")
	}
	if retraits == 0 {
		t.Error("TXT du défi pas retiré")
	}
}
