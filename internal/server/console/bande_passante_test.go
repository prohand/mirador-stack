// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/auth"
	"mirador-stack/internal/server/trafic"
)

// debitSimule : compteur qui monte de bps bit/s (un point toutes les 30 s).
func debitSimule(bps float64) func(int) float64 {
	return func(k int) float64 { return float64(k) * bps / 8 * 30 }
}

// parcBP : machines (dont un pont vmbr0 à ne pas compter), VM Proxmox,
// appareils UniFi et conteneurs Docker simulés ; extra : séries en plus.
func parcBP(t *testing.T, b *banc, extra ...serieTest) {
	t.Helper()
	net := func(nom, inst, dev string) []string {
		return []string{"__name__", nom, "instance", inst, "device", dev}
	}
	series := []serieTest{
		// web1 : 1 Mbit/s reçu, 0,5 envoyé sur eth0 ; vmbr0 (pont) et lo écartés.
		{net("node_network_receive_bytes_total", "web1", "eth0"), debitSimule(1e6)},
		{net("node_network_transmit_bytes_total", "web1", "eth0"), debitSimule(0.5e6)},
		{net("node_network_receive_bytes_total", "web1", "vmbr0"), debitSimule(1e6)},
		{net("node_network_receive_bytes_total", "web1", "lo"), debitSimule(80e6)},
		// nas : 10 Mbit/s reçus : le plus gros.
		{net("node_network_receive_bytes_total", "nas", "eno1"), debitSimule(10e6)},
		{net("node_network_transmit_bytes_total", "nas", "eno1"), debitSimule(0.1e6)},
		// VM Proxmox (vue de l'invité) et son nom.
		{[]string{"__name__", "mirador_pve_invite_reseau_recus_octets_total", "instance", "pve1", "id", "101", "type", "qemu"}, debitSimule(4e6)},
		{[]string{"__name__", "mirador_pve_invite_reseau_envoyes_octets_total", "instance", "pve1", "id", "101", "type", "qemu"}, debitSimule(1e6)},
		{[]string{"__name__", "mirador_pve_invite_info", "instance", "pve1", "id", "101", "type", "qemu", "nom", "jellyfin", "noeud", "pve1"}, constante(1)},
		{[]string{"__name__", "mirador_pve_invite_reseau_recus_octets_total", "instance", "pve1", "id", "202", "type", "lxc"}, debitSimule(0.2e6)},
		// UniFi : transmit (vu du point d'accès) = reçu par le téléphone.
		{[]string{"__name__", "unpoller_client_transmit_bytes_total", "instance", "ctrl-unifi", "name", "iphone-lea", "mac", "aa", "wired", "false", "ap_name", "ap-salon"}, debitSimule(2e6)},
		{[]string{"__name__", "unpoller_client_receive_bytes_total", "instance", "ctrl-unifi", "name", "iphone-lea", "mac", "aa", "wired", "false", "ap_name", "ap-salon"}, debitSimule(0.1e6)},
		{[]string{"__name__", "unpoller_client_uptime_seconds", "instance", "ctrl-unifi", "name", "iphone-lea", "mac", "aa", "wired", "false", "ap_name", "ap-salon"}, constante(100)},
		// Docker : web1 envoie le réseau de ses conteneurs (agent 0.6.37) ;
		// vieux a des conteneurs mais un agent plus ancien.
		{[]string{"__name__", "node_docker_container_network_receive_bytes_total", "instance", "web1", "name", "nginx", "project", "site"}, debitSimule(0.8e6)},
		{[]string{"__name__", "node_docker_container_network_transmit_bytes_total", "instance", "web1", "name", "nginx", "project", "site"}, debitSimule(0.4e6)},
		{[]string{"__name__", "node_docker_container_running", "instance", "web1", "name", "nginx", "project", "site"}, constante(1)},
		{[]string{"__name__", "node_docker_container_running", "instance", "vieux", "name", "redis", "project", ""}, constante(1)},
		// Adresse connue d'une machine (nom dans « Par adresse »).
		{[]string{"__name__", "mirador_adresse_info", "instance", "web1", "adresse", "192.168.1.20", "interface", "eth0", "principale", "1"}, constante(1)},
	}
	// 10 petites machines : « Voir tout (12) » (10 lignes montrées).
	for i := 1; i <= 10; i++ {
		series = append(series, serieTest{net("node_network_receive_bytes_total", fmt.Sprintf("m%d", i), "eth0"), debitSimule(float64(i) * 1000)})
	}
	b.metriquesSimulees(t, append(series, extra...))
	b.machinesApprouvees(t, "web1", "nas", "pve1", "ctrl-unifi", "vieux", "opnsense", "jellyfin")
	if _, err := b.db.Exec(`UPDATE machines SET site = 'maison', env = 'prod' WHERE nom IN ('web1', 'pve1', 'ctrl-unifi', 'opnsense')`); err != nil {
		t.Fatal(err)
	}
	if _, err := b.db.Exec(`UPDATE machines SET site = 'bureau' WHERE nom = 'nas'`); err != nil {
		t.Fatal(err)
	}
}

