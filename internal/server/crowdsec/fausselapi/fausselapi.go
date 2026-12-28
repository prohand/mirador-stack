// SPDX-License-Identifier: GPL-3.0-or-later

// Package fausselapi : une fausse API locale de CrowdSec, pour les tests et la
// démonstration. Mêmes adresses, mêmes refus et mêmes formes que la vraie.
package fausselapi

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	Compte     = "mirador"
	MotDePasse = "mot-de-passe-de-test" // #nosec G101 -- identifiants inventés, pour les essais
)

type Decision struct {
	ID                                       int64
	Genre, Portee, Valeur, Origine, Scenario string
	Fin                                      time.Time
}

type Alerte struct {
	ID                                          int64
	T                                           time.Time
	Scenario, Machine, Valeur, Portee, Pays, AS string
	N                                           int
	Simulee                                     bool
	Evenements                                  []map[string]string
	Decisions                                   []Decision
}

// Serveur : à lire et changer sous Mu.
type Serveur struct {
	Mu         sync.Mutex
	Alertes    []Alerte
	Blanches   map[string]string // adresse ou plage → pourquoi
	Demandes   []string          // « GET /v1/alerts?… »
	Panne      int               // code rendu à tout ; 0 : marche
	SansListes bool              // version ancienne
	Jeton      int               // en changer : les anciens sont refusés
	Mefiant    bool              // mirador n'est pas une adresse de confiance
	Mesures    string            // page /metrics
	id         int64
}

// Ajouter : numéros donnés s'ils manquent.
func (s *Serveur) Ajouter(a Alerte) int64 {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	return s.ajouter(a)
}

func (s *Serveur) ajouter(a Alerte) int64 {
	s.id++
	a.ID = s.id
	if a.Portee == "" {
		a.Portee = "Ip"
	}
	for i := range a.Decisions {
		s.id++
		d := &a.Decisions[i]
		d.ID = s.id
		if d.Valeur == "" {
			d.Valeur, d.Portee = a.Valeur, a.Portee
		}
		if d.Genre == "" {
			d.Genre = "ban"
		}
		if d.Origine == "" {
			d.Origine = "crowdsec"
		}
		if d.Scenario == "" {
			d.Scenario = a.Scenario
		}
	}
	s.Alertes = append(s.Alertes, a)
	return a.ID
}

var reAgent = regexp.MustCompile(`^[^/ ]+/[^/ ]+$`)

