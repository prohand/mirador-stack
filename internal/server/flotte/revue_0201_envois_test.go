// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"

	"mirador-stack/internal/protocole"
)

// Après un 400, l'agent oublie tout l'envoi : ce qui est bon est noté.
func TestEnvoiEnPartieInvalideNote(t *testing.T) {
	b := nouveauBanc(t)
	token, _ := TokenManuel(ctx, b.db, "pc", "admin", t0)
	id := idMachine(t, b, "pc")
	jour := 24 * time.Hour
	longue := protocole.Coupure{Debut: t0.Add(-32 * jour).Unix(), Fin: t0.Add(-time.Hour).Unix(), Causes: []string{protocole.CauseDNS}, Echecs: 9}
	bonne := protocole.Coupure{Debut: t0.Add(-40 * time.Minute).Unix(), Fin: t0.Add(-30 * time.Minute).Unix(), Causes: []string{protocole.CauseDelai}, Echecs: 3}
	corps, _ := json.Marshal(protocole.Coupures{Coupures: []protocole.Coupure{longue, bonne}})
	if c := b.requete(http.MethodPost, protocole.CheminCoupures, token, corps, "").Code; c != http.StatusBadRequest {
		t.Errorf("coupures : HTTP %d", c)
	}
	var n, debut int64
	if err := b.db.QueryRow(`SELECT COUNT(*), COALESCE(MAX(debut), 0) FROM coupures_envoi WHERE machine_id = ?`, id).Scan(&n, &debut); err != nil || n != 1 || debut != bonne.Debut {
		t.Errorf("coupures notées : %d, début %d (%v)", n, debut, err)
	}
	arret := protocole.Incident{Cause: protocole.IncidentErreur, Le: t0.Add(-time.Hour).Unix(), Repris: t0.Add(-59 * time.Minute).Unix(), Detail: "panic: x"}
	corps, _ = json.Marshal(protocole.Marche{Incidents: []protocole.Incident{{Cause: "inconnue", Le: 1}, arret}})
	if c := b.requete(http.MethodPost, protocole.CheminMarche, token, corps, "").Code; c != http.StatusBadRequest {
		t.Errorf("arrêts : HTTP %d", c)
	}
	if l, err := ListerIncidents(ctx, b.db, id, t0.Add(-jour), 10); err != nil || len(l) != 1 || l[0] != arret {
		t.Errorf("arrêts notés : %+v %v", l, err)
	}
}

// Deux parties d'une même configuration réglées au même moment : gardées.
func TestConfigurationReglageEnMemeTemps(t *testing.T) {
	b := nouveauBanc(t)
	if _, err := TokenManuel(ctx, b.db, "pc", "admin", t0); err != nil {
		t.Fatal(err)
	}
	portee := fmt.Sprintf("machine:%d", idMachine(t, b, "pc"))
	cles := map[string]any{"intervalle": "1m", "intervalle_lent": "5m", "systemd_surveiller": []string{"nginx.service"}, "fichiers_surveilles": []string{"/etc/nginx"}}
	for range 20 {
		if err := DefinirConfig(ctx, b.db, portee, nil, "admin", t0); err != nil {
			t.Fatal(err)
		}
		var g sync.WaitGroup
		for k, v := range cles {
			g.Go(func() {
				if err := ModifierConfig(ctx, b.db, portee, func(m map[string]any) { m[k] = v }, "admin", t0); err != nil {
					t.Error(err)
				}
			})
		}
		g.Wait()
		var valeur string
		if err := b.db.QueryRow(`SELECT valeur FROM reglages WHERE cle = ?`, prefixeConfig+portee).Scan(&valeur); err != nil {
			t.Fatal(err)
		}
		m := map[string]any{}
		if err := json.Unmarshal([]byte(valeur), &m); err != nil || len(m) != len(cles) {
			t.Fatalf("réglage perdu : %s", valeur)
		}
	}
}
