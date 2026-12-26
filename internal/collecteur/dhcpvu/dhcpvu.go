// SPDX-License-Identifier: GPL-3.0-or-later

// Package dhcpvu : qui distribue des adresses sur le réseau ? (SPEC § 409)
//
// Une box, un routeur Wi-Fi ou une VM mal réglée qui répond aux demandes
// DHCP donne de mauvaises adresses à tout le réseau. Pour la voir, il faut
// demander : une demande DHCP (DISCOVER) en diffusion, comme tout appareil
// qui se branche, puis la liste de ceux qui proposent une adresse (OFFER).
// L'adresse proposée n'est JAMAIS acceptée (aucun REQUEST) : le serveur la
// reprend seul au bout de quelques secondes.
//
// Répondre à un client DHCP se fait sur le port UDP 68, réservé : ce travail
// est fait par un petit service à part (« mirador-collector-processus
// -dhcp », lancé toutes les 15 min par un timer, arrêté entre deux), avec ce
// seul droit, sous son compte (mirador-dhcp), sans token ni configuration.
// Le collecteur, lui, n'a toujours aucun droit : il lit le petit fichier que
// ce service écrit dans /run/mirador-dhcp.
package dhcpvu

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"mirador-stack/internal/agent/metrics"
)

// DossierSortie : dossier du service (RuntimeDirectory de son unité).
const DossierSortie = "/run/mirador-dhcp"

const (
	fichier       = "serveurs.json"
	version       = 1
	tailleMax     = 32 << 10
	maxServeurs   = 32 // réponses gardées, toutes interfaces
	maxInterfaces = 16
	// memoire : un serveur reste « vu » après sa dernière réponse (une
	// recherche ratée ne ferme pas l'alerte) ; le timer passe toutes les 15 min.
	memoire = 40 * time.Minute
	// ageMax : au-delà, la recherche est arrêtée : plus rien n'est envoyé.
	ageMax = time.Hour
)

// Serveur : un serveur DHCP qui a proposé une adresse.
type Serveur struct {
	Serveur    string `json:"serveur"` // son adresse (option 54)
	Interface  string `json:"interface"`
	Passerelle string `json:"passerelle,omitempty"`
	DNS        string `json:"dns,omitempty"` // le premier
}

// Echec : interface où la demande n'a pas pu partir.
type Echec struct {
	Interface string `json:"interface"`
	Motif     string `json:"motif"` // un des motifs ci-dessous
}

// Motifs d'échec (traduits par l'interface de mirador).
const (
	MotifPort  = "port"  // port 68 tenu par un autre programme
	MotifDroit = "droit" // refusé par le système
	MotifAutre = "autre"
)

// Fichier : résultat d'une recherche.
type Fichier struct {
	V          int       `json:"v"`
	T          int64     `json:"t"` // secondes Unix
	Interfaces []string  `json:"interfaces"`
	Serveurs   []Serveur `json:"serveurs"`
	Echecs     []Echec   `json:"echecs,omitempty"`
}

// --- Paquets DHCP (RFC 2131) -------------------------------------------------

const (
	enTete        = 240 // en-tête BOOTP (236) et marque DHCP (4)
	drapeauDiffus = 0x8000
	optType       = 53
	optServeur    = 54
	optPasserelle = 3
	optDNS        = 6
	typeOffre     = 2
)

var marque = [4]byte{99, 130, 83, 99}

// demande : DISCOVER avec la MAC de l'interface (le serveur propose alors
// l'adresse qu'il lui donnerait déjà : aucune adresse de plus n'est prise).
func demande(xid uint32, mac net.HardwareAddr) []byte {
	b := make([]byte, 300) // taille minimale attendue par de vieux serveurs
	b[0], b[1], b[2] = 1, 1, 6
	binary.BigEndian.PutUint32(b[4:], xid)
	binary.BigEndian.PutUint16(b[10:], drapeauDiffus) // réponse en diffusion
	copy(b[28:34], mac)
	copy(b[236:], marque[:])
	copy(b[enTete:], []byte{optType, 1, 1, 55, 3, 1, optPasserelle, optDNS, 255})
	return b
}

