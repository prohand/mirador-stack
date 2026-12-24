// SPDX-License-Identifier: GPL-3.0-or-later

package notif

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/prometheus/prometheus/model/labels"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
)

// Conteneurs en boucle d'une même panne : une seule alerte, sur la cause
// racine (SPEC § 220, incident du 14/12 : LAPI CrowdSec injoignable →
// crowdsec puis son bouncer redémarrent en boucle → 2 alertes, sans la
// vraie cause).
//
// Dépendances connues :
//   - label Compose « depends_on », envoyé par l'agent
//     (node_docker_container_compose_info{service, depends_on}) ;
//   - lignes écrites à la main (page Silences et dépendances) :
//     « mail/cs-firewall-bouncer -> mail/crowdsec »,
//     « mail/crowdsec -> sonde:LAPI CrowdSec ».
//
// À chaque tour de l'aiguillage, pour chaque conteneur en boucle, on suit
// ses dépendances en panne (conteneur en boucle, sonde en échec) jusqu'à
// la cause racine : une panne dont aucune dépendance n'est en panne.
//   - Le conteneur est « impacté » : son alerte reste visible, marquée
//     « impactée par … », mais n'est pas envoyée.
//   - L'alerte de la cause racine dit « LAPI CrowdSec injoignable →
//     crowdsec et cs-firewall-bouncer en boucle », avec la dernière ligne
//     « fatal » ou « error » du conteneur racine.
//
// Jamais d'alerte perdue : un conteneur garde sa propre alerte si une de
// ses dépendances (ou de celles des pannes suivies) est inconnue ou
// illisible, si les dépendances tournent en rond, si la liste des
// conteneurs n'a pas pu être lue, si le calcul dépasse maxPasCauses, ou si
// l'alerte de la cause racine n'est pas encore partie au bout de
// RetenueRacine.

// Bornes et noms.
const (
	// CleDepConteneurs : texte des dépendances dans la table reglages.
	CleDepConteneurs = "dependances_conteneurs"
	// TailleMaxDepConteneurs : taille du texte (octets).
	TailleMaxDepConteneurs = 16 << 10
	// MaxLiensConteneurs : lignes de dépendance au plus.
	MaxLiensConteneurs = 200
	// RetenueRacine : la cause racine est en panne mais son alerte n'est pas
	// encore partie (une sonde attend sa confirmation) : les conteneurs
	// impactés attendent au plus ce délai, puis ont leur propre alerte.
	RetenueRacine = 3 * time.Minute
	// regleSonde : alerte d'une sonde en échec (étiquette « sonde »).
	regleSonde = "SondeEnEchec"
	// maxNomsCause : conteneurs nommés au plus dans le texte de la cause.
	maxNomsCause = 8
	// maxPasCauses : pas de calcul au plus par machine et par tour
	// (dépendances et causes parcourues). Les dépendances viennent de
	// l'agent : une machine compromise ne doit pas bloquer les alertes des
	// autres. Au-delà, ses conteneurs restants gardent leur propre alerte.
	maxPasCauses = 20_000
	// lireConteneursDelai : lecture des conteneurs (une fois par minute).
	lireConteneursDelai = 5 * time.Second
)

// reglesBoucle : règles « conteneur en boucle » (modèle Docker, et
// l'ancienne règle par défaut qu'il remplace).
var reglesBoucle = map[string]bool{"DockerConteneurEnBoucle": true, "ConteneurRedemarreEnBoucle": true}

// --- Texte des dépendances ---------------------------------------------------

// LienConteneur : une ligne « machine/conteneur -> cible ».
type LienConteneur struct {
	Ligne              int
	Machine, Conteneur string // celui qui dépend (nom complet ou service Compose)
	VersMachine        string // dépend d'un conteneur (même machine si vide)…
	VersConteneur      string
	VersSonde          string // … ou d'une sonde (nom de la page Sondes)
}

