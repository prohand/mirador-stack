// SPDX-License-Identifier: GPL-3.0-or-later

package racine

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// journauxTaches : journaux de Proxmox dans un dossier d'essai.
func journauxTaches(t *testing.T) {
	t.Helper()
	a, b := indexPVE, archivePBS
	t.Cleanup(func() { indexPVE, archivePBS = a, b })
	d := t.TempDir()
	indexPVE, archivePBS = filepath.Join(d, "index"), filepath.Join(d, "archive")
}

func lignePVE(typ, id string, fin time.Time, statut string) string {
	return fmt.Sprintf("UPID:pve:000003E8:00001234:%08X:%s:%s:root@pam: %08X %s\n", fin.Unix()-60, typ, id, fin.Unix(), statut)
}

func ecrireTaches(t *testing.T, chemin, contenu string) {
	t.Helper()
	if err := os.WriteFile(chemin, []byte(contenu), 0o600); err != nil {
		t.Fatal(err)
	}
}

// Journal des tâches mis de côté par Proxmox : la dernière sauvegarde reste connue.
func TestTachesJournalMisDeCote(t *testing.T) {
	journauxTaches(t)
	m := time.Now()
	h := func(n int) time.Time { return m.Add(-time.Duration(n) * time.Hour) }
	ecrireTaches(t, indexPVE+".1", lignePVE("vzdump", "", h(30), "OK")+lignePVE("vzdump", "105", h(20), "OK")+
		lignePVE("vzdump", "900", h(24*200), "job errors")+ // travail supprimé depuis longtemps
		strings.TrimSuffix(lignePVE("vzdump", "", h(10), "job errors"), "\n")) // dernière ligne sans fin
	ecrireTaches(t, indexPVE, lignePVE("vncshell", "", h(2), "OK")+lignePVE("vzdump", "105", h(1), "WARNINGS: 1"))
	ecrireTaches(t, archivePBS+".1", fmt.Sprintf("UPID:pbs:000003E8:00001234:00000005:%08X:garbage_collection:store1:root@pam: %08X OK\n", h(9).Unix(), h(8).Unix()))
	par := map[string]TacheProxmox{}
	l := lireTachesProxmox()
	for _, x := range l {
		par[x.Source+"|"+x.Nom] = x
	}
	if len(l) != 3 || len(par) != 3 {
		t.Fatalf("tâches : %+v", l)
	}
	if x := par["pve|vzdump"]; x.OK || x.Fin.Unix() != h(10).Unix() {
		t.Errorf("sauvegarde d'avant la mise de côté : %+v", x)
	}
	if x := par["pve|vzdump 105"]; x.Fin.Unix() != h(1).Unix() {
		t.Errorf("la plus récente doit gagner : %+v", x)
	}
	if x := par["pbs|garbage_collection store1"]; !x.OK {
		t.Errorf("PBS : %+v", x)
	}
}

// 256 Kio lus en tout ; journal en cours assez long : l'ancien n'est pas lu.
func TestTachesJournalMisDeCoteBorne(t *testing.T) {
	journauxTaches(t)
	m := time.Now()
	vieux := lignePVE("vzdump", "", m.Add(-time.Hour), "OK")
	bruit := lignePVE("vncshell", "", m, "OK")
	ecrireTaches(t, indexPVE+".1", strings.Repeat(bruit, 2*finLueTaches/len(bruit))+vieux)
	ecrireTaches(t, indexPVE, strings.Repeat(bruit, finLueTaches/2/len(bruit)))
	if b := lireJournalTaches(indexPVE, m); len(b) > finLueTaches || !strings.Contains(string(b), vieux) {
		t.Errorf("lu : %d octets", len(b))
	}
	ecrireTaches(t, indexPVE, strings.Repeat(bruit, 1+finLueTaches/len(bruit)))
	if b := lireJournalTaches(indexPVE, m); len(b) != finLueTaches || strings.Contains(string(b), vieux) {
		t.Errorf("journal en cours assez long : ancien lu quand même (%d octets)", len(b))
	}
}
