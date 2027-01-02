// SPDX-License-Identifier: GPL-3.0-or-later

package racine

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Disque : état SMART d'un disque, réduit à ce que les règles et dashboards
// utilisent (SPEC.md § 4.2).
type Disque struct {
	Nom          string           `json:"nom"` // sda, nvme0n1
	Modele       string           `json:"modele,omitempty"`
	EnVeille     bool             `json:"en_veille,omitempty"` // non interrogé pour ne pas le réveiller
	SanteOK      *bool            `json:"sante_ok,omitempty"`
	Temperature  *float64         `json:"temperature,omitempty"`
	HeuresMarche *float64         `json:"heures_marche,omitempty"`
	ReserveNVMe  *float64         `json:"reserve_nvme,omitempty"` // available_spare (%)
	Attributs    map[string]int64 `json:"attributs,omitempty"`    // valeurs brutes ATA retenues
}

// Attributs ATA gardés (valeur brute). Les dashboards et règles utilisent les
// deux premiers ; les autres signalent aussi un disque qui se dégrade.
var attributsGardes = map[string]bool{
	"Reallocated_Sector_Ct":  true,
	"Current_Pending_Sector": true,
	"Offline_Uncorrectable":  true,
	"Reported_Uncorrect":     true,
	"UDMA_CRC_Error_Count":   true,
}

// maxDisques : garde-fou contre une sortie anormale.
const maxDisques = 64

// Seuls ces types de pilote smartctl sont acceptés pour « -d » : ils viennent
// de la sortie de --scan-open, on les vérifie quand même.
// « sat+megaraid,2 » : disque SATA derrière une carte RAID.
var reTypeSmart = regexp.MustCompile(`^[a-z0-9]+(\+[a-z0-9]+)?(,[0-9]+)?$`)

// Message de smartctl quand le disque dort (--nocheck=standby).
var reVeille = regexp.MustCompile(`(?i)standby|sleep`)

// Le nom de périphérique doit être un chemin sous /dev.
var reDisque = regexp.MustCompile(`^/dev/[A-Za-z0-9/_-]+$`)

// Un disque muet fait attendre smartctl, parfois sans que root puisse l'arrêter.
// Plusieurs (carte ou boîtier en panne) bloquaient tout le passage : SMART a donc
// un temps à lui, et un disque muet ne prend pas celui des autres (SPEC § 625).
var (
	delaiDisque = 30 * time.Second
	delaiSmart  = 90 * time.Second // tous les disques
)

var errMuet = errors.New("pas de réponse")

// auPlus : f, ou errMuet si elle n'a pas fini à temps. Elle est alors laissée là :
// un appel bloqué dans le noyau ne s'arrête pas, il finit avec l'assistant.
func auPlus[T any](d time.Duration, f func() (T, error)) (T, error) {
	type reponse struct {
		v   T
		err error
	}
	fini := make(chan reponse, 1)
	go func() {
		v, err := f()
		fini <- reponse{v, err}
	}()
	fin := time.NewTimer(d)
	defer fin.Stop()
	select {
	case x := <-fini:
		return x.v, x.err
	case <-fin.C:
		var rien T
		return rien, fmt.Errorf("%w en %s", errMuet, d.Round(time.Second))
	}
}

