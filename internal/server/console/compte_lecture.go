// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"bytes"
	"html"
	"net/http"
	"net/url"
	"strings"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/auth"
)

// Compte sans droit d'administration et session finie (SPEC § 571) : une vraie
// page à la place d'un texte brut, pas de lien vers un refus, et des champs
// bloqués quand rien ne peut être enregistré.

// pagesAdmin : pages réservées au rôle admin (routes « c.admin » en GET ;
// TestPagesAdmin vérifie que la liste suit les routes). « * » : un nom.
var pagesAdmin = []string{"/address", "/users", "/security", "/setup", "/explorer", "/explorer/data", "/integrations", "/integrations/webhooks/*",
	cheminCrowdsec, "/crowdsec.csv", "/crowdsec.json", cheminCrowdsec + "/alert/*", cheminTunnels, cheminReprise, cheminDomotique,
	"/cybersecurity", "/cybersecurity/live", "/cybersecurity/live/stream", cheminMail, "/mail.csv", "/mail/message/*", cheminListeMail,
	"/dashboards/*/delete", "/dashboards/*/edit", "/dashboards/*/labels", "/dashboards/*/panel", "/data/machine-search", "/data/mail",
	"/logs/alerts", "/machines/add", "/machines/msi", "/machines/*/delete", "/machines/*/rename", "/machines/*/verify", "/mute/preview",
	"/settings/backups/download/*", "/settings/export.yaml", "/settings/olvid", "/settings/olvid/install", "/settings/sso"}

// ecrituresLecture : formulaires qu'un compte lecture peut envoyer (routes
// « c.lecture » et « c.limite » en POST ; TestEcrituresLecture les compare).
var ecrituresLecture = []string{"/account/2fa", "/account/2fa-cancel", "/account/2fa-confirm", "/account/appearance", "/account/help",
	"/account/home", "/account/language", "/account/menu", "/account/oidc", "/account/passkey/delete", "/account/passkey/prepare",
	"/account/passkey/save", "/account/password", "/account/push/subscribe", "/account/push/test", "/account/push/unsubscribe",
	"/account/recovery-codes", "/account/shapes", "/account/theme", "/account/views", "/admin-mode/exit", "/confirm", "/logout",
	"/logs/searches", "/web-traffic/requests/searches", "/settings/agents/masking"}

// ouverteLecture : ce lien mène-t-il à une page qu'un compte lecture peut
// ouvrir ? Le refus lui-même est fait par le serveur (protegerP) : ceci ne
// sert qu'à ne pas proposer un lien mort.
func ouverteLecture(adresse string) bool {
	u, err := url.Parse(adresse)
	return err == nil && !correspond(u.EscapedPath(), pagesAdmin)
}

// correspond : ce chemin suit-il un des modèles ? « * » : un morceau non vide.
func correspond(chemin string, modeles []string) bool {
	morceaux := strings.Split(chemin, "/")
	for _, p := range modeles {
		ps := strings.Split(p, "/")
		if len(ps) != len(morceaux) {
			continue
		}
		pareil := true
		for i := range ps {
			pareil = pareil && (ps[i] == morceaux[i] || ps[i] == "*" && morceaux[i] != "")
		}
		if pareil {
			return true
		}
	}
	return false
}

// marqueLecture : repère posé par base.html en haut de la page d'un compte
// lecture, remplacé par « Lecture seule » si un formulaire y est bloqué.
const marqueLecture = "<!--mirador:lecture-->"

// bloquerFormulaires : dans la page d'un compte lecture, les champs d'un
// formulaire que le serveur refuserait sont montrés mais ne changent plus
// (attribut « disabled »). Un seul endroit, plutôt qu'une condition par champ
// dans les gabarits. bloque : au moins un champ visible est concerné.
// Coût : une lecture de la page, pour ces comptes seulement.
func bloquerFormulaires(page []byte) (out []byte, bloque bool) {
	out = make([]byte, 0, len(page)+1024)
	for {
		i := bytes.Index(page, []byte("<form"))
		if i < 0 {
			return append(out, page...), bloque
		}
		n := bytes.Index(page[i:], []byte("</form>"))
		fin := finBalise(page[i:])
		if n < 0 || fin < 0 || fin > n {
			return append(out, page...), bloque
		}
		n += i
		fin += i
		out = append(out, page[:fin]...)
		balise := string(page[i:fin])
		if !strings.Contains(balise, `method="post"`) || correspond(cheminEnvoi(balise), ecrituresLecture) {
			out = append(out, page[fin:n]...)
		} else {
			var b bool
			out, b = bloquerChamps(out, page[fin:n])
			bloque = bloque || b
		}
		page = page[n:]
	}
}

// cheminEnvoi : adresse où part un formulaire, sans paramètres ; vide : la
// page elle-même, jamais ouverte aux envois d'un compte lecture.
func cheminEnvoi(balise string) string {
	_, a, ok := strings.Cut(balise, ` action="`)
	if !ok {
		return ""
	}
	a, _, _ = strings.Cut(a, `"`)
	a = html.UnescapeString(a)
	if i := strings.IndexAny(a, "?#"); i >= 0 {
		a = a[:i]
	}
	return a
}

