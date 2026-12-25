// SPDX-License-Identifier: GPL-3.0-or-later

package journal

// Lecture des journaux d'événements Windows (SPEC § 168) par l'API
// « Windows Event Log » (wevtapi.dll), sans programme externe.
//
// Toutes les 5 s, pour chaque journal (System, Application, Security) : requête des
// événements dont le numéro (EventRecordID) dépasse le dernier lu. Les
// numéros lus sont gardés en mémoire et écrits sur disque au plus toutes
// les 5 minutes, et à l'arrêt (même règle que journald).
//
// Droits : le compte du service (NT SERVICE\mirador-agent) lit System et
// Application grâce aux droits par défaut des journaux (groupe « SERVICE ») ;
// Security (quelques événements, SPEC § 359) grâce au groupe « Lecteurs des
// journaux d'événements », où l'installation ajoute ce compte. Sans ce droit,
// le journal Security est laissé, les deux autres sont lus.

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	wevtapi                      = windows.NewLazySystemDLL("wevtapi.dll")
	procEvtQuery                 = wevtapi.NewProc("EvtQuery")
	procEvtNext                  = wevtapi.NewProc("EvtNext")
	procEvtClose                 = wevtapi.NewProc("EvtClose")
	procEvtRender                = wevtapi.NewProc("EvtRender")
	procEvtCreateRenderContext   = wevtapi.NewProc("EvtCreateRenderContext")
	procEvtOpenPublisherMetadata = wevtapi.NewProc("EvtOpenPublisherMetadata")
	procEvtFormatMessage         = wevtapi.NewProc("EvtFormatMessage")
)

const (
	evtQueryChannelPath         = 0x1
	evtQueryForwardDirection    = 0x100
	evtQueryReverseDirection    = 0x200
	evtQueryTolerateQueryErrors = 0x1000
	evtRenderContextSystem      = 1
	evtRenderEventValues        = 0
	evtRenderEventXML           = 1
	evtFormatMessageEvent       = 1

	// Index des propriétés « System » rendues (EVT_SYSTEM_PROPERTY_ID).
	proprieteFournisseur = 0
	proprieteIDEvenement = 2
	proprieteNiveau      = 4
	proprieteDate        = 8
	proprieteNumero      = 9

	// Types de EVT_VARIANT utilisés.
	typeChaine   = 1
	typeOctet    = 4
	typeUint16   = 6
	typeUint64   = 10
	typeFiletime = 17

	erreurPlusDElements      = windows.Errno(259)   // ERROR_NO_MORE_ITEMS
	erreurTamponTropPetit    = windows.Errno(122)   // ERROR_INSUFFICIENT_BUFFER
	erreurValeurNonResolue   = windows.Errno(15029) // ERROR_EVT_UNRESOLVED_VALUE_INSERT
	erreurParametreNonResolu = windows.Errno(15030) // ERROR_EVT_UNRESOLVED_PARAMETER_INSERT
	erreurPlusDeMessages     = windows.Errno(15031) // ERROR_EVT_MAX_INSERTS_REACHED
)

// Rythme et bornes de la lecture.
const (
	periodeLecture     = 5 * time.Second
	evenementsParAppel = 64
	maxParTour         = 5000 // par journal et par tour : le reste au tour suivant
	maxFournisseurs    = 256  // fournisseurs gardés ouverts (textes des messages)
)

// variante : EVT_VARIANT (16 octets).
type variante struct {
	valeur uint64
	nombre uint32
	genre  uint32
}

// Lecteur lit les journaux d'événements et transmet les entrées.
type Lecteur struct {
	opt Options

	mu           sync.Mutex
	positions    curseurEvenements
	curseurEcrit string
	ecritLe      time.Time

	contexte     uintptr            // contexte de rendu « System »
	fournisseurs map[string]uintptr // métadonnées des fournisseurs (textes)
	tampon       []byte
	texte        []uint16

	// Compteurs pour les métriques internes (mêmes noms que journald).
	Lignes     atomic.Uint64
	Illisibles atomic.Uint64
	Relances   atomic.Uint64 // tours en échec (journal illisible)
	Anciennes  atomic.Uint64
}

// NewLecteur prépare le lecteur et relit les positions enregistrées.
func NewLecteur(opt Options) *Lecteur {
	if opt.AgeMax == 0 {
		opt.AgeMax = 12 * time.Hour
	}
	if opt.Journal == nil {
		opt.Journal = slog.Default()
	}
	l := &Lecteur{opt: opt, positions: curseurEvenements{}, fournisseurs: map[string]uintptr{},
		tampon: make([]byte, 4096), texte: make([]uint16, texteGarde)}
	if brut, err := os.ReadFile(opt.FichierCurseur); err == nil { // #nosec G304 -- chemin de la configuration
		c := strings.TrimSpace(string(brut))
		l.positions = lireCurseurEvenements(c)
		l.curseurEcrit = c
	}
	return l
}

