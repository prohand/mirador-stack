// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"encoding/json"
	"net"
	"sync"
	"time"

	"mirador-stack/internal/adresses"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/heuresure"
	"mirador-stack/internal/server/stockage"
	essais "mirador-stack/internal/sondes"
)

// Sondes faites depuis le serveur (SPEC § 48) : « vue de l'extérieur ».
// La liste est relue toutes les 30 s ; une tâche par sonde. Résultats
// écrits dans la base des métriques comme ceux du collecteur (job="sondes",
// instance="mirador-server").
//
// Adresses refusées depuis le serveur : boucle locale, réseaux privés,
// lien local, CGNAT, multicast, réservées, non spécifiée (y compris
// écrites en IPv6). Une sonde ne peut donc pas viser le serveur lui-même
// ni les conteneurs voisins (Docker).

type sondeur struct {
	s         *Serveur
	mu        sync.Mutex
	taches    map[string]context.CancelFunc // réglage (JSON) → arrêt
	signaux   map[string]chan struct{}      // nom → « essayer maintenant »
	traces    map[string]chan struct{}      // nom → « tracer le chemin » (SPEC § 248.8)
	suites    *essais.Suites                // essais ratés de suite (SPEC § 274)
	resultats map[string]essais.Resultat    // nom → dernier essai (page Sondes)
}

// refuserDepuisServeur : adresses interdites aux sondes du serveur (liste
// commune du paquet adresses, revue du 28/11 : CGNAT, 0.0.0.0/8,
// 198.18.0.0/15, 240.0.0.0/4, formes IPv6 qui contiennent une IPv4…).
func refuserDepuisServeur(ip net.IP) bool { return adresses.InterditeServeur(ip) }

func (x *sondeur) boucle(ctx context.Context) {
	x.taches = map[string]context.CancelFunc{}
	x.signaux = map[string]chan struct{}{}
	x.traces = map[string]chan struct{}{}
	x.suites = essais.OuvrirSuites(x.s.chemin("sondes-suites.json"), heuresure.Maintenant())
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		x.ajuster(ctx)
		if !x.attendre(ctx, t.C) {
			return
		}
	}
}

// attendre : jusqu'au prochain tour (faux : arrêt). Pendant l'attente, les
// demandes « Vérifier maintenant » (SPEC § 108) sont passées aux sondes.
func (x *sondeur) attendre(ctx context.Context, tour <-chan time.Time) bool {
	for {
		select {
		case <-ctx.Done():
			return false
		case <-tour:
			return true
		case nom := <-flotte.EssaisServeur():
			x.mu.Lock()
			if ch := x.signaux[nom]; ch != nil {
				select {
				case ch <- struct{}{}:
				default: // un essai est déjà demandé
				}
			}
			x.mu.Unlock()
		case nom := <-flotte.TracesServeur():
			x.mu.Lock()
			if ch := x.traces[nom]; ch != nil {
				select {
				case ch <- struct{}{}:
				default:
				}
			}
			x.mu.Unlock()
		}
	}
}

