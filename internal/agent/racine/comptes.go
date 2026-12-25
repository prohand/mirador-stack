// SPDX-License-Identifier: GPL-3.0-or-later

package racine

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Comptes qui peuvent devenir root, et leur dernière connexion (SPEC § 371).
// Seuls le nom du compte et une date sortent d'ici.

const (
	maxComptesAdmin = 50
	// tailleLastlog : une fiche de /var/log/lastlog (struct lastlog de Linux :
	// date sur 4 octets, terminal 32, machine 256), rangée par numéro de compte.
	tailleLastlog = 292
	// SansLastlog : pas de fichier lastlog (Debian 13, Ubuntu récent).
	SansLastlog = -1
)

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
	}
	var out []CompteAdmin
	for _, l := range strings.Split(string(passwd), "\n") {
		c := strings.Split(l, ":")
		if len(c) < 7 || c[0] == "root" || len(c[0]) > 100 || len(out) >= maxComptesAdmin {
			continue
		}
		if sh := filepath.Base(c[6]); sh == "nologin" || sh == "false" || sh == "sync" { // ne se connecte pas
			continue
		}
		if c[2] != "0" && !slices.Contains(membres, c[0]) && !slices.Contains(gids, c[3]) {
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
