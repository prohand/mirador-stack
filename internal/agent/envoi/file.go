// SPDX-License-Identifier: GPL-3.0-or-later

// Package envoi gère la file d'attente des lots et leur envoi en HTTPS.
//
// Règles (SPEC.md § 6.3, § 100) :
//   - la file est en mémoire et bornée en octets ;
//   - pleine, elle écrit ses lots les plus anciens dans le tampon disque
//     (s'il est activé, borné lui aussi) ; sans lui, ou au-delà, elle les
//     jette (et les compte) ;
//   - rien n'est écrit sur disque tant que les envois réussissent ;
//   - avec un âge maximal (métriques), un lot trop vieux pour le serveur est
//     jeté sans être envoyé (revue du 29/11, A1).
package envoi

import (
	"bytes"
	"sync"
	"time"
)

// AgeMaxMetriques : au-delà, un lot de métriques est jeté sans envoi. Le
// serveur écarte les points de plus de 24 h (en répondant 204, comme si de
// rien n'était) : après 3 jours de coupure, l'agent passait ~2 h à envoyer
// des points jetés à l'arrivée (revue du 29/11, A1). 10 min de marge pour
// l'envoi et un petit décalage d'horloge.
const AgeMaxMetriques = 23*time.Hour + 50*time.Minute

// lotMem : un lot en mémoire et l'heure de sa mise en file (ms depuis 1970,
// donnée par File.heure).
type lotMem struct {
	b     []byte
	quand int64
}

// enVol : le lot rendu par Premier ou Dernier, en cours d'envoi. S'il est
// déplacé sur disque pendant l'envoi, son numéro de fichier est retenu pour
// que Retirer le supprime (revue du 29/11, A2 : il était renvoyé).
type enVol struct {
	b      []byte // lot rendu (comparé par adresse)
	disque bool   // le lot est sur disque (lu depuis, ou déplacé pendant l'envoi)
	num    uint64 // son numéro de fichier
}

// File est une file FIFO de lots (octets déjà compressés), bornée en taille.
type File struct {
	mu     sync.Mutex
	lots   []lotMem
	taille int // somme des longueurs des lots en attente
	max    int
	jetes  uint64 // lots jetés depuis le démarrage (place, disque refusé)
	signal chan struct{}
	libres [][]byte // tampons rendus après envoi, réutilisés par Prendre
	// preneur : Prendre a déjà été appelée. Seule une file dont on prend
	// des tampons en garde (métriques) : les files de logs n'en prennent
	// jamais, garder les leurs ne servirait à rien (revue du 16/12).
	preneur bool
	// Tampon disque (SPEC § 100) : nil = désactivé.
	disque *Debord
	// disqueSuspendu : token refusé depuis longtemps (revue du 29/11, A6) :
	// plus d'écriture sur disque (usure d'une carte SD pour des lots que le
	// serveur refusera) ; les lots qui débordent sont jetés.
	disqueSuspendu bool
	vol            enVol
	// Âge maximal d'un lot (0 : sans limite) et lots jetés pour leur âge.
	ageMax  time.Duration
	perimes uint64
	// maintenant : horloge (remplacée dans les tests).
	maintenant func() time.Time
	// origine : premier appel de heure. ecoule : temps passé depuis (nil :
	// horloge monotone ; remplacé dans les tests).
	origine time.Time
	ecoule  func(time.Time) time.Duration
}

// heure : l'heure de la machine au premier appel, avancée par l'horloge
// monotone. Elle ne saute jamais : si l'heure de la machine bondit d'un jour
// ou plus (panne d'horloge, NTP), les lots en attente ne paraissent pas
// vieux d'un coup. Avant, tout le tampon était effacé (SPEC § 625). Verrou pris.
func (f *File) heure() time.Time {
	t := f.maintenant()
	if f.origine.IsZero() {
		f.origine = t
	}
	if f.ecoule != nil {
		return f.origine.Add(f.ecoule(t))
	}
	return f.origine.Add(t.Sub(f.origine))
}

// NewFile crée une file bornée à max octets.
func NewFile(max int) *File {
	return &File{max: max, signal: make(chan struct{}, 1), maintenant: time.Now}
}

// LimiterAge : les lots plus vieux que age (depuis leur mise en file) sont
// jetés sans être envoyés, et comptés (Perimes). 0 : sans limite.
func (f *File) LimiterAge(age time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ageMax = age
}

// AvecDisque : les lots qui débordent de la mémoire vont sur disque. Les
// lots déjà sur disque (avant un redémarrage) partiront en premier.
func (f *File) AvecDisque(d *Debord) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.disque = d
	if d != nil && len(d.fichiers) > 0 {
		select {
		case f.signal <- struct{}{}:
		default:
		}
	}
}

