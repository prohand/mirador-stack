// SPDX-License-Identifier: GPL-3.0-or-later

package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"sync"
	"time"
)

// Sessions gardées en mémoire, côté serveur (SPEC § 18.2) :
//   - le navigateur n'a qu'un identifiant aléatoire de 256 bits ; le serveur
//     ne garde que son empreinte SHA-256 (un vidage mémoire ne donne pas de
//     cookie utilisable) ;
//   - rien n'est écrit sur le disque à chaque requête ;
//   - un redémarrage du serveur ferme toutes les sessions (il faut se
//     reconnecter avec la 2FA : acceptable, et même plus sûr) ;
//   - nouvel identifiant à chaque changement de droits (mot de passe accepté,
//     2FA acceptée) : une session « volée » avant la connexion ne sert à rien.

// Étapes de la connexion.
const (
	EtapeCode    = "code"     // mot de passe accepté, code 2FA attendu
	EtapeCreer   = "creer"    // mot de passe accepté, 2FA à créer
	EtapeComplet = "complete" // connecté
)

// NomCookie : préfixe __Host- = cookie Secure, sans domaine, chemin / ;
// un sous-domaine ne peut pas le poser ni l'écraser.
const NomCookie = "__Host-mirador"

// Bornes.
const (
	sessionsMax   = 1000
	partiellesMax = 3 // sessions « avant le code » par compte
	// SessionsParCompteMax : sessions complètes par compte (SPEC § 181,
	// revue du 10/12). Au-delà, la moins récemment vue DE CE COMPTE est
	// fermée : un compte qui se reconnecte sans fin ne peut ni remplir le
	// magasin ni évincer les sessions des autres comptes.
	SessionsParCompteMax = 20
	DureeAvantCode       = 5 * time.Minute // entre le mot de passe et le code
	EssaisCodeMax        = 5               // codes faux avant de tout reprendre
	tailleIdentifant     = 32
)

// Session : état d'une connexion.
type Session struct {
	Empreinte     string // empreinte SHA-256 de l\'identifiant du cookie
	UtilisateurID int64
	Nom           string
	Generation    int64
	Etape         string
	// ParOIDC : ouverte par la connexion unique, sans la 2FA de mirador
	// (compte lecture lié, SPEC § 177).
	ParOIDC bool
	// ViaOIDC : commencée par la connexion unique, 2FA donnée ensuite ou non.
	// Fermée quand la connexion unique est coupée ou change de fournisseur
	// (SPEC § 625).
	ViaOIDC         bool
	CSRF            string
	SecretPropose   string    // 2FA en cours de création (jamais en base avant confirmation)
	SecretProposeLe time.Time // remplacement de la 2FA : heure de la demande
	EssaisCode      int
	// EssaisSensibles : codes 2FA ou mots de passe faux pendant une session
	// complète (actions sensibles, changement de mot de passe) ; 5 = fermée.
	EssaisSensibles int
	Creee, Vue      time.Time
	// Confiance : « Rester connecté sur cet appareil » demandé à la
	// connexion (SPEC § 78) ; la session est aussi gardée sur disque.
	// VueDisque : dernier usage noté sur disque (toutes les 10 min au plus).
	Confiance     bool
	VueDisque     time.Time
	Adresse       string
	Flash, Alerte string // message affiché une fois (succès / erreur)
	// Saisie : texte des grands champs d'un formulaire refusé, réaffiché une
	// fois (retour du 22/11 : une liste refusée était perdue).
	Saisie map[string]string
	// Passkeys (SPEC § 20) : défi en cours (à usage unique, 5 min) et nom
	// choisi pour la clé en cours de création.
	DefiPasskey   string
	DefiPasskeyLe time.Time
	NomPasskey    string
	// LiaisonOIDCLe : « Lier mon compte » à la connexion unique permis
	// après un code 2FA juste (SPEC § 181, revue du 10/12) ; quelques
	// minutes, une seule fois. Zéro = rien en cours.
	LiaisonOIDCLe time.Time
	// Codes de secours tout juste créés : affichés une seule fois.
	CodesSecours []string
	// EssaiPushLe : dernière notification d'essai demandée (une toutes les
	// 10 s au plus par session).
	EssaiPushLe time.Time
	// Suite : page demandée avant la connexion (lien d'une notification,
	// favori) ; on y retourne une fois connecté. Toujours un chemin de ce
	// site, vérifié à l'écriture (SPEC § 34.5).
	Suite string
	// AdminJusqua : mode administration (demande du 14/11) : après un code
	// 2FA juste, les actions sensibles passent sans nouveau code jusqu'à
	// cette heure (sauf la sécurité des comptes, qui redemande toujours).
	AdminJusqua time.Time
}

