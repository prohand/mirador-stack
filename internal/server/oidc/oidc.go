// SPDX-License-Identifier: GPL-3.0-or-later

// Package oidc : connexion unique (OpenID Connect) à l'interface, côté
// client, avec la bibliothèque standard seule (SPEC § 177).
//
// Parcours « code d'autorisation » avec PKCE (S256), state et nonce :
//  1. Decouvrir lit /.well-known/openid-configuration du fournisseur ;
//  2. AdresseAutorisation : la page du fournisseur où la personne se connecte ;
//  3. Echanger : le code reçu contre le jeton d'identité (id_token) ;
//  4. Verifier : signature (clés JWKS du fournisseur), émetteur, audience,
//     dates et nonce. Seul le jeton d'identité sert (pas d'appel à userinfo).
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
	"crypto/sha512"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
)

// Limites : réponses du fournisseur (une page de découverte ou des clés de
// plus de 256 Kio n'ont rien de normal), tolérance d'horloge.
const (
	tailleMax     = 256 << 10
	toleranceHeur = 2 * time.Minute
	dureeCles     = time.Hour        // clés relues au plus toutes les heures…
	relectureMin  = 30 * time.Second // …ou plus tôt pour une clé inconnue
)

// Fournisseur : un fournisseur d'identité découvert.
type Fournisseur struct {
	Emetteur      string   `json:"issuer"`
	Autorisation  string   `json:"authorization_endpoint"`
	Jeton         string   `json:"token_endpoint"`
	Cles          string   `json:"jwks_uri"`
	AuthsJeton    []string `json:"token_endpoint_auth_methods_supported"`
	MethodesPKCE  []string `json:"code_challenge_methods_supported"`
	client        *http.Client
	mu            sync.Mutex
	cles          map[string]crypto.PublicKey // kid → clé
	sansKid       []crypto.PublicKey          // clés sans kid
	clesLues      time.Time
	clesRelecture time.Time
}

// Client : réglages d'un client chez le fournisseur.
type Client struct {
	ID, Secret string
	Retour     string // adresse de retour (…/login/oidc/callback)
	Portees    []string
}

// Decouvrir lit la configuration publiée par le fournisseur. L'émetteur
// annoncé doit être exactement celui demandé (OpenID Connect Discovery § 4.3).
func Decouvrir(ctx context.Context, client *http.Client, emetteur string) (*Fournisseur, error) {
	emetteur = strings.TrimRight(strings.TrimSpace(emetteur), "/")
	if err := adresseValide(emetteur); err != nil {
		return nil, fmt.Errorf("adresse du fournisseur : %w", err)
	}
	var f Fournisseur
	if err := lireJSON(ctx, client, emetteur+"/.well-known/openid-configuration", &f); err != nil {
		return nil, fmt.Errorf("découverte du fournisseur : %w", err)
	}
	if strings.TrimRight(f.Emetteur, "/") != emetteur {
		return nil, fmt.Errorf("le fournisseur annonce l'émetteur « %s », pas « %s »", f.Emetteur, emetteur)
	}
	for _, a := range []string{f.Autorisation, f.Jeton, f.Cles} {
		if err := adresseValide(a); err != nil {
			return nil, fmt.Errorf("configuration du fournisseur : %w", err)
		}
	}
	f.Emetteur = emetteur
	f.client = client
	return &f, nil
}

// adresseValide : HTTPS seulement (le secret du client et le jeton passent
// par là), sauf http://localhost pour les essais.
func adresseValide(s string) error {
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return errors.New("adresse invalide")
	}
	if u.Scheme == "https" || (u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1")) {
		return nil
	}
	return errors.New("https:// obligatoire")
}

func lireJSON(ctx context.Context, client *http.Client, adresse string, v any) error {
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, adresse, nil)
	if err != nil {
		return err
	}
	r.Header.Set("Accept", "application/json")
	resp, err := client.Do(r)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	corps, err := io.ReadAll(io.LimitReader(resp.Body, tailleMax+1))
	if err != nil {
		return err
	}
	if len(corps) > tailleMax {
		return errors.New("réponse trop grande")
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("réponse %d", resp.StatusCode)
	}
	return json.Unmarshal(corps, v)
}

