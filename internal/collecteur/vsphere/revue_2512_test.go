// SPDX-License-Identifier: GPL-3.0-or-later

package vsphere

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"mirador-stack/internal/agent/metrics"
)

func objetVM(ref, uuid, nom, etat string) objet {
	o := objet{Ref: moref{Type: "VirtualMachine", Valeur: ref}}
	for k, v := range map[string]string{"config.uuid": uuid, "name": nom, "runtime.powerState": etat} {
		if v != "" {
			o.Props = append(o.Props, propriete{Nom: k, Val: valeur{Texte: v}})
		}
	}
	return o
}

// identites : « nom=identifiant » des séries d'un relevé.
func identites(r *Releve) string {
	b := metrics.NewBatch(64, nil)
	r.Ajouter(b)
	var out []string
	for _, s := range b.Samples {
		if s.Name != "mirador_invite_info" {
			continue
		}
		e := map[string]string{}
		for _, l := range s.Labels[:s.N] {
			e[l.Name] = l.Value
		}
		out = append(out, fmt.Sprintf("%s=%s", e["nom"], e["id"]))
	}
	slices.Sort(out)
	return strings.Join(out, " ")
}

// Revue du 25/12, n° 30 : une VM et sa réplique Veeam ont le même uuid. Les
// deux sont suivies ; l'originale garde l'uuid seul, quels que soient
// l'ordre de la liste et l'état allumé ou éteint.
func TestVMMemeUUID(t *testing.T) {
	web := func(etat string) objet { return objetVM("vm-99", "u1", "web", etat) }
	replique := func(etat string) objet { return objetVM("vm-100", "u1", "web_replica", etat) }
	seule := objetVM("vm-7", "u2", "seule", "poweredOn")
	const attendu = "seule=u2 web=u1 web_replica=u1/vm-100"
	var connus map[string]string
	lire := func(o ...objet) string {
		r := analyser(o)
		connus = r.retenirUUID(connus)
		r.distinguer()
		return identites(r)
	}
	for _, l := range [][]objet{
		{web("poweredOn"), replique("poweredOff"), seule},
		{replique("poweredOff"), seule, web("poweredOn")},
		{replique("poweredOn"), web("poweredOff"), seule}, // bascule sur la réplique
	} {
		if s := lire(l...); s != attendu {
			t.Errorf("%s", s)
		}
	}
	// Configuration illisible un moment (VM « inaccessible ») : mêmes
	// identifiants, la réplique ne prend pas la place de l'originale.
	if s := lire(objetVM("vm-99", "", "web", ""), replique("poweredOff"), seule); s != attendu {
		t.Errorf("originale inaccessible : %s", s)
	}
	// VM seule de son uuid, ou sans uuid : identifiant comme avant.
	connus = nil
	if s := lire(seule, objetVM("12", "", "sans", "")); s != "sans=12 seule=u2" {
		t.Errorf("sans doublon : %s", s)
	}
	// Un modèle au même uuid ne compte pas (pas suivi).
	modele := objetVM("vm-1", "u2", "modele", "")
	modele.Props = append(modele.Props, propriete{Nom: "config.template", Val: valeur{Texte: "true"}})
	if s := lire(modele, seule); s != "seule=u2" {
		t.Errorf("modèle : %s", s)
	}
	// Mémoire des uuid : seulement les VM du dernier relevé.
	if len(connus) != 2 {
		t.Errorf("mémoire : %v", connus)
	}
}
