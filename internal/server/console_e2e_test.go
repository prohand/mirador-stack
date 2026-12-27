// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"mirador-stack/internal/server/auth"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/config"
	"mirador-stack/internal/server/console"
	"mirador-stack/internal/server/fluxbloques"
	"mirador-stack/internal/server/secrets"
	"mirador-stack/internal/server/stockage"
)

// navigateur : client HTTP qui garde le cookie de session lui-même (le
// cookie est « Secure » ; le serveur de test parle en HTTP simple, derrière
// nginx en production).
type navigateur struct {
	t      *testing.T
	base   string
	cookie string
	c      *http.Client
}

func (n *navigateur) faire(methode, chemin string, v url.Values) (int, string, http.Header) {
	n.t.Helper()
	var corps io.Reader
	if v != nil {
		corps = strings.NewReader(v.Encode())
	}
	r, _ := http.NewRequest(methode, n.base+chemin, corps)
	if v != nil {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if n.cookie != "" {
		r.AddCookie(&http.Cookie{Name: auth.NomCookie, Value: n.cookie})
	}
	resp, err := n.c.Do(r)
	if err != nil {
		n.t.Fatal(err)
	}
	defer resp.Body.Close()
	for _, ck := range resp.Cookies() {
		if ck.Name == auth.NomCookie {
			n.cookie = ck.Value
		}
	}
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b), resp.Header
}

var reCSRFe2e = regexp.MustCompile(`name="csrf" value="([^"]+)"`)

