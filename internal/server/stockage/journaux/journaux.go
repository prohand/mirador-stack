// SPDX-License-Identifier: GPL-3.0-or-later

// Package journaux : moteur de stockage des logs de mirador-server
// (SPEC.md § 16.1, option (a), et § 16.6).
//
//   - un fichier par heure de réception (AAAAMMJJHH.seg ; la suite dans
//     « -2.seg », « -3.seg »… s'il atteint 1/16 du plafond), fait de blocs
//     compressés en zstd (~256 Kio de texte chacun) ;
//   - en-tête de chaque bloc : période, valeurs des champs indexés (machine,
//     job, niveau, unité…), filtre de Bloom des mots ;
//   - en mémoire : seulement la position et la période de chaque bloc
//     (~24 octets) et un résumé par fichier ; le reste est lu sur disque
//     quand une recherche en a besoin ;
//   - rétention et plafond de taille : suppression de fichiers entiers.
//
// Perte possible à l'arrêt brutal : le bloc en cours (≤ 30 s de logs). Un
// arrêt normal l'écrit.
//
// Disque plein ou en erreur (revue du 29/11) : le bloc en cours est gardé
// en mémoire (borné), Ecrire renvoie une erreur (503 pour l'agent, qui garde
// son lot) jusqu'au prochain vidage réussi, et une écriture partielle est
// effacée (ou le segment abandonné) pour ne jamais laisser d'octets orphelins.
package journaux

import (
	"mirador-stack/internal/atomique"

	"bufio"
	"context"
	"errors"
	"fmt"
	"hash/crc32"
	"hash/fnv"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/klauspost/compress/zstd"

	"mirador-stack/internal/server/heuresure"
	"mirador-stack/internal/server/stockage"
)

// Reglages modifiables à chaud (interface, étape 5).
type Reglages struct {
	Retention time.Duration
	MaxOctets int64 // 0 = pas de plafond
}

// Options d'ouverture.
type Options struct {
	Dossier    string
	Reglages   Reglages
	TailleBloc int           // texte avant compression (défaut 256 Kio)
	Vidage     time.Duration // écriture du bloc en cours au plus tard après (défaut 30 s)
	// Partitions : blocs en cours séparés par machine (hachage de « host »).
	// Grand parc (SPEC § 141) : un bloc ne liste ses machines que s'il en a
	// au plus 64 ; avec des centaines de machines mélangées, une recherche
	// sur une machine lisait tous les blocs. 1 (défaut) : un seul bloc en
	// cours, comme avant.
	Partitions int
	Journal    *slog.Logger
	Maintenant func() time.Time
}

// tampon : lignes pas encore écrites d'une partition.
type tampon struct {
	lignes []stockage.Ligne
	taille int
	debut  time.Time
}

// PartitionsPour : partitions conseillées pour n machines (~48 par bloc,
// sous la limite des 64 valeurs listées dans l'en-tête ; une seule, comme
// avant, tant que le parc tient dans un bloc).
func PartitionsPour(n int) int {
	if n <= maxValeursIndex {
		return 1
	}
	return (n + 47) / 48
}

// Moteur : fichiers de segments et index en mémoire.
type Moteur struct {
	opt Options
	enc *zstd.Encoder
	dec *zstd.Decoder

	mu sync.Mutex
	// muEffacer : un seul effacement à la fois (revue du 17/12 : deux
	// réécritures en même temps écrivaient le même fichier temporaire et
	// mélangeaient les segments). muRemplace : pris en écriture pour
	// remplacer un segment réécrit, en lecture par la sauvegarde et par la
	// recherche le temps d'ouvrir leurs fichiers (positions et tailles
	// lues dans l'index valables pour le fichier ouvert). Ordre : muEffacer,
	// puis muRemplace, puis mu.
	muEffacer  sync.Mutex
	muRemplace sync.RWMutex
	reglages   Reglages
	fichiers   []*fichier // triés par heure
	enCours    []tampon   // un par partition

	arret chan struct{}
	// arrivees : fermé (puis remplacé) à chaque écriture de lignes : réveille
	// les pages de logs en direct (SPEC § 99).
	arrivees chan struct{}
	// regardeLe : dernière demande d'Arrivees (voir Regarde).
	regardeLe atomic.Int64
	fin       sync.WaitGroup

	// Compteurs (métriques internes, partie 7).
	Lignes, Blocs, BlocsAbimes atomic.Uint64
	// LignesPerdues : lignes déjà acceptées puis jetées parce que le disque
	// refusait d'écrire et que le tampon gardé dépassait sa borne.
	LignesPerdues atomic.Uint64
	// Sante : dernière écriture réussie, échecs (revue du 29/11, S3).
	Sante stockage.Sante

	// Écriture sur disque en échec (revue du 29/11, S1), m.mu tenu.
	echec     error     // dernier échec, tant qu'un vidage complet n'a pas réussi
	essaiLe   time.Time // dernier essai de vidage
	journalLe time.Time // dernière ligne de journal sur un échec (au plus 1 par minute)
	longueurs []int     // Ecrire : lignes de chaque tampon avant le lot (réutilisé)

	// vus : valeurs vues des champs proposés en liste dans la page Logs
	// (champ → valeur → dernière fois, ms). En mémoire seulement : la
	// liste se remplit de nouveau après un redémarrage, au fil des lignes.
	vus map[string]map[string]int64
	// heuresVues : tampon de oublierValeurs (évite une allocation).
	heuresVues []int64

	// masques : machines dont les logs sont cachés (machine supprimée,
	// SPEC § 228) : nom → lignes cachées jusqu'à cet instant (ms), gardé
	// dans masques.json ; oublié quand la rétention a tout effacé.
	masques map[string]int64
	// Effaces : lignes retirées par la réécriture des segments (Effacer).
	Effaces atomic.Uint64
}