// PrendreDefiPasskey rend le défi en cours s'il est encore valable, et
// l'efface dans tous les cas : un défi ne sert qu'une fois.
func (m *Magasin) PrendreDefiPasskey(empreinte string, t time.Time) (defi, nom string) {
	m.Modifier(empreinte, func(s *Session) {
		if s.DefiPasskey != "" && t.Sub(s.DefiPasskeyLe) <= DureeDefiPasskey {
			defi, nom = s.DefiPasskey, s.NomPasskey
		}
		s.DefiPasskey, s.NomPasskey = "", ""
	})
	return defi, nom
}

// Ref : début de l'empreinte, pour désigner une session dans la page
// « Sécurité » (jamais l'identifiant du cookie).
func (s Session) Ref() string { return s.Empreinte[:16] }

type Magasin struct {
	mu   sync.Mutex
	tout map[string]*Session
}

func NouveauMagasin() *Magasin { return &Magasin{tout: map[string]*Session{}} }

func Aleatoire(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err) // le système n'a plus d'aléa : rien de sûr n'est possible
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func empreinteID(id string) string {
	e := sha256.Sum256([]byte(id))
	return hex.EncodeToString(e[:])
}

// csrfDe : jeton de formulaire tiré de l'identifiant secret de la session
// (cookie HttpOnly) : le même tant que l'identifiant ne change pas. Avant
// (retour du 21/11) : tiré au sort ; une session d'appareil de confiance
// reprise depuis le disque (PWA mise en arrière-plan le temps de lire le
// code 2FA) recevait un nouveau jeton, et le formulaire déjà affiché était
// refusé. Le hachage ne révèle pas l'identifiant ; un autre site ne peut
// pas le calculer sans le cookie.
// CSRFDe : jeton de formulaire d'un identifiant de session (pour vérifier
// une déconnexion dont la session n'est plus en mémoire).
func CSRFDe(id string) string { return csrfDe(id) }

func csrfDe(id string) string {
	e := sha256.Sum256([]byte("mirador-csrf\x00" + id))
	return hex.EncodeToString(e[:24])
}

// creer ajoute une session et renvoie l'identifiant à mettre dans le cookie.
func (m *Magasin) Creer(s *Session, t time.Time) string {
	id := Aleatoire(tailleIdentifant)
	s.Empreinte = empreinteID(id)
	s.CSRF = csrfDe(id)
	s.Creee, s.Vue = t, t
	m.mu.Lock()
	defer m.mu.Unlock()
	if s.Etape != EtapeComplet {
		m.limiterPartielles(s.UtilisateurID)
	} else {
		m.limiterCompletes(s.UtilisateurID, "")
	}
	if len(m.tout) >= sessionsMax {
		m.evincer()
	}
	m.tout[s.Empreinte] = s
	return id
}

// limiterCompletes : au plus SessionsParCompteMax - 1 sessions complètes du
// compte en plus de celle qui arrive (garder : son empreinte, ou « » si elle
// n'est pas encore dans le magasin). Appelé sous verrou. La moins récemment
// vue est fermée (SPEC § 181, revue du 10/12).
func (m *Magasin) limiterCompletes(utilisateur int64, garder string) {
	for {
		var vieille *Session
		n := 0
		for k, s := range m.tout {
			if s.UtilisateurID != utilisateur || s.Etape != EtapeComplet || k == garder {
				continue
			}
			n++
			if vieille == nil || s.Vue.Before(vieille.Vue) {
				vieille = s
			}
		}
		if n < SessionsParCompteMax {
			return
		}
		delete(m.tout, vieille.Empreinte)
	}
}

// limiterPartielles : au plus partiellesMax sessions « avant le code » par
// compte (appelé sous verrou, avant d'en ajouter une). La plus ancienne est
// fermée : quelqu'un qui connaît le mot de passe ne peut pas en ouvrir des
// centaines pour essayer des codes sur chacune.
func (m *Magasin) limiterPartielles(utilisateur int64) {
	for {
		var vieille *Session
		n := 0
		for _, s := range m.tout {
			if s.UtilisateurID != utilisateur || s.Etape == EtapeComplet {
				continue
			}
			n++
			if vieille == nil || s.Creee.Before(vieille.Creee) {
				vieille = s
			}
		}
		if n < partiellesMax {
			return
		}
		delete(m.tout, vieille.Empreinte)
	}
}

