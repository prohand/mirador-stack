// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/agent/majagent"
	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/certsyslog"
)

// Collecteur (SPEC § 23.13) : type choisi au jeton, équipements rattachés,
// liste posée dans sa configuration, clé « collecteur » réservée au binaire
// qui annonce la capacité.
func TestCollecteur(t *testing.T) {
	b := nouveauBanc(t)
	jeton, err := CreerJetonEtiquettes(ctx, b.db, time.Hour, Etiquettes{Nom: "collecteur-lan", TypeMachine: "collecteur"}, "admin", t0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := CreerJetonEtiquettes(ctx, b.db, time.Hour, Etiquettes{TypeMachine: "routeur"}, "admin", t0); err == nil {
		t.Error("type inconnu accepté")
	}
	b.enroler(t, jeton, idA, "nom-propose", "198.51.100.4")
	idC, err := IDMachine(ctx, b.db, "collecteur-lan")
	if err != nil {
		t.Fatal(err)
	}
	if _, typ, _ := typeDe(ctx, b.db, idC); typ != "collecteur" {
		t.Fatalf("type : %q", typ)
	}
	if err := Approuver(ctx, b.db, "collecteur-lan", false, "admin", t0); err != nil {
		t.Fatal(err)
	}
	// Équipement relevé (sans token) et machine avec agent.
	if err := CreerEquipement(ctx, b.db, "nas", idC, "admin", t0); err != nil {
		t.Fatal(err)
	}
	if err := CreerEquipement(ctx, b.db, "nas", idC, "admin", t0); err == nil {
		t.Error("équipement en double créé")
	}
	tokPC, _ := TokenManuel(ctx, b.db, "pc", "admin", t0)
	idPC, _ := IDMachine(ctx, b.db, "pc")
	idNas, _ := IDMachine(ctx, b.db, "nas")
	if err := RattacherEquipement(ctx, b.db, idPC, idNas, "admin", t0); err == nil {
		t.Error("rattaché à une machine qui n'est pas un collecteur")
	}
	if err := RattacherEquipement(ctx, b.db, idC, idC, "admin", t0); err == nil {
		t.Error("collecteur rattaché à lui-même")
	}
	if err := RattacherEquipement(ctx, b.db, idC, idPC, "admin", t0); err != nil {
		t.Fatal(err)
	}
	eqs, _ := EquipementsDe(ctx, b.db, idC)
	if len(eqs) != 2 || eqs[0].Nom != "nas" || eqs[1].Nom != "pc" {
		t.Fatalf("équipements : %+v", eqs)
	}
	if _, nom, _ := CollecteurDe(ctx, b.db, idNas); nom != "collecteur-lan" {
		t.Errorf("CollecteurDe : %q", nom)
	}
	// Configuration du collecteur : liste posée par le serveur, même si une
	// liste a été saisie à la main.
	if err := DefinirConfig(ctx, b.db, "machine:"+itoa(idC), []byte(`{"collecteur":{"equipements":["intrus"]},"intervalle":"60s"}`), "admin", t0); err != nil {
		t.Fatal(err)
	}
	doc, _, err := ConfigMachine(ctx, b.db, idC)
	if err != nil || !strings.Contains(string(doc), `"collecteur":{"equipements":["nas","pc"]}`) {
		t.Fatalf("configuration : %s %v", doc, err)
	}
	if d, err := ConfigEffective(ctx, b.db, idC); err != nil || d.Collecteur == nil || len(d.Collecteur.Equipements) != 2 {
		t.Fatalf("configuration lue par le collecteur : %+v %v", d, err)
	}
	// Détaché : retiré de la liste.
	if err := DetacherEquipement(ctx, b.db, idPC, "admin", t0); err != nil {
		t.Fatal(err)
	}
	if err := DetacherEquipement(ctx, b.db, idPC, "admin", t0); err == nil {
		t.Error("détaché deux fois")
	}
	if doc, _, _ = ConfigMachine(ctx, b.db, idC); !strings.Contains(string(doc), `"equipements":["nas"]`) {
		t.Errorf("après détachement : %s", doc)
	}
	// Une machine ordinaire ne reçoit jamais la clé « collecteur » ; un
	// agent ne la recevrait pas non plus sans la capacité.
	if err := DefinirConfig(ctx, b.db, "defaut", []byte(`{"collecteur":{}}`), "admin", t0); err != nil {
		t.Fatal(err)
	}
	w := b.requete(http.MethodGet, protocole.CheminConfig, tokPC, nil, "", protocole.EnteteCapacites, protocole.Capacites)
	if strings.Contains(w.Body.String(), "collecteur") {
		t.Errorf("clé collecteur envoyée à un agent : %s", w.Body)
	}
}

// Binaires par produit : un collecteur reçoit le manifeste et le binaire de
// mirador-collector, un agent ceux de mirador-agent.
func TestMisesAJourCollecteur(t *testing.T) {
	b := nouveauBanc(t)
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	ancienne := majagent.ClesPubliques
	majagent.ClesPubliques = base64.StdEncoding.EncodeToString(pub)
	defer func() { majagent.ClesPubliques = ancienne }()
	signerProduit := func(produit string, binaire []byte) *protocole.Manifeste {
		h := sha256.Sum256(binaire)
		m := &protocole.Manifeste{Produit: produit, Version: "1.1.0", Architecture: "amd64", SHA256: hex.EncodeToString(h[:]), Taille: int64(len(binaire))}
		m.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(priv, m.MessageSigne()))
		return m
	}
	binA, binC := []byte("binaire de mirador-agent 1.1.0"), []byte("binaire de mirador-collector 1.1.0")
	if err := Publier(ctx, b.db, b.f.opt.DossierVersions, signerProduit("", binA), binA, "admin", t0); err != nil {
		t.Fatal(err)
	}
	if err := Publier(ctx, b.db, b.f.opt.DossierVersions, signerProduit(protocole.ProduitCollecteur, binC), binC, "admin", t0); err != nil {
		t.Fatal(err)
	}
	if err := Publier(ctx, b.db, b.f.opt.DossierVersions, signerProduit("mirador-autre", binC), binC, "admin", t0); err == nil {
		t.Error("produit inconnu publié")
	}
	if err := DefinirCible(ctx, b.db, 0, "1.1.0", "admin", t0); err != nil {
		t.Fatal(err)
	}
	tokA, _ := TokenManuel(ctx, b.db, "pc", "admin", t0)
	tokC, _ := TokenManuel(ctx, b.db, "collecteur-lan", "admin", t0)
	if _, err := b.db.Exec(`UPDATE machines SET type = 'collecteur' WHERE nom = 'collecteur-lan'`); err != nil {
		t.Fatal(err)
	}
	for _, tok := range []string{tokA, tokC} {
		corps, _ := json.Marshal(protocole.Battement{Version: "1.0.0", Architecture: "amd64"})
		b.requete(http.MethodPost, protocole.CheminBattement, tok, corps, "")
	}
	_ = b.f.EcrireBattements(ctx)
	b.f.opt.Ingestion.Auth().Oublier()
	lire := func(tok string) (*protocole.Manifeste, []byte) {
		t.Helper()
		w := b.requete(http.MethodGet, protocole.CheminMaj, tok, nil, "", protocole.EnteteVersion, "1.0.0")
		var rep protocole.ReponseMaj
		_ = json.Unmarshal(w.Body.Bytes(), &rep)
		wb := b.requete(http.MethodGet, protocole.CheminBinaire+"?version=1.1.0&arch=amd64", tok, nil, "")
		return rep.Manifeste, wb.Body.Bytes()
	}
	mA, bA := lire(tokA)
	mC, bC := lire(tokC)
	if mA == nil || mA.Produit != "" || !bytes.Equal(bA, binA) {
		t.Fatalf("agent : %+v %q", mA, bA)
	}
	if mC == nil || mC.Produit != protocole.ProduitCollecteur || !bytes.Equal(bC, binC) {
		t.Fatalf("collecteur : %+v %q", mC, bC)
	}
	// Chacun ne peut installer que le sien (vérification du binaire réel).
	majagent.ProduitCourant = protocole.ProduitCollecteur
	defer func() { majagent.ProduitCourant = protocole.ProduitAgent }()
	if majagent.VerifierManifeste(mC, "1.0.0", majagent.ClesPubliques) != nil || majagent.VerifierManifeste(mA, "1.0.0", majagent.ClesPubliques) == nil {
		t.Error("le collecteur accepte le manifeste de l'agent, ou refuse le sien")
	}
	vs, _ := ListerVersions(ctx, b.db)
	if len(vs) != 2 {
		t.Errorf("versions : %+v", vs)
	}
}

