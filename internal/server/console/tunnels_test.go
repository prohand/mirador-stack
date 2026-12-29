// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"mirador-stack/internal/server/pangolin"
)

// Page « Tunnels » (SPEC § 411) : réglage essayé avant d'être gardé, clé
// jamais montrée ni envoyée ailleurs, retrait.
func TestPageTunnels(t *testing.T) {
	b := nouveauBanc(t)
	const cle = "id1.secret-essai"
	enLigne := "false"
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+cle {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = io.WriteString(w, `{"data":{"sites":[{"siteId":1,"name":"<b>Bureau","type":"newt","online":`+enLigne+`,"newtVersion":"1.5.0","megabytesIn":2,"megabytesOut":0,"resourceCount":3},
			{"siteId":2,"name":"Atelier","type":"wireguard","online":true},{"siteId":3,"name":"neuf","type":"newt","online":false},
			{"siteId":4,"name":"Local","type":"local"}],"pagination":{"total":4}}}`)
	}))
	defer srv.Close()
	s := &pangolin.Suivi{DB: b.c.db, Cle: cleTest, Journal: b.c.journal, HTTP: srv.Client()}
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	if code, _, _ := b.get(cl, cheminTunnels); code != http.StatusNotFound {
		t.Error("sans suivi", code)
	}
	b.c.opt.Pangolin = s
	poster := func(v url.Values) string {
		t.Helper()
		v.Set("csrf", b.csrf(cl, cheminTunnels))
		b.post(cl, cheminTunnels, v)
		_, corps, _ := b.get(cl, cheminTunnels)
		return corps
	}
	_, corps, _ := b.get(cl, cheminTunnels)
	pageContient(t, corps, []string{"Ajouter un serveur", "List Sites"}, []string{"Relire maintenant", `href="/tunnels"`})
	ajout := func(cle, org, nom string) url.Values {
		return url.Values{"action": {"enregistrer"}, "adresse": {srv.URL + "/v1/docs"}, "org": {org}, "nom": {nom}, "cle_api": {cle}}
	}
	pageContient(t, poster(ajout("fausse", "maison", "VPS")), []string{"message erreur", "Pangolin refuse la clé"}, []string{"serveur-1"})
	pageContient(t, poster(ajout(cle, "../x", "VPS")), []string{"message erreur"}, []string{"serveur-1"})
	pageContient(t, poster(ajout("a b", "maison", "VPS")), []string{"message erreur"}, []string{"serveur-1"})
	pageContient(t, poster(ajout(cle, "maison", "VPS")), []string{"Serveur Pangolin enregistré : 4 sites", "première lecture en attente", `href="/tunnels"`}, []string{cle})
	pageContient(t, poster(ajout(cle, "maison", "Autre")), []string{"Cette organisation est déjà suivie"}, []string{"serveur-2"})
	pageContient(t, poster(ajout(cle, "bureau", "vps")), []string{"Nom déjà pris"}, []string{"serveur-2"})
	if err := s.Tour(context.Background(), b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	_, corps, _ = b.get(cl, cheminTunnels)
	pageContient(t, corps, []string{"1 coupé", "&lt;b&gt;Bureau", "1.5.0", "WireGuard", "jamais connecté", "Sites locaux : 1."}, []string{"<b>Bureau", "tout est ouvert", cle})
	if strings.Index(corps, "Bureau") > strings.Index(corps, "Atelier") {
		t.Error("le tunnel coupé doit venir en premier")
	}
	_, corps, _ = b.get(cl, "/integrations")
	pageContient(t, corps, []string{"Pangolin", "1 tunnel ouvert · 1 coupé"}, nil)
	// Clé gardée si le champ est vide ; jamais envoyée à une autre adresse.
	v := ajout("", "maison", "VPS 1")
	v.Set("serveur", "1")
	pageContient(t, poster(v), []string{"Serveur Pangolin enregistré", "VPS 1"}, nil)
	v.Set("adresse", "https://ailleurs.example")
	pageContient(t, poster(v), []string{"saisir aussi la clé"}, nil)
	// Tous ouverts.
	enLigne = "true"
	_ = s.Tour(context.Background(), b.h.maintenant())
	_, corps, _ = b.get(cl, cheminTunnels)
	pageContient(t, corps, []string{"tout est ouvert"}, []string{"1 coupé"})
	var brut string
	if err := b.db.QueryRow(`SELECT valeur FROM reglages WHERE cle = 'pangolin'`).Scan(&brut); err != nil || strings.Contains(brut, "secret") {
		t.Errorf("%v %s", err, brut)
	}
	lecteur := b.connecterLecture(t)
	for _, f := range []func() int{func() int { x, _, _ := b.get(lecteur, cheminTunnels); return x },
		func() int { x, _, _ := b.post(lecteur, cheminTunnels, url.Values{}); return x }} {
		if x := f(); x != http.StatusForbidden {
			t.Error("ouvert à un compte lecture", x)
		}
	}
	pageContient(t, poster(url.Values{"action": {"retirer"}, "serveur": {"9"}}), []string{"Serveur introuvable", "serveur-1"}, nil)
	pageContient(t, poster(url.Values{"action": {"retirer"}, "serveur": {"1"}}), []string{"clé supprimée"}, []string{`id="serveur-1"`})
	if b.nbAudit("pangolin_regle") != 2 || b.nbAudit("pangolin_retire") != 1 || s.Regle() {
		t.Error("audit", b.nbAudit("pangolin_regle"), b.nbAudit("pangolin_retire"))
	}
}