// Tourner lit les journaux jusqu'à l'arrêt du contexte.
func (l *Lecteur) Tourner(ctx context.Context, traiter func(*Entree)) {
	if err := procEvtQuery.Find(); err != nil {
		l.opt.Journal.Error("journaux d'événements illisibles (wevtapi.dll absente)", "erreur", err)
		return
	}
	r, _, err := procEvtCreateRenderContext.Call(0, 0, evtRenderContextSystem)
	if r == 0 {
		l.opt.Journal.Error("journaux d'événements illisibles", "erreur", err)
		return
	}
	l.contexte = r
	defer func() {
		fermer(l.contexte)
		for _, h := range l.fournisseurs {
			fermer(h)
		}
	}()
	// Premier démarrage : on part de la fin de chaque journal.
	for _, canal := range CanauxWindows {
		if _, ok := l.position(canal); !ok {
			if n, err := l.dernierNumero(canal); err == nil {
				l.fixer(canal, n)
			}
		}
	}
	signale := map[string]bool{}
	t := time.NewTicker(periodeLecture)
	defer t.Stop()
	for {
		for _, canal := range CanauxWindows {
			err := l.lireCanal(canal, traiter)
			if canal == CanalSecurite && errors.Is(err, windows.ERROR_ACCESS_DENIED) {
				if !signale[canal] {
					l.opt.Journal.Info("journal de sécurité non lu : relancer la commande d'installation de l'agent pour lui donner le droit")
					signale[canal] = true
				}
				continue
			}
			if err != nil {
				l.Relances.Add(1)
				if !signale[canal] { // une fois par journal : pas de bruit toutes les 5 s
					l.opt.Journal.Warn("journal d'événements illisible", "journal", canal, "erreur", err)
					signale[canal] = true
				}
			} else {
				signale[canal] = false
			}
		}
		l.EnregistrerCurseur(false)
		select {
		case <-ctx.Done():
			l.EnregistrerCurseur(true)
			return
		case <-t.C:
		}
	}
}

func (l *Lecteur) position(canal string) (uint64, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	n, ok := l.positions[canal]
	return n, ok
}

func (l *Lecteur) fixer(canal string, n uint64) {
	l.mu.Lock()
	l.positions[canal] = n
	l.mu.Unlock()
}

// lireCanal : événements nouveaux d'un journal (au plus maxParTour).
func (l *Lecteur) lireCanal(canal string, traiter func(*Entree)) error {
	dernier, ok := l.position(canal)
	if !ok {
		n, err := l.dernierNumero(canal)
		if err != nil {
			return err
		}
		l.fixer(canal, n)
		return nil
	}
	filtre := requeteDepuis(dernier, l.opt.AgeMax.Milliseconds())
	if canal == CanalSecurite {
		filtre = requeteSecurite(dernier, l.opt.AgeMax.Milliseconds())
	}
	requete, err := requeter(canal, filtre, evtQueryForwardDirection)
	if err != nil {
		return err
	}
	defer fermer(requete)
	var poignees [evenementsParAppel]uintptr
	dernier, lus, err := parcourir(dernier, maxParTour, func() (int, uint64, bool, error) {
		var rendus uint32
		r, _, err := procEvtNext.Call(requete, evenementsParAppel, uintptr(unsafe.Pointer(&poignees[0])), 0, 0, uintptr(unsafe.Pointer(&rendus)))
		if r == 0 {
			if errors.Is(err, erreurPlusDElements) {
				return 0, 0, true, nil
			}
			return 0, 0, false, err
		}
		var plusGrand uint64
		for _, h := range poignees[:rendus] {
			var e Entree
			numero, ok := l.rendre(h, canal, &e)
			fermer(h)
			plusGrand = max(plusGrand, numero)
			if !ok {
				l.Illisibles.Add(1)
				continue
			}
			if e.Message == "" {
				continue // journal de sécurité : rien d'utile dans cet événement
			}
			l.Lignes.Add(1)
			traiter(&e)
		}
		return int(rendus), plusGrand, false, nil
	})
	if lus == 0 && err == nil {
		// Journal vidé (numéros repartis de 1) : on se recale sur la fin.
		if n, err := l.dernierNumero(canal); err == nil && n < dernier {
			dernier = n
		}
	}
	// Revue du 16/12, SPEC § 230.3 : position retenue AVANT de rendre
	// l'erreur : les événements déjà transmis ne sont pas relus.
	l.fixer(canal, dernier)
	return err
}

