// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/auth"
	"mirador-stack/internal/server/secrets"
)

// Tests des corrections de la revue du 10/12 (SPEC § 181) : connexion
// unique, sessions, page Sécurité, appareils de confiance.

// sessionDuClient : la session en mémoire du navigateur c (nil si aucune).
func (b *banc) sessionDuClient(c *http.Client) *auth.Session {
	b.t.Helper()
	u, _ := url.Parse(b.srv.URL)
	for _, ck := range c.Jar.Cookies(u) {
		if ck.Name == auth.NomCookie {
			return b.c.sessions.Lire(ck.Value)
		}
	}
	return nil
}

// reglerSSO : connexion unique active, création des comptes permise.
func (b *banc) reglerSSO(i *idpTest) {
	b.t.Helper()
	chiffre, _ := secrets.Chiffrer(cleTest, usageSecretOIDC, "secret-du-client")
	reg, _ := json.Marshal(ReglagesOIDC{Actif: true, Emetteur: i.srv.URL, ClientID: "mirador", Secret: chiffre,
		Interface: "https://mirador.exemple.fr", Creer: true})
	if err := ecrireReglage(context.Background(), b.db, cleReglageOIDC, string(reg), "test", b.h.maintenant()); err != nil {
		b.t.Fatal(err)
	}
}

// compteAvec2FA : compte créé par l'admin, première connexion avec la
// création de sa 2FA ; renvoie le navigateur connecté et le secret.
func (b *banc) compteAvec2FA(adm *http.Client, secretAdm, nom, role, mdp string) (*http.Client, string) {
	b.t.Helper()
	b.post(adm, "/users", url.Values{"csrf": {b.csrf(adm, "/users")}, "action": {"creer"}, "nom": {nom}, "role": {role},
		"mot_de_passe": {mdp}, "code": {b.code(secretAdm)}})
	c := b.client()
	b.post(c, "/login", url.Values{"nom": {nom}, "mot_de_passe": {mdp}})
	_, corps, _ := b.get(c, "/login/2fa-setup")
	secret := strings.ReplaceAll(trouver(b.t, reSecret, corps), " ", "")
	if code, _, _ := b.post(c, "/login/2fa-setup", url.Values{"csrf": {trouver(b.t, reCSRF, corps)}, "code": {b.code(secret)}}); code != http.StatusSeeOther {
		b.t.Fatalf("2FA de %s : %d", nom, code)
	}
	return c, secret
}

// Point 1 : une session de connexion unique ouverte sans 2FA (compte
// lecture) n'ouvre pas le mode administration, et ne survit pas au passage
// du compte en admin, même si le compte a une 2FA.
func TestSessionOIDCSansDeuxFAPromue(t *testing.T) {
	b := nouveauBanc(t)
	ctx := context.Background()
	i := nouvelIdP(t, b.h.maintenant)
	b.premierAdmin("admin", mdpAdmin)
	b.reglerSSO(i)
	lea := b.client()
	if code, _, loc := b.connexionSSO(lea, i, "/login/oidc", map[string]any{"sub": "u-lea", "preferred_username": "lea"}); code != http.StatusSeeOther || loc != "/" {
		t.Fatalf("connexion unique : %d %s", code, loc)
	}
	s := b.sessionDuClient(lea)
	if s == nil || !s.ParOIDC {
		t.Fatalf("session de connexion unique : %+v", s)
	}
	if !s.AdminJusqua.IsZero() {
		t.Error("mode administration ouvert sans second facteur")
	}
	if code, _, _ := b.get(lea, "/machines"); code != http.StatusOK {
		t.Fatalf("lea connectée : %d", code)
	}
	// Compte passé admin (avec une 2FA) sans que sa génération change :
	// la session de connexion unique est quand même refusée.
	if _, err := b.db.ExecContext(ctx, `UPDATE utilisateurs SET role = 'admin', totp = 'factice' WHERE nom = 'lea'`); err != nil {
		t.Fatal(err)
	}
	b.c.oublierComptes()
	if code, _, h := b.get(lea, "/machines"); code != http.StatusSeeOther || !strings.HasPrefix(h.Get("Location"), "/login") {
		t.Errorf("session de connexion unique d'un compte admin acceptée : %d %s", code, h.Get("Location"))
	}
	if b.sessionDuClient(lea) != nil {
		t.Error("session non fermée")
	}
}

