// SPDX-License-Identifier: GPL-3.0-or-later

package direct

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/protocole"
)

// Conteneurs en direct (SPEC § 526) : processeur et mémoire de chaque
// conteneur en marche, seulement tant que la page Conteneurs est ouverte.
// Lus dans les compteurs du noyau (/sys/fs/cgroup), pas chez Docker : une
// question par conteneur et par seconde y coûterait bien plus cher.

// Conteneur : un conteneur en marche, vu au dernier relevé Docker.
type Conteneur struct {
	ID, Nom string
	PID     int
}

// Conteneurs lit les compteurs. Un seul appel à la fois.
type Conteneurs struct {
	// Liste : conteneurs en marche au dernier relevé Docker (une minute).
	Liste func() []Conteneur

	proc, cgroup string // tests ; vides : /proc et /sys/fs/cgroup
	suivis       map[string]*suiviConteneur
	tampon       []byte
}

type suiviConteneur struct {
	pid      int
	cpu, mem string // dossiers ; vides : introuvables
	v1       bool   // ancienne organisation des cgroups
	usage    uint64 // microsecondes de processeur
	le       time.Time
	vu       bool
}

// Relever : rien pour un conteneur au premier passage (il faut deux mesures).
func (c *Conteneurs) Relever(maintenant time.Time) []protocole.ConteneurDirect {
	if c == nil || c.Liste == nil {
		return nil
	}
	if c.suivis == nil {
		c.suivis = map[string]*suiviConteneur{}
	}
	for _, s := range c.suivis {
		s.vu = false
	}
	var out []protocole.ConteneurDirect
	for _, x := range c.Liste() {
		if len(out) >= protocole.DirectMaxConteneurs {
			break
		}
		s := c.suivis[x.ID]
		if s == nil || s.pid != x.PID { // nouveau, ou redémarré
			s = &suiviConteneur{pid: x.PID}
			s.cpu, s.mem, s.v1 = c.dossiers(x)
			c.suivis[x.ID] = s
		}
		s.vu = true
		if s.cpu == "" {
			continue
		}
		usage, ok := c.processeur(s)
		if !ok { // arrêté depuis le relevé Docker
			s.le = time.Time{}
			continue
		}
		mem, ok := c.memoire(s)
		ecart := maintenant.Sub(s.le)
		if ok && !s.le.IsZero() && usage >= s.usage && ecart > 100*time.Millisecond && ecart < 5*time.Second {
			out = append(out, protocole.ConteneurDirect{Nom: x.Nom, Memoire: float64(mem),
				CPU: arrondi(float64(usage-s.usage) / float64(ecart.Microseconds()) * 100)})
		}
		s.usage, s.le = usage, maintenant
	}
	for id, s := range c.suivis {
		if !s.vu {
			delete(c.suivis, id)
		}
	}
	return out
}

// Oublier : plus de page ouverte.
func (c *Conteneurs) Oublier() {
	if c != nil {
		c.suivis, c.tampon = nil, nil
	}
}

// dossiers : où sont les compteurs, d'après /proc/<pid>/cgroup. Marche quel
// que soit le rangement (systemd, cgroupfs, Podman). Le chemin doit porter
// l'identifiant du conteneur : le numéro de processus a pu resservir.
func (c *Conteneurs) dossiers(x Conteneur) (cpu, mem string, v1 bool) {
	racineProc, racine := c.proc, c.cgroup
	if racineProc == "" {
		racineProc = "/proc"
	}
	if racine == "" {
		racine = "/sys/fs/cgroup"
	}
	if x.PID <= 0 || len(x.ID) < 12 {
		return "", "", false
	}
	b, err := os.ReadFile(filepath.Join(racineProc, strconv.Itoa(x.PID), "cgroup")) // #nosec G304 -- /proc, numéro donné par Docker
	if err != nil {
		return "", "", false
	}
	unifie := ""
	for l := range strings.Lines(string(b)) {
		p := strings.SplitN(strings.TrimSpace(l), ":", 3)
		if len(p) != 3 {
			continue
		}
		chemin := jusquA(p[2], x.ID)
		if chemin == "" {
			continue
		}
		if p[1] == "" {
			unifie = filepath.Join(racine, chemin)
			continue
		}
		for _, n := range strings.Split(p[1], ",") {
			switch n {
			case "cpuacct":
				cpu = filepath.Join(racine, "cpuacct", chemin)
			case "memory":
				mem = filepath.Join(racine, "memory", chemin)
			}
		}
	}
	if cpu != "" && mem != "" {
		return cpu, mem, true
	}
	return unifie, unifie, false
}

// jusquA : le chemin jusqu'au dossier du conteneur (un conteneur peut ranger
// ses propres processus plus bas). "" : pas ce conteneur, ou hors de vue.
func jusquA(chemin, id string) string {
	parts := strings.Split(strings.TrimPrefix(chemin, "/"), "/")
	i := slices.IndexFunc(parts, func(p string) bool { return strings.Contains(p, id[:12]) })
	if i < 0 || slices.Contains(parts, "..") {
		return ""
	}
	return strings.Join(parts[:i+1], "/")
}

func (c *Conteneurs) processeur(s *suiviConteneur) (us uint64, ok bool) {
	if s.v1 {
		ns, ok := c.nombre(filepath.Join(s.cpu, "cpuacct.usage"))
		return ns / 1000, ok
	}
	return c.champ(filepath.Join(s.cpu, "cpu.stat"), "usage_usec")
}

// memoire : comme « docker stats », le cache qui peut être rendu en moins.
func (c *Conteneurs) memoire(s *suiviConteneur) (uint64, bool) {
	total, cle := "memory.current", "inactive_file"
	if s.v1 {
		total, cle = "memory.usage_in_bytes", "total_inactive_file"
	}
	n, ok := c.nombre(filepath.Join(s.mem, total))
	if !ok {
		return 0, false
	}
	cache, _ := c.champ(filepath.Join(s.mem, "memory.stat"), cle)
	if cache > n {
		return 0, true
	}
	return n - cache, true
}

func (c *Conteneurs) nombre(f string) (uint64, bool) {
	b, err := lireDans(f, &c.tampon)
	if err != nil {
		return 0, false
	}
	n, err := strconv.ParseUint(string(bytes.TrimSpace(b)), 10, 64)
	return n, err == nil
}

// champ : valeur de « nom valeur », un par ligne.
func (c *Conteneurs) champ(f, nom string) (uint64, bool) {
	b, err := lireDans(f, &c.tampon)
	if err != nil {
		return 0, false
	}
	for l := range bytes.Lines(b) {
		if v, ok := bytes.CutPrefix(l, []byte(nom+" ")); ok {
			n, err := strconv.ParseUint(string(bytes.TrimSpace(v)), 10, 64)
			return n, err == nil
		}
	}
	return 0, false
}
