// SPDX-License-Identifier: GPL-3.0-or-later

package collect

// Processus tués faute de mémoire (OOM), revue du 25/12.
//
// Sur une machine ou une VM : compteur « oom_kill » de /proc/vmstat.
//
// Dans un conteneur (LXC, Docker…), /proc/vmstat est celui du noyau, donc de
// l'hôte entier : un seul manque de mémoire alertait l'hôte et TOUS ses
// conteneurs. On lit alors le compteur du groupe (cgroup) du conteneur :
//   - cgroup v2 : /sys/fs/cgroup/memory.events, ligne « oom_kill » ; il
//     compte tout ce qui est dans le conteneur (sous-groupes compris), même
//     si c'est la limite posée par l'hôte qui a été atteinte ;
//   - cgroup v1 : /sys/fs/cgroup/memory/**/memory.oom_control, ligne
//     « oom_kill » (noyau 4.13 et suivants). Là, chaque groupe ne compte que
//     les siens : les groupes ne sont relus que si /proc/vmstat a bougé, et
//     leurs hausses sont ajoutées. Un groupe effacé par systemd entre-temps
//     n'est pas vu (limite de cgroup v1).
//
// Ni l'un ni l'autre : rien n'est envoyé (l'hôte, lui, voit l'événement).

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
)

// maxGroupesOOM : groupes cgroup v1 lus au plus.
const maxGroupesOOM = 2000

// CompteurOOM lit le nombre de processus tués faute de mémoire.
type CompteurOOM struct {
	vmstat    string
	evenement string // memory.events du conteneur ("" : pas dans un conteneur)
	racineV1  string
	tampon    []byte

	// cgroup v1 : dernier compteur du noyau, compteur de chaque groupe, et
	// total des hausses vues.
	globalVu uint64
	groupes  map[string]uint64
	total    uint64
	sansV1   bool // aucun groupe lisible à la dernière lecture
}

// NouveauCompteurOOM : proc et sys valent « /proc » et « /sys » ; conteneur :
// l'agent tourne dans un conteneur (Conteneur() != "").
func NouveauCompteurOOM(proc, sys string, conteneur bool) *CompteurOOM {
	c := &CompteurOOM{vmstat: filepath.Join(proc, "vmstat")}
	if conteneur {
		c.evenement = filepath.Join(sys, "fs", "cgroup", "memory.events")
		c.racineV1 = filepath.Join(sys, "fs", "cgroup", "memory")
	}
	return c
}

// Lire : compteur cumulé (faux : inconnu ici).
func (c *CompteurOOM) Lire() (uint64, bool) {
	if c.evenement == "" {
		return c.cle(c.vmstat)
	}
	if n, ok := c.cle(c.evenement); ok {
		return n, true
	}
	return c.lireV1()
}

// lireV1 : hausses des groupes du conteneur, depuis le démarrage de l'agent.
func (c *CompteurOOM) lireV1() (uint64, bool) {
	global, ok := c.cle(c.vmstat)
	if !ok {
		return 0, false
	}
	if (c.groupes != nil || c.sansV1) && global == c.globalVu {
		return c.total, !c.sansV1 // rien de nouveau dans le noyau : aucun groupe à relire
	}
	groupes := map[string]uint64{}
	_ = filepath.WalkDir(c.racineV1, func(chemin string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return nil // groupe effacé pendant la lecture
		}
		if len(groupes) >= maxGroupesOOM {
			return fs.SkipAll
		}
		if n, ok := c.cle(filepath.Join(chemin, "memory.oom_control")); ok {
			groupes[chemin] = n
		}
		return nil
	})
	c.globalVu, c.sansV1 = global, len(groupes) == 0
	if c.sansV1 {
		return 0, false // noyau sans ce compteur, ou cgroup non monté
	}
	if c.groupes != nil {
		for chemin, n := range groupes {
			// Groupe nouveau : il est parti de zéro depuis la dernière lecture.
			// Compteur plus petit qu'avant : groupe recréé, reparti de zéro.
			avant := c.groupes[chemin]
			if n < avant {
				avant = 0
			}
			c.total += n - avant
		}
	}
	c.groupes = groupes
	return c.total, true
}

// cle : valeur de la ligne « oom_kill N » d'un fichier. Tampon gardé d'une
// lecture à l'autre : la veille lit toutes les 2 s (relecture perf du 27/11).
func (c *CompteurOOM) cle(chemin string) (uint64, bool) {
	f, err := os.Open(chemin) // #nosec G304 -- chemins figés sous /proc et /sys, remplacés seulement dans les tests
	if err != nil {
		return 0, false
	}
	defer f.Close()
	if c.tampon == nil {
		c.tampon = make([]byte, 0, 16<<10)
	}
	b := c.tampon[:0]
	for len(b) < cap(b) {
		n, err := f.Read(b[len(b):cap(b)])
		b = b[:len(b)+n]
		if err != nil {
			break // io.EOF : fin du fichier
		}
	}
	// Jamais la première ligne, dans aucun des trois fichiers.
	const nom = "\noom_kill "
	i := bytes.Index(b, []byte(nom))
	if i < 0 {
		return 0, false
	}
	v := b[i+len(nom):]
	if j := bytes.IndexByte(v, '\n'); j >= 0 {
		v = v[:j]
	}
	return entier(bytes.TrimSpace(v))
}

// OrigineOOM : valeur de l'étiquette « origine » du compteur d'un conteneur.
// Une série à part : elle ne prend pas la suite du compteur de l'hôte envoyé
// par les agents d'avant (une baisse serait lue comme de nouveaux tués).
const OrigineOOM = "conteneur"
