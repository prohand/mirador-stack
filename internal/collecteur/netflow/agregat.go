// SPDX-License-Identifier: GPL-3.0-or-later

package netflow

import (
	"net/netip"
	"sort"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"mirador-stack/internal/protocole"
)

// Agrégation par minute (SPEC § 146).
//
// Chaque flux est rangé dans la minute où il est REÇU (un long transfert
// est donc compté en entier à la minute où le pare-feu exporte son flux).
// Sens, vu depuis le LAN :
//   - source locale, destination publique : octets « envoyés » ;
//   - source publique, destination locale : octets « reçus » ;
//   - LAN ↔ LAN : ignoré (ce n'est pas la bande passante Internet ; le
//     compter doublerait aussi un échange entre deux VLAN vu deux fois) ;
//   - public ↔ public : ignoré (côté WAN après la traduction d'adresses,
//     déjà vu côté LAN ; ou IPv6 « globale » d'une machine du LAN, que le
//     format du résumé ne permet pas de ranger en « lan »).
// « Locale » = non publique au sens de protocole.AdressePublique (la même
// règle que le serveur applique à la réception).
//
// Mémoire bornée : au plus MaxEntrees entrées (adresses, paires, services)
// pour la minute en cours, tous exportateurs confondus ; au-delà, le flux
// est ignoré et compté (motif « plein »).

// MaxEntrees : entrées suivies par minute (~70 octets chacune : 1,4 Mio au
// plus, le double pendant l'agrandissement d'une table).
const MaxEntrees = 20000

// Motifs des flux ignorés (mesure mirador_collecteur_netflow_flux_ignores_total).
const (
	IgnoreLANLAN       = "lan_lan"
	IgnorePublicPublic = "public_public"
	IgnoreIncomplet    = "incomplet"
	IgnorePlein        = "plein"
)

// MotifsIgnores : tous les motifs (ordre d'affichage).
var MotifsIgnores = []string{IgnoreLANLAN, IgnorePublicPublic, IgnoreIncomplet, IgnorePlein}

// compte : octets reçus (arrivés dans le LAN) et envoyés (sortis).
type compte struct{ recu, envoye uint64 }

// paire : adresse publique et adresse du LAN qui ont échangé.
type paire struct{ pub, loc netip.Addr }

// service : protocole (0 autre, 1 tcp, 2 udp, 3 icmp) et port côté Internet.
type service struct {
	proto uint8
	port  uint16
}

var nomsProto = [...]string{"autre", "tcp", "udp", "icmp"}

// fenetre : une minute d'un exportateur.
type fenetre struct {
	lan      map[netip.Addr]compte
	internet map[netip.Addr]compte
	paires   map[paire]uint64
	services map[service]compte
}

func nouvelleFenetre() *fenetre {
	return &fenetre{lan: map[netip.Addr]compte{}, internet: map[netip.Addr]compte{},
		paires: map[paire]uint64{}, services: map[service]compte{}}
}

// Agregat : minute en cours de tous les exportateurs.
type Agregat struct {
	// Max : entrées suivies au plus (0 : MaxEntrees). Réglable dans les tests.
	Max int

	mu       sync.Mutex
	debut    int64               // début de la minute en cours (0 : rien encore)
	close    int64               // début de la plus récente minute close (0 : aucune)
	fenetres map[string]*fenetre // par exportateur (nom de l'équipement)
	entrees  int                 // entrées de la minute en cours

	// Mesures (lues par le collecteur de mesures, d'une autre goroutine).
	Comptes       atomic.Uint64 // flux comptés
	Ignores       [4]atomic.Uint64
	LignesPerdues atomic.Uint64 // lignes au-delà des 50 par genre
	Suivies       atomic.Int64  // entrées de la dernière minute close
}

// indice d'un motif d'ignorance dans Ignores.
func indiceIgnore(motif string) int {
	for i, m := range MotifsIgnores {
		if m == motif {
			return i
		}
	}
	return 0
}