// ChampsListes : champs dont les valeurs vues sont gardées pour les listes.
var ChampsListes = []string{"job", "level", "unit", "container"}

// maxValeursVues : au-delà, les valeurs les plus anciennes sont oubliées.
const maxValeursVues = 500

// noterValeurs (m.mu tenu).
func (m *Moteur) noterValeurs(l *stockage.Ligne) {
	if m.vus == nil {
		m.vus = map[string]map[string]int64{}
	}
	for _, ch := range ChampsListes {
		v, ok := l.Champs[ch]
		if !ok || v == "" || len(v) > 200 {
			continue
		}
		vals := m.vus[ch]
		if vals == nil {
			vals = map[string]int64{}
			m.vus[ch] = vals
		}
		if _, connu := vals[v]; !connu && len(vals) >= maxValeursVues {
			m.oublierValeurs(vals)
		}
		vals[v] = l.T
	}
}

// oublieesParTour : valeurs oubliées d'un coup quand une liste est pleine.
const oublieesParTour = maxValeursVues / 5

// oublierValeurs (m.mu tenu) : oublie d'un coup les oublieesParTour
// valeurs les plus anciennes. SPEC § 181 (revue du 10/12) : avant, la plus
// ancienne seule, cherchée parmi les 500, pour CHAQUE valeur nouvelle : des
// logs dont l'unité change à chaque ligne coûtaient un parcours de 500
// entrées par ligne, sous le verrou des logs. Maintenant un tri de 500
// heures toutes les 100 valeurs nouvelles (~50 opérations par valeur,
// 10 fois moins). Heures égales : approximatif (sans effet sur la liste).
func (m *Moteur) oublierValeurs(vals map[string]int64) {
	ts := m.heuresVues[:0]
	for _, t := range vals {
		ts = append(ts, t)
	}
	slices.Sort(ts)
	m.heuresVues = ts // tampon réutilisé (4 Kio)
	seuil, n := ts[min(oublieesParTour, len(ts))-1], 0
	for k, t := range vals {
		if t <= seuil && n < oublieesParTour {
			delete(vals, k)
			n++
		}
	}
}

// ValeursVues : valeurs vues d'un champ (ChampsListes), triées.
func (m *Moteur) ValeursVues(champ string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, 0, len(m.vus[champ]))
	for v := range m.vus[champ] {
		out = append(out, v)
	}
	sort.Strings(out)
	return out
}

// fichier : un segment d'une heure.
type fichier struct {
	heure  int64 // début de l'heure (s Unix)
	chemin string
	taille int64
	blocs  []bloc
	tmin   int64
	tmax   int64
	f      *os.File // ouvert en écriture tant que c'est l'heure courante
	// abandonne : ne plus jamais écrire dans ce fichier (écriture partielle
	// impossible à effacer, ou fin abîmée impossible à couper). Ses blocs
	// complets restent lisibles ; la suite de l'heure va dans « …-2.seg ».
	abandonne bool
}

// bloc : ce qui reste en mémoire d'un bloc.
type bloc struct {
	pos, tmin, tmax int64
}

