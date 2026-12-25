// SPDX-License-Identifier: GPL-3.0-or-later

package collect

// Hyper-V (SPEC § 214.8) : machines virtuelles d'un hôte Windows Hyper-V,
// lues par l'agent dans WMI (espace root\virtualization\v2, en lecture
// seule : des requêtes SELECT, jamais une méthode). La lecture est dans
// hyperv_windows.go ; ici, le calcul des séries (testé sous Linux).
//
// Droits : Windows ne donne la lecture de cet espace qu'aux
// administrateurs et au groupe « Administrateurs Hyper-V ». L'agent tourne
// sans droits (« NT SERVICE\mirador-agent ») : par défaut il voit que
// Hyper-V est là, n'a pas le droit de lire, et le dit
// (mirador_hyperv_releve_erreur{motif="droits"}). L'administrateur décide
// d'ajouter le compte au groupe (commande dans l'aide). Ce groupe peut
// aussi agir sur les VM : l'agent, lui, n'appelle jamais de méthode.
//
// Séries (instance = l'hôte Hyper-V) :
//
//	mirador_hyperv_vms                         VM lues (lecture réussie)
//	mirador_hyperv_releve_erreur{motif}        lecture en échec (heure)
//	mirador_invite_info{plateforme="hyperv",id,type="vm",nom,systeme,outils}
//	mirador_invite_en_marche, mirador_invite_coeurs,
//	mirador_invite_memoire_max_octets, mirador_invite_cpu_ratio,
//	mirador_invite_instantanes,
//	mirador_invite_instantane_plus_ancien_horodatage

import (
	"encoding/xml"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"mirador-stack/internal/agent/metrics"
)

// Plafonds Hyper-V.
const (
	maxVMHyperV       = 1000
	longueurMaxHyperV = 64
)

// vmHyperV : une VM lue dans WMI.
type vmHyperV struct {
	ID, Nom, Systeme string
	Etat             int     // EnabledState : 2 allumée, 3 éteinte, 32768 en pause, 32769 enregistrée…
	Coeurs           float64 // processeurs virtuels
	MemoireMo        float64 // mémoire de démarrage (Mo)
	ChargeCPU        float64 // % moyen des processeurs virtuels (-1 inconnu)
	Pulsation        int     // OperationalStatus du service « pulsation » (-1 absent)
	Controles        int     // points de contrôle
	PlusAncien       time.Time
}

// releveHyperV : résultat d'une lecture.
type releveHyperV struct {
	VMs    []vmHyperV
	Erreur string // motif si la lecture a échoué (« droits », « wmi »)
}

