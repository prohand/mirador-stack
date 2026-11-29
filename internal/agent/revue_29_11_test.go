// SPDX-License-Identifier: GPL-3.0-or-later

package agent

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

// A4 : saut d'horloge repéré (écart mur − monotone > 2 min), une ligne par
// 10 min au plus ; la marche normale ne dit rien.
func TestRevue2911SautHorloge(t *testing.T) {
	var s sautHorloge
	t0 := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	mono := time.Duration(0)
	cycle := func(murEnPlus time.Duration) (time.Duration, bool) {
		mono += 30 * time.Second
		t0 = t0.Add(30*time.Second + murEnPlus)
		return s.noter(t0, mono)
	}
	if _, ok := s.noter(t0, mono); ok {
		t.Fatal("premier relevé signalé")
	}
	for i := 0; i < 10; i++ {
		if _, ok := cycle(time.Second); ok { // petite dérive (NTP) : rien
			t.Fatal("dérive d'une seconde signalée")
		}
	}
	if e, ok := cycle(-5 * time.Minute); !ok || e != -5*time.Minute {
		t.Fatalf("recul de 5 min : écart %v, signalé %v", e, ok)
	}
	if _, ok := cycle(time.Hour); ok { // 30 s plus tard : déjà dit
		t.Fatal("deux lignes en moins de 10 min")
	}
	mono += 10 * time.Minute
	t0 = t0.Add(10 * time.Minute)
	if e, ok := cycle(3 * time.Minute); !ok || e != 3*time.Minute {
		t.Fatalf("avance de 3 min après 10 min : écart %v, signalé %v", e, ok)
	}
}

// A2 et A7 : à l'arrêt, la fin des envois est attendue, puis la file va sur
// disque ; le bilan dit combien de lots y attendent ; métriques de la file
// (périmés, lots sur disque) présentes.
func TestRevue2911ArretEtBilan(t *testing.T) {
	cfg := cfgTest("http://127.0.0.1:1/") // serveur injoignable
	cfg.RacineSys = t.TempDir()
	cfg.TamponDisque = 1 << 20
	cfg.DossierTampon = filepath.Join(t.TempDir(), "tampon")
	a := Nouveau(cfg, "jeton-de-test-0123456789", journalMuet())
	a.ActiverTamponDisque()
	ctx, arreter := context.WithCancel(context.Background())
	go a.Envoyer(ctx)
	a.Cycle(time.Now(), true)
	a.Cycle(time.Now(), false)
	time.Sleep(50 * time.Millisecond) // un essai d'envoi a lieu (et échoue)
	arreter()
	if !a.AttendreFinEnvoi(2 * time.Second) {
		t.Fatal("fin des envois non signalée")
	}
	a.Sauver()
	b := a.Bilan()
	if b.DisqueMetriques != 2 || b.Perdus != 0 {
		t.Fatalf("bilan : %+v (2 lots de métriques sur disque attendus)", b)
	}
	lot := a.Remplir(time.Now(), false)
	vus := map[string]bool{}
	for i := range lot.Samples {
		vus[lot.Samples[i].Name] = true
	}
	for _, n := range []string{"mirador_agent_queue_expired_total", "mirador_agent_tampon_disque_lots"} {
		if !vus[n] {
			t.Errorf("métrique %s absente", n)
		}
	}
}
