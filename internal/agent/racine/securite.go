// SPDX-License-Identifier: GPL-3.0-or-later

package racine

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Fichiers sensibles et réglages du serveur SSH (SPEC § 346 et 347).
//
// Seule une empreinte SHA-256 courte de chaque fichier sort d'ici, jamais son
// contenu. Du réglage de sshd, trois réponses : root peut-il entrer, les mots
// de passe sont-ils acceptés, les mots de passe vides aussi.

// FichierSensible : chemin et empreinte.
type FichierSensible struct {
	Chemin    string `json:"chemin"`
	Empreinte string `json:"empreinte"`
}

// Securite : ce que l'assistant a lu.
type Securite struct {
	Fichiers []FichierSensible `json:"fichiers,omitempty"`
	// ClesLues : dossiers personnels lisibles. Faux : service installé avant
	// le § 346 (ProtectHome=yes), les clés SSH autorisées ne sont pas suivies.
	ClesLues bool `json:"cles_lues"`
	// SSHD : vide si le serveur SSH n'est pas installé.
	SSHD map[string]string `json:"sshd,omitempty"`
	// Taches : empreintes de ce qui se lance tout seul (cron, systemd…,
	// SPEC § 366). TachesLues : cet assistant les suit (premier relevé : rien
	// n'est signalé).
	Taches     []FichierSensible `json:"taches,omitempty"`
	TachesLues bool              `json:"taches_lues,omitempty"`
	// SudoSansMdp : comptes et groupes qui deviennent root sans mot de passe
	// (SPEC § 368).
	SudoSansMdp []SudoSansMdp `json:"sudo_sans_mdp,omitempty"`
	// ComptesAdmin : comptes qui peuvent devenir root (SPEC § 371).
	ComptesAdmin []CompteAdmin `json:"comptes_admin,omitempty"`
	// ClesSSH : clés autorisées, par leur empreinte (SPEC § 398).
	ClesSSH []CleSSH `json:"cles_ssh,omitempty"`
	// MotifLu : cet assistant suit AuthorizedKeysFile (SPEC § 402).
	// ClesAilleurs : pourquoi d'autres clés peuvent ouvrir sans être vues
	// (commande, certificats, match, reseau, motif).
	MotifLu      bool     `json:"motif_lu,omitempty"`
	ClesAilleurs []string `json:"cles_ailleurs,omitempty"`
	// Comptes : ceux qui peuvent se connecter (SPEC § 404).
	Comptes []CompteLocal `json:"comptes,omitempty"`
	// SystemeLu : cet assistant suit aussi les comptes, PAM et ce qui se lance
	// à la connexion ; Choisis : chemins demandés par l'utilisateur (SPEC § 511).
	SystemeLu bool            `json:"systeme_lu,omitempty"`
	Choisis   []DossierChoisi `json:"choisis,omitempty"`
	// Traces de piratage (SPEC § 512) et bilan (§ 513).
	Traces    *Traces    `json:"traces,omitempty"`
	Controles []Controle `json:"controles,omitempty"`
}

// fichiersSysteme : comptes, et ce qui se lance à chaque connexion.
var fichiersSysteme = []string{"/etc/passwd", "/etc/group", "/etc/shadow", "/etc/environment", "/etc/profile",
	"/etc/bash.bashrc", "/etc/bashrc", "/etc/zsh/zshenv", "/root/.bashrc", "/root/.bash_profile", "/root/.profile", "/root/.zshrc"}

// dossiersSysteme : PAM vérifie les mots de passe ; profile.d se lance à la
// connexion.
var dossiersSysteme = []string{"/etc/pam.d", "/etc/profile.d"}

const (
	tailleMaxSensible = 1 << 20
	maxSensibles      = 300 // fichiers par machine
	maxPersonnels     = 100 // dossiers personnels regardés
	maxInclus         = 50  // fichiers lus pour le réglage de sshd
)

