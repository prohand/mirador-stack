// SPDX-License-Identifier: GPL-3.0-or-later

package prom

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/agent/metrics"
)

// Les faux exporteurs écoutent sur la boucle locale : contrôle LAN retiré,
// sauf dans TestHorsLAN.
func TestMain(m *testing.M) {
	controleLAN = nil
	os.Exit(m.Run())
}

// page : exemple réaliste (node_exporter, OpenMetrics, échappements).
const page = `# HELP node_load1 1m load average.
# TYPE node_load1 gauge
node_load1 0.42
node_filesystem_avail_bytes{device="/dev/sda1",fstype="ext4",mountpoint="/"} 1.2e+10
http_requests_total{code="200",method="get"} 1027 1395066363000
etiquette_echappee{chemin="C:\\temp",texte="dit \"oui\"\nfin"} 1
infini{a="x"} +Inf
moins_infini -Inf
pas_un_nombre NaN
avec_exemplaire_total{a="b"} 5 # {trace_id="abc"} 1.0
vide{a=""} 3
interne{__name__="x",__meta="y",b="c"} 2
autre{instance="10.0.0.5:9100",job="node"} 7
up 1
mirador_releve_erreur{motif="x"} 1
# EOF
`

// etiquette : valeur d'une étiquette d'un point (vide si absente).
func etiquette(s metrics.Sample, nom string) string {
	for _, l := range s.Labels[:s.N] {
		if l.Name == nom {
			return l.Value
		}
	}
	return ""
}

func parNom(b *metrics.Batch) map[string]metrics.Sample {
	m := map[string]metrics.Sample{}
	for _, s := range b.Samples {
		m[s.Name] = s
	}
	return m
}

func TestAnalyser(t *testing.T) {
	b := metrics.NewBatch(16, nil)
	bl, err := Analyser(strings.NewReader(page), b, nil, 100)
	if err != nil {
		t.Fatal(err)
	}
	m := parNom(b)
	if bl.Series != 11 || bl.Coupees != 0 || len(m) != 11 {
		t.Fatalf("bilan %+v, séries %d", bl, len(m))
	}
	if m["node_load1"].Value != 0.42 || m["node_filesystem_avail_bytes"].Value != 1.2e10 {
		t.Error("valeurs mal lues")
	}
	if etiquette(m["node_filesystem_avail_bytes"], "mountpoint") != "/" {
		t.Error("étiquette mal lue")
	}
	if m["http_requests_total"].Value != 1027 {
		t.Error("horodatage pris pour la valeur")
	}
	e := m["etiquette_echappee"]
	// \n retiré par le nettoyage (caractère de contrôle).
	if etiquette(e, "chemin") != `C:\temp` || etiquette(e, "texte") != `dit "oui"fin` {
		t.Errorf("échappements : %q %q", etiquette(e, "chemin"), etiquette(e, "texte"))
	}
	if !math.IsInf(m["infini"].Value, 1) || !math.IsInf(m["moins_infini"].Value, -1) || !math.IsNaN(m["pas_un_nombre"].Value) {
		t.Error("valeurs spéciales")
	}
	if m["avec_exemplaire_total"].Value != 5 {
		t.Error("exemplaire mal ignoré")
	}
	if m["vide"].N != 0 {
		t.Error("étiquette vide gardée")
	}
	if i := m["interne"]; i.N != 1 || etiquette(i, "b") != "c" {
		t.Errorf("étiquettes internes gardées : %+v", i.Labels[:i.N])
	}
	a := m["autre"]
	if etiquette(a, "exported_instance") != "10.0.0.5:9100" || etiquette(a, "exported_job") != "node" ||
		etiquette(a, "instance") != "" || etiquette(a, "job") != "" {
		t.Errorf("instance/job de l'exporteur non renommées : %+v", a.Labels[:a.N])
	}
	if _, ok := m["up"]; ok {
		t.Error("« up » de l'exporteur gardé")
	}
	if _, ok := m["mirador_releve_erreur"]; ok {
		t.Error("série mirador_ de l'exporteur gardée")
	}
}

