// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/http"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/auth"
)

// Langue de l'interface (demande du 08/12, SPEC § 159) : choisie par chaque
// compte (Mon compte) ; sinon celle du navigateur ; français par défaut.
// Un petit cookie garde le choix pour la page de connexion (avant d'être
// connecté, on ne sait pas encore qui c'est).

// cookieLangue : « fr » ou « en » ; pas un secret, lisible par le script.
const cookieLangue = "mirador_langue"

// langueRequete : langue d'une requête sans compte connu (connexion) :
// cookie, puis navigateur.
func langueRequete(r *http.Request) i18n.Langue {
	if ck, err := r.Cookie(cookieLangue); err == nil && i18n.Valide(ck.Value) {
		return i18n.Langue(ck.Value)
	}
	return i18n.DuNavigateur(r.Header.Get("Accept-Language"))
}

// langueCompte : langue d'un compte connecté.
func langueCompte(u auth.Utilisateur, r *http.Request) i18n.Langue {
	if i18n.Valide(u.Langue) {
		return i18n.Langue(u.Langue)
	}
	return langueRequete(r)
}

// T : texte dans la langue de la requête.
func (q *req) T(s string) string { return i18n.Message(q.l, s) }

// Tf : texte avec des valeurs (%d, %s…) dans la langue de la requête.
func (q *req) Tf(format string, args ...any) string { return i18n.Tf(q.l, format, args...) }

// V : valeur mise en forme (durée, taille, nombre) dans la langue.
func (q *req) V(s string) string { return i18n.Valeur(q.l, s) }

// gab : gabarits de la langue. Les gabarits anglais ne sont préparés qu'au
// premier besoin (aucun coût mémoire tant que personne n'est en anglais).
func (c *Console) gab(l i18n.Langue) *gabarits {
	if l != i18n.EN {
		return c.pages
	}
	c.pagesENUneFois.Do(func() {
		g, err := chargerGabarits(i18n.EN)
		if err != nil {
			// Impossible en pratique (mêmes fichiers que le français, déjà
			// vérifiés au démarrage) : on reste en français.
			c.journal.Error("console : gabarits anglais", "erreur", err)
			g = c.pages
		}
		c.pagesEN = g
	})
	return c.pagesEN
}

// postLangue : choix de la langue (Mon compte, ou sélecteur du menu).
// « » : suivre le navigateur.
func (c *Console) postLangue(q *req) {
	v := q.r.PostFormValue("langue")
	if err := auth.DefinirLangue(q.r.Context(), c.db, q.u.ID, v); err != nil {
		http.Error(q.w, err.Error(), http.StatusBadRequest)
		return
	}
	c.oublierComptes()
	poserCookieLangue(q.w, q.r, v)
	http.Redirect(q.w, q.r, retourLocal(q.r.PostFormValue("retour")), http.StatusSeeOther)
}

// poserCookieLangue : garde la langue pour la page de connexion (1 an) ;
// « » l'efface.
func poserCookieLangue(w http.ResponseWriter, r *http.Request, v string) {
	ck := &http.Cookie{Name: cookieLangue, Value: v, Path: "/", MaxAge: 365 * 24 * 3600,
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"}
	if v == "" {
		ck.MaxAge = -1
	}
	http.SetCookie(w, ck)
}
