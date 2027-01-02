// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"encoding/base64"
	"errors"
	"fmt"
	"html/template"
	"mirador-stack/internal/server/auth"
	"mirador-stack/internal/server/flotte"
	"net/http"
	"net/netip"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/server/notif"
	"mirador-stack/internal/server/secrets"
)

// --- Mon compte --------------------------------------------------------------------

type donneesCompte struct {
	U             auth.Utilisateur
	Secret, Etape string
	QR            template.URL
	// Codes de secours et passkeys (SPEC § 20).
	CodesRestants   int
	CodesNouveaux   []string // tout juste créés : affichés cette fois seulement
	Passkeys        []auth.Passkey
	PasskeyPossible bool   // faux sous une adresse IP ou sans HTTPS
	Domaine         string // domaine de l'interface (rpId)
	// Notifications push (SPEC § 35) : clé publique du serveur donnée au
	// navigateur, appareils abonnés de ce compte, canal activé ou non.
	PushCle        string
	PushAppareils  []notif.AppareilPush
	PushCanalActif bool
	// Connexion unique (SPEC § 177) : bouton du fournisseur réglé (vide sinon).
	OIDC string
	// OIDCPret : code 2FA donné pour « Lier mon compte » (SPEC § 181) :
	// le bouton « Continuer chez le fournisseur » est proposé.
	OIDCPret bool
	// Passkey en cours de création (défi préparé après le code 2FA).
	PKDefi, PKNom, PKUtilisateur, PKExclure, PKAlgorithmes string
}

func (c *Console) pageCompte(q *req) {
	ctx := q.r.Context()
	d := donneesCompte{U: q.u}
	if reg := c.lireOIDC(ctx); reg.pret() {
		d.OIDC = reg.bouton()
		d.OIDCPret = liaisonPermise(q.s, q.t)
	}
	if nouvelle2FAPermise(q.s, q.t) {
		d.QR, _ = auth.ImageQR(auth.URITOTP(q.u.Nom, q.s.SecretPropose))
		d.Secret = grouper(q.s.SecretPropose)
	}
	d.CodesRestants, _ = auth.CodesSecoursRestants(ctx, c.db, q.u.ID)
	if len(q.s.CodesSecours) > 0 {
		d.CodesNouveaux = q.s.CodesSecours
		c.sessions.Modifier(q.s.Empreinte, func(s *auth.Session) { s.CodesSecours = nil })
	}
	d.Passkeys, _ = auth.ListerPasskeys(ctx, c.db, q.u.ID)
	if _, pub, err := notif.ClePush(ctx, c.db, c.opt.Cle, q.t); err == nil {
		d.PushCle = pub
	} else {
		c.journal.Error("notifications push : clé du serveur", "erreur", err)
	}
	d.PushAppareils, _ = notif.ListerAppareilsPush(ctx, c.db, q.u.ID)
	if r, err := notif.LireReglages(ctx, c.db); err == nil && r.Canaux.Application != nil {
		d.PushCanalActif = r.Canaux.Application.Actif
	}
	if domaine, _, err := auth.DomaineEtOrigine(q.r.Host); err == nil {
		d.Domaine, d.PasskeyPossible = domaine, auth.PasskeyPossible(domaine)
	}
	if q.s.DefiPasskey != "" && q.t.Sub(q.s.DefiPasskeyLe) <= auth.DureeDefiPasskey {
		d.PKDefi, d.PKNom = q.s.DefiPasskey, q.s.NomPasskey
		d.PKUtilisateur = base64.RawURLEncoding.EncodeToString([]byte("mirador-" + strconv.FormatInt(q.u.ID, 10)))
		var exclure, algs []string
		for _, p := range d.Passkeys {
			exclure = append(exclure, p.IdentifiantB64())
		}
		for _, a := range auth.AlgorithmesPasskey {
			algs = append(algs, strconv.Itoa(a))
		}
		d.PKExclure, d.PKAlgorithmes = strings.Join(exclure, ","), strings.Join(algs, ",")
	}
	c.rendre(q, "compte", "Mon compte", "compte", d)
}

// verifierCodeOuSecours : code 2FA, ou code de secours (champ « secours »)
// pour qui a perdu son téléphone et doit recréer sa 2FA.
func (c *Console) verifierCodeOuSecours(q *req) error {
	secours := q.r.PostFormValue("secours")
	if secours == "" {
		return c.verifierCodeFrais(q)
	}
	if c.sensibleBloque(q) {
		return errTropEssais
	}
	finir, libre := c.debuterSensible(q)
	if !libre {
		return errTropEssais
	}
	defer finir()
	bon, err := auth.UtiliserCodeSecours(q.r.Context(), c.db, q.u, secours, q.ip.String(), q.t)
	if err != nil {
		return err
	}
	if !bon {
		if err := c.echecSensible(q, "code de secours faux (action sensible)"); err != nil {
			return err
		}
		return errors.New("code de secours faux ou déjà utilisé")
	}
	return nil
}

