// SPDX-License-Identifier: GPL-3.0-or-later

package racine

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Bilan de sécurité (SPEC § 513) : des contrôles simples, tous faits en lisant
// un fichier. L'assistant répond bon ou pas bon ; le poids de chaque contrôle,
// la note et la façon de corriger sont côté serveur. Un contrôle qui n'a pas
// de sens sur cette machine (pas d'apt, pas de Samba…) n'est pas envoyé.

// Controle : une réponse. Detail : ce qui ne va pas, en peu de mots (chemin,
// compte, réglage).
type Controle struct {
	ID     string `json:"id"`
	Bon    bool   `json:"bon"`
	Detail string `json:"detail,omitempty"`
}

// bilan rassemble les réponses.
type bilan struct {
	racine string
	liste  []Controle
}

// noter : bon si rien n'est à redire.
func (b *bilan) noter(id string, soucis ...string) {
	d := soucis
	fin := ""
	if len(d) > 3 {
		d, fin = d[:3], ", … ("+strconv.Itoa(len(soucis))+")"
	}
	b.liste = append(b.liste, Controle{ID: id, Bon: len(soucis) == 0, Detail: coupeTrace(texteMontrable(strings.Join(d, ", "))) + fin})
}

// controler : racine vide en vrai. s : ce qui vient d'être lu (serveur SSH) ;
// t : programmes en marche.
func controler(racine string, s *Securite, t *Traces) []Controle {
	b := &bilan{racine: racine}
	b.noyau()
	b.reseau()
	b.comptes()
	b.fichiers()
	b.paquets()
	b.protections(s, t)
	b.partages()
	return b.liste
}

// sys : réglage du noyau ; faux : absent.
func (b *bilan) sys(nom string) (int, bool) {
	n, err := strconv.Atoi(lirePetit(b.racine+"/proc/sys/"+nom, 32))
	return n, err == nil
}

// reglage : ajoute à soucis si le réglage existe et ne convient pas.
func (b *bilan) reglage(soucis []string, vu *bool, nom string, bon func(int) bool) []string {
	n, ok := b.sys(nom)
	if !ok {
		return soucis
	}
	*vu = true
	if !bon(n) {
		soucis = append(soucis, strings.ReplaceAll(nom, "/", ".")+"="+strconv.Itoa(n))
	}
	return soucis
}

func auMoins(n int) func(int) bool { return func(x int) bool { return x >= n } }
func egal(n int) func(int) bool    { return func(x int) bool { return x == n } }

// enConteneur : dans un conteneur, le noyau est celui de l'hôte : ses réglages
// ne se changent pas ici.
func (b *bilan) enConteneur() bool {
	return lirePetit(b.racine+"/run/systemd/container", 64) != "" ||
		strings.Contains(lirePetit(b.racine+"/proc/1/environ", 4096), "container=")
}

func (b *bilan) noyau() {
	if b.enConteneur() {
		return
	}
	type r struct {
		nom string
		bon func(int) bool
	}
	for _, x := range []struct {
		id string
		l  []r
	}{
		{"noyau-memoire", []r{{"kernel/randomize_va_space", egal(2)}}},
		{"noyau-secrets", []r{{"kernel/kptr_restrict", auMoins(1)}, {"kernel/dmesg_restrict", egal(1)}}},
		{"noyau-liens", []r{{"fs/protected_symlinks", egal(1)}, {"fs/protected_hardlinks", egal(1)}}},
		{"noyau-copies", []r{{"fs/suid_dumpable", func(n int) bool { return n != 1 }}}},
		{"noyau-bpf", []r{{"kernel/unprivileged_bpf_disabled", auMoins(1)}}},
	} {
		var soucis []string
		vu := false
		for _, y := range x.l {
			soucis = b.reglage(soucis, &vu, y.nom, y.bon)
		}
		if vu {
			b.noter(x.id, soucis...)
		}
	}
	// AppArmor (Debian, Ubuntu, SUSE) ou SELinux (Red Hat).
	b.noterSi("confinement", lirePetit(b.racine+"/sys/module/apparmor/parameters/enabled", 8) == "Y" ||
		lirePetit(b.racine+"/sys/fs/selinux/enforce", 8) == "1", "")
}

func (b *bilan) noterSi(id string, bon bool, souci string) {
	b.liste = append(b.liste, Controle{ID: id, Bon: bon, Detail: map[bool]string{false: souci}[bon]})
}

