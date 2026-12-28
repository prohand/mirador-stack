// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"cmp"
	"context"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Page « Taille des VM » (SPEC § 492) : ce qui est donné à chaque VM ou
// conteneur système, comparé à ce qui lui sert vraiment sur 30 jours. Tout
// vient de mesures déjà gardées ; mirador ne change rien, il propose.
//
// Mémoire d'une VM : vue de l'hôte, elle compte aussi le cache et ne redescend
// jamais. Seule la mesure de l'agent installé dedans dit ce qui sert ; sans
// agent, la page ne se prononce pas. Un conteneur système (LXC) est bien
// mesuré par l'hôte.

const (
	cheminTailleVM  = "/vm-sizing"
	joursTailleVM   = 30
	pasTailleVM     = 30 * time.Minute // moyennes d'une demi-heure
	joursMinTailleV = 7                // moins : trop tôt pour conseiller
	gardeTailleVM   = time.Hour
	gio             = float64(1 << 30)

	partCPUPetit = 0.85 // 5 % du temps au-dessus : trop petit
	partMemPetit = 0.90
	margeCPU     = 0.70 // le pic doit tenir dans 70 % des cœurs conseillés
	margeMem     = 0.80
)

// usageVM : part utilisée (0 à 1) sur la période. N : demi-heures mesurées.
type usageVM struct {
	Haut, Pic float64 // 95 % du temps en dessous ; plus forte demi-heure
	N         int
}

func (u usageVM) assez() bool { return u.N >= joursMinTailleV*24*2 }

func usageDe(vs []float64) (u usageVM) {
	l := make([]float64, 0, len(vs))
	for _, v := range vs {
		if !math.IsNaN(v) && !math.IsInf(v, 0) && v >= 0 {
			l = append(l, v)
		}
	}
	if u.N = len(l); u.N == 0 {
		return u
	}
	slices.Sort(l)
	u.Haut, u.Pic = l[min(len(l)-1, len(l)*95/100)], l[len(l)-1]
	return u
}

type usagesVM struct{ cpu, mem map[string]usageVM } // « hôte\0id »

type cacheTailleVM struct {
	mu     sync.Mutex
	v      usagesVM
	expire time.Time
}

type ligneTailleVM struct {
	Hote, ID, Nom, Machine, Plateforme string
	LXC                                bool
	Coeurs, MemMax                     float64
	CPU, Mem                           usageVM
	// Verdicts : petit, grand, ok, tot (trop tôt), agent (pas d'agent
	// dedans), "" (pas mesuré).
	EtatCPU, EtatMem     string
	CoeursMieux          int
	MemMieux             float64 // octets
	CommandeCPU          string
	CommandeMem          string
	CPUPct, MemPct       int // de la plus forte demi-heure
	CPUHautPct, MemHautP int
}

func (l ligneTailleVM) Petit() bool { return l.EtatCPU == "petit" || l.EtatMem == "petit" }
func (l ligneTailleVM) Grand() bool { return l.EtatCPU == "grand" || l.EtatMem == "grand" }

// gain : mémoire à récupérer.
func (l ligneTailleVM) gain() float64 {
	if l.EtatMem != "grand" {
		return 0
	}
	return l.MemMax - l.MemMieux
}

// Etat : pour la pastille et le tri.
func (l ligneTailleVM) Etat() string {
	switch {
	case l.Petit():
		return "petit"
	case l.Grand():
		return "grand"
	case l.EtatCPU == "ok" || l.EtatMem == "ok":
		return "ok"
	}
	return "inconnu"
}

type hoteTailleVM struct {
	Nom                string
	N                  int
	Mem, MemDonnee     float64 // octets ; Mem à 0 : inconnue
	Coeurs, CoeursDonn float64
	Recuperable        float64
}

func (h hoteTailleVM) Part() int {
	if h.Mem <= 0 {
		return 0
	}
	return int(math.Round(100 * h.MemDonnee / h.Mem))
}

type vueTailleVM struct {
	Lignes         []ligneTailleVM
	Hotes          []hoteTailleVM
	Petits, Grands int
	Recuperable    float64
	SansAgent      int
	Tot            int
	Arretees       int
	Proxmox        bool
	Incomplet      bool
}

// memMieux : mémoire conseillée, arrondie à une taille qu'on donne vraiment.
func memMieux(pic float64) float64 {
	v := pic / margeMem / gio
	pas := 0.5
	switch {
	case v > 16:
		pas = 4
	case v > 4:
		pas = 1
	}
	return max(math.Ceil(v/pas)*pas, 0.5) * gio
}

