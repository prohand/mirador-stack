// SPDX-License-Identifier: GPL-3.0-or-later

package collect

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"mirador-stack/internal/agent/metrics"
	"mirador-stack/internal/gardien"
)

// MisesAJour produit :
//   - apt_upgrades_pending : paquets installés qui ont une nouvelle version
//     (comme « apt list --upgradable » : retour du 25/11, les nouveaux
//     paquets tirés par la mise à jour étaient comptés aussi) ;
//   - apt_upgrades_security_pending : dont mises à jour de sécurité ;
//   - apt_upgrades_new_pending : nouveaux paquets que la mise à jour
//     installerait (noyau, dépendance), comptés à part ;
//   - node_reboot_required : 1 si /run/reboot-required existe ;
//   - apt_upgrade_package{package, from, to, security} : un paquet à mettre
//     à jour (valeur 1), 200 au plus (SPEC § 42.3 : liste montrée sur la
//     page de la machine) ; étiquette « source » en plus pour un paquet de
//     sécurité dont le paquet source a un autre nom (SPEC § 248.7) ;
//   - apt_package_installed{package, from, to} : paquets installés depuis
//     48 h, d'après /var/log/dpkg.log (valeur : heure, dpkg.go, SPEC § 47) ;
//   - apt_upgrades_calcule_le : heure (Unix) du dernier calcul réussi ;
//   - mirador_agent_mises_a_jour_echec{raison} : le dernier calcul a échoué
//     (la page de la machine le dit au lieu d'attendre en silence, SPEC § 127).
//
// Méthode (SPEC.md § 6.2) : « apt-get --simulate dist-upgrade », chemin et
// arguments figés dans le code, sans droits root (la simulation n'en demande
// pas), dans une goroutine à part pour ne pas retarder la collecte. Les
// listes de paquets ne sont PAS rafraîchies par l'agent : c'est le rôle du
// timer apt-daily de Debian/Ubuntu (ou d'un « apt update »). Le calcul est
// refait (SPEC § 127) :
//   - 2 min après qu'apt a de nouvelles listes (après un apt update : date
//     du dossier des listes et du cache d'apt, relue à chaque passage) ;
//   - 2 min après une installation (dpkg.log) ;
//   - 15 min après un échec ;
//   - sinon toutes les 6 heures.
//
// La dernière valeur est renvoyée à chaque passage (60 s) pour que la série
// ne disparaisse pas entre deux mesures.
type MisesAJour struct {
	commande           string // /usr/bin/apt-get (figé, modifiable seulement par les tests)
	fichierRedemarrage string
	listesApt          []string // dates surveillées (dossier des listes, cache)
	periode            time.Duration
	delai              time.Duration
	lancer             func(ctx context.Context) ([]byte, error)
	// analyser : lecture de la sortie de lancer (apt, dnf ou zypper).
	analyser func([]byte) (paquets []paquetAJour, total, securite, nouveaux int)
	// redemarrage : sans fichier « reboot-required » (dnf), redémarrage
	// nécessaire d'après les noyaux installés ; connu=false : on ne sait pas.
	redemarrage func() (requis, connu bool)
	maintenant  func() time.Time

	mu       sync.Mutex
	enCours  bool
	derniere time.Time
	ok       bool // au moins une mesure réussie
	total    int
	securite int
	nouveaux int
	paquets  []paquetAJour
	erreur   error
	calcule  time.Time // dernier calcul réussi
	listes   time.Time // date des listes d'apt vue au passage précédent
	aRefaire bool      // changement vu (apt update, installation), calcul à refaire

	dpkg journalDpkg // paquets installés (SPEC § 47)
	// statutDpkg : base des paquets installés de dpkg, lue après chaque
	// calcul pour le paquet source des paquets de sécurité (vide : rpm).
	statutDpkg string
}

// paquetAJour : une ligne « Inst » de la simulation.
type paquetAJour struct {
	nom, avant, apres string
	securite          bool
	// source : paquet source Debian (« openssl » pour libssl3), rempli pour
	// les paquets de sécurité quand il diffère du nom (SPEC § 248.7) : les
	// bases de vulnérabilités (OSV) sont rangées par paquet source.
	source string
}