// Page Bande passante (maquettes du 30/11) : cartes du haut, quatre
// classements (barre, liens, Voir tout), filtre du site, mode volume,
// message « agent 0.6.37 », droits.
func TestPageBandePassante(t *testing.T) {
	b := nouveauBanc(t)
	parcBP(t, b)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	code, corps, _ := b.get(cl, "/bandwidth?periode=1h")
	if code != http.StatusOK {
		t.Fatalf("page : %d", code)
	}
	corps = sansNoms(corps)
	for _, attendu := range []string{"</span>Bande passante</h1>",
		// « Quoi » : un onglet par source, avec son nombre (SPEC § 260).
		`class="actif" aria-current="page">Machines <b>12</b></a>`, `href="/bandwidth?periode=1h&amp;vue=vm" class="">VM Proxmox <b>2</b></a>`,
		`>Appareils UniFi <b>1</b></a>`, `>Conteneurs <b>1</b></a>`, `>Adresses IP`,
		// « Quand » : périodes ; volume sur 1 h (SPEC § 275) ; site.
		`aria-current="page">1 h</a>`, "volume sur 1 h", `<option value="bureau">bureau</option>`,
		// Cartes : tout le parc ; plus gros : nas.
		"Reçu par tout le parc", "Envoyé par tout le parc", "Plus gros consommateur", "<div class=\"kpi-valeur bp-valeur\">nas</div>",
		// Légende dans l'en-tête du tableau.
		`class="bp-cle recu"`,
		// Machines : vmbr0 et lo écartés (web1 reçoit 1 Mbit/s = 450 Mo en 1 h,
		// pas 2 ni 82) ; débit moyen en info-bulle du total.
		`<a href="/machines/web1">web1</a>`, "maison · prod", "429,2 Mo", "4,2 Go", `title="débit moyen : 1,5 Mbit/s"><b>643,7 Mo</b>`,
		`href="/machines/nas?periode=1h#r-reseau">Courbe ›</a>`,
		"Voir tout (12)",
		// Barre empilée.
		`<span class="bp-barre largeur-100"`, `<i class="recu largeur-`,
		// Aide repliée.
		`<details class="carte bp-aide"><summary><span class="ic-bloc" aria-hidden="true"><svg class="icone"><use href="#i-aide"></use></svg></span>Comment c'est mesuré</summary>`,
		// Menu.
		`href="/bandwidth"`,
	} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("page : %q absent", attendu)
		}
	}
	// Un seul classement : ni VM, ni appareils, ni conteneurs ici ; plus de
	// bouton Débit / Volume ; m1 hors des 10 premières lignes.
	for _, absent := range []string{"jellyfin", "iphone-lea", "nginx</a>", ">Débit moyen</a>", ">Volume</a>", "34,4 Go", "bit/s</td>", "bit/s</b>", "bit/s</div>", "m1</a>"} {
		if strings.Contains(corps, absent) {
			t.Errorf("page : %q présent", absent)
		}
	}
	// web1 : la ligne de la machine a bien 1 Mbit/s reçu, 450 Mo (pas 900 avec vmbr0).
	i := strings.Index(corps, `<a href="/machines/web1">web1</a>`)
	if i < 0 || !strings.Contains(corps[i:i+800], `<td class="nombre bp-recu">429,2 Mo</td>`) {
		t.Error("web1 : reçu attendu 429,2 Mo (pont vmbr0 écarté)")
	}
	// Onglet VM : nom de l'invité, sinon « LXC 202 » ; cartes de la source.
	_, corps, _ = b.get(cl, "/bandwidth?periode=1h&vue=vm")
	for _, attendu := range []string{`aria-current="page">VM Proxmox <b>2</b></a>`, "Reçu par les VM et LXC", `<a href="/machines/jellyfin">jellyfin</a>`, "VM 101 · pve1", "LXC 202",
		`href="/dashboards/proxmox?node=pve1&amp;periode=1h#r-machines-virtuelles-et-conteneurs"`} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("onglet VM : %q absent", attendu)
		}
	}
	if strings.Contains(corps, `<a href="/machines/web1">web1</a>`) {
		t.Error("onglet VM : les machines ne doivent pas être là")
	}
	// Onglet UniFi : reçu = transmit (2 Mbit/s = 900 Mo en 1 h).
	_, corps, _ = b.get(cl, "/bandwidth?periode=1h&vue=lan")
	for _, attendu := range []string{"iphone-lea", "Wi-Fi · ap-salon", `<td class="nombre bp-recu">858,3 Mo</td>`, "Reçu par les appareils UniFi"} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("onglet UniFi : %q absent", attendu)
		}
	}
	// Onglet Conteneurs : lien vers la fiche, note pour la machine à l'agent ancien.
	_, corps, _ = b.get(cl, "/bandwidth?periode=1h&vue=docker")
	for _, attendu := range []string{`<a href="/containers/web1/nginx">nginx</a>`, "web1 · site", "343,3 Mo",
		"1 machine Docker n'envoie pas encore le trafic de ses conteneurs (nécessite l'agent 0.6.37) : vieux."} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("onglet Conteneurs : %q absent", attendu)
		}
	}
	// Ancienne adresse « vue=conso » : l'onglet Machines.
	if _, corps, _ = b.get(cl, "/bandwidth?periode=1h&vue=conso"); !strings.Contains(corps, `aria-current="page">Machines <b>12</b></a>`) {
		t.Error("vue=conso : onglet Machines attendu")
	}
	// Voir tout : les 12 machines.
	_, corps, _ = b.get(cl, "/bandwidth?periode=1h&voir=machines")
	if !strings.Contains(corps, `<a href="/machines/m1">m1</a>`) || !strings.Contains(corps, "Voir moins") {
		t.Error("?voir=machines : liste complète absente")
	}
	// Filtre du site : bureau → nas seulement.
	_, corps, _ = b.get(cl, "/bandwidth?periode=1h&site=bureau")
	if !strings.Contains(corps, "Reçu par le site bureau") || strings.Contains(corps, `<a href="/machines/web1">web1</a>`) ||
		!strings.Contains(corps, `<option value="bureau" selected>`) {
		t.Error("filtre du site bureau")
	}
	// 24 h : volume, en octets, sans rien choisir.
	_, corps, _ = b.get(cl, "/bandwidth?periode=24h")
	if !strings.Contains(corps, "volume sur 24 h") || !strings.Contains(corps, " Go</td>") {
		t.Error("24 h : volume en octets attendu")
	}
	// Lien « Courbe » : période des tableaux (pas la sous-requête « 24h:15m »).
	if !strings.Contains(corps, `periode=24h#r-reseau">Courbe ›</a>`) || strings.Contains(corps, "24h:15m") { // « 15min » est une période désormais : seule la sous-requête est cherchée
		t.Error("lien Courbe : période 24h attendue")
	}
	// Période inconnue : celle par défaut (24 h).
	if _, corps, _ = b.get(cl, "/bandwidth?periode=99j"); !strings.Contains(corps, `aria-current="page">24 h</a>`) {
		t.Error("période inconnue : 24 h attendues")
	}
	// Cache : la deuxième ouverture ne relit pas les métriques.
	b.c.cacheBP.mu.Lock()
	n := len(b.c.cacheBP.mesures)
	b.c.cacheBP.mu.Unlock()
	if n != 2 {
		t.Errorf("cache : %d périodes gardées (2 attendues)", n)
	}

	// Sans session : vers la connexion.
	if code, _, h := b.get(b.client(), "/bandwidth"); code != http.StatusSeeOther || !strings.HasPrefix(h.Get("Location"), "/login") {
		t.Errorf("sans session : %d %s", code, h.Get("Location"))
	}
	// Compte en lecture seule : la page s'ouvre (même droit que Flux bloqués).
	if err := auth.CreerUtilisateur(context.Background(), b.db, "lea", auth.RoleLecture, "mot de passe de lea", "test", "", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	lea := b.client()
	b.post(lea, "/login", url.Values{"nom": {"lea"}, "mot_de_passe": {"mot de passe de lea"}})
	_, c2fa, _ := b.get(lea, "/login/2fa-setup")
	sl := strings.ReplaceAll(trouver(t, reSecret, c2fa), " ", "")
	b.post(lea, "/login/2fa-setup", url.Values{"csrf": {trouver(t, reCSRF, c2fa)}, "code": {b.code(sl)}})
	if code, corps, _ := b.get(lea, "/bandwidth"); code != http.StatusOK || !strings.Contains(corps, "</span>Bande passante</h1>") {
		t.Errorf("lecture seule : %d", code)
	}
	// Sans compte du tout (avant la 2FA) : pas de page.
	sans := b.client()
	b.post(sans, "/login", url.Values{"nom": {"lea"}, "mot_de_passe": {"faux mot de passe"}})
	if code, _, _ := b.get(sans, "/bandwidth?vue=adresses"); code == http.StatusOK {
		t.Error("compte non connecté : page servie")
	}
}