// dernierNumero : numéro du dernier événement d'un journal (0 s'il est vide).
func (l *Lecteur) dernierNumero(canal string) (uint64, error) {
	requete, err := requeter(canal, "*", evtQueryReverseDirection)
	if err != nil {
		return 0, err
	}
	defer fermer(requete)
	var h uintptr
	var rendus uint32
	r, _, err := procEvtNext.Call(requete, 1, uintptr(unsafe.Pointer(&h)), 0, 0, uintptr(unsafe.Pointer(&rendus)))
	if r == 0 {
		if errors.Is(err, erreurPlusDElements) {
			return 0, nil
		}
		return 0, err
	}
	defer fermer(h)
	valeurs, err := l.proprietes(h)
	if err != nil {
		return 0, err
	}
	return entier(valeurs[proprieteNumero]), nil
}

func requeter(canal, requete string, sens uintptr) (uintptr, error) {
	c, err := windows.UTF16PtrFromString(canal)
	if err != nil {
		return 0, err
	}
	q, err := windows.UTF16PtrFromString(requete)
	if err != nil {
		return 0, err
	}
	r, _, err := procEvtQuery.Call(0, uintptr(unsafe.Pointer(c)), uintptr(unsafe.Pointer(q)), evtQueryChannelPath|evtQueryTolerateQueryErrors|sens)
	if r == 0 {
		return 0, err
	}
	return r, nil
}

func fermer(h uintptr) {
	if h != 0 {
		_, _, _ = procEvtClose.Call(h)
	}
}

// proprietes : valeurs « System » d'un événement (dans l.tampon).
func (l *Lecteur) proprietes(h uintptr) ([]variante, error) {
	for essai := 0; essai < 2; essai++ {
		var utilise, nombre uint32
		r, _, err := procEvtRender.Call(l.contexte, h, evtRenderEventValues, uintptr(len(l.tampon)),
			uintptr(unsafe.Pointer(&l.tampon[0])), uintptr(unsafe.Pointer(&utilise)), uintptr(unsafe.Pointer(&nombre)))
		if r != 0 {
			if nombre <= proprieteNumero || uintptr(nombre)*unsafe.Sizeof(variante{}) > uintptr(len(l.tampon)) {
				return nil, errors.New("événement incomplet")
			}
			return unsafe.Slice((*variante)(unsafe.Pointer(&l.tampon[0])), nombre), nil
		}
		if !errors.Is(err, erreurTamponTropPetit) || utilise > 1<<20 {
			return nil, err
		}
		l.tampon = make([]byte, utilise)
	}
	return nil, errors.New("rendu impossible")
}

// rendre remplit e ; renvoie le numéro de l'événement et false s'il est illisible.
func (l *Lecteur) rendre(h uintptr, canal string, e *Entree) (uint64, bool) {
	v, err := l.proprietes(h)
	if err != nil {
		return 0, false
	}
	numero := entier(v[proprieteNumero])
	fournisseur := chaine(v[proprieteFournisseur])
	var id uint16
	if v[proprieteIDEvenement].genre == typeUint16 {
		id = uint16(v[proprieteIDEvenement].valeur)
	}
	var niveau uint8
	if v[proprieteNiveau].genre == typeOctet {
		niveau = uint8(v[proprieteNiveau].valeur)
	}
	e.Temps = time.Now()
	if v[proprieteDate].genre == typeFiletime {
		// FILETIME : unités de 100 ns depuis 1601.
		ft := windows.Filetime{LowDateTime: uint32(v[proprieteDate].valeur), HighDateTime: uint32(v[proprieteDate].valeur >> 32)}
		e.Temps = time.Unix(0, ft.Nanoseconds())
	}
	e.Priorite = prioriteWindows(niveau)
	e.Unite = nettoyer(fournisseur, 128)
	e.Ident = canal
	e.Transport = "eventlog"
	if canal == CanalSecurite {
		e.Message = ""
		if m := messageSecurite(id, l.enXML(h)); m != "" {
			e.Message = messageEvenement(id, m)
		}
		return numero, true
	}
	// Le texte est lu après les propriétés : il réutilise d'autres tampons.
	e.Message = messageEvenement(id, l.message(fournisseur, h))
	return numero, true
}