// postCodesSecours : dix nouveaux codes (les anciens ne valent plus rien),
// affichés une seule fois sur la page du compte.
func (c *Console) postCodesSecours(q *req) {
	err := c.verifierCodeFrais(q)
	if err == nil {
		var codes []string
		if codes, err = auth.CreerCodesSecours(q.r.Context(), c.db, q.u, q.qui(), q.ip.String(), q.t); err == nil {
			c.sessions.Modifier(q.s.Empreinte, func(s *auth.Session) { s.CodesSecours = codes })
		}
	}
	c.retour(q, "/account#secours", err, "nouveaux codes de secours créés : les noter maintenant, ils ne seront plus affichés")
}

// postPasskeyPreparer : code 2FA demandé, puis un défi est gardé dans la
// session ; la page propose alors de créer la clé sur l'appareil.
func (c *Console) postPasskeyPreparer(q *req) {
	err := func() error {
		domaine, _, err := auth.DomaineEtOrigine(q.r.Host)
		if err != nil || !auth.PasskeyPossible(domaine) {
			return errors.New("les passkeys demandent un nom de domaine en HTTPS (pas une adresse IP)")
		}
		if err := c.verifierCodeFrais(q); err != nil {
			return err
		}
		defi, err := auth.NouveauDefiPasskey()
		if err != nil {
			return err
		}
		nom := auth.NomPasskey(q.r.PostFormValue("nom"))
		c.sessions.Modifier(q.s.Empreinte, func(s *auth.Session) { s.DefiPasskey, s.DefiPasskeyLe, s.NomPasskey = defi, q.t, nom })
		return nil
	}()
	c.retour(q, "/account#passkeys", err, "code accepté : créer maintenant la passkey sur cet appareil (5 minutes)")
}

// postPasskeyEnregistrer : réponse du navigateur après la création.
func (c *Console) postPasskeyEnregistrer(q *req) {
	err := func() error {
		defi, nom := c.sessions.PrendreDefiPasskey(q.s.Empreinte, q.t)
		if defi == "" {
			return errors.New("demande expirée : recommencer avec un code 2FA")
		}
		domaine, origine, err := auth.DomaineEtOrigine(q.r.Host)
		if err != nil {
			return err
		}
		p, err := auth.VerifierCreation(q.r.PostFormValue("client"), q.r.PostFormValue("attestation"), defi, domaine, origine)
		if err != nil {
			c.journal.Warn("console : création de passkey refusée", "ip", q.ip.String(), "utilisateur", q.u.Nom, "detail", err.Error())
			return errors.New("passkey refusée par le serveur (détail dans le journal)")
		}
		return auth.AjouterPasskey(q.r.Context(), c.db, q.u, p, nom, q.ip.String(), q.t)
	}()
	c.retour(q, "/account#passkeys", err, "passkey enregistrée : elle peut remplacer le code 2FA à la connexion")
}

func (c *Console) postPasskeySupprimer(q *req) {
	err := c.verifierCodeFrais(q)
	if err == nil {
		var id int64
		if id, err = strconv.ParseInt(q.r.PostFormValue("id"), 10, 64); err == nil {
			err = auth.SupprimerPasskey(q.r.Context(), c.db, q.u, id, q.ip.String(), q.t)
		}
	}
	c.retour(q, "/account#passkeys", err, "passkey supprimée")
}

// comparerMotDePasse : vérification d'un mot de passe (variable pour les
// tests : simuler un serveur occupé).
var comparerMotDePasse = auth.ComparerOccupe

// postMotDePasse : ancien mot de passe + code 2FA + nouveau (deux fois).
// Les autres sessions du compte sont fermées.
func (c *Console) postMotDePasse(q *req) {
	err := func() error {
		// Verrou vérifié AVANT Argon2id (sinon la réponse dirait si le mot
		// de passe est juste, même verrouillé) ; même message pour un mot
		// de passe ou un code faux.
		if c.sensibleBloque(q) {
			return errTropEssais
		}
		finir, libre := c.debuterSensible(q)
		if !libre {
			return errTropEssais
		}
		// Serveur occupé (trop de calculs Argon2id en même temps) : ce n'est
		// pas un essai manqué, rien n'est compté (revue du 28/11).
		bon, occupe := comparerMotDePasse(q.u.MotDePasse, q.r.PostFormValue("actuel"))
		if occupe {
			finir()
			return auth.ErrOccupe
		}
		if !bon {
			err := c.echecSensible(q, "mot de passe faux (changement)")
			finir()
			if err != nil {
				return err
			}
			return errors.New("mot de passe actuel ou code 2FA faux")
		}
		finir() // avant verifierCode, qui réserve son propre essai
		if err := c.verifierCodeFrais(q); err != nil {
			if errors.Is(err, errTropEssais) || errors.Is(err, errSessionFermee) {
				return err
			}
			return errors.New("mot de passe actuel ou code 2FA faux")
		}
		n := q.r.PostFormValue("nouveau")
		if n != q.r.PostFormValue("nouveau2") {
			return errors.New("les deux nouveaux mots de passe sont différents")
		}
		if err := auth.DefinirMotDePasse(q.r.Context(), c.db, q.u.Nom, n, q.qui(), q.ip.String(), q.t); err != nil {
			return err
		}
		return c.garderSession(q)
	}()
	c.retour(q, "/account", err, "mot de passe changé ; les autres sessions sont fermées")
}

