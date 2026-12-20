// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"

	"mirador-stack/internal/server/auth"
)

// Thème par utilisateur (SPEC § 25) : sélecteur Jour / Nuit / Auto en bas
// du menu. Le navigateur change le thème tout de suite (mirador.js) et
// l'enregistre ici ; sans JavaScript, le formulaire recharge la page.

func (c *Console) routesTheme() {
	c.mux.HandleFunc("POST /account/theme", c.limite(c.postTheme))
	c.mux.HandleFunc("POST /account/menu", c.lecture(c.postMenu))           // menu réorganisé (SPEC § 79)
	c.mux.HandleFunc("GET "+cheminCompteursMenu, c.limite(c.compteursMenu)) // compteurs du menu à jour (SPEC § 221)
	c.mux.HandleFunc("POST /account/home", c.lecture(c.postAccueil))        // vue d'ensemble réorganisée (SPEC § 83)
	c.mux.HandleFunc("POST /account/help", c.limite(c.postAides))
	c.mux.HandleFunc("POST /account/shapes", c.limite(c.postFormes))        // formes en plus des couleurs (SPEC § 248.6)
	c.mux.HandleFunc("POST /account/appearance", c.limite(c.postApparence)) // apparence de l'interface (SPEC § 253)
	c.mux.HandleFunc("POST /account/language", c.limite(c.postLangue))      // langue (SPEC § 159)
	c.mux.HandleFunc("POST /account/views", c.limite(c.postVues))           // anciens choix du navigateur repris (SPEC § 182)
}

// postAides : bouton « Avec aides / Sans aides » du menu (SPEC § 26).
func (c *Console) postAides(q *req) {
	v := q.r.PostFormValue("aides")
	if v != "avec" && v != "sans" {
		http.Error(q.w, q.T("choix inconnu"), http.StatusBadRequest)
		return
	}
	if err := auth.DefinirAides(q.r.Context(), c.db, q.u.ID, v == "sans"); err != nil {
		http.Error(q.w, q.T(err.Error()), http.StatusInternalServerError)
		return
	}
	c.oublierComptes()
	if q.r.Header.Get("X-Requested-With") == "mirador" {
		q.w.WriteHeader(http.StatusNoContent)
		return
	}
	http.Redirect(q.w, q.r, retourLocal(q.r.PostFormValue("retour")), http.StatusSeeOther)
}

// postFormes : « Couleurs et formes » de Mon compte (SPEC § 248.6) : un
// signe accompagne chaque couleur d'état, pour ce compte seulement.
func (c *Console) postFormes(q *req) {
	if err := auth.DefinirFormes(q.r.Context(), c.db, q.u.ID, q.r.PostFormValue("formes") == "1"); err != nil {
		http.Error(q.w, q.T(err.Error()), http.StatusInternalServerError)
		return
	}
	c.oublierComptes()
	c.flash(q, "choix enregistré", "")
	http.Redirect(q.w, q.r, "/account#formes", http.StatusSeeOther)
}

// postApparence : « Apparence » de Mon compte (SPEC § 253) : Classique,
// Ardoise, Sobre ou Éditorial, pour ce compte seulement.
func (c *Console) postApparence(q *req) {
	if err := auth.DefinirApparence(q.r.Context(), c.db, q.u.ID, q.r.PostFormValue("apparence")); err != nil {
		http.Error(q.w, q.T(err.Error()), http.StatusBadRequest)
		return
	}
	c.oublierComptes()
	c.flash(q, "choix enregistré", "")
	http.Redirect(q.w, q.r, "/account#apparence", http.StatusSeeOther)
}

func (c *Console) postTheme(q *req) {
	theme := q.r.PostFormValue("theme")
	if err := auth.DefinirTheme(q.r.Context(), c.db, q.u.ID, theme); err != nil {
		http.Error(q.w, q.T(err.Error()), http.StatusBadRequest)
		return
	}
	c.oublierComptes()
	if q.r.Header.Get("X-Requested-With") == "mirador" {
		q.w.WriteHeader(http.StatusNoContent)
		return
	}
	http.Redirect(q.w, q.r, retourLocal(q.r.PostFormValue("retour")), http.StatusSeeOther)
}

// retourLocal : chemin de retour sur ce site seulement (« / » sinon).
func retourLocal(v string) string {
	u, err := url.Parse(v)
	if err != nil || v == "" || u.IsAbs() || u.Host != "" || !strings.HasPrefix(u.Path, "/") || strings.HasPrefix(v, "//") || strings.ContainsAny(v, "\\\r\n") {
		return "/"
	}
	// Ancre gardée si elle est simple (« #sonde-nextcloud ») : retour sur la
	// ligne concernée (retour du 21/11). Rien d'autre n'est recopié.
	if f := u.Fragment; f != "" && len(f) <= 80 && reAncreRetour.MatchString(f) {
		return u.RequestURI() + "#" + f
	}
	return u.RequestURI()
}

var reAncreRetour = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// couperUTF8 : au plus n octets, sans couper une lettre accentuée en deux
// (une recherche coupée au milieu d'un « é » ne trouvait plus rien).
func couperUTF8(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}
