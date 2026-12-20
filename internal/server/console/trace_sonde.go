// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"errors"
	"net/url"
	"sort"
	"strconv"
	"time"

	"mirador-stack/internal/server/flotte"
	essais "mirador-stack/internal/sondes"
)

// Chemin réseau d'une sonde (SPEC § 248.8) : dernière trace (7 jours), lue
// dans les métriques ; tracée par le serveur ou le collecteur quand la
// sonde tombe en échec, ou sur demande (sondes du serveur).

type sautVue struct {
	Num     int
	Adresse string // vide : pas de réponse
	Duree   string // « 12 ms »
}

type traceVue struct {
	Le       time.Time
	Sauts    []sautVue
	Atteinte bool
	Erreur   string
}

// traceSonde : la dernière trace de la sonde s ; nil s'il n'y en a pas.
func (c *Console) traceSonde(ctx context.Context, s essais.Sonde, t time.Time) *traceVue {
	if c.lecteur == nil || !reValeurVariable.MatchString(s.Nom) || !reValeurVariable.MatchString(s.Depuis) {
		return nil
	}
	inst := s.Depuis
	if inst == essais.ServeurLocal {
		inst = instanceServeur
	}
	sel := `{instance="` + inst + `", sonde="` + s.Nom + `"}`
	ech, err := c.instant(ctx, `last_over_time(mirador_sonde_trace_atteinte`+sel+`[7d])`, t)
	if err != nil || len(ech) == 0 {
		return nil
	}
	// La plus récente (étiquette « trace » : heure en secondes).
	var plus int64
	atteinte := false
	for _, e := range ech {
		if n, err := strconv.ParseInt(e.Etiquettes.Get("trace"), 10, 64); err == nil && n > plus {
			plus, atteinte = n, e.Valeur == 1
		}
	}
	if plus == 0 {
		return nil
	}
	v := &traceVue{Le: time.Unix(plus, 0), Atteinte: atteinte}
	selT := `{instance="` + inst + `", sonde="` + s.Nom + `", trace="` + strconv.FormatInt(plus, 10) + `"}`
	if ech, err := c.instant(ctx, `last_over_time(mirador_sonde_trace_saut`+selT+`[7d])`, t); err == nil {
		for _, e := range ech {
			n, err := strconv.Atoi(e.Etiquettes.Get("saut"))
			if err != nil {
				continue
			}
			sv := sautVue{Num: n}
			if a := e.Etiquettes.Get("adresse"); a != "*" {
				sv.Adresse = a
				sv.Duree = dureeMs(time.Duration(e.Valeur * float64(time.Second)))
			}
			v.Sauts = append(v.Sauts, sv)
		}
		sort.Slice(v.Sauts, func(a, b int) bool { return v.Sauts[a].Num < v.Sauts[b].Num })
	}
	if ech, err := c.instant(ctx, `last_over_time(mirador_sonde_trace_erreur`+selT+`[7d])`, t); err == nil && len(ech) > 0 {
		v.Erreur = ech[0].Etiquettes.Get("erreur")
	}
	return v
}

// dureeMs : « 0,4 ms », « 12 ms ».
func dureeMs(d time.Duration) string {
	ms := float64(d) / float64(time.Millisecond)
	if ms < 10 {
		return strconv.FormatFloat(ms, 'f', 1, 64) + " ms"
	}
	return strconv.FormatFloat(ms, 'f', 0, 64) + " ms"
}

// postTraceSonde : « Tracer le chemin » (sondes du serveur seulement ; une
// demande toutes les 10 s au plus, comme « Vérifier maintenant »).
func (c *Console) postTraceSonde(q *req) {
	ctx := q.r.Context()
	nom := q.r.PathValue("nom")
	retour := "/probes/" + url.PathEscape(nom)
	err := func() error {
		liste, err := flotte.LireSondes(ctx, c.db)
		if err != nil {
			return err
		}
		for _, s := range liste {
			if s.Nom != nom {
				continue
			}
			if s.Depuis != essais.ServeurLocal {
				return errors.New("chemin tracé à la demande pour les sondes du serveur seulement")
			}
			if s.Pause || essais.HoteSonde(s) == "" {
				return errors.New("sonde en pause ou sans hôte")
			}
			cle := "trace:" + nom
			essaisRecents.mu.Lock()
			defer essaisRecents.mu.Unlock()
			if q.t.Sub(essaisRecents.m[cle]) < intervalleEssai {
				return errors.New("trace déjà demandée il y a moins de 10 s")
			}
			essaisRecents.m[cle] = q.t
			flotte.DemanderTrace(nom)
			return nil
		}
		return errors.New("sonde introuvable")
	}()
	if err == nil {
		retour = avecEssai(retour, q.t)
	}
	c.retour(q, retour+"#chemin", err, "chemin demandé (résultat dans la minute)")
}