// champsBloques : balises des champs. Les autres boutons (« type=button » :
// copier, déplier) n'envoient rien et restent utilisables.
var champsBloques = [][]byte{[]byte("<input"), []byte("<select"), []byte("<textarea"), []byte("<button")}

func bloquerChamps(out, corps []byte) ([]byte, bool) {
	bloque := false
	for {
		i := bytes.IndexByte(corps, '<')
		if i < 0 {
			return append(out, corps...), bloque
		}
		out = append(out, corps[:i]...)
		corps = corps[i:]
		fin := finBalise(corps)
		if fin < 0 {
			return append(out, corps...), bloque
		}
		balise := corps[:fin]
		corps = corps[fin:]
		for _, d := range champsBloques {
			if !bytes.HasPrefix(balise, d) || len(balise) <= len(d) || (balise[len(d)] != ' ' && balise[len(d)] != '>' && balise[len(d)] != '\n') {
				continue
			}
			if bytes.Contains(balise, []byte(`type="hidden"`)) || bytes.Contains(balise, []byte(`type="button"`)) {
				break
			}
			bloque = true
			if !bytes.Contains(balise, []byte(" disabled")) {
				out = append(append(out, d...), " disabled"...)
				balise = balise[len(d):]
			}
			break
		}
		out = append(out, balise...)
	}
}

// finBalise : place juste après le « > » qui ferme la première balise ; un
// « > » entre guillemets ne compte pas. -1 : pas fermée.
func finBalise(b []byte) int {
	guillemet := false
	for i, x := range b {
		switch {
		case x == '"':
			guillemet = !guillemet
		case x == '>' && !guillemet:
			return i + 1
		}
	}
	return -1
}

// poserLecture : remplace le repère par la mention, ou l'enlève.
func poserLecture(page []byte, l i18n.Langue, bloque bool) []byte {
	mention := ""
	if bloque {
		mention = `<p class="message lecture-seule"><svg class="icone" aria-hidden="true"><use href="#i-cadenas"></use></svg><span>` +
			html.EscapeString(i18n.T(l, "Lecture seule : seul un administrateur peut faire des changements ici.")) + `</span></p>`
	}
	return bytes.Replace(page, []byte(marqueLecture), []byte(mention), 1)
}

// --- Page refusée --------------------------------------------------------------------

// pageVoulue : la réponse sera-t-elle montrée dans la fenêtre (lien suivi,
// formulaire envoyé) ? Non pour un appel de script, qui attend un texte court.
func pageVoulue(r *http.Request) bool {
	if r.Header.Get("X-Requested-With") != "" || r.Header.Get("X-CSRF") != "" {
		return false
	}
	if d := r.Header.Get("Sec-Fetch-Dest"); d != "" {
		return d == "document"
	}
	return strings.Contains(r.Header.Get("Accept"), "text/html") // navigateur ancien
}

// pageRefusee : ce que montre la page.
type pageRefusee struct{ Texte, Retour string }

// refuser : 403. Dans une fenêtre, une page de Mirador avec son menu ; pour un
// script, le texte seul. Le corps de la requête n'est jamais lu (SPEC § 34).
func (c *Console) refuser(q *req, texte string) {
	if !pageVoulue(q.r) {
		http.Error(q.w, q.T(texte), http.StatusForbidden)
		return
	}
	// Compte limité : le menu et les compteurs suivent son périmètre.
	if p := auth.PerimetreDe(q.u); p.Limite() && perimetreDe(q.r.Context()) == nil {
		pr, err := c.perimetreDuCompte(q.r.Context(), p)
		if err != nil {
			http.Error(q.w, q.T(texte), http.StatusForbidden)
			return
		}
		q.r = q.r.WithContext(avecPerimetre(q.r.Context(), pr))
	}
	d := pageRefusee{Texte: texte}
	if v := pageDOrigine(q.r); v != "/" && v != q.r.URL.RequestURI() {
		d.Retour = v
	}
	c.rendreCode(q, http.StatusForbidden, "refusee", "Page non autorisée", "", d)
}

// --- Session finie pendant une saisie ---------------------------------------------------

// nomCookieReprise : un formulaire a été envoyé alors que la session était
// finie. Le cookie ne dit que cela (« 1 ») ; la saisie reste dans l'onglet du
// navigateur (37-refused-form.js). SameSite=Lax : il doit survivre au retour
// d'une connexion unique (autre site).
const nomCookieReprise = "__Host-mirador-reprise"

// dureeReprise : la même que celle de la saisie gardée par le script.
const dureeReprise = 600

func poserCookieReprise(w http.ResponseWriter, valeur string, duree int) {
	http.SetCookie(w, &http.Cookie{Name: nomCookieReprise, Value: valeur, Path: "/", MaxAge: duree,
		HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode})
}

func repriseDemandee(r *http.Request) bool {
	ck, err := r.Cookie(nomCookieReprise)
	return err == nil && ck.Value == "1"
}
