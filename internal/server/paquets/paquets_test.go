// SPDX-License-Identifier: GPL-3.0-or-later

package paquets

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/tsdb"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/base"
)

func baseTest(t *testing.T) *sql.DB {
	t.Helper()
	d := t.TempDir()
	db, err := base.Ouvrir(filepath.Join(d, "mirador.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := base.Migrer(context.Background(), db, filepath.Join(d, "copies")); err != nil {
		t.Fatal(err)
	}
	return db
}

// metriques : vraie base de métriques (les requêtes PromQL du suivi,
// sous-requête comprise, passent par le vrai moteur).
type metriques struct {
	t  *testing.T
	db *tsdb.DB
}

func nouvellesMetriques(t *testing.T) *metriques {
	o := tsdb.DefaultOptions()
	o.OutOfOrderTimeWindow = (30 * 24 * time.Hour).Milliseconds()
	db, err := tsdb.Open(t.TempDir(), nil, nil, o, nil)
	if err != nil {
		t.Fatal(err)
	}
	// 10 jours écrits d'un coup : sans ça, le rangement en blocs démarre
	// pendant la lecture, et le tout premier peut la faire rater (hasard vu
	// dans les contrôles GitHub le 22/12).
	db.DisableCompactions()
	t.Cleanup(func() { db.Close() })
	return &metriques{t, db}
}

// serie : une valeur toutes les 5 min sur [debut, fin].
func (m *metriques) serie(v float64, debut, fin time.Time, kv ...string) {
	m.t.Helper()
	app := m.db.Appender(context.Background())
	for ts := debut; !ts.After(fin); ts = ts.Add(5 * time.Minute) {
		if _, err := app.Append(0, labels.FromStrings(kv...), ts.UnixMilli(), v); err != nil {
			m.t.Fatal(err)
		}
	}
	if err := app.Commit(); err != nil {
		m.t.Fatal(err)
	}
}

func (m *metriques) paquet(inst, nom, avant, apres, sec string, debut, fin time.Time) {
	m.serie(1, debut, fin, "__name__", "apt_upgrade_package", "instance", inst, "package", nom, "from", avant, "to", apres, "security", sec)
}

func (m *metriques) lecteur() Lecteur {
	return alertes.NouveauLecteur(m.db, slog.New(slog.DiscardHandler))
}

func lire(t *testing.T, db *sql.DB, machine string) map[string]Attente {
	t.Helper()
	l, err := Lire(context.Background(), db, machine)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]Attente{}
	for k, a := range l {
		out[k.Paquet+"|"+k.Avant] = a
	}
	return out
}

func proche(a, b time.Time, marge time.Duration) bool {
	d := a.Sub(b)
	return d >= -marge && d <= marge
}

