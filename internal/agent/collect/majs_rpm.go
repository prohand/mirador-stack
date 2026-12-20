// SPDX-License-Identifier: GPL-3.0-or-later

package collect

// Mises à jour sur les distributions à paquets RPM (SPEC § 169) :
//   - dnf (Rocky, Alma, RHEL, Fedora ; dnf 4 et dnf5) ;
//   - zypper (openSUSE, SLES).
//
// Même principe qu'avec apt (majs.go) : lecture seule, sans droits root,
// sans rafraîchir les dépôts (c'est le rôle du minuteur de la distribution :
// dnf-makecache.timer, ou un « dnf makecache » / « zypper refresh »).
// Les séries gardent leur nom historique « apt_* » : règles d'alerte et
// interface les lisent déjà, quelle que soit la distribution.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Chemins figés des gestionnaires de paquets reconnus.
const (
	cheminDnf    = "/usr/bin/dnf"
	cheminZypper = "/usr/bin/zypper"
)

// separateurSecurite : sépare, dans la sortie combinée, la liste complète
// de celle des mises à jour de sécurité (ne peut pas venir de dnf ni de
// zypper : une ligne de paquet a toujours plusieurs champs).
const separateurSecurite = "### mirador securite ###"

// fichiersRpm : dates surveillées (nouvelles listes, paquets installés).
// Changement → nouveau calcul 2 min plus tard, comme avec apt.
var fichiersRpm = []string{
	"/var/cache/dnf", "/var/cache/libdnf5", // listes de dnf 4 / dnf5
	"/var/cache/zypp/solv", "/var/cache/zypp/raw", // listes de zypper
	"/var/lib/rpm/rpmdb.sqlite", "/usr/lib/sysimage/rpm/rpmdb.sqlite", // paquets installés
	"/var/lib/rpm/Packages", // ancien format (RHEL 8)
}

// choisirGestionnaire règle le collecteur selon le gestionnaire présent :
// apt d'abord (Debian, Ubuntu), puis dnf, puis zypper. Aucun : apt (absent,
// le collecteur ne fait alors que le fichier « redémarrage nécessaire »).
func (m *MisesAJour) choisirGestionnaire(present func(string) bool) {
	switch {
	case present(cheminAptGet):
		return // réglages par défaut (apt)
	case present(cheminDnf):
		m.commande = cheminDnf
		m.statutDpkg = ""
		m.listesApt = fichiersRpm
		m.lancer = m.lancerDnf
		m.analyser = lireDnf
		m.redemarrage = redemarrageNoyau("/lib/modules", noyauCourant)
	case present(cheminZypper):
		m.commande = cheminZypper
		m.statutDpkg = ""
		m.listesApt = fichiersRpm
		m.fichierRedemarrage = "/run/reboot-needed" // posé par zypper
		m.lancer = m.lancerZypper
		m.analyser = lireZypper
	}
}

// dossierPaquets : HOME donné à dnf (dnf5 y écrit son état). Le service
// de l'agent n'a que son dossier d'état en écriture (systemd le donne dans
// STATE_DIRECTORY).
func dossierPaquets() string {
	base := os.Getenv("STATE_DIRECTORY")
	if i := strings.IndexByte(base, ':'); i >= 0 {
		base = base[:i] // plusieurs dossiers : le premier
	}
	if base == "" {
		base = "/var/lib/mirador-agent"
	}
	return filepath.Join(base, "paquets")
}

// lancerDnf : liste complète, puis liste « sécurité » (deux appels de
// dnf, ~0,3 à 0,7 s chacun, toutes les 6 h). -C : cache seulement.
func (m *MisesAJour) lancerDnf(ctx context.Context) ([]byte, error) {
	home := dossierPaquets()
	if err := os.MkdirAll(home, 0o700); err != nil {
		return nil, err
	}
	env := []string{"LANG=C", "LC_ALL=C", "PATH=/usr/sbin:/usr/bin:/sbin:/bin", "HOME=" + home}
	// check-update : code 100 = des mises à jour existent (pas une erreur).
	tout, err := executer(ctx, m.commande, env, []int{100}, "-C", "-q", "check-update")
	if err != nil {
		return nil, err
	}
	sec, err := executer(ctx, m.commande, env, []int{100}, "-C", "-q", "check-update", "--security")
	if err != nil {
		return nil, err
	}
	return joindreSorties(tout, sec), nil
}