// garderSession : après un changement qui ferme les sessions du compte
// (generation + 1), la session courante continue avec un nouvel identifiant.
// Appareil de confiance (SPEC § 78) : il le reste (revue du 17/12 : avant,
// le nouveau cookie était un cookie de session, et la base gardait
// l'ancienne empreinte et l'ancienne génération ; « Rester connecté » était
// perdu à la fermeture du navigateur ou au redémarrage du serveur).
func (c *Console) garderSession(q *req) error {
	ctx := q.r.Context()
	c.oublierComptes()
	u, err := auth.LireUtilisateurID(ctx, c.db, q.u.ID)
	if err != nil {
		return err
	}
	if u.Desactive || u.Generation > q.s.Generation+1 {
		// Un autre changement a eu lieu en même temps (compte repris en main
		// par une commande) : cette session ne continue pas (SPEC § 310).
		return auth.ErrCompteChange
	}
	ancienne, confiance := q.s.Empreinte, q.s.Confiance
	c.fermerSessionsCompte(ctx, u.ID, ancienne)
	// Confiance remise plus bas (noterConfiance), sous le nouvel identifiant.
	id := c.sessions.Renouveler(ancienne, q.t, func(s *auth.Session) {
		s.Generation = u.Generation
		s.SecretPropose = ""
		s.Confiance = false
	})
	if confiance {
		// L'ancienne ligne ne sert plus (empreinte et génération périmées).
		_ = auth.OublierConfiance(ctx, c.db, ancienne)
	}
	q.s = c.sessions.Lire(id)
	if q.s == nil {
		return errors.New("session perdue")
	}
	// Nouvelle ligne (nouvelle empreinte, génération du compte relue) et
	// cookie daté ; si la base refuse, ou si le réglage interdit désormais
	// les appareils de confiance : cookie de session ordinaire.
	if confiance && !c.securite.Load().SansConfiance && c.noterConfiance(q.w, q.r, id, u.ID, u.Generation, q.ip.String(), q.t) {
		q.s = c.sessions.Lire(id)
		return nil
	}
	auth.PoserCookie(q.w, id)
	return nil
}

// post2FANouvelle : préparer une nouvelle 2FA (code actuel demandé). Elle
// ne remplace l'ancienne qu'après un code juste de la nouvelle : on ne peut
// pas s'enfermer dehors avec un téléphone mal réglé.
func (c *Console) post2FANouvelle(q *req) {
	err := c.verifierCodeOuSecours(q)
	if err == nil {
		var secret string
		if secret, err = auth.NouveauSecretTOTP(); err == nil {
			c.sessions.Modifier(q.s.Empreinte, func(s *auth.Session) { s.SecretPropose, s.SecretProposeLe = secret, q.t })
		}
	}
	c.retour(q, "/account", err, "scanner le nouveau QR code puis saisir un code de la nouvelle 2FA")
}

// dureeNouvelle2FA : temps pour scanner et confirmer. Au-delà, le code
// actuel est redemandé (SPEC § 314) : une session laissée ouverte ne permet
// pas de poser une autre 2FA plus tard.
const dureeNouvelle2FA = 10 * time.Minute

func nouvelle2FAPermise(s *auth.Session, t time.Time) bool {
	return s.SecretPropose != "" && t.Sub(s.SecretProposeLe) <= dureeNouvelle2FA
}

func (c *Console) post2FAConfirmer(q *req) {
	err := func() error {
		if !nouvelle2FAPermise(q.s, q.t) {
			return errors.New("aucune nouvelle 2FA en cours")
		}
		pas, ok := auth.VerifierTOTP(q.s.SecretPropose, q.r.PostFormValue("code"), q.t, 0)
		if !ok {
			return errors.New("code faux : la 2FA actuelle est gardée")
		}
		ch, err := secrets.Chiffrer(c.opt.Cle, usageTOTP, q.s.SecretPropose)
		if err != nil {
			return err
		}
		if err := auth.DefinirTOTPSession(q.r.Context(), c.db, q.u, ch, pas, q.qui(), q.ip.String(), q.t); err != nil {
			return err
		}
		return c.garderSession(q)
	}()
	c.retour(q, "/account", err, "nouvelle 2FA enregistrée ; les autres sessions sont fermées")
}

