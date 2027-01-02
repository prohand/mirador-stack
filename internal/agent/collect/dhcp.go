// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package collect

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/agent/metrics"
)

// BauxDHCP : baux d'un serveur DHCP installé sur la machine, pour l'IPAM
// (SPEC § 167 : IPAM sans Leazone). Lecture de fichiers seulement, rien
// n'est lancé ni envoyé sur le réseau :
//
//	mirador_dhcp_bail_info{adresse, mac, nom} = 1
//
// (mêmes séries que les baux Leazone : le serveur les lit de la même façon).
//
// Fichiers lus, chemins FIGÉS dans le code (la configuration ne donne
// jamais de chemin, brief : « configuration sans commande ni chemin ») :
//   - dnsmasq (et Pi-hole, OpenWrt) : une ligne par bail
//     « expiration mac adresse nom id-client » ;
//   - ISC dhcpd : blocs « lease ADRESSE { … } », état « active » seulement,
//     le dernier bloc d'une adresse gagne (le fichier ne fait que grandir) ;
//   - Kea (stockage « memfile ») : CSV, état 0 et expiration à venir, la
//     dernière ligne d'une adresse gagne. Son nettoyage (une fois par heure
//     par défaut) repart d'un fichier presque vide et range les baux à côté :
//     ces fichiers sont lus avant, dans l'ordre où Kea les relit lui-même
//     (SPEC § 625).
//
// Bornes : 8 Mio lus par fichier au plus (la fin, la plus récente, pour
// ISC et Kea), 4 096 baux par machine. Relu toutes les 5 min (comme les
// voisins). Créé seulement si le serveur pose « ipam_dhcp » (IPAM actif et
// source DHCP cochée) ; aucun fichier trouvé : rien n'est envoyé, sans erreur.
type BauxDHCP struct {
	racine     string // « / » (autre chose en test)
	maintenant func() time.Time

	lu    time.Time
	liste []bail
}

// bail : un bail en cours.
type bail struct {
	adresse, mac, nom string
}

const (
	maxBaux         = 4096
	maxFichierBaux  = 8 << 20
	formatDnsmasq   = "dnsmasq"
	formatISC       = "isc"
	formatKea       = "kea"
	relectureBauxDH = 5 * time.Minute
)

// fichiersBaux : emplacements connus (Debian, Ubuntu, RHEL, Pi-hole,
// OpenWrt). Liste fermée.
var fichiersBaux = []struct{ chemin, format string }{
	{"var/lib/misc/dnsmasq.leases", formatDnsmasq},
	{"var/lib/dnsmasq/dnsmasq.leases", formatDnsmasq},
	{"etc/pihole/dhcp.leases", formatDnsmasq},
	{"tmp/dhcp.leases", formatDnsmasq},
	{"var/lib/dhcp/dhcpd.leases", formatISC},
	{"var/lib/dhcpd/dhcpd.leases", formatISC},
	{"var/lib/kea/kea-leases4.csv", formatKea},
	{"var/lib/kea/dhcp4.leases", formatKea},
}

// NewBauxDHCP crée le collecteur (racine : « / » en service).
func NewBauxDHCP(racine string) *BauxDHCP {
	return &BauxDHCP{racine: racine, maintenant: time.Now}
}

func (d *BauxDHCP) Nom() string { return "baux_dhcp" }
func (d *BauxDHCP) Lent() bool  { return true }

func (d *BauxDHCP) Collecter(b *metrics.Batch) error {
	t := d.maintenant()
	var err error
	if d.lu.IsZero() || t.Sub(d.lu) >= relectureBauxDH {
		d.lu = t
		d.liste, err = d.lire(t)
	}
	for _, x := range d.liste {
		b.Add("mirador_dhcp_bail_info", 1, metrics.L("adresse", x.adresse), metrics.L("mac", x.mac), metrics.L("nom", x.nom))
	}
	return err
}