// juger : verdicts et tailles conseillées. Une baisse n'est conseillée que si
// elle en vaut la peine : un cœur ou un gibioctet au moins, et un quart.
func (l *ligneTailleVM) juger() {
	if l.Coeurs > 0 && l.CPU.N > 0 {
		mieux := int(max(math.Ceil(l.CPU.Pic*l.Coeurs/margeCPU), 1))
		switch gain := l.Coeurs - float64(mieux); {
		case !l.CPU.assez():
			l.EtatCPU = "tot"
		case l.CPU.Haut > partCPUPetit:
			l.EtatCPU, l.CoeursMieux = "petit", int(l.Coeurs)+max(int(l.Coeurs)/2, 1)
		case gain >= 1 && gain >= l.Coeurs/4:
			l.EtatCPU, l.CoeursMieux = "grand", mieux
		default:
			l.EtatCPU = "ok"
		}
	}
	if l.MemMax > 0 {
		mieux := memMieux(l.Mem.Pic * l.MemMax)
		switch gain := l.MemMax - mieux; {
		case l.Mem.N == 0 && !l.LXC && l.Machine == "":
			l.EtatMem = "agent"
		case l.Mem.N == 0:
		case !l.Mem.assez():
			l.EtatMem = "tot"
		case l.Mem.Haut > partMemPetit:
			l.EtatMem, l.MemMieux = "petit", max(memMieux(l.Mem.Pic*l.MemMax), l.MemMax+0.5*gio)
		case gain >= gio && gain >= l.MemMax/4:
			l.EtatMem, l.MemMieux = "grand", mieux
		default:
			l.EtatMem = "ok"
		}
	}
	pct := func(v float64) int { return int(math.Round(100 * min(v, 1))) }
	l.CPUPct, l.MemPct, l.CPUHautPct, l.MemHautP = pct(l.CPU.Pic), pct(l.Mem.Pic), pct(l.CPU.Haut), pct(l.Mem.Haut)
	if n, err := strconv.Atoi(l.ID); err != nil || n <= 0 || l.Plateforme != "Proxmox" {
		return
	}
	outil, coeurs := "qm set "+l.ID, " --sockets 1 --cores "
	if l.LXC {
		outil, coeurs = "pct set "+l.ID, " --cores "
	}
	if l.CoeursMieux > 0 {
		l.CommandeCPU = outil + coeurs + strconv.Itoa(l.CoeursMieux)
	}
	if l.MemMieux > 0 {
		l.CommandeMem = outil + " --memory " + strconv.Itoa(int(l.MemMieux/(1<<20)))
	}
}

// lireUsagesVM : usage de chaque invité sur 30 jours. Une courbe par mesure
// et par hôte (1 441 points par invité), gardée une heure : ces chiffres
// bougent lentement.
func (c *Console) lireUsagesVM(ctx context.Context, h *hebergement, t time.Time) usagesVM {
	c.tailleVM.mu.Lock()
	defer c.tailleVM.mu.Unlock() // un seul calcul à la fois
	if t.Before(c.tailleVM.expire) && t.After(c.tailleVM.expire.Add(-2*gardeTailleVM)) {
		return c.tailleVM.v
	}
	u := usagesVM{cpu: map[string]usageVM{}, mem: map[string]usageVM{}}
	complet := true
	lire := func(expr string, poser func(instance, id string, u usageVM)) {
		cs, _, err := c.lecteur.Plage(ctx, expr, t.Add(-joursTailleVM*unJour), t, pasTailleVM)
		if err != nil {
			c.lectureRatee(ctx, "taille des VM", err)
			complet = false
			return
		}
		for _, cb := range cs {
			poser(cb.Etiquettes.Get("instance"), cb.Etiquettes.Get("id"), usageDe(cb.V))
		}
	}
	dans := func(m map[string]usageVM) func(string, string, usageVM) {
		return func(instance, id string, x usageVM) { m[instance+"\x00"+id] = x }
	}
	parMachine := map[string][]string{} // machine du parc → invités
	for _, nom := range h.ordre {
		filtre, plateformes := `{instance=`+strconv.Quote(nom)+`}`, map[bool]bool{}
		for _, i := range h.hotes[nom].invites {
			if !i.enMarche {
				continue
			}
			plateformes[i.plateforme == "Proxmox"] = true
			if i.machine != "" && i.genre != "lxc" {
				parMachine[i.machine] = append(parMachine[i.machine], nom+"\x00"+i.id)
			}
		}
		if plateformes[true] {
			lire(`max by (instance, id) (rate(mirador_pve_invite_cpu_secondes_total`+filtre+`[30m])) / max by (instance, id) (mirador_pve_invite_coeurs`+filtre+`)`, dans(u.cpu))
			lire(`max by (instance, id) (avg_over_time(mirador_pve_invite_memoire_octets{type="lxc", instance=`+strconv.Quote(nom)+`}[30m])) / max by (instance, id) (mirador_pve_invite_memoire_max_octets`+filtre+`)`, dans(u.mem))
		}
		if plateformes[false] {
			lire(`max by (instance, id) (avg_over_time(mirador_invite_cpu_ratio`+filtre+`[30m]))`, dans(u.cpu))
		}
	}
	// Machines du parc qui tournent dans une VM : mémoire vue de dedans.
	noms := make([]string, 0, len(parMachine))
	for m := range parMachine {
		noms = append(noms, regexp.QuoteMeta(m))
	}
	slices.Sort(noms)
	for lot := range slices.Chunk(noms, 100) {
		f := `{instance=~` + strconv.Quote(strings.Join(lot, "|")) + `}`
		lire(`1 - max by (instance) (avg_over_time(node_memory_MemAvailable_bytes`+f+`[30m])) / max by (instance) (node_memory_MemTotal_bytes`+f+`)`,
			func(instance, _ string, x usageVM) {
				for _, cle := range parMachine[instance] {
					u.mem[cle] = x
				}
			})
	}
	if complet {
		c.tailleVM.v, c.tailleVM.expire = u, t.Add(gardeTailleVM)
	}
	return u
}

