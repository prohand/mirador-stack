// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"mirador-stack/internal/i18n"
)

// Les six points de SPEC § 571 : session finie pendant une saisie, page
// refusée, liens et champs d'un compte lecture, notes du journal d'audit.

// Les deux listes de compte_lecture.go suivent les routes.
func TestPagesAdmin(t *testing.T) {
	for _, r := range routesDuCode(t) {
		if strings.HasPrefix(r.chemin, "/login") || r.chemin == "/first-admin" {
			continue // avant la connexion
		}
		switch {
		case r.methode == "GET" && ouverteLecture(r.chemin) == r.admin:
			t.Errorf("GET %s (admin : %v) : à corriger dans pagesAdmin", r.chemin, r.admin)
		case r.methode == "POST" && correspond(r.chemin, ecrituresLecture) == r.admin:
			t.Errorf("POST %s (admin : %v) : à corriger dans ecrituresLecture", r.chemin, r.admin)
		}
	}
}

func TestBloquerFormulaires(t *testing.T) {
	page := `<form method="get"><input name="q"></form><form method="post" action="/account/password"><input name="ancien"></form>` +
		`<form method="post" title="a > b"><input type="hidden" name="csrf"><input name="a" value="1 > 0"><select name="s"><option>x</option></select>` +
		`<textarea name="t"></textarea><button type="button">Copier</button><button>Envoyer</button><input name="d" disabled></form><input name="hors">`
	out, bloque := bloquerFormulaires([]byte(page))
	veut := `<form method="get"><input name="q"></form><form method="post" action="/account/password"><input name="ancien"></form>` +
		`<form method="post" title="a > b"><input type="hidden" name="csrf"><input disabled name="a" value="1 > 0"><select disabled name="s"><option>x</option></select>` +
		`<textarea disabled name="t"></textarea><button type="button">Copier</button><button disabled>Envoyer</button><input name="d" disabled></form><input name="hors">`
	if string(out) != veut || !bloque {
		t.Errorf("bloque = %v\n%s", bloque, out)
	}
	// Seulement des champs cachés : rien à annoncer ; page coupée : inchangée.
	for _, p := range []string{`<form method="post" action="/x"><input type="hidden" name="a"></form>`, `<form method="post"><input name="a"`, `<form`} {
		if out, bloque := bloquerFormulaires([]byte(p)); bloque || string(out) != p {
			t.Errorf("%q → %q, %v", p, out, bloque)
		}
	}
}

// Compte lecture : page refusée habillée, texte court pour un script, pas de
// mode administration, champs bloqués, pas de lien vers un refus.
func TestCompteLecture571(t *testing.T) {
	b := nouveauBanc(t)
	adm, _ := b.premierAdmin("admin", mdpAdmin)
	lea := b.connecterLecture(t)
	navigateur := []string{"Sec-Fetch-Dest", "document", "Accept", "text/html", "Referer", b.srv.URL + "/alerts?vue=site"}
	resp, corps := b.getAvec(lea, "/users", navigateur...)
	page := string(corps)
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(page, "Réservé aux administrateurs.") || !strings.Contains(page, `data-utilisateur="lea"`) ||
		!strings.Contains(page, `href="/alerts?vue=site"`) {
		t.Errorf("page refusée : %d\n%s", resp.StatusCode, page)
	}
	for _, e := range [][]string{{"X-Requested-With", "fetch", "Accept", "text/html"}, {"Sec-Fetch-Dest", "empty", "Accept", "text/html"}, {"Accept", "*/*"}} {
		if resp, corps := b.getAvec(lea, "/users", e...); resp.StatusCode != http.StatusForbidden || strings.TrimSpace(string(corps)) != "réservé aux administrateurs" {
			t.Errorf("script %v : %d %q", e, resp.StatusCode, corps)
		}
	}
	if code, corps, _ := b.post(lea, "/settings/retention", url.Values{"brut": {"3"}}, "Sec-Fetch-Dest", "document"); code != http.StatusForbidden || !strings.Contains(corps, "Page non autorisée") {
		t.Errorf("formulaire refusé : %d", code)
	}
	const mention = "Lecture seule : seul un administrateur"
	reLibre := regexp.MustCompile(`<(?:input|select|textarea)( [^>]*name="(?:brut|fuseau|titre)")`)
	for _, p := range []string{"/settings/retention", "/settings/interface"} {
		_, corps, _ := b.get(lea, p)
		if !strings.Contains(corps, mention) || strings.Contains(corps, marqueLecture) {
			t.Errorf("%s : mention absente ou repère laissé", p)
		}
		ms := reLibre.FindAllStringSubmatch(corps, -1)
		for _, m := range ms {
			if !strings.Contains(m[1], " disabled") {
				t.Errorf("%s : champ libre :%s", p, m[1])
			}
		}
		if len(ms) == 0 {
			t.Errorf("%s : champ attendu absent", p)
		}
		if strings.Contains(corps, "data-bandeau-admin") {
			t.Errorf("%s : mode administration annoncé à un compte lecture", p)
		}
		if _, corps, _ := b.get(adm, p); strings.Contains(corps, mention) || strings.Contains(corps, marqueLecture) || !strings.Contains(corps, "data-bandeau-admin") {
			t.Errorf("%s : page de l'administrateur changée", p)
		}
	}
	if _, corps, _ := b.get(lea, "/account"); strings.Contains(corps, mention) || !strings.Contains(corps, `<input type="password" name="actuel" required`) {
		t.Error("« Mon compte » doit rester utilisable")
	}
	if s := b.sessionDuClient(lea); s == nil || !s.AdminJusqua.IsZero() {
		t.Error("mode administration ouvert pour un compte lecture")
	}
	reLien := regexp.MustCompile(`<a\b[^>]*\shref="(/[^"]*)"`)
	for _, p := range []string{"/", "/audit", "/mirador-health", "/settings", "/machines", "/alerts", "/probes", "/dashboards"} {
		_, corps, _ := b.get(lea, p)
		for _, l := range reLien.FindAllStringSubmatch(corps, -1) {
			if !ouverteLecture(l[1]) {
				t.Errorf("%s : lien vers %s, refusé à ce compte", p, l[1])
			}
		}
	}
}