// TestInterfaceDeBoutEnBout : vrai serveur, données de métriques réelles,
// connexion avec 2FA, puis chaque page principale et chaque tableau.
func TestInterfaceDeBoutEnBout(t *testing.T) {
	dir := t.TempDir()
	cleF := filepath.Join(dir, "cle")
	if err := os.WriteFile(cleF, []byte("AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=\n"), 0o400); err != nil {
		t.Fatal(err)
	}
	cfg := config.Defaut()
	cfg.EcouteAgents, cfg.EcouteInterface = portLibre(t), portLibre(t)
	cfg.Donnees, cfg.FichierCle = filepath.Join(dir, "donnees"), cleF
	s, err := Demarrer(context.Background(), cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Arreter()
	ctx := context.Background()
	now := time.Now()

	// Une machine approuvée et 1 h de métriques au format node_exporter.
	if _, err := s.db.Exec(`INSERT INTO machines(id, nom, statut, cree_le, vu_le, site, env) VALUES (1, 'vm-test', 'approuvee', 1, ?, 'maison', 'vm')`, now.Unix()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO machines(id, nom, statut, cree_le, ip_enrolement) VALUES (2, 'nouvelle', 'en_attente', 1, '192.0.2.4')`); err != nil {
		t.Fatal(err)
	}
	serie := func(nom string, v func(i int) float64, etq ...string) stockage.Serie {
		sr := stockage.Serie{Labels: []stockage.Label{{Nom: "__name__", Valeur: nom}, {Nom: "instance", Valeur: "vm-test"},
			{Nom: "job", Valeur: "integrations/unix"}, {Nom: "site", Valeur: "maison"}, {Nom: "env", Valeur: "vm"}}}
		for i := 0; i+1 < len(etq); i += 2 {
			sr.Remplacer(etq[i], etq[i+1])
		}
		for i := 0; i < 120; i++ {
			sr.Points = append(sr.Points, stockage.Point{T: now.Add(time.Duration(i-119) * 30 * time.Second).UnixMilli(), V: v(i)})
		}
		return sr
	}
	donnees := []stockage.Serie{
		serie("node_uname_info", func(int) float64 { return 1 }),
		serie("node_cpu_seconds_total", func(i int) float64 { return float64(i) * 25 }, "cpu", "0", "mode", "idle"),
		serie("node_memory_MemAvailable_bytes", func(int) float64 { return 1 << 30 }),
		serie("node_memory_MemTotal_bytes", func(int) float64 { return 4 << 30 }),
		serie("node_load5", func(int) float64 { return 0.3 }),
		serie("node_filesystem_avail_bytes", func(int) float64 { return 10 << 30 }, "mountpoint", "/", "fstype", "ext4"),
		serie("node_filesystem_size_bytes", func(int) float64 { return 40 << 30 }, "mountpoint", "/", "fstype", "ext4"),
		serie("node_network_receive_bytes_total", func(i int) float64 { return float64(i) * 1e6 }, "device", "eth0"),
	}
	if err := s.met.Ecrire(ctx, donnees); err != nil {
		t.Fatal(err)
	}

	// Compte admin avec une 2FA connue.
	if err := auth.CreerUtilisateur(ctx, s.db, "admin", auth.RoleAdmin, "une longue phrase de passe", "test", "", now); err != nil {
		t.Fatal(err)
	}
	secret, _ := auth.NouveauSecretTOTP()
	ch, _ := secrets.Chiffrer(s.cle, "console.totp", secret)
	if err := auth.DefinirTOTP(ctx, s.db, "admin", ch, 0, "test", "", now); err != nil {
		t.Fatal(err)
	}
	n := &navigateur{t: t, base: "http://" + cfg.EcouteInterface, c: &http.Client{Timeout: 20 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	if code, _, _ := n.faire(http.MethodPost, "/login", url.Values{"nom": {"admin"}, "mot_de_passe": {"une longue phrase de passe"}}); code != http.StatusSeeOther {
		t.Fatalf("connexion : %d", code)
	}
	_, corps, _ := n.faire(http.MethodGet, "/login/code", nil)
	code2fa, _ := auth.CodeTOTP(secret, time.Now())
	if code, _, h := n.faire(http.MethodPost, "/login/code", url.Values{"csrf": {reCSRFe2e.FindStringSubmatch(corps)[1]}, "code": {code2fa}}); code != http.StatusSeeOther || h.Get("Location") != "/setup" {
		// Base neuve : l'assistant de premier démarrage d'abord (SPEC § 167).
		t.Fatalf("code 2FA : %d %s", code, h.Get("Location"))
	}

	pages := map[string][]string{
		"/":                    {"Vue d'ensemble", "vm-test", "en attente d'approbation"},
		"/setup":               {"Premiers pas", "Ce que vous utilisez"},
		"/machines":            {"vm-test", "nouvelle", "192.0.2.4"},
		"/machines/vm-test":    {"vm-test", "data-courbe=", "Occupation des systèmes de fichiers"},
		"/updates":             {"Versions sur le serveur"},
		"/dashboards":          {"Serveurs Linux", "Proxmox"},
		"/fragments/home":      {"machines"},
		"/account":             {"Mon compte"},
		"/security":            {"Sessions ouvertes"},
		"/users":               {"admin"},
		"/machines/inexistant": {"introuvable"},
	}
	for _, t2 := range []string{"serveurs-linux", "proxmox", "opnsense", "synology", "unifi", "certificats-tls"} {
		pages["/dashboards/"+t2] = []string{"<h1>"}
	}
	for chemin, attendus := range pages {
		code, corps, _ := n.faire(http.MethodGet, chemin, nil)
		if code != http.StatusOK && !(chemin == "/machines/inexistant" && code == http.StatusNotFound) {
			t.Errorf("%s : %d\n%s", chemin, code, corps)
			continue
		}
		for _, a := range attendus {
			if !strings.Contains(corps, a) {
				t.Errorf("%s : %q absent", chemin, a)
			}
		}
		if strings.Contains(corps, "erreur d'affichage") || strings.Contains(corps, "ZgotmplZ") {
			t.Errorf("%s : erreur de gabarit", chemin)
		}
	}
	// La vue d'ensemble calcule l'état du parc (CPU, mémoire 75 %…). Le
	// bloc « Machines » est masqué par défaut et n'est alors pas construit
	// (SPEC § 141) : on l'affiche d'abord, comme le bouton « Modifier la vue ».
	_, corps, _ = n.faire(http.MethodGet, "/", nil)
	r, _ := http.NewRequest(http.MethodPost, n.base+"/account/home", strings.NewReader(`{"mode":"ordi","ordre":["bandeau"],"caches":[]}`))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-CSRF", reCSRFe2e.FindStringSubmatch(corps)[1])
	r.Header.Set("X-Requested-With", "mirador")
	r.AddCookie(&http.Cookie{Name: auth.NomCookie, Value: n.cookie})
	if resp, err := n.c.Do(r); err != nil || resp.StatusCode >= 400 {
		t.Fatalf("disposition de la vue d'ensemble : %v %v", err, resp)
	} else {
		_ = resp.Body.Close()
	}
	_, corps, _ = n.faire(http.MethodGet, "/", nil)
	if !strings.Contains(corps, "75 %") && !strings.Contains(corps, "75\u202f%") && !strings.Contains(corps, "75\u00a0%") {
		t.Error("mémoire (75 %) absente de l'état du parc")
	}
	// Données d'une courbe : JSON avec la série de la machine.
	_, corps, _ = n.faire(http.MethodGet, "/machines/vm-test", nil)
	m := regexp.MustCompile(`data-courbe="([^"]+)"`).FindStringSubmatch(corps)
	if m == nil {
		t.Fatal("aucune courbe")
	}
	code, js, h := n.faire(http.MethodGet, strings.ReplaceAll(m[1], "&amp;", "&"), nil)
	if code != 200 || !strings.HasPrefix(h.Get("Content-Type"), "application/json") || !strings.Contains(js, `"series":[{"nom":"vm-test`) {
		t.Errorf("courbe : %d %s", code, js[:min(len(js), 300)])
	}
	// Approuver la machine en attente depuis l'interface.
	_, corps, _ = n.faire(http.MethodGet, "/machines", nil)
	csrf := reCSRFe2e.FindStringSubmatch(corps)[1]
	if code, _, _ := n.faire(http.MethodPost, "/machines/nouvelle", url.Values{"csrf": {csrf}, "action": {"approuver"}, "avec_ip": {"1"}}); code != http.StatusSeeOther {
		t.Fatalf("approbation : %d", code)
	}
	var statut, ips string
	_ = s.db.QueryRow(`SELECT statut, ips_autorisees FROM machines WHERE nom = 'nouvelle'`).Scan(&statut, &ips)
	if statut != "approuvee" || ips != "192.0.2.4" {
		t.Errorf("après approbation : %s %q", statut, ips)
	}

	// --- Alertes et règles ---
	// Règle fabriquée depuis le modèle « CPU élevé » (seuil 1 % : la machine
	// de test est à ~17 %), testée sur 24 h, puis enregistrée.
	_, corps, _ = n.faire(http.MethodGet, "/rules/new", nil)
	csrf = reCSRFe2e.FindStringSubmatch(corps)[1]
	code, corps, _ = n.faire(http.MethodPost, "/rules/new", url.Values{"csrf": {csrf}, "modele": {"cpu"}, "nom": {"CpuTest"},
		"cible": {"machine:vm-test"}, "seuil": {"1"}, "pour": {"5m"}, "gravite": {"warning"}})
	if code != 200 || !strings.Contains(corps, "Cette règle aurait sonné") || !strings.Contains(corps, `instance=vm-test`) {
		t.Fatalf("modèle CPU : %d\n%s", code, corps)
	}
	expr := regexp.MustCompile(`(?s)<textarea name="expr"[^>]*>(.*?)</textarea>`).FindStringSubmatch(corps)[1]
	expr = strings.NewReplacer("&#34;", `"`, "&amp;", "&", "&gt;", ">", "&lt;", "<", "&#39;", "'").Replace(expr)
	code, _, _ = n.faire(http.MethodPost, "/rules/save", url.Values{"csrf": {csrf}, "nouvelle": {"1"}, "nom": {"CpuTest"},
		"groupe": {"perso"}, "expr": {expr}, "intervalle": {"1m"}, "pour": {"5m"}, "gravite": {"warning"}, "active": {"1"},
		"resume": {"CPU {{ $value }}"}, "bouton": {"enregistrer"}})
	if code != http.StatusSeeOther {
		t.Fatalf("enregistrement de la règle : %d", code)
	}
	for chemin, attendu := range map[string]string{"/rules": "CpuTest", "/rules/edit/CpuTest": "node_cpu_seconds_total",
		"/audit?categorie=regles&periode=tout": "CpuTest", "/rules/export.yaml": "nom: CpuTest"} {
		if code, corps, _ := n.faire(http.MethodGet, chemin, nil); code != 200 || !strings.Contains(corps, attendu) {
			t.Errorf("%s : %d, %q absent", chemin, code, attendu)
		}
	}
	// Une alerte en cours : détail, accusé de réception, silence en un clic.
	if _, err := s.db.Exec(`INSERT INTO alertes(id, regle, etiquettes, gravite, etat, debut, active_le, resume)
		VALUES (42, 'CpuTest', '{"alertname":"CpuTest","instance":"vm-test","severity":"warning"}', 'warning', 'active', ?, ?, 'CPU <b>haut</b>')`,
		now.UnixMilli(), now.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	code, corps, _ = n.faire(http.MethodGet, "/alerts/42", nil)
	if code != 200 || !strings.Contains(corps, `{alertname=&#34;CpuTest&#34;,instance=&#34;vm-test&#34;}`) || strings.Contains(corps, "<b>haut</b>") {
		t.Errorf("détail de l'alerte (échappement, sélecteur) : %d", code)
	}
	csrf = reCSRFe2e.FindStringSubmatch(corps)[1]
	n.faire(http.MethodPost, "/alerts/42", url.Values{"csrf": {csrf}, "action": {"acquitter"}, "commentaire": {"je regarde"}})
	n.faire(http.MethodPost, "/alerts/42", url.Values{"csrf": {csrf}, "action": {"silence"}, "duree": {"4h"}})
	var par string
	_ = s.db.QueryRow(`SELECT acquittee_par FROM alertes WHERE id = 42`).Scan(&par)
	var nbSil int
	_ = s.db.QueryRow(`SELECT count(*) FROM silences WHERE selecteur LIKE '%CpuTest%vm-test%'`).Scan(&nbSil)
	if par != "web:admin" || nbSil != 1 {
		t.Errorf("acquittement %q, silences %d", par, nbSil)
	}
	for chemin, attendu := range map[string]string{"/alerts": "CpuTest", "/mute": "CpuTest", "/deliveries": "Historique des envois"} {
		if code, corps, _ := n.faire(http.MethodGet, chemin, nil); code != 200 || !strings.Contains(corps, attendu) {
			t.Errorf("%s : %d, %q absent", chemin, code, attendu)
		}
	}

	// --- Logs ---
	ligne := func(msg string, champs map[string]string) stockage.Ligne {
		champs["host"] = "vm-test"
		return stockage.Ligne{T: time.Now().UnixMilli(), Msg: msg, Champs: champs}
	}
	if err := s.jx.Ecrire(ctx, []stockage.Ligne{
		ligne("connexion refusée <script>alert(1)</script>", map[string]string{"job": "journal", "unit": "ssh.service", "level": "err"}),
		ligne("même ligne", map[string]string{"job": "journal", "unit": "cron.service"}),
		ligne("même ligne", map[string]string{"job": "journal", "unit": "cron.service"}),
	}); err != nil {
		t.Fatal(err)
	}
	// Ligne iptables passée par le branchement de l'ingestion (SPEC § 135) :
	// comptée et gardée dans les logs.
	lignePF := func() []stockage.Ligne {
		return []stockage.Ligne{ligne("[12345.6] INPUT-DROP: IN=eth0 OUT= MAC=00 SRC=45.143.203.10 DST=192.0.2.1 PROTO=TCP SPT=4444 DPT=22",
			map[string]string{"job": "journal", "ident": "kernel"})}
	}
	// Défaut (SPEC § 136) : comptée, pas gardée dans les logs.
	if garde := s.flux.Lignes(false, lignePF()); len(garde) != 0 {
		t.Fatal("ligne iptables gardée dans les logs par défaut")
	}
	// « Garder les lignes » coché pour vm-test : comptée et gardée.
	s.flux.DefinirReglages(map[string]fluxbloques.Reglage{"vm-test": {Lecture: fluxbloques.LectureAuto, Entrants: true, GarderLignes: true}})
	garde := s.flux.Lignes(false, lignePF())
	if len(garde) != 1 {
		t.Fatal("ligne iptables retirée des logs malgré « garder les lignes »")
	}
	if err := s.jx.Ecrire(ctx, garde); err != nil {
		t.Fatal(err)
	}
	code, corps, _ = n.faire(http.MethodGet, "/logs?host=vm-test&periode=1h", nil)
	if code != 200 || strings.Contains(corps, "<script>alert") || // « alert » est coloré (mot d'erreur, SPEC § 234) : balises autour, texte échappé.
		!strings.Contains(corps, `&lt;script&gt;<span class="logs-err">alert</span>(<span class="logs-num">1</span>)&lt;/script&gt;`) {
		t.Errorf("logs : %d ; le contenu doit être échappé", code)
	}
	if !strings.Contains(corps, "× 2") {
		t.Error("lignes répétées non repliées")
	}
	// Listes déroulantes (14/11) : valeurs vues dans les lignes reçues.
	if !strings.Contains(corps, `<select name="unit">`) || !strings.Contains(corps, `<option>cron.service</option>`) ||
		!strings.Contains(corps, `<option selected>vm-test</option>`) {
		t.Error("listes des filtres de logs absentes")
	}
	if _, corps, _ = n.faire(http.MethodGet, "/logs?mots=refus%C3%A9e&periode=1h", nil); !strings.Contains(corps, "connexion refus") {
		t.Error("recherche par mot")
	}
	if _, corps, _ = n.faire(http.MethodGet, "/blocked-flows?periode=1h", nil); !strings.Contains(corps, "45.143.203.10") || !strings.Contains(corps, "tcp/22") ||
		!strings.Contains(corps, "vm-test") {
		t.Errorf("flux bloqués : %s", corps[strings.Index(corps, "<main>"):])
	}
	// Carte « Flux bloqués » dans la liste des tableaux (retour du 26/11 :
	// plus aucun lien depuis la nouvelle liste).
	if _, corps, _ = n.faire(http.MethodGet, "/dashboards", nil); !strings.Contains(corps, `href="/blocked-flows"`) || !strings.Contains(corps, "Bloqués sur 24 h") {
		t.Error("carte « Flux bloqués » absente de la liste des tableaux")
	}
	if code, _, _ = n.faire(http.MethodGet, "/logs?host=%22%3E%3Cscript%3E", nil); code != 200 {
		t.Errorf("filtre invalide : %d", code)
	}
	// Nouvelle page Logs (SPEC § 33) : niveau « err et plus grave »,
	// exclusion, pastilles, histogramme, détail, messages regroupés,
	// contexte, direct, export, recherches enregistrées.
	code, corps, _ = n.faire(http.MethodGet, "/logs?level=err%2B&periode=1h", nil)
	if code != 200 || !strings.Contains(corps, "connexion refus") || strings.Contains(corps, "même ligne") ||
		!strings.Contains(corps, `<b>niveau</b> err et plus grave`) || !strings.Contains(corps, `class="logs-histo"`) ||
		!strings.Contains(corps, `<span class="logs-stat err"><b>1</b> erreur</span>`) || !strings.Contains(corps, `class="logs-ligne-log err"`) {
		t.Errorf("niveau err+ : %d", code)
	}
	if _, corps, _ = n.faire(http.MethodGet, "/logs?host=vm-test&sans=unit%3Acron.service&periode=1h", nil); strings.Contains(corps, "même ligne") ||
		!strings.Contains(corps, `<b>sans unité</b> cron.service`) {
		t.Error("exclusion")
	}
	_, corps, _ = n.faire(http.MethodGet, "/logs?host=vm-test&q=refus%C3%A9e&periode=1h", nil)
	if !strings.Contains(corps, "connexion <mark>refusée</mark>") || !strings.Contains(corps, "＋ filtrer") || !strings.Contains(corps, "Voir autour") ||
		!strings.Contains(corps, `data-copier-json="{&#34;champs&#34;:`) || strings.Contains(corps, "<script>alert") {
		t.Error("surlignage, détail ou échappement")
	}
	_, corps, _ = n.faire(http.MethodGet, "/logs?host=vm-test&periode=1h&vue=groupes", nil)
	if !strings.Contains(corps, `Messages regroupés <small>`) || !strings.Contains(corps, "INPUT-DROP: IN=eth0 OUT= MAC=") ||
		!strings.Contains(corps, `<span class="var">IP</span>`) || !strings.Contains(corps, "Ces lignes") {
		t.Error("messages regroupés")
	}
	cle := regexp.MustCompile(`motif=([0-9a-f]{12})`).FindStringSubmatch(corps)
	if cle == nil {
		t.Fatal("lien d'un message type absent")
	}
	if _, corps, _ = n.faire(http.MethodGet, "/logs?host=vm-test&periode=1h&motif="+cle[1], nil); !strings.Contains(corps, "<b>message type</b>") {
		t.Error("filtre par message type")
	}
	if _, corps, _ = n.faire(http.MethodGet, "/logs?host=vm-test&periode=1h", nil); !strings.Contains(corps, "Voir autour") {
		t.Error("lien « Voir autour » absent")
	}
	refus := regexp.MustCompile(`/logs\?autour=(\d+)&amp;host=vm-test`).FindStringSubmatch(corps)
	if refus == nil {
		t.Fatal("lien de contexte absent")
	}
	if code, corps, _ = n.faire(http.MethodGet, "/logs?autour="+refus[1]+"&host=vm-test", nil); code != 200 || !strings.Contains(corps, "Autour de ") ||
		!strings.Contains(corps, "logs-ligne-log") || !strings.Contains(corps, " cible") {
		t.Errorf("contexte : %d", code)
	}
	code, corps, _ = n.faire(http.MethodGet, "/logs/live?host=vm-test&periode=1h&depuis=0", nil)
	if code != 200 || !strings.Contains(corps, `"msg":"connexion refusée \u003cscript\u003ealert(1)\u003c/script\u003e"`) {
		t.Errorf("direct : %d %.300s", code, corps)
	}
	code, corps, ent := n.faire(http.MethodGet, "/logs/export?format=csv&host=vm-test&periode=1h", nil)
	if code != 200 || !strings.HasPrefix(corps, "\ufeffHeure;Machine;") || !strings.Contains(corps, "connexion refusée") || !strings.Contains(ent.Get("Content-Disposition"), ".csv") {
		t.Errorf("export CSV : %d", code)
	}
	if _, corps, _ = n.faire(http.MethodGet, "/logs/export?format=txt&host=vm-test&periode=1h", nil); !strings.Contains(corps, " vm-test journal/err connexion refusée") {
		t.Error("export texte")
	}
	_, corps, _ = n.faire(http.MethodGet, "/logs?host=vm-test&periode=1h", nil)
	csrf = reCSRFe2e.FindStringSubmatch(corps)[1]
	n.faire(http.MethodPost, "/logs/searches", url.Values{"csrf": {csrf}, "action": {"ajouter"}, "nom": {"SSH refusé"},
		"requete": {"host=vm-test&level=err%2B&periode=24h&inconnu=x"}})
	var req string
	_ = s.db.QueryRow(`SELECT requete FROM recherches_logs WHERE nom = 'SSH refusé'`).Scan(&req)
	if req != "host=vm-test&level=err%2B&periode=24h" {
		t.Errorf("recherche enregistrée : %q", req)
	}
	_, corps, _ = n.faire(http.MethodGet, "/logs", nil)
	if !strings.Contains(corps, `<a class="perso" href="/logs?host=vm-test&amp;level=err%2B&amp;periode=24h">SSH refusé</a>`) {
		t.Error("recherche enregistrée absente des raccourcis")
	}
	var id int64
	_ = s.db.QueryRow(`SELECT id FROM recherches_logs WHERE nom = 'SSH refusé'`).Scan(&id)
	n.faire(http.MethodPost, "/logs/searches", url.Values{"csrf": {csrf}, "action": {"supprimer"}, "id": {fmt.Sprint(id)}})
	var nb int
	_ = s.db.QueryRow(`SELECT count(*) FROM recherches_logs`).Scan(&nb)
	if nb != 0 {
		t.Error("recherche non supprimée")
	}

	// --- Réglages ---
	for _, chemin := range []string{"/settings", "/settings/notifications", "/settings/retention", "/settings/backups",
		"/settings/agents", "/settings/agents?portee=machine:1", "/settings/interface", "/settings/sites", "/settings/export", "/audit"} {
		if code, corps, _ := n.faire(http.MethodGet, chemin, nil); code != 200 || strings.Contains(corps, "erreur d'affichage") {
			t.Errorf("%s : %d", chemin, code)
		}
	}
	code2 := func() string {
		time.Sleep(10 * time.Millisecond)
		// Chaque code ne sert qu'une fois : on attend le pas suivant.
		for {
			c, _ := auth.CodeTOTP(secret, time.Now())
			if c != code2fa {
				code2fa = c
				return c
			}
			time.Sleep(time.Second)
		}
	}
	_, corps, _ = n.faire(http.MethodGet, "/settings/notifications", nil)
	csrf = reCSRFe2e.FindStringSubmatch(corps)[1]
	// Telegram configuré depuis le formulaire ; le jeton est chiffré en base et jamais réaffiché.
	formNotif := url.Values{"csrf": {csrf}, "mode": {"ombre"}, "fuseau": {"Europe/Paris"}, "grouper_par": {"alertname, instance"},
		"regles_panne": {"AgentMuet"}, "principal": {"telegram"}, "secours": {""}, "echecs": {"3"}, "retours": {"3"},
		"verif_telegram": {"5m"}, "verif_autres": {"1m"}, "tg_actif": {"1"}, "tg_jeton": {"123456789:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"},
		"tg_chat": {"-1001234567890"}, "olvid_confirmation": {"30s"}, "hb_intervalle": {"1m"}, "tous": {"critical"}}
	for _, g := range []string{"critical", "warning", "info"} {
		formNotif.Set("attente_"+g, "30s")
		formNotif.Set("intervalle_"+g, "5m")
		formNotif.Set("rappel_"+g, "12h")
	}
	formNotif.Set("code", code2())
	if code, _, _ := n.faire(http.MethodPost, "/settings/notifications", formNotif); code != http.StatusSeeOther {
		t.Fatalf("réglages des notifications : %d", code)
	}
	_, corps, _ = n.faire(http.MethodGet, "/settings/notifications", nil)
	var brutNotif string
	_ = s.db.QueryRow(`SELECT valeur FROM reglages WHERE cle = 'notifications'`).Scan(&brutNotif)
	if !strings.Contains(brutNotif, "chiffre:v1:") || strings.Contains(brutNotif, "AAAAAAAAAAAA") || strings.Contains(corps, "AAAAAAAAAAAA") {
		t.Errorf("jeton Telegram : doit être chiffré en base et jamais affiché\n%s", brutNotif)
	}
	// Un seul canal à la fois (réponse du 10/11) : « tous » est ignoré.
	if !strings.Contains(brutNotif, `"tous":[]`) {
		t.Errorf("envoi sur tous les canaux encore possible : %s", brutNotif)
	}
	if !strings.Contains(corps, "-1001234567890") || !strings.Contains(corps, "(enregistré)") {
		t.Error("réglages Telegram non affichés")
	}
	// Réduction de la conservation : confirmation + 2FA, puis différée et annulable.
	_, corps, _ = n.faire(http.MethodGet, "/settings/retention", nil)
	csrf = reCSRFe2e.FindStringSubmatch(corps)[1]
	formC := url.Values{"csrf": {csrf}, "action": {"enregistrer"}, "brut": {"2d"}, "agrege": {"30d"}, "logs": {"30d"},
		"max_brut": {"4096"}, "max_agrege": {"1024"}, "max_logs": {"3072"}}
	n.faire(http.MethodPost, "/settings/retention", formC)
	if a, _ := console.LireAttente(ctx, s.db); a != nil {
		t.Fatal("réduction acceptée sans confirmation")
	}
	formC.Set("confirmer", "1")
	formC.Set("code", code2())
	n.faire(http.MethodPost, "/settings/retention", formC)
	a, _ := console.LireAttente(ctx, s.db)
	if a == nil || time.Duration(a.Valeur.Brut) != 48*time.Hour {
		t.Fatalf("réduction non programmée : %+v", a)
	}
	if cons, _ := console.LireConservation(ctx, s.db); time.Duration(cons.Brut) != 7*24*time.Hour {
		t.Error("la réduction ne doit pas être appliquée tout de suite")
	}
	n.faire(http.MethodPost, "/settings/retention", url.Values{"csrf": {csrf}, "action": {"annuler"}})
	if a, _ := console.LireAttente(ctx, s.db); a != nil {
		t.Error("réduction non annulée")
	}
	// Configuration typée d'un agent ; une valeur hors bornes est refusée.
	// Sans code 2FA, mode administration fermé : refusé (revue du 11/11).
	n.faire(http.MethodPost, "/admin-mode/exit", url.Values{"csrf": {csrf}})
	n.faire(http.MethodPost, "/settings/agents", url.Values{"csrf": {csrf}, "portee": {"machine:1"}, "intervalle": {"60s"}, "systemd": {"non"}})
	var sansCode string
	_ = s.db.QueryRow(`SELECT valeur FROM reglages WHERE cle = 'config_agent:machine:1'`).Scan(&sansCode)
	if sansCode != "" {
		t.Errorf("configuration des agents enregistrée sans code 2FA : %s", sansCode)
	}
	n.faire(http.MethodPost, "/settings/agents", url.Values{"csrf": {csrf}, "portee": {"machine:1"}, "intervalle": {"60s"}, "systemd": {"non"}, "code": {code2()}})
	var docAgent string
	_ = s.db.QueryRow(`SELECT valeur FROM reglages WHERE cle = 'config_agent:machine:1'`).Scan(&docAgent)
	if !strings.Contains(docAgent, `"intervalle":"1m0s"`) && !strings.Contains(docAgent, `"intervalle":"60s"`) && !strings.Contains(docAgent, `"intervalle":"1m"`) {
		t.Errorf("configuration de l'agent : %s", docAgent)
	}
	n.faire(http.MethodPost, "/settings/agents", url.Values{"csrf": {csrf}, "portee": {"defaut"}, "intervalle": {"1ms"}, "code": {code2()}})
	if err := s.db.QueryRow(`SELECT valeur FROM reglages WHERE cle = 'config_agent:defaut'`).Scan(&docAgent); err == nil {
		t.Errorf("intervalle hors bornes accepté : %s", docAgent)
	}
	// Test du masquage avec le code de l'agent.
	_, corps, _ = n.faire(http.MethodPost, "/settings/agents/masking", url.Values{"csrf": {csrf}, "ligne": {"password=secret123 ok"},
		"modeles": {"mots_de_passe"}})
	if strings.Contains(corps, "secret123") && !strings.Contains(corps, "password=secret123 ok</textarea>") {
		t.Error("masquage : mot de passe visible dans le résultat")
	}
	if !strings.Contains(corps, "***") {
		t.Error("masquage : résultat sans ***")
	}
	// Export puis import (règles) ; l'export sans secret ne contient aucun chiffré.
	code, yml, _ := n.faire(http.MethodGet, "/settings/export.yaml", nil)
	if code != 200 || !strings.Contains(yml, "version: 1") || !strings.Contains(yml, "CpuTest") || strings.Contains(yml, "chiffre:v1:") {
		t.Errorf("export : %d\n%.500s", code, yml)
	}
	if _, err := console.LireConfiguration(strings.NewReader(yml)); err != nil {
		t.Errorf("l'export ne se relit pas : %v", err)
	}
	// Comparaison avec vmalert supprimée (SPEC § 161) : plus de partie
	// « vmalert » dans l'export, mais un ancien export se relit encore.
	if strings.Contains(yml, "\nvmalert:") {
		t.Error("partie vmalert encore exportée")
	}
	if _, err := console.LireConfiguration(strings.NewReader(yml + "vmalert:\n  actif: false\n  url: \"\"\n")); err != nil {
		t.Errorf("ancien export (partie vmalert) refusé : %v", err)
	}
	// Journal d'audit : les actions de l'interface y sont, sans secret.
	_, corps, _ = n.faire(http.MethodGet, "/audit", nil)
	if !strings.Contains(corps, "web:admin") || !strings.Contains(corps, "Réglages des notifications changés") || strings.Contains(corps, "AAAAAAAAAAAA") {
		t.Error("audit incomplet ou avec un secret")
	}
	// Olvid pas activé : ni onglet ni page (renvoi vers Notifications).
	if code, _, _ := n.faire(http.MethodGet, "/settings/olvid", nil); code != http.StatusSeeOther {
		t.Errorf("page Olvid non activé : %d (303 attendu)", code)
	}
	if _, corps, _ := n.faire(http.MethodGet, "/settings/retention", nil); strings.Contains(corps, `href="/settings/olvid"`) {
		t.Error("onglet Olvid affiché alors qu'Olvid n'est pas activé")
	}
}
