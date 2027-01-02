// SPDX-License-Identifier: GPL-3.0-or-later

package pangolin

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/base"
	"mirador-stack/internal/server/secrets"
)

// page : réponse comme celle de Pangolin (GET /v1/org/{org}/sites).
func page(total int, sites ...string) string {
	return fmt.Sprintf(`{"data":{"sites":[%s],"pagination":{"total":%d,"pageSize":100,"page":1}},"success":true,"error":false,"message":"Sites retrieved successfully","status":200}`,
		strings.Join(sites, ","), total)
}

func site(id int, nom, genre, enLigne, version string) string {
	return fmt.Sprintf(`{"siteId":%d,"niceId":"n%d","name":%q,"pubKey":"x","subnet":"100.89.128.4/30","megabytesIn":12.5,"megabytesOut":3,"orgName":"maison","type":%q,%s"address":null,"newtVersion":%s,"exitNodeName":"sortie","status":"approved","resourceCount":4,"labels":[]}`,
		id, id, nom, genre, enLigne, version)
}

func banc(t *testing.T, r ...Reglage) (*Suivi, *sql.DB) {
	t.Helper()
	db, err := base.Ouvrir(filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := base.Migrer(context.Background(), db, filepath.Join(t.TempDir(), "copies")); err != nil {
		t.Fatal(err)
	}
	s := &Suivi{DB: db, Cle: []byte(strings.Repeat("k", 32)), Journal: slog.New(slog.NewTextHandler(io.Discard, nil))}
	regler(t, s, r...)
	return s, db
}

func regler(t *testing.T, s *Suivi, l ...Reglage) {
	t.Helper()
	for i := range l {
		c, err := secrets.Chiffrer(s.Cle, UsageCle(l[i].ID), "cle."+l[i].ID)
		if err != nil {
			t.Fatal(err)
		}
		l[i].Cle = c
	}
	b, _ := json.Marshal(l)
	if _, err := s.DB.Exec(`INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, ?, 0, 'test')
		ON CONFLICT(cle) DO UPDATE SET valeur = excluded.valeur`, CleReglage, string(b)); err != nil {
		t.Fatal(err)
	}
}

func series(s *Suivi) (l []string) {
	s.Series(func(nom string, v float64, etq ...string) {
		l = append(l, fmt.Sprintf("%s %v %s", strings.TrimPrefix(nom, "mirador_pangolin_"), v, strings.Join(etq, " ")))
	})
	slices.Sort(l)
	return l
}

// Deux serveurs : chacun sa clé ; un serveur muet garde ses derniers tunnels
// et ne retient pas l'autre.
func TestDeuxServeurs(t *testing.T) {
	enLigne, panne := `"online":true,`, false
	f := func(cle string, corps func() string) *httptest.Server {
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.Method != http.MethodGet || r.URL.Path != "/v1/org/maison/sites":
				t.Errorf("demande imprévue : %s %s", r.Method, r.URL)
			case r.Header.Get("Authorization") != "Bearer "+cle:
				w.WriteHeader(http.StatusUnauthorized)
			case panne && cle == "cle.1":
				w.WriteHeader(http.StatusBadGateway)
			default:
				_, _ = io.WriteString(w, corps())
			}
		}))
		t.Cleanup(srv.Close)
		return srv
	}
	a := f("cle.1", func() string {
		return page(5, site(1, "Bureau", "newt", enLigne, `"1.5.0"`), site(2, "Atelier", "wireguard", `"online":true,`, "null"),
			site(3, "Ici", "local", "", "null"), `{"siteId":4,"name":"neuf","type":"newt","online":false}`,
			`{"siteId":5,"name":"demande","type":"newt","online":false,"newtVersion":"1.0","status":"pending"}`)
	})
	b := f("cle.2", func() string {
		return page(2, site(7, "Bureau", "newt", `"online":true,`, `"1.4.0"`), site(8, "Bureau", "newt", `"online":true,`, `"1.4.0"`))
	})
	s, _ := banc(t, Reglage{ID: "1", Nom: "A", Adresse: a.URL, Org: "maison"}, Reglage{ID: "2", Nom: "B", Adresse: b.URL, Org: "maison"})
	s.HTTP = a.Client()
	s.HTTP.Transport.(*http.Transport).TLSClientConfig.RootCAs.AddCert(b.Certificate())
	if len(series(s)) != 0 {
		t.Error("séries avant la première lecture")
	}
	changes := 0 // pages prévenues (SPEC § 527)
	s.ApresChange = func() { changes++ }
	attendre := func(quoi string, voulu ...string) {
		t.Helper()
		if err := s.Tour(context.Background(), time.Unix(1000, 0)); err != nil {
			t.Fatal(err)
		}
		if l := series(s); !slices.Equal(l, voulu) {
			t.Fatalf("%s\n reçu  %q\n voulu %q", quoi, l, voulu)
		}
	}
	communes := []string{"tunnel 1 serveur B site Bureau", "tunnel 1 serveur B site Bureau (8)"}
	attendre("tout va bien : ni site local, ni jamais connecté, ni à approuver",
		"joignable 1 serveur A", "joignable 1 serveur B", "tunnel 1 serveur A site Atelier", "tunnel 1 serveur A site Bureau", communes[0], communes[1])
	prevenues := func(quoi string, n int) {
		t.Helper()
		if err := s.Tour(context.Background(), time.Unix(1000, 0)); err != nil || changes != n {
			t.Errorf("%s : pages prévenues %d fois au lieu de %d (%v)", quoi, changes, n, err)
		}
	}
	prevenues("première lecture, puis rien de neuf", 1)
	enLigne = `"online":false,`
	coupe := []string{"joignable 1 serveur A", "joignable 1 serveur B", "tunnel 0 serveur A site Bureau", "tunnel 1 serveur A site Atelier", communes[0], communes[1]}
	attendre("tunnel coupé", coupe...)
	if e := s.Etats()[0]; e.Coupes() != 1 || e.EnLignes() != 1 || e.Cle != "" {
		t.Errorf("%+v", e)
	}
	prevenues("tunnel coupé", 2)
	panne = true
	coupe[0] = "joignable 0 serveur A"
	attendre("serveur muet : le tunnel reste coupé", coupe...)
	if e := s.Etats()[0]; !strings.Contains(e.Erreur, "502") || e.Le.Unix() != 1000 {
		t.Errorf("%+v", e)
	}
	prevenues("serveur muet", 3)
	// Une autre organisation : les tunnels d'avant sont oubliés.
	regler(t, s, Reglage{ID: "1", Nom: "A", Adresse: a.URL, Org: "autre"})
	if err := s.Synchroniser(context.Background()); err != nil || len(s.Etats()) != 1 || s.Etats()[0].Essaye || !s.Regle() {
		t.Errorf("%v %+v", err, s.Etats())
	}
}

