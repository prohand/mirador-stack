// SPDX-License-Identifier: GPL-3.0-or-later

package geoip

import (
	"bufio"
	"compress/gzip"
	"errors"
	"io"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
)

// Nom du réseau d'une adresse (hébergeur, fournisseur d'accès) : base gratuite
// « DB-IP ASN lite », même éditeur et même licence que celle des pays (SPEC
// § 326). ~7 Mo sur disque. Jamais chargée en mémoire : le fichier est lu
// d'un bout à l'autre pour les adresses demandées, et les réponses gardées.

// AdresseReseaux : modèle de l'adresse de téléchargement (année-mois).
const AdresseReseaux = "https://download.db-ip.com/free/dbip-asn-lite-%s.csv.gz"

const (
	nomFichierReseaux = "dbip-asn-lite.csv.gz"
	maxNomsReseaux    = 2000 // réponses gardées en mémoire
)

// Reseau : numéro (AS) et nom ; vide si inconnu.
type Reseau struct {
	AS  uint32
	Nom string
}

// NomsReseaux : réseau de chaque adresse. Base absente : rien.
func (b *Base) NomsReseaux(ips []netip.Addr) map[netip.Addr]Reseau {
	out := map[netip.Addr]Reseau{}
	b.muCharge.Lock() // une seule lecture du fichier à la fois
	defer b.muCharge.Unlock()
	b.mu.Lock()
	gen := b.gen
	if b.noms == nil || b.nomsGen != gen || len(b.noms) > maxNomsReseaux {
		b.noms, b.nomsGen = map[netip.Addr]Reseau{}, gen
	}
	noms := b.noms
	b.mu.Unlock()
	var manquent []netip.Addr
	for _, a := range ips {
		if a = a.Unmap(); !a.IsValid() {
			continue
		}
		if r, ok := noms[a]; ok {
			out[a] = r
		} else {
			manquent = append(manquent, a)
		}
	}
	if len(manquent) == 0 {
		return out
	}
	trouves, err := chercherReseaux(b.chemin(), manquent)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			b.Journal.Warn("GéoIP : base des réseaux illisible", "erreur", err)
		}
		return out
	}
	for _, a := range manquent {
		noms[a] = trouves[a] // inconnue : gardée aussi, pour ne pas la rechercher
		out[a] = trouves[a]
	}
	return out
}

// chercherReseaux : une lecture du CSV « début,fin,AS,"nom" », trié (IPv4 puis
// IPv6), en suivant les adresses demandées, triées elles aussi. S'arrête dès
// que toutes sont trouvées.
func chercherReseaux(chemin string, ips []netip.Addr) (map[netip.Addr]Reseau, error) {
	ips = slices.Clone(ips)
	slices.SortFunc(ips, netip.Addr.Compare)
	out := map[netip.Addr]Reseau{}
	i := 0
	_, err := lireReseaux(chemin, func(debut, fin netip.Addr, reste string) bool {
		for i < len(ips) && ips[i].Compare(fin) <= 0 {
			if ips[i].Compare(debut) >= 0 {
				as, nom, _ := strings.Cut(reste, ",")
				n, _ := strconv.ParseUint(as, 10, 32)
				nom = strings.ToValidUTF8(strings.ReplaceAll(strings.Trim(nom, `"`), `""`, `"`), "")
				if r := []rune(nom); len(r) > 60 {
					nom = string(r[:59]) + "…"
				}
				out[ips[i]] = Reseau{AS: uint32(n), Nom: strings.Clone(nom)}
			}
			i++
		}
		return i < len(ips)
	})
	return out, err
}

// lireReseaux : appelle f pour chaque ligne lisible, jusqu'à ce qu'elle rende
// faux ; rend le nombre de lignes.
func lireReseaux(chemin string, f func(debut, fin netip.Addr, reste string) bool) (int, error) {
	fichier, err := os.Open(chemin) // #nosec G304 -- fichier du dossier des données
	if err != nil {
		return 0, err
	}
	defer fichier.Close()
	zr, err := gzip.NewReader(fichier)
	if err != nil {
		return 0, err
	}
	lu := &io.LimitedReader{R: zr, N: maxOctets}
	sc := bufio.NewScanner(lu)
	n := 0
	for sc.Scan() {
		d, suite, ok1 := strings.Cut(sc.Text(), ",")
		e, reste, ok2 := strings.Cut(suite, ",")
		if !ok1 || !ok2 {
			continue
		}
		debut, e1 := netip.ParseAddr(d)
		fin, e2 := netip.ParseAddr(e)
		if e1 != nil || e2 != nil || debut.Is4() != fin.Is4() {
			continue
		}
		n++
		if !f(debut, fin, reste) {
			return n, nil
		}
	}
	if err := sc.Err(); err != nil {
		return n, err
	}
	if lu.N <= 0 {
		return n, errTropGrosse
	}
	return n, nil
}

// verifierReseaux : fichier téléchargé lisible jusqu'au bout.
func verifierReseaux(chemin string) error {
	n, err := lireReseaux(chemin, func(netip.Addr, netip.Addr, string) bool { return true })
	if err == nil && n < 1000 {
		err = errors.New("base des réseaux trop petite ou illisible")
	}
	return err
}
