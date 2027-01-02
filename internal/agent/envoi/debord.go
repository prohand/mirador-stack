// SPDX-License-Identifier: GPL-3.0-or-later

package envoi

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"mirador-stack/internal/atomique"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Debord : tampon sur disque des lots qui ne tiennent plus en mémoire
// (SPEC § 100, demande du 20/11). Pendant une coupure réseau, la file en
// mémoire se remplit ; au lieu de jeter ses plus anciens lots, elle les
// écrit ici, dans la limite de Max octets (au-delà, les plus anciens du
// disque sont jetés). Au retour du réseau, ils partent en premier : l'ordre
// est gardé. Ils survivent à un redémarrage de l'agent.
//
// Coût : aucune écriture tant que le réseau marche ; pendant une coupure,
// un fichier par lot débordé (quelques dizaines de Ko), Max au plus.
type Debord struct {
	Dossier string
	Max     int64
	// Journal : erreurs d'écriture (une ligne par heure au plus) ; nil :
	// journal par défaut.
	Journal *slog.Logger

	fichiers []fichierLot // du plus ancien au plus récent
	taille   int64
	suivant  uint64
	// Erreurs d'écriture (revue du 29/11, A7) : comptées, et signalées au
	// journal au plus une fois par heure (disque plein, carte SD en
	// lecture seule…).
	erreurs       uint64
	derniereAlarm time.Time
	// alarmeLecture : dernière ligne de journal pour une erreur de lecture
	// passagère (au plus une par heure).
	alarmeLecture time.Time
	// decalage : heure de la machine moins File.heure (un saut d'horloge
	// depuis le démarrage), pour dater les fichiers à l'heure de la machine.
	decalage time.Duration
	// poser : écriture d'un lot (nil : atomique.Ecrire ; remplacée dans les tests).
	poser func(string, []byte, os.FileMode) error
	// lire : lecture d'un lot (nil : os.ReadFile ; remplacée dans les tests).
	lire func(string) ([]byte, error)
}

// fichierLot : un lot sur disque. quand : heure de sa mise en file (ms
// depuis 1970), gardée comme date de modification du fichier (revue du
// 29/11, A1 : les lots trop vieux pour le serveur sont jetés sans envoi).
type fichierLot struct {
	num    uint64
	taille int64
	quand  int64
}

// rythmeAlarmeDisque : au plus une ligne de journal par heure pour les
// erreurs d'écriture du tampon disque.
const rythmeAlarmeDisque = time.Hour

const extLot = ".lot"

// essaisDisquePlein : lots retirés au plus pour en écrire un (un lot de
// métriques et un lot de logs n'ont pas la même taille).
const essaisDisquePlein = 8

// errLotTropGros : lot plus gros que tout le tampon disque (jeté, sans
// message : ce n'est pas une panne du disque).
var errLotTropGros = errors.New("lot plus gros que le tampon disque")

// OuvrirDebord : dossier créé au besoin (0700) ; les lots d'avant un
// redémarrage sont repris. Un fichier inattendu est ignoré (jamais lu).
func OuvrirDebord(dossier string, quota int64, maxLot int) (*Debord, error) {
	if dossier == "" || quota <= 0 {
		return nil, errors.New("tampon disque désactivé")
	}
	if err := os.MkdirAll(dossier, 0o700); err != nil {
		return nil, err
	}
	d := &Debord{Dossier: dossier, Max: quota}
	// Temporaires d'atomique.Ecrire laissés par un arrêt brutal (revue du
	// 16/12) ; les anciens « .tmp » sont retirés plus bas.
	atomique.Nettoyer(dossier)
	entrees, err := os.ReadDir(dossier)
	if err != nil {
		return nil, err
	}
	for _, e := range entrees {
		// Lot à moitié écrit (arrêt brutal pendant l'écriture) : supprimé
		// (relecture du 21/11 : ces fichiers restaient, hors quota).
		if strings.HasSuffix(e.Name(), extLot+".tmp") && e.Type().IsRegular() {
			_ = os.Remove(filepath.Join(dossier, e.Name()))
			continue
		}
		nom, ok := strings.CutSuffix(e.Name(), extLot)
		if !ok || !e.Type().IsRegular() {
			continue
		}
		n, err := strconv.ParseUint(nom, 10, 64)
		if err != nil {
			continue
		}
		info, err := e.Info()
		if err != nil || info.Size() == 0 || info.Size() > int64(maxLot) {
			_ = os.Remove(filepath.Join(dossier, e.Name())) // lot abîmé ou trop gros : jeté
			continue
		}
		d.fichiers = append(d.fichiers, fichierLot{num: n, taille: info.Size(), quand: info.ModTime().UnixMilli()})
		d.taille += info.Size()
		d.suivant = max(d.suivant, n+1)
	}
	sort.Slice(d.fichiers, func(i, j int) bool { return d.fichiers[i].num < d.fichiers[j].num })
	return d, nil
}

func (d *Debord) chemin(n uint64) string {
	return filepath.Join(d.Dossier, fmt.Sprintf("%020d%s", n, extLot))
}