// evincer fait une place quand le magasin est plein (appelé sous verrou).
// Revue du 10/12 (SPEC § 181) : avant, la session la moins récemment vue
// partait, de n'importe quel compte ; un compte qui ouvrait des centaines de
// sessions faisait sortir l'administrateur. Ordre suivi maintenant :
//  1. une session pas encore complète (mot de passe donné, code attendu),
//     la moins récemment vue ;
//  2. sinon une session du compte qui en a le plus, la moins récemment vue
//     de ce compte.
func (m *Magasin) evincer() {
	var partielle *Session
	compte := map[int64]int{}
	for _, s := range m.tout {
		if s.Etape != EtapeComplet {
			if partielle == nil || s.Vue.Before(partielle.Vue) {
				partielle = s
			}
			continue
		}
		compte[s.UtilisateurID]++
	}
	if partielle != nil {
		delete(m.tout, partielle.Empreinte)
		return
	}
	// Compte le plus représenté (à égalité : le plus petit numéro, pour un
	// choix stable).
	var cible int64
	plus := 0
	for id, n := range compte {
		if n > plus || (n == plus && id < cible) {
			cible, plus = id, n
		}
	}
	var vieille *Session
	for _, s := range m.tout {
		if s.UtilisateurID == cible && (vieille == nil || s.Vue.Before(vieille.Vue)) {
			vieille = s
		}
	}
	if vieille != nil {
		delete(m.tout, vieille.Empreinte)
	}
}

// lire renvoie une COPIE de la session (nil si inconnue).
func (m *Magasin) Lire(id string) *Session {
	if id == "" || len(id) > 64 {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.tout[empreinteID(id)]
	if s == nil {
		return nil
	}
	c := *s
	return &c
}

// LireEmpreinte renvoie une COPIE de la session désignée par son empreinte
// (nil si elle n'est plus en mémoire : fermée, expirée, renouvelée).
func (m *Magasin) LireEmpreinte(empreinte string) *Session {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.tout[empreinte]
	if s == nil {
		return nil
	}
	c := *s
	return &c
}

// modifier applique f à la session (sous verrou).
func (m *Magasin) Modifier(empreinte string, f func(*Session)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s := m.tout[empreinte]; s != nil {
		f(s)
	}
}

// renouveler remplace l'identifiant (changement de droits) ; renvoie le
// nouvel identifiant.
func (m *Magasin) Renouveler(empreinte string, t time.Time, f func(*Session)) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.tout[empreinte]
	if s == nil {
		return ""
	}
	delete(m.tout, empreinte)
	id := Aleatoire(tailleIdentifant)
	s.Empreinte = empreinteID(id)
	s.CSRF = csrfDe(id) // nouvel identifiant (changement de droits) : nouveau jeton
	s.Vue = t
	f(s)
	// Session devenue complète (connexion réussie) : plafond par compte.
	if s.Etape == EtapeComplet {
		m.limiterCompletes(s.UtilisateurID, "")
	}
	m.tout[s.Empreinte] = s
	return id
}

// FermerSi ferme les sessions choisies par f, sauf celle dont l'empreinte est
// garder. Rend le nombre de sessions complètes fermées.
func (m *Magasin) FermerSi(garder string, f func(*Session) bool) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for k, s := range m.tout {
		if k == garder || !f(s) {
			continue
		}
		delete(m.tout, k)
		if s.Etape == EtapeComplet {
			n++
		}
	}
	return n
}

func (m *Magasin) Supprimer(empreinte string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.tout, empreinte)
}

// fermerUtilisateur ferme toutes les sessions d'un compte (sauf garder).
func (m *Magasin) FermerUtilisateur(id int64, garder string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k, s := range m.tout {
		if s.UtilisateurID == id && k != garder {
			delete(m.tout, k)
		}
	}
}

// Nettoyer retire les sessions pour lesquelles expiree répond vrai. La
// règle vient de l'appelant : une session d'appareil de confiance a ses
// propres durées (revue du 28/11 : retirée avec les durées ordinaires, elle
// revenait du disque toutes les 5 s avec ses compteurs à zéro).
func (m *Magasin) Nettoyer(expiree func(*Session) bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k, s := range m.tout {
		if expiree(s) {
			delete(m.tout, k)
		}
	}
}

// Liste des sessions ouvertes (page « Sécurité »).
func (m *Magasin) Lister() []Session {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Session, 0, len(m.tout))
	for _, s := range m.tout {
		if s.Etape == EtapeComplet {
			out = append(out, *s)
		}
	}
	return out
}

func Expiree(s *Session, t time.Time, inactivite, max time.Duration) bool {
	if s.Etape != EtapeComplet {
		return t.Sub(s.Creee) > DureeAvantCode
	}
	return t.Sub(s.Vue) > inactivite || t.Sub(s.Creee) > max
}

// PoserCookie : HttpOnly, Secure, SameSite=Strict (brief). Pas de date
// d'expiration : le cookie disparaît à la fermeture du navigateur, et le
// serveur applique de toute façon ses propres durées.
func PoserCookie(w http.ResponseWriter, id string) {
	http.SetCookie(w, &http.Cookie{Name: NomCookie, Value: id, Path: "/", HttpOnly: true, Secure: true,
		SameSite: http.SameSiteStrictMode})
}

func EffacerCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: NomCookie, Value: "", Path: "/", HttpOnly: true, Secure: true,
		SameSite: http.SameSiteStrictMode, MaxAge: -1})
}
