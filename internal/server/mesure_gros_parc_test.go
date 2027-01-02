// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/storage"
	"github.com/prometheus/prometheus/tsdb"
	"github.com/prometheus/prometheus/tsdb/chunkenc"

	"mirador-stack/internal/server/auth"
	"mirador-stack/internal/server/config"
	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/secrets"
	essais "mirador-stack/internal/sondes"
)

// serieGrosParc : une série inventée. Stable : valeur qui ne bouge pas, donc
// envoyée toutes les 2 min par les agents (SPEC § 100).
type serieGrosParc struct {
	etq    labels.Labels
	stable bool
	f      func(ms int64) float64
}

// seriesGrosParc : nb machines (dont une sur 30 est un hôte Proxmox de 40 VM),
// deux disques une fois sur deux, trois conteneurs, des sondes, des onduleurs.
func seriesGrosParc(nb int) (l []serieGrosParc, sondes []essais.Sonde) {
	const gio = float64(1 << 30)
	ajouter := func(stable bool, f func(int64) float64, etq ...string) {
		l = append(l, serieGrosParc{labels.FromStrings(etq...), stable, f})
	}
	fixe := func(v float64) func(int64) float64 { return func(int64) float64 { return v } }
	compteur := func(parSeconde float64) func(int64) float64 {
		return func(ms int64) float64 { return float64(ms-1.7e12) / 1000 * parSeconde }
	}
	ondule := func(base, part float64, n int) func(int64) float64 {
		return func(ms int64) float64 { return math.Round(base * (1 + part*math.Sin(float64(ms)/7e6+float64(n)))) }
	}
	hotes := max(nb/30, 1)
	for m := range nb {
		nom := nomGrosParc(m)
		p := func(stable bool, serie string, f func(int64) float64, etq ...string) {
			ajouter(stable, f, append([]string{"__name__", serie, "instance", nom, "job", "integrations/unix"}, etq...)...)
		}
		p(true, "node_uname_info", fixe(1), "nodename", nom, "release", "6.1.0")
		p(true, "node_os_info", fixe(1), "id", "debian", "version_id", "12", "pretty_name", "Debian GNU/Linux 12 (bookworm)")
		p(true, "mirador_agent_info", fixe(1), "version", "0.65.0")
		p(true, "node_boot_time_seconds", fixe(1.79e9))
		p(true, "node_memory_MemTotal_bytes", fixe(8*gio))
		p(false, "node_memory_MemAvailable_bytes", ondule(4*gio, .3, m))
		p(false, "node_load5", ondule(100, .5, m))
		for _, mode := range []string{"idle", "user", "system", "iowait"} {
			p(false, "node_cpu_seconds_total", compteur(map[string]float64{"idle": .8, "user": .12, "system": .06, "iowait": .02}[mode]), "cpu", "0", "mode", mode)
		}
		for _, fs := range []string{"/", "/var"} {
			p(false, "node_filesystem_avail_bytes", ondule(20*gio, .1, m), "mountpoint", fs, "fstype", "ext4", "device", "/dev/sda1")
			p(true, "node_filesystem_size_bytes", fixe(40*gio), "mountpoint", fs, "fstype", "ext4", "device", "/dev/sda1")
		}
		p(false, "node_network_receive_bytes_total", compteur(1e5), "device", "eth0")
		p(false, "node_network_transmit_bytes_total", compteur(1e4), "device", "eth0")
		p(false, "node_disk_read_bytes_total", compteur(1e5), "device", "sda")
		p(false, "node_disk_written_bytes_total", compteur(1e5), "device", "sda")
		for _, svc := range []string{"ssh.service", "cron.service", "nginx.service"} {
			p(true, "node_systemd_unit_enabled_active", fixe(1), "name", svc)
			p(false, "node_systemd_service_restart_total", fixe(0), "name", svc)
		}
		for k := range 3 {
			ct := []string{"name", fmt.Sprintf("app%d", k), "project", "site"}
			p(false, "node_docker_container_running", fixe(1), ct...)
			p(false, "node_docker_container_cpu_seconds_total", compteur(.05), ct...)
			p(true, "node_docker_container_restart_count", fixe(2), ct...)
			p(false, "node_docker_container_network_receive_bytes_total", compteur(3e4), ct...)
			p(false, "node_docker_container_network_transmit_bytes_total", compteur(2e4), ct...)
		}
		if m%2 == 0 {
			for _, d := range []string{"sda", "sdb"} {
				p(true, "smartctl_device_smart_status", fixe(1), "device", d)
				p(false, "smartctl_device_temperature", ondule(38, .1, m), "device", d)
				p(false, "smartctl_device_power_on_seconds", compteur(1), "device", d)
				for _, a := range []string{"Reallocated_Sector_Ct", "Current_Pending_Sector", "Offline_Uncorrectable", "Reported_Uncorrect", "UDMA_CRC_Error_Count",
					"Raw_Read_Error_Rate", "Spin_Up_Time", "Start_Stop_Count", "Seek_Error_Rate", "Power_Cycle_Count", "Load_Cycle_Count", "Temperature_Celsius"} {
					p(true, "smartctl_device_attribute", fixe(0), "device", d, "attribute_name", a, "attribute_value_type", "raw")
				}
			}
		}
		if m%5 == 0 {
			p(false, "mirador_bmc_puissance_watts", ondule(180, .2, m))
		}
		if m < hotes {
			for v := range 40 {
				id, typ := strconv.Itoa(100+v), "qemu"
				if v%4 == 3 {
					typ = "lxc"
				}
				g := []string{"id", id, "type", typ}
				p(true, "mirador_pve_invite_info", fixe(1), append(g, "nom", nomGrosParc(hotes+m*40+v))...)
				p(true, "mirador_pve_invite_en_marche", fixe(1), g...)
				p(true, "mirador_pve_invite_coeurs", fixe(8), g...)
				p(true, "mirador_pve_invite_memoire_max_octets", fixe(8*gio), g...)
				p(false, "mirador_pve_invite_memoire_octets", ondule(5*gio, .1, v), g...)
				p(false, "mirador_pve_invite_cpu_secondes_total", compteur(.6), g...)
				p(false, "mirador_pve_invite_reseau_recus_octets_total", compteur(4e4), g...)
				p(false, "mirador_pve_invite_reseau_envoyes_octets_total", compteur(1e4), g...)
			}
		}
	}
	for k := range nb / 2 { // les deux premières : connexion Internet
		x := essais.Sonde{Nom: fmt.Sprintf("Site %03d", k), Type: essais.TCP, Cible: fmt.Sprintf("10.0.%d.%d:443", k/250, k%250), Depuis: nomGrosParc(nb - 1)}
		if k < 2 {
			x.Type, x.Cible = essais.Ping, []string{"1.1.1.1", "9.9.9.9"}[k]
		}
		sondes = append(sondes, x)
		e := []string{"instance", x.Depuis, "job", "sondes", "sonde", x.Nom, "type", string(x.Type), "cible", x.Cible}
		ajouter(true, fixe(1), append([]string{"__name__", "mirador_sonde_succes"}, e...)...)
		ajouter(false, func(ms int64) float64 { return .02 + float64(ms/60000%9)/1000 }, append([]string{"__name__", "mirador_sonde_duree_secondes"}, e...)...)
	}
	return l, sondes
}

