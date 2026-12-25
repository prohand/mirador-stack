// SPDX-License-Identifier: GPL-3.0-or-later

package checks

import (
	"context"
	"crypto/tls"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/agent/metrics"
)

// Revue du 25/12, n° 3 : un partage NFS mort (stat qui ne revient pas)
// figeait tous les checks, et leurs anciens résultats repartaient comme
// neufs. Le check bloqué est en échec, les autres continuent, une seule
// lecture reste en attente, et tout repart quand le partage revient.
func TestCheckBloqueNeFigePasLesAutres(t *testing.T) {
	m := Nouveau([]config.Check{
		{Type: "dossier", Nom: "nas", Cible: "/mnt/nas", Delai: config.Duree(time.Second)},
		{Type: "http", Nom: "site", Cible: "http://192.0.2.1/"}}, "/proc")
	m.periode, m.grace = 6*time.Millisecond, 10*time.Millisecond
	m.checks[0].Delai, m.eff[0].Delai = config.Duree(20*time.Millisecond), config.Duree(20*time.Millisecond)
	mort := make(chan struct{})
	var lecturesNAS, passagesSite, repare atomic.Int64
	m.faire = func(_ context.Context, c config.Check) resultat {
		if c.Type == "dossier" {
			lecturesNAS.Add(1)
			if repare.Load() == 0 {
				<-mort // ne regarde pas le contexte, comme os.Stat
			}
			return resultat{ok: true, valeur: map[string]float64{"mirador_check_dossier_fichiers": 3}}
		}
		passagesSite.Add(1)
		return resultat{ok: true}
	}
	ctx, arreter := context.WithCancel(context.Background())
	defer arreter()
	go m.Tourner(ctx)
	attendre := func(quoi string, vrai func() bool) {
		t.Helper()
		for range 400 {
			if vrai() {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatal(quoi)
	}
	attendre("les autres checks sont figés", func() bool { return passagesSite.Load() >= 10 })
	if n := lecturesNAS.Load(); n != 1 {
		t.Errorf("%d lectures du partage mort en attente, 1 au plus", n)
	}
	if v, vu := valeurDe(m, "mirador_check_ok", "nas"); !vu || v != 0 {
		t.Errorf("check bloqué : ok = %v (vu : %v), 0 attendu", v, vu)
	}
	if _, vu := valeurDe(m, "mirador_check_dossier_fichiers", "nas"); vu {
		t.Error("check bloqué : ancienne mesure encore envoyée")
	}
	// Retour du partage : vu à la minute suivante, pas au quart d'heure suivant.
	repare.Store(1)
	close(mort)
	attendre("check pas refait au retour du partage", func() bool {
		v, _ := valeurDe(m, "mirador_check_ok", "nas")
		return v == 1
	})
}

// Résultat trop vieux (tâche de fond arrêtée) : plus envoyé comme neuf.
func TestResultatTropVieux(t *testing.T) {
	m := Nouveau([]config.Check{{Type: "tcp", Nom: "a", Cible: "192.0.2.1:22"}, {Type: "dossier", Nom: "d", Cible: "/srv"}}, "/proc")
	h := time.Now()
	m.maintenant = func() time.Time { return h }
	m.res[0], m.res[1] = resultat{ok: true, le: h}, resultat{ok: true, le: h}
	for _, c := range []struct {
		age      time.Duration
		tcp, dos bool
	}{{time.Minute, true, true}, {6 * time.Minute, true, true}, {10 * time.Minute, false, true}, {time.Hour, false, false}} {
		m.maintenant = func() time.Time { return h.Add(c.age) }
		_, tcp := valeurDe(m, "mirador_check_ok", "a")
		_, dos := valeurDe(m, "mirador_check_ok", "d")
		if tcp != c.tcp || dos != c.dos {
			t.Errorf("après %v : tcp envoyé %v, dossier envoyé %v", c.age, tcp, dos)
		}
	}
}

func valeurDe(m *Moteur, serie, nom string) (float64, bool) {
	b := metrics.NewBatch(32, nil)
	_ = m.Collecter(b)
	for i := range b.Samples {
		s := &b.Samples[i]
		if s.Name == serie && slices.ContainsFunc(s.Labels[:s.N], func(l metrics.Label) bool { return l.Name == "nom" && l.Value == nom }) {
			return s.Value, true
		}
	}
	return 0, false
}

// Revue du 25/12, n° 27 : types que le système ne permet pas ignorés (un
// ancien serveur les envoie encore), les autres gardés dans l'ordre.
func TestChecksFaisables(t *testing.T) {
	var l []config.Check
	for _, typ := range []string{"http", "ping", "tcp", "fichier", "dns", "processus", "dossier", "ping"} {
		l = append(l, config.Check{Type: typ})
	}
	for systeme, attendu := range map[string]string{
		"linux":   "[http ping tcp fichier dns processus dossier ping] []",
		"windows": "[http tcp dns] [ping fichier processus dossier]",
		"freebsd": "[http tcp fichier dns dossier] [ping processus]",
	} {
		gardes, ecartes := faisables(l, systeme)
		types := []string{}
		for _, c := range gardes {
			types = append(types, c.Type)
		}
		if s := fmt.Sprint(types, ecartes); s != attendu {
			t.Errorf("%s : %s, attendu %s", systeme, s, attendu)
		}
	}
}

// Revue du 25/12, n° 32 : 3 redirections suivies, la 4e refusée.
func TestTroisRedirections(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var reste int
		if _, _ = fmt.Sscanf(r.URL.Path, "/%d", &reste); reste > 0 {
			http.Redirect(w, r, fmt.Sprintf("/%d", reste-1), http.StatusFound)
		}
	}))
	defer srv.Close()
	for n, ok := range map[int]bool{0: true, 1: true, 2: true, 3: true, 4: false} {
		if r := faire(t, config.Check{Type: "http", Nom: "r", Cible: fmt.Sprintf("%s/%d", srv.URL, n)}); r.ok != ok {
			t.Errorf("%d redirections : ok = %v", n, r.ok)
		}
	}
}

// Même famille que le n° 55 : la date de fin est celle du certificat du site
// du check, et reste connue quand la suite échoue ou qu'il est refusé.
func TestFinCertificatDuSiteDuCheck(t *testing.T) {
	const serie = "mirador_check_certificat_fin_timestamp_seconds"
	non := false
	mort := httptest.NewServer(nil)
	mort.Close()
	enPanne := httptest.NewTLSServer(http.RedirectHandler(mort.URL, http.StatusFound))
	defer enPanne.Close()
	fin := float64(enPanne.Certificate().NotAfter.Unix())
	if r := faire(t, config.Check{Type: "http", Nom: "p", Cible: enPanne.URL, VerifierTLS: &non}); r.ok || r.valeur[serie] != fin {
		t.Errorf("site suivant en panne : %+v", r)
	}
	if r := faire(t, config.Check{Type: "http", Nom: "v", Cible: enPanne.URL}); r.ok || r.valeur[serie] != fin {
		t.Errorf("certificat refusé : %+v", r)
	}
	// Redirection vers un site sans TLS : date du premier site.
	final := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer final.Close()
	depart := httptest.NewUnstartedServer(http.RedirectHandler(final.URL, http.StatusFound))
	depart.TLS = &tls.Config{MinVersion: tls.VersionTLS12}
	depart.StartTLS()
	defer depart.Close()
	if r := faire(t, config.Check{Type: "http", Nom: "f", Cible: depart.URL, VerifierTLS: &non}); !r.ok || r.valeur[serie] != fin {
		t.Errorf("après redirection : %+v", r)
	}
}
