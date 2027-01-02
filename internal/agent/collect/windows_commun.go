// SPDX-License-Identifier: GPL-3.0-or-later

package collect

// Agent Windows (SPEC § 168) : calculs sans appel système, partagés par les
// collecteurs Windows (fichiers *_windows.go) et testés sous Linux.
//
// Choix : les métriques reprennent les noms node_* de l'agent Linux quand le
// sens est le même (CPU, mémoire, systèmes de fichiers, disques, réseau,
// uname, heure de démarrage). Les tableaux de bord, l'alerte AgentMuet et
// les règles par machine marchent ainsi sans changement. Ce qui n'existe
// que sous Windows (services) a ses propres noms : windows_service_*.

import (
	"encoding/binary"
	"errors"
	"strconv"
	"strings"
	"unicode/utf16"

	"mirador-stack/internal/agent/metrics"
)

// tempsCPU : temps d'un processeur, en unités de 100 ns, tels que les
// renvoie NtQuerySystemInformation (SystemProcessorPerformanceInformation).
// Le temps noyau comprend le repos, les DPC et les interruptions.
type tempsCPU struct {
	Repos, Noyau, Utilisateur, DPC, Interruption int64
}

// unite100ns : secondes par unité de 100 ns.
const unite100ns = 1e-7

// modesCPUWindows : modes de node_cpu_seconds_total, dans l'ordre de
// secondesModes. « irq » et « softirq » : interruptions et DPC (appels de
// procédure différés), au plus près du sens Linux.
var modesCPUWindows = [4]string{"idle", "user", "system", "irq"}

// secondesModes : secondes par mode (idle, user, system, irq). Le temps
// « softirq » (DPC) est rendu à part. Une valeur négative (compteur
// incohérent) devient 0.
func secondesModes(t tempsCPU) (modes [4]float64, softirq float64) {
	systeme := t.Noyau - t.Repos - t.DPC - t.Interruption
	brut := [4]int64{t.Repos, t.Utilisateur, systeme, t.Interruption}
	for i, v := range brut {
		modes[i] = float64(max(v, 0)) * unite100ns
	}
	return modes, float64(max(t.DPC, 0)) * unite100ns
}

// machineGo : architecture au format d'uname (comme sous Linux).
func machineGo(goarch string) string {
	switch goarch {
	case "amd64":
		return "x86_64"
	case "arm64":
		return "aarch64"
	case "386":
		return "i686"
	}
	return goarch
}

// versionWindows : « release » d'uname (10.0.26100) et texte lisible du
// système (« Windows Server 2022 Standard 21H2 (26100.2033) »).
func versionWindows(majeure, mineure, build uint32, produit, affichee string, revision uint32) (release, texte string) {
	release = strconv.FormatUint(uint64(majeure), 10) + "." + strconv.FormatUint(uint64(mineure), 10) + "." + strconv.FormatUint(uint64(build), 10)
	// Windows 11 garde « Windows 10 » dans ProductName : corrigé d'après le
	// numéro de build (22000 et plus), comme le fait Microsoft.
	if build >= 22000 && strings.HasPrefix(produit, "Windows 10") {
		produit = "Windows 11" + strings.TrimPrefix(produit, "Windows 10")
	}
	texte = nettoyerTexte(produit, 80)
	if a := nettoyerTexte(affichee, 16); a != "" {
		texte += " " + a
	}
	texte += " (" + strconv.FormatUint(uint64(build), 10)
	if revision > 0 {
		texte += "." + strconv.FormatUint(uint64(revision), 10)
	}
	texte += ")"
	return release, strings.TrimSpace(texte)
}

// nettoyerTexte : texte venu du système (registre, nom d'interface ou de
// service) rendu sûr pour une étiquette : caractères de contrôle retirés,
// espaces réduits, longueur bornée.
func nettoyerTexte(s string, max int) string {
	var b strings.Builder
	espace := false
	for _, r := range s {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) || r == '�' {
			continue
		}
		if r == ' ' || r == '\t' {
			espace = b.Len() > 0
			continue
		}
		if espace {
			b.WriteByte(' ')
			espace = false
		}
		b.WriteRune(r)
		if b.Len() >= max {
			break
		}
	}
	out := b.String()
	for len(out) > max { // coupe sans casser un caractère
		r := []rune(out)
		out = string(r[:len(r)-1])
	}
	return out
}

