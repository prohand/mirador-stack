// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"mirador-stack/internal/server/auth"
	"mirador-stack/internal/server/secrets"
)

// idpTest : fournisseur d'identité simulé. Le prochain jeton d'identité
// porte les revendications de « qui » (sub, nom, groupes) et le nonce reçu
// à l'autorisation.
type idpTest struct {
	srv   *httptest.Server
	cle   *rsa.PrivateKey
	mu    sync.Mutex
	nonce string
	qui   map[string]any
	t     func() time.Time // horloge du banc
}

func nouvelIdP(t *testing.T, maintenant func() time.Time) *idpTest {
	t.Helper()
	i := &idpTest{t: maintenant}
	i.cle, _ = rsa.GenerateKey(rand.Reader, 2048)
	b64 := base64.RawURLEncoding
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"issuer": i.srv.URL, "authorization_endpoint": i.srv.URL + "/auth",
			"token_endpoint": i.srv.URL + "/token", "jwks_uri": i.srv.URL + "/jwks"})
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{"kty": "RSA", "kid": "k", "n": b64.EncodeToString(i.cle.N.Bytes()), "e": "AQAB"}}})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if id, s, _ := r.BasicAuth(); id != "mirador" || s != "secret-du-client" || r.PostForm.Get("code") != "bon-code" || r.PostForm.Get("code_verifier") == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		i.mu.Lock()
		rev := map[string]any{"iss": i.srv.URL, "aud": "mirador", "exp": i.t().Add(time.Minute).Unix(), "iat": i.t().Unix(), "nonce": i.nonce}
		for k, v := range i.qui {
			rev[k] = v
		}
		i.mu.Unlock()
		e, _ := json.Marshal(map[string]string{"alg": "RS256", "kid": "k"})
		c, _ := json.Marshal(rev)
		signe := b64.EncodeToString(e) + "." + b64.EncodeToString(c)
		h := sha256.Sum256([]byte(signe))
		sig, _ := rsa.SignPKCS1v15(rand.Reader, i.cle, crypto.SHA256, h[:])
		_ = json.NewEncoder(w).Encode(map[string]string{"id_token": signe + "." + b64.EncodeToString(sig)})
	})
	i.srv = httptest.NewServer(mux)
	t.Cleanup(i.srv.Close)
	return i
}

// connexionSSO : bouton, page du fournisseur (simulée), retour. Renvoie le
// code et la redirection du retour.
func (b *banc) connexionSSO(c *http.Client, i *idpTest, depart string, qui map[string]any) (int, string, string) {
	b.t.Helper()
	code, _, h := b.get(c, depart)
	loc, err := url.Parse(h.Get("Location"))
	if code != http.StatusSeeOther || err != nil || !strings.HasPrefix(loc.String(), i.srv.URL+"/auth") {
		return code, "", ""
	}
	q := loc.Query()
	i.mu.Lock()
	i.nonce, i.qui = q.Get("nonce"), qui
	i.mu.Unlock()
	code, corps, h := b.get(c, "/login/oidc/callback?code=bon-code&state="+url.QueryEscape(q.Get("state")))
	return code, corps, h.Get("Location")
}

// lierSSO : « Lier mon compte » : code 2FA ressaisi (POST), puis départ
// vers le fournisseur et retour (SPEC § 181).
func (b *banc) lierSSO(c *http.Client, secret string, i *idpTest, qui map[string]any) (int, string, string) {
	b.t.Helper()
	b.post(c, "/account/oidc", url.Values{"csrf": {b.csrf(c, "/account")}, "code": {b.code(secret)}})
	return b.connexionSSO(c, i, "/account/oidc", qui)
}