func TestTour(t *testing.T) {
	ctx := context.Background()
	db := baseTest(t)
	m := nouvellesMetriques(t)
	t0 := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)

	// web1 : openssl (sécurité) depuis 3 jours, curl depuis 10 jours (plus
	// vieux que l'historique lu), un nouveau paquet depuis 1 h.
	m.paquet("web1", "openssl", "3.0.15", "3.0.17", "1", t0.Add(-72*time.Hour), t0)
	m.paquet("web1", "curl", "7.88.1-8", "7.88.1-12", "0", t0.Add(-240*time.Hour), t0.Add(20*time.Minute))
	m.paquet("web1", "linux-image-6.1.0-37", "", "6.1.0-37", "0", t0.Add(-time.Hour), t0.Add(20*time.Minute))
	// nas : à jour ; ses anciennes lignes doivent partir.
	m.serie(0, t0.Add(-time.Hour), t0.Add(20*time.Minute), "__name__", "apt_upgrades_pending", "instance", "nas")
	m.serie(0, t0.Add(-time.Hour), t0.Add(20*time.Minute), "__name__", "apt_upgrades_new_pending", "instance", "nas")
	// fantome : séries d'une machine qui n'est plus approuvée.
	m.paquet("fantome", "bash", "5.2-1", "5.2-2", "0", t0.Add(-time.Hour), t0)
	for _, q := range []string{
		`INSERT INTO paquets_attente VALUES ('nas', 'tzdata', '2024b', 0, 1, 0)`,
		`INSERT INTO paquets_suivis VALUES ('nas', 1)`,
		`INSERT INTO paquets_attente VALUES ('supprimee', 'tzdata', '2024b', 0, 1, 0)`,
		`INSERT INTO paquets_suivis VALUES ('supprimee', 1)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	s := &Suivi{DB: db, Lecteur: m.lecteur(),
		Machines: func(context.Context) ([]string, error) { return []string{"web1", "nas"}, nil }}
	if err := s.Tour(ctx, t0); err != nil {
		t.Fatal(err)
	}
	w := lire(t, db, "web1")
	if len(w) != 3 {
		t.Fatalf("web1 : 3 paquets attendus : %+v", w)
	}
	if a := w["openssl|3.0.15"]; !a.Securite || a.AuMoins || !proche(a.Depuis, t0.Add(-72*time.Hour), 30*time.Minute) {
		t.Errorf("openssl : daté par l'historique (il y a 3 j) : %+v", a)
	}
	if a := w["curl|7.88.1-8"]; a.Securite || !a.AuMoins {
		t.Errorf("curl : plus vieux que l'historique, « au moins » : %+v", a)
	}
	if a := w["linux-image-6.1.0-37|"]; !proche(a.Depuis, t0.Add(-time.Hour), 30*time.Minute) {
		t.Errorf("nouveau paquet : il y a 1 h : %+v", a)
	}
	if n := lire(t, db, "nas"); len(n) != 0 {
		t.Errorf("nas à jour : lignes effacées : %+v", n)
	}
	for _, nom := range []string{"fantome", "supprimee"} {
		if n := lire(t, db, nom); len(n) != 0 {
			t.Errorf("%s : machine non approuvée, rien de noté : %+v", nom, n)
		}
	}
	var suivie int
	_ = db.QueryRow(`SELECT count(*) FROM paquets_suivis WHERE machine = 'supprimee'`).Scan(&suivie)
	if suivie != 0 {
		t.Error("machine supprimée : retirée des machines suivies")
	}

	// 20 min plus tard : openssl installé, bash arrive. La machine est
	// suivie : bash est daté de ce tour (pas de l'historique).
	t1 := t0.Add(20 * time.Minute)
	m.paquet("web1", "bash", "5.2-1", "5.2-2", "1", t1.Add(-5*time.Minute), t1)
	if err := s.Tour(ctx, t1); err != nil {
		t.Fatal(err)
	}
	w2 := lire(t, db, "web1")
	if _, ok := w2["openssl|3.0.15"]; ok {
		t.Error("openssl mis à jour : ligne effacée")
	}
	if a := w2["bash|5.2-1"]; !a.Depuis.Equal(t1) || !a.Securite {
		t.Errorf("bash : daté du tour : %+v", a)
	}
	if a := w2["curl|7.88.1-8"]; !a.Depuis.Equal(w["curl|7.88.1-8"].Depuis) {
		t.Errorf("curl : date gardée d'un tour à l'autre : %+v", a)
	}
	if a, ok, err := PlusAncienneSecurite(ctx, db, nil); err != nil || !ok || !a.Depuis.Equal(t1) {
		t.Errorf("plus ancienne sécurité : bash (seul paquet de sécurité) : %+v %v %v", a, ok, err)
	}
	if _, ok, _ := PlusAncienneSecurite(ctx, db, []string{"nas"}); ok {
		t.Error("nas : aucune mise à jour de sécurité")
	}
}

// fauxLecteur : réponses figées par expression ; le reste : vide.
type fauxLecteur struct {
	paquets []alertes.Echantillon
	appels  int
	panne   bool // historique illisible
}

func (f *fauxLecteur) Instant(_ context.Context, expr string, _ time.Time) ([]alertes.Echantillon, error) {
	f.appels++
	debut := `max by (instance, package, from, security) (last_over_time(apt_upgrade_package`
	if f.panne && strings.Contains(expr, "min_over_time") {
		return nil, errors.New("lecture ratée")
	}
	if !strings.HasPrefix(expr, debut) {
		return nil, nil
	}
	// Lot de machines {instance=~"…"} : seulement leurs paquets.
	sel := strings.TrimSuffix(strings.TrimPrefix(expr, debut), "[15m]))")
	if sel == "" {
		return f.paquets, nil
	}
	motif, err := strconv.Unquote(strings.TrimSuffix(strings.TrimPrefix(sel, "{instance=~"), "}"))
	if err != nil {
		return nil, err
	}
	re := regexp.MustCompile("^(?:" + motif + ")$")
	var out []alertes.Echantillon
	for _, e := range f.paquets {
		if re.MatchString(e.Etiquettes.Get("instance")) {
			out = append(out, e)
		}
	}
	return out, nil
}

// Liste des machines illisible : le tour s'arrête sans rien effacer (un
// parc « vide » effacerait toutes les dates).
func TestTourListeIllisible(t *testing.T) {
	ctx := context.Background()
	db := baseTest(t)
	if _, err := db.Exec(`INSERT INTO paquets_attente VALUES ('web1', 'tzdata', '2024b', 0, 1, 0)`); err != nil {
		t.Fatal(err)
	}
	s := &Suivi{DB: db, Lecteur: &fauxLecteur{},
		Machines: func(context.Context) ([]string, error) { return nil, errors.New("base occupée") }}
	if err := s.Tour(ctx, time.Now()); err == nil {
		t.Fatal("erreur attendue")
	}
	if n := lire(t, db, "web1"); len(n) != 1 {
		t.Fatalf("rien d'effacé : %+v", n)
	}
}

// Grand parc au premier démarrage : 20 machines neuves datées par tour au
// plus (chacune lit 7 jours d'historique) ; les autres au tour suivant.
func TestRattrapageBorne(t *testing.T) {
	ctx := context.Background()
	db := baseTest(t)
	f := &fauxLecteur{}
	var noms []string
	for i := range 45 {
		n := "m" + string(rune('a'+i/26)) + string(rune('a'+i%26))
		noms = append(noms, n)
		f.paquets = append(f.paquets, alertes.Echantillon{Etiquettes: labels.FromStrings("instance", n, "package", "tzdata", "from", "1", "security", "0"), Valeur: 1})
	}
	s := &Suivi{DB: db, Lecteur: f, Machines: func(context.Context) ([]string, error) { return noms, nil }}
	compte := func() (n int) {
		_ = db.QueryRow(`SELECT count(*) FROM paquets_suivis`).Scan(&n)
		return n
	}
	t0 := time.Now()
	for tour, attendu := range []int{20, 40, 45} {
		if err := s.Tour(ctx, t0.Add(time.Duration(tour)*Periode)); err != nil {
			t.Fatal(err)
		}
		if n := compte(); n != attendu {
			t.Fatalf("tour %d : %d machines suivies, attendu %d", tour+1, n, attendu)
		}
	}
	// Tour ordinaire : 5 lots de 10 machines au plus pour les paquets, plus
	// la requête des machines à jour.
	f.appels = 0
	if err := s.Tour(ctx, t0.Add(4*Periode)); err != nil {
		t.Fatal(err)
	}
	if f.appels != 6 {
		t.Errorf("tour ordinaire : %d requêtes, attendu 6", f.appels)
	}
}

// Lots : 10 machines par requête, noms rangés, caractères spéciaux
// échappés (un point dans un nom ne vaut que lui-même).
func TestLots(t *testing.T) {
	if l := Lots(nil, MachinesParLot); len(l) != 0 {
		t.Errorf("aucun nom : %v", l)
	}
	var noms []string
	for i := range 23 {
		noms = append(noms, fmt.Sprintf("m%02d", 22-i))
	}
	l := Lots(noms, MachinesParLot)
	if len(l) != 3 || !strings.HasPrefix(l[0], `{instance=~"m00|m01|`) || l[2] != `{instance=~"m20|m21|m22"}` {
		t.Errorf("lots : %v", l)
	}
	l = Lots([]string{"web.1", `a"b`}, MachinesParLot)
	motif, err := strconv.Unquote(strings.TrimSuffix(strings.TrimPrefix(l[0], "{instance=~"), "}"))
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile("^(?:" + motif + ")$")
	if !re.MatchString("web.1") || re.MatchString("webx1") || !re.MatchString(`a"b`) {
		t.Errorf("échappement : %s", l[0])
	}
}

// Parc de plus de 2 000 paquets (10 machines × 200 + 1) : lu par lots, la
// limite du lecteur n'est jamais atteinte.
func TestTourGrandParc(t *testing.T) {
	ctx := context.Background()
	db := baseTest(t)
	m := nouvellesMetriques(t)
	t0 := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	app := m.db.Appender(ctx)
	var noms []string
	for i := range 11 {
		n := fmt.Sprintf("m%02d", i)
		noms = append(noms, n)
		for p := range 200 {
			l := labels.FromStrings("__name__", "apt_upgrade_package", "instance", n, "package", fmt.Sprintf("p%03d", p), "from", "1", "to", "2", "security", "0")
			if _, err := app.Append(0, l, t0.UnixMilli(), 1); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := app.Commit(); err != nil {
		t.Fatal(err)
	}
	s := &Suivi{DB: db, Lecteur: m.lecteur(), Machines: func(context.Context) ([]string, error) { return noms, nil }}
	if err := s.Tour(ctx, t0); err != nil {
		t.Fatal(err)
	}
	l, err := Lire(ctx, db, "")
	if err != nil || len(l) != 11*200 {
		t.Errorf("%d paquets suivis, attendu %d (%v)", len(l), 11*200, err)
	}
}

// Historique illisible : la machine attend le tour suivant plutôt que de
// garder une fausse date ; après 3 ratés de suite, datée « à l'instant ».
func TestHistoriqueRate(t *testing.T) {
	ctx := context.Background()
	db := baseTest(t)
	f := &fauxLecteur{panne: true, paquets: []alertes.Echantillon{
		{Etiquettes: labels.FromStrings("instance", "web1", "package", "tzdata", "from", "1", "security", "0"), Valeur: 1}}}
	s := &Suivi{DB: db, Lecteur: f, Machines: func(context.Context) ([]string, error) { return []string{"web1"}, nil }}
	t0 := time.Unix(1_797_000_000, 0)
	for tour, attendu := range []int{0, 0, 1} {
		if err := s.Tour(ctx, t0.Add(time.Duration(tour)*Periode)); err != nil {
			t.Fatal(err)
		}
		if n := len(lire(t, db, "web1")); n != attendu {
			t.Fatalf("tour %d : %d paquet(s) noté(s), attendu %d", tour+1, n, attendu)
		}
	}
	if len(s.rates) != 0 {
		t.Errorf("compteur gardé : %v", s.rates)
	}
}