// offre lit une réponse à NOTRE demande ; faux pour tout le reste.
func offre(b []byte, xid uint32, mac net.HardwareAddr, source netip.Addr) (Serveur, bool) {
	var s Serveur
	if len(b) < enTete || b[0] != 2 || binary.BigEndian.Uint32(b[4:]) != xid || [4]byte(b[236:enTete]) != marque ||
		!slices.Equal(b[28:34], mac) {
		return s, false
	}
	genre := byte(0)
	for o := b[enTete:]; len(o) > 0 && o[0] != 255; {
		if o[0] == 0 { // remplissage
			o = o[1:]
			continue
		}
		if len(o) < 2 || len(o) < 2+int(o[1]) {
			break // coupé
		}
		v := o[2 : 2+int(o[1])]
		switch {
		case o[0] == optType && len(v) == 1:
			genre = v[0]
		case o[0] == optServeur:
			s.Serveur = adresse(v)
		case o[0] == optPasserelle:
			s.Passerelle = adresse(v)
		case o[0] == optDNS:
			s.DNS = adresse(v)
		}
		o = o[2+int(o[1]):]
	}
	if s.Serveur == "" && source.Is4() {
		a := source.As4()
		s.Serveur = adresse(a[:])
	}
	return s, genre == typeOffre && s.Serveur != ""
}

// adresse : la première adresse IPv4 d'une option, vide si elle ne dit rien.
func adresse(v []byte) string {
	if len(v) < 4 {
		return ""
	}
	a := netip.AddrFrom4([4]byte(v[:4]))
	if a.IsUnspecified() || a.IsMulticast() || a == netip.AddrFrom4([4]byte{255, 255, 255, 255}) {
		return ""
	}
	return a.String()
}

// --- Interfaces ----------------------------------------------------------------

// Interfaces virtuelles (conteneurs, tunnels) : personne à y chercher.
var virtuelles = []string{"docker", "br-", "veth", "virbr", "lxc", "lxd", "incus", "cni", "flannel", "cali", "podman",
	"tun", "tap", "wg", "tailscale", "zt", "fwbr", "fwln", "fwpr", "dummy", "ifb"}

// utilisable : interface branchée à un vrai réseau, avec une adresse IPv4.
func utilisable(i net.Interface, adresses []net.Addr) bool {
	const voulus = net.FlagUp | net.FlagBroadcast
	if i.Flags&voulus != voulus || i.Flags&(net.FlagLoopback|net.FlagPointToPoint) != 0 || len(i.HardwareAddr) != 6 || !nomSur(i.Name) {
		return false
	}
	for _, p := range virtuelles {
		if strings.HasPrefix(i.Name, p) {
			return false
		}
	}
	return slices.ContainsFunc(adresses, func(a net.Addr) bool {
		n, ok := a.(*net.IPNet)
		return ok && n.IP.To4() != nil && !n.IP.IsLinkLocalUnicast()
	})
}

