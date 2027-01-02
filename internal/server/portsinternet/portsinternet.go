// SPDX-License-Identifier: GPL-3.0-or-later

// Package portsinternet : ports de vos adresses publiques joignables depuis
// Internet, essayés par le serveur mirador une fois par jour (SPEC § 367).
//
// Seules les adresses écrites par un administrateur sont essayées : jamais
// celles annoncées par un agent, sinon un agent volé ferait du serveur un
// outil pour examiner les machines des autres. Un essai est une simple
// ouverture de connexion TCP, refermée aussitôt : rien n'est envoyé.
package portsinternet

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"sync"
	"syscall"
	"time"

	"mirador-stack/internal/adresses"
	"mirador-stack/internal/gardien"
	"mirador-stack/internal/server/heuresure"
)

const (
	MaxAdresses = 16

	cleReglage  = "ports_internet.adresses"
	cleResultat = "ports_internet.resultats"

	rythme     = 24 * time.Hour
	entreDeux  = time.Minute // « Tester maintenant » : une fois par minute au plus
	paralleles = 20
	delaiPort  = 1500 * time.Millisecond
	maxPorts   = 300
	garder     = 30 * 24 * time.Hour // port refermé : oublié après
	nouveau    = 24 * time.Hour
	// Refermé depuis au moins trois jours puis rouvert : signalé de nouveau.
	// En dessous, c'est sans doute un service redémarré ou un essai raté.
	rouvert = 3 * 24 * time.Hour
	// Aucune réponse du tout : panne de réseau, ou tout est filtré ? Un second
	// silence, une heure après, tranche.
	apresSilence = time.Hour
)

// Metrique : ports ouverts depuis moins d'un jour, pour l'alerte.
const Metrique = "mirador_cyber_port_internet"

// Port : ouvert, ou refermé depuis peu.
type Port struct {
	Port     int   `json:"port"`
	Premiere int64 `json:"premiere"`
	Derniere int64 `json:"derniere"`
	// Apparu : pas là au premier essai de l'adresse.
	Apparu bool `json:"apparu,omitempty"`
}

// Resultat : dernier essai d'une adresse.
type Resultat struct {
	Le     int64  `json:"le"`
	Essais int    `json:"essais"` // ports essayés
	Erreur string `json:"erreur,omitempty"`
	Ports  []Port `json:"ports,omitempty"`
	// Complet : dernier essai complet ; 0 : jamais.
	Complet int64 `json:"complet,omitempty"`
	// Muet : premier essai sans aucune réponse, à confirmer.
	Muet int64 `json:"muet,omitempty"`
	// Silence : dernier essai complet sans la moindre réponse, même un refus :
	// tout est filtré, ou les essais n'arrivent pas (SPEC § 416).
	Silence bool `json:"silence,omitempty"`
	// Essayes : ports du dernier essai complet. Un port ajouté à la liste par
	// une nouvelle version de mirador n'est pas « nouveau » pour autant.
	Essayes []int `json:"essayes,omitempty"`
}

// Fait : au moins un essai complet.
func (r Resultat) Fait() bool { return r.Complet > 0 }

// Ouverts : au dernier essai complet, du plus petit au plus grand.
func (r Resultat) Ouverts() (out []Port) {
	for _, p := range r.Ports {
		if p.Derniere == r.Complet {
			out = append(out, p)
		}
	}
	return out
}

// Nouveau : ouvert depuis moins d'un jour sur une adresse déjà suivie.
func (p Port) Nouveau(t time.Time) bool {
	return p.Apparu && t.Sub(time.Unix(p.Premiere, 0)) < nouveau
}

// Suivi : la boucle, et les essais demandés dans l'interface.
type Suivi struct {
	DB      *sql.DB
	Journal *slog.Logger
	// EnEcoute : ports que les machines du parc ont en écoute sur toutes leurs
	// adresses, essayés en plus de la liste. Peut être nil.
	EnEcoute func(context.Context) []int

	// Remplacés dans les tests.
	Permise   func(netip.Addr) bool
	Connecter func(ctx context.Context, adresse string) error

	mu      sync.Mutex // un seul passage à la fois ; protège aussi resultats
	reveil  chan struct{}
	reveil1 sync.Once
}

func (s *Suivi) canal() chan struct{} {
	s.reveil1.Do(func() { s.reveil = make(chan struct{}, 1) })
	return s.reveil
}