// Aleatoire : valeur imprévisible pour state, nonce et le vérificateur PKCE
// (32 octets, base64url).
func Aleatoire() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// AdresseAutorisation : page du fournisseur où envoyer le navigateur.
func (f *Fournisseur) AdresseAutorisation(c Client, state, nonce, verificateur string) string {
	defi := sha256.Sum256([]byte(verificateur))
	v := url.Values{
		"response_type":         {"code"},
		"client_id":             {c.ID},
		"redirect_uri":          {c.Retour},
		"scope":                 {strings.Join(c.portees(), " ")},
		"state":                 {state},
		"nonce":                 {nonce},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(defi[:])},
		"code_challenge_method": {"S256"},
	}
	sep := "?"
	if strings.Contains(f.Autorisation, "?") {
		sep = "&"
	}
	return f.Autorisation + sep + v.Encode()
}

func (c Client) portees() []string {
	p := []string{"openid"}
	for _, x := range c.Portees {
		if x != "" && !slices.Contains(p, x) {
			p = append(p, x)
		}
	}
	return p
}

// Echanger : le code d'autorisation contre le jeton d'identité.
func (f *Fournisseur) Echanger(ctx context.Context, c Client, code, verificateur string) (string, error) {
	v := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {c.Retour},
		"code_verifier": {verificateur},
	}
	// client_secret_basic par défaut (obligatoire pour les fournisseurs,
	// RFC 6749 § 2.3.1) ; client_secret_post si c'est le seul proposé.
	poste := len(f.AuthsJeton) > 0 && !slices.Contains(f.AuthsJeton, "client_secret_basic") && slices.Contains(f.AuthsJeton, "client_secret_post")
	if poste {
		v.Set("client_id", c.ID)
		v.Set("client_secret", c.Secret)
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, f.Jeton, strings.NewReader(v.Encode()))
	if err != nil {
		return "", err
	}
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Accept", "application/json")
	if !poste {
		r.SetBasicAuth(url.QueryEscape(c.ID), url.QueryEscape(c.Secret))
	}
	resp, err := f.client.Do(r)
	if err != nil {
		return "", fmt.Errorf("fournisseur injoignable : %w", err)
	}
	defer resp.Body.Close()
	corps, err := io.ReadAll(io.LimitReader(resp.Body, tailleMax+1))
	if err != nil {
		return "", err
	}
	var rep struct {
		IDToken string `json:"id_token"`
		Erreur  string `json:"error"`
	}
	_ = json.Unmarshal(corps, &rep)
	if resp.StatusCode != http.StatusOK {
		if rep.Erreur != "" && len(rep.Erreur) < 64 {
			return "", fmt.Errorf("le fournisseur refuse le code : %s", rep.Erreur)
		}
		return "", fmt.Errorf("le fournisseur refuse le code (réponse %d)", resp.StatusCode)
	}
	if rep.IDToken == "" {
		return "", errors.New("le fournisseur n'a pas renvoyé de jeton d'identité")
	}
	return rep.IDToken, nil
}

// Revendications : contenu vérifié d'un jeton d'identité.
type Revendications map[string]any

// Texte : revendication texte (vide si absente ou d'un autre type).
func (r Revendications) Texte(nom string) string {
	s, _ := r[nom].(string)
	return s
}

