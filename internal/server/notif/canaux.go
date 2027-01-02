// SPDX-License-Identifier: GPL-3.0-or-later

package notif

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/http"
	"net/mail"
	"net/smtp"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/adresses"
	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/secrets"
)

// Canaux de notification (SPEC.md § 17.7) : modules derrière une interface
// commune. Ajouter un canal = une structure qui implémente Canal + sa
// configuration ci-dessous ; rien d'autre ne change.

// Canal : un moyen d'envoyer un message.
type Canal interface {
	Nom() string
	// Envoyer : un message ; erreur = échec (compte pour la bascule).
	Envoyer(ctx context.Context, m *Message, o Mise) error
	// Verifier : le canal est-il joignable ? Sans envoyer de message.
	Verifier(ctx context.Context) error
}

// Noms des canaux.
const (
	NomTelegram = "telegram"
	NomNtfy     = "ntfy"
	NomEmail    = "email"
)

// --- Configuration (dans Reglages.Canaux) ------------------------------------------

// Canaux : choix du principal et du secours, bascule, chaque canal.
type Canaux struct {
	Principal string `json:"principal"`
	Secours   string `json:"secours"` // "" = pas de secours
	// Gravités envoyées sur TOUS les canaux actifs en même temps (ex. critical).
	Tous []string `json:"tous"`
	// Anti-rebond : panne après Echecs échecs de suite (vérifications ou
	// envois), retour après Retours vérifications réussies de suite.
	Echecs  int `json:"echecs"`
	Retours int `json:"retours"`
	// Vérification de joignabilité (sans message) : Telegram toutes les 5 min,
	// les autres chaque minute ; un canal en panne est revérifié chaque minute.
	VerifTelegram alertes.Duree `json:"verif_telegram"`
	VerifAutres   alertes.Duree `json:"verif_autres"`
	// ReseauPrive : autoriser ntfy et e-mail vers une adresse privée
	// (protection SSRF : refusé par défaut).
	ReseauPrive bool `json:"reseau_prive"`

	Telegram  *Telegram  `json:"telegram,omitempty"`
	Ntfy      *Ntfy      `json:"ntfy,omitempty"`
	Email     *Email     `json:"email,omitempty"`
	Olvid     *Olvid     `json:"olvid,omitempty"`
	Heartbeat *Heartbeat `json:"heartbeat,omitempty"`
	// Application : notifications push vers les appareils abonnés (SPEC § 35).
	Application *Application `json:"application,omitempty"`
	// Webhook : appel HTTP par message (SPEC § 81).
	Webhook *Webhook `json:"webhook,omitempty"`
}

// Telegram : bot et conversation (groupe).
type Telegram struct {
	Actif bool   `json:"actif"`
	Jeton string `json:"jeton"` // secret
	Chat  string `json:"chat"`  // identifiant du groupe (ex. -100…) ou @canal
	// Acquitter : bouton « Acquitter » sous chaque alerte (identifiant
	// numérique du groupe obligatoire). Acquitteurs : identifiants Telegram
	// des personnes autorisées ; vide = tout membre du groupe.
	Acquitter   bool    `json:"acquitter"`
	Acquitteurs []int64 `json:"acquitteurs"`
}

// Ntfy : sujet sur un serveur ntfy (https).
type Ntfy struct {
	Actif bool   `json:"actif"`
	URL   string `json:"url"`   // https://ntfy.sh/mon-sujet
	Jeton string `json:"jeton"` // secret, facultatif
}

// Email : serveur SMTP (STARTTLS ou TLS obligatoire).
type Email struct {
	Actif       bool     `json:"actif"`
	Serveur     string   `json:"serveur"`  // hôte:port
	Securite    string   `json:"securite"` // starttls (587) ou tls (465)
	Utilisateur string   `json:"utilisateur"`
	MotDePasse  string   `json:"mot_de_passe"` // secret
	De          string   `json:"de"`
	A           []string `json:"a"`
}

// Heartbeat : service de surveillance externe (HetrixTools, Healthchecks.io,
// Uptime Kuma…) appelé à intervalle régulier (GET) tant que le serveur évalue
// ses règles. Indépendant des canaux. Le service ne sert qu'à l'affichage et
// aux exemples : tous reçoivent un simple GET sur l'adresse donnée.
type Heartbeat struct {
	Actif      bool          `json:"actif"`
	Service    string        `json:"service,omitempty"` // voir ServicesHeartbeat ; vide = « autre »
	URL        string        `json:"url"`               // secret (l'URL suffit pour signaler « vivant »)
	Intervalle alertes.Duree `json:"intervalle"`
}

// ServiceHeartbeat : un service connu et la forme de son adresse.
type ServiceHeartbeat struct{ Code, Nom, Exemple string }

// ServicesHeartbeat : services proposés dans l'interface (tous en GET).
var ServicesHeartbeat = []ServiceHeartbeat{
	{"hetrixtools", "HetrixTools", "adresse du moniteur « Heartbeat » donnée par HetrixTools"},
	{"healthchecks", "Healthchecks.io", "https://hc-ping.com/<uuid> (ou votre instance)"},
	{"uptime-kuma", "Uptime Kuma", "https://kuma.exemple.fr/api/push/<jeton>?status=up&msg=OK"},
	{"betterstack", "Better Stack", "https://uptime.betterstack.com/api/v1/heartbeat/<jeton>"},
	{"uptimerobot", "UptimeRobot", "https://heartbeat.uptimerobot.com/<identifiant>"},
	{"cronitor", "Cronitor", "https://cronitor.link/p/<clé>/<moniteur>"},
	{"autre", "Autre", "toute adresse https:// qui répond 2xx à un GET"},
}

// NomService : nom lisible du service (« Autre » si inconnu ou vide).
func (h *Heartbeat) NomService() string {
	for _, s := range ServicesHeartbeat {
		if s.Code == h.Service {
			return s.Nom
		}
	}
	return "Autre"
}

