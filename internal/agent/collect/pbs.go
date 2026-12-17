// SPDX-License-Identifier: GPL-3.0-or-later

package collect

import (
	"mirador-stack/internal/agent/metrics"
	"mirador-stack/internal/agent/racine"
)

// AjouterPBS : datastores Proxmox Backup Server lus par l'assistant root
// (SPEC § 198) :
//
//	mirador_pbs_datastore_octets{datastore,type="total"|"libre"}
//	mirador_pbs_datastore_groupes{datastore}             groupes trouvés
//	mirador_pbs_datastore_s3{datastore}                  1 : stockage S3 (place = cache local)
//	mirador_pbs_datastore_tronque{datastore}             1 : plus de 500 groupes
//	mirador_pbs_groupe_derniere_timestamp_seconds{datastore,ns,groupe}
//	mirador_pbs_groupe_instantanes{datastore,ns,groupe}
//	mirador_pbs_groupe_info{datastore,ns,groupe,notes}   commentaire du groupe
//
// « groupe » : « vm/100 », « ct/105 », « host/nom ». Un groupe sans
// instantané complet n'a pas de date (série absente).
func AjouterPBS(b *metrics.Batch, ds []racine.DatastorePBS) {
	for i := range ds {
		d := &ds[i]
		l := metrics.L("datastore", d.Nom)
		if d.Total > 0 {
			b.Add("mirador_pbs_datastore_octets", float64(d.Total), l, metrics.L("type", "total"))
			b.Add("mirador_pbs_datastore_octets", float64(d.Libre), l, metrics.L("type", "libre"))
		}
		b.Add("mirador_pbs_datastore_groupes", float64(len(d.Groupes)), l)
		if d.S3 {
			b.Add("mirador_pbs_datastore_s3", 1, l)
		}
		if d.Tronque {
			b.Add("mirador_pbs_datastore_tronque", 1, l)
		}
		for j := range d.Groupes {
			g := &d.Groupes[j]
			lg := [3]metrics.Label{l, metrics.L("ns", g.NS), metrics.L("groupe", g.Type+"/"+g.ID)}
			if !g.Derniere.IsZero() {
				b.Add("mirador_pbs_groupe_derniere_timestamp_seconds", float64(g.Derniere.Unix()), lg[:]...)
			}
			b.Add("mirador_pbs_groupe_instantanes", float64(g.Nombre), lg[:]...)
			if g.Notes != "" {
				b.Add("mirador_pbs_groupe_info", 1, lg[0], lg[1], lg[2], metrics.L("notes", g.Notes))
			}
		}
	}
}