// DepConteneurs : réglage du regroupement.
type DepConteneurs struct {
	Regroupement bool // activé par défaut
	Liens        []LienConteneur
}

// DepConteneursDefaut : regroupement activé, aucune ligne à la main.
func DepConteneursDefaut() DepConteneurs { return DepConteneurs{Regroupement: true} }

// AnalyserDepConteneurs lit le texte (une règle par ligne, « # » :
// commentaire). Toutes les erreurs sont rendues, avec leur numéro de ligne.
func AnalyserDepConteneurs(texte string) (DepConteneurs, error) {
	d := DepConteneursDefaut()
	if len(texte) > TailleMaxDepConteneurs {
		return d, fmt.Errorf("texte trop long (%d octets au plus)", TailleMaxDepConteneurs)
	}
	if !utf8.ValidString(texte) {
		return d, errors.New("texte illisible (UTF-8 invalide)")
	}
	var errs []error
	vus := map[LienConteneur]bool{}
	for i, brut := range strings.Split(texte, "\n") {
		n := i + 1
		l := strings.TrimSpace(brut)
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		if k, v, ok := strings.Cut(l, ":"); ok && motCle(k) {
			switch strings.ToLower(strings.TrimSpace(v)) {
			case "oui", "yes", "true", "1":
				d.Regroupement = true
			case "non", "no", "false", "0":
				d.Regroupement = false
			default:
				errs = append(errs, fmt.Errorf("ligne %d : « regroupement » vaut oui ou non", n))
			}
			continue
		}
		lien, err := analyserLien(l)
		if err != nil {
			errs = append(errs, fmt.Errorf("ligne %d : %w", n, err))
			continue
		}
		if vus[lien] {
			continue // doublon : sans effet
		}
		vus[lien] = true
		lien.Ligne = n
		d.Liens = append(d.Liens, lien)
		if len(d.Liens) > MaxLiensConteneurs {
			errs = append(errs, fmt.Errorf("%d dépendances au plus", MaxLiensConteneurs))
			break
		}
	}
	if len(errs) > 10 {
		errs = append(errs[:10], fmt.Errorf("… et %d autres erreurs", len(errs)-10))
	}
	return d, errors.Join(errs...)
}

func motCle(k string) bool {
	k = strings.ToLower(strings.TrimSpace(k))
	return k == "regroupement" || k == "grouping"
}

// analyserLien : « machine/conteneur -> machine/conteneur | conteneur | sonde:NOM ».
func analyserLien(l string) (LienConteneur, error) {
	var x LienConteneur
	gauche, droite, ok := strings.Cut(l, "->")
	if !ok {
		gauche, droite, ok = strings.Cut(l, "→")
	}
	if !ok {
		return x, errors.New("« -> » attendu (machine/conteneur -> ce dont il dépend)")
	}
	gauche, droite = strings.TrimSpace(gauche), strings.TrimSpace(droite)
	m, c, ok := strings.Cut(gauche, "/")
	if !ok || !nomMachineDep(m) || !nomConteneurDep(c) {
		return x, fmt.Errorf("« %s » : machine/conteneur attendu", texteCourt(gauche))
	}
	x.Machine, x.Conteneur = m, c
	if p, nom, ok := strings.Cut(droite, ":"); ok && (strings.EqualFold(strings.TrimSpace(p), "sonde") || strings.EqualFold(strings.TrimSpace(p), "probe")) {
		nom = strings.TrimSpace(nom)
		if !nomSondeDep(nom) {
			return x, fmt.Errorf("« %s » : nom de sonde invalide", texteCourt(nom))
		}
		x.VersSonde = nom
		return x, nil
	}
	vm, vc, ok := strings.Cut(droite, "/")
	if !ok {
		vm, vc = m, droite // même machine
	}
	if !nomMachineDep(vm) || !nomConteneurDep(vc) {
		return x, fmt.Errorf("« %s » : machine/conteneur, conteneur ou sonde:NOM attendu", texteCourt(droite))
	}
	if vm == m && vc == c {
		return x, errors.New("un conteneur ne peut pas dépendre de lui-même")
	}
	x.VersMachine, x.VersConteneur = vm, vc
	return x, nil
}

