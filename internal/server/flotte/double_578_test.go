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
	// Fichier abîmé : import refusé.
	fichiers[base+signature.Suffixe] = []byte(`{"p384":"x"}`)
	if err := importer(); err == nil {
		t.Error("signatures abîmées importées")
	}
}