func TestPagesEtErreurs(t *testing.T) {
	code, corps := 200, ""
	var demandes []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		demandes = append(demandes, r.URL.RawQuery)
		if corps == "" && code == 200 {
			p := r.URL.Query().Get("page")
			n := map[string][2]int{"1": {1, 100}, "2": {100, 199}, "3": {200, 210}}[p] // une ligne a glissé
			var l []string
			for i := n[0]; i <= n[1]; i++ {
				l = append(l, site(i, fmt.Sprint("s", i), "newt", `"online":true,`, "null"))
			}
			_, _ = io.WriteString(w, page(210, l...))
			return
		}
		if code == http.StatusFound {
			w.Header().Set("Location", "https://ailleurs.example/")
		}
		w.WriteHeader(code)
		_, _ = io.WriteString(w, corps)
	}))
	defer srv.Close()
	r := Reglage{Adresse: srv.URL, Org: "maison"}
	h := srv.Client()
	h.CheckRedirect = clientHTTP().CheckRedirect
	l, err := lire(context.Background(), h, r, "k")
	if err != nil || len(l) != 210 || len(demandes) != 3 || demandes[2] != "pageSize=100&page=3" {
		t.Fatalf("%d sites, %v, %v", len(l), err, demandes)
	}
	for _, x := range []struct {
		code       int
		corps, dit string
	}{
		{401, "", "refuse la clé"}, {403, "", "List Sites"}, {404, "", "API d'intégration"}, {500, "secret", "réponse 500"}, {302, "", "réponse 302"},
		{200, "<html>", "illisible"}, {200, `{"data":null}`, "illisible"}, {200, `{"data":{"autre":1}}`, "illisible"},
		{200, page(1, `{"siteId":1,"name":"x","type":"newt"}`), "ne dit pas l'état"},
		{200, strings.Repeat(" ", tailleMax+1), "trop grosse"},
	} {
		code, corps = x.code, x.corps
		if _, err := lire(context.Background(), h, r, "la-cle"); err == nil || !strings.Contains(err.Error(), x.dit) || strings.Contains(err.Error(), "la-cle") || strings.Contains(err.Error(), "secret") {
			t.Errorf("%d %.20q : %v", x.code, x.corps, err)
		}
	}
	// Le vrai client refuse les adresses internes.
	if _, err := lire(context.Background(), clientHTTP(), r, "k"); err == nil || !strings.Contains(err.Error(), "interne refusée") {
		t.Errorf("adresse interne : %v", err)
	}
}