// minute : début de la minute de t (secondes Unix, multiple de 60).
func minute(t time.Time) int64 {
	s := t.Unix()
	return s - s%protocole.DureeFenetreTrafic
}

// Ajouter range les flux d'un paquet de l'exportateur nom, reçu à t.
// Renvoie les résumés des minutes closes par ce paquet (le plus souvent
// aucun ; un par exportateur au changement de minute).
func (a *Agregat) Ajouter(nom string, flux []Flux, t time.Time) []protocole.TraficResume {
	a.mu.Lock()
	defer a.mu.Unlock()
	var clos []protocole.TraficResume
	m := minute(t)
	switch {
	case a.debut == 0:
		a.ouvrir(m)
	case m > a.debut:
		clos = a.clore()
		a.ouvrir(m)
	case m < a.debut-protocole.DureeFenetreTrafic:
		// Revue du 17/12 : horloge revenue en arrière de plus d'une minute
		// (corrigée par NTP). Avant, tous les paquets allaient dans la
		// minute en cours pendant tout le recul (une heure de trafic dans
		// une seule minute, et aucun résumé pendant ce temps). La minute en
		// cours est close (elle ne reçoit plus rien), et le compte repart
		// de la minute de l'heure du paquet.
		clos = a.clore()
		a.ouvrir(m)
	}
	// Heure qui recule d'une minute au plus (paquet lu juste avant le
	// changement de minute) : rangé dans la minute en cours.
	f := a.fenetres[nom]
	if f == nil {
		if a.fenetres == nil {
			a.fenetres = map[string]*fenetre{}
		}
		f = nouvelleFenetre()
		a.fenetres[nom] = f
	}
	for i := range flux {
		a.ajouterFlux(f, &flux[i])
	}
	return clos
}

// ouvrir : nouvelle minute en cours, celle qui commence à m.
//
// Revue du 16/12, SPEC § 230.3 : jamais la dernière minute close. Un
// paquet reçu juste avant la bascule (heure lue avant Clore) rouvrait la
// minute close : un second résumé pour (exportateur, début) partait, et le
// serveur le met À LA PLACE du premier (la minute close était perdue). Il
// va dans la minute suivante.
//
// Revue du 17/12 : une minute plus ancienne que la plus récente minute
// close vient d'une horloge revenue en arrière : le compte repart de m
// (avant, le paquet allait dans la minute qui suit la dernière close, et
// le trafic de tout le recul s'y ajoutait).
func (a *Agregat) ouvrir(m int64) {
	a.debut = m
	if a.close > 0 && m == a.close {
		a.debut = a.close + protocole.DureeFenetreTrafic
	}
}

// Clore : résumés des minutes finies à t (appelée régulièrement, pour
// qu'une minute parte même si plus rien n'arrive ensuite).
func (a *Agregat) Clore(t time.Time) []protocole.TraficResume {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.debut == 0 || minute(t) <= a.debut {
		return nil
	}
	clos := a.clore()
	a.debut = 0
	return clos
}

// Entrees : entrées suivies dans la minute en cours.
func (a *Agregat) Entrees() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.entrees
}

func (a *Agregat) max() int {
	if a.Max > 0 {
		return a.Max
	}
	return MaxEntrees
}

