// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"mirador-stack/internal/protocole"
)

// Les réglages de surveillance ne partent que vers les agents qui les
// connaissent : un ancien agent refuserait tout le document (SPEC § 19).
func TestSurveillanceSelonCapacite(t *testing.T) {
	b := nouveauBanc(t)
	token, _ := TokenManuel(ctx, b.db, "pc", "admin", t0)
	id, _ := IDMachine(ctx, b.db, "pc")
	portee := "machine:" + itoa(id)
	if err := DefinirConfig(ctx, b.db, "defaut", []byte(`{"intervalle":"60s"}`), "admin", t0); err != nil {
		t.Fatal(err)
	}
	err := ModifierConfig(ctx, b.db, portee, func(m map[string]any) {
		m["zfs"] = true
		m["temperatures"] = false
		m["systemd_validation"] = true
		m["systemd_surveiller"] = []string{"ssh.service"}
		m["systemd_ignorer"] = []string{"fwupd-refresh.service"}
	}, "admin", t0)
	if err != nil {
		t.Fatal(err)
	}

	// Ancien agent (pas d'en-tête) : seules les clés qu'il connaît.
	ancien := b.requete(http.MethodGet, protocole.CheminConfig, token, nil, "")
	if ancien.Code != http.StatusOK || ancien.Body.String() != `{"intervalle":"60s","systemd_ignorer":["fwupd-refresh.service"]}` {
		t.Fatalf("ancien agent : %d %s", ancien.Code, ancien.Body)
	}
	// Agent récent : tout le document, et un ETag différent.
	recent := b.requete(http.MethodGet, protocole.CheminConfig, token, nil, "", protocole.EnteteCapacites, protocole.CapaciteSurveillance)
	for _, attendu := range []string{`"zfs":true`, `"temperatures":false`, `"systemd_surveiller":["ssh.service"]`} {
		if !strings.Contains(recent.Body.String(), attendu) {
			t.Errorf("agent récent : %s absent de %s", attendu, recent.Body)
		}
	}
	if ancien.Header().Get("ETag") == recent.Header().Get("ETag") {
		t.Error("les deux documents doivent avoir des ETag différents")
	}
	if w := b.requete(http.MethodGet, protocole.CheminConfig, token, nil, "", "If-None-Match", ancien.Header().Get("ETag")); w.Code != http.StatusNotModified {
		t.Errorf("ETag de l'ancien agent : %d", w.Code)
	}

	// Configuration effective, et retrait d'une clé (nil).
	c, err := ConfigEffective(ctx, b.db, id)
	if err != nil || c.ZFS == nil || !*c.ZFS || c.Temperatures == nil || *c.Temperatures || c.Ventilateurs != nil {
		t.Fatalf("configuration effective : %+v %v", c, err)
	}
	if err := ModifierConfig(ctx, b.db, portee, func(m map[string]any) { m["zfs"] = nil }, "admin", t0); err != nil {
		t.Fatal(err)
	}
	if c, _ := ConfigEffective(ctx, b.db, id); c.ZFS != nil || c.Temperatures == nil {
		t.Errorf("après retrait de zfs : %+v", c)
	}
	// Une valeur refusée par l'agent est refusée ici aussi, sans rien changer.
	if err := ModifierConfig(ctx, b.db, portee, func(m map[string]any) { m["systemd_surveiller"] = []string{"rm -rf /"} }, "admin", t0); err == nil {
		t.Error("nom de service invalide accepté")
	}
	// Chaque changement laisse une ligne d'audit.
	var n int
	_ = b.db.QueryRow(`SELECT count(*) FROM audit WHERE action = 'config_agent' AND objet = ?`, portee).Scan(&n)
	if n != 2 {
		t.Errorf("lignes d'audit : %d (2 attendues)", n)
	}
}