// ecrire : un lot de plus sur disque, mis en file à l'heure quand (ms).
// Renvoie son numéro de fichier et le nombre de lots jetés pour tenir dans
// Max (les plus anciens du disque, plus celui-ci en cas d'erreur). err nil :
// le lot est bien sur disque.
func (d *Debord) ecrire(lot []byte, quand int64) (num, jetes uint64, err error) {
	if int64(len(lot)) > d.Max {
		return 0, 1, errLotTropGros
	}
	for d.taille+int64(len(lot)) > d.Max && len(d.fichiers) > 0 {
		d.retirerPremier()
		jetes++
	}
	n := d.suivant
	d.suivant++
	// Écriture atomique avec fsync (revue du 16/12, SPEC § 230.4 : avant,
	// sans fsync, un lot pouvait rester vide après une coupure de courant).
	poser := d.poser
	if poser == nil {
		poser = atomique.Ecrire
	}
	err = poser(d.chemin(n), lot, 0o600)
	// Disque plein avant le quota : comme au quota, les plus anciens laissent
	// la place. Avant, ils restaient et tout le récent était perdu (SPEC § 625).
	for i := 0; i < essaisDisquePlein && errors.Is(err, syscall.ENOSPC) && len(d.fichiers) > 0; i++ {
		d.retirerPremier()
		jetes++
		err = poser(d.chemin(n), lot, 0o600)
	}
	if err != nil {
		d.signalerErreur(err)
		return 0, jetes + 1, err
	}
	// Heure de mise en file gardée comme date du fichier (relue au
	// redémarrage). Échec sans gravité : le lot paraît seulement plus jeune.
	h := time.UnixMilli(quand).Add(d.decalage)
	_ = os.Chtimes(d.chemin(n), h, h)
	d.fichiers = append(d.fichiers, fichierLot{num: n, taille: int64(len(lot)), quand: quand})
	d.taille += int64(len(lot))
	return n, jetes, nil
}

// signalerErreur : erreur d'écriture comptée ; une ligne au journal au
// plus une fois par heure (revue du 29/11, A7 : elle était ignorée).
func (d *Debord) signalerErreur(err error) {
	d.erreurs++
	if !d.derniereAlarm.IsZero() && time.Since(d.derniereAlarm) < rythmeAlarmeDisque {
		return
	}
	d.derniereAlarm = time.Now()
	j := d.Journal
	if j == nil {
		j = slog.Default()
	}
	j.Warn("tampon disque : écriture impossible, lot jeté (message répété au plus une fois par heure)",
		"dossier", d.Dossier, "erreurs", d.erreurs, "erreur", err)
}

// lireLot : contenu du lot n. perdu : le lot est vide ou n'existe plus
// (à retirer de la liste). nil sans perdu : erreur passagère (trop de
// fichiers ouverts, disque occupé…) : le lot est gardé et sera relu plus
// tard.
//
// Revue du 17/12 : avant, toute erreur de lecture supprimait le lot (un
// manque passager de descripteurs de fichiers effaçait des lots sains).
func (d *Debord) lireLot(n uint64) (b []byte, perdu bool) {
	lire := d.lire
	if lire == nil {
		lire = os.ReadFile
	}
	b, err := lire(d.chemin(n))
	switch {
	case err == nil && len(b) > 0:
		return b, false
	case err == nil || errors.Is(err, fs.ErrNotExist):
		return nil, true // vide (abîmé) ou disparu : rien à envoyer
	}
	if d.alarmeLecture.IsZero() || time.Since(d.alarmeLecture) >= rythmeAlarmeDisque {
		d.alarmeLecture = time.Now()
		j := d.Journal
		if j == nil {
			j = slog.Default()
		}
		j.Warn("tampon disque : lot illisible pour l'instant, gardé et relu plus tard (message répété au plus une fois par heure)",
			"dossier", d.Dossier, "erreur", err)
	}
	return nil, false
}

// premier : le plus ancien lot du disque et son numéro (nil : aucun, ou
// lecture impossible pour l'instant). Un lot vide ou disparu est retiré
// (compté dans jetes) et le suivant est essayé.
func (d *Debord) premier() (b []byte, num, jetes uint64) {
	for len(d.fichiers) > 0 {
		n := d.fichiers[0].num
		lot, perdu := d.lireLot(n)
		if lot != nil {
			return lot, n, jetes
		}
		if !perdu {
			return nil, 0, jetes // erreur passagère : gardé, réessayé plus tard
		}
		d.retirerNum(n)
		jetes++
	}
	return nil, 0, jetes
}

// dernier : le lot le plus récent du disque et son numéro (nil : aucun,
// ou lecture impossible pour l'instant). Mêmes règles que premier.
func (d *Debord) dernier() (b []byte, num, jetes uint64) {
	for len(d.fichiers) > 0 {
		n := d.fichiers[len(d.fichiers)-1].num
		lot, perdu := d.lireLot(n)
		if lot != nil {
			return lot, n, jetes
		}
		if !perdu {
			return nil, 0, jetes
		}
		d.retirerNum(n)
		jetes++
	}
	return nil, 0, jetes
}

func (d *Debord) retirerPremier() {
	if len(d.fichiers) == 0 {
		return
	}
	d.retirerNum(d.fichiers[0].num)
}

// retirerNum supprime le lot numéro n s'il est encore là (il a pu être jeté
// entre-temps pour faire de la place). Renvoie vrai s'il a été trouvé.
func (d *Debord) retirerNum(n uint64) bool {
	for i, f := range d.fichiers {
		if f.num != n {
			continue
		}
		_ = os.Remove(d.chemin(n))
		d.taille -= f.taille
		d.fichiers = append(d.fichiers[:i], d.fichiers[i+1:]...)
		return true
	}
	return false
}

// Lots : nombre de lots en attente sur disque.
func (d *Debord) Lots() int { return len(d.fichiers) }

// Octets : taille des lots en attente sur disque.
func (d *Debord) Octets() int64 { return d.taille }