// lancerZypper : paquets à mettre à jour, puis correctifs de sécurité.
func (m *MisesAJour) lancerZypper(ctx context.Context) ([]byte, error) {
	env := []string{"LANG=C", "LC_ALL=C", "PATH=/usr/sbin:/usr/bin:/sbin:/bin", "HOME=" + dossierPaquets()}
	// Codes 100 à 106 : informations (« mises à jour nécessaires »…).
	info := []int{100, 101, 102, 103, 104, 105, 106}
	base := []string{"--non-interactive", "--no-refresh", "--xmlout"}
	tout, err := executer(ctx, m.commande, env, info, append(base, "list-updates")...)
	if err != nil {
		return nil, err
	}
	sec, err := executer(ctx, m.commande, env, info, append(base, "list-patches", "--category", "security")...)
	if err != nil {
		return nil, err
	}
	return joindreSorties(tout, sec), nil
}

func joindreSorties(tout, sec []byte) []byte {
	b := make([]byte, 0, len(tout)+len(sec)+len(separateurSecurite)+2)
	b = append(b, tout...)
	b = append(b, '\n')
	b = append(b, separateurSecurite...)
	b = append(b, '\n')
	return append(b, sec...)
}

// couperSorties : inverse de joindreSorties.
func couperSorties(sortie []byte) (tout, sec []byte) {
	tout, sec, _ = bytes.Cut(sortie, []byte("\n"+separateurSecurite+"\n"))
	return tout, sec
}

// executer lance une commande au chemin et aux arguments figés, avec un
// environnement minimal et une sortie bornée. Les codes de sortie de
// « accepte » ne sont pas des erreurs.
func executer(ctx context.Context, chemin string, env []string, accepte []int, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, chemin, args...) // #nosec G204 -- chemin et arguments figés dans le code
	cmd.Env = env
	cmd.Dir = "/"
	var sortie limiteur
	sortie.max = tailleMaxSortie
	cmd.Stdout = &sortie
	cmd.WaitDelay = 5 * time.Second
	if err := cmd.Run(); err != nil {
		var e *exec.ExitError
		if !errors.As(err, &e) || !slices.Contains(accepte, e.ExitCode()) {
			return nil, err
		}
	}
	if sortie.tronque {
		return nil, errors.New("sortie de " + filepath.Base(chemin) + " trop longue")
	}
	return sortie.buf.Bytes(), nil
}

// lireDnf lit « dnf check-update » (dnf 4 et dnf5) :
//
//	curl.x86_64        7.76.1-44.el9_9.1     baseos
//
// dnf5 ajoute une ligne « Upgrades » ; dnf 4 coupe un nom trop long (le
// reste passe à la ligne suivante) ; la partie « Obsoleting Packages » est
// ignorée. La version installée n'est pas donnée par dnf (vide).
func lireDnf(sortie []byte) (paquets []paquetAJour, total, securite, nouveaux int) {
	tout, sec := couperSorties(sortie)
	securises := map[string]bool{}
	for _, p := range lignesDnf(sec) {
		securises[p.nom] = true
	}
	for _, p := range lignesDnf(tout) {
		total++
		if securises[p.nom] {
			p.securite = true
			securite++
		}
		if len(paquets) < maxPaquetsListes {
			paquets = append(paquets, p)
		}
	}
	return paquets, total, securite, 0
}