func (c *Console) post2FAAbandonner(q *req) {
	c.sessions.Modifier(q.s.Empreinte, func(s *auth.Session) { s.SecretPropose = "" })
	c.retour(q, "/account", nil, "nouvelle 2FA abandonnée, l'actuelle est gardée")
}

// --- Utilisateurs (admin) ----------------------------------------------------------

func (c *Console) pageUtilisateurs(q *req) {
	d, err := c.donneesUtilisateurs(q)
	if err != nil {
		c.flash(q, "", err.Error())
	}
	c.rendre(q, "utilisateurs", "Utilisateurs", "reglages", d)
}

// gesteMDP : changer le mot de passe d'un compte.
const gesteMDP = "mot_de_passe"

// postUtilisateur : toutes les actions sur les comptes. Sensibles (brief :
// « changement de sécurité ») : code 2FA de l'admin demandé à chaque fois.
func (c *Console) postUtilisateur(q *req) {
	ctx := q.r.Context()
	action := q.r.PostFormValue("action")
	nom := strings.TrimSpace(q.r.PostFormValue("nom"))
	ip := q.ip.String()
	ok := "fait"
	// Lu AVANT l'action : après une suppression, le compte n'existe plus
	// et ses sessions doivent quand même être fermées (revue du 11/11).
	cible, _ := auth.LireUtilisateur(ctx, c.db, nom)
	// La touche Entrée active le premier bouton du formulaire, « Changer le
	// rôle » : un nouveau mot de passe tapé plus bas était oublié, et la page
	// disait « rôle du compte changé » (seconde relecture du 02/01).
	memeRole := action == "role" && cible.Nom != "" && q.r.PostFormValue("role") == cible.Role
	err := c.verifierCodeFrais(q)
	if action == "role" && q.r.PostFormValue("mot_de_passe") != "" && err == nil {
		if !memeRole {
			err = errors.New("rôle et mot de passe : changer l'un, puis l'autre")
		}
		action = gesteMDP
	}
	if err == nil {
		switch action {
		case "creer":
			err = auth.CreerUtilisateur(ctx, c.db, nom, q.r.PostFormValue("role"), q.r.PostFormValue("mot_de_passe"), q.qui(), ip, q.t)
			ok = "compte créé : la personne crée sa 2FA à sa première connexion"
		case "role":
			role := q.r.PostFormValue("role")
			if memeRole {
				err = errors.New("même rôle qu'avant : rien n'a été changé")
				break
			}
			if nom == q.u.Nom && role != q.u.Role {
				// Changer son propre rôle peut enfermer dehors : à confirmer.
				// Les autres sessions du compte sont fermées (revue du 10/12,
				// SPEC § 181) ; celle-ci continue, avec un nouvel identifiant.
				if err = auth.DefinirRole(ctx, c.db, nom, role, q.qui(), ip, q.t); err == nil {
					if err = c.garderSession(q); err == nil {
						_, err = DemanderConfirmationRole(ctx, c.db, nom, q.u.Role, q.qui(), q.t)
					}
					ok = "rôle changé : confirmer dans les 2 minutes (bandeau en haut), sinon il revient"
				}
			} else {
				err = auth.DefinirRole(ctx, c.db, nom, role, q.qui(), ip, q.t)
				ok = "rôle du compte changé"
			}
		case "perimetre":
			// Compte limité à des sites ou à des groupes (SPEC § 176) :
			// valeurs « site:NOM » ou « groupe:NOM », d'une seule sorte.
			var s string
			s, err = perimetreDuFormulaire(q.r.PostForm["perimetre"])
			if err == nil {
				err = auth.DefinirPerimetre(ctx, c.db, nom, s, q.qui(), ip, q.t)
			}
			ok = "accès du compte changé"
		case "delier_oidc":
			// Connexion unique (SPEC § 177) : la prochaine connexion par le
			// fournisseur liera de nouveau le compte (selon les réglages).
			err = auth.DelierOIDC(ctx, c.db, nom, q.qui(), ip, q.t)
			ok = "lien avec la connexion unique retiré"
		case "desactiver", "activer":
			if nom == q.u.Nom {
				err = errors.New("on ne peut pas désactiver son propre compte")
				break
			}
			err = auth.DefinirDesactive(ctx, c.db, nom, action == "desactiver", q.qui(), ip, q.t)
			ok = "compte réactivé"
			if action == "desactiver" {
				ok = "compte désactivé, ses sessions sont fermées"
			}
		case "reinitialiser_2fa":
			// Revue du 28/11 : nouveau mot de passe obligatoire, comme la
			// commande utilisateur-secours. Sans lui, qui connaît (ou a
			// volé) l'ancien mot de passe créait sa propre 2FA à la place
			// de la personne.
			mdp := q.r.PostFormValue("mot_de_passe")
			if mdp == "" {
				err = errors.New("supprimer la 2FA : saisir aussi un nouveau mot de passe (provisoire, à transmettre à la personne)")
				break
			}
			if err = auth.DefinirMotDePasse(ctx, c.db, nom, mdp, q.qui(), ip, q.t); err != nil {
				break
			}
			// Lien de connexion unique retiré aussi (revue du 10/12, SPEC
			// § 181) : posé par quelqu'un qui avait pris le compte, il lui
			// rouvrirait la porte sans mot de passe. Avant la 2FA (§ 310).
			var lien bool
			if lien, err = auth.RetirerIdentite(ctx, c.db, nom, q.qui(), ip, q.t); err != nil {
				break
			}
			if err = auth.ReinitialiserTOTP(ctx, c.db, nom, q.qui(), ip, q.t); err == nil {
				err = auth.EffacerSecoursEtPasskeys(ctx, c.db, nom)
			}
			ok = "mot de passe provisoire posé ; 2FA, codes de secours et passkeys supprimés : la personne recrée sa 2FA à sa prochaine connexion"
			if lien {
				ok = "mot de passe provisoire posé ; 2FA, codes de secours, passkeys et lien de connexion unique supprimés : la personne recrée sa 2FA à sa prochaine connexion"
			}
		case gesteMDP:
			err = auth.DefinirMotDePasse(ctx, c.db, nom, q.r.PostFormValue("mot_de_passe"), q.qui(), ip, q.t)
			ok = "mot de passe changé, sessions de ce compte fermées"
			// Revue du 28/11 : case « effacer aussi les passkeys et codes de
			// secours » (cochée d'office) ; sinon une passkey ou un code de
			// secours ouvrait encore le compte sans le nouveau mot de passe.
			if err == nil && q.r.PostFormValue("effacer_secours") == "1" {
				// Le lien de connexion unique est un autre moyen d'entrer
				// sans le nouveau mot de passe : retiré aussi (SPEC § 181).
				var lien bool
				if lien, err = auth.RetirerIdentite(ctx, c.db, nom, q.qui(), ip, q.t); err != nil {
					break
				}
				err = auth.EffacerSecoursEtPasskeys(ctx, c.db, nom)
				ok = "mot de passe changé, passkeys et codes de secours supprimés, sessions de ce compte fermées"
				if lien {
					ok = "mot de passe changé, passkeys, codes de secours et lien de connexion unique supprimés, sessions de ce compte fermées"
				}
			}
		case "supprimer":
			if nom == q.u.Nom {
				err = errors.New("on ne peut pas supprimer son propre compte")
				break
			}
			err = auth.SupprimerUtilisateur(ctx, c.db, nom, q.qui(), ip, q.t)
			ok = "compte supprimé"
		default:
			err = errors.New("action inconnue")
		}
	}
	if err == nil {
		// Sessions de la cible fermées (mémoire et appareils de confiance),
		// sauf pour un périmètre (relu à chaque requête) ou un rôle inchangé.
		// Rôle changé : fermées aussi depuis la revue du 10/12 (SPEC § 181).
		inchange := action == "perimetre" || (action == "role" && cible.Role == q.r.PostFormValue("role"))
		if cible.ID != 0 && !inchange {
			c.fermerSessionsCompte(q.r.Context(), cible.ID, q.s.Empreinte)
		}
		c.oublierComptes()
	}
	c.retour(q, "/users", err, ok)
}

