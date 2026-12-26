// SPDX-License-Identifier: GPL-3.0-or-later

package racine

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Comptes qui peuvent devenir root, et leur dernière connexion (SPEC § 371).
// Seuls le nom du compte et une date sortent d'ici.

const (
	maxComptesAdmin = 50
	// lastlogFige : fichier plus écrit depuis (resté là après le passage à
	// Debian 13) : il ne dit plus rien.
	lastlogFige = 60 * 24 * time.Hour
	// SansLastlog : pas de fichier lastlog (Debian 13, Ubuntu récent).
	SansLastlog = -1
)

// tailleLastlog : une fiche de /var/log/lastlog (struct lastlog de Linux :
// date, terminal 32, machine 256), rangée par numéro de compte. La date tient
// sur 4 octets, et sur 8 en ARM 64 bits (Raspberry Pi).
var tailleLastlog = map[bool]int64{false: 292, true: 296}[runtime.GOARCH == "arm64"]

// CompteAdmin : dernière connexion en secondes ; 0 : jamais ; SansLastlog :
// le système ne le garde pas.
type CompteAdmin struct {
	Nom      string `json:"nom"`
	Derniere int64  `json:"derniere"`
}

// groupesAdmin : leurs membres ont sudo, ou l'équivalent de root.
var groupesAdmin = []string{"sudo", "wheel", "admin", "docker", "lxd", "incus-admin"}

func comptesAdmin(racine string, sudo []SudoSansMdp) []CompteAdmin {
	passwd, err := os.ReadFile(racine + "/etc/passwd") // #nosec G304 -- chemin fixe
	if err != nil {
		return nil
	}
	groupes := slices.Clone(groupesAdmin)
	var membres []string
	for _, x := range sudo {
		if g, ok := strings.CutPrefix(x.Qui, "%"); ok {
			groupes = append(groupes, g)
		} else {
			membres = append(membres, x.Qui)
		}
	}
	var gids []string                             // groupe principal d'un compte
	brut, _ := os.ReadFile(racine + "/etc/group") // #nosec G304 -- chemin fixe
	for _, l := range strings.Split(string(brut), "\n") {
		c := strings.Split(l, ":")
		if len(c) == 4 && slices.Contains(groupes, c[0]) {
			gids = append(gids, c[2])
			membres = append(membres, strings.Split(c[3], ",")...)
		}
	}
	lastlog, err := os.Open(racine + "/var/log/lastlog") // #nosec G304 -- chemin fixe
	if err == nil {
		defer lastlog.Close()
		if i, err := lastlog.Stat(); err != nil || time.Since(i.ModTime()) > lastlogFige {
			lastlog = nil
		}
	}
	bloques := comptesBloques(racine)
	var out []CompteAdmin
	for _, l := range strings.Split(string(passwd), "\n") {
		c := strings.Split(l, ":")
		if len(c) < 7 || c[0] == "root" || len(c[0]) > 100 || len(out) >= maxComptesAdmin {
			continue
		}
		if sh := filepath.Base(c[6]); sh == "nologin" || sh == "false" || sh == "sync" { // ne se connecte pas
			continue
		}
		if bloques[c[0]] {
			continue
		}
		if c[2] != "0" && !slices.Contains(membres, c[0]) && !slices.Contains(membres, "#"+c[2]) &&
			!slices.Contains(gids, c[3]) && !slices.Contains(groupes, "#"+c[3]) {
			continue
		}
		x := CompteAdmin{Nom: c[0], Derniere: SansLastlog}
		if uid, err := strconv.ParseUint(c[2], 10, 32); err == nil && lastlog != nil {
			x.Derniere = lireLastlog(lastlog, int64(uid)) // #nosec G115 -- 32 bits au plus
		}
		out = append(out, x)
	}
	return out
}

// comptesBloques : comptes dont la date de fin est passée (« usermod -e 1 »),
// que ni SSH ni sudo n'acceptent plus. Un mot de passe seulement verrouillé
// ne suffit pas : une clé SSH marcherait encore. Rien d'autre n'est retenu
// de ce fichier.
func comptesBloques(racine string) map[string]bool {
	out := map[string]bool{}
	brut, _ := os.ReadFile(racine + "/etc/shadow") // #nosec G304 -- chemin fixe
	jour := time.Now().Unix() / 86400
	for _, l := range strings.Split(string(brut), "\n") {
		c := strings.Split(l, ":")
		if len(c) < 8 {
			continue
		}
		if fin, err := strconv.ParseInt(c[7], 10, 64); err == nil && fin >= 0 && fin <= jour {
			out[c[0]] = true
		}
	}
	return out
}

// CompteLocal : un compte qui a un vrai terminal (SPEC § 404) : root, et ceux
// des personnes (numéro 1000 et plus). Bloque : sa date de fin est passée.
type CompteLocal struct {
	Nom    string `json:"nom"`
	Bloque bool   `json:"bloque,omitempty"`
}

const maxComptesLocaux = 100

func comptesLocaux(racine string) (out []CompteLocal) {
	passwd, _ := os.ReadFile(racine + "/etc/passwd") // #nosec G304 -- chemin fixe
	bloques := comptesBloques(racine)
	for _, l := range strings.Split(string(passwd), "\n") {
		c := strings.Split(l, ":")
		if len(c) < 7 || c[0] == "" || len(c[0]) > 100 || len(out) >= maxComptesLocaux {
			continue
		}
		if sh := filepath.Base(c[6]); sh == "nologin" || sh == "false" || sh == "sync" {
			continue
		}
		if uid, err := strconv.ParseUint(c[2], 10, 32); err != nil || uid != 0 && uid < 1000 || uid == 65534 {
			continue
		}
		out = append(out, CompteLocal{c[0], bloques[c[0]]})
	}
	return out
}

// lireLastlog : 0 au-delà de la fin du fichier (jamais connecté).
func lireLastlog(f *os.File, uid int64) int64 {
	var b [4]byte
	if _, err := f.ReadAt(b[:], uid*tailleLastlog); err != nil {
		return 0
	}
	t := int64(binary.NativeEndian.Uint32(b[:]))
	if t > time.Now().Add(24*time.Hour).Unix() { // horloge fausse ce jour-là, ou autre format
		return SansLastlog
	}
	return t
}
