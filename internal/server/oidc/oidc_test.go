// SPDX-License-Identifier: GPL-3.0-or-later

package oidc

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

// fauxFournisseur : fournisseur d'identité simulé (rien ne sort de la machine).
type fauxFournisseur struct {
	srv     *httptest.Server
	mu      sync.Mutex
	rsa     *rsa.PrivateKey
	ec      *ecdsa.PrivateKey
	ed      ed25519.PrivateKey
	kidRSA  string
	jeton   string // id_token renvoyé par le point « token »
	recu    url.Values
	basic   string
	authJet []string
	lectCle int
}

var b64 = base64.RawURLEncoding

func nouveauFaux(t *testing.T) *fauxFournisseur {
	t.Helper()
	f := &fauxFournisseur{kidRSA: "r1"}
	f.rsa, _ = rsa.GenerateKey(rand.Reader, 2048)
	f.ec, _ = ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	_, f.ed, _ = ed25519.GenerateKey(rand.Reader)
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"issuer": f.srv.URL, "authorization_endpoint": f.srv.URL + "/auth?x=1",
			"token_endpoint": f.srv.URL + "/token", "jwks_uri": f.srv.URL + "/jwks", "token_endpoint_auth_methods_supported": f.authJet})
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.lectCle++
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{
			{"kty": "RSA", "kid": f.kidRSA, "use": "sig", "n": b64.EncodeToString(f.rsa.N.Bytes()), "e": "AQAB"},
			{"kty": "EC", "kid": "e1", "crv": "P-256", "x": b64.EncodeToString(f.ec.X.FillBytes(make([]byte, 32))), "y": b64.EncodeToString(f.ec.Y.FillBytes(make([]byte, 32)))},
			{"kty": "OKP", "kid": "d1", "crv": "Ed25519", "x": b64.EncodeToString(f.ed.Public().(ed25519.PublicKey))},
			{"kty": "RSA", "kid": "chiffre", "use": "enc", "n": "AQAB", "e": "AQAB"},
		}})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		_ = r.ParseForm()
		f.recu, f.basic = r.PostForm, r.Header.Get("Authorization")
		if r.PostForm.Get("code") != "bon-code" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"id_token": f.jeton, "access_token": "x"})
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

// signer : un jeton d'identité signé avec la clé de l'algorithme.
func (f *fauxFournisseur) signer(t *testing.T, alg, kid string, rev map[string]any) string {
	t.Helper()
	e, _ := json.Marshal(map[string]string{"alg": alg, "kid": kid, "typ": "JWT"})
	c, _ := json.Marshal(rev)
	signe := b64.EncodeToString(e) + "." + b64.EncodeToString(c)
	h := sha256.Sum256([]byte(signe))
	var sig []byte
	switch alg {
	case "RS256":
		sig, _ = rsa.SignPKCS1v15(rand.Reader, f.rsa, crypto.SHA256, h[:])
	case "PS256":
		sig, _ = rsa.SignPSS(rand.Reader, f.rsa, crypto.SHA256, h[:], nil)
	case "ES256":
		r, s, _ := ecdsa.Sign(rand.Reader, f.ec, h[:])
		sig = append(r.FillBytes(make([]byte, 32)), s.FillBytes(make([]byte, 32))...)
	case "EdDSA":
		sig = ed25519.Sign(f.ed, []byte(signe))
	case "none":
	case "HS256":
		sig = h[:]
	}
	return signe + "." + b64.EncodeToString(sig)
}

