// SPDX-License-Identifier: GPL-3.0-or-later

package collecteur

import (
	"context"
	"sync"
	"time"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/agent/metrics"
)

// Relevés espacés (revue du 21/12, SPEC § 274) : une carte de gestion peut
// être lue toutes les 15 min, un serveur Veeam toutes les 5 à 60 min. Or le
// serveur prend la dernière valeur des 5 dernières minutes : entre deux
// lectures, la série disparaissait. Effets vus : les règles « pendant
// 5 min » d'une iDRAC ne sonnaient jamais, les fiches étaient vides, et une
// tâche Veeam suivie passait « Jamais reçue ».
//
// Le dernier relevé est donc renvoyé toutes les 2 min jusqu'au suivant. La
// carte ou le serveur de sauvegarde n'est PAS lu plus souvent. Pas pour les
// compteurs (SNMP, UniFi, exporteurs) : un compteur répété puis en hausse
// donnerait un faux pic de débit ; ceux-là restent sous 10 min.
const (
	repetitionTous = 2 * time.Minute
	repetitionDes  = 4 * time.Minute // rythme plus rapide : rien à répéter
)

// repeter rend une fonction d'envoi qui répète le dernier lot jusqu'à
// l'arrêt de ctx. intervalle : rythme des lectures ; au-delà de cet
// intervalle + 5 min sans lecture, plus rien n'est répété (lecture bloquée).
func repeter(ctx context.Context, intervalle, tous time.Duration, envoyer func(*metrics.Batch)) func(*metrics.Batch) {
	if intervalle < repetitionDes {
		return envoyer
	}
	var mu sync.Mutex
	var dernier *metrics.Batch
	var luLe time.Time
	var horodatage int64
	go func() {
		t := time.NewTicker(tous)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
			mu.Lock()
			maintenant := time.Now()
			horodatage = sansFutur(horodatage, maintenant, tous)
			if dernier != nil && maintenant.Sub(luLe) < intervalle+5*time.Minute && maintenant.UnixMilli()-horodatage >= tous.Milliseconds()/2 {
				b := *dernier // mêmes points, nouvelle heure
				b.TimestampMs = maintenant.UnixMilli()
				horodatage = b.TimestampMs
				envoyer(&b)
			}
			mu.Unlock()
		}
	}()
	return func(b *metrics.Batch) {
		mu.Lock()
		defer mu.Unlock()
		luLe = time.Now()
		horodatage = sansFutur(horodatage, luLe, tous)
		// Le lot porte l'heure du DÉBUT de la lecture : si une répétition est
		// partie pendant la lecture, il serait refusé (heure passée).
		if b.TimestampMs <= horodatage {
			b.TimestampMs = max(luLe.UnixMilli(), horodatage+1)
		}
		dernier, horodatage = b, b.TimestampMs
		envoyer(b)
	}
}

// sansFutur : dernier horodatage envoyé, oublié s'il est loin dans le futur
// (horloge du collecteur en avance, puis remise à l'heure) : les lots
// suivants gardaient cette heure fausse et les répétitions s'arrêtaient
// jusqu'à ce que l'heure la rattrape (revue du 22/12, SPEC § 285).
func sansFutur(horodatage int64, maintenant time.Time, tous time.Duration) int64 {
	if horodatage > maintenant.Add(2*tous).UnixMilli() {
		return 0
	}
	return horodatage
}

// rythme : intervalle réglé, ou celui par défaut.
func rythme(reglage config.Duree, defaut time.Duration) time.Duration {
	if reglage == 0 {
		return defaut
	}
	return time.Duration(reglage)
}