// lire : tous les fichiers présents, sans doublon (adresse, MAC). Erreur
// seulement pour un fichier présent mais illisible (droits).
func (d *BauxDHCP) lire(t time.Time) ([]bail, error) {
	vus := map[[2]string]bool{}
	var out []bail
	var errs []error
	for _, f := range fichiersBaux {
		chemin := filepath.Join(d.racine, f.chemin)
		baux, err := lireFichierBaux(chemin, f.format, t)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			errs = append(errs, err)
			continue
		}
		for _, x := range baux {
			cle := [2]string{x.adresse, x.mac}
			if vus[cle] || len(out) >= maxBaux {
				continue
			}
			vus[cle] = true
			out = append(out, x)
		}
	}
	return out, errors.Join(errs...)
}

// lireFichierBaux : la fin du fichier (8 Mio au plus), analysée selon son format.
func lireFichierBaux(chemin, format string, t time.Time) ([]bail, error) {
	brut, err := finFichierBaux(chemin)
	if err != nil {
		return nil, err
	}
	switch format {
	case formatDnsmasq:
		return bauxDnsmasq(brut, t), nil
	case formatISC:
		return bauxISC(brut, t), nil
	}
	var anciens []byte
	for _, suite := range [][]string{{".completed"}, {".2", ".1"}} {
		for _, s := range suite {
			if b, err := finFichierBaux(chemin + s); err == nil {
				anciens = append(append(anciens, b...), '\n')
			}
		}
		if len(anciens) > 0 {
			break
		}
	}
	return bauxKea(append(anciens, brut...), t), nil
}

// finFichierBaux : la fin du fichier (8 Mio au plus).
func finFichierBaux(chemin string) ([]byte, error) {
	f, err := os.Open(chemin) // #nosec G304 -- chemin pris dans la liste figée fichiersBaux
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if st, err := f.Stat(); err == nil && st.Size() > maxFichierBaux {
		if _, err := f.Seek(st.Size()-maxFichierBaux, io.SeekStart); err != nil {
			return nil, err
		}
	}
	return io.ReadAll(io.LimitReader(f, maxFichierBaux))
}

// nouveauBail : adresse IPv4 ou IPv6 utile, MAC valide (6 octets), nom
// d'hôte nettoyé (« * » ou vide : sans nom).
func nouveauBail(adresse, mac, nom string) (bail, bool) {
	ip, err := netip.ParseAddr(strings.TrimSpace(adresse))
	if err != nil || !adresseVoisinGardee(ip) {
		return bail{}, false
	}
	hw, err := net.ParseMAC(strings.TrimSpace(mac))
	if err != nil || !macVoisinValide(hw) {
		return bail{}, false
	}
	return bail{adresse: ip.Unmap().String(), mac: hw.String(), nom: nomBail(nom)}, true
}