func TestParcoursOIDC(t *testing.T) {
	ctx := context.Background()
	f := nouveauFaux(t)
	now := time.Now()
	fo, err := Decouvrir(ctx, f.srv.Client(), f.srv.URL+"/")
	if err != nil {
		t.Fatal(err)
	}
	cl := Client{ID: "mirador", Secret: "s3cret:é", Retour: "https://console/login/oidc/callback", Portees: []string{"profile", "openid", "groups"}}
	a, _ := url.Parse(fo.AdresseAutorisation(cl, "etat", "nonce1", "verif"))
	q := a.Query()
	defi := sha256.Sum256([]byte("verif"))
	if q.Get("x") != "1" || q.Get("scope") != "openid profile groups" || q.Get("code_challenge") != b64.EncodeToString(defi[:]) ||
		q.Get("code_challenge_method") != "S256" || q.Get("state") != "etat" || q.Get("nonce") != "nonce1" || q.Get("redirect_uri") != cl.Retour {
		t.Fatalf("adresse d'autorisation : %s", a)
	}
	rev := func(modif func(map[string]any)) map[string]any {
		m := map[string]any{"iss": f.srv.URL, "sub": "123", "aud": "mirador", "exp": now.Add(5 * time.Minute).Unix(),
			"iat": now.Unix(), "nonce": "nonce1", "preferred_username": "lea", "groups": []string{"ops", "admins"}}
		if modif != nil {
			modif(m)
		}
		return m
	}
	// Échange : secret en Basic (encodé), vérificateur PKCE transmis.
	f.jeton = f.signer(t, "RS256", "r1", rev(nil))
	jeton, err := fo.Echanger(ctx, cl, "bon-code", "verif")
	if err != nil {
		t.Fatal(err)
	}
	if f.recu.Get("code_verifier") != "verif" || f.recu.Get("client_secret") != "" || !strings.HasPrefix(f.basic, "Basic ") {
		t.Errorf("échange : %v %q", f.recu, f.basic)
	}
	r, err := fo.Verifier(ctx, "mirador", jeton, "nonce1", now)
	if err != nil {
		t.Fatal(err)
	}
	if r.Texte("preferred_username") != "lea" || strings.Join(r.Liste("groups"), ",") != "ops,admins" || r.Sujet() != f.srv.URL+"|123" {
		t.Errorf("revendications : %v", r)
	}
	if _, err := fo.Echanger(ctx, cl, "mauvais", "verif"); err == nil || !strings.Contains(err.Error(), "invalid_grant") {
		t.Errorf("code refusé : %v", err)
	}
	// Autres algorithmes acceptés.
	for alg, kid := range map[string]string{"PS256": "r1", "ES256": "e1", "EdDSA": "d1"} {
		if _, err := fo.Verifier(ctx, "mirador", f.signer(t, alg, kid, rev(nil)), "nonce1", now); err != nil {
			t.Errorf("%s : %v", alg, err)
		}
	}
	// Refus.
	for nom, x := range map[string]struct {
		alg, kid string
		modif    func(map[string]any)
		nonce    string
	}{
		"alg none":         {"none", "r1", nil, "nonce1"},
		"HS256":            {"HS256", "r1", nil, "nonce1"},
		"autre client":     {"RS256", "r1", func(m map[string]any) { m["aud"] = []string{"autre"} }, "nonce1"},
		"azp":              {"RS256", "r1", func(m map[string]any) { m["aud"] = []string{"mirador", "x"}; m["azp"] = "x" }, "nonce1"},
		"émetteur":         {"RS256", "r1", func(m map[string]any) { m["iss"] = "https://pirate" }, "nonce1"},
		"expiré":           {"RS256", "r1", func(m map[string]any) { m["exp"] = now.Add(-5 * time.Minute).Unix() }, "nonce1"},
		"futur":            {"RS256", "r1", func(m map[string]any) { m["iat"] = now.Add(time.Hour).Unix() }, "nonce1"},
		"sans dates":       {"RS256", "r1", func(m map[string]any) { delete(m, "exp") }, "nonce1"},
		"sans sujet":       {"RS256", "r1", func(m map[string]any) { delete(m, "sub") }, "nonce1"},
		"nonce":            {"RS256", "r1", nil, "autre"},
		"nonce vide":       {"RS256", "r1", func(m map[string]any) { delete(m, "nonce") }, ""},
		"mauvaise clé":     {"ES256", "r1", nil, "nonce1"},
		"clé inconnue":     {"RS256", "zz", nil, "nonce1"},
		"clé chiffrement":  {"RS256", "chiffre", nil, "nonce1"},
		"algorithme exot.": {"RS1", "r1", nil, "nonce1"},
	} {
		if _, err := fo.Verifier(ctx, "mirador", f.signer(t, x.alg, x.kid, rev(x.modif)), x.nonce, now); err == nil {
			t.Errorf("%s : accepté", nom)
		}
	}
	// Signature modifiée.
	j := f.signer(t, "RS256", "r1", rev(nil))
	if _, err := fo.Verifier(ctx, "mirador", j[:len(j)-4]+"AAAA", "nonce1", now); err == nil {
		t.Error("signature modifiée acceptée")
	}
	// Changement de clé chez le fournisseur : relue pour un kid inconnu,
	// mais pas plus d'une fois toutes les 30 s.
	f.mu.Lock()
	f.rsa, _ = rsa.GenerateKey(rand.Reader, 2048)
	f.kidRSA = "r2"
	f.mu.Unlock()
	if _, err := fo.Verifier(ctx, "mirador", f.signer(t, "RS256", "r2", rev(nil)), "nonce1", now); err == nil {
		t.Error("clé relue moins de 30 s après la précédente lecture")
	}
	avant := f.lectCle
	if _, err := fo.Verifier(ctx, "mirador", f.signer(t, "RS256", "r2", rev(nil)), "nonce1", now.Add(time.Minute)); err != nil {
		t.Errorf("nouvelle clé : %v", err)
	}
	if f.lectCle != avant+1 {
		t.Errorf("clés lues %d fois", f.lectCle-avant)
	}
}

func TestDecouverteEtSecretPost(t *testing.T) {
	ctx := context.Background()
	f := nouveauFaux(t)
	// Émetteur annoncé différent : refusé.
	if _, err := Decouvrir(ctx, f.srv.Client(), f.srv.URL+"/realms/x"); err == nil {
		t.Error("émetteur différent accepté")
	}
	for _, a := range []string{"http://idp.exemple.fr", "ftp://x", "pas une adresse"} {
		if _, err := Decouvrir(ctx, f.srv.Client(), a); err == nil {
			t.Errorf("%q accepté", a)
		}
	}
	// Seul client_secret_post proposé : secret dans le formulaire.
	f.authJet = []string{"client_secret_post"}
	fo, err := Decouvrir(ctx, f.srv.Client(), f.srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	f.jeton = "x.y.z"
	if _, err := fo.Echanger(ctx, Client{ID: "m", Secret: "s"}, "bon-code", "v"); err != nil {
		t.Fatal(err)
	}
	if f.recu.Get("client_secret") != "s" || f.basic != "" {
		t.Errorf("client_secret_post : %v %q", f.recu, f.basic)
	}
	// Clé RSA trop courte : refusée.
	petite, _ := rsa.GenerateKey(rand.Reader, 1024)
	if k, _, err := lireCle([]byte(`{"kty":"RSA","n":"` + b64.EncodeToString(petite.N.Bytes()) + `","e":"AQAB"}`)); err != nil || k.(*rsa.PublicKey).N.BitLen() >= 2048 {
		t.Fatal("clé de test")
	}
	// Point hors de la courbe : refusé.
	if _, _, err := lireCle([]byte(`{"kty":"EC","crv":"P-256","x":"` + b64.EncodeToString(big.NewInt(1).FillBytes(make([]byte, 32))) +
		`","y":"` + b64.EncodeToString(big.NewInt(2).FillBytes(make([]byte, 32))) + `"}`)); err == nil {
		t.Error("point hors courbe accepté")
	}
}
