// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package collect

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// Nettoyage de Kea : les baux passent dans un fichier à côté et le fichier
// courant repart presque vide. Les baux en cours ne disparaissent pas.
func TestKeaApresNettoyage(t *testing.T) {
	const entete = "address,hwaddr,client_id,valid_lifetime,expire,subnet_id,fqdn_fwd,fqdn_rev,hostname,state,user_context\n"
	t0 := time.Unix(1_800_000_000, 0)
	ligne := func(ip, mac, nom, etat string) string {
		return fmt.Sprintf("%s,%s,,3600,%d,1,0,0,%s,%s,\n", ip, mac, t0.Unix()+3600, nom, etat)
	}
	a := ligne("192.0.2.10", "00:16:3e:00:00:0a", "alpha", "0")
	b := ligne("192.0.2.11", "00:16:3e:00:00:0b", "beta", "0")
	bRendu := ligne("192.0.2.11", "00:16:3e:00:00:0b", "beta", "2")
	c := ligne("192.0.2.12", "00:16:3e:00:00:0c", "gamma", "0")
	for _, x := range []struct {
		nom      string
		fichiers map[string]string
		attendu  []string
	}{
		{"nettoyage fini", map[string]string{".2": a + b, "": bRendu + c}, []string{"alpha", "gamma"}},
		{"nettoyage en cours", map[string]string{".2": a, ".1": b, "": c}, []string{"alpha", "beta", "gamma"}},
		{"arrêté juste avant la fin", map[string]string{".completed": a + b, ".2": c, "": ""}, []string{"alpha", "beta"}},
		{"sans nettoyage", map[string]string{"": a}, []string{"alpha"}},
	} {
		racine := t.TempDir()
		dossier := filepath.Join(racine, "var/lib/kea")
		if err := os.MkdirAll(dossier, 0o755); err != nil {
			t.Fatal(err)
		}
		for suffixe, contenu := range x.fichiers {
			if err := os.WriteFile(filepath.Join(dossier, "kea-leases4.csv"+suffixe), []byte(entete+contenu), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		baux, err := NewBauxDHCP(racine).lire(t0)
		if err != nil {
			t.Fatal(err)
		}
		var noms []string
		for _, l := range baux {
			noms = append(noms, l.nom)
		}
		slices.Sort(noms)
		if !slices.Equal(noms, x.attendu) {
			t.Errorf("%s : %v, attendu %v", x.nom, noms, x.attendu)
		}
	}
}