// lireSecurite : racine vide en vrai (« / ») ; un dossier d'essai dans les
// tests. ouvrir : ouverture sûre (ouvrirSur).
func lireSecurite(racine string) *Securite {
	s := &Securite{}
	ajouter := func(chemin string, personnel bool) {
		if len(s.Fichiers) >= maxSensibles {
			return
		}
		if e := empreinteFichier(racine, chemin, personnel); e != "" {
			s.Fichiers = append(s.Fichiers, FichierSensible{chemin, e})
		}
	}
	for _, f := range []string{"/etc/ssh/sshd_config", "/etc/sudoers"} {
		ajouter(f, false)
	}
	for _, d := range []string{"/etc/ssh/sshd_config.d", "/etc/sudoers.d"} {
		noms, _ := os.ReadDir(racine + d) // trié
		for _, n := range noms {
			if n.Name() != "README" {
				ajouter(d+"/"+n.Name(), false)
			}
		}
	}
	for _, d := range []string{"authorized_keys", "authorized_keys2"} {
		for _, p := range personnels(racine) {
			ajouter(p+"/.ssh/"+d, true)
		}
	}
	for _, f := range fichiersSysteme {
		ajouter(f, false)
	}
	for _, d := range dossiersSysteme {
		noms, _ := os.ReadDir(racine + d)
		for _, n := range noms {
			if !fichierDePassage(n.Name()) {
				ajouter(d+"/"+n.Name(), false)
			}
		}
	}
	s.SystemeLu = true
	conf := lireSSHD(racine)
	fichiers, reseau, trop := fichiersCles(racine, conf.motifs)
	for _, f := range fichiers { // réglés dans AuthorizedKeysFile
		if !slices.ContainsFunc(s.Fichiers, func(x FichierSensible) bool { return x.Chemin == f.chemin }) {
			ajouter(f.chemin, true)
		}
	}
	// Sous ProtectHome=yes, /root est vide (jamais le cas en vrai : .bashrc,
	// .profile…).
	noms, err := os.ReadDir(racine + "/root")
	s.ClesLues = err == nil && len(noms) > 0
	s.SSHD = conf.reglages
	s.MotifLu, s.ClesAilleurs = true, conf.ailleurs
	if reseau {
		s.ClesAilleurs = append(s.ClesAilleurs, "reseau")
	}
	var coupees bool
	if s.ClesSSH, coupees = clesAutorisees(racine, fichiers); trop || coupees {
		s.ClesAilleurs = append(s.ClesAilleurs, "trop")
	}
	s.Taches, s.TachesLues = tachesLancees(racine), true
	s.SudoSansMdp = sudoSansMdp(racine)
	s.ComptesAdmin = comptesAdmin(racine, s.SudoSansMdp)
	s.Comptes = comptesLocaux(racine)
	return s
}

// empreinteFichier : 16 premiers caractères de SHA-256 ; vide si absent ou
// illisible. Un dossier personnel appartient à un compte sans droits :
// ouverture sûre, et seulement si le fichier réel a gardé son nom (un lien vers
// /etc/shadow n'est pas lu).
func empreinteFichier(racine, chemin string, personnel bool) string {
	b := lireSensible(racine, chemin, personnel)
	if b == nil {
		return ""
	}
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:8])
}

func lireSensible(racine, chemin string, personnel bool) []byte {
	var verifier func(string) bool
	if personnel {
		nom := filepath.Base(chemin)
		verifier = func(reel string) bool {
			b := filepath.Base(reel)
			return b == nom || strings.HasPrefix(b, "authorized_keys")
		}
	}
	f, err := ouvrirSur(racine+chemin, true, verifier)
	if err != nil {
		return nil
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, tailleMaxSensible))
	if err != nil {
		return nil
	}
	if b == nil {
		b = []byte{}
	}
	return b
}

// personnels : dossiers personnels des comptes locaux (/etc/passwd), sans
// doublon. Ceux d'un montage réseau sont laissés de côté : un serveur NFS
// muet bloquerait l'assistant.
func personnels(racine string) []string {
	b, err := os.ReadFile(racine + "/etc/passwd") // #nosec G304 -- chemin fixe
	if err != nil {
		return nil
	}
	reseau := montagesReseau(racine)
	var out []string
	for _, l := range strings.Split(string(b), "\n") {
		c := strings.Split(l, ":")
		if len(c) < 7 || len(out) >= maxPersonnels {
			continue
		}
		p := filepath.Clean(c[5])
		if !filepath.IsAbs(p) || p == "/" || len(p) > 200 || slices.Contains(out, p) || surReseau(p, reseau) {
			continue
		}
		out = append(out, p)
	}
	return out
}

func surReseau(p string, reseau []string) bool {
	for _, m := range reseau {
		if p == m || strings.HasPrefix(p, strings.TrimSuffix(m, "/")+"/") {
			return true
		}
	}
	return false
}

// montagesReseau : points de montage NFS, SMB, FUSE et autofs.
func montagesReseau(racine string) []string {
	b, err := os.ReadFile(racine + "/proc/self/mounts") // #nosec G304 -- chemin fixe
	if err != nil {
		return nil
	}
	var out []string
	for _, l := range strings.Split(string(b), "\n") {
		c := strings.Fields(l)
		if len(c) < 3 {
			continue
		}
		t := c[2]
		if strings.HasPrefix(t, "nfs") || strings.HasPrefix(t, "fuse") || slices.Contains([]string{"cifs", "smb3", "smbfs", "9p", "ceph", "glusterfs", "autofs", "afs"}, t) {
			out = append(out, strings.ReplaceAll(c[1], `\040`, " "))
		}
	}
	return out
}

// confSSHD : ce qui est retenu du réglage de sshd.
type confSSHD struct {
	reglages map[string]string // nil : pas de serveur SSH
	motifs   []string          // AuthorizedKeysFile
	ailleurs []string          // autres sources de clés, pas lues
}