// maxPaquetsListes : au-delà, seuls les premiers sont envoyés (le nombre
// total reste juste) : quelques centaines de séries au pire.
const maxPaquetsListes = 200

// cheminAptGet : seul programme lancé par ce collecteur.
const cheminAptGet = "/usr/bin/apt-get"

// NewMisesAJour crée le collecteur pour le gestionnaire de paquets présent
// (apt, dnf ou zypper, SPEC § 169) ; aucun : seul le redémarrage est suivi.
func NewMisesAJour() *MisesAJour {
	m := &MisesAJour{
		commande:           cheminAptGet,
		fichierRedemarrage: "/run/reboot-required",
		listesApt:          []string{"/var/lib/apt/lists", "/var/cache/apt/pkgcache.bin"},
		periode:            6 * time.Hour,
		delai:              2 * time.Minute,
		maintenant:         time.Now,
		dpkg:               journalDpkg{chemin: cheminDpkgLog},
		statutDpkg:         "/var/lib/dpkg/status",
	}
	m.lancer = m.lancerAptGet
	m.analyser = lireMisesAJour
	m.choisirGestionnaire(func(c string) bool { _, err := os.Stat(c); return err == nil })
	return m
}

func (m *MisesAJour) Nom() string { return "mises_a_jour" }
func (m *MisesAJour) Lent() bool  { return true }