func nomGrosParc(m int) string { return fmt.Sprintf("srv-%04d", m) }

// ecrireGrosParc remplit une base de [debut, fin[, un point par pas (les
// valeurs stables : toutes les 2 min au plus vite).
func ecrireGrosParc(t *testing.T, dossier string, l []serieGrosParc, debut, fin time.Time, pas time.Duration) {
	t.Helper()
	o := tsdb.DefaultOptions()
	o.RetentionDuration, o.WALSegmentSize, o.FloatChunkEncoding = (60 * 24 * time.Hour).Milliseconds(), -1, chunkenc.EncXOR2
	db, err := tsdb.Open(dossier, nil, nil, o, nil)
	if err != nil {
		t.Fatal(err)
	}
	refs := make([]storage.SeriesRef, len(l))
	ctx := context.Background()
	lent := max(pas, 2*time.Minute)
	for i, x := 0, debut; x.Before(fin); i, x = i+1, x.Add(pas) {
		app := db.Appender(ctx)
		for k := range l {
			if l[k].stable && x.Sub(debut)%lent != 0 {
				continue
			}
			if refs[k], err = app.Append(refs[k], l[k].etq, x.UnixMilli(), l[k].f(x.UnixMilli())); err != nil {
				t.Fatal(err)
			}
		}
		if err := app.Commit(); err != nil {
			t.Fatal(err)
		}
		if i%200 == 199 {
			_ = db.Compact(ctx)
		}
	}
	if err := db.CompactHead(tsdb.NewRangeHead(db.Head(), db.Head().MinTime(), db.Head().MaxTime())); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
}

