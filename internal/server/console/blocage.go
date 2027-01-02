// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/netip"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	scriptblocage "mirador-stack/deploy/blocage"
	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/geoip"
	"mirador-stack/internal/server/web"
)

// Liste de blocage (demande du 27/11, maquette validée) : mirador PUBLIE la
// liste des adresses insistantes ; OPNsense (alias « URL Table ») et les VPS
// (script mirador-blocage, installé par l'utilisateur) viennent la lire.
// mirador ne modifie jamais un pare-feu (SPEC § 136). Désactivée par défaut ;
// l'adresse de lecture porte un jeton (144 bits, gardé haché, montré une
// seule fois). Jamais dans la liste : LAN, adresses des machines, adresses
// autorisées de l'interface, adresses SSH « connues », résolveurs DNS publics
// courants, liste de l'utilisateur.
//
// Confirmation (SPEC § 303) : un paquet bloqué ne prouve pas son expéditeur
// (adresse source facile à inventer). Par défaut, mirador propose donc les
// adresses et un administrateur les confirme (7 jours chacune, comme un ajout
// à la main). Publier sans confirmation est un choix explicite (Auto).

const (
	cleBlocage        = "flux.blocage"
	maxBlocage        = 2000
	gardeListeBlocage = 10 * time.Minute
	maxProposees      = 100 // adresses à confirmer montrées sur la carte
)

// resolveursPublics : Cloudflare, Google et Quad9. Les bloquer couperait la
// résolution de noms d'un VPS.
var resolveursPublics = map[netip.Addr]bool{
	netip.MustParseAddr("1.1.1.1"): true, netip.MustParseAddr("1.0.0.1"): true,
	netip.MustParseAddr("2606:4700:4700::1111"): true, netip.MustParseAddr("2606:4700:4700::1001"): true,
	netip.MustParseAddr("8.8.8.8"): true, netip.MustParseAddr("8.8.4.4"): true,
	netip.MustParseAddr("2001:4860:4860::8888"): true, netip.MustParseAddr("2001:4860:4860::8844"): true,
	netip.MustParseAddr("9.9.9.9"): true, netip.MustParseAddr("149.112.112.112"): true,
	netip.MustParseAddr("2620:fe::fe"): true, netip.MustParseAddr("2620:fe::9"): true,
}

// ReglageBlocage : réglage de la liste.
type ReglageBlocage struct {
	Actif       bool   `json:"actif"`
	Auto        bool   `json:"auto"`             // publier sans confirmation (SPEC § 303)
	MinPareFeux int    `json:"min_pare_feux"`    // vue par N pare-feu ou plus
	MinBlocages int    `json:"min_blocages"`     // ou bloquée N fois ou plus sur la période
	MinSSH      int    `json:"min_ssh"`          // ou N connexions SSH ratées ou plus (0 : non, SPEC § 328)
	MinMail     int    `json:"min_mail"`         // ou N mots de passe de messagerie refusés ou plus (0 : non, SPEC § 485)
	Jours       int    `json:"jours"`            // période (1 à 7 : adresses gardées 7 jours)
	Exclus      string `json:"exclus"`           // adresses ou préfixes jamais bloqués (un par ligne)
	Hetrix      bool   `json:"hetrix,omitempty"` // sondes HetrixTools jamais bloquées (SPEC § 329)
	Jeton       string `json:"jeton"`            // empreinte SHA-256 (hex) ; vide : pas encore créé
	// Ajouts : adresses ajoutées à la main (page Trafic web › Requêtes HTTP,
	// SPEC § 219.17), 7 jours chacune, 500 au plus.
	Ajouts []AjoutBlocage `json:"ajouts,omitempty"`
	// Plages : réseaux confirmés, 7 jours chacun (SPEC § 325). À part : un
	// serveur plus ancien ne les lit pas et garde le reste du réglage.
	Plages []AjoutBlocage `json:"plages,omitempty"`
	// Passees : blocages déjà confirmés, pour allonger ceux qui reviennent
	// (SPEC § 326). Pas dans l'audit.
	Passees map[string]PasseeBlocage `json:"passees,omitempty"`
}

