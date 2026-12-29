// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	essais "mirador-stack/internal/sondes"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/agent/majagent"
	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/base"
	"mirador-stack/internal/server/ingestion"
	"mirador-stack/internal/server/stockage"
	"mirador-stack/internal/server/web"
)

var (
	t0  = time.Date(2026, 11, 10, 9, 0, 0, 0, time.UTC)
	ctx = context.Background()
)

type banc struct {
	db  *sql.DB
	f   *Flotte
	h   http.Handler
	dir string
}

func nouveauBanc(t *testing.T) *banc {
	t.Helper()
	OublierDemandes() // rien du test d'avant
	dir := t.TempDir()
	db, err := base.Ouvrir(filepath.Join(dir, "mirador.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := base.Migrer(ctx, db, dir); err != nil {
		t.Fatal(err)
	}
	mem := &stockage.Memoire{}
	maintenant := func() time.Time { return t0 }
	ing := ingestion.Nouvelle(ingestion.Options{DB: db, Metriques: mem, Logs: stockage.LogsMemoire{Memoire: mem}, Maintenant: maintenant})
	f := Nouvelle(Options{DB: db, Ingestion: ing, DossierVersions: filepath.Join(dir, "versions"), Maintenant: maintenant})
	m := http.NewServeMux()
	ing.Routes(m)
	f.Routes(m)
	return &banc{db: db, f: f, h: web.IPClient(nil)(m), dir: dir}
}

func (b *banc) requete(methode, chemin, token string, corps []byte, ip string, entetes ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(methode, chemin, bytes.NewReader(corps))
	if ip == "" {
		ip = "192.0.2.10"
	}
	r.RemoteAddr = net.JoinHostPort(ip, "5000")
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	for i := 0; i+1 < len(entetes); i += 2 {
		r.Header.Set(entetes[i], entetes[i+1])
	}
	w := httptest.NewRecorder()
	b.h.ServeHTTP(w, r)
	return w
}

func (b *banc) enroler(t *testing.T, jeton, identifiant, nom, ip string) protocole.ReponseEnrolement {
	t.Helper()
	corps, _ := json.Marshal(protocole.DemandeEnrolement{Jeton: jeton, NomPropose: nom, Version: "1.0.0",
		Architecture: "amd64", Identifiant: identifiant})
	w := b.requete(http.MethodPost, protocole.CheminEnrolement, "", corps, ip)
	if w.Code != http.StatusOK {
		t.Fatalf("enrôlement : HTTP %d %s", w.Code, w.Body)
	}
	var rep protocole.ReponseEnrolement
	if err := json.Unmarshal(w.Body.Bytes(), &rep); err != nil {
		t.Fatal(err)
	}
	return rep
}

const (
	idA = "0123456789abcdef0123456789abcdef"
	idB = "fedcba9876543210fedcba9876543210"
)

func TestEnrolementComplet(t *testing.T) {
	b := nouveauBanc(t)
	jeton, err := CreerJeton(ctx, b.db, time.Hour, "admin", t0)
	if err != nil {
		t.Fatal(err)
	}
	if rep := b.enroler(t, jeton, idA, "pc-bureau", "198.51.100.4"); rep.Statut != protocole.EnAttente || rep.Attente != 30 {
		t.Fatalf("1re demande : %+v", rep)
	}
	if rep := b.enroler(t, jeton, idA, "pc-bureau", "198.51.100.4"); rep.Statut != protocole.EnAttente {
		t.Fatalf("en attente : %+v", rep)
	}
	// Une autre installation qui aurait volé le jeton : refusée.
	if rep := b.enroler(t, jeton, idB, "pirate", "203.0.113.66"); rep.Statut != protocole.Refuse {
		t.Fatalf("autre identifiant : %+v", rep)
	}
	if err := Approuver(ctx, b.db, "pc-bureau", true, "admin", t0); err != nil {
		t.Fatal(err)
	}
	rep := b.enroler(t, jeton, idA, "pc-bureau", "198.51.100.4")
	if rep.Statut != protocole.Approuve || !strings.HasPrefix(rep.Token, PrefixeToken) || rep.Nom != "pc-bureau" {
		t.Fatalf("approuvée : %+v", rep)
	}
	// Le token marche, depuis l'adresse de la demande seulement.
	if w := b.requete(http.MethodGet, protocole.CheminConfig, rep.Token, nil, "198.51.100.4"); w.Code != http.StatusOK {
		t.Fatalf("config avec le token : %d", w.Code)
	}
	if w := b.requete(http.MethodGet, protocole.CheminConfig, rep.Token, nil, "198.51.100.5"); w.Code != http.StatusForbidden {
		t.Fatalf("autre adresse : %d", w.Code)
	}
	// Réponse perdue : nouvelle demande → nouveau token, l'ancien ne marche plus.
	rep2 := b.enroler(t, jeton, idA, "pc-bureau", "198.51.100.4")
	if rep2.Token == rep.Token {
		t.Fatal("même token remis deux fois")
	}
	if w := b.requete(http.MethodGet, protocole.CheminConfig, rep.Token, nil, "198.51.100.4"); w.Code != http.StatusUnauthorized {
		t.Fatalf("ancien token : %d", w.Code)
	}
	var actifs int
	_ = b.db.QueryRow(`SELECT count(*) FROM tokens WHERE revoque_le = 0`).Scan(&actifs)
	if actifs != 1 {
		t.Errorf("%d tokens actifs", actifs)
	}
	// Jamais de secret dans l'audit.
	var n int
	_ = b.db.QueryRow(`SELECT count(*) FROM audit WHERE apres LIKE ? OR avant LIKE ?`, "%"+rep2.Token+"%", "%"+jeton+"%").Scan(&n)
	if n != 0 {
		t.Error("secret écrit dans l'audit")
	}
}

func TestEnrolementRefus(t *testing.T) {
	b := nouveauBanc(t)
	if rep := b.enroler(t, "mirador_enrol_inconnu-0123456789", idA, "pc", ""); rep.Statut != protocole.Refuse {
		t.Fatalf("jeton inconnu : %+v", rep)
	}
	expire, _ := CreerJeton(ctx, b.db, time.Minute, "admin", t0.Add(-time.Hour))
	if rep := b.enroler(t, expire, idA, "pc", ""); rep.Statut != protocole.Refuse {
		t.Fatalf("jeton expiré : %+v", rep)
	}
	// Nom déjà pris : refusé, mais le jeton reste utilisable avec un autre nom.
	if _, err := TokenManuel(ctx, b.db, "pris", "admin", t0); err != nil {
		t.Fatal(err)
	}
	jeton, _ := CreerJeton(ctx, b.db, time.Hour, "admin", t0)
	if rep := b.enroler(t, jeton, idA, "pris", ""); rep.Statut != protocole.Refuse || rep.Message != msgNomPris {
		t.Fatalf("nom pris : %+v", rep)
	}
	if rep := b.enroler(t, jeton, idA, "libre", ""); rep.Statut != protocole.EnAttente {
		t.Fatalf("autre nom : %+v", rep)
	}
	if err := Refuser(ctx, b.db, "libre", "admin", t0); err != nil {
		t.Fatal(err)
	}
	if rep := b.enroler(t, jeton, idA, "libre", ""); rep.Statut != protocole.Refuse || rep.Message != msgRefusee {
		t.Fatalf("refusée : %+v", rep)
	}
	// Demandes mal formées : 400.
	for _, corps := range []string{`{"jeton":"x"}`, `{"inconnu":1}`, `pas du json`,
		`{"jeton":"` + jeton + `","nom_propose":"a","version":"1","architecture":"mips","identifiant":"` + idA + `"}`} {
		if w := b.requete(http.MethodPost, protocole.CheminEnrolement, "", []byte(corps), "198.51.100.200"); w.Code != http.StatusBadRequest {
			t.Errorf("%s : %d", corps, w.Code)
		}
	}
}

func TestEnrolementForceBrute(t *testing.T) {
	b := nouveauBanc(t)
	for i := 0; i < 10; i++ {
		b.enroler(t, "mirador_enrol_faux-0123456789-"+string(rune('a'+i)), idA, "pc", "203.0.113.9")
	}
	corps, _ := json.Marshal(protocole.DemandeEnrolement{Jeton: "mirador_enrol_faux-0123456789-z", NomPropose: "pc",
		Version: "1.0.0", Architecture: "amd64", Identifiant: idA})
	if w := b.requete(http.MethodPost, protocole.CheminEnrolement, "", corps, "203.0.113.9"); w.Code != http.StatusTooManyRequests {
		t.Fatalf("après 10 jetons faux : %d", w.Code)
	}
}

func TestConfigDistante(t *testing.T) {
	b := nouveauBanc(t)
	token, _ := TokenManuel(ctx, b.db, "pc", "admin", t0)
	if err := DefinirEtiquettes(ctx, b.db, "pc", "maison", "prod", "serveurs", "admin", t0); err != nil {
		t.Fatal(err)
	}
	id, _ := IDMachine(ctx, b.db, "pc")
	for portee, doc := range map[string]string{
		"defaut":              `{"intervalle":"60s","journal":true}`,
		"groupe:serveurs":     `{"intervalle":"30s"}`,
		"machine:" + itoa(id): `{"logs_debit":50}`,
	} {
		if err := DefinirConfig(ctx, b.db, portee, []byte(doc), "admin", t0); err != nil {
			t.Fatalf("%s : %v", portee, err)
		}
	}
	w := b.requete(http.MethodGet, protocole.CheminConfig, token, nil, "")
	if w.Code != http.StatusOK || w.Body.String() != `{"intervalle":"30s","journal":true,"logs_debit":50}` {
		t.Fatalf("config fusionnée : %d %s", w.Code, w.Body)
	}
	etag := w.Header().Get("ETag")
	if w := b.requete(http.MethodGet, protocole.CheminConfig, token, nil, "", "If-None-Match", etag); w.Code != http.StatusNotModified || w.Body.Len() != 0 {
		t.Fatalf("ETag : %d", w.Code)
	}
	// Documents refusés dès l'enregistrement.
	for _, doc := range []string{`{"commande":"rm -rf /"}`, `{"intervalle":"1s"}`, `{"url_metriques":"https://ailleurs"}`, `[1]`} {
		if err := DefinirConfig(ctx, b.db, "defaut", []byte(doc), "admin", t0); err == nil {
			t.Errorf("document accepté : %s", doc)
		}
	}
	if err := DefinirConfig(ctx, b.db, "partout", []byte(`{}`), "admin", t0); err == nil {
		t.Error("portée invalide acceptée")
	}
	// Retirer une portée.
	_ = DefinirConfig(ctx, b.db, "machine:"+itoa(id), nil, "admin", t0)
	w = b.requete(http.MethodGet, protocole.CheminConfig, token, nil, "", "If-None-Match", etag)
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), "logs_debit") {
		t.Fatalf("après retrait : %d %s", w.Code, w.Body)
	}
	// Sans token : refusé.
	if w := b.requete(http.MethodGet, protocole.CheminConfig, "", nil, "198.51.100.77"); w.Code != http.StatusUnauthorized {
		t.Fatalf("sans token : %d", w.Code)
	}
}

