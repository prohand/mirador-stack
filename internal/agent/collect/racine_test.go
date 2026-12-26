// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package collect

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"mirador-stack/internal/agent/racine"
)

func TestRacine(t *testing.T) {
	chemin := filepath.Join(t.TempDir(), "root.json")
	vrai, temp, heures, reserve := true, 38.0, 41000.0, 97.0
	t0 := time.Date(2026, 11, 8, 10, 0, 0, 0, time.UTC)
	fin := time.Date(2027, 1, 15, 12, 0, 0, 0, time.UTC)
	res := &racine.Resultat{
		Version:    "test",
		Horodatage: t0,
		PareFeu: &racine.PareFeu{Outil: "iptables", Politique: "DROP", Regles: 3,
			IPv6: &racine.PolitiqueIP{Outil: "ip6tables", Politique: "ACCEPT"}},
		Smart: []racine.Disque{{Nom: "sda", SanteOK: &vrai, Temperature: &temp, HeuresMarche: &heures,
			ReserveNVMe: &reserve, Attributs: map[string]int64{"Reallocated_Sector_Ct": 8}}},
		Certificats: &racine.Certificats{Trouves: 1, Erreurs: 1, Liste: []racine.Certificat{
			{Chemin: "/etc/letsencrypt/live/exemple.org/cert.pem", CN: "exemple.org", Emetteur: "R11", Debut: fin.AddDate(0, -3, 0), Fin: fin}}},
	}
	if err := racine.Ecrire(chemin, res); err != nil {
		t.Fatal(err)
	}
	r := NewRacine(chemin)
	r.maintenant = func() time.Time { return t0.Add(10 * time.Minute) }
	p := collecter(t, r)
	verifier(t, p, map[string]float64{
		"node_firewall_input_policy_drop|tool=iptables|policy=DROP":                                                      1,
		"node_firewall_input_rules|tool=iptables|policy=DROP":                                                            3,
		"node_firewall6_input_rules|tool=ip6tables|policy=ACCEPT":                                                        0,
		"smartctl_device_smart_status|device=sda":                                                                        1,
		"smartctl_device_temperature|device=sda|temperature_type=current":                                                38,
		"smartctl_device_power_on_seconds|device=sda":                                                                    41000 * 3600,
		"smartctl_device_available_spare|device=sda":                                                                     97,
		"smartctl_device_attribute|device=sda|attribute_name=Reallocated_Sector_Ct|attribute_value_type=raw":             8,
		"ssl_cert_not_after_timestamp_seconds|path=/etc/letsencrypt/live/exemple.org/cert.pem|cn=exemple.org|issuer=R11": float64(fin.Unix()),
		"ssl_certs_found_total":          1,
		"ssl_certs_read_errors_total":    1,
		"mirador_agent_root_age_seconds": 600,
	})

	// Choix de l'interface : résultats de l'assistant non envoyés (SPEC § 19).
	sans := NewRacine(chemin)
	sans.maintenant = r.maintenant
	sans.SansPareFeu, sans.SansSmart, sans.SansCertificats = true, true, true
	if p := collecter(t, sans); len(p) != 4 || p["mirador_agent_root_info|version=test"] != 1 {
		t.Errorf("tout retiré : seuls l'âge, les erreurs et la version de l'assistant attendus, obtenu %v", p)
	}
	// Un certificat retiré dans l'interface (SPEC § 21) : plus envoyé, et
	// plus compté dans ssl_certs_found_total.
	ig := NewRacine(chemin)
	ig.maintenant = r.maintenant
	ig.IgnorerCertificats([]string{"/etc/letsencrypt/live/exemple.org/cert.pem"})
	p2 := collecter(t, ig)
	for k := range p2 {
		if contient(k, "ssl_cert_not_after") {
			t.Errorf("certificat retiré envoyé : %s", k)
		}
	}
	if v, ok := p2["ssl_certs_found_total"]; !ok || v != 0 {
		t.Errorf("ssl_certs_found_total = %v, attendu 0", v)
	}
	sans.SansSmart = false
	if p := collecter(t, sans); p["smartctl_device_smart_status|device=sda"] != 1 || len(p) != 9 {
		t.Errorf("SMART seul attendu, obtenu %v", p)
	}

	// Nœud Proxmox (SPEC § 23.7) : invités nommés par l'assistant ; un
	// assistant au format 2 n'est « à jour » que hors Proxmox.
	res.Format = 2
	res.Proxmox = &racine.Proxmox{Noeud: "pve1", Invites: []racine.Invite{
		{ID: "100", Type: "qemu", Nom: "web-01", Memoire: 8192, Coeurs: 8, Macs: []string{"bc:24:11:aa:bb:01"}}, {ID: "101", Type: "lxc"}}}
	if err := racine.Ecrire(chemin, res); err != nil {
		t.Fatal(err)
	}
	pve := NewRacine(chemin)
	pve.maintenant = r.maintenant
	pve.Proxmox = true
	p3 := collecter(t, pve)
	verifier(t, p3, map[string]float64{
		"mirador_pve_invite_info|id=100|type=qemu|nom=web-01|noeud=pve1": 1,
		"mirador_pve_invite_info|id=101|type=lxc|nom=|noeud=pve1":        1,
		"mirador_pve_invite_memoire_max_octets|id=100|type=qemu":         8192 << 20,
		"mirador_pve_invite_coeurs|id=100|type=qemu":                     8,
		"mirador_pve_invite_mac|id=100|type=qemu|mac=bc:24:11:aa:bb:01":  1,
		"mirador_agent_root_a_jour":                                      0,
	})
	horsPVE := NewRacine(chemin)
	horsPVE.maintenant = r.maintenant
	if p := collecter(t, horsPVE); p["mirador_agent_root_a_jour"] != 1 {
		t.Error("format 2 hors Proxmox : assistant à jour attendu")
	}

	// Assistant arrêté depuis 3 h : plus de valeurs, seulement l'âge.
	r.maintenant = func() time.Time { return t0.Add(3 * time.Hour) }
	p = collecter(t, r)
	if len(p) != 4 || p["mirador_agent_root_age_seconds"] != 3*3600 {
		t.Errorf("fichier trop vieux : seuls l'âge et les erreurs attendus, obtenu %v", p)
	}
}