func lireSmart(prog programmes) ([]Disque, error) {
	fin := time.Now().Add(delaiSmart)
	sortie, err := auPlus(delaiSmart, prog.smartScan)
	if err != nil {
		return nil, err
	}
	var scan struct {
		Devices []struct {
			Name string `json:"name"`
			Type string `json:"type"`
		} `json:"devices"`
	}
	if err := json.Unmarshal(sortie, &scan); err != nil {
		return nil, fmt.Errorf("--scan-open illisible : %w", err)
	}
	// Derrière une carte RAID, tous les disques ont le même chemin
	// (/dev/bus/0) et seul le type change : leurs mesures se mélangeaient sous
	// un seul nom (revue du 22/12, SPEC § 285).
	memeChemin := map[string]int{}
	for _, d := range scan.Devices {
		memeChemin[d.Name]++
	}
	var disques []Disque
	var premiereErreur error
	sautes := 0
	for i, d := range scan.Devices {
		if i >= maxDisques {
			break
		}
		if !reDisque.MatchString(d.Name) || (d.Type != "" && !reTypeSmart.MatchString(d.Type)) {
			continue
		}
		reste := time.Until(fin)
		if reste <= 0 {
			if sautes++; premiereErreur == nil {
				premiereErreur = errMuet
			}
			continue
		}
		brut, err := auPlus(min(reste, delaiDisque), func() ([]byte, error) { return prog.smartDisque(d.Name, d.Type) })
		if err != nil {
			if premiereErreur == nil {
				premiereErreur = fmt.Errorf("%s : %w", d.Name, err)
			}
			continue
		}
		disque, err := analyserSmart(d.Name, brut)
		if err != nil {
			if premiereErreur == nil {
				premiereErreur = err
			}
			continue
		}
		if d.Type != "" && (memeChemin[d.Name] > 1 || strings.HasPrefix(d.Name, "/dev/bus/")) {
			disque.Nom += "_" + strings.NewReplacer("+", "_", ",", "_").Replace(d.Type) // 0_megaraid_2
		}
		disques = append(disques, disque)
	}
	if sautes > 0 {
		premiereErreur = fmt.Errorf("%w (%d disque(s) pas interrogé(s), temps épuisé)", premiereErreur, sautes)
	}
	return disques, premiereErreur
}

// analyserSmart lit la sortie JSON de « smartctl --json --all ».
func analyserSmart(chemin string, brut []byte) (Disque, error) {
	var s struct {
		ModelName   string `json:"model_name"`
		SmartStatus *struct {
			Passed bool `json:"passed"`
		} `json:"smart_status"`
		Temperature *struct {
			Current float64 `json:"current"`
		} `json:"temperature"`
		PowerOnTime *struct {
			Hours float64 `json:"hours"`
		} `json:"power_on_time"`
		ATA *struct {
			Table []struct {
				Name string `json:"name"`
				Raw  struct {
					Value int64 `json:"value"`
				} `json:"raw"`
			} `json:"table"`
		} `json:"ata_smart_attributes"`
		NVMe *struct {
			AvailableSpare float64 `json:"available_spare"`
		} `json:"nvme_smart_health_information_log"`
		Smartctl struct {
			Messages []struct {
				String string `json:"string"`
			} `json:"messages"`
		} `json:"smartctl"`
	}
	if err := json.Unmarshal(brut, &s); err != nil {
		return Disque{}, fmt.Errorf("%s : JSON smartctl illisible : %w", chemin, err)
	}
	d := Disque{Nom: filepath.Base(chemin), Modele: s.ModelName}
	if s.SmartStatus == nil && s.Temperature == nil && s.ATA == nil && s.NVMe == nil {
		// --nocheck=standby : disque en veille, rien n'a été lu.
		for _, m := range s.Smartctl.Messages {
			if reVeille.MatchString(m.String) {
				d.EnVeille = true
			}
		}
		return d, nil
	}
	if s.SmartStatus != nil {
		ok := s.SmartStatus.Passed
		d.SanteOK = &ok
	}
	if s.Temperature != nil {
		t := s.Temperature.Current
		d.Temperature = &t
	}
	if s.PowerOnTime != nil {
		h := s.PowerOnTime.Hours
		d.HeuresMarche = &h
	}
	if s.NVMe != nil {
		r := s.NVMe.AvailableSpare
		d.ReserveNVMe = &r
	}
	if s.ATA != nil {
		for _, a := range s.ATA.Table {
			if attributsGardes[a.Name] {
				if d.Attributs == nil {
					d.Attributs = make(map[string]int64)
				}
				d.Attributs[a.Name] = a.Raw.Value
			}
		}
	}
	return d, nil
}