// Éléments choisis un par un (SPEC § 21) : seulement pour un agent qui
// annonce « elements » ; un agent 0.2.12 (« surveillance » seule) ne les
// reçoit pas.
func TestElementsSelonCapacite(t *testing.T) {
	b := nouveauBanc(t)
	token, _ := TokenManuel(ctx, b.db, "pc", "admin", t0)
	id, _ := IDMachine(ctx, b.db, "pc")
	err := ModifierConfig(ctx, b.db, "machine:"+itoa(id), func(m map[string]any) {
		m["zfs"] = true
		m["ignorer_disques"] = []string{"sdb"}
		m["certificats_ajout"] = []string{"/etc/nginx/ssl/*.crt"}
	}, "admin", t0)
	if err != nil {
		t.Fatal(err)
	}
	v0212 := b.requete(http.MethodGet, protocole.CheminConfig, token, nil, "", protocole.EnteteCapacites, protocole.CapaciteSurveillance)
	if v0212.Body.String() != `{"zfs":true}` {
		t.Fatalf("agent 0.2.12 : %s", v0212.Body)
	}
	recent := b.requete(http.MethodGet, protocole.CheminConfig, token, nil, "", protocole.EnteteCapacites, protocole.Capacites)
	for _, attendu := range []string{`"zfs":true`, `"ignorer_disques":["sdb"]`, `"certificats_ajout":["/etc/nginx/ssl/*.crt"]`} {
		if !strings.Contains(recent.Body.String(), attendu) {
			t.Errorf("agent récent : %s absent de %s", attendu, recent.Body)
		}
	}
	// Rythme des disques des VM (SPEC § 23.7) : seulement avec « proxmox ».
	err = ModifierConfig(ctx, b.db, "machine:"+itoa(id), func(m map[string]any) {
		m["proxmox_disques"] = "2m"
	}, "admin", t0)
	if err != nil {
		t.Fatal(err)
	}
	v0221 := b.requete(http.MethodGet, protocole.CheminConfig, token, nil, "", protocole.EnteteCapacites, "surveillance,elements")
	if strings.Contains(v0221.Body.String(), "proxmox_disques") {
		t.Errorf("agent 0.2.21 : proxmox_disques envoyé : %s", v0221.Body)
	}
	recent = b.requete(http.MethodGet, protocole.CheminConfig, token, nil, "", protocole.EnteteCapacites, protocole.Capacites)
	if !strings.Contains(recent.Body.String(), `"proxmox_disques":"2m0s"`) && !strings.Contains(recent.Body.String(), `"proxmox_disques":"2m"`) {
		t.Errorf("agent récent : proxmox_disques absent : %s", recent.Body)
	}
	// Fichiers à surveiller (SPEC § 511) : seulement avec « f ».
	if err := ModifierConfig(ctx, b.db, "machine:"+itoa(id), func(m map[string]any) { m["fichiers_surveilles"] = []string{"/etc/nginx"} }, "admin", t0); err != nil {
		t.Fatal(err)
	}
	if v := b.requete(http.MethodGet, protocole.CheminConfig, token, nil, "", protocole.EnteteCapacites, "surveillance,elements"); strings.Contains(v.Body.String(), "fichiers_surveilles") {
		t.Errorf("agent 0.48 : fichiers_surveilles envoyé : %s", v.Body)
	}
	if v := b.requete(http.MethodGet, protocole.CheminConfig, token, nil, "", protocole.EnteteCapacites, protocole.Capacites); !strings.Contains(v.Body.String(), `"fichiers_surveilles":["/etc/nginx"]`) {
		t.Errorf("agent récent : fichiers_surveilles absent : %s", v.Body)
	}
	if err := ModifierConfig(ctx, b.db, "machine:"+itoa(id), func(m map[string]any) { m["fichiers_surveilles"] = []string{"/root/.ssh"} }, "admin", t0); err == nil {
		t.Error("/root/.ssh accepté")
	}
	// Hors bornes (agent : 1 à 15 min) : refusé dès l'enregistrement.
	if err := ModifierConfig(ctx, b.db, "machine:"+itoa(id), func(m map[string]any) { m["proxmox_disques"] = "10s" }, "admin", t0); err == nil {
		t.Error("proxmox_disques = 10s accepté")
	}
	// Un chemin de certificat hors des dossiers autorisés est refusé dès l'enregistrement.
	err = ModifierConfig(ctx, b.db, "machine:"+itoa(id), func(m map[string]any) {
		m["certificats_ajout"] = []string{"/etc/shadow"}
	}, "admin", t0)
	if err == nil {
		t.Error("/etc/shadow accepté comme chemin de certificat")
	}
}

// La capacité annoncée au battement est gardée sur la fiche de la machine.
func TestCapaciteAuBattement(t *testing.T) {
	b := nouveauBanc(t)
	token, _ := TokenManuel(ctx, b.db, "pc", "admin", t0)
	corps, _ := json.Marshal(protocole.Battement{Version: "1.2.3", Architecture: "amd64", Demarrage: t0})
	lire := func() bool {
		ms, _ := ListerMachines(ctx, b.db)
		return len(ms) == 1 && ms[0].Surveillance()
	}
	b.requete(http.MethodPost, protocole.CheminBattement, token, corps, "")
	_ = b.f.EcrireBattements(ctx)
	if lire() {
		t.Error("sans en-tête, la machine ne doit pas annoncer la surveillance")
	}
	b.requete(http.MethodPost, protocole.CheminBattement, token, corps, "", protocole.EnteteCapacites, "surveillance")
	_ = b.f.EcrireBattements(ctx)
	if !lire() {
		t.Error("capacité « surveillance » non gardée")
	}
	// En-tête fantaisiste : ignoré.
	b.requete(http.MethodPost, protocole.CheminBattement, token, corps, "", protocole.EnteteCapacites, "<script>")
	_ = b.f.EcrireBattements(ctx)
	if lire() {
		t.Error("en-tête invalide accepté")
	}
}