func TestRacineAbsente(t *testing.T) {
	r := NewRacine(filepath.Join(t.TempDir(), "absent.json"))
	if p := collecter(t, r); len(p) != 0 {
		t.Errorf("sans assistant, aucun point attendu : %v", p)
	}
}

// Température d'un NVMe lue en direct (SPEC § 296) : un pic vu par SMART
// n'est plus répété jusqu'à la lecture suivante, 30 min plus tard.
func TestRacineTemperatureNVMe(t *testing.T) {
	for nom, dossier := range map[string]string{
		"sous le contrôleur": "class/nvme/nvme0/hwmon3",
		"sous la carte PCI":  "class/nvme/nvme0/device/hwmon/hwmon3",
	} {
		t.Run(nom, func(t *testing.T) {
			sys := arbre(t, map[string]string{dossier + "/temp1_input": "42850\n", dossier + "/temp2_input": "46850\n"})
			chemin := filepath.Join(t.TempDir(), "root.json")
			pic, sata := 61.0, 38.0
			t0 := time.Date(2026, 12, 22, 23, 8, 0, 0, time.UTC)
			if err := racine.Ecrire(chemin, &racine.Resultat{Horodatage: t0, Smart: []racine.Disque{
				{Nom: "nvme0", Temperature: &pic}, {Nom: "nvme1", Temperature: &pic}, {Nom: "sda", Temperature: &sata},
			}}); err != nil {
				t.Fatal(err)
			}
			r := NewRacine(chemin)
			r.Sys = sys
			r.maintenant = func() time.Time { return t0.Add(20 * time.Minute) }
			attendre := func(nvme0 float64) {
				t.Helper()
				verifier(t, collecter(t, r), map[string]float64{
					"smartctl_device_temperature|device=nvme0|temperature_type=current": nvme0,
					"smartctl_device_temperature|device=nvme1|temperature_type=current": 61, // pas de capteur : valeur SMART
					"smartctl_device_temperature|device=sda|temperature_type=current":   38,
				})
			}
			attendre(42.85)
			// Capteur renuméroté par le noyau : valeur SMART une fois, puis retrouvé.
			ancien := filepath.Join(sys, dossier)
			if err := os.Rename(ancien, filepath.Join(filepath.Dir(ancien), "hwmon7")); err != nil {
				t.Fatal(err)
			}
			attendre(61)
			attendre(42.85)
		})
	}
}

func BenchmarkTemperatureNVMe(b *testing.B) {
	sys := b.TempDir()
	d := filepath.Join(sys, "class/nvme/nvme0/hwmon3")
	if err := os.MkdirAll(d, 0o755); err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d, "temp1_input"), []byte("42850\n"), 0o600); err != nil {
		b.Fatal(err)
	}
	r := &Racine{Sys: sys}
	b.ReportAllocs()
	for b.Loop() {
		if _, ok := r.temperatureNVMe("nvme0"); !ok {
			b.Fatal("température attendue")
		}
	}
}

// Cluster et réplications Proxmox (SPEC § 408) ; plus rien si le relevé date.
func TestRacineCluster(t *testing.T) {
	t0 := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	res := &racine.Resultat{Horodatage: t0, ClusterLe: t0,
		Cluster: &racine.ClusterPVE{Nom: "ex", Noeud: "pve1", Quorum: true,
			Noeuds: []racine.NoeudPVE{{Nom: "pve2", EnLigne: true}, {Nom: "pve3"}}},
		Replications: []racine.ReplicationPVE{{ID: "100", Cible: "pve2", Echecs: 2, Derniere: t0}, {ID: "101", Cible: "pve2"}}}
	chemin := filepath.Join(t.TempDir(), "root.json")
	if err := racine.Ecrire(chemin, res); err != nil {
		t.Fatal(err)
	}
	r := NewRacine(chemin)
	r.maintenant = func() time.Time { return t0.Add(time.Minute) }
	p := collecter(t, r)
	verifier(t, p, map[string]float64{
		"mirador_pve_cluster_info|cluster=ex|noeud=pve1":              1,
		"mirador_pve_cluster_quorum|cluster=ex":                       1,
		"mirador_pve_noeud_en_ligne|cluster=ex|noeud=pve2":            1,
		"mirador_pve_noeud_en_ligne|cluster=ex|noeud=pve3":            0,
		"mirador_pve_replication_echecs|id=100|cible=pve2":            2,
		"mirador_pve_replication_timestamp_seconds|id=100|cible=pve2": float64(t0.Unix()),
		"mirador_pve_replication_echecs|id=101|cible=pve2":            0,
	})
	if _, la := p["mirador_pve_replication_timestamp_seconds|id=101|cible=pve2"]; la {
		t.Error("date d'une copie jamais faite")
	}
	r.maintenant = func() time.Time { return t0.Add(46 * time.Minute) }
	if _, la := collecter(t, r)["mirador_pve_cluster_quorum|cluster=ex"]; la {
		t.Error("vieux « quorum présent » encore envoyé")
	}
}