// Ouvrir relit les segments existants (en-têtes seulement) et lance la tâche
// de fond (vidage, rotation, rétention).
func Ouvrir(opt Options) (*Moteur, error) {
	if opt.Reglages.Retention <= 0 {
		opt.Reglages.Retention = 30 * 24 * time.Hour
	}
	if opt.TailleBloc <= 0 {
		opt.TailleBloc = 256 << 10
	}
	if opt.Vidage <= 0 {
		opt.Vidage = 30 * time.Second
	}
	if opt.Partitions <= 0 {
		opt.Partitions = 1
	}
	if opt.Journal == nil {
		opt.Journal = slog.New(slog.DiscardHandler)
	}
	if opt.Maintenant == nil {
		opt.Maintenant = heuresure.Maintenant
	}
	if err := os.MkdirAll(opt.Dossier, 0o750); err != nil {
		return nil, err
	}
	// Un cran de compression de plus (SPEC § 518) : 12 % de place en moins,
	// 3 Mo de mémoire en plus. Les blocs déjà écrits se lisent pareil.
	// Fenêtre à la mesure des blocs (SPEC § 523) : par défaut 8 Mio, donc
	// 16 Mio réservés pour des blocs de 256 Kio. Même place sur le disque.
	enc, err := zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedBetterCompression), zstd.WithEncoderConcurrency(1),
		zstd.WithWindowSize(fenetreCompression))
	if err != nil {
		return nil, err
	}
	dec, err := zstd.NewReader(nil, zstd.WithDecoderConcurrency(2), zstd.WithDecoderMaxMemory(maxBrut))
	if err != nil {
		return nil, err
	}
	m := &Moteur{opt: opt, enc: enc, dec: dec, reglages: opt.Reglages, arret: make(chan struct{}), arrivees: make(chan struct{}),
		enCours: make([]tampon, opt.Partitions)}
	if err := m.relire(); err != nil {
		return nil, err
	}
	m.chargerMasques()
	m.fin.Add(1)
	go m.boucle()
	return m, nil
}

// relire charge l'index des segments présents. Un bloc abîmé en fin de
// fichier (arrêt brutal pendant l'écriture) est coupé.
//
// Revue du 29/11 (S7) : un segment illisible ne bloque plus le démarrage du
// serveur. Il est compté (BlocsAbimes), journalisé et renommé
// « ….seg.abime » (à examiner à la main), et le serveur démarre.
func (m *Moteur) relire() error {
	// Restes d'un arrêt au milieu d'un effacement ou de l'écriture des
	// masques (revue du 17/12 : jamais retirés, place perdue).
	if n := atomique.Nettoyer(m.opt.Dossier); n > 0 {
		m.opt.Journal.Info("fichiers temporaires de logs retirés", "nombre", n)
	}
	entrees, err := os.ReadDir(m.opt.Dossier)
	if err != nil {
		return err
	}
	for _, e := range entrees {
		nom := e.Name()
		if e.IsDir() || !strings.HasSuffix(nom, ".seg") {
			continue
		}
		h, ok := heureSegment(nom)
		if !ok {
			continue
		}
		f := &fichier{heure: h.Unix(), chemin: filepath.Join(m.opt.Dossier, nom)}
		if err := m.indexer(f); err != nil {
			m.BlocsAbimes.Add(1)
			m.opt.Journal.Error("segment de logs illisible, mis de côté", "fichier", f.chemin, "erreur", err)
			if err := os.Rename(f.chemin, f.chemin+".abime"); err != nil {
				m.opt.Journal.Error("segment de logs illisible non renommé : ignoré", "fichier", f.chemin, "erreur", err)
			}
			continue
		}
		if len(f.blocs) > 0 {
			m.fichiers = append(m.fichiers, f)
		} else if err := os.Remove(f.chemin); err != nil {
			// Fichier vide qu'on ne peut pas supprimer : ignoré (il ne
			// contient rien), le démarrage continue.
			m.opt.Journal.Warn("segment de logs vide non supprimé", "fichier", f.chemin, "erreur", err)
		}
	}
	sort.Slice(m.fichiers, func(i, j int) bool {
		a, b := m.fichiers[i], m.fichiers[j]
		if a.heure != b.heure {
			return a.heure < b.heure
		}
		return numeroSegment(filepath.Base(a.chemin)) < numeroSegment(filepath.Base(b.chemin))
	})
	return nil
}

// heureSegment : heure d'un nom de segment « AAAAMMJJHH.seg » ou
// « AAAAMMJJHH-n.seg » (suite de l'heure, voir plein et fichier.abandonne).
func heureSegment(nom string) (time.Time, bool) {
	base, ok := strings.CutSuffix(nom, ".seg")
	if !ok {
		return time.Time{}, false
	}
	if i := strings.IndexByte(base, '-'); i >= 0 {
		if n, err := strconv.Atoi(base[i+1:]); err != nil || n < 2 {
			return time.Time{}, false
		}
		base = base[:i]
	}
	h, err := time.ParseInLocation("2006010215", base, time.UTC)
	return h, err == nil
}

// numeroSegment : 1 pour « AAAAMMJJHH.seg », n pour « AAAAMMJJHH-n.seg ».
func numeroSegment(nom string) int {
	base := strings.TrimSuffix(nom, ".seg")
	if i := strings.IndexByte(base, '-'); i >= 0 {
		if n, err := strconv.Atoi(base[i+1:]); err == nil {
			return n
		}
	}
	return 1
}

