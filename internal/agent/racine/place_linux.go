// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package racine

import (
	"cmp"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"
	"syscall"
	"time"
)

// racinePlace : le système tel qu'il est, pas la vue du service (son /tmp est à
// lui, et systemd y remonte des dossiers).
func racinePlace() (base, mountinfo string) {
	if _, err := os.Stat(racineSysteme + "/etc"); err == nil {
		return racineSysteme, "/proc/1/mountinfo"
	}
	return "", "/proc/self/mountinfo"
}

// lirePlace : relit les disques si c'est le moment, sinon rend avant. Un disque
// qui ne répond plus ne bloque pas l'assistant au-delà de delaiPlace.
func lirePlace(avant *Place, maintenant time.Time) *Place {
	base, mountinfo := racinePlace()
	brut, err := os.ReadFile(mountinfo) // #nosec G304 -- chemin fixe
	if err != nil {
		return avant
	}
	disques, points := montagesDisque(string(brut))
	type retour struct {
		p   *Place
		due bool
	}
	fini := make(chan retour, 1)
	ctx, annuler := context.WithTimeout(context.Background(), delaiPlace)
	defer annuler()
	go func() {
		occupe := map[string]place{}
		for _, d := range disques {
			if total, occ := occupation(base + d.chemin); total > 0 {
				occupe[d.chemin] = place{total, occ}
			}
		}
		machine, _ := os.Hostname()
		if !placeDue(avant, machine, occupe, maintenant) {
			fini <- retour{}
			return
		}
		fini <- retour{mesurerPlace(ctx, base, disques, points, occupe, maintenant), true}
	}()
	select {
	case r := <-fini:
		if r.due {
			return r.p
		}
		return avant
	case <-time.After(delaiPlace + 10*time.Second):
		return avant
	}
}

// occupation : taille et place prise d'une partition.
func occupation(chemin string) (total, occupe int64) {
	var st syscall.Statfs_t
	if syscall.Statfs(chemin, &st) != nil || st.Bsize <= 0 || st.Blocks == 0 {
		return 0, 0
	}
	bloc := int64(st.Bsize)                                          //nolint:unconvert // int32 sur ARM 32 bits
	return int64(st.Blocks) * bloc, int64(st.Blocks-st.Bfree) * bloc // #nosec G115 -- taille d'un disque
}

func mesurerPlace(ctx context.Context, base string, disques []montageDisque, points map[string]bool, occupe map[string]place, maintenant time.Time) *Place {
	debut := time.Now()
	p := &Place{Le: maintenant.UTC()}
	// La plus pleine d'abord : si le temps manque, c'est elle qui compte.
	disques = slices.DeleteFunc(slices.Clone(disques), func(d montageDisque) bool { return occupe[d.chemin].occupe < placeMini })
	part := func(d montageDisque) float64 {
		return float64(occupe[d.chemin].occupe) / float64(occupe[d.chemin].total)
	}
	slices.SortStableFunc(disques, func(a, b montageDisque) int { return cmp.Compare(part(b), part(a)) })
	for _, d := range disques[:min(len(disques), maxPlaceMontages)] {
		x := occupe[d.chemin].occupe
		m := PlaceMontage{Montage: d.chemin, Occupe: x}
		l := lecturePlace{ctx: ctx, base: base, points: points, btrfs: d.typeFS == "btrfs",
			mini: max(placeMini, x/partMini), liens: map[idFichier]struct{}{}}
		vu := l.montage(strings.TrimSuffix(d.chemin, "/"))
		m.Lignes, m.Raison = choisirPlace(l.lignes, x), l.raison
		if ecart := x - vu; m.Raison == "" && !l.btrfs && ecart >= max(hausseMiniPlace, x/10) {
			m.SansNom = ecart // Btrfs : la place est commune à ses sous-volumes
		}
		p.Montages = append(p.Montages, m)
	}
	p.Duree = time.Since(debut).Seconds()
	return p
}

