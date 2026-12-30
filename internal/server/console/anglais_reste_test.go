// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"html"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/servicesmetier"
	essais "mirador-stack/internal/sondes"
)

// TestResteDuFrancais : diagnostic de la traduction (SPEC § 159), lancé à
// la main : I18N_RESTE=1 go test -run TestResteDuFrancais -v ./internal/server/console/
//
// Un parc de démonstration (machines, collecteur, sondes, alertes,
// application…), un compte passé en anglais, puis toutes les pages
// principales : les morceaux de texte visibles qui ont l'air français
// (accents, petits mots « de », « les »…) sont listés, page par page. Les
// données inventées ici (noms, résumés) sont choisies sans accent pour ne
// pas fausser la liste. Rien n'échoue : c'est une aide pour repérer ce qui
// reste à traduire.
func TestResteDuFrancais(t *testing.T) {
	if os.Getenv("I18N_RESTE") == "" {
		t.Skip("diagnostic : I18N_RESTE=1 pour le lancer")
	}
	b := nouveauBanc(t)
	m := b.h.maintenant()
	ctx := t.Context()
	web := func(nom string, v ...string) []string {
		return append([]string{"__name__", nom, "instance", "web1"}, v...)
	}
	b.metriquesSimulees(t, []serieTest{
		{web("node_cpu_seconds_total", "cpu", "0", "mode", "idle"), func(k int) float64 { return float64(k) * 20 }},
		{web("node_cpu_seconds_total", "cpu", "0", "mode", "user"), func(k int) float64 { return float64(k) * 8 }},
		{web("node_memory_MemTotal_bytes"), constante(8e9)},
		{web("node_memory_MemAvailable_bytes"), constante(3e9)},
		{web("node_filesystem_avail_bytes", "mountpoint", "/", "fstype", "ext4", "device", "sda1"), func(k int) float64 { return 2e10 - float64(k)*1e5 }},
		{web("node_filesystem_size_bytes", "mountpoint", "/", "fstype", "ext4", "device", "sda1"), constante(5e10)},
		{web("node_boot_time_seconds"), constante(float64(m.Add(-72 * time.Hour).Unix()))},
		{web("node_load5"), constante(0.4)},
		{web("mirador_agent_info", "version", "0.6.2"), constante(1)},
		{web("apt_upgrades_pending"), constante(3)},
		{web("node_systemd_unit_state", "name", "nginx.service", "state", "failed"), constante(1)},
		{web("node_docker_container_running", "name", "ha", "state", "running", "restart_policy", "always"), constante(1)},
		{web("node_docker_container_cpu_seconds_total", "name", "ha"), func(k int) float64 { return float64(k) * 3 }},
		{web("node_docker_container_memory_bytes", "name", "ha"), constante(3e8)},
		{[]string{"__name__", "mirador_sonde_succes", "instance", "mirador-server", "sonde", "Nextcloud"}, constante(1)},
		{[]string{"__name__", "mirador_sonde_duree_secondes", "instance", "mirador-server", "sonde", "Nextcloud"}, constante(0.12)},
		{[]string{"__name__", "mirador_sonde_succes", "instance", "lan", "sonde", "box ping"}, constante(0)},
	})
	b.machinesApprouvees(t, "web1", "pve1")
	sql := func(q string, args ...any) {
		t.Helper()
		if _, err := b.c.db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	sql(`UPDATE machines SET version_agent = '0.6.2', site = 'home' WHERE nom = 'web1'`)
	sql(`INSERT INTO machines(nom, statut, type, cree_le, vu_le, version_agent) VALUES ('lan', 'approuvee', 'collecteur', 1, ?, '0.6.13')`, m.Unix())
	sql(`INSERT INTO machines(nom, statut, type, cree_le) VALUES ('newbox', 'en_attente', 'agent', 1)`)
	if err := flotte.EnregistrerSondes(ctx, b.c.db, []essais.Sonde{
		{Nom: "Nextcloud", Type: essais.HTTP, Cible: "https://cloud.example.org/", Depuis: "serveur"},
		{Nom: "box ping", Type: essais.Ping, Cible: "192.168.1.1", Depuis: "lan", Machine: "web1"},
	}, "test", m); err != nil {
		t.Fatal(err)
	}
	if err := servicesmetier.Enregistrer(ctx, b.c.db, []servicesmetier.Service{{Nom: "Cloud", Composants: []servicesmetier.Composant{
		{Sorte: "sonde", Nom: "Nextcloud", Cle: true}, {Sorte: "conteneur", Nom: "web1/ha"}, {Sorte: "machine", Nom: "web1"}}}}, "test", "", m); err != nil {
		t.Fatal(err)
	}
	alerte := func(regle, etq, etat string, debut, fin time.Duration) {
		f := int64(0)
		if fin > 0 {
			f = m.Add(-fin).UnixMilli()
		}
		if _, err := b.c.db.Exec(`INSERT INTO alertes(regle, etiquettes, gravite, etat, debut, active_le, fin, resume) VALUES (?, ?, 'critical', ?, ?, ?, ?, '')`,
			regle, etq, etat, m.Add(-debut).UnixMilli(), m.Add(-debut).UnixMilli(), f); err != nil {
			t.Fatal(err)
		}
	}
	alerte("AgentMuet", `{"instance":"web1"}`, "resolue", 3*time.Hour, 2*time.Hour+40*time.Minute)
	alerte("SondeEnEchec", `{"instance":"lan","sonde":"box ping"}`, "resolue", 3*time.Hour-time.Minute, 2*time.Hour+41*time.Minute)
	alerte("DisquePlein", `{"instance":"web1"}`, "resolue", 30*time.Hour, 29*time.Hour)
	sql(`INSERT INTO changements(machine, le, type, detail) VALUES ('web1', ?, 'paquets', 'openssl 1 → 2, curl 1 → 2')`, m.Add(-3*time.Hour).Unix())
	b.ipamDonnees(t)

	cl, _ := b.premierAdmin("admin", mdpAdmin)
	// IPAM activé (page /ipam visible), puis l'anglais.
	b.cocherIpam(t)
	b.post(cl, "/settings/ipam", url.Values{"csrf": {b.csrf(cl, "/settings/ipam")}, "agents": {"1"},
		"libre_jours": {"30"}, "plein_pct": {"90"}, "historique_jours": {"365"}})
	// Explorer activé (désactivé par défaut).
	ri := ReglagesInterface{}
	if r := b.c.interfaceCourante.Load(); r != nil {
		ri = *r
	}
	ri.Explorer = true
	b.c.interfaceCourante.Store(&ri)
	b.post(cl, "/account/language", url.Values{"csrf": {b.csrf(cl, "/account")}, "langue": {"en"}, "retour": {"/"}})

	pages := []string{"/", "/machines", "/machines/web1", "/machines/lan", "/machines/pve1", "/machines/web1/detail/cpu",
		"/machines/web1/detail/memoire", "/machines/web1/detail/disques", "/machines/add",
		"/alerts", "/alerts?vue=historique", "/rules", "/rules/new", "/rules/history", "/dashboards", "/dashboards/serveurs-linux",
		"/templates", "/templates/new", "/probes", "/probes/Nextcloud", "/items", "/containers", "/containers/web1/ha",
		"/applications", "/applications/Cloud", "/logs", "/tasks", "/mirador-health", "/cybersecurity", "/cybersecurity?vue=machines", "/cybersecurity?vue=adresses", "/cybersecurity?vue=connexions", "/cybersecurity?vue=changements", "/cybersecurity?vue=chronologie&tout=1", "/logs/alerts", "/logs/alerts?requete=q%3Dx", "/address?ip=203.0.113.7", "/bandwidth", "/blocked-flows",
		"/explorer", "/explorer?expr=node_load5", "/explorer?expr=rate(", "/ipam", "/ipam/subnet?p=192.168.10.0/24",
		"/settings", "/settings/agents", "/settings/backups", "/settings/certificates", "/settings/export", "/settings/interface",
		"/settings/home-automation", "/settings/ipam", "/settings/notifications", "/settings/notifications/templates", "/settings/olvid", "/settings/retention",
		"/settings/server", "/settings/sites", "/settings/status-page", "/security", "/users", "/audit", "/account", "/updates",
		"/outages", "/uptime", "/events", "/incidents", "/mute", "/wall", "/deliveries",
		"/alerts/1", "/alerts/2", "/incidents/1", "/rules/edit/DisquePlein", "/dashboards/serveurs-linux/edit",
		"/dashboards/serveurs-linux/panel?r=0&p=0", "/settings/notifications/templates?type=alerte", "/tasks/error", "/login"}
	// Données inventées ici, à ne pas compter (fragments qui les contiennent).
	ignores := []string{"eth0 de pve1", "Français", "openssl 1 → 2"}
	total := 0
	parPage := map[string][]string{}
	for _, p := range pages {
		code, corps, _ := b.get(cl, p)
		if d := os.Getenv("I18N_RESTE_PAGES"); d != "" {
			_ = os.WriteFile(d+"/"+strings.NewReplacer("/", "_", "?", "_").Replace(p)+".html", []byte(corps), 0o644)
		}
		if code != 200 {
			t.Logf("%s : code %d", p, code)
		}
		for _, f := range fragmentsFrancais(corps) {
			garder := true
			for _, ig := range ignores {
				if strings.Contains(f, ig) {
					garder = false
				}
			}
			if garder {
				parPage[p] = append(parPage[p], f)
			}
		}
	}
	for _, p := range pages {
		fs := parPage[p]
		if len(fs) == 0 {
			continue
		}
		total += len(fs)
		t.Logf("=== %s : %d", p, len(fs))
		for _, f := range fs {
			t.Logf("    %s", f)
		}
	}
	t.Logf("TOTAL : %d morceau(x) qui ont l'air français", total)
}

var (
	reResteScript  = regexp.MustCompile(`(?is)<(script|style|template|pre|code|textarea)[^>]*>.*?</(script|style|template|pre|code|textarea)>`)
	reResteAttr    = regexp.MustCompile(`(?i)\s(?:title|placeholder|aria-label|alt|data-confirmer|data-titre)="([^"]*)"`)
	reResteBalise  = regexp.MustCompile(`(?s)<[^>]*>`)
	reResteAccents = regexp.MustCompile(`[éèêàùçôîÉÈÀ]`)
	reResteMots    = regexp.MustCompile(`(?i)(^|[\s(«"'])(de|les|des|une|pas|sur|du|aux|avec|dans|pour|est|sont|la|le|un|et|en|au|ou|que|qui|il|elle|cette|ces|tout|tous|rien|aucun|aucune|depuis|jamais|encore|plein|pleine|muet|muette|disque|disques|sonde|sondes|alerte|alertes|jours|heures|mois|semaine|hier|demain|nouveau|nouvelle|voir|erreur|erreurs|lignes|fichier|attente|ombre|actif|inconnu|inconnue|valeur|seuil|moyenne|charge|paquets|paquet|mise|jour|sauvegarde|envois|parc|tableau|tableaux|modèle|modèles|panne|coupure|lente|lent|toutes|chaque|fois|ici|selon|aussi|seulement|encore)([\s.,:;!?)»"']|$)`)
)

// fragmentsFrancais : morceaux de texte visibles (texte entre balises et
// attributs lus à l'écran) qui ont l'air français, sans doublon.
func fragmentsFrancais(corps string) []string {
	var textes []string
	for _, m := range reResteAttr.FindAllStringSubmatch(corps, -1) {
		textes = append(textes, "["+html.UnescapeString(m[1])+"]")
	}
	sans := reResteScript.ReplaceAllString(corps, " ")
	for _, morceau := range reResteBalise.Split(sans, -1) {
		textes = append(textes, html.UnescapeString(morceau))
	}
	vus := map[string]bool{}
	var out []string
	for _, x := range textes {
		x = strings.Join(strings.Fields(x), " ")
		if x == "" || vus[x] {
			continue
		}
		if reResteAccents.MatchString(x) || reResteMots.MatchString(x) {
			vus[x] = true
			if len(x) > 160 {
				x = x[:160] + "…"
			}
			out = append(out, x)
		}
	}
	sort.Strings(out)
	return out
}