func (m *Moteur) indexer(f *fichier) error {
	fd, err := os.Open(f.chemin)
	if err != nil {
		return err
	}
	defer fd.Close()
	r := bufio.NewReaderSize(fd, 64<<10)
	var pos int64
	for {
		e, err := lireEntete(r)
		if errors.Is(err, io.EOF) {
			break
		}
		if err == nil {
			_, err = r.Discard(e.compresse)
			if err != nil {
				err = errBloc
			}
		}
		if err != nil {
			// Fin abîmée : on coupe le fichier au dernier bloc complet.
			m.BlocsAbimes.Add(1)
			m.opt.Journal.Warn("fin de segment abîmée, coupée", "fichier", f.chemin, "position", pos)
			if err := tronquer(f.chemin, pos); err != nil {
				// Revue du 29/11 (S7) : ne bloque plus le démarrage. Les blocs
				// complets restent lisibles ; on n'écrit plus jamais dans ce
				// fichier (la fin abîmée resterait au milieu).
				m.opt.Journal.Error("fin de segment abîmée impossible à couper : segment gardé en lecture seule",
					"fichier", f.chemin, "erreur", err)
				f.abandonne = true
			}
			break
		}
		f.ajouterBloc(bloc{pos: pos, tmin: e.tmin, tmax: e.tmax})
		pos += int64(e.tailleTotale)
	}
	f.taille = pos
	return nil
}

// tronquer : os.Truncate, remplaçable dans les tests (erreur simulée).
var tronquer = os.Truncate

func (f *fichier) ajouterBloc(b bloc) {
	if len(f.blocs) == 0 || b.tmin < f.tmin {
		f.tmin = b.tmin
	}
	if len(f.blocs) == 0 || b.tmax > f.tmax {
		f.tmax = b.tmax
	}
	f.blocs = append(f.blocs, b)
}

// Ecrire ajoute des lignes au bloc en cours ; il est écrit sur disque quand il
// atteint TailleBloc (ou après Vidage, par la tâche de fond).
//
// Revue du 29/11 (S1) : tant que l'écriture sur disque échoue, Ecrire
// renvoie une erreur (503 pour l'agent, qui garde son lot et le renverra).
// Si l'écriture échoue pendant ce lot, ses lignes encore en mémoire sont
// retirées : le lot sera renvoyé en entier, sans doublon (sauf la partie
// déjà écrite sur disque d'un autre tampon, cas rare : grand parc).
func (m *Moteur) Ecrire(_ context.Context, lignes []stockage.Ligne) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.echec != nil {
		return fmt.Errorf("stockage des logs indisponible (écriture sur disque en échec) : %w", m.echec)
	}
	// Longueur de chaque tampon avant le lot (pour retirer le lot en cas d'échec).
	if cap(m.longueurs) < len(m.enCours) {
		m.longueurs = make([]int, len(m.enCours))
	}
	avant := m.longueurs[:len(m.enCours)]
	for q := range m.enCours {
		avant[q] = len(m.enCours[q].lignes)
	}
	for i := range lignes {
		p := m.partition(&lignes[i])
		t := &m.enCours[p]
		if len(t.lignes) == 0 {
			t.debut = m.opt.Maintenant()
		}
		t.lignes = append(t.lignes, lignes[i])
		m.noterValeurs(&lignes[i])
		t.taille += tailleLigne(&lignes[i])
		if t.taille >= m.opt.TailleBloc {
			if err := m.viderPartition(p); err != nil {
				m.retirerLot(avant)
				m.bornerTampons()
				return err
			}
			avant[p] = 0 // tampon écrit : ce qui suit vient de ce lot
		}
	}
	m.Lignes.Add(uint64(len(lignes)))
	if len(lignes) > 0 {
		close(m.arrivees)
		m.arrivees = make(chan struct{})
	}
	return nil
}

// tailleLigne : place estimée d'une ligne dans le bloc (texte avant compression).
func tailleLigne(l *stockage.Ligne) int {
	n := len(l.Msg) + 40
	for k, v := range l.Champs {
		n += len(k) + len(v)
	}
	return n
}

// retirerLot remet chaque tampon à sa longueur d'avant le lot (m.mu tenu).
func (m *Moteur) retirerLot(avant []int) {
	for q := range m.enCours {
		t := &m.enCours[q]
		if len(t.lignes) <= avant[q] {
			continue
		}
		clear(t.lignes[avant[q]:])
		t.lignes = t.lignes[:avant[q]]
		if len(t.lignes) == 0 {
			*t = tampon{}
			continue
		}
		t.taille = 0
		for i := range t.lignes {
			t.taille += tailleLigne(&t.lignes[i])
		}
	}
}

