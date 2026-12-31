// SPDX-License-Identifier: GPL-3.0-or-later

package distant

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/agent/majagent"
	"mirador-stack/internal/protocole"
	"mirador-stack/internal/signature"
	"mirador-stack/internal/version"
)

// L'agent demande les nouvelles signatures (SPEC § 578) et s'en sert avant de
// télécharger : sans elles, une machine qui a la nouvelle clé ne télécharge rien.
func TestNouvellesSignaturesAgent(t *testing.T) {
	k, err := signature.NouvellePrivee()
	if err != nil {
		t.Fatal(err)
	}
	ancienne, ancienneVersion := majagent.ClesPubliques, version.Version
	defer func() { majagent.ClesPubliques, version.Version = ancienne, ancienneVersion }()
	version.Version = "1.0.0"
	if majagent.ClesPubliques, err = k.Publique(); err != nil {
		t.Fatal(err)
	}
	m := &protocole.Manifeste{Version: "99.0.0", Architecture: runtime.GOARCH, SHA256: strings.Repeat("a", 64), Taille: 10}
	rep := protocole.ReponseMaj{Manifeste: m}
	telecharge, demande := false, ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != protocole.CheminMaj {
			telecharge = true
			http.NotFound(w, r)
			return
		}
		demande = r.Header.Get(protocole.EnteteSignatures)
		_ = json.NewEncoder(w).Encode(rep)
	}))
	defer srv.Close()
	dossier := t.TempDir()
	l := &Lien{Cfg: config.Agent{Serveur: srv.URL}, Client: srv.Client(), Journal: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Installateur: majagent.NewInstallateur(dossier, ""), Locale: config.Agent{FichierCles: filepath.Join(dossier, "absent")}}

	if err := l.mettreAJour(t.Context()); err == nil || !errors.Is(err, signature.ErrAbsente) || telecharge {
		t.Fatalf("sans signatures : %v (téléchargement : %v)", err, telecharge)
	}
	if demande == "" {
		t.Error("nouvelles signatures pas demandées")
	}
	if rep.Signatures, err = k.Signer(m.MessageSigne()); err != nil {
		t.Fatal(err)
	}
	if err := l.mettreAJour(t.Context()); err == nil || strings.Contains(err.Error(), "refusée") || !telecharge {
		t.Fatalf("avec signatures : %v (téléchargement : %v)", err, telecharge)
	}
}

// Passage à la nouvelle clé (SPEC § 579) : pris avec une version signée des deux
// façons, puis Ed25519 seul est refusé et aucun autre document n'est accepté.
func TestAdopterNouvelleCle(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(nil)
	ancienne, ancienneVersion := majagent.ClesPubliques, version.Version
	defer func() { majagent.ClesPubliques, version.Version = ancienne, ancienneVersion }()
	majagent.ClesPubliques, version.Version = base64.StdEncoding.EncodeToString(pub), "1.0.0"
	k, _ := signature.NouvellePrivee()
	cle, _ := k.Publique()
	k2, _ := signature.NouvellePrivee()
	cle2, _ := k2.Publique()

	m := &protocole.Manifeste{Version: "99.0.0", Architecture: runtime.GOARCH, SHA256: strings.Repeat("a", 64), Taille: 10}
	m.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(priv, m.MessageSigne()))
	var rep protocole.ReponseMaj
	telecharge := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != protocole.CheminMaj {
			telecharge = true
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(rep)
	}))
	defer srv.Close()
	dossier := t.TempDir()
	garde := filepath.Join(dossier, majagent.NomAnnonce)
	l := &Lien{Cfg: config.Agent{Serveur: srv.URL}, Client: srv.Client(), Journal: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Installateur: majagent.NewInstallateur(dossier, "")}
	essai := func(quoi string, s *signature.Signatures, a *signature.Annonce, accepte, adopte bool) {
		t.Helper()
		rep, telecharge = protocole.ReponseMaj{Manifeste: m, Signatures: s, NouvelleCle: a}, false
		err := l.mettreAJour(t.Context())
		if telecharge != accepte {
			t.Fatalf("%s : version acceptée = %v (%v)", quoi, telecharge, err)
		}
		if _, e := os.Stat(garde); (e == nil) != adopte {
			t.Fatalf("%s : clé adoptée = %v", quoi, e == nil)
		}
	}
	bonne, _ := signature.SignerAnnonce(priv, cle)
	autre, _ := signature.SignerAnnonce(priv, cle2)
	_, inconnue, _ := ed25519.GenerateKey(nil)
	fausse, _ := signature.SignerAnnonce(inconnue, cle)
	s, _ := k.Signer(m.MessageSigne())
	s2, _ := k2.Signer(m.MessageSigne())

	essai("sans rien", nil, nil, true, false)
	essai("document trop tôt", nil, bonne, true, false)
	essai("document d'une clé inconnue", s, fausse, true, false)
	essai("version signée par une autre clé", s2, bonne, true, false)
	if v := l.cleDoubleADire(); v != protocole.CleDoubleManuelle {
		t.Errorf("avant l'adoption, annonce %q", v)
	}
	essai("bon document", s, bonne, true, true)
	// Dit au serveur aussitôt, même si l'installation échoue (SPEC § 581).
	if v := l.cleDoubleADire(); v != majagent.EmpreinteCle(cle) {
		t.Errorf("après l'adoption, annonce %q", v)
	}
	essai("ensuite, sans le document", s, nil, true, true)
	essai("ensuite, Ed25519 seul", nil, nil, false, true)
	essai("ensuite, un autre document", s2, autre, false, true)
	// Document gardé abîmé : refus, jamais Ed25519 seul ; le bon document répare.
	if err := os.WriteFile(garde, []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	essai("document gardé abîmé", s, nil, false, true)
	essai("document renvoyé", s, bonne, true, true)
}