// Demande de certificat du syslog jointe au battement : rangée pour un
// collecteur, ignorée pour un agent, refusée si illisible.
func TestBattementCSR(t *testing.T) {
	b := nouveauBanc(t)
	cle, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	der, _ := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{Subject: pkix.Name{CommonName: "syslog.lan.exemple.org"},
		DNSNames: []string{"syslog.lan.exemple.org"}}, cle)
	csr := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der}))
	tokA, _ := TokenManuel(ctx, b.db, "pc", "admin", t0)
	tokC, _ := TokenManuel(ctx, b.db, "collecteur-lan", "admin", t0)
	_, _ = b.db.Exec(`UPDATE machines SET type = 'collecteur' WHERE nom = 'collecteur-lan'`)
	b.f.opt.Ingestion.Auth().Oublier()
	for _, tok := range []string{tokA, tokC} {
		corps, _ := json.Marshal(protocole.Battement{Version: "1.0.0", Architecture: "amd64", CSRSyslog: csr})
		if w := b.requete(http.MethodPost, protocole.CheminBattement, tok, corps, ""); w.Code != http.StatusNoContent {
			t.Fatalf("battement : %d", w.Code)
		}
	}
	idA, _ := IDMachine(ctx, b.db, "pc")
	idC, _ := IDMachine(ctx, b.db, "collecteur-lan")
	if e, _ := certsyslog.LireEtat(ctx, b.db, idC); !e.CSR {
		t.Error("demande du collecteur non rangée")
	}
	if e, _ := certsyslog.LireEtat(ctx, b.db, idA); e.CSR {
		t.Error("demande d'un agent rangée")
	}
}

