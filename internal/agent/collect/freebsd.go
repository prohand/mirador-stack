// SPDX-License-Identifier: GPL-3.0-or-later

//go:build freebsd

package collect

// Collecteurs de l'agent FreeBSD (SPEC § 175). Lecture seule, par sysctl et
// getfsstat (pas de /proc) ; mêmes noms de métriques que sous Linux
// (node_*) pour que tableaux de bord et règles servent partout. Les calculs
// sont dans freebsd_commun.go (testés sous Linux).

import (
	"strconv"
	"unsafe"

	"golang.org/x/sys/unix"

	"mirador-stack/internal/agent/metrics"
)

// tailleLongC : taille d'un « long » C sur cette architecture.
const tailleLongC = int(unsafe.Sizeof(uintptr(0)))

// --- CPU, charge, heure de démarrage ------------------------------------------------

// CPUFreeBSD produit node_cpu_seconds_total{cpu,mode}, node_load1/5/15 et
// node_boot_time_seconds.
type CPUFreeBSD struct {
	noms []string
}

func NewCPUFreeBSD() *CPUFreeBSD  { return &CPUFreeBSD{} }
func (c *CPUFreeBSD) Nom() string { return "cpu" }
func (c *CPUFreeBSD) Lent() bool  { return false }

func (c *CPUFreeBSD) Collecter(b *metrics.Batch) error {
	brut, err := unix.SysctlRaw("kern.clockrate")
	if err != nil {
		return err
	}
	hz := float64(frequenceStat(brut))
	if hz == 0 {
		hz = 128 // valeur par défaut de stathz
	}
	if brut, err = unix.SysctlRaw("kern.cp_times"); err != nil {
		return err
	}
	for i, t := range tempsProcesseurs(brut, tailleLongC) {
		for len(c.noms) <= i {
			c.noms = append(c.noms, strconv.Itoa(len(c.noms)))
		}
		cpu := metrics.L("cpu", c.noms[i])
		for j, m := range modesCPUFreeBSD {
			b.Add("node_cpu_seconds_total", float64(t[j])/hz, cpu, metrics.L("mode", m))
		}
	}
	if brut, err := unix.SysctlRaw("vm.loadavg"); err == nil {
		if ch, ok := chargeMoyenne(brut, tailleLongC); ok {
			b.Add("node_load1", ch[0])
			b.Add("node_load5", ch[1])
			b.Add("node_load15", ch[2])
		}
	}
	if tv, err := unix.SysctlTimeval("kern.boottime"); err == nil {
		b.Add("node_boot_time_seconds", float64(tv.Sec))
	}
	return nil
}

// --- Mémoire et zones d'échange -------------------------------------------------------

// MemoireFreeBSD produit node_memory_MemTotal_bytes, MemFree_bytes,
// MemAvailable_bytes (pages libres + inactives + « laundry », reprises par
// le système au besoin) et SwapTotal_bytes / SwapFree_bytes.
type MemoireFreeBSD struct{}

func NewMemoireFreeBSD() *MemoireFreeBSD { return &MemoireFreeBSD{} }
func (m *MemoireFreeBSD) Nom() string    { return "memoire" }
func (m *MemoireFreeBSD) Lent() bool     { return false }
func pagesFreeBSD(nom string) uint64 {
	v, err := unix.SysctlUint32(nom)
	if err != nil {
		return 0
	}
	return uint64(v)
}

func (m *MemoireFreeBSD) Collecter(b *metrics.Batch) error {
	total, err := unix.SysctlUint64("hw.physmem")
	if err != nil {
		return err
	}
	page := pagesFreeBSD("vm.stats.vm.v_page_size")
	if page == 0 {
		page = 4096
	}
	libres := pagesFreeBSD("vm.stats.vm.v_free_count")
	reprenables := libres + pagesFreeBSD("vm.stats.vm.v_inactive_count") + pagesFreeBSD("vm.stats.vm.v_laundry_count")
	b.Add("node_memory_MemTotal_bytes", float64(total))
	b.Add("node_memory_MemFree_bytes", float64(libres*page))
	b.Add("node_memory_MemAvailable_bytes", float64(min(reprenables*page, total)))
	var blocs, utilises uint64
	for i := 0; i < 64; i++ {
		brut, err := unix.SysctlRaw("vm.swap_info", i)
		if err != nil {
			break // plus de zone d'échange
		}
		if nb, u, ok := echangeFreeBSD(brut); ok {
			blocs += nb
			utilises += u
		}
	}
	b.Add("node_memory_SwapTotal_bytes", float64(blocs*page))
	b.Add("node_memory_SwapFree_bytes", float64((blocs-utilises)*page))
	return nil
}

// --- Systèmes de fichiers ----------------------------------------------------------

// VolumesFreeBSD produit node_filesystem_{size,free,avail}_bytes,
// node_filesystem_files{,_free} et node_filesystem_readonly (étiquettes
// device, fstype, mountpoint).
//
// getfsstat ne donne que la LISTE des montages : avec MNT_NOWAIT (jamais
// d'attente sur un partage réseau injoignable), ses chiffres sont ceux du
// montage, que le noyau ne rafraîchit pas ensuite (« disque plein » ne
// sonnait pas, revue du 25/12). Chaque montage est donc lu par statfs, avec
// un délai, comme sous Linux.
type VolumesFreeBSD struct {
	montages, types *filtre
	tampon          []unix.Statfs_t
	lectures        lectureBornee[unix.Statfs_t]
}