// chaineUTF16 : chaîne Windows (UTF-16 terminée par 0) en Go.
func chaineUTF16(u []uint16) string {
	for i, c := range u {
		if c == 0 {
			u = u[:i]
			break
		}
	}
	return string(utf16.Decode(u))
}

// interfaceGardee : interface réseau à suivre. Écartées : interfaces
// « filtre » (copies créées par les pilotes : QoS, WFP…), boucle locale,
// interfaces absentes, et celles qui ne sont ni physiques ni actives
// (adaptateurs virtuels éteints, tunnels inutilisés).
func interfaceGardee(typ uint32, statut uint32, materielle, filtre bool) bool {
	const (
		typeBoucle   = 24 // IF_TYPE_SOFTWARE_LOOPBACK
		statutActif  = 1  // IfOperStatusUp
		statutAbsent = 6  // IfOperStatusNotPresent
	)
	if filtre || typ == typeBoucle || statut == statutAbsent {
		return false
	}
	return materielle || statut == statutActif
}

// Démarrage d'un service Windows (QUERY_SERVICE_CONFIG.StartType).
const (
	demarrageAuto      = 2 // SERVICE_AUTO_START
	demarrageManuel    = 3 // SERVICE_DEMAND_START
	demarrageDesactive = 4 // SERVICE_DISABLED
)

// modeDemarrage : valeur de l'étiquette start_mode (même vocabulaire que
// windows_exporter, connu des utilisateurs de Prometheus).
func modeDemarrage(typ uint32, differe, declencheur bool) string {
	switch typ {
	case 0, 1:
		return "boot"
	case demarrageAuto:
		switch {
		case declencheur:
			return "trigger"
		case differe:
			return "auto_delayed"
		}
		return "auto"
	case demarrageManuel:
		if declencheur {
			return "trigger"
		}
		return "manual"
	case demarrageDesactive:
		return "disabled"
	}
	return "unknown"
}

// etatService : état courant (SERVICE_STATUS.CurrentState) en texte.
func etatService(etat uint32) string {
	switch etat {
	case 1:
		return "stopped"
	case 2:
		return "start_pending"
	case 3:
		return "stop_pending"
	case 4:
		return "running"
	case 5:
		return "continue_pending"
	case 6:
		return "pause_pending"
	case 7:
		return "paused"
	}
	return "unknown"
}

// serviceWindows : un service lu dans la liste de Windows.
type serviceWindows struct {
	brut  string // nom exact (clé du registre)
	genre uint32 // type du service (SERVICE_STATUS_PROCESS.ServiceType)
	etat  uint32
}

// serviceParUtilisateur : bits de Windows qui disent « service par
// utilisateur » (modèle 0x40, instance d'une session 0x80).
const serviceParUtilisateur = 0xC0

// nomsServices : nom envoyé pour chaque service, vide s'il est ignoré. Les
// instances d'un service par utilisateur sont réunies sous leur modèle.
// D'autres services finissent pareil sans rien avoir à voir entre eux
// (« MSSQL$SQL_2019 », « MSSQL$SQL_2022 ») : si leur nom raccourci est déjà
// pris, ils gardent leur nom entier. Seuls, ils gardent le nom court d'avant
// (réglages et courbes déjà en place).
func nomsServices(l []serviceWindows) []string {
	noms := make([]string, len(l))
	porteurs := make(map[string]int, len(l)) // services sans lien entre eux, par nom court
	for i, s := range l {
		nom, ok := nomServiceValide(s.brut)
		if !ok {
			continue
		}
		noms[i] = nom
		if s.genre&serviceParUtilisateur == 0 || nom == s.brut {
			porteurs[nom]++
		}
	}
	vus := make(map[string]bool, len(l))
	for i, s := range l {
		if noms[i] == "" {
			continue
		}
		if s.genre&serviceParUtilisateur == 0 && noms[i] != s.brut && porteurs[noms[i]] > 1 {
			noms[i] = s.brut
		}
		if vus[noms[i]] {
			noms[i] = ""
			continue
		}
		vus[noms[i]] = true
	}
	return noms
}