// Docker sans les séries réseau (agents d'avant 0.6.37) : message clair.
func TestBandePassanteAgentAncien(t *testing.T) {
	b := nouveauBanc(t)
	b.metriquesSimulees(t, []serieTest{
		{[]string{"__name__", "node_docker_container_running", "instance", "vieux", "name", "redis", "project", ""}, constante(1)},
	})
	b.machinesApprouvees(t, "vieux")
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(cl, "/bandwidth?vue=docker")
	if !strings.Contains(corps, "Le trafic des conteneurs nécessite l'agent 0.6.37 (ou plus récent) sur les machines Docker.") {
		t.Error("message « agent 0.6.37 » absent")
	}
}

// Onglet « Par adresse » : adresses du LAN (nom trouvé), destinations
// Internet (depuis), services ; sans données : comment activer NetFlow.
func TestBandePassanteAdresses(t *testing.T) {
	b := nouveauBanc(t)
	parcBP(t, b)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	// Sans magasin ni données : l'encadré NetFlow.
	_, corps, _ := b.get(cl, "/bandwidth?vue=adresses")
	for _, attendu := range []string{"Aucun trafic par adresse reçu", "Reporting › NetFlow", "fiche du collecteur du LAN, partie NetFlow", `aria-current="page">Adresses IP</a>`, "« NAT interfaces » vide"} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("sans NetFlow : %q absent", attendu)
		}
	}
	mag := &trafic.Magasin{DB: b.db}
	b.c.opt.Trafic = mag
	var id int64
	if err := b.db.QueryRow(`SELECT id FROM machines WHERE nom = 'opnsense'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	m := b.h.maintenant()
	for i := 1; i <= 3; i++ {
		r := &protocole.TraficResume{Debut: m.Add(-time.Duration(i) * time.Minute).Truncate(time.Minute).Unix(), Duree: 60, Exportateur: "opnsense",
			Lignes: []protocole.TraficLigne{
				{Genre: protocole.TraficLAN, Cle: "192.168.1.20", Recu: 30e6, Envoye: 3e6},
				{Genre: protocole.TraficLAN, Cle: "192.168.1.77", Recu: 1e6, Envoye: 1e6},
				{Genre: protocole.TraficInternet, Cle: "93.184.216.34", Local: "192.168.1.20", Recu: 25e6, Envoye: 2e6},
				{Genre: protocole.TraficService, Cle: "tcp/443", Recu: 28e6, Envoye: 3e6},
			}}
		if err := mag.Enregistrer(context.Background(), id, r); err != nil {
			t.Fatal(err)
		}
	}
	b.c.cacheBP = cacheBP{} // oublie l'onglet vide gardé en cache
	_, corps, _ = b.get(cl, "/bandwidth?vue=adresses&periode=24h")
	for _, attendu := range []string{`aria-current="page">Adresses IP <b>2</b></a>`, "Adresses du LAN", "Destinations Internet", "Services",
		"<code>192.168.1.20</code>", `<a href="/machines/web1">web1</a>`, "<code>" + string(avecFiches("93.184.216.34")) + "</code>", "depuis <code>192.168.1.20</code> (web1)",
		"<code>tcp/443</code>", "https", "Reçu d'Internet", "Plus grosse adresse du LAN",
		// 3 fenêtres de 30 Mo reçus : 90 Mo.
		"85,8 Mo",
	} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("par adresse : %q absent", attendu)
		}
	}
	if strings.Contains(corps, "Aucun trafic par adresse reçu") {
		t.Error("encadré NetFlow affiché alors qu'il y a des données")
	}
	// Onglet Machines : le nombre d'adresses du LAN est dans son onglet.
	if _, corps, _ = b.get(cl, "/bandwidth?periode=24h"); !strings.Contains(corps, `>Adresses IP <b>2</b></a>`) {
		t.Error("onglet Adresses IP : nombre attendu depuis l'onglet Machines")
	}
	// Site sans exportateur : encadré.
	_, corps, _ = b.get(cl, "/bandwidth?vue=adresses&periode=1h&site=bureau")
	if !strings.Contains(corps, "Aucun trafic par adresse reçu") {
		t.Error("site bureau : encadré attendu")
	}
}
