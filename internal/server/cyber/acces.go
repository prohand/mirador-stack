// SPDX-License-Identifier: GPL-3.0-or-later

// Package cyber lit dans les lignes de logs déjà reçues ce qui touche aux
// comptes et aux droits d'une machine (SPEC § 345) : compte créé ou supprimé,
// mot de passe changé, ajout à un groupe qui donne les droits d'administration,
// commande sudo refusée. Rien n'est demandé de plus à l'agent.
package cyber

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"mirador-stack/internal/server/changements"
	"mirador-stack/internal/server/stockage"
)

// Séries écrites par le serveur (interne.go) pour les règles d'alerte.
const (
	MetriqueChangement = "mirador_cyber_changement"
	MetriqueSudo       = "mirador_cyber_sudo_refus"
)

// GroupesAdmin : donnent la main sur la machine, tout de suite ou presque
// (docker, lxd, libvirt et disk permettent de devenir root).
var GroupesAdmin = []string{"root", "sudo", "wheel", "admin", "docker", "lxd", "incus-admin", "libvirt", "disk", "shadow"}

// Un nom de compte ou de groupe.
const nom = `([A-Za-z0-9_][A-Za-z0-9_.@$-]{0,63})`

// Lignes de useradd, userdel, usermod, gpasswd (paquet shadow), de passwd
// (PAM) et de sudo. Les expressions sont ancrées : ce qui vient après (nom de
// fichier, commande) est choisi par l'utilisateur.
var (
	reCree     = regexp.MustCompile(`^new user: name=` + nom + `, UID=([0-9]{1,10}), `)
	reSupprime = regexp.MustCompile(`^delete user '` + nom + `'$`)
	reUID      = regexp.MustCompile(`^change user '` + nom + `' UID from '[0-9]{1,10}' to '0'$`)
	reAjout    = regexp.MustCompile(`^add '` + nom + `' to group '` + nom + `'$`)
	reAjoutPar = regexp.MustCompile(`^user ` + nom + ` added by ` + nom + ` to group ` + nom + `$`)
	// L'agent masque ce qui suit « passwd: » (données sensibles).
	reMotDePasse = regexp.MustCompile(`^pam_unix\(passwd:.{0,40} password changed for ` + nom + `$`)
	// Programme lancé en root ; ses arguments (parfois secrets) sont laissés.
	reSudo      = regexp.MustCompile(`^ *` + nom + ` : (?:TTY=[^ ]{1,40} ; )?PWD=.{1,400}? ; USER=` + nom + ` ; (?:GROUP=[^ ]{1,64} ; )?(?:TSID=[^ ]{1,40} ; )?(?:ENV=.{0,400}? ; )?COMMAND=([^ ]{1,200})`)
	reSudoRefus = regexp.MustCompile(`^ *` + nom + ` : (user NOT in sudoers|command not allowed|([0-9]{1,3}) incorrect password attempts?) ;`)
)

// Acces : ce que dit une ligne. Soit un changement à noter (Type et Detail),
// soit une commande sudo refusée (Compte, Essais, Interdit).
type Acces struct {
	Type, Detail string
	Compte       string
	Essais       int
	Interdit     bool // compte sans droit sudo, ou commande pas permise
	// Evenement : type d'événement à garder pour la chronologie (SPEC § 352).
	Evenement string
	Adresse   string
}

// Lire : la ligne parle-t-elle des comptes ou des droits ? Conteneurs et
// équipements lus par un collecteur laissés de côté : origine pas sûre.
func Lire(l stockage.Ligne) (Acces, bool) {
	c := l.Champs
	if c["job"] != "journal" || c["collecteur"] != "" || c["container"] != "" {
		return Acces{}, false
	}
	switch c["ident"] {
	case "useradd", "userdel", "usermod", "gpasswd", "passwd", "chpasswd":
		return lireCompte(l.Msg)
	case "sudo":
		if m := reSudoRefus.FindStringSubmatch(l.Msg); m != nil {
			n, _ := strconv.Atoi(m[3])
			return Acces{Compte: m[1], Essais: max(n, 1), Interdit: m[3] == "", Evenement: SudoRefuse}, true
		}
		if m := reSudo.FindStringSubmatch(l.Msg); m != nil {
			return Acces{Compte: m[1], Detail: m[3], Evenement: Sudo}, true
		}
	case IdentWindows:
		// Sous Linux, « logger -t Security » imite l'identifiant, pas
		// l'unité (posée par journald, ou par l'agent sous Windows).
		if u := c["unit"]; u == "Microsoft-Windows-Security-Auditing" || u == "Microsoft-Windows-Eventlog" {
			return lireSecurite(l.Msg)
		}
	}
	return Acces{}, false
}

// IdentWindows : journal de sécurité de Windows, lu par l'agent.
const IdentWindows = "Security"

// lireSecurite : une ligne du journal de sécurité de Windows (SPEC § 359).
func lireSecurite(msg string) (Acces, bool) {
	v, ok := lireWindows(msg)
	if !ok {
		return Acces{}, false
	}
	compte, adresse := v["compte"], v["adresse"]
	switch v["evenement"] {
	case "echec":
		return Acces{Evenement: WinRate, Compte: compte, Adresse: adresse}, true
	case "bureau":
		return Acces{Evenement: WinOK, Compte: compte, Adresse: adresse}, true
	case "verrouille":
		return Acces{Evenement: WinVerrou, Compte: compte}, true
	case "journal_efface":
		return Acces{Evenement: JournalVide, Compte: v["par"]}, true
	case "compte_cree":
		return Acces{Type: changements.Compte, Detail: "Compte créé : " + compte}, true
	case "compte_supprime":
		return Acces{Type: changements.Compte, Detail: "Compte supprimé : " + compte}, true
	case "mot_de_passe":
		return Acces{Type: changements.Compte, Detail: "Mot de passe changé : " + compte}, true
	case "groupe":
		return Acces{Type: changements.Droits, Detail: compte + " ajouté au groupe " + v["groupe"]}, true
	}
	return Acces{}, false
}

