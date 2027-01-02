// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"cmp"
	"context"
	"encoding/json"
	"net/http"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"mirador-stack/internal/server/web"
)

// Qui lit la liste de blocage (SPEC § 323, § 326). Gardé dans la base : une
// machine qui ne lit plus reste connue après un redémarrage du serveur.
//
// Le script des VPS dit son nom et le nombre de paquets bloqués depuis sa
// lecture précédente. Ce sont des indications : seul le jeton est vérifié.
const (
	cleLecteursBlocage = "flux.blocage.lecteurs"
	maxLecteursBlocage = 50
	// Lecteur habituel : 4 lectures sur 30 min au moins. Avant (adresse
	// ouverte une fois dans un navigateur) : ni retard, ni alerte.
	lecturesHabituelles = 4
	dureeHabituelle     = 30 * time.Minute
	// En retard : 3 h, ou 4 fois son rythme habituel (OPNsense peut ne lire
	// qu'une fois par jour).
	retardLectureBlocage = 3 * time.Hour
	ecrireLecteursToutes = 10 * time.Minute
)

// lecteurBlocage : une machine qui lit la liste.
type lecteurBlocage struct {
	Nom      string           `json:"nom,omitempty"` // dit par le script
	IP       string           `json:"ip"`
	Premiere int64            `json:"premiere"`
	Le       int64            `json:"le"`
	N        int              `json:"n"`
	Paquets  map[string]int64 `json:"paquets,omitempty"` // bloqués par jour (UTC), 30 jours
	Version  int              `json:"version,omitempty"` // du script (versionScript)
}

func (l *lecteurBlocage) habituel() bool {
	return l.N >= lecturesHabituelles && l.Le-l.Premiere >= int64(dureeHabituelle/time.Second)
}

// retard : ne lit plus. Le temps où le serveur était arrêté ne compte pas.
func (l *lecteurBlocage) retard(t, demarre time.Time) bool {
	if !l.habituel() {
		return false
	}
	seuil := max(int64(retardLectureBlocage/time.Second), 4*(l.Le-l.Premiere)/int64(l.N-1))
	return t.Unix()-max(l.Le, demarre.Unix()) > seuil
}

// semaine : paquets bloqués sur 7 jours.
func (l *lecteurBlocage) semaine(t time.Time) (n int64) {
	debut := t.UTC().AddDate(0, 0, -7).Format(time.DateOnly)
	for j, x := range l.Paquets {
		if j > debut {
			n += x
		}
	}
	return n
}

type lecteursBlocage struct {
	mu      sync.Mutex
	lus     bool
	demarre time.Time
	ecritLe time.Time
	tout    map[string]*lecteurBlocage // par nom, sinon par adresse
}

// charger : liste gardée dans la base, une fois. mu tenu. Lecture ratée : les
// machines vues depuis le démarrage restent en mémoire, rien n'est écrit, et la
// base est relue au prochain appel (sinon la liste vide la remplacerait).
func (c *Console) chargerLecteurs(ctx context.Context, t time.Time) map[string]*lecteurBlocage {
	l := &c.lecteursBlocage
	if l.demarre.IsZero() {
		l.demarre, l.tout = t, map[string]*lecteurBlocage{}
	}
	if !l.lus {
		// Page quittée pendant la lecture : elle sert aux suivantes.
		lecture, fin := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer fin()
		m := map[string]*lecteurBlocage{}
		ok, err := lireJSONReglage(lecture, c.db, cleLecteursBlocage, &m)
		if err != nil {
			c.journal.Warn("liste de blocage : lecteurs", "erreur", err)
		}
		if l.lus = ok || err == nil; l.lus && err == nil {
			for k, x := range m {
				if x != nil {
					l.tout[k] = x.avec(l.tout[k])
				}
			}
		}
	}
	// Oubliés seuls : essai isolé après 1 jour ; lecteur sans nom (adresse
	// qui a pu changer) après 7 jours. Un nom reste jusqu'à « Ne plus suivre ».
	for k, x := range l.tout {
		age := t.Sub(time.Unix(x.Le, 0))
		if !x.habituel() && age > 24*time.Hour || x.Nom == "" && age > 7*24*time.Hour {
			delete(l.tout, k)
		}
	}
	return l.tout
}