func (b *bilan) reseau() {
	vu := false
	s := b.reglage(nil, &vu, "net/ipv4/conf/all/accept_redirects", egal(0))
	s = b.reglage(s, &vu, "net/ipv4/conf/all/accept_source_route", egal(0))
	if vu {
		b.noter("reseau-detours", s...)
	}
	// Le plus grand des deux compte (« all » ou la carte) : « default » est
	// repris par chaque carte.
	if tous, ok := b.sys("net/ipv4/conf/all/rp_filter"); ok {
		defaut, _ := b.sys("net/ipv4/conf/default/rp_filter")
		b.noterSi("reseau-usurpation", max(tous, defaut) >= 1, "net.ipv4.conf.all.rp_filter=0")
	}
	vu = false
	if s = b.reglage(nil, &vu, "net/ipv4/tcp_syncookies", auMoins(1)); vu {
		b.noter("reseau-saturation", s...)
	}
}

// comptes : mots de passe, d'après /etc/shadow. Aucun mot de passe, même
// chiffré, ne sort d'ici.
func (b *bilan) comptes() {
	shadow := lireSensible(b.racine, "/etc/shadow", false)
	if len(shadow) == 0 {
		return
	}
	ouvre := map[string]bool{} // comptes avec un vrai terminal
	passwd, _ := os.ReadFile(b.racine + "/etc/passwd")
	for _, l := range strings.Split(string(passwd), "\n") {
		if c := strings.Split(l, ":"); len(c) >= 7 {
			sh := filepath.Base(c[6])
			ouvre[c[0]] = sh != "nologin" && sh != "false" && sh != "sync"
		}
	}
	var vides, faibles []string
	for _, l := range strings.Split(string(shadow), "\n") {
		c := strings.Split(l, ":")
		if len(c) < 2 || c[0] == "" || !ouvre[c[0]] {
			continue
		}
		switch h := strings.TrimPrefix(c[1], "!"); {
		case c[1] == "":
			vides = append(vides, c[0])
		case h == "" || h[0] == '*' || h[0] == '!' || h == "x":
		case strings.HasPrefix(h, "$1$") || strings.HasPrefix(h, "$md5") || h[0] != '$': // MD5, ou DES (13 caractères)
			faibles = append(faibles, c[0])
		}
	}
	b.noter("comptes-sans-mdp", vides...)
	b.noter("comptes-mdp-faible", faibles...)
}

// droits : chemins dont les droits ne conviennent pas. interdits : bits de
// trop ; root : doit appartenir à root.
func (b *bilan) droits(chemins []string, interdits os.FileMode, root bool) (vus int, soucis []string) {
	for _, c := range chemins {
		i, err := os.Stat(b.racine + c) // #nosec G703 -- droits seulement, rien n'est lu ; chemins fixes, ou dossiers personnels écrits par root dans /etc/passwd
		if err != nil {
			continue
		}
		vus++
		if i.Mode().Perm()&interdits != 0 || root && !estARoot(i) {
			soucis = append(soucis, c)
		}
	}
	return vus, soucis
}

func (b *bilan) dans(dossier string, garder func(os.DirEntry) bool) (out []string) {
	l, _ := os.ReadDir(b.racine + dossier)
	for _, e := range l {
		if len(out) < 5000 && (garder == nil || garder(e)) {
			out = append(out, dossier+"/"+e.Name())
		}
	}
	return out
}

func ordinaire(e os.DirEntry) bool { return e.Type().IsRegular() }