// Mots de passe SNMP : chiffrés en base, envoyés en clair au seul collecteur
// (HTTPS), même ETag.
func TestSecretsSNMP(t *testing.T) {
	b := nouveauBanc(t)
	b.f.opt.Cle = []byte("0123456789abcdef0123456789abcdef")
	tokC, _ := TokenManuel(ctx, b.db, "collecteur-lan", "admin", t0)
	_, _ = b.db.Exec(`UPDATE machines SET type = 'collecteur' WHERE nom = 'collecteur-lan'`)
	b.f.opt.Ingestion.Auth().Oublier()
	idC, _ := IDMachine(ctx, b.db, "collecteur-lan")
	_ = CreerEquipement(ctx, b.db, "nas", idC, "admin", t0)
	mdp, _ := ChiffrerSecretSNMP(b.f.opt.Cle, "auth-tres-secret")
	cle, _ := ChiffrerSecretSNMP(b.f.opt.Cle, "priv-tres-secret")
	_ = CreerEquipement(ctx, b.db, "unifi", idC, "admin", t0)
	_ = CreerEquipement(ctx, b.db, "vieux-switch", idC, "admin", t0)
	cleAPI, _ := ChiffrerSecretSNMP(b.f.opt.Cle, "cle-api-unifi-tres-secrete")
	communaute, _ := ChiffrerSecretSNMP(b.f.opt.Cle, "communaute-tres-secrete")
	doc := `{"collecteur":{"snmp":[{"machine":"nas","adresse":"192.168.1.20","prereglage":"synology","utilisateur":"mirador",` +
		`"auth":"SHA","mot_de_passe":"` + mdp + `","chiffrement":"AES","cle_chiffrement":"` + cle + `"},` +
		`{"machine":"vieux-switch","adresse":"192.168.1.3","prereglage":"standard","version":"2c","communaute":"` + communaute + `"}],` +
		`"unifi":{"machine":"unifi","adresse":"https://192.168.1.5","cle_api":"` + cleAPI + `"}}}`
	if err := DefinirConfig(ctx, b.db, "machine:"+itoa(idC), []byte(doc), "admin", t0); err != nil {
		t.Fatal(err)
	}
	enBase, etag, _ := ConfigMachine(ctx, b.db, idC)
	if strings.Contains(string(enBase), "tres-secret") {
		t.Fatal("secret en clair en base")
	}
	w := b.requete(http.MethodGet, protocole.CheminConfig, tokC, nil, "", protocole.EnteteCapacites, protocole.CapaciteCollecteur+","+config.CapaciteSNMP2)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"mot_de_passe":"auth-tres-secret"`) || w.Header().Get("ETag") != etag ||
		!strings.Contains(w.Body.String(), `"cle_api":"cle-api-unifi-tres-secrete"`) ||
		!strings.Contains(w.Body.String(), `"communaute":"communaute-tres-secrete"`) {
		t.Fatalf("envoi au collecteur : %d %s", w.Code, w.Body)
	}
	// Mauvaise clé du serveur : rien n'est envoyé (le collecteur garde la sienne).
	b.f.opt.Cle = []byte("ffffffffffffffffffffffffffffffff")
	if w := b.requete(http.MethodGet, protocole.CheminConfig, tokC, nil, "", protocole.EnteteCapacites, protocole.CapaciteCollecteur); w.Code == http.StatusOK {
		t.Error("secret illisible : configuration envoyée quand même")
	}
}

// Noms réservés par l'interface (/machines/ajouter…) : refusés partout ;
// RelevesParCollecteur : équipement → collecteur en une requête.
func TestNomsReservesEtReleves(t *testing.T) {
	b := nouveauBanc(t)
	ctx := context.Background()
	t0 := time.Unix(1_700_000_000, 0)
	if _, err := TokenManuel(ctx, b.db, "Ajouter", "admin", t0); err == nil {
		t.Error("token manuel pour un nom réservé")
	}
	if _, err := CreerJetonEtiquettes(ctx, b.db, time.Hour, Etiquettes{Nom: "jeton"}, "admin", t0); err == nil {
		t.Error("jeton pour un nom réservé")
	}
	if _, err := TokenManuel(ctx, b.db, "collecteur-lan", "admin", t0); err != nil {
		t.Fatal(err)
	}
	if _, err := b.db.Exec(`UPDATE machines SET type = 'collecteur' WHERE nom = 'collecteur-lan'`); err != nil {
		t.Fatal(err)
	}
	idC, _ := IDMachine(ctx, b.db, "collecteur-lan")
	if err := CreerEquipement(ctx, b.db, "equipement", idC, "admin", t0); err == nil {
		t.Error("équipement au nom réservé")
	}
	if err := CreerEquipement(ctx, b.db, "synology", idC, "admin", t0); err != nil {
		t.Fatal(err)
	}
	r, err := RelevesParCollecteur(ctx, b.db)
	if err != nil || len(r) != 1 || r["synology"] != "collecteur-lan" {
		t.Fatalf("relevés : %v, %v", r, err)
	}
}

// Retour à un collecteur d'avant le NetFlow (0.6.37) : la clé netflow lui
// est retirée (sinon il refuserait toute sa configuration) ; le reste est
// envoyé. Un collecteur qui annonce « netflow » la reçoit. Sans clé
// netflow, l'ETag ne change pas.
func TestNetFlowAncienCollecteur(t *testing.T) {
	b := nouveauBanc(t)
	tokC, _ := TokenManuel(ctx, b.db, "collecteur-lan", "admin", t0)
	_, _ = b.db.Exec(`UPDATE machines SET type = 'collecteur' WHERE nom = 'collecteur-lan'`)
	b.f.opt.Ingestion.Auth().Oublier()
	idC, _ := IDMachine(ctx, b.db, "collecteur-lan")
	_ = CreerEquipement(ctx, b.db, "fw", idC, "admin", t0)
	porte := func(doc string) string {
		t.Helper()
		if err := DefinirConfig(ctx, b.db, "machine:"+itoa(idC), []byte(doc), "admin", t0); err != nil {
			t.Fatal(err)
		}
		_, etag, _ := ConfigMachine(ctx, b.db, idC)
		return etag
	}
	lire := func(capacites string) (string, string) {
		t.Helper()
		w := b.requete(http.MethodGet, protocole.CheminConfig, tokC, nil, "", protocole.EnteteCapacites, capacites)
		if w.Code != http.StatusOK {
			t.Fatalf("configuration : %d %s", w.Code, w.Body)
		}
		return w.Body.String(), w.Header().Get("ETag")
	}
	ancien := protocole.CapaciteCollecteur + "," + protocole.CapaciteSondes
	// Sans NetFlow réglé : même document et même ETag pour un ancien collecteur.
	etag := porte(`{"collecteur":{"syslog":{"ecoute":"192.168.1.30:6514","nom_certificat":"syslog.lan.exemple.org"}}}`)
	if corps, e := lire(ancien); e != etag || !strings.Contains(corps, `"syslog"`) {
		t.Errorf("sans netflow : ETag %q (attendu %q), %s", e, etag, corps)
	}
	// NetFlow réglé.
	etag = porte(`{"collecteur":{"syslog":{"ecoute":"192.168.1.30:6514","nom_certificat":"syslog.lan.exemple.org"},` +
		`"netflow":{"ecoute":"192.168.1.30:2055","exportateurs":[{"adresse":"192.168.1.1","machine":"fw"}]}}}`)
	corps, e := lire(ancien)
	if strings.Contains(corps, `"netflow"`) || !strings.Contains(corps, `"syslog"`) || e == etag || e == "" {
		t.Errorf("ancien collecteur : clé netflow envoyée ou reste perdu (ETag %q) : %s", e, corps)
	}
	corps, e = lire(ancien + "," + config.CapaciteNetFlow)
	if !strings.Contains(corps, `"netflow"`) || e != etag {
		t.Errorf("collecteur récent : netflow absent ou ETag changé : %s", corps)
	}
}

// adapterSNMP (SPEC § 214.6) : nouveau collecteur → topologie posée si le
// schéma est actif ; ancien → seulement les relevés v3 qu'il comprend.
func TestAdapterSNMP(t *testing.T) {
	doc := []byte(`{"collecteur":{"snmp":[` +
		`{"machine":"nas","adresse":"192.168.1.20","prereglage":"synology","utilisateur":"m","auth":"SHA","mot_de_passe":"x","chiffrement":"AES","cle_chiffrement":"y"},` +
		`{"machine":"sw","adresse":"192.168.1.3","prereglage":"standard","version":"2c","communaute":"c"},` +
		`{"machine":"sw2","adresse":"192.168.1.4","prereglage":"standard","utilisateur":"m","auth":"SHA384","mot_de_passe":"x","chiffrement":"AES","cle_chiffrement":"y"}]}}`)
	d, e, err := adapterSNMP(doc, `"a"`, true, true, false)
	if err != nil || string(d) != string(doc) || e != `"a"` {
		t.Errorf("nouveau, sans topologie : changé (%v)", err)
	}
	d, e, _ = adapterSNMP(doc, `"a"`, true, true, true)
	if strings.Count(string(d), `"topologie":true`) != 3 || e == `"a"` {
		t.Errorf("nouveau, topologie : %s %s", d, e)
	}
	d, _, _ = adapterSNMP(doc, `"a"`, false, false, true)
	if !strings.Contains(string(d), `"machine":"nas"`) || strings.Contains(string(d), `"sw"`) || strings.Contains(string(d), "sw2") || strings.Contains(string(d), "topologie") {
		t.Errorf("ancien collecteur : %s", d)
	}
	// Préréglage « onduleur » (SPEC § 437) : seulement pour qui le connaît.
	ups := []byte(`{"collecteur":{"snmp":[{"machine":"ups","adresse":"192.168.1.9","prereglage":"onduleur","version":"2c","communaute":"c"},` +
		`{"machine":"sw","adresse":"192.168.1.3","prereglage":"standard","version":"2c","communaute":"c"}]}}`)
	if d, e, _ := adapterSNMP(ups, `"c"`, true, false, false); strings.Contains(string(d), "onduleur") || !strings.Contains(string(d), `"sw"`) || e == `"c"` {
		t.Errorf("collecteur sans « onduleur » : %s", d)
	}
	if d, e, _ := adapterSNMP(ups, `"c"`, true, true, false); string(d) != string(ups) || e != `"c"` {
		t.Errorf("collecteur récent : %s", d)
	}
	sans := []byte(`{"collecteur":{"syslog":{}}}`)
	if d, e, _ := adapterSNMP(sans, `"b"`, false, false, true); string(d) != string(sans) || e != `"b"` {
		t.Error("sans SNMP : changé")
	}
}