func TestSaisies(t *testing.T) {
	for s, voulu := range map[string]string{
		"api.example.org": "https://api.example.org", " https://API.example.org:8443/v1/docs ": "https://api.example.org:8443",
		"http://api.example.org": "", "https://u:p@api.example.org": "", "": "", "https://": "",
	} {
		if a, err := Adresse(s); a != voulu || (err == nil) != (voulu != "") {
			t.Errorf("%q : %q %v", s, a, err)
		}
	}
	for s, ok := range map[string]bool{"maison": true, " ma-son_1 ": true, "": false, "a/b": false, "../x": false, strings.Repeat("a", 65): false} {
		if _, err := Organisation(s); (err == nil) != ok {
			t.Errorf("organisation %q : %v", s, err)
		}
	}
	if x := NouvelID([]Reglage{{ID: "2"}, {ID: "1"}}); x != "3" {
		t.Error(x)
	}
}

func FuzzSites(f *testing.F) {
	f.Add([]byte(page(1, site(1, "a", "newt", `"online":true,`, "null"))))
	f.Add([]byte(`{"data":{"sites":[{"siteId":1,"megabytesIn":1e308,"online":false}]}}`))
	f.Fuzz(func(t *testing.T, b []byte) {
		l, _, err := lireSites(b)
		for _, s := range l {
			if err != nil || s.ID <= 0 || s.Nom == "" || len([]rune(s.Nom)) > maxTexte || s.OctetsRecus() < 0 || s.OctetsEnvoyes() < 0 {
				t.Fatalf("%+v %v", s, err)
			}
		}
	})
}

func BenchmarkSites(b *testing.B) {
	var l []string
	for i := 1; i <= 20; i++ {
		l = append(l, site(i, fmt.Sprint("site ", i), "newt", `"online":true,`, `"1.5.0"`))
	}
	brut := []byte(page(20, l...))
	b.ReportAllocs()
	for b.Loop() {
		if _, _, err := lireSites(brut); err != nil {
			b.Fatal(err)
		}
	}
}

// Redémarrage de mirador pendant qu'un tunnel est coupé et que Pangolin ne
// répond plus : le tunnel reste coupé, son alerte n'est pas « résolue »
// (SPEC § 468).
func TestTunnelsApresRedemarrage(t *testing.T) {
	panne := false
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if panne {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		_, _ = io.WriteString(w, page(1, site(1, "Bureau", "newt", `"online":false,`, `"1.5.0"`)))
	}))
	t.Cleanup(srv.Close)
	r := Reglage{ID: "1", Nom: "A", Adresse: srv.URL, Org: "maison"}
	s, db := banc(t, r)
	s.HTTP = srv.Client()
	tour := func(s *Suivi) []string {
		t.Helper()
		if err := s.Tour(t.Context(), time.Now()); err != nil {
			t.Fatal(err)
		}
		return series(s)
	}
	tour(s)
	panne = true
	s2 := &Suivi{DB: db, Cle: s.Cle, Journal: s.Journal, HTTP: s.HTTP}
	if l := tour(s2); !slices.Equal(l, []string{"joignable 0 serveur A", "tunnel 0 serveur A site Bureau"}) {
		t.Errorf("tunnel oublié au redémarrage : %q", l)
	}
	// Autre organisation : rien de l'ancienne.
	r.Org = "autre"
	s3 := &Suivi{DB: db, Cle: s.Cle, Journal: s.Journal, HTTP: s.HTTP}
	regler(t, s3, r)
	if l := tour(s3); !slices.Equal(l, []string{"joignable 0 serveur A"}) {
		t.Errorf("tunnels d'une autre organisation : %q", l)
	}
}

// Un serveur qui ignore le numéro de page et annonce toujours d'autres sites : la
// lecture s'arrête, et garde ce qu'elle a lu (SPEC § 625). Avant : sans fin.
func TestPagesSansFin(t *testing.T) {
	ctx, fin := context.WithTimeout(context.Background(), 20*time.Second)
	defer fin()
	n, meme := 0, true
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		id := n
		if meme {
			id = 1
		}
		_, _ = io.WriteString(w, page(1<<40, site(id, "Bureau", "newt", `"online":true,`, "null")))
	}))
	defer srv.Close()
	h := srv.Client()
	l, err := lire(ctx, h, Reglage{Adresse: srv.URL, Org: "maison"}, "k")
	if err != nil || len(l) != 1 || n != 2 {
		t.Errorf("même page : %d site(s), %d demandes, %v", len(l), n, err)
	}
	// Un site nouveau par page : le nombre de pages est borné.
	n, meme = 0, false
	l, err = lire(ctx, h, Reglage{Adresse: srv.URL, Org: "maison"}, "k")
	if err != nil || len(l) != maxPages || n != maxPages {
		t.Errorf("pages minuscules : %d site(s), %d demandes, %v", len(l), n, err)
	}
}
