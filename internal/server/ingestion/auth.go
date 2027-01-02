// SPDX-License-Identifier: GPL-3.0-or-later

package ingestion

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"
)

// Machine : identité tirée du token. Son nom est imposé aux données reçues.
type Machine struct {
	ID   int64
	Nom  string
	Type string // agent, collecteur
	// Site et Env : étiquettes choisies dans l'interface ; imposées aux
	// données d'un agent (vides = celles envoyées par l'agent sont gardées).
	Site, Env string
	Groupe    string // groupe de configuration, imposé aussi en étiquette « groupe »
}

// ErrToken : token absent, inconnu, révoqué, ou machine non approuvée.
var ErrToken = errors.New("token absent ou invalide")

// ErrTokenRevoque : token connu en base, mais révoqué ou dont la machine
// n'est pas (ou plus) approuvée. errors.Is(err, ErrToken) reste vrai.
// L'ingestion ne le compte pas comme une tentative au hasard (revue du
// 29/11, A6) : ce n'est pas de la force brute.
var ErrTokenRevoque = fmt.Errorf("%w (token révoqué ou machine non approuvée)", ErrToken)

// ErrIP : token valable, mais utilisé depuis une adresse non autorisée pour
// cette machine (HTTP 403 : l'agent garde ses lots et réessaie, rien n'est
// perdu le temps de corriger la liste dans l'interface).
var ErrIP = errors.New("adresse non autorisée pour ce token")

// ErrEmpreinte : token valable, mais présenté par une autre machine que
// celle à laquelle l'admin l'a lié (SPEC § 19.8). HTTP 403, comme ErrIP.
var ErrEmpreinte = errors.New("token lié à une autre machine")

var formatEmpreinte = regexp.MustCompile(`^[0-9a-f]{32}$`)

// EmpreinteValide : forme attendue de l'en-tête X-Mirador-Empreinte.
func EmpreinteValide(e string) bool { return formatEmpreinte.MatchString(e) }

// formatHote : nom d'hôte (lettres, chiffres, points, tirets), ou adresse
// IPv6 entre crochets, suivi d'un port éventuel.
var formatHote = regexp.MustCompile(`^([a-z0-9.-]{1,253}|\[[0-9a-f:.]{2,45}\])(:[0-9]{1,5})?$`)

// HoteAppele : adresse du serveur appelée par la machine (en-tête Host de
// la requête, que le proxy transmet tel quel), en minuscules, sans « :443 ».
// Vide si la forme est inattendue : rien d'autre n'est gardé (pas de
// caractère de contrôle ni de texte libre en base). SPEC § 172.
func HoteAppele(r *http.Request) string {
	h := strings.TrimSuffix(strings.ToLower(r.Host), ":443")
	if !formatHote.MatchString(h) {
		return ""
	}
	return h
}

// HoteValide : « hôte » ou « hôte:port » sans aucun caractère spécial
// (lettres, chiffres, points, tirets ; IPv6 entre crochets). Sert aussi à
// l'adresse d'ingestion réglée dans l'interface, recopiée dans les commandes
// d'installation lancées en root (revue du 09/12, M1).
func HoteValide(h string) bool { return formatHote.MatchString(h) }

// Durées du cache des tokens. Un token révoqué cesse de marcher au plus tard
// après dureeCache (ou tout de suite avec Oublier).
const (
	dureeCache        = 60 * time.Second
	dureeCacheRefus   = 10 * time.Second // court : une machine tout juste approuvée attend peu
	tailleMaxCache    = 4096
	longueurMinToken  = 20
	longueurMaxToken  = 256
	intervalleVuLe    = 60 * time.Second
	prefixeAutorisant = "Bearer "
	prefixeInflux     = "Token "
)

// Auth vérifie les tokens des machines. La base ne contient que leur empreinte
// SHA-256 : un vol de la base ne donne aucun token utilisable.
//
// Le token est aléatoire (256 bits) : un simple SHA-256 suffit (pas besoin
// d'un hachage lent comme pour un mot de passe), et la recherche par
// empreinte ne révèle rien d'utile sur le token.
type Auth struct {
	db *sql.DB

	mu    sync.Mutex
	cache map[[32]byte]entreeCache
	// generation : augmentée par Oublier. Une lecture en base commencée
	// avant un Oublier (révocation) n'est pas remise dans le cache : sans
	// cela, une entrée lue juste avant la révocation y revenait pour 60 s
	// (revue du 28/11, B9).
	generation uint64
	vus        map[int64]vu // machine → dernière requête, écrit par lots
	// vusNoms : équipements relevés par un collecteur → dernière donnée.
	vusNoms map[string]int64

	apresLecture func() // tests seulement : entre la lecture en base et le cache
}