// nomMachineDep : nom de machine (sans espace, ni « / », ni caractère de contrôle).
func nomMachineDep(s string) bool {
	if s == "" || len(s) > 253 {
		return false
	}
	for _, r := range s {
		if unicode.IsSpace(r) || unicode.IsControl(r) || r == '/' || r == '"' || r == '\\' {
			return false
		}
	}
	return true
}

// nomConteneurDep : nom Docker ou service Compose ([A-Za-z0-9._-], 128 au plus).
func nomConteneurDep(s string) bool {
	if s == "" || len(s) > 128 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

// nomSondeDep : nom de sonde (une ligne, 200 caractères au plus).
func nomSondeDep(s string) bool {
	if s == "" || utf8.RuneCountInString(s) > 200 {
		return false
	}
	return !strings.ContainsFunc(s, unicode.IsControl)
}

func texteCourt(s string) string {
	if r := []rune(s); len(r) > 60 {
		return string(r[:59]) + "…"
	}
	return s
}

// LireDepConteneurs : texte enregistré (vide : réglage par défaut) et son
// analyse. Un texte illisible en base (écrit par une ancienne version) :
// regroupement coupé, pour ne rien taire à tort.
func LireDepConteneurs(ctx context.Context, db *sql.DB) (string, DepConteneurs, error) {
	var v string
	err := db.QueryRowContext(ctx, `SELECT valeur FROM reglages WHERE cle = ?`, CleDepConteneurs).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", DepConteneursDefaut(), nil
	}
	if err != nil {
		return "", DepConteneurs{}, err
	}
	d, err := AnalyserDepConteneurs(v)
	if err != nil {
		return v, DepConteneurs{}, nil
	}
	return v, d, nil
}

// VerifierCibles : contrôle des noms (machines, sondes) avant
// l'enregistrement ; nil : tout le monde accepte. Fourni par l'interface.
type VerifierCibles func(ctx context.Context, d DepConteneurs) error