// nomBail : nom d'hôte lisible et borné (64 caractères ; lettres, chiffres,
// « . », « - », « _ ») ; le reste est retiré.
func nomBail(s string) string {
	s = strings.Trim(strings.TrimSpace(s), `"`)
	if s == "*" {
		return ""
	}
	var b strings.Builder
	for _, r := range s {
		if b.Len() >= 64 {
			break
		}
		if r == '.' || r == '-' || r == '_' || (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// bauxDnsmasq : « 1765400000 aa:bb:cc:dd:ee:ff 192.168.1.20 portable 01:aa:… ».
// Expiration 0 = bail sans fin. Lignes IPv6 (« duid », IAID au lieu d'une
// MAC) ignorées : pas de MAC.
func bauxDnsmasq(brut []byte, t time.Time) []bail {
	var out []bail
	sc := bufio.NewScanner(bytes.NewReader(brut))
	sc.Buffer(make([]byte, 0, 4096), 64<<10)
	for sc.Scan() && len(out) < maxBaux {
		ch := strings.Fields(sc.Text())
		if len(ch) < 4 {
			continue
		}
		if exp, err := strconv.ParseInt(ch[0], 10, 64); err != nil || (exp != 0 && exp < t.Unix()) {
			continue
		}
		if x, ok := nouveauBail(ch[2], ch[1], ch[3]); ok {
			out = append(out, x)
		}
	}
	return out
}

// bauxISC : blocs « lease 192.168.1.20 { … } » de dhcpd.leases.
func bauxISC(brut []byte, t time.Time) []bail {
	type etat struct {
		mac, nom string
		actif    bool
		fin      time.Time
	}
	derniers := map[string]etat{}
	var ordre []string
	var cur string
	var e etat
	sc := bufio.NewScanner(bytes.NewReader(brut))
	sc.Buffer(make([]byte, 0, 4096), 64<<10)
	for sc.Scan() {
		l := strings.TrimSpace(sc.Text())
		switch {
		case strings.HasPrefix(l, "lease ") && strings.HasSuffix(l, "{"):
			cur, e = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(l, "lease "), "{")), etat{}
		case cur == "":
		case l == "}":
			if _, ok := derniers[cur]; !ok {
				ordre = append(ordre, cur)
			}
			derniers[cur], cur = e, ""
		case strings.HasPrefix(l, "binding state "):
			e.actif = strings.TrimSuffix(strings.TrimPrefix(l, "binding state "), ";") == "active"
		case strings.HasPrefix(l, "hardware ethernet "):
			e.mac = strings.TrimSuffix(strings.TrimPrefix(l, "hardware ethernet "), ";")
		case strings.HasPrefix(l, "client-hostname "):
			e.nom = strings.TrimSuffix(strings.TrimPrefix(l, "client-hostname "), ";")
		case strings.HasPrefix(l, "ends "):
			// « ends 4 2026/12/10 10:00:00; » (UTC) ou « ends never; ».
			v := strings.TrimSuffix(strings.TrimPrefix(l, "ends "), ";")
			if ch := strings.Fields(v); len(ch) == 3 {
				e.fin, _ = time.Parse("2006/01/02 15:04:05", ch[1]+" "+ch[2])
			}
		}
	}
	var out []bail
	for _, a := range ordre {
		e := derniers[a]
		if !e.actif || (!e.fin.IsZero() && e.fin.Before(t)) || len(out) >= maxBaux {
			continue
		}
		if x, ok := nouveauBail(a, e.mac, e.nom); ok {
			out = append(out, x)
		}
	}
	return out
}

// bauxKea : CSV « address,hwaddr,client_id,valid_lifetime,expire,subnet_id,
// fqdn_fwd,fqdn_rev,hostname,state,… » ; colonnes trouvées par l'en-tête.
// Fichier coupé (8 Mio de fin) : l'en-tête manque, l'ordre connu est pris.
func bauxKea(brut []byte, t time.Time) []bail {
	col := map[string]int{"address": 0, "hwaddr": 1, "expire": 4, "hostname": 8, "state": 9}
	type ligne struct{ mac, nom string }
	derniers := map[string]*ligne{}
	var ordre []string
	// Coupé à la main : Kea n'écrit jamais de guillemets CSV (les virgules
	// d'un champ sont écrites « &#x2c »), mais il met du JSON dans la colonne
	// user_context ; encoding/csv refusait ces lignes, et tous les baux
	// derrière un relais DHCP manquaient (revue du 22/12, SPEC § 285).
	for l := range bytes.Lines(brut) {
		rec := strings.Split(strings.TrimRight(string(l), "\r\n"), ",")
		if len(rec) > 0 && rec[0] == "address" {
			for i, nom := range rec {
				col[nom] = i
			}
			continue
		}
		champ := func(nom string) string {
			if i := col[nom]; i < len(rec) {
				return rec[i]
			}
			return ""
		}
		a := champ("address")
		exp, _ := strconv.ParseInt(champ("expire"), 10, 64)
		if champ("state") != "0" || exp < t.Unix() {
			if derniers[a] != nil {
				derniers[a] = nil // bail rendu ou expiré : la ligne la plus récente gagne
			}
			continue
		}
		if _, ok := derniers[a]; !ok {
			ordre = append(ordre, a)
		}
		derniers[a] = &ligne{mac: champ("hwaddr"), nom: strings.TrimSuffix(champ("hostname"), ".")}
	}
	var out []bail
	for _, a := range ordre {
		if l := derniers[a]; l != nil && len(out) < maxBaux {
			if x, ok := nouveauBail(a, l.mac, l.nom); ok {
				out = append(out, x)
			}
		}
	}
	return out
}