func itoa(i int64) string { return strconv.FormatInt(i, 10) }

func TestBattement(t *testing.T) {
	b := nouveauBanc(t)
	token, _ := TokenManuel(ctx, b.db, "pc", "admin", t0)
	corps, _ := json.Marshal(protocole.Battement{Version: "1.2.3", Architecture: "arm64", Demarrage: t0.Add(-time.Hour),
		MajEchec: "self-test du nouveau binaire en échec"})
	if w := b.requete(http.MethodPost, protocole.CheminBattement, token, corps, ""); w.Code != http.StatusNoContent {
		t.Fatalf("battement : %d %s", w.Code, w.Body)
	}
	if err := b.f.EcrireBattements(ctx); err != nil {
		t.Fatal(err)
	}
	var version, arch, echec string
	var le, demarrage int64
	_ = b.db.QueryRow(`SELECT version_agent, architecture, maj_echec, battement_le, demarrage_le FROM machines WHERE nom = 'pc'`).
		Scan(&version, &arch, &echec, &le, &demarrage)
	if version != "1.2.3" || arch != "arm64" || echec == "" || le != t0.Unix() || demarrage != t0.Add(-time.Hour).Unix() {
		t.Fatalf("en base : %s %s %q %d %d", version, arch, echec, le, demarrage)
	}
	// SPEC § 62 : un changement (nouvelle version après mise à jour) est
	// écrit tout de suite, sans attendre le lot de la minute ; un battement
	// sans changement attend le lot.
	envoyer := func(v protocole.Battement) {
		t.Helper()
		c, _ := json.Marshal(v)
		if w := b.requete(http.MethodPost, protocole.CheminBattement, token, c, ""); w.Code != http.StatusNoContent {
			t.Fatalf("battement : %d", w.Code)
		}
	}
	lireVersion := func() (v string, le int64) {
		_ = b.db.QueryRow(`SELECT version_agent, battement_le FROM machines WHERE nom = 'pc'`).Scan(&v, &le)
		return
	}
	h := t0
	b.f.opt.Maintenant = func() time.Time { return h }
	h = h.Add(time.Minute)
	envoyer(protocole.Battement{Version: "1.2.4", Architecture: "arm64", Demarrage: t0.Add(time.Minute)})
	if v, le := lireVersion(); v != "1.2.4" || le != t0.Add(time.Minute).Unix() {
		t.Fatalf("nouvelle version pas écrite tout de suite : %s %d", v, le)
	}
	h = h.Add(time.Minute)
	envoyer(protocole.Battement{Version: "1.2.4", Architecture: "arm64", Demarrage: t0.Add(time.Minute)})
	if _, le := lireVersion(); le != t0.Add(time.Minute).Unix() {
		t.Fatalf("battement sans changement écrit hors du lot : %d", le)
	}
	_ = b.f.EcrireBattements(ctx)
	if _, le := lireVersion(); le != t0.Add(2*time.Minute).Unix() {
		t.Fatalf("lot de la minute : %d", le)
	}
	for _, mauvais := range []string{`{"version":"1.0; rm -rf /"}`, `{"version":"1.0","architecture":"sparc"}`, `{"version":"1.0","pirate":1}`} {
		if w := b.requete(http.MethodPost, protocole.CheminBattement, token, []byte(mauvais), ""); w.Code != http.StatusBadRequest {
			t.Errorf("%s : %d", mauvais, w.Code)
		}
	}
}