// EcrireDepConteneurs : texte vérifié (syntaxe, puis noms connus), enregistré,
// audité ; l'aiguillage relit tout de suite (compteur « sourdine »).
func EcrireDepConteneurs(ctx context.Context, db *sql.DB, texte string, verifier VerifierCibles, qui string, t time.Time) error {
	texte = strings.ReplaceAll(texte, "\r\n", "\n")
	d, err := AnalyserDepConteneurs(texte)
	if err != nil {
		return err
	}
	if verifier != nil {
		if err := verifier(ctx, d); err != nil {
			return err
		}
	}
	avant, _, err := LireDepConteneurs(ctx, db)
	if err != nil {
		return err
	}
	return ecrire(ctx, db, "sourdine", func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, ?, ?, ?)
			ON CONFLICT(cle) DO UPDATE SET valeur = excluded.valeur, modifie_le = excluded.modifie_le, modifie_par = excluded.modifie_par`,
			CleDepConteneurs, texte, t.Unix(), qui); err != nil {
			return err
		}
		return auditer(ctx, tx, qui, "dependances_conteneurs", "", avant, texte, t)
	})
}

// lireNomsSondes : noms des sondes (réglage « sondes » de la page Sondes).
func lireNomsSondes(ctx context.Context, db *sql.DB) (map[string]bool, error) {
	var v string
	err := db.QueryRowContext(ctx, `SELECT valeur FROM reglages WHERE cle = 'sondes'`).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return map[string]bool{}, nil
	}
	if err != nil {
		return nil, err
	}
	var liste []struct {
		Nom string `json:"nom"`
	}
	if err := json.Unmarshal([]byte(v), &liste); err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(liste))
	for _, s := range liste {
		out[s.Nom] = true
	}
	return out, nil
}

// --- Conteneurs vus par les agents ------------------------------------------

// InfoConteneur : un conteneur vu récemment (séries de l'agent).
type InfoConteneur struct {
	Machine, Nom string
	Projet       string // projet Compose ("" : hors Compose)
	Service      string // service Compose ("" : hors Compose ou agent trop ancien)
	// DependsOn : services Compose dont il dépend, séparés par des
	// virgules ; « ! » : label illisible.
	DependsOn string
}

// ChercheurConteneurs : conteneurs vus récemment par les agents. Fourni
// par le serveur (lecture des métriques), appelé une fois par minute.
type ChercheurConteneurs func(ctx context.Context) ([]InfoConteneur, error)

type cleConteneur struct{ machine, nom string }

// noeud : un conteneur ou une sonde.
type noeud struct {
	c     cleConteneur
	sonde string
}

func (n noeud) String() string {
	if n.sonde != "" {
		return "sonde:" + n.sonde
	}
	return n.c.machine + "/" + n.c.nom
}

// grapheConteneurs : tout ce qu'il faut pour suivre les dépendances.
type grapheConteneurs struct {
	conteneurs map[cleConteneur]InfoConteneur
	parService map[[3]string][]cleConteneur // machine, projet, service
	parNom     map[[2]string][]cleConteneur // machine, nom complet ou service
	liens      []LienConteneur
	sondes     map[string]bool
}

// nouveauGraphe : nil si le regroupement est coupé ou si la liste des
// conteneurs n'a pas pu être lue (alors : une alerte par conteneur).
func nouveauGraphe(d DepConteneurs, infos []InfoConteneur, sondes map[string]bool) *grapheConteneurs {
	if !d.Regroupement || infos == nil {
		return nil
	}
	g := &grapheConteneurs{conteneurs: map[cleConteneur]InfoConteneur{}, parService: map[[3]string][]cleConteneur{},
		parNom: map[[2]string][]cleConteneur{}, liens: d.Liens, sondes: sondes}
	for _, x := range infos {
		k := cleConteneur{x.Machine, x.Nom}
		if _, ok := g.conteneurs[k]; ok {
			continue
		}
		g.conteneurs[k] = x
		g.parNom[[2]string{x.Machine, x.Nom}] = append(g.parNom[[2]string{x.Machine, x.Nom}], k)
		if x.Service != "" {
			g.parService[[3]string{x.Machine, x.Projet, x.Service}] = append(g.parService[[3]string{x.Machine, x.Projet, x.Service}], k)
			if x.Service != x.Nom {
				g.parNom[[2]string{x.Machine, x.Service}] = append(g.parNom[[2]string{x.Machine, x.Service}], k)
			}
		}
	}
	return g
}

// deps : dépendances du conteneur ; faux si l'une d'elles est inconnue ou
// illisible (le conteneur garde alors sa propre alerte). Chaque dépendance
// lue compte un pas ; faux aussi quand il n'en reste plus.
func (g *grapheConteneurs) deps(c cleConteneur, reste *int) ([]noeud, bool) {
	info, ok := g.conteneurs[c]
	if !ok {
		return nil, false
	}
	var out []noeud
	if info.DependsOn == "!" {
		return nil, false
	}
	if info.DependsOn != "" {
		for _, svc := range strings.Split(info.DependsOn, ",") {
			cs := g.parService[[3]string{c.machine, info.Projet, svc}]
			if len(cs) == 0 {
				return nil, false // service déclaré mais introuvable
			}
			if *reste -= len(cs); *reste < 0 {
				return nil, false
			}
			for _, x := range cs {
				out = append(out, noeud{c: x})
			}
		}
	}
	for _, l := range g.liens {
		if l.Machine != c.machine || (l.Conteneur != c.nom && l.Conteneur != info.Service) {
			continue
		}
		if l.VersSonde != "" {
			if !g.sondes[l.VersSonde] {
				return nil, false // sonde supprimée ou renommée
			}
			out = append(out, noeud{sonde: l.VersSonde})
			continue
		}
		m := l.VersMachine
		if m == "" {
			m = c.machine
		}
		cs := g.parNom[[2]string{m, l.VersConteneur}]
		if len(cs) == 0 {
			return nil, false
		}
		if *reste -= len(cs); *reste < 0 {
			return nil, false
		}
		for _, x := range cs {
			out = append(out, noeud{c: x})
		}
	}
	// Doublons retirés ; un conteneur ne dépend jamais de lui-même.
	vus := map[noeud]bool{{c: c}: true}
	propres := out[:0]
	for _, n := range out {
		if !vus[n] {
			vus[n] = true
			propres = append(propres, n)
		}
	}
	return propres, true
}

// pannes : ce qui est en panne à ce tour.
type pannes struct {
	boucle map[cleConteneur]*alertes.Alerte // alertes « en boucle » actives
	sonde  map[string]*alertes.Alerte       // sondes en échec (en attente ou actives)
}

func lirePannes(enCours []alertes.Alerte) pannes {
	p := pannes{boucle: map[cleConteneur]*alertes.Alerte{}, sonde: map[string]*alertes.Alerte{}}
	for i := range enCours {
		a := &enCours[i]
		switch {
		case reglesBoucle[a.Regle] && a.Etat == alertes.Active:
			if n := a.Etiquettes.Get("name"); n != "" && a.Machine() != "" {
				p.boucle[cleConteneur{a.Machine(), n}] = a
			}
		case a.Regle == regleSonde && (a.Etat == alertes.Active || a.Etat == alertes.EnAttente):
			// Une sonde faite depuis plusieurs endroits : l'alerte active d'abord.
			if s := a.Etiquettes.Get("sonde"); s != "" {
				if x := p.sonde[s]; x == nil || x.Etat != alertes.Active {
					p.sonde[s] = a
				}
			}
		}
	}
	return p
}

func (p *pannes) enPanne(n noeud) bool {
	if n.sonde != "" {
		return p.sonde[n.sonde] != nil
	}
	return p.boucle[n.c] != nil
}

// calculCauses : recherche des causes racines, le temps d'un tour. Chaque
// conteneur n'est calculé qu'une fois, même si beaucoup de chemins y mènent
// (suivre chaque chemin double le travail à chaque étage de dépendances).
type calculCauses struct {
	g     *grapheConteneurs
	p     *pannes
	faits map[cleConteneur]*causesConteneur
	reste map[string]*int // pas restants par machine (maxPasCauses)
}

// causesConteneur : résultat pour un conteneur (ok faux tant qu'il est en
// cours de calcul).
type causesConteneur struct {
	enPanne []noeud // ses dépendances directes en panne
	racines []noeud
	ok      bool
}

// causes : causes racines de la panne n ; faux si une dépendance est
// inconnue, si les pannes tournent en rond ou si le calcul est trop long
// (aucun regroupement).
func (k *calculCauses) causes(n noeud) ([]noeud, bool) {
	if n.sonde != "" {
		return []noeud{n}, true // une sonde ne dépend de rien
	}
	f := k.faits[n.c]
	if f == nil {
		f = &causesConteneur{}
		k.faits[n.c] = f
		f.racines, f.ok = k.calculer(n, f)
	}
	// Retrouvé pendant son propre calcul (ok encore faux) : boucle dans les
	// dépendances.
	return f.racines, f.ok
}

// calculer (une fois par conteneur et par tour) : voir causes.
func (k *calculCauses) calculer(n noeud, f *causesConteneur) ([]noeud, bool) {
	reste := k.reste[n.c.machine]
	if reste == nil {
		reste = new(int)
		*reste = maxPasCauses
		k.reste[n.c.machine] = reste
	}
	if *reste < 0 {
		return nil, false
	}
	deps, ok := k.g.deps(n.c, reste)
	if !ok {
		return nil, false
	}
	for _, d := range deps {
		if k.p.enPanne(d) {
			f.enPanne = append(f.enPanne, d)
		}
	}
	if len(f.enPanne) == 0 {
		return []noeud{n}, true
	}
	var out []noeud
	vus := map[noeud]bool{}
	for _, d := range f.enPanne {
		rs, ok := k.causes(d)
		if !ok {
			return nil, false
		}
		if *reste -= len(rs); *reste < 0 {
			return nil, false
		}
		for _, r := range rs {
			if !vus[r] {
				vus[r] = true
				out = append(out, r)
			}
		}
	}
	return out, true
}

// --- Résultat d'un tour ------------------------------------------------------

// racineRegroupee : une cause racine et les conteneurs qu'elle fait boucler.
type racineRegroupee struct {
	n        noeud
	nom      string         // nom court de la cause (service Compose, sonde)
	impactes []cleConteneur // conteneurs impactés (triés)
	directs  []cleConteneur // sonde : conteneurs qui en dépendent directement
	services map[cleConteneur]string
}

// regroupement : décisions d'un tour.
type regroupement struct {
	impactee map[labels.Labels]string           // étiquettes d'une alerte impactée → raison
	attente  map[labels.Labels]bool             // impactée, mais la cause n'a pas encore d'alerte
	racine   map[labels.Labels]*racineRegroupee // étiquettes de l'alerte de la cause → racine
}

// regrouper : décisions du tour (nil : rien à regrouper).
func (g *grapheConteneurs) regrouper(enCours []alertes.Alerte) *regroupement {
	if g == nil {
		return nil
	}
	p := lirePannes(enCours)
	if len(p.boucle) < 1 {
		return nil
	}
	cles := make([]cleConteneur, 0, len(p.boucle))
	for c := range p.boucle {
		cles = append(cles, c)
	}
	sort.Slice(cles, func(i, j int) bool {
		if cles[i].machine != cles[j].machine {
			return cles[i].machine < cles[j].machine
		}
		return cles[i].nom < cles[j].nom
	})
	r := &regroupement{impactee: map[labels.Labels]string{}, attente: map[labels.Labels]bool{}, racine: map[labels.Labels]*racineRegroupee{}}
	parNoeud := map[noeud]*racineRegroupee{}
	k := &calculCauses{g: g, p: &p, faits: map[cleConteneur]*causesConteneur{}, reste: map[string]*int{}}
	for _, c := range cles {
		n := noeud{c: c}
		rs, ok := k.causes(n)
		if !ok || (len(rs) == 1 && rs[0] == n) {
			continue // dépendance inconnue, ou c'est lui la cause : sa propre alerte
		}
		h := p.boucle[c].Etiquettes
		// La cause doit avoir une alerte en cours (une sonde en attente de
		// confirmation n'en a pas encore) : sinon on attend un peu.
		pret := true
		var noms []string
		for _, x := range rs {
			if x.sonde != "" && p.sonde[x.sonde].Etat != alertes.Active {
				pret = false
			}
			noms = append(noms, g.nomCourt(x))
		}
		if !pret {
			r.attente[h] = true
			continue
		}
		r.impactee[h] = "impactée par " + strings.Join(noms, ", ")
		for _, x := range rs {
			rr := parNoeud[x]
			if rr == nil {
				rr = &racineRegroupee{n: x, nom: g.nomCourt(x), services: map[cleConteneur]string{}}
				parNoeud[x] = rr
				if x.sonde != "" {
					r.racine[p.sonde[x.sonde].Etiquettes] = rr
				} else {
					r.racine[p.boucle[x.c].Etiquettes] = rr
				}
			}
			rr.impactes = append(rr.impactes, c)
			if x.sonde != "" && slices.Contains(k.faits[c].enPanne, x) {
				rr.directs = append(rr.directs, c)
			}
		}
	}
	for _, rr := range parNoeud {
		for _, c := range rr.impactes {
			rr.services[c] = g.nomCourt(noeud{c: c})
		}
	}
	return r
}

// nomCourt : service Compose s'il est connu (« crowdsec »), sinon le nom du
// conteneur ; sonde : son nom.
func (g *grapheConteneurs) nomCourt(n noeud) string {
	if n.sonde != "" {
		return n.sonde
	}
	if i, ok := g.conteneurs[n.c]; ok && i.Service != "" {
		return i.Service
	}
	return n.c.nom
}

// Cause : ce que dit l'alerte d'une cause racine.
type Cause struct {
	Texte string // « LAPI CrowdSec injoignable → crowdsec et cs-firewall-bouncer en boucle »
	// Conteneur dont on cherche la dernière ligne « fatal » / « error »
	// (le conteneur racine) et cette ligne, remplie avant l'envoi.
	Machine, Conteneur string
	Ligne              string
	// machines : toutes celles citées (conteneurs et origine de la ligne),
	// pour les destinataires d'un seul site (voir pourCible).
	machines []string
}

// texteCause : phrase de la cause, dans la langue des messages.
func (rr *racineRegroupee) cause(l i18n.Langue) Cause {
	var noms []string
	vus := map[string]bool{}
	ordre := append(append([]cleConteneur{}, rr.directs...), rr.impactes...) // les plus proches de la cause d'abord
	for _, c := range ordre {
		if n := rr.services[c]; !vus[n] {
			vus[n] = true
			noms = append(noms, n)
		}
	}
	liste := listeNoms(l, noms)
	c := Cause{}
	if rr.n.sonde == "" {
		c.machines = append(c.machines, rr.n.c.machine)
	}
	for _, x := range ordre {
		if !slices.Contains(c.machines, x.machine) {
			c.machines = append(c.machines, x.machine)
		}
	}
	if rr.n.sonde != "" {
		c.Texte = i18n.Tf(l, "%s injoignable → %s en boucle", rr.nom, liste)
		if len(rr.directs) > 0 {
			c.Machine, c.Conteneur = rr.directs[0].machine, rr.directs[0].nom
		}
	} else {
		c.Texte = i18n.Tf(l, "%s en boucle → %s en boucle aussi", rr.nom, liste)
		c.Machine, c.Conteneur = rr.n.c.machine, rr.n.c.nom
	}
	return c
}

// listeNoms : « a », « a et b », « a, b et c », « a, b… et 3 autres ».
func listeNoms(l i18n.Langue, noms []string) string {
	reste := 0
	if len(noms) > maxNomsCause {
		reste, noms = len(noms)-maxNomsCause, noms[:maxNomsCause]
	}
	et := " " + i18n.T(l, "et") + " "
	switch {
	case reste > 0:
		return strings.Join(noms, ", ") + et + i18n.Tf(l, "%d autres", reste)
	case len(noms) == 1:
		return noms[0]
	default:
		return strings.Join(noms[:len(noms)-1], ", ") + et + noms[len(noms)-1]
	}
}

// --- Dernière ligne « fatal » / « error » -----------------------------------

// ajouterLignesCause (hors verrou) : dernière ligne « fatal » ou « error »
// du conteneur racine de chaque cause du message. Une erreur de recherche
// n'empêche jamais l'envoi.
func (g *Aiguilleur) ajouterLignesCause(ctx context.Context, m *Message, r *Reglages, t time.Time) {
	if g.opt.Logs == nil || r.SansExtraitsLogs || len(m.Causes) == 0 {
		return
	}
	ctx, fin := context.WithTimeout(ctx, extraitDureeMax)
	defer fin()
	for h, c := range m.Causes {
		if c.Conteneur == "" {
			continue
		}
		var meilleure string
		var quand time.Time
		for _, mot := range []string{"fatal", "error"} {
			lignes, err := g.opt.Logs(ctx, RequeteExtrait{Champs: map[string]string{"host": c.Machine, "container": c.Conteneur},
				Mots: mot, Debut: t.Add(-time.Hour), Fin: t}, 1)
			if err != nil {
				g.opt.Journal.Warn("notifications : dernière erreur du conteneur", "machine", c.Machine, "conteneur", c.Conteneur, "erreur", err)
				continue
			}
			if len(lignes) == 0 {
				continue
			}
			// « 15:04:05 message » : la plus récente des deux gagne.
			if q := heureLigne(lignes[0], t); meilleure == "" || q.After(quand) {
				meilleure, quand = lignes[0], q
			}
		}
		if meilleure != "" {
			c.Ligne = nettoyerLigne(meilleure)
			m.Causes[h] = c
		}
	}
}

// heureLigne : heure d'une ligne « 15:04:05 message » (jour de t ; la veille
// si elle est après t). Zéro si illisible.
func heureLigne(s string, t time.Time) time.Time {
	h, _, ok := strings.Cut(s, " ")
	if !ok || len(h) != 8 {
		return time.Time{}
	}
	hh, e1 := strconv.Atoi(h[0:2])
	mm, e2 := strconv.Atoi(h[3:5])
	ss, e3 := strconv.Atoi(h[6:8])
	if e1 != nil || e2 != nil || e3 != nil {
		return time.Time{}
	}
	tl := t.In(time.Local) // heure locale du serveur, comme chercheurExtraits
	q := time.Date(tl.Year(), tl.Month(), tl.Day(), hh, mm, ss, 0, time.Local)
	if q.After(t) {
		q = q.Add(-24 * time.Hour)
	}
	return q
}

// raison : « impactée par … » si l'alerte est celle d'un conteneur impacté.
func (r *regroupement) raison(h labels.Labels) string {
	if r == nil {
		return ""
	}
	return r.impactee[h]
}

// enAttente : conteneur impacté dont la cause n'a pas encore d'alerte.
func (r *regroupement) enAttente(h labels.Labels) bool { return r != nil && r.attente[h] }

// causeDe : cause racine portée par l'alerte (nil sinon).
func (r *regroupement) causeDe(h labels.Labels) *racineRegroupee {
	if r == nil {
		return nil
	}
	return r.racine[h]
}

// CauseRegroupee : texte de la cause racine portée par l'alerte (dernier
// tour), "" sinon. Page de l'alerte.
func (g *Aiguilleur) CauseRegroupee(a *alertes.Alerte, langue i18n.Langue) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	if rr := g.reg.causeDe(a.Etiquettes); rr != nil {
		return rr.cause(langue).Texte
	}
	return ""
}

// chargerGraphe (hors verrou) : dépendances, sondes et conteneurs vus. En
// cas d'erreur : nil (une alerte par conteneur, comme avant).
func (g *Aiguilleur) chargerGraphe(ctx context.Context) *grapheConteneurs {
	if g.opt.Conteneurs == nil {
		return nil
	}
	_, d, err := LireDepConteneurs(ctx, g.opt.DB)
	if err != nil || !d.Regroupement {
		return nil
	}
	sondes, err := lireNomsSondes(ctx, g.opt.DB)
	if err != nil {
		g.opt.Journal.Warn("notifications : sondes illisibles, conteneurs non regroupés", "erreur", err)
		return nil
	}
	ctx, fin := context.WithTimeout(ctx, lireConteneursDelai)
	defer fin()
	infos, err := g.opt.Conteneurs(ctx)
	if err != nil {
		g.opt.Journal.Warn("notifications : conteneurs illisibles, conteneurs non regroupés", "erreur", err)
		return nil
	}
	if infos == nil {
		infos = []InfoConteneur{}
	}
	return nouveauGraphe(d, infos, sondes)
}