// bornerTampons : disque en panne, les lignes déjà acceptées restent en
// mémoire, au plus 4 blocs par tampon ; au-delà, les plus anciennes sont
// jetées et comptées (LignesPerdues). m.mu tenu.
func (m *Moteur) bornerTampons() {
	borne := 4 * m.opt.TailleBloc
	for q := range m.enCours {
		t := &m.enCours[q]
		if t.taille <= borne {
			continue
		}
		i := 0
		for t.taille > borne && i < len(t.lignes) {
			t.taille -= tailleLigne(&t.lignes[i])
			i++
		}
		t.lignes = append([]stockage.Ligne(nil), t.lignes[i:]...) // rend la mémoire des lignes jetées
		m.LignesPerdues.Add(uint64(i))                            // #nosec G115 -- i ≥ 0
		m.opt.Journal.Error("logs en attente d'écriture jetés (disque en panne, tampon plein)", "lignes", i)
	}
}

// Arrivees : canal fermé à la prochaine écriture de lignes (logs en direct,
// SPEC § 99). À redemander après chaque réveil.
func (m *Moteur) Arrivees() <-chan struct{} {
	m.regardeLe.Store(time.Now().UnixNano())
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.arrivees
}

// Regarde : une page de logs en direct est ouverte (elle redemande Arrivees
// toutes les 15 s au moins).
func (m *Moteur) Regarde() bool {
	return time.Since(time.Unix(0, m.regardeLe.Load())) < 45*time.Second
}

// partition : tampon d'une ligne (même machine, même tampon).
func (m *Moteur) partition(l *stockage.Ligne) int {
	if len(m.enCours) <= 1 {
		return 0
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(l.Champs["host"]))
	return int(h.Sum32() % uint32(len(m.enCours))) // #nosec G115 -- len(m.enCours) petit et positif
}

// viderVerrou écrit tous les blocs en cours (m.mu tenu). Si tout est
// écrit, l'état « en échec » est levé : Ecrire accepte de nouveau les lots.
func (m *Moteur) viderVerrou() error {
	var errs []error
	for p := range m.enCours {
		errs = append(errs, m.viderPartition(p))
	}
	err := errors.Join(errs...)
	if err != nil {
		m.bornerTampons()
		return err
	}
	if m.echec != nil {
		m.opt.Journal.Info("écriture des logs rétablie")
		m.echec = nil
	}
	return nil
}

// lignesEnCours : copie des lignes pas encore écrites (m.mu tenu).
func (m *Moteur) lignesEnCours() []stockage.Ligne {
	var out []stockage.Ligne
	for _, t := range m.enCours {
		out = append(out, t.lignes...)
	}
	return out
}

// encoderBloc : bloc complet (en-tête et données compressées) des lignes,
// prêt à écrire, avec sa période. Sert à l'écriture courante et à la
// réécriture d'un segment (effacement des logs d'une machine, SPEC § 228).
func (m *Moteur) encoderBloc(lignes []stockage.Ligne) (b []byte, tmin, tmax int64) {
	e := &entete{tmin: lignes[0].T, tmax: lignes[0].T, lignes: len(lignes), index: map[string][]string{}}
	valeurs := map[string]map[string]struct{}{}
	motsBloc := map[string]struct{}{}
	for i := range lignes {
		l := &lignes[i]
		e.tmin, e.tmax = min(e.tmin, l.T), max(e.tmax, l.T)
		for _, nom := range champsIndexes {
			v, ok := l.Champs[nom]
			if !ok {
				continue
			}
			ens := valeurs[nom]
			if ens == nil {
				ens = map[string]struct{}{}
				valeurs[nom] = ens
			}
			if len(ens) <= maxValeursIndex {
				ens[v] = struct{}{}
			}
		}
		if len(motsBloc) < 1<<16 {
			mots(l.Msg, func(w string) { motsBloc[w] = struct{}{} })
			adresses(l.Msg, func(ip string) { motsBloc[ip] = struct{}{} })
		}
	}
	for _, nom := range champsIndexes {
		ens, ok := valeurs[nom]
		switch {
		case !ok:
			e.index[nom] = []string{} // champ absent de tout le bloc
		case len(ens) > maxValeursIndex:
			e.index[nom] = nil // trop de valeurs : non listées
		default:
			vals := make([]string, 0, len(ens))
			for v := range ens {
				vals = append(vals, v)
			}
			sort.Strings(vals)
			e.index[nom] = vals
		}
	}
	if len(motsBloc) >= 1<<16 {
		e.bloomK, e.bloom = 0, nil // trop de mots : pas de filtre, le bloc sera lu
	} else {
		e.bloomK, e.bloom = nouveauBloom(motsBloc)
	}
	brut := encoderLignes(nil, lignes, e.tmin)
	donnees := m.enc.EncodeAll(brut, nil)
	e.brut, e.compresse = len(brut), len(donnees)
	e.crcDonnees = crc32.Checksum(donnees, crc)
	tete := encoderEntete(e)
	return append(tete, donnees...), e.tmin, e.tmax
}