type lecturePlace struct {
	ctx    context.Context
	base   string
	points map[string]bool
	btrfs  bool // ses sous-volumes ont chacun leur numéro de disque
	mini   int64
	fs     uint64
	liens  map[idFichier]struct{}
	lignes []PlaceDossier
	raison string
}

// montage : chemin vide pour « / ».
func (l *lecturePlace) montage(chemin string) (total int64) {
	i, err := os.Lstat(l.base + chemin + "/")
	if err != nil {
		l.raison = raisonPlaceErreur
		return 0
	}
	l.fs = identite(i).fs
	return l.dossier(chemin, 0)
}

// dossier : taille de tout ce qu'il contient. Seuls les noms des sous-dossiers
// du chemin en cours sont en mémoire, jamais ceux de tout le disque.
func (l *lecturePlace) dossier(chemin string, attente int) (total int64) {
	drapeaux := drapeauxSansLien | syscall.O_DIRECTORY
	if chemin == "" && l.base != "" {
		drapeaux = os.O_RDONLY | syscall.O_DIRECTORY // /proc/1/root est un lien
	}
	f, err := os.OpenFile(l.base+cmp.Or(chemin, "/"), drapeaux, 0) // #nosec G304 -- parcours d'un disque, lien final refusé
	if err != nil {
		return 0 // disparu, illisible, ou remplacé par un lien
	}
	// Dossier remplacé par un point de montage pendant la lecture.
	if i, err := f.Stat(); err != nil || !l.btrfs && identite(i).fs != l.fs {
		_ = f.Close()
		return 0
	}
	montre := strings.Count(chemin, "/") <= niveauxMontres(chemin) && (chemin == "" || cheminMontrable(chemin))
	var sous []string
	for l.raison == "" {
		lot, err := f.ReadDir(lotParcours)
		for _, e := range lot {
			if e.IsDir() {
				if p := chemin + "/" + e.Name(); !l.points[p] {
					if attente += len(e.Name()); attente > attenteMaxima {
						l.raison = raisonPlaceGros
						break
					}
					sous = append(sous, e.Name())
				}
				continue
			}
			total += l.fichier(chemin, e, montre)
		}
		if l.ctx.Err() != nil {
			l.raison = raisonPlaceLent
		}
		if err != nil || len(lot) == 0 {
			if err != nil && !errors.Is(err, io.EOF) && l.raison == "" {
				l.raison = raisonPlaceErreur
			}
			break
		}
	}
	_ = f.Close()
	for _, s := range sous {
		if l.raison != "" && l.raison != raisonPlaceErreur {
			break
		}
		total += l.dossier(chemin+"/"+s, attente)
	}
	if montre && chemin != "" && total >= l.mini {
		l.lignes = append(l.lignes, PlaceDossier{Chemin: chemin, Octets: total})
	}
	return total
}

// fichier : place prise sur le disque (un fichier à trous en prend moins que sa
// taille). Un fichier à plusieurs noms compte une fois.
func (l *lecturePlace) fichier(dossier string, e fs.DirEntry, montre bool) int64 {
	i, err := e.Info()
	if err != nil {
		return 0
	}
	st, ok := i.Sys().(*syscall.Stat_t)
	if !ok {
		return 0
	}
	if st.Nlink > 1 {
		id := identite(i)
		if _, vu := l.liens[id]; vu {
			return 0
		}
		if len(l.liens) < maxLiensDurs {
			l.liens[id] = struct{}{}
		}
	}
	n := st.Blocks * 512
	if n >= l.mini && montre && e.Type().IsRegular() {
		if p := dossier + "/" + e.Name(); !strings.HasPrefix(p, "/home/") && !strings.HasPrefix(p, "/root/") &&
			reFichierTechnique.MatchString(p) && cheminMontrable(p) {
			l.lignes = append(l.lignes, PlaceDossier{Chemin: p, Octets: n, Fichier: true})
		}
	}
	return n
}
