// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"mirador-stack/internal/adresses"
	"mirador-stack/internal/server/auth"
	"mirador-stack/internal/server/notif"
	"mirador-stack/internal/server/oidc"
	"mirador-stack/internal/server/secrets"
	"mirador-stack/internal/server/web"
)

// Connexion unique OpenID Connect (SPEC § 177) : réglée dans Réglages ›
// Connexion unique. Le fournisseur (Keycloak, Authentik, Entra ID, Google…)
// remplace le mot de passe ; la 2FA de mirador reste demandée aux admins.

const (
	cleReglageOIDC  = "oidc"
	usageSecretOIDC = "oidc.secret"
	cheminRetour    = "/login/oidc/callback"
	nomCookieOIDC   = "__Host-mirador-oidc" // « __Host- » : aucun autre site du même domaine ne peut le poser (SPEC § 314)
	dureeAttente    = 10 * time.Minute
	maxAttentes     = 500
	dureeDecouverte = time.Hour
	// attentesParAdresse : connexions en cours gardées par adresse (ou par
	// /64 en IPv6) ; au-delà, la plus ancienne de cette adresse est
	// remplacée (revue du 10/12, SPEC § 181), comme defisParAdresse.
	attentesParAdresse = 10
	// dureeLiaisonOIDC : délai entre le code 2FA et le départ vers le
	// fournisseur pour « Lier mon compte ».
	dureeLiaisonOIDC = 5 * time.Minute
)

// ReglagesOIDC : réglages enregistrés (le secret, chiffré).
type ReglagesOIDC struct {
	Actif    bool   `json:"actif"`
	Emetteur string `json:"emetteur"`  // https://idp.exemple.fr/realms/x
	ClientID string `json:"client_id"` // identifiant du client chez le fournisseur
	Secret   string `json:"secret"`    // chiffré (secrets)
	Bouton   string `json:"bouton"`    // texte du bouton de la page de connexion
	// Interface : adresse de l'interface (https://mirador.exemple.fr) ;
	// l'adresse de retour est Interface + /login/oidc/callback.
	Interface string `json:"interface"`
	// Revendication du nom de compte (preferred_username par défaut) ;
	// Domaine : si elle contient une adresse e-mail, seul ce domaine est
	// accepté (partie avant « @ » = nom du compte).
	Revendication string `json:"revendication"`
	Domaine       string `json:"domaine"`
	// Groupes : revendication des groupes (groups) ; GroupeRequis : seuls
	// ses membres se connectent ; GroupeAdmin : comptes créés en admin.
	Groupes      string `json:"groupes"`
	GroupeRequis string `json:"groupe_requis"`
	GroupeAdmin  string `json:"groupe_admin"`
	// Creer : compte créé à la première connexion (sinon il doit exister) ;
	// LierExistants : compte « lecture » existant lié par son nom à la
	// première connexion (jamais un admin : il lie le sien depuis « Mon compte »).
	Creer         bool `json:"creer"`
	LierExistants bool `json:"lier_existants"`
	// DeuxFacteursTous : la 2FA de mirador aussi pour les comptes lecture
	// (toujours pour les admins).
	DeuxFacteursTous bool `json:"deux_facteurs_tous"`
}

func (r ReglagesOIDC) revendication() string {
	if r.Revendication == "" {
		return "preferred_username"
	}
	return r.Revendication
}

func (r ReglagesOIDC) groupes() string {
	if r.Groupes == "" {
		return "groups"
	}
	return r.Groupes
}

func (r ReglagesOIDC) bouton() string {
	if r.Bouton == "" {
		return "Connexion unique"
	}
	return r.Bouton
}

// pret : réglages complets pour proposer le bouton.
func (r ReglagesOIDC) pret() bool {
	return r.Actif && r.Emetteur != "" && r.ClientID != "" && r.Secret != "" && r.Interface != ""
}

// remplie : prête à être activée d'un clic.
func (r ReglagesOIDC) remplie() bool { r.Actif = true; return r.pret() }

func (c *Console) lireOIDC(ctx context.Context) ReglagesOIDC {
	var r ReglagesOIDC
	if _, err := lireJSONReglage(ctx, c.db, cleReglageOIDC, &r); err != nil {
		return ReglagesOIDC{}
	}
	return r
}

// lireOIDCSur : à utiliser avant d'écrire (voir reglage_sur.go) : sinon le
// secret du client serait perdu.
func (c *Console) lireOIDCSur(ctx context.Context) (r ReglagesOIDC, err error) {
	err = lireReglageSur(ctx, c.db, cleReglageOIDC, &r)
	return r, err
}

