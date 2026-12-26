// SPDX-License-Identifier: GPL-3.0-or-later

package collect

import (
	"bufio"
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/agent/metrics"
)

// Inventaire matériel et système (demande du 20/12, SPEC § 248.3) : trois
// séries « info » (valeur 1, une seule chacune), noms et étiquettes repris de
// node_exporter :
//
//	node_dmi_info{sys_vendor, product_name, chassis_type, board_vendor,
//	              board_name, bios_vendor, bios_version, bios_date}
//	node_os_info{id, id_like, name, pretty_name, version_id, version_codename}
//	node_cpu_info{cpu="0", vendor, model_name}
//
// Lu sans droit particulier ni commande : /sys/class/dmi/id (fichiers
// lisibles par tous ; le numéro de série, réservé à root, n'est pas lu),
// /etc/os-release et /proc/cpuinfo (première unité seulement). Ces valeurs
// ne changent qu'au redémarrage ou à une mise à jour du système : relues une
// fois par heure, gardées en mémoire entre deux lectures (~1 Kio).
type Inventaire struct {
	sys, proc, etc string
	sansOS         bool                              // agent dans un conteneur : /etc est celui du conteneur
	registre       func() (dmi, cpu []metrics.Label) // Windows (SPEC § 432)
	lu             time.Time
	maintenant     func() time.Time

	dmi, os, cpu []metrics.Label
}

// NewInventaire : sys (/sys), proc (/proc), etc (/etc). sansOS : ne pas lire
// os-release (agent dans un conteneur).
func NewInventaire(sys, proc, etc string, sansOS bool) *Inventaire {
	return &Inventaire{sys: sys, proc: proc, etc: etc, sansOS: sansOS, maintenant: time.Now}
}

func (i *Inventaire) Nom() string { return "inventaire" }
func (i *Inventaire) Lent() bool  { return true }

func (i *Inventaire) Collecter(b *metrics.Batch) error {
	if t := i.maintenant(); i.lu.IsZero() || t.Sub(i.lu) > time.Hour {
		i.lu = t
		if i.registre != nil {
			i.dmi, i.cpu = i.registre()
			return i.envoyer(b)
		}
		i.dmi = lireDMI(filepath.Join(i.sys, "class", "dmi", "id"))
		i.cpu = lireCPUInfo(filepath.Join(i.proc, "cpuinfo"))
		if !i.sansOS {
			i.os = lireOSRelease(filepath.Join(i.etc, "os-release"), filepath.Join(i.etc, "..", "usr", "lib", "os-release"))
		}
	}
	return i.envoyer(b)
}

func (i *Inventaire) envoyer(b *metrics.Batch) error {
	if i.dmi != nil {
		b.Add("node_dmi_info", 1, i.dmi...)
	}
	if i.os != nil {
		b.Add("node_os_info", 1, i.os...)
	}
	if i.cpu != nil {
		b.Add("node_cpu_info", 1, i.cpu...)
	}
	return nil
}

// valeurInventaire : texte d'un fichier ou d'un champ, propre : une ligne,
// 96 caractères au plus, caractères imprimables seulement ; les valeurs
// bouche-trou des fabricants (« To Be Filled By O.E.M. »…) deviennent "".
func valeurInventaire(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = strings.TrimSpace(s[:i])
	}
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
	switch strings.ToLower(s) {
	case "to be filled by o.e.m.", "default string", "not specified", "not applicable", "none", "n/a",
		"system manufacturer", "system product name", "system version", "0123456789", "unknown", "oem", "o.e.m.":
		return ""
	}
	if r := []rune(s); len(r) > 96 {
		s = string(r[:96])
	}
	return s
}