// Liste : revendication liste de textes (un texte seul compte pour un).
func (r Revendications) Liste(nom string) []string {
	switch v := r[nom].(type) {
	case string:
		return []string{v}
	case []any:
		var out []string
		for _, x := range v {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// Sujet : identifiant stable de la personne chez ce fournisseur.
func (r Revendications) Sujet() string { return r.Texte("iss") + "|" + r.Texte("sub") }

// Verifier contrôle le jeton d'identité et renvoie ses revendications.
func (f *Fournisseur) Verifier(ctx context.Context, clientID, jeton, nonce string, t time.Time) (Revendications, error) {
	parties := strings.Split(jeton, ".")
	if len(parties) != 3 {
		return nil, errors.New("jeton d'identité mal formé")
	}
	var entete struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
	}
	if err := decoder(parties[0], &entete); err != nil {
		return nil, errors.New("jeton d'identité : en-tête illisible")
	}
	sig, err := base64.RawURLEncoding.DecodeString(parties[2])
	if err != nil {
		return nil, errors.New("jeton d'identité : signature illisible")
	}
	signe := []byte(parties[0] + "." + parties[1])
	if err := f.verifierSignature(ctx, entete.Alg, entete.Kid, signe, sig, t); err != nil {
		return nil, err
	}
	var r Revendications
	if err := decoder(parties[1], &r); err != nil {
		return nil, errors.New("jeton d'identité : contenu illisible")
	}
	if strings.TrimRight(r.Texte("iss"), "/") != f.Emetteur {
		return nil, errors.New("jeton d'identité : autre émetteur")
	}
	if r.Texte("sub") == "" {
		return nil, errors.New("jeton d'identité : sujet absent")
	}
	aud := r.Liste("aud")
	if !slices.Contains(aud, clientID) {
		return nil, errors.New("jeton d'identité : destiné à un autre client")
	}
	if azp := r.Texte("azp"); azp != "" && azp != clientID {
		return nil, errors.New("jeton d'identité : autre partie autorisée (azp)")
	}
	exp, okExp := nombre(r["exp"])
	iat, okIat := nombre(r["iat"])
	if !okExp || !okIat {
		return nil, errors.New("jeton d'identité : dates absentes")
	}
	if t.After(time.Unix(exp, 0).Add(toleranceHeur)) {
		return nil, errors.New("jeton d'identité expiré")
	}
	if time.Unix(iat, 0).After(t.Add(toleranceHeur)) {
		return nil, errors.New("jeton d'identité émis dans le futur (horloges décalées ?)")
	}
	if subtle.ConstantTimeCompare([]byte(r.Texte("nonce")), []byte(nonce)) != 1 || nonce == "" {
		return nil, errors.New("jeton d'identité : nonce différent (rejeu ?)")
	}
	return r, nil
}

func nombre(v any) (int64, bool) {
	f, ok := v.(float64)
	return int64(f), ok
}

func decoder(s string, v any) error {
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(s, "="))
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// verifierSignature : algorithmes asymétriques seulement (jamais « none »
// ni HS256, qui utiliserait le secret du client comme clé).
func (f *Fournisseur) verifierSignature(ctx context.Context, alg, kid string, signe, sig []byte, t time.Time) error {
	var h crypto.Hash
	switch alg {
	case "RS256", "PS256", "ES256":
		h = crypto.SHA256
	case "RS384", "PS384", "ES384":
		h = crypto.SHA384
	case "RS512", "PS512", "ES512":
		h = crypto.SHA512
	case "EdDSA":
	default:
		return fmt.Errorf("jeton d'identité : algorithme « %s » refusé", alg)
	}
	cles, err := f.clesPour(ctx, kid, t)
	if err != nil {
		return err
	}
	resume := func() []byte {
		switch h {
		case crypto.SHA384:
			s := sha512.Sum384(signe)
			return s[:]
		case crypto.SHA512:
			s := sha512.Sum512(signe)
			return s[:]
		}
		s := sha256.Sum256(signe)
		return s[:]
	}
	for _, cle := range cles {
		switch k := cle.(type) {
		case *rsa.PublicKey:
			if k.N.BitLen() < 2048 {
				continue
			}
			if strings.HasPrefix(alg, "RS") && rsa.VerifyPKCS1v15(k, h, resume(), sig) == nil {
				return nil
			}
			if strings.HasPrefix(alg, "PS") && rsa.VerifyPSS(k, h, resume(), sig, nil) == nil {
				return nil
			}
		case *ecdsa.PublicKey:
			if !strings.HasPrefix(alg, "ES") {
				continue
			}
			n := (k.Curve.Params().BitSize + 7) / 8
			if len(sig) != 2*n {
				continue
			}
			r, s := new(big.Int).SetBytes(sig[:n]), new(big.Int).SetBytes(sig[n:])
			if ecdsa.Verify(k, resume(), r, s) {
				return nil
			}
		case ed25519.PublicKey:
			if alg == "EdDSA" && ed25519.Verify(k, signe, sig) {
				return nil
			}
		}
	}
	return errors.New("jeton d'identité : signature fausse")
}

// clesPour : clés du fournisseur pour ce kid (relues si le kid est inconnu,
// au plus toutes les 30 s : le fournisseur a pu changer de clé).
func (f *Fournisseur) clesPour(ctx context.Context, kid string, t time.Time) ([]crypto.PublicKey, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	trouver := func() []crypto.PublicKey {
		if kid == "" {
			out := slices.Clone(f.sansKid)
			for _, k := range f.cles {
				out = append(out, k)
			}
			return out
		}
		if k, ok := f.cles[kid]; ok {
			return []crypto.PublicKey{k}
		}
		return nil
	}
	if t.Sub(f.clesLues) < dureeCles {
		if c := trouver(); len(c) > 0 {
			return c, nil
		}
		if t.Sub(f.clesRelecture) < relectureMin {
			return nil, errors.New("jeton d'identité : clé du fournisseur inconnue")
		}
	}
	f.clesRelecture = t
	var jwks struct {
		Keys []json.RawMessage `json:"keys"`
	}
	if err := lireJSON(ctx, f.client, f.Cles, &jwks); err != nil {
		return nil, fmt.Errorf("clés du fournisseur : %w", err)
	}
	f.cles, f.sansKid = map[string]crypto.PublicKey{}, nil
	for _, brut := range jwks.Keys {
		k, id, err := lireCle(brut)
		if err != nil {
			continue // clé d'un type inconnu (chiffrement…) : ignorée
		}
		if id == "" {
			f.sansKid = append(f.sansKid, k)
		} else {
			f.cles[id] = k
		}
	}
	f.clesLues = t
	if c := trouver(); len(c) > 0 {
		return c, nil
	}
	return nil, errors.New("jeton d'identité : clé du fournisseur inconnue")
}

// lireCle : une clé publique JWK (RSA, EC P-256/384/521, Ed25519) servant
// à signer.
func lireCle(brut []byte) (crypto.PublicKey, string, error) {
	var j struct {
		Kty, Kid, Use, Crv, N, E, X, Y string
	}
	if err := json.Unmarshal(brut, &j); err != nil {
		return nil, "", err
	}
	if j.Use != "" && j.Use != "sig" {
		return nil, "", errors.New("clé de chiffrement")
	}
	b := func(s string) []byte { v, _ := base64.RawURLEncoding.DecodeString(strings.TrimRight(s, "=")); return v }
	switch j.Kty {
	case "RSA":
		n, e := b(j.N), b(j.E)
		if len(n) == 0 || len(e) == 0 || len(e) > 4 {
			return nil, "", errors.New("clé RSA invalide")
		}
		return &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(new(big.Int).SetBytes(e).Int64())}, j.Kid, nil
	case "EC":
		var courbe elliptic.Curve
		switch j.Crv {
		case "P-256":
			courbe = elliptic.P256()
		case "P-384":
			courbe = elliptic.P384()
		case "P-521":
			courbe = elliptic.P521()
		default:
			return nil, "", errors.New("courbe inconnue")
		}
		x, y := b(j.X), b(j.Y)
		taille := (courbe.Params().BitSize + 7) / 8
		if len(x) != taille || len(y) != taille {
			return nil, "", errors.New("clé EC invalide")
		}
		// Point vérifié sur la courbe : passage par l'encodage non compressé.
		brutPoint := append(append([]byte{4}, x...), y...)
		k, err := ecdsa.ParseUncompressedPublicKey(courbe, brutPoint)
		if err != nil {
			return nil, "", err
		}
		return k, j.Kid, nil
	case "OKP":
		x := b(j.X)
		if j.Crv != "Ed25519" || len(x) != ed25519.PublicKeySize {
			return nil, "", errors.New("clé OKP invalide")
		}
		return ed25519.PublicKey(x), j.Kid, nil
	}
	return nil, "", errors.New("type de clé inconnu")
}