func (s *Serveur) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	s.Demandes = append(s.Demandes, r.Method+" "+r.URL.RequestURI())
	if r.URL.Path == "/metrics" && s.Mesures != "" {
		_, _ = io.WriteString(w, s.Mesures)
		return
	}
	rendre := func(code int, v any) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(v)
	}
	jeton := "jeton-" + strconv.Itoa(s.Jeton)
	switch {
	case s.Panne != 0:
		rendre(s.Panne, map[string]string{"message": "panne"})
		return
	case r.URL.Path == "/v1/watchers/login" && r.Method == http.MethodPost:
		var x struct {
			Compte string `json:"machine_id"`
			MDP    string `json:"password"`
		}
		if json.NewDecoder(r.Body).Decode(&x) != nil || !reAgent.MatchString(r.UserAgent()) || x.Compte != Compte || x.MDP != MotDePasse {
			rendre(http.StatusUnauthorized, map[string]any{"code": 401, "message": "incorrect Username or Password"})
			return
		}
		rendre(http.StatusOK, map[string]any{"code": 200, "expire": time.Now().Add(time.Hour).Format(time.RFC3339), "token": jeton})
		return
	case r.Header.Get("Authorization") != "Bearer "+jeton:
		rendre(http.StatusUnauthorized, map[string]any{"code": 401, "message": "cookie token is empty"})
		return
	}
	reste, _ := strings.CutPrefix(r.URL.Path, "/v1/")
	switch {
	case reste == "heartbeat":
		w.WriteHeader(http.StatusOK)
	case reste == "alerts" && r.Method == http.MethodGet:
		s.lister(w, r, rendre)
	case strings.HasPrefix(reste, "alerts/"):
		id, _ := strconv.ParseInt(strings.TrimPrefix(reste, "alerts/"), 10, 64)
		i := slices.IndexFunc(s.Alertes, func(a Alerte) bool { return a.ID == id })
		switch {
		case i < 0:
			rendre(http.StatusNotFound, m{"message": "object not found"})
		case r.Method == http.MethodGet:
			rendre(http.StatusOK, s.Alertes[i].json(time.Now()))
		case s.Mefiant:
			rendre(http.StatusForbidden, m{"message": "access forbidden from this IP (192.0.2.1)"})
		default:
			s.Alertes = slices.Delete(s.Alertes, i, i+1)
			rendre(http.StatusOK, m{"nbDeleted": "1"})
		}
	case reste == "alerts" && r.Method == http.MethodPost:
		s.creer(r, rendre)
	case strings.HasPrefix(reste, "decisions") && r.Method == http.MethodDelete:
		id, _ := strconv.ParseInt(strings.TrimPrefix(reste, "decisions/"), 10, 64)
		n := s.lever(func(d Decision) bool { return d.ID == id || id == 0 && d.Valeur == r.URL.Query().Get("value") })
		rendre(http.StatusOK, map[string]string{"nbDeleted": strconv.Itoa(n)})
	case strings.HasPrefix(reste, "allowlists/check/") && !s.SansListes:
		pourquoi := s.blanche(strings.TrimPrefix(reste, "allowlists/check/"))
		if pourquoi == "" {
			rendre(http.StatusOK, map[string]any{})
			return
		}
		rendre(http.StatusOK, map[string]any{"allowlisted": true, "reason": pourquoi})
	case reste == "allowlists" && !s.SansListes:
		l := []map[string]any{}
		for v, d := range s.Blanches {
			l = append(l, map[string]any{"value": v, "description": d, "created_at": "2026-12-01T10:00:00.000Z", "expiration": "0001-01-01T00:00:00.000Z"})
		}
		rendre(http.StatusOK, []map[string]any{{"name": "bureau", "description": "Nos adresses", "created_at": "2026-12-01T10:00:00.000Z", "updated_at": "2026-12-01T10:00:00.000Z", "items": l}})
	default:
		rendre(http.StatusNotFound, map[string]string{"message": "Page or Method not found"})
	}
}

func (s *Serveur) blanche(v string) string {
	x, err := netip.ParsePrefix(v)
	if err != nil {
		a, err := netip.ParseAddr(v)
		if err != nil {
			return ""
		}
		x = netip.PrefixFrom(a, a.BitLen())
	}
	for b, d := range s.Blanches {
		p, err := netip.ParsePrefix(b)
		if err != nil {
			a := netip.MustParseAddr(b)
			p = netip.PrefixFrom(a, a.BitLen())
		}
		if p.Overlaps(x) {
			return b + " from bureau (" + d + ")"
		}
	}
	return ""
}

func (s *Serveur) lever(vise func(Decision) bool) (n int) {
	t := time.Now()
	for i := range s.Alertes {
		for j := range s.Alertes[i].Decisions {
			if d := &s.Alertes[i].Decisions[j]; d.Fin.After(t) && vise(*d) {
				d.Fin = t
				n++
			}
		}
	}
	return n
}

func (s *Serveur) lister(w http.ResponseWriter, r *http.Request, rendre func(int, any)) {
	t, v := time.Now(), r.URL.Query()
	for k := range v {
		if !strings.Contains(" since until limit include_capi has_active_decision simulated ", " "+k+" ") {
			rendre(http.StatusInternalServerError, map[string]string{"message": "filter parameter '" + k + "' is unknown: invalid filter"})
			return
		}
	}
	il := func(k string) (time.Time, bool) {
		d, err := time.ParseDuration(v.Get(k))
		return t.Add(-d), err == nil
	}
	depuis, a := il("since")
	jusqu, b := il("until")
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	fmt.Fprint(w, "[")
	n := 0
	for i := len(s.Alertes) - 1; i >= 0; i-- {
		x := s.Alertes[i]
		active := false
		for _, d := range x.Decisions {
			active = active || d.Fin.After(t)
		}
		if a && x.T.Before(depuis) || b && x.T.After(jusqu) || v.Get("has_active_decision") == "true" && !active || v.Get("simulated") == "false" && x.Simulee {
			continue
		}
		if n++; n > 1 {
			fmt.Fprint(w, ",")
		}
		brut, _ := json.Marshal(x.json(t))
		_, _ = w.Write(brut)
	}
	fmt.Fprint(w, "]")
}

