// SPDX-License-Identifier: GPL-3.0-or-later

package racine

import (
	"bufio"
	"bytes"
	"cmp"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Traces laissées par un piratage (SPEC § 512). Quatre questions, sans lancer
// aucune commande :
//   - un programme tourne-t-il depuis /tmp, depuis la mémoire seule, ou alors
//     que son fichier a été effacé ?
//   - quels fichiers donnent les droits root à celui qui les lance (SUID) ?
//   - une bibliothèque est-elle forcée dans tous les programmes
//     (/etc/ld.so.preload) ?
//   - un autre compte que root a-t-il le numéro 0 ?
//
// Rien n'est arrêté ni effacé : l'assistant dit ce qu'il voit.

// ProgrammeSuspect : un programme en marche, à regarder.
type ProgrammeSuspect struct {
	Motif     string `json:"motif"` // tmp, memoire, efface
	Chemin    string `json:"chemin"`
	Conteneur string `json:"conteneur,omitempty"` // début de l'identifiant (12 caractères)
	Compte    string `json:"compte,omitempty"`    // vide dans un conteneur
	Nombre    int    `json:"nombre"`
}

// DossierLu : un endroit où les fichiers SUID ont été cherchés jusqu'au bout.
type DossierLu struct {
	Chemin string   `json:"chemin"`
	Suid   []string `json:"suid,omitempty"`
}

// Traces : ce que l'assistant a vu.
type Traces struct {
	Programmes []ProgrammeSuspect `json:"programmes,omitempty"`
	// Refus : programmes que l'assistant n'a pas le droit de regarder (service
	// installé avant le § 23.7 : relancer la commande d'installation).
	Refus int `json:"refus,omitempty"`
	// Suid : endroits courts, relus à chaque passage. SuidLent : les autres,
	// relus toutes les six heures.
	Suid     []DossierLu `json:"suid,omitempty"`
	SuidLent []DossierLu `json:"suid_lent,omitempty"`
	LentLe   time.Time   `json:"lent_le"`
	Preload  []string    `json:"preload,omitempty"`
	UID0     []string    `json:"uid0,omitempty"`

	noms map[string]bool // programmes en marche, pour le bilan (pas envoyé)
}

const (
	maxProgrammesSuspects = 20
	maxSuid               = 200              // par machine
	maxFichiersDossier    = 100000           // au-delà : dossier laissé de côté
	periodeSuidLent       = 6 * time.Hour    //
	ageMiniProgramme      = 5 * 60 * hertz   // un installateur dure moins longtemps
	hertz                 = 100              // unité de /proc/<pid>/stat, fixe sous Linux
	maxCheminTrace        = 200              //
	delaiSuidLent         = 40 * time.Second // disque très lent : le reste au prochain tour
	effaceFin             = " (deleted)"     // écrit par le noyau
	prefixeMemoire        = "/memfd:"        //
	preloadRaspberry      = "libarmmem"      // posée par Raspberry Pi OS sur toutes ses machines
	racineSysteme         = "/proc/1/root"   // le vrai /tmp : le service a le sien (PrivateTmp)
	dossierProcTraces     = "/proc"
)

// dossiersDePassage : tout le monde peut y écrire.
var dossiersDePassage = []string{"/tmp", "/var/tmp", "/dev/shm"}

var (
	suidCourts = []string{"/usr/bin", "/usr/sbin", "/bin", "/sbin", "/usr/local/bin", "/usr/local/sbin"}
	suidLents  = []string{"/usr/lib", "/usr/lib64", "/usr/libexec", "/usr/local/lib", "/opt", "/srv", "/home", "/root", "/var/www", "/etc"}
)

// lireTraces : racine vide en vrai. avant : passage précédent (peut être nil).
func lireTraces(racine string, avant *Traces, maintenant time.Time) *Traces {
	t := &Traces{noms: map[string]bool{}}
	t.programmes(racine)
	reseau := montagesReseau(racine)
	reste := maxSuid
	for _, d := range suidCourts {
		if i, err := os.Lstat(racine + d); err != nil || !i.IsDir() { // /bin → /usr/bin
			continue
		}
		t.Suid = ajouterDossier(t.Suid, racine, d, reseau, &reste, time.Time{})
	}
	// /tmp du système, pas celui du service. Illisible : pas dit « lu ».
	for _, d := range dossiersDePassage {
		base := racine + racineSysteme
		if _, err := os.Stat(base + "/etc"); err != nil {
			break
		}
		t.Suid = ajouterDossier(t.Suid, base, d, reseau, &reste, time.Time{})
	}
	if avant != nil && maintenant.Sub(avant.LentLe) < periodeSuidLent && !maintenant.Before(avant.LentLe) {
		t.SuidLent, t.LentLe = avant.SuidLent, avant.LentLe
	} else {
		fin := time.Now().Add(delaiSuidLent)
		for _, d := range suidLents {
			t.SuidLent = ajouterDossier(t.SuidLent, racine, d, reseau, &reste, fin)
		}
		t.LentLe = maintenant.UTC()
	}
	t.Preload = bibliothequesForcees(racine)
	t.UID0 = autresRoot(racine)
	return t
}

// programmes : parcourt /proc une fois.
func (t *Traces) programmes(racine string) {
	proc := racine + dossierProcTraces
	entrees, err := os.ReadDir(proc)
	if err != nil {
		return
	}
	_, moiInvite := conteneurDuProcessus(proc + "/self")
	moi := departProgramme(proc + "/self")
	comptes := nomsComptes(racine)
	par := map[ProgrammeSuspect]int{}
	for _, e := range entrees {
		if n, err := strconv.Atoi(e.Name()); err != nil || n <= 0 {
			continue
		}
		dossier := proc + "/" + e.Name()
		exe, err := os.Readlink(dossier + "/exe")
		if err != nil {
			if errors.Is(err, fs.ErrPermission) {
				t.Refus++
			}
			continue // sinon : fil du noyau, ou programme fini entre-temps
		}
		t.noms[lirePetit(dossier+"/comm", 64)] = true
		motif, chemin := motifProgramme(dossier, exe)
		if motif == "" {
			continue
		}
		// L'âge se compte par rapport à l'assistant : dans un conteneur LXC,
		// /proc/uptime n'a pas la même origine que l'heure de départ.
		if d := departProgramme(dossier); moi > 0 && moi-d < ageMiniProgramme {
			continue
		}
		id, invite := conteneurDuProcessus(dossier)
		if invite && !moiInvite {
			continue // conteneur système : son propre agent s'en charge
		}
		x := ProgrammeSuspect{Motif: motif, Chemin: coupeTrace(texteMontrable(chemin)), Conteneur: id}
		if id == "" {
			if i, err := os.Stat(dossier); err == nil {
				if uid, ok := proprietaire(i); ok {
					x.Compte = cmp.Or(comptes[uid], strconv.FormatUint(uint64(uid), 10))
				}
			}
		}
		par[x]++
	}
	for x, n := range par {
		x.Nombre = n
		t.Programmes = append(t.Programmes, x)
	}
	rang := map[string]int{"memoire": 0, "tmp": 1, "efface": 2}
	slices.SortFunc(t.Programmes, func(a, b ProgrammeSuspect) int {
		return cmp.Or(cmp.Compare(rang[a.Motif], rang[b.Motif]), cmp.Compare(a.Chemin, b.Chemin), cmp.Compare(a.Conteneur, b.Conteneur), cmp.Compare(a.Compte, b.Compte))
	})
	t.Programmes = t.Programmes[:min(len(t.Programmes), maxProgrammesSuspects)]
}

// motifProgramme : pourquoi ce programme est à regarder (vide : rien à dire).
func motifProgramme(dossier, exe string) (motif, chemin string) {
	chemin, efface := strings.CutSuffix(exe, effaceFin)
	if nom, ok := strings.CutPrefix(chemin, prefixeMemoire); ok {
		// runc (Docker) se recopie en mémoire pour se protéger.
		if strings.HasPrefix(nom, "runc_cloned") {
			return "", ""
		}
		return "memoire", nom
	}
	if !filepath.IsAbs(chemin) {
		return "", ""
	}
	for _, d := range dossiersDePassage {
		if strings.HasPrefix(chemin, d+"/") {
			return "tmp", chemin
		}
	}
	if !efface {
		return "", ""
	}
	// Mis à jour pendant qu'il tournait : l'ancien fichier est effacé, un neuf
	// est à sa place. Rien à dire.
	if _, err := os.Lstat(dossier + "/root" + chemin); err == nil || !errors.Is(err, fs.ErrNotExist) {
		return "", ""
	}
	return "efface", chemin
}

// departProgramme : heure de départ (centièmes de seconde depuis le démarrage),
// 22e champ de /proc/<pid>/stat ; 0 : illisible.
func departProgramme(dossier string) int64 {
	s := lirePetit(dossier+"/stat", 1024)
	i := strings.LastIndexByte(s, ')') // le nom peut contenir des espaces
	if i < 0 {
		return 0
	}
	c := strings.Fields(s[i+1:])
	if len(c) < 20 {
		return 0
	}
	n, _ := strconv.ParseInt(c[19], 10, 64)
	return n
}

func nomsComptes(racine string) map[uint32]string {
	out := map[uint32]string{}
	brut, _ := os.ReadFile(racine + "/etc/passwd") // #nosec G304 -- chemin fixe
	for _, l := range strings.Split(string(brut), "\n") {
		c := strings.Split(l, ":")
		if len(c) < 7 || len(c[0]) > 100 {
			continue
		}
		if uid, err := strconv.ParseUint(c[2], 10, 32); err == nil && out[uint32(uid)] == "" {
			out[uint32(uid)] = c[0]
		}
	}
	return out
}

func coupeTrace(s string) string {
	if r := []rune(s); len(s) > maxCheminTrace {
		return string(r[:min(len(r), maxCheminTrace/2)]) + "…"
	}
	return s
}

// ajouterDossier : fichiers SUID de root sous un dossier. Un dossier absent,
// trop gros, sur un partage réseau ou lu à moitié n'est pas ajouté : on ne dit
// pas « lu » ce qui ne l'est pas.
func ajouterDossier(l []DossierLu, base, dossier string, reseau []string, reste *int, fin time.Time) []DossierLu {
	if surReseau(dossier, reseau) {
		return l
	}
	depart, err := os.Lstat(base + dossier)
	if err != nil || !depart.IsDir() {
		return l
	}
	x := DossierLu{Chemin: dossier}
	n := 0
	fsDepart := identite(depart).fs
	err = filepath.WalkDir(base+dossier, func(chemin string, e fs.DirEntry, err error) error {
		if n++; n > maxFichiersDossier || (n%1000 == 0 && !fin.IsZero() && time.Now().After(fin)) {
			return errTropGros
		}
		if err != nil {
			if e != nil && e.IsDir() {
				return fs.SkipDir // disparu ou illisible
			}
			return nil
		}
		switch {
		case e.IsDir():
			// Autre disque ou partage monté dessous : pas suivi.
			if i, err := e.Info(); err != nil || identite(i).fs != fsDepart {
				return fs.SkipDir
			}
		case e.Type().IsRegular():
			i, err := e.Info()
			if err != nil || i.Mode()&os.ModeSetuid == 0 || i.Mode().Perm()&0o111 == 0 || !estARoot(i) {
				return nil
			}
			if *reste <= 0 {
				return errTropGros
			}
			*reste--
			x.Suid = append(x.Suid, coupeTrace(texteMontrable(strings.TrimPrefix(chemin, base))))
		}
		return nil
	})
	if err != nil {
		return l
	}
	return append(l, x)
}

// estARoot : remplacé dans les tests, qui ne tournent pas toujours en root.
var estARoot = aRoot

var errTropGros = errors.New("dossier trop gros")

// bibliothequesForcees : /etc/ld.so.preload, chargé par tous les programmes.
func bibliothequesForcees(racine string) (out []string) {
	sc := bufio.NewScanner(bytes.NewReader(lireSensible(racine, "/etc/ld.so.preload", false)))
	for sc.Scan() {
		l, _, _ := strings.Cut(sc.Text(), "#")
		for _, x := range strings.FieldsFunc(l, func(r rune) bool { return r == ' ' || r == '\t' || r == ':' }) {
			if len(out) < 10 && !strings.HasPrefix(filepath.Base(x), preloadRaspberry) {
				out = append(out, coupeTrace(texteMontrable(x)))
			}
		}
	}
	return out
}

// autresRoot : comptes de numéro 0, sauf root.
func autresRoot(racine string) (out []string) {
	brut, _ := os.ReadFile(racine + "/etc/passwd") // #nosec G304 -- chemin fixe
	for _, l := range strings.Split(string(brut), "\n") {
		c := strings.Split(l, ":")
		if len(c) < 4 || c[0] == "" || c[0] == "root" || len(out) >= 10 {
			continue
		}
		if uid, err := strconv.ParseUint(c[2], 10, 32); err == nil && uid == 0 {
			out = append(out, coupeTrace(texteMontrable(c[0])))
		}
	}
	return out
}