func (b *bilan) fichiers() {
	regle := func(id string, chemins []string, interdits os.FileMode, root bool) {
		if n, s := b.droits(chemins, interdits, root); n > 0 {
			b.noter(id, s...)
		}
	}
	regle("droits-shadow", []string{"/etc/shadow", "/etc/gshadow"}, 0o027, true)
	regle("droits-comptes", append([]string{"/etc/passwd", "/etc/group", "/etc/sudoers", "/etc/ssh/sshd_config"},
		b.dans("/etc/sudoers.d", ordinaire)...), 0o022, true)
	regle("droits-cles-hote", b.dans("/etc/ssh", func(e os.DirEntry) bool {
		return strings.HasPrefix(e.Name(), "ssh_host_") && strings.HasSuffix(e.Name(), "_key")
	}), 0o037, true)
	taches := []string{"/etc/crontab"}
	for _, d := range []string{"/etc/cron.d", "/etc/cron.hourly", "/etc/cron.daily", "/etc/cron.weekly", "/etc/cron.monthly", dossierSystemd} {
		taches = append(taches, b.dans(d, ordinaire)...)
	}
	regle("droits-taches", taches, 0o002, true)
	var progs []string
	for _, d := range suidCourts {
		if i, err := os.Lstat(b.racine + d); err == nil && i.IsDir() {
			progs = append(append(progs, d), b.dans(d, ordinaire)...)
		}
	}
	regle("droits-programmes", progs, 0o002, false)
	// Dossiers personnels des personnes et de root, et leurs clés SSH.
	var persos, ssh []string
	passwd, _ := os.ReadFile(b.racine + "/etc/passwd")
	locaux := personnels(b.racine)
	for _, l := range strings.Split(string(passwd), "\n") {
		c := strings.Split(l, ":")
		if len(c) < 7 {
			continue
		}
		uid, err := strconv.ParseUint(c[2], 10, 32)
		if p := filepath.Clean(c[5]); err == nil && (uid == 0 || uid >= 1000 && uid < 60000) && slices.Contains(locaux, p) {
			persos, ssh = append(persos, p), append(ssh, p+"/.ssh")
		}
	}
	n, s := b.droits(persos, 0o002, false)
	_, s2 := b.droits(ssh, 0o022, false)
	if n > 0 {
		b.noter("droits-personnels", append(s, s2...)...)
	}
	// /tmp : chacun n'efface que ses fichiers (« sticky »).
	vus, soucis := 0, []string(nil)
	for _, d := range []string{"/tmp", "/var/tmp"} {
		if i, err := os.Stat(b.racine + racineSysteme + d); err == nil && i.IsDir() {
			vus++
			if i.Mode().Perm()&0o002 != 0 && i.Mode()&os.ModeSticky == 0 {
				soucis = append(soucis, d)
			}
		}
	}
	if vus > 0 {
		b.noter("droits-tmp", soucis...)
	}
}

// existe : fichier ou dossier présent.
func (b *bilan) existe(chemins ...string) bool {
	return slices.ContainsFunc(chemins, func(c string) bool {
		_, err := os.Stat(b.racine + c)
		return err == nil
	})
}

// lignes : lignes utiles d'un fichier de réglage (sans commentaire).
func (b *bilan) lignes(chemin string, commentaires ...string) (out []string) {
	for _, l := range strings.Split(string(lireSensible(b.racine, chemin, false)), "\n") {
		l = strings.TrimSpace(l)
		if l != "" && !slices.ContainsFunc(commentaires, func(c string) bool { return strings.HasPrefix(l, c) }) {
			out = append(out, l)
		}
	}
	return out
}

func (b *bilan) paquets() {
	apt := b.existe("/etc/apt/apt.conf.d")
	// Proxmox demande une mise à jour complète, faite à la main.
	proxmox := b.existe("/usr/bin/pveversion", "/usr/sbin/proxmox-backup-manager")
	switch {
	case proxmox:
	case apt:
		actif := false
		for _, f := range b.dans("/etc/apt/apt.conf.d", nil) { // trié : le dernier gagne
			for _, l := range b.lignes(f, "//", "#") {
				if r, ok := strings.CutPrefix(l, "APT::Periodic::Unattended-Upgrade"); ok {
					v := strings.Trim(r, " \t\";")
					actif = v != "" && v != "0" && v != "never"
				}
			}
		}
		b.noterSi("maj-auto", actif && b.existe("/usr/bin/unattended-upgrade", "/usr/bin/unattended-upgrades"), "")
	case b.existe("/etc/dnf"):
		l, _ := filepath.Glob(b.racine + "/etc/systemd/system/timers.target.wants/dnf*automatic*.timer")
		b.noterSi("maj-auto", len(l) > 0, "")
	}
	var soucis []string
	switch {
	case apt:
		for _, f := range append([]string{"/etc/apt/sources.list"}, b.dans("/etc/apt/sources.list.d", nil)...) {
			if !strings.HasSuffix(f, ".list") && !strings.HasSuffix(f, ".sources") {
				continue
			}
			if slices.ContainsFunc(b.lignes(f, "#"), func(l string) bool {
				l = strings.ToLower(strings.ReplaceAll(l, " ", ""))
				return strings.Contains(l, "trusted=yes") || strings.HasPrefix(l, "trusted:yes")
			}) {
				soucis = append(soucis, f)
			}
		}
		b.noter("depots", soucis...)
	case b.existe("/etc/yum.repos.d"):
		for _, f := range b.dans("/etc/yum.repos.d", nil) {
			actif, sans := true, false // une section à la fois
			for _, l := range append(b.lignes(f, "#", ";"), "[fin]") {
				l = strings.ReplaceAll(l, " ", "")
				switch {
				case strings.HasPrefix(l, "["):
					if actif && sans && !slices.Contains(soucis, f) {
						soucis = append(soucis, f)
					}
					actif, sans = true, false
				case strings.HasPrefix(l, "enabled=0"):
					actif = false
				case strings.HasPrefix(l, "gpgcheck=0"):
					sans = true
				}
			}
		}
		b.noter("depots", soucis...)
	}
}

