// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package collect

import (
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"mirador-stack/internal/agent/metrics"
)

// ProtectionWindows (SPEC § 399) : antivirus en marche, âge de ses signatures
// et disque du système chiffré. Lectures seules, sans droits
// d'administrateur, au rythme lent :
//   - Centre de sécurité (wscapi.dll) : connaît les antivirus de toutes les
//     marques ; n'existe pas sur Windows Server ;
//   - service WinDefend et registre de Defender ;
//   - BootStatus de BitLocker (registre) : 1 si le disque du système est
//     chiffré. Les autres disques ne se lisent pas sans administrateur.
type ProtectionWindows struct{}

func NewProtectionWindows() *ProtectionWindows { return &ProtectionWindows{} }
func (p *ProtectionWindows) Nom() string       { return "protection" }
func (p *ProtectionWindows) Lent() bool        { return true }

func (p *ProtectionWindows) Collecter(b *metrics.Batch) error {
	const defender = `SOFTWARE\Microsoft\Windows Defender`
	r := releveProtection{Centre: centreSecurite(), Defender: serviceEnMarche("WinDefend"), Chiffre: -1}
	coupe := func(chemin string) bool {
		v, ok := nombreRegistre(chemin+`\Real-Time Protection`, "DisableRealtimeMonitoring")
		return ok && v == 1
	}
	r.TempsReelCoupe = coupe(defender) || coupe(`SOFTWARE\Policies\Microsoft\Windows Defender`)
	if k, err := registry.OpenKey(registry.LOCAL_MACHINE, defender+`\Signature Updates`, registry.QUERY_VALUE|registry.WOW64_64KEY); err == nil {
		if v, _, err := k.GetBinaryValue("SignaturesLastUpdated"); err == nil {
			r.Signatures = dateFichier(v)
		}
		k.Close()
	}
	if v, ok := nombreRegistre(`SYSTEM\CurrentControlSet\Control\BitLockerStatus`, "BootStatus"); ok && v <= 1 {
		r.Chiffre = int(v) // #nosec G115 -- 0 ou 1
	}
	r.ajouter(b)
	return nil
}

func nombreRegistre(chemin, nom string) (uint64, bool) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, chemin, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return 0, false
	}
	defer k.Close()
	v, _, err := k.GetIntegerValue(nom)
	return v, err == nil
}

var procSanteFournisseur = windows.NewLazySystemDLL("wscapi.dll").NewProc("WscGetSecurityProviderHealth")

// centreSecurite : avis du Centre de sécurité sur l'antivirus ; centreAbsent
// si Windows n'en a pas ou s'il est arrêté (il répondrait « à revoir »).
func centreSecurite() int {
	const antivirus = 4 // WSC_SECURITY_PROVIDER_ANTIVIRUS
	if procSanteFournisseur.Find() != nil {
		return centreAbsent
	}
	var etat int32
	if r, _, _ := procSanteFournisseur.Call(antivirus, uintptr(unsafe.Pointer(&etat))); r != 0 || etat < 0 || etat > 3 { // #nosec G103 -- API de Windows
		return centreAbsent
	}
	return int(etat)
}

func serviceEnMarche(nom string) bool {
	scm, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return false
	}
	defer windows.CloseServiceHandle(scm)
	n, err := windows.UTF16PtrFromString(nom)
	if err != nil {
		return false
	}
	h, err := windows.OpenService(scm, n, windows.SERVICE_QUERY_STATUS)
	if err != nil {
		return false
	}
	defer windows.CloseServiceHandle(h)
	var e windows.SERVICE_STATUS
	return windows.QueryServiceStatus(h, &e) == nil && e.CurrentState == windows.SERVICE_RUNNING
}
