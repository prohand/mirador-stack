// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"errors"
	"math"
	"sync/atomic"
	"testing"
	"time"

	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/stockage"
	"mirador-stack/internal/server/stockage/metriques"
)

// Données inventées des pages Disques, Taille des VM, Connexion Internet et
// Échéances (SPEC § 491 à 494).

// demoTrenteJours : un point toutes les cinq minutes sur 30 jours, jusqu'à 7 h
// avant maintenant (la suite est écrite ailleurs) ; jusqu'à maintenant pour
// la connexion Internet et les disques.
//
// Rendu heure par heure, du plus ancien au plus récent.
func demoTrenteJours(now time.Time) [][]stockage.Serie {
	heures := make([][]stockage.Serie, 30*24+1)
	const pas = 5 * time.Minute
	mk := func(nom, inst string, jusqua time.Duration, f func(i int, t time.Time) float64, etq ...string) {
		modele := stockage.Serie{Labels: []stockage.Label{{Nom: "__name__", Valeur: nom}, {Nom: "instance", Valeur: inst}}}
		for j := 0; j+1 < len(etq); j += 2 {
			modele.Remplacer(etq[j], etq[j+1])
		}
		i := 0
		for h := range heures {
			sr := stockage.Serie{Labels: modele.Labels}
			for range 12 {
				t := now.Add(-30*24*time.Hour + time.Duration(i)*pas)
				if v := f(i, t); !math.IsNaN(v) && !t.After(now.Add(jusqua)) {
					sr.Points = append(sr.Points, stockage.Point{T: t.UnixMilli(), V: v})
				}
				i++
			}
			if len(sr.Points) > 0 {
				heures[h] = append(heures[h], sr)
			}
		}
	}
	const passe, aussi = -7 * time.Hour, 30 * time.Minute
	fixe := func(v float64) func(int, time.Time) float64 { return func(int, time.Time) float64 { return v } }
	pve := []string{"job", "integrations/unix", "site", "maison", "env", "vm"}
	avec := func(etq ...string) []string { return append(append([]string{}, pve...), etq...) }
	// VM : une trop grande, une trop petite, une bien, une sans agent.
	for _, g := range []struct {
		id, typ          string
		coeurs, cpu      float64
		mem, memMax, pic float64
	}{{"101", "qemu", 4, .9, 5.1, 8, 0}, {"102", "lxc", 1, .02, .2, 1, 0}, {"103", "lxc", 2, 1.9, 1.95, 2, 0}} {
		mk("mirador_pve_invite_cpu_secondes_total", "pve1", passe, func(i int, _ time.Time) float64 { return float64(i) * 300 * g.cpu }, avec("id", g.id, "type", g.typ)...)
		mk("mirador_pve_invite_coeurs", "pve1", passe, fixe(g.coeurs), avec("id", g.id, "type", g.typ)...)
		mk("mirador_pve_invite_memoire_max_octets", "pve1", passe, fixe(g.memMax*(1<<30)), avec("id", g.id, "type", g.typ)...)
		mk("mirador_pve_invite_memoire_octets", "pve1", passe, fixe(g.mem*(1<<30)), avec("id", g.id, "type", g.typ)...)
	}
	mk("node_memory_MemTotal_bytes", "vm-docker", passe, fixe(8<<30), avec()...)
	mk("node_memory_MemAvailable_bytes", "vm-docker", passe, func(_ int, t time.Time) float64 { return (5.8 + .4*math.Sin(float64(t.Unix())/20000)) * (1 << 30) }, avec()...)
	// Disques : un à remplacer (secteurs en hausse, un en attente), un vieux
	// avec quelques secteurs stables, un SSD qui s'use.
	recent := func(depuis time.Duration, avant, apres float64) func(int, time.Time) float64 {
		return func(_ int, t time.Time) float64 {
			if now.Sub(t) > depuis {
				return avant
			}
			return apres
		}
	}
	attr := func(d, nom string, f func(int, time.Time) float64) {
		mk("smartctl_device_attribute", "pve1", aussi, f, avec("device", d, "attribute_name", nom, "attribute_value_type", "raw")...)
	}
	attr("sda", "Reallocated_Sector_Ct", fixe(4))
	attr("sda", "Current_Pending_Sector", fixe(0))
	attr("sda", "Offline_Uncorrectable", fixe(0))
	attr("sdb", "Reallocated_Sector_Ct", recent(5*24*time.Hour, 8, 24))
	attr("sdb", "Current_Pending_Sector", recent(2*24*time.Hour, 0, 3))
	attr("sdb", "Reported_Uncorrect", recent(2*24*time.Hour, 0, 1))
	for d, ans := range map[string]float64{"sda": 6.2, "sdb": 4.4, "nvme0": .7} {
		mk("smartctl_device_power_on_seconds", "pve1", aussi, func(_ int, t time.Time) float64 { return ans*365.25*86400 - now.Sub(t).Seconds() }, avec("device", d)...)
	}
	mk("smartctl_device_available_spare", "pve1", aussi, fixe(97), avec("device", "nvme0")...)
	mk("smartctl_device_media_errors", "pve1", aussi, fixe(0), avec("device", "nvme0")...)
	// Connexion Internet : pertes chaque soir, une vraie coupure, une cible en
	// panne pendant que l'autre répond.
	for n, cible := range map[string]string{"Internet 1": "1.1.1.1", "Internet 2": "9.9.9.9"} {
		etq := []string{"job", "sondes", "sonde", n, "type", "ping", "cible", cible}
		etat := func(i int, t time.Time) (ok, perte, duree float64) {
			ok, duree = 1, .011+.003*math.Abs(math.Sin(float64(i)*1.7))
			h, il := t.UTC().Hour(), now.Sub(t)
			if h >= 19 && h < 21 {
				perte, duree = .04+.05*math.Abs(math.Sin(float64(i))), duree+.045
			}
			if il > 75*time.Hour && il < 77*time.Hour || n == "Internet 2" && il > 40*time.Hour && il < 46*time.Hour {
				return 0, math.NaN(), 5
			}
			return ok, perte, duree
		}
		mk("mirador_sonde_succes", "collecteur-lan", aussi, func(i int, t time.Time) float64 { v, _, _ := etat(i, t); return v }, etq...)
		mk("mirador_sonde_perte_ratio", "collecteur-lan", aussi, func(i int, t time.Time) float64 { _, v, _ := etat(i, t); return v }, etq...)
		mk("mirador_sonde_duree_secondes", "collecteur-lan", aussi, func(i int, t time.Time) float64 { _, _, v := etat(i, t); return v }, etq...)
	}
	return heures
}

