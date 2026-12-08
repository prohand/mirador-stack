// SPDX-License-Identifier: GPL-3.0-or-later

package console

import "net/http"

// routes : toutes les adresses de l'interface. Lecture = tout compte
// connecté ; admin = rôle admin (et code 2FA pour les actions sensibles,
// vérifié dans chaque action).
func (c *Console) routes() {
	m := c.mux
	// Connexion (publiques).
	m.HandleFunc("GET /login", c.pageConnexion)
	m.HandleFunc("POST /login", c.postConnexion)
	m.HandleFunc("GET /login/code", c.pageCode)
	m.HandleFunc("POST /login/code", c.postCode)
	m.HandleFunc("POST /login/passkey", c.postPasskey)
	m.HandleFunc("POST /login/passkey-challenge", c.postDefiPasskey)
	m.HandleFunc("POST /login/passkey-only", c.postPasskeySeule)
	m.HandleFunc("GET /login/2fa-setup", c.pageCreer2FA)
	m.HandleFunc("POST /login/2fa-setup", c.postCreer2FA)
	m.HandleFunc("POST /logout", c.postDeconnexion)
	m.HandleFunc("GET /first-admin", c.pagePremier)
	m.HandleFunc("POST /first-admin", c.postPremier)
	// Assistant de premier démarrage (SPEC § 167).
	m.HandleFunc("GET /setup", c.admin(c.pageAssistant))
	m.HandleFunc("POST /setup", c.admin(c.postAssistant))

	// Compte et sécurité.
	m.HandleFunc("GET /account", c.lecture(c.pageCompte))
	m.HandleFunc("POST /account/password", c.lecture(c.postMotDePasse))
	m.HandleFunc("POST /account/2fa", c.lecture(c.post2FANouvelle))
	m.HandleFunc("POST /account/2fa-confirm", c.lecture(c.post2FAConfirmer))
	m.HandleFunc("POST /account/2fa-cancel", c.lecture(c.post2FAAbandonner))
	m.HandleFunc("POST /account/recovery-codes", c.lecture(c.postCodesSecours))
	m.HandleFunc("POST /account/passkey/prepare", c.lecture(c.postPasskeyPreparer))
	m.HandleFunc("POST /account/passkey/save", c.lecture(c.postPasskeyEnregistrer))
	m.HandleFunc("POST /account/passkey/delete", c.lecture(c.postPasskeySupprimer))
	m.HandleFunc("POST /confirm", c.lecture(c.postConfirmer))
	m.HandleFunc("GET /users", c.admin(c.pageUtilisateurs))
	m.HandleFunc("POST /users", c.admin(c.postUtilisateur))
	m.HandleFunc("GET /security", c.admin(c.pageSecurite))
	m.HandleFunc("POST /security", c.admin(c.postSecurite))
	m.HandleFunc("POST /security/close-session", c.admin(c.postFermerSession))
	m.HandleFunc("POST /security/ssh", c.admin(c.postSSHConnues)) // adresses SSH connues (27/11)

	c.routesPages()
	c.routesTableaux()
	c.routesRequetes()

	// Tout le reste : page introuvable (après la session : on ne dit pas
	// à un inconnu quelles adresses existent).
	m.HandleFunc("/", c.lecture(func(q *req) {
		if q.r.URL.Path == "/" {
			c.pageAccueil(q)
			return
		}
		c.rendreCode(q, http.StatusNotFound, "introuvable", "Page introuvable", "", nil)
	}))
}
