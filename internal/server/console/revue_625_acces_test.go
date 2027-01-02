// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/auth"
	"mirador-stack/internal/server/crowdsec/fausselapi"
	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/secrets"
)

// Accès à Mirador (SPEC § 625) : retour de la connexion unique depuis un autre
// site, sessions fermées quand son réglage change, expressions de masquage.

// bancOIDC : banc avec un fournisseur d'identité simulé et réglé.
func bancOIDC(t *testing.T) (b *banc, i *idpTest, adm *http.Client, secret string) {
	t.Helper()
	b = nouveauBanc(t)
	i = nouvelIdP(t, b.h.maintenant)
	adm, secret = b.premierAdmin("admin", mdpAdmin)
	b.reglerOIDC(ReglagesOIDC{Actif: true, Emetteur: i.srv.URL, ClientID: "mirador", Interface: "https://mirador.exemple.fr",
		Creer: true, GroupeAdmin: "admins"})
	return b, i, adm, secret
}

func (b *banc) reglerOIDC(r ReglagesOIDC) {
	b.t.Helper()
	r.Secret, _ = secrets.Chiffrer(cleTest, usageSecretOIDC, "secret-du-client")
	reg, _ := json.Marshal(r)
	if err := ecrireReglage(context.Background(), b.db, cleReglageOIDC, string(reg), "test", b.h.maintenant()); err != nil {
		b.t.Fatal(err)
	}
}

var reRelais = regexp.MustCompile(`http-equiv="refresh" content="0;url=([^"]+)"`)

// venirDAilleurs : ce que fait un navigateur renvoyé vers Mirador par un autre
// site. Tant qu'il suit des redirections, la visite reste « d'un autre site » :
// le cookie de session (SameSite=Strict) n'est pas envoyé. Une page affichée
// puis rechargée repart de Mirador. Rend la page d'arrivée et son adresse.
func (b *banc) venirDAilleurs(c *http.Client, chemin string) (int, string, string) {
	b.t.Helper()
	ailleurs := true
	for n := 0; n < 8; n++ {
		r, _ := http.NewRequest(http.MethodGet, b.srv.URL+chemin, nil)
		r.Header.Set("Sec-Fetch-Mode", "navigate")
		r.Header.Set("Sec-Fetch-Dest", "document")
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		envoi := *c
		if ailleurs {
			r.Header.Set("Sec-Fetch-Site", "cross-site")
			envoi.Jar = nil
			for _, ck := range c.Jar.Cookies(r.URL) {
				if ck.Name != auth.NomCookie {
					r.AddCookie(ck)
				}
			}
		}
		rep, err := envoi.Do(r)
		if err != nil {
			b.t.Fatal(err)
		}
		corps, _ := io.ReadAll(rep.Body)
		rep.Body.Close()
		if ailleurs {
			c.Jar.SetCookies(r.URL, rep.Cookies())
		}
		if rep.StatusCode == http.StatusSeeOther {
			chemin = rep.Header.Get("Location")
			continue
		}
		if m := reRelais.FindStringSubmatch(string(corps)); m != nil {
			chemin, ailleurs = html.UnescapeString(m[1]), false
			continue
		}
		return rep.StatusCode, string(corps), chemin
	}
	b.t.Fatal("le navigateur tourne en rond : " + chemin)
	return 0, "", ""
}

// partirOIDC : clic sur le bouton ; rend l'adresse de retour que le
// fournisseur donnera au navigateur.
func (b *banc) partirOIDC(c *http.Client, i *idpTest, depart string, qui map[string]any) string {
	b.t.Helper()
	_, _, h := b.get(c, depart)
	loc, err := url.Parse(h.Get("Location"))
	if err != nil || !strings.HasPrefix(loc.String(), i.srv.URL+"/auth") {
		b.t.Fatalf("départ %s : %q", depart, h.Get("Location"))
	}
	i.mu.Lock()
	i.nonce, i.qui = loc.Query().Get("nonce"), qui
	i.mu.Unlock()
	return "/login/oidc/callback?code=bon-code&session_state=abc&state=" + url.QueryEscape(loc.Query().Get("state"))
}