// etatOIDC : fournisseur découvert (gardé une heure, ou jusqu'au prochain
// changement de réglage) et connexions en cours.
type etatOIDC struct {
	mu       sync.Mutex
	f        *oidc.Fournisseur
	emetteur string
	lu       time.Time
	rate     error // dernière découverte ratée, gardée peu de temps
	rateLe   time.Time
	attentes map[string]attenteOIDC // valeur du cookie → connexion en cours
}

// attenteOIDC : une connexion partie chez le fournisseur.
type attenteOIDC struct {
	state, nonce, verif string
	suite               string
	lier                int64  // compte à lier (« Mon compte »), 0 pour une connexion
	adresse             string // adresse (IPv4) ou /64 (IPv6) du demandeur
	le                  time.Time
}

// clientOIDC : jamais vers le serveur lui-même ni suivi d'une redirection
// (SPEC § 320).
var clientOIDC = adresses.ClientLAN(10 * time.Second)

const (
	dureeRate  = 15 * time.Second
	oidcMinute = 30 // départs et retours par minute et par adresse
)

// tropOIDC : chaque passage fait travailler le fournisseur d'identité avec
// le secret de mirador. Sans limite, un inconnu pouvait le faire bannir et
// couper la connexion unique à tous (SPEC § 439). Compteur à part : ne
// verrouille pas la connexion par mot de passe.
func (c *Console) tropOIDC(w http.ResponseWriter, r *http.Request, t time.Time) bool {
	if c.hooks.permisN("oidc:"+cleLimite(web.AdresseClient(r)), t, oidcMinute) {
		return false
	}
	c.pageConnexionAvec(w, r, http.StatusTooManyRequests, donneesConnexion{Erreur: "trop de demandes : réessayer dans un instant"})
	return true
}

// fournisseurOIDC : découverte, gardée une heure.
func (c *Console) fournisseurOIDC(ctx context.Context, r ReglagesOIDC, t time.Time) (*oidc.Fournisseur, error) {
	e := &c.oidc
	e.mu.Lock()
	if e.f != nil && e.emetteur == r.Emetteur && t.Sub(e.lu) < dureeDecouverte {
		f := e.f
		e.mu.Unlock()
		return f, nil
	}
	// Fournisseur en panne : pas relancé à chaque clic (SPEC § 439).
	if d := t.Sub(e.rateLe); e.rate != nil && e.emetteur == r.Emetteur && d >= 0 && d < dureeRate {
		err := e.rate
		e.mu.Unlock()
		return nil, err
	}
	e.mu.Unlock()
	f, err := oidc.Decouvrir(ctx, clientOIDC, r.Emetteur)
	if err != nil {
		if ctx.Err() == nil { // visiteur parti : ne dit rien du fournisseur
			e.mu.Lock()
			e.f, e.emetteur, e.rate, e.rateLe = nil, r.Emetteur, err, t
			e.mu.Unlock()
		}
		return nil, err
	}
	e.mu.Lock()
	e.f, e.emetteur, e.lu, e.rate = f, r.Emetteur, t, nil
	e.mu.Unlock()
	return f, nil
}

func (c *Console) clientOIDC(r ReglagesOIDC) (oidc.Client, error) {
	s, err := secrets.Dechiffrer(c.opt.Cle, usageSecretOIDC, r.Secret)
	if err != nil {
		return oidc.Client{}, err
	}
	p := []string{"profile", "email"}
	return oidc.Client{ID: r.ClientID, Secret: s, Retour: strings.TrimRight(r.Interface, "/") + cheminRetour, Portees: p}, nil
}

// noterAttente : nouvelle connexion en cours ; renvoie la valeur du cookie.
//
// Revue du 10/12 (SPEC § 181) : avant, 500 GET /login/oidc anonymes venus
// d'une seule adresse remplissaient la table et la connexion unique était
// refusée à tous pendant 10 min. Maintenant :
//   - une adresse (ou son /64) ne garde que attentesParAdresse connexions
//     en cours : la plus ancienne des siennes est remplacée ;
//   - table pleine (beaucoup d'adresses) : la plus ancienne du réseau qui
//     tient le plus de places est remplacée (SPEC § 314), jamais de refus.
func (c *Console) noterAttente(a attenteOIDC) string {
	e := &c.oidc
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.attentes == nil {
		e.attentes = map[string]attenteOIDC{}
	}
	a.adresse = auth.CleAdresse(a.adresse)
	// Ménage des attentes expirées ; au passage, celles de cette adresse
	// sont comptées, et la plus ancienne repérée.
	n, vieilleAdresse := 0, ""
	for k, x := range e.attentes {
		if a.le.Sub(x.le) > dureeAttente {
			delete(e.attentes, k)
			continue
		}
		if x.adresse == a.adresse {
			n++
			if vieilleAdresse == "" || x.le.Before(e.attentes[vieilleAdresse].le) {
				vieilleAdresse = k
			}
		}
	}
	switch {
	case n >= attentesParAdresse:
		delete(e.attentes, vieilleAdresse)
	case len(e.attentes) >= maxAttentes:
		delete(e.attentes, auth.PlusRepresente(e.attentes, func(x attenteOIDC) string { return x.adresse }, func(x attenteOIDC) time.Time { return x.le }))
	}
	cle := oidc.Aleatoire()
	e.attentes[cle] = a
	return cle
}

