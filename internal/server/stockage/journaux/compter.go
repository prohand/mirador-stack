// SPDX-License-Identifier: GPL-3.0-or-later

package journaux

import (
	"context"
	"errors"
	"hash/crc32"
	"io"
	"os"
	"time"
	"unsafe"

	"mirador-stack/internal/server/stockage"
)

// Comptage : lignes trouvées par tranche de temps et par classe de gravité
// (SPEC § 334).
type Comptage struct {
	Tranches [][3]int // nombre par classe (0, 1, 2), de Debut à Fin
	Depuis   int64    // tout est compté à partir de cette heure (ms)
	Complet  bool     // toute la période est comptée (Depuis = Debut)
}

// Compter compte les lignes d'une recherche dans nb tranches égales, sans les
// garder : un bloc à la fois, mêmes tampons pour tous, donc presque rien à
// ramasser pour Go. classe rend 0, 1 ou 2 d'après le niveau d'une ligne. Du plus
// récent au plus ancien ; coupé par lim.Duree et lim.MaxBlocs (Complet faux).
func (m *Moteur) Compter(ctx context.Context, r Requete, lim LimitesRecherche, nb int, classe func(niveau string) int) (Comptage, error) {
	res := Comptage{Depuis: r.Debut}
	if nb <= 0 || r.Fin <= r.Debut || time.Duration(r.Fin-r.Debut)*time.Millisecond > lim.MaxPeriode {
		return res, ErrRequete
	}
	ctx, annuler := context.WithTimeout(ctx, lim.Duree)
	defer annuler()
	res.Tranches = make([][3]int, nb)
	pas := float64(r.Fin-r.Debut) / float64(nb)
	filtre := nouveauFiltre(r)
	voir := func(l *stockage.Ligne) {
		if filtre.garde(l) {
			i := min(int(float64(l.T-r.Debut)/pas), nb-1) // T = Fin : dernière tranche
			res.Tranches[i][min(max(classe(l.Champs["level"]), 0), 2)]++
		}
	}
	candidats, enCours, fds, fermer, err := m.ouvrirBlocs(r, filtre)
	defer fermer()
	if err != nil {
		return res, err
	}
	for i := range enCours {
		voir(&enCours[i])
	}
	var t tampons
	for i, c := range candidats {
		if ctx.Err() != nil || i >= lim.MaxBlocs {
			res.Depuis = min(c.b.tmax+1, r.Fin)
			return res, nil
		}
		f := fds[c.chemin]
		if f == nil {
			continue
		}
		if err := m.parcourirBloc(f, c.b, filtre, &t, voir); errors.Is(err, errBloc) {
			m.BlocsAbimes.Add(1)
			m.opt.Journal.Warn("bloc de logs abîmé, ignoré", "fichier", c.chemin, "position", c.b.pos)
		} else if err != nil {
			return res, err
		}
	}
	res.Complet = true
	return res, nil
}

// tampons réutilisés d'un bloc à l'autre.
type tampons struct{ compresse, brut []byte }

// parcourirBloc : comme lireBloc, sans copier les lignes.
func (m *Moteur) parcourirBloc(f *os.File, b bloc, filtre *filtre, t *tampons, voir func(*stockage.Ligne)) error {
	e, err := lireEntete(io.NewSectionReader(f, b.pos, maxEntete+16))
	if err != nil {
		return errBloc
	}
	if !filtre.blocPossible(e) {
		return nil
	}
	if cap(t.compresse) < e.compresse {
		t.compresse = make([]byte, e.compresse)
	}
	t.compresse = t.compresse[:e.compresse]
	if _, err := f.ReadAt(t.compresse, b.pos+int64(e.tailleEntete)); err != nil || crc32.Checksum(t.compresse, crc) != e.crcDonnees {
		return errBloc
	}
	if cap(t.brut) < e.brut {
		t.brut = make([]byte, 0, e.brut)
	}
	brut, err := m.dec.DecodeAll(t.compresse, t.brut[:0])
	if err != nil || len(brut) != e.brut {
		return errBloc
	}
	t.brut = brut
	if !filtre.brutPossible(brut) {
		return nil
	}
	return parcourirLignes(brut, e, voir)
}

// parcourirLignes : comme decoderLignes, mais la ligne montrée à voir est
// toujours la même et ses textes pointent dans b : rien ne doit en être gardé.
func parcourirLignes(b []byte, e *entete, voir func(*stockage.Ligne)) error {
	l := &lecteur{b: b}
	ln := stockage.Ligne{Champs: map[string]string{}}
	for i := 0; i < e.lignes; i++ {
		clear(ln.Champs)
		ln.T = e.tmin + int64(l.uvarint()) // #nosec G115 -- écart borné
		ln.Msg = l.chaineSansCopie()
		nc := l.entier(256)
		for j := 0; j < nc && l.err == nil; j++ {
			k := l.chaineSansCopie()
			ln.Champs[k] = l.chaineSansCopie()
		}
		if l.err != nil {
			return l.err
		}
		voir(&ln)
	}
	return nil
}

// chaineSansCopie : comme chaine, le texte pointe dans le tampon.
func (l *lecteur) chaineSansCopie() string {
	v := l.uvarint()
	if l.err != nil || v == 0 {
		return ""
	}
	if v > uint64(len(l.b)) {
		l.err = errBloc
		return ""
	}
	s := unsafe.String(&l.b[0], int(v)) // #nosec G103 G115 -- 1 ≤ v ≤ len(l.b) ; valable tant que le tampon n'est pas réécrit
	l.b = l.b[v:]
	return s
}
