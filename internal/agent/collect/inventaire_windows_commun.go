// SPDX-License-Identifier: GPL-3.0-or-later

package collect

import (
	"strconv"
	"strings"

	"mirador-stack/internal/agent/metrics"
)

// Matériel d'une machine Windows (SPEC § 432) : Windows recopie au démarrage
// les tables du BIOS dans le registre, lisibles par tous. Mêmes séries que
// sous Linux. Ni WMI ni PowerShell : quelques lectures par heure.

const (
	cleBIOSWindows = `HARDWARE\DESCRIPTION\System\BIOS`
	cleCPUWindows  = `HARDWARE\DESCRIPTION\System\CentralProcessor\0`
)

// valeursBIOSWindows : étiquette de node_dmi_info → valeur du registre.
var valeursBIOSWindows = map[string]string{"sys_vendor": "SystemManufacturer", "product_name": "SystemProductName", "board_vendor": "BaseBoardManufacturer",
	"board_name": "BaseBoardProduct", "bios_vendor": "BIOSVendor", "bios_version": "BIOSVersion", "bios_date": "BIOSReleaseDate"}

// materielWindows : texte et nombre lisent une valeur du registre ("" et
// faux : absente).
func materielWindows(texte func(cle, valeur string) string, nombre func(cle, valeur string) (uint64, bool)) (dmi, cpu []metrics.Label) {
	dmi = etiquettesDMI(func(champ string) string {
		if champ == "chassis_type" {
			if n, ok := nombre(cleBIOSWindows, "EnclosureType"); ok {
				return strconv.FormatUint(n, 10)
			}
			return ""
		}
		return texte(cleBIOSWindows, valeursBIOSWindows[champ])
	})
	modele := strings.Join(strings.Fields(valeurInventaire(texte(cleCPUWindows, "ProcessorNameString"))), " ")
	if vendeur := valeurInventaire(texte(cleCPUWindows, "VendorIdentifier")); modele != "" || vendeur != "" {
		cpu = []metrics.Label{metrics.L("cpu", "0"), metrics.L("vendor", vendeur), metrics.L("model_name", modele)}
	}
	return dmi, cpu
}
