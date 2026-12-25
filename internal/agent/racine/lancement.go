// SPDX-License-Identifier: GPL-3.0-or-later

package racine

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Ce qui se lance tout seul (SPEC § 366) et sudo sans mot de passe (§ 368).
// Une tâche cron ou un service ajouté est un moyen courant de garder un accès.
// Comme pour les fichiers sensibles, seules des empreintes sortent d'ici.

const (
	maxLances  = 300 // fichiers par machine
	maxSudo    = 50  // comptes par machine
	maxSudoers = 100 // fichiers sudoers lus
)

var fichiersTaches = []string{"/etc/crontab", "/etc/anacrontab", "/etc/rc.local", "/etc/rc.d/rc.local", "/etc/ld.so.preload"}

// dossiersTaches : tous leurs fichiers. /var/spool/cron : crontab de chaque
// compte (Debian : dans crontabs/ ; Red Hat : directement).
var dossiersTaches = []string{"/etc/cron.d", "/etc/cron.hourly", "/etc/cron.daily", "/etc/cron.weekly", "/etc/cron.monthly",
	"/var/spool/cron/crontabs", "/var/spool/cron"}

const dossierSystemd = "/etc/systemd/system"

func tachesLancees(racine string) (out []FichierSensible) {
	ajouter := func(chemin string) {
		if len(out) >= maxLances {
			return
		}
		b := lireSensible(racine, chemin, false)
		if b == nil {
			return
		}
		if strings.HasPrefix(filepath.Base(chemin), "snap.") {
			// Réécrits par snapd à chaque mise à jour, avec le nouveau numéro
			// de version : les chiffres ne comptent pas.
			b = []byte(strings.Map(func(r rune) rune {
				if r >= '0' && r <= '9' {
					return -1
				}
				return r
			}, string(b)))
		}
		h := sha256.Sum256(b)
		out = append(out, FichierSensible{chemin, hex.EncodeToString(h[:8])})
	}
	for _, f := range fichiersTaches {
		ajouter(f)
	}
	for _, d := range dossiersTaches {
		noms, _ := os.ReadDir(racine + d) // trié
		for _, n := range noms {
			if n.Type().IsRegular() && !strings.HasPrefix(n.Name(), ".") { // .placeholder, .SEQ
				ajouter(d + "/" + n.Name())
			}
		}
	}
	// systemd : unités posées dans /etc et leurs compléments (x.service.d/*.conf).
	// Les liens (activation d'un service déjà installé) ne sont pas suivis.
	noms, _ := os.ReadDir(racine + dossierSystemd)
	for _, n := range noms {
		chemin := dossierSystemd + "/" + n.Name()
		switch {
		case n.Type().IsRegular() && slices.Contains([]string{".service", ".timer", ".path", ".socket"}, filepath.Ext(n.Name())):
			ajouter(chemin)
		case n.IsDir() && strings.HasSuffix(n.Name(), ".d"):
			sous, _ := os.ReadDir(racine + chemin)
			for _, x := range sous {
				if x.Type().IsRegular() && strings.HasSuffix(x.Name(), ".conf") {
					ajouter(chemin + "/" + x.Name())
				}
			}
		}
	}
	return out
}

// SudoSansMdp : qui, et s'il peut tout lancer. Les commandes permises ne
// sortent pas de la machine, seulement leur nombre.
type SudoSansMdp struct {
	Qui       string `json:"qui"` // compte, %groupe, « ALL » (tout le monde)
	Tout      bool   `json:"tout,omitempty"`
	Commandes int    `json:"commandes,omitempty"`
}