func TestAnalyserGarderEtLimites(t *testing.T) {
	b := metrics.NewBatch(16, nil)
	garder := regexp.MustCompile(`^(?:node_.*)$`)
	bl, err := Analyser(strings.NewReader(page), b, garder, 100)
	if err != nil || bl.Series != 2 || b.Len() != 2 {
		t.Fatalf("filtre : %+v %v", bl, err)
	}
	// Plafond : au-delà, compté comme coupé.
	b.Reset(0)
	if bl, _ = Analyser(strings.NewReader(page), b, nil, 3); bl.Series != 3 || bl.Coupees != 8 || b.Len() != 3 {
		t.Fatalf("plafond : %+v", bl)
	}
	// Trop d'étiquettes : série coupée, pas tronquée.
	var etq []string
	for i := range metrics.MaxLabels + 1 {
		etq = append(etq, fmt.Sprintf(`e%d="v"`, i))
	}
	b.Reset(0)
	long := strings.Repeat("n", 201)
	bl, err = Analyser(strings.NewReader("large{"+strings.Join(etq, ",")+"} 1\npetite 2\n"+long+" 3\nx{"+long+"=\"v\"} 4\n"), b, nil, 100)
	if err != nil || bl.Series != 1 || bl.Coupees != 3 || b.Samples[0].Name != "petite" {
		t.Fatalf("trop d'étiquettes : %+v %v", bl, err)
	}
}

func TestAnalyserRefuse(t *testing.T) {
	for _, l := range []string{
		"sans_valeur",
		"1nom 2",
		`x{a="b" 1`,
		`x{a=b} 1`,
		`x{a="b} 1`,
		`x{="b"} 1`,
		"x abc",
		`x{a="` + strings.Repeat("z", 2000) + `"} 1`,
	} {
		b := metrics.NewBatch(4, nil)
		if _, err := Analyser(strings.NewReader(l+"\n"), b, nil, 100); Motif(err) != "reponse" {
			t.Errorf("%.40q accepté (%v)", l, err)
		}
	}
	// Page trop grande.
	grande := strings.Repeat("x 1\n", tailleMax/4+1)
	if _, err := Analyser(strings.NewReader(grande), metrics.NewBatch(4, nil), nil, 1); Motif(err) != "reponse" {
		t.Errorf("page trop grande acceptée : %v", err)
	}
}

