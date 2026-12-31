// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"html/template"
	"io"
	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/auth"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"mirador-stack/internal/server/secrets"
	"mirador-stack/internal/server/web"
)

// Connexion en deux temps : mot de passe, puis code 2FA (ou création de la
// 2FA si le compte n'en a pas encore). Chaque échec est écrit dans le
// journal du serveur sous une forme fixe, lue par CrowdSec :
//
//	{"level":"WARN","msg":"console : échec de connexion","ip":"…","utilisateur":"…","raison":"…"}

const usageTOTP = "console.totp"

func (c *Console) dechiffrerTOTP(v string) (string, error) {
	return secrets.Dechiffrer(c.opt.Cle, usageTOTP, v)
}

// baseEnPanne : connexion impossible, la base ne répond pas. Le code 2FA utilisé
// doit être noté (il ne sert qu'une fois) : sans écriture, pas de connexion.
// Disque plein : le dire, c'est à régler sur la machine (SPEC § 454).
func (c *Console) baseEnPanne(w http.ResponseWriter, r *http.Request, err error) {
	c.journal.Error("console : connexion impossible, base en panne", "erreur", err)
	texte := "base indisponible"
	if err != nil && strings.Contains(err.Error(), "database or disk is full") {
		texte = "disque du serveur Mirador plein : libérer de la place sur cette machine, puis se reconnecter (pas besoin de redémarrer)"
	}
	http.Error(w, i18n.T(langueRequete(r), texte), http.StatusServiceUnavailable)
}

// donneesConnexion : ce qu'affichent les pages de connexion.
type donneesConnexion struct {
	Nom, Erreur, Secret, Jeton string
	// Suite : page demandée avant la connexion (on y retourne ensuite).
	Suite   string
	QR      template.URL
	Premier bool
	// Passkeys du compte utilisables sous ce domaine (étape du code) : défi,
	// domaine et identifiants (séparés par des virgules), pour passkey.js.
	PKDefi, PKDomaine, PKIds string
	// PKSeule : la page de connexion propose la passkey seule (sans mot de
	// passe) ; PKDomaine est alors rempli, le défi est demandé au clic.
	PKSeule bool
	// OIDC : texte du bouton de connexion unique (vide : pas de bouton, SPEC § 177).
	OIDC string
	// Confiance : la case « Rester connecté sur cet appareil » est proposée
	// (réglage de la page Sécurité, SPEC § 78).
	Confiance bool
}

// passkeySeule : domaine si la connexion par passkey seule est possible
// sous cet hôte (réglage de sécurité, nom de domaine en HTTPS), sinon "".
func (c *Console) passkeySeule(r *http.Request) string {
	if c.securite.Load().SansPasskeySeule {
		return ""
	}
	domaine, _, err := auth.DomaineEtOrigine(r.Host)
	if err != nil || !auth.PasskeyPossible(domaine) {
		return ""
	}
	return domaine
}

// pageConnexionAvec : page de connexion (code HTTP, erreur éventuelle).
func (c *Console) pageConnexionAvec(w http.ResponseWriter, r *http.Request, code int, d donneesConnexion) {
	d.PKDomaine = c.passkeySeule(r)
	d.PKSeule = d.PKDomaine != ""
	d.Confiance = !c.securite.Load().SansConfiance
	if reg := c.lireOIDC(r.Context()); reg.pret() {
		d.OIDC = reg.bouton()
	}
	c.gab(langueRequete(r)).rendreSeuleCode(w, code, "connexion", "Connexion", d)
}