// perimetreDuFormulaire : choix « site:a », « site:b »… → « site:a,b » ;
// rien de choisi = tout le parc.
func perimetreDuFormulaire(choix []string) (string, error) {
	sorte := ""
	var valeurs []string
	for _, x := range choix {
		s, v, ok := strings.Cut(x, ":")
		if !ok || v == "" {
			return "", errors.New("périmètre : choix invalide")
		}
		if sorte != "" && s != sorte {
			return "", errors.New("périmètre : choisir des sites ou des groupes, pas les deux")
		}
		sorte = s
		valeurs = append(valeurs, v)
	}
	if sorte == "" {
		return "", nil
	}
	return sorte + ":" + strings.Join(valeurs, ","), nil
}

// --- Sécurité (admin) --------------------------------------------------------------

type donneesSecurite struct {
	S         Securite
	Defaut    Securite
	Sessions  []auth.Session
	MonIP     string
	MaSession string       // Ref de la session qui regarde la page (« cette session »)
	Bilan     []pointBilan // ce qui va bien, ce qui est à regarder (SPEC § 38)
	// Appareils de confiance (SPEC § 78), avec la date où ils expirent.
	Appareils []appareilVue
	// Adresses SSH connues (retour du 27/11) et machines (choix de la portée).
	SSHConnues []flotte.SSHConnue
	// Formulaire d'ajout ou de modification (?modifier_ssh=ID, SPEC § 216) ;
	// machines par le sélecteur commun (grand parc).
	SSHForm formSSH
	// Case « Accepter TLS 1.2 » (SPEC § 171) : HTTPS fait par mirador, et
	// option imposée par server.conf.
	TLSInterne, TLS12Fichier bool
}