// SiteHeartbeat : nom du site de l'adresse du heartbeat (ex.
// « kuma.exemple.fr »), pour le service « autre ». L'adresse est chiffrée en
// base : on la déchiffre ici et on ne renvoie que le nom du site, jamais le
// chemin, qui porte le secret. Vide si illisible.
func (h *Heartbeat) SiteHeartbeat(cle []byte) string {
	adr, err := secrets.Dechiffrer(cle, usageHeartbeat, h.URL)
	if err != nil {
		return ""
	}
	u, err := url.Parse(adr)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

// CanauxDefaut : Telegram principal, pas de secours (SPEC § 10).
func CanauxDefaut() Canaux {
	return Canaux{Principal: NomTelegram, Tous: []string{}, Echecs: 3, Retours: 3,
		VerifTelegram: alertes.Duree(5 * time.Minute), VerifAutres: alertes.Duree(time.Minute)}
}

// Usages des secrets (liés au chiffré : un secret ne peut pas être déplacé
// d'un champ à un autre).
const (
	usageTelegram  = "notif.telegram.jeton"
	usageNtfy      = "notif.ntfy.jeton"
	usageEmail     = "notif.email.mot_de_passe"
	usageHeartbeat = "notif.heartbeat.url"
)

var (
	reJetonTelegram = regexp.MustCompile(`^[0-9]{5,15}:[A-Za-z0-9_-]{30,64}$`)
	reChatTelegram  = regexp.MustCompile(`^(-?[0-9]{1,20}|@[A-Za-z0-9_]{5,32})$`)
)

func nomsCanaux() []string {
	return []string{NomTelegram, NomNtfy, NomEmail, NomOlvid, NomApplication, NomWebhook}
}

// configure : le canal nom est-il décrit et actif ?
func (c *Canaux) configure(nom string) bool {
	switch nom {
	case NomTelegram:
		return c.Telegram != nil && c.Telegram.Actif
	case NomNtfy:
		return c.Ntfy != nil && c.Ntfy.Actif
	case NomEmail:
		return c.Email != nil && c.Email.Actif
	case NomOlvid:
		return c.Olvid != nil && c.Olvid.Actif
	case NomApplication:
		return c.Application != nil && c.Application.Actif
	case NomWebhook:
		return c.Webhook != nil && c.Webhook.Actif
	}
	return false
}

// Valider vérifie la configuration des canaux (secrets en clair ou chiffrés).
// exigerChoix : le principal (et le secours s'il est donné) doivent être
// configurés (mode actif ou secours choisi) ; sinon seuls les canaux décrits
// sont vérifiés.
func (c *Canaux) Valider(exigerChoix bool) error {
	var errs []error
	if !slices.Contains(nomsCanaux(), c.Principal) {
		errs = append(errs, fmt.Errorf("canal principal %q inconnu (%s)", c.Principal, strings.Join(nomsCanaux(), ", ")))
	}
	if c.Secours != "" && (!slices.Contains(nomsCanaux(), c.Secours) || c.Secours == c.Principal) {
		errs = append(errs, fmt.Errorf("canal de secours %q : inconnu ou identique au principal", c.Secours))
	}
	for _, g := range c.Tous {
		if g != alertes.Critique && g != alertes.Avertissement && g != alertes.Info {
			errs = append(errs, fmt.Errorf("tous : gravité %q inconnue", g))
		}
	}
	if c.Echecs < 1 || c.Echecs > 20 || c.Retours < 1 || c.Retours > 20 {
		errs = append(errs, errors.New("echecs et retours : entre 1 et 20"))
	}
	if d := time.Duration(c.VerifTelegram); d < time.Minute || d > time.Hour {
		errs = append(errs, errors.New("verif_telegram : entre 1 min et 1 h"))
	}
	if d := time.Duration(c.VerifAutres); d < 30*time.Second || d > time.Hour {
		errs = append(errs, errors.New("verif_autres : entre 30 s et 1 h"))
	}
	// Chaque canal : la même fonction de contrôle qu'à la fabrication
	// (SPEC § 181 (revue du 10/12) : un réglage accepté ici ne doit plus
	// être refusé au démarrage du serveur).
	for _, nom := range nomsCanauxControles {
		if err := c.controler(nom, nil); err != nil {
			errs = append(errs, &erreurCanal{nom: nom, err: err})
		}
	}
	if h := c.Heartbeat; h != nil {
		if !secrets.EstChiffre(h.URL) && h.URL != "***" {
			if err := urlHTTPS(h.URL, false); err != nil {
				errs = append(errs, fmt.Errorf("heartbeat.url : %w", err))
			}
		}
		connu := h.Service == ""
		for _, s := range ServicesHeartbeat {
			connu = connu || s.Code == h.Service
		}
		if !connu {
			errs = append(errs, fmt.Errorf("heartbeat.service %q inconnu", h.Service))
		}
		if d := time.Duration(h.Intervalle); d < 30*time.Second || d > 10*time.Minute {
			errs = append(errs, errors.New("heartbeat.intervalle : entre 30 s et 10 min"))
		}
	}
	for _, nom := range []string{c.Principal, c.Secours} {
		if exigerChoix && nom != "" && !c.configure(nom) {
			errs = append(errs, fmt.Errorf("canal %s choisi mais non configuré ou désactivé", nom))
		}
	}
	return errors.Join(errs...)
}

// --- Contrôle commun à la validation et à la fabrication -------------------------
//
// SPEC § 181 (revue du 10/12) : la validation acceptait un webhook Pushover
// actif sans secret, que la fabrication refusait ensuite ; au redémarrage, le
// serveur ne démarrait plus. Désormais, la validation (enregistrement,
// lecture) et la fabrication (démarrage, rechargement) appellent la même
// fonction pour chaque canal. Seule différence : à la validation, un secret
// chiffré (ou « *** ») n'est pas lisible ; il compte comme « présent ».

// nomsCanauxControles : canaux fabriqués à partir des réglages (le canal
// « application » n'a rien à contrôler ici, le heartbeat n'est pas un canal).
var nomsCanauxControles = []string{NomTelegram, NomNtfy, NomEmail, NomOlvid, NomWebhook}

// secretCache : valeur d'un secret présent mais pas lisible ici (chiffré, ou
// « *** » = garder l'ancien). Contient un caractère nul : jamais saisi.
const secretCache = "\x00secret présent" // #nosec G101 -- marqueur interne, aucun secret

// vu : un secret tel que la validation peut le lire.
func vu(v string) string {
	if secrets.EstChiffre(v) || v == "***" {
		return secretCache
	}
	return v
}

// erreurCanal : erreur de réglage d'un seul canal. Ce canal est écarté
// (signalé en panne), les autres marchent (voir LireReglages et le postier).
type erreurCanal struct {
	nom string
	err error
}

func (e *erreurCanal) Error() string { return e.err.Error() }
func (e *erreurCanal) Unwrap() error { return e.err }

// controler : réglage d'un canal. clairs : secrets déchiffrés (fabrication) ;
// nil = secrets tels qu'enregistrés (validation). Un canal non décrit est
// toujours bon.
func (c *Canaux) controler(nom string, clairs map[string]string) error {
	secret := func(v string) string {
		if clairs == nil {
			return vu(v)
		}
		return clairs[nom]
	}
	switch nom {
	case NomTelegram:
		if c.Telegram != nil {
			return c.Telegram.controler(secret(c.Telegram.Jeton))
		}
	case NomNtfy:
		if c.Ntfy != nil {
			return c.Ntfy.controler()
		}
	case NomEmail:
		if c.Email != nil {
			return c.Email.controler()
		}
	case NomOlvid:
		if c.Olvid != nil {
			return c.Olvid.controler(c.Principal == NomOlvid || c.Secours == NomOlvid, secret(c.Olvid.Cle))
		}
	case NomWebhook:
		if w := c.Webhook; w != nil {
			adresse, s := vu(w.URL), vu(w.Secret)
			if clairs != nil {
				adresse, s = clairs[NomWebhook], clairs[NomWebhook+".secret"]
			}
			return w.controler(adresse, s)
		}
	}
	return nil
}

// controler (Telegram) : jeton en clair ou secretCache.
func (t *Telegram) controler(jeton string) error {
	var errs []error
	if jeton != secretCache && !reJetonTelegram.MatchString(jeton) {
		errs = append(errs, errors.New("telegram.jeton : format 123456:ABC… attendu"))
	}
	if !reChatTelegram.MatchString(t.Chat) {
		errs = append(errs, errors.New("telegram.chat : identifiant numérique (ex. -100…) ou @nom"))
	}
	if _, err := strconv.ParseInt(t.Chat, 10, 64); t.Acquitter && err != nil {
		errs = append(errs, errors.New("telegram.acquitter : l'identifiant numérique du groupe est nécessaire (pas @nom)"))
	}
	if len(t.Acquitteurs) > 50 {
		errs = append(errs, errors.New("telegram.acquitteurs : 50 au plus"))
	}
	return errors.Join(errs...)
}

// controler (ntfy) : adresse https avec un sujet.
func (n *Ntfy) controler() error {
	if err := urlHTTPS(n.URL, true); err != nil {
		return fmt.Errorf("ntfy.url : %w", err)
	}
	return nil
}

// controler (e-mail) : serveur, chiffrement, adresses.
func (e *Email) controler() error {
	var errs []error
	if _, _, err := net.SplitHostPort(e.Serveur); err != nil {
		errs = append(errs, errors.New("email.serveur : hôte:port attendu"))
	}
	if e.Securite != "starttls" && e.Securite != "tls" {
		errs = append(errs, errors.New("email.securite : starttls ou tls (jamais en clair)"))
	}
	if _, err := mail.ParseAddress(e.De); err != nil {
		errs = append(errs, errors.New("email.de : adresse invalide"))
	}
	if len(e.A) == 0 || len(e.A) > 10 {
		errs = append(errs, errors.New("email.a : 1 à 10 destinataires"))
	}
	for _, a := range e.A {
		if _, err := mail.ParseAddress(a); err != nil {
			errs = append(errs, fmt.Errorf("email.a : %q invalide", a))
		}
	}
	if strings.ContainsAny(e.Utilisateur+e.De+strings.Join(e.A, ""), "\r\n") {
		errs = append(errs, errors.New("email : retour à la ligne interdit"))
	}
	return errors.Join(errs...)
}

// erreursCanaux : canaux qui n'ont pas pu être fabriqués (nom → erreur).
// Rendue par fabriquer AVEC les canaux qui ont pu l'être : le postier
// démarre sans les canaux en erreur et les signale (SPEC § 181 (revue du
// 10/12)).
type erreursCanaux map[string]error

func (e erreursCanaux) Error() string {
	noms := make([]string, 0, len(e))
	for nom := range e {
		noms = append(noms, nom)
	}
	slices.Sort(noms)
	var b strings.Builder
	for i, nom := range noms {
		if i > 0 {
			b.WriteString(" ; ")
		}
		b.WriteString(e[nom].Error())
	}
	return b.String()
}

// urlHTTPS : adresse https://hôte/chemin, sans identifiants dans l'URL.
func urlHTTPS(s string, cheminObligatoire bool) error {
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Fragment != "" {
		return errors.New("adresse https://… attendue (sans identifiant dans l'adresse)")
	}
	if cheminObligatoire && strings.Trim(u.Path, "/") == "" {
		return errors.New("le sujet (chemin) manque")
	}
	return nil
}

// Masques : copie sans aucun secret (affichage, audit).
func (c Canaux) Masques() Canaux {
	m := c
	masque := func(s string) string {
		if s == "" {
			return ""
		}
		return "***"
	}
	if c.Telegram != nil {
		t := *c.Telegram
		t.Jeton = masque(t.Jeton)
		m.Telegram = &t
	}
	if c.Ntfy != nil {
		n := *c.Ntfy
		n.Jeton = masque(n.Jeton)
		m.Ntfy = &n
	}
	if c.Email != nil {
		e := *c.Email
		e.MotDePasse = masque(e.MotDePasse)
		m.Email = &e
	}
	if c.Heartbeat != nil {
		h := *c.Heartbeat
		h.URL = masque(h.URL)
		m.Heartbeat = &h
	}
	if c.Olvid != nil {
		o := *c.Olvid
		o.Cle = masque(o.Cle)
		m.Olvid = &o
	}
	if c.Webhook != nil {
		w := *c.Webhook
		w.URL, w.Secret = masque(w.URL), masque(w.Secret)
		m.Webhook = &w
	}
	return m
}

// PreparerSecrets chiffre les secrets donnés en clair ; « *** » ou vide =
// garder la valeur déjà enregistrée (on peut renvoyer les réglages affichés).
//
// Un secret gardé ne suit pas un changement de destination (audit du 16/11,
// SPEC § 34) : si le serveur ntfy, le serveur d'e-mail ou le daemon Olvid
// change, le secret doit être ressaisi. Sinon, changer l'adresse puis
// cliquer sur « Tester » enverrait l'ancien secret à la nouvelle adresse.
func PreparerSecrets(nouveaux, anciens Canaux, cle []byte) (Canaux, error) {
	c := nouveaux
	var err error
	// change : la destination n'est plus celle du secret enregistré ;
	// quoi : nom du secret, pour le message.
	// adresse : la valeur est elle-même la destination (heartbeat, adresse
	// du webhook) ; un chiffré de ce serveur n'envoie rien d'autre ailleurs.
	prepVal := func(v, ancien, usage string, change bool, quoi string, adresse bool) string {
		if err != nil {
			return ""
		}
		if v == "" || v == "***" || (secrets.EstChiffre(v) && v == ancien) {
			if change && ancien != "" {
				err = fmt.Errorf("%s : l'adresse a changé, le saisir de nouveau (il n'est pas envoyé à une autre adresse)", quoi)
				return ""
			}
			return ancien
		}
		if secrets.EstChiffre(v) && adresse {
			return v
		}
		if secrets.EstChiffre(v) {
			// Chiffré différent du secret enregistré (ancien export, autre
			// canal) : refusé, comme pour le collecteur. Sinon un import
			// enverrait un ancien secret vers une adresse choisie sans
			// contrôle (SPEC § 181, revue du 10/12).
			err = fmt.Errorf("%s : valeur chiffrée qui n'est pas le secret enregistré, le saisir de nouveau en clair", quoi)
			return ""
		}
		var x string
		x, err = secrets.Chiffrer(cle, usage, v)
		return x
	}
	prep := func(v, ancien, usage string, change bool, quoi string) string {
		return prepVal(v, ancien, usage, change, quoi, false)
	}
	if c.Telegram != nil {
		t := *c.Telegram
		anc := ""
		if anciens.Telegram != nil {
			anc = anciens.Telegram.Jeton
		}
		// Telegram : toujours le même serveur (api.telegram.org).
		t.Jeton = prep(t.Jeton, anc, usageTelegram, false, "jeton Telegram")
		c.Telegram = &t
	}
	if c.Ntfy != nil {
		n := *c.Ntfy
		anc, change := "", false
		if anciens.Ntfy != nil {
			anc = anciens.Ntfy.Jeton
			change = hoteURL(anciens.Ntfy.URL) != hoteURL(n.URL)
		}
		n.Jeton = prep(n.Jeton, anc, usageNtfy, change, "jeton ntfy")
		c.Ntfy = &n
	}
	if c.Email != nil {
		e := *c.Email
		anc, change := "", false
		if anciens.Email != nil {
			anc = anciens.Email.MotDePasse
			change = !strings.EqualFold(strings.TrimSpace(anciens.Email.Serveur), strings.TrimSpace(e.Serveur))
		}
		e.MotDePasse = prep(e.MotDePasse, anc, usageEmail, change, "mot de passe du serveur de mail")
		c.Email = &e
	}
	if c.Heartbeat != nil {
		h := *c.Heartbeat
		anc := ""
		if anciens.Heartbeat != nil {
			anc = anciens.Heartbeat.URL
		}
		// Heartbeat : l'adresse EST le secret (rien d'autre n'est envoyé).
		h.URL = prepVal(h.URL, anc, usageHeartbeat, false, "adresse du heartbeat", true)
		c.Heartbeat = &h
	}
	if c.Olvid != nil {
		o := *c.Olvid
		anc, change := "", false
		if anciens.Olvid != nil {
			anc = anciens.Olvid.Cle
			change = !strings.EqualFold(strings.TrimSpace(anciens.Olvid.Adresse), strings.TrimSpace(o.Adresse))
		}
		o.Cle = prep(o.Cle, anc, usageOlvid, change, "clé client Olvid")
		c.Olvid = &o
	}
	if c.Webhook != nil {
		w := *c.Webhook
		ancURL, ancSecret := "", ""
		if anciens.Webhook != nil {
			ancURL, ancSecret = anciens.Webhook.URL, anciens.Webhook.Secret
		}
		// Nouvelle adresse saisie : l'en-tête secret doit l'être aussi (il
		// n'est jamais envoyé à une autre adresse que la sienne).
		change := w.URL != "" && w.URL != "***" && w.URL != ancURL
		w.URL = prepVal(w.URL, ancURL, usageWebhookURL, false, "adresse du webhook", true)
		w.Secret = prep(w.Secret, ancSecret, usageWebhookSecret, change, "en-tête secret du webhook")
		c.Webhook = &w
	}
	return c, err
}

// hoteURL : « schéma://hôte:port » d'une adresse, en minuscules ("" si elle
// est illisible). Deux adresses du même serveur ont le même résultat : le
// sujet ntfy peut changer sans ressaisir le jeton.
func hoteURL(adresse string) string {
	u, err := url.Parse(strings.TrimSpace(adresse))
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Scheme + "://" + u.Host)
}

