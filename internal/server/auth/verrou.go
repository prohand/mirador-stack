// SPDX-License-Identifier: GPL-3.0-or-later

package auth

import (
	"context"
	"database/sql"
	"hash/maphash"
	"net/netip"
	"strconv"
	"sync"
	"time"
)

// Limitation des tentatives de connexion (brief ; revue de sécurité du
// 11/11, SPEC § 18.22) :
//   - par adresse : après Echecs échecs en 15 min, plus aucun essai pendant
//     la durée de verrouillage. Une adresse IPv6 compte pour son /64 (un
//     attaquant qui dispose d'un /64 ne peut pas changer d'adresse à chaque
//     essai) ;
//   - par compte : même règle avec un seuil 3 fois plus haut (essais venus
//     de beaucoup d'adresses). Pour qu'un inconnu ne puisse pas bloquer
//     l'administrateur, le verrou d'un compte ne s'applique pas aux adresses
//     depuis lesquelles ce compte s'est déjà connecté (30 jours) ;
//   - les tables sont bornées (10 000 entrées) ; quand l'une est pleine, on
//     oublie d'abord les compteurs périmés, puis les plus anciens compteurs
//     NON verrouillés : un verrou actif n'est jamais effacé par une
//     avalanche de noms ou d'adresses ;
//   - les comptes QUI EXISTENT ont leur propre table (audit du 16/11,
//     SPEC § 34) : avant, 10 000 échecs sur des noms inventés chassaient le
//     compteur d'un vrai compte pas encore verrouillé (14 échecs oubliés,
//     mesuré). Les noms inconnus sont comptés à part, avec les mêmes seuils
//     et les mêmes messages : la réponse ne dit toujours pas si un nom existe ;
//   - verrou progressif : chaque nouveau verrou de la même adresse ou du
//     même compte dure deux fois plus longtemps que le précédent (15 min,
//     30 min, 1 h… 24 h au plus). La série repart de zéro après 24 h sans
//     verrou, ou après une connexion réussie pour le compte ;
//   - essais en cours : un essai est « réservé » avant la vérification du
//     mot de passe ou du code (debuter). Sans cela, des requêtes envoyées
//     toutes en même temps passaient le contrôle avant que le premier échec
//     soit compté (40 mots de passe essayés au lieu de 5, mesuré le 11/11).
//   - les codes 2FA faux ont leur propre compteur (SPEC § 439) : avant, des
//     mots de passe faux envoyés de trois adresses fermaient aussi l'étape
//     du code et la passkey, qu'un inconnu ne peut pourtant pas deviner.
//
// Rien n'est écrit sur disque : chaque échec est écrit dans le journal du
// serveur, qu'un outil comme CrowdSec ou fail2ban peut lire pour bannir l'adresse. La commande
// « utilisateur-secours » lève tous les verrous (Tour).

const (
	fenetreEchecs  = 15 * time.Minute
	verrouMax      = 24 * time.Hour // plafond du verrou progressif
	oubliSerie     = 24 * time.Hour // sans verrou pendant ce temps : la série repart de zéro
	entreesMax     = 10000
	confianceMax   = 5000
	casesDebord    = 4096
	dureeConfiance = 30 * 24 * time.Hour
)

type compteur struct {
	echecs    int
	premier   time.Time
	bloqueAvt time.Time
	serie     int // verrous de suite (verrou progressif)
}

type table map[string]*compteur

type Verrous struct {
	mu       sync.Mutex
	adresses table
	codes    table // codes 2FA faux, par compte (il faut déjà le mot de passe)
	comptes  table // comptes qui existent (quelques-uns : jamais pleine en pratique)
	// inconnus : noms qui ne sont pas des comptes (fautes de frappe, noms
	// inventés par un attaquant). Table à part : la remplir ne chasse aucun
	// compteur d'un vrai compte.
	inconnus table
	// debord : noms inconnus quand la table est pleine, regroupés par
	// hachage dans casesDebord compteurs jamais chassés (SPEC § 314) : une
	// avalanche de noms ne permet pas de voir lesquels existent.
	debord    table
	graine    maphash.Seed
	confiance map[string]time.Time // « compte|adresse » → dernière connexion réussie
	enCours   map[string]int       // essais en cours de vérification (« a|adresse », « c|compte »)
}

