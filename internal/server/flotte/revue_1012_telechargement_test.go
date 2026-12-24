// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/ingestion"
)

// SPEC § 181 (revue du 10/12), point 3 : le binaire d'installation passe
// par les places de téléchargement, un seul en cours par jeton.
func TestInstallationPlacesDeTelechargement(t *testing.T) {
	b := nouveauBanc(t)
	embarque := filepath.Join(b.dir, "agent")
	b.f.opt.DossierAgent = embarque
	_ = os.MkdirAll(embarque, 0o750)
	_ = os.WriteFile(filepath.Join(embarque, "mirador-agent-linux-amd64"), []byte("binaire"), 0o600)
	jeton, err := CreerJeton(ctx, b.db, time.Hour, "admin", t0)
	if err != nil {
		t.Fatal(err)
	}
	chemin := protocole.CheminInstallationBinaire + "?arch=amd64"
	e := ingestion.Empreinte(jeton)
	cleJeton := "j:" + hex.EncodeToString(e[:8])
	ing := b.f.opt.Ingestion

	// Un téléchargement de ce jeton déjà en cours : le suivant attend.
	liberer, ok := ing.PrendreTelechargement(httptest.NewRecorder(), cleJeton)
	if !ok {
		t.Fatal("place refusée")
	}
	if w := b.requete(http.MethodGet, chemin, jeton, nil, "198.51.100.40"); w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") == "" {
		t.Fatalf("2e téléchargement du même jeton : %d", w.Code)
	}
	liberer()
	if w := b.requete(http.MethodGet, chemin, jeton, nil, "198.51.100.40"); w.Code != http.StatusOK {
		t.Fatalf("après la fin du premier : %d", w.Code)
	}
	// Toutes les places prises (2 par défaut) par d'autres : refus aussi.
	l1, _ := ing.PrendreTelechargement(httptest.NewRecorder(), "j:autre1")
	l2, _ := ing.PrendreTelechargement(httptest.NewRecorder(), "j:autre2")
	if w := b.requete(http.MethodGet, chemin, jeton, nil, "198.51.100.40"); w.Code != http.StatusServiceUnavailable {
		t.Fatalf("places toutes prises : %d", w.Code)
	}
	l1()
	l2()
	// Un faux jeton ne prend aucune place (refusé avant).
	if w := b.requete(http.MethodGet, chemin, "mirador_enrol_faux_faux_faux_faux_faux", nil, "198.51.100.41"); w.Code != http.StatusUnauthorized {
		t.Fatalf("faux jeton : %d", w.Code)
	}
	l3, ok3 := ing.PrendreTelechargement(httptest.NewRecorder(), "j:x")
	l4, ok4 := ing.PrendreTelechargement(httptest.NewRecorder(), "j:y")
	if !ok3 || !ok4 {
		t.Fatal("une place est restée prise")
	}
	l3()
	l4()
}

// Point 3 (suite) : mise à jour d'un agent, un seul binaire en cours par
// machine.
func TestMajUnTelechargementParMachine(t *testing.T) {
	b := nouveauBanc(t)
	token, err := TokenManuel(ctx, b.db, "pc-maj", "admin", t0)
	if err != nil {
		t.Fatal(err)
	}
	var id int64
	if err := b.db.QueryRow(`SELECT id FROM machines WHERE nom = 'pc-maj'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	ouvrir := func() (*httptest.ResponseRecorder, func(), bool) {
		r := httptest.NewRequest(http.MethodGet, protocole.CheminBinaire, nil)
		r.RemoteAddr = "192.0.2.10:5000"
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		_, liberer, ok := b.f.opt.Ingestion.AccueillirTelechargement(w, r)
		return w, liberer, ok
	}
	accueil := func() int {
		w, liberer, ok := ouvrir()
		if ok {
			liberer()
			return http.StatusOK
		}
		return w.Code
	}
	// Installations : places à part (SPEC § 317), une par machine aussi.
	installe, ok := b.f.opt.Ingestion.PrendreTelechargement(httptest.NewRecorder(), ingestion.CleMachine(id))
	if !ok {
		t.Fatal("place refusée")
	}
	defer installe()
	if _, ok := b.f.opt.Ingestion.PrendreTelechargement(httptest.NewRecorder(), ingestion.CleMachine(id)); ok {
		t.Error("deux installations en même temps pour une machine")
	}
	_, liberer, ok := ouvrir()
	if !ok {
		t.Fatal("mise à jour refusée pendant une installation")
	}
	if c := accueil(); c != http.StatusServiceUnavailable {
		t.Fatalf("2e binaire de la même machine : %d", c)
	}
	liberer()
	if c := accueil(); c != http.StatusOK {
		t.Fatalf("après la fin du premier : %d", c)
	}
}

// Point 7 : token d'une machine liée à son empreinte : l'en-tête
// d'empreinte, s'il est envoyé, est contrôlé sur la route d'installation.
func TestInstallationEmpreinteControlee(t *testing.T) {
	b := nouveauBanc(t)
	embarque := filepath.Join(b.dir, "agent")
	b.f.opt.DossierAgent = embarque
	_ = os.MkdirAll(embarque, 0o750)
	_ = os.WriteFile(filepath.Join(embarque, "mirador-agent-linux-amd64"), []byte("binaire"), 0o600)
	token, err := TokenManuel(ctx, b.db, "liee", "admin", t0)
	if err != nil {
		t.Fatal(err)
	}
	bonne, autre := strings.Repeat("a", 32), strings.Repeat("b", 32)
	if _, err := b.db.Exec(`UPDATE machines SET empreinte_liee = ? WHERE nom = 'liee'`, bonne); err != nil {
		t.Fatal(err)
	}
	b.f.opt.Ingestion.Auth().Oublier()
	chemin := protocole.CheminInstallationBinaire + "?arch=amd64"
	if w := b.requete(http.MethodGet, chemin, token, nil, "198.51.100.50", protocole.EnteteEmpreinte, autre); w.Code != http.StatusUnauthorized {
		t.Fatalf("autre empreinte acceptée : %d", w.Code)
	}
	if w := b.requete(http.MethodGet, chemin, token, nil, "198.51.100.51", protocole.EnteteEmpreinte, bonne); w.Code != http.StatusOK {
		t.Fatalf("bonne empreinte refusée : %d %s", w.Code, w.Body)
	}
	// Le script d'installation n'envoie pas l'en-tête : contrôle d'avant.
	if w := b.requete(http.MethodGet, chemin, token, nil, "198.51.100.52"); w.Code != http.StatusOK {
		t.Fatalf("sans en-tête : %d", w.Code)
	}
}