// --- Réseau : délais et protection SSRF ------------------------------------------

// adresseInterdite : adresses internes (SSRF) refusées par défaut. Liste
// commune au serveur (paquet adresses, revue du 28/11 : CGNAT, 0.0.0.0/8,
// 198.18.0.0/15, formes IPv6 qui contiennent une IPv4…). Sert aussi au
// push (ClientPush) : même client.
func adresseInterdite(ip net.IP) bool { return adresses.InterditeServeur(ip) }

// refusReseauLocal : adresses refusées MÊME avec « réseau local permis » :
// la machine du serveur elle-même (boucle locale 127.0.0.0/8, ::1, adresse
// non spécifiée 0.0.0.0) et le lien local (169.254.0.0/16, fe80::/10, dont
// les métadonnées des clouds 169.254.169.254). SPEC § 181 (revue du 10/12) :
// l'option retirait tout filtre ; un webhook, un ntfy, un serveur d'e-mail
// ou un heartbeat pouvait viser les ports internes de mirador ou les
// secrets de l'hébergeur. Aucun cas documenté n'utilise la boucle locale :
// mirador tourne dans un conteneur, où 127.0.0.1 est le conteneur lui-même ;
// un service du LAN (Home Assistant, Gotify, ntfy, SMTP) a une adresse
// privée, qui reste permise.
//
// Variable : les tests joignent leurs serveurs simulés sur 127.0.0.1.
var refusReseauLocal = adresses.LocaleOuLienLocal