type vu struct {
	t         int64 // secondes Unix
	ip        netip.Addr
	empreinte string // dernière empreinte de machine reçue ('' : non envoyée)
	hote      string // adresse du serveur appelée (SPEC § 172 ; '' : inconnue)
}

type entreeCache struct {
	m      Machine
	ips    []netip.Prefix // vide : toute adresse
	liee   string         // empreinte de machine exigée ('' : aucune)
	ok     bool           // false : token refusé (cache négatif)
	connu  bool           // refusé mais présent en base (révoqué, machine non approuvée)
	expire int64          // nanosecondes Unix
}

// NouvelleAuth prépare la vérification des tokens.
func NouvelleAuth(db *sql.DB) *Auth {
	return &Auth{db: db, cache: make(map[[32]byte]entreeCache), vus: make(map[int64]vu)}
}

// Empreinte : ce qui est gardé en base à la place du token.
func Empreinte(token string) [32]byte { return sha256.Sum256([]byte(token)) }

// extraireToken lit « Authorization: Bearer xxx », ou « Token xxx » (forme
// d'InfluxDB, envoyée par Telegraf). Longueur bornée.
func extraireToken(r *http.Request) (string, bool) {
	h := r.Header.Get("Authorization")
	prefixe := ""
	for _, p := range []string{prefixeAutorisant, prefixeInflux} {
		if len(h) > len(p) && strings.EqualFold(h[:len(p)], p) {
			prefixe = p
		}
	}
	if prefixe == "" {
		return "", false
	}
	t := strings.TrimSpace(h[len(prefixe):])
	if len(t) < longueurMinToken || len(t) > longueurMaxToken {
		return "", false
	}
	return t, true
}

// Verifier renvoie la machine du token. ErrToken si refusé, ErrIP si
// l'adresse n'est pas dans la liste de la machine ; une autre erreur si la
// base ne répond pas (le client réessaiera).
func (a *Auth) Verifier(ctx context.Context, token string, ip netip.Addr, maintenant time.Time) (Machine, error) {
	return a.verifier(ctx, token, ip, "", "", false, false, maintenant)
}

// VerifierMachine : comme Verifier, avec l'empreinte de machine envoyée par
// l'agent. Si le token est lié à une machine, une empreinte différente ou
// absente est refusée (ErrEmpreinte). hote : adresse du serveur appelée par
// la machine (HoteAppele), notée pour la page Machines (SPEC § 172).
func (a *Auth) VerifierMachine(ctx context.Context, token string, ip netip.Addr, empreinte, hote string, maintenant time.Time) (Machine, error) {
	if !EmpreinteValide(empreinte) {
		empreinte = ""
	}
	return a.verifier(ctx, token, ip, empreinte, hote, true, false, maintenant)
}

// VerifierSansCache : comme VerifierMachine, mais le token est relu en base
// (revue du 28/11, B9). Pour une réponse rendue après une longue attente
// (configuration gardée ouverte 45 s) : un token révoqué pendant l'attente
// ne reçoit pas la configuration (et ses secrets).
func (a *Auth) VerifierSansCache(ctx context.Context, token string, ip netip.Addr, empreinte string, maintenant time.Time) (Machine, error) {
	if !EmpreinteValide(empreinte) {
		empreinte = ""
	}
	return a.verifier(ctx, token, ip, empreinte, "", true, true, maintenant)
}

// VerifierSansVue : token et adresse, sans noter la machine « vue ». lie :
// le token est lié à une machine (empreinte à contrôler par l'appelant).
func (a *Auth) VerifierSansVue(ctx context.Context, token string, ip netip.Addr, maintenant time.Time) (m Machine, lie bool, err error) {
	c, err := a.lireToken(ctx, token, ip, false, maintenant)
	return c.m, c.liee != "", err
}

func (a *Auth) verifier(ctx context.Context, token string, ip netip.Addr, empreinte, hote string, lier, sansCache bool, maintenant time.Time) (Machine, error) {
	c, err := a.lireToken(ctx, token, ip, sansCache, maintenant)
	if err != nil {
		return c.m, err
	}
	if lier && c.liee != "" && subtle.ConstantTimeCompare([]byte(c.liee), []byte(empreinte)) != 1 {
		return c.m, ErrEmpreinte
	}
	a.mu.Lock()
	a.vus[c.m.ID] = vu{t: maintenant.Unix(), ip: ip, empreinte: empreinte, hote: hote}
	a.mu.Unlock()
	return c.m, nil
}

