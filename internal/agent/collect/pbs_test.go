// SPDX-License-Identifier: GPL-3.0-or-later

package collect

import (
	"testing"
	"time"

	"mirador-stack/internal/agent/metrics"
	"mirador-stack/internal/agent/racine"
)

// Séries PBS (SPEC § 198) : place, groupes, date seulement si complète.
func TestAjouterPBS(t *testing.T) {
	b := metrics.NewBatch(8, nil)
	AjouterPBS(b, []racine.DatastorePBS{{Nom: "s3-offsite", S3: true}, {Nom: "store1", Total: 1000, Libre: 400, Tronque: true, Groupes: []racine.GroupePBS{
		{Type: "vm", ID: "100", Derniere: time.Unix(5000, 0), Nombre: 3, Notes: "web"},
		{NS: "prod", Type: "ct", ID: "105", Nombre: 1},
	}}})
	vus := map[string]float64{}
	for _, s := range b.Samples {
		k := s.Name
		for _, l := range s.Labels[:s.N] {
			k += "," + l.Name + "=" + l.Value
		}
		vus[k] = s.Value
	}
	for k, v := range map[string]float64{
		"mirador_pbs_datastore_octets,datastore=store1,type=total":                         1000,
		"mirador_pbs_datastore_octets,datastore=store1,type=libre":                         400,
		"mirador_pbs_datastore_groupes,datastore=store1":                                   2,
		"mirador_pbs_datastore_tronque,datastore=store1":                                   1,
		"mirador_pbs_datastore_s3,datastore=s3-offsite":                                    1,
		"mirador_pbs_groupe_derniere_timestamp_seconds,datastore=store1,ns=,groupe=vm/100": 5000,
		"mirador_pbs_groupe_instantanes,datastore=store1,ns=,groupe=vm/100":                3,
		"mirador_pbs_groupe_info,datastore=store1,ns=,groupe=vm/100,notes=web":             1,
		"mirador_pbs_groupe_instantanes,datastore=store1,ns=prod,groupe=ct/105":            1,
	} {
		if vus[k] != v {
			t.Errorf("%s = %v, attendu %v", k, vus[k], v)
		}
	}
	if len(vus) != 10 { // + s3-offsite : groupes (0) et s3
		t.Errorf("%d séries : %v", len(vus), vus)
	}
}