func NouveauxVerrous() *Verrous {
	return &Verrous{adresses: table{}, codes: table{}, comptes: table{}, inconnus: table{}, debord: table{}, graine: maphash.MakeSeed(), confiance: map[string]time.Time{}, enCours: map[string]int{}}
}

// debuter réserve un essai (mot de passe ou code) pour cette adresse et ce
// compte, AVANT la vérification. Refusé (faux) si les échecs récents plus
// les essais déjà en cours atteignent le seuil : une rafale de requêtes
// simultanées ne permet donc pas plus d'essais que des requêtes à la suite.
// Si l'essai est accepté, appeler finir quand la vérification est terminée
// (et comptée). La table des essais en cours ne contient que les requêtes
// en cours de traitement : elle se vide toute seule.
func (v *Verrous) Debuter(nom, ip string, seuil int, t time.Time) (finir func(), ok bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	echecs := v.comptes.recents(nom, t) + v.inconnus.recents(nom, t) + v.debord.recents(v.caseDebord(nom), t)
	return v.debuter("c|"+nom, nom, ip, seuil, echecs, v.compteBloque(nom, t), t)
}

// DebuterCode : idem, à l'étape du code 2FA (compteur des codes faux).
func (v *Verrous) DebuterCode(nom, ip string, seuil int, t time.Time) (finir func(), ok bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.debuter("k|"+nom, nom, ip, seuil, v.codes.recents(nom, t), v.codes.bloque(nom, t), t)
}

// DebuterPasskey : une signature ne se devine pas, seule l'adresse compte.
func (v *Verrous) DebuterPasskey(ip string, seuil int, t time.Time) (finir func(), ok bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.debuter("", "", ip, seuil, 0, false, t)
}

// debuter : kc est la clé du compte dans les essais en cours ("" : aucune) ;
// bloque : ce compte est verrouillé. Les verrous sont regardés ici aussi, et
// pas seulement avant l'appel : le verrou remet le compteur d'échecs à zéro,
// et une requête arrivée juste entre les deux obtenait un essai de plus
// (SPEC § 582).
func (v *Verrous) debuter(kc, nom, ip string, seuil, echecs int, bloque bool, t time.Time) (finir func(), ok bool) {
	adr := CleAdresse(ip)
	ka := "a|" + adr
	if v.adresses.bloque(adr, t) || v.adresses.recents(adr, t)+v.enCours[ka] >= seuil {
		return nil, false
	}
	// Compte : seuil 3 fois plus haut, et jamais pour une adresse de
	// confiance (mêmes règles que bloqueCompte et echecCompte).
	le, connue := v.confiance[nom+"|"+adr]
	if kc != "" && !(connue && t.Sub(le) < dureeConfiance) && (bloque || echecs+v.enCours[kc] >= 3*seuil) {
		return nil, false
	}
	cles := []string{ka}
	if kc != "" {
		cles = append(cles, kc)
	}
	for _, k := range cles {
		v.enCours[k]++
	}
	return func() {
		v.mu.Lock()
		defer v.mu.Unlock()
		for _, k := range cles {
			if v.enCours[k]--; v.enCours[k] <= 0 {
				delete(v.enCours, k)
			}
		}
	}, true
}

// CleAdresse : l'adresse (IPv4) ou son /64 (IPv6).
func CleAdresse(ip string) string {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return ip
	}
	a = a.Unmap()
	if a.Is6() {
		if p, err := a.Prefix(64); err == nil {
			return p.String()
		}
	}
	return a.String()
}

// bloqueAdresse : l'adresse (ou son /64) est-elle verrouillée ?
func (v *Verrous) BloqueAdresse(ip string, t time.Time) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.adresses.bloque(CleAdresse(ip), t)
}

// bloqueCompte : le compte est-il verrouillé pour cette adresse ? (jamais
// pour une adresse depuis laquelle il s'est déjà connecté)
func (v *Verrous) BloqueCompte(nom, ip string, t time.Time) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	if le, ok := v.confiance[nom+"|"+CleAdresse(ip)]; ok && t.Sub(le) < dureeConfiance {
		return false
	}
	return v.compteBloque(nom, t)
}

// compteBloque : verrou de ce nom, compte réel ou inconnu (appelé sous mu).
func (v *Verrous) compteBloque(nom string, t time.Time) bool {
	return v.comptes.bloque(nom, t) || v.inconnus.bloque(nom, t) || v.debord.bloque(v.caseDebord(nom), t)
}