// avec : le même lecteur, et ce qu'il a fait pendant que la base ne se lisait
// pas (recent, peut être nil).
func (l *lecteurBlocage) avec(recent *lecteurBlocage) *lecteurBlocage {
	if recent == nil {
		return l
	}
	l.IP, l.Le, l.Version, l.N = recent.IP, recent.Le, recent.Version, l.N+recent.N
	for j, n := range recent.Paquets {
		if l.Paquets == nil {
			l.Paquets = map[string]int64{}
		}
		l.Paquets[j] += n
	}
	return l
}

// ecrireLecteurs : mu tenu.
func (c *Console) ecrireLecteurs(ctx context.Context, t time.Time) {
	if !c.lecteursBlocage.lus {
		return // la base n'a pas pu être lue : ne pas écraser ce qu'elle garde
	}
	brut, _ := json.Marshal(c.lecteursBlocage.tout)
	ctx, fin := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer fin()
	if _, err := c.db.ExecContext(ctx, `INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, ?, ?, 'mirador')
		ON CONFLICT(cle) DO UPDATE SET valeur = excluded.valeur, modifie_le = excluded.modifie_le`, cleLecteursBlocage, string(brut), t.Unix()); err != nil {
		c.journal.Warn("liste de blocage : lecteurs", "erreur", err)
		return
	}
	c.lecteursBlocage.ecritLe = t
}