// ajouterFlux : un flux, rangé selon son sens (voir en tête du fichier).
func (a *Agregat) ajouterFlux(f *fenetre, x *Flux) {
	if !x.Src.IsValid() || !x.Dst.IsValid() || (x.Octets == 0 && x.OctetsRetour == 0) {
		a.Ignores[indiceIgnore(IgnoreIncomplet)].Add(1)
		return
	}
	srcPub, dstPub := protocole.AdressePublique(x.Src), protocole.AdressePublique(x.Dst)
	var loc, pub netip.Addr
	var c compte // vu depuis le LAN
	var port uint16
	switch {
	case !srcPub && !dstPub:
		a.Ignores[indiceIgnore(IgnoreLANLAN)].Add(1)
		return
	case srcPub && dstPub:
		a.Ignores[indiceIgnore(IgnorePublicPublic)].Add(1)
		return
	case !srcPub: // du LAN vers Internet
		loc, pub, c, port = x.Src, x.Dst, compte{recu: x.OctetsRetour, envoye: x.Octets}, x.PortDst
	default: // d'Internet vers le LAN
		loc, pub, c, port = x.Dst, x.Src, compte{recu: x.Octets, envoye: x.OctetsRetour}, x.PortSrc
	}
	// Compteur de 8 octets (v9) : borné avant toute addition.
	c = compte{recu: plafond(c.recu), envoye: plafond(c.envoye)}
	s := service{port: port}
	switch x.Proto {
	case 6:
		s.proto = 1
	case 17:
		s.proto = 2
	case 1, 58: // ICMP, ICMPv6 : pas de port
		s.proto, s.port = 3, 0
	default:
		s.port = 0
	}
	p := paire{pub: pub, loc: loc}
	// Place : contrôlée seulement près de la limite (4 entrées au plus par flux).
	if a.entrees+4 > a.max() {
		nouvelles := 0
		if _, ok := f.lan[loc]; !ok {
			nouvelles++
		}
		if _, ok := f.internet[pub]; !ok {
			nouvelles++
		}
		if _, ok := f.paires[p]; !ok {
			nouvelles++
		}
		if _, ok := f.services[s]; !ok {
			nouvelles++
		}
		if a.entrees+nouvelles > a.max() {
			a.Ignores[indiceIgnore(IgnorePlein)].Add(1)
			return
		}
	}
	a.entrees += ajouterCompte(f.lan, loc, c) + ajouterCompte(f.internet, pub, c) + ajouterCompte(f.services, s, c)
	if v, ok := f.paires[p]; ok {
		f.paires[p] = plafond(v + c.recu + c.envoye)
	} else {
		f.paires[p] = plafond(c.recu + c.envoye)
		a.entrees++
	}
	a.Comptes.Add(1)
}

// ajouterCompte : additionne c à m[k] ; 1 si l'entrée est nouvelle.
func ajouterCompte[K comparable](m map[K]compte, k K, c compte) int {
	v, ok := m[k]
	m[k] = compte{recu: plafond(v.recu + c.recu), envoye: plafond(v.envoye + c.envoye)}
	if ok {
		return 0
	}
	return 1
}

// plafond : au plus protocole.MaxOctetsTraficLigne (16 Tio dans la minute,
// borne du serveur) ; jamais de débordement (chaque terme y est borné, la
// somme de deux tient dans un uint64).
func plafond(v uint64) uint64 {
	return min(v, protocole.MaxOctetsTraficLigne)
}

// clore : résumés de la minute en cours (verrou tenu), puis remise à zéro.
// Nouvelles tables à chaque minute : la mémoire d'un pic est rendue.
func (a *Agregat) clore() []protocole.TraficResume {
	var out []protocole.TraficResume
	noms := make([]string, 0, len(a.fenetres))
	for n := range a.fenetres {
		noms = append(noms, n)
	}
	sort.Strings(noms)
	for _, n := range noms {
		if r, ok := a.resume(n, a.fenetres[n]); ok {
			out = append(out, r)
		}
	}
	a.Suivies.Store(int64(a.entrees))
	a.fenetres, a.entrees = nil, 0
	// Plus grande minute close (revue du 17/12 : après un recul de
	// l'horloge, les minutes closes suivantes sont plus anciennes ; la
	// plus récente reste celle à ne jamais rouvrir).
	a.close = max(a.close, a.debut)
	return out
}

// ligneTop : candidate au classement (clé gardée telle quelle jusqu'au bout).
type ligneTop[K comparable] struct {
	cle K
	c   compte
}