// numeroteur : connexions avec délai ; adresses internes refusées sauf si
// prive (vérifié sur l'adresse réellement jointe, après résolution DNS).
// Avec prive, le LAN est permis mais jamais la machine elle-même ni le
// lien local.
func numeroteur(prive bool) *net.Dialer {
	d := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	if !prive {
		d.Control = adresses.Controle(adresseInterdite, "interne refusée (protection SSRF ; voir reseau_prive)")
	} else {
		d.Control = adresses.Controle(refusReseauLocal, "refusée même en réseau local (machine du serveur ou lien local)")
	}
	return d
}

// clientHTTP : délais partout, pas de redirection suivie (une redirection
// pourrait viser le réseau interne), TLS 1.2 au moins, sans proxy.
func clientHTTP(prive bool) *http.Client {
	return &http.Client{
		Timeout: 15 * time.Second,
		Transport: &http.Transport{
			DialContext:           numeroteur(prive).DialContext,
			TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12},
			TLSHandshakeTimeout:   10 * time.Second,
			ResponseHeaderTimeout: 15 * time.Second,
			MaxIdleConns:          4,
			IdleConnTimeout:       90 * time.Second,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// sansSecret : erreur réseau sans l'URL (qui contient le jeton pour Telegram
// et vaut un secret pour le heartbeat).
func sansSecret(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return fmt.Errorf("%s : %w", ue.Op, ue.Err)
	}
	return err
}

// --- Telegram ------------------------------------------------------------------------

// APITelegram : adresse de l'API (remplacée dans les tests).
var APITelegram = "https://api.telegram.org"

type telegram struct {
	api, jeton, chat string
	acquitter        bool // bouton « Acquitter » sous les alertes
	client           *http.Client
}

func (t *telegram) Nom() string { return NomTelegram }

// appel : une méthode de l'API Bot ; resultat (facultatif) reçoit le champ
// « result » de la réponse.
func (t *telegram) appel(ctx context.Context, methode string, corps, resultat any) error {
	var b []byte
	if corps != nil {
		var err error
		if b, err = json.Marshal(corps); err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.api+"/bot"+t.jeton+"/"+methode, bytes.NewReader(b))
	if err != nil {
		return errors.New("telegram : requête impossible")
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := t.client.Do(req)
	if err != nil {
		return fmt.Errorf("telegram injoignable : %w", sansSecret(err))
	}
	defer resp.Body.Close()
	var r struct {
		OK          bool            `json:"ok"`
		Description string          `json:"description"`
		Result      json.RawMessage `json:"result"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&r); err != nil || !r.OK {
		d := r.Description
		if len(d) > 200 {
			d = strings.ToValidUTF8(d[:200], "")
		}
		return &erreurTelegram{code: resp.StatusCode, description: d}
	}
	if resultat != nil && len(r.Result) > 0 {
		if err := json.Unmarshal(r.Result, resultat); err != nil {
			return errors.New("telegram : réponse illisible")
		}
	}
	return nil
}

// erreurTelegram : réponse d'erreur de l'API (code HTTP, description
// bornée à 200 octets).
type erreurTelegram struct {
	code        int
	description string
}

func (e *erreurTelegram) Error() string {
	return fmt.Sprintf("telegram : HTTP %d %s", e.code, e.description)
}

// miseEnFormeRefusee : Telegram n'a pas pu lire le HTML du message
// (« Bad Request: can't parse entities »).
func miseEnFormeRefusee(err error) bool {
	var e *erreurTelegram
	return errors.As(err, &e) && e.code == http.StatusBadRequest && strings.Contains(e.description, "can't parse entities")
}

// MaxBoutons : boutons « Acquitter » au plus sous un message.
const MaxBoutons = 8

// boutons : un bouton par alerte active déjà enregistrée (numéro connu),
// sauf dans un message de fin.
func boutons(m *Message, l i18n.Langue) []map[string]string {
	if m.Type == TypeResolution || m.Systeme != "" {
		return nil
	}
	var ligne []map[string]string
	for _, a := range m.Actives {
		if a.ID <= 0 || a.AcquitteePar != "" || len(ligne) == MaxBoutons {
			continue
		}
		texte := "✔ " + i18n.T(l, "Acquitter")
		if len(m.Actives) > 1 {
			texte = "✔ " + libelleL(l, a.Regle) + " " + a.Machine()
			if len(texte) > 40 {
				texte = texte[:40]
			}
		}
		ligne = append(ligne, map[string]string{"text": strings.ToValidUTF8(texte, ""), "callback_data": fmt.Sprintf("ack:%d", a.ID)})
	}
	return ligne
}

// clavierTelegram : une ligne de boutons par alerte (SPEC § 224.14) :
// « Acquitter » et « Silence 1 h » si les boutons sont permis, « Ouvrir »
// (lien vers la page de l'alerte) si l'adresse de l'interface est connue.
// avecLiens faux : sans les boutons lien (Telegram refuse certaines
// adresses, ex. une IP privée).
func clavierTelegram(m *Message, l i18n.Langue, acquitter bool, lien string, avecLiens bool) [][]map[string]string {
	lien = strings.TrimRight(lien, "/")
	avecLiens = avecLiens && (strings.HasPrefix(lien, "https://") || strings.HasPrefix(lien, "http://"))
	if !acquitter && !avecLiens {
		return nil
	}
	acq := boutons(m, l)
	var clavier [][]map[string]string
	for _, b := range acq {
		var id int64
		if _, err := fmt.Sscanf(b["callback_data"], "ack:%d", &id); err != nil {
			continue
		}
		var ligne []map[string]string
		if acquitter {
			sil := "🔕 " + i18n.T(l, "Silence 1 h")
			if len(m.Actives) > 1 {
				sil = "🔕 1 h"
			}
			ligne = append(ligne, b, map[string]string{"text": sil, "callback_data": fmt.Sprintf("sil:%d", id)})
		}
		if avecLiens {
			ouvrir := "↗ " + i18n.T(l, "Ouvrir")
			if !acquitter {
				ouvrir = "↗ " + strings.TrimPrefix(b["text"], "✔ ")
			}
			ligne = append(ligne, map[string]string{"text": ouvrir, "url": fmt.Sprintf("%s/alerts/%d", lien, id)})
		}
		clavier = append(clavier, ligne)
	}
	return clavier
}

// boutonLienRefuse : Telegram refuse l'adresse d'un bouton lien.
func boutonLienRefuse(err error) bool {
	var e *erreurTelegram
	return errors.As(err, &e) && e.code == http.StatusBadRequest && strings.Contains(strings.ToUpper(e.description), "BUTTON_URL")
}

func (t *telegram) Envoyer(ctx context.Context, m *Message, o Mise) error {
	o.HTML, o.Max = true, 4000 // limite Telegram : 4 096 caractères
	corps := map[string]any{"chat_id": t.chat, "text": Texte(m, o), "parse_mode": "HTML",
		"disable_notification": !m.Son || o.SansSon, "link_preview_options": map[string]bool{"is_disabled": true}}
	if c := clavierTelegram(m, o.Langue, t.acquitter, o.Lien, true); len(c) > 0 {
		corps["reply_markup"] = map[string]any{"inline_keyboard": c}
	}
	err := t.appel(ctx, "sendMessage", corps, nil)
	if boutonLienRefuse(err) {
		// Adresse refusée par Telegram (ex. IP privée) : renvoyé sans les
		// boutons lien plutôt que de perdre l'alerte (SPEC § 224.14).
		delete(corps, "reply_markup")
		if c := clavierTelegram(m, o.Langue, t.acquitter, o.Lien, false); len(c) > 0 {
			corps["reply_markup"] = map[string]any{"inline_keyboard": c}
		}
		err = t.appel(ctx, "sendMessage", corps, nil)
	}
	if miseEnFormeRefusee(err) {
		// HTML refusé (revue du 28/11, B6) : renvoyé une fois en texte brut,
		// sans parse_mode, plutôt que de perdre l'alerte.
		o.HTML = false
		corps["text"] = Texte(m, o)
		delete(corps, "parse_mode")
		err = t.appel(ctx, "sendMessage", corps, nil)
	}
	return err
}

// Verifier : getMe (aucun message ; détecte un blocage réseau ou un jeton révoqué).
func (t *telegram) Verifier(ctx context.Context) error { return t.appel(ctx, "getMe", nil, nil) }

// clicTelegram : un appui sur un bouton (seul type de mise à jour demandé :
// le bot ne lit jamais les messages du groupe).
type clicTelegram struct {
	UpdateID int64 `json:"update_id"`
	Callback *struct {
		ID   string `json:"id"`
		Data string `json:"data"`
		De   struct {
			ID       int64  `json:"id"`
			Username string `json:"username"`
			Prenom   string `json:"first_name"`
		} `json:"from"`
		Message *struct {
			ID   int64 `json:"message_id"`
			Chat struct {
				ID int64 `json:"id"`
			} `json:"chat"`
			// Clavier : boutons du message au moment de l'appui.
			Clavier struct {
				Lignes [][]map[string]any `json:"inline_keyboard"`
			} `json:"reply_markup"`
		} `json:"message"`
	} `json:"callback_query"`
}

// clics : appuis sur les boutons depuis offset (sans attente : timeout 0).
func (t *telegram) clics(ctx context.Context, offset int64) ([]clicTelegram, error) {
	var out []clicTelegram
	err := t.appel(ctx, "getUpdates", map[string]any{"offset": offset, "limit": 20, "timeout": 0,
		"allowed_updates": []string{"callback_query"}}, &out)
	return out, err
}

// repondreClic : petit message affiché à la personne qui a appuyé.
func (t *telegram) repondreClic(ctx context.Context, idClic, texte string) {
	_ = t.appel(ctx, "answerCallbackQuery", map[string]any{"callback_query_id": idClic, "text": texte}, nil)
}

// changerClavier : les boutons d'un message sont remplacés par ceux-ci.
func (t *telegram) changerClavier(ctx context.Context, chat, message int64, lignes [][]map[string]any) {
	if message != 0 {
		_ = t.appel(ctx, "editMessageReplyMarkup", map[string]any{"chat_id": chat, "message_id": message,
			"reply_markup": map[string]any{"inline_keyboard": lignes}}, nil)
	}
}

// clavierSans : le clavier sans les lignes des alertes traitées. Un message
// de groupe porte une ligne de boutons par alerte : les autres restent.
func clavierSans(lignes [][]map[string]any, traitees map[int64]bool) [][]map[string]any {
	out := [][]map[string]any{}
	for _, ligne := range lignes {
		if !slices.ContainsFunc(ligne, func(b map[string]any) bool {
			donnee, _ := b["callback_data"].(string)
			_, num, _ := strings.Cut(donnee, ":")
			id, err := strconv.ParseInt(num, 10, 64)
			return err == nil && traitees[id]
		}) {
			out = append(out, ligne)
		}
	}
	return out
}

// --- ntfy ----------------------------------------------------------------------------

type ntfy struct {
	url, jeton string
	client     *http.Client
}

func (n *ntfy) Nom() string { return NomNtfy }

func (n *ntfy) requete(ctx context.Context, methode, adresse string, corps io.Reader) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, methode, adresse, corps)
	if err != nil {
		return nil, errors.New("ntfy : requête impossible")
	}
	if n.jeton != "" {
		req.Header.Set("Authorization", "Bearer "+n.jeton)
	}
	return req, nil
}

func (n *ntfy) Envoyer(ctx context.Context, m *Message, o Mise) error {
	o.HTML, o.Max, o.TitreAPart = false, 4000, true
	req, err := n.requete(ctx, http.MethodPost, n.url, strings.NewReader(Texte(m, o)))
	if err != nil {
		return err
	}
	l, dp := o.Langue, deuxPoints(o.Langue)
	titre := "Mirador"
	if t := m.titreSite(l); t != "" {
		titre += dp + t
	} else if len(m.Actives) > 0 {
		titre += dp + libelleL(l, m.Actives[0].Regle) + " " + m.Actives[0].Machine()
	} else if len(m.Resolues) > 0 {
		titre += dp + i18n.Tf(l, "résolu %s", libelleL(l, m.Resolues[0].Regle))
	}
	if t := TitreModele(m, o); t != "" { // modèle de l'administrateur (SPEC § 82)
		titre = t
	}
	req.Header.Set("Title", mime.BEncoding.Encode("utf-8", titre))
	prio := map[string]string{alertes.Critique: "urgent", alertes.Avertissement: "default", alertes.Info: "low"}[m.Gravite]
	if !m.Son && prio == "urgent" {
		prio = "high"
	}
	if o.SansSon {
		prio = "low" // ni son ni vibration
	}
	req.Header.Set("Priority", prio)
	req.Header.Set("Tags", map[string]string{alertes.Critique: "rotating_light", alertes.Avertissement: "warning"}[m.Gravite])
	r, err := n.client.Do(req)
	if err != nil {
		return fmt.Errorf("ntfy injoignable : %w", sansSecret(err))
	}
	defer r.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, 64<<10))
	if r.StatusCode/100 != 2 {
		return fmt.Errorf("ntfy : HTTP %d", r.StatusCode)
	}
	return nil
}

// Verifier : /v1/health du serveur ntfy.
func (n *ntfy) Verifier(ctx context.Context) error {
	u, _ := url.Parse(n.url)
	req, err := n.requete(ctx, http.MethodGet, u.Scheme+"://"+u.Host+"/v1/health", nil)
	if err != nil {
		return err
	}
	r, err := n.client.Do(req)
	if err != nil {
		return fmt.Errorf("ntfy injoignable : %w", sansSecret(err))
	}
	defer r.Body.Close()
	var h struct {
		Healthy bool `json:"healthy"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&h); err != nil || !h.Healthy {
		return fmt.Errorf("ntfy : serveur pas en bonne santé (HTTP %d)", r.StatusCode)
	}
	return nil
}

// --- E-mail ---------------------------------------------------------------------------

type email struct {
	cfg   Email
	mdp   string
	prive bool
	// racines : autorités de certification ; nil : celles du système (tests).
	racines *x509.CertPool
}

func (e *email) Nom() string { return NomEmail }

// session ouvre une session SMTP chiffrée et authentifiée (30 s au plus).
func (e *email) session(ctx context.Context) (*smtp.Client, error) {
	hote, _, _ := net.SplitHostPort(e.cfg.Serveur)
	d := numeroteur(e.prive)
	conn, err := d.DialContext(ctx, "tcp", e.cfg.Serveur)
	if err != nil {
		return nil, fmt.Errorf("smtp injoignable : %w", err)
	}
	_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
	tc := &tls.Config{ServerName: hote, MinVersion: tls.VersionTLS12, RootCAs: e.racines}
	if e.cfg.Securite == "tls" {
		conn = tls.Client(conn, tc)
	}
	c, err := smtp.NewClient(conn, hote)
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("smtp : %w", err)
	}
	if e.cfg.Securite == "starttls" {
		if err := c.StartTLS(tc); err != nil {
			_ = c.Close()
			return nil, fmt.Errorf("smtp starttls : %w", err)
		}
	}
	if e.cfg.Utilisateur != "" {
		if err := c.Auth(smtp.PlainAuth("", e.cfg.Utilisateur, e.mdp, hote)); err != nil {
			_ = c.Close()
			return nil, errors.New("smtp : authentification refusée")
		}
	}
	return c, nil
}

// sujetMail : sujet d'un mail sans modèle.
func sujetMail(m *Message, l i18n.Langue) string {
	sujet := "[Mirador] "
	if t := m.titreSite(l); t != "" {
		sujet += t
	} else if len(m.Actives) > 0 {
		sujet += m.Actives[0].Gravite + " " + libelleL(l, m.Actives[0].Regle) + " " + m.Actives[0].Machine()
	} else if len(m.Resolues) > 0 {
		sujet += i18n.Tf(l, "résolu %s", libelleL(l, m.Resolues[0].Regle)) + " " + m.Resolues[0].Machine()
	} else { // message de Mirador lui-même : sa première ligne
		t, _, _ := strings.Cut(strings.TrimSpace(m.Systeme), "\n")
		if r := []rune(t); len(r) > 120 {
			t = string(r[:119]) + "…"
		}
		sujet += strings.TrimSpace(t)
	}
	return sujet
}

func (e *email) Envoyer(ctx context.Context, m *Message, o Mise) error {
	o.HTML, o.Max = false, 64<<10
	c, err := e.session(ctx)
	if err != nil {
		return err
	}
	defer c.Close()
	de, _ := mail.ParseAddress(e.cfg.De)
	if err := c.Mail(de.Address); err != nil {
		return fmt.Errorf("smtp MAIL : %w", err)
	}
	// Une adresse refusée (boîte supprimée…) ne prive pas les autres du
	// message : échec seulement si aucune n'est acceptée (revue du 25/12).
	var a, refusees []string
	for _, x := range e.cfg.A {
		ad, _ := mail.ParseAddress(x)
		if errR := c.Rcpt(ad.Address); errR != nil {
			err = fmt.Errorf("smtp RCPT : %w", errR)
			refusees = append(refusees, ad.Address)
			continue
		}
		a = append(a, ad.String())
	}
	if len(a) == 0 {
		return err
	}
	sujet := sujetMail(m, o.Langue)
	hote, _, _ := net.SplitHostPort(e.cfg.Serveur)
	w, err := c.Data()
	if err != nil {
		return fmt.Errorf("smtp DATA : %w", err)
	}
	o.TitreAPart = true
	if t := TitreModele(m, o); t != "" { // modèle de l'administrateur (SPEC § 82)
		sujet = t
	}
	ecrireMail(w, de.String(), a, hote, sujet, Texte(m, o), m.Le) // erreur : rendue par w.Close
	if err := w.Close(); err != nil {
		return fmt.Errorf("smtp : message refusé : %w", err)
	}
	// Message accepté : une erreur au moment de se dire au revoir (serveur qui
	// coupe) ne compte pas, sinon il partait une deuxième fois.
	_ = c.Quit()
	if len(refusees) > 0 {
		return &envoiPartiel{"mail parti, sauf pour : " + strings.Join(refusees, ", ")}
	}
	return nil
}

// ecrireMail : en-têtes et corps.
func ecrireMail(w io.Writer, de string, a []string, hote, sujet, corps string, le time.Time) {
	id := make([]byte, 12)
	_, _ = rand.Read(id)
	fmt.Fprintf(w, "From: %s\r\nTo: %s\r\nSubject: %s\r\nDate: %s\r\nMessage-ID: <%s@%s>\r\nMIME-Version: 1.0\r\n"+
		"Content-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n",
		de, strings.Join(a, ", "), mime.QEncoding.Encode("utf-8", sujet), le.Format(time.RFC1123Z), hex.EncodeToString(id), hote)
	// Lignes de 76 caractères au plus : au-delà de 998, des serveurs de mail
	// refusent le message ou le coupent au milieu d'un mot (SPEC § 625).
	q := quotedprintable.NewWriter(w)
	_, _ = io.WriteString(q, strings.ReplaceAll(corps, "\n", "\r\n")+"\r\n")
	_ = q.Close()
}

// Verifier : connexion, chiffrement, authentification, sans message.
func (e *email) Verifier(ctx context.Context) error {
	c, err := e.session(ctx)
	if err != nil {
		return err
	}
	defer c.Close()
	_ = c.Quit() // session ouverte et authentifiée : le canal marche
	return nil
}

// --- Fabrication à partir des réglages ------------------------------------------------

// fabriquer : canaux actifs, secrets déchiffrés (jamais gardés ailleurs qu'ici,
// en mémoire). Un canal qui ne peut pas être fait n'empêche pas les autres :
// ils sont rendus, avec une erreursCanaux qui nomme les canaux écartés
// (SPEC § 181 (revue du 10/12)).
func fabriquer(c *Canaux, cle []byte) (map[string]Canal, error) {
	out := map[string]Canal{}
	ec := erreursCanaux{}
	for _, nom := range nomsCanauxControles {
		if !c.configure(nom) {
			continue
		}
		canal, err := fabriquerCanal(c, nom, cle)
		if err != nil {
			ec[nom] = err
			continue
		}
		out[nom] = canal
	}
	if len(ec) > 0 {
		return out, ec
	}
	return out, nil
}

// fabriquerCanal : un canal actif. Secrets déchiffrés, puis le même
// contrôle que la validation ; la connexion (Olvid) n'est ouverte qu'en
// dernier, quand tout est bon : rien à fermer en cas d'erreur.
func fabriquerCanal(c *Canaux, nom string, cle []byte) (Canal, error) {
	clairs := map[string]string{}
	dechiffrer := func(ou, usage, chiffre, quoi string, facultatif bool) error {
		if facultatif && chiffre == "" {
			return nil
		}
		v, err := secrets.Dechiffrer(cle, usage, chiffre)
		if err != nil {
			return fmt.Errorf("%s : %w", quoi, err)
		}
		clairs[ou] = v
		return nil
	}
	var err error
	switch nom {
	case NomTelegram:
		err = dechiffrer(nom, usageTelegram, c.Telegram.Jeton, "telegram.jeton", false)
	case NomNtfy:
		err = dechiffrer(nom, usageNtfy, c.Ntfy.Jeton, "ntfy.jeton", true)
	case NomEmail:
		err = dechiffrer(nom, usageEmail, c.Email.MotDePasse, "email.mot_de_passe", true)
	case NomOlvid:
		err = dechiffrer(nom, usageOlvid, c.Olvid.Cle, "olvid.cle", false)
	case NomWebhook:
		err = errors.Join(dechiffrer(nom, usageWebhookURL, c.Webhook.URL, "webhook.url", false),
			dechiffrer(nom+".secret", usageWebhookSecret, c.Webhook.Secret, "webhook.secret", true))
	}
	if err != nil {
		return nil, err
	}
	if err := c.controler(nom, clairs); err != nil {
		return nil, err
	}
	switch nom {
	case NomTelegram:
		t := c.Telegram
		// Adresse de l'API figée dans le code : pas de risque SSRF ici.
		return &telegram{api: APITelegram, jeton: clairs[nom], chat: t.Chat, acquitter: t.Acquitter, client: clientHTTP(c.ReseauPrive)}, nil
	case NomNtfy:
		return &ntfy{url: c.Ntfy.URL, jeton: clairs[nom], client: clientHTTP(c.ReseauPrive)}, nil
	case NomEmail:
		return &email{cfg: *c.Email, mdp: clairs[nom], prive: c.ReseauPrive}, nil
	case NomOlvid:
		// Olvid : daemon sur le réseau Docker interne (adresse privée,
		// vérifiée par le contrôle) ; jamais exposé.
		o, err := nouvelOlvid(*c.Olvid, clairs[nom])
		if err != nil {
			return nil, err
		}
		return o, nil
	case NomWebhook:
		w := c.Webhook
		prive := c.ReseauPrive || w.ReseauPrive
		return &webhook{url: clairs[nom], format: w.Format, secret: clairs[nom+".secret"], client: clientHTTP(prive), prive: prive}, nil
	}
	return nil, fmt.Errorf("canal %q inconnu", nom)
}