func lignesDnf(sortie []byte) []paquetAJour {
	var liste []paquetAJour
	sc := bufio.NewScanner(bytes.NewReader(sortie))
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	enAttente := "" // nom seul sur sa ligne (dnf 4, nom long)
	for sc.Scan() {
		ligne := sc.Text()
		if strings.HasPrefix(ligne, "Obsoleting") {
			break
		}
		champs := strings.Fields(ligne)
		if enAttente != "" && len(champs) == 2 && strings.HasPrefix(ligne, " ") {
			champs = append([]string{enAttente}, champs...)
		}
		enAttente = ""
		switch {
		case len(champs) == 1 && strings.Contains(champs[0], "."):
			enAttente = champs[0]
			continue
		case len(champs) != 3 || !strings.Contains(champs[0], "."):
			continue
		}
		nom := champs[0]
		if i := strings.LastIndexByte(nom, '.'); i > 0 {
			nom = nom[:i] // sans l'architecture
		}
		liste = append(liste, paquetAJour{nom: borne(nom, 128), apres: borne(champs[1], 64)})
	}
	return liste
}

// Éléments lus dans la sortie XML de zypper.
type xmlZypper struct {
	Mises []struct {
		Type      string `xml:"kind,attr"`
		Nom       string `xml:"name,attr"`
		Version   string `xml:"edition,attr"`
		Ancienne  string `xml:"edition-old,attr"`
		Categorie string `xml:"category,attr"`
		Etat      string `xml:"status,attr"`
	} `xml:"update-status>update-list>update"`
}

// lireZypper lit « zypper --xmlout list-updates » (paquets, avec version
// installée) et « list-patches --category security ». Sécurité : nombre de
// correctifs de sécurité nécessaires (zypper ne relie pas ses correctifs
// aux paquets dans cette sortie), borné au nombre de paquets.
func lireZypper(sortie []byte) (paquets []paquetAJour, total, securite, nouveaux int) {
	tout, sec := couperSorties(sortie)
	var t, s xmlZypper
	_ = xml.Unmarshal(tout, &t) // sortie illisible : rien à compter
	_ = xml.Unmarshal(sec, &s)
	for _, u := range t.Mises {
		if u.Type != "package" || u.Nom == "" {
			continue
		}
		total++
		if len(paquets) < maxPaquetsListes {
			paquets = append(paquets, paquetAJour{nom: borne(u.Nom, 128), avant: borne(u.Ancienne, 64), apres: borne(u.Version, 64)})
		}
	}
	for _, u := range s.Mises {
		if u.Type == "patch" && u.Categorie == "security" && (u.Etat == "" || u.Etat == "needed") {
			securite++
		}
	}
	return paquets, total, min(securite, total), 0
}

// noyauCourant : version du noyau en marche (« 5.14.0-611.el9.x86_64 »).
func noyauCourant() string {
	b, err := os.ReadFile("/proc/sys/kernel/osrelease")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// redemarrageNoyau : sans fichier « reboot-required » (Rocky, Fedora…),
// redémarrage nécessaire si le dernier noyau installé (dossier le plus
// récent de /lib/modules) n'est pas celui en marche. Un dossier sans
// fichier « vmlinuz » ni « modules.dep » (restes d'un noyau retiré) est
// ignoré.
func redemarrageNoyau(dossier string, courant func() string) func() (bool, bool) {
	return func() (requis, connu bool) {
		enMarche := courant()
		entrees, err := os.ReadDir(dossier)
		if err != nil || enMarche == "" {
			return false, false
		}
		var dernier string
		var date time.Time
		for _, e := range entrees {
			if !e.IsDir() {
				continue
			}
			ref := filepath.Join(dossier, e.Name(), "modules.dep")
			fi, err := os.Stat(ref)
			if err != nil {
				if fi, err = os.Stat(filepath.Join(dossier, e.Name(), "vmlinuz")); err != nil {
					continue
				}
			}
			if fi.ModTime().After(date) {
				dernier, date = e.Name(), fi.ModTime()
			}
		}
		if dernier == "" {
			return false, false
		}
		return dernier != enMarche, true
	}
}
