// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"fmt"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/storage"
	"github.com/prometheus/prometheus/tsdb"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/auth"
	"mirador-stack/internal/server/base"
	"mirador-stack/internal/server/changements"
	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/fluxbloques"
	"mirador-stack/internal/server/notif"
)

// Essais des corrections du lot 8 (relecture du 25/12, bugs 44 à 46, 73 à 80
// et 99). Données inventées.

// pointLot8 : une valeur d'une série à l'heure du banc.
type pointLot8 struct {
	v   float64
	etq []string // nom de la métrique, puis étiquettes
}

func (b *banc) poserLot8(t *testing.T, pts ...pointLot8) {
	t.Helper()
	db, err := tsdb.Open(t.TempDir(), nil, nil, tsdb.DefaultOptions(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	app := db.Appender(context.Background())
	for _, p := range pts {
		if _, err := app.Append(0, labels.FromStrings(append([]string{"__name__"}, p.etq...)...), b.h.maintenant().UnixMilli(), p.v); err != nil {
			t.Fatal(err)
		}
	}
	if err := app.Commit(); err != nil {
		t.Fatal(err)
	}
	b.c.lecteur = alertes.NouveauLecteur(db, nil)
	b.c.cache.tout = map[string]entreeRequete{}
}

// tableauLot8 : lignes d'un panneau « tableau », cellules séparées par « | ».
func (b *banc) tableauLot8(t *testing.T, tableau, titre string) []string {
	t.Helper()
	tb := tableauxDepart[tableau]
	for _, r := range tb.Rangees {
		for i := range r.Panneaux {
			p := &r.Panneaux[i]
			if p.Titre != titre || p.Type != PanneauTableau {
				continue
			}
			vp := vuePanneau{P: p}
			if err := b.c.remplirPanneau(context.Background(), &vp, valsTous(tb), time.Minute, time.Hour, b.h.maintenant()); err != nil {
				t.Fatal(err)
			}
			var out []string
			for _, l := range vp.Lignes {
				var x []string
				for _, v := range l {
					x = append(x, v.Texte)
				}
				out = append(out, strings.Join(x, "|"))
			}
			return out
		}
	}
	t.Fatalf("panneau %q introuvable", titre)
	return nil
}

// Bug 44 : un NAS, un disque ou un appareil UniFi tient sur une ligne ; deux
// disques ou deux appareils ne sont jamais mélangés.
func TestLot8TableauxLignesReunies(t *testing.T) {
	b := nouveauBanc(t)
	s := func(v float64, nom string, etq ...string) pointLot8 {
		return pointLot8{v, append([]string{nom, "job", "snmp"}, etq...)}
	}
	b.poserLot8(t,
		s(1, "modelName", "instance", "nas1", "modelName", "DS920+"), s(1, "version", "instance", "nas1", "version", "DSM 7.2"),
		s(8640000, "sysUpTime", "instance", "nas1"), s(1, "systemStatus", "instance", "nas1"), s(41, "temperature", "instance", "nas1"),
		s(1, "modelName", "instance", "nas2", "modelName", "DS218"), s(2, "systemStatus", "instance", "nas2"),
		s(1, "diskModel", "instance", "nas1", "diskID", "Disk 1", "diskModel", "WD40"), s(1, "diskStatus", "instance", "nas1", "diskID", "Disk 1"),
		s(1, "diskModel", "instance", "nas1", "diskID", "Disk 2", "diskModel", "WD40"), s(5, "diskStatus", "instance", "nas1", "diskID", "Disk 2"),
		s(35, "diskTemperature", "instance", "nas1", "diskID", "Disk 2"),
	)
	l := b.tableauLot8(t, "synology", "NAS")
	if len(l) != 2 || !strings.HasPrefix(l[0], "nas1|DS920+|DSM 7.2|") || !strings.Contains(l[0], "41 °C|Normal") || !strings.HasPrefix(l[1], "nas2|DS218||") || !strings.Contains(l[1], "En panne") {
		t.Errorf("NAS : %q", l)
	}
	l = b.tableauLot8(t, "synology", "Disques")
	if len(l) != 2 || !strings.HasPrefix(l[0], "nas1|Disk 1|WD40|Normal|") || !strings.HasPrefix(l[1], "nas1|Disk 2|WD40|En panne|") || !strings.Contains(l[1], "35 °C") {
		t.Errorf("disques : %q", l)
	}

	// UniFi : une borne sur une ligne ; deux appareils du même nom restent à
	// part, la durée commune sur sa propre ligne.
	info := func(nom, ip string) pointLot8 {
		return pointLot8{1, []string{"unpoller_device_info", "name", nom, "type", "uap", "model", "U6", "version", "6.6", "ip", ip}}
	}
	b.poserLot8(t, info("borne", "10.0.0.2"), pointLot8{7200, []string{"unpoller_device_uptime_seconds", "name", "borne"}},
		info("double", "10.0.0.3"), info("double", "10.0.0.4"), pointLot8{3600, []string{"unpoller_device_uptime_seconds", "name", "double"}})
	l = b.tableauLot8(t, "unifi", "Équipements")
	if len(l) != 4 || !strings.HasPrefix(l[0], "borne|uap|U6|10.0.0.2|6.6|2 h") {
		t.Errorf("UniFi : %q", l)
	}
	for _, x := range l {
		if strings.Contains(x, "10.0.0.3") && (strings.Contains(x, "10.0.0.4") || strings.Contains(x, "1 h")) {
			t.Errorf("deux appareils du même nom mélangés : %q", x)
		}
	}
}

// Bug 45 : l'agent n'envoie plus state="active". Services suggérés et serveurs
// web viennent des services lancés au démarrage, surveillés ou détectés.
func TestLot8ServicesDesMachines(t *testing.T) {
	b := nouveauBanc(t)
	b.poserLot8(t,
		pointLot8{0, []string{"node_systemd_unit_state", "instance", "web1", "name", "nginx.service", "state", "failed"}},
		pointLot8{1, []string{"node_systemd_unit_enabled_active", "instance", "web1", "name", "nginx.service"}},
		pointLot8{0, []string{"node_systemd_unit_enabled_active", "instance", "web1", "name", "arrete.service"}},
		pointLot8{1, []string{protoDetecteLot8, "instance", "web2", "genre", "service", "nom", "caddy.service"}},
		pointLot8{1, []string{protoDetecteLot8, "instance", "web2", "genre", "zfs", "nom", "tank"}},
	)
	ctx, m := context.Background(), b.h.maintenant()
	vus := b.c.servicesParMachine(ctx, m)
	if len(vus) != 2 || !vus["web1"]["nginx.service"] || vus["web1"]["arrete.service"] || !vus["web2"]["caddy.service"] || len(vus["web2"]) != 1 {
		t.Errorf("services : %v", vus)
	}
	if n := b.c.serveursWebVus(ctx, m); n != 2 {
		t.Errorf("serveurs web : %d, 2 attendus", n)
	}
}

const protoDetecteLot8 = "mirador_agent_detecte"

// Bug 46 : un calcul interrompu (page quittée) n'est pas gardé pour les autres.
func TestLot8CalculInterrompuPasGarde(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "pc")
	b.metriquesSimulees(t, []serieTest{
		{[]string{"__name__", "node_cpu_seconds_total", "instance", "pc", "mode", "idle", "cpu", "0"}, func(k int) float64 { return float64(k) * 15 }},
		{[]string{"__name__", "node_docker_container_cpu_seconds_total", "instance", "pc", "name", "ct"}, func(k int) float64 { return float64(k) }},
		{[]string{"__name__", "node_docker_container_risk", "instance", "pc", "name", "ct", "risk", "privilegie", "detail", ""}, constante(1)},
	})
	m := b.h.maintenant()
	ms := []flotte.InfoMachine{{Nom: "pc", Statut: "approuvee"}}
	mesures := map[string]func(ctx context.Context, t time.Time) int{
		"points cyber": func(ctx context.Context, t time.Time) int { n, _ := b.c.nbCyber(ctx, t); return n },
		"chaleur": func(ctx context.Context, t time.Time) (n int) {
			for _, v := range b.c.chaleurParc(ctx, ms, t) {
				n += len(v.Lignes)
			}
			return n
		},
		"petites courbes":            func(ctx context.Context, t time.Time) int { return len(b.c.etincellesParc(ctx, t)) },
		"petites courbes conteneurs": func(ctx context.Context, t time.Time) int { return len(b.c.etincellesConteneurs(ctx, t)) },
		"métriques reçues":           func(ctx context.Context, t time.Time) int { return len(b.c.metriquesRecues(ctx, t)) },
	}
	arrete, stop := context.WithCancel(context.Background())
	stop()
	for nom, f := range mesures {
		f(arrete, m)
		if n := f(context.Background(), m.Add(30*time.Second)); n == 0 {
			t.Errorf("%s : résultat vide gardé après un calcul interrompu", nom)
		}
	}
	// Versions de GitHub : l'annulation n'est pas la réponse de GitHub.
	if _, err := b.c.versionsGitHub(arrete, "exemple/depot", m); err == nil {
		t.Fatal("erreur attendue")
	}
	if b.c.versionsGH.expire.After(m) {
		t.Error("versions GitHub : erreur d'une page quittée gardée")
	}
}

// lectureCoupeeLot8 : base de métriques qui rend « annulé » pour une métrique.
type lectureCoupeeLot8 struct {
	storage.Queryable
	couper *string
}

func (l lectureCoupeeLot8) Querier(a, b int64) (storage.Querier, error) {
	q, err := l.Queryable.Querier(a, b)
	return querierCoupeLot8{q, l.couper}, err
}

type querierCoupeLot8 struct {
	storage.Querier
	couper *string
}

func (q querierCoupeLot8) Select(ctx context.Context, tri bool, h *storage.SelectHints, ms ...*labels.Matcher) storage.SeriesSet {
	for _, m := range ms {
		if *q.couper != "" && m.Name == labels.MetricName && m.Value == *q.couper {
			return storage.ErrSeriesSet(context.Canceled)
		}
	}
	return q.Querier.Select(ctx, tri, h, ms...)
}

// Bug 46, trafic web : une lecture secondaire (durées) coupée ne reste pas
// en cache avec les autres.
func TestLot8TraficWebLectureSecondaire(t *testing.T) {
	b := nouveauBanc(t)
	db := b.metriquesSimulees(t, seriesTraficWebTest())
	couper := "mirador_web_duree_secondes_bucket"
	b.c.lecteur = alertes.NouveauLecteur(lectureCoupeeLot8{db, &couper}, nil)
	fin := b.h.maintenant()
	for _, p := range periodesTW[1:3] { // 1 h (lectures séparées) et 24 h (pas par pas)
		couper = "mirador_web_duree_secondes_bucket"
		if m := b.c.mesuresTW(context.Background(), p, "{}", fin.Add(-p.Duree), fin, true); m.err != nil || len(m.sites) == 0 || len(m.seaux) != 0 {
			t.Fatalf("%s : %v, %d site(s), %d seau(x)", p.Cle, m.err, len(m.sites), len(m.seaux))
		}
		couper = ""
		if m := b.c.mesuresTW(context.Background(), p, "{}", fin.Add(-p.Duree), fin, true); len(m.seaux) == 0 {
			t.Errorf("%s : durées absentes, résultat coupé gardé en cache", p.Cle)
		}
	}
}

// Bug 46 : la page Cybersécurité dit qu'une lecture a échoué, au lieu de
// « Rien à traiter ».
func TestLot8CyberLectureIncomplete(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	b.poserLot8(t)
	const phrase = "Lecture incomplète"
	if _, corps, _ := b.get(c, "/cybersecurity"); strings.Contains(corps, phrase) || !strings.Contains(corps, "Rien à traiter") {
		t.Error("page saine : « Rien à traiter » attendu, sans avertissement")
	}
	if _, err := b.db.Exec(`DROP TABLE ssh_habitudes`); err != nil {
		t.Fatal(err)
	}
	if _, corps, _ := b.get(c, "/cybersecurity"); !strings.Contains(corps, phrase) || strings.Contains(corps, "Rien à traiter") {
		t.Error("lecture ratée : avertissement attendu, sans « Rien à traiter »")
	}
	couper := "node_docker_container_risk"
	vide, err := tsdb.Open(t.TempDir(), nil, nil, tsdb.DefaultOptions(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer vide.Close()
	b.c.lecteur = alertes.NouveauLecteur(lectureCoupeeLot8{vide, &couper}, nil)
	b.c.cache.tout = map[string]entreeRequete{}
	if _, corps, _ := b.get(c, "/cybersecurity?vue=machines"); !strings.Contains(corps, phrase) {
		t.Error("métriques illisibles : avertissement attendu")
	}
}

// Bug 73 : le compteur du menu donne le nombre d'alertes montrées à traiter,
// sans celles que la machine muette ou un parent en panne explique.
func TestLot8CompteurAlertesMasquees(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "web1", "routeur")
	ctx, m := context.Background(), b.h.maintenant()
	if _, err := b.db.Exec(`INSERT INTO dependances(enfant, parent, commentaire, cree_le) VALUES ('machine:web1', 'routeur', '', 1)`); err != nil {
		t.Fatal(err)
	}
	var regles []alertes.Regle
	for i, x := range [][2]string{{"DisquePlein", "web1"}, {"AgentMuet", "routeur"}} {
		if _, err := b.db.Exec(`INSERT INTO alertes(id, regle, etiquettes, gravite, etat, debut, active_le) VALUES (?, ?, ?, 'critical', 'active', ?, ?)`, i+1, x[0],
			`{"alertname":"`+x[0]+`","instance":"`+x[1]+`"}`, m.Add(-5*time.Minute).UnixMilli(), m.Add(-5*time.Minute).UnixMilli()); err != nil {
			t.Fatal(err)
		}
		regles = append(regles, alertes.Regle{Nom: x[0], Groupe: "perso", Expr: `node_load5 > 1`, Gravite: "critical", Active: true, Origine: "interface", Intervalle: alertes.Duree(time.Minute)})
	}
	if _, err := alertes.Enregistrer(ctx, b.db, regles, "test", m); err != nil {
		t.Fatal(err)
	}
	vide, err := tsdb.Open(t.TempDir(), nil, nil, tsdb.DefaultOptions(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer vide.Close()
	if b.c.opt.Alertes, err = alertes.Nouveau(ctx, alertes.Options{DB: b.db, Donnees: vide, Maintenant: b.h.maintenant}); err != nil {
		t.Fatal(err)
	}
	g, err := notif.Nouveau(ctx, notif.Options{DB: b.db, EnCours: b.c.opt.Alertes.EnCours, Maintenant: b.h.maintenant})
	if err != nil {
		t.Fatal(err)
	}
	g.Tour(ctx)
	b.c.opt.Aiguilleur = g
	visibles, masquees := separerMasquees(b.c.alertesEnCours(""))
	if len(visibles) != 1 || len(masquees) != 1 {
		t.Fatalf("essai mal posé : %d visible(s), %d masquée(s)", len(visibles), len(masquees))
	}
	var p Page
	b.c.remplirCompteurs(&req{r: httptest.NewRequest("GET", "/", nil), u: auth.Utilisateur{Role: auth.RoleLecture}, t: m}, &p)
	if p.NbAlertes != 1 {
		t.Errorf("compteur du menu : %d, la page en montre 1", p.NbAlertes)
	}
}

// Bug 74 : le compteur « Conteneurs » du menu donne le nombre de la page.
func TestLot8CompteurConteneurs(t *testing.T) {
	b := nouveauBanc(t)
	var pts []pointLot8
	ct := func(nom, politique string, marche, sain, oom float64) {
		e := []string{"instance", "pc", "name", nom}
		pts = append(pts, pointLot8{marche, append([]string{"node_docker_container_running", "restart_policy", politique}, e...)},
			pointLot8{oom, append([]string{"node_docker_container_oom_killed"}, e...)})
		if sain >= 0 {
			pts = append(pts, pointLot8{sain, append([]string{"node_docker_container_healthy"}, e...)})
		}
	}
	ct("bon", "always", 1, 1, 0)
	ct("malade", "always", 1, 0, 0)
	ct("malade-et-tue", "always", 1, 0, 1)         // deux raisons, un conteneur
	ct("arrete-a-tort", "unless-stopped", 0, 0, 0) // ancien agent : « non sain » en plus
	ct("arrete-expres", "no", 0, 0, 0)             // ancien agent : « non sain » alors qu'il est arrêté
	ct("tue", "no", 0, -1, 1)
	b.poserLot8(t, pts...)
	ctx, m := context.Background(), b.h.maintenant()
	var pb []string
	sansTest := 0
	for _, l := range b.c.conteneursDuParc(ctx, m) {
		if l.Probleme {
			pb = append(pb, l.Nom)
		}
		if l.SansTest() {
			sansTest++
		}
		if !l.EnMarche && l.Sante != "" {
			t.Errorf("%s arrêté : santé %q", l.Nom, l.Sante)
		}
	}
	if !slices.Equal(pb, []string{"arrete-a-tort", "malade", "malade-et-tue", "tue"}) || sansTest != 0 {
		t.Errorf("page : %v en problème, %d sans test", pb, sansTest)
	}
	if n := b.c.nbConteneursProblemes(ctx, m); n != len(pb) {
		t.Errorf("menu : %d, page : %d", n, len(pb))
	}
	if f := b.c.lireFicheConteneur(ctx, i18n.FR, "pc", "arrete-a-tort", "24h", m); f == nil || !strings.HasPrefix(f.Pourquoi, "Arrêté alors") {
		t.Errorf("fiche d'un conteneur arrêté à tort : %+v", f)
	}
	b.poserLot8(t, pointLot8{1, []string{"up", "instance", "pc"}})
	if n := b.c.nbConteneursProblemes(ctx, m); n != 0 {
		t.Errorf("sans conteneur : %d", n)
	}
}

// Bug 75 : le résumé de la semaine ne prévoit pas le remplissage d'un tmpfs.
func TestLot8ResumeSansTmpfs(t *testing.T) {
	b := nouveauBanc(t)
	db, err := tsdb.Open(t.TempDir(), nil, nil, tsdb.DefaultOptions(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m := b.h.maintenant()
	app := db.Appender(context.Background())
	for i := 0; i <= 7*24*6; i++ {
		ts := m.Add(-7*24*time.Hour + time.Duration(i)*10*time.Minute).UnixMilli()
		for _, x := range [][2]string{{"/run", "tmpfs"}, {"/data", "ext4"}} {
			e := []string{"instance", "pc", "mountpoint", x[0], "fstype", x[1], "device", x[1]}
			_, _ = app.Append(0, labels.FromStrings(append([]string{"__name__", "node_filesystem_avail_bytes"}, e...)...), ts, 8e8-float64(i)*5e5)
			_, _ = app.Append(0, labels.FromStrings(append([]string{"__name__", "node_filesystem_size_bytes"}, e...)...), ts, 1e9)
		}
	}
	if err := app.Commit(); err != nil {
		t.Fatal(err)
	}
	b.c.lecteur = alertes.NouveauLecteur(db, nil)
	l := b.c.ligneResumeDisques(context.Background(), m, i18n.FR)
	if strings.Contains(l, "/run") || !strings.Contains(l, "pc /data") {
		t.Errorf("résumé : %q (/data attendu, pas /run)", l)
	}
}

// Bug 76 : un entier au-dessus de 1 000 garde une décimale.
func TestLot8GrandsEntiers(t *testing.T) {
	for v, att := range map[float64]string{0: "0", 12: "12", 999: "999", 1000: "1 k", 1499: "1,5 k", 1500: "1,5 k", -1500: "-1,5 k", 2_340_000: "2,3 M", 15_000: "15 k"} {
		if g := formater(v, "short", nil); g != att {
			t.Errorf("%v : %q, %q attendu", v, g, att)
		}
	}
	zero := 0
	if g := formater(1500, "short", &zero); g != "2 k" { // décimales choisies : respectées
		t.Errorf("0 décimale demandée : %q", g)
	}
}

// Bugs 77 et 78 : la chronologie d'une machine montre ses changements même si
// une autre en a eu 250 depuis ; le nombre total est juste ; rien dans le futur.
func TestLot8ChronologieMachine(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	b.machinesApprouvees(t, "calme", "bavarde")
	b.h.avancer(20 * time.Minute) // au milieu d'une heure
	m := b.h.maintenant()
	poser := func(machine, typ, detail string, le time.Time) {
		t.Helper()
		if _, err := b.db.Exec(`INSERT INTO changements(machine, le, type, detail) VALUES (?, ?, ?, ?)`, machine, le.Unix(), typ, detail); err != nil {
			t.Fatal(err)
		}
	}
	poser("calme", changements.Fichier, "sudoers modifié (calme)", m.Add(-20*time.Hour))
	poser("calme", changements.Port, "Port ouvert : tcp/8088", m.Add(-20*time.Hour))
	for i := range 250 {
		poser("bavarde", changements.Fichier, fmt.Sprintf("sshd_config modifié %d", i), m.Add(-time.Duration(i)*time.Minute))
		poser("bavarde", changements.Port, fmt.Sprintf("Port fermé : tcp/%d", 9000+i), m.Add(-time.Duration(i)*time.Minute))
	}
	_, corps, _ := b.get(c, "/cybersecurity?vue=chronologie&machine=calme")
	pageContient(t, corps, []string{"sudoers modifié (calme)", "tcp/8088"}, []string{"sshd_config modifié"})
	_, corps, _ = b.get(c, "/cybersecurity?vue=changements&machine=calme")
	pageContient(t, corps, []string{"tcp/8088"}, []string{"Port fermé"})
	_, corps, _ = b.get(c, "/cybersecurity") // la tuile compte tout, sauf les ports fermés
	pageContient(t, corps, []string{"Changements, 7 jours</small><b>252</b>"}, nil)

	// Alertes : les autres règles, plus bavardes, ne cachent pas une alerte de
	// sécurité.
	regles := []alertes.Regle{{Nom: "Lot8Securite", Groupe: "securite", Expr: "up > 1", Gravite: "warning", Active: true, Origine: "interface", Intervalle: alertes.Duree(time.Minute)}}
	if _, err := alertes.Enregistrer(t.Context(), b.db, regles, "test", m); err != nil {
		t.Fatal(err)
	}
	tx, err := b.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	alerte := func(regle string, le time.Time) {
		if _, err := tx.Exec(`INSERT INTO alertes(regle, etiquettes, gravite, etat, debut, active_le, fin, resume) VALUES (?, '{"instance":"calme"}', 'warning', 'resolue', ?, ?, ?, ?)`,
			regle, le.UnixMilli(), le.UnixMilli(), le.UnixMilli()+1, "résumé "+regle); err != nil {
			t.Fatal(err)
		}
	}
	alerte("Lot8Securite", m.Add(-20*time.Hour))
	for i := range 2100 {
		alerte("CpuEleve", m.Add(-time.Duration(i)*10*time.Second))
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	_, corps, _ = b.get(c, "/cybersecurity?vue=chronologie&machine=calme")
	pageContient(t, corps, []string{"résumé Lot8Securite"}, []string{"résumé CpuEleve"})

	// Flux bloqués de l'heure en cours.
	fdb, err := base.Ouvrir(t.TempDir() + "/flux.db")
	if err != nil {
		t.Fatal(err)
	}
	defer fdb.Close()
	e, err := fluxbloques.Nouveau(t.Context(), fluxbloques.Options{DB: fdb, Maintenant: b.h.maintenant})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fdb.Exec(`INSERT INTO heures(heure, genre, a, b, n) VALUES (?, 'i', '203.0.113.9', 'pf', 5)`, m.Unix()/3600*3600); err != nil {
		t.Fatal(err)
	}
	b.c.opt.Flux = fluxbloques.NouveauFlux(e, e)
	r := httptest.NewRequest("GET", "/cybersecurity?vue=chronologie&ip=203.0.113.9", nil)
	d := b.c.chronoCyber(&req{r: r, t: m, l: i18n.FR})
	if len(d.Jours) != 1 || len(d.Jours[0].Lignes) != 1 {
		t.Fatalf("une ligne attendue : %+v", d.Jours)
	}
	if l := d.Jours[0].Lignes[0]; l.Le.After(m) || l.Depuis.After(l.Le) {
		t.Errorf("ligne à %s, dans le futur (il est %s)", l.Le, m)
	}
}

// Bug 79 : une heure calculée avant l'arrivée de points en retard est refaite,
// un nombre borné de fois.
func TestLot8BandePassantePointsEnRetard(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "coupee")
	opt := tsdb.DefaultOptions()
	opt.OutOfOrderTimeWindow = (24 * time.Hour).Milliseconds()
	db, err := tsdb.Open(t.TempDir(), nil, nil, opt, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	b.c.lecteur, b.c.lecteurBP = alertes.NouveauLecteur(db, nil), nil
	m := b.h.maintenant()
	h := debutHeure(m) - 3600 // dernière heure finie
	poser := func(de, a time.Time) {
		t.Helper()
		app := db.Appender(context.Background())
		for ts := de; ts.Before(a); ts = ts.Add(time.Minute) {
			v := float64(ts.Unix()-h+7*86400) * 1000
			if _, err := app.Append(0, labels.FromStrings("__name__", "node_network_receive_bytes_total", "instance", "coupee", "device", "eth0"), ts.UnixMilli(), v); err != nil {
				t.Fatal(err)
			}
		}
		if err := app.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	debut := time.Unix(h, 0)
	poser(debut.Add(-time.Hour), debut.Add(10*time.Minute)) // puis coupure réseau
	recu := func() float64 {
		v := nouveauxVolumesBP()
		b.c.heuresBP.ajouterA(v, []int64{h}, []float64{1}, nil)
		if x := v.vol[serieBP{Genre: genreMachineBP, Instance: "coupee"}]; x != nil {
			return x.Recu
		}
		return 0
	}
	t0 := debut.Add(time.Hour + 3*time.Minute)
	remplirBP(t, b, t0)
	avant := recu()
	poser(debut.Add(10*time.Minute), debut.Add(time.Hour)) // la file de l'agent se vide
	if n := remplirBP(t, b, t0.Add(10*time.Minute)); n != 0 {
		t.Errorf("10 min après : %d heure(s) refaite(s), 0 attendue", n)
	}
	remplirBP(t, b, t0.Add(time.Hour))
	if apres := recu(); apres < 3*avant || apres < 3e6 {
		t.Errorf("heure de la coupure : %.0f octets, puis %.0f : points en retard ignorés", avant, apres)
	}
	// Coût borné : 4 repasses au plus par heure, puis plus rien.
	n := 0
	for x := t0.Add(time.Hour + time.Minute); x.Before(t0.Add(48 * time.Hour)); x = x.Add(time.Minute) {
		n += remplirBP(t, b, x)
	}
	if n > 47*(1+4)+24*4 {
		t.Errorf("%d calculs en 47 h", n)
	}
	if k := remplirBP(t, b, t0.Add(48*time.Hour)); k != 0 {
		t.Errorf("à jour : %d calcul(s) de plus", k)
	}
}

// Bug 80 : la frise d'une alerte ne montre pas une autre alerte de la même
// règle et de la même machine (autre port), mais suit un changement de gravité.
func TestLot8FriseMemeAlerte(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "web1")
	m := b.h.maintenant()
	poser := func(port, gravite string, il time.Duration) {
		t.Helper()
		if _, err := b.db.Exec(`INSERT INTO alertes(regle, etiquettes, gravite, etat, debut, active_le, fin) VALUES ('PortNouveau', ?, ?, 'resolue', ?, ?, ?)`,
			`{"alertname":"PortNouveau","severity":"`+gravite+`","instance":"web1","port":"`+port+`"}`, gravite,
			m.Add(-il).UnixMilli(), m.Add(-il).UnixMilli(), m.Add(-il+time.Hour).UnixMilli()); err != nil {
			t.Fatal(err)
		}
	}
	poser("22", "warning", 10*time.Hour)
	poser("22", "critical", 5*time.Hour)
	poser("3306", "warning", 3*time.Hour)
	poser("5432", "warning", 2*time.Hour)
	a := alertes.Alerte{Regle: "PortNouveau", Etiquettes: labels.FromStrings("alertname", "PortNouveau", "severity", "critical", "instance", "web1", "port", "22")}
	if d := b.c.friseAlerte(context.Background(), i18n.FR, &a, m); d.Total != 2 {
		t.Errorf("frise : %d alerte(s), 2 attendues (port 22 seulement)", d.Total)
	}
	// Une sonde garde sa frise quand sa cible change.
	x := alertes.Alerte{Etiquettes: labels.FromStrings("sonde", "HA", "cible", "http://a.exemple", "type", "http")}
	y := alertes.Alerte{Etiquettes: labels.FromStrings("sonde", "HA", "cible", "http://b.exemple", "type", "http")}
	if !memeAlerte(&x, &y) {
		t.Error("même sonde, autre cible : même alerte attendue")
	}
}

// Bug 99, événements : type « Panne » dans le filtre, liste coupée signalée,
// réglages automatiques écartés avant la limite.
func TestLot8Evenements(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	b.machinesApprouvees(t, "web1")
	m := b.h.maintenant()
	id, _ := flotte.IDMachine(t.Context(), b.db, "web1")
	if err := flotte.NoterPanne(t.Context(), b.db, id, m.Add(-time.Hour), protocole.EvenementAgent{Type: "service", Objet: "nginx.service"}); err != nil {
		t.Fatal(err)
	}
	const coupe = "les plus récents : choisir une machine"
	_, corps, _ := b.get(c, "/events?type=panne")
	pageContient(t, corps, []string{`<option value="panne" selected>Panne</option>`, "nginx.service"}, []string{coupe})
	// Un réglage fait à la main, puis 1 100 réglages automatiques.
	tx, err := b.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	noter := func(qui, objet string, le time.Time) {
		if _, err := tx.Exec(`INSERT INTO audit(le, qui, action, objet) VALUES (?, ?, 'seuil', ?)`, le.Unix(), qui, objet); err != nil {
			t.Fatal(err)
		}
	}
	noter("web:lea", "fait-a-la-main", m.Add(-20*time.Hour))
	for i := range 1100 {
		noter("auto", "automatique", m.Add(-time.Duration(i)*time.Minute))
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	_, corps, _ = b.get(c, "/events?type=reglage")
	pageContient(t, corps, []string{"(lea)"}, []string{coupe})
	_, corps, _ = b.get(c, "/events?type=reglage&auto=1")
	pageContient(t, corps, []string{coupe}, nil)
}

// Bug 99, incidents : un incident suivi qui dure garde son numéro, ses notes et
// son suivi quand ses premières alertes sortent de la période lue.
func TestLot8IncidentNumeroStable(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	b.machinesApprouvees(t, "web1")
	alerte := func(le time.Time) {
		t.Helper()
		if _, err := b.db.Exec(`INSERT INTO alertes(regle, etiquettes, gravite, etat, debut, active_le, fin) VALUES ('CpuEleve', '{"instance":"web1"}', 'warning', 'resolue', ?, ?, ?)`,
			le.UnixMilli(), le.UnixMilli(), le.Add(24*time.Hour).UnixMilli()); err != nil {
			t.Fatal(err)
		}
	}
	// Une alerte par jour, chacune collée à la précédente : un seul incident.
	alerte(b.h.maintenant().Add(-24 * time.Hour))
	b.post(c, "/incidents/1", url.Values{"csrf": {b.csrf(c, "/incidents/1")}, "action": {suiviEnCours}, "note": {"ventilateur commandé"}})
	lireIncident := func() *incident {
		t.Helper()
		m := b.h.maintenant()
		l := b.c.incidentsDe(t.Context(), m.Add(-periodeIncidents), m)
		if len(l) != 1 {
			t.Fatalf("%d incidents, 1 attendu", len(l))
		}
		return l[0]
	}
	verifier := func(jour int) {
		t.Helper()
		i := lireIncident()
		if i.ID != 1 || i.Suivi != suiviEnCours {
			t.Fatalf("jour %d : incident %d, suivi %q", jour, i.ID, i.Suivi)
		}
	}
	for jour := range 100 {
		alerte(b.h.maintenant())
		b.h.avancer(24 * time.Hour)
		if jour%5 == 0 { // quelqu'un ouvre l'incident ou une de ses alertes de temps en temps
			b.c.incidentPar(t.Context(), int64(jour+2), b.h.maintenant())
		}
		verifier(jour)
	}
	m := b.h.maintenant()
	i := b.c.incidentPar(t.Context(), 1, m) // l'ancien lien marche toujours
	if i == nil || len(b.c.notesIncident(t.Context(), i)) != 2 {
		t.Fatalf("lien /incidents/1 ou notes perdus : %+v", i)
	}
	if n := i.Alertes[0].ID; n <= 1 {
		t.Fatalf("essai mal posé : la première alerte est encore lue (%d)", n)
	}
	// Un autre incident, sans suivi, garde le numéro de sa première alerte.
	if _, err := b.db.Exec(`INSERT INTO alertes(id, regle, etiquettes, gravite, etat, debut, active_le) VALUES (9000, 'CpuEleve', '{"instance":"autre"}', 'warning', 'active', ?, ?)`, m.UnixMilli(), m.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if i := b.c.incidentPar(t.Context(), 9000, m); i == nil || i.ID != 9000 {
		t.Errorf("incident sans suivi : %+v", i)
	}
	// Peu d'écritures : une seule ligne de réglage.
	if v, err := b.c.lireAncres(t.Context()); err != nil || len(v) != 1 || v[1] == 0 {
		t.Errorf("ancres : %v %v", v, err)
	}
	// Liste coupée en route : les ancres restent.
	b.c.ancrer(t.Context(), nil, m)
	b.c.ancrer(t.Context(), []*incident{{ID: 7, Numeros: []int64{7}, Debut: m.Add(-10 * 24 * time.Hour), Alertes: []alerteIncident{{ID: 7, Debut: m}}}}, m)
	if v, _ := b.c.lireAncres(t.Context()); len(v) != 2 || v[1] == 0 {
		t.Errorf("ancre perdue : %v", v)
	}
}

// Bug 99 : notes écrites avant la correction sous le numéro d'une alerte du
// milieu : encore montrées ; à cheval sur le début de la période, l'incident
// garde le numéro de sa première alerte.
func TestLot8IncidentNotesAnciennes(t *testing.T) {
	b := nouveauBanc(t)
	m := b.h.maintenant()
	for i, h := range []int{31*24 + 5, 31 * 24, 29*24 + 1} {
		le := m.Add(-time.Duration(h) * time.Hour)
		fin := le.Add([]time.Duration{5, 47, 1}[i] * time.Hour)
		if _, err := b.db.Exec(`INSERT INTO alertes(id, regle, etiquettes, gravite, etat, debut, active_le, fin) VALUES (?, 'CpuEleve', '{"instance":"web1"}', 'warning', 'resolue', ?, ?, ?)`,
			i+1, le.UnixMilli(), le.UnixMilli(), fin.UnixMilli()); err != nil {
			t.Fatal(err)
		}
	}
	lire := func() *incident {
		t.Helper()
		l := b.c.incidentsDe(t.Context(), m.Add(-periodeIncidents), m)
		if len(l) != 1 {
			t.Fatalf("%d incidents, 1 attendu", len(l))
		}
		return l[0]
	}
	if i := lire(); i.ID != 1 || len(i.Alertes) != 3 {
		t.Errorf("incident %d, %d alerte(s) : numéro 1 et 3 alertes attendus", i.ID, len(i.Alertes))
	}
	if _, err := b.db.Exec(`INSERT INTO notes_incidents(incident, le, qui, texte) VALUES (2, ?, 'web:lea', 'vieille note')`, m.Unix()); err != nil {
		t.Fatal(err)
	}
	if n := b.c.notesIncident(t.Context(), lire()); len(n) != 1 || n[0].Txt != "vieille note" {
		t.Errorf("notes : %+v", n)
	}
}