func TestRetourOIDCDepuisUnAutreSite(t *testing.T) {
	b, i, adm, secret := bancOIDC(t)
	// Compte « lecture » : connecté, à l'accueil.
	lea := b.client()
	retour := b.partirOIDC(lea, i, "/login/oidc", map[string]any{"sub": "u-lea", "preferred_username": "lea"})
	if code, _, ou := b.venirDAilleurs(lea, retour); code != http.StatusOK || ou != "/" {
		t.Errorf("compte lecture : %d %s", code, ou)
	}
	// Une seule fois : le même retour rejoué est refusé.
	if code, _, _ := b.venirDAilleurs(lea, retour); code != http.StatusUnauthorized {
		t.Errorf("retour rejoué : %d", code)
	}
	// Administrateur : étape 2FA (ici à créer).
	max := b.client()
	retour = b.partirOIDC(max, i, "/login/oidc", map[string]any{"sub": "u-max", "preferred_username": "max", "groups": []string{"admins"}})
	if code, _, ou := b.venirDAilleurs(max, retour); code != http.StatusOK || ou != "/login/2fa-setup" {
		t.Errorf("administrateur : %d %s", code, ou)
	}
	// « Lier mon compte ».
	b.post(adm, "/account/oidc", url.Values{"csrf": {b.csrf(adm, "/account")}, "code": {b.code(secret)}})
	retour = b.partirOIDC(adm, i, "/account/oidc", map[string]any{"sub": "u-admin"})
	// Le même retour ouvert dans un autre navigateur ne lie rien.
	if code, _, _ := b.venirDAilleurs(b.client(), retour); code != http.StatusUnauthorized {
		t.Errorf("liaison dans un autre navigateur : %d", code)
	}
	if code, _, ou := b.venirDAilleurs(adm, retour); code != http.StatusOK || ou != "/account#oidc" {
		t.Errorf("liaison : %d %s", code, ou)
	}
	if u, _ := auth.LireUtilisateur(context.Background(), b.db, "admin"); u.SujetOIDC != i.srv.URL+"|u-admin" {
		t.Errorf("compte non lié : %q", u.SujetOIDC)
	}
	// La page relais ne reprend que les paramètres connus, et ne boucle pas.
	r, _ := http.NewRequest(http.MethodGet, b.srv.URL+`/login/oidc/callback?state="><script>&x=%0d%0aA`, nil)
	for k, v := range map[string]string{"Mode": "navigate", "Dest": "document", "Site": "cross-site"} {
		r.Header.Set("Sec-Fetch-"+k, v)
	}
	rep, err := b.client().Do(r)
	if err != nil {
		t.Fatal(err)
	}
	corps, _ := io.ReadAll(rep.Body)
	rep.Body.Close()
	if strings.Contains(string(corps), "<script") || strings.Contains(string(corps), "x=") || rep.Header.Get("Cache-Control") != "no-store" {
		t.Errorf("page relais : %s %v", corps, rep.Header)
	}
}