// BloqueCode : trop de codes 2FA faux pour ce compte ? (mêmes exceptions)
func (v *Verrous) BloqueCode(nom, ip string, t time.Time) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	if le, ok := v.confiance[nom+"|"+CleAdresse(ip)]; ok && t.Sub(le) < dureeConfiance {
		return false
	}
	return v.codes.bloque(nom, t)
}

// EchecCode : un code 2FA faux.
func (v *Verrous) EchecCode(nom string, seuil int, duree time.Duration, t time.Time) time.Duration {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.codes.echec(nom, seuil, duree, t)
}

// echecAdresse, echecCompte : un échec. Si la clé vient d'être verrouillée,
// renvoie la durée du verrou (0 sinon).
func (v *Verrous) EchecAdresse(ip string, seuil int, duree time.Duration, t time.Time) time.Duration {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.adresses.echec(CleAdresse(ip), seuil, duree, t)
}

// existe : le nom est celui d'un compte de la base. Un nom inconnu est
// compté dans une table à part (voir en tête de fichier).
func (v *Verrous) EchecCompte(nom string, existe bool, seuil int, duree time.Duration, t time.Time) time.Duration {
	v.mu.Lock()
	defer v.mu.Unlock()
	if !existe {
		if v.inconnus[nom] == nil && len(v.inconnus) >= entreesMax {
			v.inconnus.oublierPerimes(t)
			if len(v.inconnus) >= entreesMax {
				return v.debord.echec(v.caseDebord(nom), seuil, duree, t)
			}
		}
		return v.inconnus.echec(nom, seuil, duree, t)
	}
	return v.comptes.echec(nom, seuil, duree, t)
}

// caseDebord : compteur partagé d'un nom inconnu, table pleine.
func (v *Verrous) caseDebord(nom string) string {
	return strconv.FormatUint(maphash.String(v.graine, nom)%casesDebord, 10)
}

// adresseConnue : ce compte s'est-il déjà connecté depuis cette adresse
// (30 jours, depuis le démarrage du serveur) ?
func (v *Verrous) AdresseConnue(nom, ip string, t time.Time) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	le, ok := v.confiance[nom+"|"+CleAdresse(ip)]
	return ok && t.Sub(le) < dureeConfiance
}

// reussite : connexion complète réussie. Le compteur du COMPTE est effacé et
// l'adresse devient « de confiance » pour ce compte. Celui de l'ADRESSE est
// gardé : se connecter à son propre compte ne remet pas à zéro les essais
// faits depuis la même adresse sur un autre.
func (v *Verrous) Reussite(nom, ip string, t time.Time) {
	v.mu.Lock()
	defer v.mu.Unlock()
	delete(v.comptes, nom)
	delete(v.codes, nom)
	delete(v.inconnus, nom) // compte créé après des essais sur son nom
	if len(v.confiance) >= confianceMax {
		for k, le := range v.confiance {
			if t.Sub(le) >= dureeConfiance {
				delete(v.confiance, k)
			}
		}
		if len(v.confiance) >= confianceMax {
			clear(v.confiance) // au pire : le verrou de compte s'applique à tous
		}
	}
	v.confiance[nom+"|"+CleAdresse(ip)] = t
}

// Connaitre : adresse déjà connue d'un compte (gardée en base, ou appareil
// de confiance revenu) : sans cela, l'exception du verrou de compte se
// perdait à chaque redémarrage du serveur (SPEC § 314).
func (v *Verrous) Connaitre(nom, ip string, vue time.Time) {
	v.mu.Lock()
	defer v.mu.Unlock()
	k := nom + "|" + CleAdresse(ip)
	if len(v.confiance) < confianceMax && v.confiance[k].Before(vue) {
		v.confiance[k] = vue
	}
}

// RelireAdresses : adresses connues des comptes, au démarrage.
func (v *Verrous) RelireAdresses(ctx context.Context, db *sql.DB, t time.Time) error {
	rows, err := db.QueryContext(ctx, `SELECT u.nom, a.adresse, a.vue_le FROM adresses_connues a JOIN utilisateurs u ON u.id = a.utilisateur_id
		WHERE a.vue_le > ? ORDER BY a.vue_le DESC LIMIT ?`, t.Add(-dureeConfiance).Unix(), confianceMax/2)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var nom, adresse string
		var vue int64
		if err := rows.Scan(&nom, &adresse, &vue); err != nil {
			return err
		}
		v.Connaitre(nom, adresse, time.Unix(vue, 0))
	}
	return rows.Err()
}

