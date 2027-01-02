// SPDX-License-Identifier: GPL-3.0-or-later

package distant

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"mirador-stack/internal/agent/majagent"
	"mirador-stack/internal/protocole"
)

// essaiPrepare : deux versions installées, essai de 1.1.0 en cours, « current »
// sur la version donnée.
func essaiPrepare(t *testing.T, courant string, debut time.Time) string {
	t.Helper()
	d := t.TempDir()
	for _, n := range []string{"mirador-agent-1.0.0", "mirador-agent-1.1.0"} {
		if err := os.WriteFile(filepath.Join(d, n), []byte("x"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(courant, filepath.Join(d, "current")); err != nil {
		t.Fatal(err)
	}
	brut, _ := json.Marshal(majagent.Essai{Nouveau: "mirador-agent-1.1.0", Precedent: "mirador-agent-1.0.0", Debut: debut})
	if err := os.WriteFile(filepath.Join(d, "essai.json"), brut, 0o600); err != nil {
		t.Fatal(err)
	}
	return d
}

// demarrage : un passage de l'agent, d'une seconde au plus. Rend le nombre de
// redémarrages demandés.
func demarrage(t *testing.T, dossier, serveur string, essai time.Duration) int {
	t.Helper()
	var n atomic.Int32
	ctx, fin := context.WithTimeout(context.Background(), time.Second)
	defer fin()
	c := base()
	c.Serveur = serveur
	l := &Lien{Cfg: c, Locale: c, Token: "t", Client: http.DefaultClient, Journal: slog.New(slog.DiscardHandler),
		Installateur: majagent.NewInstallateur(dossier, ""), Redemarrer: func(string) { n.Add(1); fin() }}
	l.ReglerRythmes(200*time.Millisecond, time.Hour, time.Hour, essai, 0)
	l.Tourner(ctx)
	return int(n.Load())
}

func serveurLent(t *testing.T) string {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(50 * time.Millisecond)
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(s.Close)
	return s.URL
}

func serveurAbsent(t *testing.T) string {
	s := httptest.NewServer(http.NotFoundHandler())
	s.Close()
	return s.URL
}

// Retour arrière fait, mais échec impossible à noter (disque plein) : la
// version remise ne redémarre plus sans fin. L'essai reste ouvert (pas de
// réinstallation), et l'échec est noté dès que le disque est libéré.
func TestEchecNonNoteSansRedemarrage(t *testing.T) {
	ancien := periodeEchecNonNote
	periodeEchecNonNote = 100 * time.Millisecond
	t.Cleanup(func() { periodeEchecNonNote = ancien })
	url := serveurLent(t)
	d := essaiPrepare(t, "mirador-agent-1.0.0", time.Now().Add(-11*time.Minute))
	bloque := filepath.Join(d, "echec.json")
	if err := os.MkdirAll(filepath.Join(bloque, "x"), 0o755); err != nil { // écriture impossible
		t.Fatal(err)
	}
	inst := majagent.NewInstallateur(d, "")
	for range 2 {
		if n := demarrage(t, d, url, 10*time.Minute); n != 0 {
			t.Fatal("la version remise redémarre encore")
		}
	}
	if e, _ := inst.EnEssai(); e == nil {
		t.Fatal("essai oublié sans échec noté : la version cassée serait réinstallée")
	}
	if err := os.RemoveAll(bloque); err != nil {
		t.Fatal(err)
	}
	if n := demarrage(t, d, url, 10*time.Minute); n != 0 {
		t.Error("redémarrage inutile une fois l'échec noté")
	}
	if v, _ := inst.DernierEchec(); v != "1.1.0" {
		t.Errorf("échec non noté après la fin de la panne : %q", v)
	}
	if e, _ := inst.EnEssai(); e != nil {
		t.Error("essai encore ouvert")
	}
}

// Machine éteinte pendant l'essai : au retour, la nouvelle version a le temps
// de joindre le serveur ; elle n'est plus retirée aussitôt.
func TestEssaiReprisApresMachineEteinte(t *testing.T) {
	d := essaiPrepare(t, "mirador-agent-1.1.0", time.Now().Add(-time.Hour))
	if n := demarrage(t, d, serveurLent(t), 10*time.Minute); n != 0 {
		t.Error("redémarrage demandé")
	}
	inst := majagent.NewInstallateur(d, "")
	if c, _ := os.Readlink(filepath.Join(d, "current")); c != "mirador-agent-1.1.0" {
		t.Errorf("version saine retirée : %s", c)
	}
	if e, _ := inst.EnEssai(); e != nil {
		t.Error("mise à jour non confirmée")
	}
}

// Le second délai n'est donné qu'une fois : une version qui ne joint jamais
// le serveur est retirée, même si l'agent redémarre.
func TestEssaiReprisUneSeuleFois(t *testing.T) {
	d := essaiPrepare(t, "mirador-agent-1.1.0", time.Now().Add(-time.Hour))
	url := serveurAbsent(t)
	if n := demarrage(t, d, url, 1200*time.Millisecond); n != 0 { // délai plus long que le passage
		t.Fatal("pas de second délai")
	}
	if n := demarrage(t, d, url, 1200*time.Millisecond); n != 1 {
		t.Errorf("%d redémarrages, 1 attendu : version jamais retirée", n)
	}
	if c, _ := os.Readlink(filepath.Join(d, "current")); c != "mirador-agent-1.0.0" {
		t.Errorf("version en service : %s", c)
	}
}

// Version précédente disparue : l'essai se termine quand même dès que le
// serveur répond, sinon plus aucune mise à jour ne passe.
func TestEssaiFiniSansVersionPrecedente(t *testing.T) {
	d := essaiPrepare(t, "mirador-agent-1.1.0", time.Now())
	_ = os.Remove(filepath.Join(d, "mirador-agent-1.0.0"))
	// Le serveur répond après la fin du délai d'essai.
	var debut = time.Now()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if time.Since(debut) < 400*time.Millisecond {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer s.Close()
	demarrage(t, d, s.URL, 100*time.Millisecond)
	if e, _ := majagent.NewInstallateur(d, "").EnEssai(); e != nil {
		t.Error("essai toujours en cours alors que le serveur répond")
	}
}

// Configuration impossible à enregistrer (disque plein) : demandes espacées,
// pas le document entier toutes les 2 s (serveur qui garde la demande ouverte).
func TestConfigNonEnregistreeEspacee(t *testing.T) {
	ancienne := repriseConfig
	repriseConfig = 3 * time.Second
	t.Cleanup(func() { repriseConfig = ancienne })
	var demandes atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/config") {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		demandes.Add(1)
		w.Header().Set(protocole.EnteteAttente, "1")
		_, _ = w.Write([]byte(`{"systemd":false}`))
	}))
	defer s.Close()
	c := base()
	c.Serveur = s.URL
	c.FichierConfigDistante = filepath.Join(t.TempDir(), "absent", "x.json")
	l := &Lien{Cfg: c, Locale: c, Token: "t", Client: http.DefaultClient, Journal: slog.New(slog.DiscardHandler), Redemarrer: func(string) {}}
	l.ReglerRythmes(time.Hour, time.Hour, time.Hour, time.Hour, 0)
	l.attenteConfig = AttenteConfig
	ctx, fin := context.WithTimeout(context.Background(), 5*time.Second)
	defer fin()
	l.Tourner(ctx)
	if n := demandes.Load(); n != 2 { // avant : 3 (à 0, 2 et 4 s)
		t.Errorf("%d demandes complètes en 5 s, 2 attendues", n)
	}
}
