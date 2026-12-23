// SPDX-License-Identifier: GPL-3.0-or-later

package changements

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/base"
)

func baseEtat(t *testing.T) *sql.DB {
	t.Helper()
	d := t.TempDir()
	db, err := base.Ouvrir(filepath.Join(d, "mirador.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := base.Migrer(context.Background(), db, filepath.Join(d, "copies")); err != nil {
		t.Fatal(err)
	}
	return db
}

// tailleEtat : octets comptés pour une part (« pkg|web1 »), en mémoire et en base.
func tailleEtat(t *testing.T, d *Detecteur, p string) (memoire, table int) {
	t.Helper()
	for k, v := range d.etat {
		if part(k) == p {
			memoire += len(k) + len(v) + fraisCle
		}
	}
	if err := d.DB.QueryRow(`SELECT coalesce(sum(length(cle) + length(valeur) + ?), 0) FROM changements_etat
		WHERE substr(cle, 1, ?) = ?`, fraisCle, len(p)+1, p+"|").Scan(&table); err != nil {
		t.Fatal(err)
	}
	return memoire, table
}

// Revue du 23/12 : une machine compromise envoie chaque heure 1 000 paquets
// inventés, datés de 2096. Avant, tout était gardé pour toujours, en mémoire
// et en base, même après un redémarrage du serveur.
func TestEtatPaquetsBorne(t *testing.T) {
	ctx := context.Background()
	db := baseEtat(t)
	t0 := time.Date(2026, 12, 23, 3, 0, 0, 0, time.UTC)
	boot := float64(t0.Add(-48 * time.Hour).Unix())
	l := fauxLecteur{eBoot: {ech(boot, "instance", "pirate"), ech(boot, "instance", "web1")}}
	det := &Detecteur{DB: db, Lecteur: l}
	tour := func(dt time.Duration) {
		t.Helper()
		if err := det.Tour(ctx, t0.Add(dt)); err != nil {
			t.Fatal(err)
		}
	}
	tour(0)
	const heures = 4
	for h := 1; h <= heures; h++ {
		var es []alertes.Echantillon
		for i := range 1000 {
			es = append(es, ech(4e9, "instance", "pirate", "from", "", "package", fmt.Sprintf("p%d-%d", h, i), "to", strings.Repeat("x", 900)))
		}
		if h >= 2 { // une vraie machine met jq à jour pendant ce temps
			es = append(es, ech(float64(t0.Add(2*time.Hour).Unix()), "instance", "web1", "package", "jq", "from", "1.6", "to", "1.7.1"))
		}
		l[ePaquets] = es
		tour(time.Duration(h) * time.Hour)
	}
	if cs, _ := Lister(ctx, db, "web1", time.Time{}, 50); len(cs) != 1 || cs[0].Detail != "jq 1.6 → 1.7.1" {
		t.Errorf("web1 : %+v", cs)
	}
	if cs, _ := Lister(ctx, db, "pirate", time.Time{}, 5000); len(cs) > heures {
		t.Errorf("pirate : %d lignes pour %d envois", len(cs), heures)
	}
	// Plus rien d'envoyé : sous le plafond dès le tour suivant.
	l[ePaquets] = nil
	tour(heures*time.Hour + time.Minute)
	if m, b := tailleEtat(t, det, "pkg|pirate"); m > partMax || b != m || m < partMax/2 {
		t.Errorf("état du pirate : %d octets en mémoire, %d en base (plafond %d)", m, b, partMax)
	}
	if _, ok := det.etat["pkg|web1|jq|1.7.1"]; !ok {
		t.Error("clé de web1 oubliée")
	}
	// Serveur redémarré : même état. Quatre jours plus tard : tout est oublié,
	// malgré la date de 2096.
	det = &Detecteur{DB: db, Lecteur: l}
	tour(heures*time.Hour + 2*time.Minute)
	if m, b := tailleEtat(t, det, "pkg|pirate"); m > partMax || b != m || m == 0 {
		t.Errorf("après redémarrage : %d octets en mémoire, %d en base", m, b)
	}
	tour((heures + 97) * time.Hour)
	if m, b := tailleEtat(t, det, "pkg|pirate"); m != 0 || b != 0 {
		t.Errorf("jamais oublié : %d octets en mémoire, %d en base", m, b)
	}
}

// Table déjà remplie par une version d'avant : lue par pages, ramenée sous le
// plafond, dates impossibles corrigées en base aussi.
func TestChargerEtatDejaEnorme(t *testing.T) {
	ctx := context.Background()
	db := baseEtat(t)
	t0 := time.Date(2026, 12, 23, 3, 0, 0, 0, time.UTC)
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	mettre := func(k, v string) {
		if _, err := tx.Exec(`INSERT INTO changements_etat(cle, valeur) VALUES (?, ?)`, k, v); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 2 * pageEtat { // nombre rond de pages : la dernière est vide
		mettre(fmt.Sprintf("pkg|pirate|p%d|%s", i, strings.Repeat("x", 900)), "4000000000")
	}
	hier := fmt.Sprint(t0.Add(-24 * time.Hour).Unix())
	mettre("boot|web1", "1766000000")
	mettre("pkg|web1|jq|1.7.1", hier)
	mettre("pkg|web1|bizarre|1", "abc")
	mettre("pkg|web1|demain|1", fmt.Sprint(t0.Add(24*time.Hour).Unix()))
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	det := &Detecteur{DB: db, Lecteur: fauxLecteur{}}
	if err := det.Tour(ctx, t0); err != nil {
		t.Fatal(err)
	}
	if m, b := tailleEtat(t, det, "pkg|pirate"); m > partMax || b != m || m == 0 {
		t.Errorf("état du pirate : %d octets en mémoire, %d en base (plafond %d)", m, b, partMax)
	}
	maintenant := fmt.Sprint(t0.Unix())
	for k, attendu := range map[string]string{
		"boot|web1": "1766000000", "pkg|web1|jq|1.7.1": hier, "pkg|web1|bizarre|1": maintenant,
		"pkg|web1|demain|1": maintenant + "+" + fmt.Sprint(t0.Add(24*time.Hour).Unix()),
	} {
		var v string
		if err := db.QueryRow(`SELECT valeur FROM changements_etat WHERE cle = ?`, k).Scan(&v); err != nil || v != attendu || det.etat[k] != v {
			t.Errorf("%s : %q en base (%v), %q en mémoire, attendu %q", k, v, err, det.etat[k], attendu)
		}
	}
	var futures int
	if err := db.QueryRow(`SELECT count(*) FROM changements_etat WHERE CAST(valeur AS INTEGER) > ?`, t0.Unix()).Scan(&futures); err != nil || futures != 0 {
		t.Errorf("%d dates dans le futur (%v)", futures, err)
	}
}

// Plafonds par famille et pour tout le parc : les plus anciennes clés d'abord,
// jamais une clé lue à ce tour, et les petites parts restent entières.
func TestSurplus(t *testing.T) {
	gros := strings.Repeat("x", 1000)
	remplir := func(d *Detecteur, p string, n int) {
		for i := range n {
			d.etat[fmt.Sprintf("%s|%04d|%s", p, i, gros)] = fmt.Sprint(1000 + i)
		}
	}
	oublier := func(d *Detecteur, vues map[string]bool) (parts map[string]int) {
		parts = map[string]int{}
		for _, k := range d.surplus(nil, vues) {
			if vues[k] {
				t.Errorf("clé lue à ce tour oubliée : %.20s", k)
			}
			parts[part(k)]++
			delete(d.etat, k)
		}
		return parts
	}

	d := &Detecteur{etat: map[string]string{"boot|web1": "1", "ct|web1|ha": "1|0|" + gros, "pkg|web1|jq|1": "1"}}
	for _, p := range []string{"pkg|pirate", "ct|pirate", "port|pirate"} {
		remplir(d, p, 600)
	}
	lue := "pkg|pirate|0000|" + gros // la plus ancienne, mais encore envoyée
	parts := oublier(d, map[string]bool{lue: true})
	if len(parts) != 3 || parts["pkg|pirate"] == 0 || parts["ct|pirate"] == 0 || parts["port|pirate"] == 0 {
		t.Errorf("parts coupées : %v", parts)
	}
	if d.etat[lue] == "" || d.etat["pkg|pirate|0001|"+gros] != "" || d.etat["pkg|pirate|0599|"+gros] == "" {
		t.Error("la plus ancienne clé pas lue doit partir en premier")
	}
	if len(oublier(d, nil)) != 0 {
		t.Error("deuxième passage : plus rien à oublier")
	}

	// 40 machines juste sous partMax : ~18 Mio, plus que le parc entier.
	d = &Detecteur{etat: map[string]string{}}
	for i := range 40 {
		remplir(d, fmt.Sprintf("pkg|pirate%d", i), 420)
	}
	remplir(d, "pkg|web1", 100)
	remplir(d, "port|web1", 100)
	parts = oublier(d, nil)
	if len(parts) != 40 || parts["pkg|web1"]+parts["port|web1"] != 0 {
		t.Errorf("%d parts coupées, web1 : %d et %d clés", len(parts), parts["pkg|web1"], parts["port|web1"])
	}
	total := 0
	for k, v := range d.etat {
		total += len(k) + len(v) + fraisCle
	}
	if total > etatMax {
		t.Errorf("parc : %d octets (plafond %d)", total, etatMax)
	}
}

// Une machine de la simulation : jq installé (pose), puis la même version
// réinstallée (repose). date1, date2 : erreur sur la date écrite dans
// dpkg.log (fuseau, horloge) ; horloge : erreur sur l'heure de l'agent.
type casPaquet struct {
	pose, repose, date1, date2, horloge time.Duration
	// ancien : agent d'avant le 21/11, qui envoyait encore après 48 h.
	ancien bool
}

// envoi : ce que l'agent envoie à l'heure t (dpkg.go : 48 h).
func (c casPaquet) envoi(t0, t time.Time, machine string) (es []alertes.Echantillon) {
	for i, x := range []struct{ pose, date time.Duration }{{c.pose, c.date1}, {c.repose, c.date2}} {
		le := t0.Add(x.pose + x.date)
		if t.Before(t0.Add(x.pose)) || !c.ancien && t.Add(c.horloge).Sub(le) >= 48*time.Hour {
			continue
		}
		es = append(es, ech(float64(le.Unix()), "instance", machine, "package", "jq", "from", []string{"", "1.7.1"}[i], "to", "1.7.1"))
	}
	return es
}

// La durée de vie d'un vrai paquet ne change pas : date d'installation +
// 4 jours, pas « vu pour la dernière fois » + 4 jours. La même version
// réinstallée ensuite est donc signalée (une clé repoussée la cacherait).
// Chaque cas est comparé à la règle d'origine, refaite ici : date gardée telle
// quelle, ménage toutes les 6 h.
func TestReinstallationSignalee(t *testing.T) {
	const h = time.Hour
	const annees = 10 * 365 * 24 * h
	var cas []casPaquet
	for _, pose := range []time.Duration{h, 3*h + 10*time.Minute} {
		for _, e := range []casPaquet{
			{}, // machine à l'heure
			{date1: 10 * time.Minute, date2: 10 * time.Minute, horloge: 10 * time.Minute},
			{date1: -10 * time.Minute, date2: -10 * time.Minute, horloge: -10 * time.Minute},
			{date1: 14 * h, date2: 14 * h}, {date1: -14 * h, date2: -14 * h}, // fuseau
			{date1: 60 * h, date2: 60 * h},
			{date1: annees}, {date2: annees}, {date1: annees, date2: annees}, {date1: -annees}, // horloge perdue
			{date1: -84 * h, date2: -84 * h, ancien: true}, // vieille date, encore envoyée
		} {
			for _, apres := range []time.Duration{12 * h, 60 * h, 95 * h, 100 * h, 104 * h, 110 * h, 130 * h} {
				e.pose, e.repose = pose, pose+apres
				cas = append(cas, e)
			}
		}
	}
	repere := len(cas) // machine à l'heure, réinstallation 110 h après
	cas = append(cas, casPaquet{pose: h, repose: 111 * h})

	for _, arret := range []struct{ debut, fin time.Duration }{{}, {30 * h, 36 * h}, {20 * h, 140 * h}} {
		t.Run(fmt.Sprintf("serveur arrêté de %v à %v", arret.debut, arret.fin), func(t *testing.T) {
			ctx := context.Background()
			db := baseEtat(t)
			t0 := time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)
			l := fauxLecteur{}
			for i := range cas {
				l[eBoot] = append(l[eBoot], ech(float64(t0.Add(-48*h).Unix()), "instance", fmt.Sprintf("m%d", i)))
			}
			det := &Detecteur{DB: db, Lecteur: l}
			gardee := make([]int64, len(cas)) // règle d'origine : date gardée (0 : aucune)
			attendu := make([]int, len(cas))
			var menage time.Time
			for dt := time.Duration(0); dt < 230*h; dt += 20 * time.Minute {
				if dt >= arret.debut && dt < arret.fin {
					det, menage = &Detecteur{DB: db, Lecteur: l}, time.Time{}
					continue
				}
				tt := t0.Add(dt)
				l[ePaquets] = nil
				for i, c := range cas {
					if dt == arret.fin {
						break // premier tour après un arrêt : les agents n'ont encore rien renvoyé
					}
					es := c.envoi(t0, tt, fmt.Sprintf("m%d", i))
					l[ePaquets] = append(l[ePaquets], es...)
					if gardee[i] == 0 {
						attendu[i] += len(es)
						for _, e := range es {
							gardee[i] = int64(e.Valeur)
						}
					}
				}
				if err := det.Tour(ctx, tt); err != nil {
					t.Fatal(err)
				}
				if tt.Sub(menage) >= 6*h {
					menage = tt
					for i := range gardee {
						if gardee[i] < tt.Add(-96*h).Unix() {
							gardee[i] = 0
						}
					}
				}
			}
			for i, c := range cas {
				cs, err := Lister(ctx, db, fmt.Sprintf("m%d", i), time.Unix(0, 0), 1000)
				if err != nil {
					t.Fatal(err)
				}
				n := 0
				for _, x := range cs {
					n += strings.Count(x.Detail, "jq ")
				}
				if n != attendu[i] {
					t.Errorf("%+v : %d signalements, %d avec la règle d'origine", c, n, attendu[i])
				}
				if i == repere && arret.fin == 0 && n != 2 {
					t.Errorf("réinstallation 110 h après : %d signalements au lieu de 2", n)
				}
			}
		})
	}
}
