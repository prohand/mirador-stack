// SPDX-License-Identifier: GPL-3.0-or-later

//go:build unix

package racine

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// ecrireJournal : un journal de tâche dans le dossier attendu, pour un UPID.
func ecrireJournal(t *testing.T, chemin, contenu string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(chemin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(chemin, []byte(contenu), 0o644); err != nil {
		t.Fatal(err)
	}
}

// longJournalVzdump : n VM (à partir de 100), environ 11 Kio par VM ; la VM
// enEchec échoue, les autres réussissent.
func longJournalVzdump(n, enEchec int) string {
	var b strings.Builder
	b.WriteString("INFO: starting new backup job: vzdump --all 1 --storage pbs-maison\n")
	for i := 0; i < n; i++ {
		id := 100 + i
		fmt.Fprintf(&b, "INFO: Starting Backup of VM %d (qemu)\nINFO: VM Name: vm%d\n", id, id)
		for k := 0; k < 160; k++ {
			fmt.Fprintf(&b, "INFO: %3d%% (12.%d GiB of 32.0 GiB) in %ds, read: 210.0 MiB/s, write: 0 B/s\n", k*100/160, k, k*3)
		}
		fmt.Fprintf(&b, "INFO: transferred %d.00 GiB in 300 seconds (100 MiB/s)\n", i+1)
		if id == enEchec {
			fmt.Fprintf(&b, "ERROR: Backup of VM %d failed - disque absent\n", id)
			continue
		}
		fmt.Fprintf(&b, "INFO: Finished Backup of VM %d (00:05:01)\n", id)
	}
	b.WriteString("INFO: Backup job finished\nTASK OK\n")
	return b.String()
}

func detailVzdump(t *testing.T, journal string) *DetailSauvegarde {
	t.Helper()
	dir := t.TempDir()
	ancienD, ancienT := dossierTachesPVE, travauxPVE
	t.Cleanup(func() { dossierTachesPVE, travauxPVE = ancienD, ancienT })
	dossierTachesPVE, travauxPVE = filepath.Join(dir, "tasks"), filepath.Join(dir, "absent")
	upid := "UPID:pve1:0000AB12:0123ABCD:673D3A42:vzdump::root@pam:"
	ecrireJournal(t, filepath.Join(dossierTachesPVE, "2", upid), journal)
	taches := analyserTaches([]byte(upid+" 673D3B6E OK\n"), "pve")
	completerSauvegardes(taches, time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC))
	if len(taches) != 1 || taches[0].Detail == nil {
		t.Fatalf("tâches : %+v", taches)
	}
	return taches[0].Detail
}

// N° 4 : un journal vzdump de plus de 256 Kio donnait la VM en cours à la
// coupure « en échec » et oubliait les suivantes.
func TestRevue2512JournalVzdumpLong(t *testing.T) {
	// 40 VM (environ 450 Kio) : tout est lu.
	d := detailVzdump(t, longJournalVzdump(40, 138))
	if len(d.VMs) != 40 {
		t.Fatalf("%d VM, attendu 40", len(d.VMs))
	}
	for _, v := range d.VMs {
		if v.OK == (v.ID == "138") {
			t.Errorf("VM %s : %+v", v.ID, v)
		}
	}
	// 100 VM (plus de 1 Mio) : le milieu manque, mais aucune VM n'est dite
	// en échec à tort, et la fin est là avec noms et tailles.
	d = detailVzdump(t, longJournalVzdump(100, 198))
	if len(d.VMs) < 40 || len(d.VMs) >= 100 {
		t.Fatalf("%d VM", len(d.VMs))
	}
	for _, v := range d.VMs {
		if v.OK == (v.ID == "198") || v.Octets <= 0 {
			t.Errorf("VM %s : %+v", v.ID, v)
		}
	}
	if der := d.VMs[len(d.VMs)-1]; der.ID != "199" || der.Nom != "vm199" || der.Duree != 301 {
		t.Errorf("dernière VM : %+v", der)
	}
}

