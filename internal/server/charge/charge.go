// SPDX-License-Identifier: GPL-3.0-or-later

// Package charge compte le temps de calcul du serveur par partie (retour du
// 26/11 : 4,9 % d'un cœur en moyenne pour un objectif de 5 %, sans savoir
// qui consomme). Des compteurs simples, sans outil de profilage exposé :
// temps passé dans chaque partie (horloge murale, proche du CPU pour ces
// traitements sans attente), temps CPU réel du processus (getrusage) et
// part du ramasse-miettes (runtime/metrics). Coût : deux lectures d'horloge
// par requête traitée.
package charge

import (
	"os"
	"path/filepath"
	"runtime/metrics"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
)

// Partie : un morceau du serveur dont on compte le temps.
type Partie int

// Parties comptées.
const (
	Mesures   Partie = iota // réception des métriques (agents, collecteurs, Telegraf)
	Logs                    // réception des logs
	Interface               // pages de l'interface (hors flux en direct)
	Fond                    // tâches de fond : agrégation, métriques internes
	nbParties
)

// Noms : étiquette « partie » des séries, dans l'ordre des constantes.
var Noms = [nbParties]string{"mesures", "logs", "interface", "fond"}

var cumuls [nbParties]atomic.Int64

// Noter ajoute le temps écoulé depuis debut à la partie p :
// defer charge.Noter(charge.Mesures, time.Now()).
func Noter(p Partie, debut time.Time) {
	if p >= 0 && p < nbParties {
		cumuls[p].Add(int64(time.Since(debut)))
	}
}

// Cumul : temps total passé dans la partie p depuis le démarrage.
func Cumul(p Partie) time.Duration { return time.Duration(cumuls[p].Load()) }

// CPUProcessus : temps CPU (utilisateur + système) du processus.
func CPUProcessus() time.Duration {
	var ru syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &ru); err != nil {
		return 0
	}
	return time.Duration(ru.Utime.Nano() + ru.Stime.Nano())
}

const metriqueGC = "/cpu/classes/gc/total:cpu-seconds"

// CPUGC : temps CPU estimé du ramasse-miettes (runtime/metrics).
func CPUGC() time.Duration {
	s := []metrics.Sample{{Name: metriqueGC}}
	metrics.Read(s)
	if s[0].Value.Kind() != metrics.KindFloat64 {
		return 0
	}
	return time.Duration(s[0].Value.Float64() * float64(time.Second))
}

// MemoireGo : état du ramasse-miettes (SPEC § 237). Le 18/12, il prenait
// 2,8 % d'un cœur sur le VPS sans qu'on sache pourquoi : ces chiffres disent
// combien de mémoire reste vivante, quelle marge Go laisse avant le
// prochain nettoyage, et si c'est le plafond GOMEMLIMIT qui la réduit.
type MemoireGo struct {
	Vivant   uint64  // tas vivant après le dernier nettoyage, octets
	Objectif uint64  // taille du tas qui déclenche le prochain nettoyage, octets
	Plafond  uint64  // GOMEMLIMIT, octets (très grand si absent)
	GOGC     uint64  // pourcentage GOGC (100 par défaut)
	Passages uint64  // nombre de nettoyages depuis le démarrage
	Alloue   float64 // octets alloués depuis le démarrage
}

// LireMemoireGo lit l'état du ramasse-miettes (runtime/metrics, sans arrêt
// du programme ; quelques microsecondes).
func LireMemoireGo() MemoireGo {
	s := []metrics.Sample{
		{Name: "/gc/heap/live:bytes"},
		{Name: "/gc/heap/goal:bytes"},
		{Name: "/gc/gomemlimit:bytes"},
		{Name: "/gc/gogc:percent"},
		{Name: "/gc/cycles/total:gc-cycles"},
		{Name: "/gc/heap/allocs:bytes"},
	}
	metrics.Read(s)
	u := func(i int) uint64 {
		if s[i].Value.Kind() != metrics.KindUint64 {
			return 0
		}
		return s[i].Value.Uint64()
	}
	return MemoireGo{Vivant: u(0), Objectif: u(1), Plafond: u(2), GOGC: u(3), Passages: u(4), Alloue: float64(u(5))}
}

