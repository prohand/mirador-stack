// SPDX-License-Identifier: GPL-3.0-or-later

package racine

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Hyperviseurs Linux autres que Proxmox (SPEC § 214.10) : libvirt/KVM,
// Incus/LXD et systemd-nspawn.
//
// L'agent voit seul les invités EN MARCHE (cgroups, sans droits). Ce qui
// est réservé à root est lu ici, toutes les 15 min, en lecture seule :
//   - libvirt : fichiers XML des VM (/etc/libvirt/qemu, réservé à root) et
//     de leurs instantanés (/var/lib/libvirt/qemu/snapshot) : VM arrêtées,
//     vCPU, mémoire, système, instantanés. Aucune connexion à libvirtd ;
//   - Incus / LXD : API locale par son socket Unix (réservé à root ou au
//     groupe incus-admin, qui vaut root), requête GET seulement, adresse
//     figée ; réponse bornée ;
//   - nspawn : noms des machines rangées dans /var/lib/machines (0700).
//
// Rien d'autre n'est gardé (pas de ligne de commande, pas de variable
// d'environnement, pas de configuration réseau).

// InviteHV : un invité d'un hyperviseur Linux (en marche ou arrêté).
type InviteHV struct {
	Plateforme  string    `json:"plateforme"`            // libvirt, incus, lxd, nspawn
	Nom         string    `json:"nom"`                   // nom de la VM ou du conteneur
	Projet      string    `json:"projet,omitempty"`      // Incus / LXD : projet (« default » omis)
	Type        string    `json:"type"`                  // vm ou ct
	EnMarche    bool      `json:"en_marche,omitempty"`   // vu en marche par l'hyperviseur
	Coeurs      float64   `json:"coeurs,omitempty"`      // processeurs virtuels ou limite
	MemoireMax  int64     `json:"memoire_max,omitempty"` // octets configurés
	Memoire     int64     `json:"memoire,omitempty"`     // octets utilisés (Incus, VM)
	Systeme     string    `json:"systeme,omitempty"`
	Instantanes int       `json:"instantanes,omitempty"`
	PlusAncien  time.Time `json:"plus_ancien,omitempty"` // instantané le plus ancien
}

// Chemins (remplacés dans les tests).
var (
	dossierLibvirt       = "/etc/libvirt/qemu"
	dossierLibvirtRun    = "/run/libvirt/qemu"
	dossierLibvirtInstan = "/var/lib/libvirt/qemu/snapshot"
	dossierMachines      = "/var/lib/machines"
	// Sockets de l'API Incus puis LXD (paquet, snap, ancien paquet).
	socketsIncus = []struct{ Plateforme, Chemin string }{
		{"incus", "/var/lib/incus/unix.socket"},
		{"lxd", "/var/snap/lxd/common/lxd/unix.socket"},
		{"lxd", "/var/lib/lxd/unix.socket"},
	}
)

// Bornes : un hôte normal en est très loin.
const (
	maxInvitesHV       = 2000
	maxInstantanesHV   = 1000 // fichiers d'instantanés lus par VM
	tailleMaxXMLVM     = 1 << 20
	tailleDebutInstant = 64 << 10 // la date est au début du fichier
	tailleMaxAPIIncus  = 16 << 20
	delaiAPIIncus      = 20 * time.Second
	longueurMaxTexteHV = 64
)

// lireHyperviseurs : invités de tous les hyperviseurs trouvés (nil, nil
// sur une machine sans aucun d'eux).
func lireHyperviseurs(ctx context.Context) ([]InviteHV, []error) {
	var out []InviteHV
	var erreurs []error
	l, err := lireLibvirt()
	if err != nil {
		erreurs = append(erreurs, fmt.Errorf("libvirt : %w", err))
	}
	out = append(out, l...)
	for _, s := range socketsIncus {
		if _, err := os.Stat(s.Chemin); err != nil {
			continue
		}
		l, err := lireIncus(ctx, s.Chemin, s.Plateforme)
		if err != nil {
			erreurs = append(erreurs, fmt.Errorf("%s : %w", s.Plateforme, err))
		}
		out = append(out, l...)
		break // un seul démon (Incus, ou LXD)
	}
	out = append(out, lireNspawn()...)
	if len(out) > maxInvitesHV {
		out = out[:maxInvitesHV]
		erreurs = append(erreurs, errors.New("trop d'invités : liste tronquée"))
	}
	return out, erreurs
}