// suspendreDisque : voir disqueSuspendu (appelé par l'expéditeur).
func (f *File) suspendreDisque(oui bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.disqueSuspendu = oui
}

// versDisque écrit un lot sur disque, ou le jette (compté) sans tampon
// disque, s'il est suspendu ou si l'écriture échoue. Si c'est le lot en
// cours d'envoi, son numéro de fichier est retenu. Renvoie vrai si le lot
// est bien sur disque. Verrou pris.
func (f *File) versDisque(l lotMem) bool {
	if f.disque == nil || f.disqueSuspendu {
		f.jetes++
		return false
	}
	f.disque.decalage = f.maintenant().Round(0).Sub(f.heure().Round(0))
	num, n, err := f.disque.ecrire(l.b, l.quand)
	f.jetes += n
	if err == nil && memeLot(l.b, f.vol.b) && !f.vol.disque {
		f.vol.disque, f.vol.num = true, num
	}
	return err == nil
}

// Sauver : à l'arrêt de l'agent, les lots encore en mémoire (serveur
// injoignable) vont sur disque ; ils partiront au prochain démarrage.
// À appeler une fois l'expéditeur arrêté.
//
// Renvoie le nombre de lots retirés de la mémoire sans être écrits
// (écriture refusée : disque plein, carte SD en lecture seule…) : ils sont
// perdus (revue du 17/12 : avant, ils n'étaient comptés nulle part dans le
// bilan d'arrêt). Sans tampon disque (ou suspendu), rien n'est retiré :
// les lots restent comptés par Etat, et Sauver renvoie 0.
func (f *File) Sauver() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.disque == nil || f.disqueSuspendu {
		return 0
	}
	perdus := 0
	for _, l := range f.lots {
		if !f.versDisque(l) {
			perdus++
		}
	}
	f.lots, f.taille = nil, 0
	return perdus
}

// QuotaDisque : taille permise du tampon disque (0 sans tampon disque),
// envoyée au serveur pour le calcul d'autonomie (revue du 29/11, A1).
func (f *File) QuotaDisque() int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.disque == nil {
		return 0
	}
	return f.disque.Max
}

// OctetsDisque : octets en attente sur disque (0 sans tampon disque).
func (f *File) OctetsDisque() int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.disque == nil {
		return 0
	}
	return f.disque.Octets()
}

// LotsDisque : lots en attente sur disque (0 sans tampon disque).
func (f *File) LotsDisque() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.disque == nil {
		return 0
	}
	return f.disque.Lots()
}

// Perimes : lots jetés sans envoi parce que trop vieux (LimiterAge).
func (f *File) Perimes() uint64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.perimes
}

// Ajouter met un lot en fin de file. Si la place manque, les plus anciens sont
// jetés. Un lot plus gros que toute la file est refusé (renvoie false).
func (f *File) Ajouter(lot []byte) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(lot) > f.max {
		f.jetes++
		return false
	}
	// Lot gardé à sa taille réelle (relecture du 21/11 : l'encodeur rend un
	// tableau prévu pour le pire cas, ~5 fois plus grand que le lot
	// compressé ; la file comptait le lot mais gardait tout le tableau).
	if cap(lot) > len(lot)+len(lot)/4 {
		lot = bytes.Clone(lot)
	}
	for f.taille+len(lot) > f.max && len(f.lots) > 0 {
		// Débordement sur disque (SPEC § 100) ; jeté sans disque ou s'il
		// refuse. Pas de recyclage ici : l'expéditeur est peut-être en
		// train d'envoyer ce lot. Le ramasse-miettes le libérera après.
		f.taille -= len(f.lots[0].b)
		f.versDisque(f.lots[0])
		f.lots[0] = lotMem{}
		f.lots = f.lots[1:]
	}
	f.lots = append(f.lots, lotMem{b: lot, quand: f.heure().UnixMilli()})
	f.taille += len(lot)
	select {
	case f.signal <- struct{}{}:
	default:
	}
	return true
}

// purger jette (et compte) les lots trop vieux, en tête du disque puis de
// la mémoire (les lots y sont rangés du plus ancien au plus récent).
// Verrou pris.
func (f *File) purger() {
	if f.ageMax <= 0 {
		return
	}
	limite := f.heure().Add(-f.ageMax).UnixMilli()
	if f.disque != nil {
		for len(f.disque.fichiers) > 0 && f.disque.fichiers[0].quand < limite {
			f.disque.retirerPremier()
			f.perimes++
		}
	}
	for len(f.lots) > 0 && f.lots[0].quand < limite {
		f.taille -= len(f.lots[0].b)
		f.lots[0] = lotMem{}
		f.lots = f.lots[1:]
		f.perimes++
	}
}