// Formulaire envoyé après la fin de la session : connexion, même page, message.
func TestSessionFiniePendantSaisie(t *testing.T) {
	b := nouveauBanc(t)
	_, secret := b.premierAdmin("admin", mdpAdmin)
	c := b.client()
	form := url.Values{"csrf": {"perime"}, "brut": {"3"}}
	entetes := []string{"Sec-Fetch-Dest", "document", "Sec-Fetch-Site", "same-origin", "Referer", b.srv.URL + "/settings/retention?x=1"}
	code, _, h := b.post(c, "/settings/retention", form, entetes...)
	vers := h.Get("Location")
	if code != http.StatusSeeOther || vers != "/login?suite="+url.QueryEscape("/settings/retention?x=1") {
		t.Fatalf("formulaire sans session : %d %s", code, vers)
	}
	if ck := h.Get("Set-Cookie"); !strings.HasPrefix(ck, nomCookieReprise+"=1;") || !strings.Contains(ck, "HttpOnly") || !strings.Contains(ck, "Secure") || !strings.Contains(ck, "SameSite=Lax") {
		t.Errorf("cookie : %s", ck)
	}
	_, corps, _ := b.get(c, vers)
	if !strings.Contains(corps, "Session expirée : rien") {
		t.Error("la page de connexion ne dit pas pourquoi")
	}
	b.post(c, "/login", url.Values{"nom": {"admin"}, "mot_de_passe": {mdpAdmin}, "suite": {"/settings/retention?x=1"}})
	_, corps, _ = b.get(c, "/login/code")
	_, _, h = b.post(c, "/login/code", url.Values{"csrf": {trouver(t, reCSRF, corps)}, "code": {b.code(secret)}})
	if h.Get("Location") != "/settings/retention?x=1" {
		t.Fatalf("après la connexion : %s", h.Get("Location"))
	}
	if _, corps, _ = b.get(c, "/settings/retention?x=1"); !strings.Contains(corps, "La session avait expiré") || !strings.Contains(corps, "data-refus=") {
		t.Error("message absent au retour")
	}
	if _, corps, _ = b.get(c, "/settings/retention"); strings.Contains(corps, "La session avait expiré") {
		t.Error("message montré deux fois")
	}
	// Script : 401 comme avant ; autre site : refusé avant tout.
	if code, _, h := b.post(b.client(), "/settings/retention", form, "X-Requested-With", "fetch"); code != http.StatusUnauthorized || h.Get("Set-Cookie") != "" {
		t.Errorf("script sans session : %d", code)
	}
	if code, _, _ := b.post(b.client(), "/settings/retention", form, "Sec-Fetch-Dest", "document", "Sec-Fetch-Site", "cross-site"); code != http.StatusForbidden {
		t.Errorf("autre site : %d", code)
	}
}

func TestNotesDuJournal(t *testing.T) {
	avant := `{"nom":"X","note":"SPEC § 167 : posée par défaut \"ici\" (SPEC § 12)","pour":"5m"}`
	apres := `{"nom":"X","note":"SPEC § 540 : autre note","pour":"5m"}`
	x := ligneAudit{Action: "regle", Objet: "X", Avant: avant, Apres: apres}
	ch := changementsAudit(i18n.FR, x)
	if len(ch) != 1 || strings.Contains(ch[0].Avant+ch[0].Apres, "SPEC") || !strings.Contains(ch[0].Avant, "osée par défaut") {
		t.Errorf("changements : %+v", ch)
	}
	if d := jsonEtale(avant); strings.Contains(d, "SPEC") || !strings.Contains(d, `"note": "posée par défaut \"ici\""`) || !strings.Contains(d, `"pour": "5m"`) {
		t.Errorf("détail : %s", d)
	}
	for _, s := range []string{"", "texte libre note", `{"note":"à moi"}`} {
		if notesLisibles(s) != s {
			t.Errorf("%q changé en %q", s, notesLisibles(s))
		}
	}
}