// texteHV : texte affichable, sans caractère de contrôle, borné.
func texteHV(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == utf8.RuneError {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
	if r := []rune(s); len(r) > longueurMaxTexteHV {
		s = string(r[:longueurMaxTexteHV])
	}
	return s
}

// reNomHV : nom de VM, de conteneur ou de projet acceptable (libvirt
// refuse « / » ; Incus : lettres, chiffres, tirets).
var reNomHV = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._+-]{0,127}$`)

// --- libvirt -----------------------------------------------------------------

// domaineXML : seuls les champs utiles du XML d'une VM libvirt.
type domaineXML struct {
	Nom     string `xml:"name"`
	Memoire struct {
		Valeur string `xml:",chardata"`
		Unite  string `xml:"unit,attr"`
	} `xml:"memory"`
	VCPU     string `xml:"vcpu"`
	Metadata struct {
		// <libosinfo:libosinfo><libosinfo:os id="http://debian.org/debian/12"/>
		OS struct {
			OS struct {
				ID string `xml:"id,attr"`
			} `xml:"os"`
		} `xml:"libosinfo"`
	} `xml:"metadata"`
	// VM en marche (/run) : libvirt range la VM dans <domstatus>.
	Dedans *domaineXML `xml:"domain"`
}

// lireLibvirt : VM définies (/etc/libvirt/qemu/*.xml) et VM en marche
// (/run/libvirt/qemu/*.xml, VM « transitoires » comprises).
func lireLibvirt() ([]InviteHV, error) {
	definies, err := os.ReadDir(dossierLibvirt)
	if errors.Is(err, os.ErrNotExist) {
		definies = nil
	} else if err != nil {
		return nil, err
	}
	enMarche := map[string]bool{}
	if entrees, err := os.ReadDir(dossierLibvirtRun); err == nil {
		for _, e := range entrees {
			if n, ok := strings.CutSuffix(e.Name(), ".xml"); ok && e.Type().IsRegular() {
				enMarche[n] = true
			}
		}
	}
	if definies == nil && len(enMarche) == 0 {
		return nil, nil
	}
	var out []InviteHV
	vus := map[string]bool{}
	tampon := make([]byte, tailleDebutInstant) // un seul pour toutes les VM
	ajouter := func(chemin string, marche bool) {
		if len(out) >= maxInvitesHV {
			return
		}
		brut, err := lireBorne(chemin, tailleMaxXMLVM)
		if err != nil {
			return
		}
		var d domaineXML
		if xml.Unmarshal(brut, &d) != nil {
			return
		}
		if d.Dedans != nil {
			d = *d.Dedans
		}
		if !reNomHV.MatchString(d.Nom) || vus[d.Nom] {
			return
		}
		vus[d.Nom] = true
		inv := InviteHV{Plateforme: "libvirt", Nom: d.Nom, Type: "vm", EnMarche: marche,
			MemoireMax: octetsLibvirt(d.Memoire.Valeur, d.Memoire.Unite), Systeme: systemeLibosinfo(d.Metadata.OS.OS.ID)}
		if n, err := strconv.Atoi(strings.TrimSpace(d.VCPU)); err == nil && n > 0 && n <= 4096 {
			inv.Coeurs = float64(n)
		}
		inv.Instantanes, inv.PlusAncien = instantanesLibvirt(d.Nom, tampon)
		out = append(out, inv)
	}
	for _, e := range definies {
		if n, ok := strings.CutSuffix(e.Name(), ".xml"); ok && e.Type().IsRegular() {
			ajouter(filepath.Join(dossierLibvirt, e.Name()), enMarche[n])
		}
	}
	// VM en marche sans définition (transitoires) : le XML de /run.
	for n := range enMarche {
		if !vus[n] && reNomHV.MatchString(n) {
			ajouter(filepath.Join(dossierLibvirtRun, n+".xml"), true)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Nom < out[j].Nom })
	return out, nil
}

// unitesLibvirt : unités de taille de libvirt (KiB par défaut).
var unitesLibvirt = map[string]int64{"": 1 << 10, "b": 1, "bytes": 1, "k": 1 << 10, "kib": 1 << 10, "kb": 1000,
	"m": 1 << 20, "mib": 1 << 20, "mb": 1e6, "g": 1 << 30, "gib": 1 << 30, "gb": 1e9,
	"t": 1 << 40, "tib": 1 << 40, "tb": 1e12}

// octetsLibvirt : <memory unit='KiB'>2097152</memory> → octets (KiB par
// défaut, comme libvirt).
func octetsLibvirt(valeur, unite string) int64 {
	n, err := strconv.ParseInt(strings.TrimSpace(valeur), 10, 64)
	if err != nil || n <= 0 {
		return 0
	}
	mult := unitesLibvirt[strings.ToLower(unite)]
	if mult == 0 || n > (1<<62)/mult {
		return 0
	}
	return n * mult
}

// systemeLibosinfo : « http://debian.org/debian/12 » → « debian 12 » ;
// « http://microsoft.com/win/11 » → « win 11 ».
func systemeLibosinfo(id string) string {
	if !strings.HasPrefix(id, "http") {
		return ""
	}
	parts := strings.Split(strings.TrimSuffix(id, "/"), "/")
	if len(parts) < 5 {
		return ""
	}
	return texteHV(parts[len(parts)-2] + " " + parts[len(parts)-1])
}

// reCreationLibvirt : date de création d'un instantané (secondes Unix).
var reCreationLibvirt = regexp.MustCompile(`<creationTime>\s*([0-9]{1,12})\s*</creationTime>`)

// instantanesLibvirt : nombre d'instantanés d'une VM et le plus ancien.
// (tampon : réutilisé d'une VM à l'autre).
func instantanesLibvirt(nom string, tampon []byte) (int, time.Time) {
	entrees, err := os.ReadDir(filepath.Join(dossierLibvirtInstan, nom))
	if err != nil {
		return 0, time.Time{}
	}
	n := 0
	var plusAncien time.Time
	for _, e := range entrees {
		if !strings.HasSuffix(e.Name(), ".xml") || !e.Type().IsRegular() {
			continue
		}
		if n >= maxInstantanesHV {
			break
		}
		n++
		debut, err := lireDebutDans(filepath.Join(dossierLibvirtInstan, nom, e.Name()), tampon)
		if err != nil {
			continue
		}
		if m := reCreationLibvirt.FindSubmatch(debut); m != nil {
			if s, err := strconv.ParseInt(string(m[1]), 10, 64); err == nil && s > 0 {
				if h := time.Unix(s, 0).UTC(); plusAncien.IsZero() || h.Before(plusAncien) {
					plusAncien = h
				}
			}
		}
	}
	return n, plusAncien
}

// lireDebutDans : début d'un fichier ordinaire (sans suivre de lien) dans
// le tampon donné, par morceaux de 4 Kio : on s'arrête dès que la date de
// création est lue (elle est en tête ; un instantané contient ensuite tout
// le XML de la VM).
func lireDebutDans(chemin string, tampon []byte) ([]byte, error) {
	f, err := ouvrirSur(chemin, false, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	n := 0
	for n < len(tampon) {
		k, err := f.Read(tampon[n:min(n+4<<10, len(tampon))])
		n += k
		if bytes.Contains(tampon[:n], []byte("</creationTime>")) || err != nil {
			break
		}
	}
	return tampon[:n], nil
}

// --- Incus / LXD ---------------------------------------------------------------

// instanceIncus : seuls les champs utiles d'une instance (GET
// /1.0/instances?recursion=2). Pas de « config » brute : seulement les
// clés lues ci-dessous.
type instanceIncus struct {
	Nom    string            `json:"name"`
	Projet string            `json:"project"`
	Type   string            `json:"type"` // container ou virtual-machine
	Statut string            `json:"status"`
	Config map[string]string `json:"expanded_config"`
	Etat   *struct {
		Memoire struct {
			Usage int64 `json:"usage"`
		} `json:"memory"`
	} `json:"state"`
	Instantanes []struct {
		Cree time.Time `json:"created_at"`
	} `json:"snapshots"`
}

// clientIncus : HTTP par le socket Unix, rien d'autre (pas de proxy, pas
// de redirection).
func clientIncus(socket string) *http.Client {
	return &http.Client{
		Timeout: delaiAPIIncus,
		Transport: &http.Transport{
			Proxy: nil,
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "unix", socket)
			},
			MaxIdleConns: 1,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// lireIncus : toutes les instances de tous les projets (GET seulement).
func lireIncus(ctx context.Context, socket, plateforme string) ([]InviteHV, error) {
	ctx, annuler := context.WithTimeout(ctx, delaiAPIIncus)
	defer annuler()
	cl := clientIncus(socket)
	defer cl.CloseIdleConnections()
	liste, err := getIncus(ctx, cl, "/1.0/instances?recursion=2&all-projects=true")
	if err != nil {
		// Ancienne version sans « all-projects » : projet par défaut seul.
		var err2 error
		if liste, err2 = getIncus(ctx, cl, "/1.0/instances?recursion=2"); err2 != nil {
			return nil, err
		}
	}
	var out []InviteHV
	for _, x := range liste {
		if len(out) >= maxInvitesHV {
			break
		}
		if !reNomHV.MatchString(x.Nom) || (x.Projet != "" && !reNomHV.MatchString(x.Projet)) {
			continue
		}
		inv := InviteHV{Plateforme: plateforme, Nom: x.Nom, Type: "ct", EnMarche: strings.EqualFold(x.Statut, "Running")}
		if x.Type == "virtual-machine" {
			inv.Type = "vm"
		}
		if x.Projet != "default" {
			inv.Projet = x.Projet
		}
		inv.Coeurs = coeursIncus(x.Config["limits.cpu"])
		inv.MemoireMax = octetsIncus(x.Config["limits.memory"])
		inv.Systeme = texteHV(strings.TrimSpace(x.Config["image.os"] + " " + x.Config["image.release"]))
		if inv.EnMarche && inv.Type == "vm" && x.Etat != nil && x.Etat.Memoire.Usage > 0 {
			inv.Memoire = x.Etat.Memoire.Usage
		}
		for i, s := range x.Instantanes {
			if i >= maxInstantanesHV {
				break
			}
			inv.Instantanes++
			if !s.Cree.IsZero() && s.Cree.Year() > 2000 && (inv.PlusAncien.IsZero() || s.Cree.Before(inv.PlusAncien)) {
				inv.PlusAncien = s.Cree.UTC()
			}
		}
		out = append(out, inv)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Projet != out[j].Projet {
			return out[i].Projet < out[j].Projet
		}
		return out[i].Nom < out[j].Nom
	})
	return out, nil
}

// getIncus : une requête GET, réponse « sync » décodée et bornée.
func getIncus(ctx context.Context, cl *http.Client, chemin string) ([]instanceIncus, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://incus"+chemin, nil)
	if err != nil {
		return nil, err
	}
	rep, err := cl.Do(req)
	if err != nil {
		return nil, err
	}
	defer rep.Body.Close()
	if rep.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(rep.Body, 64<<10))
		return nil, fmt.Errorf("réponse %d", rep.StatusCode)
	}
	var env struct {
		Type     string          `json:"type"`
		Metadata []instanceIncus `json:"metadata"`
	}
	lim := &io.LimitedReader{R: rep.Body, N: tailleMaxAPIIncus + 1}
	if err := json.NewDecoder(lim).Decode(&env); err != nil {
		if lim.N <= 0 {
			return nil, errors.New("réponse trop grosse")
		}
		return nil, fmt.Errorf("réponse illisible : %w", err)
	}
	if env.Type != "sync" {
		return nil, fmt.Errorf("réponse inattendue %q", texteHV(env.Type))
	}
	return env.Metadata, nil
}

// coeursIncus : limits.cpu « 2 » (nombre) ou « 0-3,6 » (cœurs épinglés).
func coeursIncus(s string) float64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	if n, err := strconv.Atoi(s); err == nil {
		if n > 0 && n <= 4096 {
			return float64(n)
		}
		return 0
	}
	total := 0
	for _, p := range strings.Split(s, ",") {
		a, b, intervalle := strings.Cut(strings.TrimSpace(p), "-")
		x, err1 := strconv.Atoi(a)
		y := x
		var err2 error
		if intervalle {
			y, err2 = strconv.Atoi(b)
		}
		if err1 != nil || err2 != nil || x < 0 || y < x || y-x > 4096 {
			return 0
		}
		total += y - x + 1
	}
	if total > 4096 {
		return 0
	}
	return float64(total)
}

// reMemoireIncus : « 2GiB », « 512MB », « 1073741824 » (pas « 50% »).
var reMemoireIncus = regexp.MustCompile(`^([0-9]{1,15})\s*([KMGTP]i?B|B)?$`)

// octetsIncus : limits.memory en octets (0 si absent ou en pourcentage).
func octetsIncus(s string) int64 {
	m := reMemoireIncus.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return 0
	}
	n, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil {
		return 0
	}
	mult := map[string]int64{"": 1, "B": 1, "KB": 1e3, "MB": 1e6, "GB": 1e9, "TB": 1e12, "PB": 1e15,
		"KiB": 1 << 10, "MiB": 1 << 20, "GiB": 1 << 30, "TiB": 1 << 40, "PiB": 1 << 50}[m[2]]
	if mult == 0 || n > (1<<62)/mult {
		return 0
	}
	return n * mult
}

// --- systemd-nspawn ----------------------------------------------------------

// lireNspawn : machines rangées dans /var/lib/machines (dossier ou image
// .raw), en marche ou non ; l'agent voit celles en marche dans les cgroups.
func lireNspawn() []InviteHV {
	entrees, err := os.ReadDir(dossierMachines)
	if err != nil {
		return nil
	}
	var out []InviteHV
	for _, e := range entrees {
		nom := e.Name()
		if strings.HasPrefix(nom, ".") {
			continue // .#verrou, .tar téléchargés…
		}
		if n, ok := strings.CutSuffix(nom, ".raw"); ok && e.Type().IsRegular() {
			nom = n
		} else if !e.IsDir() {
			continue
		}
		if reNomHV.MatchString(nom) && len(out) < maxInvitesHV {
			out = append(out, InviteHV{Plateforme: "nspawn", Nom: nom, Type: "ct"})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Nom < out[j].Nom })
	return out
}
