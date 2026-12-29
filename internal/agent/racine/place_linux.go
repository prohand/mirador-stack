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

	"mirador-stack/internal/agent/memfiches"
)

// racinePlace : le système tel qu'il est, pas la vue du service (son /tmp est à
// lui, et systemd y remonte des dossiers).
func racinePlace() (base, mountinfo string) {
	if _, err := os.Stat(racineSysteme + "/etc"); err == nil {
		return racineSysteme, "/proc/1/mountinfo"
	}
	return "", "/proc/self/mountinfo"
}

// mesurerPlaces : relit les disques si c'est le moment. L'essai est écrit avant
// de commencer : si l'assistant est arrêté en route, il ne recommence pas un
// quart d'heure après. Un disque qui ne répond plus ne le bloque pas au-delà de
// delaiPlace.
func mesurerPlaces(r *Resultat, maintenant time.Time, ecrire func() error) error {
	base, mountinfo := racinePlace()
	brut, err := os.ReadFile(mountinfo) // #nosec G304 -- chemin fixe
	if err != nil {
		return nil //nolint:nilerr // pas de liste des disques : rien à mesurer
	}
	disques, points := montagesDisque(string(brut))
	ctx, annuler := context.WithTimeout(context.Background(), delaiPlace)
	defer annuler()
	abandon := time.After(delaiPlace + 10*time.Second)

	occupations := make(chan map[string]place, 1)
	go func() {
		o := map[string]place{}
		for _, d := range disques {
			if total, occ := occupation(base + d.chemin); total > 0 {
				o[d.chemin] = place{total, occ}
			}
		}
		occupations <- o
	}()
	var occupe map[string]place
	select {
	case occupe = <-occupations:
	case <-abandon:
		return nil
	}
	machine, _ := os.Hostname()
	if !placeDue(dernierePlace(r), machine, occupe, maintenant) {
		return nil
	}
	r.PlaceEssai = maintenant.UTC()
	if err := ecrire(); err != nil {
		return err
	}
	fini := make(chan *Place, 1)
	go func() { fini <- mesurerPlace(ctx, base, disques, points, occupe, maintenant) }()
	select {
	case r.Place = <-fini:
	case <-abandon:
		return nil
	}
	r.PlaceEssai = time.Time{}
	return ecrire()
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
	debut, mem := time.Now(), memfiches.Ouvrir()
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
			mini: max(placeMini, x/partMini), liens: map[idFichier]struct{}{}, mem: mem}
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
	mem    *memfiches.Suivi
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
	l.mem.Fichier()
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
	l.mem.Fichier()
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