// TestMesureGrosParc (MESURE_GROS=300) : temps de chaque page sur un gros parc
// avec 30 jours de mesures, à la première ouverture puis une fois les
// résultats gardés. TestMesureGrandParc n'a que 2 h de mesures : il ne voit
// pas les pages qui relisent des jours entiers.
func TestMesureGrosParc(t *testing.T) {
	nb, _ := strconv.Atoi(os.Getenv("MESURE_GROS"))
	if nb == 0 {
		t.Skip("MESURE_GROS non défini")
	}
	dir := t.TempDir()
	cleF := filepath.Join(dir, "cle")
	_ = os.WriteFile(cleF, []byte("AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=\n"), 0o400)
	cfg := config.Defaut()
	cfg.EcouteAgents, cfg.EcouteInterface = portLibre(t), portLibre(t)
	cfg.Donnees, cfg.FichierCle = filepath.Join(dir, "donnees"), cleF
	now, t0 := time.Now().Truncate(time.Minute), time.Now()
	l, sondes := seriesGrosParc(nb)
	met := filepath.Join(cfg.Donnees, "metriques")
	// MESURE_BASE : dossier où garder les mesures inventées (une minute à
	// écrire), pour les essais suivants ; elles vont trois heures en avance.
	base := os.Getenv("MESURE_BASE")
	if base == "" {
		base = met
	}
	if _, err := os.Stat(base); err != nil {
		fin, coupe := make(chan struct{}), now.Add(-24*time.Hour).Truncate(5*time.Minute)
		go func() {
			defer close(fin)
			ecrireGrosParc(t, filepath.Join(base, "agrege"), l, coupe.Add(-29*24*time.Hour), coupe, 5*time.Minute)
		}()
		ecrireGrosParc(t, filepath.Join(base, "brut"), l, now.Add(-7*24*time.Hour+10*time.Minute), now.Add(3*time.Hour), time.Minute)
		<-fin
		_ = os.WriteFile(filepath.Join(base, "agrege", "progression"), []byte(strconv.FormatInt(coupe.UnixMilli(), 10)+"\n"), 0o600)
		t.Logf("%d machines, %d séries écrites en %v", nb, len(l), time.Since(t0).Round(time.Second))
	}
	if base != met {
		if err := os.CopyFS(met, os.DirFS(base)); err != nil {
			t.Fatal(err)
		}
	}
	s, err := Demarrer(context.Background(), cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Arreter()
	ctx := context.Background()
	for m := range nb {
		_, _ = s.db.Exec(`INSERT INTO machines(nom, statut, cree_le, vu_le, site, groupe, version_agent, architecture) VALUES (?, 'approuvee', 1, ?, ?, ?, '0.65.0', 'amd64')`,
			nomGrosParc(m), now.Unix(), fmt.Sprintf("site-%d", m%10), []string{"web", "base", "dmz"}[m%3])
	}
	_, _ = s.db.Exec(`UPDATE machines SET type = 'collecteur' WHERE nom = ?`, nomGrosParc(nb-1))
	if err := flotte.EnregistrerSondes(ctx, s.db, sondes, "test", now); err != nil {
		t.Fatal(err)
	}
	_ = auth.CreerUtilisateur(ctx, s.db, "admin", auth.RoleAdmin, "une longue phrase de passe", "test", "", now)
	secret, _ := auth.NouveauSecretTOTP()
	ch, _ := secrets.Chiffrer(s.cle, "console.totp", secret)
	_ = auth.DefinirTOTP(ctx, s.db, "admin", ch, 0, "test", "", now)
	n := &navigateur{t: t, base: "http://" + cfg.EcouteInterface, c: &http.Client{Timeout: 120 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	n.faire(http.MethodPost, "/login", url.Values{"nom": {"admin"}, "mot_de_passe": {"une longue phrase de passe"}})
	_, corps, _ := n.faire(http.MethodGet, "/login/code", nil)
	code, _ := auth.CodeTOTP(secret, time.Now())
	n.faire(http.MethodPost, "/login/code", url.Values{"csrf": {reCSRFe2e.FindStringSubmatch(corps)[1]}, "code": {code}})
	time.Sleep(12 * time.Second) // liste des machines lue par les alertes (toutes les 10 s), tâches de fond
	var m0, m1 runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&m0)
	pages := strings.Fields(envOu("MESURE_PAGES", pagesGrosParc))
	type mesure struct {
		page       string
		une, deux  time.Duration
		ko, code   int
		incomplete bool
	}
	var ms []mesure
	lent := 300 * time.Millisecond
	for _, p := range pages {
		x := mesure{page: p}
		d := time.Now()
		var c string
		x.code, c, _ = n.faire(http.MethodGet, p, nil)
		x.une, x.ko = time.Since(d), len(c)/1024
		x.incomplete = strings.Contains(c, "peut-être incomplète") || strings.Contains(c, "incompl&egrave;te")
		d = time.Now()
		n.faire(http.MethodGet, p, nil)
		x.deux = time.Since(d)
		ms = append(ms, x)
	}
	runtime.ReadMemStats(&m1)
	sort.SliceStable(ms, func(i, j int) bool { return ms[i].une > ms[j].une })
	var b strings.Builder
	for _, x := range ms {
		note := ""
		if x.une > lent {
			note = " LENTE"
		}
		if x.incomplete {
			note += " INCOMPLÈTE"
		}
		if x.code != 200 {
			note += " code " + strconv.Itoa(x.code)
		}
		fmt.Fprintf(&b, "%9v %9v %6d Ko  %s%s\n", x.une.Round(time.Millisecond), x.deux.Round(time.Millisecond), x.ko, x.page, note)
	}
	t.Logf("mémoire prise au total : %d Mo\n  1re fois    2e fois\n%s", (m1.TotalAlloc-m0.TotalAlloc)>>20, b.String())
}

// pagesGrosParc : pages mesurées.
const pagesGrosParc = `/ /fragments/home /machines /machines?vue=liste /machines?filtre=problemes /machines/srv-0000 /machines/srv-0100 /machines/srv-0000/live
/machines/srv-0100/impact /inventory /disks /vm-sizing /deadlines /recovery /system-updates /containers /containers/space /containers?machine=srv-0100
/containers/srv-0100/app0 /probes /probes?vue=etat /probes?vue=disponibilite /probes/Site%20001 /applications /services /services/ssh.service
/alerts /alerts?vue=historique /alerts?machine=srv-0100 /fragments/alerts /incidents /outages /uptime /uptime?periode=30 /uptime?periode=90 /events
/rules /rules/new /rules/history /mute /logs /logs?periode=24h /tasks /backups /updates /bandwidth /bandwidth?periode=24h /bandwidth?periode=7j
/network-map /network-map?vue=hebergement /network-map?vue=debits /internet /internet?periode=30 /energy /databases /web-traffic /web-traffic?periode=7j
/web-traffic/requests /blocked-flows /cybersecurity /cybersecurity?vue=points /cybersecurity?vue=machines&machines=toutes /cybersecurity?vue=chronologie&periode=7j
/crowdsec /mail /tunnels /domains /wall /mirador-health /items /integrations /compare?a=srv-0100&b=srv-0101 /monthly-report
/dashboards /dashboards/serveurs-linux /dashboards/serveurs-linux?periode=7d /dashboards/serveurs-linux?periode=30d /dashboards/conteneur /dashboards/proxmox
/dashboards/proxmox?periode=30d /settings /settings/agents /settings/retention /settings/sites /settings/notifications /settings/interface`