// top : les n plus grosses entrées (reçu + envoyé), les plus grosses
// d'abord ; nombre d'entrées laissées de côté. Coût : un passage, une
// insertion dans une liste de n au plus (pas de copie de toute la table).
func top[K comparable](m map[K]compte, n int, avant func(a, b K) bool) ([]ligneTop[K], int) {
	garde := make([]ligneTop[K], 0, min(n, len(m)))
	plusGrand := func(x, y ligneTop[K]) bool {
		tx, ty := x.c.recu+x.c.envoye, y.c.recu+y.c.envoye
		if tx != ty {
			return tx > ty
		}
		return avant(x.cle, y.cle) // égalité : ordre stable (essais, lecture)
	}
	for k, c := range m {
		l := ligneTop[K]{k, c}
		if len(garde) == n && !plusGrand(l, garde[n-1]) {
			continue
		}
		i := sort.Search(len(garde), func(i int) bool { return plusGrand(l, garde[i]) })
		if len(garde) < n {
			garde = append(garde, l)
		}
		copy(garde[i+1:], garde[i:len(garde)-1])
		garde[i] = l
	}
	return garde, len(m) - len(garde)
}

func adresseAvant(a, b netip.Addr) bool { return a.Less(b) }

func serviceAvant(a, b service) bool {
	if a.proto != b.proto {
		return a.proto < b.proto
	}
	return a.port < b.port
}

// resume : la minute d'un exportateur, au format du serveur.
func (a *Agregat) resume(nom string, f *fenetre) (protocole.TraficResume, bool) {
	r := protocole.TraficResume{Debut: a.debut, Duree: protocole.DureeFenetreTrafic, Exportateur: nom}
	if len(f.lan) == 0 {
		return r, false // rien de compté (flux tous ignorés)
	}
	n := protocole.MaxLignesTraficGenre
	lan, p1 := top(f.lan, n, adresseAvant)
	inter, p2 := top(f.internet, n, adresseAvant)
	serv, p3 := top(f.services, n, serviceAvant)
	a.LignesPerdues.Add(uint64(p1 + p2 + p3)) // #nosec G115 -- nombres de lignes écartées, jamais négatifs
	r.Lignes = make([]protocole.TraficLigne, 0, len(lan)+len(inter)+len(serv))
	for _, l := range lan {
		r.Lignes = append(r.Lignes, protocole.TraficLigne{Genre: protocole.TraficLAN, Cle: l.cle.String(), Recu: l.c.recu, Envoye: l.c.envoye})
	}
	// Adresse du LAN qui a le plus échangé avec chaque adresse publique
	// gardée (un passage sur les paires).
	type meilleur struct {
		loc netip.Addr
		n   uint64
	}
	gardees := make(map[netip.Addr]meilleur, len(inter))
	for _, l := range inter {
		gardees[l.cle] = meilleur{}
	}
	for p, v := range f.paires {
		if m, ok := gardees[p.pub]; ok && (v > m.n || v == m.n && (!m.loc.IsValid() || p.loc.Less(m.loc))) {
			gardees[p.pub] = meilleur{p.loc, v}
		}
	}
	for _, l := range inter {
		ligne := protocole.TraficLigne{Genre: protocole.TraficInternet, Cle: l.cle.String(), Recu: l.c.recu, Envoye: l.c.envoye}
		if m := gardees[l.cle]; m.loc.IsValid() {
			ligne.Local = m.loc.String()
		}
		r.Lignes = append(r.Lignes, ligne)
	}
	for _, l := range serv {
		r.Lignes = append(r.Lignes, protocole.TraficLigne{Genre: protocole.TraficService,
			Cle: nomsProto[l.cle.proto] + "/" + strconv.Itoa(int(l.cle.port)), Recu: l.c.recu, Envoye: l.c.envoye})
	}
	return r, true
}