// viderPartition écrit le bloc en cours d'une partition (m.mu tenu).
func (m *Moteur) viderPartition(p int) error {
	if len(m.enCours[p].lignes) == 0 {
		return nil
	}
	// Le tampon n'est vidé qu'après l'écriture réussie (revue du 29/11, S1) :
	// avant, un disque plein perdait des lignes déjà acquittées.
	lignes := m.enCours[p].lignes
	bloc1, tmin, tmax := m.encoderBloc(lignes)

	f, err := m.fichierCourant()
	if err != nil {
		return m.echecEcriture(err)
	}
	// Une seule écriture : en-tête et données ensemble.
	if _, err := ecrireBloc(f.f, bloc1); err != nil {
		m.effacerEcriture(f)
		return m.echecEcriture(err)
	}
	f.ajouterBloc(bloc{pos: f.taille, tmin: tmin, tmax: tmax})
	f.taille += int64(len(bloc1))
	m.enCours[p] = tampon{}
	m.Blocs.Add(1)
	m.Sante.Reussite(m.opt.Maintenant())
	return nil
}

// reessaiEcriture : après un échec, intervalle entre deux essais de vidage
// par la tâche de fond (le bloc est compressé de nouveau à chaque essai).
const reessaiEcriture = 5 * time.Second

// echecEcriture note un échec d'écriture (m.mu tenu) : Ecrire refusera les
// lots jusqu'au prochain vidage réussi. Une ligne de journal au plus par
// minute (pas d'inondation pendant une panne de disque).
func (m *Moteur) echecEcriture(err error) error {
	t := m.opt.Maintenant()
	m.Sante.Echec(t)
	m.echec, m.essaiLe = err, t
	if m.journalLe.IsZero() || t.Sub(m.journalLe) >= time.Minute {
		m.journalLe = t
		m.opt.Journal.Error("écriture d'un bloc de logs impossible : lots refusés (les agents les gardent) jusqu'au retour du disque",
			"erreur", err, "echecs", m.Sante.Echecs.Load())
	}
	return err
}

// effacerEcriture : Write a échoué, peut-être après avoir écrit une partie
// du bloc (revue du 29/11, S2). Ces octets orphelins décaleraient le bloc
// suivant et, au redémarrage, tout ce qui suit serait coupé. On revient à
// la taille connue ; si c'est impossible, ce segment est abandonné (fermé,
// plus jamais rouvert en écriture) et la suite ira dans un nouveau fichier
// (« AAAAMMJJHH-2.seg »). Au redémarrage, la fin orpheline du segment
// abandonné est coupée par indexer.
func (m *Moteur) effacerEcriture(f *fichier) {
	err := couper(f.f, f.taille)
	if err == nil {
		return
	}
	m.opt.Journal.Error("écriture partielle impossible à effacer : segment abandonné", "fichier", f.chemin, "erreur", err)
	_ = f.f.Close()
	f.f, f.abandonne = nil, true
}

// ecrireBloc et couper : (*os.File).Write et Truncate, remplaçables dans
// les tests (disque plein, écriture partielle simulés).
var (
	ecrireBloc = func(f *os.File, b []byte) (int, error) { return f.Write(b) }
	couper     = func(f *os.File, taille int64) error { return f.Truncate(taille) }
)

// fichierCourant renvoie le segment de l'heure de réception, en le créant
// (et en fermant le précédent) si besoin.
func (m *Moteur) fichierCourant() (*fichier, error) {
	h := m.opt.Maintenant().UTC().Truncate(time.Hour)
	n := len(m.fichiers)
	if n > 0 && m.fichiers[n-1].heure == h.Unix() && m.fichiers[n-1].f != nil {
		if !m.plein(m.fichiers[n-1]) {
			return m.fichiers[n-1], nil
		}
		// Segment plein : la suite de l'heure va dans un nouveau segment.
		f, err := m.nouveauSegment(h)
		if err == nil {
			return f, nil
		}
		// Création impossible (plus d'inode…) : on continue dans le segment
		// plein, aucun lot n'est refusé pour cela. Nouvel essai au prochain bloc.
		if t := m.opt.Maintenant(); t.Sub(m.journalLe) >= time.Minute {
			m.journalLe = t
			m.opt.Journal.Warn("nouveau segment de logs impossible : suite dans le segment plein", "erreur", err)
		}
		return m.fichiers[n-1], nil
	}
	m.fermerCourant()
	if n > 0 && m.fichiers[n-1].heure == h.Unix() && !m.fichiers[n-1].abandonne {
		// Reprise après redémarrage (ou après une erreur d'ouverture) dans
		// la même heure : on continue CE fichier.
		f := m.fichiers[n-1]
		fd, err := os.OpenFile(f.chemin, os.O_WRONLY|os.O_APPEND, 0o600) // #nosec G304 -- chemin de l'index
		if err != nil {
			return nil, err
		}
		f.f = fd
		return f, nil
	}
	return m.nouveauSegment(h)
}

