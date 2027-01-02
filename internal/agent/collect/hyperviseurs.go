// SPDX-License-Identifier: GPL-3.0-or-later

package collect

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/agent/metrics"
	"mirador-stack/internal/agent/racine"
)

// Hyperviseurs : invités de libvirt/KVM, Incus/LXD (et LXC seul) et
// systemd-nspawn, au format commun mirador_invite_* (SPEC § 214.10), comme
// ESXi et Hyper-V : le serveur les dessine sans code de plus.
//
// Deux sources, sans aucun droit pour l'agent :
//   - les cgroups du noyau, lisibles par tous, chaque minute : invités EN
//     MARCHE, processeur et mémoire utilisés ;
//   - la liste de l'assistant root (toutes les 15 min) : invités arrêtés,
//     vCPU, mémoire prévue, système, instantanés.
//
// Sans assistant (ou trop vieux), seuls les invités en marche sont envoyés,
// avec le nom lu dans le cgroup.
//
// Séries (instance = l'hôte) :
//
//	mirador_invite_info{plateforme,id,type,nom,systeme,outils}
//	mirador_invite_en_marche, mirador_invite_coeurs,
//	mirador_invite_memoire_max_octets, mirador_invite_memoire_octets,
//	mirador_invite_cpu_ratio, mirador_invite_instantanes,
//	mirador_invite_instantane_plus_ancien_horodatage
//
// Chemins (cgroups v2) :
//
//	libvirt : machine.slice/machine-qemu\x2d<n>\x2d<nom>.scope/
//	          (ou machine/qemu-<n>-<nom>.libvirt-qemu/ sans systemd)
//	nspawn  : machine.slice/systemd-nspawn@<nom>.service/
//	          (ou machine.slice/machine-<nom>.scope/, lancé à la main)
//	Incus, LXD, LXC : lxc.payload.<nom>/ (projet : lxc.payload.<projet>_<nom>/)
type Hyperviseurs struct {
	cgroup string
	lect   lecteur
	// Racine : liste de l'assistant root (nil : pas d'assistant, ou mesure
	// trop vieille).
	Racine     func() []racine.InviteHV
	maintenant func() time.Time
	ncpu       float64
	// Échantillon précédent du processeur, par cgroup (ratio = écart / durée).
	prec map[string]echantillonCPU
	vu   bool // au moins un invité vu
	// Entrées des cgroups déjà classées, et invités du passage.
	connus map[cleCgroup]*enCgroup
	liste  []enCgroup
	// partages : nom porté par des invités de deux plateformes → celle qui
	// garde le nom seul comme identifiant. Gardé jusqu'à l'arrêt de l'agent :
	// l'identifiant ne change pas quand l'un des deux s'arrête.
	partages map[string]string
}

// inviteVu : un invité du passage, avant l'envoi.
type inviteVu struct {
	id       string
	inv      *racine.InviteHV
	x        *enCgroup // nil : arrêté
	deRacine bool
}

// rangPlateforme : qui garde le nom seul quand deux invités le portent.
var rangPlateforme = map[string]int{"libvirt": 1, "lxd": 2, "incus": 3, "lxc": 4, "nspawn": 5}

// separerNoms : une VM libvirt et un conteneur peuvent porter le même nom sur
// un même hôte. Leurs séries n'ont que « id » pour les distinguer : le second
// devient « lxc:web ». Sans doublon, rien ne change (« web »).
func (h *Hyperviseurs) separerNoms(l []inviteVu) {
	vues := make(map[string]string, len(l)) // nom → plateforme qui le garde
	for _, v := range l {
		p, q := v.inv.Plateforme, vues[v.id]
		if q == p {
			continue
		}
		if q != "" {
			if len(h.partages) >= maxCache {
				clear(h.partages)
			}
			if rangPlateforme[q] < rangPlateforme[p] {
				p = q
			}
			if _, connu := h.partages[v.id]; !connu {
				h.partages[v.id] = p
			}
		}
		vues[v.id] = p
	}
	for i := range l {
		if garde, ok := h.partages[l[i].id]; ok && l[i].inv.Plateforme != garde {
			l[i].id = l[i].inv.Plateforme + ":" + l[i].id
		}
	}
}

type echantillonCPU struct {
	usec uint64
	t    time.Time
}

// NewHyperviseurs crée le collecteur (sys : racine de /sys, remplacée dans les tests).
func NewHyperviseurs(sys string) *Hyperviseurs {
	return &Hyperviseurs{cgroup: filepath.Join(sys, "fs", "cgroup"), maintenant: time.Now,
		ncpu: float64(runtime.NumCPU()), prec: map[string]echantillonCPU{}, connus: map[cleCgroup]*enCgroup{}, partages: map[string]string{}}
}