// Demander : essai dans la foulée (réglage changé, « Tester maintenant »).
func (s *Suivi) Demander() {
	select {
	case s.canal() <- struct{}{}:
	default:
	}
}

func (s *Suivi) Boucle(ctx context.Context) {
	t := time.NewTicker(10 * time.Minute)
	defer t.Stop()
	attente := time.NewTimer(2 * time.Minute) // le démarrage d'abord
	defer attente.Stop()
	for {
		force := false
		select {
		case <-ctx.Done():
			return
		case <-attente.C:
		case <-t.C:
		case <-s.canal():
			force = true
		}
		if err := s.Tour(ctx, heuresure.Maintenant(), force); err != nil && ctx.Err() == nil {
			s.Journal.Warn("ports vus d'Internet", "erreur", err)
		}
	}
}

// Tour : essaie les adresses dont le dernier essai a plus d'un jour ; force :
// toutes, sauf celles essayées dans la minute.
func (s *Suivi) Tour(ctx context.Context, t time.Time, force bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	liste, err := Lire(ctx, s.DB)
	if err != nil {
		return err
	}
	res, err := Resultats(ctx, s.DB)
	if err != nil {
		return err
	}
	change := false
	for a := range res { // adresse retirée
		if !slices.Contains(liste, a) {
			delete(res, a)
			change = true
		}
	}
	var ports []int
	for _, a := range liste {
		age := t.Sub(time.Unix(res[a].Le, 0))
		rythme := rythme
		if res[a].Muet > 0 {
			rythme = apresSilence
		}
		if age < entreDeux && age >= 0 || !force && age < rythme && age >= 0 {
			continue
		}
		if ports == nil {
			ports = s.ports(ctx)
		}
		r := s.examiner(ctx, a, ports, res[a], t)
		if ctx.Err() != nil {
			return ctx.Err() // essai coupé : résultat d'avant gardé
		}
		res[a], change = r, true
		if err := ecrire(ctx, s.DB, res, t); err != nil { // après chaque adresse : la page avance
			return err
		}
	}
	if !change {
		return nil
	}
	return ecrire(ctx, s.DB, res, t)
}

func (s *Suivi) ports(ctx context.Context) []int {
	out := slices.Clone(portsConnus)
	if s.EnEcoute != nil {
		for _, p := range s.EnEcoute(ctx) {
			if p > 0 && p < 65536 && len(out) < maxPorts && !slices.Contains(out, p) {
				out = append(out, p)
			}
		}
	}
	return out
}

func (s *Suivi) permise(a netip.Addr) bool {
	if s.Permise != nil {
		return s.Permise(a)
	}
	return !adresses.InterditeServeurAddr(a)
}

func (s *Suivi) connecter(ctx context.Context, cible string) error {
	if s.Connecter != nil {
		return s.Connecter(ctx, cible)
	}
	d := net.Dialer{Timeout: delaiPort, Control: adresses.Controle(adresses.InterditeServeur, "refusée")}
	c, err := d.DialContext(ctx, "tcp", cible)
	if err != nil {
		return err
	}
	return c.Close()
}