func (m *MisesAJour) Collecter(b *metrics.Batch) error {
	if m.redemarrage != nil {
		if requis, connu := m.redemarrage(); connu {
			b.Add("node_reboot_required", bool01(requis))
		}
	} else {
		_, err := os.Stat(m.fichierRedemarrage)
		b.Add("node_reboot_required", bool01(err == nil))
	}

	if _, err := os.Stat(m.commande); err != nil {
		return nil // aucun gestionnaire de paquets connu : rien à mesurer
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	// Paquets installés : liste lue au fil de dpkg.log. Après une
	// installation, la liste « à mettre à jour » est recalculée (2 min
	// plus tard, le temps qu'apt finisse) au lieu d'attendre 6 h.
	if m.dpkg.lire(m.maintenant()) {
		m.aRefaire = true
	}
	// Nouvelles listes d'apt (apt update) : nouveau calcul 2 min plus tard.
	if d := m.dateListes(); !d.IsZero() {
		if !m.listes.IsZero() && d.After(m.listes) {
			m.aRefaire = true
		}
		m.listes = d
	}
	// Vu pendant un calcul : gardé pour le passage suivant (il était oublié,
	// et la liste restait ancienne jusqu'à 6 h).
	if m.aRefaire && !m.enCours {
		m.aRefaire = false
		m.derniere = m.maintenant().Add(-m.periode + 2*time.Minute)
	}
	for _, p := range m.dpkg.liste {
		b.Add("apt_package_installed", float64(p.le.Unix()), metrics.L("package", p.nom),
			metrics.L("from", p.avant), metrics.L("to", p.apres))
	}
	if !m.enCours && (m.derniere.IsZero() || m.maintenant().Sub(m.derniere) >= m.periode) {
		m.enCours = true
		m.derniere = m.maintenant()
		go m.mesurer()
	}
	if m.erreur != nil {
		b.Add("mirador_agent_mises_a_jour_echec", 1, metrics.L("raison", raisonEchec(filepath.Base(m.commande), m.erreur)))
	}
	if m.ok {
		b.Add("apt_upgrades_calcule_le", float64(m.calcule.Unix()))
		b.Add("apt_upgrades_pending", float64(m.total))
		b.Add("apt_upgrades_security_pending", float64(m.securite))
		b.Add("apt_upgrades_new_pending", float64(m.nouveaux))
		for _, p := range m.paquets {
			if p.source != "" {
				b.Add("apt_upgrade_package", 1, metrics.L("package", p.nom), metrics.L("from", p.avant),
					metrics.L("to", p.apres), metrics.L("security", "1"), metrics.L("source", p.source))
				continue
			}
			b.Add("apt_upgrade_package", 1, metrics.L("package", p.nom), metrics.L("from", p.avant),
				metrics.L("to", p.apres), metrics.L("security", bool01s(p.securite)))
		}
	}
	return m.erreur
}

// mesurer lance la simulation puis range le résultat.
func (m *MisesAJour) mesurer() {
	defer func() { // même après une erreur imprévue : refait à la période suivante
		m.mu.Lock()
		defer m.mu.Unlock()
		m.enCours = false
	}()
	defer gardien.Rattraper("relevé : mises à jour")
	ctx, annuler := context.WithTimeout(context.Background(), m.delai)
	defer annuler()
	sortie, err := m.lancer(ctx)
	var paquets []paquetAJour
	total, securite, nouveaux := 0, 0, 0
	if err == nil {
		paquets, total, securite, nouveaux = m.analyser(sortie)
		if m.statutDpkg != "" && securite > 0 {
			ajouterSources(m.statutDpkg, paquets)
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.erreur = err
	if err == nil {
		m.ok, m.total, m.securite, m.nouveaux, m.paquets = true, total, securite, nouveaux, paquets
		m.calcule = m.maintenant()
	} else {
		// Échec : nouvel essai dans 15 min au lieu de 6 h.
		m.derniere = m.maintenant().Add(-m.periode + reessaiEchec)
	}
}

// reessaiEchec : délai avant un nouveau calcul après un échec.
const reessaiEchec = 15 * time.Minute

// dateListes : la plus récente des dates surveillées (zéro si aucune).
func (m *MisesAJour) dateListes() time.Time {
	var d time.Time
	for _, c := range m.listesApt {
		if fi, err := os.Stat(c); err == nil && fi.ModTime().After(d) {
			d = fi.ModTime()
		}
	}
	return d
}

// raisonEchec : motif court et sûr pour une étiquette (100 caractères,
// lettres, chiffres et ponctuation simple).
func raisonEchec(outil string, err error) string {
	var e *exec.ExitError
	texte := err.Error()
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		texte = outil + " : pas de réponse en 2 min"
	case errors.As(err, &e) && e.ExitCode() == -1:
		texte = outil + " arrêté (" + e.String() + ")"
	case errors.As(err, &e):
		texte = outil + " : code de sortie " + strconv.Itoa(e.ExitCode())
	}
	var b strings.Builder
	for _, c := range texte {
		if b.Len() >= 100 {
			break
		}
		if c == '\n' || c == '\r' || c == '\t' {
			c = ' '
		}
		if c >= ' ' && c != '"' && c != '\\' {
			b.WriteRune(c)
		}
	}
	return b.String()
}

// tailleMaxSortie : au-delà, la sortie d'apt-get est tronquée (protection mémoire).
const tailleMaxSortie = 2 << 20

// lancerAptGet exécute la simulation avec un environnement minimal.
func (m *MisesAJour) lancerAptGet(ctx context.Context) ([]byte, error) {
	cmd := exec.CommandContext(ctx, m.commande, "--simulate", "--quiet", "dist-upgrade") // #nosec G204 -- chemin et arguments figés
	cmd.Env = []string{"LANG=C", "LC_ALL=C", "PATH=/usr/sbin:/usr/bin:/sbin:/bin"}
	var sortie limiteur
	sortie.max = tailleMaxSortie
	cmd.Stdout = &sortie
	// Un enfant qui garderait la sortie ouverte ne bloque plus la mesure
	// pour toujours (relecture du 21/11).
	cmd.WaitDelay = 5 * time.Second
	if err := cmd.Run(); err != nil {
		return nil, err
	}
	if sortie.tronque {
		return nil, errors.New("sortie d'apt-get trop longue")
	}
	return sortie.buf.Bytes(), nil
}

// compterMisesAJour : nombre de mises à jour, dont de sécurité.
func compterMisesAJour(sortie []byte) (total, securite int) {
	_, total, securite, _ = lireMisesAJour(sortie)
	return total, securite
}

// lireMisesAJour lit les lignes « Inst paquet [ancienne] (nouvelle origine [arch]) ».
// Une mise à jour (ligne avec [ancienne]) compte dans total ; un nouveau
// paquet (sans [ancienne] : noyau, dépendance) compte dans nouveaux, comme
// « apt list --upgradable » qui ne le montre pas (retour du 25/11 : 76 au
// lieu de 68 sur pbs1). Une mise à jour est « de sécurité » si son
// origine contient « -security » (Debian : bookworm-security, Ubuntu :
// noble-security). Les deux sortes vont dans la liste (version installée
// vide pour un nouveau paquet). Les champs sont bornés (nom 128, version 64
// caractères) : ce sont des étiquettes de séries.
func lireMisesAJour(sortie []byte) (paquets []paquetAJour, total, securite, nouveaux int) {
	sc := bufio.NewScanner(bytes.NewReader(sortie))
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for sc.Scan() {
		ligne := sc.Bytes()
		reste, ok := bytes.CutPrefix(ligne, []byte("Inst "))
		if !ok {
			continue
		}
		nom, apres, _ := bytes.Cut(reste, []byte(" "))
		p := paquetAJour{nom: borne(string(nom), 128)}
		v, mise := bytes.CutPrefix(apres, []byte("["))
		if mise {
			total++
			avant, suite, _ := bytes.Cut(v, []byte("] "))
			p.avant, apres = borne(string(avant), 64), suite
			if i := bytes.IndexByte(ligne, '('); i >= 0 && bytes.Contains(ligne[i:], []byte("-security")) {
				securite++
				p.securite = true
			}
		} else {
			nouveaux++
		}
		if len(paquets) >= maxPaquetsListes {
			continue
		}
		if v, ok := bytes.CutPrefix(apres, []byte("(")); ok {
			version, _, _ := bytes.Cut(v, []byte(" "))
			p.apres = borne(strings.TrimSuffix(string(version), ")"), 64)
		}
		if p.nom != "" {
			paquets = append(paquets, p)
		}
	}
	return paquets, total, securite, nouveaux
}

// ajouterSources : paquet source des paquets de sécurité, lu dans la base
// de dpkg (champs « Package: » et « Source: », SPEC § 248.7). Lecture en
// flux d'un fichier de quelques Mo, seulement après un calcul qui trouve
// des mises à jour de sécurité (toutes les 6 h au plus souvent, en
// général) ; rien n'est gardé en mémoire hors des paquets cherchés.
// Fichier absent ou illisible : pas de source (le serveur prend le nom).
func ajouterSources(chemin string, paquets []paquetAJour) {
	cherches := map[string]bool{}
	for _, p := range paquets {
		if p.securite && p.avant != "" {
			nom, _, _ := strings.Cut(p.nom, ":") // « libc6:i386 » → « libc6 »
			cherches[nom] = true
		}
	}
	if len(cherches) == 0 {
		return
	}
	f, err := os.Open(chemin) // #nosec G304 -- chemin figé dans le code (/var/lib/dpkg/status)
	if err != nil {
		return
	}
	defer f.Close()
	sources := lireSourcesDpkg(f, cherches)
	for nom, src := range sources {
		for i := range paquets {
			if n, _, _ := strings.Cut(paquets[i].nom, ":"); n == nom && paquets[i].securite && src != nom {
				paquets[i].source = borne(src, 128)
			}
		}
	}
}

// lireSourcesDpkg : « Source: » de chaque paquet cherché (le nom seul,
// sans la version entre parenthèses) ; un paquet sans ce champ a pour
// source son propre nom.
func lireSourcesDpkg(r io.Reader, cherches map[string]bool) map[string]string {
	out := map[string]string{}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	courant := ""
	for sc.Scan() {
		ligne := sc.Bytes()
		if v, ok := bytes.CutPrefix(ligne, []byte("Package: ")); ok {
			courant = ""
			if cherches[string(v)] {
				courant = string(v)
			}
			continue
		}
		if courant == "" {
			continue
		}
		if v, ok := bytes.CutPrefix(ligne, []byte("Source: ")); ok {
			src, _, _ := bytes.Cut(bytes.TrimSpace(v), []byte(" "))
			if len(src) > 0 {
				out[courant] = string(src)
			}
			courant = ""
		}
	}
	return out
}

// borne : au plus n octets, sans couper un caractère.
func borne(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "")
}

func bool01s(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

// limiteur garde au plus max octets.
type limiteur struct {
	buf     bytes.Buffer
	max     int
	tronque bool
}

func (l *limiteur) Write(p []byte) (int, error) {
	if l.buf.Len()+len(p) > l.max {
		l.tronque = true
		return len(p), nil
	}
	return l.buf.Write(p)
}