// signer : ce que fera mirador-release, avec une clé de test.
func signer(t *testing.T, priv ed25519.PrivateKey, version, arch string, binaire []byte) *protocole.Manifeste {
	t.Helper()
	h := sha256.Sum256(binaire)
	m := &protocole.Manifeste{Version: version, Architecture: arch, SHA256: hex.EncodeToString(h[:]), Taille: int64(len(binaire))}
	m.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(priv, m.MessageSigne()))
	return m
}

func TestMisesAJour(t *testing.T) {
	b := nouveauBanc(t)
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	ancienne := majagent.ClesPubliques
	majagent.ClesPubliques = base64.StdEncoding.EncodeToString(pub)
	defer func() { majagent.ClesPubliques = ancienne }()

	token, _ := TokenManuel(ctx, b.db, "pc", "admin", t0)
	corps, _ := json.Marshal(protocole.Battement{Version: "1.0.0", Architecture: "amd64"})
	b.requete(http.MethodPost, protocole.CheminBattement, token, corps, "")
	_ = b.f.EcrireBattements(ctx)

	// Rien d'assigné : pas de manifeste.
	lireMaj := func(version string) *protocole.Manifeste {
		t.Helper()
		w := b.requete(http.MethodGet, protocole.CheminMaj, token, nil, "", protocole.EnteteVersion, version)
		if w.Code != http.StatusOK {
			t.Fatalf("maj : %d", w.Code)
		}
		var rep protocole.ReponseMaj
		_ = json.Unmarshal(w.Body.Bytes(), &rep)
		return rep.Manifeste
	}
	if lireMaj("1.0.0") != nil {
		t.Fatal("manifeste sans version assignée")
	}
	binaire := []byte("binaire de test de mirador-agent 1.1.0")
	m := signer(t, priv, "1.1.0", "amd64", binaire)
	// Signature d'une autre clé, ou binaire modifié : publication refusée.
	_, autre, _ := ed25519.GenerateKey(rand.Reader)
	if err := Publier(ctx, b.db, b.f.opt.DossierVersions, signer(t, autre, "1.1.0", "amd64", binaire), binaire, "admin", t0); err == nil {
		t.Fatal("signature d'une clé inconnue acceptée")
	}
	if err := Publier(ctx, b.db, b.f.opt.DossierVersions, m, append([]byte("x"), binaire...), "admin", t0); err == nil {
		t.Fatal("binaire modifié accepté")
	}
	if err := DefinirCible(ctx, b.db, 0, "1.1.0", "admin", t0); err == nil {
		t.Fatal("version non publiée assignée")
	}
	if err := Publier(ctx, b.db, b.f.opt.DossierVersions, m, binaire, "admin", t0); err != nil {
		t.Fatal(err)
	}
	if err := DefinirCible(ctx, b.db, 0, "1.1.0", "admin", t0); err != nil {
		t.Fatal(err)
	}
	// Une version pour l'autre architecture se publie aussi (le serveur n'a
	// pas à être de la même architecture que les agents).
	if err := Publier(ctx, b.db, b.f.opt.DossierVersions, signer(t, priv, "1.1.0", "arm64", binaire), binaire, "admin", t0); err != nil {
		t.Fatalf("publication arm64 : %v", err)
	}
	got := lireMaj("1.0.0")
	if got == nil || got.Version != "1.1.0" || got.Signature != m.Signature {
		t.Fatalf("manifeste : %+v", got)
	}
	// Programme absent (archive restaurée, SPEC § 518) : rien n'est proposé.
	fichier := filepath.Join(b.f.opt.DossierVersions, VersionPubliee{Produit: protocole.ProduitAgent, Version: "1.1.0", Architecture: "amd64"}.Fichier())
	if err := os.Rename(fichier, fichier+".cote"); err != nil {
		t.Fatal(err)
	}
	if lireMaj("1.0.0") != nil {
		t.Error("manifeste proposé sans son programme")
	}
	if err := os.Rename(fichier+".cote", fichier); err != nil {
		t.Fatal(err)
	}
	// L'agent vérifie lui-même : la signature passe avec la clé intégrée.
	if err := majagent.VerifierManifeste(got, "1.0.0", majagent.ClesPubliques); err != nil {
		t.Fatal(err)
	}
	if lireMaj("1.1.0") != nil {
		t.Error("manifeste renvoyé à un agent déjà à jour")
	}
	// Binaire : seulement la version assignée, pour la bonne architecture.
	w := b.requete(http.MethodGet, protocole.CheminBinaire+"?version=1.1.0&arch=amd64", token, nil, "")
	if w.Code != http.StatusOK || !bytes.Equal(w.Body.Bytes(), binaire) {
		t.Fatalf("binaire : %d", w.Code)
	}
	for _, q := range []string{"?version=1.0.0&arch=amd64", "?version=1.1.0&arch=arm64", "?version=../../etc/passwd&arch=amd64"} {
		if w := b.requete(http.MethodGet, protocole.CheminBinaire+q, token, nil, ""); w.Code != http.StatusNotFound {
			t.Errorf("%s : %d", q, w.Code)
		}
	}
	// Assignation propre à une machine : prioritaire sur la globale.
	m2 := signer(t, priv, "1.2.0", "amd64", []byte("binaire 1.2.0"))
	if err := Publier(ctx, b.db, b.f.opt.DossierVersions, m2, []byte("binaire 1.2.0"), "admin", t0); err != nil {
		t.Fatal(err)
	}
	id, _ := IDMachine(ctx, b.db, "pc")
	if err := DefinirCible(ctx, b.db, id, "1.2.0", "admin", t0); err != nil {
		t.Fatal(err)
	}
	if got := lireMaj("1.0.0"); got == nil || got.Version != "1.2.0" {
		t.Fatalf("cible de la machine : %+v", got)
	}

	// « Mettre à jour maintenant » (SPEC § 44). Fenêtre horaire fermée à
	// l'heure du test : plus de manifeste…
	heure := t0.UTC().Add(2 * time.Hour).Format("15:04")
	if err := EcrireFenetre(ctx, b.db, Fenetre{Active: true, Debut: heure, Fin: t0.UTC().Add(3 * time.Hour).Format("15:04"), Fuseau: "UTC"}, "admin", t0); err != nil {
		t.Fatal(err)
	}
	if got := lireMaj("1.0.0"); got != nil {
		t.Fatalf("manifeste hors de la fenêtre horaire : %+v", got)
	}
	// … sauf après la demande : fenêtre ignorée, audit, agent réveillé.
	// (L'actualisation est en mémoire, partagée entre les tests : effacée à
	// la fin pour ne pas réveiller la machine d'un autre test.)
	t.Cleanup(func() {
		actualisations.mu.Lock()
		delete(actualisations.m, id)
		actualisations.mu.Unlock()
	})
	avant := actualisationDe(id)
	if err := ForcerMaj(ctx, b.db, id, "admin", t0); err != nil {
		t.Fatal(err)
	}
	if got := lireMaj("1.0.0"); got == nil || got.Version != "1.2.0" {
		t.Fatalf("mise à jour forcée : %+v", got)
	}
	if actualisationDe(id) == avant {
		t.Error("agent non réveillé (actualisation)")
	}
	var n int
	_ = b.db.QueryRow(`SELECT count(*) FROM audit WHERE action = 'maj_forcee' AND objet = 'pc' AND qui = 'admin'`).Scan(&n)
	if n != 1 {
		t.Errorf("audit de la mise à jour forcée : %d ligne(s)", n)
	}
	// « reessai » : seulement pour un agent qui annonce la capacité (un ancien
	// agent refuse tout champ inconnu dans la réponse).
	lireReessai := func(capacites string) int64 {
		w := b.requete(http.MethodGet, protocole.CheminMaj, token, nil, "", protocole.EnteteVersion, "1.0.0", protocole.EnteteCapacites, capacites)
		var rep protocole.ReponseMaj
		_ = json.Unmarshal(w.Body.Bytes(), &rep)
		if strings.Contains(w.Body.String(), "reessai") != (rep.Reessai != 0) {
			t.Fatal("réponse incohérente")
		}
		return rep.Reessai
	}
	if r := lireReessai("surveillance,elements"); r != 0 {
		t.Errorf("« reessai » envoyé à un agent qui ne le comprend pas : %d", r)
	}
	if r := lireReessai(protocole.Capacites); r != t0.Unix() {
		t.Errorf("« reessai » attendu %d, obtenu %d", t0.Unix(), r)
	}
	// Machine inconnue ou pas approuvée : refusé.
	if err := ForcerMaj(ctx, b.db, 99999, "admin", t0); err == nil {
		t.Error("mise à jour forcée d'une machine inconnue acceptée")
	}
}