func (s *Suivi) examiner(ctx context.Context, adresse string, ports []int, avant Resultat, t time.Time) Resultat {
	r := avant
	r.Le, r.Essais, r.Erreur = t.Unix(), len(ports), ""
	a, err := netip.ParseAddr(adresse)
	if err != nil || !s.permise(a) {
		r.Erreur = "adresse refusée : adresse publique seulement"
		return r
	}
	repond := false // une réponse, même un refus
	essayer := func(liste []int) (ouverts []int, sansRoute bool) {
		var mu sync.Mutex
		var wg sync.WaitGroup
		places := make(chan struct{}, paralleles)
		for _, p := range liste {
			places <- struct{}{}
			wg.Go(func() {
				defer func() { <-places }()
				defer gardien.Rattraper("ports vus d'Internet")
				err := s.connecter(ctx, net.JoinHostPort(a.String(), strconv.Itoa(p)))
				mu.Lock()
				defer mu.Unlock()
				repond = repond || err == nil || errors.Is(err, syscall.ECONNREFUSED)
				if err == nil {
					ouverts = append(ouverts, p)
				} else if errors.Is(err, syscall.ENETUNREACH) || errors.Is(err, syscall.EADDRNOTAVAIL) {
					sansRoute = true
				}
			})
		}
		wg.Wait()
		return ouverts, sansRoute
	}
	ouverts, sansRoute := essayer(ports)
	if sansRoute && len(ouverts) == 0 {
		r.Erreur = "le serveur ne peut pas joindre cette adresse (pas d'IPv6 ?)"
		return r
	}
	// Un pare-feu qui accepte tout, ou un filtre anti-attaque chez
	// l'hébergeur : le résultat ne dit rien.
	if len(ouverts) > len(ports)/2 {
		r.Erreur = "répond sur presque tous les ports : résultat ignoré (filtre de l'hébergeur ?)"
		return r
	}
	// Ouvert la dernière fois et plus maintenant : un second essai.
	var perdus []int
	for _, p := range avant.Ouverts() {
		if !slices.Contains(ouverts, p.Port) {
			perdus = append(perdus, p.Port)
		}
	}
	if len(perdus) > 0 {
		encore, _ := essayer(perdus)
		ouverts = append(ouverts, encore...)
	}
	if !repond && (!avant.Fait() || len(avant.Ouverts()) > 0) {
		if avant.Muet == 0 {
			r.Muet = t.Unix()
		}
		if t.Sub(time.Unix(r.Muet, 0)) < apresSilence {
			r.Erreur = "aucune réponse : nouvel essai dans une heure"
			return r
		}
	}
	slices.Sort(ouverts)
	r.Ports, r.Muet = nil, 0
	for _, p := range avant.Ports {
		if i, ok := slices.BinarySearch(ouverts, p.Port); ok {
			if t.Sub(time.Unix(p.Derniere, 0)) >= rouvert && p.Derniere < avant.Complet {
				p.Premiere, p.Apparu = t.Unix(), true
			}
			p.Derniere = t.Unix()
			ouverts = slices.Delete(ouverts, i, i+1)
		} else if t.Sub(time.Unix(p.Derniere, 0)) > garder {
			continue
		}
		r.Ports = append(r.Ports, p)
	}
	for _, p := range ouverts {
		r.Ports = append(r.Ports, Port{Port: p, Premiere: t.Unix(), Derniere: t.Unix(),
			Apparu: avant.Fait() && (slices.Contains(avant.Essayes, p) || !slices.Contains(portsConnus, p))})
	}
	slices.SortFunc(r.Ports, func(x, y Port) int { return x.Port - y.Port })
	r.Complet, r.Essayes, r.Silence = t.Unix(), ports, !repond
	return r
}

// --- Réglage et résultats ----------------------------------------------------

// Lire : adresses à essayer.
func Lire(ctx context.Context, db *sql.DB) (l []string, err error) {
	return l, lireJSON(ctx, db, cleReglage, &l)
}

// CleReglage : pour l'écriture auditée faite par l'interface.
func CleReglage() string { return cleReglage }

// Resultats : par adresse.
func Resultats(ctx context.Context, db *sql.DB) (map[string]Resultat, error) {
	m := map[string]Resultat{}
	err := lireJSON(ctx, db, cleResultat, &m)
	return m, err
}

func lireJSON(ctx context.Context, db *sql.DB, cle string, v any) error {
	var brut string
	err := db.QueryRowContext(ctx, `SELECT valeur FROM reglages WHERE cle = ?`, cle).Scan(&brut)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal([]byte(brut), v)
}

func ecrire(ctx context.Context, db *sql.DB, m map[string]Resultat, t time.Time) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, `INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, ?, ?, 'mirador')
		ON CONFLICT(cle) DO UPDATE SET valeur = excluded.valeur, modifie_le = excluded.modifie_le`, cleResultat, string(b), t.Unix())
	return err
}

// Valider : adresses écrites par l'administrateur, une par ligne ou séparées
// par des virgules ; sans doublon.
func Valider(mots []string) ([]string, error) {
	out := []string{}
	for _, m := range mots {
		a, err := netip.ParseAddr(m)
		if err != nil {
			return nil, errors.New("pas une adresse IP : " + couper(m))
		}
		a = a.Unmap().WithZone("")
		if adresses.InterditeServeurAddr(a) {
			return nil, errors.New("adresse publique seulement : " + a.String())
		}
		if !slices.Contains(out, a.String()) {
			out = append(out, a.String())
		}
	}
	if len(out) > MaxAdresses {
		return nil, errors.New("seize adresses au plus")
	}
	return out, nil
}

func couper(s string) string {
	if r := []rune(s); len(r) > 45 {
		return string(r[:45]) + "…"
	}
	return s
}

func triSansDoublon(l []int) []int {
	slices.Sort(l)
	return slices.Compact(l)
}
