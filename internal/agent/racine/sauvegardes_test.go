// SPDX-License-Identifier: GPL-3.0-or-later

package racine

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Journal d'une sauvegarde vzdump (forme réelle, raccourcie) : deux VM vers
// PBS, une en échec, un conteneur vers un stockage local.
const journalVzdump = `INFO: starting new backup job: vzdump --all 1 --storage pbs-maison --mode snapshot --notes-template '{{guestname}}'
INFO: Starting Backup of VM 101 (qemu)
INFO: Backup started at 2026-11-20 02:00:02
INFO: status = running
INFO: VM Name: web
INFO: include disk 'scsi0' 'local-lvm:vm-101-disk-0' 32G
INFO: backup was done incrementally, reused 28.10 GiB (87%)
INFO: transferred 4.10 GiB in 180 seconds (23.3 MiB/s)
INFO: Finished Backup of VM 101 (00:03:01)
INFO: Backup finished at 2026-11-20 02:03:03
INFO: Starting Backup of VM 104 (qemu)
INFO: VM Name: nextcloud
ERROR: Backup of VM 104 failed - unable to create temporary directory '/var/tmp/vzdumptmp1234' - Permission denied
INFO: Failed at 2026-11-20 02:03:05
INFO: Starting Backup of VM 200 (lxc)
INFO: CT Name: ha
INFO: archive file size: 2.80GB
INFO: Finished Backup of VM 200 (00:02:10)
INFO: Backup job finished with errors
TASK ERROR: job errors
`

const travauxCfg = `vzdump: backup-1a2b3c4d-5e6f
	comment Sauvegardes de nuit
	schedule 02:00
	all 1
	enabled 1
	mode snapshot
	storage pbs-maison

vzdump: backup-ancien
	schedule sat 03:00
	enabled 0
	storage local

realm-sync: sync-ad
	schedule daily
`

func TestJournalSauvegarde(t *testing.T) {
	d := analyserJournalSauvegarde([]byte(journalVzdump))
	if d.Stockage != "pbs-maison" || len(d.VMs) != 3 {
		t.Fatalf("détail : %+v", d)
	}
	v := d.VMs
	if v[0].ID != "101" || v[0].Nom != "web" || !v[0].OK || v[0].Duree != 181 || v[0].Envoye < 4.09*(1<<30) || v[0].Envoye > 4.11*(1<<30) ||
		v[0].Octets != v[0].Total || v[0].Total < 32.1*(1<<30) || v[0].Total > 32.3*(1<<30) {
		t.Errorf("VM 101 : %+v", v[0])
	}
	if v[1].ID != "104" || v[1].OK || v[1].Nom != "nextcloud" || v[1].Message == "" {
		t.Errorf("VM 104 : %+v", v[1])
	}
	if v[2].ID != "200" || v[2].Type != "lxc" || v[2].Nom != "ha" || !v[2].OK || v[2].Octets < 2.79*(1<<30) {
		t.Errorf("CT 200 : %+v", v[2])
	}
	if len(d.Erreurs) != 2 || d.Erreurs[0][:37] != "Backup of VM 104 failed - unable to c" || d.Erreurs[1] != "job errors" {
		t.Errorf("erreurs : %q", d.Erreurs)
	}
	tr := lireTravaux([]byte(travauxCfg))
	if len(tr) != 2 || tr[0].Planning != "02:00" || tr[0].Commentaire != "Sauvegardes de nuit" || !tr[0].Actif || tr[1].Actif {
		t.Fatalf("travaux : %+v", tr)
	}
}