// VM à cheval sur la coupure : jugée d'après sa fin si elle est lue, sinon
// absente (ni réussie ni en échec). Sans coupure, une VM sans ligne de fin
// (travail arrêté) reste en échec.
func TestRevue2512VMSurLaCoupure(t *testing.T) {
	debut := []byte("INFO: Starting Backup of VM 101 (qemu)\nINFO: VM Name: web\n")
	d := analyserJournalSauvegarde(debut, []byte("INFO: transferred 4.00 GiB in 9 seconds\nINFO: Finished Backup of VM 101 (00:01:00)\n"))
	if len(d.VMs) != 1 || !d.VMs[0].OK || d.VMs[0].Nom != "web" || d.VMs[0].Type != "qemu" || d.VMs[0].Octets != 4<<30 {
		t.Errorf("fin lue : %+v", d.VMs)
	}
	d = analyserJournalSauvegarde(debut, []byte("INFO: CT Name: ha\nERROR: Backup of VM 150 failed - plein\nINFO: Starting Backup of VM 151 (lxc)\n"))
	if len(d.VMs) != 2 || d.VMs[0].ID != "150" || d.VMs[0].OK || d.VMs[0].Nom != "ha" || d.VMs[1].ID != "151" || d.VMs[1].OK {
		t.Errorf("fin non lue : %+v", d.VMs)
	}
	if d = analyserJournalSauvegarde(debut); len(d.VMs) != 1 || d.VMs[0].OK {
		t.Errorf("journal entier, travail arrêté : %+v", d.VMs)
	}
}

// N° 4, PBS : la liste des vérifications en échec est à la fin du journal.
func TestRevue2512JournalPBSLong(t *testing.T) {
	ancien := dossierTachesPBS
	t.Cleanup(func() { dossierTachesPBS = ancien })
	dossierTachesPBS = t.TempDir()
	var b strings.Builder
	const heure = "2026-12-25T04:00:00+01:00: "
	for i := 0; i < 8000; i++ {
		fmt.Fprintf(&b, heure+"  verified 10.00/20.00 MiB in 1.00 seconds, speed 10.00/20.00 MiB/s (0 errors)\n")
	}
	b.WriteString(heure + "Failed to verify the following snapshots/groups:\n" + heure + "\tvm/101/2026-12-24T01:00:00Z\n" +
		heure + "TASK ERROR: verification failed - please check the log for details\n")
	upid := "UPID:pbs1:0000AB12:0123ABCD:00000001:673D3A42:verificationjob:store1:root@pam:"
	ecrireJournal(t, filepath.Join(dossierTachesPBS, "CD", upid), b.String())
	taches := []TacheProxmox{{Nom: "verificationjob store1", Source: "pbs", upid: upid}}
	completerPBS(taches)
	d := taches[0].Detail
	if d == nil || len(d.Erreurs) != 2 || !strings.Contains(d.Erreurs[0], "vm/101") {
		t.Fatalf("détail : %+v", d)
	}
	if !strings.HasPrefix(d.Resume[0].Valeur, "≥ ") {
		t.Errorf("nombre incomplet donné comme exact : %+v", d.Resume)
	}
}

// firewalld 2.x en nftables, forme réduite de « nft list ruleset » (écrite
// à la main, zone « public » par défaut).
const nftFirewalld = `table inet firewalld {
	chain filter_INPUT {
		type filter hook input priority filter + 10; policy accept;
		ct state { established, related } accept
		ct status dnat accept
		iifname "lo" accept
		ct state invalid drop
		jump filter_INPUT_ZONES
		reject with icmpx admin-prohibited
	}
	chain filter_FORWARD {
		type filter hook forward priority filter + 10; policy accept;
		reject with icmpx admin-prohibited
	}
	chain filter_INPUT_ZONES {
		iifname "eth0" goto filter_IN_public
		goto filter_IN_public
	}
	chain filter_IN_public {
		jump filter_IN_public_allow
		meta l4proto { icmp, ipv6-icmp } accept
		reject with icmpx admin-prohibited
	}
	chain filter_IN_public_allow {
		tcp dport 22 accept
	}
}
`