// faux : faux exporteur TLS ; jeton exigé s'il n'est pas vide.
func faux(t testing.TB, jeton, contenu string) *httptest.Server {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/metrics" {
			http.NotFound(w, r)
			return
		}
		if jeton != "" && r.Header.Get("Authorization") != "Bearer "+jeton {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		_, _ = w.Write([]byte(contenu))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func empreinte(srv *httptest.Server) string {
	h := sha256.Sum256(srv.Certificate().Raw)
	return hex.EncodeToString(h[:])
}

func TestLire(t *testing.T) {
	jeton := "jeton-de-test" // #nosec G101 -- faux jeton de test
	srv := faux(t, jeton, page)
	cfg := config.Exporteur{Machine: "nas", Nom: "node", Adresse: srv.URL + "/metrics", Jeton: jeton, Empreinte: empreinte(srv)}
	b := metrics.NewBatch(16, nil)
	bl, err := Nouveau(cfg).Lire(context.Background(), b)
	if err != nil || bl.Series != 11 {
		t.Fatalf("lecture : %+v %v", bl, err)
	}
	cas := map[string]struct {
		modif func(*config.Exporteur)
		motif string
	}{
		"mauvais jeton":      {func(c *config.Exporteur) { c.Jeton = "autre" }, "jeton"},
		"jeton chiffré":      {func(c *config.Exporteur) { c.Jeton = config.PrefixeSecretChiffre + "AAAA" }, "secret"},
		"mauvaise empreinte": {func(c *config.Exporteur) { c.Empreinte = strings.Repeat("0", 64) }, "empreinte"},
		"sans empreinte":     {func(c *config.Exporteur) { c.Empreinte = "" }, "certificat"},
		"chemin inconnu":     {func(c *config.Exporteur) { c.Adresse = srv.URL + "/autre" }, "http"},
		"port fermé":         {func(c *config.Exporteur) { c.Adresse = "https://127.0.0.1:1/metrics" }, "refuse"},
	}
	for nom, c := range cas {
		e := cfg
		c.modif(&e)
		if _, err := Nouveau(e).Lire(context.Background(), metrics.NewBatch(4, nil)); Motif(err) != c.motif {
			t.Errorf("%s : motif %q (%v), attendu %q", nom, Motif(err), err, c.motif)
		}
	}
}

// TestHorsLAN : la boucle locale est refusée par le contrôle LAN réel.
func TestHorsLAN(t *testing.T) {
	controleLAN = config.ControleLAN
	defer func() { controleLAN = nil }()
	srv := faux(t, "", page)
	cfg := config.Exporteur{Machine: "nas", Nom: "node", Adresse: srv.URL + "/metrics", Empreinte: empreinte(srv)}
	if _, err := Nouveau(cfg).Lire(context.Background(), metrics.NewBatch(4, nil)); Motif(err) != "hors_lan" {
		t.Fatalf("boucle locale acceptée : %v", err)
	}
}

// TestRedirection : une redirection n'est jamais suivie.
func TestRedirection(t *testing.T) {
	cible := faux(t, "", page)
	srv := httptest.NewServer(http.RedirectHandler(cible.URL+"/metrics", http.StatusFound))
	defer srv.Close()
	cfg := config.Exporteur{Machine: "nas", Nom: "node", Adresse: srv.URL}
	if _, err := Nouveau(cfg).Lire(context.Background(), metrics.NewBatch(4, nil)); Motif(err) != "http" {
		t.Fatalf("redirection suivie : %v", err)
	}
}

func TestTourner(t *testing.T) {
	srv := faux(t, "", page)
	cfg := config.Exporteur{Machine: "nas", Nom: "node", Adresse: srv.URL + "/metrics", Empreinte: empreinte(srv),
		Intervalle: config.Duree(time.Hour)}
	var mu sync.Mutex
	var lots []*metrics.Batch
	ctx, fin := context.WithCancel(context.Background())
	fait := make(chan struct{})
	go func() {
		Tourner(ctx, cfg, func(b *metrics.Batch) { mu.Lock(); lots = append(lots, b); mu.Unlock(); fin() }, nil)
		close(fait)
	}()
	<-fait
	if len(lots) != 1 {
		t.Fatalf("%d lots", len(lots))
	}
	b := lots[0]
	if len(b.Common) != 2 || b.Common[0].Value != "nas" || b.Common[1].Value != "node" {
		t.Fatalf("étiquettes communes %+v", b.Common)
	}
	m := parNom(b)
	if m["up"].Value != 1 || m["mirador_exporteur_series"].Value != 11 || m["node_load1"].Value != 0.42 {
		t.Fatalf("lot : %+v", m)
	}
	// En échec : up=0, motif, aucune série de la page.
	cfg.Empreinte = strings.Repeat("0", 64)
	lots = nil
	ctx, fin = context.WithCancel(context.Background())
	Tourner(ctx, cfg, func(b *metrics.Batch) { lots = append(lots, b); fin() }, nil)
	m = parNom(lots[0])
	if m["up"].Value != 0 || etiquette(m["mirador_releve_erreur"], "motif") != "empreinte" || len(m) != 5 {
		t.Fatalf("échec : %+v", m)
	}
}

// BenchmarkAnalyser : page de 2 000 séries (plafond d'un exporteur).
func BenchmarkAnalyser(b *testing.B) {
	var sb strings.Builder
	for i := range 2000 {
		fmt.Fprintf(&sb, "# TYPE s%d gauge\ns%d{device=\"sd%d\",mode=\"idle\"} %d.5\n", i%50, i%50, i, i)
	}
	p := sb.String()
	lot := metrics.NewBatch(2048, nil)
	b.SetBytes(int64(len(p)))
	b.ReportAllocs()
	for b.Loop() {
		lot.Reset(0)
		if _, err := Analyser(strings.NewReader(p), lot, nil, config.MaxSeriesExporteur); err != nil {
			b.Fatal(err)
		}
	}
}

// SPEC § 431 : Redis met quatorze étiquettes sur sa série de version, MongoDB
// met l'état du membre partout.
func TestEtiquettesInutiles(t *testing.T) {
	page := `redis_instance_info{master_replid="a",maxmemory_policy="noeviction",os="Linux",process_id="7",redis_build_id="b",redis_mode="standalone",redis_version="7.2.4",role="master",run_id="c",tcp_port="6379",valkey_release_stage="ga",valkey_version="8.1.13"} 1
mongodb_members_state{cl_id="x",cl_role="",member_idx="m1:27017",member_state="SECONDARY",rs_nm="rs0",rs_state="2"} 2
autre{role="a",os="b",member_state="c"} 3
`
	b := metrics.NewBatch(8, nil)
	if bl, err := Analyser(strings.NewReader(page), b, nil, 100); err != nil || bl.Series != 3 || bl.Coupees != 0 {
		t.Fatalf("%+v (%v)", bl, err)
	}
	for i, n := range []int{5, 1, 3} {
		if b.Samples[i].N != n {
			t.Errorf("%s : %v", b.Samples[i].Name, b.Samples[i].Labels[:b.Samples[i].N])
		}
	}
}
