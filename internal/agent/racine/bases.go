// SPDX-License-Identifier: GPL-3.0-or-later

package racine

import (
	"cmp"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Bases en fichier, SQLite et DuckDB (SPEC § 427). Elles n'ont pas de
// serveur à interroger : l'assistant regarde quels fichiers les programmes
// ont ouverts (/proc/<pid>/fd) et reconnaît une base à ses 16 premiers
// octets. Rien d'autre n'est lu dans le fichier : ni table, ni donnée.
// Aucun verrou n'est posé, aucune commande n'est lancée.

// BaseFichier : une base trouvée. Pour un conteneur, Chemin est le chemin vu
// de l'intérieur.
type BaseFichier struct {
	Chemin    string    `json:"chemin"`
	Moteur    string    `json:"moteur"`              // sqlite, duckdb
	Programme string    `json:"programme,omitempty"` // premier programme qui l'a ouverte
	Conteneur string    `json:"conteneur,omitempty"` // début de l'identifiant (12 caractères)
	Octets    int64     `json:"octets"`
	Journal   int64     `json:"journal,omitempty"` // fichier -wal (SQLite) ou .wal (DuckDB)
	Ecriture  time.Time `json:"ecriture"`
	Vue       time.Time `json:"vue"` // dernier passage où elle était ouverte
	Ouverte   bool      `json:"ouverte,omitempty"`
	Fichier   string    `json:"fichier,omitempty"` // système de fichiers et inode : reconnaît une base partagée
}

const (
	maxBasesFichier  = 30     // par machine, les plus grosses
	maxFdBases       = 200000 // fichiers ouverts regardés par passage
	maxEssaisBases   = 500    // fichiers différents dont l'en-tête est lu
	maxCheminBase    = 300
	delaiBases       = 20 * time.Second // partage réseau bloqué : on n'attend pas
	gardeBaseFermee  = 24 * time.Hour
	dossierProcBases = "/proc"
)

var (
	extensionsBases = map[string]bool{".db": true, ".db3": true, ".sqlite": true, ".sqlite3": true, ".sqlitedb": true,
		".s3db": true, ".sl3": true, ".duckdb": true, ".ddb": true}
	reIDConteneur = regexp.MustCompile(`[0-9a-f]{64}`)
)

// lireBasesFichier : bases ouvertes en ce moment et chemins donnés dans le
// fichier local, plus celles vues ouvertes depuis moins d'un jour. refus :
// programmes dont le noyau cache les fichiers ouverts (droit manquant).
func lireBasesFichier(proc string, motifs []string, avant []BaseFichier, maintenant time.Time) (l []BaseFichier, refus int, err error) {
	type retour struct {
		l     []BaseFichier
		refus int
		err   error
	}
	fini := make(chan retour, 1)
	go func() {
		l, refus, err := chercherBases(proc, motifs, avant, maintenant)
		fini <- retour{l, refus, err}
	}()
	minuteur := time.NewTimer(delaiBases)
	defer minuteur.Stop()
	select {
	case r := <-fini:
		return r.l, r.refus, r.err
	case <-minuteur.C:
		return avant, 0, errors.New("lecture trop longue (partage réseau bloqué ?), valeurs précédentes gardées")
	}
}

func chercherBases(proc string, motifs []string, avant []BaseFichier, maintenant time.Time) ([]BaseFichier, int, error) {
	procs, err := os.ReadDir(proc)
	if err != nil {
		return nil, 0, err
	}
	var pids []int
	for _, e := range procs {
		if n, err := strconv.Atoi(e.Name()); err == nil && n > 0 {
			pids = append(pids, n)
		}
	}
	slices.Sort(pids) // le plus ancien programme d'abord : même nom à chaque passage
	r := &rechercheBases{vus: map[idFichier]bool{}, conteneurs: map[string]bool{}, maintenant: maintenant}
	// Conteneurs LXC, nspawn… : leur propre agent s'en charge, pas celui de
	// l'hôte (sauf si cet agent est lui-même dedans).
	_, moiInvite := conteneurDuProcessus(filepath.Join(proc, "self"))
	for _, pid := range pids {
		dossier := filepath.Join(proc, strconv.Itoa(pid))
		id, invite := conteneurDuProcessus(dossier)
		if invite && !moiInvite {
			continue
		}
		if id != "" {
			r.conteneurs[id] = true
		}
		if r.fds >= maxFdBases || r.essais >= maxEssaisBases {
			err = errors.New("trop de fichiers ouverts : recherche incomplète")
			break
		}
		r.processus(dossier, id)
	}
	for _, m := range motifs {
		trouves, _ := filepath.Glob(m)
		for _, c := range trouves[:min(len(trouves), maxBasesFichier)] {
			r.ajouter(c, c, "", "", journalDeBase(c))
		}
	}
	connues, fichiers := map[string]bool{}, map[string]bool{}
	for _, b := range r.liste {
		connues[b.Conteneur+"\x00"+b.Chemin] = true
		fichiers[b.Fichier] = b.Fichier != ""
	}
	for _, b := range avant {
		// Même fichier vu dans un autre conteneur : pas « refermée » (SPEC § 468).
		if connues[b.Conteneur+"\x00"+b.Chemin] || fichiers[b.Fichier] || maintenant.Sub(b.Vue) > gardeBaseFermee {
			continue
		}
		if b.Conteneur != "" && !r.conteneurs[b.Conteneur] && err == nil {
			continue // conteneur disparu ; recherche incomplète : on ne sait pas
		}
		b.Ouverte = false
		r.liste = append(r.liste, b)
	}
	slices.SortFunc(r.liste, func(a, b BaseFichier) int {
		return cmp.Or(cmp.Compare(b.Octets, a.Octets), cmp.Compare(a.Chemin, b.Chemin), cmp.Compare(a.Conteneur, b.Conteneur))
	})
	return r.liste[:min(len(r.liste), maxBasesFichier)], r.refus, err
}

type rechercheBases struct {
	liste       []BaseFichier
	vus         map[idFichier]bool
	conteneurs  map[string]bool
	fds, essais int
	refus       int // programmes dont les fichiers ouverts sont cachés
	maintenant  time.Time
}

// processus : bases ouvertes par un programme. Le lien /proc/<pid>/fd/<n>
// mène au fichier lui-même, même dans un conteneur : aucun chemin à suivre.
func (r *rechercheBases) processus(dossier, conteneur string) {
	fd := filepath.Join(dossier, "fd")
	entrees, err := os.ReadDir(fd)
	if err != nil {
		if errors.Is(err, os.ErrPermission) {
			r.refus++
		}
		return // sinon : programme fini entre-temps
	}
	refuse := false
	liens := map[string]string{} // chemin → /proc/<pid>/fd/<n>
	for _, e := range entrees {
		if r.fds++; r.fds > maxFdBases {
			break
		}
		lien := filepath.Join(fd, e.Name())
		cible, err := os.Readlink(lien)
		refuse = refuse || errors.Is(err, os.ErrPermission)
		if err != nil || !strings.HasPrefix(cible, "/") || strings.HasPrefix(cible, "/dev/") || strings.HasPrefix(cible, "/proc/") {
			continue
		}
		if _, deja := liens[cible]; !deja {
			liens[cible] = lien
		}
	}
	if refuse {
		r.refus++
	}
	programme := ""
	for chemin, lien := range liens {
		// Un journal « -wal » ouvert à côté : base SQLite, quelle que soit
		// son extension.
		wal, enWal := liens[chemin+"-wal"]
		if !enWal {
			if !extensionsBases[strings.ToLower(filepath.Ext(chemin))] {
				continue
			}
			wal = liens[chemin+".wal"]
		}
		if programme == "" {
			programme = nomProgramme(dossier)
		}
		r.ajouter(chemin, lien, conteneur, programme, wal)
	}
}

// nomProgramme : depuis Node.js 23, tous les programmes Node s'appellent
// « MainThread » ; le nom de l'exécutable dit au moins « node ».
func nomProgramme(dossier string) string {
	nom := lirePetit(filepath.Join(dossier, "comm"), 64)
	if nom == "MainThread" {
		if exe, err := os.Readlink(filepath.Join(dossier, "exe")); err == nil {
			return filepath.Base(exe)
		}
	}
	return nom
}

// ajouter : ouverture contrôlée (fichier ordinaire seulement), en-tête et
// taille. journal : chemin du journal ("" : aucun).
func (r *rechercheBases) ajouter(chemin, acces, conteneur, programme, journal string) {
	if !cheminMontrable(chemin) || r.essais >= maxEssaisBases {
		return
	}
	// Déjà regardé par un autre programme : ne compte pas dans les essais.
	// Avant, 90 processus sur 6 bases arrêtaient la recherche (SPEC § 468).
	if info, err := os.Stat(acces); err != nil || r.vus[identite(info)] {
		return
	}
	r.essais++
	f, err := ouvrirSur(acces, true, nil)
	if err != nil {
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return
	}
	id := identite(info)
	r.vus[id] = id != idFichier{}
	var tete [16]byte
	n, _ := io.ReadFull(f, tete[:])
	moteur := moteurFichier(tete[:n])
	if moteur == "" {
		return
	}
	b := BaseFichier{Chemin: chemin, Moteur: moteur, Programme: texteMontrable(programme), Conteneur: conteneur,
		Octets: info.Size(), Ecriture: info.ModTime().UTC(), Vue: r.maintenant.UTC(), Ouverte: acces != chemin}
	if id != (idFichier{}) {
		b.Fichier = strconv.FormatUint(id.fs, 16) + ":" + strconv.FormatUint(id.inode, 16)
	}
	if journal != "" {
		if j, err := os.Stat(journal); err == nil && j.Mode().IsRegular() && j.Size() > 0 {
			b.Journal = j.Size()
			if j.ModTime().After(b.Ecriture) {
				b.Ecriture = j.ModTime().UTC()
			}
		}
	}
	r.liste = append(r.liste, b)
}

// moteurFichier : d'après l'en-tête officiel des deux formats.
func moteurFichier(tete []byte) string {
	switch {
	case string(tete) == "SQLite format 3\x00":
		return "sqlite"
	case len(tete) >= 12 && string(tete[8:12]) == "DUCK":
		return "duckdb"
	}
	return ""
}

// journalDeBase : journal d'une base donnée par son chemin.
func journalDeBase(chemin string) string {
	for _, s := range []string{"-wal", ".wal"} {
		if info, err := os.Lstat(chemin + s); err == nil && info.Mode().IsRegular() {
			return chemin + s
		}
	}
	return ""
}

// conteneurDuProcessus : identifiant Docker ou Podman ; invite : le programme
// tourne dans un conteneur système (LXC, Incus, nspawn).
func conteneurDuProcessus(dossier string) (id string, invite bool) {
	c := lirePetit(filepath.Join(dossier, "cgroup"), 4096)
	invite = strings.Contains(c, "/lxc") || strings.Contains(c, "/machine.slice/")
	if ids := reIDConteneur.FindAllString(c, -1); len(ids) > 0 {
		id = ids[len(ids)-1][:12]
		// Podman en root range ses conteneurs dans machine.slice.
		invite = strings.Contains(c, "/lxc")
	}
	return id, invite
}

func lirePetit(chemin string, limite int64) string {
	f, err := os.Open(chemin) // #nosec G304 -- fichiers de /proc
	if err != nil {
		return ""
	}
	defer f.Close()
	d, _ := io.ReadAll(io.LimitReader(f, limite))
	return strings.TrimSpace(string(d))
}

// cheminMontrable : écarte ce qui n'apprend rien (navigateurs, fichier
// effacé) et les noms illisibles.
func cheminMontrable(c string) bool {
	if len(c) > maxCheminBase || !utf8.ValidString(c) || strings.HasSuffix(c, " (deleted)") {
		return false
	}
	for _, d := range []string{"/.cache/", "/.mozilla/", "/.thunderbird/"} {
		if strings.Contains(c, d) {
			return false
		}
	}
	return strings.IndexFunc(c, func(x rune) bool { return !unicode.IsPrint(x) }) < 0
}

func texteMontrable(s string) string {
	return strings.Map(func(x rune) rune {
		if x == utf8.RuneError || !unicode.IsPrint(x) {
			return -1
		}
		return x
	}, s)
}