// Point 1 (b) : un changement de rôle ferme les sessions de la cible ; son
// propre changement de rôle garde la session en cours (les autres ferment).
func TestChangementDeRoleFermeLesSessions(t *testing.T) {
	b := nouveauBanc(t)
	adm, secret := b.premierAdmin("admin", mdpAdmin)
	bob, _ := b.compteAvec2FA(adm, secret, "bob", auth.RoleLecture, "mot de passe de bob")
	if code, _, _ := b.get(bob, "/account"); code != http.StatusOK {
		t.Fatalf("bob connecté : %d", code)
	}
	b.post(adm, "/users", url.Values{"csrf": {b.csrf(adm, "/users")}, "action": {"role"}, "nom": {"bob"}, "role": {"admin"}, "code": {b.code(secret)}})
	if u, _ := auth.LireUtilisateur(context.Background(), b.db, "bob"); u.Role != auth.RoleAdmin {
		t.Fatalf("rôle de bob : %s", u.Role)
	}
	if code, _, _ := b.get(bob, "/account"); code != http.StatusSeeOther {
		t.Errorf("session de bob gardée après sa promotion : %d", code)
	}
	// Son propre rôle : la session en cours continue, l'autre ferme.
	autre := b.connecter("admin", mdpAdmin, secret)
	b.post(adm, "/users", url.Values{"csrf": {b.csrf(adm, "/users")}, "action": {"role"}, "nom": {"admin"}, "role": {"lecture"}, "code": {b.code(secret)}})
	if u, _ := auth.LireUtilisateur(context.Background(), b.db, "admin"); u.Role != auth.RoleLecture {
		t.Fatalf("rôle de admin : %s\n%s", u.Role, b.journal.String())
	}
	if code, _, _ := b.get(adm, "/account"); code != http.StatusOK {
		t.Errorf("session en cours perdue après son propre changement de rôle : %d", code)
	}
	if code, _, _ := b.get(autre, "/account"); code != http.StatusSeeOther {
		t.Errorf("autre session gardée après le changement de rôle : %d", code)
	}
}

// Point 2 : « Lier mon compte » demande un code frais, ne sert qu'une fois,
// expire, et l'administrateur est prévenu du lien créé.
func TestLiaisonOIDCCodeFraisEtMessage(t *testing.T) {
	b := nouveauBanc(t)
	i := nouvelIdP(t, b.h.maintenant)
	adm, secret := b.premierAdmin("admin", mdpAdmin)
	b.reglerSSO(i)
	recus := b.ecouter()
	// Code donné, puis plus de 5 min d'attente : expiré.
	b.post(adm, "/account/oidc", url.Values{"csrf": {b.csrf(adm, "/account")}, "code": {b.code(secret)}})
	if _, corps, _ := b.get(adm, "/account"); !strings.Contains(corps, `href="/account/oidc"`) {
		t.Error("bouton « Continuer chez le fournisseur » absent après le code")
	}
	b.h.avancer(6 * time.Minute)
	if code, _, h := b.get(adm, "/account/oidc"); code != http.StatusSeeOther || strings.HasPrefix(h.Get("Location"), i.srv.URL) {
		t.Errorf("liaison après 6 min : %d %s", code, h.Get("Location"))
	}
	// Code donné : une seule fois.
	code, _, loc := b.lierSSO(adm, secret, i, map[string]any{"sub": "u-admin"})
	if code != http.StatusSeeOther || loc != "/account#oidc" {
		t.Fatalf("liaison : %d %s", code, loc)
	}
	if u, _ := auth.LireUtilisateur(context.Background(), b.db, "admin"); u.SujetOIDC != i.srv.URL+"|u-admin" {
		t.Fatalf("admin non lié : %q", u.SujetOIDC)
	}
	if code, _, h := b.get(adm, "/account/oidc"); code != http.StatusSeeOther || strings.HasPrefix(h.Get("Location"), i.srv.URL) {
		t.Errorf("deuxième départ sans nouveau code : %d %s", code, h.Get("Location"))
	}
	// Le message de sécurité (après celui de la nouvelle adresse, s'il vient).
	trouve := false
	for m := attendre(recus); m != ""; m = attendre(recus) {
		if strings.Contains(m, "lié à une identité de connexion unique") && strings.Contains(m, "admin") {
			trouve = true
		}
	}
	if !trouve {
		t.Error("administrateur non prévenu du lien créé")
	}
}

