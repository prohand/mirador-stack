// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package collect

// Collecteurs de l'agent Windows (SPEC § 168). Uniquement des API en
// lecture, accessibles au compte de service sans droits d'administrateur
// (compte virtuel « NT SERVICE\mirador-agent ») : aucune ne modifie la
// machine. Les calculs sont dans windows_commun.go (testés sous Linux).

import (
	"os"
	"runtime"
	"strconv"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"mirador-stack/internal/agent/metrics"
)

var (
	kernel32                 = windows.NewLazySystemDLL("kernel32.dll")
	procGlobalMemoryStatusEx = kernel32.NewProc("GlobalMemoryStatusEx")
	procGetTickCount64       = kernel32.NewProc("GetTickCount64")
)

// --- CPU et heure de démarrage --------------------------------------------------

// infoProcesseur : SYSTEM_PROCESSOR_PERFORMANCE_INFORMATION (48 octets).
type infoProcesseur struct {
	Repos, Noyau, Utilisateur int64
	DPC, Interruption         int64
	NbInterruptions           uint32
	_                         uint32
}

// CPUWindows produit node_cpu_seconds_total{cpu,mode} et node_boot_time_seconds.
// Limite : un seul groupe de processeurs (64 processeurs au plus).
type CPUWindows struct {
	tampon []infoProcesseur
	noms   []string
}

func NewCPUWindows() *CPUWindows  { return &CPUWindows{tampon: make([]infoProcesseur, 64)} }
func (c *CPUWindows) Nom() string { return "cpu" }
func (c *CPUWindows) Lent() bool  { return false }

func (c *CPUWindows) Collecter(b *metrics.Batch) error {
	var lu uint32
	taille := uint32(len(c.tampon)) * uint32(unsafe.Sizeof(infoProcesseur{}))
	if err := windows.NtQuerySystemInformation(windows.SystemProcessorPerformanceInformation,
		unsafe.Pointer(&c.tampon[0]), taille, &lu); err != nil {
		return err
	}
	n := int(lu / uint32(unsafe.Sizeof(infoProcesseur{})))
	for len(c.noms) < n {
		c.noms = append(c.noms, strconv.Itoa(len(c.noms)))
	}
	for i := 0; i < n; i++ {
		p := c.tampon[i]
		modes, dpc := secondesModes(tempsCPU{Repos: p.Repos, Noyau: p.Noyau, Utilisateur: p.Utilisateur, DPC: p.DPC, Interruption: p.Interruption})
		cpu := metrics.L("cpu", c.noms[i])
		for j, m := range modesCPUWindows {
			b.Add("node_cpu_seconds_total", modes[j], cpu, metrics.L("mode", m))
		}
		b.Add("node_cpu_seconds_total", dpc, cpu, metrics.L("mode", "softirq"))
	}
	ms, _, _ := procGetTickCount64.Call()
	maintenant := time.Now()
	b.Add("node_boot_time_seconds", float64(maintenant.Add(-time.Duration(ms)*time.Millisecond).Unix()))
	return nil
}

// --- Mémoire -----------------------------------------------------------------------

// etatMemoire : MEMORYSTATUSEX.
type etatMemoire struct {
	Longueur, Charge                   uint32
	TotalPhys, DispoPhys               uint64
	TotalFichierPage, DispoFichierPage uint64
	TotalVirtuel, DispoVirtuel         uint64
	DispoVirtuelEtendu                 uint64
}

// MemoireWindows produit node_memory_MemTotal_bytes et MemAvailable_bytes
// (mémoire « disponible » de Windows : libre + en attente), et la charge
// d'engagement (windows_memory_commit_*), l'équivalent le plus proche du
// manque de mémoire virtuelle.
type MemoireWindows struct{}

func NewMemoireWindows() *MemoireWindows { return &MemoireWindows{} }
func (m *MemoireWindows) Nom() string    { return "memoire" }
func (m *MemoireWindows) Lent() bool     { return false }

func (m *MemoireWindows) Collecter(b *metrics.Batch) error {
	e := etatMemoire{Longueur: uint32(unsafe.Sizeof(etatMemoire{}))}
	if r, _, err := procGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&e))); r == 0 {
		return err
	}
	b.Add("node_memory_MemTotal_bytes", float64(e.TotalPhys))
	b.Add("node_memory_MemAvailable_bytes", float64(e.DispoPhys))
	b.Add("windows_memory_commit_limit_bytes", float64(e.TotalFichierPage))
	b.Add("windows_memory_commit_bytes", float64(e.TotalFichierPage-min(e.DispoFichierPage, e.TotalFichierPage)))
	return nil
}

