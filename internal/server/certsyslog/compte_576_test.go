// SPDX-License-Identifier: GPL-3.0-or-later

package certsyslog

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"mirador-stack/internal/server/secrets"
)

// Compte ACME d'avant (clé P-256) : passe à P-384 sur le même compte, après le
// certificat ; un refus de l'autorité ne fait perdre ni l'un ni l'autre (SPEC § 576).
func TestCompteP384(t *testing.T) {
	ctx, db := context.Background(), baseTest(t)
	desec := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200) }))
	defer desec.Close()
	faux := nouveauFauxACME(t, func() string { return "x" })
	if err := DefinirReglages(ctx, db, cleServeur, Saisie{Fournisseur: "desec", Domaine: "exemple.org", Annuaire: faux.srv.URL + "/dir",
		Identifiants: map[string]string{"jeton": "j"}}, "admin", time.Now()); err != nil {
		t.Fatal(err)
	}
	ancienne, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	der, _ := x509.MarshalECPrivateKey(ancienne)
	r, _ := LireReglages(ctx, db)
	r.CompteChiffre, _ = secrets.Chiffrer(cleServeur, UsageCompte, string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der})))
	if err := ecrireReglages(ctx, db, r, "", time.Now()); err != nil {
		t.Fatal(err)
	}
	a := &ACME{DB: db, Cle: cleServeur, BasesDNS: map[string]string{"desec": desec.URL}, ClientDNS: desec.Client(), Client: faux.srv.Client(), Attente: time.Millisecond}
	csr, _ := csrTest(t, "syslog.lan.exemple.org")
	req, _ := LireCSR(csr)
	taille := func() int {
		t.Helper()
		if chaine, err := a.Obtenir(ctx, "syslog.lan.exemple.org", req.Raw); err != nil || chaine == "" {
			t.Fatal(err)
		}
		r, _ := LireReglages(ctx, db)
		k, err := a.compte(ctx, &r)
		if err != nil {
			t.Fatal(err)
		}
		return k.Curve.Params().BitSize
	}
	attenteCompte = 300 * time.Millisecond
	defer func() { attenteCompte = 30 * time.Second }()
	faux.clesNon = true // 5xx : réessayé sans fin par la bibliothèque
	if n := taille(); n != 256 || faux.cles != 0 {
		t.Errorf("changement refusé : clé de %d bits gardée", n)
	}
	faux.clesNon = false
	if n := taille(); n != 384 || faux.cles != 1 {
		t.Errorf("clé de %d bits, %d changement(s)", n, faux.cles)
	}
	if n := taille(); n != 384 || faux.cles != 1 {
		t.Errorf("clé P-384 changée encore : %d", faux.cles)
	}
}