// prendreAttente : la connexion en cours de ce navigateur (une seule fois).
func (c *Console) prendreAttente(cle string, t time.Time) (attenteOIDC, bool) {
	e := &c.oidc
	e.mu.Lock()
	defer e.mu.Unlock()
	a, ok := e.attentes[cle]
	delete(e.attentes, cle)
	if !ok || t.Sub(a.le) > dureeAttente {
		return attenteOIDC{}, false
	}
	return a, true
}

// partirOIDC : envoie le navigateur chez le fournisseur.
func (c *Console) partirOIDC(w http.ResponseWriter, r *http.Request, a attenteOIDC) error {
	ctx := r.Context()
	reg := c.lireOIDC(ctx)
	if !reg.pret() {
		return errors.New("connexion unique non réglée")
	}
	f, err := c.fournisseurOIDC(ctx, reg, a.le)
	if err != nil {
		return err
	}
	cl, err := c.clientOIDC(reg)
	if err != nil {
		return err
	}
	a.state, a.nonce, a.verif = oidc.Aleatoire(), oidc.Aleatoire(), oidc.Aleatoire()
	a.adresse = web.AdresseClient(r).String()
	cle := c.noterAttente(a)
	// Cookie lié au navigateur : un code reçu ailleurs ne sert à rien.
	// SameSite=Lax : envoyé au retour du fournisseur (navigation GET).
	http.SetCookie(w, &http.Cookie{Name: nomCookieOIDC, Value: cle, Path: "/", MaxAge: int(dureeAttente.Seconds()),
		HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode})
	http.Redirect(w, r, f.AdresseAutorisation(cl, a.state, a.nonce, a.verif), http.StatusSeeOther)
	return nil
}

// GET /login/oidc : bouton de la page de connexion.
func (c *Console) debutOIDC(w http.ResponseWriter, r *http.Request) {
	t := c.maintenant()
	if c.verrous.BloqueAdresse(web.AdresseClient(r).String(), t) {
		c.pageConnexionAvec(w, r, http.StatusTooManyRequests, donneesConnexion{Erreur: "trop d'essais depuis cette adresse : réessayer plus tard"})
		return
	}
	if c.tropOIDC(w, r, t) {
		return
	}
	if err := c.partirOIDC(w, r, attenteOIDC{suite: suiteLocale(r.URL.Query().Get("suite")), le: t}); err != nil {
		c.journal.Warn("console : connexion unique impossible", "erreur", err)
		c.pageConnexionAvec(w, r, http.StatusServiceUnavailable, donneesConnexion{Erreur: "connexion unique indisponible : détail dans le journal du serveur"})
	}
}

// « Lier mon compte » (compte connecté), en deux temps (revue du 10/12,
// SPEC § 181 ; même mécanisme que l'ajout d'une passkey) :
//
//  1. POST /account/oidc : code 2FA ressaisi (verifierCodeFrais) ; la
//     liaison est permise pour cette session pendant 5 min, une fois ;
//  2. GET /account/oidc (bouton « Continuer chez le fournisseur ») : départ
//     vers le fournisseur. Un lien plutôt qu'un formulaire : « form-action
//     'self' » bloquerait la redirection vers le fournisseur après un POST.
//
// Avant : un simple lien GET avec le jeton CSRF dans l'adresse ; une session
// volée (sans le téléphone) pouvait lier le compte à l'identité de
// l'attaquant et garder ainsi une porte d'entrée.
func (c *Console) postLierOIDC(q *req) {
	err := c.verifierCodeFrais(q)
	if err == nil {
		c.sessions.Modifier(q.s.Empreinte, func(s *auth.Session) { s.LiaisonOIDCLe = q.t })
	}
	c.retour(q, "/account#oidc", err, "code accepté : continuer chez le fournisseur (5 minutes)")
}