// Point 3 : une adresse qui lance des centaines de connexions uniques ne
// bloque pas les autres ; table pleine : la plus ancienne est remplacée.
func TestAttentesOIDCParAdresse(t *testing.T) {
	b := nouveauBanc(t)
	i := nouvelIdP(t, b.h.maintenant)
	b.premierAdmin("admin", mdpAdmin)
	b.reglerSSO(i)
	cl := b.client()
	for n := 0; n < maxAttentes+10; n++ {
		if n%oidcMinute == 0 {
			b.c.hooks.nb = nil // une autre minute (SPEC § 439)
		}
		if code, _, h := b.get(cl, "/login/oidc"); code != http.StatusSeeOther || !strings.HasPrefix(h.Get("Location"), i.srv.URL) {
			t.Fatalf("demande %d : %d %s", n, code, h.Get("Location"))
		}
	}
	if n := len(b.c.oidc.attentes); n > attentesParAdresse {
		t.Errorf("%d connexions en cours gardées pour une seule adresse", n)
	}
	b.c.hooks.nb = nil
	// La dernière connexion de cette adresse aboutit toujours.
	if code, _, loc := b.connexionSSO(cl, i, "/login/oidc", map[string]any{"sub": "u-lea", "preferred_username": "lea"}); code != http.StatusSeeOther || loc != "/" {
		t.Errorf("connexion après la rafale : %d %s", code, loc)
	}
	// Table pleine (beaucoup d'adresses d'un même /48) : ce réseau rend une
	// place, l'attente d'une autre personne reste (SPEC § 314).
	b.c.oidc.mu.Lock()
	b.c.oidc.attentes = nil
	b.c.oidc.mu.Unlock()
	t0 := b.h.maintenant()
	premiere := b.c.noterAttente(attenteOIDC{adresse: "203.0.113.1", le: t0})
	for n := 2; n <= maxAttentes; n++ {
		b.c.noterAttente(attenteOIDC{adresse: "2001:db8:1:" + itoa(int64(n)) + "::1", le: t0.Add(time.Duration(n) * time.Millisecond)})
	}
	derniere := b.c.noterAttente(attenteOIDC{adresse: "198.51.100.7", le: t0.Add(time.Second)})
	if len(b.c.oidc.attentes) != maxAttentes {
		t.Errorf("table : %d attentes", len(b.c.oidc.attentes))
	}
	if _, ok := b.c.prendreAttente(premiere, t0.Add(time.Second)); !ok {
		t.Error("attente d'un autre réseau chassée")
	}
	if _, ok := b.c.prendreAttente(derniere, t0.Add(time.Second)); !ok {
		t.Error("nouvelle attente refusée, table pleine")
	}
}

// Point 5 : fermer UNE session (ou oublier un appareil) d'un autre demande
// le code 2FA ; l'appareil de confiance de la session est oublié.
func TestFermerUneSessionCodeFrais(t *testing.T) {
	b := nouveauBanc(t)
	adm, secret := b.premierAdmin("admin", mdpAdmin)
	autre, _ := b.connecterConfiance("admin", mdpAdmin, secret)
	s := b.sessionDuClient(autre)
	if s == nil || !s.Confiance || b.nbAppareils() != 1 {
		t.Fatalf("appareil de confiance : %+v, %d en base", s, b.nbAppareils())
	}
	_, page, _ := b.get(adm, "/security")
	if !strings.Contains(page, `value="`+s.Ref()+`"><label class="code toujours">`) {
		t.Error("champ du code 2FA absent du bouton « Fermer »")
	}
	csrf := trouver(t, reCSRF, page)
	b.post(adm, "/security/close-session", url.Values{"csrf": {csrf}, "session": {s.Ref()}})
	if code, _, _ := b.get(autre, "/account"); code != http.StatusOK {
		t.Fatalf("session fermée sans code 2FA : %d", code)
	}
	b.post(adm, "/security/close-session", url.Values{"csrf": {csrf}, "session": {s.Ref()}, "code": {b.code(secret)}})
	if b.nbAppareils() != 0 {
		t.Error("appareil de confiance de la session non oublié")
	}
	if code, _, _ := b.get(autre, "/account"); code != http.StatusSeeOther {
		t.Errorf("session encore ouverte (ou revenue du disque) : %d", code)
	}
	if code, _, _ := b.get(adm, "/account"); code != http.StatusOK {
		t.Errorf("session de l'admin perdue : %d", code)
	}
}

// Point 6 : « Effacer la 2FA » et « mot de passe + effacer les secours »
// retirent aussi le lien de connexion unique.
func TestEffacerSecoursRetireLienOIDC(t *testing.T) {
	b := nouveauBanc(t)
	ctx := context.Background()
	adm, secret := b.premierAdmin("admin", mdpAdmin)
	id := b.compteLea()
	lier := func() {
		if _, err := b.db.ExecContext(ctx, `UPDATE utilisateurs SET oidc_sujet = 'https://idp|lea' WHERE id = ?`, id); err != nil {
			t.Fatal(err)
		}
	}
	lier()
	b.post(adm, "/users", url.Values{"csrf": {b.csrf(adm, "/users")}, "action": {"reinitialiser_2fa"}, "nom": {"lea"},
		"mot_de_passe": {"nouveau mot de passe de lea"}, "code": {b.code(secret)}})
	if u, _ := auth.LireUtilisateur(ctx, b.db, "lea"); u.TOTP != "" || u.SujetOIDC != "" {
		t.Errorf("après « Effacer la 2FA » : 2FA %q, lien %q", u.TOTP, u.SujetOIDC)
	}
	lier()
	b.post(adm, "/users", url.Values{"csrf": {b.csrf(adm, "/users")}, "action": {"mot_de_passe"}, "nom": {"lea"},
		"mot_de_passe": {"encore un mot de passe de lea"}, "code": {b.code(secret)}})
	if u, _ := auth.LireUtilisateur(ctx, b.db, "lea"); u.SujetOIDC == "" {
		t.Error("lien retiré sans la case « effacer aussi »")
	}
	b.post(adm, "/users", url.Values{"csrf": {b.csrf(adm, "/users")}, "action": {"mot_de_passe"}, "nom": {"lea"},
		"mot_de_passe": {"toujours un mot de passe de lea"}, "effacer_secours": {"1"}, "code": {b.code(secret)}})
	if u, _ := auth.LireUtilisateur(ctx, b.db, "lea"); u.SujetOIDC != "" {
		t.Errorf("lien gardé après « effacer aussi » : %q", u.SujetOIDC)
	}
}