// sudoSansMdp : règles NOPASSWD qui donnent root, et « Defaults !authenticate »,
// lues dans sudoers et les fichiers inclus sans lancer sudo.
func sudoSansMdp(racine string) []SudoSansMdp {
	par := map[string]*SudoSansMdp{}
	noter := func(qui string, tout bool, n int) {
		if qui == "" || qui == "root" || len(qui) > 100 {
			return
		}
		x := par[qui]
		if x == nil {
			if len(par) >= maxSudo {
				return
			}
			x = &SudoSansMdp{Qui: qui}
			par[qui] = x
		}
		x.Tout = x.Tout || tout
		x.Commandes += n
	}
	alias := map[string][]string{} // User_Alias
	var regles []string
	lus := 0
	var lire func(chemin string, profondeur int)
	lire = func(chemin string, profondeur int) {
		if lus++; lus > maxSudoers || profondeur > 5 {
			return
		}
		for _, l := range lignesSudoers(lireSensible(racine, chemin, false)) {
			mot, reste, _ := strings.Cut(l, " ")
			reste = strings.TrimSpace(reste)
			switch {
			case mot == "@include" || mot == "#include":
				if !filepath.IsAbs(reste) {
					reste = filepath.Dir(chemin) + "/" + reste
				}
				lire(reste, profondeur+1)
			case mot == "@includedir" || mot == "#includedir":
				if !filepath.IsAbs(reste) {
					reste = filepath.Dir(chemin) + "/" + reste
				}
				noms, _ := os.ReadDir(racine + reste)
				for _, n := range noms { // comme sudo : ni point ni « ~ » à la fin
					if !strings.Contains(n.Name(), ".") && !strings.HasSuffix(n.Name(), "~") {
						lire(reste+"/"+n.Name(), profondeur+1)
					}
				}
			case mot == "User_Alias":
				for _, a := range strings.Split(reste, ":") {
					if nom, membres, ok := strings.Cut(a, "="); ok {
						alias[strings.TrimSpace(nom)] = listeSudo(membres)
					}
				}
			case strings.HasPrefix(mot, "#") && !uidSudo(mot), strings.HasSuffix(mot, "_Alias"):
			case strings.HasPrefix(mot, "Defaults"):
				// Seulement pour tous ou pour un compte (« Defaults:alice »).
				qui, ok := strings.CutPrefix(mot, "Defaults:")
				if !ok {
					qui = "ALL"
				}
				if (ok || mot == "Defaults") && slices.Contains(listeSudo(reste), "!authenticate") {
					noter(qui, true, 0)
				}
			default:
				regles = append(regles, l)
			}
		}
	}
	lire("/etc/sudoers", 0)
	for _, l := range regles {
		gauche, droite, ok := strings.Cut(l, "=")
		if !ok || !strings.Contains(droite, "NOPASSWD") {
			continue
		}
		tout, n := commandesSansMdp(droite)
		if !tout && n == 0 {
			continue
		}
		// « alice, %admin HOTES » : les espaces après une virgule ne séparent pas.
		champs := strings.Fields(strings.NewReplacer(", ", ",", " ,", ",").Replace(gauche))
		if len(champs) == 0 {
			continue
		}
		for _, qui := range strings.Split(champs[0], ",") {
			if m, estAlias := alias[qui]; estAlias {
				for _, x := range m {
					noter(x, tout, n)
				}
				continue
			}
			noter(qui, tout, n)
		}
	}
	out := make([]SudoSansMdp, 0, len(par))
	for _, x := range par {
		out = append(out, *x)
	}
	slices.SortFunc(out, func(a, b SudoSansMdp) int { return cmp.Compare(a.Qui, b.Qui) })
	return out
}

// lignesSudoers : lignes utiles, celles coupées par « \ » recollées, espaces
// réduits.
func lignesSudoers(b []byte) (out []string) {
	texte := strings.ReplaceAll(strings.ReplaceAll(string(b), "\r", ""), "\\\n", " ")
	for _, l := range strings.Split(texte, "\n") {
		// Commentaire en fin de ligne ; « #1000 » (numéro de compte) et
		// « #include » n'en sont pas.
		if i := strings.Index(l, " #"); i > 0 && !uidSudo(l[i+1:]) {
			l = l[:i]
		}
		if l = strings.Join(strings.Fields(l), " "); l != "" {
			out = append(out, l)
		}
	}
	return out
}

func uidSudo(s string) bool { return len(s) > 1 && s[0] == '#' && s[1] >= '0' && s[1] <= '9' }

func listeSudo(s string) (out []string) {
	for _, x := range strings.Split(s, ",") {
		if x = strings.TrimSpace(x); x != "" {
			out = append(out, x)
		}
	}
	return out
}

// commandesSansMdp : « (ALL:ALL) NOPASSWD: ALL », « /bin/a, NOPASSWD: /bin/b ».
// Le compte entre parenthèses et NOPASSWD valent pour les commandes suivantes.
// Seulement celles lancées en root (sans parenthèses : root).
func commandesSansMdp(s string) (tout bool, n int) {
	root, sans := true, false
	for s != "" {
		s = strings.TrimLeft(s, " ,")
		if strings.HasPrefix(s, "(") {
			dedans, reste, ok := strings.Cut(s[1:], ")")
			if !ok {
				return tout, n
			}
			comptes, _, _ := strings.Cut(dedans, ":") // après « : » : les groupes
			l := listeSudo(comptes)
			root = slices.Contains(l, "ALL") || slices.Contains(l, "root") || slices.Contains(l, "#0")
			s = reste
			continue
		}
		// Étiquettes : NOPASSWD:, PASSWD:, SETENV:, NOEXEC:…
		if i := strings.IndexByte(s, ':'); i > 0 && strings.Trim(s[:i], "ABCDEFGHIJKLMNOPQRSTUVWXYZ_ ") == "" {
			switch strings.TrimSpace(s[:i]) {
			case "NOPASSWD":
				sans = true
			case "PASSWD":
				sans = false
			}
			s = s[i+1:]
			continue
		}
		cmd, reste, _ := strings.Cut(s, ",")
		s = reste
		if cmd = strings.TrimSpace(cmd); cmd == "" || cmd[0] == '!' || !root || !sans {
			continue
		}
		if cmd == "ALL" {
			tout = true
		} else {
			n++
		}
	}
	return tout, n
}