// liaisonPermise : vrai si un code 2FA juste a été donné il y a moins de
// 5 min pour lier le compte.
func liaisonPermise(s *auth.Session, t time.Time) bool {
	return !s.LiaisonOIDCLe.IsZero() && t.Sub(s.LiaisonOIDCLe) <= dureeLiaisonOIDC
}

func (c *Console) lierOIDC(q *req) {
	permis := false
	c.sessions.Modifier(q.s.Empreinte, func(s *auth.Session) {
		permis = liaisonPermise(s, q.t)
		s.LiaisonOIDCLe = time.Time{} // une seule fois
	})
	if !permis {
		c.retour(q, "/account#oidc", errors.New("demande expirée : recommencer avec un code 2FA"), "")
		return
	}
	if err := c.partirOIDC(q.w, q.r, attenteOIDC{lier: q.u.ID, le: q.t}); err != nil {
		c.retour(q, "/account", err, "")
	}
}

// retourDeLInterieur : le retour vient d'un autre site (le fournisseur) : le
// navigateur n'envoie pas le cookie de session, réservé à Mirador
// (SameSite=Strict), ni ici ni après une redirection. La page relais
// (SPEC § 34.5) rouvre la même adresse depuis Mirador, et tout se fait à ce
// second passage (SPEC § 625). Avant : retour à la page de connexion, et
// « Lier mon compte » n'aboutissait jamais. Rien n'est lu ni consommé ici : le
// cookie de la demande, « state » et le code sont vérifiés une fois, ensuite.
// « relais » évite une boucle si le navigateur se dit toujours ailleurs.
func (c *Console) retourDeLInterieur(w http.ResponseWriter, r *http.Request) bool {
	recu := r.URL.Query()
	if !lienExterne(r) || recu.Has("relais") {
		return false
	}
	v := url.Values{"relais": {"1"}}
	for _, k := range []string{"state", "code", "error"} { // seulement ce qui sert
		if recu.Has(k) {
			v.Set(k, recu.Get(k))
		}
	}
	w.Header().Set("Cache-Control", "no-store") // le code ne reste pas dans le navigateur
	c.gab(langueRequete(r)).relais(w, cheminRetour+"?"+v.Encode())
	return true
}