// --- Volumes (systèmes de fichiers et activité disque) ---------------------------

// performanceDisque : DISK_PERFORMANCE (IOCTL_DISK_PERFORMANCE).
type performanceDisque struct {
	OctetsLus, OctetsEcrits int64
	TempsLecture            int64
	TempsEcriture           int64
	TempsRepos              int64
	Lectures, Ecritures     uint32
	File, Decoupes          uint32
	Heure                   int64
	NumeroPeripherique      uint32
	Gestionnaire            [8]uint16
}

const ioctlPerformanceDisque = 0x70020 // IOCTL_DISK_PERFORMANCE (aucun droit requis)

// VolumesWindows produit, pour chaque lecteur local (C:, D:…) :
// node_filesystem_size_bytes, free_bytes, avail_bytes, readonly, et
// node_disk_* (octets, opérations, temps) quand Windows les donne.
type VolumesWindows struct{}

func NewVolumesWindows() *VolumesWindows { return &VolumesWindows{} }
func (v *VolumesWindows) Nom() string    { return "volumes" }
func (v *VolumesWindows) Lent() bool     { return false }

func (v *VolumesWindows) Collecter(b *metrics.Batch) error {
	var tampon [256]uint16
	n, err := windows.GetLogicalDriveStrings(uint32(len(tampon)), &tampon[0])
	if err != nil {
		return err
	}
	if int(n) > len(tampon) {
		n = uint32(len(tampon))
	}
	for debut := 0; debut < int(n); {
		fin := debut
		for fin < int(n) && tampon[fin] != 0 {
			fin++
		}
		racine := tampon[debut : fin+1] // « C:\ » terminé par 0
		debut = fin + 1
		if len(racine) < 3 || windows.GetDriveType(&racine[0]) != windows.DRIVE_FIXED {
			continue
		}
		lettre := chaineUTF16(racine[:2]) // « C: »
		var dispo, total, libre uint64
		if err := windows.GetDiskFreeSpaceEx(&racine[0], &dispo, &total, &libre); err != nil {
			continue // volume verrouillé (BitLocker), en cours de montage…
		}
		var nomFS [32]uint16
		var drapeaux uint32
		fstype := "inconnu"
		if windows.GetVolumeInformation(&racine[0], nil, 0, nil, nil, &drapeaux, &nomFS[0], uint32(len(nomFS))) == nil {
			if f := nettoyerTexte(chaineUTF16(nomFS[:]), 16); f != "" {
				fstype = f
			}
		}
		etiq := []metrics.Label{metrics.L("device", lettre), metrics.L("fstype", fstype), metrics.L("mountpoint", lettre)}
		b.Add("node_filesystem_size_bytes", float64(total), etiq...)
		b.Add("node_filesystem_free_bytes", float64(libre), etiq...)
		b.Add("node_filesystem_avail_bytes", float64(dispo), etiq...)
		b.Add("node_filesystem_readonly", bool01(drapeaux&windows.FILE_READ_ONLY_VOLUME != 0), etiq...)
		activiteDisque(b, lettre)
	}
	return nil
}