func (c *Console) pageConnexion(w http.ResponseWriter, r *http.Request) {
	// Lien « English / Français » du bas de la page (SPEC § 159).
	if l := r.URL.Query().Get("lang"); i18n.Valide(l) {
		poserCookieLangue(w, l)
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	if c.premierAFaire() {
		http.Redirect(w, r, "/first-admin", http.StatusSeeOther)
		return
	}
	d := donneesConnexion{Suite: suiteLocale(r.URL.Query().Get("suite"))}
	if repriseDemandee(r) {
		d.Erreur = "Session expirée : rien n'a été enregistré. La saisie revient après la connexion."
	}
	c.pageConnexionAvec(w, r, http.StatusOK, d)
}

// premierAFaire : vrai tant qu'aucun compte n'existe. Un compte créé
// autrement (base restaurée, autre processus) annule le jeton tout de suite.
func (c *Console) premierAFaire() bool {
	c.muPremier.Lock()
	defer c.muPremier.Unlock()
	if c.jetonPremier == "" {
		return false
	}
	if n, err := auth.NombreUtilisateurs(context.Background(), c.db); err == nil && n > 0 {
		c.jetonPremier = ""
		return false
	}
	return true
}

// nomJournal : nom écrit dans le journal. Un texte qui n'a pas la forme
// d'un nom de compte n'est jamais écrit : c'est souvent un mot de passe
// tapé par erreur dans le champ « Nom » (le journal est lu par CrowdSec).
func nomJournal(nom string) string {
	if nom == "" || auth.VerifierNom(nom) == nil {
		return nom
	}
	return "(invalide)"
}

// echecConnexion : compteurs de verrouillage + ligne de journal (CrowdSec).
// existe : nom est celui d'un compte de la base (les noms inconnus sont
// comptés à part : ils ne peuvent pas chasser le compteur d'un vrai compte).
func (c *Console) echecConnexion(ip, nom string, existe bool, raison string, t time.Time) {
	c.echecAdresse(ip, nom, raison, t)
	if nom == "" {
		return
	}
	sec := c.securite.Load()
	c.noterVerrou(ip, nom, c.verrous.EchecCompte(nom, existe, 3*sec.Echecs, time.Duration(sec.Verrou), t), t)
}

// echecCode : code 2FA faux, compté à part des mots de passe (SPEC § 439).
func (c *Console) echecCode(ip, nom, raison string, t time.Time) {
	c.echecAdresse(ip, nom, raison, t)
	sec := c.securite.Load()
	c.noterVerrou(ip, nom, c.verrous.EchecCode(nom, 3*sec.Echecs, time.Duration(sec.Verrou), t), t)
}

// echecAdresse : échec compté pour l'adresse seule.
func (c *Console) echecAdresse(ip, nom, raison string, t time.Time) {
	sec := c.securite.Load()
	c.noterEchec(ip, nomJournal(nom), raison)
	if d := c.verrous.EchecAdresse(ip, sec.Echecs, time.Duration(sec.Verrou), t); d > 0 {
		c.journal.Warn("console : adresse verrouillée", "ip", ip, "duree", d.String())
	}
}

func (c *Console) noterVerrou(ip, nom string, d time.Duration, t time.Time) {
	if d > 0 {
		c.journal.Warn("console : compte verrouillé", "ip", ip, "utilisateur", nomJournal(nom), "duree", d.String())
		c.prevenirVerrou(nom, ip, d, t)
	}
}

const (
	messageEchec      = "Nom ou mot de passe faux"
	messageSimultanes = "trop d'essais en même temps : réessayer dans un instant"
)

const (
	corpsConnexion = 32 << 10 // une passkey tient dans 4 Kio
	delaiConnexion = 10 * time.Second
)

// petitCorps : formulaires ouverts à tous. Lu d'un coup, petit et vite
// (SPEC § 439) : avant, un inconnu gardait 1 Mio de mémoire par connexion
// pendant une minute.
func petitCorps(f http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctl := http.NewResponseController(w)
		_ = ctl.SetReadDeadline(time.Now().Add(delaiConnexion)) // sans effet dans les essais
		corps, err := io.ReadAll(http.MaxBytesReader(w, r.Body, corpsConnexion))
		if err != nil {
			http.Error(w, i18n.T(langueRequete(r), "formulaire trop gros ou coupé"), http.StatusRequestEntityTooLarge)
			return
		}
		_ = ctl.SetReadDeadline(time.Time{})
		r.Body = io.NopCloser(bytes.NewReader(corps))
		f(w, r)
	}
}

func (c *Console) postConnexion(w http.ResponseWriter, r *http.Request) {
	t := c.maintenant()
	ip := web.AdresseClient(r).String()
	// Coupé avant d'être réaffiché (SPEC § 439), sans couper un caractère
	// accentué (§ 181).
	nom := couperUTF8(strings.TrimSpace(r.PostFormValue("nom")), 64)
	mdp := r.PostFormValue("mot_de_passe")
	suite := suiteLocale(r.PostFormValue("suite"))
	d := donneesConnexion{Nom: nom, Suite: suite}
	if c.verrous.BloqueAdresse(ip, t) {
		d.Erreur = "trop d'essais depuis cette adresse : réessayer plus tard"
		c.noterEchec(ip, nomJournal(nom), "adresse verrouillée")
		c.pageConnexionAvec(w, r, http.StatusTooManyRequests, d)
		return
	}
	if c.verrous.BloqueCompte(nom, ip, t) {
		d.Erreur = "trop d'essais sur ce compte : réessayer plus tard"
		c.noterEchec(ip, nomJournal(nom), "compte verrouillé")
		c.pageConnexionAvec(w, r, http.StatusTooManyRequests, d)
		return
	}
	// Essai réservé avant le calcul : une rafale de requêtes simultanées
	// ne donne pas plus d'essais que le seuil (voir verrou.go).
	finir, ok := c.verrous.Debuter(nom, ip, c.securite.Load().Echecs, t)
	if !ok {
		d.Erreur = messageSimultanes
		c.noterEchec(ip, nomJournal(nom), "trop d'essais en même temps")
		c.pageConnexionAvec(w, r, http.StatusTooManyRequests, d)
		return
	}
	defer finir()
	u, err := auth.LireUtilisateur(r.Context(), c.db, nom)
	if err != nil && !errors.Is(err, auth.ErrUtilisateurInconnu) {
		c.baseEnPanne(w, r, err)
		return
	}
	empreinte := u.MotDePasse
	if u.ID == 0 {
		empreinte = auth.EmpreinteLeurre // même durée de calcul qu'un vrai compte
	}
	comparer := auth.ComparerInconnu
	if u.ID != 0 && c.verrous.AdresseConnue(nom, ip, t) {
		comparer = auth.ComparerOccupe
	}
	bon, occupe := comparer(empreinte, mdp)
	if occupe {
		d.Erreur = auth.ErrOccupe.Error()
		c.pageConnexionAvec(w, r, http.StatusServiceUnavailable, d)
		return
	}
	if u.ID == 0 || !bon || u.Desactive {
		raison := "mot de passe faux"
		switch {
		case u.ID == 0:
			raison = "compte inconnu"
		case u.Desactive && bon:
			raison = "compte désactivé"
		}
		c.echecConnexion(ip, nom, u.ID != 0, raison, t)
		d.Erreur = messageEchec
		c.pageConnexionAvec(w, r, http.StatusUnauthorized, d)
		return
	}
	etape := auth.EtapeCode
	if u.TOTP == "" {
		etape = auth.EtapeCreer
	}
	// Nouvelle session à chaque connexion : une ancienne session (même
	// partielle) n'est jamais reprise.
	if ck, _ := r.Cookie(auth.NomCookie); ck != nil {
		if s := c.sessions.Lire(ck.Value); s != nil {
			c.sessions.Supprimer(s.Empreinte)
		}
	}
	id := c.sessions.Creer(&auth.Session{UtilisateurID: u.ID, Nom: u.Nom, Generation: u.Generation, Etape: etape, Adresse: ip, Suite: suite,
		Confiance: c.confiancePermise(r)}, t)
	auth.PoserCookie(w, id)
	http.Redirect(w, r, cheminEtape(etape), http.StatusSeeOther)
}

