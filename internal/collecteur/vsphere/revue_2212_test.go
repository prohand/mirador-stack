// SPDX-License-Identifier: GPL-3.0-or-later

package vsphere

import (
	"encoding/xml"
	"strings"
	"testing"
)

// Réponse pleine d'objets vides : bornée pendant le décodage ; une réponse
// normale est lue en entier (revue du 22/12, SPEC § 285).
func TestListeXMLBornee(t *testing.T) {
	var r resultat
	brut := `<r><returnval>` + strings.Repeat("<objects/>", 50_000) + `<token>t</token></returnval></r>`
	if err := xml.Unmarshal([]byte(brut), &r); err != nil || len(r.R.Objets) != maxObjets+1 || r.R.Jeton != "t" {
		t.Fatalf("%v, %+v", err, len(r.R.Objets))
	}
	r = resultat{}
	brut = `<r><returnval><objects><obj type="VirtualMachine">vm-1</obj><propSet><name>name</name><val>web</val></propSet>` +
		`<propSet><name>b</name><val>2</val></propSet></objects><objects><obj>vm-2</obj></objects></returnval></r>`
	if err := xml.Unmarshal([]byte(brut), &r); err != nil {
		t.Fatal(err)
	}
	if o := r.R.Objets; len(o) != 2 || o[0].Ref.Valeur != "vm-1" || len(o[0].Props) != 2 || o[0].Props[1].Val.Texte != "2" || o[1].Ref.Valeur != "vm-2" {
		t.Fatalf("%+v", o)
	}
}