// lireToken : token connu, valable, et adresse permise.
func (a *Auth) lireToken(ctx context.Context, token string, ip netip.Addr, sansCache bool, maintenant time.Time) (entreeCache, error) {
	e := Empreinte(token)
	a.mu.Lock()
	c, trouve := a.cache[e]
	a.mu.Unlock()
	if sansCache || !trouve || maintenant.UnixNano() >= c.expire {
		var err error
		if c, err = a.chercher(ctx, e, maintenant); err != nil {
			return entreeCache{}, err
		}
	}
	if !c.ok {
		if c.connu {
			return entreeCache{}, ErrTokenRevoque
		}
		return entreeCache{}, ErrToken
	}
	if !ipAutorisee(c.ips, ip) {
		return c, ErrIP
	}
	return c, nil
}

// ipAutorisee : liste vide = toute adresse ; sinon l'adresse doit être dans
// un des préfixes (une adresse inconnue est refusée).
func ipAutorisee(ips []netip.Prefix, ip netip.Addr) bool {
	if len(ips) == 0 {
		return true
	}
	for _, p := range ips {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

// LireIPs lit une liste « adresse ou préfixe » séparée par des virgules, des
// points-virgules, des espaces ou des sauts de ligne (SPEC § 322 ; ex. « 203.0.113.7, 198.51.100.0/24, 2001:db8:1:2::/64 »). Sert aussi à
// vérifier la saisie dans l'interface.
func LireIPs(s string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, champ := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' || unicode.IsSpace(r) }) {
		if strings.Contains(champ, "/") {
			p, err := netip.ParsePrefix(champ)
			if err != nil {
				return nil, err
			}
			out = append(out, p.Masked())
			continue
		}
		a, err := netip.ParseAddr(champ)
		if err != nil {
			return nil, err
		}
		a = a.Unmap()
		out = append(out, netip.PrefixFrom(a, a.BitLen()))
	}
	return out, nil
}

// chercher interroge la base et met le résultat en cache.
func (a *Auth) chercher(ctx context.Context, e [32]byte, maintenant time.Time) (entreeCache, error) {
	var c entreeCache
	var ips string
	a.mu.Lock()
	gen := a.generation // avant la lecture : un Oublier pendant la lecture se verra
	a.mu.Unlock()
	// Une seule lecture (empreinte unique, indexée) : le token est trouvé
	// même révoqué, pour distinguer « connu mais refusé » d'un token tiré
	// au hasard (revue du 29/11, A6).
	var revoque, idToken, expireLe, remplace int64
	var statut string
	err := a.db.QueryRowContext(ctx, `SELECT m.id, m.nom, m.type, m.site, m.env, m.groupe, m.ips_autorisees, m.empreinte_liee, t.revoque_le, m.statut,
		t.id, t.expire_le, t.remplace_id FROM tokens t
		JOIN machines m ON m.id = t.machine_id
		WHERE t.empreinte = ?`, e[:]).Scan(&c.m.ID, &c.m.Nom, &c.m.Type, &c.m.Site, &c.m.Env, &c.m.Groupe, &ips, &c.liee, &revoque, &statut,
		&idToken, &expireLe, &remplace)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		c.expire = maintenant.Add(dureeCacheRefus).UnixNano()
	case err != nil:
		return c, err
	case revoque != 0 || statut != "approuvee" || (expireLe != 0 && expireLe <= maintenant.Unix()):
		// Refusé, mais connu : rien de la machine n'est gardé. Token
		// remplacé dont le délai de grâce est fini : pareil (SPEC § 196).
		c = entreeCache{connu: true, expire: maintenant.Add(dureeCacheRefus).UnixNano()}
	default:
		c.ok = true
		c.expire = maintenant.Add(dureeCache).UnixNano()
		if expireLe != 0 {
			// Délai de grâce : le cache ne le garde pas au-delà.
			c.expire = min(c.expire, time.Unix(expireLe, 0).UnixNano())
		}
		if remplace != 0 {
			// Premier usage d'un token renouvelé (SPEC § 196) : l'agent l'a
			// bien enregistré. L'ancien reste valable 24 h (lots en route,
			// autre processus), puis est refusé.
			if err := ConfirmerRenouvellement(ctx, a.db, idToken, remplace, maintenant); err != nil {
				return c, err
			}
		}
		if c.ips, err = LireIPs(ips); err != nil {
			// Liste illisible : on refuse tout plutôt que tout accepter.
			c.ips = []netip.Prefix{{}}
		}
	}
	if a.apresLecture != nil {
		a.apresLecture()
	}
	a.mu.Lock()
	if gen != a.generation {
		// Oublier pendant la lecture : le résultat sert à cette requête
		// seulement (elle a commencé avant), il n'est pas gardé.
		a.mu.Unlock()
		return c, nil
	}
	// Cache borné : s'il est plein (ex. avalanche de faux tokens), on le vide.
	// Les vrais tokens sont relus en base au passage suivant.
	if len(a.cache) >= tailleMaxCache {
		clear(a.cache)
	}
	a.cache[e] = c
	a.mu.Unlock()
	return c, nil
}