// Token lié à la machine (SPEC § 19.8) : refusé s'il est présenté par une
// autre machine, ou sans empreinte ; rien ne change tant qu'il n'est pas lié.
func TestTokenLieALaMachine(t *testing.T) {
	b := nouveauBanc(t)
	token, _ := TokenManuel(ctx, b.db, "pc", "admin", t0)
	const moi, autre = "0123456789abcdef0123456789abcdef", "ffffffffffffffffffffffffffffffff"
	battre := func(empreinte string) int {
		corps, _ := json.Marshal(protocole.Battement{Version: "1.2.3", Architecture: "amd64", Demarrage: t0})
		if empreinte == "" {
			return b.requete(http.MethodPost, protocole.CheminBattement, token, corps, "").Code
		}
		return b.requete(http.MethodPost, protocole.CheminBattement, token, corps, "", protocole.EnteteEmpreinte, empreinte).Code
	}
	// Pas d'empreinte connue : impossible de lier.
	if err := LierEmpreinte(ctx, b.db, "pc", true, "admin", t0); err == nil {
		t.Fatal("lien accepté sans empreinte reçue")
	}
	// Pas lié : tout passe, et l'empreinte reçue est gardée.
	if battre("") != http.StatusNoContent || battre(moi) != http.StatusNoContent {
		t.Fatal("un token non lié doit passer avec ou sans empreinte")
	}
	if err := b.f.opt.Ingestion.Auth().EcrireVus(ctx); err != nil {
		t.Fatal(err)
	}
	if ms, _ := ListerMachines(ctx, b.db); ms[0].EmpreinteVue != moi || ms[0].EmpreinteLiee != "" {
		t.Fatalf("empreinte vue : %+v", ms[0])
	}
	if err := LierEmpreinte(ctx, b.db, "pc", true, "admin", t0); err != nil {
		t.Fatal(err)
	}
	b.f.opt.Ingestion.Auth().Oublier()
	if c := battre(moi); c != http.StatusNoContent {
		t.Errorf("la bonne machine est refusée : %d", c)
	}
	for nom, e := range map[string]string{"autre machine": autre, "sans empreinte": "", "empreinte mal formée": "<script>"} {
		if c := battre(e); c != http.StatusForbidden {
			t.Errorf("%s : %d (403 attendu)", nom, c)
		}
	}
	// Métriques et configuration : même refus.
	if w := b.requete(http.MethodGet, protocole.CheminConfig, token, nil, "", protocole.EnteteEmpreinte, autre); w.Code != http.StatusForbidden {
		t.Errorf("configuration servie à une autre machine : %d", w.Code)
	}
	// Délier : tout repasse.
	if err := LierEmpreinte(ctx, b.db, "pc", false, "admin", t0); err != nil {
		t.Fatal(err)
	}
	b.f.opt.Ingestion.Auth().Oublier()
	if c := battre(autre); c != http.StatusNoContent {
		t.Errorf("après avoir délié : %d", c)
	}
}

// IPAM (SPEC § 158) : « ipam » posé par le serveur quand l'IPAM est activé,
// seulement pour un agent qui annonce « ipam » ; une valeur glissée dans les
// réglages des agents ne compte pas.
func TestIpamSelonCapacite(t *testing.T) {
	b := nouveauBanc(t)
	token, _ := TokenManuel(ctx, b.db, "pc", "admin", t0)
	if _, err := b.db.Exec(`INSERT INTO reglages(cle, valeur, modifie_le) VALUES ('config_agent:defaut', '{"ipam":true}', 0)`); err != nil {
		t.Fatal(err)
	}
	recent := func() string {
		return b.requete(http.MethodGet, protocole.CheminConfig, token, nil, "", protocole.EnteteCapacites, protocole.Capacites).Body.String()
	}
	if c := recent(); strings.Contains(c, "ipam") {
		t.Fatalf("IPAM désactivé : %s", c)
	}
	if _, err := b.db.Exec(`INSERT INTO reglages(cle, valeur, modifie_le) VALUES ('ipam', '{"actif":true,"agents":true,"unifi":true,"libre_jours":30,"plein_pct":90,"historique_jours":90}', 0)`); err != nil {
		t.Fatal(err)
	}
	if c := recent(); !strings.Contains(c, `"ipam":true`) {
		t.Errorf("IPAM activé, agent récent : %s", c)
	}
	if c := b.requete(http.MethodGet, protocole.CheminConfig, token, nil, "", protocole.EnteteCapacites, protocole.CapaciteSurveillance).Body.String(); strings.Contains(c, "ipam") {
		t.Errorf("agent sans la capacité : %s", c)
	}
}

