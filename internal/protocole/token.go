// SPDX-License-Identifier: GPL-3.0-or-later

package protocole

// Renouvellement automatique du token (SPEC § 196). L'agent demande une
// fois par jour, avec son token actuel :
//   - 204 : rien à faire (token récent) ;
//   - 200 + ReponseToken : nouveau token, à enregistrer puis à utiliser ;
//     l'ancien reste valable jusqu'au premier usage du nouveau, puis 24 h ;
//   - 404 : serveur d'avant le § 196 (l'agent n'insiste pas).
const CheminToken = "/api/agent/v1/token" // #nosec G101 -- chemin d'API, pas un secret (POST, sans corps)

// ReponseToken : nouveau token remis à l'agent.
type ReponseToken struct {
	Token string `json:"token"`
}
