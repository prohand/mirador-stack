// SPDX-License-Identifier: GPL-3.0-or-later

package cve

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"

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

// lecteurFixe : réponses figées selon le nom de la métrique demandée.
type lecteurFixe map[string][]alertes.Echantillon

func (l lecteurFixe) Instant(_ context.Context, expr string, _ time.Time) ([]alertes.Echantillon, error) {
	for nom, e := range l {
		if strings.Contains(expr, nom) {
			return e, nil
		}
	}
	return nil, nil
}

func ech(kv ...string) alertes.Echantillon {
	return alertes.Echantillon{Etiquettes: labels.FromStrings(kv...), Valeur: 1}
}

// osvFactice : faux OSV.dev. openssl 3.0.11 : 3 failles (dont un avis DSA,
// ignoré) ; 3.0.15 : une seule reste. Détail : gravités Ubuntu, CVSS, urgence.
func osvFactice(t *testing.T, questions *atomic.Int32) *httptest.Server {
	vulns := map[string][]string{
		"openssl 3.0.11-1~deb12u2": {"DEBIAN-CVE-2024-0727", "DEBIAN-CVE-2024-9143", "DSA-5764-1", "DEBIAN-CVE-2025-1111"},
		"openssl 3.0.15-1~deb12u1": {"DEBIAN-CVE-2025-1111"},
	}
	details := map[string]string{
		"DEBIAN-CVE-2024-0727": `{"severity":[{"type":"CVSS_V3","score":"CVSS:3.1/AV:L/AC:L/PR:N/UI:R/S:U/C:N/I:N/A:H"}]}`,
		"DEBIAN-CVE-2024-9143": `{"affected":[{"ecosystem_specific":{"urgency":"high"}}]}`,
	}
	return httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/querybatch":
			var q struct {
				Queries []questionOSV `json:"queries"`
			}
			if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
				t.Error(err)
			}
			questions.Add(int32(len(q.Queries)))
			var rep reponseLot
			rep.Resultats = make([]struct {
				Failles []struct {
					ID string `json:"id"`
				} `json:"vulns"`
				Suite string `json:"next_page_token"`
			}, len(q.Queries))
			for i, x := range q.Queries {
				if x.Paquet.Ecosysteme != "Debian:12" {
					t.Errorf("écosystème %q", x.Paquet.Ecosysteme)
				}
				ids := vulns[x.Paquet.Nom+" "+x.Version]
				// Réponse en deux pages pour la version installée.
				if x.Version == "3.0.11-1~deb12u2" && x.PageToken == "" {
					ids, rep.Resultats[i].Suite = ids[:2], "page2"
				} else if x.PageToken == "page2" {
					ids = ids[2:]
				}
				for _, id := range ids {
					rep.Resultats[i].Failles = append(rep.Resultats[i].Failles, struct {
						ID string `json:"id"`
					}{id})
				}
			}
			_ = json.NewEncoder(w).Encode(rep)
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/vulns/"):
			d, ok := details[strings.TrimPrefix(r.URL.Path, "/v1/vulns/")]
			if !ok {
				d = `{}`
			}
			_, _ = w.Write([]byte(d))
		default:
			http.NotFound(w, r)
		}
	}))
}