// Lever : efface tous les compteurs et verrous (commande de secours).
func (v *Verrous) Lever() {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.adresses, v.codes, v.comptes, v.inconnus, v.debord = table{}, table{}, table{}, table{}, table{}
}

func (tb table) bloque(cle string, t time.Time) bool {
	c := tb[cle]
	return c != nil && t.Before(c.bloqueAvt)
}

// recents : échecs comptés dans la fenêtre en cours.
func (tb table) recents(cle string, t time.Time) int {
	c := tb[cle]
	if c == nil || t.Sub(c.premier) > fenetreEchecs {
		return 0
	}
	return c.echecs
}

func (tb table) echec(cle string, seuil int, duree time.Duration, t time.Time) time.Duration {
	c := tb[cle]
	if c == nil {
		if len(tb) >= entreesMax {
			tb.faireDeLaPlace(t)
		}
		c = &compteur{premier: t}
		tb[cle] = c
	}
	if t.Sub(c.premier) > fenetreEchecs {
		c.echecs, c.premier = 0, t
	}
	c.echecs++
	if c.echecs >= seuil {
		// Verrou progressif : durée doublée à chaque verrou de la série.
		if t.Sub(c.bloqueAvt) > oubliSerie {
			c.serie = 0
		}
		for i := 0; i < c.serie && duree < verrouMax; i++ {
			duree *= 2
		}
		duree = min(duree, verrouMax)
		c.serie++
		c.bloqueAvt = t.Add(duree)
		c.echecs, c.premier = 0, t
		return duree
	}
	return 0
}

// faireDeLaPlace : compteurs périmés d'abord, puis le plus ancien compteur
// non verrouillé ; en dernier recours (table pleine de verrous actifs), le
// verrou qui finit le plus tôt.
func (tb table) faireDeLaPlace(t time.Time) {
	tb.oublierPerimes(t)
	for len(tb) >= entreesMax {
		var vieux, verrou string
		var tVieux, tVerrou time.Time
		for k, c := range tb {
			if !t.Before(c.bloqueAvt) {
				if vieux == "" || c.premier.Before(tVieux) {
					vieux, tVieux = k, c.premier
				}
			} else if verrou == "" || c.bloqueAvt.Before(tVerrou) {
				verrou, tVerrou = k, c.bloqueAvt
			}
		}
		if vieux != "" {
			delete(tb, vieux)
		} else {
			delete(tb, verrou)
		}
	}
}

// oublierPerimes : compteurs sans échec récent, sans verrou, série oubliée.
func (tb table) oublierPerimes(t time.Time) {
	for k, c := range tb {
		if t.Sub(c.premier) > fenetreEchecs && !t.Before(c.bloqueAvt) && (c.serie == 0 || t.Sub(c.bloqueAvt) > oubliSerie) {
			delete(tb, k)
		}
	}
}

// CleLarge : réseau d'une adresse ou d'un préfixe rendu par CleAdresse :
// /48 en IPv6 (ce qu'un abonné ou un hébergeur donne souvent), /24 en IPv4.
// Sert à choisir qui laisse sa place dans une table pleine (SPEC § 314).
func CleLarge(cle string) string {
	a, err := netip.ParseAddr(cle)
	if err != nil {
		p, err := netip.ParsePrefix(cle)
		if err != nil {
			return cle
		}
		a = p.Addr()
	}
	bits := 48
	if a = a.Unmap().WithZone(""); a.Is4() {
		bits = 24
	}
	p, err := a.Prefix(bits)
	if err != nil {
		return cle
	}
	return p.String()
}

// PlusRepresente : dans une table pleine, la clé la plus ancienne du réseau
// (CleLarge) qui y tient le plus de places. Qui remplit la table avec un
// grand préfixe IPv6 ne chasse ainsi que ses propres demandes.
func PlusRepresente[T any](m map[string]T, adresse func(T) string, le func(T) time.Time) string {
	n := map[string]int{}
	gros := ""
	for _, x := range m {
		r := CleLarge(adresse(x))
		if n[r]++; gros == "" || n[r] > n[gros] {
			gros = r
		}
	}
	vieux := ""
	for k, x := range m {
		if CleLarge(adresse(x)) == gros && (vieux == "" || le(x).Before(le(m[vieux]))) {
			vieux = k
		}
	}
	return vieux
}
