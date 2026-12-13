// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package collect

// Lecture Hyper-V dans WMI (SPEC § 214.8), par l'objet COM
// « WbemScripting.SWbemLocator » (bibliothèque go-ole, MIT). Seulement des
// requêtes SELECT sur root\virtualization\v2 : jamais une méthode, donc
// jamais d'action sur une VM. Calcul des séries : hyperv.go.

import (
	"errors"
	"runtime"
	"strings"
	"time"

	"github.com/go-ole/go-ole"
	"github.com/go-ole/go-ole/oleutil"
	"golang.org/x/sys/windows/registry"

	"mirador-stack/internal/agent/metrics"
)

// HyperVPresent : vrai si le rôle Hyper-V est installé (service « vmms »).
// Sans lui, le collecteur n'est pas ajouté (aucune requête WMI).
func HyperVPresent() bool {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Services\vmms`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	k.Close()
	return true
}

// HyperV : machines virtuelles de l'hôte, au rythme lent.
type HyperV struct{}

func NewHyperV() *HyperV      { return &HyperV{} }
func (h *HyperV) Nom() string { return "hyperv" }
func (h *HyperV) Lent() bool  { return true }

// Requêtes : propriétés nommées (pas de « * » : moins de données copiées).
var requetesHyperV = []string{
	`SELECT Name, ElementName, EnabledState FROM Msvm_ComputerSystem WHERE Caption = 'Virtual Machine'`,
	`SELECT VirtualSystemIdentifier, VirtualSystemType, CreationTime FROM Msvm_VirtualSystemSettingData`,
	`SELECT InstanceID, VirtualQuantity FROM Msvm_ProcessorSettingData`,
	`SELECT InstanceID, VirtualQuantity FROM Msvm_MemorySettingData`,
	`SELECT SystemName, LoadPercentage FROM Msvm_Processor`,
	`SELECT SystemName, OperationalStatus FROM Msvm_HeartbeatComponent`,
	`SELECT SystemName, GuestIntrinsicExchangeItems FROM Msvm_KvpExchangeComponent`,
}

func (h *HyperV) Collecter(b *metrics.Batch) error {
	r := lireHyperV()
	r.ajouter(b, time.Now())
	return nil // un refus de droits n'est pas une panne de l'agent : il est dans les séries
}

// lireHyperV : toutes les requêtes dans une même connexion WMI.
func lireHyperV() (r releveHyperV) {
	// COM est lié au fil d'exécution : on le garde le temps de la lecture.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := ole.CoInitializeEx(0, ole.COINIT_MULTITHREADED); err != nil {
		var oe *ole.OleError
		// S_FALSE (1) : COM déjà initialisé sur ce fil, ce n'est pas une erreur.
		if !errors.As(err, &oe) || oe.Code() != 1 {
			r.Erreur = "wmi"
			return
		}
	}
	defer ole.CoUninitialize()
	defer func() {
		if p := recover(); p != nil { // réponse COM inattendue : lecture ratée, agent intact
			r = releveHyperV{Erreur: "wmi"}
		}
	}()
	inconnu, err := oleutil.CreateObject("WbemScripting.SWbemLocator")
	if err != nil {
		r.Erreur = "wmi"
		return
	}
	defer inconnu.Release()
	locator, err := inconnu.QueryInterface(ole.IID_IDispatch)
	if err != nil {
		r.Erreur = "wmi"
		return
	}
	defer locator.Release()
	brut, err := oleutil.CallMethod(locator, "ConnectServer", nil, `root\virtualization\v2`)
	if err != nil {
		r.Erreur = motifWMI(err)
		return
	}
	service := brut.ToIDispatch()
	defer service.Release()
	var res [][]ligneWMI
	for i, q := range requetesHyperV {
		lignes, err := requeteWMI(service, q)
		if err != nil && i == 0 { // la liste des VM est obligatoire
			r.Erreur = motifWMI(err)
			return
		}
		res = append(res, lignes)
	}
	r.VMs = assemblerHyperV(res[0], res[1], res[2], res[3], res[4], res[5], res[6])
	return r
}

// motifWMI : « droits » pour un refus d'accès (WBEM_E_ACCESS_DENIED
// 0x80041003, E_ACCESSDENIED 0x80070005), sinon « wmi ».
func motifWMI(err error) string {
	var oe *ole.OleError
	if errors.As(err, &oe) {
		switch uint32(oe.Code()) {
		case 0x80041003, 0x80070005:
			return "droits"
		}
	}
	if s := err.Error(); strings.Contains(s, "80041003") || strings.Contains(s, "80070005") || strings.Contains(strings.ToLower(s), "access denied") {
		return "droits"
	}
	return "wmi"
}

// requeteWMI : une requête ; chaque instance devient une ligneWMI avec les
// propriétés nommées dans le SELECT.
func requeteWMI(service *ole.IDispatch, q string) ([]ligneWMI, error) {
	champs := champsSelect(q)
	brut, err := oleutil.CallMethod(service, "ExecQuery", q)
	if err != nil {
		return nil, err
	}
	res := brut.ToIDispatch()
	defer res.Release()
	nbV, err := oleutil.GetProperty(res, "Count") // la requête est vraiment faite ici
	if err != nil {
		return nil, err
	}
	nb := int(nombreWMI(nbV.Value()))
	_ = nbV.Clear()
	var out []ligneWMI
	for i := 0; i < nb && i < maxVMHyperV*8; i++ {
		elt, err := oleutil.CallMethod(res, "ItemIndex", i)
		if err != nil {
			return out, err
		}
		obj := elt.ToIDispatch()
		l := ligneWMI{}
		for _, c := range champs {
			v, err := oleutil.GetProperty(obj, c)
			if err != nil {
				continue
			}
			l[c] = valeurVariant(v)
			_ = v.Clear()
		}
		obj.Release()
		out = append(out, l)
	}
	return out, nil
}

// valeurVariant : VARIANT → valeur Go (tableau de textes pour les
// éléments KVP, tableau de valeurs sinon).
func valeurVariant(v *ole.VARIANT) any {
	if v.VT&ole.VT_ARRAY != 0 {
		a := v.ToArray()
		if a == nil {
			return nil
		}
		if v.VT&^ole.VT_ARRAY == ole.VT_BSTR {
			return a.ToStringArray()
		}
		return a.ToValueArray()
	}
	return v.Value()
}

// champsSelect : « SELECT a, b FROM … » → [a b].
func champsSelect(q string) []string {
	debut := strings.Index(q, "SELECT ") + 7
	fin := strings.Index(q, " FROM ")
	var out []string
	for _, c := range strings.Split(q[debut:fin], ",") {
		out = append(out, strings.TrimSpace(c))
	}
	return out
}