// nomServiceValide : nom court d'un service (clé du registre) accepté comme
// étiquette ; les noms par utilisateur (« CDPUserSvc_1a2b3c ») sont ramenés
// à leur modèle, sinon chaque session créerait de nouvelles séries.
func nomServiceValide(nom string) (string, bool) {
	if nom == "" || len(nom) > 128 {
		return "", false
	}
	if i := strings.LastIndexByte(nom, '_'); i > 0 && i >= len(nom)-8 && hexa(nom[i+1:]) {
		nom = nom[:i]
	}
	for _, r := range nom {
		if r < 0x21 || r == 0x7f || r > 0x7e {
			return "", false
		}
	}
	return nom, true
}

func hexa(s string) bool {
	if len(s) < 4 {
		return false
	}
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return false
		}
	}
	return true
}

// maxPagesServices : pages de la liste des services lues au plus (256 Kio
// chacune, soit des dizaines de milliers de services).
const maxPagesServices = 32

// lirePages lit une liste rendue par morceaux : lire remplit le tampon à
// partir de reprise (qu'il avance) et rend le nombre d'éléments reçus ;
// encore : erreur qui veut dire « il en reste » ; traiter est appelé après
// chaque morceau, avant que le tampon serve au suivant.
//
// Windows ne donne pas plus de 256 Kio de services à la fois. L'ancien code
// agrandissait le tampon d'après pcbBytesNeeded, qui est ce qui RESTE et non
// le total : au-delà d'environ 1 500 services, la liste n'arrivait jamais
// (revue du 25/12).
func lirePages(lire func(reprise *uint32) (nombre uint32, err error), encore error, traiter func(nombre uint32)) error {
	var reprise uint32
	for range maxPagesServices {
		nombre, err := lire(&reprise)
		if err != nil && !errors.Is(err, encore) {
			return err
		}
		if err != nil && nombre == 0 {
			return err // rien reçu alors qu'il en reste : ne pas tourner en rond
		}
		traiter(nombre)
		if err == nil {
			return nil
		}
	}
	return nil // borne atteinte : ce qui est lu est gardé
}

// --- Antivirus et disque chiffré (SPEC § 399) -------------------------------------

// releveProtection : ce que Windows en dit. Tout se lit sans droits
// d'administrateur, rien n'est changé.
type releveProtection struct {
	// Centre : réponse du Centre de sécurité (0 bon, 1 pas surveillé, 2 à
	// revoir, 3 en pause) ; -1 : absent (Windows Server) ou arrêté. Lui seul
	// connaît les antivirus d'autres marques.
	Centre int
	// Defender : service WinDefend en marche ; TempsReelCoupe : sa protection
	// en temps réel est coupée par un réglage.
	Defender, TempsReelCoupe bool
	Signatures               int64 // dernière mise à jour des signatures (s) ; 0 : inconnue
	Chiffre                  int   // disque du système : 1 oui, 0 non, -1 inconnu
}

const (
	centreBon          = 0
	centrePasSurveille = 1
	centreAbsent       = -1
)

func (r releveProtection) ajouter(b *metrics.Batch) {
	if ok, connu := r.antivirus(); connu {
		b.Add("mirador_windows_antivirus_ok", bool01(ok))
	}
	// Signatures de Defender : sans intérêt s'il a laissé la place à un autre.
	if r.Defender && r.Signatures > 0 {
		b.Add("mirador_windows_antivirus_signatures_timestamp_seconds", float64(r.Signatures))
	}
	if r.Chiffre >= 0 {
		b.Add("mirador_windows_disque_chiffre", float64(r.Chiffre))
	}
}

// antivirus : un antivirus protège-t-il la machine ? connu faux : Windows ne
// le surveille pas, on ne dit rien.
func (r releveProtection) antivirus() (ok, connu bool) {
	if r.Centre == centreAbsent {
		return r.Defender && !r.TempsReelCoupe, true
	}
	return r.Centre == centreBon, r.Centre != centrePasSurveille
}

// dateFichier : date de Windows (8 octets, centaines de nanosecondes depuis
// 1601) en secondes Unix ; 0 si illisible.
func dateFichier(b []byte) int64 {
	if len(b) != 8 {
		return 0
	}
	const ecart = 11644473600 // secondes de 1601 à 1970
	s := binary.LittleEndian.Uint64(b)/10_000_000 - ecart
	if s == 0 || s > 1<<33 { // avant 1970 (le calcul fait le tour) ou en 2242
		return 0
	}
	return int64(s) // #nosec G115 -- borné juste au-dessus
}
