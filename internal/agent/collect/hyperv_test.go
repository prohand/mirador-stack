// SPDX-License-Identifier: GPL-3.0-or-later

package collect

import (
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/agent/metrics"
)

const guidWeb = "6F3C2A10-1B2C-4D5E-8F90-0A1B2C3D4E5F"

// kvpOS : élément d'échange KVP tel que le rend Hyper-V.
const kvpOS = `<INSTANCE CLASSNAME="Msvm_KvpExchangeDataItem"><PROPERTY NAME="Caption" PROPAGATED="true" TYPE="string"></PROPERTY>` +
	`<PROPERTY NAME="Data" TYPE="string"><VALUE>Windows Server 2022 Datacenter</VALUE></PROPERTY>` +
	`<PROPERTY NAME="Name" TYPE="string"><VALUE>OSName</VALUE></PROPERTY><PROPERTY NAME="Source" TYPE="uint16"><VALUE>2</VALUE></PROPERTY></INSTANCE>`

func TestDateCIM(t *testing.T) {
	for s, attendu := range map[string]time.Time{
		"20261101100000.000000+060": time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC),
		"20261101100000.000000-300": time.Date(2026, 11, 1, 15, 0, 0, 0, time.UTC),
		"20261101100000.000000+000": time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC),
		"":                          {},
		"2026110110":                {},
		"20261301100000.000000+000": {},
		"20261101100000.000000*000": {},
	} {
		if h := dateCIM(s); !h.Equal(attendu) {
			t.Errorf("%q → %v, attendu %v", s, h, attendu)
		}
	}
}

func TestSystemeKVP(t *testing.T) {
	autre := strings.Replace(strings.Replace(kvpOS, "OSName", "FullyQualifiedDomainName", 1), "Windows Server 2022 Datacenter", "web.lan", 1)
	if s := systemeKVP([]string{autre, "<pas du xml OSName", kvpOS}); s != "Windows Server 2022 Datacenter" {
		t.Errorf("système : %q", s)
	}
	if s := systemeKVP([]string{autre}); s != "" {
		t.Errorf("sans OSName : %q", s)
	}
}

func TestAssemblerHyperV(t *testing.T) {
	g := strings.ToLower(guidWeb) // WMI mélange les casses : comparées en majuscules
	vms := []ligneWMI{
		{"Name": g, "ElementName": "web", "EnabledState": uint16(2)},
		{"Name": "11111111-2222-3333-4444-555555555555", "ElementName": "arretee", "EnabledState": uint16(3)},
		{"Name": g, "ElementName": "doublon", "EnabledState": uint16(2)},
		{"Name": "", "ElementName": "sans nom"},
	}
	reglages := []ligneWMI{
		{"VirtualSystemIdentifier": guidWeb, "VirtualSystemType": typeVMRealisee, "CreationTime": "20250101000000.000000+000"},
		{"VirtualSystemIdentifier": guidWeb, "VirtualSystemType": typeControle, "CreationTime": "20261201080000.000000+060"},
		{"VirtualSystemIdentifier": g, "VirtualSystemType": typeControleRecuper, "CreationTime": "20261120080000.000000+060"},
		{"VirtualSystemIdentifier": "inconnue", "VirtualSystemType": typeControle, "CreationTime": "20200101000000.000000+000"},
	}
	processeurs := []ligneWMI{
		{"InstanceID": `Microsoft:` + guidWeb + `\b637f346-6a6e-4dec-af52-bd70cb80a21d\0`, "VirtualQuantity": "4"},
		{"InstanceID": `Microsoft:AAAAAAAA-0000-0000-0000-000000000000\b637f346\0`, "VirtualQuantity": "16"}, // point de contrôle
	}
	memoires := []ligneWMI{{"InstanceID": `Microsoft:` + guidWeb + `\4764334d-e001-4176-82ee-5594ec9b530e`, "VirtualQuantity": "8192"}}
	charges := []ligneWMI{{"SystemName": guidWeb, "LoadPercentage": uint16(30)}, {"SystemName": guidWeb, "LoadPercentage": uint16(50)}}
	pulsations := []ligneWMI{{"SystemName": guidWeb, "OperationalStatus": []any{int32(2)}}}
	kvp := []ligneWMI{{"SystemName": guidWeb, "GuestIntrinsicExchangeItems": []string{kvpOS}}}
	out := assemblerHyperV(vms, reglages, processeurs, memoires, charges, pulsations, kvp)
	if len(out) != 2 {
		t.Fatalf("%d VM : %+v", len(out), out)
	}
	w := out[0]
	if w.ID != guidWeb || w.Nom != "web" || w.Coeurs != 4 || w.MemoireMo != 8192 || w.ChargeCPU != 40 || w.Pulsation != 2 ||
		w.Systeme != "Windows Server 2022 Datacenter" || w.Controles != 2 || !w.PlusAncien.Equal(time.Date(2026, 11, 20, 7, 0, 0, 0, time.UTC)) {
		t.Errorf("VM web : %+v", w)
	}
	a := out[1]
	if a.Etat != 3 || a.Controles != 0 || a.ChargeCPU != -1 || a.Pulsation != -1 {
		t.Errorf("VM arrêtée : %+v", a)
	}
	// Séries.
	b := metrics.NewBatch(64, nil)
	(&releveHyperV{VMs: out}).ajouter(b, time.Unix(1_800_000_000, 0))
	series := map[string]float64{}
	for _, x := range b.Samples {
		cle := x.Name
		for _, l := range x.Labels[:x.N] {
			cle += "|" + l.Name + "=" + l.Value
		}
		series[cle] = x.Value
	}
	for cle, attendu := range map[string]float64{
		"mirador_hyperv_vms": 2,
		"mirador_invite_info|plateforme=hyperv|id=" + guidWeb + "|type=vm|nom=web|systeme=Windows Server 2022 Datacenter|outils=ok": 1,
		"mirador_invite_info|plateforme=hyperv|id=11111111-2222-3333-4444-555555555555|type=vm|nom=arretee|systeme=|outils=":        1,
		"mirador_invite_cpu_ratio|id=" + guidWeb:                           0.4,
		"mirador_invite_memoire_max_octets|id=" + guidWeb:                  8 << 30,
		"mirador_invite_instantanes|id=" + guidWeb:                         2,
		"mirador_invite_instantane_plus_ancien_horodatage|id=" + guidWeb:   float64(time.Date(2026, 11, 20, 7, 0, 0, 0, time.UTC).Unix()),
		"mirador_invite_en_marche|id=11111111-2222-3333-4444-555555555555": 0,
	} {
		if v, ok := series[cle]; !ok || v != attendu {
			t.Errorf("%s = %v (%v), attendu %v", cle, v, ok, attendu)
		}
	}
	if _, ok := series["mirador_invite_cpu_ratio|id=11111111-2222-3333-4444-555555555555"]; ok {
		t.Error("charge d'une VM arrêtée")
	}
	// VM allumée sans pulsation : outils « absents ».
	if o := outilsHyperV(vmHyperV{Etat: 2, Pulsation: 12}); o != "absents" {
		t.Errorf("outils : %q", o)
	}
	// Lecture refusée : une seule série, le motif.
	b = metrics.NewBatch(4, nil)
	(&releveHyperV{Erreur: "droits"}).ajouter(b, time.Unix(1_800_000_000, 0))
	if b.Len() != 1 || b.Samples[0].Name != "mirador_hyperv_releve_erreur" || b.Samples[0].Labels[0].Value != "droits" {
		t.Errorf("erreur : %+v", b.Samples)
	}
}