// sessionEtape : session partielle à l'étape attendue, sinon retour au début.
func (c *Console) sessionEtape(w http.ResponseWriter, r *http.Request, etape string) *auth.Session {
	ck, _ := r.Cookie(auth.NomCookie)
	if ck == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return nil
	}
	s := c.sessions.Lire(ck.Value)
	if s == nil || s.Etape != etape || c.maintenant().Sub(s.Creee) > auth.DureeAvantCode {
		if s != nil {
			c.sessions.Supprimer(s.Empreinte)
		}
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return nil
	}
	// Formulaires des étapes : jeton CSRF de la session partielle.
	if r.Method == http.MethodPost && subtle.ConstantTimeCompare([]byte(r.PostFormValue("csrf")), []byte(s.CSRF)) != 1 {
		http.Error(w, i18n.T(langueRequete(r), "jeton de formulaire invalide : recommencer"), http.StatusForbidden)
		return nil
	}
	return s
}

func (c *Console) pageCode(w http.ResponseWriter, r *http.Request) {
	s := c.sessionEtape(w, r, auth.EtapeCode)
	if s == nil {
		return
	}
	c.rendreEtapeCode(w, r, http.StatusOK, s, "")
}

// rendreEtapeCode affiche la page de l'étape 2FA : code TOTP, passkey (si le
// compte en a pour ce domaine : un nouveau défi est préparé) ou code de
// secours.
func (c *Console) rendreEtapeCode(w http.ResponseWriter, r *http.Request, code int, s *auth.Session, erreur string) {
	d := donneesConnexion{Nom: s.Nom, Jeton: s.CSRF, Erreur: erreur}
	if domaine, _, err := auth.DomaineEtOrigine(r.Host); err == nil && auth.PasskeyPossible(domaine) {
		var ids []string
		if liste, err := auth.ListerPasskeys(r.Context(), c.db, s.UtilisateurID); err == nil {
			for _, p := range liste {
				if p.Domaine == domaine {
					ids = append(ids, p.IdentifiantB64())
				}
			}
		}
		if len(ids) > 0 {
			if defi, err := auth.NouveauDefiPasskey(); err == nil {
				t := c.maintenant()
				c.sessions.Modifier(s.Empreinte, func(x *auth.Session) { x.DefiPasskey, x.DefiPasskeyLe = defi, t })
				d.PKDefi, d.PKDomaine, d.PKIds = defi, domaine, strings.Join(ids, ",")
			}
		}
	}
	c.gab(langueRequete(r)).rendreSeuleCode(w, code, "code", "Code 2FA", d)
}

// debutEtapeCode : contrôles communs aux trois façons de passer l'étape 2FA
// (code TOTP, code de secours, passkey) : session partielle, verrous, essai
// réservé, compte relu. ok = false : la réponse est déjà envoyée.
// code = false (passkey) : seul le verrou de l'adresse compte.
func (c *Console) debutEtapeCode(w http.ResponseWriter, r *http.Request, code bool) (s *auth.Session, u auth.Utilisateur, finir func(), ok bool) {
	s = c.sessionEtape(w, r, auth.EtapeCode)
	if s == nil {
		return nil, u, nil, false
	}
	t := c.maintenant()
	ip := web.AdresseClient(r).String()
	if c.verrous.BloqueAdresse(ip, t) || code && c.verrous.BloqueCode(s.Nom, ip, t) {
		c.sessions.Supprimer(s.Empreinte)
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return nil, u, nil, false
	}
	// Essai réservé avant la vérification (rafale de codes, même répartie
	// sur plusieurs sessions partielles : voir verrou.go).
	libre := false
	if code {
		finir, libre = c.verrous.DebuterCode(s.Nom, ip, c.securite.Load().Echecs, t)
	} else {
		finir, libre = c.verrous.DebuterPasskey(ip, c.securite.Load().Echecs, t)
	}
	if !libre {
		c.noterEchec(ip, s.Nom, "trop d'essais en même temps")
		c.rendreEtapeCode(w, r, http.StatusTooManyRequests, s, messageSimultanes)
		return nil, u, nil, false
	}
	u, err := auth.LireUtilisateurID(r.Context(), c.db, s.UtilisateurID)
	if err != nil || u.Desactive || u.TOTP == "" || u.Generation != s.Generation {
		finir()
		c.sessions.Supprimer(s.Empreinte)
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return nil, u, nil, false
	}
	return s, u, finir, true
}

