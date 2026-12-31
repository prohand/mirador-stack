// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/agent/majagent"
	"mirador-stack/internal/protocole"
	"mirador-stack/internal/signature"
)

// Nouvelles signatures (SPEC § 578) : importées si la version en a, données
// seulement à un agent qui sait les lire.
func TestNouvellesSignatures(t *testing.T) {
	b := nouveauBanc(t)
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	ancienne := majagent.ClesPubliques
	majagent.ClesPubliques = base64.StdEncoding.EncodeToString(pub)
	defer func() { majagent.ClesPubliques = ancienne }()
	k, _ := signature.NouvellePrivee()
	pub2, _ := k.Publique()

	binaire := []byte("agent amd64 signé")
	m := signer(t, priv, "1.1.0", "amd64", binaire)
	s, _ := k.Signer(m.MessageSigne())
	const base = "/moi/mirador/releases/download/v1.1.0/mirador-agent-1.1.0-linux-amd64"
	fichiers := map[string][]byte{base: binaire}
	fichiers[base+".manifeste.json"], _ = json.Marshal(m)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c, ok := fichiers[r.URL.Path]; ok {
			_, _ = w.Write(c)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	importer := func() error {
		_, err := ImporterGitHub(ctx, b.db, b.f.opt.DossierVersions, SourceGitHub{Base: srv.URL, Client: srv.Client()}, "moi/mirador", "v1.1.0", "admin", t0)
		return err
	}
	if err := importer(); err != nil {
		t.Fatalf("version sans nouvelles signatures : %v", err)
	}
	if err := DefinirCible(ctx, b.db, 0, "1.1.0", "admin", t0); err != nil {
		t.Fatal(err)
	}
	token, _ := TokenManuel(ctx, b.db, "pc", "admin", t0)
	corps, _ := json.Marshal(protocole.Battement{Version: "1.0.0", Architecture: "amd64"})
	b.requete(http.MethodPost, protocole.CheminBattement, token, corps, "")
	_ = b.f.EcrireBattements(ctx)
	b.f.opt.Ingestion.Auth().Oublier()
	lire := func(entetes ...string) (protocole.ReponseMaj, string) {
		t.Helper()
		w := b.requete(http.MethodGet, protocole.CheminMaj, token, nil, "", append([]string{protocole.EnteteVersion, "1.0.0"}, entetes...)...)
		var rep protocole.ReponseMaj
		if err := json.Unmarshal(w.Body.Bytes(), &rep); err != nil || rep.Manifeste == nil {
			t.Fatalf("réponse : %s", w.Body)
		}
		return rep, w.Body.String()
	}
	if rep, _ := lire(protocole.EnteteSignatures, "1"); rep.Signatures != nil {
		t.Error("signatures inventées")
	}

	fichiers[base+signature.Suffixe], _ = json.Marshal(s)
	if err := importer(); err != nil {
		t.Fatal(err)
	}
	// Agent d'avant : réponse inchangée.
	if _, brut := lire(); strings.Contains(brut, "signatures") {
		t.Errorf("champ inconnu envoyé à un ancien agent : %s", brut)
	}
	rep, brut := lire(protocole.EnteteSignatures, "1")
	if len(brut) > 16<<10 {
		t.Errorf("réponse de %d octets : refusée par l'agent", len(brut))
	}
	rep.Manifeste.Signatures = rep.Signatures
	if err := majagent.VerifierSignature(rep.Manifeste, pub2); err != nil {
		t.Errorf("refusé par une machine qui a la nouvelle clé : %v", err)
	}
	// Document « nouvelle clé » (SPEC § 579) : signé par la clé actuelle
	// seulement, joint à cette version, jamais à un ancien agent.
	_, inconnue, _ := ed25519.GenerateKey(rand.Reader)
	document := func(priv ed25519.PrivateKey, cle string) string {
		a, err := signature.SignerAnnonce(priv, cle)
		if err != nil {
			t.Fatal(err)
		}
		brut, _ := json.Marshal(a)
		return string(brut)
	}
	if err := DefinirNouvelleCle(ctx, b.db, document(inconnue, pub2), "admin", t0); err == nil {
		t.Error("document signé par une clé inconnue accepté")
	}
	k3, _ := signature.NouvellePrivee()
	pub3, _ := k3.Publique()
	// Ordre fixe : la suite du test attend le document de pub2, posé en dernier.
	for _, cle := range []string{pub3, pub2} {
		attendu := cle == pub2
		if err := DefinirNouvelleCle(ctx, b.db, document(priv, cle)+"\n", "admin", t0); err != nil {
			t.Fatal(err)
		}
		if _, brut := lire(); strings.Contains(brut, "nouvelle_cle") {
			t.Error("document envoyé à un ancien agent")
		}
		rep, brut := lire(protocole.EnteteSignatures, "1")
		if (rep.NouvelleCle != nil) != attendu {
			t.Errorf("document joint : %v, attendu %v", rep.NouvelleCle != nil, attendu)
		}
		if len(brut) > 16<<10 {
			t.Errorf("réponse de %d octets : refusée par l'agent", len(brut))
		}
	}
	// Script d'installation (SPEC § 580) : mêmes signatures et même document,
	// sur une ligne, avec le même jeton que le binaire.
	jeton, err := CreerJeton(ctx, b.db, time.Hour, "admin", t0)
	if err != nil {
		t.Fatal(err)
	}
	w := b.requete(http.MethodGet, protocole.CheminInstallationBinaire+"?arch=amd64", jeton, nil, "")
	if w.Code != http.StatusOK || w.Header().Get(protocole.EnteteSignatures) != "oui" {
		t.Fatalf("binaire : %d %q", w.Code, w.Header())
	}
	adresse := protocole.CheminInstallationSignatures + "?arch=amd64&produit=mirador-agent&sha256="
	if w := b.requete(http.MethodGet, adresse+m.SHA256, "", nil, "198.51.100.41"); w.Code != http.StatusUnauthorized {
		t.Errorf("signatures sans jeton : %d", w.Code)
	}
	if w := b.requete(http.MethodGet, adresse+strings.Repeat("0", 64), jeton, nil, ""); w.Code != http.StatusNotFound {
		t.Errorf("signatures d'un binaire inconnu : %d", w.Code)
	}
	w = b.requete(http.MethodGet, adresse+m.SHA256, jeton, nil, "")
	var inst protocole.ReponseSignatures
	if err := json.Unmarshal(w.Body.Bytes(), &inst); err != nil || inst.Signatures == nil || *inst.Signatures != *s || inst.NouvelleCle == nil {
		t.Fatalf("signatures pour le script : %d %.200s", w.Code, w.Body)
	}
	if strings.Contains(strings.TrimSpace(w.Body.String()), "\n") || strings.Contains(w.Body.String(), ": ") || w.Body.Len() > 16<<10 {
		t.Error("réponse illisible par le script")
	}
	if err := DefinirNouvelleCle(ctx, b.db, "", "admin", t0); err != nil {
		t.Fatal(err)
	}
	if rep, _ := lire(protocole.EnteteSignatures, "1"); rep.NouvelleCle != nil {
		t.Error("document retiré, mais envoyé")
	}
	var n int
	if _ = b.db.QueryRow(`SELECT COUNT(*) FROM audit WHERE action = 'nouvelle_cle'`).Scan(&n); n != 3 {
		t.Errorf("audit : %d lignes", n)
	}
	// Fichier abîmé : import refusé.
	fichiers[base+signature.Suffixe] = []byte(`{"p384":"x"}`)
	if err := importer(); err == nil {
		t.Error("signatures abîmées importées")
	}
}