// GET /login/oidc/callback : retour du fournisseur.
func (c *Console) retourOIDC(w http.ResponseWriter, r *http.Request) {
	if c.retourDeLInterieur(w, r) {
		return
	}
	t := c.maintenant()
	ip := web.AdresseClient(r).String()
	// Refus journalisés, sans compter dans le verrouillage par adresse : rien
	// n'est deviné ici (pas de secret), et un réglage faux chez le
	// fournisseur bloquerait aussi les connexions par mot de passe du bureau.
	echec := func(nom, raison, message string) {
		c.noterEchec(ip, nomJournal(nom), "connexion unique : "+raison)
		c.pageConnexionAvec(w, r, http.StatusUnauthorized, donneesConnexion{Erreur: message})
	}
	if c.verrous.BloqueAdresse(ip, t) {
		c.pageConnexionAvec(w, r, http.StatusTooManyRequests, donneesConnexion{Erreur: "trop d'essais depuis cette adresse : réessayer plus tard"})
		return
	}
	if c.tropOIDC(w, r, t) {
		return
	}
	ck, _ := r.Cookie(nomCookieOIDC)
	http.SetCookie(w, &http.Cookie{Name: nomCookieOIDC, Path: "/", MaxAge: -1, HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode})
	if ck == nil {
		echec("", "pas de connexion en cours", "connexion unique expirée ou commencée dans un autre navigateur : recommencer")
		return
	}
	a, ok := c.prendreAttente(ck.Value, t)
	v := r.URL.Query()
	if !ok || subtle.ConstantTimeCompare([]byte(v.Get("state")), []byte(a.state)) != 1 {
		echec("", "state inconnu", "connexion unique expirée ou commencée dans un autre navigateur : recommencer")
		return
	}
	if e := v.Get("error"); e != "" {
		if len(e) > 64 {
			e = couperUTF8(e, 64)
		}
		echec("", "refus du fournisseur ("+e+")", "le fournisseur a refusé la connexion")
		return
	}
	ctx := r.Context()
	reg := c.lireOIDC(ctx)
	if !reg.pret() {
		echec("", "désactivée", "connexion unique non réglée")
		return
	}
	f, err := c.fournisseurOIDC(ctx, reg, t)
	if err != nil {
		echec("", err.Error(), "fournisseur d'identité injoignable")
		return
	}
	cl, err := c.clientOIDC(reg)
	if err != nil {
		echec("", err.Error(), "connexion unique mal réglée (secret)")
		return
	}
	jeton, err := f.Echanger(ctx, cl, v.Get("code"), a.verif)
	if err != nil {
		echec("", err.Error(), "le fournisseur a refusé le code de connexion")
		return
	}
	rev, err := f.Verifier(ctx, cl.ID, jeton, a.nonce, t)
	if err != nil {
		echec("", err.Error(), "jeton du fournisseur refusé")
		return
	}
	if reg.GroupeRequis != "" && !slices.Contains(rev.Liste(reg.groupes()), reg.GroupeRequis) {
		echec("", "hors du groupe requis", "votre compte du fournisseur n'a pas accès à Mirador (groupe requis)")
		return
	}
	sujet := rev.Sujet()
	// « Lier mon compte » : la session d'origine doit être encore là.
	if a.lier != 0 {
		c.finirLiaison(w, r, a.lier, sujet, ip, t)
		return
	}
	u, err := auth.UtilisateurOIDC(ctx, c.db, sujet)
	if errors.Is(err, auth.ErrUtilisateurInconnu) {
		u, err = c.compteNouvelleIdentite(ctx, reg, rev, sujet, ip, t)
		if err != nil {
			echec("", err.Error(), err.Error())
			return
		}
	} else if err != nil {
		c.baseEnPanne(w, r, err)
		return
	}
	if u.Desactive {
		echec(u.Nom, "compte désactivé", messageEchec)
		return
	}
	// Session : la 2FA de mirador pour les admins (actions sensibles) et,
	// si demandé, pour tous ; sinon connecté tout de suite.
	if ck, _ := r.Cookie(auth.NomCookie); ck != nil {
		if s := c.sessions.Lire(ck.Value); s != nil {
			c.sessions.Supprimer(s.Empreinte)
		}
	}
	etape := auth.EtapeComplet
	if u.Role == auth.RoleAdmin || reg.DeuxFacteursTous {
		etape = auth.EtapeCode
		if u.TOTP == "" {
			etape = auth.EtapeCreer
		}
	}
	s := &auth.Session{UtilisateurID: u.ID, Nom: u.Nom, Generation: u.Generation, Etape: etape, Adresse: ip, Suite: a.suite, ViaOIDC: true}
	if etape != auth.EtapeComplet {
		s.Etape = etape
		id := c.sessions.Creer(s, t)
		auth.PoserCookie(w, id)
		http.Redirect(w, r, cheminEtape(etape), http.StatusSeeOther)
		return
	}
	s.Etape = auth.EtapeCode // passée à « complete » par reussir
	s.ParOIDC = true
	id := c.sessions.Creer(s, t)
	c.reussir(w, r, c.sessions.Lire(id), u.Nom, ip, t)
}

// compteNouvelleIdentite : identité jamais vue. Compte lecture existant du
// même nom (si permis) lié, sinon compte créé (si permis).
func (c *Console) compteNouvelleIdentite(ctx context.Context, reg ReglagesOIDC, rev oidc.Revendications, sujet, ip string, t time.Time) (auth.Utilisateur, error) {
	brut := rev.Texte(reg.revendication())
	if i := strings.IndexByte(brut, '@'); i >= 0 {
		// Adresse e-mail : seulement le domaine choisi, et vérifiée.
		if reg.Domaine == "" || !strings.EqualFold(brut[i+1:], reg.Domaine) {
			return auth.Utilisateur{}, errors.New("adresse mail d'un autre domaine : connexion refusée")
		}
		if v, ok := rev["email_verified"].(bool); reg.revendication() == "email" && (!ok || !v) {
			return auth.Utilisateur{}, errors.New("adresse mail non vérifiée par le fournisseur")
		}
	}
	nom := auth.NomDepuisOIDC(brut)
	if nom == "" {
		return auth.Utilisateur{}, errors.New("nom de compte absent ou invalide dans la réponse du fournisseur")
	}
	if retiree, err := auth.IdentiteRetiree(ctx, c.db, sujet); err != nil {
		return auth.Utilisateur{}, err
	} else if retiree {
		return auth.Utilisateur{}, auth.ErrIdentiteRetiree
	}
	u, err := auth.LireUtilisateur(ctx, c.db, nom)
	switch {
	case err == nil:
		if !reg.LierExistants || u.Role != auth.RoleLecture {
			return auth.Utilisateur{}, errors.New("ce compte existe déjà dans Mirador : le lier depuis « Mon compte » après une connexion par mot de passe")
		}
		if err := auth.LierOIDC(ctx, c.db, nom, sujet, ip, t); err != nil {
			return auth.Utilisateur{}, err
		}
		c.prevenirLienOIDC(nom, ip, t)
	case errors.Is(err, auth.ErrUtilisateurInconnu):
		if !reg.Creer {
			return auth.Utilisateur{}, errors.New("aucun compte de ce nom dans Mirador : demander à un administrateur")
		}
		role := auth.RoleLecture
		if reg.GroupeAdmin != "" && slices.Contains(rev.Liste(reg.groupes()), reg.GroupeAdmin) {
			role = auth.RoleAdmin
		}
		if err := auth.CreerUtilisateurOIDC(ctx, c.db, nom, role, sujet, ip, t); err != nil {
			return auth.Utilisateur{}, err
		}
		c.journal.Info("console : compte créé par la connexion unique", "utilisateur", nom, "role", role)
	default:
		return auth.Utilisateur{}, err
	}
	c.oublierComptes()
	return auth.LireUtilisateur(ctx, c.db, nom)
}