// enXML : l'événement complet (journal de sécurité), vide s'il est illisible.
func (l *Lecteur) enXML(h uintptr) string {
	for essai := 0; essai < 2; essai++ {
		var utilise, nombre uint32 // en octets
		r, _, err := procEvtRender.Call(0, h, evtRenderEventXML, uintptr(len(l.texte)*2),
			uintptr(unsafe.Pointer(&l.texte[0])), uintptr(unsafe.Pointer(&utilise)), uintptr(unsafe.Pointer(&nombre)))
		if r != 0 {
			return windows.UTF16ToString(l.texte[:min(int(utilise/2), len(l.texte))])
		}
		if !errors.Is(err, erreurTamponTropPetit) || utilise > 128<<10 {
			return ""
		}
		l.texte = make([]uint16, utilise/2+1)
	}
	return ""
}

// message : texte de l'événement dans la langue du système, vide si le
// fournisseur ne le connaît pas (application désinstallée…).
func (l *Lecteur) message(fournisseur string, h uintptr) string {
	if fournisseur == "" {
		return ""
	}
	meta, ok := l.fournisseurs[fournisseur]
	if !ok {
		if len(l.fournisseurs) >= maxFournisseurs {
			for n, m := range l.fournisseurs {
				fermer(m)
				delete(l.fournisseurs, n)
			}
		}
		if p, err := windows.UTF16PtrFromString(fournisseur); err == nil {
			meta, _, _ = procEvtOpenPublisherMetadata.Call(0, uintptr(unsafe.Pointer(p)), 0, 0, 0)
		}
		l.fournisseurs[fournisseur] = meta // 0 retenu aussi : pas de nouvel essai
	}
	if meta == 0 {
		return ""
	}
	for essai := 0; essai < 2; essai++ {
		var utilise uint32
		r, _, err := procEvtFormatMessage.Call(meta, h, 0, 0, 0, evtFormatMessageEvent,
			uintptr(len(l.texte)), uintptr(unsafe.Pointer(&l.texte[0])), uintptr(unsafe.Pointer(&utilise)))
		if r != 0 || errors.Is(err, erreurValeurNonResolue) || errors.Is(err, erreurParametreNonResolu) || errors.Is(err, erreurPlusDeMessages) {
			texte := windows.UTF16ToString(texteLu(l.texte, utilise))
			if len(l.texte) > texteGarde {
				l.texte = make([]uint16, texteGarde) // tampon d'un très long texte : rendu
			}
			return texte
		}
		// Revue du 16/12, SPEC § 230.3 : un texte trop long est lu puis
		// coupé (tailleTexte), plus rendu vide.
		n, ok := tailleTexte(utilise)
		if !errors.Is(err, erreurTamponTropPetit) || !ok {
			return ""
		}
		l.texte = make([]uint16, n)
	}
	return ""
}

func entier(v variante) uint64 {
	if v.genre == typeUint64 {
		return v.valeur
	}
	return 0
}

func chaine(v variante) string {
	if v.genre != typeChaine || v.valeur == 0 {
		return ""
	}
	// La valeur est un pointeur vers la chaîne, rendue par EvtRender dans
	// notre tampon (lue avant tout autre rendu).
	return windows.UTF16PtrToString(*(**uint16)(unsafe.Pointer(&v.valeur))) // #nosec G103
}

// nettoyer : caractères imprimables seulement, longueur bornée.
func nettoyer(s string, max int) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
	if len(s) > max {
		s = s[:max]
	}
	return s
}

// EnregistrerCurseur écrit les positions si elles ont changé et si 5 minutes
// sont passées (ou toujours, avec force, à l'arrêt). Écriture atomique.
func (l *Lecteur) EnregistrerCurseur(force bool) {
	l.mu.Lock()
	c := l.positions.String()
	if c == "" || c == l.curseurEcrit || (!force && time.Since(l.ecritLe) < 5*time.Minute) {
		l.mu.Unlock()
		return
	}
	// Prochain essai dans 5 min (ou à l'arrêt) même si celui-ci échoue.
	l.ecritLe = time.Now()
	l.mu.Unlock()
	if err := ecrireCurseur(l.opt.FichierCurseur, c); err != nil {
		l.opt.Journal.Warn("position des journaux d'événements non enregistrée", "erreur", err)
		return
	}
	// Revue du 16/12, SPEC § 230.3 : retenues comme écrites seulement
	// après le renommage réussi (voir ecrireCurseur).
	l.mu.Lock()
	l.curseurEcrit = c
	l.mu.Unlock()
}