const raisonCleAcces = "passkey refusée"

// echecEtapeCode : essai manqué à l'étape 2FA (compteurs, message à
// l'administrateur, retour au début après 5 essais).
func (c *Console) echecEtapeCode(w http.ResponseWriter, r *http.Request, s *auth.Session, u auth.Utilisateur, raison, message string) {
	t := c.maintenant()
	ip := web.AdresseClient(r).String()
	if raison == raisonCleAcces {
		c.echecAdresse(ip, u.Nom, raison, t)
	} else {
		c.echecCode(ip, u.Nom, raison, t)
	}
	// Le mot de passe était bon : s'il ne s'agit pas d'une faute de
	// frappe, quelqu'un d'autre le connaît.
	c.prevenirSecurite("2fa|"+u.Nom, "⚠️ Mirador : "+raison+" pour « "+u.Nom+" » après un mot de passe juste.\nAdresse : "+ip+
		"\nSi ce n'est pas vous : changer le mot de passe de ce compte.", t)
	essais := 0
	c.sessions.Modifier(s.Empreinte, func(x *auth.Session) { x.EssaisCode++; essais = x.EssaisCode })
	if essais >= auth.EssaisCodeMax {
		c.sessions.Supprimer(s.Empreinte)
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	c.rendreEtapeCode(w, r, http.StatusUnauthorized, s, message)
}

// postCode : code TOTP, ou code de secours (champ « secours ») si le
// téléphone est perdu.
func (c *Console) postCode(w http.ResponseWriter, r *http.Request) {
	s, u, finir, ok := c.debutEtapeCode(w, r, true)
	if !ok {
		return
	}
	defer finir()
	t := c.maintenant()
	ip := web.AdresseClient(r).String()
	if secours := r.PostFormValue("secours"); secours != "" {
		bon, err := auth.UtiliserCodeSecours(r.Context(), c.db, u, secours, ip, t)
		if err != nil {
			c.baseEnPanne(w, r, err)
			return
		}
		if !bon {
			c.echecEtapeCode(w, r, s, u, "code de secours faux", "code de secours faux ou déjà utilisé")
			return
		}
		restants, _ := auth.CodesSecoursRestants(r.Context(), c.db, u.ID)
		c.journal.Warn("console : connexion avec un code de secours", "ip", ip, "utilisateur", u.Nom, "restants", restants)
		c.prevenirSecurite("secours|"+u.Nom, "🛟 Mirador : « "+u.Nom+" » s'est connecté avec un code de secours.\nAdresse : "+ip+
			"\nCodes restants : "+strconv.Itoa(restants)+".\nSi ce n'est pas vous : changer le mot de passe et recréer la 2FA.", t)
		c.reussir(w, r, s, u.Nom, ip, t)
		return
	}
	secret, err := c.dechiffrerTOTP(u.TOTP)
	if err != nil {
		c.journal.Error("console : secret 2FA illisible (clé des secrets changée ?)", "utilisateur", u.Nom)
		http.Error(w, i18n.T(langueRequete(r), "2FA illisible : voir le journal du serveur"), http.StatusInternalServerError)
		return
	}
	pas, bon := auth.VerifierTOTP(secret, r.PostFormValue("code"), t, u.TOTPDernier)
	if bon {
		if bon, err = auth.NoterPasTOTP(r.Context(), c.db, u.ID, pas, t); err != nil {
			c.baseEnPanne(w, r, err)
			return
		}
	}
	if !bon {
		c.echecEtapeCode(w, r, s, u, "code 2FA faux", "code faux ou déjà utilisé")
		return
	}
	c.reussir(w, r, s, u.Nom, ip, t)
}

// postPasskey : la passkey remplace le code 2FA (SPEC § 20). Le défi vient
// de la session partielle et ne sert qu'une fois.
func (c *Console) postPasskey(w http.ResponseWriter, r *http.Request) {
	s, u, finir, ok := c.debutEtapeCode(w, r, false)
	if !ok {
		return
	}
	defer finir()
	t := c.maintenant()
	ip := web.AdresseClient(r).String()
	defi, _ := c.sessions.PrendreDefiPasskey(s.Empreinte, t)
	err := func() error {
		domaine, origine, err := auth.DomaineEtOrigine(r.Host)
		if err != nil || defi == "" {
			return auth.ErrPasskey
		}
		liste, err := auth.ListerPasskeys(r.Context(), c.db, u.ID)
		if err != nil {
			return err
		}
		for i := range liste {
			p := &liste[i]
			if p.IdentifiantB64() != r.PostFormValue("identifiant") {
				continue
			}
			compteur, err := auth.VerifierConnexion(p, r.PostFormValue("client"), r.PostFormValue("authentificateur"),
				r.PostFormValue("signature"), defi, domaine, origine, false)
			if err != nil {
				return err
			}
			return auth.NoterPasskeyUtilisee(r.Context(), c.db, p.ID, compteur, t)
		}
		return auth.ErrPasskey // clé inconnue pour ce compte
	}()
	if err != nil {
		if !errors.Is(err, auth.ErrPasskey) {
			c.baseEnPanne(w, r, err)
			return
		}
		c.journal.Warn("console : passkey refusée", "ip", ip, "utilisateur", u.Nom, "detail", err.Error())
		c.echecEtapeCode(w, r, s, u, raisonCleAcces, "passkey refusée : réessayer, ou utiliser le code 2FA")
		return
	}
	c.reussir(w, r, s, u.Nom, ip, t)
}

// --- Passkey seule (sans mot de passe) -----------------------------------------------

// defisConnexion : défis des connexions par passkey seule. Avant la
// connexion il n'y a pas de session où les garder : ils sont ici, en
// mémoire, bornés, valables 5 min et à usage unique.
//
// Plafond par adresse (audit du 16/11, SPEC § 34) : avant, 2 000 demandes
// venues d'une seule adresse remplissaient la table et bloquaient ce mode de
// connexion pour tout le monde pendant 5 min. Une adresse (ou son /64) ne
// garde plus que defisParAdresse défis : le plus ancien des siens est
// remplacé. Table pleine quand même : voir auth.PlusRepresente.
type defisConnexion struct {
	mu   sync.Mutex
	tout map[string]defiConnexion
}

type defiConnexion struct {
	le      time.Time
	adresse string // adresse (IPv4) ou /64 (IPv6) du demandeur
}

const (
	defisConnexionMax = 2000
	defisParAdresse   = 10
)

func (d *defisConnexion) nouveau(adresse string, t time.Time) (string, error) {
	defi, err := auth.NouveauDefiPasskey()
	if err != nil {
		return "", err
	}
	adresse = auth.CleAdresse(adresse)
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.tout == nil {
		d.tout = map[string]defiConnexion{}
	}
	// Ménage des défis expirés ; au passage, ceux de cette adresse sont
	// comptés et le plus ancien est repéré.
	n, vieux := 0, ""
	for k, x := range d.tout {
		if t.Sub(x.le) > auth.DureeDefiPasskey {
			delete(d.tout, k)
			continue
		}
		if x.adresse == adresse {
			n++
			if vieux == "" || x.le.Before(d.tout[vieux].le) {
				vieux = k
			}
		}
	}
	if n >= defisParAdresse {
		delete(d.tout, vieux)
	}
	// Table pleine : le réseau qui y tient le plus de places en rend une
	// (SPEC § 314) ; avant, tout le monde était refusé.
	if len(d.tout) >= defisConnexionMax {
		delete(d.tout, auth.PlusRepresente(d.tout, func(x defiConnexion) string { return x.adresse }, func(x defiConnexion) time.Time { return x.le }))
	}
	d.tout[defi] = defiConnexion{le: t, adresse: adresse}
	return defi, nil
}

// prendre : vrai si le défi a été émis ici il y a moins de 5 min ; il est
// effacé dans tous les cas (usage unique).
func (d *defisConnexion) prendre(defi string, t time.Time) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	x, ok := d.tout[defi]
	delete(d.tout, defi)
	return ok && t.Sub(x.le) <= auth.DureeDefiPasskey
}