// Point 8 : « Rester connecté » coché à la toute première connexion (2FA
// créée à ce moment) : l'appareil garde la bonne génération et revient
// après un redémarrage.
func TestConfiancePremiereConnexion(t *testing.T) {
	b := nouveauBanc(t)
	ctx := context.Background()
	b.premierAdmin("admin", mdpAdmin)
	if err := auth.CreerUtilisateur(ctx, b.db, "bob", auth.RoleLecture, "mot de passe de bob", "test", "", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	c := b.client()
	if code, _, h := b.post(c, "/login", url.Values{"nom": {"bob"}, "mot_de_passe": {"mot de passe de bob"}, "confiance": {"1"}}); code != http.StatusSeeOther || h.Get("Location") != "/login/2fa-setup" {
		t.Fatalf("connexion : %d %s", code, h.Get("Location"))
	}
	_, corps, _ := b.get(c, "/login/2fa-setup")
	secret := strings.ReplaceAll(trouver(t, reSecret, corps), " ", "")
	if code, _, _ := b.post(c, "/login/2fa-setup", url.Values{"csrf": {trouver(t, reCSRF, corps)}, "code": {b.code(secret)}}); code != http.StatusSeeOther {
		t.Fatalf("création de la 2FA : %d", code)
	}
	u, _ := auth.LireUtilisateur(ctx, b.db, "bob")
	var gen int64
	if err := b.db.QueryRowContext(ctx, `SELECT generation FROM appareils_confiance WHERE utilisateur_id = ?`, u.ID).Scan(&gen); err != nil {
		t.Fatalf("appareil de confiance absent : %v", err)
	}
	if gen != u.Generation {
		t.Errorf("génération de l'appareil %d, du compte %d", gen, u.Generation)
	}
	b.c.sessions = auth.NouveauMagasin() // « redémarrage »
	if code, _, _ := b.get(c, "/account"); code != http.StatusOK {
		t.Errorf("appareil de confiance refusé après redémarrage : %d", code)
	}
}

// Rôle remis par l'annulation automatique : les sessions du compte sont
// fermées, comme pour tout changement de rôle (SPEC § 181, revue du 10/12).
func TestRevue10DecAnnulationRoleFermeSessions(t *testing.T) {
	b := nouveauBanc(t)
	_, _ = b.premierAdmin("admin", mdpAdmin)
	ctx := context.Background()
	t0 := b.h.maintenant()
	if err := auth.CreerUtilisateur(ctx, b.db, "alice", auth.RoleAdmin, "une autre longue phrase", "test", "", t0); err != nil {
		t.Fatal(err)
	}
	// alice se rétrograde elle-même (en attente de confirmation).
	if err := auth.DefinirRole(ctx, b.db, "alice", auth.RoleLecture, "web:alice", "", t0); err != nil {
		t.Fatal(err)
	}
	if _, err := DemanderConfirmationRole(ctx, b.db, "alice", auth.RoleAdmin, "web:alice", t0); err != nil {
		t.Fatal(err)
	}
	avant, _ := auth.LireUtilisateur(ctx, b.db, "alice")
	n, err := AnnulerExpires(ctx, b.db, t0.Add(3*time.Minute))
	if err != nil || n != 1 {
		t.Fatalf("annulation : n=%d err=%v", n, err)
	}
	apres, _ := auth.LireUtilisateur(ctx, b.db, "alice")
	if apres.Role != auth.RoleAdmin {
		t.Fatalf("rôle remis : %s, attendu admin", apres.Role)
	}
	if apres.Generation <= avant.Generation {
		t.Errorf("génération %d → %d : les sessions d'alice restent ouvertes après le changement de rôle", avant.Generation, apres.Generation)
	}
}