// N° 26 : IPv4 et IPv6 séparés, refus final reconnu, et jamais « fermé »
// pour une machine ouverte.
func TestRevue2512PareFeu(t *testing.T) {
	const ip6Seul = `table ip6 filter {
	chain input {
		type filter hook input priority filter; policy drop;
		tcp dport 22 accept
	}
}
`
	const ufwOuvert = `-P INPUT ACCEPT
-N ufw-before-input
-N ufw-not-local
-A INPUT -j ufw-before-input
-A ufw-before-input -i lo -j ACCEPT
-A ufw-before-input -j ufw-not-local
-A ufw-not-local -m addrtype --dst-type LOCAL -j RETURN
-A ufw-not-local -j DROP
`
	const iptablesRejet = `-P INPUT ACCEPT
-N INPUT_ZONES
-N IN_public
-A INPUT -m conntrack --ctstate RELATED,ESTABLISHED -j ACCEPT
-A INPUT -j INPUT_ZONES
-A INPUT -m comment --comment "le reste -j ACCEPT" -j REJECT --reject-with icmp-host-prohibited
-A INPUT_ZONES -i eth0 -g IN_public
-A INPUT_ZONES -g IN_public
-A IN_public -p tcp -m tcp --dport 22 -j ACCEPT
`
	cas := []struct {
		nom              string
		ipt, nft         string
		outil, politique string
		politique6       string
	}{
		{"table ip6 seule", iptablesAccept, ip6Seul, "iptables", "ACCEPT", "DROP"},
		{"firewalld", iptablesAccept, nftFirewalld, "nftables", "REJECT", "REJECT"},
		{"firewalld, zone trusted", iptablesAccept, strings.ReplaceAll(nftFirewalld,
			"\t\tjump filter_IN_public_allow\n", "\t\tcounter packets 3 bytes 180 accept\n"), "iptables", "ACCEPT", "AUCUNE"},
		{"règle finale avec journal et compteur", iptablesAccept, strings.Replace(ip6Seul, "table ip6", "table ip", 1) +
			"table inet x {\n\tchain entree {\n\t\ttype filter hook input priority filter; policy accept;\n\t\tcounter packets 1 bytes 2 log prefix \"NON \" level info drop\n\t}\n}\n",
			"nftables", "DROP", "DROP"},
		{"rejet pour un port seulement", iptablesAccept, "table inet x {\n\tchain entree {\n\t\ttype filter hook input priority filter; policy accept;\n\t\ttcp dport 23 reject\n\t}\n}\n",
			"iptables", "ACCEPT", "AUCUNE"},
		{"iptables, rejet final", iptablesRejet, "", "iptables", "REJECT", "AUCUNE"},
		{"ufw en « allow incoming »", ufwOuvert, "", "iptables", "ACCEPT", "AUCUNE"},
	}
	for _, c := range cas {
		t.Run(c.nom, func(t *testing.T) {
			pf, err := lirePareFeu(&progFactices{ipt: []byte(c.ipt), nft: []byte(c.nft)})
			if err != nil {
				t.Fatal(err)
			}
			if pf.Outil != c.outil || pf.Politique != c.politique || pf.IPv6 == nil || pf.IPv6.Politique != c.politique6 {
				t.Errorf("obtenu %+v, IPv6 %+v", pf, pf.IPv6)
			}
		})
	}
}

// N° 61 : un fichier écrit par un assistant plus récent reste lisible.
func TestRevue2512LireAssistantPlusRecent(t *testing.T) {
	chemin := filepath.Join(t.TempDir(), "root.json")
	if err := os.WriteFile(chemin, []byte(`{"version":"99.0.0","format":999,"horodatage":"2026-12-25T10:00:00Z",`+
		`"pare_feu":{"outil":"iptables","politique":"DROP","regles":3,"champ_futur":1},"mesure_future":{"a":[1]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := Lire(chemin)
	if err != nil || r.Format != 999 || r.PareFeu == nil || r.PareFeu.Politique != "DROP" {
		t.Fatalf("%+v, %v", r, err)
	}
	// Garde-fou gardé : fichier coupé, ou champ inconnu sans être plus récent.
	for _, mauvais := range []string{`{"version":`, `{"format":999,"version":`, `{"format":11,"inconnu":1}`} {
		if err := os.WriteFile(chemin, []byte(mauvais), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Lire(chemin); err == nil {
			t.Errorf("%s accepté", mauvais)
		}
	}
}