// Jeton avec site, type et groupe : la machine créée les reçoit.
func TestJetonEtiquettes(t *testing.T) {
	b := nouveauBanc(t)
	if _, err := CreerJetonEtiquettes(ctx, b.db, time.Hour, Etiquettes{Site: "pas bon"}, "admin", t0); err == nil {
		t.Fatal("site invalide accepté")
	}
	jeton, err := CreerJetonEtiquettes(ctx, b.db, time.Hour, Etiquettes{Site: "maison", Env: "vm", Groupe: "lan"}, "admin", t0)
	if err != nil {
		t.Fatal(err)
	}
	b.enroler(t, jeton, idA, "pc-salon", "198.51.100.4")
	var site, env, groupe string
	if err := b.db.QueryRow(`SELECT site, env, groupe FROM machines WHERE nom = 'pc-salon'`).Scan(&site, &env, &groupe); err != nil ||
		site != "maison" || env != "vm" || groupe != "lan" {
		t.Fatalf("étiquettes : %q %q %q %v", site, env, groupe, err)
	}
}

// Nom choisi au jeton, renommage et anciens noms (SPEC § 18.23).
func TestNomJetonEtAnciensNoms(t *testing.T) {
	b := nouveauBanc(t)
	if _, err := CreerJetonEtiquettes(ctx, b.db, time.Hour, Etiquettes{Nom: "pas bon"}, "admin", t0); err == nil {
		t.Fatal("nom invalide accepté")
	}
	jeton, err := CreerJetonEtiquettes(ctx, b.db, time.Hour, Etiquettes{Nom: "dns02", Groupe: "dns"}, "admin", t0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := CreerJetonEtiquettes(ctx, b.db, time.Hour, Etiquettes{Nom: "dns02"}, "admin", t0); err == nil {
		t.Error("deux jetons valables pour le même nom")
	}
	// Le nom du jeton s'impose au nom d'hôte proposé.
	b.enroler(t, jeton, idA, "debian", "198.51.100.4")
	ms, _ := ListerMachines(ctx, b.db)
	if len(ms) != 1 || ms[0].Nom != "dns02" || !ms[0].NomDuJeton || ms[0].Groupe != "dns" {
		t.Fatalf("machine : %+v", ms)
	}
	// Renommée avant approbation : pas d'ancien nom (aucune donnée).
	if err := Renommer(ctx, b.db, "dns02", "srv-test", "admin", t0); err != nil {
		t.Fatal(err)
	}
	if a, _ := NomsAnciens(ctx, b.db); len(a) != 0 {
		t.Errorf("ancien nom gardé pour une machine en attente : %v", a)
	}
	if err := Approuver(ctx, b.db, "srv-test", false, "admin", t0); err != nil {
		t.Fatal(err)
	}
	// Renommée après approbation : l'ancien nom est gardé.
	if err := Renommer(ctx, b.db, "srv-test", "dns-b", "admin", t0); err != nil {
		t.Fatal(err)
	}
	a, _ := NomsAnciens(ctx, b.db)
	if a["srv-test"] != "dns-b" {
		t.Fatalf("anciens noms : %v", a)
	}
	// L'ancien nom est réservé : ni jeton, ni autre machine.
	if _, err := CreerJetonEtiquettes(ctx, b.db, time.Hour, Etiquettes{Nom: "srv-test"}, "admin", t0); err == nil {
		t.Error("jeton accepté sur l'ancien nom d'une machine")
	}
	// Retour à l'ancien nom : il n'est plus « ancien ».
	if err := Renommer(ctx, b.db, "dns-b", "srv-test", "admin", t0); err != nil {
		t.Fatal(err)
	}
	a, _ = NomsAnciens(ctx, b.db)
	if _, ok := a["srv-test"]; ok || a["dns-b"] != "srv-test" {
		t.Errorf("anciens noms après retour : %v", a)
	}
	id, _ := IDMachine(ctx, b.db, "srv-test")
	if l, _ := AnciensNoms(ctx, b.db, id); len(l) != 1 || l[0] != "dns-b" {
		t.Errorf("anciens noms de la machine : %v", l)
	}
}

// Site et type proposés par la machine : gardés si le jeton n'en a pas ;
// ceux du jeton ont la priorité ; jamais de groupe.
func TestSiteTypeProposes(t *testing.T) {
	b := nouveauBanc(t)
	envoyer := func(jeton, id, nom string) {
		t.Helper()
		corps, _ := json.Marshal(protocole.DemandeEnrolement{Jeton: jeton, NomPropose: nom, Version: "1.0.0",
			Architecture: "amd64", Identifiant: id, SitePropose: "bureau", EnvPropose: "vm"})
		if w := b.requete(http.MethodPost, protocole.CheminEnrolement, "", corps, "198.51.100.4"); w.Code != http.StatusOK {
			t.Fatalf("HTTP %d", w.Code)
		}
	}
	j1, _ := CreerJetonEtiquettes(ctx, b.db, time.Hour, Etiquettes{}, "admin", t0)
	envoyer(j1, idA, "pc1")
	j2, _ := CreerJetonEtiquettes(ctx, b.db, time.Hour, Etiquettes{Site: "maison"}, "admin", t0)
	envoyer(j2, idB, "pc2")
	for nom, att := range map[string][2]string{"pc1": {"bureau", "vm"}, "pc2": {"maison", "vm"}} {
		var site, env, groupe string
		_ = b.db.QueryRow(`SELECT site, env, groupe FROM machines WHERE nom = ?`, nom).Scan(&site, &env, &groupe)
		if site != att[0] || env != att[1] || groupe != "" {
			t.Errorf("%s : %q %q %q", nom, site, env, groupe)
		}
	}
}

// Clé publique réglée dans l'interface : servie au script d'installation et
// utilisée pour vérifier les versions publiées (SPEC § 18.25).
func TestClesPubliques(t *testing.T) {
	b := nouveauBanc(t)
	ancienne := majagent.ClesPubliques
	majagent.ClesPubliques = ""
	defer func() { majagent.ClesPubliques = ancienne }()

	// Aucune clé : 404, et publication refusée.
	if w := b.requete(http.MethodGet, protocole.CheminCles, "", nil, ""); w.Code != http.StatusNotFound {
		t.Fatalf("sans clé : %d", w.Code)
	}
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	binaire := []byte("binaire de test")
	m := signer(t, priv, "1.1.0", "amd64", binaire)
	if err := Publier(ctx, b.db, t.TempDir(), m, binaire, "admin", t0); err == nil || !strings.Contains(err.Error(), "aucune clé") {
		t.Fatalf("publication sans clé : %v", err)
	}
	// Clé invalide refusée ; clé valide enregistrée (avec audit).
	if err := DefinirClesPubliques(ctx, b.db, "pas une clé", "admin", t0); err == nil {
		t.Error("clé invalide acceptée")
	}
	cle := base64.StdEncoding.EncodeToString(pub)
	if err := DefinirClesPubliques(ctx, b.db, cle+"\n", "admin", t0); err != nil {
		t.Fatal(err)
	}
	var n int
	_ = b.db.QueryRow(`SELECT COUNT(*) FROM audit WHERE action = 'cles_publiques'`).Scan(&n)
	if n != 1 {
		t.Errorf("audit : %d ligne(s)", n)
	}
	// Servie en clair, une par ligne.
	w := b.requete(http.MethodGet, protocole.CheminCles, "", nil, "")
	if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != cle {
		t.Fatalf("clé servie : %d %q", w.Code, w.Body.String())
	}
	// Publication acceptée avec cette clé, refusée avec une autre.
	if err := Publier(ctx, b.db, t.TempDir(), m, binaire, "admin", t0); err != nil {
		t.Fatalf("publication : %v", err)
	}
	_, autre, _ := ed25519.GenerateKey(rand.Reader)
	if err := Publier(ctx, b.db, t.TempDir(), signer(t, autre, "1.2.0", "amd64", binaire), binaire, "admin", t0); err == nil {
		t.Error("version signée par une autre clé acceptée")
	}
}

// Import d'une version signée depuis les Releases GitHub (faux GitHub local).
func TestImporterGitHub(t *testing.T) {
	b := nouveauBanc(t)
	ancienne := majagent.ClesPubliques
	majagent.ClesPubliques = ""
	defer func() { majagent.ClesPubliques = ancienne }()
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	_, autre, _ := ed25519.GenerateKey(rand.Reader)
	binaire := []byte("agent amd64 signé")
	fichiers := map[string][]byte{}
	ajouter := func(depot, version, arch string, cle ed25519.PrivateKey) {
		m := signer(t, cle, version, arch, binaire)
		brut, _ := json.Marshal(m)
		base := "/" + depot + "/releases/download/v" + version + "/mirador-agent-" + version + "-linux-" + arch
		fichiers[base+".manifeste.json"] = brut
		fichiers[base] = binaire
	}
	ajouter("moi/mirador", "1.3.0", "amd64", priv)  // arm64 absent : sauté
	ajouter("moi/mirador", "1.4.0", "amd64", autre) // signée par une autre clé
	ajouter("moi/mirador", "1.5.0", "amd64", priv)  // deux architectures publiées
	ajouter("moi/mirador", "1.5.0", "arm64", priv)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c, ok := fichiers[r.URL.Path]; ok {
			_, _ = w.Write(c)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	src := SourceGitHub{Base: srv.URL, Client: srv.Client()}
	dossier := t.TempDir()

	if _, err := ImporterGitHub(ctx, b.db, dossier, src, "moi/mirador", "v1.3.0", "admin", t0); err == nil {
		t.Fatal("import sans clé publique réglée accepté")
	}
	if err := DefinirClesPubliques(ctx, b.db, base64.StdEncoding.EncodeToString(pub), "admin", t0); err != nil {
		t.Fatal(err)
	}
	archs, err := ImporterGitHub(ctx, b.db, dossier, src, "moi/mirador", "v1.3.0", "admin", t0)
	if err != nil || len(archs) != 1 || archs[0] != "amd64" {
		t.Fatalf("import : %v %v", archs, err)
	}
	vs, _ := ListerVersions(ctx, b.db)
	if len(vs) != 1 || vs[0].Version != "1.3.0" {
		t.Fatalf("versions : %+v", vs)
	}
	if _, err := ImporterGitHub(ctx, b.db, dossier, src, "moi/mirador", "v1.4.0", "admin", t0); err == nil {
		t.Error("version signée par une autre clé importée")
	}
	if _, err := ImporterGitHub(ctx, b.db, dossier, src, "moi/mirador", "v9.9.9", "admin", t0); err == nil || !strings.Contains(err.Error(), "aucune version") {
		t.Errorf("version absente : %v", err)
	}
	// Seulement les architectures du parc (SPEC § 22.6).
	srcParc := src
	srcParc.Architectures = map[string]bool{"amd64": true}
	if archs, err := ImporterGitHub(ctx, b.db, dossier, srcParc, "moi/mirador", "v1.5.0", "admin", t0); err != nil || len(archs) != 1 || archs[0] != "amd64" {
		t.Errorf("import limité au parc : %v %v", archs, err)
	}
	for _, mauvais := range []string{"1.3", "v1.3.0; rm", "../x"} {
		if _, err := ImporterGitHub(ctx, b.db, dossier, src, "moi/mirador", mauvais, "admin", t0); err == nil {
			t.Errorf("tag %q accepté", mauvais)
		}
	}
	// Réglage du dépôt : adresse complète acceptée, format vérifié.
	if err := DefinirDepot(ctx, b.db, "https://github.com/lui/fork/", "admin", t0); err != nil {
		t.Fatal(err)
	}
	if d, _ := LireDepot(ctx, b.db); d != "lui/fork" {
		t.Errorf("dépôt : %q", d)
	}
	if err := DefinirDepot(ctx, b.db, "pas un dépôt", "admin", t0); err == nil {
		t.Error("dépôt invalide accepté")
	}
}

// Configuration en temps réel (SPEC § 22) : la demande attend un
// changement, l'attente expire sinon, et « Actualiser » réveille l'agent.
func TestConfigEnDirect(t *testing.T) {
	b := nouveauBanc(t)
	token, _ := TokenManuel(ctx, b.db, "pc", "admin", t0)
	id, _ := IDMachine(ctx, b.db, "pc")
	w := b.requete(http.MethodGet, protocole.CheminConfig, token, nil, "")
	etag := w.Header().Get("ETag")
	if w.Code != http.StatusOK || w.Header().Get(protocole.EnteteAttente) != "1" {
		t.Fatalf("première demande : %d %q", w.Code, w.Header())
	}
	attendre := func(entetes ...string) (*httptest.ResponseRecorder, time.Duration) {
		debut := time.Now()
		e := append([]string{"If-None-Match", etag, protocole.EnteteAttendre, "2"}, entetes...)
		w := b.requete(http.MethodGet, protocole.CheminConfig, token, nil, "", e...)
		return w, time.Since(debut)
	}
	// Rien ne change : 304 au bout de l'attente (2 s).
	if w, d := attendre(); w.Code != http.StatusNotModified || d < 1900*time.Millisecond {
		t.Fatalf("sans changement : %d après %v", w.Code, d)
	}
	// Changement pendant l'attente : réponse aussitôt, avec la nouvelle config.
	go func() {
		time.Sleep(200 * time.Millisecond)
		_ = DefinirConfig(ctx, b.db, "machine:"+strconv.FormatInt(id, 10), []byte(`{"intervalle":"60s"}`), "admin", t0)
	}()
	w2, d := attendre()
	if w2.Code != http.StatusOK || d > 1500*time.Millisecond || !strings.Contains(w2.Body.String(), "60s") {
		t.Fatalf("changement : %d après %v %s", w2.Code, d, w2.Body)
	}
	etag = w2.Header().Get("ETag")
	// « Actualiser » : réponse aussitôt (304, config inchangée) avec le numéro.
	go func() { time.Sleep(200 * time.Millisecond); DemanderActualisation(id, time.Now()) }()
	w3, d := attendre(protocole.EnteteActualise, "0")
	n, _ := strconv.ParseInt(w3.Header().Get(protocole.EnteteActualiser), 10, 64)
	if w3.Code != http.StatusNotModified || d > 1500*time.Millisecond || n == 0 {
		t.Fatalf("actualiser : %d après %v, numéro %d", w3.Code, d, n)
	}
	// Demande déjà traitée : l'agent attend de nouveau.
	if w4, d := attendre(protocole.EnteteActualise, strconv.FormatInt(n, 10)); w4.Code != http.StatusNotModified || d < 1900*time.Millisecond {
		t.Fatalf("après traitement : %d après %v", w4.Code, d)
	}
}

// « Vérifier maintenant » (SPEC § 108) : demande donnée au collecteur qui
// envoie X-Mirador-Sonde, aussitôt pendant une attente ; rien pour un agent.
func TestConfigEssaiSonde(t *testing.T) {
	b := nouveauBanc(t)
	token, _ := TokenManuel(ctx, b.db, "col", "admin", t0)
	id, _ := IDMachine(ctx, b.db, "col")
	w := b.requete(http.MethodGet, protocole.CheminConfig, token, nil, "")
	etag := w.Header().Get("ETag")
	attendre := func(entetes ...string) (*httptest.ResponseRecorder, time.Duration) {
		debut := time.Now()
		// « Actualiser » d'un autre test (même numéro de machine, mémoire
		// partagée) : marqué comme déjà traité.
		e := append([]string{"If-None-Match", etag, protocole.EnteteAttendre, "2",
			protocole.EnteteActualise, strconv.FormatInt(time.Now().UnixNano(), 10)}, entetes...)
		w := b.requete(http.MethodGet, protocole.CheminConfig, token, nil, "", e...)
		return w, time.Since(debut)
	}
	go func() { time.Sleep(200 * time.Millisecond); DemanderEssai(id, "Box (fibre)", time.Now()) }()
	w1, d := attendre(protocole.EnteteSonde, "0")
	n, noms := protocole.LireSonder(w1.Header().Get(protocole.EnteteSonder))
	if w1.Code != http.StatusNotModified || d > 1500*time.Millisecond || n == 0 || len(noms) != 1 || noms[0] != "Box (fibre)" {
		t.Fatalf("essai : %d après %v, %q", w1.Code, d, w1.Header().Get(protocole.EnteteSonder))
	}
	// Déjà fait : plus rien, attente normale.
	if w2, d := attendre(protocole.EnteteSonde, strconv.FormatInt(n, 10)); w2.Header().Get(protocole.EnteteSonder) != "" || d < 1900*time.Millisecond {
		t.Fatalf("après l'essai : %q après %v", w2.Header().Get(protocole.EnteteSonder), d)
	}
	// Sans X-Mirador-Sonde (agent, ancien collecteur) : jamais d'en-tête.
	DemanderEssai(id, "Box (fibre)", time.Now())
	if w3, _ := attendre(); w3.Header().Get(protocole.EnteteSonder) != "" {
		t.Fatal("en-tête envoyé à un client qui ne le demande pas")
	}
	// Demande trop ancienne : oubliée.
	if _, noms := essaisDe(id, 0, time.Now().Add(6*time.Minute)); len(noms) != 0 {
		t.Fatalf("demande ancienne gardée : %v", noms)
	}
}

func TestEssaiSondeServeur(t *testing.T) {
	DemanderEssai(MachineServeur, "Site public", time.Now())
	select {
	case nom := <-EssaisServeur():
		if nom != "Site public" {
			t.Fatal(nom)
		}
	case <-time.After(time.Second):
		t.Fatal("demande du serveur non transmise")
	}
}

// Relecture du 21/11 : renommer un collecteur emporte ses sondes et les
// maintenances de la machine ; le supprimer est refusé tant qu'il a des sondes.
func TestRenommerEmporteReferences(t *testing.T) {
	b := nouveauBanc(t)
	if _, err := b.db.Exec(`INSERT INTO machines(nom, type, statut, cree_le) VALUES ('col1', 'collecteur', 'approuvee', 1)`); err != nil {
		t.Fatal(err)
	}
	if err := EnregistrerSondes(ctx, b.db, []essais.Sonde{{Nom: "box", Type: essais.TCP, Cible: "192.168.1.1:443", Depuis: "col1", Machine: "col1"}}, "admin", t0); err != nil {
		t.Fatal(err)
	}
	if _, err := b.db.Exec(`INSERT INTO maintenances(cible, auteur, cree_le) VALUES ('machine:col1', 'admin', 1)`); err != nil {
		t.Fatal(err)
	}
	if err := Supprimer(ctx, b.db, "col1", "admin", t0); err == nil {
		t.Error("collecteur supprimé malgré ses sondes")
	}
	if err := Renommer(ctx, b.db, "col1", "col2", "admin", t0); err != nil {
		t.Fatal(err)
	}
	s, _ := LireSondes(ctx, b.db)
	if len(s) != 1 || s[0].Depuis != "col2" || s[0].Machine != "col2" {
		t.Errorf("sondes après renommage : %+v", s)
	}
	var cible string
	_ = b.db.QueryRow(`SELECT cible FROM maintenances`).Scan(&cible)
	if cible != "machine:col2" {
		t.Errorf("maintenance : %q", cible)
	}
	// Les sondes restent modifiables.
	if err := EnregistrerSondes(ctx, b.db, nil, "admin", t0); err != nil {
		t.Errorf("sondes bloquées après renommage : %v", err)
	}
}

// Relecture du 21/11 : équipement créé seulement si le collecteur en est
// un ; configuration inchangée (ni audit) quand le changement est refusé.
func TestEquipementEtModifierConfigSi(t *testing.T) {
	b := nouveauBanc(t)
	if _, err := b.db.Exec(`INSERT INTO machines(nom, type, statut, cree_le) VALUES ('web1', 'agent', 'approuvee', 1)`); err != nil {
		t.Fatal(err)
	}
	id, _ := IDMachine(ctx, b.db, "web1")
	if err := CreerEquipement(ctx, b.db, "imprimante", id, "admin", t0); err == nil {
		t.Error("équipement rattaché à un agent accepté")
	}
	if _, err := IDMachine(ctx, b.db, "imprimante"); err == nil {
		t.Error("équipement créé malgré le refus")
	}
	var avant int
	_ = b.db.QueryRow(`SELECT COUNT(*) FROM audit`).Scan(&avant)
	err := ModifierConfigSi(ctx, b.db, "machine:"+strconv.FormatInt(id, 10), func(m map[string]any) error {
		m["intervalle"] = "10s"
		return errors.New("saisie refusée")
	}, "admin", t0)
	if err == nil {
		t.Fatal("erreur perdue")
	}
	var apres, nb int
	_ = b.db.QueryRow(`SELECT COUNT(*) FROM audit`).Scan(&apres)
	_ = b.db.QueryRow(`SELECT COUNT(*) FROM reglages WHERE cle LIKE 'config_agent:%'`).Scan(&nb)
	if apres != avant || nb != 0 {
		t.Errorf("écrit malgré le refus : audit %d → %d, configs %d", avant, apres, nb)
	}
}

// Relecture du 21/11 : machine supprimée, demande « Actualiser » de plus
// d'un jour et essais périmés retirés de la mémoire.
func TestOublierMachinesFlotte(t *testing.T) {
	b := nouveauBanc(t)
	if _, err := b.db.Exec(`INSERT INTO machines(id, nom, statut, cree_le) VALUES (500, 'garde', 'approuvee', 1)`); err != nil {
		t.Fatal(err)
	}
	m := time.Now()
	b.f.mu.Lock()
	b.f.connus[500], b.f.connus[999] = "x", "y"
	b.f.mu.Unlock()
	DemanderActualisation(500, m.Add(-48*time.Hour))
	DemanderActualisation(999, m)
	DemanderEssai(500, "vieille", m.Add(-time.Hour))
	DemanderEssai(999, "autre", m)
	b.f.oublierMachines(context.Background(), m)
	b.f.mu.Lock()
	_, garde := b.f.connus[500]
	n := len(b.f.connus)
	b.f.mu.Unlock()
	if !garde || n != 1 || actualisationDe(500) != 0 || actualisationDe(999) != 0 {
		t.Errorf("connus %d (500 gardée : %v), actualisations 500=%d 999=%d", n, garde, actualisationDe(500), actualisationDe(999))
	}
	demandesEssai.mu.Lock()
	defer demandesEssai.mu.Unlock()
	if len(demandesEssai.m) != 0 {
		t.Errorf("essais restants : %v", demandesEssai.m)
	}
}

// « Vérifier maintenant » d'une machine (SPEC § 127) : l'agent qui envoie
// X-Mirador-Verifie est réveillé aussitôt avec le numéro ; déjà fait, il
// attend de nouveau ; un agent qui ne l'envoie pas n'est jamais réveillé.
func TestConfigVerifier(t *testing.T) {
	b := nouveauBanc(t)
	token, _ := TokenManuel(ctx, b.db, "verif", "admin", t0)
	id, _ := IDMachine(ctx, b.db, "verif")
	w := b.requete(http.MethodGet, protocole.CheminConfig, token, nil, "")
	etag := w.Header().Get("ETag")
	attendre := func(entetes ...string) (*httptest.ResponseRecorder, time.Duration) {
		debut := time.Now()
		e := append([]string{"If-None-Match", etag, protocole.EnteteAttendre, "2",
			protocole.EnteteActualise, strconv.FormatInt(time.Now().UnixNano(), 10)}, entetes...)
		w := b.requete(http.MethodGet, protocole.CheminConfig, token, nil, "", e...)
		return w, time.Since(debut)
	}
	go func() { time.Sleep(200 * time.Millisecond); DemanderVerification(id, time.Now()) }()
	w1, d := attendre(protocole.EnteteVerifie, "0")
	n, _ := strconv.ParseInt(w1.Header().Get(protocole.EnteteVerifier), 10, 64)
	if w1.Code != http.StatusNotModified || d > 1500*time.Millisecond || n == 0 {
		t.Fatalf("vérifier : %d après %v, numéro %d", w1.Code, d, n)
	}
	if VerificationDe(id).UnixNano() != n {
		t.Errorf("heure de la demande : %v", VerificationDe(id))
	}
	if w2, d := attendre(protocole.EnteteVerifie, strconv.FormatInt(n, 10)); w2.Code != http.StatusNotModified || d < 1900*time.Millisecond {
		t.Fatalf("déjà vérifié : %d après %v", w2.Code, d)
	}
	DemanderVerification(id, time.Now())
	if w3, d := attendre(); w3.Header().Get(protocole.EnteteVerifier) != "" || d < 1900*time.Millisecond {
		t.Fatalf("ancien agent réveillé : %q après %v", w3.Header().Get(protocole.EnteteVerifier), d)
	}
}