// finirLiaison : « Lier mon compte » revenu du fournisseur. La session du
// compte doit être celle de ce navigateur, toujours complète.
func (c *Console) finirLiaison(w http.ResponseWriter, r *http.Request, compte int64, sujet, ip string, t time.Time) {
	ck, _ := r.Cookie(auth.NomCookie)
	var s *auth.Session
	if ck != nil {
		s = c.sessions.Lire(ck.Value)
	}
	if s == nil || s.UtilisateurID != compte || s.Etape != auth.EtapeComplet {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	u, err := auth.LireUtilisateurID(r.Context(), c.db, compte)
	msg := "compte lié : vous pouvez vous connecter par la connexion unique"
	if err == nil {
		if autre, e := auth.UtilisateurOIDC(r.Context(), c.db, sujet); e == nil && autre.ID != compte {
			err = errors.New("cette identité est déjà liée à un autre compte")
		} else {
			u.Generation = s.Generation // celle de la session (SPEC § 310)
			err = auth.LierOIDCSession(r.Context(), c.db, u, sujet, ip, t)
		}
	}
	c.oublierComptes()
	if err == nil {
		c.prevenirLienOIDC(u.Nom, ip, t)
	}
	c.sessions.Modifier(s.Empreinte, func(x *auth.Session) {
		if err != nil {
			x.Alerte = majusculeDebut(err.Error())
		} else {
			x.Flash = majusculeDebut(msg)
		}
	})
	http.Redirect(w, r, "/account#oidc", http.StatusSeeOther)
}

// prevenirLienOIDC : un compte vient d'être lié à une identité du
// fournisseur (nouveau moyen d'entrer) ; l'administrateur est prévenu par
// les canaux de notification (revue du 10/12, SPEC § 181).
func (c *Console) prevenirLienOIDC(nom, ip string, t time.Time) {
	c.prevenirSecurite("oidc|"+nom, "🔗 Mirador : le compte « "+nom+" » a été lié à une identité de connexion unique.\nAdresse : "+ip+
		"\nSi ce n'est pas vous : retirer le lien (page Utilisateurs) et changer le mot de passe.", t)
}

// --- Réglages › Connexion unique ------------------------------------------------------

type donneesOIDC struct {
	R          ReglagesOIDC
	SecretPose bool
	Retour     string // adresse de retour à donner au fournisseur (vide : pas d'adresse)
	Comptes    int    // comptes liés
	// Lien : adresse de Réglages › Interface ; Autre : la connexion unique
	// garde une adresse d'avant, différente (SPEC § 452).
	Lien  string
	Autre bool
}

// --- Adresse de l'interface, une seule saisie (SPEC § 452) ---------------------
// Elle se règle dans Réglages › Interface et sert aux liens des messages et à
// l'adresse de retour de la connexion unique. La copie gardée dans le réglage
// OIDC suit la première ; une copie différente (deux saisies d'avant) reste en
// service tant que l'administrateur ne la remplace pas : la changer d'office
// casserait la connexion, l'adresse de retour étant déclarée chez le fournisseur.

// lienInterface : adresse réglée dans Réglages › Interface.
func (c *Console) lienInterface(ctx context.Context) string {
	rn, err := notif.LireReglages(ctx, c.db)
	if err != nil {
		return ""
	}
	return sansBarre(rn.Lien)
}

func sansBarre(s string) string { return strings.TrimRight(strings.TrimSpace(s), "/") }

// verifierAdresseOIDC : https://nom, sans chemin.
func verifierAdresseOIDC(s string) error {
	if u, err := url.Parse(s); err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || (u.Path != "" && u.Path != "/") {
		return errors.New("connexion unique : l'adresse de l'interface (Réglages › Interface) doit être de la forme https://nom, sans chemin")
	}
	return nil
}

// suitLien : la connexion unique utilise l'adresse de Réglages › Interface.
func (r ReglagesOIDC) suitLien(lien string) bool {
	return r.Interface == "" || sansBarre(r.Interface) == sansBarre(lien)
}

// verifierLien : avant de changer l'adresse de l'interface (avant → lien).
// Code 2FA ou mode administration ; code frais si la connexion unique est
// active et suit cette adresse (même exigence que sa page).
func (c *Console) verifierLien(q *req, avant, lien string) error {
	r := c.lireOIDC(q.r.Context())
	if !r.Actif || !r.suitLien(avant) {
		return c.verifierCode(q)
	}
	if err := verifierAdresseOIDC(lien); err != nil {
		return err
	}
	if strings.TrimSpace(q.r.PostFormValue("code")) == "" { // pas un essai manqué
		return errors.New("adresse utilisée par la connexion unique : saisir le code 2FA pour la changer")
	}
	return c.verifierCodeFrais(q)
}

// suivreLien : adresse de l'interface changée (déjà vérifiée) : la connexion
// unique suit si elle suivait. Rend la nouvelle adresse de retour à déclarer
// chez le fournisseur (vide : rien à faire).
func (c *Console) suivreLien(q *req, avant, lien string) (string, error) {
	ctx := q.r.Context()
	r, err := c.lireOIDCSur(ctx)
	if err != nil {
		return "", err
	}
	if r.Emetteur == "" || !r.suitLien(avant) || sansBarre(r.Interface) == sansBarre(lien) {
		return "", nil
	}
	va, _ := json.Marshal(r) // #nosec G117 -- secret chiffré, masqué ci-dessous
	r.Interface = sansBarre(lien)
	b, _ := json.Marshal(r) // #nosec G117 -- secret chiffré
	if err := ecrireReglageAudit(ctx, c.db, cleReglageOIDC, string(b), q.qui(), "reglage_oidc", secrets.MasquerJSON(string(va)), q.t); err != nil {
		return "", err
	}
	if !r.Actif {
		return "", nil
	}
	return r.Interface + cheminRetour, nil
}

func (c *Console) pageOIDC(q *req) {
	r := c.lireOIDC(q.r.Context())
	d := donneesOIDC{R: r, SecretPose: r.Secret != ""}
	d.Lien = c.lienInterface(q.r.Context())
	d.Autre = !r.suitLien(d.Lien)
	if r.Interface == "" {
		r.Interface = d.Lien
	}
	if verifierAdresseOIDC(r.Interface) == nil {
		d.Retour = sansBarre(r.Interface) + cheminRetour
	}
	_ = c.db.QueryRowContext(q.r.Context(), `SELECT count(*) FROM utilisateurs WHERE oidc_sujet != ''`).Scan(&d.Comptes)
	d.R.Secret = ""
	c.rendre(q, "oidc", "Connexion unique", "reglages", d)
}

func (c *Console) postOIDC(q *req) {
	ctx := q.r.Context()
	f := q.r.PostFormValue
	avant, err := c.lireOIDCSur(ctx)
	if err != nil {
		c.retour(q, "/settings/sso", err, "")
		return
	}
	n := ReglagesOIDC{Actif: f("actif") == "1", Emetteur: strings.TrimRight(strings.TrimSpace(f("emetteur")), "/"),
		ClientID: strings.TrimSpace(f("client_id")), Bouton: strings.TrimSpace(f("bouton")),
		Interface: sansBarre(avant.Interface), Revendication: strings.TrimSpace(f("revendication")),
		Domaine: strings.ToLower(strings.TrimSpace(f("domaine"))), Groupes: strings.TrimSpace(f("groupes")),
		GroupeRequis: strings.TrimSpace(f("groupe_requis")), GroupeAdmin: strings.TrimSpace(f("groupe_admin")),
		Creer: f("creer") == "1", LierExistants: f("lier_existants") == "1", DeuxFacteursTous: f("deux_facteurs_tous") == "1",
		Secret: avant.Secret}
	// Pas encore d'adresse, ou « Utiliser l'adresse de Réglages › Interface ».
	if n.Interface == "" || f("reprendre_adresse") == "1" {
		n.Interface = c.lienInterface(ctx)
	}
	err = c.verifierCodeFrais(q)
	if err == nil {
		err = n.valider()
	}
	if err == nil && f("secret") == "" {
		err = n.garderSecret(avant)
	}
	if err == nil && f("secret") != "" {
		n.Secret, err = secrets.Chiffrer(c.opt.Cle, usageSecretOIDC, f("secret"))
	}
	ok := "connexion unique enregistrée"
	if err == nil {
		var x reglageChange
		fermees := 0
		if x, err = c.changerOIDC(ctx, q, avant, n, &fermees); err == nil {
			err = c.appliquer(ctx, x)
		}
		if fermees > 0 {
			ok = fmt.Sprintf("connexion unique enregistrée ; %d session(s) fermée(s)", fermees)
		}
	}
	c.retour(q, "/settings/sso", err, ok)
}

// fermerSessionsOIDC : sessions ouvertes par la connexion unique que le
// nouveau réglage ne permettrait plus (SPEC § 625) ; avant, elles duraient
// jusqu'à leur fin normale. garder : celle de l'administrateur qui règle.
//   - coupée, autre fournisseur, autre client ou autre groupe requis : toutes ;
//   - 2FA demandée à tous : celles ouvertes sans code.
func (c *Console) fermerSessionsOIDC(avant, n ReglagesOIDC, garder string) int {
	toutes := avant.Actif && !n.Actif || n.Emetteur != avant.Emetteur || n.ClientID != avant.ClientID ||
		n.GroupeRequis != avant.GroupeRequis && n.GroupeRequis != ""
	sansCode := n.DeuxFacteursTous && !avant.DeuxFacteursTous
	return c.sessions.FermerSi(garder, func(s *auth.Session) bool {
		return toutes && s.ViaOIDC || sansCode && s.ParOIDC
	})
}

// changerOIDC : réglages déjà vérifiés, code 2FA aussi. fermees (facultatif) :
// nombre de sessions fermées, connu une fois le changement appliqué.
func (c *Console) changerOIDC(ctx context.Context, q *req, avant, n ReglagesOIDC, fermees *int) (reglageChange, error) {
	if n.Actif && n.Secret == "" {
		return reglageChange{}, errors.New("secret du client à saisir")
	}
	// Activée : le fournisseur doit répondre (adresse fausse vue tout de suite).
	if n.Actif {
		if _, err := oidc.Decouvrir(ctx, clientOIDC, n.Emetteur); err != nil {
			return reglageChange{}, err
		}
	}
	// Secret du client déjà chiffré (secrets.Chiffrer) ; ancienne valeur
	// masquée dans l'audit (MasquerJSON).
	b, _ := json.Marshal(n)      // #nosec G117 -- secret chiffré
	va, _ := json.Marshal(avant) // #nosec G117 -- secret chiffré, masqué ci-dessous
	return reglageChange{
		ecrire: func(tx *sql.Tx) error {
			return ecrireReglageAuditTx(ctx, tx, cleReglageOIDC, string(b), q.qui(), "reglage_oidc", secrets.MasquerJSON(string(va)), q.t)
		},
		suite: func() error {
			c.oidc.mu.Lock()
			c.oidc.f, c.oidc.rate = nil, nil // redécouverte au prochain usage
			c.oidc.mu.Unlock()
			f := c.fermerSessionsOIDC(avant, n, q.s.Empreinte)
			if fermees != nil {
				*fermees = f
			}
			return nil
		}}, nil
}

// garderSecret : secret non ressaisi. Gardé seulement pour le même
// fournisseur et le même client (SPEC § 313, comme les canaux) : sinon il
// partirait vers un autre.
func (r *ReglagesOIDC) garderSecret(avant ReglagesOIDC) error {
	if avant.Secret == "" || (r.Emetteur == avant.Emetteur && r.ClientID == avant.ClientID) {
		return nil
	}
	r.Secret = ""
	if r.Actif {
		return errors.New("adresse du fournisseur ou identifiant du client changé : saisir aussi le secret du client")
	}
	return nil
}

func (r ReglagesOIDC) valider() error {
	if len(r.Bouton) > 60 || len(r.Revendication) > 64 || len(r.Groupes) > 64 || len(r.GroupeRequis) > 128 ||
		len(r.GroupeAdmin) > 128 || len(r.Domaine) > 253 || len(r.ClientID) > 256 {
		return errors.New("valeur trop longue")
	}
	if !r.Actif && r.Emetteur == "" {
		return nil
	}
	if u, err := url.Parse(r.Emetteur); err != nil || u.Scheme != "https" || u.Host == "" {
		return errors.New("adresse du fournisseur : https://… attendue")
	}
	if r.Actif || r.Interface != "" {
		if err := verifierAdresseOIDC(r.Interface); err != nil {
			return err
		}
	}
	if r.Actif && r.ClientID == "" {
		return errors.New("identifiant du client à saisir")
	}
	return nil
}

// POST /users action « delier_oidc » : voir pages_comptes.go.