// demoHistorique : les 29 premiers jours, écrits avant le démarrage. Après, le
// stockage refuse un point de plus de 24 h.
func demoHistorique(t *testing.T, dossier string) {
	t.Helper()
	const garde = 60 * 24 * time.Hour
	// Base vide : les agrégats partent de l'heure de l'horloge, donc reculée.
	var recul atomic.Int64
	recul.Store(int64(garde / 2))
	m, err := metriques.Ouvrir(metriques.Options{Dossier: dossier, Reglages: metriques.Reglages{RetentionBrut: garde, RetentionAgrege: garde},
		Maintenant: func() time.Time { return time.Now().Add(-time.Duration(recul.Load())) }})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Agreger(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, heure := range demoTrenteJours(time.Now())[:29*24] {
		if err := m.Ecrire(t.Context(), heure); err != nil {
			t.Fatal(err)
		}
	}
	recul.Store(0)
	if err := errors.Join(m.Agreger(t.Context()), m.Fermer()); err != nil {
		t.Fatal(err)
	}
}

// demoEtatParc : ce qui est en base pour les échéances.
func demoEtatParc(ctx context.Context, s *Serveur, now time.Time) {
	_ = flotte.DefinirEcheances(ctx, s.db, "pve1", flotte.Echeances{Garantie: now.AddDate(0, 0, 48).Format(time.DateOnly), GarantieNote: "contrat du revendeur"}, "demo", now)
	_ = flotte.DefinirEcheances(ctx, s.db, "nas-backup", flotte.Echeances{Garantie: now.AddDate(1, 6, 0).Format(time.DateOnly)}, "demo", now)
}