// HyperviseursPresents : libvirt, Incus, LXD ou nspawn installé, ou un
// invité déjà en marche dans les cgroups. Vérifié au démarrage de l'agent
// (racine : « / », remplacée dans les tests).
func HyperviseursPresents(racineFS, sys string) bool {
	for _, c := range []string{"etc/libvirt/qemu", "var/lib/incus/unix.socket", "var/snap/lxd/common/lxd/unix.socket",
		"var/lib/lxd/unix.socket"} {
		if _, err := os.Stat(filepath.Join(racineFS, c)); err == nil {
			return true
		}
	}
	cg := filepath.Join(sys, "fs", "cgroup")
	if _, err := os.Stat(filepath.Join(cg, "machine.slice")); err == nil {
		return true
	}
	if l, _ := filepath.Glob(filepath.Join(cg, "lxc.payload.*")); len(l) > 0 {
		return true
	}
	// nspawn : une machine au moins dans /var/lib/machines (souvent créé
	// vide par systemd-container : vide, rien à faire).
	if e, err := os.ReadDir(filepath.Join(racineFS, "var/lib/machines")); err == nil && len(e) > 0 {
		return true
	}
	return false
}

func (h *Hyperviseurs) Nom() string { return "hyperviseurs" }
func (h *Hyperviseurs) Lent() bool  { return true }

// VuInvites : au moins un invité vu au dernier passage (l'assistant root
// doit alors savoir les lister : FormatRequis).
func (h *Hyperviseurs) VuInvites() bool { return h.vu }

// enCgroup : un invité trouvé dans les cgroups (chemins calculés une fois).
type enCgroup struct {
	plateforme, nom, typ string
	machine              string // libvirt : nom de machine « qemu-<n>-<nom> »
	dossier              string
	cpu, cpuMax          string // cpu.stat, cpu.max
	mem, memStat, memMax string // memory.current, memory.stat, memory.max
	pris                 bool   // rapproché d'un invité de l'assistant
}

// maxInvitesCgroup : au-delà, le reste est ignoré (protection mémoire).
const maxInvitesCgroup = 2000

// Dossiers parents lus dans les cgroups.
const (
	parentMachineSlice = iota // machine.slice (systemd : libvirt, nspawn)
	parentMachine             // machine (libvirt sans systemd)
	parentRacine              // racine des cgroups (lxc.payload.*)
)

type cleCgroup struct {
	parent int
	nom    string
}

// classer : invité d'une entrée de cgroup (nil : pas un invité).
func classer(parent int, n string) *enCgroup {
	switch parent {
	case parentMachineSlice:
		if m, ok := strings.CutSuffix(n, ".scope"); ok && strings.HasPrefix(m, "machine-") {
			m = desechapperSystemd(strings.TrimPrefix(m, "machine-"))
			if nom, ok := nomQemu(m); ok {
				return &enCgroup{plateforme: "libvirt", nom: nom, typ: "vm", machine: m}
			}
			if !strings.HasPrefix(m, "lxc-") { // LXC de libvirt : ignoré
				return &enCgroup{plateforme: "nspawn", nom: m, typ: "ct"}
			}
		} else if m, ok := strings.CutPrefix(n, "systemd-nspawn@"); ok && strings.HasSuffix(m, ".service") {
			return &enCgroup{plateforme: "nspawn", nom: desechapperSystemd(strings.TrimSuffix(m, ".service")), typ: "ct"}
		}
	case parentMachine:
		if m, ok := strings.CutSuffix(n, ".libvirt-qemu"); ok {
			if nom, ok := nomQemu(m); ok {
				return &enCgroup{plateforme: "libvirt", nom: nom, typ: "vm", machine: m}
			}
		}
	case parentRacine:
		if nom, ok := strings.CutPrefix(n, "lxc.payload."); ok {
			return &enCgroup{plateforme: "lxc", nom: nom, typ: "ct"}
		}
	}
	return nil
}

