// SPDX-License-Identifier: GPL-3.0-or-later

package journaux

import (
	"mirador-stack/internal/atomique"

	"encoding/json"
	"errors"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"slices"
	"time"

	"mirador-stack/internal/server/stockage"
)

// Logs d'une machine supprimée (SPEC § 228) : trois choix dans l'interface.
//
//   - garder : rien à faire ici, ils partent avec la rétention ;
//   - cacher (Masquer) : les lignes de la machine écrites jusqu'à
//     maintenant ne sortent plus d'aucune recherche (page Logs, export,
//     direct, fiches). Coût : une entrée en mémoire et dans masques.json.
//     Les octets restent sur le disque jusqu'à la rétention ;
//   - effacer (Effacer) : cacher tout de suite, puis réécrire en fond les
//     segments qui contiennent ces lignes, sans elles. Un segment est écrit
//     à côté (« .tmp »), puis remplace l'ancien d'un seul coup (rename) :
//     un arrêt au milieu laisse l'ancien fichier entier, le masque reste.
//
// Un nouveau venu du même nom n'est pas touché : seules les lignes
// d'AVANT l'instant de la suppression sont visées.

const fichierMasques = "masques.json"

// pauseReecriture : repos entre deux segments réécrits, pour laisser le
// disque aux écritures et aux recherches (effacement en tâche de fond).
var pauseReecriture = 50 * time.Millisecond

// chargerMasques lit masques.json (absent ou illisible : aucun masque).
func (m *Moteur) chargerMasques() {
	m.masques = map[string]int64{}
	b, err := os.ReadFile(filepath.Join(m.opt.Dossier, fichierMasques))
	if err != nil {
		return
	}
	if err := json.Unmarshal(b, &m.masques); err != nil {
		m.opt.Journal.Warn("liste des logs cachés illisible : ignorée", "erreur", err)
		m.masques = map[string]int64{}
	}
}

// ecrireMasques : masques.json réécrit (m.mu tenu), en retirant ceux que la
// rétention a rendus inutiles (plus aucune ligne d'avant ne reste).
func (m *Moteur) ecrireMasques() error {
	limite := m.opt.Maintenant().Add(-m.reglages.Retention).UnixMilli()
	for h, jusqu := range m.masques {
		if jusqu < limite {
			delete(m.masques, h)
		}
	}
	b, err := json.Marshal(m.masques)
	if err != nil {
		return err
	}
	// Écriture sûre (revue du 17/12) : après une coupure, l'ancienne liste
	// ou la nouvelle, jamais un fichier vide (logs cachés qui reviennent).
	return atomique.Ecrire(filepath.Join(m.opt.Dossier, fichierMasques), b, 0o600)
}

// copieMasques : copie pour une recherche (nil s'il n'y en a pas).
func (m *Moteur) copieMasques() map[string]int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.masques) == 0 {
		return nil
	}
	out := make(map[string]int64, len(m.masques))
	for h, t := range m.masques {
		out[h] = t
	}
	return out
}