type formSSH struct {
	ID          int64
	Plage, Note string
	Puces       []puceMachine
}

type appareilVue struct {
	auth.Confiance
	Expire time.Time
}

func (c *Console) pageSecurite(q *req) {
	s, err := LireSecurite(q.r.Context(), c.db)
	if err != nil {
		c.flash(q, "", err.Error())
	}
	ss := c.sessions.Lister()
	sort.Slice(ss, func(i, j int) bool { return ss[i].Vue.After(ss[j].Vue) })
	d := donneesSecurite{S: s, Defaut: SecuriteDefaut(), Sessions: ss, MonIP: q.ip.String(), MaSession: q.s.Ref(),
		TLSInterne: c.opt.TLSInterne, TLS12Fichier: c.opt.TLS12Fichier}
	if as, err := auth.ListerConfiance(q.r.Context(), c.db); err == nil {
		in, max := s.DureesConfiance()
		for _, a := range as {
			fin := a.CreeLe.Add(max)
			if f2 := a.VuLe.Add(in); f2.Before(fin) {
				fin = f2
			}
			d.Appareils = append(d.Appareils, appareilVue{Confiance: a, Expire: fin})
		}
	}
	if us, err := auth.ListerUtilisateurs(q.r.Context(), c.db); err == nil {
		d.Bilan = bilanSecurite(s, us, c.codesSeulAdmin(q.r.Context(), us))
	}
	d.SSHConnues, _ = flotte.ListerSSHConnues(q.r.Context(), c.db)
	if id, _ := strconv.ParseInt(q.r.URL.Query().Get("modifier_ssh"), 10, 64); id > 0 {
		if x, err := flotte.LireSSHConnue(q.r.Context(), c.db, id); err == nil {
			d.SSHForm = formSSH{ID: x.ID, Plage: x.Prefixe.String(), Note: x.Note}
			if x.Machine != "" {
				d.SSHForm.Puces = c.puces(q, []string{x.Machine})
			}
		} else {
			c.flash(q, "", q.T(err.Error()))
		}
	}
	c.rendre(q, "securite", "Sécurité de l'interface", "reglages", d)
}

// postSSHConnues : ajouter ou retirer une adresse SSH connue (retour du
// 27/11). Ajouter (moins d'alertes, plage saisie à la main) : code 2FA
// ressaisi à chaque fois, même en mode administration (revue du 28/11).
func (c *Console) postSSHConnues(q *req) {
	ctx := q.r.Context()
	var err error
	ok := ""
	switch q.r.PostFormValue("action") {
	case "ajouter", "modifier":
		if err = c.verifierCodeFrais(q); err != nil {
			break
		}
		// Machines (sélecteur commun, SPEC § 216) : vide = toutes ; à
		// l'ajout, une ligne par machine.
		machines := lireChoix(q, "machine", "machine_texte")
		noms := c.nomsMachines(ctx)
		var inconnues []string
		for _, m := range machines {
			if !slices.Contains(noms, m) {
				inconnues = append(inconnues, m)
			}
		}
		if len(inconnues) > 0 {
			err = fmt.Errorf("machines inconnues : %s", strings.Join(inconnues, ", "))
			break
		}
		ou := strings.Join(machines, ", ")
		if ou == "" {
			ou = "toutes les machines"
		} else if len(machines) > 5 {
			ou = fmt.Sprintf("%d machines", len(machines))
		}
		if q.r.PostFormValue("action") == "modifier" {
			id, _ := strconv.ParseInt(q.r.PostFormValue("id"), 10, 64)
			var avant, apres string
			if len(machines) > 1 {
				err = errors.New("modification : une seule machine (ou toutes) ; ajouter les autres")
			} else {
				avant, apres, err = flotte.ModifierSSHConnue(ctx, c.db, id, q.r.PostFormValue("plage"), strings.Join(machines, ""), q.r.PostFormValue("note"), q.qui(), q.t)
			}
			if err == nil {
				_ = Auditer(ctx, c.db, q.qui(), "ssh_adresse_modifiee", avant+" → "+apres, "", "", q.ip.String(), q.t)
				ok = fmt.Sprintf("adresse connue modifiée : %s", apres)
			} else if err.Error() != "adresse connue introuvable" {
				// Refus : retour au formulaire de modification.
				c.retour(q, "/security?modifier_ssh="+strconv.FormatInt(id, 10)+"#ssh", err, "")
				return
			}
			break
		}
		var p netip.Prefix
		if p, err = flotte.AjouterSSHConnues(ctx, c.db, q.r.PostFormValue("plage"), machines, q.r.PostFormValue("note"), q.qui(), q.t); err == nil {
			_ = Auditer(ctx, c.db, q.qui(), "ssh_adresse_connue", p.String()+" ("+ou+")", "", "", q.ip.String(), q.t)
			ok = fmt.Sprintf("%s ajoutée (%s)", p.String(), ou)
		}
	case "retirer":
		id, _ := strconv.ParseInt(q.r.PostFormValue("id"), 10, 64)
		var quoi string
		if quoi, err = flotte.RetirerSSHConnue(ctx, c.db, id); err == nil {
			_ = Auditer(ctx, c.db, q.qui(), "ssh_adresse_retiree", quoi, "", "", q.ip.String(), q.t)
			ok = fmt.Sprintf("%s retirée : une connexion depuis elle alertera de nouveau", quoi)
		}
	default:
		err = errors.New("action inconnue")
	}
	c.retour(q, "/security#ssh", err, ok)
}