// listerCgroups : invités en marche. Le résultat n'est valable que
// jusqu'au passage suivant (tableau réutilisé).
func (h *Hyperviseurs) listerCgroups() []*enCgroup {
	h.liste = h.liste[:0]
	for parent, dossier := range [...]string{parentMachineSlice: "machine.slice", parentMachine: "machine", parentRacine: ""} {
		d := filepath.Join(h.cgroup, dossier)
		entrees, err := os.ReadDir(d)
		if err != nil {
			continue
		}
		for _, e := range entrees {
			if !e.IsDir() || len(h.liste) >= maxInvitesCgroup {
				continue
			}
			k := cleCgroup{parent, e.Name()}
			x, connu := h.connus[k]
			if !connu {
				if x = classer(parent, e.Name()); x != nil && x.nom != "" {
					x.dossier = filepath.Join(d, e.Name())
					x.cpu, x.cpuMax = filepath.Join(x.dossier, "cpu.stat"), filepath.Join(x.dossier, "cpu.max")
					x.mem, x.memStat = filepath.Join(x.dossier, "memory.current"), filepath.Join(x.dossier, "memory.stat")
					x.memMax = filepath.Join(x.dossier, "memory.max")
				} else {
					x = nil
				}
				if len(h.connus) >= maxCache {
					clear(h.connus)
				}
				h.connus[k] = x // nil gardé aussi : une entrée n'est classée qu'une fois
			}
			if x != nil {
				h.liste = append(h.liste, *x)
			}
		}
	}
	out := make([]*enCgroup, len(h.liste))
	for i := range h.liste {
		out[i] = &h.liste[i]
	}
	return out
}

// nomQemu : « qemu-3-web » → « web ».
func nomQemu(m string) (string, bool) {
	reste, ok := strings.CutPrefix(m, "qemu-")
	if !ok {
		return "", false
	}
	id, nom, ok := strings.Cut(reste, "-")
	if !ok || !chiffres(id) || nom == "" {
		return "", false
	}
	return nom, true
}

