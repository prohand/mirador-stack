// SPDX-License-Identifier: GPL-3.0-or-later

package ingestion

import (
	"fmt"
	"net/http"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/stockage/metriques"
)

// TestMesureEtiquettesGeantes : un token volé envoie des séries aux
// étiquettes énormes (SPEC § 181 (revue du 10/12), point 1). Mesure du tas
// gardé par le stockage des métriques après l'envoi, ramasse-miettes fait.
//
//	MESURE=1 go test ./internal/server/ingestion -run TestMesureEtiquettesGeantes -v
//
// Cas « audit » : 2000 séries de 60 étiquettes de 2000 octets (refusées
// depuis le 10/12). Cas « plafond » : 5000 séries remplies jusqu'à la borne
// par série (seul le quota en octets de la machine les arrête).
func TestMesureEtiquettesGeantes(t *testing.T) {
	if os.Getenv("MESURE") == "" {
		t.Skip("MESURE=1 pour lancer la mesure")
	}
	for _, c := range []struct {
		nom                        string
		series, etiquettes, valeur int
	}{
		{"audit", 2000, 60, 2000},
		{"plafond", 5000, 7, 280},
	} {
		t.Run(c.nom, func(t *testing.T) {
			mesurerEtiquettes(t, c.series, c.etiquettes, c.valeur)
		})
	}
}

func mesurerEtiquettes(t *testing.T, nbSeries, nbEtiquettes, tailleValeur int) {
	heure := reception
	mot, err := metriques.Ouvrir(metriques.Options{Dossier: t.TempDir(), Maintenant: func() time.Time { return heure }})
	if err != nil {
		t.Fatal(err)
	}
	defer mot.Fermer()
	b := nouveauBanc(t, func(o *Options) {
		o.Metriques = mot
		o.RequetesMachine = 10_000 // seule la taille compte ici
		o.RequetesIP = 10_000
	})
	tas := func() uint64 {
		var ms runtime.MemStats
		runtime.GC()
		runtime.GC()
		runtime.ReadMemStats(&ms)
		return ms.HeapInuse
	}
	avant := tas()
	// Séries d'environ 120 Kio : une trentaine par requête (4 Mio décompressés au plus).
	parRequete := max(1, (3<<20)/(nbEtiquettes*(tailleValeur+8)))
	acceptees, refus := 0, 0
	for debut := 0; debut < nbSeries; debut += parRequete {
		var series [][]byte
		for s := debut; s < min(nbSeries, debut+parRequete); s++ {
			labels := [][2]string{{"__name__", fmt.Sprintf("metrique_%d", s%100)}}
			for e := 0; e < nbEtiquettes; e++ {
				// Valeur propre à la série (sinon une seule série).
				v := fmt.Sprintf("%06d-%02d-", s, e)
				labels = append(labels, [2]string{fmt.Sprintf("e%02d", e), v + strings.Repeat("x", tailleValeur-len(v))})
			}
			series = append(series, pbSerie(labels, pbPoint(1, heure.UnixMilli())))
		}
		if code := b.metriques(tokenPC, pbRequete(series...)); code != http.StatusNoContent {
			refus++
		}
	}
	acceptees = int(b.g.Compteurs.Series.Load())
	apres := tas()
	t.Logf("RÉSULTAT %d séries × %d étiquettes × %d o : %d acceptées, %d ignorées, %d refusées (quota), %d requêtes refusées ; tas +%.1f Mo",
		nbSeries, nbEtiquettes, tailleValeur, acceptees, b.g.Compteurs.SeriesIgnorees.Load(), b.g.Compteurs.SeriesRefusees.Load(), refus,
		(float64(apres)-float64(avant))/1e6)
}