func (c *Console) pageTailleVM(q *req) {
	ctx, lectures := suivreLectures(q.r.Context())
	q.r = q.r.WithContext(ctx)
	var v vueTailleVM
	if ms, err := c.machines(ctx); err != nil {
		c.lectureRatee(ctx, "taille des VM : machines", err)
	} else if c.lecteur != nil {
		c.remplirTailleVM(q, &v, c.construireHebergement(ctx, q, "", ms))
	}
	v.Incomplet = lectures.ratee.Load()
	c.rendre(q, "taille-vm", "Taille des VM", "machines", v)
}

func (c *Console) remplirTailleVM(q *req, v *vueTailleVM, h *hebergement) {
	ctx := q.r.Context()
	if !slices.ContainsFunc(h.ordre, func(n string) bool { return len(h.hotes[n].invites) > 0 }) {
		return
	}
	u := c.lireUsagesVM(ctx, h, q.t)
	hotes := map[string]*hoteTailleVM{}
	for _, nom := range h.ordre {
		for _, i := range h.hotes[nom].invites {
			if !i.enMarche {
				v.Arretees++
				continue
			}
			x := hotes[nom]
			if x == nil {
				x = &hoteTailleVM{Nom: nom}
				hotes[nom] = x
			}
			cle := nom + "\x00" + i.id
			l := ligneTailleVM{Hote: nom, ID: i.id, Nom: cmp.Or(i.nom, i.id), Machine: i.machine, Plateforme: i.plateforme, LXC: i.genre == "lxc",
				Coeurs: i.coeurs, MemMax: i.memMax, CPU: u.cpu[cle], Mem: u.mem[cle]}
			l.juger()
			x.N++
			x.MemDonnee += l.MemMax
			x.CoeursDonn += l.Coeurs
			x.Recuperable += l.gain()
			if l.Petit() {
				v.Petits++
			}
			if l.Grand() {
				v.Grands++
			}
			v.SansAgent += b2i(l.EtatMem == "agent")
			v.Tot += b2i(l.EtatCPU == "tot" || l.EtatMem == "tot")
			v.Proxmox = v.Proxmox || l.CommandeCPU != "" || l.CommandeMem != ""
			v.Lignes = append(v.Lignes, l)
		}
	}
	c.lireEchantillons(ctx, q.t, `max by (instance) (last_over_time(node_memory_MemTotal_bytes[2h]))`, func(e map[string]string, x float64) {
		if h := hotes[e["instance"]]; h != nil {
			h.Mem = x
		}
	})
	c.lireEchantillons(ctx, q.t, `count by (instance) (node_cpu_seconds_total{mode="idle"})`, func(e map[string]string, x float64) {
		if h := hotes[e["instance"]]; h != nil {
			h.Coeurs = x
		}
	})
	for _, nom := range h.ordre {
		if x := hotes[nom]; x != nil {
			v.Hotes = append(v.Hotes, *x)
			v.Recuperable += x.Recuperable
		}
	}
	rang := map[string]int{"petit": 0, "grand": 1, "ok": 2, "inconnu": 3}
	slices.SortStableFunc(v.Lignes, func(a, b ligneTailleVM) int {
		return cmp.Or(cmp.Compare(rang[a.Etat()], rang[b.Etat()]), cmp.Compare(b.gain(), a.gain()), comparerNaturel(a.Nom, b.Nom))
	})
}