// clesParDefaut : AuthorizedKeysFile d'OpenSSH.
var clesParDefaut = []string{".ssh/authorized_keys", ".ssh/authorized_keys2"}

const maxMotifsCles = 5

// lireSSHD : lu dans sshd_config et les fichiers inclus, sans lancer sshd.
// Comme sshd : la première valeur lue compte ; ce qui suit « Match » ne vaut
// que pour certains comptes et n'est pas regardé, sauf pour dire que des clés
// sont lues ailleurs.
func lireSSHD(racine string) confSSHD {
	conf := confSSHD{motifs: clesParDefaut}
	brut := lireSensible(racine, "/etc/ssh/sshd_config", false)
	if brut == nil {
		return conf
	}
	v := map[string]string{}
	var motifs []string
	ailleurs := func(quoi string) {
		if !slices.Contains(conf.ailleurs, quoi) {
			conf.ailleurs = append(conf.ailleurs, quoi)
		}
	}
	n := 0
	var lire func(b []byte, profondeur int, match bool)
	lire = func(b []byte, profondeur int, match bool) {
		if n++; n > maxInclus || profondeur > 5 {
			return
		}
		sc := bufio.NewScanner(bytes.NewReader(b))
		for sc.Scan() {
			// « mot valeur », « mot<tabulation>valeur » ou « mot = valeur ». Seul
			// le mot passe en minuscules : la casse compte dans un chemin.
			cle, reste := strings.TrimSpace(sc.Text()), ""
			if i := strings.IndexAny(cle, " \t="); i >= 0 {
				cle, reste = cle[:i], strings.TrimPrefix(strings.TrimLeft(cle[i:], " \t"), "=")
			}
			cle = strings.ToLower(cle)
			if cle == "" || cle[0] == '#' {
				continue
			}
			mots := strings.Fields(strings.ReplaceAll(reste, `"`, ""))
			switch cle {
			case "match":
				match = true
			case "include":
				for _, m := range mots {
					if !filepath.IsAbs(m) {
						m = "/etc/ssh/" + m
					}
					fs, _ := filepath.Glob(racine + m)
					for _, f := range fs {
						if x := lireSensible(racine, strings.TrimPrefix(f, racine), false); x != nil {
							lire(x, profondeur+1, match)
						}
					}
				}
			case "authorizedkeysfile":
				switch {
				case len(mots) == 0:
				case match:
					ailleurs("match")
				case motifs == nil:
					motifs = mots
				}
			case "authorizedkeyscommand", "trustedusercakeys":
				if _, vu := v[cle]; vu && !match || len(mots) == 0 {
					continue
				}
				if !match {
					v[cle] = "vu"
				}
				if strings.ToLower(mots[0]) != "none" {
					ailleurs(map[string]string{"authorizedkeyscommand": "commande", "trustedusercakeys": "certificats"}[cle])
				}
			case "challengeresponseauthentication": // ancien nom
				cle = "kbdinteractiveauthentication"
				fallthrough
			case "permitrootlogin", "passwordauthentication", "permitemptypasswords", "kbdinteractiveauthentication", "usepam":
				if _, vu := v[cle]; !vu && !match && len(mots) > 0 {
					v[cle] = strings.ToLower(mots[0])
				}
			}
		}
	}
	lire(brut, 0, false)
	if len(motifs) > maxMotifsCles {
		motifs = motifs[:maxMotifsCles]
		ailleurs("motif")
	}
	switch {
	case len(motifs) > 0 && strings.ToLower(motifs[0]) == "none":
		conf.motifs = nil
	case motifs != nil:
		conf.motifs = motifs
	}
	conf.reglages = reglagesAffiches(v)
	return conf
}

// reglagesAffiches : trois réponses, d'après les valeurs lues et celles
// d'OpenSSH par défaut.
func reglagesAffiches(v map[string]string) map[string]string {
	ou := func(cle, defaut string) string { // valeurs par défaut d'OpenSSH
		if x := v[cle]; x != "" {
			return x
		}
		return defaut
	}
	ouiNon := func(b bool) string {
		if b {
			return "oui"
		}
		return "non"
	}
	root := ou("permitrootlogin", "prohibit-password")
	switch root {
	case "without-password":
		root = "prohibit-password"
	case "yes", "no", "prohibit-password", "forced-commands-only":
	default:
		root = "autre"
	}
	// Le clavier interactif (PAM) demande aussi le mot de passe.
	mdp := ou("passwordauthentication", "yes") == "yes" ||
		(ou("kbdinteractiveauthentication", "yes") == "yes" && ou("usepam", "no") == "yes")
	return map[string]string{"root": root, "mot_de_passe": ouiNon(mdp), "mot_de_passe_vide": ouiNon(mdp && ou("permitemptypasswords", "no") == "yes")}
}