// Masquer cache les lignes de la machine host écrites jusqu'à « jusqu ».
func (m *Moteur) Masquer(host string, jusqu time.Time) error {
	if host == "" {
		return errors.New("journaux : machine vide")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if t := jusqu.UnixMilli(); t > m.masques[host] {
		m.masques[host] = t
	}
	return m.ecrireMasques()
}

// Effacer cache tout de suite les lignes de host d'avant « jusqu », puis
// les retire du disque en tâche de fond (voir reecrire). Rend la main tout
// de suite ; le résultat est écrit dans le journal du serveur.
func (m *Moteur) Effacer(host string, jusqu time.Time) error {
	if err := m.Masquer(host, jusqu); err != nil {
		return err
	}
	m.fin.Add(1)
	go m.reecrire(host, jusqu.UnixMilli())
	return nil
}

// reecrire retire les lignes de host (T ≤ jusqu) de tous les segments.
//
// Un effacement à la fois (muEffacer) : les suivants attendent leur tour.
func (m *Moteur) reecrire(host string, jusqu int64) {
	defer m.fin.Done()
	m.muEffacer.Lock()
	defer m.muEffacer.Unlock()
	// Lignes encore en mémoire : retirées ; le reste est écrit et le
	// segment courant fermé, pour pouvoir le réécrire lui aussi.
	var lignes, segments int
	m.mu.Lock()
	for p := range m.enCours {
		t := &m.enCours[p]
		avant := len(t.lignes)
		t.lignes = slices.DeleteFunc(t.lignes, func(l stockage.Ligne) bool { return l.Champs["host"] == host && l.T <= jusqu })
		lignes += avant - len(t.lignes)
		t.taille = 0
		for i := range t.lignes {
			t.taille += tailleLigne(&t.lignes[i])
		}
	}
	_ = m.viderVerrou()
	m.fermerCourant()
	// Segment de l'heure en cours : plus jamais rouvert en écriture, la
	// suite va dans « …-2.seg ». Sans cela, la prochaine écriture (30 s au
	// plus) le rouvrait avant son tour et il n'était jamais réécrit
	// (revue du 17/12).
	heure := m.opt.Maintenant().UTC().Truncate(time.Hour).Unix()
	for _, f := range m.fichiers {
		if f.heure == heure {
			f.abandonne = true
		}
	}
	liste := slices.Clone(m.fichiers)
	m.mu.Unlock()

	for _, f := range liste {
		select {
		case <-m.arret:
			m.opt.Journal.Warn("effacement des logs interrompu (arrêt) : la suite reste cachée", "machine", host)
			return
		default:
		}
		if f.tmin > jusqu {
			continue
		}
		n, err := m.reecrireFichier(f, host, jusqu)
		if err != nil {
			m.opt.Journal.Error("effacement des logs : segment non réécrit (lignes restées cachées)", "fichier", f.chemin, "erreur", err)
			continue
		}
		if n > 0 {
			lignes += n
			segments++
			time.Sleep(pauseReecriture)
		}
	}
	m.Effaces.Add(uint64(lignes)) // #nosec G115 -- ≥ 0
	m.opt.Journal.Info("logs d'une machine supprimée effacés", "machine", host, "lignes", lignes, "segments", segments)
}

// blocsVises : un bloc au moins peut contenir des lignes de host d'avant
// jusqu (en-tête illisible : oui, la copie dira ce qu'il en est).
func blocsVises(src io.ReaderAt, blocs []bloc, host string, jusqu int64) bool {
	for _, b := range blocs {
		e, err := lireEntete(io.NewSectionReader(src, b.pos, maxEntete+16))
		if err != nil {
			return true
		}
		vals, connu := e.index["host"]
		if e.tmin <= jusqu && (!connu || vals == nil || slices.Contains(vals, host)) {
			return true
		}
	}
	return false
}

// errChange : segment modifié pendant la réécriture (écrit, purgé) : laissé.
var errChange = errors.New("segment modifié pendant la réécriture")

// errArret : serveur arrêté pendant l'attente du remplacement.
var errArret = errors.New("arrêt du serveur")

// prendreRemplace prend muRemplace en écriture sans bloquer les recherches.
// Un Lock() en attente (sauvegarde en cours, qui garde le verrou en lecture
// pendant toute sa copie, jusqu'à 2 h) bloquait tout nouveau RLock : la
// page Logs et les extraits de logs des alertes restaient figés jusqu'à la
// fin de la sauvegarde (revue du 17/12, SPEC § 232). TryLock, lui, ne fait
// pas attendre les lecteurs : on réessaie toutes les 200 ms. Faux si le
// serveur s'arrête pendant l'attente.
func (m *Moteur) prendreRemplace() bool {
	for !m.muRemplace.TryLock() {
		select {
		case <-m.arret:
			return false
		case <-time.After(200 * time.Millisecond):
		}
	}
	return true
}

// reecrireFichier : copie du segment sans les lignes visées, puis
// remplacement. Rend le nombre de lignes retirées (0 : fichier inchangé).
func (m *Moteur) reecrireFichier(f *fichier, host string, jusqu int64) (int, error) {
	m.mu.Lock()
	blocs, taille := slices.Clone(f.blocs), f.taille
	m.mu.Unlock()
	src, err := os.Open(f.chemin)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, nil // purgé entre-temps
		}
		return 0, err
	}
	defer src.Close()
	// Rien à retirer d'après les en-têtes : pas de copie (revue du 17/12 :
	// chaque segment des 30 jours était recopié en entier puis jeté).
	if !blocsVises(src, blocs, host, jusqu) {
		return 0, nil
	}
	// Nom temporaire reconnu par atomique.Nettoyer (retiré au démarrage
	// après un arrêt au milieu).
	dst, err := os.CreateTemp(filepath.Dir(f.chemin), "."+filepath.Base(f.chemin)+".tmp-*")
	if err != nil {
		return 0, err
	}
	tmp := dst.Name()
	garder := false
	defer func() {
		_ = dst.Close()
		if !garder {
			_ = os.Remove(tmp)
		}
	}()
	retirees := 0
	for _, b := range blocs {
		e, err := lireEntete(io.NewSectionReader(src, b.pos, maxEntete+16))
		if err != nil {
			return 0, errBloc
		}
		brut := make([]byte, e.tailleTotale)
		if _, err := src.ReadAt(brut, b.pos); err != nil {
			return 0, errBloc
		}
		// Bloc sans la machine (d'après l'en-tête) ou trop récent : copié tel quel.
		vals, connu := e.index["host"]
		if e.tmin > jusqu || (connu && vals != nil && !slices.Contains(vals, host)) {
			if _, err := dst.Write(brut); err != nil {
				return 0, err
			}
			continue
		}
		donnees := brut[e.tailleEntete:]
		if crc32.Checksum(donnees, crc) != e.crcDonnees {
			return 0, errBloc
		}
		texte, err := m.dec.DecodeAll(donnees, make([]byte, 0, e.brut))
		if err != nil || len(texte) != e.brut {
			return 0, errBloc
		}
		var restent []stockage.Ligne
		n := 0
		if err := decoderLignes(texte, e, func(l *stockage.Ligne) bool {
			if l.Champs["host"] == host && l.T <= jusqu {
				n++
			} else {
				restent = append(restent, *l)
			}
			return true
		}); err != nil {
			return 0, errBloc
		}
		switch {
		case n == 0:
			_, err = dst.Write(brut)
		case len(restent) > 0:
			nb, _, _ := m.encoderBloc(restent)
			_, err = dst.Write(nb)
		}
		if err != nil {
			return 0, err
		}
		retirees += n
	}
	if retirees == 0 {
		return 0, nil
	}
	if err := dst.Sync(); err != nil {
		return 0, err
	}
	// Remplacement sous verrou : seulement si le segment n'a pas bougé
	// (pas rouvert en écriture, pas grandi, pas purgé). muRemplace : pas
	// pendant une sauvegarde ni pendant qu'une recherche ouvre ses fichiers.
	if !m.prendreRemplace() {
		return 0, errArret
	}
	defer m.muRemplace.Unlock()
	m.mu.Lock()
	defer m.mu.Unlock()
	i := slices.Index(m.fichiers, f)
	if i < 0 || f.f != nil || f.taille != taille {
		return 0, errChange
	}
	if err := os.Rename(tmp, f.chemin); err != nil {
		return 0, err
	}
	garder = true
	atomique.SyncDossier(filepath.Dir(f.chemin))
	nf := &fichier{heure: f.heure, chemin: f.chemin, abandonne: f.abandonne}
	if err := m.indexer(nf); err != nil {
		return 0, err
	}
	if len(nf.blocs) == 0 {
		// Plus rien dedans : fichier retiré.
		m.fichiers = slices.Delete(m.fichiers, i, i+1)
		if err := os.Remove(f.chemin); err != nil && !errors.Is(err, os.ErrNotExist) {
			return retirees, err
		}
		return retirees, nil
	}
	m.fichiers[i] = nf
	return retirees, nil
}