// activiteDisque : compteurs du volume (même nom que l'étiquette device).
func activiteDisque(b *metrics.Batch, lettre string) {
	chemin, err := windows.UTF16PtrFromString(`\\.\` + lettre)
	if err != nil {
		return
	}
	// Accès 0 : ouverture sans droit de lecture ni d'écriture sur le volume.
	h, err := windows.CreateFile(chemin, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return
	}
	defer windows.CloseHandle(h)
	var p performanceDisque
	var lu uint32
	if windows.DeviceIoControl(h, ioctlPerformanceDisque, nil, 0, (*byte)(unsafe.Pointer(&p)), uint32(unsafe.Sizeof(p)), &lu, nil) != nil {
		return // compteurs désactivés (diskperf -n)
	}
	d := metrics.L("device", lettre)
	b.Add("node_disk_read_bytes_total", float64(p.OctetsLus), d)
	b.Add("node_disk_written_bytes_total", float64(p.OctetsEcrits), d)
	b.Add("node_disk_reads_completed_total", float64(p.Lectures), d)
	b.Add("node_disk_writes_completed_total", float64(p.Ecritures), d)
	b.Add("node_disk_read_time_seconds_total", float64(p.TempsLecture)*unite100ns, d)
	b.Add("node_disk_write_time_seconds_total", float64(p.TempsEcriture)*unite100ns, d)
}

// --- Réseau -----------------------------------------------------------------------

// ReseauWindows produit node_network_* par interface (nom affiché :
// « Ethernet », « Wi-Fi »…).
type ReseauWindows struct{}

func NewReseauWindows() *ReseauWindows { return &ReseauWindows{} }
func (r *ReseauWindows) Nom() string   { return "reseau" }
func (r *ReseauWindows) Lent() bool    { return false }

func (r *ReseauWindows) Collecter(b *metrics.Batch) error {
	var table *windows.MibIfTable2
	if err := windows.GetIfTable2Ex(windows.MibIfTableNormal, &table); err != nil {
		return err
	}
	defer windows.FreeMibTable(unsafe.Pointer(table))
	lignes := unsafe.Slice(&table.Table[0], table.NumEntries)
	vus := make(map[string]bool, len(lignes))
	for i := range lignes {
		l := &lignes[i]
		materielle := l.InterfaceAndOperStatusFlags&1 != 0
		filtre := l.InterfaceAndOperStatusFlags&2 != 0
		if !interfaceGardee(l.Type, l.OperStatus, materielle, filtre) {
			continue
		}
		nom := nettoyerTexte(chaineUTF16(l.Alias[:]), 64)
		if nom == "" || vus[nom] {
			continue
		}
		vus[nom] = true
		d := metrics.L("device", nom)
		b.Add("node_network_receive_bytes_total", float64(l.InOctets), d)
		b.Add("node_network_transmit_bytes_total", float64(l.OutOctets), d)
		b.Add("node_network_receive_packets_total", float64(l.InUcastPkts+l.InNUcastPkts), d)
		b.Add("node_network_transmit_packets_total", float64(l.OutUcastPkts+l.OutNUcastPkts), d)
		b.Add("node_network_receive_errs_total", float64(l.InErrors), d)
		b.Add("node_network_transmit_errs_total", float64(l.OutErrors), d)
		b.Add("node_network_receive_drop_total", float64(l.InDiscards), d)
		b.Add("node_network_transmit_drop_total", float64(l.OutDiscards), d)
		b.Add("node_network_up", bool01(l.OperStatus == windows.IfOperStatusUp), d)
		if v := l.ReceiveLinkSpeed; v > 0 && v < 1<<50 {
			b.Add("node_network_speed_bytes", float64(v/8), d)
		}
	}
	return nil
}

// --- uname ------------------------------------------------------------------------

// lireUname : étiquettes de node_uname_info pour Windows (sysname
// « Windows », release « 10.0.<build> », version lisible tirée du registre).
func lireUname() ([6]metrics.Label, error) {
	v := windows.RtlGetVersion()
	var produit, affichee string
	var revision uint64
	if k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows NT\CurrentVersion`, registry.QUERY_VALUE); err == nil {
		produit, _, _ = k.GetStringValue("ProductName")
		if affichee, _, _ = k.GetStringValue("DisplayVersion"); affichee == "" {
			affichee, _, _ = k.GetStringValue("ReleaseId")
		}
		revision, _, _ = k.GetIntegerValue("UBR")
		k.Close()
	}
	release, texte := versionWindows(v.MajorVersion, v.MinorVersion, v.BuildNumber, produit, affichee, uint32(min(revision, 1<<31)))
	hote, err := os.Hostname()
	if err != nil {
		return [6]metrics.Label{}, err
	}
	domaine := "(none)"
	var tampon [256]uint16
	n := uint32(len(tampon))
	if windows.GetComputerNameEx(windows.ComputerNameDnsDomain, &tampon[0], &n) == nil && n > 0 {
		domaine = nettoyerTexte(chaineUTF16(tampon[:n]), 128)
	}
	return [6]metrics.Label{
		metrics.L("domainname", domaine),
		metrics.L("machine", machineGo(runtime.GOARCH)),
		metrics.L("nodename", nettoyerTexte(hote, 64)),
		metrics.L("release", release),
		metrics.L("sysname", "Windows"),
		metrics.L("version", texte),
	}, nil
}

// --- Services ---------------------------------------------------------------------

// infoDeclencheurs : SERVICE_TRIGGER_INFO (seul le nombre est lu).
type infoDeclencheurs struct {
	Nombre uint32
	_      uintptr
	_      uintptr
}

// configService : mode de démarrage d'un service (relu au plus une fois par
// heure : il change rarement, et chaque lecture ouvre le service).
type configService struct {
	mode string
	lu   time.Time
}

