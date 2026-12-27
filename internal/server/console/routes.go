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
	m.HandleFunc("GET /login/oidc", c.debutOIDC)           // connexion unique (SPEC § 177)
	m.HandleFunc("GET /login/oidc/callback", c.retourOIDC) // retour du fournisseur
	m.HandleFunc("POST /login", petitCorps(c.postConnexion))
	m.HandleFunc("GET /login/code", c.pageCode)
	m.HandleFunc("POST /login/code", petitCorps(c.postCode))
	m.HandleFunc("POST /login/passkey", petitCorps(c.postPasskey))
	m.HandleFunc("POST /login/passkey-challenge", petitCorps(c.postDefiPasskey))
	m.HandleFunc("POST /login/passkey-only", petitCorps(c.postPasskeySeule))
	m.HandleFunc("GET /login/2fa-setup", c.pageCreer2FA)
	m.HandleFunc("POST /login/2fa-setup", petitCorps(c.postCreer2FA))
	m.HandleFunc("POST /logout", petitCorps(c.postDeconnexion))
	m.HandleFunc("GET /first-admin", c.pagePremier)
	m.HandleFunc("POST /first-admin", petitCorps(c.postPremier))
	// Assistant de premier démarrage (SPEC § 167).
	m.HandleFunc("GET /setup", c.admin(c.pageAssistant))
	m.HandleFunc("POST /setup", c.admin(c.postAssistant))

	// Compte et sécurité.
	m.HandleFunc("GET /account", c.limite(c.pageCompte))
	m.HandleFunc("POST /account/oidc", c.limite(c.postLierOIDC)) // lier son compte : code 2FA (SPEC § 181)
	m.HandleFunc("GET /account/oidc", c.limite(c.lierOIDC))      // puis départ vers le fournisseur
	m.HandleFunc("POST /account/password", c.limite(c.postMotDePasse))
	m.HandleFunc("POST /account/2fa", c.limite(c.post2FANouvelle))
	m.HandleFunc("POST /account/2fa-confirm", c.limite(c.post2FAConfirmer))
	m.HandleFunc("POST /account/2fa-cancel", c.limite(c.post2FAAbandonner))
	m.HandleFunc("POST /account/recovery-codes", c.limite(c.postCodesSecours))
	m.HandleFunc("POST /account/passkey/prepare", c.limite(c.postPasskeyPreparer))
	m.HandleFunc("POST /account/passkey/save", c.limite(c.postPasskeyEnregistrer))
	m.HandleFunc("POST /account/passkey/delete", c.limite(c.postPasskeySupprimer))
	m.HandleFunc("POST /confirm", c.limite(c.postConfirmer))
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