// SPEC § 626 : ce qui est vraiment envoyé, et la taille de la VM.
func TestTailleEnvoyee(t *testing.T) {
	const go_ = 1 << 30
	pbs := "INFO: creating Proxmox Backup Server archive 'vm/101/2027-01-01T01:00:00Z'\n"
	for nom, x := range map[string]struct {
		journal               string
		envoye, total, octets float64
	}{
		"VM lue en entier (après un redémarrage)": {pbs + "INFO: backup is sparse: 12.00 GiB (37%) total zero data\nINFO: backup was done incrementally, reused 30.80 GiB (96%)\nINFO: transferred 32.00 GiB in 56 seconds (585.1 MiB/s)\n", 1.2, 32, 32},
		"VM, seulement ce qui a changé":           {pbs + "INFO: using fast incremental mode (dirty-bitmap), 1.5 GiB dirty of 32.0 GiB total\nINFO: backup was done incrementally, reused 30.75 GiB (96%)\nINFO: transferred 1.50 GiB in 9 seconds (170 MiB/s)\n", 1.25, 32, 32},
		"VM, rien de changé":                      {pbs + "INFO: backup was done incrementally, reused 32.00 GiB (100%)\nINFO: transferred 32.00 GiB in 20 seconds (1.6 GiB/s)\n", 0, 32, 32},
		"VM, première copie":                      {pbs + "INFO: transferred 32.00 GiB in 300 seconds (109 MiB/s)\n", 32, 32, 32},
		"conteneur vers un PBS":                   {"INFO: creating Proxmox Backup Server archive 'ct/101/2027-01-01T01:00:00Z'\nINFO: root.pxar: had to backup 512 MiB of 1.5 GiB (compressed 120 MiB) in 12.30s\nINFO: root.pxar: backup was done incrementally, reused 1 GiB (66.7%)\nINFO: catalog.pcat1: had to backup 512 MiB of 512 MiB (compressed 1 MiB) in 1.00s\n", 1, 2, 2},
		"VM vers un dossier":                      {"INFO: transferred 32.00 GiB in 300 seconds (109 MiB/s)\nINFO: archive file size: 4.00GB\n", 4, 32, 4},
		"conteneur vers un dossier":               {"INFO: Total bytes written: 8589934592 (8.0GiB, 90MiB/s)\nINFO: archive file size: 3.00GB\n", 3, 8, 3},
		// Lignes relevées sur un vrai nœud (02/01/2027).
		"réel, VM lue en entier":            {pbs + "INFO: backup was done incrementally, reused 103.41 GiB (96%)\nINFO: transferred 107.00 GiB in 124 seconds (883.6 MiB/s)\n", 3.59, 107, 107},
		"réel, ce qui a changé":             {pbs + "INFO: using fast incremental mode (dirty-bitmap), 996.0 MiB dirty of 32.0 GiB total\nINFO: backup was done incrementally, reused 31.10 GiB (97%)\nINFO: transferred 996.00 MiB in 6 seconds (166.0 MiB/s)\n", 0.9, 32, 32},
		"réel, conteneur en deux temps":     {"INFO: first sync finished - transferred 9.89G bytes in 54s\nINFO: final sync finished - transferred 52.75M bytes in 0s\nINFO: creating Proxmox Backup Server archive 'ct/101/2027-01-01T01:00:00Z'\nINFO: root.pxar: had to backup 535.004 MiB of 9.219 GiB (compressed 139.034 MiB) in 27.73 s (average 19.296 MiB/s)\nINFO: root.pxar: backup was done incrementally, reused 8.696 GiB (94.3%)\n", 0.522, 9.219, 9.219},
		"stockage inconnu : rien d'inventé": {"INFO: transferred 32.00 GiB in 300 seconds (109 MiB/s)\n", 0, 0, 32},
	} {
		d := analyserJournalSauvegarde([]byte("INFO: Starting Backup of VM 101 (qemu)\n" + x.journal + "INFO: Finished Backup of VM 101 (00:03:01)\n"))
		if len(d.VMs) != 1 {
			t.Fatalf("%s : %+v", nom, d.VMs)
		}
		v := d.VMs[0]
		for quoi, p := range map[string][2]float64{"envoyé": {v.Envoye, x.envoye}, "total": {v.Total, x.total}, "octets": {v.Octets, x.octets}} {
			if e := p[0]/go_ - p[1]; e > 0.02 || e < -0.02 {
				t.Errorf("%s : %s %.2f Go, attendu %.2f", nom, quoi, p[0]/go_, p[1])
			}
		}
	}
}

func TestProchainePVE(t *testing.T) {
	paris, _ := time.LoadLocation("Europe/Paris")
	maintenant := time.Date(2026, 11, 20, 10, 0, 0, 0, paris) // vendredi
	for planning, attendu := range map[string]string{
		"02:00":          "2026-11-21 02:00",
		"daily":          "2026-11-21 00:00",
		"sat 03:00":      "2026-11-21 03:00",
		"mon..fri 21:0":  "2026-11-20 21:00",
		"mon,wed 01:30":  "2026-11-23 01:30",
		"sat..mon 23:00": "2026-11-21 23:00",
		"*/2:00":         "",
		"lundi 02:00":    "",
	} {
		got := prochainePVE(planning, maintenant)
		texte := ""
		if !got.IsZero() {
			texte = got.Format("2006-01-02 15:04")
		}
		if texte != attendu {
			t.Errorf("%q : %q, attendu %q", planning, texte, attendu)
		}
	}
}

// Bout en bout : index des tâches, journal retrouvé par l'UPID, travail planifié.
func TestCompleterSauvegardes(t *testing.T) {
	dir := t.TempDir()
	ancienD, ancienT := dossierTachesPVE, travauxPVE
	t.Cleanup(func() { dossierTachesPVE, travauxPVE = ancienD, ancienT })
	dossierTachesPVE, travauxPVE = filepath.Join(dir, "tasks"), filepath.Join(dir, "jobs.cfg")
	upid := "UPID:pve1:0000AB12:0123ABCD:673D3A42:vzdump::root@pam:"
	_ = os.MkdirAll(filepath.Join(dossierTachesPVE, "2"), 0o755)
	_ = os.WriteFile(filepath.Join(dossierTachesPVE, "2", upid), []byte(journalVzdump), 0o644)
	_ = os.WriteFile(travauxPVE, []byte(travauxCfg), 0o644)
	taches := analyserTaches([]byte(upid+" 673D3B6E job errors\n"), "pve")
	if len(taches) != 1 || taches[0].Nom != "vzdump" {
		t.Fatalf("index : %+v", taches)
	}
	completerSauvegardes(taches, time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC))
	d := taches[0].Detail
	if d == nil || len(d.VMs) != 3 || d.Planning != "02:00" || d.Commentaire != "Sauvegardes de nuit" || d.Stockage != "pbs-maison" ||
		!d.Prochaine.Equal(time.Date(2026, 11, 21, 2, 0, 0, 0, time.UTC)) {
		t.Fatalf("détail : %+v", d)
	}
	// UPID piégé : pas de chemin.
	if cheminJournal("UPID:../../etc/passwd") != "" {
		t.Error("chemin hors du dossier accepté")
	}
}