// plein : le segment a atteint 1/16 du plafond (1 Mio au moins). La purge ne
// touche jamais au segment en cours : sans cette limite, le plafond ne valait
// rien avant le changement d'heure et une seule machine pouvait remplir le
// disque. Sans plafond (0) : un seul fichier par heure.
func (m *Moteur) plein(f *fichier) bool {
	return m.reglages.MaxOctets > 0 && f.taille >= max(m.reglages.MaxOctets/16, 1<<20)
}

// nouveauSegment crée le segment suivant de l'heure h, ferme le précédent et
// purge aussitôt (m.mu tenu) : les logs ne dépassent le plafond que du
// segment en cours (un segment plein, à un ou deux blocs près).
func (m *Moteur) nouveauSegment(h time.Time) (*fichier, error) {
	chemin := m.cheminLibre(h)
	fd, err := os.OpenFile(chemin, os.O_CREATE|os.O_EXCL|os.O_WRONLY|os.O_APPEND, 0o600) // #nosec G304 -- nom fabriqué ici
	if err != nil {
		return nil, err
	}
	m.fermerCourant()
	f := &fichier{heure: h.Unix(), chemin: chemin, f: fd}
	m.fichiers = append(m.fichiers, f)
	if err := m.purgerVerrou(); err != nil {
		m.opt.Journal.Error("purge des logs", "erreur", err)
	}
	return f, nil
}

// cheminLibre : « AAAAMMJJHH.seg », puis « AAAAMMJJHH-2.seg », « -3 »… si
// l'heure a déjà un segment (plein, ou abandonné après une écriture
// partielle). Toujours après le dernier numéro de l'heure : reprendre le nom
// d'un segment purgé mettrait les lignes les plus récentes en tête au
// redémarrage (purgées en premier) et tromperait une sauvegarde en cours.
func (m *Moteur) cheminLibre(h time.Time) string {
	racine := filepath.Join(m.opt.Dossier, h.Format("2006010215"))
	dernier := 0
	for _, f := range m.fichiers {
		if f.heure == h.Unix() {
			dernier = max(dernier, numeroSegment(filepath.Base(f.chemin)))
		}
	}
	for i := dernier + 1; ; i++ {
		chemin := racine + ".seg"
		if i > 1 {
			chemin = racine + "-" + strconv.Itoa(i) + ".seg"
		}
		if _, err := os.Lstat(chemin); errors.Is(err, os.ErrNotExist) {
			return chemin
		}
	}
}

// fermerCourant : fsync puis fermeture du segment ouvert.
func (m *Moteur) fermerCourant() {
	for _, f := range m.fichiers {
		if f.f != nil {
			if err := errors.Join(f.f.Sync(), f.f.Close()); err != nil {
				m.opt.Journal.Error("fermeture d'un segment de logs", "fichier", f.chemin, "erreur", err)
			}
			f.f = nil
		}
	}
}

// ReglerPartitions : nombre de tampons par machine, à chaud (taille du
// parc, SPEC § 141). Les blocs en cours sont écrits avant le changement.
func (m *Moteur) ReglerPartitions(n int) error {
	n = max(1, n)
	m.mu.Lock()
	defer m.mu.Unlock()
	if n == len(m.enCours) {
		return nil
	}
	err := m.viderVerrou()
	var restes []stockage.Ligne
	if err != nil {
		restes = m.lignesEnCours() // disque en panne : rien n'est jeté
	}
	m.enCours = make([]tampon, n)
	maintenant := m.opt.Maintenant()
	for i := range restes {
		t := &m.enCours[m.partition(&restes[i])]
		if len(t.lignes) == 0 {
			t.debut = maintenant
		}
		t.lignes = append(t.lignes, restes[i])
		t.taille += tailleLigne(&restes[i])
	}
	m.bornerTampons()
	return err
}

// Vider écrit le bloc en cours (arrêt, tests).
func (m *Moteur) Vider() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.viderVerrou()
}

// Fermer écrit le bloc en cours et ferme les fichiers.
func (m *Moteur) Fermer() error {
	close(m.arret)
	m.fin.Wait()
	m.mu.Lock()
	defer m.mu.Unlock()
	err := m.viderVerrou()
	m.fermerCourant()
	err = errors.Join(err, m.enc.Close())
	m.dec.Close()
	return err
}

// Regler change la rétention et le plafond à chaud (appliqués à la minute).
func (m *Moteur) Regler(r Reglages) error {
	if r.Retention <= 0 || r.MaxOctets < 0 {
		return errors.New("réglages de rétention des logs invalides")
	}
	m.mu.Lock()
	m.reglages = r
	m.mu.Unlock()
	return m.Purger()
}

// Segment : un fichier et la taille à copier (le fichier ne fait que
// grandir : copier jusqu'à cette taille donne un état cohérent).
type Segment struct {
	Nom, Chemin string
	Taille      int64
	// Contenu : fichier lu en mémoire (masques.json, quelques octets) ;
	// nil : lire Chemin.
	Contenu []byte
}