// PlafondDecide : vrai si GOMEMLIMIT réduit la marge (le nettoyage suivant
// arrive avant ce que GOGC seul permettrait, à 3 % près).
func (m MemoireGo) PlafondDecide() bool {
	if m.Vivant == 0 || m.GOGC == 0 {
		return false
	}
	selonGOGC := float64(m.Vivant) * (1 + float64(m.GOGC)/100)
	return float64(m.Objectif) < 0.97*selonGOGC
}

// --- Limite mémoire du conteneur (SPEC § 239) ---------------------------------
// Le 18/12, avec GOMEMLIMIT à 260 Mio sous mem_limit 300m, le noyau a tué
// mirador-server : anon-rss 257 Mio (Go) + file-rss 52 Mio (fichiers de la
// base de mesures projetés en mémoire) = 309 Mio. GOMEMLIMIT ne compte que
// la mémoire de Go : il faut laisser de la place sous la limite du
// conteneur pour le reste.

// MargeConteneur : place à laisser entre GOMEMLIMIT et la limite du
// conteneur (52 Mio de fichiers mesurés le 18/12, plus une marge).
const MargeConteneur = 64 << 20

// fichiersLimite : limite mémoire du cgroup, v2 puis v1.
var fichiersLimite = []string{"/sys/fs/cgroup/memory.max", "/sys/fs/cgroup/memory/memory.limit_in_bytes"}

// LimiteConteneur : limite mémoire du conteneur (cgroup), en octets ; 0 si
// aucune (« max », valeur immense, fichier absent hors conteneur).
func LimiteConteneur() int64 {
	for _, f := range fichiersLimite {
		b, err := os.ReadFile(f) // #nosec G304 -- chemins fixes du noyau
		if err != nil {
			continue
		}
		v, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
		if err != nil || v <= 0 || v >= 1<<50 {
			return 0 // « max » ou pas de limite (v1 : nombre immense)
		}
		return v
	}
	return 0
}

// MemoireConteneur : mémoire comptée par le noyau pour le conteneur (cgroup v2).
type MemoireConteneur struct {
	Utilisee   int64 // tout, fichiers gardés en mémoire compris
	Fichiers   int64 // fichiers que le noyau peut reprendre
	Relectures int64 // octets de fichiers relus du disque faute de place, depuis le démarrage
}

// dossierCgroup : dossier du conteneur, vu de l'intérieur.
var dossierCgroup = "/sys/fs/cgroup"

// LireMemoireConteneur : faux hors conteneur ou avec l'ancien cgroup v1.
func LireMemoireConteneur() (m MemoireConteneur, ok bool) {
	b, err := os.ReadFile(filepath.Join(dossierCgroup, "memory.current")) // #nosec G304 -- chemin fixe du noyau
	if err != nil {
		return m, false
	}
	if m.Utilisee, err = strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64); err != nil || m.Utilisee <= 0 {
		return m, false
	}
	if b, err = os.ReadFile(filepath.Join(dossierCgroup, "memory.stat")); err != nil { // #nosec G304 -- chemin fixe du noyau
		return m, false
	}
	for _, l := range strings.Split(string(b), "\n") {
		nom, valeur, _ := strings.Cut(l, " ")
		v, err := strconv.ParseInt(valeur, 10, 64)
		if err != nil {
			continue
		}
		switch nom {
		case "active_file", "inactive_file":
			m.Fichiers += v
		case "workingset_refault_file": // en pages
			m.Relectures = v * int64(os.Getpagesize())
		}
	}
	return m, true
}

// PlafondConseille : GOMEMLIMIT le plus haut sans risque sous la limite
// du conteneur, arrondi à 10 Mio en dessous ; 0 si pas de limite.
// 300 Mio → 230 Mio.
func PlafondConseille(limite int64) int64 {
	if limite <= 0 {
		return 0
	}
	const pas = 10 << 20
	return max(pas, (limite-MargeConteneur)/pas*pas)
}
