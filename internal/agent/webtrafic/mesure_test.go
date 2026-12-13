// SPDX-License-Identifier: GPL-3.0-or-later

package webtrafic

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/agent/metrics"
)

// Lignes types (une par format courant) pour les mesures.
var lignesMesure = []string{
	`203.0.113.24 - - [13/Dec/2026:12:41:07 +0100] "GET /remote.php/dav/files/x?y=1 HTTP/2.0" 200 5120 "-" "Mozilla/5.0 (X11; Linux x86_64)" 0.042 cloud.exemple.fr`,
	`{"ClientHost":"203.0.113.24","DownstreamStatus":200,"Duration":12000000,"RequestHost":"mirador.exemple.fr","RequestMethod":"POST","RequestPath":"/api/agent/v1/write","RouterName":"mirador@docker","DownstreamContentSize":120,"RequestContentSize":4096}`,
	`{"level":"info","ts":1734090067.1,"logger":"http.log.access","msg":"handled request","request":{"remote_ip":"203.0.113.24","proto":"HTTP/2.0","method":"GET","host":"photos.exemple.fr","uri":"/api/v1/photos"},"duration":0.0123,"size":2048,"status":200}`,
	`203.0.113.24:51234 [13/Dec/2026:12:41:07.123] https~ web/web1 0/0/1/40/41 200 2048 - - ---- 3/3/1/1/0 0/0 {cloud.exemple.fr} "GET / HTTP/1.1"`,
}

// BenchmarkLigne : analyse d'une ligne et ajout aux compteurs (le travail
// de l'agent pour chaque requête reçue par le serveur web).
func BenchmarkLigne(b *testing.B) {
	for i, l := range lignesMesure {
		b.Run(fmt.Sprint(i), func(b *testing.B) {
			a := &Analyseur{Serveur: "nginx"}
			c := NouveauxCompteurs()
			b.ReportAllocs()
			for b.Loop() {
				if r, ok := a.Analyser(l); ok {
					c.Ajouter(&r, "nginx")
				}
			}
		})
	}
}

// TestCoutAgent (MIRADOR_MESURE=1) : 1 million de lignes lues dans un
// fichier (temps processeur par ligne), mémoire avec 50 sites et le relevé.
func TestCoutAgent(t *testing.T) {
	if os.Getenv("MIRADOR_MESURE") == "" {
		t.Skip("mesure : MIRADOR_MESURE=1")
	}
	racine := t.TempDir()
	dossier := filepath.Join(racine, "var/log/nginx")
	_ = os.MkdirAll(dossier, 0o755)
	acces := filepath.Join(dossier, "access.log")
	_ = os.WriteFile(acces, nil, 0o644)
	var ms runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&ms)
	tas0 := ms.HeapAlloc
	l := Nouveau(Options{Racine: racine})
	l.rechercher(t.Context())
	l.lireFichiers()
	// 1 million de lignes, 50 sites.
	var sb strings.Builder
	for i := 0; i < 1_000_000; i++ {
		fmt.Fprintf(&sb, `203.0.113.%d - - [13/Dec/2026:12:41:07 +0100] "GET /page/%d HTTP/1.1" %d 5120 "-" "Mozilla/5.0" 0.0%02d site%d.exemple.fr`+"\n",
			i%250, i, []int{200, 200, 200, 304, 404, 500}[i%6], i%100, i%50)
	}
	if err := os.WriteFile(acces, []byte(sb.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	taille := sb.Len()
	sb.Reset()
	var avant, apres runtime.MemStats
	runtime.ReadMemStats(&avant)
	debut := time.Now()
	for l.cpt.NbSites() < 50 || l.lignesLues() < 1_000_000 {
		l.lireFichiers()
		if time.Since(debut) > time.Minute {
			t.Fatal("trop lent")
		}
	}
	duree := time.Since(debut)
	runtime.ReadMemStats(&apres)
	b := metrics.NewBatch(4096, nil)
	_ = l.Collecter(b)
	runtime.GC()
	runtime.ReadMemStats(&ms)
	t.Logf("1 000 000 lignes (%.0f Mo) en %v : %.2f µs par ligne, %.0f octets alloués par ligne",
		float64(taille)/1e6, duree.Round(time.Millisecond), float64(duree.Microseconds())/1e6, float64(apres.TotalAlloc-avant.TotalAlloc)/1e6)
	t.Logf("50 sites : %d points par relevé ; tas du lecteur après GC : %.0f Kio", len(b.Samples), float64(int64(ms.HeapAlloc)-int64(tas0))/1024)
}

// lignesLues : lignes reconnues, toutes sources (mesures).
func (l *Lecteur) lignesLues() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	var n uint64
	for _, s := range l.sources {
		n += s.reconnues
	}
	return n
}