func TestTourEtLire(t *testing.T) {
	ctx := context.Background()
	db := baseTest(t)
	var questions atomic.Int32
	srv := osvFactice(t, &questions)
	defer srv.Close()
	l := lecteurFixe{
		"node_os_info": {ech("instance", "web1", "id", "debian", "version_id", "12"),
			ech("instance", "web2", "id", "debian", "version_id", "12"),
			ech("instance", "fedora", "id", "fedora", "version_id", "41")},
		"apt_upgrade_package": {
			ech("instance", "web1", "package", "libssl3", "source", "openssl", "from", "3.0.11-1~deb12u2", "to", "3.0.15-1~deb12u1", "security", "1"),
			ech("instance", "web1", "package", "openssl", "from", "3.0.11-1~deb12u2", "to", "3.0.15-1~deb12u1", "security", "1"),
			// Même mise à jour sur une autre machine : une seule question.
			ech("instance", "web2", "package", "openssl", "from", "3.0.11-1~deb12u2", "to", "3.0.15-1~deb12u1", "security", "1"),
			ech("instance", "fedora", "package", "openssl", "from", "1", "to", "2", "security", "1"),
		},
	}
	s := &Suivi{DB: db, Lecteur: l, Client: srv.Client(), URL: srv.URL}
	t0 := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	if err := s.Tour(ctx, t0); err != nil {
		t.Fatal(err)
	}
	// 2 questions (avant, après) + 1 page suivante.
	if n := questions.Load(); n != 3 {
		t.Errorf("%d questions à OSV, 3 attendues", n)
	}
	k := Cle{"Debian:12", "openssl", "3.0.11-1~deb12u2", "3.0.15-1~deb12u1"}
	res, err := Lire(ctx, db, []Cle{k, {"Debian:12", "inconnu", "1", "2"}})
	if err != nil {
		t.Fatal(err)
	}
	c, ok := res[k]
	if !ok || len(res) != 1 {
		t.Fatalf("résultat : %+v", res)
	}
	if len(c.Failles) != 2 || c.Failles[0].CVE != "CVE-2024-9143" || c.Failles[0].Gravite != Haute ||
		c.Failles[1].CVE != "CVE-2024-0727" || c.Failles[1].Gravite != Moyenne || c.Failles[1].Score != 5.5 || c.Pire != Haute {
		t.Errorf("failles corrigées : %+v", c)
	}
	// Tour suivant une heure plus tard : rien de redemandé.
	questions.Store(0)
	if err := s.Tour(ctx, t0.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if questions.Load() != 0 {
		t.Error("mise à jour redemandée avant 24 h")
	}
	// Plus attendue nulle part pendant 7 jours : oubliée.
	s.Lecteur = lecteurFixe{}
	if err := s.Tour(ctx, t0.Add(8*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if e, _ := LireEtat(ctx, db); e.MisesAJour != 0 {
		t.Errorf("ménage : %+v", e)
	}
}

func TestEcosysteme(t *testing.T) {
	for _, c := range [][3]string{
		{"debian", "12", "Debian:12"}, {"debian", "13", "Debian:13"}, {"ubuntu", "24.04", "Ubuntu:24.04:LTS"},
		{"ubuntu", "24.10", "Ubuntu:24.10"}, {"ubuntu", "23.04", "Ubuntu:23.04"}, {"debian", "", ""},
		{"raspbian", "12", ""}, {"debian", "12; rm", ""},
	} {
		if g := Ecosysteme(c[0], c[1]); g != c[2] {
			t.Errorf("Ecosysteme(%q, %q) = %q, attendu %q", c[0], c[1], g, c[2])
		}
	}
	if k := CleDe("Debian:12", "libc6:i386", "", "2.36-9", "2.36-10"); k.Paquet != "libc6" {
		t.Errorf("CleDe : %+v", k)
	}
}

// Notes de référence du calculateur du FIRST (CVSS 3.1).
func TestScoreCVSS3(t *testing.T) {
	for v, attendu := range map[string]float64{
		"CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H": 9.8,
		"CVSS:3.1/AV:L/AC:L/PR:N/UI:R/S:U/C:N/I:N/A:H": 5.5,
		"CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:C/C:H/I:H/A:H": 10,
		"CVSS:3.1/AV:N/AC:L/PR:N/UI:R/S:C/C:L/I:L/A:N": 6.1,
		"CVSS:3.0/AV:N/AC:H/PR:N/UI:N/S:U/C:H/I:N/A:N": 5.9,
		"CVSS:3.1/AV:N/AC:L/PR:L/UI:N/S:U/C:N/I:N/A:N": 0,
	} {
		if s, ok := ScoreCVSS3(v); !ok || s != attendu {
			t.Errorf("%s : %v (%v), attendu %v", v, s, ok, attendu)
		}
	}
	for _, v := range []string{"", "CVSS:2.0/AV:N", "CVSS:3.1/AV:X/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H"} {
		if _, ok := ScoreCVSS3(v); ok {
			t.Errorf("%q accepté", v)
		}
	}
	if g, _ := graviteDe(detailOSV{Severites: []struct {
		Type  string `json:"type"`
		Score string `json:"score"`
	}{{"CVSS_V3", "CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H"}, {"Ubuntu", "medium"}}}); g != Moyenne {
		t.Errorf("priorité d'Ubuntu d'abord : %q", g)
	}
}

// Adresse non https refusée (les tests mis à part, l'adresse est figée).
func TestAdresseHTTPS(t *testing.T) {
	s := &Suivi{URL: "http://exemple.invalid"}
	if _, err := s.adresse("/v1/querybatch"); err == nil {
		t.Error("http accepté")
	}
}

// lecteurParLots refuse, comme le vrai, plus de 2 000 séries par requête.
type lecteurParLots struct{ machines int }

func (l lecteurParLots) Instant(_ context.Context, expr string, _ time.Time) ([]alertes.Echantillon, error) {
	var out []alertes.Echantillon
	for i := range l.machines {
		inst := fmt.Sprintf("m%03d", i)
		if strings.Contains(expr, "node_os_info") {
			out = append(out, ech("instance", inst, "id", "debian", "version_id", "12"))
			continue
		}
		if strings.Contains(expr, "instance=~") && !strings.Contains(expr, inst) {
			continue
		}
		for p := range 100 {
			out = append(out, ech("instance", inst, "package", fmt.Sprint("p", p), "from", "1", "to", "2", "security", "1"))
		}
	}
	if len(out) > alertes.LecteurSeriesMax {
		return nil, errors.New("trop de séries")
	}
	return out, nil
}

// Plus de mises à jour que de places dans un tour : chaque machine à son
// tour (SPEC § 318).
func TestPartager(t *testing.T) {
	att := map[Cle][]string{}
	var cles []Cle
	for i := range 500 {
		k := Cle{Paquet: fmt.Sprint("x", i)}
		cles, att[k] = append(cles, k), []string{"bavarde"}
	}
	for i := range 5 {
		k := Cle{Paquet: fmt.Sprint("a", i)}
		cles, att[k] = append(cles, k), []string{"pc", "nas"}
	}
	l := partager(cles, att, 20)
	n, vues := 0, map[Cle]bool{}
	for _, k := range l {
		if vues[k] {
			t.Errorf("%s deux fois", k.Paquet)
		}
		vues[k] = true
		if strings.HasPrefix(k.Paquet, "a") {
			n++
		}
	}
	if len(l) != 20 || n != 5 {
		t.Errorf("%d choisies, %d pour les autres machines", len(l), n)
	}
}

// Grand parc en retard : lu par lots (revue du 21/12, SPEC § 274).
func TestAttenduesGrandParc(t *testing.T) {
	a, err := Attendues(context.Background(), lecteurParLots{machines: 60}, time.Now())
	if err != nil || len(a) != 100 {
		t.Fatalf("%d mises à jour (%v), 100 attendues", len(a), err)
	}
}
