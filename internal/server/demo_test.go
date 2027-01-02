// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math"
	"math/rand/v2"
	"mirador-stack/internal/adresses"
	"mirador-stack/internal/gardien"
	"mirador-stack/internal/majserveur"
	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/auth"
	"mirador-stack/internal/server/certsyslog"
	"mirador-stack/internal/server/entrants"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/base"
	"mirador-stack/internal/server/config"
	"mirador-stack/internal/server/cyber"
	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/fluxbloques"
	"mirador-stack/internal/server/ipam"
	"mirador-stack/internal/server/modeles"
	"mirador-stack/internal/server/notif"
	"mirador-stack/internal/server/paquets"
	"mirador-stack/internal/server/secrets"
	"mirador-stack/internal/server/servicesmetier"
	"mirador-stack/internal/server/stockage"
	essais "mirador-stack/internal/sondes"
)

// oidcDemo : connexion unique avec un faux fournisseur, pour l'essai
// « navigateurs » (.github/navigateurs/essai.js, SPEC § 625).
// DEMO_OIDC=FOURNISSEUR,INTERFACE, par exemple
// « http://localhost:18444,https://127.0.0.1:18443 ».
func oidcDemo(t *testing.T, s *Serveur, now int64) {
	emetteur, adresse, ok := strings.Cut(os.Getenv("DEMO_OIDC"), ",")
	if !ok {
		return
	}
	avant := adresses.RefusLocal // le faux fournisseur est sur la même machine
	adresses.RefusLocal = func(net.IP) bool { return false }
	t.Cleanup(func() { adresses.RefusLocal = avant })
	ch, _ := secrets.Chiffrer(s.cle, "oidc.secret", "essai")
	b, _ := json.Marshal(map[string]any{"actif": true, "emetteur": emetteur, "client_id": "mirador", "secret": ch,
		"interface": adresse, "creer": true, "groupe_admin": "admins"})
	_, _ = s.db.Exec(`INSERT OR REPLACE INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES ('oidc', ?, ?, 'demo')`, string(b), now)
}