// desechapperSystemd : « web\x2d01 » → « web-01 » (échappement des noms
// d'unités systemd).
func desechapperSystemd(s string) string {
	if !strings.Contains(s, `\x`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) && s[i+1] == 'x' {
			if v, err := strconv.ParseUint(s[i+2:i+4], 16, 8); err == nil {
				b.WriteByte(byte(v))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// machineLibvirt : nom de machine que libvirt donne à systemd pour la VM
// « nom » de numéro id (règle de libvirt, virDomainDriverGenerateMachineName :
// lettres, chiffres, tirets et points seulement, suites de « - » ou « . »
// réduites, pas au début ni à la fin, 64 caractères au plus).
func machineLibvirt(id, nom string) string {
	b := []byte("qemu-" + id + "-")
	saut := true
	for i := 0; i < len(nom); i++ {
		if len(b) >= 64 {
			break
		}
		c := nom[i]
		if c == '.' || c == '-' {
			if !saut {
				b = append(b, c)
			}
			saut = true
			continue
		}
		saut = false
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') {
			b = append(b, c)
		}
	}
	return strings.TrimRight(string(b), "-.")
}

// rapprocher : le cgroup d'un invité de l'assistant (nil s'il est arrêté).
func rapprocher(inv *racine.InviteHV, cg []*enCgroup) *enCgroup {
	for _, x := range cg {
		if x.pris {
			continue
		}
		ok := false
		switch inv.Plateforme {
		case "libvirt":
			if x.plateforme == "libvirt" {
				id, _, _ := strings.Cut(strings.TrimPrefix(x.machine, "qemu-"), "-")
				ok = x.machine == machineLibvirt(id, inv.Nom)
			}
		case "incus", "lxd":
			nom := inv.Nom
			if inv.Projet != "" {
				nom = inv.Projet + "_" + inv.Nom
			}
			ok = x.plateforme == "lxc" && x.nom == nom
		case "nspawn":
			ok = x.plateforme == "nspawn" && x.nom == inv.Nom
		}
		if ok {
			x.pris = true
			return x
		}
	}
	return nil
}

func (h *Hyperviseurs) Collecter(b *metrics.Batch) error {
	cg := h.listerCgroups()
	var liste []racine.InviteHV
	if h.Racine != nil {
		liste = h.Racine()
	}
	maintenant := h.maintenant()
	vus := make(map[string]bool, len(cg))
	h.vu = len(cg) > 0 || len(liste) > 0
	invites := make([]inviteVu, 0, len(liste)+len(cg))
	for i := range liste {
		inv := &liste[i]
		x := rapprocher(inv, cg)
		id := inv.Nom
		if inv.Projet != "" {
			id = inv.Projet + "/" + inv.Nom
		}
		invites = append(invites, inviteVu{id, inv, x, true})
	}
	// Invités en marche que l'assistant ne connaît pas (pas d'assistant,
	// VM créée depuis son dernier passage, LXC seul).
	for _, x := range cg {
		if !x.pris {
			invites = append(invites, inviteVu{x.nom, &racine.InviteHV{Plateforme: x.plateforme, Nom: x.nom, Type: x.typ}, x, false})
		}
	}
	h.separerNoms(invites)
	for _, v := range invites {
		h.envoyer(b, maintenant, v.inv.Plateforme, v.id, v.inv, v.x, v.deRacine, vus)
	}
	// Échantillons des invités disparus : oubliés.
	for k := range h.prec {
		if !vus[k] {
			delete(h.prec, k)
		}
	}
	return nil
}

// envoyer : séries d'un invité (x : son cgroup, nil s'il est arrêté ;
// deRacine : invité de la liste de l'assistant root).
func (h *Hyperviseurs) envoyer(b *metrics.Batch, maintenant time.Time, plateforme, id string, inv *racine.InviteHV, x *enCgroup,
	deRacine bool, vus map[string]bool) {
	l := metrics.L("id", id)
	b.Add("mirador_invite_info", 1, metrics.L("plateforme", plateforme), l, metrics.L("type", inv.Type),
		metrics.L("nom", inv.Nom), metrics.L("systeme", inv.Systeme), metrics.L("outils", ""))
	enMarche := x != nil || inv.EnMarche
	b.Add("mirador_invite_en_marche", bool01(enMarche), l)
	coeurs, memMax := inv.Coeurs, float64(inv.MemoireMax)
	if x != nil {
		// Limites du cgroup, si l'assistant n'a rien dit (nspawn, LXC).
		if coeurs <= 0 {
			coeurs = h.limiteCPU(x.cpuMax)
		}
		if memMax <= 0 {
			if v, ok := h.nombre(x.memMax); ok && v < 1<<62 {
				memMax = float64(v)
			}
		}
	}
	if coeurs > 0 {
		b.Add("mirador_invite_coeurs", coeurs, l)
	}
	if memMax > 0 {
		b.Add("mirador_invite_memoire_max_octets", memMax, l)
	}
	if x != nil {
		if cur, ok := h.nombre(x.mem); ok {
			// Comme `docker stats` : le cache de fichiers inactif ne compte pas.
			if inactif, ok := h.valeur(x.memStat, "inactive_file "); ok && inactif < cur {
				cur -= inactif
			}
			b.Add("mirador_invite_memoire_octets", float64(cur), l)
		}
		vus[x.dossier] = true
		if usec, ok := h.valeur(x.cpu, "usage_usec "); ok {
			// Ratio : temps processeur pris / temps écoulé / cœurs de l'invité
			// (ceux de l'hôte s'il n'a pas de limite). Rien au premier passage.
			if p, ok := h.prec[x.dossier]; ok && usec >= p.usec {
				if dt := maintenant.Sub(p.t).Seconds(); dt >= 1 {
					n := coeurs
					if n <= 0 {
						n = h.ncpu
					}
					b.Add("mirador_invite_cpu_ratio", min(float64(usec-p.usec)/1e6/dt/n, 1), l)
				}
			}
			h.prec[x.dossier] = echantillonCPU{usec: usec, t: maintenant}
		}
	} else if enMarche && inv.Memoire > 0 {
		b.Add("mirador_invite_memoire_octets", float64(inv.Memoire), l) // VM Incus : mesure de l'API
	}
	// Instantanés : seulement ceux que l'assistant a comptés (libvirt,
	// Incus, LXD ; nspawn n'en a pas).
	if deRacine && inv.Plateforme != "nspawn" {
		b.Add("mirador_invite_instantanes", float64(inv.Instantanes), l)
		if !inv.PlusAncien.IsZero() {
			b.Add("mirador_invite_instantane_plus_ancien_horodatage", float64(inv.PlusAncien.Unix()), l)
		}
	}
}

// limiteCPU : cpu.max « 200000 100000 » → 2 cœurs ; « max … » : 0.
func (h *Hyperviseurs) limiteCPU(chemin string) float64 {
	data, err := h.lect.lire(chemin)
	if err != nil {
		return 0
	}
	quota, reste := champSuivant(bytes.TrimSpace(data))
	periode, _ := champSuivant(reste)
	q, ok1 := entier(quota)
	p, ok2 := entier(bytes.TrimSpace(periode))
	if !ok1 || !ok2 || p == 0 {
		return 0
	}
	return float64(q) / float64(p)
}

func (h *Hyperviseurs) nombre(chemin string) (uint64, bool) {
	data, err := h.lect.lire(chemin)
	if err != nil {
		return 0, false
	}
	return entier(bytes.TrimSpace(data))
}

func (h *Hyperviseurs) valeur(chemin, cle string) (uint64, bool) {
	data, err := h.lect.lire(chemin)
	if err != nil {
		return 0, false
	}
	for len(data) > 0 {
		var ligne []byte
		ligne, data = ligneSuivante(data)
		if reste := apresPrefixe(ligne, cle); reste != nil {
			return entier(bytes.TrimSpace(reste))
		}
	}
	return 0, false
}