func (c *Console) postSecurite(q *req) {
	err := func() error {
		if err := c.verifierCodeFrais(q); err != nil {
			return err
		}
		var s Securite
		if q.r.PostFormValue("defaut") != "" {
			s = SecuriteDefaut()
		} else {
			var e1, e2, e3, e4, e5 error
			// Un nombre seul est compté dans l'unité affichée à côté du
			// champ (SPEC § 38) ; « 30m », « 12h » restent acceptés.
			s.Inactivite, e1 = lireDureeUnite(q.r, "inactivite", "min")
			s.DureeMax, e2 = lireDureeUnite(q.r, "duree_max", "h")
			s.Verrou, e3 = lireDureeUnite(q.r, "verrou", "min")
			if v := strings.TrimSpace(q.r.PostFormValue("mode_admin")); v == "0" || v == "" {
				s.ModeAdmin = 0
			} else {
				s.ModeAdmin, e5 = lireDureeUnite(q.r, "mode_admin", "min")
			}
			s.Echecs, e4 = strconv.Atoi(q.r.PostFormValue("echecs"))
			if e4 != nil {
				e4 = errors.New("échecs : nombre attendu")
			}
			if err := errors.Join(e1, e2, e3, e4, e5); err != nil {
				return err
			}
			s.IPs = strings.TrimSpace(q.r.PostFormValue("ips"))
			s.SansPasskeySeule = q.r.PostFormValue("passkey_seule") == ""
			s.FiltreProxy = q.r.PostFormValue("filtre_proxy") != ""
			// Case grisée (imposé par server.conf, ou TLS fait par un
			// proxy) : la valeur enregistrée ne change pas.
			if c.opt.TLSInterne && !c.opt.TLS12Fichier {
				s.TLS12 = q.r.PostFormValue("tls12") != ""
			} else if avant := c.securite.Load(); avant != nil {
				s.TLS12 = avant.TLS12
			}
			s.SansConfiance = q.r.PostFormValue("confiance") == ""
			var e6, e7 error
			s.ConfianceMax, e6 = lireDureeUnite(q.r, "confiance_max", "j")
			s.ConfianceInactivite, e7 = lireDureeUnite(q.r, "confiance_inactivite", "j")
			if err := errors.Join(e6, e7); err != nil {
				return err
			}
		}
		if err := s.Valider(); err != nil {
			return err
		}
		if !s.AdresseAutorisee(q.ip) {
			return fmt.Errorf("votre adresse actuelle (%s) n'est pas dans la liste : refusé", q.ip.String())
		}
		id, err := EcrireSecurite(q.r.Context(), c.db, s, q.qui(), q.ip.String(), q.t)
		if err != nil {
			return err
		}
		c.securite.Store(&s)
		if id != 0 {
			c.flash(q, "liste d'adresses changée : la confirmer dans les 2 minutes (bandeau en haut), sinon l'ancienne revient", "")
			http.Redirect(q.w, q.r, "/security", http.StatusSeeOther)
			return errRedirige
		}
		return nil
	}()
	if errors.Is(err, errRedirige) {
		return
	}
	c.retour(q, "/security", err, "réglages de sécurité enregistrés")
}