// TestDemoInterface : serveur de démonstration pour regarder l'interface
// (captures d'écran, essais à la main). DEMO_INTERFACE=ADRESSE (ex.
// 127.0.0.1:9441) ; le secret 2FA du compte « admin » est écrit dans
// DEMO_SECRET. Tourne DEMO_DUREE (défaut 10 min).
func TestDemoInterface(t *testing.T) {
	adr := os.Getenv("DEMO_INTERFACE")
	if adr == "" {
		t.Skip("DEMO_INTERFACE non défini")
	}
	dir := t.TempDir()
	cleF := filepath.Join(dir, "cle")
	_ = os.WriteFile(cleF, []byte("AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=\n"), 0o400)
	cfg := config.Defaut()
	cfg.EcouteAgents, cfg.EcouteInterface = portLibre(t), adr
	cfg.Donnees, cfg.FichierCle = filepath.Join(dir, "donnees"), cleF
	// Mise à jour du serveur (SPEC § 102) : service du VPS « installé », une
	// mise à jour passée (déroulé affiché).
	cfg.MajDemande, cfg.MajEtat = filepath.Join(dir, "maj"), filepath.Join(dir, "maj-etat")
	_ = os.MkdirAll(cfg.MajDemande, 0o755)
	_ = os.MkdirAll(cfg.MajEtat, 0o755)
	{
		t0 := time.Now().Add(-26 * time.Hour).Unix()
		_ = majserveur.EcrireJSON(cfg.MajEtat, majserveur.NomEtat, majserveur.Etat{Etat: majserveur.EtatOK, Version: "0.6.0", Avant: "0.5.0",
			Message: "version 0.6.0 en service (avant : 0.5.0)", Debut: t0, Le: t0 + 95, Etapes: []majserveur.Etape{
				{Le: t0, Texte: "demande de la version 0.6.0 par admin"}, {Le: t0 + 2, Texte: "signature vérifiée : ghcr.io/prohand/mirador-server@sha256:4f1c…"},
				{Le: t0 + 31, Texte: "image téléchargée"}, {Le: t0 + 33, Texte: "serveur arrêté"}, {Le: t0 + 34, Texte: "base copiée"},
				{Le: t0 + 95, Texte: "version 0.6.0 en service (avant : 0.5.0)"}}}, 0o644)
		_ = majserveur.EcrireJSON(cfg.MajEtat, majserveur.NomService, majserveur.InfoService{Version: "0.6.0", DossierCompose: "/opt/mirador",
			Service: "mirador-server", Image: "ghcr.io/prohand/mirador-server", Depot: "prohand/mirador-stack", Cles: []string{"3f9a1c0be47d2e58"},
			Delai: "3 min", Installee: "0.6.0", Problemes: []string{}, Le: time.Now().Add(-26 * time.Hour).Unix()}, 0o644)
	}
	geoDemo(t, filepath.Join(cfg.Donnees, "geoip"))
	alertesAnciennesDemo(t, cfg.Donnees)
	marcheDemo(t, cfg.Donnees)
	demoHistorique(t, filepath.Join(cfg.Donnees, "metriques"))
	s, err := Demarrer(context.Background(), cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Arreter()
	mailDemo(t, s)
	fluxDemo(t, s)
	ctx, now := context.Background(), time.Now()
	historiquePlaceDemo(t, s, now)
	histoWeb := historiqueWebDemo(ctx, t, s, now) // en premier : points de plusieurs jours
	machines := machinesDemo
	// DEMO_PAREFEU : machines en plus, réparties sur trois sites (grand parc).
	if n, _ := strconv.Atoi(os.Getenv("DEMO_PAREFEU")); n > 4 {
		for k := 5; k <= n; k++ {
			_, _ = s.db.Exec(`INSERT INTO machines(nom, statut, cree_le, vu_le, site, env, groupe, version_agent, architecture, derniere_ip)
				VALUES (?, 'approuvee', ?, ?, ?, 'vm', ?, '0.5.0', 'amd64', '192.0.2.1')`, fmt.Sprintf("srv-%02d", k), now.Unix()-86400, now.Unix(),
				[]string{"Paris", "Lyon", "Lille"}[k%3], []string{"web", "base", "dmz"}[k%3])
		}
	}
	var series []stockage.Serie
	for i, m := range machines {
		mk := func(nom string, f func(k int) float64, etq ...string) {
			sr := stockage.Serie{Labels: []stockage.Label{{Nom: "__name__", Valeur: nom}, {Nom: "instance", Valeur: m},
				{Nom: "job", Valeur: "integrations/unix"}, {Nom: "site", Valeur: "maison"}, {Nom: "env", Valeur: "vm"}}}
			for j := 0; j+1 < len(etq); j += 2 {
				sr.Remplacer(etq[j], etq[j+1])
			}
			// 6 h de données, plus 30 min « en avance » : la page garde des
			// valeurs actuelles le temps des captures.
			for k := 0; k < 780; k++ {
				sr.Points = append(sr.Points, stockage.Point{T: now.Add(time.Duration(k-719) * 30 * time.Second).UnixMilli(), V: f(k)})
			}
			series = append(series, sr)
		}
		ph := float64(i)
		mk("node_uname_info", func(int) float64 { return 1 })
		// Systèmes (inventaire, fin de support SPEC § 280).
		sys := [][3]string{{"debian", "11", "Debian GNU/Linux 11 (bullseye)"}, {"debian", "12", "Debian GNU/Linux 12 (bookworm)"},
			{"ubuntu", "22.04", "Ubuntu 22.04.5 LTS"}, {"debian", "13", "Debian GNU/Linux 13 (trixie)"}, {"arch", "", "Arch Linux"}}[i%5]
		mk("node_os_info", func(int) float64 { return 1 }, "id", sys[0], "version_id", sys[1], "pretty_name", sys[2])
		// Mise à l'heure (SPEC § 426) : arrêtée sur pve1, à l'heure ailleurs.
		mk("mirador_heure_synchronisee", func(int) float64 {
			if m == "pve1" {
				return 0
			}
			return 1
		})
		mk("mirador_heure_source_info", func(int) float64 { return 1 }, "service", []string{"chrony", "chrony", "systemd-timesyncd", "ntpd", "chrony"}[i%5],
			"serveur", []string{"ntp.example.org", "", "0.pool.example.org", "192.0.2.123", "ntp.example.org"}[i%5])
		// Compteur « idle » toujours croissant : CPU entre ~5 et ~35 %.
		mk("node_cpu_seconds_total", func(k int) float64 { return float64(k)*(26-2*ph) - 90*math.Sin(float64(k)/30+ph) }, "cpu", "0", "mode", "idle")
		mk("node_memory_MemAvailable_bytes", func(k int) float64 { return float64(8<<30) * (0.62 - 0.09*ph + 0.06*math.Sin(float64(k)/90)) })
		mk("node_memory_MemTotal_bytes", func(int) float64 { return 8 << 30 })
		// CPU par mode et répartition de la mémoire (aires empilées, SPEC § 31).
		for j, mode := range []string{"user", "system", "iowait"} {
			part := []float64{3, 1.2, 0.4}[j]
			mk("node_cpu_seconds_total", func(k int) float64 { return float64(k)*part*(1+ph/4) + 20*math.Sin(float64(k)/40+ph+float64(j)) }, "cpu", "0", "mode", mode)
		}
		// Processeur pris par l'hébergeur (SPEC § 540) : 38 % depuis une heure.
		if m == "vm-docker" {
			mk("node_cpu_seconds_total", func(k int) float64 { return float64(k)*.3 + 11.1*max(0, float64(k-600)) }, "cpu", "0", "mode", "steal")
			mk("node_cpu_seconds_total", func(k int) float64 { return float64(k)*.3 + 11.1*max(0, float64(k-600)) }, "cpu", "1", "mode", "steal")
		}
		mk("node_memory_Cached_bytes", func(k int) float64 { return float64(8<<30) * (0.25 + 0.03*math.Sin(float64(k)/120)) })
		mk("node_memory_Buffers_bytes", func(int) float64 { return 200 << 20 })
		mk("node_load5", func(k int) float64 { return 0.2 + 0.1*math.Sin(float64(k)/30+ph) })
		mk("node_time_seconds", func(k int) float64 { return float64(now.Unix()) })
		mk("node_boot_time_seconds", func(k int) float64 {
			if m == "pve1" && k >= 600 { // redémarrée il y a une heure (événement sur les courbes)
				return float64(now.Add(-time.Hour).Unix())
			}
			return float64(now.Unix() - int64(86400*(i+1)))
		})
		if i == 0 {
			placeDemo(func(nom string, v func(jour int) float64, etq ...string) {
				mk(nom, func(int) float64 { return v(0) }, etq...)
			})
		}
		mk("node_filesystem_avail_bytes", func(int) float64 { return float64(40-7*i) * (1 << 30) }, "mountpoint", "/", "fstype", "ext4", "device", "/dev/sda1")
		mk("node_filesystem_size_bytes", func(int) float64 { return 50 << 30 }, "mountpoint", "/", "fstype", "ext4", "device", "/dev/sda1")
		mk("node_network_receive_bytes_total", func(k int) float64 { return float64(k) * 3e6 * (1 + ph/3) }, "device", "eth0")
		mk("node_network_transmit_bytes_total", func(k int) float64 { return float64(k) * 1e6 }, "device", "eth0")
		mk("node_systemd_unit_state", func(int) float64 { return map[bool]float64{true: 1, false: 0}[i == 2] }, "name", "nginx.service", "state", "failed")
		// Bloc « À surveiller » (SPEC § 19) : ce que chaque machine envoie déjà.
		un := func(int) float64 { return 1 }
		mk("mirador_agent_info", un, "version", "0.5.0")
		mk("node_systemd_enabled_units_total", func(int) float64 { return 3 })
		mk("node_systemd_enabled_units_down", func(int) float64 { return 0 })
		for _, svc := range []string{"ssh.service", "cron.service", "nginx.service"} {
			mk("node_systemd_unit_enabled_active", un, "name", svc)
		}
		mk("apt_upgrades_pending", func(int) float64 { return float64(3 * i) })
		// Onglet Mises à jour système (SPEC § 233) : redémarrage, relevé
		// en échec, nouveau paquet.
		mk("node_reboot_required", func(int) float64 { return map[bool]float64{true: 1, false: 0}[m == "pve1"] })
		if m == "nas-backup" {
			mk("mirador_agent_mises_a_jour_echec", func(int) float64 { return 1 }, "raison", "dpkg verrouillé")
		}
		if i == 1 {
			mk("apt_upgrades_new_pending", func(int) float64 { return 1 })
			mk("apt_upgrade_package", func(int) float64 { return 1 }, "package", "linux-image-6.1.0-37-amd64", "from", "", "to", "6.1.140-1", "security", "0")
		}
		calcule := float64(time.Now().Add(-9 * time.Hour).Unix())
		mk("apt_upgrades_calcule_le", func(int) float64 { return calcule })
		// Services, paquets, cœurs (SPEC § 42) : blocs repliables et panneau de détail.
		for _, svc := range []string{"ssh.service", "cron.service", "docker.service", "sauvegarde.service", "systemd-journald.service"} {
			mk("node_systemd_unit_state", func(int) float64 { return 0 }, "name", svc, "state", "failed")
		}
		mk("node_systemd_unit_enabled_active", un, "name", "docker.service")
		if i > 0 {
			mk("apt_upgrades_security_pending", func(int) float64 { return 1 })
			for j, p := range [][3]string{{"openssl", "3.0.15-1~deb12u1", "3.0.17-1~deb12u2"}, {"curl", "7.88.1-10+deb12u8", "7.88.1-10+deb12u12"}, {"tzdata", "2025a-0+deb12u1", "2025b-0+deb12u1"}} {
				if j < 3*i {
					mk("apt_upgrade_package", un, "package", p[0], "from", p[1], "to", p[2], "security", map[bool]string{true: "1", false: "0"}[j == 0])
				}
			}
		}
		mk("node_cpu_seconds_total", func(k int) float64 { return float64(k)*(20-3*ph) + 40*math.Sin(float64(k)/25+ph) }, "cpu", "1", "mode", "idle")
		mk("node_cpu_seconds_total", func(k int) float64 { return float64(k) * 4 }, "cpu", "1", "mode", "user")
		mk("mirador_logs_journal_lines_read_total", func(k int) float64 { return float64(k) })
		mk("node_firewall_input_policy_drop", un, "tool", "nftables", "policy", "drop")
		mk("node_firewall_input_rules", func(int) float64 { return 14 }, "tool", "nftables", "policy", "drop")
		if m == "srv-test" { // disque qui se remplit : « plein dans 12 j »
			mk("node_filesystem_avail_bytes", func(k int) float64 { return (15 - 0.05*float64(k)/120) * (1 << 30) }, "mountpoint", "/var", "fstype", "ext4", "device", "/dev/sda2")
			mk("node_filesystem_size_bytes", func(int) float64 { return 100 << 30 }, "mountpoint", "/var", "fstype", "ext4", "device", "/dev/sda2")
			// Fichier de sauvegarde contrôlé (modèle « Sauvegarde », page Sauvegardes, SPEC § 236).
			for _, x := range []struct {
				nom string
				v   float64
			}{{"mirador_check_ok", 1}, {"mirador_check_fichier_age_secondes", 5 * 3600}, {"mirador_check_fichier_taille_octets", 840 << 20}} {
				v := x.v
				mk(x.nom, func(int) float64 { return v }, "modele", "sauvegarde", "type", "fichier", "nom", "base-clients", "cible", "/srv/sauvegardes/clients-*.sql.gz")
			}
		}
		// Groupes gardés par deux PBS, maison et Lyon (copie hors du site, SPEC § 497).
		for _, x := range []struct {
			m, ds, groupe string
			il            time.Duration
		}{{"nas-backup", "store1", "vm/101", 5 * time.Hour}, {"nas-backup", "store1", "ct/102", 5 * time.Hour}, {"nas-backup", "store1", "ct/103", 5 * time.Hour}, {"nas-backup", "store1", "vm/104", 29 * time.Hour},
			{"vps-web", "copie-lyon", "vm/101", 20 * time.Hour}, {"vps-web", "copie-lyon", "ct/102", 20 * time.Hour}, {"vps-web", "copie-lyon", "vm/104", 12 * 24 * time.Hour}} {
			if x.m == m {
				le := float64(now.Add(-x.il).Unix())
				mk("mirador_pbs_groupe_derniere_timestamp_seconds", func(int) float64 { return le }, "datastore", x.ds, "groupe", x.groupe)
				mk("mirador_pbs_groupe_instantanes", func(int) float64 { return 7 }, "datastore", x.ds, "groupe", x.groupe)
			}
		}
		if m == "nas-backup" { // Proxmox Backup Server : nettoyage, vérification (SPEC § 95)
			// Datastore qui se remplit lentement (page Sauvegardes › Stockage, SPEC § 236).
			mk("mirador_pbs_datastore_octets", func(int) float64 { return 4 << 40 }, "datastore", "store1", "type", "total")
			mk("mirador_pbs_datastore_octets", func(k int) float64 { return 1.6*(1<<40) - float64(k)*(40<<20) }, "datastore", "store1", "type", "libre")
			for _, x := range []struct {
				nom  string
				il   time.Duration
				code int
				res  [][2]string
			}{{"garbage_collection store1", 4 * time.Hour, 0, [][2]string{{"Place libérée", "12.3 GiB"}, {"En attente de suppression", "1.2 GiB"}, {"Place sur le disque", "345.6 GiB (7.39%)"}, {"Facteur de déduplication", "13.53"}}},
				{`syncjob \x2d:store1:s3\x2doffsite::s\x2d1a2b3c4d\x2d5e6f`, 2 * time.Hour, 0, nil},
				{"prunejob store1:s-9f8e", 5 * time.Hour, 0, [][2]string{{"Sauvegardes supprimées", "12"}, {"Sauvegardes gardées", "310"}}},
				{"verificationjob store1:v-1a2b", 3 * time.Hour, 1, [][2]string{{"Archives vérifiées", "48"}, {"Erreurs de vérification", "2"}}}} {
				fin := now.Add(-x.il)
				mk("mirador_tache_fin_timestamp_seconds", func(int) float64 { return float64(fin.Unix()) }, "source", "pbs", "tache", x.nom)
				mk("mirador_tache_debut_timestamp_seconds", func(int) float64 { return float64(fin.Add(-7 * time.Minute).Unix()) }, "source", "pbs", "tache", x.nom)
				mk("mirador_tache_code", func(int) float64 { return float64(x.code) }, "source", "pbs", "tache", x.nom)
				for i, r := range x.res {
					mk("mirador_tache_resume", un, "source", "pbs", "tache", x.nom, "rang", strconv.Itoa(i+1), "nom", r[0], "valeur", r[1])
				}
			}
			// Copies reçues (SPEC § 626) : pendant le vzdump suivi de pve1, à part, VM supprimée.
			for nom, il := range map[string]time.Duration{`backup store1:vm\x2d101`: 6*time.Hour + 20*time.Minute, `backup store1:ct\x2d200`: 6*time.Hour + 10*time.Minute, "backup store1:host-portable": 9 * time.Hour,
				"backup store1:ct-103": 14 * time.Hour, "backup store1:ct-102": 15 * time.Hour, "backup store1:ct-119": 400 * time.Hour} {
				fin := now.Add(-il)
				mk("mirador_tache_fin_timestamp_seconds", func(int) float64 { return float64(fin.Unix()) }, "source", "pbs", "tache", nom)
				mk("mirador_tache_debut_timestamp_seconds", func(int) float64 { return float64(fin.Add(-3 * time.Minute).Unix()) }, "source", "pbs", "tache", nom)
				mk("mirador_tache_code", func(int) float64 { return 0 }, "source", "pbs", "tache", nom)
			}
			mk("mirador_tache_erreur", un, "source", "pbs", "tache", "verificationjob store1:v-1a2b", "rang", "1", "message", "vérification en échec : vm/101/2026-11-19T01:00:00Z")
		}
		if m == "pve1" { // machine physique : capteurs, disques, et des nouveautés à valider
			mk("node_hwmon_temp_celsius", func(int) float64 { return 54 }, "chip", "coretemp", "sensor", "temp1")
			mk("node_hwmon_temp_celsius", func(int) float64 { return 43 }, "chip", "nct6798", "sensor", "temp2")
			// Tâches planifiées (SPEC § 80) : timers, sauvegardes Proxmox.
			for _, x := range []struct {
				src, nom  string
				il, duree time.Duration
				code      int
				proch     time.Duration
			}{{"systemd", "sauvegarde-restic", 5 * time.Hour, 42 * time.Minute, 0, 19 * time.Hour}, {"systemd", "certbot", 3 * time.Hour, 20 * time.Second, 0, 9 * time.Hour},
				{"systemd", "apt-daily", 2 * time.Hour, time.Minute, 0, 10 * time.Hour}, {"pve", "vzdump", 6 * time.Hour, 25 * time.Minute, 1, 0},
				{"systemd", "logrotate", 8 * time.Hour, 3 * time.Second, 0, 16 * time.Hour}, {"pve", "vzdump 109", 410 * time.Hour, time.Minute, 0, 0}, {"pve", "vzdump 105", 50 * time.Hour, time.Minute, 0, 0}} {
				fin := now.Add(-x.il)
				mk("mirador_tache_fin_timestamp_seconds", func(int) float64 { return float64(fin.Unix()) }, "source", x.src, "tache", x.nom)
				mk("mirador_tache_debut_timestamp_seconds", func(int) float64 { return float64(fin.Add(-x.duree).Unix()) }, "source", x.src, "tache", x.nom)
				mk("mirador_tache_code", func(int) float64 { return float64(x.code) }, "source", x.src, "tache", x.nom)
				if x.proch > 0 {
					p := now.Add(x.proch)
					mk("mirador_tache_prochaine_timestamp_seconds", func(int) float64 { return float64(p.Unix()) }, "source", x.src, "tache", x.nom)
				}
				if x.code != 0 {
					mk("mirador_tache_message", un, "source", x.src, "tache", x.nom, "message", "job errors")
				}
			}
			// Détail de la sauvegarde vzdump (SPEC § 89).
			mk("mirador_tache_info", un, "source", "pve", "tache", "vzdump", "stockage", "pbs-maison", "planning", "02:00", "commentaire", "Sauvegardes de nuit")
			mk("mirador_tache_erreur", un, "source", "pve", "tache", "vzdump", "rang", "1", "message", "Backup of VM 104 failed - unable to create temporary directory '/var/tmp/vzdumptmp1234' - Permission denied")
			mk("mirador_tache_erreur", un, "source", "pve", "tache", "vzdump", "rang", "2", "message", "job errors")
			for _, vm := range []struct {
				id, typ, nom string
				ok           float64
				duree, go_   float64
				msg          string
			}{{"101", "qemu", "web", 1, 181, 4.1, ""}, {"102", "qemu", "ha", 1, 130, 2.8, ""}, {"104", "qemu", "nextcloud", 0, 2, 0, "unable to create temporary directory"},
				{"200", "lxc", "pihole", 1, 45, 0.6, ""}, {"201", "lxc", "unifi", 1, 70, 1.2, ""}} {
				vm := vm
				mk("mirador_tache_vm", func(int) float64 { return vm.ok }, "source", "pve", "tache", "vzdump", "vm", vm.id, "type", vm.typ, "nom", vm.nom)
				mk("mirador_tache_vm_duree_secondes", func(int) float64 { return vm.duree }, "source", "pve", "tache", "vzdump", "vm", vm.id)
				if vm.go_ > 0 {
					mk("mirador_tache_vm_octets", func(int) float64 { return vm.go_ * 8 * (1 << 30) }, "source", "pve", "tache", "vzdump", "vm", vm.id)
					mk("mirador_tache_vm_envoye_octets", func(int) float64 { return vm.go_ * (1 << 30) }, "source", "pve", "tache", "vzdump", "vm", vm.id)
					mk("mirador_tache_vm_total_octets", func(int) float64 { return vm.go_ * 8 * (1 << 30) }, "source", "pve", "tache", "vzdump", "vm", vm.id)
				}
				if vm.msg != "" {
					mk("mirador_tache_vm_message", un, "source", "pve", "tache", "vzdump", "vm", vm.id, "message", vm.msg)
				}
			}
			// Processus les plus gourmands, chaque minute (cause probable, SPEC § 98).
			for _, x := range []struct {
				rang, nom, groupe string
				v                 float64
			}{{"1", "vzdump", "", 86}, {"2", "kvm", "VM 102", 41}, {"3", "zstd", "", 30}} {
				x := x
				mk("mirador_processus_cpu_pourcent", func(int) float64 { return x.v }, "rang", x.rang, "nom", x.nom, "groupe", x.groupe)
			}
			// VM oubliée (SPEC § 95).
			mk("mirador_pve_invite_sans_sauvegarde", un, "id", "105", "type", "qemu", "nom", "test-k8s")
			// Invités de pve1 (vue Hébergement, barres CPU et mémoire, SPEC § 254.5).
			for _, g := range []struct {
				id, typ, nom string
				marche       bool
				coeurs, cpu  float64
				mem, memMax  float64
			}{{"101", "qemu", "vm-docker", true, 4, 0.9, 5.1, 8}, {"102", "lxc", "dhcp1", true, 1, 0.02, 0.2, 1},
				{"103", "lxc", "unifi", true, 2, 0.14, 1.6, 2}, {"104", "qemu", "nextcloud", false, 2, 0, 0, 4}, {"105", "qemu", "test-k8s", false, 4, 0, 0, 8}} {
				g := g
				mk("mirador_pve_invite_info", un, "id", g.id, "type", g.typ, "nom", g.nom)
				mk("mirador_pve_invite_en_marche", func(int) float64 { return map[bool]float64{true: 1}[g.marche] }, "id", g.id, "type", g.typ)
				mk("mirador_pve_invite_coeurs", func(int) float64 { return g.coeurs }, "id", g.id, "type", g.typ)
				mk("mirador_pve_invite_memoire_max_octets", func(int) float64 { return g.memMax * (1 << 30) }, "id", g.id, "type", g.typ)
				mk("mirador_pve_invite_memoire_octets", func(int) float64 { return g.mem * (1 << 30) }, "id", g.id, "type", g.typ)
				mk("mirador_pve_invite_cpu_secondes_total", func(k int) float64 { return float64(k) * 30 * g.cpu }, "id", g.id, "type", g.typ)
			}
			// Cluster et réplications (SPEC § 408) : pve3 hors ligne, une réplication en échec.
			mk("mirador_pve_cluster_info", un, "cluster", "maison", "noeud", "pve1")
			mk("mirador_pve_cluster_quorum", un, "cluster", "maison")
			for n, v := range map[string]float64{"pve2": 1, "pve3": 0} {
				mk("mirador_pve_noeud_en_ligne", func(int) float64 { return v }, "cluster", "maison", "noeud", n)
			}
			for id, v := range map[string]float64{"101": 0, "104": 3} {
				mk("mirador_pve_replication_echecs", func(int) float64 { return v }, "id", id, "cible", "pve2")
				mk("mirador_pve_replication_timestamp_seconds", func(int) float64 { return float64(now.Add(-time.Duration(1+9*v) * time.Hour).Unix()) }, "id", id, "cible", "pve2")
			}
			for i, d := range []string{"sda", "sdb", "nvme0"} {
				mk("smartctl_device_smart_status", un, "device", d)
				base := 36 + 6*float64(i) // nvme0 plus chaud, qui monte à la fin (alerte « Disque chaud »)
				mk("smartctl_device_temperature", func(k int) float64 {
					v := base + 2*math.Sin(float64(k)/40)
					if d == "nvme0" && k > 700 {
						v = 60
					}
					return v
				}, "device", d, "temperature_type", "current")
			}
			// sdc dort depuis plus de deux heures (SPEC § 503).
			for nom, v := range map[string]float64{"smartctl_device_smart_status": 1, "smartctl_device_power_on_seconds": 9e7} {
				mk(nom, func(int) float64 { return v }, "device", "sdc")
				series[len(series)-1].Points = series[len(series)-1].Points[:400]
			}
			mk("ssl_certs_found_total", func(int) float64 { return 2 })
			// Détail par élément (SPEC § 21).
			mk("ssl_cert_not_after_timestamp_seconds", func(int) float64 { return float64(now.Add(54 * 24 * time.Hour).Unix()) },
				"path", "/etc/pve/local/pveproxy-ssl.pem", "cn", "pve1.maison.lan", "issuer", "R11")
			mk("ssl_cert_not_after_timestamp_seconds", func(int) float64 { return float64(now.Add(5 * 24 * time.Hour).Unix()) },
				"path", "/etc/ssl/local/imprimante.crt", "cn", "imprimante.lan", "issuer", "CA maison")
			for _, d := range []string{"sda", "sdb", "nvme0n1"} {
				mk("node_disk_io_time_seconds_total", func(k int) float64 { return float64(k) }, "device", d)
			}
			mk("node_network_receive_bytes_total", func(k int) float64 { return float64(k) }, "device", "vmbr0")
			mk("node_filesystem_size_bytes", func(int) float64 { return 2 << 40 }, "mountpoint", "/mnt/sauvegarde", "fstype", "ext4", "device", "/dev/sdb1")
			mk("mirador_agent_detecte", func(int) float64 { return 3 }, "genre", "ventilateurs", "nom", "capteurs")
			mk("mirador_agent_detecte", un, "genre", "zfs", "nom", "rpool")
			mk("mirador_agent_detecte", un, "genre", "service", "nom", "pve-cluster.service")
			mk("mirador_agent_detecte", un, "genre", "service", "nom", "postfix.service")
		}
		// Assistant root (SPEC § 124) : pve1, vps-web, vm-docker.
		if m == "pve1" || m == "vps-web" || m == "vm-docker" {
			age := map[string]float64{"pve1": 240, "vps-web": 120, "vm-docker": 360}[m]
			mk("mirador_agent_root_age_seconds", func(int) float64 { return age })
			mk("mirador_agent_root_errors", func(int) float64 { return 0 })
			mk("mirador_agent_root_a_jour", un)
			mk("mirador_agent_root_info", un, "version", "0.6.15")
			if m != "pve1" { // pve1 : déjà plus haut
				mk("ssl_certs_found_total", func(int) float64 { return 3 })
			}
			if m != "vm-docker" {
				mk("node_firewall_input_rules", func(int) float64 { return 14 })
			}
		}
		if m == "vm-docker" {
			mk("node_docker_up", un)
			for j, ct := range []string{"traefik", "postgres", "appli"} {
				mk("node_docker_container_running", un, "name", ct, "project", "site", "state", "running", "restart_policy", "unless-stopped")
				mk("node_docker_container_started_timestamp_seconds", func(int) float64 { return float64(now.Add(-time.Duration(j+1) * 26 * time.Hour).Unix()) }, "name", ct, "project", "site")
				mk("node_docker_container_memory_limit_bytes", func(int) float64 { return 3 << 30 }, "name", ct, "project", "site")
				// Plus gourmands (SPEC § 31) : postgres en tête.
				part := []float64{0.05, 0.35, 0.15}[j]
				mk("node_docker_container_cpu_seconds_total", func(k int) float64 { return float64(k) * 30 * part }, "name", ct, "project", "site")
				mk("node_docker_container_memory_bytes", func(int) float64 { return part * 6 * (1 << 30) }, "name", ct, "project", "site")
			}
			mk("node_docker_container_healthy", func(int) float64 { return 0 }, "name", "appli", "project", "site")
			mk("node_docker_container_healthy", un, "name", "postgres", "project", "site")
			mk("node_docker_container_running", func(int) float64 { return 0 }, "name", "cache", "project", "site", "state", "exited", "restart_policy", "always")
			// Refonte de la page Conteneurs (SPEC § 123) : image, sortie du test
			// de santé, code de sortie, ports, second projet Compose.
			for ct, img := range map[string]string{"traefik": "traefik:v3.1", "postgres": "postgres:16.4", "appli": "ghcr.io/exemple/appli:2.4.1", "cache": "redis:7.2-alpine"} {
				mk("node_docker_container_info", un, "name", ct, "project", "site", "image", img, "image_id", "sha256:ancien")
			}
			mk("node_docker_container_health_info", un, "name", "appli", "project", "site", "sortie", "curl: (7) Failed to connect to localhost port 8080", "code", "7")
			mk("node_docker_container_exit_code", func(int) float64 { return 137 }, "name", "cache", "project", "site")
			mk("node_docker_container_port", un, "name", "traefik", "project", "site", "public", "443", "prive", "443", "proto", "tcp")
			mk("node_docker_container_port", un, "name", "traefik", "project", "site", "public", "80", "prive", "80", "proto", "tcp")
			for j, ct := range []string{"immich-server", "immich-postgres", "immich-redis", "immich-ml"} {
				img := []string{"ghcr.io/immich-app/immich-server:v1.120", "tensorchord/pgvecto-rs:pg16", "redis:7.2-alpine", "ghcr.io/immich-app/immich-machine-learning:v1.120"}[j]
				part := []float64{0.12, 0.04, 0.01, 0.02}[j]
				mk("node_docker_container_running", un, "name", ct, "project", "immich", "state", "running", "restart_policy", "always")
				mk("node_docker_container_healthy", un, "name", ct, "project", "immich")
				mk("node_docker_container_info", un, "name", ct, "project", "immich", "image", img, "image_id", "sha256:ancien")
				mk("node_docker_container_started_timestamp_seconds", func(int) float64 { return float64(now.Add(-time.Duration(j+1) * 31 * time.Hour).Unix()) }, "name", ct, "project", "immich")
				mk("node_docker_container_memory_limit_bytes", func(int) float64 { return 3 << 30 }, "name", ct, "project", "immich")
				mk("node_docker_container_cpu_seconds_total", func(k int) float64 { return float64(k)*30*part + 3*math.Sin(float64(k)/20) + 3 }, "name", ct, "project", "immich")
				mk("node_docker_container_memory_bytes", func(int) float64 { return (part*4 + 0.2) * (1 << 30) }, "name", ct, "project", "immich")
			}
			mk("node_docker_container_restart_count", func(k int) float64 { return float64(k / 300) }, "name", "immich-server", "project", "immich")
			mk("mirador_logs_docker_streams", func(int) float64 { return 3 })
		}
	}
	// Mise à jour en échec (SPEC § 44) : bloc « Réessayer la mise à jour » sur pve1.
	_, _ = s.db.Exec(`UPDATE machines SET version_cible = '0.5.1', maj_echec = '0.5.1 : serveur injoignable après la mise à jour' WHERE nom = 'pve1'`)
	// Agents récents (capacité « surveillance ») ; pve1 valide ses services un par un.
	_, _ = s.db.Exec(`UPDATE machines SET capacites = 'surveillance,elements,verifier'`)
	_, _ = s.db.Exec(`UPDATE machines SET echange_tls = CASE WHEN nom = 'nas-backup' THEN '' WHEN nom = 'vps-web' THEN 'X25519' ELSE 'X25519MLKEM768' END`)
	cleDoubleDemo(ctx, t, s, now)
	_, _ = s.db.Exec(`INSERT INTO reglages(cle, valeur, modifie_le, modifie_par)
		SELECT 'config_agent:machine:' || id, '{"systemd_ignorer":["fwupd-refresh.service"],"systemd_surveiller":["cron.service","nginx.service","ssh.service"],"systemd_validation":true,"ignorer_interfaces":["ens19"],"certificats_ajout":["/etc/nginx/ssl/*.crt"]}', ?, 'demo'
		FROM machines WHERE nom = 'pve1'`, now.Unix())
	// Règle sans mesure (SPEC § 276) : nom de mesure mal écrit.
	if _, err := alertes.Enregistrer(ctx, s.db, []alertes.Regle{{Nom: "MemoireServeurWeb", Groupe: "perso", Expr: `node_memory_MemAvailable{instance="vps-web"} < 1e8`,
		Gravite: alertes.Avertissement, Active: true, Origine: "interface", Intervalle: alertes.Duree(time.Minute)}}, "demo", now); err != nil {
		t.Fatal(err)
	}
	if err := s.alertes.Recharger(ctx); err != nil {
		t.Fatal(err)
	}
	// Conteneur supprimé hier (SPEC § 560) : écrit en premier, la base refuse
	// ensuite ce qui est trop ancien.
	if err := s.met.Ecrire(ctx, []stockage.Serie{{Labels: []stockage.Label{{Nom: "__name__", Valeur: "node_docker_container_running"}, {Nom: "instance", Valeur: "vm-docker"}, {Nom: "job", Valeur: "node"}, {Nom: "name", Valeur: "ancien-blog"}},
		Points: []stockage.Point{{T: now.Add(-23 * time.Hour).UnixMilli(), V: 1}}}}); err != nil {
		t.Fatal(err)
	}
	for _, heure := range demoTrenteJours(now)[29*24:] { // le dernier jour ; les autres : demoHistorique
		if err := s.met.Ecrire(ctx, heure); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.met.Ecrire(ctx, series); err != nil {
		t.Fatal(err)
	}
	// Tâche tombée sur une erreur, repartie toute seule (SPEC § 552).
	func() {
		defer gardien.Rattraper("CrowdSec")
		var m map[string]int
		m["x"] = 1
	}()
	// aProlonger : séries prolongées pendant toute la démo (voir prolongerDemo).
	aProlonger := append([]stockage.Serie(nil), series...)
	_, _ = s.db.Exec(`INSERT INTO machines(nom, statut, cree_le, ip_enrolement) VALUES ('nouvelle-vm', 'en_attente', ?, '198.51.100.20')`, now.Unix())
	_, _ = s.db.Exec(`INSERT INTO alertes(regle, etiquettes, gravite, etat, debut, active_le, resume, valeur_max)
		VALUES ('ServiceEnEchec', '{"alertname":"ServiceEnEchec","instance":"vps-web","name":"nginx.service","severity":"warning"}', 'warning', 'active', ?, ?, 'Service nginx.service en échec sur vps-web', 1)`,
		now.Add(-40*time.Minute).UnixMilli(), now.Add(-35*time.Minute).UnixMilli())
	// Compte créé il y a 3 h : le moteur ouvre l'alerte 3 min après le démarrage
	// (« C'est moi », fin prévue demain, SPEC § 606).
	_, _ = s.db.Exec(`INSERT INTO changements(machine, le, type, detail) VALUES ('nas', ?, 'compte', 'Compte créé : lea')`, now.Add(-3*time.Hour).Unix())
	// Attaques web (SPEC § 382) : la page de l'alerte montre les requêtes.
	if _, err := s.db.Exec(`INSERT INTO alertes(regle, etiquettes, gravite, etat, debut, active_le, resume, valeur_max)
		VALUES ('AttaquesWeb', '{"alertname":"AttaquesWeb","instance":"vps-web","adresse":"198.51.100.77","severity":"info"}', 'info', 'active', ?1, ?1, '242 requêtes d''attaque en une heure sur vps-web depuis 198.51.100.77', 242)`,
		now.Add(-38*time.Minute).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	// Trop de pages d'un coup : l'agent n'a gardé que le nombre (SPEC § 620).
	if _, err := s.db.Exec(`INSERT INTO alertes(regle, etiquettes, gravite, etat, debut, active_le, resume, valeur_max)
		VALUES ('AttaquesWeb', '{"alertname":"AttaquesWeb","instance":"vps-web","adresse":"198.51.100.78","severity":"info"}', 'info', 'active', ?1, ?1, '103 requêtes d''attaque en une heure sur vps-web depuis 198.51.100.78', 103)`,
		now.Add(-36*time.Minute).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	// Panne vue tout de suite par l'agent (SPEC § 98) : nginx de vps-web.
	var idVps int64
	_ = s.db.QueryRow(`SELECT id FROM machines WHERE nom = 'vps-web'`).Scan(&idVps)
	_ = flotte.NoterPanne(ctx, s.db, idVps, now.Add(-40*time.Minute-2*time.Second),
		protocole.EvenementAgent{Type: protocole.EvenementService, Objet: "nginx.service", Texte: "passé en échec"})
	// Coupures d'envoi signalées par l'agent (SPEC § 195) : vps-web.
	_ = flotte.NoterCoupures(ctx, s.db, idVps, []protocole.Coupure{
		{Debut: now.Add(-5 * time.Hour).Unix(), Fin: now.Add(-5*time.Hour + 33*time.Minute).Unix(),
			Causes: []string{protocole.CauseDelai, protocole.CausePasserelle}, HTTP: 502, Echecs: 14},
		{Debut: now.Add(-50 * time.Hour).Unix(), Fin: now.Add(-50*time.Hour + 4*time.Minute).Unix(),
			Causes: []string{protocole.CauseDNS}, Echecs: 3},
	}, now)
	// Tâches suivies (SPEC § 80) : un timer de pve1, la sauvegarde
	// Proxmox, un ping en retard.
	_, _ = s.db.Exec(`INSERT INTO taches(cle, nom, source, machine, periode, marge, gravite, cree_le) VALUES
		('pve1|systemd|sauvegarde-restic', 'sauvegarde-restic', 'systemd', 'pve1', 0, 3600, 'warning', ?),
		('pve1|pve|vzdump', 'vzdump', 'pve', 'pve1', 86400, 7200, 'critical', ?)`, now.Add(-48*time.Hour).Unix(), now.Add(-48*time.Hour).Unix())
	_, _ = s.db.Exec(`UPDATE taches SET libelle = 'Sauvegardes des VM (nuit)' WHERE cle = 'pve1|pve|vzdump'`)
	// Direct (SPEC § 97) : pve1 sait faire le direct ; tant qu'une page la
	// regarde, la démo envoie un relevé par seconde, comme le ferait l'agent.
	_, _ = s.db.Exec(`UPDATE machines SET capacites = 'surveillance,elements,proxmox,checks,reessai,direct,verifier' WHERE nom = 'pve1'`)
	// Bande passante en direct (30/11) : les autres machines aussi (sauf
	// nas-backup : « agent à mettre à jour »), relevé « réseau seulement »
	// quand seule la page Bande passante regarde.
	_, _ = s.db.Exec(`UPDATE machines SET capacites = capacites || ',direct' WHERE nom IN ('srv-test', 'vps-web', 'vm-docker') OR nom LIKE 'srv-%'`)
	var idPve1 int64
	_ = s.db.QueryRow(`SELECT id FROM machines WHERE nom = 'pve1'`).Scan(&idPve1)
	autresDirect := map[int64]float64{}
	_, _ = s.db.Exec(`UPDATE machines SET version_agent = '0.52.0' WHERE nom = 'vm-docker'`)
	var idDocker int64
	_ = s.db.QueryRow(`SELECT id FROM machines WHERE nom = 'vm-docker'`).Scan(&idDocker)
	if rows, err := s.db.Query(`SELECT id FROM machines WHERE capacites LIKE '%direct%' AND nom != 'pve1'`); err == nil {
		for i := 1.0; rows.Next(); i++ {
			var id int64
			_ = rows.Scan(&id)
			autresDirect[id] = i
		}
		rows.Close()
	}
	go func() {
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for k := 0; ; k++ {
			<-t.C
			for id, i := range autresDirect {
				if s.direct.Reste(id) > 0 {
					f := float64(k) + 7*i
					var cts []protocole.ConteneurDirect
					if id == idDocker && protocole.LireModeConteneurs(s.direct.Mode(id)) {
						for j, n := range []string{"appli", "postgres", "traefik", "immich-ml", "immich-server"} {
							g := float64(j + 1)
							cts = append(cts, protocole.ConteneurDirect{Nom: n, CPU: 14 + 13*math.Sin(f/(1+g)), Memoire: (600 + 250*math.Sin(f/(6+g))) * (1 << 20)})
						}
					}
					s.direct.Recevoir(id, protocole.Direct{T: time.Now().UnixMilli(), Reseau: true, Conteneurs: cts,
						NetRecu: (6 + 5*math.Sin(f/(3+i))) * 1e6 / i, NetEnvoye: (1.5 + math.Sin(f/5)) * 1e6 / i})
				}
			}
			if s.direct.Reste(idPve1) == 0 {
				continue
			}
			f := float64(k)
			s.direct.Recevoir(idPve1, protocole.Direct{T: time.Now().UnixMilli(), CPU: 30 + 12*math.Sin(f/4) + 5*math.Sin(f*1.3),
				Coeurs: 8, Charge: 2.9 + 0.3*math.Sin(f/9), MemUtilisee: (19.5 + 0.4*math.Sin(f/15)) * (1 << 30), MemTotale: 32 << 30,
				NetRecu: (40 + 10*math.Sin(f/2)) * (1 << 20), NetEnvoye: 3.1 * (1 << 20), DisqueLu: (110 + 40*math.Sin(f/3)) * (1 << 20), DisqueEcrit: 18 << 20,
				Processus: []protocole.ProcessusDirect{
					{PID: 41237, Nom: "vzdump", Utilisateur: "root", CPU: 80 + 8*math.Sin(f/3), Memoire: 1.2 * (1 << 30)},
					{PID: 2210, Nom: "kvm", Utilisateur: "root", CPU: 41 + 6*math.Sin(f/5), Memoire: 8.1 * (1 << 30), Groupe: "VM 102"},
					{PID: 41240, Nom: "zstd", Utilisateur: "root", CPU: 30, Memoire: 96 << 20},
					{PID: 1984, Nom: "kvm", Utilisateur: "root", CPU: 12, Memoire: 4 << 30, Groupe: "VM 101"},
					{PID: 3121, Nom: "lxc-start", Utilisateur: "root", CPU: 3.5, Memoire: 220 << 20, Groupe: "CT 200"},
					{PID: 1012, Nom: "pmxcfs", Utilisateur: "root", CPU: 2, Memoire: 64 << 20},
					{PID: 1630, Nom: "pvestatd", Utilisateur: "root", CPU: 1.2, Memoire: 110 << 20},
					{PID: 880, Nom: "systemd-journal", Utilisateur: "root", CPU: 0.4, Memoire: 48 << 20},
				}})
		}
	}()
	// Historique (SPEC § 95) : 9 nuits de sauvegarde (une en échec ; la VM
	// 102 faisait 6,5 Gio : « taille en baisse »), restic d'habitude en
	// 10 min (42 min la dernière fois : « durée anormale »).
	for j := 1; j <= 9; j++ {
		f := now.Add(-6*time.Hour - time.Duration(j)*24*time.Hour)
		code := 0
		if j == 4 {
			code = 1
		}
		_, _ = s.db.Exec(`INSERT INTO taches_executions(cle, fin, debut, code, octets, vms) VALUES ('pve1|pve|vzdump', ?, ?, ?, ?, ?)`,
			f.Unix(), f.Add(-24*time.Minute).Unix(), code, 14.6*(1<<30), `{"101":4294967296,"102":6979321856,"200":644245094,"201":1288490188}`)
		r := now.Add(-5*time.Hour - time.Duration(j)*24*time.Hour)
		_, _ = s.db.Exec(`INSERT INTO taches_executions(cle, fin, debut, code) VALUES ('pve1|systemd|sauvegarde-restic', ?, ?, 0)`,
			r.Unix(), r.Add(-time.Duration(9+j%3)*time.Minute).Unix())
		p := now.Add(-49*time.Hour - time.Duration(j)*24*time.Hour)
		_, _ = s.db.Exec(`INSERT INTO taches_executions(cle, fin, debut, code) VALUES ('ping|demo', ?, ?, 0)`, p.Unix(), p.Add(-time.Hour).Unix())
	}
	_, _ = s.db.Exec(`INSERT INTO taches_executions(cle, fin, debut, code) VALUES ('pve1|systemd|sauvegarde-restic', ?, ?, 0)`, now.Add(-5*time.Hour).Unix(), now.Add(-5*time.Hour-42*time.Minute).Unix())
	_, _ = s.db.Exec(`INSERT INTO taches(cle, nom, source, machine, periode, marge, gravite, jeton, cree_le, debut, fin, code) VALUES
		('ping|demo', 'Sauvegarde NAS (Hyper Backup)', 'ping', 'nas-backup', 86400, 3600, 'warning', 'x', ?, ?, ?, 0)`,
		now.Add(-10*24*time.Hour).Unix(), now.Add(-50*time.Hour).Unix(), now.Add(-49*time.Hour).Unix())
	// Disque chaud (règle d'un modèle, seuil par machine) : grande courbe
	// avec axes et seuil sur la page de l'alerte (retour du 19/11).
	_, _ = s.db.Exec(`INSERT INTO alertes(regle, etiquettes, gravite, etat, debut, active_le, resume, valeur_max)
		VALUES ('PhysiqueDisqueChaud', '{"alertname":"PhysiqueDisqueChaud","instance":"pve1","job":"integrations/unix","device":"nvme0","temperature_type":"current","severity":"warning"}', 'warning', 'active', ?, ?, 'Disque nvme0 à 60 °C sur pve1', 60)`,
		now.Add(-30*time.Minute).UnixMilli(), now.Add(-10*time.Minute).UnixMilli())
	// Alertes aux noms techniques variés : libellés lisibles (SPEC § 73).
	for i, x := range [][4]string{
		{"MiseAJourAgentEchouee", "pve1", "warning", "La mise à jour de l'agent a échoué sur pve1"},
		{"SondeEnEchec", "nas-backup", "critical", "Sonde nas-backup ping en échec"},
		{"OpnsenseCpuEleve", "vm-docker", "warning", "CPU à 92 % sur le pare-feu"},
		{"AgentMuet", "srv-test", "critical", "srv-test ne remonte plus de métriques"},
		{"ProcesseurPrisParHebergeur", "vm-docker", "warning", "38 % du processeur de vm-docker pris par l'hébergeur"},
	} {
		_, _ = s.db.Exec(`INSERT INTO alertes(regle, etiquettes, gravite, etat, debut, active_le, resume, valeur_max)
			VALUES (?, ?, ?, 'active', ?, ?, ?, 1)`, x[0], `{"alertname":"`+x[0]+`","instance":"`+x[1]+`","severity":"`+x[2]+`"}`, x[2],
			now.Add(-time.Duration(20+i*15)*time.Minute).UnixMilli(), now.Add(-time.Duration(18+i*15)*time.Minute).UnixMilli(), x[3])
	}
	// Collecteur du LAN, certificat du syslog en cours (avancement, SPEC § 32) ;
	// compte DNS fictif (jamais utilisé : la démarche est simulée).
	_ = certsyslog.DefinirReglages(ctx, s.db, s.cle, certsyslog.Saisie{Fournisseur: "desec", Domaine: "exemple.org",
		Identifiants: map[string]string{"jeton": "jeton-de-demo"}}, "demo", now)
	_, _ = s.db.Exec(`INSERT INTO machines(nom, statut, type, site, cree_le, vu_le, version_agent) VALUES ('collecteur-lan', 'approuvee', 'collecteur', 'maison', ?, ?, '0.3.0'),
		('collecteur-bureau', 'approuvee', 'collecteur', 'bureau', ?, ?, '0.3.0')`, now.Unix()-3600, now.Unix(), now.Unix()-3600, now.Unix())
	// Machine sans site (SPEC § 60) : on choisit le site du ping.
	_, _ = s.db.Exec(`INSERT INTO machines(nom, statut, cree_le, vu_le, version_agent, architecture) VALUES ('portable', 'approuvee', ?, ?, '0.5.0', 'amd64')`,
		now.Unix()-3600, now.Unix())
	// Équipements relevés par le collecteur (onglet « Collecte », SPEC § 119) :
	// NAS en SNMP, pare-feu en syslog, contrôleur UniFi ; secrets factices.
	_, _ = s.db.Exec(`INSERT INTO machines(nom, statut, site, env, cree_le, vu_le) VALUES ('nas', 'approuvee', 'maison', 'stockage', ?, ?),
		('fw', 'approuvee', 'maison', 'reseau', ?, ?), ('unifi', 'approuvee', 'maison', 'reseau', ?, ?), ('dhcp1', 'approuvee', 'maison', 'reseau', ?, ?)`,
		now.Unix()-3600, now.Unix()-12, now.Unix()-3600, now.Unix()-1, now.Unix()-3600, now.Unix()-28, now.Unix()-3600, now.Unix()-40)
	_, _ = s.db.Exec(`INSERT INTO machines(nom, statut, site, env, cree_le, vu_le) VALUES ('ups-baie', 'approuvee', 'maison', 'reseau', ?, ?)`, now.Unix()-3600, now.Unix()-20)
	// Serveur Veeam lu par son API (SPEC § 257).
	_, _ = s.db.Exec(`INSERT INTO machines(nom, statut, site, env, cree_le, vu_le) VALUES ('vbr', 'approuvee', 'maison', 'stockage', ?, ?)`, now.Unix()-3600, now.Unix()-30)
	_, _ = s.db.Exec(`INSERT INTO equipements_collecteur(machine_id, collecteur_id, rattache_le, rattache_par)
		SELECT e.id, c.id, ?, 'demo' FROM machines e, machines c WHERE e.nom IN ('nas', 'fw', 'unifi', 'dhcp1', 'vbr', 'ups-baie') AND c.nom = 'collecteur-lan'`, now.Unix())
	_, _ = s.db.Exec(`INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) SELECT 'config_agent:machine:' || id,
		'{"collecteur":{"syslog":{"ecoute":"192.168.1.10:6515","nom_certificat":"syslog.lan.exemple.org","emetteurs":[{"adresse":"192.168.1.254","machine":"fw"},{"adresse":"192.168.1.7","machine":"nas"}]},
		"snmp":[{"machine":"nas","adresse":"192.168.1.7","prereglage":"synology","utilisateur":"srvhome","auth":"SHA","mot_de_passe":"chiffre:v1:demo","chiffrement":"AES","cle_chiffrement":"chiffre:v1:demo","intervalle":"30s"},
			{"machine":"ups-baie","adresse":"192.168.1.9","prereglage":"onduleur","version":"2c","communaute":"chiffre:v1:demo","intervalle":"1m"}],
		"sondes":[{"machine":"nas","adresse":"nas.lan:5001"},{"machine":"fw","adresse":"fw.lan:10443"}],
		"unifi":{"machine":"unifi","adresse":"https://unifi.lan:11443","utilisateur":"lecture","mot_de_passe":"chiffre:v1:demo","empreinte":"79f8a78b0c1d2e3f405162738495a6b7c8d9e0f1a2b3c4d5e6f708192a3b1deb"},
		"leazone":{"machine":"dhcp1","adresse":"https://192.168.1.53","jeton":"chiffre:v1:demo","intervalle":"5m"},
		"sauvegardes_api":[{"machine":"vbr","logiciel":"veeam","adresse":"https://192.168.1.40:9419","utilisateur":"LAB\\mirador","mot_de_passe":"chiffre:v1:demo"},
			{"machine":"nas","logiciel":"synology","adresse":"https://192.168.1.7:5001","utilisateur":"mirador","mot_de_passe":"chiffre:v1:demo","cle_2fa":"chiffre:v1:demo"}]}}', ?, 'demo' FROM machines WHERE nom = 'collecteur-lan'`, now.Unix())
	var collecte []stockage.Serie
	serie := func(val func(k int) float64, etq ...string) {
		sr := stockage.Serie{}
		for j := 0; j+1 < len(etq); j += 2 {
			sr.Labels = append(sr.Labels, stockage.Label{Nom: etq[j], Valeur: etq[j+1]})
		}
		for k := 120; k >= 0; k-- {
			sr.Points = append(sr.Points, stockage.Point{T: now.Add(time.Duration(-k) * time.Minute).UnixMilli(), V: val(k)})
		}
		collecte = append(collecte, sr)
	}
	un := func(int) float64 { return 1 }
	serie(un, "__name__", "up", "instance", "nas", "job", "snmp")
	serie(un, "__name__", "up", "instance", "unifi", "job", "unifi")
	serie(un, "__name__", "up", "instance", "dhcp1", "job", "leazone")
	// Veeam (SPEC § 257) : deux travaux (un en échec) et un dépôt.
	veeam := func(val func(int) float64, etq ...string) {
		serie(val, append([]string{"instance", "vbr", "job", "sauvegardes_api", "logiciel", "veeam"}, etq...)...)
	}
	veeam(un, "__name__", "up")
	veeam(un, "__name__", "mirador_sauvapi_info", "version", "12.3.1.1139")
	veeam(func(int) float64 { return 2 }, "__name__", "mirador_sauvapi_travaux")
	veeam(func(int) float64 { return 8 << 40 }, "__name__", "mirador_depot_octets", "depot", "Depot NAS", "type", "total")
	veeam(func(k int) float64 { return 2.1*(1<<40) - float64(k)*(30<<20) }, "__name__", "mirador_depot_octets", "depot", "Depot NAS", "type", "libre")
	veeam(un, "__name__", "mirador_depot_en_ligne", "depot", "Depot NAS")
	for _, x := range []struct {
		nom, msg string
		il       time.Duration
		code     int
	}{{"Sauvegarde VM prod", "", 9 * time.Hour, 0}, {"Copie hors site", "Error: Failed to connect to the S3 bucket (timeout)", 7 * time.Hour, 1}} {
		fin := float64(now.Add(-x.il).Unix())
		veeam(func(int) float64 { return fin }, "__name__", "mirador_tache_fin_timestamp_seconds", "source", "veeam", "tache", x.nom)
		veeam(func(int) float64 { return fin - 2400 }, "__name__", "mirador_tache_debut_timestamp_seconds", "source", "veeam", "tache", x.nom)
		c := float64(x.code)
		veeam(func(int) float64 { return c }, "__name__", "mirador_tache_code", "source", "veeam", "tache", x.nom)
		veeam(un, "__name__", "mirador_tache_info", "source", "veeam", "tache", x.nom, "stockage", "Depot NAS", "planning", "", "commentaire", "VSphereBackup")
		if x.msg != "" {
			veeam(un, "__name__", "mirador_tache_message", "source", "veeam", "tache", x.nom, "message", x.msg)
		}
	}
	// NAS Synology (SPEC § 628) : Hyper Backup (une en échec) et Active Backup.
	syno := func(val func(int) float64, etq ...string) {
		serie(val, append([]string{"instance", "nas", "job", "sauvegardes_api", "logiciel", "synology"}, etq...)...)
	}
	syno(un, "__name__", "up")
	syno(un, "__name__", "mirador_sauvapi_info", "version", "DS920+ · DSM 7.2.2-72806 Update 3")
	syno(func(int) float64 { return 4 }, "__name__", "mirador_sauvapi_travaux")
	for _, x := range []struct {
		source, nom, msg string
		il, duree        time.Duration
		code             int
		resume           [][2]string
	}{{"hyperbackup", "Photos vers le nuage", "", 8 * time.Hour, 42 * time.Minute, 0, [][2]string{{"Versions gardées", "14"}}},
		{"hyperbackup", "Documents vers le NAS distant", "Sauvegarde annulée", 7 * time.Hour, 3 * time.Minute, 1, [][2]string{{"Versions gardées", "30"}}},
		{"activebackup", "Postes du bureau", "", 5 * time.Hour, 18 * time.Minute, 0, [][2]string{{"Machines réussies", "5"}, {"Envoyé", "8.7 GiB"}}},
		{"activebackup", "Serveurs Hyper-V", "Faite en partie : des données manquent", 4 * time.Hour, 65 * time.Minute, 2, [][2]string{{"Machines réussies", "2"}, {"Erreurs", "1"}, {"Envoyé", "41.2 GiB"}}}} {
		e := func(val float64, nom string, plus ...string) {
			syno(func(int) float64 { return val }, append([]string{"__name__", nom, "source", x.source, "tache", x.nom}, plus...)...)
		}
		fin := float64(now.Add(-x.il).Unix())
		e(fin, "mirador_tache_fin_timestamp_seconds")
		e(fin-x.duree.Seconds(), "mirador_tache_debut_timestamp_seconds")
		e(float64(x.code), "mirador_tache_code")
		e(fin+86400, "mirador_tache_prochaine_timestamp_seconds")
		e(1, "mirador_tache_info", "stockage", "", "planning", "", "commentaire", "")
		for i, r := range x.resume {
			e(1, "mirador_tache_resume", "rang", strconv.Itoa(i+1), "nom", r[0], "valeur", r[1])
		}
		if x.msg != "" {
			e(1, "mirador_tache_message", "message", x.msg)
		}
	}
	_, _ = s.db.Exec(`INSERT INTO taches(cle, nom, source, machine, periode, marge, gravite, cree_le) VALUES
		('nas|hyperbackup|Photos vers le nuage', 'Photos vers le nuage', 'hyperbackup', 'nas', 86400, 7200, 'warning', ?1),
		('nas|activebackup|Serveurs Hyper-V', 'Serveurs Hyper-V', 'activebackup', 'nas', 86400, 7200, 'warning', ?1)`, now.Add(-72*time.Hour).Unix())
	// Webhooks entrants (SPEC § 256) : Uptime Kuma avec une sonde en panne,
	// HetrixTools sans rien reçu.
	if id, _, err := entrants.Creer(ctx, s.db, entrants.Webhook{Nom: "Uptime Kuma", Format: entrants.FormatUptimeKuma, Gravite: "critical",
		FinAuto: time.Hour, Actif: true}, "demo", now.Add(-48*time.Hour)); err == nil {
		w, _ := entrants.Lire(ctx, s.db, id)
		for i, corps := range []string{
			`{"heartbeat":{"status":1,"msg":"200 - OK"},"monitor":{"id":3,"name":"fw · interface web"},"msg":"[fw · interface web] [✅ Up] 200 - OK"}`,
			`{"heartbeat":{"status":0,"msg":"timeout of 48000ms exceeded"},"monitor":{"id":4,"name":"nas · HTTPS"},"msg":"[nas · HTTPS] [🔴 Down] timeout"}`,
		} {
			if ms, err := entrants.Decoder(entrants.FormatUptimeKuma, []byte(corps)); err == nil {
				_, _, _ = entrants.Appliquer(ctx, s.db, w, ms, now.Add(time.Duration(i-2)*20*time.Minute), nil)
			}
		}
	}
	_, _, _ = entrants.Creer(ctx, s.db, entrants.Webhook{Nom: "HetrixTools", Format: entrants.FormatHetrixTools, Gravite: "warning",
		FinAuto: time.Hour, Actif: true}, "demo", now.Add(-time.Hour))
	for _, x := range []struct {
		inst, path string
		jours      int
	}{{"nas", "nas.lan:5001", 61}, {"fw", "fw.lan:10443", 89}} {
		fin := float64(now.Add(time.Duration(x.jours)*24*time.Hour + time.Hour).Unix())
		serie(func(int) float64 { return fin }, "__name__", "ssl_cert_not_after_timestamp_seconds", "instance", x.inst, "job", "certs", "path", x.path)
		serie(un, "__name__", "probe_success", "instance", x.inst, "job", "certs", "path", x.path)
	}
	serie(func(k int) float64 { return float64((120 - k) * 21) }, "__name__", "mirador_collecteur_syslog_lignes_total", "equipement", "fw", "instance", "collecteur-lan")
	serie(func(k int) float64 { return float64((120 - k) * 3) }, "__name__", "mirador_collecteur_syslog_lignes_total", "equipement", "nas", "instance", "collecteur-lan")
	serie(func(int) float64 { return 0 }, "__name__", "mirador_collecteur_syslog_refus_total", "instance", "collecteur-lan", "motif", "emetteur")
	serie(func(k int) float64 { return float64((120 - k) * 9) }, "__name__", "mirador_collecteur_flux_bloques_total", "instance", "collecteur-lan")
	serie(un, "__name__", "pf_entries", "instance", "fw", "job", "telegraf")
	// Jauges des équipements et du collecteur (retour du 22/11) : node_* du
	// collecteur, Telegraf de fw, SNMP du NAS.
	cst := func(v float64) func(int) float64 { return func(int) float64 { return v } }
	serie(func(k int) float64 { return float64(120-k) * 60 * 0.92 }, "__name__", "node_cpu_seconds_total", "cpu", "0", "mode", "idle", "instance", "collecteur-lan", "job", "mirador-collector")
	serie(func(k int) float64 { return float64(120-k)*60*0.05 + 5*math.Sin(float64(k)/9) }, "__name__", "node_cpu_seconds_total", "cpu", "0", "mode", "user", "instance", "collecteur-lan", "job", "mirador-collector")
	serie(func(k int) float64 { return float64(120-k) * 60 * 0.02 }, "__name__", "node_cpu_seconds_total", "cpu", "0", "mode", "system", "instance", "collecteur-lan", "job", "mirador-collector")
	serie(func(k int) float64 { return 0.15 + 0.08*math.Sin(float64(k)/12) }, "__name__", "node_load5", "instance", "collecteur-lan", "job", "mirador-collector")
	serie(func(k int) float64 { return float64(120-k)*60*180e3 + 2e6*math.Sin(float64(k)/7) }, "__name__", "node_network_receive_bytes_total", "device", "eth0", "instance", "collecteur-lan", "job", "mirador-collector")
	serie(func(k int) float64 { return float64(120-k) * 60 * 25e3 }, "__name__", "node_network_transmit_bytes_total", "device", "eth0", "instance", "collecteur-lan", "job", "mirador-collector")
	serie(cst(2<<30), "__name__", "node_memory_MemTotal_bytes", "instance", "collecteur-lan", "job", "mirador-collector")
	serie(cst(1.38*(1<<30)), "__name__", "node_memory_MemAvailable_bytes", "instance", "collecteur-lan", "job", "mirador-collector")
	serie(cst(16<<30), "__name__", "node_filesystem_size_bytes", "instance", "collecteur-lan", "job", "mirador-collector", "fstype", "ext4", "mountpoint", "/", "device", "/dev/sda1")
	serie(cst(11<<30), "__name__", "node_filesystem_avail_bytes", "instance", "collecteur-lan", "job", "mirador-collector", "fstype", "ext4", "mountpoint", "/", "device", "/dev/sda1")
	serie(cst(88), "__name__", "cpu_usage_idle", "cpu", "cpu-total", "instance", "fw", "host", "OPNsense.lan")
	serie(cst(41), "__name__", "mem_used_percent", "instance", "fw", "host", "OPNsense.lan")
	serie(cst(18), "__name__", "disk_used_percent", "fstype", "zfs", "path", "/", "instance", "fw", "host", "OPNsense.lan")
	serie(cst(93), "__name__", "ssCpuIdle", "instance", "nas", "job", "snmp")
	serie(cst(4e6), "__name__", "memTotalReal", "instance", "nas", "job", "snmp")
	serie(cst(1e6), "__name__", "memAvailReal", "instance", "nas", "job", "snmp")
	serie(cst(3e5), "__name__", "memBuffer", "instance", "nas", "job", "snmp")
	serie(cst(1.5e6), "__name__", "memCached", "instance", "nas", "job", "snmp")
	serie(cst(5.2e9), "__name__", "raidFreeSize", "instance", "nas", "job", "snmp", "raidName", "Volume 1")
	serie(cst(1e10), "__name__", "raidTotalSize", "instance", "nas", "job", "snmp", "raidName", "Volume 1")
	serie(un, "__name__", "mirador_adresse_info", "adresse", "192.168.1.10", "instance", "collecteur-lan", "interface", "eth0", "principale", "1")
	serie(un, "__name__", "mirador_adresse_info", "adresse", "10.0.50.2", "instance", "collecteur-lan", "interface", "eth1", "principale", "0")
	// Schéma réseau, vue physique (SPEC § 214.6 et § 254) : switch relevé en
	// SNMP par le collecteur, voisins LLDP, VLAN des ports (Q-BRIDGE).
	_, _ = s.db.Exec(`INSERT INTO machines(nom, statut, site, env, cree_le, vu_le) VALUES ('sw-coeur', 'approuvee', 'maison', 'reseau', ?, ?)`, now.Unix()-3600, now.Unix()-20)
	_, _ = s.db.Exec(`INSERT INTO equipements_collecteur(machine_id, collecteur_id, rattache_le, rattache_par)
		SELECT e.id, c.id, ?, 'demo' FROM machines e, machines c WHERE e.nom = 'sw-coeur' AND c.nom = 'collecteur-lan'`, now.Unix())
	_, _ = s.db.Exec(`UPDATE machines SET vu_le = ? WHERE nom = 'nas-backup'`, now.Add(-2*time.Hour).Unix()) // muette : rouge pointillé
	sw := func(nom string, val func(k int) float64, etq ...string) {
		serie(val, append([]string{"__name__", nom, "instance", "sw-coeur", "job", "snmp"}, etq...)...)
	}
	sw("up", un)
	sw("mirador_topo_equipement_info", un, "chassis", "24:5a:4c:00:00:01", "nom", "sw-coeur", "description", "USW-Pro-16")
	vitesses := map[int]float64{1: 2500, 2: 2500, 3: 1000, 4: 100, 7: 1000, 8: 1000, 17: 10000}
	pvid := map[int]int{1: 1, 2: 10, 3: 10, 4: 30, 5: 10, 6: 10, 7: 1, 8: 1, 17: 1}
	for i := 1; i <= 18; i++ {
		n := strconv.Itoa(i)
		sw("mirador_topo_port_info", un, "ifIndex", n, "ifName", "Port "+n, "alias", "", "type", "6", "mac", fmt.Sprintf("24:5a:4c:00:01:%02x", i))
		sw("ifHighSpeed", cst(vitesses[i]), "ifIndex", n)
		etat := 2.0
		if vitesses[i] > 0 && i != 3 { // port 3 : nas-backup éteint
			etat = 1
		}
		sw("ifOperStatus", cst(etat), "ifIndex", n)
		if v := pvid[i]; v > 0 {
			sw("mirador_topo_port_vlan", un, "ifIndex", n, "ifName", "Port "+n, "vlan", strconv.Itoa(v))
		}
		if i == 1 || i == 7 || i == 8 || i == 17 {
			sw("mirador_topo_port_tagues", cst(3), "ifIndex", n, "ifName", "Port "+n)
		}
	}
	for _, v := range []struct {
		port, nom, chassis, portV, adresse string
		caps                               float64
	}{{"17", "fw", "fw", "igb1", "192.168.1.254", 2}, {"1", "pve1", "bc:24:11:00:00:01", "enp3s0", "", 16}, {"2", "nas", "00:11:32:00:00:07", "eth0", "", 16},
		{"3", "nas-backup", "bc:24:11:00:00:05", "eth0", "", 16}, {"4", "imprimante", "00:1b:a9:00:00:30", "lan", "", 16},
		{"7", "sw-salon", "24:5a:4c:00:00:02", "Port 1", "", 1}, {"8", "ap-bureau", "24:5a:4c:00:00:03", "eth0", "", 4}} {
		sw("mirador_topo_voisin_info", cst(v.caps), "source", "lldp", "ifIndex", v.port, "ifName", "Port "+v.port, "chassis", v.chassis,
			"port", v.portV, "port_desc", "", "nom", v.nom, "adresse", v.adresse)
	}
	_ = s.met.Ecrire(ctx, collecte)
	aProlonger = append(aProlonger, collecte...)
	_, _ = s.db.Exec(`INSERT INTO certificats_syslog(machine_id, csr, csr_recue_le, etape, etape_le, etape_jusqua)
		SELECT id, 'demande', ?, 'propagation', ?, ? FROM machines WHERE nom = 'collecteur-lan'`, now.Add(-2*time.Minute).Unix(), now.Add(-30*time.Second).Unix(), now.Add(30*time.Second).Unix())
	// Coupure passée du site « maison » (SPEC § 39) : page Alertes › Coupures.
	for i, m := range []string{"srv-test", "pve1"} {
		_, _ = s.db.Exec(`INSERT INTO alertes(regle, etiquettes, gravite, etat, debut, active_le, fin, resume, valeur_max)
			VALUES ('AgentMuet', ?, 'critical', 'resolue', ?, ?, ?, ?, 1)`, `{"alertname":"AgentMuet","instance":"`+m+`","severity":"critical"}`,
			now.Add(-5*time.Hour).UnixMilli(), now.Add(-5*time.Hour+time.Duration(i)*20*time.Second).UnixMilli(),
			now.Add(-4*time.Hour-30*time.Minute+time.Duration(i)*15*time.Second).UnixMilli(), m+" ne remonte plus de métriques")
	}
	// Coupure de courant du même site (SPEC § 436).
	_, _ = s.db.Exec(`INSERT INTO alertes(regle, etiquettes, gravite, etat, debut, active_le, fin, resume, valeur_max)
		VALUES ('NasOnduleurSurBatterie', '{"alertname":"NasOnduleurSurBatterie","instance":"srv-test","severity":"critical"}', 'critical', 'resolue', ?, ?, ?, 'Onduleur sur batterie', 1)`,
		now.Add(-5*time.Hour-2*time.Minute).UnixMilli(), now.Add(-5*time.Hour-time.Minute).UnixMilli(), now.Add(-4*time.Hour-31*time.Minute).UnixMilli())
	// Alerte passée et changement sur pve1 : bandes et traits des courbes (SPEC § 31).
	_, _ = s.db.Exec(`INSERT INTO alertes(regle, etiquettes, gravite, etat, debut, active_le, fin, resume, valeur_max)
		VALUES ('ChargeElevee', '{"alertname":"ChargeElevee","instance":"pve1","severity":"warning"}', 'warning', 'resolue', ?, ?, ?, 'Charge élevée sur pve1', 4)`,
		now.Add(-4*time.Hour).UnixMilli(), now.Add(-4*time.Hour).UnixMilli(), now.Add(-3*time.Hour).UnixMilli())
	// Carnet d'interventions (SPEC § 498).
	for _, x := range []struct {
		il    time.Duration
		texte string
	}{{3 * time.Hour, "Barrette de mémoire ajoutée (32 Go)"}, {50 * time.Hour, "Ventilateur du boîtier remplacé, poussière retirée"}, {40 * 24 * time.Hour, "Passage au noyau suivant, redémarrage à la main"}} {
		if err := flotte.NoterIntervention(ctx, s.db, "pve1", x.texte, now.Add(-x.il), "web:admin", now); err != nil {
			t.Error(err)
		}
	}
	// Échéances à la main et dossier de reprise (SPEC § 500 et 502).
	for _, e := range []flotte.EcheancePerso{
		{Nom: "Contrat fibre du bureau", Genre: "contrat", Date: now.AddDate(0, 0, 21).Format(time.DateOnly), Rappel: 60, Note: "client 004217, résilier un mois avant", Auto: true},
		{Nom: "Licence de l'antivirus", Genre: "licence", Date: now.AddDate(0, 0, 5).Format(time.DateOnly), Rappel: 30, Note: "25 postes"},
		{Nom: "Abonnement Proxmox", Genre: "abonnement", Date: now.AddDate(0, 5, 0).Format(time.DateOnly), Rappel: 30},
		{Nom: "Contrôle des extincteurs de la salle", Genre: "autre", Date: now.AddDate(0, 0, -3).Format(time.DateOnly), Rappel: -1}} {
		if err := flotte.EcrireEcheancePerso(ctx, s.db, e, "web:admin", now); err != nil {
			t.Error(err)
		}
	}
	_, _ = s.db.Exec(`INSERT OR REPLACE INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES ('reprise', ?, ?, 'web:admin')`,
		`{"consignes":"Clé de la salle : accueil, armoire 2.\nAttendre 5 minutes après le retour du courant.\nCoffre des mots de passe : clé USB dans l'enveloppe rouge."}`, now.Unix())
	if err := flotte.DefinirNotes(ctx, s.db, "pve1", "Démarrer en premier. Onduleur du bas.", "web:admin", now); err != nil {
		t.Error(err)
	}
	// Copie hors du site (SPEC § 497) : un second PBS à Lyon.
	_, _ = s.db.Exec(`UPDATE machines SET site = 'lyon' WHERE nom = 'vps-web'`)
	_, _ = s.db.Exec(`INSERT INTO audit(le, qui, action, objet) SELECT ?, 'web:admin', 'config_agent', 'machine:' || id FROM machines WHERE nom = 'pve1'`,
		now.Add(-2*time.Hour).Unix())
	// Mises à jour système (SPEC § 233) : dates « en attente depuis ».
	_ = (&paquets.Suivi{DB: s.db, Lecteur: alertes.NouveauLecteur(s.met.Requetes(), slog.New(slog.DiscardHandler)),
		Machines: s.machinesApprouveesErr}).Tour(ctx, now)
	_, _ = s.db.Exec(`UPDATE paquets_attente SET premier_vu = ?, au_moins = 0 WHERE paquet = 'openssl'`, now.Add(-12*24*time.Hour).Unix())
	_, _ = s.db.Exec(`UPDATE paquets_attente SET premier_vu = ?, au_moins = 0 WHERE paquet = 'curl'`, now.Add(-5*24*time.Hour).Unix())
	// Sondes (SPEC § 48) : une depuis le serveur (sans réseau ici : en
	// échec), une depuis le collecteur, et des résultats simulés.
	_ = flotte.EnregistrerSondes(ctx, s.db, []essais.Sonde{
		{Nom: "Nextcloud", Type: essais.HTTP, Cible: "https://cloud.exemple.invalid/status.php", Depuis: essais.ServeurLocal, Code: 200, Contenu: "installed"},
		{Nom: "Home Assistant", Type: essais.HTTP, Cible: "https://ha.lan:8123/api/", Depuis: "collecteur-lan", NonVerifie: true, Machine: "vm-docker",
			ChampJSON: "message", ValeurJSON: "API running.", Certificat: 14},
		{Nom: "DNS interne", Type: essais.DNS, Cible: "192.168.1.2", Question: "nas.lan", Depuis: "collecteur-lan"},
		{Nom: "Internet 1", Type: essais.Ping, Cible: "1.1.1.1", Depuis: "collecteur-lan"},
		{Nom: "Internet 2", Type: essais.Ping, Cible: "9.9.9.9", Depuis: "collecteur-lan"},
	}, "demo", now)
	// Beaucoup de sondes (retour du 12/12) : une quarantaine, noms par
	// défaut (« SSH - pve1 », « HTTPS 8006 - pve1 ») : page rangée par machine.
	var parc []essais.Sonde
	for i, m := range []string{"srv-test", "pve1", "vps-web", "nas-backup", "vm-docker"} {
		ip := fmt.Sprintf("192.168.1.%d", 10+i)
		parc = append(parc, essais.Sonde{Nom: "PING - " + m, Type: essais.Ping, Cible: ip, Depuis: "collecteur-lan", Machine: m},
			essais.Sonde{Nom: "SSH - " + m, Type: essais.TCP, Cible: ip + ":22", Depuis: "collecteur-lan", Machine: m})
		for p := range 5 {
			parc = append(parc, essais.Sonde{Nom: fmt.Sprintf("TCP %d - %s", 9100+p, m), Type: essais.TCP, Cible: fmt.Sprintf("%s:%d", ip, 9100+p), Depuis: "collecteur-lan", Machine: m})
		}
	}
	for p := range 4 {
		parc = append(parc, essais.Sonde{Nom: fmt.Sprintf("TCP %d - 192.168.1.30", 8000+p), Type: essais.TCP, Cible: fmt.Sprintf("192.168.1.30:%d", 8000+p), Depuis: "collecteur-lan"})
	}
	if l, err := flotte.LireSondes(ctx, s.db); err == nil {
		_ = flotte.EnregistrerSondes(ctx, s.db, append(l, parc...), "demo", now)
	}
	// Maintenances (SPEC § 81) : chaque mois, et tout un site.
	_, _ = notif.AjouterMaintenance(ctx, s.db, "machine:pve1", now, now, &notif.Recurrence{Rythme: "mois", JourMois: 1, Heure: "03:00",
		Duree: alertes.Duree(2 * time.Hour), Fuseau: "Europe/Paris"}, "admin", "mises à jour Proxmox", now)
	_, _ = notif.AjouterMaintenance(ctx, s.db, "site:maison", now.Add(48*time.Hour), now.Add(52*time.Hour), nil, "admin", "coupure de courant prévue (EDF)", now)
	// Séries sous la cible et le type réglés (les séries d'une autre cible
	// sont ignorées, SPEC § 274).
	reglees := map[string]essais.Sonde{}
	if l, err := flotte.LireSondes(ctx, s.db); err == nil {
		for _, x := range l {
			reglees[x.Nom] = x
		}
	}
	var sondesDemo []stockage.Serie
	for k := 0; k < 120; k++ {
		ts := now.Add(time.Duration(-k) * 30 * time.Second).UnixMilli()
		for _, x := range []struct {
			nom   string
			duree float64
		}{{"Home Assistant", 0.035 + float64(k%7)/1000}, {"DNS interne", 0.002 + float64(k%3)/1000}, {"Nextcloud", 0}} {
			vals := map[string]float64{"mirador_sonde_succes": 1, "mirador_sonde_duree_secondes": x.duree, "mirador_sonde_lente": 0, "mirador_sonde_code_http": 200}
			if x.nom == "Home Assistant" {
				vals["mirador_sonde_tls_ancien"], vals["mirador_sonde_hsts"] = 1, 0
				vals["mirador_sonde_post_quantique"] = 1
				vals["mirador_sonde_certificat_fin_timestamp_seconds"] = float64(now.Add(62*24*time.Hour + time.Hour).Unix())
			}
			instance := "collecteur-lan"
			if x.nom == "Nextcloud" { // le vrai essai échoue (nom inventé) ; certificat refusé par Chrome (SPEC § 607)
				instance = "mirador-server"
				vals = map[string]float64{"mirador_sonde_autorite_p256": 1, "mirador_sonde_certificat_fin_timestamp_seconds": float64(essais.RefusP256.Add(20 * 24 * time.Hour).Unix())}
			}
			for nom, v := range vals {
				sondesDemo = append(sondesDemo, stockage.Serie{Labels: []stockage.Label{{Nom: "__name__", Valeur: nom}, {Nom: "cible", Valeur: reglees[x.nom].Cible},
					{Nom: "instance", Valeur: instance}, {Nom: "job", Valeur: "sondes"}, {Nom: "sonde", Valeur: x.nom}, {Nom: "type", Valeur: reglees[x.nom].Type}},
					Points: []stockage.Point{{T: ts, V: v}}})
			}
		}
	}
	for k := 0; k < 120; k++ {
		ts := now.Add(time.Duration(-k) * 30 * time.Second).UnixMilli()
		for _, x := range parc {
			ok := 1.0
			if x.Nom == "TCP 9102 - pve1" {
				ok = 0 // une en échec : son groupe reste ouvert, en tête
			}
			for nom, v := range map[string]float64{"mirador_sonde_succes": ok, "mirador_sonde_duree_secondes": 0.003 + float64(k%5)/1000, "mirador_sonde_lente": 0} {
				sondesDemo = append(sondesDemo, stockage.Serie{Labels: []stockage.Label{{Nom: "__name__", Valeur: nom}, {Nom: "cible", Valeur: x.Cible},
					{Nom: "instance", Valeur: "collecteur-lan"}, {Nom: "job", Valeur: "sondes"}, {Nom: "sonde", Valeur: x.Nom}, {Nom: "type", Valeur: x.Type}},
					Points: []stockage.Point{{T: ts, V: v}}})
			}
		}
	}
	_ = s.met.Ecrire(ctx, sondesDemo)
	aProlonger = append(aProlonger, sondesDemo...)
	demoEtatParc(ctx, s, now)
	// Santé de mirador (SPEC § 416) : l'heure passée du serveur, pour voir tout
	// de suite les lignes qui ont beaucoup de chiffres, comme en vrai.
	const mioDemo = 1 << 20
	var santeDemo []stockage.Serie
	for _, x := range []struct {
		nom, partie string
		depart, pas float64 // pas : par point de 30 s
	}{
		{"mirador_serveur_cpu_secondes_total", "", 0, 1.1}, {"mirador_serveur_cpu_gc_secondes_total", "", 0, 0.3},
		{"mirador_serveur_temps_secondes_total", "mesures", 0, 0.4}, {"mirador_serveur_temps_secondes_total", "logs", 0, 0.1},
		{"mirador_serveur_temps_secondes_total", "alertes", 0, 0.2}, {"mirador_serveur_temps_secondes_total", "interface", 0, 0.1},
		{"mirador_serveur_temps_secondes_total", "fond", 0, 0.05},
		{"mirador_go_tas_vivant_octets", "", 90 * mioDemo, 0}, {"mirador_go_tas_objectif_octets", "", 150 * mioDemo, 0},
		{"mirador_go_plafond_octets", "", 230 * mioDemo, 0}, {"mirador_go_limite_conteneur_octets", "", 512 * mioDemo, 0},
		{"mirador_go_gogc_pourcent", "", 100, 0}, {"mirador_go_nettoyages_total", "", 0, 2},
		{"mirador_go_alloue_octets_total", "", 0, 60 * mioDemo},
	} {
		sr := stockage.Serie{Labels: []stockage.Label{{Nom: "__name__", Valeur: x.nom}, {Nom: "instance", Valeur: "mirador-server"}, {Nom: "job", Valeur: "mirador"}}}
		if x.partie != "" {
			sr.Labels = append(sr.Labels, stockage.Label{Nom: "partie", Valeur: x.partie})
		}
		for k := 120; k > 0; k-- {
			sr.Points = append(sr.Points, stockage.Point{T: now.Add(time.Duration(-k) * 30 * time.Second).UnixMilli(), V: x.depart + x.pas*float64(120-k)})
		}
		santeDemo = append(santeDemo, sr)
	}
	if err := s.met.Ecrire(ctx, santeDemo); err != nil {
		t.Logf("santé de Mirador, heure passée : %v", err)
	}
	// Barre des 24 h (SPEC § 339) : un point toutes les 10 min, avec une
	// coupure de deux heures et une heure un peu touchée ; et des étiquettes.
	var passe []stockage.Serie
	for _, x := range append([]essais.Sonde{reglees["Home Assistant"], reglees["DNS interne"]}, parc...) {
		sr := stockage.Serie{Labels: []stockage.Label{{Nom: "__name__", Valeur: "mirador_sonde_succes"}, {Nom: "cible", Valeur: x.Cible},
			{Nom: "instance", Valeur: "collecteur-lan"}, {Nom: "job", Valeur: "sondes"}, {Nom: "sonde", Valeur: x.Nom}, {Nom: "type", Valeur: x.Type}}}
		for m := 24 * 60; m > 60; m -= 10 {
			v := 1.0
			if strings.HasPrefix(x.Nom, "TCP 9102") && (m > 600 && m <= 720 || m == 200) || x.Nom == "Home Assistant" && m == 900 {
				v = 0
			}
			sr.Points = append(sr.Points, stockage.Point{T: now.Add(time.Duration(-m) * time.Minute).UnixMilli(), V: v})
		}
		passe = append(passe, sr)
	}
	if err := s.met.Ecrire(ctx, passe); err != nil {
		t.Logf("sondes, 24 h passées : %v", err)
	}
	_, _ = s.db.Exec(`INSERT OR REPLACE INTO reglages(cle, valeur, modifie_le) VALUES ('etiquettes_elements',
		'{"m:pve1":{"role":"hyperviseur","lieu":"maison"},"m:nas-backup":{"role":"stockage","lieu":"maison"},"m:vps-web":{"lieu":"dehors"},"m:vm-docker":{"role":"domotique","lieu":"maison"}}', 1)`)
	// Adresses et ports ouverts trouvés par l'agent (SPEC § 60).
	var ecoutes []stockage.Serie
	ajout := func(inst, nom string, etq ...string) {
		sr := stockage.Serie{Labels: []stockage.Label{{Nom: "__name__", Valeur: nom}, {Nom: "instance", Valeur: inst}, {Nom: "job", Valeur: "integrations/unix"}}}
		for j := 0; j+1 < len(etq); j += 2 {
			sr.Remplacer(etq[j], etq[j+1])
		}
		for k := -10; k < 60; k++ {
			sr.Points = append(sr.Points, stockage.Point{T: now.Add(time.Duration(k) * 30 * time.Second).UnixMilli(), V: 1})
		}
		ecoutes = append(ecoutes, sr)
	}
	// Cybersécurité (SPEC § 345 à 348).
	ajout("vps-web", "mirador_sshd_info", "root", "yes", "mot_de_passe", "oui", "mot_de_passe_vide", "non")
	// Réglage changé il y a 20 min : l'ancien ne doit plus être montré.
	ancien := stockage.Serie{Labels: []stockage.Label{{Nom: "__name__", Valeur: "mirador_sshd_info"}, {Nom: "instance", Valeur: "pve1"}, {Nom: "mot_de_passe", Valeur: "oui"}, {Nom: "mot_de_passe_vide", Valeur: "oui"}, {Nom: "root", Valeur: "yes"}}}
	for k := 40; k < 60; k++ {
		ancien.Points = append(ancien.Points, stockage.Point{T: now.Add(-time.Duration(k) * 30 * time.Second).UnixMilli(), V: 1})
	}
	ecoutes = append(ecoutes, ancien)
	ajout("vm-docker", "mirador_sshd_info", "root", "prohibit-password", "mot_de_passe", "oui", "mot_de_passe_vide", "non")
	ajout("pve1", "mirador_sshd_info", "root", "prohibit-password", "mot_de_passe", "non", "mot_de_passe_vide", "non")
	_, _ = s.db.Exec(`INSERT INTO cve_exploitees(cve, ajoutee, rancon) VALUES ('CVE-2026-0001', '2026-12-01', 1), ('CVE-2026-0002', '2026-12-02', 0)`)
	_, _ = s.db.Exec(`INSERT INTO cve_a_corriger(machine, cve, paquet) VALUES ('vps-web', 'CVE-2026-0001', 'openssl'), ('vps-web', 'CVE-2026-0002', 'openssl'), ('pve1', 'CVE-2026-0002', 'sudo')`)
	for i, c := range [][3]string{{"vps-web", "droits", "alice ajouté au groupe sudo"}, {"vps-web", "fichier", "Fichier modifié : /etc/ssh/sshd_config"},
		{"vps-web", "compte", "Compte créé : alice"}, {"vm-docker", "fichier", "Fichier ajouté : /home/bob/.ssh/authorized_keys"}, {"pve1", "compte", "Mot de passe changé : root"}} {
		_, _ = s.db.Exec(`INSERT INTO changements(machine, le, type, detail) VALUES (?, ?, ?, ?)`, c[0], now.Add(-time.Duration(i*9+2)*time.Hour).Unix(), c[1], c[2])
	}
	_, _ = s.db.Exec(`INSERT OR IGNORE INTO ssh_adresses(machine, adresse, utilisateur, premiere, derniere) VALUES ('vps-web', '203.0.113.18', 'admin · password', ?, ?)`,
		now.Add(-3*time.Hour).Unix(), now.Add(-time.Hour).Unix())
	// Conteneurs risqués, ports ouverts, connexions (SPEC § 350 et 351).
	risque := func(inst, nom, risk, detail string) {
		ajout(inst, "node_docker_container_risk", "name", nom, "project", "", "risk", risk, "detail", detail)
	}
	// Clés SSH, Windows, âge des points (SPEC § 396 à 399).
	emp := func(x string) string { return "SHA256:" + strings.Repeat(x, 43)[:43] }
	for _, x := range [][5]string{{"vps-web", "root", "ed25519", "256", "k3Jd"}, {"vm-docker", "bob", "ed25519", "256", "k3Jd"}, {"pve1", "root", "ed25519", "256", "k3Jd"},
		{"vps-web", "admin", "rsa", "4096", "Zq8t"}, {"pve1", "root", "rsa", "1024", "p0Lm"}, {"vm-docker", "sauvegarde", "ecdsa", "256", "W7xa"}} {
		ajout(x[0], "mirador_cle_ssh_info", "compte", x[1], "genre", x[2], "taille", x[3], "empreinte", emp(x[4]))
	}
	// Personnes et leurs accès (SPEC § 402 et 404) : vps-api n'a pas encore l'assistant à jour.
	for _, x := range [][3]string{{"vps-web", "root", "ouvert"}, {"vps-web", "lea", "ouvert"}, {"vps-web", "admin", "ouvert"}, {"vps-web", "ancien-prestataire", "ouvert"}, {"vm-docker", "bob", "ouvert"}, {"vm-docker", "lea", "bloque"},
		{"vm-docker", "sauvegarde", "ouvert"}, {"pve1", "root", "ouvert"}, {"pve1", "lea", "ouvert"}} {
		ajout(x[0], "mirador_compte_local_info", "compte", x[1], "etat", x[2])
	}
	for _, x := range []string{"vps-web", "vm-docker", "pve1"} {
		ajout(x, "mirador_cles_ssh_lues")
	}
	ajout("vm-docker", "mirador_cles_ssh_ailleurs", "motif", "commande")
	_, _ = s.db.Exec(`INSERT INTO ssh_habitudes(machine, compte, jour, heures) VALUES ('vps-web', 'lea', ?1, 1), ('pve1', 'root', ?1, 1)`, now.AddDate(0, 0, -3).Year()*10000+int(now.AddDate(0, 0, -3).Month())*100+now.AddDate(0, 0, -3).Day())
	_, _ = s.db.Exec(`INSERT OR REPLACE INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES ('cyber.personnes', ?, ?, 'admin')`,
		fmt.Sprintf(`[{"id":"0a1b2c3d4e5f","nom":"Léa Martin","comptes":["lea"],"cles":["%s"],"mirador":"lecteur","boites":["lea@example.org"],"depart":%d},{"id":"1a1b2c3d4e5f","nom":"Bob Durand","comptes":["bob"],"boites":["bob@example.org"],"prevu":"%s"},{"id":"2a1b2c3d4e5f","nom":"Prestataire web","comptes":["prestataire"],"depart":%d}]`,
			emp("k3Jd"), now.AddDate(0, 0, -2).Unix(), now.AddDate(0, 0, 5).Format(time.DateOnly), now.AddDate(0, 0, -40).Unix()), now.Unix())
	// Rapport du mois fini (SPEC § 405).
	avant := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, -1)
	_, _ = s.db.Exec(`INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES ('cyber.points_depuis', ?, 0, 'mirador')`, now.AddDate(0, -3, 0).Unix())
	_, _ = s.db.Exec(`INSERT INTO cyber_rapports(mois, ecrit_le, document) VALUES (?, ?, ?)`, avant.Format("2006-01"), now.Unix(),
		fmt.Sprintf(`{"mois":%q,"fini":true,"jours":{"%s":{"ssh":18234,"flux":912345,"mail":1420,"vu":true,"adresses":2840,"pays":{"DE":1210,"RU":640,"US":410,"CN":300,"BR":150,"SG":130},"reseaux":{"Hébergeur A":905,"Hébergeur B":612,"Opérateur C":288}}},"nb_regles":2,"regles_graves":1,"delai":%d,"apparus":7,"ouverts":5,"graves":1,"nb_vieux":1,"alertes":12,"critiques":2,"changements":31,
		"regles":[{"machine":"vps-web","gravite":"erreur","titre":"Failles déjà exploitées, correction disponible","objet":"openssl","premiere":%[4]d,"regle_le":%[5]d},{"machine":"pve1","gravite":"attention","titre":"Machines à redémarrer","premiere":%[4]d,"regle_le":%[5]d}],
		"vieux":[{"machine":"vps-web","gravite":"attention","titre":"sudo sans mot de passe","objet":"debian","premiere":%[6]d}],"departs":[{"nom":"Prestataire web","le":%[4]d,"reste":0}]}`,
			avant.Format("2006-01"), avant.Format("2006-01")+"-01", int64(3*24*3600), avant.AddDate(0, 0, -12).Unix(), avant.AddDate(0, 0, -4).Unix(), avant.AddDate(0, 0, -50).Unix()))
	avant2 := avant.AddDate(0, 0, -avant.Day()) // comparé (SPEC § 487)
	_, _ = s.db.Exec(`INSERT INTO cyber_rapports(mois, ecrit_le, document) VALUES (?, ?, ?)`, avant2.Format("2006-01"), now.Unix(),
		fmt.Sprintf(`{"mois":%q,"fini":true,"jours":{"%s":{"ssh":21040,"flux":804210,"mail":960,"vu":true,"adresses":2105,"pays":{"DE":1402,"RU":310,"US":280,"CN":113},"reseaux":{"Hébergeur A":1100,"Opérateur C":140}}},"nb_regles":5,"delai":%d,"apparus":4,"ouverts":3,"alertes":9,"changements":18}`,
			avant2.Format("2006-01"), avant2.Format("2006-01")+"-01", int64(5*24*3600)))
	// Bases de données (SPEC § 406).
	mesure := func(inst, job, nom string, v func(k int) float64, etq ...string) {
		sr := stockage.Serie{Labels: []stockage.Label{{Nom: "__name__", Valeur: nom}, {Nom: "instance", Valeur: inst}, {Nom: "job", Valeur: job}}}
		for j := 0; j+1 < len(etq); j += 2 {
			sr.Remplacer(etq[j], etq[j+1])
		}
		// Bases : une journée, pour la petite courbe (un point toutes les 5 min).
		if job == "postgres" || job == "mysql" || strings.HasPrefix(job, "docker/") {
			for k := -2880; k < -10; k += 10 {
				sr.Points = append(sr.Points, stockage.Point{T: now.Add(time.Duration(k-180) * 30 * time.Second).UnixMilli(), V: v(k)})
			}
		}
		for k := -10; k < 240; k++ {
			sr.Points = append(sr.Points, stockage.Point{T: now.Add(time.Duration(k-180) * 30 * time.Second).UnixMilli(), V: v(k)})
		}
		ecoutes = append(ecoutes, sr)
	}
	fixe := func(v float64) func(int) float64 { return func(int) float64 { return v } }
	compteur := func(parRel float64) func(int) float64 {
		return func(k int) float64 { return parRel * (float64(k+3000) + 160*math.Sin(float64(k)/230)) }
	}
	for i, m := range []string{"vm-docker", "nas-backup"} {
		mesure(m, "postgres", "pg_up", fixe(1))
		mesure(m, "postgres", "pg_static", fixe(1), "short_version", "16.16.0")
		mesure(m, "postgres", "pg_settings_max_connections", fixe(100))
		mesure(m, "postgres", "pg_stat_database_numbackends", func(k int) float64 { return float64(18 + k%9 + 30*i) }, "datname", "boutique")
		mesure(m, "postgres", "pg_stat_database_xact_commit", compteur(420), "datname", "boutique")
		mesure(m, "postgres", "pg_stat_database_blks_hit", compteur(90000), "datname", "boutique")
		mesure(m, "postgres", "pg_stat_database_blks_read", compteur(700), "datname", "boutique")
		mesure(m, "postgres", "pg_stat_database_deadlocks", fixe(0), "datname", "boutique")
		mesure(m, "postgres", "pg_database_size_bytes", func(k int) float64 { return 7.2e9 + float64(k)*1e5 }, "datname", "boutique")
		mesure(m, "postgres", "pg_replication_is_replica", fixe(float64(i)))
		mesure(m, "postgres", "pg_replication_lag_seconds", func(k int) float64 { return float64(i * max(0, k-150) * 20) })
	}
	mesure("vps-web", "mysql", "mysql_up", fixe(1))
	mesure("vps-web", "mysql", "mysql_version_info", fixe(1), "version", "10.11.14-MariaDB")
	mesure("vps-web", "mysql", "mysql_global_status_threads_connected", func(k int) float64 { return float64(9 + k%5) })
	mesure("vps-web", "mysql", "mysql_global_variables_max_connections", fixe(151))
	mesure("vps-web", "mysql", "mysql_global_status_queries", compteur(2600))
	mesure("vps-web", "mysql", "mysql_global_status_slow_queries", compteur(0.05))
	mesure("vps-web", "mysql", "mysql_global_status_innodb_buffer_pool_reads", compteur(900))
	mesure("vps-web", "mysql", "mysql_global_status_innodb_buffer_pool_read_requests", compteur(6000))
	mesure("pve1", "postgres", "pg_up", fixe(0))
	// Redis et MongoDB (SPEC § 431), exports (SPEC § 430).
	for nom, v := range map[string]func(int) float64{"redis_up": fixe(1), "redis_connected_clients": fixe(14), "redis_config_maxclients": fixe(10000), "redis_memory_used_bytes": fixe(4.9e8),
		"redis_memory_max_bytes": fixe(5.36870912e8), "redis_commands_processed_total": compteur(5200), "redis_keyspace_hits_total": compteur(3000), "redis_keyspace_misses_total": compteur(160),
		"redis_evicted_keys_total": compteur(0.4), "redis_rdb_last_bgsave_status": fixe(1), "mongodb_up": fixe(1), "mongodb_op_counters_total": compteur(800),
		"mongodb_ss_wt_cache_bytes_currently_in_the_cache": fixe(1.1e9), "mongodb_ss_wt_cache_maximum_bytes_configured": fixe(1.9e9)} {
		mesure("vm-docker", "docker/"+strings.Split(nom, "_")[0], nom, v)
	}
	mesure("vm-docker", "docker/redis", "redis_instance_info", fixe(1), "redis_version", "7.4.2", "role", "master", "maxmemory_policy", "noeviction")
	mesure("vm-docker", "docker/mongodb", "mongodb_version_info", fixe(1), "mongodb", "8.0.4")
	mesure("vm-docker", "docker/mongodb", "mongodb_connections", fixe(23), "state", "current")
	mesure("vm-docker", "docker/mongodb", "mongodb_connections", fixe(977), "state", "available")
	mesure("vm-docker", "docker/mongodb", "mongodb_dbstats_totalSize", fixe(3.4e9), "database", "rocketchat")
	mesure("vm-docker", "node", "node_docker_container_database_info", fixe(1), "name", "immich-redis", "project", "immich", "engine", "valkey", "image", "valkey/valkey:8-alpine", "network", "immich_default", "exporter", "")
	// Consommation électrique (SPEC § 433).
	mesure("nas-backup", "snmp", "upsInfoLoadValue", func(k int) float64 { return float64(31 + k/9%6) })
	mesure("nas-backup", "snmp", "upsInfoRealPowerNominal", fixe(330))
	for nom, v := range map[string]func(int) float64{"source": fixe(3), "batterie_etat": fixe(2), "batterie_pct": fixe(100), "batterie_celsius": func(k int) float64 { return float64(26 + k/80) },
		"autonomie_secondes": func(k int) float64 { return 2280 - float64(k%5)*60 }, "charge_pct": func(k int) float64 { return float64(22 + k/7%5) }, "watts": func(k int) float64 { return float64(594 + k/7%5*27) },
		"watts_max": fixe(2700), "entree_volts": func(k int) float64 { return float64(229 + k%6) }, "sur_batterie_secondes": fixe(0)} {
		mesure("ups-baie", "snmp", "mirador_onduleur_"+nom, v)
	}
	mesure("ups-baie", "snmp", "up", fixe(1))
	mesure("ups-baie", "snmp", "mirador_onduleur_info", fixe(1), "marque", "APC", "modele", "Smart-UPS 3000")
	mesure("ups-baie", "snmp", "mirador_onduleur_alarme", fixe(1), "alarme", "batterie à changer")
	mesure("srv-test", "nut", "network_ups_tools_ups_load", fixe(18), "ups", "baie")
	mesure("pve1", "bmc", "mirador_bmc_puissance_watts", func(k int) float64 { return float64(142 + k%11) })
	// Bases sous Docker (SPEC § 423) : une lue par l'agent, deux à suivre.
	for _, x := range [][]string{{"nextcloud-db", "nextcloud", "mariadb", "mariadb:10.6", "nextcloud_default", "mirador-nextcloud-db"},
		{"immich-postgres", "immich", "postgres", "tensorchord/pgvecto-rs:pg16", "immich_default", ""}, {"vieille-base", "", "postgres", "postgres:13.9", "bridge", ""}} {
		mesure("vm-docker", "node", "node_docker_container_database_info", fixe(1), "name", x[0], "project", x[1], "engine", x[2], "image", x[3], "network", x[4], "exporter", x[5])
	}
	for _, x := range [][]string{{"vm-docker", "nextcloud-db", "nextcloud"}, {"vm-docker", "vieille-base", ""}, {"vm-docker", "redis", "outils"},
		{"vm-docker", "mongodb", "outils"}, {"vm-docker", "maison", "domotique"}, {"vm-docker", "tableau-bord", "outils"}, {"vps-web", "kuma", ""}} {
		mesure(x[0], "node", "node_docker_container_running", fixe(1), "name", x[1], "project", x[2], "state", "running", "restart_policy", "unless-stopped")
	}
	// Erreurs de l'agent et du collecteur (SPEC § 559).
	for m, l := range map[string][]protocole.Incident{
		"vps-web": {{Cause: protocole.IncidentErreur, Le: now.Add(-50 * time.Minute).Unix(), Repris: now.Add(-50*time.Minute + 10*time.Second).Unix(), Version: "0.55.2",
			Detail: "panic: runtime error: index out of range [3] with length 3 (agent/exemple.lire)"}},
		"collecteur-lan": {{Cause: protocole.IncidentTache, Le: now.Add(-3 * time.Hour).Unix(), Tache: "SNMP : switch-bureau", Version: "0.55.2",
			Detail: "runtime error: index out of range [3] with length 3"},
			{Cause: protocole.IncidentInconnu, Le: now.Add(-5 * 24 * time.Hour).Unix(), Repris: now.Add(-5*24*time.Hour + 12*time.Second).Unix(), Version: "0.55.1"}}} {
		if id, err := flotte.IDMachine(ctx, s.db, m); err == nil {
			_, _ = flotte.NoterIncidents(ctx, s.db, id, l, now)
		}
	}
	// Secrets dans les logs (SPEC § 429).
	mesure("vps-web", "node", "mirador_logs_secrets_total", compteur(0.02), "source", "journal", "name", "cron.service", "kind", "mots_de_passe")
	mesure("vm-docker", "node", "mirador_logs_secrets_total", compteur(0.3), "source", "docker", "name", "nextcloud", "kind", "tokens")
	// SQLite et DuckDB (SPEC § 427).
	for i, x := range [][]string{{"vm-docker", "/config/db/home.sqlite", "maison", "sqlite", "python3", "3.4e9", "2.1e7"}, {"vm-docker", "/data/ventes.duckdb", "tableau-bord", "duckdb", "java", "1.2e9", "0"},
		{"vps-web", "/var/lib/fail2ban/fail2ban.sqlite3", "", "sqlite", "fail2ban-server", "4.6e7", "0"}, {"nas-backup", "/srv/photos/index.db", "", "sqlite", "photos", "9.1e8", "1.7e9"},
		{"vps-web", "/var/lib/grafana/grafana.db", "", "sqlite", "grafana", "2.8e6", "0"}, {"vps-web", "/data/kuma.db", "kuma", "sqlite", "node", "6.5e5", "0"},
		{"pve1", "/var/cache/fwupd/quirks.db", "", "sqlite", "fwupd", "8.2e6", "0"}, {"srv-test", "/var/cache/fwupd/quirks.db", "", "sqlite", "fwupd", "8.2e6", "0"}, {"vm-docker", "/var/cache/fwupd/quirks.db", "", "sqlite", "fwupd", "8.2e6", "0"},
		{"vps-web", "/var/cache/fwupd/quirks.db", "", "sqlite", "fwupd", "8.2e6", "0"}, {"vps-web", "/var/lib/PackageKit/transactions.db", "", "sqlite", "packagekitd", "3.1e5", "0"}} {
		o, _ := strconv.ParseFloat(x[5], 64)
		j, _ := strconv.ParseFloat(x[6], 64)
		mesure(x[0], "node", "mirador_base_fichier_info", fixe(1), "chemin", x[1], "conteneur", x[2], "moteur", x[3], "programme", x[4])
		for nom, v := range map[string]float64{"octets": o, "journal_octets": j, "ouverte": float64(min(1, (i+1)%5)), "ecriture_timestamp_seconds": float64(now.Add(-time.Duration(i*i) * 40 * time.Minute).Unix())} {
			mesure(x[0], "node", "mirador_base_fichier_"+nom, fixe(v), "chemin", x[1], "conteneur", x[2])
		}
	}
	const jobDocker = "docker/nextcloud-db"
	mesure("vm-docker", jobDocker, "mysql_up", fixe(1))
	mesure("vm-docker", jobDocker, "mysql_version_info", fixe(1), "version", "10.6.19-MariaDB-ubu2004")
	mesure("vm-docker", jobDocker, "mysql_global_status_threads_connected", func(k int) float64 { return float64(12 + k%7) })
	mesure("vm-docker", jobDocker, "mysql_global_variables_max_connections", fixe(151))
	mesure("vm-docker", jobDocker, "mysql_global_status_queries", compteur(1900))
	ajout("srv-test", "mirador_windows_antivirus_signatures_timestamp_seconds")
	_, _ = s.db.Exec(`INSERT OR REPLACE INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES ('cyber.noms_cles', ?, ?, 'admin')`, `{"`+emp("k3Jd")+`":"portable de Léa"}`, now.Unix())
	for i, x := range [][5]string{{"vps-web", "faille|openssl", "erreur", "Failles déjà exploitées, correction disponible", "openssl"}, {"pve1", "ssh-root|", "erreur", "SSH : root par mot de passe", ""}, {"vm-docker", "redemarrer", "attention", "Machines à redémarrer", ""}, {"", "tls|Nextcloud", "attention", "Sites qui acceptent un HTTPS trop ancien", "Nextcloud"}} {
		_, _ = s.db.Exec(`INSERT INTO cyber_points(machine, cle, gravite, titre, objet, texte, premiere, derniere, regle_le, au_moins, accepte) VALUES (?, ?, ?, ?, ?, '', ?, ?, ?, 0, 0)`,
			x[0], x[1]+"-regle", x[2], x[3], x[4], now.AddDate(0, 0, -20).Unix(), now.AddDate(0, 0, -i-1).Unix(), now.AddDate(0, 0, -i-1).Unix())
	}
	for i, x := range [][2]string{{"vps-web", "faille|openssl"}, {"pve1", "faille|sudo"}, {"vps-web", "ssh-root|"}, {"vps-web", "sudo|debian"}, {"pve1", "sudo|debian"}, {"vm-docker", "ct|portainer"}, {"pve1", "cle-faible|root|" + emp("p0Lm")}} {
		_, _ = s.db.Exec(`INSERT INTO cyber_points(machine, cle, gravite, titre, objet, texte, premiere, derniere, regle_le, au_moins, accepte) VALUES (?, ?, 'attention', '', '', '', ?, ?, 0, ?, 0)`,
			x[0], x[1], now.AddDate(0, 0, -3*i-2).Unix(), now.Unix(), i%3 == 2)
	}
	// SPEC § 366 à 370.
	ajout("vps-web", "mirador_taches_systeme_lues")
	ajout("vps-web", "mirador_sudo_sans_mot_de_passe", "compte", "debian", "tout", "true", "commandes", "0")
	ajout("pve1", "mirador_sudo_sans_mot_de_passe", "compte", "debian", "tout", "true", "commandes", "0")
	ajout("vps-web", "mirador_compte_admin_connexion_timestamp_seconds", "compte", "ancien-prestataire")
	ajout("vm-docker", "mirador_sudo_sans_mot_de_passe", "compte", "sauvegarde", "tout", "false", "commandes", "2")
	_, _ = s.db.Exec(`INSERT INTO changements(machine, le, type, detail) VALUES ('vps-web', ?, 'tache', 'Tâche ou service ajouté : /etc/cron.d/nettoyage')`, now.Add(-5*time.Hour).Unix())
	_, _ = s.db.Exec(`UPDATE machines SET capacites = capacites || ',f' WHERE nom IN ('vps-web', 'vm-docker', 'nas-backup')`)
	idVPS, _ := flotte.IDMachine(ctx, s.db, "vps-web")
	if err := flotte.ModifierConfig(ctx, s.db, "machine:"+fmt.Sprint(idVPS), func(m map[string]any) { m["fichiers_surveilles"] = []string{"/etc/nginx", "/var/www"} }, "admin", now); err != nil {
		t.Error("dossiers choisis :", err)
	}
	demoBilan(func(m, n string, v float64, etq ...string) { mesure(m, "node", n, fixe(v), etq...) })
	_, _ = s.db.Exec(`INSERT INTO changements(machine, le, type, detail) VALUES ('vps-web', ?1, 'suid', 'Nouveau fichier avec les droits root : /usr/local/bin/outil'), ('vps-web', ?2, 'fichier', 'Fichier modifié : /etc/nginx/nginx.conf'), ('pve1', ?1, 'fichier', 'Fichier modifié : /etc/pam.d/sshd')`, now.Add(-7*time.Hour).Unix(), now.Add(-9*time.Hour).Unix())
	_, _ = s.db.Exec(`UPDATE machines SET derniere_ip = '203.0.113.20' WHERE nom = 'vm-docker'`)
	jour := now.Add(-3 * time.Hour).Unix()
	_, _ = s.db.Exec(`INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES ('ports_internet.adresses', '["203.0.113.7","203.0.113.8"]', ?1, 'admin'), ('ports_internet.resultats', ?2, ?1, 'mirador')`, jour,
		fmt.Sprintf(`{"203.0.113.7":{"le":%[1]d,"essais":203,"complet":%[1]d,"ports":[{"port":22,"premiere":%[2]d,"derniere":%[1]d},{"port":443,"premiere":%[2]d,"derniere":%[1]d},{"port":3307,"premiere":%[2]d,"derniere":%[1]d},{"port":5432,"premiere":%[1]d,"derniere":%[1]d,"apparu":true},{"port":8006,"premiere":%[2]d,"derniere":%[1]d}]},"203.0.113.8":{"le":%[1]d,"essais":203,"complet":%[1]d}}`, jour, now.Add(-20*24*time.Hour).Unix()))
	risque("vm-docker", "portainer", "socket", "")
	risque("vm-docker", "portainer", "port", "9443:9443/tcp")
	risque("vm-docker", "scrutiny", "capacites", "SYS_ADMIN")
	risque("vm-docker", "scrutiny", "privilegie", "")
	risque("vm-docker", "base-nextcloud", "port", "3307:3306/tcp")
	risque("vps-web", "proxy", "port", "443:443/tcp, 80:80/tcp")
	for _, x := range []string{"vm-docker", "vps-web", "pve1"} { // le même partout (SPEC § 365)
		risque(x, "docker-proxy", "socket", "")
	}
	for i, c := range [][2]string{{"vm-docker", "Port ouvert : tcp/3307 · toutes les adresses"}, {"pve1", "Port ouvert : tcp/8006 (https) · toutes les adresses"}, {"pve1", "Port fermé : tcp/3128"}} {
		_, _ = s.db.Exec(`INSERT INTO changements(machine, le, type, detail) VALUES (?, ?, 'port', ?)`, c[0], now.Add(-time.Duration(i*20+3)*time.Hour).Unix(), c[1])
	}
	_, _ = s.db.Exec(`INSERT OR IGNORE INTO ssh_adresses(machine, adresse, utilisateur, premiere, derniere, nouvelle_jusqua) VALUES
		('pve1', '198.51.100.23', 'root · publickey', ?1, ?2, 0), ('vps-web', '203.0.113.99', 'alice · publickey', ?2, ?2, ?3)`,
		now.Add(-700*time.Hour).Unix(), now.Add(-5*time.Hour).Unix(), now.Add(19*time.Hour).Unix())
	// Événements de sécurité (SPEC § 352 à 360).
	for _, e := range []cyber.Evenement{
		{Type: cyber.SSHRate, Machine: "vps-web", Adresse: "203.0.113.18", N: 64, Dernier: now.Add(-190 * time.Minute)},
		{Type: cyber.SSHOK, Machine: "vps-web", Adresse: "203.0.113.18", Compte: "admin", Detail: "password", Dernier: now.Add(-3 * time.Hour)},
		{Type: cyber.Entree, Machine: "vps-web", Adresse: "203.0.113.18", Compte: "admin", Detail: cyber.RaisonNouvelle + ", " + cyber.RaisonEchecs, Dernier: now.Add(-3 * time.Hour)},
		{Type: cyber.Sudo, Machine: "vps-web", Compte: "admin", Detail: "/usr/sbin/useradd", Dernier: now.Add(-170 * time.Minute)},
		{Type: cyber.Sudo, Machine: "pve1", Compte: "alice", Detail: "/usr/bin/apt", N: 3, Dernier: now.Add(-30 * time.Hour)},
		{Type: cyber.WebAttaque, Machine: "vps-web", Adresse: "198.51.100.77", Detail: "fichier · www.exemple.org/.env · 404", N: 12, Dernier: now.Add(-50 * time.Minute)},
		{Type: cyber.WebAttaque, Machine: "vps-web", Adresse: "198.51.100.78", Detail: "fichier · www.exemple.org · 0", N: 103, Dernier: now.Add(-38 * time.Minute)},
		{Type: cyber.WebAttaque, Machine: "vps-web", Adresse: "198.51.100.77", Detail: "sql · www.exemple.org/produits · 403", N: 230, Dernier: now.Add(-40 * time.Minute)},
		{Type: cyber.WebServi, Machine: "vps-web", Adresse: "198.51.100.77", Detail: "www.exemple.org/.git/config", Dernier: now.Add(-40 * time.Minute)},
		{Type: cyber.Sortie, Machine: "fw", Adresse: "203.0.113.66", Detail: "192.168.1.60 → tcp/443 · Feodo Tracker", N: 8, Dernier: now.Add(-7 * time.Hour)},
		{Type: cyber.WinRate, Machine: "srv-test", Adresse: "198.51.100.23", Compte: "administrateur", N: 41, Dernier: now.Add(-5 * time.Hour)},
		{Type: cyber.WinVerrou, Machine: "srv-test", Compte: "administrateur", Dernier: now.Add(-5 * time.Hour)},
	} {
		s.evenements.Noter(e)
	}
	s.evenements.Ecrire(ctx, now)
	_, _ = s.db.Exec(`INSERT INTO alertes_logs(nom, requete, seuil, minutes, gravite, actif, par, modifie_le) VALUES
		('Connexions refusées', 'level=warning&q=refused', 10, 5, 'warning', 1, 'web:admin', ?1), ('Disque en erreur', 'host=pve1&q=I%2FO+error', 1, 5, 'critical', 1, 'web:admin', ?1),
		('Essais PAM', 'level=err&q=PAM&unit=ssh.service', 50, 60, 'info', 0, 'web:admin', ?1)`, now.Unix())
	_ = s.console.ChargerAlertesLogs(ctx, 0)
	_, _ = s.db.Exec(`INSERT INTO console_echecs(jour, ip, n, derniere) VALUES (?1, '198.51.100.77', 14, ?2), (?1, '192.168.1.50', 1, ?2)`,
		now.Unix()/86400*86400, now.Add(-2*time.Hour).Unix())
	for _, inst := range []string{"vm-docker", "portable"} {
		ip := map[string]string{"vm-docker": "192.168.1.20", "portable": "192.168.50.7"}[inst]
		// Préfixe et MAC : envoyés quand les adresses IP sont activées (SPEC § 158).
		mac := map[string]string{"vm-docker": "bc:24:11:5a:00:20", "portable": "3c:22:fb:10:00:07"}[inst]
		ajout(inst, "mirador_adresse_info", "interface", "vmbr0", "adresse", ip, "principale", "1", "prefixe", "24", "mac", mac)
		ajout(inst, "mirador_adresse_info", "interface", "vmbr1", "adresse", "10.10.0.20", "principale", "0", "prefixe", "16", "mac", "bc:24:11:5a:01:20")
		ajout(inst, "mirador_adresse_info", "interface", "vmbr0", "adresse", "fd00::20", "principale", "1", "prefixe", "64", "mac", mac)
		for _, p := range [][2]string{{"22", "ssh"}, {"80", "http"}, {"443", "https"}, {"8123", "http"}, {"9443", "https"}, {"5432", "tcp"}, {"111", "tcp"}} {
			ajout(inst, "mirador_port_ecoute", "port", p[0], "adresse", "*", "protocole", p[1])
		}
	}
	// IPv6 globale d'une machine du LAN (SPEC § 229) : « IPv6 globale » dans
	// l'IPAM ; pare-feu IPv6 ouvert (ip6tables oublié) : bloc d'alerte.
	ajout("vm-docker", "mirador_adresse_info", "interface", "vmbr0", "adresse", "2a01:db8:d6f:7842::20", "principale", "1", "prefixe", "64", "mac", "bc:24:11:5a:00:20")
	ajout("vm-docker", "node_firewall6_input_rules", "tool", "ip6tables", "policy", "ACCEPT")
	// Adresses IP (SPEC § 158) : d'autres machines du LAN, activé, un relevé.
	for i, inst := range []string{"pve1", "nas-backup", "fw", "pihole", "imprimante", "ha", "proxy", "nvr"} {
		ip := fmt.Sprintf("192.168.1.%d", []int{2, 5, 1, 53, 30, 40, 21, 60}[i])
		ajout(inst, "mirador_adresse_info", "interface", "eth0", "adresse", ip, "principale", "1", "prefixe", "24", "mac", fmt.Sprintf("bc:24:11:00:00:%02x", i+1))
	}
	// IP publiques (retour du 08/12) : vps-web chez son hébergeur (IPv4 et IPv6).
	ajout("vps-web", "mirador_adresse_info", "interface", "ens3", "adresse", "203.0.113.45", "principale", "1", "prefixe", "24", "mac", "fa:16:3e:00:00:45")
	ajout("vps-web", "mirador_adresse_info", "interface", "ens3", "adresse", "2001:db8:45::1", "principale", "1", "prefixe", "64", "mac", "fa:16:3e:00:00:45")
	// IPAM étape 2 (SPEC § 163) : voisins ARP, étendues et baux Leazone, ping.
	for _, v := range [][2]string{{"192.168.1.77", "3c:22:fb:00:00:77"}, {"192.168.1.2", "bc:24:11:00:00:01"}, {"172.17.0.2", "02:42:ac:11:00:02"}} {
		itf := "vmbr0"
		if v[0] == "172.17.0.2" {
			itf = "docker0" // conteneur local : écarté
		}
		ajout("vm-docker", "mirador_voisin_info", "adresse", v[0], "mac", v[1], "interface", itf)
	}
	ajout("collecteur-lan", "mirador_dhcp_etendue_info", "reseau", "192.168.1.0/24", "nom", "10 - Maison", "vlan", "10", "debut", "192.168.1.100", "fin", "192.168.1.199")
	ajout("collecteur-lan", "mirador_dhcp_etendue_info", "reseau", "192.168.20.0/24", "nom", "20 - Invités", "vlan", "20", "debut", "192.168.20.100", "fin", "192.168.20.250")
	// Plages, et serveurs DHCP qui répondent (SPEC § 409) : un inconnu.
	dhcp := func(v float64, inst, nom string, etq ...string) {
		ajout(inst, nom, append([]string{"collecteur", "collecteur-lan"}, etq...)...)
		for i := range ecoutes[len(ecoutes)-1].Points {
			ecoutes[len(ecoutes)-1].Points[i].V = v
		}
	}
	dhcp(42, "dhcp1", "mirador_dhcp_etendue_prises", "reseau", "192.168.1.0/24", "nom", "10 - Maison")
	dhcp(100, "dhcp1", "mirador_dhcp_etendue_adresses", "reseau", "192.168.1.0/24", "nom", "10 - Maison")
	dhcp(143, "dhcp1", "mirador_dhcp_etendue_prises", "reseau", "192.168.20.0/24", "nom", "20 - Invités")
	dhcp(151, "dhcp1", "mirador_dhcp_etendue_adresses", "reseau", "192.168.20.0/24", "nom", "20 - Invités")
	dhcp(1, "dhcp1", "mirador_dhcp_serveur_leazone", "serveur", "192.168.1.53")
	dhcp(1, "collecteur-lan", "mirador_dhcp_serveur_vu", "serveur", "192.168.1.53", "interface", "eth0", "passerelle", "192.168.1.1", "dns", "192.168.1.53")
	dhcp(1, "collecteur-lan", "mirador_dhcp_serveur_vu", "serveur", "192.168.1.254", "interface", "eth0", "passerelle", "192.168.1.254", "dns", "192.168.1.254")
	dhcp(float64(now.Unix()), "collecteur-lan", "mirador_dhcp_recherche_timestamp_seconds")
	ajout("collecteur-lan", "mirador_dhcp_bail_info", "adresse", "192.168.20.105", "mac", "aa:bb:cc:00:01:05", "nom", "tablette-lea", "etendue", "192.168.20.0/24", "vlan", "20", "reserve", "false")
	ajout("collecteur-lan", "mirador_dhcp_bail_info", "adresse", "192.168.1.120", "mac", "aa:bb:cc:00:01:20", "nom", "tv-salon", "etendue", "192.168.1.0/24", "vlan", "10", "reserve", "true")
	ajout("collecteur-lan", "mirador_ipam_ping_vu", "adresse", "192.168.1.88")
	if err := s.met.Ecrire(ctx, ecoutes); err != nil {
		t.Log(err)
	}
	aProlonger = append(aProlonger, ecoutes...)
	_, _ = s.db.Exec(`UPDATE machines SET capacites = 'collecteur,sondes,sonder,direct,netflow,leazone,ipam_ping,ipam_voisins,sauvegardes_api,sauv-synology' WHERE nom = 'collecteur-lan'`)
	_, _ = s.db.Exec(`INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, '{"actif":true,"agents":true,"unifi":true,"leazone":true,"voisins":true,"ping":true,"ping_reseaux":["192.168.1.0/24"],"ping_heures":1,"alerte_inconnu":true,"libre_jours":30,"plein_pct":90,"historique_jours":365}', ?, 'demo')`,
		ipam.Cle, now.Unix())
	if err := (&ipam.Suivi{DB: s.db, Lecteur: alertes.NouveauLecteur(s.met.Requetes(), slog.New(slog.DiscardHandler))}).Tour(ctx, now); err != nil {
		t.Log("adresses IP :", err)
	}
	_, _ = s.db.Exec(`INSERT INTO ipam_notes(cle, note, par, le) VALUES ('a:192.168.1.30', 'imprimante du bureau (réservée DHCP)', 'admin', ?)`, now.Unix())
	// Services (SPEC § 50).
	_ = servicesmetier.Enregistrer(ctx, s.db, []servicesmetier.Service{
		{Nom: "Domotique", Composants: []servicesmetier.Composant{{Sorte: "sonde", Nom: "Home Assistant", Cle: true},
			{Sorte: "machine", Nom: "vm-docker", Cle: true}, {Sorte: "sonde", Nom: "DNS interne"}}},
		{Nom: "Sauvegardes", Composants: []servicesmetier.Composant{{Sorte: "machine", Nom: "nas-backup", Cle: true}, {Sorte: "machine", Nom: "pve1"}}},
		{Nom: "Nextcloud", Composants: []servicesmetier.Composant{{Sorte: "sonde", Nom: "Nextcloud", Cle: true}, {Sorte: "machine", Nom: "vps-web"}}},
	}, "demo", "", now)
	// Changements repérés sur pve1 (SPEC § 47) : bloc de la fiche et traits des courbes.
	for _, c := range []struct {
		il    time.Duration
		typ   string
		texte string
	}{
		{5 * time.Hour, "paquets", "openssl 3.0.15-1 → 3.0.15-2, linux-image-amd64 6.8.12-4 → 6.8.12-5, libc6 2.36-9 → 2.36-9+deb12u9"},
		{4*time.Hour + 50*time.Minute, "redemarrage", "Machine redémarrée, noyau 6.8.12-4-pve → 6.8.12-5-pve"},
		{90 * time.Minute, "conteneur", "homeassistant recréé : image home-assistant:2026.11.1 → home-assistant:2026.11.2"},
		{30 * time.Minute, "agent", "mirador-agent 0.2.31 → 0.2.32"},
	} {
		_, _ = s.db.Exec(`INSERT INTO changements(machine, le, type, detail) VALUES ('pve1', ?, ?, ?)`, now.Add(-c.il).Unix(), c.typ, c.texte)
	}
	_, _ = s.db.Exec(`INSERT INTO changements(machine, le, type, detail) VALUES ('vm-docker', ?, 'conteneur', 'traefik recréé : image traefik:v3.0 → traefik:v3.1')`,
		now.Add(-50*time.Hour).Unix())
	var lignes []stockage.Ligne
	for k := 0; k < 60; k++ {
		lignes = append(lignes, stockage.Ligne{T: now.Add(time.Duration(-k) * time.Minute).UnixMilli(), Msg: fmt.Sprintf("Accepted publickey for admin from 192.0.2.%d port 5%03d ssh2", k%7, k),
			Champs: map[string]string{"host": machines[k%5], "job": "journal", "unit": "ssh.service", "level": "info"}})
	}
	// Page Logs (SPEC § 33) : avertissements et erreurs répartis sur 6 h.
	for k := 0; k < 40; k++ {
		ts := now.Add(-time.Duration(k*9+3) * time.Minute).UnixMilli()
		switch {
		case k%5 == 0:
			lignes = append(lignes, stockage.Ligne{T: ts, Msg: fmt.Sprintf("request to backend failed, retrying in 2 s (attempt %d/5)", k%4+1),
				Champs: map[string]string{"host": "vm-docker", "job": "docker", "container": "appli", "level": "warning"}})
		case k%7 == 0:
			lignes = append(lignes, stockage.Ligne{T: ts, Msg: fmt.Sprintf("error: PAM: Authentication failure for illegal user admin from 198.51.100.%d", k),
				Champs: map[string]string{"host": "srv-test", "job": "journal", "unit": "ssh.service", "level": "err"}})
		case k%3 == 0:
			lignes = append(lignes, stockage.Ligne{T: ts, Msg: "authentication failed for user root@pam from 192.0.2.44",
				Champs: map[string]string{"host": "pve1", "job": "journal", "unit": "pvedaemon", "level": "warning"}})
		default:
			lignes = append(lignes, stockage.Ligne{T: ts, Msg: fmt.Sprintf("Started Session %d of User root.", 100+k),
				Champs: map[string]string{"host": machines[k%5], "job": "journal", "unit": "systemd-logind.service", "level": "info"}})
		}
	}
	lignes = append(lignes, stockage.Ligne{T: now.UnixMilli(), Msg: "nginx: [emerg] bind() to 0.0.0.0:443 failed (98: Address already in use)",
		Champs: map[string]string{"host": "vps-web", "job": "journal", "unit": "nginx.service", "level": "err"}})
	// Fiche du conteneur appli (SPEC § 123) : dernières erreurs dans ses logs.
	for k, msg := range []string{"ERROR database connection refused (postgres:5432)", "ERROR database connection refused (postgres:5432)"} {
		lignes = append(lignes, stockage.Ligne{T: now.Add(-time.Duration(4-k) * time.Minute).UnixMilli(), Msg: msg,
			Champs: map[string]string{"host": "vm-docker", "job": "docker", "container": "appli"}})
	}
	// Formats courants, pour voir la coloration des logs (SPEC § 234).
	for k, l := range []struct{ host, cont, msg string }{
		{"vps-web", "nginx", `198.51.100.23 - - [17/Dec/2026:11:21:52 +0100] "GET /nextcloud/index.php/apps/files HTTP/2.0" 200 5124 "-" "Mozilla/5.0 (X11; Linux x86_64)" 0.182s`},
		{"vps-web", "nginx", `203.0.113.9 - - [17/Dec/2026:11:21:50 +0100] "POST /wp-login.php HTTP/1.1" 404 153 "-" "curl/8.5.0"`},
		{"vm-docker", "traefik", `time="2026-12-17T10:21:46Z" level=warn msg="retrying request" attempt=2 backoff=1.5s service=api@docker url=http://10.0.0.12:8080/health`},
		{"vm-docker", "appli", `{"time":"2026-12-17T10:21:44Z","level":"error","msg":"database connection refused","db":"postgres:5432","attempt":3,"status":503,"request_id":"7f3c9a2e-1b4d-4e8a-9c61-2f0d5e8b7a14"}`},
		{"vm-docker", "appli", `{"time":"2026-12-17T10:21:40Z","level":"info","msg":"requête traitée","method":"GET","path":"/api/v1/items","status":200,"duration_ms":12}`},
	} {
		lignes = append(lignes, stockage.Ligne{T: now.Add(-time.Duration(10+k) * time.Minute).UnixMilli(), Msg: l.msg,
			Champs: map[string]string{"host": l.host, "job": "docker", "container": l.cont}})
	}
	// Lignes d'où vient l'alerte « Attaques web » (SPEC § 425).
	for k := range 12 {
		lignes = append(lignes, stockage.Ligne{T: now.Add(-time.Duration(40+k) * time.Minute).UnixMilli(),
			Msg:    fmt.Sprintf(`198.51.100.77 - - "GET /produits?id=%d HTTP/1.1" 403 153 "-" "curl/8.5.0"`, k),
			Champs: map[string]string{"host": "vps-web", "job": "docker", "container": "nginx"}})
	}
	// Noms de conteneurs longs et mots sans coupure (SPEC § 337).
	for k, l := range []struct{ cont, msg string }{
		{"messagerie-dockerisee-webmail-principal-1", "Dec 25 10:43:42 b8f5ac2b9afe webmaild [65]: [ERROR] [we-rm] did not find locale for language: *"},
		{"domotique-extension-volets-roulants-nord", "[2026-12-25T09:43:06.006Z] [ERROR] [account 1] Failed to refresh the devices Error 429 Too many requests, try again later (QUOTA_EXCEEDED)"},
		{"appli", "ERROR jeton " + strings.Repeat("0123456789abcdef", 8)},
	} {
		lignes = append(lignes, stockage.Ligne{T: now.Add(-time.Duration(30+k) * time.Second).UnixMilli(), Msg: l.msg,
			Champs: map[string]string{"host": "vps-web", "job": "docker", "container": l.cont, "stream": "stderr", "level": "err"}})
	}
	_ = s.jx.Ecrire(ctx, lignes)
	// Logs en direct (SPEC § 99) : une ligne toutes les 3 s, comme un agent.
	go func() {
		msgs := []struct{ niveau, msg string }{{"info", "GET /api/sante 200 2ms"}, {"warning", "upstream lent : 1.8 s pour /nextcloud/index.php"},
			{"info", "Accepted publickey for admin from 192.0.2.7 port 51022 ssh2"}, {"error", "connect() failed (111: Connection refused) while connecting to upstream"}}
		for k := 0; ; k++ {
			time.Sleep(3 * time.Second)
			x := msgs[k%len(msgs)]
			_ = s.jx.Ecrire(ctx, []stockage.Ligne{{T: time.Now().UnixMilli(), Msg: x.msg,
				Champs: map[string]string{"host": "vps-web", "unit": "nginx.service", "level": x.niveau, "job": "journal"}}})
		}
	}()
	// Les machines « vivantes » donnent des nouvelles chaque minute, comme
	// de vrais agents ; nas-backup et vm-docker restent muettes (SPEC § 254.3).
	go func() {
		for {
			time.Sleep(time.Minute)
			_, _ = s.db.Exec(`UPDATE machines SET vu_le = ? WHERE vu_le > ? AND nom NOT IN ('nas-backup', 'vm-docker')`,
				time.Now().Unix(), time.Now().Add(-time.Hour).Unix())
		}
	}()
	// Modèles de surveillance (SPEC § 24) : Linux pour le groupe « lan »
	// (disque à 20 %), Machine physique sur pve1 (capteurs à 70 °C) ; Docker,
	// ZFS et Certificats seront proposés par la détection.
	_, _ = s.db.Exec(`INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES ('machines.listes',
		'{"sites":["maison"],"types":["vm"],"groupes":["lan"]}', ?, 'demo') ON CONFLICT(cle) DO NOTHING`, now.Unix())
	_ = modeles.Definir(ctx, s.db, modeles.PorteeGroupe("lan"), "linux", modeles.EtatActif, map[string]float64{"disque_libre_pct": 20}, nil, "demo", now)
	var idPve int64
	_ = s.db.QueryRow(`SELECT id FROM machines WHERE nom = 'pve1'`).Scan(&idPve)
	_ = modeles.Definir(ctx, s.db, modeles.PorteeMachine(idPve), "physique", modeles.EtatActif, map[string]float64{"temp_max": 70}, nil, "demo", now)
	_ = modeles.DefinirServices(ctx, s.db, "linux", []string{"cron.service", "ssh.service"}, "demo", now)
	_ = auth.CreerUtilisateur(ctx, s.db, "admin", auth.RoleAdmin, "une longue phrase de passe", "demo", "", now)
	_ = auth.CreerUtilisateur(ctx, s.db, "stage", auth.RoleLecture, "une longue phrase de passe", "demo", "", now.AddDate(0, 0, -20))
	_ = auth.CreerUtilisateur(ctx, s.db, "ancien-associe", auth.RoleLecture, "une longue phrase de passe", "demo", "", now.AddDate(0, 0, -150))
	_, _ = s.db.Exec(`UPDATE utilisateurs SET totp = 'demo' WHERE nom = 'ancien-associe'`)
	oidcDemo(t, s, now.Unix())
	secret, _ := auth.NouveauSecretTOTP()
	ch, _ := secrets.Chiffrer(s.cle, "console.totp", secret)
	_ = auth.DefinirTOTP(ctx, s.db, "admin", ch, 0, "demo", "", now)
	if f := os.Getenv("DEMO_SECRET"); f != "" {
		_ = os.WriteFile(f, []byte(secret), 0o600)
	}
	d, _ := time.ParseDuration(os.Getenv("DEMO_DUREE"))
	if d == 0 {
		d = 10 * time.Minute
	}
	aProlonger = append(aProlonger, webDemo(ctx, t, s, now, histoWeb)...)
	go prolongerDemo(ctx, s, aProlonger)
	attaquesDemo(t, s)
	t.Logf("interface sur http://%s (admin / une longue phrase de passe)", adr)
	time.Sleep(d)
}

// Flux bloqués de la démo (SPEC § 135) : petite base GéoIP factice,
// 24 h d'historique (écrites par un magasin à l'horloge simulée) et des
// blocages en direct (comptages d'OPNsense et lignes iptables).
var plagesDemo = []struct{ debut, fin, pays string }{
	{"14.0.0.0", "14.255.255.255", "VN"}, {"45.0.0.0", "45.127.255.255", "CN"}, {"45.128.0.0", "45.255.255.255", "RU"},
	{"61.0.0.0", "61.255.255.255", "KR"}, {"89.0.0.0", "89.255.255.255", "NL"}, {"103.0.0.0", "103.255.255.255", "IN"},
	{"159.0.0.0", "159.255.255.255", "SG"}, {"167.0.0.0", "167.255.255.255", "US"}, {"177.0.0.0", "177.255.255.255", "BR"},
	{"185.0.0.0", "185.255.255.255", "DE"},
	// Adresses réservées aux exemples (clients du trafic web de la démo).
	{"192.0.0.0", "192.0.255.255", "BE"}, {"198.51.0.0", "198.51.255.255", "FR"}, {"203.0.0.0", "203.0.255.255", "CA"},
}

func geoDemo(t *testing.T, dossier string) {
	_ = os.MkdirAll(dossier, 0o750)
	var b bytes.Buffer
	zw := gzip.NewWriter(&b)
	// La base exige au moins 1 000 plages : chaque /8 est découpé en /16.
	for _, p := range plagesDemo {
		a, z := netip.MustParseAddr(p.debut).As4(), netip.MustParseAddr(p.fin).As4()
		for b := int(a[1]); b <= int(z[1]); b++ {
			fmt.Fprintf(zw, "%d.%d.0.0,%d.%d.255.255,%s\n", a[0], b, a[0], b, p.pays)
		}
	}
	_ = zw.Close()
	if err := os.WriteFile(filepath.Join(dossier, "dbip-country-lite.csv.gz"), b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

// tirageFlux : un blocage plausible (pays, port et pare-feu pondérés).
func tirageFlux(r *rand.Rand) (string, protocole.FluxBloque) {
	poids := []struct {
		n      int
		prefix string
	}{{30, "45.1"}, {20, "167.94"}, {12, "45.143"}, {10, "89.248"}, {7, "177.71"}, {6, "103.145"}, {5, "14.162"}, {4, "159.89"}, {3, "61.177"}, {3, "185.220"}}
	x := r.IntN(100)
	pre := poids[0].prefix
	for _, p := range poids {
		if x < p.n {
			pre = p.prefix
			break
		}
		x -= p.n
	}
	ip := netip.MustParseAddr(fmt.Sprintf("%s.%d.%d", pre, r.IntN(4), r.IntN(30)+1))
	ports := []int{22, 22, 22, 23, 3389, 445, 443, 5432, 8080, 6379, 5060, 21, 1433}
	f := protocole.FluxBloque{IP: ip, Proto: "tcp", Port: ports[r.IntN(len(ports))], N: 1 + r.IntN(3)}
	if f.Port == 5060 {
		f.Proto = "udp"
	}
	// DEMO_PAREFEU=12 : une part des blocages sur des machines en plus,
	// pour voir un parc de plus de 8 pare-feu (SPEC § 140).
	if n, _ := strconv.Atoi(os.Getenv("DEMO_PAREFEU")); n > 4 && r.IntN(4) == 0 {
		k := 5 + r.IntN(n-4)
		f.Interface, f.Regle = "eth0", "DROP_IN:"
		return fmt.Sprintf("srv-%02d", k), f
	}
	switch y := r.IntN(10); {
	case y < 6:
		f.Interface, f.Regle = "igb0", "règle 81"
		return "fw", f
	case y < 8:
		f.Interface, f.Regle = "eth0", "DROP_IN:"
		return "vps-web", f
	case y < 9:
		f.Interface, f.Regle = "ens18", "DROP_IN:"
		return "srv-test", f
	default:
		f.Interface, f.Regle = "vmbr0", "DROP_IN:"
		return "pve1", f
	}
}

func fluxDemo(t *testing.T, s *Serveur) {
	ctx, now := context.Background(), time.Now()
	r := rand.New(rand.NewPCG(7, 26))
	h := now.Add(-25 * time.Hour).Truncate(time.Hour)
	horloge := h
	histo, err := fluxbloques.Nouveau(ctx, fluxbloques.Options{DB: s.dbFlux[0], Pays: s.geo.Pays, Detail: true, Maintenant: func() time.Time { return horloge }})
	if err != nil {
		t.Fatal(err)
	}
	for ; h.Before(now.Truncate(time.Hour)); h = h.Add(time.Hour) {
		horloge = h.Add(30 * time.Minute)
		n := 900 + r.IntN(400)
		if h.Hour() == 3 { // un balayage massif dans la nuit
			n *= 4
		}
		for range n {
			pf, f := tirageFlux(r)
			histo.Recevoir(pf, f, horloge)
		}
		horloge = h.Add(time.Hour + time.Minute)
		histo.Ecrire(ctx, false)
	}
	// Dernière heure : seaux d'une minute du vrai magasin (avec un pic).
	for k := 59; k >= 1; k-- {
		n := 15 + r.IntN(12)
		if k == 18 {
			n = 70
		}
		for range n {
			pf, f := tirageFlux(r)
			if k == 18 {
				f.IP, f.Port = netip.MustParseAddr("89.248.165.73"), 5432
			}
			s.flux.Entrants.Recevoir(pf, f, now.Add(-time.Duration(k)*time.Minute))
		}
	}
	// Réglage « Pare-feu » (SPEC § 136) : sortants lus sur fw et vps-web,
	// lignes gardées sur vps-web, lecture coupée sur nas-backup.
	// Sondes HetrixTools inventées (SPEC § 329) : la démonstration ne télécharge rien.
	sondes := make([]string, 0, 103)
	for i := range 103 {
		sondes = append(sondes, fmt.Sprintf(`"167.94.%d.%d"`, 1+i/50, 1+i%50))
	}
	_, _ = s.db.Exec(`INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES ('flux.blocage.hetrix', ?, ?, 'demo')`,
		fmt.Sprintf(`{"le":%d,"ips":[%s]}`, time.Now().Unix(), strings.Join(sondes, ",")), time.Now().Unix())
	// Liste de blocage publiée et scripts des VPS (SPEC § 336) : celui de vps-mail est trop vieux.
	_, _ = s.db.Exec(`INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES ('flux.blocage', ?, ?, 'demo')`,
		fmt.Sprintf(`{"actif":true,"min_pare_feux":2,"min_blocages":500,"min_ssh":20,"jours":7,"hetrix":true,"jeton":"%064d",`+
			`"ajouts":[{"ip":"89.248.165.73","jusqu":%d,"par":"admin"},{"ip":"103.4.8.15","jusqu":%d,"par":"admin"},{"ip":"45.143.203.10","jusqu":4102444800,"par":"web:admin"}],`+
			`"plages":[{"ip":"198.18.7.0/24","jusqu":%d,"par":"admin"}]}`, 0, now.Add(5*24*time.Hour).Unix(), now.Add(26*24*time.Hour).Unix(), now.Add(12*24*time.Hour).Unix()), now.Unix())
	lecteur := func(nom string, le time.Time, version, bloques int) string {
		jours := fmt.Sprintf(`"%s":%d`, le.UTC().Format(time.DateOnly), bloques)
		for j := 1; j < 24 && bloques > 0; j++ { // courbe des 30 jours (SPEC § 455)
			jours += fmt.Sprintf(`,"%s":%d`, le.UTC().AddDate(0, 0, -j).Format(time.DateOnly), bloques*(40+(j*37)%75)/100)
		}
		return fmt.Sprintf(`"%s":{"nom":"%s","ip":"198.51.100.7","premiere":%d,"le":%d,"n":600,"version":%d,"paquets":{%s}}`,
			nom, nom, le.Add(-150*time.Hour).Unix(), le.Unix(), version, jours)
	}
	_, _ = s.db.Exec(`INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES ('flux.blocage.lecteurs', ?, ?, 'demo')`,
		"{"+lecteur("vps-web", now.Add(-4*time.Minute), 3, 1840)+","+lecteur("vps-mail", now.Add(-11*time.Minute), 1, 0)+"}", now.Unix())
	_, _ = s.db.Exec(`INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES ('parefeu', ?, ?, 'demo')`,
		`{"fw":{"lecture":"auto","entrants":true,"sortants":true},"vps-web":{"lecture":"auto","entrants":true,"sortants":true,"garder_lignes":true},`+
			`"nas-backup":{"lecture":"non","entrants":true}}`, now.Unix())
	{
		// Hébergeurs inventés (SPEC § 326) : adresses à confirmer rangées par réseau.
		// Écrits une fois la liste publiée : avant, le serveur efface cette base.
		var b bytes.Buffer
		zw := gzip.NewWriter(&b)
		fmt.Fprint(zw, "45.1.0.0,45.1.1.255,64510,\"Exemple Cloud (Asie)\"\n45.1.2.0,45.1.3.255,64511,\"Hebergeur Demo SARL\"\n"+
			"45.143.0.0,45.143.255.255,64512,\"VPS Discount Ltd\"\n89.248.0.0,89.248.255.255,64513,\"Scan Research BV\"\n185.220.0.0,185.220.255.255,64514,\"Relais Anonymes e.V.\"\n")
		_ = zw.Close()
		if err := os.WriteFile(filepath.Join(s.cfg.Donnees, "geoip", "dbip-asn-lite.csv.gz"), b.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// Connexions SSH ratées (SPEC § 328).
	for ip, n := range map[string]int{"203.0.113.18": 64, "185.220.4.7": 212, "185.220.4.9": 41, "89.248.9.3": 88} {
		for range n {
			s.flux.SSH.Lignes([]stockage.Ligne{{Msg: "Failed password for root from " + ip + " port 4022 ssh2",
				Champs: map[string]string{"job": "journal", "unit": "ssh.service", "host": "vps-web"}}})
		}
	}
	s.flux.SSH.Ecrire(ctx)
	s.flux.DefinirReglages(map[string]fluxbloques.Reglage{"fw": {Lecture: "auto", Entrants: true, Sortants: true},
		"vps-web": {Lecture: "auto", Entrants: true, Sortants: true, GarderLignes: true}, "nas-backup": {Lecture: "non", Entrants: true}})
	// Pare-feu relevé par l'assistant root : journalisation présente, sans
	// limite, absente, ufw.
	var pf []stockage.Serie
	serie := func(nom string, v float64, etq ...string) {
		sr := stockage.Serie{Labels: []stockage.Label{{Nom: "__name__", Valeur: nom}}}
		for j := 0; j+1 < len(etq); j += 2 {
			sr.Remplacer(etq[j], etq[j+1])
		}
		for k := 0; k < 10; k++ {
			sr.Points = append(sr.Points, stockage.Point{T: now.Add(-time.Duration(k) * time.Minute).UnixMilli(), V: v})
		}
		pf = append(pf, sr)
	}
	for _, x := range []struct {
		m, outil         string
		log, sans        float64
		prefixe, gestion string
	}{{"srv-test", "iptables", 2, 0, "DROP_IN:", ""}, {"vps-web", "iptables", 1, 1, "[UFW BLOCK]", "ufw"},
		{"pve1", "nftables", 0, 0, "", ""}, {"vm-docker", "iptables", 1, 1, "DROP_IN:", ""}} {
		serie("node_firewall_input_rules", 12, "instance", x.m, "tool", x.outil, "policy", "DROP")
		serie("node_firewall_input_policy_drop", 1, "instance", x.m, "tool", x.outil, "policy", "DROP")
		serie("node_firewall_log_rules", x.log, "instance", x.m, "tool", x.outil)
		serie("node_firewall_log_rules_unlimited", x.sans, "instance", x.m, "tool", x.outil)
		if x.prefixe != "" {
			serie("node_firewall_log_prefix", 1, "instance", x.m, "prefix", x.prefixe)
		}
		if x.gestion != "" {
			serie("node_firewall_manager", 1, "instance", x.m, "name", x.gestion)
		}
	}
	_ = s.met.Ecrire(ctx, pf)
	// Sortants de la dernière heure (fw : machines du LAN ; vps-web).
	for k := 59; k >= 1; k-- {
		for range 2 + r.IntN(4) {
			pf, f := tirageFlux(r)
			if pf != "fw" && pf != "vps-web" {
				pf = "fw"
			}
			f.Sens, f.Source = protocole.Sortant, netip.MustParseAddr(fmt.Sprintf("192.168.35.%d", 2+r.IntN(6)))
			f.Port = []int{25, 53, 6667, 4444, 3389, 443}[r.IntN(6)]
			s.flux.Sortants.Recevoir(pf, f, now.Add(-time.Duration(k)*time.Minute))
		}
	}
	// Direct : comptages du collecteur (fw) toutes les 10 s, lignes iptables au fil de l'eau.
	go func() {
		for k := 0; ; k++ {
			time.Sleep(time.Duration(300+r.IntN(900)) * time.Millisecond)
			pf, f := tirageFlux(r)
			if pf == "fw" {
				s.flux.Lignes(true, []stockage.Ligne{{T: time.Now().UnixMilli(), Msg: protocole.LigneFlux(f),
					Champs: map[string]string{"host": "fw", "ident": protocole.IdentFlux}}})
				continue
			}
			f.N = 1
			s.flux.Lignes(false, []stockage.Ligne{{T: time.Now().UnixMilli(),
				Msg:    fmt.Sprintf("[%d.1] %s IN=%s OUT= MAC=00 SRC=%s DST=192.0.2.1 PROTO=%s SPT=4444 DPT=%d", 1000+k, f.Regle, f.Interface, f.IP, strings.ToUpper(f.Proto), f.Port),
				Champs: map[string]string{"host": pf, "ident": "kernel"}}})
		}
	}()
}

// prolongerDemo : chaque minute, un point de plus « maintenant » pour
// chaque série de la démo, comme le feraient les agents et le collecteur :
// sans lui, les mesures sortent de la fenêtre des requêtes (5 à 15 min)
// et la vitesse des câbles ou la CPU disparaissent du schéma. Une série qui
// ne fait que monter (compteur) continue sur sa pente ; les autres gardent
// leur dernière valeur. Les séries écrites « en avance » attendent leur
// dernier point.
func prolongerDemo(ctx context.Context, s *Serveur, lots []stockage.Serie) {
	// Pente de chaque série, calculée une fois : 0 si elle ne fait pas que monter.
	pentes := make([]float64, len(lots))
	for i, sr := range lots {
		n := len(sr.Points)
		if n < 2 {
			continue
		}
		if time.Since(time.UnixMilli(sr.Points[n-1].T)) > 2*time.Hour { // déjà arrêtée : le reste
			lots[i].Points = nil
			continue
		}
		premier, dernier := sr.Points[0], sr.Points[n-1]
		monte := dernier.V > premier.V && dernier.T > premier.T
		for k := 1; k < n && monte; k++ {
			monte = sr.Points[k].V >= sr.Points[k-1].V
		}
		if monte {
			pentes[i] = (dernier.V - premier.V) / float64(dernier.T-premier.T)
		}
	}
	for {
		time.Sleep(time.Minute)
		maintenant := time.Now().UnixMilli()
		var neufs []stockage.Serie
		for i := range lots {
			sr := &lots[i]
			n := len(sr.Points)
			if n == 0 || sr.Points[n-1].T >= maintenant {
				continue
			}
			dernier := sr.Points[n-1]
			p := stockage.Point{T: maintenant, V: dernier.V + pentes[i]*float64(maintenant-dernier.T)}
			sr.Points = []stockage.Point{p} // seul le dernier point sert ensuite
			neufs = append(neufs, stockage.Serie{Labels: sr.Labels, Points: []stockage.Point{p}})
		}
		_ = s.met.Ecrire(ctx, neufs)
	}
}

// marcheDemo : une mise à jour et un plantage inventés (SPEC § 553).
func marcheDemo(t *testing.T, dossier string) {
	n := time.Now().Unix()
	_ = os.MkdirAll(dossier, 0o700)
	if err := os.WriteFile(filepath.Join(dossier, "marche.json"), fmt.Appendf(nil, `{"demarre":%d,"arrete":%d,"version":"0.55.2","arrets":[
		{"le":%d,"repris":%d,"cause":"maj","version":"0.55.2"},
		{"le":%d,"repris":%d,"cause":"erreur","detail":"panic: runtime error: index out of range [3] with length 3 (server/exemple.f)","version":"0.55.2"}]}`,
		n-6*3600, n-20, n-3*86400, n-3*86400+25, n-6*3600-70, n-6*3600), 0o600); err != nil {
		t.Fatal(err)
	}
}

// machinesDemo : les machines suivies par un agent.
var machinesDemo = []string{"srv-test", "pve1", "vps-web", "nas-backup", "vm-docker"}

// alertesAnciennesDemo : alertes ouvertes depuis longtemps (SPEC § 281),
// écrites avant le démarrage : le moteur les relit comme après un
// redémarrage.
func alertesAnciennesDemo(t *testing.T, dossier string) {
	t.Helper()
	_ = os.MkdirAll(dossier, 0o700)
	db, err := base.Ouvrir(filepath.Join(dossier, "mirador.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx, now := context.Background(), time.Now()
	if _, err := base.Migrer(ctx, db, dossier); err != nil {
		t.Fatal(err)
	}
	if _, err := alertes.Enregistrer(ctx, db, []alertes.Regle{{Nom: "PartitionSauvegardes", Groupe: "perso", Expr: `node_load5{instance=~"pve1|vps-web"} > -1`,
		Gravite: alertes.Avertissement, Active: true, Origine: "interface", Intervalle: alertes.Duree(time.Minute),
		// Les mesures sont écrites après le démarrage. La règle passe à la 39e
		// seconde de chaque minute : sans « garder », l'alerte se terminait si la
		// démonstration démarrait juste avant (raté de l'essai GitHub du 30/12).
		Garder: alertes.Duree(5 * time.Minute)}}, "demo", now); err != nil {
		t.Fatal(err)
	}
	// Dès maintenant : l'alerte d'une machine inconnue se termine au premier contrôle.
	for i, m := range machinesDemo {
		if _, err := db.Exec(`INSERT INTO machines(nom, statut, cree_le, vu_le, site, env, groupe, version_agent, architecture, derniere_ip)
			VALUES (?, 'approuvee', ?, ?, 'maison', 'vm', 'lan', '0.5.0', 'amd64', '192.0.2.1')`, m, now.Unix()-86400, now.Unix()-int64(i*100)); err != nil {
			t.Fatal(err)
		}
	}
	for i, m := range []string{"pve1", "vps-web"} {
		debut, par, le := now.AddDate(0, 0, -12-9*i).UnixMilli(), "", int64(0)
		if i == 1 {
			par, le = "admin", now.AddDate(0, 0, -20).UnixMilli()
		}
		if _, err := db.Exec(`INSERT INTO alertes(regle, etiquettes, gravite, etat, debut, active_le, resume, valeur_max, acquittee_par, acquittee_le)
			VALUES ('PartitionSauvegardes', ?, 'warning', 'active', ?, ?, ?, 91, ?, ?)`,
			`{"alertname":"PartitionSauvegardes","env":"vm","instance":"`+m+`","job":"integrations/unix","severity":"warning","site":"maison"}`,
			debut, debut, "Partition /srv presque pleine sur "+m, par, le); err != nil {
			t.Fatal(err)
		}
	}
}

// demoBilan : contrôles, traces et dossiers choisis (SPEC § 511 à 513).
func demoBilan(ajout func(machine, nom string, v float64, etq ...string)) {
	tous := []string{"noyau-memoire", "noyau-secrets", "noyau-liens", "noyau-copies", "noyau-bpf", "confinement", "reseau-detours", "reseau-usurpation", "reseau-saturation",
		"comptes-sans-mdp", "comptes-mdp-faible", "droits-shadow", "droits-comptes", "droits-cles-hote", "droits-taches", "droits-programmes", "droits-personnels", "droits-tmp",
		"maj-auto", "depots", "essais-ssh", "logs-gardes"}
	rates := map[string]map[string]string{
		"vps-web":    {"reseau-detours": "net.ipv4.conf.all.accept_redirects=1", "noyau-secrets": "kernel.kptr_restrict=0", "essais-ssh": ""},
		"pve1":       {"noyau-secrets": "kernel.kptr_restrict=0, kernel.dmesg_restrict=0", "partage-nfs": "/srv/partage"},
		"vm-docker":  {"socket-docker": "/run/docker.sock", "maj-auto": "", "droits-personnels": "/home/debian"},
		"nas-backup": {},
	}
	for m, l := range rates {
		for _, id := range tous {
			if _, ok := l[id]; !ok && (m != "pve1" || id != "maj-auto") {
				ajout(m, "mirador_controle", 1, "id", id, "detail", "")
			}
		}
		for id, detail := range l {
			ajout(m, "mirador_controle", 0, "id", id, "detail", detail)
		}
		ajout(m, "mirador_dossiers_lus", 1)
	}
	ajout("vps-web", "mirador_programme_suspect", 1, "motif", "tmp", "chemin", "/tmp/.X11/kworkerds", "conteneur", "", "compte", "www-data")
	ajout("vm-docker", "mirador_programme_suspect", 2, "motif", "efface", "chemin", "/usr/bin/containerd-shim-runc-v2", "conteneur", "", "compte", "root")
	ajout("vps-web", "mirador_dossier_suivi", 34, "genre", "choisi", "dossier", "/etc/nginx")
	ajout("vps-web", "mirador_dossier_ecarte", 1, "dossier", "/var/www", "raison", "trop")
	ajout("vps-web", "mirador_suid_ecarte", 1, "dossier", "/home", "raison", "trop")
}