// Premier renvoie le plus ancien lot sans le retirer (nil si la file est
// vide) : d'abord ceux du disque (plus anciens que ceux en mémoire). Les
// lots trop vieux sont jetés avant.
func (f *File) Premier() []byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.purger()
	f.vol = enVol{}
	if f.disque != nil {
		b, n, jetes := f.disque.premier()
		f.jetes += jetes // lots vides ou disparus (revue du 17/12)
		if b != nil {
			f.vol = enVol{b: b, disque: true, num: n}
			return b
		}
	}
	if len(f.lots) == 0 {
		return nil
	}
	f.vol = enVol{b: f.lots[0].b}
	return f.lots[0].b
}

// Dernier renvoie le lot le plus récent sans le retirer (nil si la file
// est vide) : celui de la mémoire, ou à défaut le dernier du disque. Sert
// au début d'une reprise (revue du 29/11, A1) : la donnée fraîche part
// d'abord, la machine est vue tout de suite, puis l'arriéré suit.
func (f *File) Dernier() []byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.purger()
	f.vol = enVol{}
	if n := len(f.lots); n > 0 {
		f.vol = enVol{b: f.lots[n-1].b}
		return f.lots[n-1].b
	}
	if f.disque != nil {
		b, n, jetes := f.disque.dernier()
		f.jetes += jetes // lots vides ou disparus (revue du 17/12)
		if b != nil {
			f.vol = enVol{b: b, disque: true, num: n}
			return b
		}
	}
	return nil
}

// memeLot : a et b sont le même tableau (comparaison par adresse).
func memeLot(a, b []byte) bool {
	return len(a) > 0 && len(b) > 0 && &a[0] == &b[0]
}

// Retirer enlève le lot rendu par Premier ou Dernier après son envoi, où
// qu'il soit maintenant : en mémoire, sur disque (même s'il y a été déplacé
// pendant l'envoi), ou nulle part s'il a été jeté entre-temps pour faire de
// la place (relecture du 21/11 : on n'enlève jamais un autre lot). Son
// tampon n'est pas réutilisé (voir retirer).
func (f *File) Retirer(lot []byte) { f.retirer(lot, false) }

// retirer : comme Retirer ; libre : plus personne ne lit le tampon du lot,
// il peut être réutilisé par Prendre.
//
// Revue du 16/12, SPEC § 230.3 : le tampon était toujours rendu à Prendre
// après l'envoi. Or le transport HTTP peut encore lire le corps d'une
// requête après la réponse (réponse avant la fin de l'envoi : 413, 400…,
// voir http.Client.Do) : l'encodeur pouvait réécrire un tampon encore en
// cours d'envoi. L'expéditeur ne le dit libre qu'une fois le corps fermé
// par le transport ; et seule une file dont on prend des tampons les garde.
func (f *File) retirer(lot []byte, libre bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(lot) == 0 {
		return
	}
	if memeLot(lot, f.vol.b) {
		v := f.vol
		f.vol = enVol{}
		if v.disque {
			if f.disque != nil {
				f.disque.retirerNum(v.num)
			}
			return
		}
	}
	for i := range f.lots {
		if !memeLot(f.lots[i].b, lot) {
			continue
		}
		f.taille -= len(lot)
		if libre {
			f.recycler(lot)
		}
		copy(f.lots[i:], f.lots[i+1:])
		f.lots[len(f.lots)-1] = lotMem{}
		f.lots = f.lots[:len(f.lots)-1]
		return
	}
}

// Signal se déclenche quand un lot est ajouté.
func (f *File) Signal() <-chan struct{} { return f.signal }

// Etat renvoie le nombre de lots, les octets en attente (en mémoire) et les
// lots jetés.
func (f *File) Etat() (lots, octets int, jetes uint64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.lots), f.taille, f.jetes
}

// Prendre renvoie un tampon libre à remplir (évite une allocation par cycle).
func (f *File) Prendre() []byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.preneur = true
	if n := len(f.libres); n > 0 {
		b := f.libres[n-1]
		f.libres = f.libres[:n-1]
		return b[:0]
	}
	return nil
}

// recycler garde au plus 4 tampons libres, pour une file dont on prend
// des tampons (Prendre). Appelé avec le verrou pris.
func (f *File) recycler(b []byte) {
	if f.preneur && len(f.libres) < 4 {
		f.libres = append(f.libres, b[:0])
	}
}