// texteHyperV : texte affichable, sans caractère de contrôle, borné.
func texteHyperV(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == utf8.RuneError {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
	if r := []rune(s); len(r) > longueurMaxHyperV {
		s = string(r[:longueurMaxHyperV])
	}
	return s
}

// dateCIM : date WMI « 20261101100000.000000+060 » (décalage en minutes).
// Zéro si illisible ou vide.
func dateCIM(s string) time.Time {
	if len(s) < 25 || s[14] != '.' {
		return time.Time{}
	}
	h, err := time.Parse("20060102150405", s[:14])
	if err != nil {
		return time.Time{}
	}
	dec, err := strconv.Atoi(s[22:25])
	if err != nil {
		return time.Time{}
	}
	if s[21] == '-' {
		dec = -dec
	} else if s[21] != '+' {
		return time.Time{}
	}
	// L'heure lue est l'heure locale de l'hôte : on retire le décalage.
	return h.Add(-time.Duration(dec) * time.Minute).UTC()
}

// systemeKVP : nom du système invité dans les éléments d'échange KVP
// (GuestIntrinsicExchangeItems), chacun un petit document XML :
// <INSTANCE><PROPERTY NAME="Name"><VALUE>OSName</VALUE></PROPERTY>
// <PROPERTY NAME="Data"><VALUE>Windows Server 2022</VALUE></PROPERTY></INSTANCE>.
func systemeKVP(items []string) string {
	for _, it := range items {
		if len(it) > 8<<10 || !strings.Contains(it, "OSName") {
			continue
		}
		var inst struct {
			Props []struct {
				Nom    string `xml:"NAME,attr"`
				Valeur string `xml:"VALUE"`
			} `xml:"PROPERTY"`
		}
		if xml.Unmarshal([]byte(it), &inst) != nil {
			continue
		}
		nom, donnee := "", ""
		for _, p := range inst.Props {
			switch p.Nom {
			case "Name":
				nom = p.Valeur
			case "Data":
				donnee = p.Valeur
			}
		}
		if nom == "OSName" {
			return texteHyperV(donnee)
		}
	}
	return ""
}

// guidInstance : GUID de la VM dans un InstanceID de réglage
// (« Microsoft:GUID\… » → GUID en majuscules), vide sinon.
func guidInstance(id string) string {
	reste, ok := strings.CutPrefix(id, "Microsoft:")
	if !ok {
		return ""
	}
	g, _, _ := strings.Cut(reste, `\`)
	return strings.ToUpper(g)
}

// outilsHyperV : état des services d'intégration au format commun.
// OperationalStatus de la pulsation : 2 OK ; sinon (12 sans contact,
// 13 communication perdue…) ou composant absent : « absents ».
func outilsHyperV(v vmHyperV) string {
	if v.Etat != 2 {
		return ""
	}
	if v.Pulsation == 2 {
		return "ok"
	}
	return "absents"
}

// ajouter : séries d'une lecture.
func (r *releveHyperV) ajouter(b *metrics.Batch, maintenant time.Time) {
	if r.Erreur != "" {
		b.Add("mirador_hyperv_releve_erreur", float64(maintenant.Unix()), metrics.L("motif", r.Erreur))
		return
	}
	b.Add("mirador_hyperv_vms", float64(len(r.VMs)))
	for _, v := range r.VMs {
		id := metrics.L("id", v.ID)
		b.Add("mirador_invite_info", 1, metrics.L("plateforme", "hyperv"), id, metrics.L("type", "vm"),
			metrics.L("nom", texteHyperV(v.Nom)), metrics.L("systeme", v.Systeme), metrics.L("outils", outilsHyperV(v)))
		enMarche := v.Etat == 2
		b.Add("mirador_invite_en_marche", vraiHyperV(enMarche), id)
		if v.Coeurs > 0 {
			b.Add("mirador_invite_coeurs", v.Coeurs, id)
		}
		if v.MemoireMo > 0 {
			b.Add("mirador_invite_memoire_max_octets", v.MemoireMo*(1<<20), id)
		}
		if enMarche && v.ChargeCPU >= 0 {
			b.Add("mirador_invite_cpu_ratio", min(v.ChargeCPU/100, 1), id)
		}
		b.Add("mirador_invite_instantanes", float64(v.Controles), id)
		if !v.PlusAncien.IsZero() {
			b.Add("mirador_invite_instantane_plus_ancien_horodatage", float64(v.PlusAncien.Unix()), id)
		}
	}
}

func vraiHyperV(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

// Types de réglages (VirtualSystemType) : la VM elle-même, et ses points
// de contrôle (standards, ou de « récupération » laissés par un logiciel
// de sauvegarde : ceux-là aussi grossissent s'ils restent).
const (
	typeVMRealisee      = "Microsoft:Hyper-V:System:Realized"
	typeControle        = "Microsoft:Hyper-V:Snapshot:Realized"
	typeControleRecuper = "Microsoft:Hyper-V:Snapshot:Recovery"
)

// Requêtes : propriétés nommées (pas de « * » : moins de données copiées).
// Jamais de tri sur un texte d'affichage (« Caption = 'Virtual Machine' ») :
// Windows le traduit, et un hôte français ou allemand n'avait aucune VM
// (revue du 25/12). L'hôte, rendu par la première requête, est écarté par
// assemblerHyperV : son nom n'est pas un GUID.
var requetesHyperV = []string{
	`SELECT Name, ElementName, EnabledState FROM Msvm_ComputerSystem`,
	`SELECT VirtualSystemIdentifier, VirtualSystemType, CreationTime FROM Msvm_VirtualSystemSettingData`,
	`SELECT InstanceID, VirtualQuantity FROM Msvm_ProcessorSettingData`,
	`SELECT InstanceID, VirtualQuantity FROM Msvm_MemorySettingData`,
	`SELECT SystemName, LoadPercentage FROM Msvm_Processor`,
	`SELECT SystemName, OperationalStatus FROM Msvm_HeartbeatComponent`,
	`SELECT SystemName, GuestIntrinsicExchangeItems FROM Msvm_KvpExchangeComponent`,
}

// reGUID : nom d'une VM dans Msvm_ComputerSystem (l'hôte y a son nom
// d'ordinateur, 15 caractères au plus).
var reGUID = regexp.MustCompile(`^[0-9A-F]{8}(-[0-9A-F]{4}){3}-[0-9A-F]{12}$`)

// ligneWMI : une instance lue (propriété → valeur, déjà en texte ou nombre).
type ligneWMI map[string]any

func (l ligneWMI) texte(k string) string {
	switch v := l[k].(type) {
	case string:
		return v
	case nil:
		return ""
	default:
		return strings.TrimSpace(strconv.FormatFloat(nombreWMI(v), 'f', -1, 64))
	}
}

func (l ligneWMI) nombre(k string) float64 {
	if s, ok := l[k].(string); ok { // uint64 / sint64 : rendus en texte par WMI
		f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
		if err != nil {
			return -1
		}
		return f
	}
	return nombreWMI(l[k])
}

// nombreWMI : valeur numérique d'une propriété (-1 si absente).
func nombreWMI(v any) float64 {
	switch x := v.(type) {
	case int8:
		return float64(x)
	case uint8:
		return float64(x)
	case int16:
		return float64(x)
	case uint16:
		return float64(x)
	case int32:
		return float64(x)
	case uint32:
		return float64(x)
	case int64:
		return float64(x)
	case uint64:
		return float64(x)
	case int:
		return float64(x)
	case float32:
		return float64(x)
	case float64:
		return x
	case []any: // tableau (OperationalStatus) : premier élément
		if len(x) > 0 {
			return nombreWMI(x[0])
		}
	}
	return -1
}

// assemblerHyperV : les résultats des requêtes WMI → VM. vms est la seule
// requête obligatoire ; les autres peuvent manquer (VM sans services
// d'intégration, compteur absent…).
func assemblerHyperV(vms, reglages, processeurs, memoires, charges, pulsations, kvp []ligneWMI) []vmHyperV {
	par := map[string]*vmHyperV{}
	var ordre []string
	for _, l := range vms {
		g := strings.ToUpper(l.texte("Name"))
		if !reGUID.MatchString(g) || par[g] != nil || len(ordre) >= maxVMHyperV {
			continue
		}
		e := l.nombre("EnabledState")
		par[g] = &vmHyperV{ID: g, Nom: l.texte("ElementName"), Etat: int(e), ChargeCPU: -1, Pulsation: -1}
		ordre = append(ordre, g)
	}
	for _, l := range reglages {
		v := par[strings.ToUpper(l.texte("VirtualSystemIdentifier"))]
		if v == nil {
			continue
		}
		switch l.texte("VirtualSystemType") {
		case typeControle, typeControleRecuper:
			v.Controles++
			if h := dateCIM(l.texte("CreationTime")); !h.IsZero() && (v.PlusAncien.IsZero() || h.Before(v.PlusAncien)) {
				v.PlusAncien = h
			}
		}
	}
	// Processeurs et mémoire : réglages de la VM elle-même (InstanceID
	// « Microsoft:GUID-de-la-VM\… ») ; ceux des points de contrôle ont un
	// autre GUID et sont ignorés.
	for _, l := range processeurs {
		if v := par[guidInstance(l.texte("InstanceID"))]; v != nil {
			if n := l.nombre("VirtualQuantity"); n > 0 {
				v.Coeurs = n
			}
		}
	}
	for _, l := range memoires {
		if v := par[guidInstance(l.texte("InstanceID"))]; v != nil {
			if n := l.nombre("VirtualQuantity"); n > 0 {
				v.MemoireMo = n
			}
		}
	}
	// Charge : moyenne des processeurs virtuels (Msvm_Processor).
	somme, nb := map[string]float64{}, map[string]int{}
	for _, l := range charges {
		g := strings.ToUpper(l.texte("SystemName"))
		if c := l.nombre("LoadPercentage"); par[g] != nil && c >= 0 {
			somme[g] += c
			nb[g]++
		}
	}
	for g, s := range somme {
		par[g].ChargeCPU = s / float64(nb[g])
	}
	for _, l := range pulsations {
		if v := par[strings.ToUpper(l.texte("SystemName"))]; v != nil {
			v.Pulsation = int(l.nombre("OperationalStatus"))
		}
	}
	for _, l := range kvp {
		if v := par[strings.ToUpper(l.texte("SystemName"))]; v != nil {
			if items, ok := l["GuestIntrinsicExchangeItems"].([]string); ok {
				v.Systeme = systemeKVP(items)
			}
		}
	}
	out := make([]vmHyperV, 0, len(ordre))
	for _, g := range ordre {
		out = append(out, *par[g])
	}
	return out
}