// Réglage de la connexion unique changé (SPEC § 625) : les sessions qu'elle a
// ouvertes sont fermées, jamais celle de l'administrateur qui règle.
func TestSessionsFermeesAvecLaConnexionUnique(t *testing.T) {
	b, i, adm, secret := bancOIDC(t)
	ouvrir := func(nom string) *http.Client {
		t.Helper()
		c := b.client()
		if code, _, loc := b.connexionSSO(c, i, "/login/oidc", map[string]any{"sub": "u-" + nom, "preferred_username": nom}); code != http.StatusSeeOther || loc != "/" {
			t.Fatalf("connexion de %s : %d %s", nom, code, loc)
		}
		return c
	}
	ouverte := func(c *http.Client) bool { code, _, _ := b.get(c, "/machines"); return code == http.StatusOK }
	actuel := ReglagesOIDC{Actif: true, Emetteur: i.srv.URL, ClientID: "mirador", Interface: "https://mirador.exemple.fr", Creer: true}
	// regler : ce que fait l'enregistrement, sans le contrôle « https » du
	// formulaire (le fournisseur de l'essai est en http).
	regler := func(c *http.Client, n ReglagesOIDC) int {
		t.Helper()
		u, _ := url.Parse(b.srv.URL)
		s := ""
		for _, ck := range c.Jar.Cookies(u) {
			if ck.Name == auth.NomCookie {
				s = b.c.sessions.Lire(ck.Value).Empreinte
			}
		}
		avant := actuel
		actuel = n
		b.reglerOIDC(n)
		return b.c.fermerSessionsOIDC(avant, n, s)
	}
	// Rien d'important de changé : personne n'est dehors.
	lea := ouvrir("lea")
	n := actuel
	n.Bouton = "Entrer"
	if f := regler(adm, n); f != 0 || !ouverte(lea) {
		t.Errorf("texte du bouton changé : %d session fermée", f)
	}
	// 2FA demandée à tous : la session ouverte sans code est fermée.
	n.DeuxFacteursTous = true
	if f := regler(adm, n); f != 1 || ouverte(lea) || !ouverte(adm) {
		t.Errorf("2FA pour tous : %d fermée, lea ouverte %v, admin %v", f, ouverte(lea), ouverte(adm))
	}
	n.DeuxFacteursTous = false
	regler(adm, n)
	// Autre fournisseur.
	lea = ouvrir("lea")
	n.ClientID = "autre"
	if f := regler(adm, n); f != 1 || ouverte(lea) || !ouverte(adm) {
		t.Errorf("autre client : %d fermée, lea ouverte %v, admin %v", f, ouverte(lea), ouverte(adm))
	}
	n.ClientID = "mirador"
	regler(adm, n)
	// L'administrateur entré lui-même par la connexion unique (2FA donnée) la
	// coupe par la page : sa session reste, celle d'un autre se ferme.
	b.lierSSO(adm, secret, i, map[string]any{"sub": "u-admin"})
	sso := b.client()
	_, _, loc := b.connexionSSO(sso, i, "/login/oidc", map[string]any{"sub": "u-admin"})
	_, corps, _ := b.get(sso, loc)
	if code, _, h := b.post(sso, "/login/code", url.Values{"csrf": {trouver(t, reCSRF, corps)}, "code": {b.code(secret)}}); code != http.StatusSeeOther || strings.HasPrefix(h.Get("Location"), "/login") {
		t.Fatalf("code : %d %s", code, h.Get("Location"))
	}
	lea = ouvrir("lea")
	b.post(sso, "/settings/sso", url.Values{"csrf": {b.csrf(sso, "/settings/sso")}, "code": {b.code(secret)}})
	if b.c.lireOIDC(context.Background()).Actif {
		t.Fatal("connexion unique pas coupée")
	}
	if ouverte(lea) || !ouverte(sso) || !ouverte(adm) {
		t.Errorf("coupée : lea %v (attendu fermée), admin par elle %v, admin par mot de passe %v", ouverte(lea), ouverte(sso), ouverte(adm))
	}
	_, corps, _ = b.get(sso, "/settings/sso")
	if !strings.Contains(corps, "ferme les sessions ouvertes par elle") {
		t.Error("la page ne dit pas que les sessions sont fermées")
	}
}

// Expressions de masquage personnelles (SPEC § 625) : un compte « lecture » en
// voit le nombre, jamais le texte, même dans une ligne d'audit déjà écrite.
func TestExpressionsDeMasquageReservees(t *testing.T) {
	b := nouveauBanc(t)
	adm, _ := b.premierAdmin("admin", mdpAdmin)
	lea := b.connecterLecture(t)
	ctx, secret, autre := context.Background(), "MonMotDePasseUsine42", "AutreNomPrive77"
	for _, doc := range []string{
		`{"masquage_perso":["` + secret + `"],"intervalle":"30s"}`,
		`{"masquage_perso":["` + autre + `"],"intervalle":"30s"}`, // même nombre, autre texte
		`{"masquage_perso":["` + secret + `","` + autre + `"],"intervalle":"30s"}`,
	} {
		if err := flotte.DefinirConfig(ctx, b.db, "defaut", []byte(doc), "web:admin", b.h.maintenant()); err != nil {
			t.Fatal(err)
		}
	}
	_, _ = b.db.Exec(`INSERT INTO audit(le, qui, action, objet, avant, apres, adresse) VALUES (?, 'web:admin', 'config_agent', 'defaut', '{"masquage_perso":["`+secret+`', '', '')`, b.h.maintenant().Unix())
	b.machinesApprouvees(t, "web1")
	var id int64
	_ = b.db.QueryRow(`SELECT id FROM machines WHERE nom = 'web1'`).Scan(&id)
	pages := []string{"/settings/agents", "/settings/agents?portee=machine:" + strconv.FormatInt(id, 10), "/audit", "/audit?p=tout&q=" + secret, "/audit.csv", "/events", "/machines/web1"}
	for _, p := range pages {
		code, corps, _ := b.get(lea, p)
		if code != http.StatusOK || strings.Contains(strings.ReplaceAll(corps, "q="+secret, ""), secret) && p != pages[3] || strings.Contains(corps, autre) {
			t.Errorf("%s : %d, expression lisible par un compte « lecture »", p, code)
		}
	}
	for _, p := range pages[:2] {
		if _, corps, _ := b.get(lea, p); !strings.Contains(corps, "2 expressions") {
			t.Errorf("%s : nombre d'expressions absent", p)
		}
		if _, corps, _ := b.get(adm, p); !strings.Contains(corps, autre) {
			t.Errorf("%s : l'administrateur ne voit plus ses expressions", p)
		}
	}
	_, corps, _ := b.get(lea, "/audit.csv")
	for _, x := range []string{"1 expression", "1 expression •••", "2 expressions", "intervalle"} {
		if !strings.Contains(corps, x) {
			t.Errorf("audit.csv : %q absent", x)
		}
	}
	// Chercher le texte ne dit pas non plus s'il existe.
	_, trouve, _ := b.get(lea, "/audit.csv?q="+secret)
	if strings.Contains(trouve, "config_agent") {
		t.Error("la recherche d'un compte « lecture » trouve l'expression")
	}
	if _, trouve, _ = b.get(adm, "/audit.csv?q="+secret); !strings.Contains(trouve, secret) {
		t.Error("l'administrateur ne la trouve plus")
	}
}

