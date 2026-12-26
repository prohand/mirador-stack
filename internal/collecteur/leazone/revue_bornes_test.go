// SPDX-License-Identifier: GPL-3.0-or-later

package leazone

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"runtime"
	"testing"

	"mirador-stack/internal/agent/metrics"
)

// SPEC § 181 (revue du 10/12) : un seul VLAN aux listes énormes
// (interfaces, adresses) est coupé dès le décodage. Mesuré le 10/12 avant
// correction : 8 Mio d'interfaces « {} » : 2,8 millions d'interfaces,
// 67 Mio gardés, 391 Mio alloués ; 8 Mio d'adresses : 44 Mio gardés,
// 274 Mio alloués. Après : 16 interfaces et 32 adresses, rien de gardé,
// 16 et 32 Mio alloués (tampons du décodeur pour l'élément unique de
// 8 Mio ; /vlans est en plus limité à 2 Mio).
func TestVLANEnormeBorne(t *testing.T) {
	for _, cas := range []struct {
		nom, debut, element, fin string
	}{
		{"interfaces", `{"items":[{"vlanId":40,"interfaces":[`, `{},`, `{}]}]}`},
		{"adresses", `{"items":[{"vlanId":40,"interfaces":[{"addresses":[`, `"",`, `""]}]}]}`},
	} {
		taille := 8 << 20
		if avecCourse {
			taille = 512 << 10 // -race : beaucoup plus lent
		}
		corps := make([]byte, 0, taille+64)
		corps = append(corps, cas.debut...)
		for len(corps) < taille {
			corps = append(corps, cas.element...)
		}
		corps = append(corps, cas.fin...)
		var m0, m1 runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&m0)
		var vlans []VLAN
		err := lireListe(json.NewDecoder(bytes.NewReader(corps)), math.MaxInt, func(v VLAN) { vlans = append(vlans, v) })
		runtime.GC()
		runtime.ReadMemStats(&m1)
		garde := m1.HeapAlloc - min(m1.HeapAlloc, m0.HeapAlloc)
		if err != nil || len(vlans) != 1 {
			t.Fatalf("%s : err=%v, %d VLAN", cas.nom, err, len(vlans))
		}
		v := vlans[0]
		if len(v.Interfaces) > maxInterfacesVLAN || len(v.Interfaces) > 0 && len(v.Interfaces[0].Adresses) > maxReseauxVLAN {
			t.Errorf("%s : %d interfaces, listes non bornées", cas.nom, len(v.Interfaces))
		}
		t.Logf("%s : %.2f Mio gardés, %.1f Mio alloués", cas.nom, float64(garde)/(1<<20), float64(m1.TotalAlloc-m0.TotalAlloc)/(1<<20))
		if garde > 2<<20 {
			t.Errorf("%s : %.1f Mio gardés", cas.nom, float64(garde)/(1<<20))
		}
		runtime.KeepAlive(vlans)
	}
}

// Séries VLAN bornées : 4 094 VLAN de 16 interfaces de 32 réseaux
// distincts ne donnent pas 2 millions de séries.
func TestSeriesVLANBornees(t *testing.T) {
	vlans := make([]VLAN, 200)
	for i := range vlans {
		vlans[i].Numero = i + 1
		vlans[i].Interfaces = make(InterfacesVLAN, maxInterfacesVLAN)
		for j := range vlans[i].Interfaces {
			for k := range maxReseauxVLAN {
				vlans[i].Interfaces[j].Adresses = append(vlans[i].Interfaces[j].Adresses, fmt.Sprintf("10.%d.%d.1/30", i, j*maxReseauxVLAN+k))
			}
		}
	}
	b := metrics.NewBatch(16, nil)
	b.Reset(0)
	AjouterVLANs(b, vlans)
	if attendu := maxSeriesVLAN + maxAdressesServeur; b.Len() != attendu {
		t.Errorf("%d séries VLAN (attendu %d)", b.Len(), attendu)
	}
}