// Voisins ARP / NDP (SPEC § 163) : la clé n'est envoyée qu'aux binaires qui
// annoncent la capacité « ipam_voisins » (un plus ancien refuserait toute sa
// configuration).
func TestIpamVoisinsSelonCapacite(t *testing.T) {
	if !clesInconnues(protocole.CapaciteSurveillance + "," + protocole.CapaciteIpam)["ipam_voisins"] {
		t.Error("agent sans la capacité : clé à retirer")
	}
	if clesInconnues(protocole.Capacites)["ipam_voisins"] {
		t.Error("agent récent : clé à garder")
	}
	if clesInconnues(protocole.CapaciteCollecteur + "," + protocole.CapaciteIpamVoisins)["ipam_voisins"] {
		t.Error("collecteur récent : clé à garder")
	}
}

// Baux DHCP locaux (SPEC § 167) : « ipam_dhcp » posé quand l'IPAM est actif
// et la source DHCP cochée, seulement pour un agent qui annonce la capacité.
func TestIpamDhcpSelonCapacite(t *testing.T) {
	b := nouveauBanc(t)
	token, _ := TokenManuel(ctx, b.db, "dhcp1", "admin", t0)
	lire := func(capacites string) string {
		return b.requete(http.MethodGet, protocole.CheminConfig, token, nil, "", protocole.EnteteCapacites, capacites).Body.String()
	}
	if _, err := b.db.Exec(`INSERT INTO reglages(cle, valeur, modifie_le) VALUES ('ipam', '{"actif":true,"agents":true,"leazone":false,"libre_jours":30,"plein_pct":90,"historique_jours":90}', 0)`); err != nil {
		t.Fatal(err)
	}
	if c := lire(protocole.Capacites); strings.Contains(c, "ipam_dhcp") {
		t.Fatalf("source DHCP décochée : %s", c)
	}
	if _, err := b.db.Exec(`UPDATE reglages SET valeur = '{"actif":true,"agents":true,"leazone":true,"libre_jours":30,"plein_pct":90,"historique_jours":90}' WHERE cle = 'ipam'`); err != nil {
		t.Fatal(err)
	}
	if c := lire(protocole.Capacites); !strings.Contains(c, `"ipam_dhcp":true`) {
		t.Errorf("source DHCP cochée, agent récent : %s", c)
	}
	if c := lire(protocole.CapaciteSurveillance + "," + protocole.CapaciteIpam + "," + protocole.CapaciteIpamVoisins); strings.Contains(c, "ipam_dhcp") {
		t.Errorf("agent sans la capacité : %s", c)
	}
}

// Proxy sortant (SPEC § 174) : réglé dans l'interface, envoyé seulement aux
// binaires qui annoncent « proxy » (un plus ancien refuserait toute sa
// configuration) ; un mot de passe est refusé à l'enregistrement.
func TestProxySelonCapacite(t *testing.T) {
	b := nouveauBanc(t)
	token, _ := TokenManuel(ctx, b.db, "px", "admin", t0)
	if err := DefinirConfig(ctx, b.db, "defaut", []byte(`{"proxy":"http://proxy.lan:3128"}`), "admin", t0); err != nil {
		t.Fatal(err)
	}
	lire := func(capacites string) string {
		return b.requete(http.MethodGet, protocole.CheminConfig, token, nil, "", protocole.EnteteCapacites, capacites).Body.String()
	}
	if c := lire(protocole.Capacites); !strings.Contains(c, `"proxy":"http://proxy.lan:3128"`) {
		t.Errorf("agent récent : %s", c)
	}
	if c := lire(protocole.CapacitesWindows); !strings.Contains(c, `"proxy"`) {
		t.Errorf("agent Windows : %s", c)
	}
	if c := lire(protocole.CapaciteSurveillance + "," + protocole.CapaciteIpam); strings.Contains(c, "proxy") {
		t.Errorf("agent sans la capacité : %s", c)
	}
	if err := DefinirConfig(ctx, b.db, "defaut", []byte(`{"proxy":"http://u:p@proxy.lan:3128"}`), "admin", t0); err == nil {
		t.Error("proxy avec mot de passe accepté dans la configuration distante")
	}
	// Capacités jusqu'à 400 caractères (place pour la suite) ; celles des
	// binaires restent sous 100 pour les serveurs plus anciens.
	if len(protocole.Capacites) > 100 || len(protocole.CapacitesWindows) > 100 {
		t.Errorf("capacités trop longues pour un serveur d'avant la 0.7.2 : %d", len(protocole.Capacites))
	}
	long := protocole.Capacites + "," + strings.Repeat("x", 200)
	if c := lire(long); !strings.Contains(c, "proxy") {
		t.Errorf("en-tête de capacités long ignoré : %s", c)
	}
}
