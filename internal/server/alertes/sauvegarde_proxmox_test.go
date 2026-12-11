// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"context"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
)

// SauvegardeProxmoxEnEchec (SPEC § 201) : une alerte par VM en échec ;
// travail en échec sans détail : une pour le travail ; rien pour une
// sauvegarde réussie ni pour une tâche suivie (TacheEnEchec* s'en charge).
func TestSauvegardeProxmoxEnEchec(t *testing.T) {
	db := tsdbTest(t)
	fin := time.Now().Truncate(time.Minute)
	debut := fin.Add(-10 * time.Minute)
	ecrire := func(v float64, kv ...string) {
		ecrirePoints(t, db, labels.FromStrings(kv...), debut, fin, 30*time.Second, func(time.Time) float64 { return v })
	}
	// pve1 : travail en échec, VM 101 en échec, VM 100 réussie.
	ecrire(1, "__name__", "mirador_tache_code", "instance", "pve1", "source", "pve", "tache", "vzdump")
	ecrire(1, "__name__", "mirador_tache_vm", "instance", "pve1", "source", "pve", "tache", "vzdump", "vm", "100", "type", "qemu", "nom", "web")
	ecrire(0, "__name__", "mirador_tache_vm", "instance", "pve1", "source", "pve", "tache", "vzdump", "vm", "101", "type", "qemu", "nom", "base")
	// pve2 : travail en échec sans détail par VM (stockage injoignable).
	ecrire(255, "__name__", "mirador_tache_code", "instance", "pve2", "source", "pve", "tache", "vzdump")
	// pve3 : réussie.
	ecrire(0, "__name__", "mirador_tache_code", "instance", "pve3", "source", "pve", "tache", "vzdump")
	ecrire(1, "__name__", "mirador_tache_vm", "instance", "pve3", "source", "pve", "tache", "vzdump", "vm", "300", "type", "lxc", "nom", "dns")
	// pve4 : en échec mais suivie (TacheEnEchec* parle déjà).
	ecrire(1, "__name__", "mirador_tache_code", "instance", "pve4", "source", "pve", "tache", "vzdump")
	ecrire(1, "__name__", "mirador_tache_suivie", "instance", "pve4", "source", "pve", "tache", "vzdump", "gravite", "critical")
	// Timer systemd en échec : pas une sauvegarde Proxmox.
	ecrire(1, "__name__", "mirador_tache_code", "instance", "srv", "source", "systemd", "tache", "logrotate")

	l := NouveauLecteur(db, nil)
	ech, err := l.Instant(context.Background(), ExprSauvegardeProxmoxEnEchec, fin)
	if err != nil {
		t.Fatal(err)
	}
	var vus []string
	for _, e := range ech {
		vus = append(vus, e.Etiquettes.Get("instance")+"/"+e.Etiquettes.Get("vm"))
	}
	sort.Strings(vus)
	if strings.Join(vus, " ") != "pve1/101 pve2/" {
		t.Fatalf("alertes : %v", vus)
	}
	// Règle posée d'office, critique, texte lisible dans les deux cas.
	var r *Regle
	for _, x := range ReglesMirador() {
		if x.Nom == "SauvegardeProxmoxEnEchec" {
			r = &x
		}
	}
	if r == nil || !r.Active || r.Gravite != Critique {
		t.Fatalf("règle : %+v", r)
	}
	m, err := compilerModele(r.Resume)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range ech {
		txt := remplir(m, r.Resume, e.Etiquettes.Map(), e.Valeur)
		if e.Etiquettes.Get("vm") != "" && txt != "Sauvegarde Proxmox en échec sur pve1 : 101 base" ||
			e.Etiquettes.Get("vm") == "" && txt != "Sauvegarde Proxmox en échec sur pve2 (vzdump)" {
			t.Errorf("résumé : %q", txt)
		}
	}
}