func NewVolumesFreeBSD(exclMontages, exclTypes string, ignorer ...string) *VolumesFreeBSD {
	return &VolumesFreeBSD{montages: newFiltre(exclMontages, ignorer...), types: newFiltre(exclTypes)}
}
func (v *VolumesFreeBSD) Nom() string { return "systemes_fichiers" }
func (v *VolumesFreeBSD) Lent() bool  { return false }

func (v *VolumesFreeBSD) Collecter(b *metrics.Batch) error {
	n, err := unix.Getfsstat(nil, unix.MNT_NOWAIT)
	if err != nil {
		return err
	}
	n = min(n+4, 512) // marge : un montage peut arriver entre les deux appels
	if cap(v.tampon) < n {
		v.tampon = make([]unix.Statfs_t, n)
	}
	v.tampon = v.tampon[:n]
	if n, err = unix.Getfsstat(v.tampon, unix.MNT_NOWAIT); err != nil {
		return err
	}
	for i := range v.tampon[:n] {
		m := &v.tampon[i]
		fstype, montage := chaineC(m.Fstypename[:]), chaineC(m.Mntonname[:])
		if v.types.exclu(fstype) || v.montages.exclu(montage) {
			continue
		}
		delai := delaiLocal
		if m.Flags&unix.MNT_LOCAL == 0 {
			delai = delaiDistant
		}
		st, ok := v.lectures.lire(montage, delai, func() (st unix.Statfs_t, err error) {
			err = unix.Statfs(montage, &st)
			return st, err
		})
		if !ok || st.Blocks == 0 {
			continue // délai dépassé, dossier fermé à l'agent ou montage disparu
		}
		bs := float64(st.Bsize)
		etiq := []metrics.Label{metrics.L("device", chaineC(st.Mntfromname[:])), metrics.L("fstype", fstype), metrics.L("mountpoint", montage)}
		b.Add("node_filesystem_size_bytes", float64(st.Blocks)*bs, etiq...)
		b.Add("node_filesystem_free_bytes", float64(st.Bfree)*bs, etiq...)
		b.Add("node_filesystem_avail_bytes", float64(max(st.Bavail, 0))*bs, etiq...)
		b.Add("node_filesystem_files", float64(st.Files), etiq...)
		b.Add("node_filesystem_files_free", float64(max(st.Ffree, 0)), etiq...)
		b.Add("node_filesystem_readonly", bool01(st.Flags&unix.MNT_RDONLY != 0), etiq...)
	}
	return nil
}

// --- Réseau ----------------------------------------------------------------------

// ReseauFreeBSD produit node_network_* par interface (table ifmib du noyau).
type ReseauFreeBSD struct {
	filtre *filtre
}

func NewReseauFreeBSD(exclure string, ignorer ...string) *ReseauFreeBSD {
	return &ReseauFreeBSD{filtre: newFiltre(exclure, ignorer...)}
}
func (r *ReseauFreeBSD) Nom() string { return "reseau" }
func (r *ReseauFreeBSD) Lent() bool  { return false }

func (r *ReseauFreeBSD) Collecter(b *metrics.Batch) error {
	nb, err := unix.SysctlUint32("net.link.generic.system.ifcount")
	if err != nil {
		return err
	}
	for i := 1; i <= int(min(nb, 4096)); i++ {
		brut, err := unix.SysctlRaw("net.link.generic.ifdata", i, 1) // IFDATA_GENERAL
		if err != nil {
			continue // numéro libéré (interface retirée)
		}
		s, ok := statsIfmib(brut)
		if !ok || r.filtre.exclu(s.Nom) {
			continue
		}
		d := metrics.L("device", s.Nom)
		b.Add("node_network_receive_bytes_total", float64(s.OctetsRecus), d)
		b.Add("node_network_transmit_bytes_total", float64(s.OctetsEnvoyes), d)
		b.Add("node_network_receive_packets_total", float64(s.PaquetsRecus), d)
		b.Add("node_network_transmit_packets_total", float64(s.PaquetsEnvoyes), d)
		b.Add("node_network_receive_errs_total", float64(s.ErreursRecues), d)
		b.Add("node_network_transmit_errs_total", float64(s.ErreursEnvoi), d)
		b.Add("node_network_receive_drop_total", float64(s.PertesRecues), d)
		b.Add("node_network_transmit_drop_total", float64(s.PertesEnvoi), d)
		b.Add("node_network_up", bool01(s.Lien == lienActif), d)
		if s.Debit > 0 {
			b.Add("node_network_speed_bytes", float64(s.Debit/8), d)
		}
	}
	return nil
}

// --- Système -------------------------------------------------------------------

// lireUname : étiquettes de node_uname_info.
func lireUname() ([6]metrics.Label, error) {
	var ut unix.Utsname
	if err := unix.Uname(&ut); err != nil {
		return [6]metrics.Label{}, err
	}
	dom, _ := unix.Sysctl("kern.nisdomainname")
	return [6]metrics.Label{
		metrics.L("domainname", dom),
		metrics.L("machine", chaineC(ut.Machine[:])),
		metrics.L("nodename", chaineC(ut.Nodename[:])),
		metrics.L("release", chaineC(ut.Release[:])),
		metrics.L("sysname", chaineC(ut.Sysname[:])),
		metrics.L("version", chaineC(ut.Version[:])),
	}, nil
}