func (b *bilan) protections(s *Securite, t *Traces) {
	// Essais de mot de passe SSH : sans objet si seules les clés sont acceptées.
	if s != nil && len(s.SSHD) > 0 && t != nil && len(t.noms) > 0 {
		arrete := s.SSHD["mot_de_passe"] == "non" || t.noms["fail2ban-server"] || t.noms["crowdsec"] || t.noms["sshguard"] || t.noms["denyhosts"]
		b.noterSi("essais-ssh", arrete, "")
	}
	// Des logs gardés après un redémarrage : sinon, plus rien à lire après
	// une intrusion.
	garde := b.existe("/var/log/journal")
	for _, f := range []string{"/var/log/syslog", "/var/log/messages", "/var/log/auth.log", "/var/log/secure"} {
		if i, err := os.Stat(b.racine + f); err == nil && time.Since(i.ModTime()) < 7*24*time.Hour {
			garde = true
		}
	}
	for _, f := range append([]string{"/etc/systemd/journald.conf"}, b.dans("/etc/systemd/journald.conf.d", nil)...) {
		for _, l := range b.lignes(f, "#", ";") {
			if l = strings.ReplaceAll(l, " ", ""); l == "Storage=persistent" {
				garde = true
			}
		}
	}
	b.noterSi("logs-gardes", garde, "")
	// Accès au socket de Docker = droits root.
	for _, f := range []string{"/run/docker.sock", "/run/podman/podman.sock"} {
		if i, err := os.Stat(b.racine + f); err == nil {
			b.noterSi("socket-docker", i.Mode().Perm()&0o006 == 0, f)
			break
		}
	}
}

func (b *bilan) partages() {
	var exports, soucis []string
	for _, f := range append([]string{"/etc/exports"}, b.dans("/etc/exports.d", nil)...) {
		suite := false // « \ » en fin de ligne : la suivante continue
		for _, l := range b.lignes(f, "#") {
			l, encore := strings.CutSuffix(l, `\`)
			if suite {
				exports[len(exports)-1] += " " + l
			} else {
				exports = append(exports, l)
			}
			suite = encore
		}
	}
	for _, l := range exports {
		c := strings.Fields(l)
		if len(c) == 0 {
			continue
		}
		// Ouvert à tous : « /partage *(rw) », « /partage (rw) » (un espace de
		// trop suffit) ou aucune adresse. « no_root_squash » : root d'une autre
		// machine reste root ici.
		if strings.Contains(l, "no_root_squash") || len(c) == 1 || slices.ContainsFunc(c[1:], func(x string) bool {
			hote, _, _ := strings.Cut(x, "(")
			return hote == "" || hote == "*" || hote == "0.0.0.0/0" || hote == "::/0"
		}) {
			soucis = append(soucis, c[0])
		}
	}
	if len(exports) > 0 {
		b.noter("partage-nfs", soucis...)
	}
	if b.existe("/etc/samba/smb.conf") {
		ancien := ""
		for _, l := range b.lignes("/etc/samba/smb.conf", "#", ";") {
			cle, v, _ := strings.Cut(l, "=")
			cle = strings.ToLower(strings.Join(strings.Fields(cle), " "))
			if v = strings.ToUpper(strings.TrimSpace(v)); cle == "server min protocol" || cle == "min protocol" {
				ancien = ""
				if v == "NT1" || v == "CORE" || v == "COREPLUS" || strings.HasPrefix(v, "LANMAN") {
					ancien = "server min protocol = " + v
				}
			}
		}
		b.noterSi("partage-smb1", ancien == "", ancien)
	}
}