// lireDMI : étiquettes de node_dmi_info ; nil sans /sys/class/dmi (ARM,
// conteneur sans /sys, FreeBSD…) ou sans aucune valeur utile.
func lireDMI(dossier string) []metrics.Label {
	return etiquettesDMI(func(champ string) string {
		// #nosec G304 -- chemin construit par l'agent sous /sys
		if b, err := os.ReadFile(filepath.Join(dossier, champ)); err == nil && len(b) < 4096 {
			return string(b)
		}
		return ""
	})
}

func etiquettesDMI(lire func(champ string) string) []metrics.Label {
	champs := [...]string{"sys_vendor", "product_name", "chassis_type", "board_vendor", "board_name", "bios_vendor", "bios_version", "bios_date"}
	out := make([]metrics.Label, 0, len(champs))
	utile := false
	for _, c := range champs {
		v := valeurInventaire(lire(c))
		if c == "chassis_type" {
			if _, err := strconv.Atoi(v); err != nil {
				v = "" // un nombre (table SMBIOS), traduit en texte par le serveur
			}
		}
		if v != "" && c != "chassis_type" {
			utile = true
		}
		out = append(out, metrics.L(c, v))
	}
	if !utile {
		return nil
	}
	return out
}

// lireOSRelease : étiquettes de node_os_info, d'après le premier fichier
// lisible (format CLE=valeur, valeurs entre guillemets ou non).
func lireOSRelease(chemins ...string) []metrics.Label {
	for _, ch := range chemins {
		b, err := os.ReadFile(ch) // #nosec G304 -- chemins fixes (/etc/os-release, /usr/lib/os-release)
		if err != nil || len(b) > 64<<10 {
			continue
		}
		v := map[string]string{}
		sc := bufio.NewScanner(bytes.NewReader(b))
		for sc.Scan() {
			cle, val, ok := strings.Cut(sc.Text(), "=")
			if !ok || strings.HasPrefix(strings.TrimSpace(cle), "#") {
				continue
			}
			if uq, err := strconv.Unquote(val); err == nil {
				val = uq
			} else {
				val = strings.Trim(val, `"'`)
			}
			v[strings.TrimSpace(cle)] = valeurInventaire(val)
		}
		if v["ID"] == "" && v["NAME"] == "" {
			continue
		}
		return []metrics.Label{metrics.L("id", v["ID"]), metrics.L("id_like", v["ID_LIKE"]), metrics.L("name", v["NAME"]),
			metrics.L("pretty_name", v["PRETTY_NAME"]), metrics.L("version_id", v["VERSION_ID"]), metrics.L("version_codename", v["VERSION_CODENAME"])}
	}
	return nil
}

// lireCPUInfo : fabricant et modèle de la première unité de /proc/cpuinfo
// (x86 : vendor_id, model name ; ARM : « Model » ou « Hardware », CPU
// implementer en dernier recours). nil si rien d'utile.
func lireCPUInfo(chemin string) []metrics.Label {
	f, err := os.Open(chemin) // #nosec G304 -- /proc/cpuinfo
	if err != nil {
		return nil
	}
	defer f.Close()
	vendeur, modele, materiel := "", "", ""
	sc := bufio.NewScanner(f)
	for n := 0; sc.Scan() && n < 400; n++ {
		cle, val, ok := strings.Cut(sc.Text(), ":")
		if !ok {
			if modele != "" { // fin de la première unité
				break
			}
			continue
		}
		switch strings.TrimSpace(cle) {
		case "vendor_id":
			if vendeur == "" {
				vendeur = valeurInventaire(val)
			}
		case "model name":
			if modele == "" {
				modele = strings.Join(strings.Fields(valeurInventaire(val)), " ")
			}
		case "Model", "Hardware":
			if materiel == "" {
				materiel = valeurInventaire(val)
			}
		}
	}
	if modele == "" {
		modele = materiel
	}
	if modele == "" && vendeur == "" {
		return nil
	}
	return []metrics.Label{metrics.L("cpu", "0"), metrics.L("vendor", vendeur), metrics.L("model_name", modele)}
}