var reNom = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:@-]{0,31}$`)

func nomSur(s string) bool { return reNom.MatchString(s) }

func interfaces() ([]net.Interface, error) {
	toutes, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	var out []net.Interface
	for _, i := range toutes {
		if a, err := i.Addrs(); err == nil && utilisable(i, a) && len(out) < maxInterfaces {
			out = append(out, i)
		}
	}
	return out, nil
}

// Ecrire : fichier remplacé d'un coup, lisible par le collecteur.
func (f *Fichier) Ecrire(dossier string) error {
	b, err := json.Marshal(f)
	if err != nil {
		return err
	}
	tmp := filepath.Join(dossier, "."+fichier+".tmp")
	if err := os.WriteFile(tmp, b, 0o644); err != nil { // #nosec G306 -- lu par le collecteur ; rien de secret
		return err
	}
	return os.Rename(tmp, filepath.Join(dossier, fichier))
}

// --- Côté collecteur -----------------------------------------------------------

// Lecteur envoie ce que le service a trouvé (collect.Collecteur) :
//
//	mirador_dhcp_serveur_vu{serveur, interface, passerelle, dns} = 1
//	mirador_dhcp_recherche_timestamp_seconds
//	mirador_dhcp_recherche_echec{interface, motif} = 1
type Lecteur struct {
	Dossier    string
	Maintenant func() time.Time
	vus        map[Serveur]time.Time
}

// NouveauLecteur : dossier en service.
func NouveauLecteur() *Lecteur { return &Lecteur{Dossier: DossierSortie, Maintenant: time.Now} }

// Nom identifie le collecteur dans les journaux.
func (l *Lecteur) Nom() string { return "serveurs-dhcp" }

// Lent : au rythme lent (le fichier change toutes les 15 min).
func (l *Lecteur) Lent() bool { return true }

// Collecter : rien sans fichier (option pas installée).
func (l *Lecteur) Collecter(b *metrics.Batch) error {
	m := l.Maintenant()
	f, err := l.lire(m)
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, errVieux) {
		return nil
	}
	if err != nil {
		return err
	}
	if l.vus == nil {
		l.vus = map[Serveur]time.Time{}
	}
	for _, s := range f.Serveurs {
		l.vus[s] = time.Unix(f.T, 0)
	}
	n := 0
	for s, t := range l.vus {
		if age := m.Sub(t); age > memoire || age < -memoire || n >= maxServeurs {
			delete(l.vus, s)
			continue
		}
		n++
		b.Add("mirador_dhcp_serveur_vu", 1, metrics.L("serveur", s.Serveur), metrics.L("interface", s.Interface),
			metrics.L("passerelle", s.Passerelle), metrics.L("dns", s.DNS))
	}
	b.Add("mirador_dhcp_recherche_timestamp_seconds", float64(f.T))
	for _, e := range f.Echecs {
		b.Add("mirador_dhcp_recherche_echec", 1, metrics.L("interface", e.Interface), metrics.L("motif", e.Motif))
	}
	return nil
}

var (
	errVieux = errors.New("recherche trop ancienne")
	errAbime = errors.New("fichier des serveurs DHCP illisible")
	motifsOK = []string{MotifPort, MotifDroit, MotifAutre}
)

// avanceMax : date du fichier dans le futur (horloge corrigée entre-temps).
const avanceMax = 5 * time.Minute

func ipOuVide(s string) bool { return s == "" || ipv4(s) }

func ipv4(s string) bool {
	a, err := netip.ParseAddr(s)
	return err == nil && a.Is4() && a.String() == s
}

// lire : fichier d'un autre service, borné et vérifié, jamais pris tel quel.
func (l *Lecteur) lire(m time.Time) (*Fichier, error) {
	fh, err := os.Open(filepath.Join(l.Dossier, fichier)) // #nosec G304 -- dossier figé, nom constant
	if err != nil {
		return nil, err
	}
	defer func() { _ = fh.Close() }()
	brut, err := io.ReadAll(io.LimitReader(fh, tailleMax+1))
	var f Fichier
	if err != nil || len(brut) > tailleMax || json.Unmarshal(brut, &f) != nil || f.V != version ||
		len(f.Serveurs) > maxServeurs || len(f.Echecs) > maxInterfaces {
		return nil, errAbime
	}
	if age := m.Sub(time.Unix(f.T, 0)); age > ageMax || age < -avanceMax {
		return nil, errVieux
	}
	vus := map[Echec]bool{}
	for _, s := range f.Serveurs {
		if !ipv4(s.Serveur) || !nomSur(s.Interface) || !ipOuVide(s.Passerelle) || !ipOuVide(s.DNS) {
			return nil, errAbime
		}
	}
	for _, e := range f.Echecs {
		if !nomSur(e.Interface) || !slices.Contains(motifsOK, e.Motif) || vus[e] {
			return nil, errAbime
		}
		vus[e] = true
	}
	return &f, nil
}