// ajuster : lance les sondes nouvelles, arrête celles retirées ou changées.
func (x *sondeur) ajuster(ctx context.Context) {
	liste, err := flotte.LireSondes(ctx, x.s.db)
	if err != nil {
		x.s.journal.Warn("sondes du serveur", "erreur", err)
		return
	}
	voulues := map[string]essais.Sonde{}
	for _, s := range liste {
		if s.Depuis != essais.ServeurLocal || s.Pause { // en pause : pas faite (SPEC § 244)
			continue
		}
		cle, _ := json.Marshal(s)
		voulues[string(cle)] = s
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	for cle, arreter := range x.taches {
		if _, ok := voulues[cle]; !ok {
			arreter()
			delete(x.taches, cle)
		}
	}
	// Noms gardés, une seule fois (avant le 12/12 : chaque nom comparé à
	// toutes les sondes, 1 million de comparaisons avec 1 000 sondes).
	noms := make(map[string]bool, len(voulues))
	for _, s := range voulues {
		noms[s.Nom] = true
	}
	for nom := range x.signaux {
		if !noms[nom] {
			delete(x.signaux, nom)
			delete(x.traces, nom)
		}
	}
	// Dernier résultat des sondes retirées : oublié (relecture du 21/11).
	for nom := range x.resultats {
		if !noms[nom] {
			delete(x.resultats, nom)
		}
	}
	for cle, s := range voulues {
		if _, ok := x.taches[cle]; ok {
			continue
		}
		c, arreter := context.WithCancel(ctx)
		x.taches[cle] = arreter
		ch, tr := make(chan struct{}, 1), make(chan struct{}, 1)
		x.signaux[s.Nom], x.traces[s.Nom] = ch, tr
		o := essais.Options{Refuser: refuserDepuisServeur, Maintenant: ch, TracerMaintenant: tr, Suites: x.suites,
			Tracer: func(s essais.Sonde, t essais.Trace) { x.rendreTrace(c, s, t) }}
		go x.s.gardien.Tourner(c, "sondes du serveur", false, func(c context.Context) {
			essais.Tourner(c, s, o, func(s essais.Sonde, r essais.Resultat) { x.rendre(c, s, r) })
		})
	}
}

// rendre : séries d'un essai, comme celles du collecteur.
func (x *sondeur) rendre(ctx context.Context, s essais.Sonde, r essais.Resultat) {
	x.mu.Lock()
	if x.resultats == nil {
		x.resultats = map[string]essais.Resultat{}
	}
	x.resultats[s.Nom] = r
	x.mu.Unlock()
	ms := heuresure.Maintenant().UnixMilli()
	var series []stockage.Serie
	ajout := func(nom string, v float64, extra ...string) {
		var se stockage.Serie
		se.Remplacer("__name__", nom)
		se.Remplacer("instance", InstanceServeur)
		se.Remplacer("job", "sondes")
		for _, e := range essais.Etiquettes(s) {
			se.Remplacer(e[0], e[1])
		}
		for k := 0; k+1 < len(extra); k += 2 {
			se.Remplacer(extra[k], extra[k+1])
		}
		se.Points = []stockage.Point{{T: ms, V: v}}
		series = append(series, se)
	}
	for nom, v := range essais.Valeurs(s, r) {
		ajout(nom, v)
	}
	if !r.OK {
		ajout("mirador_sonde_erreur", 1, "erreur", r.Erreur)
	}
	if err := x.s.met.Ecrire(ctx, series); err != nil && ctx.Err() == nil {
		x.s.journal.Warn("sonde du serveur : écriture", "sonde", s.Nom, "erreur", err)
	}
	x.s.sondeEssayee(0, s.Nom, r.EchecsSuite)
}

// rendreTrace : séries d'une trace (SPEC § 248.8), comme celles du
// collecteur : job="sondes", sonde, trace (heure), saut, adresse.
func (x *sondeur) rendreTrace(ctx context.Context, s essais.Sonde, t essais.Trace) {
	ms := heuresure.Maintenant().UnixMilli()
	var series []stockage.Serie
	for _, v := range essais.ValeursTrace(t) {
		var se stockage.Serie
		se.Remplacer("__name__", v.Nom)
		se.Remplacer("instance", InstanceServeur)
		se.Remplacer("job", "sondes")
		se.Remplacer("sonde", s.Nom)
		se.Remplacer("trace", essais.EtiquetteTrace(t))
		for _, e := range v.Etiquettes {
			se.Remplacer(e[0], e[1])
		}
		se.Points = []stockage.Point{{T: ms, V: v.Valeur}}
		series = append(series, se)
	}
	if err := x.s.met.Ecrire(ctx, series); err != nil && ctx.Err() == nil {
		x.s.journal.Warn("sonde du serveur : écriture de la trace", "sonde", s.Nom, "erreur", err)
	}
}

// nomsMachines : pour le moteur d'alertes (alertes.Options.Machines). Noms
// de toutes les machines du parc (tous statuts, équipements compris), plus
// celui du serveur (ses propres séries). Un ancien nom n'y est pas : les
// alertes d'une machine supprimée ou renommée se ferment (SPEC § 156).
func (s *Serveur) nomsMachines(ctx context.Context) (map[string]bool, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT nom FROM machines`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	noms := map[string]bool{InstanceServeur: true}
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		noms[n] = true
	}
	if err := rows.Err(); err != nil {
		return nil, err // lecture coupée : liste partielle refusée (rien fermé à tort)
	}
	return noms, nil
}

// nomsSondes : sondes actives, pour le moteur d'alertes. Les alertes
// d'une sonde supprimée, mise en pause ou changée (cible, type, « faite
// depuis ») se ferment tout de suite (SPEC § 244).
func (s *Serveur) nomsSondes(ctx context.Context) (map[string]alertes.SondeConnue, error) {
	liste, err := flotte.LireSondes(ctx, s.db)
	if err != nil {
		return nil, err
	}
	noms := make(map[string]alertes.SondeConnue, len(liste))
	for _, x := range liste {
		if x.Pause {
			continue
		}
		inst := x.Depuis
		if inst == essais.ServeurLocal {
			inst = InstanceServeur
		}
		noms[x.Nom] = alertes.SondeConnue{Instance: inst, Type: x.Type, Cible: x.Cible}
	}
	return noms, nil
}