func lireCompte(msg string) (Acces, bool) {
	if m := reCree.FindStringSubmatch(msg); m != nil {
		// Comptes de service créés par les paquets (UID sous 1000) : pas
		// signalés, sauf un second root.
		uid, err := strconv.Atoi(m[2])
		if err != nil || (uid != 0 && uid < 1000) {
			return Acces{}, false
		}
		if uid == 0 {
			return Acces{Type: changements.Droits, Detail: "Compte créé avec les droits de root : " + m[1]}, true
		}
		return Acces{Type: changements.Compte, Detail: "Compte créé : " + m[1]}, true
	}
	if m := reSupprime.FindStringSubmatch(msg); m != nil {
		return Acces{Type: changements.Compte, Detail: "Compte supprimé : " + m[1]}, true
	}
	if m := reMotDePasse.FindStringSubmatch(msg); m != nil {
		return Acces{Type: changements.Compte, Detail: "Mot de passe changé : " + m[1]}, true
	}
	if m := reUID.FindStringSubmatch(msg); m != nil {
		return Acces{Type: changements.Droits, Detail: "Droits de root donnés à : " + m[1]}, true
	}
	compte, groupe := "", ""
	if m := reAjout.FindStringSubmatch(msg); m != nil {
		compte, groupe = m[1], m[2]
	} else if m := reAjoutPar.FindStringSubmatch(msg); m != nil {
		compte, groupe = m[1], m[3]
	}
	if groupe == "" || !slices.Contains(GroupesAdmin, groupe) {
		return Acces{}, false
	}
	return Acces{Type: changements.Droits, Detail: compte + " ajouté au groupe " + groupe}, true
}

// Refus de sudo : gardés en mémoire une heure (perdus au redémarrage : sans
// importance, ils recommencent si quelqu'un insiste).
const (
	FenetreSudo  = time.Hour
	maxComptes   = 1000 // couples machine et compte suivis
	maxParCompte = 100
)

type cleSudo struct {
	machine, compte string
	interdit        bool
}

type refus struct {
	t time.Time
	n int
}

// Suivi : branché sur les lignes de logs écrites.
type Suivi struct {
	// Noter : range un changement (changements.Detecteur).
	Noter func(changements.Changement)
	// Evenements : chronologie ; Apres : bureau à distance ouvert (entrée
	// suspecte ou non, voir serveur.go).
	Evenements *Evenements
	Apres      func(machine, adresse, compte string, le time.Time)

	mu   sync.Mutex
	sudo map[cleSudo][]refus
}

// Lignes : appelée avec les lignes de logs écrites.
func (s *Suivi) Lignes(ls []stockage.Ligne, t time.Time) {
	for _, l := range ls {
		a, ok := Lire(l)
		if !ok {
			continue
		}
		// Heure de la ligne, sauf si elle est fausse (futur, vieux rattrapage
		// de plus d'un jour : pas signalé maintenant).
		le := time.UnixMilli(l.T)
		if le.After(t) {
			le = t
		}
		if t.Sub(le) > 24*time.Hour {
			continue
		}
		if a.Type != "" {
			if s.Noter != nil {
				s.Noter(changements.Changement{Machine: l.Champs["host"], Le: le, Type: a.Type, Detail: a.Detail})
			}
			continue
		}
		s.Evenements.Noter(Evenement{Type: a.Evenement, Machine: l.Champs["host"], Adresse: a.Adresse, Compte: a.Compte, Detail: a.Detail, N: a.Essais, Dernier: le})
		if a.Evenement == WinOK && s.Apres != nil {
			s.Apres(l.Champs["host"], a.Adresse, a.Compte, le)
		}
		if a.Evenement != SudoRefuse {
			continue
		}
		s.refuser(cleSudo{l.Champs["host"], a.Compte, a.Interdit}, refus{le, a.Essais})
	}
}

func (s *Suivi) refuser(k cleSudo, r refus) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sudo == nil {
		s.sudo = map[cleSudo][]refus{}
	}
	l, vu := s.sudo[k]
	if !vu && len(s.sudo) >= maxComptes {
		return
	}
	if len(l) >= maxParCompte {
		l = slices.Delete(l, 0, 1)
	}
	s.sudo[k] = append(l, r)
}

// RefusSudo : commandes refusées à un compte dans l'heure.
type RefusSudo struct {
	Machine, Compte string
	N               int
	Interdit        bool
	Dernier         time.Time
}

// Refus : ceux de l'heure passée, triés par machine et compte. Oublie les
// plus anciens.
func (s *Suivi) Refus(t time.Time) []RefusSudo {
	if s == nil {
		return nil // serveur d'essai sans logs
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []RefusSudo
	for k, l := range s.sudo {
		l = slices.DeleteFunc(l, func(r refus) bool { return t.Sub(r.t) > FenetreSudo })
		if len(l) == 0 {
			delete(s.sudo, k)
			continue
		}
		s.sudo[k] = l
		x := RefusSudo{Machine: k.machine, Compte: k.compte, Interdit: k.interdit}
		for _, r := range l {
			x.N += r.n
			if r.t.After(x.Dernier) {
				x.Dernier = r.t
			}
		}
		out = append(out, x)
	}
	slices.SortFunc(out, func(a, b RefusSudo) int {
		return strings.Compare(a.Machine+"\x00"+a.Compte+strconv.FormatBool(a.Interdit), b.Machine+"\x00"+b.Compte+strconv.FormatBool(b.Interdit))
	})
	return out
}