var reNomLecteur = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,62}$`)

// noterLecteur : une lecture réussie, avec le bon jeton.
func (c *Console) noterLecteur(r *http.Request, t time.Time) {
	if r.Method != http.MethodGet {
		return
	}
	v := r.URL.Query()
	nom := v.Get("nom")
	if !reNomLecteur.MatchString(nom) {
		nom = ""
	}
	bloques, err := strconv.ParseInt(v.Get("bloques"), 10, 64)
	if err != nil || bloques < 0 || bloques > 1e12 {
		bloques = 0
	}
	c.noterLecture(r.Context(), nom, web.AdresseClient(r), bloques, versionScript(r, nom), t)
}

// versionNecessaire : plus vieux, un script ne sait pas lire les plages ou ne
// dit pas ce qu'il bloque. À augmenter seulement si le changement du script
// vaut la peine de le relancer sur chaque VPS.
const versionNecessaire = 2

// versionScript (SPEC § 328) : « v=… », sinon déduite. 0 : pas le script
// (OPNsense), ou inconnue. 1 : tout premiers scripts, sans nom ni version,
// qui lisent avec curl. 2 : script de la 0.26.0, qui dit son nom.
func versionScript(r *http.Request, nom string) int {
	if n, err := strconv.Atoi(r.URL.Query().Get("v")); err == nil && n > 0 && n < 1000 {
		return n
	}
	switch curl := strings.HasPrefix(r.UserAgent(), "curl/"); {
	case !curl:
		return 0
	case nom == "":
		return 1
	}
	return 2
}

func (c *Console) noterLecture(ctx context.Context, nom string, ip netip.Addr, bloques int64, version int, t time.Time) {
	c.lecteursBlocage.mu.Lock()
	defer c.lecteursBlocage.mu.Unlock()
	tout := c.chargerLecteurs(ctx, t)
	adresse := ip.Unmap().String()
	cle := cmp.Or(nom, adresse)
	x := tout[cle]
	nouveau := x == nil
	if nouveau {
		if len(tout) >= maxLecteursBlocage {
			vieille := ""
			for k, y := range tout {
				if vieille == "" || y.Le < tout[vieille].Le {
					vieille = k
				}
			}
			delete(tout, vieille)
		}
		x = &lecteurBlocage{Nom: nom, Premiere: t.Unix()}
		tout[cle] = x
		if nom != "" {
			delete(tout, adresse) // la même machine, avant que son script dise son nom
		}
	}
	x.IP, x.Le, x.N, x.Version = adresse, t.Unix(), x.N+1, version
	if bloques > 0 {
		if x.Paquets == nil {
			x.Paquets = map[string]int64{}
		}
		x.Paquets[t.UTC().Format(time.DateOnly)] += bloques
		limite := t.UTC().AddDate(0, 0, -joursBilan).Format(time.DateOnly)
		for j := range x.Paquets {
			if j < limite {
				delete(x.Paquets, j)
			}
		}
	}
	if nouveau || t.Sub(c.lecteursBlocage.ecritLe) >= ecrireLecteursToutes {
		c.ecrireLecteurs(ctx, t)
	}
}

// oublierLecteurs : un seul (« Ne plus suivre »), ou tous (cle vide : adresse
// de lecture changée, les anciens ne lisent plus).
func (c *Console) oublierLecteurs(ctx context.Context, cle string, t time.Time) {
	c.lecteursBlocage.mu.Lock()
	defer c.lecteursBlocage.mu.Unlock()
	tout := c.chargerLecteurs(ctx, t)
	if cle == "" {
		clear(tout)
	} else {
		delete(tout, cle)
	}
	c.ecrireLecteurs(ctx, t)
}

// versionDite : version à montrer. Jusqu'à 2, elle est seulement devinée
// (versionScript) : rien n'est écrit.
func versionDite(v int) int {
	if v <= versionNecessaire {
		return 0
	}
	return v
}

// lecteurVu : une ligne de « Qui lit la liste ».
type lecteurVu struct {
	Cle, Nom, IP  string
	Le            int64
	Retard, Essai bool
	Paquets       int  // bloqués sur 7 jours
	Compte        bool // le script envoie son compte
	Ancien        bool // script à remettre à jour
	Version       int  // du script, si c'est lui qui l'a dite ; 0 sinon
	Script        bool // mirador-blocage ; sinon autre lecteur (OPNsense…)
	Jours         []barreJour
}

func (c *Console) lecteursVus(ctx context.Context, machines []adresseConnue, t time.Time) []lecteurVu {
	c.lecteursBlocage.mu.Lock()
	defer c.lecteursBlocage.mu.Unlock()
	var out []lecteurVu
	for k, x := range c.chargerLecteurs(ctx, t) {
		v := lecteurVu{Cle: k, Nom: x.Nom, IP: x.IP, Le: x.Le, Essai: !x.habituel(), Retard: x.retard(t, c.lecteursBlocage.demarre),
			Paquets: int(x.semaine(t)), Compte: x.Nom != "", Script: x.Nom != "" || x.Version > 0,
			Version: versionDite(x.Version),
			Ancien:  x.habituel() && x.Version > 0 && x.Version < versionNecessaire, Jours: barresJours(x.Paquets, t)}
		if a, err := netip.ParseAddr(x.IP); err == nil && v.Nom == "" {
			var noms []string
			for _, m := range machines {
				if m.Prefixe.Contains(a) && !slices.Contains(noms, m.Nom) {
					noms = append(noms, m.Nom)
				}
			}
			if len(noms) <= 3 { // beaucoup de machines derrière la même adresse : l'adresse seule
				v.Nom = strings.Join(noms, ", ")
			}
		}
		out = append(out, v)
	}
	slices.SortFunc(out, func(a, b lecteurVu) int { return cmp.Or(cmp.Compare(b.Le, a.Le), cmp.Compare(a.Cle, b.Cle)) })
	return out
}

// bilanJours : paquets bloqués par jour, toutes les machines ensemble.
func (c *Console) bilanJours(ctx context.Context, t time.Time) (jours []barreJour, total, haut int) {
	c.lecteursBlocage.mu.Lock()
	defer c.lecteursBlocage.mu.Unlock()
	somme := map[string]int64{}
	for _, x := range c.chargerLecteurs(ctx, t) {
		for j, n := range x.Paquets {
			somme[j] += n
		}
	}
	jours = barresJours(somme, t)
	for _, b := range jours {
		total, haut = total+b.N, max(haut, b.N)
	}
	return jours, total, haut
}

// RetardsBlocage : lecteurs habituels, en retard ou non, pour la règle
// d'alerte ListeBlocagePlusLue (relevé du serveur, chaque minute). Rien si la
// liste n'est pas publiée.
func (c *Console) RetardsBlocage(ctx context.Context, t time.Time) map[string]bool {
	if !c.lireBlocage(ctx).Actif {
		return nil
	}
	out := map[string]bool{}
	for _, x := range c.lecteursVus(ctx, nil, t) {
		if !x.Essai {
			out[x.Cle] = x.Retard
		}
	}
	return out
}