// AjoutBlocage : une adresse ajoutée à la main à la liste de blocage.
type AjoutBlocage struct {
	IP    string `json:"ip"`
	Jusqu int64  `json:"jusqu"` // fin (Unix)
	Par   string `json:"par"`   // compte qui l'a ajoutée
	// Depuis : début du blocage (Unix), pour les alertes (SPEC § 609). 0 :
	// bloquée avant la 0.64.0, début inconnu.
	Depuis int64 `json:"depuis,omitempty"`
}

const maxAjoutsBlocage = 500 // adresses confirmées ou ajoutées à la main

func blocageDefaut() ReglageBlocage {
	return ReglageBlocage{MinPareFeux: 2, MinBlocages: 500, MinSSH: 20, MinMail: 20, Jours: 7}
}

func (r ReglageBlocage) valider() error {
	var errs []error
	if r.MinPareFeux < 1 || r.MinPareFeux > 50 {
		errs = append(errs, errors.New("pare-feu : 1 à 50"))
	}
	if r.MinBlocages < 10 || r.MinBlocages > 10_000_000 {
		errs = append(errs, errors.New("blocages : 10 au moins"))
	}
	if r.MinSSH != 0 && (r.MinSSH < 5 || r.MinSSH > 1_000_000) {
		errs = append(errs, errors.New("connexions SSH ratées : 5 au moins, ou 0 pour ne pas les compter"))
	}
	if r.MinMail != 0 && (r.MinMail < 5 || r.MinMail > 1_000_000) {
		errs = append(errs, errors.New("mots de passe de messagerie refusés : 5 au moins, ou 0 pour ne pas les compter"))
	}
	if r.Jours < 1 || r.Jours > 7 {
		errs = append(errs, errors.New("période : 1 à 7 jours (adresses gardées 7 jours)"))
	}
	if len(r.Ajouts) > maxAjoutsBlocage {
		errs = append(errs, errors.New("adresses ajoutées à la main : 500 au plus"))
	}
	for _, a := range r.Ajouts {
		if _, err := netip.ParseAddr(a.IP); err != nil || len(a.Par) > 200 {
			errs = append(errs, errors.New("adresse ajoutée illisible"))
			break
		}
	}
	if len(r.Plages) > maxPlages {
		errs = append(errs, errors.New("plages : 100 au plus"))
	}
	for _, p := range r.Plages {
		if _, err := lirePlage(p.IP); err != nil || len(p.Par) > 200 {
			errs = append(errs, errors.New("plage ajoutée illisible"))
			break
		}
	}
	if len(r.Exclus) > 4096 {
		errs = append(errs, errors.New("adresses jamais bloquées : 4 Ko au plus"))
	} else if _, err := lireExclus(r.Exclus); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

func (c *Console) lireBlocage(ctx context.Context) ReglageBlocage {
	r, err := c.lireBlocageSur(ctx)
	noterLecture(ctx, err)
	if err != nil {
		return blocageDefaut()
	}
	return r
}

// lireBlocageSur : comme lireBlocage, mais une lecture ratée ou un réglage
// illisible se voit. À utiliser avant d'écrire : sinon les réglages par défaut
// remplaceraient toute la liste (adresses confirmées, protégées, jeton).
func (c *Console) lireBlocageSur(ctx context.Context) (ReglageBlocage, error) {
	r := blocageDefaut()
	ok, err := lireJSONReglage(ctx, c.db, cleBlocage, &r)
	if ok && err == nil {
		err = r.valider()
	}
	if err != nil {
		return r, fmt.Errorf("réglage de la liste de blocage illisible, rien n'est changé : %w", err)
	}
	return r, nil
}

func (c *Console) ecrireBlocage(ctx context.Context, r ReglageBlocage, qui, action, ip string, t time.Time) error {
	if err := r.valider(); err != nil {
		return err
	}
	brut, _ := json.Marshal(r)
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // sans effet après Commit
	if _, err := tx.ExecContext(ctx, `INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, ?, ?, ?)
		ON CONFLICT(cle) DO UPDATE SET valeur = excluded.valeur, modifie_le = excluded.modifie_le, modifie_par = excluded.modifie_par`,
		cleBlocage, string(brut), t.Unix(), qui); err != nil {
		return err
	}
	r.Jeton, r.Passees = "", nil // jamais dans l'audit
	audit, _ := json.Marshal(r)
	if err := Auditer(ctx, tx, qui, action, "", "", string(audit), ip, t); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	c.blocage.oublier()
	return nil
}

// nouveauJetonBlocage : jeton (montré une fois) et son empreinte.
func nouveauJetonBlocage() (jeton, empreinte string, err error) {
	b := make([]byte, 18)
	if _, err := rand.Read(b); err != nil {
		return "", "", err
	}
	jeton = base64.RawURLEncoding.EncodeToString(b)
	e := sha256.Sum256([]byte(jeton))
	return jeton, hex.EncodeToString(e[:]), nil
}

// cacheBlocage : liste calculée gardée 10 min (OPNsense et chaque VPS la
// relisent souvent).
type cacheBlocage struct {
	mu     sync.Mutex
	expire time.Time
	liste  listeCalculee
	bonne  bool // liste calculée avec les réglages actuels
	// auto : adresses publiées sans confirmation → première fois vue dans la
	// liste (Unix ; 0 : déjà là au démarrage). Voir blocage_alertes.go.
	auto map[string]int64
}

// listeCalculee : adresses publiées (triées), écartées (jamais bloquées) et
// proposées (à confirmer, les plus bloquées d'abord).
type listeCalculee struct {
	Publiees  []string
	Ecartees  int
	Proposees []adresseProposee
	// Plages publiées et à confirmer (SPEC § 325).
	Plages          []netip.Prefix
	PlagesProposees []plageProposee
}

// adresseProposee : une adresse insistante qui attend une confirmation.
type adresseProposee struct {
	IP       string
	PareFeux int
	N        int
	SSH      int // connexions SSH ratées (SPEC § 328)
	Mail     int // mots de passe de messagerie refusés (SPEC § 485)
	// Boite : ouverte avec succès depuis ce réseau (administrateurs seulement).
	Boite string
	// Machine : une machine dit que cette adresse est à elle, sans que le
	// serveur l'ait vue s'en servir. Toujours à confirmer (SPEC § 319).
	Machine string
	// Pour l'affichage seulement : pays (code), hébergeur, blocages passés.
	Pays   string
	Reseau geoip.Reseau
	Deja   int
	Part   int // barre : part du plus bloqué, 1 à 100 (SPEC § 455)
	// Reussie : une connexion SSH a réussi depuis cette adresse, sur cette
	// machine (administrateurs seulement).
	Reussie string
}

func (k *cacheBlocage) oublier() {
	k.mu.Lock()
	k.expire, k.bonne = time.Time{}, false
	k.mu.Unlock()
}

// listeBlocage : adresses à bloquer maintenant, et celles à confirmer. Le
// calcul ne s'arrête pas avec la page qui l'a demandé, et une lecture ratée
// n'est jamais gardée (SPEC § 317) : la liste précédente reste servie, sinon
// une erreur est rendue (les pare-feu gardent alors leurs adresses).
func (c *Console) listeBlocage(ctx context.Context, t time.Time) (listeCalculee, error) {
	c.blocage.mu.Lock()
	defer c.blocage.mu.Unlock()
	if t.Before(c.blocage.expire) {
		return c.blocage.liste, nil
	}
	ctx, fin := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer fin()
	// Relu ici : un clic a pu changer le réglage depuis la lecture de
	// l'appelant, et la liste d'avant serait gardée 10 min.
	r, err := c.lireBlocageSur(ctx)
	var l listeCalculee
	if err == nil {
		l, err = c.calculerBlocage(ctx, r, t)
	}
	if err == nil {
		c.blocage.suivreAuto(r, l, t)
	}
	if err != nil {
		c.journal.Warn("liste de blocage", "erreur", err)
		if c.blocage.bonne {
			return c.blocage.liste, nil
		}
		return listeCalculee{}, err
	}
	c.blocage.liste, c.blocage.expire, c.blocage.bonne = l, t.Add(gardeListeBlocage), true
	return l, nil
}

func (c *Console) calculerBlocage(ctx context.Context, r ReglageBlocage, t time.Time) (listeCalculee, error) {
	var noms []adresseProposee
	// Ajouts à la main et confirmées, encore valables (SPEC § 219.17), en premier.
	for _, a := range r.Ajouts {
		if a.Jusqu > t.Unix() {
			noms = append(noms, adresseProposee{IP: a.IP})
		}
	}
	sures := len(noms)
	// Connexions SSH ratées (SPEC § 328). Vues seulement là : en premier,
	// l'adresse d'une connexion TCP ne s'invente pas. Jamais publiées sans
	// confirmation : la ligne vient d'un journal.
	debut := t.Add(-time.Duration(r.Jours) * unJour)
	ssh := map[string]int{}
	mail, err := c.insistantsMail(ctx, debut, r.MinMail)
	if err != nil {
		return listeCalculee{}, err
	}
	var journaux []adresseProposee // vues dans les journaux seulement
	if c.opt.Flux != nil && c.opt.Flux.SSH != nil && r.MinSSH > 0 {
		cs, err := c.opt.Flux.SSH.Insistantes(ctx, debut, r.MinSSH, maxBlocage, "")
		if err != nil {
			return listeCalculee{}, err
		}
		for _, x := range cs {
			ssh[x.IP] = x.N
			journaux = append(journaux, adresseProposee{IP: x.IP, SSH: x.N, Mail: mail[x.IP]})
		}
	}
	for ip, n := range mail {
		if ssh[ip] == 0 {
			journaux = append(journaux, adresseProposee{IP: ip, Mail: n})
		}
	}
	slices.SortFunc(journaux, func(a, b adresseProposee) int {
		return cmp.Or(cmp.Compare(b.SSH+b.Mail, a.SSH+a.Mail), cmp.Compare(a.IP, b.IP))
	})
	noms = append(noms, journaux...)
	if c.opt.Flux != nil && c.opt.Flux.Entrants != nil {
		cs, err := c.opt.Flux.Entrants.Insistantes(ctx, debut, t, r.MinPareFeux, r.MinBlocages, maxBlocage+500)
		if err != nil {
			return listeCalculee{}, err
		}
		for _, x := range cs {
			n := adresseProposee{IP: x.Nom, PareFeux: x.PareFeux, N: int(x.N), SSH: ssh[x.Nom], Mail: mail[x.Nom]}
			if n.SSH+n.Mail > 0 { // vue des deux côtés : une seule ligne, celle des pare-feu
				noms = slices.DeleteFunc(noms, func(y adresseProposee) bool { return y.IP == x.Nom && y.SSH+y.Mail > 0 })
			}
			noms = append(noms, n)
		}
	}
	if len(noms) == 0 && len(r.Plages) == 0 {
		return listeCalculee{}, nil
	}
	garde, err := c.jamaisBloquees(ctx, r, t)
	if err != nil {
		return listeCalculee{}, err
	}
	ips := make([]string, len(noms))
	for i, x := range noms {
		ips[i] = x.IP
	}
	boites, err := c.reseauxUtilisateurs(ctx, ips)
	if err != nil {
		return listeCalculee{}, err
	}
	var out listeCalculee
	out.Plages, out.Ecartees = plagesValables(r, garde, t)
	reseaux := comptePlages{}
	vues := map[netip.Addr]bool{}
	for i, x := range noms {
		a, err := netip.ParseAddr(x.IP)
		// Adresse avec zone (« 2a00::1%x ») : jamais publiée, une seule ferait
		// refuser toute la liste par mirador-blocage.
		if err != nil || a.Zone() != "" {
			continue
		}
		a = a.Unmap()
		if vues[a] {
			continue
		}
		vues[a] = true
		if garde.jamais(a) {
			out.Ecartees++
			continue
		}
		if slices.ContainsFunc(out.Plages, func(p netip.Prefix) bool { return p.Contains(a) }) {
			continue // déjà dans une plage publiée
		}
		x.Boite = boites[x.IP]
		if i >= sures && x.Boite != "" && x.N+x.SSH == 0 {
			continue // un de vos utilisateurs se trompe de mot de passe
		}
		reseaux.noter(a, x)
		x.IP, x.Machine = a.String(), garde.annoncees[a]
		switch {
		case i >= sures && (!r.Auto || x.Machine != "" || x.Boite != "" || x.PareFeux == 0):
			// Vues dans les journaux seulement : la moitié des places au plus.
			if place := maxProposees; len(out.Proposees) < place && (x.PareFeux > 0 || len(out.Proposees) < place/2) {
				out.Proposees = append(out.Proposees, x)
			}
		case len(out.Publiees) < maxBlocage:
			out.Publiees = append(out.Publiees, x.IP)
		}
	}
	sort.Strings(out.Publiees)
	out.PlagesProposees = reseaux.proposees(garde)
	return out, nil
}

// gardeBlocage : ce qui ne se bloque pas.
type gardeBlocage struct {
	jamais func(netip.Addr) bool
	// annoncees : adresses publiques qu'une machine dit avoir, mais que le
	// serveur n'a pas vues : ni bloquées toutes seules, ni protégées d'un
	// blocage fait à la main.
	annoncees map[netip.Addr]string
	// touche : au moins une adresse protégée dans ce réseau.
	touche func(netip.Prefix) bool
	// mirador : adresses de ce serveur, protégées elles aussi (SPEC § 625).
	mirador []netip.Addr
}

// jamaisBloquees : LAN, adresses des machines (celles d'où elles parlent au
// serveur, et leur /64 en IPv6), adresses autorisées de l'interface, adresses SSH connues, liste de
// l'utilisateur, et Mirador lui-même. Une lecture ratée est une erreur : sans ces adresses, une
// machine du parc pourrait se retrouver bloquée.
func (c *Console) jamaisBloquees(ctx context.Context, r ReglageBlocage, t time.Time) (*gardeBlocage, error) {
	annoncees := map[netip.Addr]string{}
	prefixes, err := c.adressesVues(ctx)
	if err != nil {
		return nil, err
	}
	exclus, err := lireExclus(r.Exclus)
	if err != nil {
		return nil, err // illisible : pas de liste, plutôt qu'une adresse à soi bloquée
	}
	prefixes = append(prefixes, exclus...)
	prefixes = append(prefixes, c.securite.Load().prefixes()...)
	mirador := c.adressesMirador.toutes()
	for _, a := range mirador {
		prefixes = append(prefixes, netip.PrefixFrom(a, a.BitLen()))
	}
	if r.Hetrix {
		l, err := c.hetrix(ctx)
		if err != nil {
			return nil, err
		}
		for _, a := range l.IPs {
			prefixes = append(prefixes, netip.PrefixFrom(a, a.BitLen()))
		}
	}
	if c.lecteur != nil {
		es, err := c.instantParc(ctx, `max by (instance, adresse) (last_over_time(mirador_adresse_info[1h]))`, t)
		if err != nil {
			return nil, err
		}
		for _, e := range es {
			if a, err := netip.ParseAddr(e.Etiquettes.Get("adresse")); err == nil {
				annoncees[a.Unmap().WithZone("")] = e.Etiquettes.Get("instance")
			}
		}
	}
	// Adresses SSH connues (toutes, quelle que soit la machine).
	cs, err := flotte.ListerSSHConnues(ctx, c.db)
	if err != nil {
		return nil, err
	}
	for _, x := range cs {
		prefixes = append(prefixes, x.Prefixe)
	}
	jamais := func(a netip.Addr) bool {
		if flotte.AdresseLocale(a) || resolveursPublics[a] {
			return true
		}
		for _, p := range prefixes {
			if p.Contains(a) {
				return true
			}
		}
		return false
	}
	touche := func(r netip.Prefix) bool {
		// Traduction IPv6 → IPv4 : tout l'Internet IPv4 tient dans ce réseau.
		if flotte.AdresseLocale(r.Addr()) || r.Contains(netip.MustParseAddr("64:ff9b::")) {
			return true
		}
		for a := range resolveursPublics {
			if r.Contains(a) {
				return true
			}
		}
		return slices.ContainsFunc(prefixes, r.Overlaps)
	}
	return &gardeBlocage{jamais: jamais, touche: touche, annoncees: annoncees, mirador: mirador}, nil
}

// adressesVues : adresses d'où les machines approuvées parlent au serveur.
func (c *Console) adressesVues(ctx context.Context) ([]netip.Prefix, error) {
	ms, err := c.adressesMachines(ctx)
	out := make([]netip.Prefix, 0, len(ms))
	for _, m := range ms {
		out = append(out, m.Prefixe)
	}
	return out, err
}

func (c *Console) adressesMachines(ctx context.Context) ([]adresseConnue, error) {
	rows, err := c.db.QueryContext(ctx, `SELECT nom, derniere_ip, ip_enrolement FROM machines WHERE statut = 'approuvee' ORDER BY nom`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []adresseConnue
	for rows.Next() {
		var nom string
		var ips [2]string
		if err := rows.Scan(&nom, &ips[0], &ips[1]); err != nil {
			return nil, err
		}
		for _, ip := range ips {
			a, err := netip.ParseAddr(ip)
			if err != nil {
				continue
			}
			a = a.Unmap()
			bits := 32
			if a.Is6() {
				bits = 64
			}
			if p, err := a.Prefix(bits); err == nil {
				out = append(out, adresseConnue{nom, p})
			}
		}
	}
	return out, rows.Err()
}

// servirBlocage : /blocklist/<jeton>.txt (liste) et /blocklist/install.sh
// (script, public, sans secret) ; avant la liste d'adresses autorisées de
// l'interface (un VPS ou OPNsense n'y est pas forcément), sans session.
// Même chose sur l'adresse des agents, sous /api/agent/ (SPEC § 324) : ce
// chemin passe déjà les proxys inverses, sans page de connexion.
func (c *Console) ServirBlocage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "méthode refusée", http.StatusMethodNotAllowed)
		return
	}
	t := c.maintenant()
	ip := web.AdresseClient(r).String()
	if !c.lecturesBlocage.permis(cleLimite(web.AdresseClient(r)), t) {
		http.Error(w, "trop d'appels", http.StatusTooManyRequests)
		return
	}
	nom := strings.TrimPrefix(strings.TrimPrefix(r.URL.Path, "/api/agent"), "/blocklist/")
	if nom == "install.sh" {
		w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="mirador-blocage.sh"`)
		_, _ = w.Write(scriptblocage.Script)
		return
	}
	jeton, ok := strings.CutSuffix(nom, ".txt")
	reg, err := c.lireBlocageSur(r.Context())
	if err != nil { // pas « jeton inconnu » : les pare-feu gardent leurs adresses
		c.journal.Warn("liste de blocage", "erreur", err)
		http.Error(w, "liste indisponible pour le moment", http.StatusServiceUnavailable)
		return
	}
	e := sha256.Sum256([]byte(jeton))
	if !ok || !reg.Actif || reg.Jeton == "" || subtle.ConstantTimeCompare([]byte(hex.EncodeToString(e[:])), []byte(reg.Jeton)) != 1 {
		c.journal.Warn("liste de blocage : jeton inconnu ou liste désactivée", "ip", ip)
		http.NotFound(w, r)
		return
	}
	liste, err := c.listeBlocage(r.Context(), t)
	if err != nil {
		http.Error(w, "liste indisponible pour le moment", http.StatusServiceUnavailable)
		return
	}
	c.noterLecteur(r, t)
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	lignes := lignesBlocage(liste, r.URL.Query().Get("plages") == "1")
	// Nombre de lignes : le script n'accepte une liste vide que si cet en-tête
	// dit 0 (un proxy peut rendre une réponse vide à la place de mirador). Rien
	// dans le contenu : OPNsense et les anciens scripts le lisent ligne à ligne.
	w.Header().Set("X-Mirador-Blocage", strconv.Itoa(strings.Count(lignes, "\n")))
	_, _ = w.Write([]byte(lignes))
}

// donneesJetonBlocage : page montrée une seule fois après la création du jeton.
type donneesJetonBlocage struct {
	URL, Script string
}

// postBlocage : réglages (code 2FA pour activer ou créer le jeton : la
// liste devient lisible de l'extérieur).
func (c *Console) postBlocage(q *req) {
	ctx := q.r.Context()
	f := champs{q}
	vers := "/blocked-flows?vue=blocage"
	// Retour sur la page d'où l'on vient : Trafic web › Requêtes HTTP (SPEC
	// § 219.17) page d'une adresse (SPEC § 349)
	// ou Cybersécurité (SPEC § 350, avec ses filtres).
	if x := q.r.PostFormValue("retour"); (strings.HasPrefix(x, "/web-traffic/requests") || strings.HasPrefix(x, "/address?")) && !strings.ContainsAny(x, "\\\r\n") {
		vers = x
	}
	if x, ok := retourAttaques(q.r.PostFormValue("retour")); ok { // SPEC § 516
		vers = x
	}
	if f.texte("action") == "oublier_lecteur" {
		c.oublierLecteurs(ctx, f.texte("lecteur"), q.t)
		c.retour(q, vers, nil, "lecteur plus suivi (il revient s'il relit la liste)")
		return
	}
	// Lecture, changement puis écriture : un clic à la fois (deux à la fois, le
	// second effaçait le premier), et rien n'est écrit si la lecture a échoué.
	c.verrouBlocage.Lock()
	finir := sync.OnceFunc(c.verrouBlocage.Unlock)
	defer finir()
	r, err := c.lireBlocageSur(ctx)
	if err != nil {
		c.retour(q, vers, err, "")
		return
	}
	switch f.texte("action") {
	case "reglages":
		n := r
		var errs []error
		n.Actif, n.Auto, n.Hetrix = f.coche("actif"), f.coche("auto"), f.coche("hetrix")
		n.MinPareFeux, n.MinBlocages, n.Jours = f.entier("min_pare_feux", &errs), f.entier("min_blocages", &errs), f.entier("jours", &errs)
		if q.r.PostForm.Has("min_ssh") {
			n.MinSSH = f.entier("min_ssh", &errs)
		}
		if q.r.PostForm.Has("min_mail") {
			n.MinMail = f.entier("min_mail", &errs)
		}
		if len(errs) > 0 {
			c.retour(q, vers, errors.Join(errs...), "")
			return
		}
		n.Exclus = strings.TrimSpace(strings.ReplaceAll(q.r.PostFormValue("exclus"), "\r\n", "\n"))
		if n.Actif && (!r.Actif || n.Auto && !r.Auto) {
			if err := c.verifierCode(q); err != nil {
				c.retour(q, vers, err, "")
				return
			}
		}
		err := c.ecrireBlocage(ctx, n, q.qui(), "blocage_reglages", q.ip.String(), q.t)
		if err == nil && n.Actif && n.Hetrix && !(r.Actif && r.Hetrix) {
			c.demanderHetrix()
		}
		ok := "liste de blocage désactivée"
		if n.Actif {
			ok = "liste de blocage enregistrée"
			if err == nil && !r.Actif && c.opt.Reseaux != nil && c.GeoIPActive() {
				c.opt.Reseaux.Demander() // noms des hébergeurs, dans la minute
			}
			if n.Jeton == "" {
				ok += " : créer l'adresse de lecture (bouton « Créer l'adresse de lecture »)"
			}
		}
		c.retour(q, vers, err, ok)
	case "jeton":
		if err := c.verifierCode(q); err != nil {
			c.retour(q, vers, err, "")
			return
		}
		jeton, empreinte, err := nouveauJetonBlocage()
		if err == nil {
			r.Jeton = empreinte
			err = c.ecrireBlocage(ctx, r, q.qui(), "blocage_jeton", q.ip.String(), q.t)
		}
		if err != nil {
			c.retour(q, vers, err, "")
			return
		}
		finir() // la page peut partir lentement
		c.oublierLecteurs(ctx, "", q.t)
		base, _ := c.baseBlocage(q)
		c.rendre(q, "blocage-jeton", "Liste de blocage", "tableaux", donneesJetonBlocage{URL: base + "/blocklist/" + jeton + ".txt", Script: base + "/blocklist/install.sh"})
	case "ajouter":
		if !r.Actif {
			c.retour(q, vers, errors.New("liste de blocage désactivée (Flux bloqués › Liste de blocage)"), "")
			return
		}
		a, err := c.adresseAjoutable(q, r, q.r.PostFormValue("ip"))
		if err == nil {
			err = c.refuserUtilisateurs(q, []string{a.String()})
		}
		if err == nil {
			err = r.bloquer(&r.Ajouts, a.String(), q.qui(), "auto", q.t, maxAjoutsBlocage)
		}
		if err == nil {
			err = c.ecrireBlocage(ctx, r, q.qui(), "blocage_ajout", q.ip.String(), q.t)
		}
		if err == nil {
			c.fermerBloquees(ctx, q.t)
		}
		c.retour(q, vers, err, "adresse ajoutée à la liste de blocage (lue par OPNsense et les VPS à leur prochain passage)")
	case "confirmer":
		// Adresses proposées, cochées sur la carte (SPEC § 303).
		if !r.Actif {
			c.retour(q, vers, errors.New("liste de blocage désactivée (Flux bloqués › Liste de blocage)"), "")
			return
		}
		err := c.confirmerBlocage(ctx, q, r, q.r.PostForm["ip"], q.r.PostForm["plage"], f.texte("duree"))
		if err == nil {
			c.fermerBloquees(ctx, q.t)
		}
		if nom := f.texte("reseau"); err == nil && nom != "" { // depuis la carte des attaques (SPEC § 517)
			if err := c.suivreReseau(q, nom, q.r.PostForm["ip"]); err != nil {
				c.journal.Warn("suivi du réseau bloqué", "erreur", err)
			}
		}
		c.retour(q, vers, err, "adresses confirmées : bloquées")
	case "oublier_reseau":
		c.retour(q, vers, c.oublierReseau(q, f.texte("reseau")), "réseau retiré du suivi ; ses adresses restent bloquées")
	case "proteger":
		err := c.protegerBlocage(ctx, q, r, append(slices.Clone(q.r.PostForm["ip"]), q.r.PostForm["plage"]...))
		c.retour(q, vers, err, "adresses ajoutées à « jamais bloquées »")
	case "retirer":
		ip := strings.TrimSpace(q.r.PostFormValue("ip"))
		fini := func(a AjoutBlocage) bool { return a.IP == ip || a.Jusqu <= q.t.Unix() }
		r.Ajouts = slices.DeleteFunc(slices.Clone(r.Ajouts), fini)
		r.Plages = slices.DeleteFunc(slices.Clone(r.Plages), fini)
		r.Passees = maps.Clone(r.Passees)
		delete(r.Passees, ip) // retirée à la main : ne compte pas comme un retour
		err := c.ecrireBlocage(ctx, r, q.qui(), "blocage_retrait", q.ip.String(), q.t)
		c.retour(q, vers, err, "adresse retirée de la liste de blocage")
	default:
		c.retour(q, vers, errors.New("action inconnue"), "")
	}
}

// adresseAjoutable : adresse entière, publique, ni protégée ni celle de
// l'administrateur qui clique.
func (c *Console) adresseAjoutable(q *req, r ReglageBlocage, texte string) (netip.Addr, error) {
	garde, err := c.jamaisBloquees(q.r.Context(), r, q.t)
	if err != nil {
		return netip.Addr{}, err
	}
	return verifierAjout(q, garde, texte)
}

func verifierAjout(q *req, garde *gardeBlocage, texte string) (netip.Addr, error) {
	a, err := netip.ParseAddr(strings.TrimSpace(texte))
	if err != nil || a.Zone() != "" {
		return netip.Addr{}, errors.New("adresse IP entière attendue")
	}
	a = a.Unmap()
	if !a.IsGlobalUnicast() || flotte.AdresseLocale(a) {
		return netip.Addr{}, errors.New("adresse locale : jamais bloquée")
	}
	if q.ip.IsValid() && q.ip.Unmap() == a {
		return netip.Addr{}, errors.New("c'est votre adresse : jamais bloquée")
	}
	if slices.Contains(garde.mirador, a) {
		return netip.Addr{}, errors.New("c'est l'adresse de Mirador : bloquée, vos machines ne le joindraient plus")
	}
	if garde.jamais(a) {
		return netip.Addr{}, errors.New("adresse protégée (machine, adresse autorisée, SSH connue ou « jamais bloquées ») : jamais bloquée")
	}
	return a, nil
}