// postDefiPasskey : défi pour une connexion par passkey seule (appelé par
// passkey.js au clic sur le bouton). Réponse JSON : {defi, domaine}.
func (c *Console) postDefiPasskey(w http.ResponseWriter, r *http.Request) {
	t := c.maintenant()
	ip := web.AdresseClient(r).String()
	domaine := c.passkeySeule(r)
	if domaine == "" || c.verrous.BloqueAdresse(ip, t) {
		http.Error(w, i18n.T(langueRequete(r), "connexion par passkey indisponible"), http.StatusForbidden)
		return
	}
	defi, err := c.defis.nouveau(ip, t)
	if err != nil {
		http.Error(w, i18n.T(langueRequete(r), "trop de demandes : réessayer dans un instant"), http.StatusTooManyRequests)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]string{"defi": defi, "domaine": domaine})
}

// postPasskeySeule : connexion sans mot de passe. La passkey dit de quel
// compte il s'agit ; elle doit avoir vérifié l'utilisateur (deux facteurs :
// l'appareil, et son code PIN ou la biométrie).
func (c *Console) postPasskeySeule(w http.ResponseWriter, r *http.Request) {
	t := c.maintenant()
	ip := web.AdresseClient(r).String()
	suite := suiteLocale(r.PostFormValue("suite"))
	refuser := func(code int, nom, raison string) {
		if raison != "" {
			c.echecAdresse(ip, nom, raison, t)
		}
		c.pageConnexionAvec(w, r, code, donneesConnexion{Suite: suite, Erreur: "passkey refusée : réessayer, ou se connecter avec le mot de passe"})
	}
	domaine := c.passkeySeule(r)
	if domaine == "" {
		refuser(http.StatusForbidden, "", "")
		return
	}
	if c.verrous.BloqueAdresse(ip, t) {
		c.noterEchec(ip, "", "adresse verrouillée")
		c.pageConnexionAvec(w, r, http.StatusTooManyRequests, donneesConnexion{Erreur: "trop d'essais depuis cette adresse : réessayer plus tard"})
		return
	}
	_, origine, _ := auth.DomaineEtOrigine(r.Host)
	// Le défi est lu dans la réponse du navigateur ; il doit avoir été émis
	// ici, et ne sert qu'une fois.
	defi := r.PostFormValue("defi")
	if !c.defis.prendre(defi, t) {
		refuser(http.StatusUnauthorized, "", "passkey : défi inconnu ou expiré")
		return
	}
	p, err := auth.PasskeyParIdentifiant(r.Context(), c.db, r.PostFormValue("identifiant"))
	if err != nil {
		if !errors.Is(err, auth.ErrPasskey) {
			c.baseEnPanne(w, r, err)
			return
		}
		refuser(http.StatusUnauthorized, "", "passkey inconnue")
		return
	}
	u, err := auth.LireUtilisateurID(r.Context(), c.db, p.UtilisateurID)
	if err != nil || u.Desactive || u.TOTP == "" {
		refuser(http.StatusUnauthorized, "", "passkey d'un compte désactivé ou sans 2FA")
		return
	}
	// Pas de verrou de compte ici (SPEC § 439) : une signature ne se devine
	// pas, et un inconnu pouvait ainsi fermer la porte à l'administrateur.
	finir, libre := c.verrous.DebuterPasskey(ip, c.securite.Load().Echecs, t)
	if !libre {
		c.pageConnexionAvec(w, r, http.StatusTooManyRequests, donneesConnexion{Erreur: messageSimultanes})
		return
	}
	defer finir()
	compteur, err := auth.VerifierConnexion(p, r.PostFormValue("client"), r.PostFormValue("authentificateur"),
		r.PostFormValue("signature"), defi, domaine, origine, true)
	if err != nil {
		c.journal.Warn("console : passkey refusée", "ip", ip, "utilisateur", u.Nom, "detail", err.Error())
		refuser(http.StatusUnauthorized, u.Nom, "passkey refusée (sans mot de passe)")
		return
	}
	if err := auth.NoterPasskeyUtilisee(r.Context(), c.db, p.ID, compteur, t); err != nil {
		c.baseEnPanne(w, r, err)
		return
	}
	// Nouvelle session : une ancienne session du navigateur n'est jamais reprise.
	if ck, _ := r.Cookie(auth.NomCookie); ck != nil {
		if s := c.sessions.Lire(ck.Value); s != nil {
			c.sessions.Supprimer(s.Empreinte)
		}
	}
	id := c.sessions.Creer(&auth.Session{UtilisateurID: u.ID, Nom: u.Nom, Generation: u.Generation, Etape: auth.EtapeCode, Adresse: ip, Suite: suite,
		Confiance: c.confiancePermise(r)}, t)
	s := c.sessions.Lire(id)
	if s == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	c.journal.Info("console : connexion par passkey seule", "ip", ip, "utilisateur", u.Nom, "passkey", p.Nom)
	c.reussir(w, r, s, u.Nom, ip, t)
}