// Segments écrit le bloc en cours puis renvoie la liste figée des fichiers.
// Sert à la sauvegarde. Tant que liberer n'est pas appelé, aucun segment
// n'est remplacé par un effacement (SPEC § 228) : les tailles restent
// justes pendant la copie (revue du 17/12 : la sauvegarde échouait).
func (m *Moteur) Segments() (segs []Segment, liberer func(), err error) {
	m.muRemplace.RLock()
	liberer = sync.OnceFunc(m.muRemplace.RUnlock)
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.viderVerrou(); err != nil {
		liberer()
		return nil, func() {}, err
	}
	out := make([]Segment, 0, len(m.fichiers)+1)
	for _, f := range m.fichiers {
		out = append(out, Segment{Nom: filepath.Base(f.chemin), Chemin: f.chemin, Taille: f.taille})
	}
	// Logs cachés (SPEC § 228) : sauvegardés avec les segments, sinon une
	// restauration les ferait réapparaître. Lu ici (sous m.mu, qui garde
	// aussi son écriture) : la copie ne peut pas tomber entre deux versions.
	chemin := filepath.Join(m.opt.Dossier, fichierMasques)
	if b, err := os.ReadFile(chemin); err == nil { // #nosec G304 -- fichier du moteur
		out = append(out, Segment{Nom: fichierMasques, Chemin: chemin, Taille: int64(len(b)), Contenu: b})
	}
	return out, liberer, nil
}

// Taille renvoie l'espace disque occupé (octets).
func (m *Moteur) Taille() int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	var n int64
	for _, f := range m.fichiers {
		n += f.taille
	}
	return n
}

func (m *Moteur) boucle() {
	defer m.fin.Done()
	t := time.NewTicker(time.Second)
	defer t.Stop()
	derniereP := time.Time{}
	for {
		select {
		case <-m.arret:
			return
		case <-t.C:
		}
		maintenant := m.opt.Maintenant()
		m.mu.Lock()
		if m.echec != nil {
			// Disque en échec : nouvel essai de tout écrire toutes les 5 s
			// (journal fait par echecEcriture, au plus une ligne par minute).
			if maintenant.Sub(m.essaiLe) >= reessaiEcriture {
				_ = m.viderVerrou()
			}
		} else {
			echec := false
			for p, t := range m.enCours {
				if len(t.lignes) > 0 && maintenant.Sub(t.debut) >= m.opt.Vidage {
					echec = m.viderPartition(p) != nil || echec
				}
			}
			if echec {
				m.bornerTampons()
			}
		}
		// Changement d'heure : le segment précédent est fermé (fsync).
		if n := len(m.fichiers); n > 0 && m.fichiers[n-1].f != nil &&
			m.fichiers[n-1].heure != maintenant.UTC().Truncate(time.Hour).Unix() {
			m.fermerCourant()
		}
		m.mu.Unlock()
		if maintenant.Sub(derniereP) >= time.Minute {
			derniereP = maintenant
			if err := m.Purger(); err != nil {
				m.opt.Journal.Error("purge des logs", "erreur", err)
			}
		}
	}
}

// Purger supprime les segments entiers hors rétention, puis les plus anciens
// tant que le plafond de taille est dépassé (jamais le segment en cours).
func (m *Moteur) Purger() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.purgerVerrou()
}

// purgerVerrou : Purger, m.mu tenu.
func (m *Moteur) purgerVerrou() error {
	limite := heuresure.PourPurger(m.opt.Maintenant()).Add(-m.reglages.Retention).UnixMilli()
	var total int64
	for _, f := range m.fichiers {
		total += f.taille
	}
	var errs []error
	garde := m.fichiers[:0]
	for i, f := range m.fichiers {
		dernier := i == len(m.fichiers)-1
		finHeure := (f.heure + 3600) * 1000
		tropVieux := finHeure <= limite && f.tmax < limite
		tropGros := m.reglages.MaxOctets > 0 && total > m.reglages.MaxOctets
		if !dernier && f.f == nil && (tropVieux || tropGros) {
			if err := os.Remove(f.chemin); err != nil && !errors.Is(err, os.ErrNotExist) {
				errs = append(errs, err)
				garde = append(garde, f)
				continue
			}
			total -= f.taille
			continue
		}
		garde = append(garde, f)
	}
	clear(m.fichiers[len(garde):])
	m.fichiers = garde
	return errors.Join(errs...)
}

// PlusAncien : heure du plus ancien fichier gardé (0 = aucun).
func (m *Moteur) PlusAncien() time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	var t time.Time
	for _, f := range m.fichiers {
		h, ok := heureSegment(filepath.Base(f.chemin))
		if ok && (t.IsZero() || h.Before(t)) {
			t = h
		}
	}
	return t
}