func TestConnexionUnique(t *testing.T) {
	b := nouveauBanc(t)
	ctx := context.Background()
	i := nouvelIdP(t, b.h.maintenant)
	adm, secret := b.premierAdmin("admin", mdpAdmin)
	// Réglage refusé : fournisseur sans HTTPS ; code 2FA demandé.
	v := url.Values{"actif": {"1"}, "emetteur": {"http://idp.exemple.fr"}, "client_id": {"mirador"}, "secret": {"x"}, "interface": {"https://mirador.exemple.fr"}}
	v.Set("csrf", b.csrf(adm, "/settings/sso"))
	v.Set("code", b.code(secret))
	b.post(adm, "/settings/sso", v)
	if r := b.c.lireOIDC(ctx); r.Actif {
		t.Fatal("fournisseur sans HTTPS accepté")
	}
	// Réglage pour l'essai (fournisseur local en http://127.0.0.1).
	chiffre, _ := secrets.Chiffrer(cleTest, usageSecretOIDC, "secret-du-client")
	reg, _ := json.Marshal(ReglagesOIDC{Actif: true, Emetteur: i.srv.URL, ClientID: "mirador", Secret: chiffre, Interface: "https://mirador.exemple.fr",
		Bouton: "Entrer avec Maison", Domaine: "exemple.fr", Creer: true, GroupeAdmin: "admins"})
	if err := ecrireReglage(ctx, b.db, cleReglageOIDC, string(reg), "test", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	if _, corps, _ := b.get(b.client(), "/login"); !strings.Contains(corps, `href="/login/oidc"`) || !strings.Contains(corps, "Entrer avec Maison") {
		t.Fatal("bouton de connexion unique absent")
	}
	// Nouvelle personne : compte « lecture » créé, connectée sans 2FA.
	lea := b.client()
	code, _, loc := b.connexionSSO(lea, i, "/login/oidc", map[string]any{"sub": "u-lea", "preferred_username": "Lea@exemple.fr", "groups": []string{"ops"}})
	if code != http.StatusSeeOther || loc != "/" {
		t.Fatalf("première connexion : %d %s\n%s", code, loc, b.journal.String())
	}
	u, err := auth.LireUtilisateur(ctx, b.db, "lea")
	if err != nil || u.Role != auth.RoleLecture || u.SujetOIDC != i.srv.URL+"|u-lea" {
		t.Fatalf("compte créé : %+v %v", u, err)
	}
	if code, _, _ := b.get(lea, "/machines"); code != http.StatusOK {
		t.Errorf("lea connectée : %d", code)
	}
	// Même identité, nom changé chez le fournisseur : même compte.
	if code, _, loc := b.connexionSSO(b.client(), i, "/login/oidc", map[string]any{"sub": "u-lea", "preferred_username": "autre@exemple.fr"}); code != http.StatusSeeOther || loc != "/" {
		t.Errorf("reconnexion : %d %s", code, loc)
	}
	// Refus : nom d'un compte admin existant, autre domaine, state faux.
	for nom, qui := range map[string]map[string]any{
		"admin existant": {"sub": "pirate", "preferred_username": "admin"},
		"autre domaine":  {"sub": "x", "preferred_username": "tom@ailleurs.fr"},
		"sans nom":       {"sub": "y"},
	} {
		if code, _, _ := b.connexionSSO(b.client(), i, "/login/oidc", qui); code != http.StatusUnauthorized {
			t.Errorf("%s : %d", nom, code)
		}
	}
	if u, _ := auth.LireUtilisateur(ctx, b.db, "admin"); u.SujetOIDC != "" {
		t.Fatal("compte admin lié par son nom")
	}
	cl := b.client()
	b.get(cl, "/login/oidc")
	if code, _, _ := b.get(cl, "/login/oidc/callback?code=bon-code&state=faux"); code != http.StatusUnauthorized {
		t.Errorf("state faux : %d", code)
	}
	// Code reçu dans un autre navigateur (sans le cookie) : refusé.
	c1 := b.client()
	_, _, h := b.get(c1, "/login/oidc")
	l, _ := url.Parse(h.Get("Location"))
	if code, _, _ := b.get(b.client(), "/login/oidc/callback?code=bon-code&state="+l.Query().Get("state")); code != http.StatusUnauthorized {
		t.Errorf("autre navigateur : %d", code)
	}
	// Groupe des admins : compte créé admin, 2FA de mirador à créer.
	code, _, loc = b.connexionSSO(b.client(), i, "/login/oidc", map[string]any{"sub": "u-max", "preferred_username": "max", "groups": []string{"admins"}})
	if code != http.StatusSeeOther || loc != "/login/2fa-setup" {
		t.Errorf("admin créé : %d %s", code, loc)
	}
	if u, _ := auth.LireUtilisateur(ctx, b.db, "max"); u.Role != auth.RoleAdmin {
		t.Errorf("rôle de max : %s", u.Role)
	}
	// L'admin lie son compte depuis « Mon compte » : code 2FA ressaisi
	// (revue du 10/12, SPEC § 181 ; avant : simple lien GET avec le jeton
	// CSRF).
	_, corps, _ := b.get(adm, "/account")
	if !strings.Contains(corps, "Lier mon compte") || !strings.Contains(corps, `action="/account/oidc"`) {
		t.Fatal("formulaire « Lier mon compte » absent")
	}
	jeton := trouver(t, reCSRF, corps)
	for nom, chemin := range map[string]string{"sans code": "/account/oidc", "ancien lien avec jeton": "/account/oidc?jeton=" + url.QueryEscape(jeton)} {
		if code, _, h := b.get(adm, chemin); code != http.StatusSeeOther || strings.HasPrefix(h.Get("Location"), i.srv.URL) {
			t.Errorf("liaison %s : %d %s", nom, code, h.Get("Location"))
		}
	}
	b.post(adm, "/account/oidc", url.Values{"csrf": {jeton}, "code": {"000000"}})
	if code, _, h := b.get(adm, "/account/oidc"); code != http.StatusSeeOther || strings.HasPrefix(h.Get("Location"), i.srv.URL) {
		t.Errorf("liaison avec un code faux : %d %s", code, h.Get("Location"))
	}
	code, _, loc = b.lierSSO(adm, secret, i, map[string]any{"sub": "u-admin", "preferred_username": "nimporte"})
	if code != http.StatusSeeOther || loc != "/account#oidc" {
		t.Fatalf("liaison : %d %s", code, loc)
	}
	if u, _ := auth.LireUtilisateur(ctx, b.db, "admin"); u.SujetOIDC != i.srv.URL+"|u-admin" {
		t.Fatalf("admin non lié : %q", u.SujetOIDC)
	}
	// Identité déjà liée à lea : refusée pour un autre compte.
	b.post(adm, "/users", url.Values{"csrf": {b.csrf(adm, "/users")}, "action": {"delier_oidc"}, "nom": {"admin"}, "code": {b.code(secret)}})
	b.lierSSO(adm, secret, i, map[string]any{"sub": "u-lea"})
	if u, _ := auth.LireUtilisateur(ctx, b.db, "admin"); u.SujetOIDC != "" {
		t.Errorf("identité de lea liée à admin : %q", u.SujetOIDC)
	}
	// Connexion de l'admin par le fournisseur : 2FA de mirador demandée.
	b.lierSSO(adm, secret, i, map[string]any{"sub": "u-admin"})
	if code, _, loc := b.connexionSSO(b.client(), i, "/login/oidc", map[string]any{"sub": "u-admin"}); code != http.StatusSeeOther || loc != "/login/code" {
		t.Errorf("admin par le fournisseur : %d %s", code, loc)
	}
	// Groupe requis : hors du groupe, refusé (même un compte lié).
	reg, _ = json.Marshal(ReglagesOIDC{Actif: true, Emetteur: i.srv.URL, ClientID: "mirador", Secret: chiffre, Interface: "https://mirador.exemple.fr", GroupeRequis: "mirador"})
	_ = ecrireReglage(ctx, b.db, cleReglageOIDC, string(reg), "test", b.h.maintenant())
	if code, _, _ := b.connexionSSO(b.client(), i, "/login/oidc", map[string]any{"sub": "u-lea", "groups": []string{"ops"}}); code != http.StatusUnauthorized {
		t.Errorf("hors du groupe requis : %d", code)
	}
	if code, _, loc := b.connexionSSO(b.client(), i, "/login/oidc", map[string]any{"sub": "u-lea", "groups": []string{"mirador"}}); code != http.StatusSeeOther || loc != "/" {
		t.Errorf("dans le groupe requis : %d %s", code, loc)
	}
	// Compte désactivé : refusé.
	b.post(adm, "/users", url.Values{"csrf": {b.csrf(adm, "/users")}, "action": {"desactiver"}, "nom": {"lea"}, "code": {b.code(secret)}})
	if code, _, _ := b.connexionSSO(b.client(), i, "/login/oidc", map[string]any{"sub": "u-lea", "groups": []string{"mirador"}}); code != http.StatusUnauthorized {
		t.Errorf("compte désactivé : %d", code)
	}
}