// reussir : connexion complète, nouvel identifiant de session.
func (c *Console) reussir(w http.ResponseWriter, r *http.Request, s *auth.Session, nom, ip string, t time.Time) {
	// « Nouvelle adresse » : d'après la base (survit aux redémarrages) ; si
	// la base ne répond pas, d'après la mémoire (comme avant).
	nouvelle := !c.verrous.AdresseConnue(nom, ip, t)
	if vue, err := auth.AdresseDejaVue(r.Context(), c.db, s.UtilisateurID, ip, t); err == nil {
		nouvelle = !vue
	}
	if err := auth.NoterAdresse(r.Context(), c.db, s.UtilisateurID, ip, t); err != nil {
		c.journal.Warn("adresse de connexion non enregistrée", "erreur", err)
	}
	if err := auth.NoterConnexion(r.Context(), c.db, s.UtilisateurID, t); err != nil {
		c.journal.Warn("dernière connexion non enregistrée", "erreur", err)
	}
	c.verrous.Reussite(nom, ip, t)
	c.oublierComptes()
	u, err := auth.LireUtilisateurID(r.Context(), c.db, s.UtilisateurID)
	if err != nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	id := c.sessions.Renouveler(s.Empreinte, t, func(x *auth.Session) {
		x.Etape, x.Creee, x.SecretPropose, x.EssaisCode, x.Generation = auth.EtapeComplet, t, "", 0, u.Generation
		x.DefiPasskey, x.NomPasskey = "", ""
		x.Suite = "" // la page demandée ne sert qu'une fois
		// Le second facteur vient d'être donné : le mode administration
		// s'ouvre (comme après un code juste sur une action sensible).
		// Jamais pour une connexion unique sans 2FA (ParOIDC) : aucun
		// second facteur n'a été donné (revue du 10/12, SPEC § 181), ni pour
		// un compte lecture : il n'a rien à administrer (SPEC § 571).
		if d := c.dureeModeAdmin(); d > 0 && !x.ParOIDC && u.Role == auth.RoleAdmin {
			x.AdminJusqua = t.Add(d)
		}
	})
	if id == "" {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	c.journal.Info("console : connexion", "ip", ip, "utilisateur", nom)
	if nouvelle {
		c.prevenirSecurite("adresse|"+nom+"|"+auth.CleAdresse(ip), "🔑 Mirador : connexion de « "+nom+" » depuis une nouvelle adresse : "+ip+
			"\nSi ce n'est pas vous : fermer la session (page Sécurité) et changer le mot de passe.", t)
	}
	// « Rester connecté sur cet appareil » (SPEC § 78) : cookie daté et
	// empreinte gardée sur disque ; sinon cookie de session ordinaire.
	// Génération relue (u) : à la création de la 2FA, DefinirTOTP vient de
	// l'augmenter ; celle de s est l'ancienne, et l'appareil était ensuite
	// refusé (revue du 10/12, SPEC § 181).
	if !s.Confiance || c.securite.Load().SansConfiance || !c.noterConfiance(w, r, id, s.UtilisateurID, u.Generation, ip, t) {
		c.sessions.Modifier(auth.EmpreinteDe(id), func(x *auth.Session) { x.Confiance = false })
		auth.PoserCookie(w, id)
	}
	// Formulaire envoyé après la fin de la session : la page le dit, et le
	// script remet la saisie (SPEC § 571).
	if repriseDemandee(r) {
		poserCookieReprise(w, "", -1)
		texte := i18n.T(langueCompte(u, r), "La session avait expiré : rien n'a été enregistré.")
		c.sessions.Modifier(auth.EmpreinteDe(id), func(x *auth.Session) { x.Alerte = texte })
	}
	// Page demandée avant la connexion (lien d'une notification), sinon l'accueil.
	// Revérifiée ici, juste avant de s'en servir : toujours un chemin de ce
	// site (jamais une adresse complète), même si la session avait été
	// remplie autrement.
	vers := suiteLocale(s.Suite)
	if vers == "" {
		vers = c.apresConnexion(r.Context(), u) // « / », ou l'assistant (SPEC § 167)
	}
	http.Redirect(w, r, vers, http.StatusSeeOther) // #nosec G710 -- chemin local vérifié par suiteLocale (pas d'hôte, pas de « // »), testé dans TestSuiteApresConnexion
}

// pageCreer2FA : le compte n'a pas encore de 2FA (premier passage). Le
// secret proposé reste en mémoire dans la session jusqu'à ce qu'un code
// juste le confirme.
func (c *Console) pageCreer2FA(w http.ResponseWriter, r *http.Request) {
	s := c.sessionEtape(w, r, auth.EtapeCreer)
	if s == nil {
		return
	}
	secret := s.SecretPropose
	if secret == "" {
		var err error
		if secret, err = auth.NouveauSecretTOTP(); err != nil {
			http.Error(w, i18n.T(langueRequete(r), "aléa indisponible"), http.StatusInternalServerError)
			return
		}
		c.sessions.Modifier(s.Empreinte, func(x *auth.Session) { x.SecretPropose = secret })
	}
	c.rendreCreer2FA(w, r, http.StatusOK, s, secret, "")
}

func (c *Console) rendreCreer2FA(w http.ResponseWriter, r *http.Request, code int, s *auth.Session, secret, erreur string) {
	qr, _ := auth.ImageQR(auth.URITOTP(s.Nom, secret))
	c.gab(langueRequete(r)).rendreSeuleCode(w, code, "creer2fa", "Créer la 2FA", donneesConnexion{Nom: s.Nom, Jeton: s.CSRF, QR: qr,
		Secret: grouper(secret), Erreur: erreur})
}

// grouper : secret lisible par groupes de 4 (saisie à la main).
func grouper(s string) string {
	var b strings.Builder
	for i, r := range s {
		if i > 0 && i%4 == 0 {
			b.WriteByte(' ')
		}
		b.WriteRune(r)
	}
	return b.String()
}

func (c *Console) postCreer2FA(w http.ResponseWriter, r *http.Request) {
	s := c.sessionEtape(w, r, auth.EtapeCreer)
	if s == nil {
		return
	}
	t := c.maintenant()
	ip := web.AdresseClient(r).String()
	if s.SecretPropose == "" {
		http.Redirect(w, r, "/login/2fa-setup", http.StatusSeeOther)
		return
	}
	// Le compte est relu : désactivé, mot de passe changé (génération) ou
	// 2FA déjà créée ailleurs entre-temps → la session ne vaut plus rien
	// (revue du 11/11 : « utilisateur-secours » lancé par une commande).
	if u, err := auth.LireUtilisateurID(r.Context(), c.db, s.UtilisateurID); err != nil || u.Desactive || u.Generation != s.Generation || u.TOTP != "" ||
		c.verrous.BloqueAdresse(ip, t) {
		c.sessions.Supprimer(s.Empreinte)
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	pas, ok := auth.VerifierTOTP(s.SecretPropose, r.PostFormValue("code"), t, 0)
	if !ok {
		c.echecCode(ip, s.Nom, "code faux à la création de la 2FA", t)
		essais := 0
		c.sessions.Modifier(s.Empreinte, func(x *auth.Session) { x.EssaisCode++; essais = x.EssaisCode })
		if essais >= auth.EssaisCodeMax {
			c.sessions.Supprimer(s.Empreinte)
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		c.rendreCreer2FA(w, r, http.StatusUnauthorized, s, s.SecretPropose, "code faux : vérifier l'heure du téléphone")
		return
	}
	chiffre, err := secrets.Chiffrer(c.opt.Cle, usageTOTP, s.SecretPropose)
	if err != nil {
		http.Error(w, i18n.T(langueRequete(r), "chiffrement impossible"), http.StatusInternalServerError)
		return
	}
	if err := auth.DefinirTOTP(r.Context(), c.db, s.Nom, chiffre, pas, "web:"+s.Nom, ip, t); err != nil {
		http.Error(w, i18n.T(langueRequete(r), "enregistrement impossible"), http.StatusServiceUnavailable)
		return
	}
	c.fermerSessionsCompte(r.Context(), s.UtilisateurID, s.Empreinte)
	c.reussir(w, r, s, s.Nom, ip, t)
}

func (c *Console) postDeconnexion(w http.ResponseWriter, r *http.Request) {
	if ck, _ := r.Cookie(auth.NomCookie); ck != nil {
		if s := c.sessions.Lire(ck.Value); s != nil {
			if subtle.ConstantTimeCompare([]byte(r.PostFormValue("csrf")), []byte(s.CSRF)) != 1 {
				http.Error(w, i18n.T(langueRequete(r), "jeton de formulaire invalide"), http.StatusForbidden)
				return
			}
			// Déconnexion volontaire : l'appareil n'est plus de confiance.
			// Le disque d'abord, voir restaurerConfiance.
			_ = auth.OublierConfiance(r.Context(), c.db, s.Empreinte)
			c.sessions.Supprimer(s.Empreinte)
		} else if subtle.ConstantTimeCompare([]byte(r.PostFormValue("csrf")), []byte(auth.CSRFDe(ck.Value))) == 1 {
			// Session plus en mémoire (inactivité, redémarrage) : l'appareil
			// de confiance est quand même oublié (relecture du 21/11 : un
			// cookie copié restait valable 30 jours après la déconnexion).
			_ = auth.OublierConfiance(r.Context(), c.db, auth.EmpreinteDe(ck.Value))
		}
	}
	auth.EffacerCookie(w)
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

// --- Premier administrateur -------------------------------------------------------

func (c *Console) pagePremier(w http.ResponseWriter, r *http.Request) {
	if !c.premierAFaire() {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	c.gab(langueRequete(r)).rendreSeule(w, "premier", "Premier administrateur", donneesConnexion{Premier: true})
}

func (c *Console) postPremier(w http.ResponseWriter, r *http.Request) {
	t := c.maintenant()
	ip := web.AdresseClient(r).String()
	nom := couperUTF8(strings.TrimSpace(r.PostFormValue("nom")), 64)
	d := donneesConnexion{Nom: nom, Premier: true}
	if c.verrous.BloqueAdresse(ip, t) {
		d.Erreur = "trop d'essais depuis cette adresse : réessayer plus tard"
		c.gab(langueRequete(r)).rendreSeuleCode(w, http.StatusTooManyRequests, "premier", "Premier administrateur", d)
		return
	}
	c.muPremier.Lock()
	defer c.muPremier.Unlock()
	if c.jetonPremier == "" {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	if subtle.ConstantTimeCompare([]byte(strings.TrimSpace(r.PostFormValue("jeton"))), []byte(c.jetonPremier)) != 1 {
		c.echecConnexion(ip, "", false, "jeton du premier admin faux", t)
		d.Erreur = "jeton faux (il est dans le journal du serveur)"
		c.gab(langueRequete(r)).rendreSeuleCode(w, http.StatusUnauthorized, "premier", "Premier administrateur", d)
		return
	}
	mdp := r.PostFormValue("mot_de_passe")
	if mdp != r.PostFormValue("mot_de_passe2") {
		d.Erreur = "les deux mots de passe sont différents"
		c.gab(langueRequete(r)).rendreSeuleCode(w, http.StatusBadRequest, "premier", "Premier administrateur", d)
		return
	}
	if err := auth.CreerUtilisateur(r.Context(), c.db, nom, auth.RoleAdmin, mdp, "premier-admin", ip, t); err != nil {
		d.Erreur = err.Error()
		c.gab(langueRequete(r)).rendreSeuleCode(w, http.StatusBadRequest, "premier", "Premier administrateur", d)
		return
	}
	c.jetonPremier = "" // usage unique
	c.journal.Info("console : premier administrateur créé", "ip", ip, "utilisateur", nom)
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}