// GraceRenouvellement : durée pendant laquelle l'ancien token reste
// valable après le premier usage de son remplaçant (SPEC § 196).
const GraceRenouvellement = 24 * time.Hour

// ConfirmerRenouvellement : le token neuf (id) a servi ; l'ancien
// (remplace) expire dans GraceRenouvellement. Sans effet si c'est déjà fait.
func ConfirmerRenouvellement(ctx context.Context, db *sql.DB, id, remplace int64, maintenant time.Time) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }() // sans effet après Commit
	if _, err := tx.ExecContext(ctx, `UPDATE tokens SET expire_le = ? WHERE id = ? AND revoque_le = 0 AND expire_le = 0`,
		maintenant.Add(GraceRenouvellement).Unix(), remplace); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE tokens SET remplace_id = 0 WHERE id = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// TokenRequete : token de la requête (« Bearer » ou « Token »), s'il a la
// bonne forme.
func TokenRequete(r *http.Request) (string, bool) { return extraireToken(r) }

// Oublier vide le cache (à appeler après une révocation ou un refus de
// machine, pour un effet immédiat).
func (a *Auth) Oublier() {
	a.mu.Lock()
	clear(a.cache)
	a.generation++
	a.mu.Unlock()
}

// EcrireVus enregistre en base l'heure et l'adresse de dernière réception de
// chaque machine, en une seule transaction (une écriture par minute au lieu d'une
// par requête). En cas d'échec, rien n'est perdu : tout est remis pour la
// minute suivante (revue du 02/01).
func (a *Auth) EcrireVus(ctx context.Context) (err error) {
	a.mu.Lock()
	vus, vusNoms := a.vus, a.vusNoms
	a.vus = make(map[int64]vu, len(vus))
	a.vusNoms = nil
	a.mu.Unlock()
	if len(vus) == 0 && len(vusNoms) == 0 {
		return nil
	}
	defer func() {
		if err != nil {
			a.remettreVus(vus, vusNoms)
		}
	}()
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // sans effet après Commit
	for id, v := range vus {
		ip := ""
		if v.ip.IsValid() {
			ip = v.ip.String()
		}
		// Empreinte et adresse appelée : '' = non connues à cette requête
		// (on garde la valeur précédente).
		if _, err := tx.ExecContext(ctx, `UPDATE machines SET vu_le = ?, derniere_ip = ?,
			empreinte_vue = CASE WHEN ? = '' THEN empreinte_vue ELSE ? END,
			adresse_vue = CASE WHEN ? = '' THEN adresse_vue ELSE ? END WHERE id = ? AND vu_le <= ?`,
			v.t, ip, v.empreinte, v.empreinte, v.hote, v.hote, id, v.t); err != nil {
			return err
		}
	}
	// Équipements relevés par un collecteur (SPEC § 23.13) : vus aussi,
	// sans adresse (c'est celle du collecteur).
	for nom, t := range vusNoms {
		if _, err := tx.ExecContext(ctx, `UPDATE machines SET vu_le = ? WHERE nom = ? AND type != 'collecteur' AND vu_le <= ?`, t, nom, t); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// remettreVus : ce qui n'a pas pu être écrit, sauf ce qui est plus récent.
func (a *Auth) remettreVus(vus map[int64]vu, noms map[string]int64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for id, v := range vus {
		neuf, la := a.vus[id]
		if !la {
			a.vus[id] = v
			continue
		}
		// Empreinte et adresse appelée : « vide » = non connues à cette requête.
		if neuf.empreinte == "" {
			neuf.empreinte = v.empreinte
		}
		if neuf.hote == "" {
			neuf.hote = v.hote
		}
		a.vus[id] = neuf
	}
	if a.vusNoms == nil {
		a.vusNoms = map[string]int64{}
	}
	for nom, t := range noms {
		if t > a.vusNoms[nom] {
			a.vusNoms[nom] = t
		}
	}
}

// NoterVuEquipement : données reçues (par un collecteur) pour cet équipement.
func (a *Auth) NoterVuEquipement(nom string, t int64) {
	a.mu.Lock()
	if a.vusNoms == nil {
		a.vusNoms = map[string]int64{}
	}
	if len(a.vusNoms) < 5000 {
		a.vusNoms[nom] = t
	}
	a.mu.Unlock()
}
