// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"testing"

	"mirador-stack/internal/server/auth"
)

// lierParNom : comptes de lecture liés d'office par leur nom.
func (b *banc) lierParNom(i *idpTest) {
	b.t.Helper()
	b.reglerSSO(i)
	reg := b.c.lireOIDC(context.Background())
	reg.LierExistants = true
	v, _ := json.Marshal(reg)
	if err := ecrireReglage(context.Background(), b.db, cleReglageOIDC, string(v), "test", b.h.maintenant()); err != nil {
		b.t.Fatal(err)
	}
}

// reprendre : ce que fait la commande « utilisateur-secours », qui tourne
// dans un autre programme (la console garde sa copie des comptes 10 s).
func (b *banc) reprendre(nom, mdp string) bool {
	b.t.Helper()
	ctx, t := context.Background(), b.h.maintenant()
	err := auth.DefinirMotDePasse(ctx, b.db, nom, mdp, "test", "", t)
	lien, err2 := auth.RetirerIdentite(ctx, b.db, nom, "test", "", t)
	if err := errors.Join(err, err2, auth.ReinitialiserTOTP(ctx, b.db, nom, "test", "", t), auth.EffacerSecoursEtPasskeys(ctx, b.db, nom)); err != nil {
		b.t.Fatal(err)
	}
	return lien
}

// Compte repris en main (SPEC § 310) : l'identité liée ne rouvre plus le
// compte, et une session d'avant ne peut plus rien poser.
func TestRepriseCompteAdmin(t *testing.T) {
	b, ctx := nouveauBanc(t), context.Background()
	i := nouvelIdP(t, b.h.maintenant)
	adm, secret := b.premierAdmin("admin", mdpAdmin)
	b.lierParNom(i)
	qui := map[string]any{"sub": "u-1", "preferred_username": "admin"}
	b.lierSSO(adm, secret, i, qui)
	lire := func() auth.Utilisateur { u, _ := auth.LireUtilisateur(ctx, b.db, "admin"); return u }
	if lire().SujetOIDC == "" {
		t.Fatal("compte non lié")
	}
	// Préparés avant la reprise : une nouvelle 2FA et une liaison en cours.
	b.post(adm, "/account/2fa", url.Values{"csrf": {b.csrf(adm, "/account")}, "code": {b.code(secret)}})
	csrf := b.csrf(adm, "/account")
	propose := b.sessionDuClient(adm).SecretPropose
	if propose == "" {
		t.Fatal("pas de 2FA proposée")
	}
	if !b.reprendre("admin", "nouveau-mot-de-passe-1") || lire().SujetOIDC != "" {
		t.Fatal("lien gardé")
	}
	b.post(adm, "/account/2fa-confirm", url.Values{"csrf": {csrf}, "code": {b.code(propose)}})
	if lire().TOTP != "" {
		t.Error("2FA posée par une session d'avant la reprise")
	}
	if code, _, loc := b.connexionSSO(b.client(), i, "/login/oidc", qui); code != http.StatusUnauthorized {
		t.Errorf("identité retirée : %d %s", code, loc)
	}
	if n, _ := auth.IdentiteRetiree(ctx, b.db, i.srv.URL+"|u-1"); !n || lire().SujetOIDC != "" {
		t.Error("identité liée de nouveau")
	}
}

// Liaison commencée avant la reprise et finie après : refusée.
func TestRepriseLiaisonEnCours(t *testing.T) {
	b, ctx := nouveauBanc(t), context.Background()
	i := nouvelIdP(t, b.h.maintenant)
	adm, secret := b.premierAdmin("admin", mdpAdmin)
	b.lierParNom(i)
	b.post(adm, "/account/oidc", url.Values{"csrf": {b.csrf(adm, "/account")}, "code": {b.code(secret)}})
	_, _, h := b.get(adm, "/account/oidc") // parti chez le fournisseur
	loc, _ := url.Parse(h.Get("Location"))
	i.mu.Lock()
	i.nonce, i.qui = loc.Query().Get("nonce"), map[string]any{"sub": "u-1"}
	i.mu.Unlock()
	if b.reprendre("admin", "nouveau-mot-de-passe-1") {
		t.Error("lien annoncé alors qu'il n'y en avait pas")
	}
	b.get(adm, "/login/oidc/callback?code=bon-code&state="+url.QueryEscape(loc.Query().Get("state")))
	if u, _ := auth.LireUtilisateur(ctx, b.db, "admin"); u.SujetOIDC != "" {
		t.Error("compte lié par une session d'avant la reprise")
	}
}

// Compte de lecture : l'identité retirée ne revient pas par le nom ; une autre
// identité du même nom n'est pas concernée ; la personne peut la remettre.
func TestRepriseCompteLecture(t *testing.T) {
	b, ctx := nouveauBanc(t), context.Background()
	i := nouvelIdP(t, b.h.maintenant)
	b.premierAdmin("admin", mdpAdmin)
	b.lierParNom(i)
	t0 := b.h.maintenant()
	if err := auth.CreerUtilisateur(ctx, b.db, "lea", auth.RoleLecture, "mot-de-passe-lea-1", "test", "", t0); err != nil {
		t.Fatal(err)
	}
	qui := map[string]any{"sub": "u-lea", "preferred_username": "lea"}
	entre := func(qui map[string]any) bool {
		code, _, loc := b.connexionSSO(b.client(), i, "/login/oidc", qui)
		return code == http.StatusSeeOther && loc == "/"
	}
	if !entre(qui) {
		t.Fatal("première connexion refusée")
	}
	b.reprendre("lea", "mot-de-passe-lea-2")
	if entre(qui) {
		t.Fatal("identité retirée acceptée")
	}
	sujet := i.srv.URL + "|u-lea"
	u, _ := auth.LireUtilisateur(ctx, b.db, "lea")
	vieux := u
	vieux.Generation--
	if err := auth.LierOIDCSession(ctx, b.db, vieux, sujet, "", t0); !errors.Is(err, auth.ErrCompteChange) {
		t.Errorf("vieille session : %v", err)
	}
	if err := auth.LierOIDCSession(ctx, b.db, u, sujet, "", t0); err != nil {
		t.Fatal(err)
	}
	if n, _ := auth.IdentiteRetiree(ctx, b.db, sujet); n || !entre(qui) {
		t.Error("identité remise par la personne : refusée")
	}
	// « Retirer le lien » seul : la connexion par le nom marche encore.
	if err := auth.DelierOIDC(ctx, b.db, "lea", "test", "", t0); err != nil || !entre(qui) {
		t.Errorf("après « retirer le lien » : %v", err)
	}
	// Compte sans lien, repris : rien de retenu.
	_ = auth.DelierOIDC(ctx, b.db, "lea", "test", "", t0)
	if b.reprendre("lea", "mot-de-passe-lea-3") || !entre(qui) {
		t.Error("compte sans lien : connexion par le nom refusée")
	}
}