// Exports CrowdSec lus case par case : aucune formule pour un tableur, quel
// que soit le signe où il coupe les colonnes, et jamais le mot de passe.
func TestExportCrowdsecCaseParCase(t *testing.T) {
	b := nouveauBanc(t)
	b.h.avancer(time.Since(b.h.maintenant())) // le faux CrowdSec vit à l'heure réelle
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	s, faux, adresse := b.crowdsecEssai(t)
	m, piege := b.h.maintenant(), func(s string) string { return "=1+1;@" + s + ",=2+2" }
	faux.Ajouter(fausselapi.Alerte{T: m.Add(-time.Hour), Scenario: piege("s"), Machine: piege("m"), Valeur: piege("v"), Portee: piege("p"), Pays: "=A", AS: piege("a"), N: 6,
		Evenements: []map[string]string{{"target_fqdn": piege("c"), "http_path": piege("h")}},
		Decisions:  []fausselapi.Decision{{Origine: piege("o"), Genre: piege("g"), Scenario: piege("s"), Fin: m.Add(3 * time.Hour)}}})
	b.post(cl, cheminCrowdsec, url.Values{"csrf": {b.csrf(cl, cheminCrowdsec)}, "action": {"enregistrer"}, "adresse": {adresse + "/v1/"}, "nom": {"=essai"}, "compte": {fausselapi.Compte}, "mdp": {fausselapi.MotDePasse}})
	if err := s.Tour(t.Context(), m); err != nil {
		t.Fatal(err)
	}
	for _, vue := range []string{"alertes", "bannissements"} {
		for _, f := range []string{"csv", "json"} {
			if _, corps, _ := b.get(cl, "/crowdsec."+f+"?vue="+vue); strings.Contains(corps, fausselapi.MotDePasse) {
				t.Errorf("%s en %s : mot de passe dans l'export", vue, f)
			}
		}
		_, corps, _ := b.get(cl, "/crowdsec.csv?vue="+vue)
		r := csv.NewReader(strings.NewReader(strings.TrimPrefix(corps, "\ufeff")))
		r.Comma = ';'
		l, err := r.ReadAll()
		if err != nil || len(l) != 2 {
			t.Fatalf("%s : %v, %q", vue, err, l)
		}
		pieges := 0
		for i, x := range l[1] {
			if strings.Contains(x, "1+1") {
				pieges++
			}
			if regexp.MustCompile(`(^|[;,\t\r\n][\s"]*)[=+\-@\t\r]`).MatchString(x) {
				t.Errorf("%s, colonne %q : %q serait une formule", vue, l[0][i], x)
			}
		}
		if pieges < 4 {
			t.Errorf("%s : %d cases piégées seulement : %q", vue, pieges, l[1])
		}
	}
}