// ServicesWindows produit windows_service_running{name,start_mode} (1 si le
// service tourne) pour chaque service Win32 (pas les pilotes). Les services
// « par utilisateur » (CDPUserSvc_1a2b3) sont regroupés sous leur modèle.
type ServicesWindows struct {
	configs map[string]configService
	liste   []serviceWindows
	tampon  []byte
}

func NewServicesWindows() *ServicesWindows {
	return &ServicesWindows{configs: map[string]configService{}, tampon: make([]byte, 256<<10)}
}
func (s *ServicesWindows) Nom() string { return "services" }
func (s *ServicesWindows) Lent() bool  { return false }

// maxServices : au-delà, le reste est ignoré (borne de séries).
const maxServices = 2000

func (s *ServicesWindows) Collecter(b *metrics.Batch) error {
	scm, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT|windows.SC_MANAGER_ENUMERATE_SERVICE)
	if err != nil {
		return err
	}
	defer windows.CloseServiceHandle(scm)
	maintenant := time.Now()
	// Un morceau de 256 Kio à la fois (le plus que Windows accepte) : un seul
	// d'habitude, plusieurs sur un serveur Bureau à distance.
	lire := func(reprise *uint32) (nombre uint32, err error) {
		var reste uint32
		err = windows.EnumServicesStatusEx(scm, windows.SC_ENUM_PROCESS_INFO, windows.SERVICE_WIN32, windows.SERVICE_STATE_ALL,
			&s.tampon[0], uint32(len(s.tampon)), &reste, &nombre, reprise, nil)
		return nombre, err
	}
	// Liste entière d'abord : deux services peuvent avoir le même nom court
	// (voir nomsServices).
	s.liste = s.liste[:0]
	err = lirePages(lire, windows.ERROR_MORE_DATA, func(nombre uint32) {
		for _, e := range unsafe.Slice((*windows.ENUM_SERVICE_STATUS_PROCESS)(unsafe.Pointer(&s.tampon[0])), nombre) {
			s.liste = append(s.liste, serviceWindows{brut: windows.UTF16PtrToString(e.ServiceName),
				genre: e.ServiceStatusProcess.ServiceType, etat: e.ServiceStatusProcess.CurrentState})
		}
	})
	if err != nil {
		return err
	}
	vus := make(map[string]bool, len(s.liste))
	for i, nom := range nomsServices(s.liste) {
		if nom == "" {
			continue
		}
		if len(vus) >= maxServices {
			break
		}
		x := s.liste[i]
		vus[x.brut] = true
		c, ok := s.configs[x.brut]
		if !ok || maintenant.Sub(c.lu) > time.Hour {
			c = configService{mode: lireModeService(scm, x.brut), lu: maintenant}
			s.configs[x.brut] = c
		}
		b.Add("windows_service_running", bool01(x.etat == windows.SERVICE_RUNNING),
			metrics.L("name", nom), metrics.L("start_mode", c.mode))
	}
	// Services supprimés : on oublie leur configuration.
	for brut := range s.configs {
		if !vus[brut] {
			delete(s.configs, brut)
		}
	}
	return nil
}

// lireModeService : « auto », « auto_delayed », « trigger », « manual »…
func lireModeService(scm windows.Handle, service string) string {
	nom, err := windows.UTF16PtrFromString(service)
	if err != nil {
		return "unknown"
	}
	h, err := windows.OpenService(scm, nom, windows.SERVICE_QUERY_CONFIG)
	if err != nil {
		return "unknown"
	}
	defer windows.CloseServiceHandle(h)
	var besoin uint32
	tampon := make([]byte, 8192)
	if windows.QueryServiceConfig(h, (*windows.QUERY_SERVICE_CONFIG)(unsafe.Pointer(&tampon[0])), uint32(len(tampon)), &besoin) != nil {
		return "unknown"
	}
	cfg := (*windows.QUERY_SERVICE_CONFIG)(unsafe.Pointer(&tampon[0]))
	var differe windows.SERVICE_DELAYED_AUTO_START_INFO
	_ = windows.QueryServiceConfig2(h, windows.SERVICE_CONFIG_DELAYED_AUTO_START_INFO,
		(*byte)(unsafe.Pointer(&differe)), uint32(unsafe.Sizeof(differe)), &besoin)
	declencheur := false
	t := make([]byte, 4096)
	if windows.QueryServiceConfig2(h, windows.SERVICE_CONFIG_TRIGGER_INFO, &t[0], uint32(len(t)), &besoin) == nil {
		declencheur = (*infoDeclencheurs)(unsafe.Pointer(&t[0])).Nombre > 0
	}
	return modeDemarrage(cfg.StartType, differe.IsDelayedAutoStartUp != 0, declencheur)
}