// errRedirige : la réponse est déjà faite.
var errRedirige = errors.New("redirigé") // i18n:non

// postConfirmer : confirmation d'un changement « à confirmer ». Le fait
// même que cette requête arrive prouve que la nouvelle configuration laisse
// entrer.
// Seuls l'auteur du changement ou un admin peuvent le confirmer : un compte
// en lecture seule ne doit pas empêcher l'annulation automatique qui protège
// l'admin qui s'est enfermé dehors (revue du 11/11).
func (c *Console) postConfirmer(q *req) {
	id, _ := strconv.ParseInt(q.r.PostFormValue("id"), 10, 64)
	var par string
	_ = c.db.QueryRowContext(q.r.Context(), `SELECT par FROM a_confirmer WHERE id = ?`, id).Scan(&par)
	if !q.admin() && par != q.qui() {
		c.retour(q, refererLocal(q.r), errors.New("seul l'auteur du changement ou un administrateur peut le confirmer"), "")
		return
	}
	err := Confirmer(q.r.Context(), c.db, id, q.qui(), q.ip.String(), q.t)
	c.retour(q, refererLocal(q.r), err, "changement confirmé")
}

// postFermerSession : un admin ferme une session ouverte (vol de cookie
// soupçonné, poste oublié).
func (c *Console) postFermerSession(q *req) {
	e := q.r.PostFormValue("session")
	// « Fermer toutes les autres » (SPEC § 38) : toutes sauf celle-ci.
	// Code 2FA ressaisi (revue du 28/11) : une session volée ne doit pas
	// pouvoir mettre dehors tous les autres comptes d'un coup.
	if e == "autres" {
		if err := c.verifierCodeFrais(q); err != nil {
			c.retour(q, "/security#sessions", err, "")
			return
		}
		n := 0
		fermees := map[string]bool{}
		// Appareils de confiance des autres sessions (même s'ils ne sont pas en mémoire).
		if as, err := auth.ListerConfiance(q.r.Context(), c.db); err == nil {
			for _, a := range as {
				if a.Empreinte != q.s.Empreinte && auth.OublierConfiance(q.r.Context(), c.db, a.Empreinte) == nil {
					fermees[a.Empreinte] = true
				}
			}
		}
		for _, s := range c.sessions.Lister() {
			if s.Empreinte != q.s.Empreinte {
				c.sessions.Supprimer(s.Empreinte)
				fermees[s.Empreinte] = true
			}
		}
		n = len(fermees)
		_ = Auditer(q.r.Context(), c.db, q.qui(), "sessions_fermees", "", "", strconv.Itoa(n)+" session(s)", q.ip.String(), q.t)
		c.retour(q, "/security#sessions", nil, fmt.Sprintf("%d session(s) fermée(s)", n))
		return
	}
	// Une session ou un appareil d'un autre : code 2FA ressaisi aussi
	// (revue du 10/12, SPEC § 181), comme pour « Fermer toutes les autres » :
	// une session volée ne doit pas pouvoir mettre dehors, un par un, les
	// autres comptes. Oublier son propre appareil reste libre.
	if e != q.s.Ref() {
		if err := c.verifierCodeFrais(q); err != nil {
			c.retour(q, "/security#sessions", err, "")
			return
		}
	}
	trouvee := false
	// Appareil de confiance : oublié aussi (sinon il rouvrirait la session).
	// Le disque d'abord, voir restaurerConfiance.
	if n, err := auth.OublierConfianceRef(q.r.Context(), c.db, e); err == nil && n > 0 {
		trouvee = true
		_ = Auditer(q.r.Context(), c.db, q.qui(), "appareil_oublie", "", "", e, q.ip.String(), q.t)
	}
	for _, s := range c.sessions.Lister() {
		if s.Ref() == e {
			c.sessions.Supprimer(s.Empreinte)
			trouvee = true
		}
	}
	if trouvee {
		c.retour(q, "/security", nil, "session fermée")
		return
	}
	c.retour(q, "/security", errors.New("session introuvable"), "")
}

// refererLocal : revenir sur la page d'où vient le formulaire (chemin
// local seulement : pas de redirection ouverte vers un autre site).
func refererLocal(r *http.Request) string {
	ref := r.Header.Get("Referer")
	if i := strings.Index(ref, "://"); i >= 0 {
		ref = ref[i+3:]
		if j := strings.Index(ref, "/"); j >= 0 {
			ref = ref[j:]
		} else {
			ref = "/"
		}
	}
	if !strings.HasPrefix(ref, "/") || strings.HasPrefix(ref, "//") || strings.ContainsAny(ref, "\\\r\n") {
		return "/"
	}
	return ref
}