type m = map[string]any

func (x Alerte) json(t time.Time) m {
	evts, ds := []m{}, []m{}
	for i, e := range x.Evenements {
		l := []m{}
		for k, v := range e {
			l = append(l, m{"key": k, "value": v})
		}
		evts = append(evts, m{"timestamp": x.T.Add(time.Duration(i) * time.Second).UTC().Truncate(time.Second).String(), "meta": l})
	}
	for _, d := range x.Decisions {
		ds = append(ds, m{"id": d.ID, "duration": d.Fin.Sub(t).Round(time.Second).String(), "origin": d.Origine, "scenario": d.Scenario, "scope": d.Portee, "simulated": x.Simulee, "type": d.Genre, "value": d.Valeur})
	}
	le := x.T.UTC().Format(time.RFC3339)
	return m{"id": x.ID, "uuid": fmt.Sprintf("u-%d", x.ID), "machine_id": x.Machine, "scenario": x.Scenario, "message": "Ip " + x.Valeur + " performed '" + x.Scenario + "'", "events_count": x.N, "start_at": le, "stop_at": le,
		"created_at": le, "capacity": 5, "leakspeed": "10s", "simulated": x.Simulee, "remediation": true, "scenario_hash": "", "scenario_version": "0.1", "labels": nil, "kind": "crowdsec", "events": evts, "decisions": ds,
		"meta": []m{}, "source": m{"scope": x.Portee, "value": x.Valeur, "ip": x.Valeur, "cn": x.Pays, "as_name": x.AS, "as_number": "64500", "latitude": 1.5, "longitude": 2.5}}
}

// creer : comme « cscli decisions add », avec les champs que CrowdSec exige.
func (s *Serveur) creer(r *http.Request, rendre func(int, any)) {
	var l []m
	if json.NewDecoder(r.Body).Decode(&l) != nil {
		rendre(http.StatusBadRequest, m{"message": "json"})
		return
	}
	ids := []string{}
	for _, a := range l {
		for _, k := range []string{"capacity", "events", "events_count", "leakspeed", "message", "scenario", "scenario_hash", "scenario_version", "simulated", "source", "start_at", "stop_at"} {
			if a[k] == nil {
				rendre(http.StatusInternalServerError, m{"message": k + " in body is required"})
				return
			}
		}
		src, _ := a["source"].(m)
		x := Alerte{T: time.Now(), Scenario: fmt.Sprint(a["scenario"]), Machine: Compte, Valeur: fmt.Sprint(src["value"]), Portee: fmt.Sprint(src["scope"]), N: 1}
		ds, _ := a["decisions"].([]any)
		for _, y := range ds {
			d, _ := y.(m)
			duree, err := time.ParseDuration(fmt.Sprint(d["duration"]))
			if err != nil {
				rendre(http.StatusInternalServerError, m{"message": "duration"})
				return
			}
			x.Decisions = append(x.Decisions, Decision{Genre: fmt.Sprint(d["type"]), Portee: fmt.Sprint(d["scope"]), Valeur: fmt.Sprint(d["value"]), Origine: fmt.Sprint(d["origin"]), Scenario: fmt.Sprint(d["scenario"]), Fin: x.T.Add(duree)})
		}
		ids = append(ids, strconv.FormatInt(s.ajouter(x), 10))
	}
	rendre(http.StatusCreated, ids)
}
