// SPDX-License-Identifier: GPL-3.0-or-later

package racine

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// Datastores Proxmox Backup Server (SPEC § 198) : sur le PBS lui-même,
// l'assistant root lit la liste des datastores
// (/etc/proxmox-backup/datastore.cfg), leur place (statfs) et, pour chaque
// groupe de sauvegarde (vm/100, ct/105, host/nom, espaces de noms compris),
// la date du dernier instantané complet et le nombre d'instantanés.
//
// Lecture seule, sans API ni programme lancé : des listes de dossiers. Les
// dossiers appartiennent au compte « backup » (exposé au web) : aucun lien
// n'est suivi hors du datastore (os.Root, SPEC § 274 ; seuls les vrais
// dossiers sont parcourus), fichiers lus sans lien et bornés.
//
// Arborescence (PBS 2 et 3) :
//
//	<chemin>/<type>/<id>/<AAAA-MM-JJTHH:MM:SSZ>/index.json.blob
//	<chemin>/ns/<nom>/<type>/<id>/…        (espaces de noms, imbriqués)
//	<chemin>/<type>/<id>/notes             (commentaire du groupe)

var configDatastoresPBS = "/etc/proxmox-backup/datastore.cfg"

// Limites.
const (
	MaxDatastoresPBS = 20
	MaxGroupesPBS    = 500 // en tout
	profondeurNSPBS  = 7   // PBS : 7 niveaux d'espaces de noms au plus
	tailleConfigPBS  = 256 << 10
	tailleNotesPBS   = 4 << 10
	longueurNotesPBS = 60
)

// DatastorePBS : un datastore et ses groupes.
type DatastorePBS struct {
	Nom     string      `json:"nom"`
	Total   uint64      `json:"total,omitempty"` // octets (0 : statfs impossible)
	Libre   uint64      `json:"libre,omitempty"` // disponibles
	Groupes []GroupePBS `json:"groupes,omitempty"`
	Tronque bool        `json:"tronque,omitempty"` // plus de MaxGroupesPBS groupes
	// S3 : datastore sur un stockage S3 (PBS 4, ligne « backend … type=s3 ») :
	// le chemin n'est qu'un cache local, que PBS vide lui-même (retour du
	// 17/12 : « plein dans 4 jours » trompeur).
	S3 bool `json:"s3,omitempty"`
}

// GroupePBS : un groupe de sauvegarde.
type GroupePBS struct {
	NS       string    `json:"ns,omitempty"` // « a/b » ; vide : racine
	Type     string    `json:"type"`         // vm, ct, host
	ID       string    `json:"id"`
	Derniere time.Time `json:"derniere,omitempty"` // dernier instantané complet
	Nombre   int       `json:"nombre"`
	Notes    string    `json:"notes,omitempty"` // 1re ligne du commentaire
}

// lireConfigDatastores : nom → chemin, dans l'ordre du fichier.
func lireConfigDatastores(b []byte) [][2]string {
	var out [][2]string
	sc := bufio.NewScanner(bytes.NewReader(b))
	nom := ""
	for sc.Scan() {
		l := sc.Text()
		if strings.HasPrefix(l, "datastore:") {
			nom = strings.TrimSpace(strings.TrimPrefix(l, "datastore:"))
			continue
		}
		champs := strings.Fields(l)
		if nom != "" && len(champs) >= 2 && champs[0] == "path" && (l[0] == ' ' || l[0] == '\t') {
			chemin := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(l), "path"))
			if filepath.IsAbs(chemin) && texteSur(nom, 64) {
				out = append(out, [2]string{nom, filepath.Clean(chemin)})
			}
			nom = ""
		}
	}
	return out
}

// datastoresS3 : datastores dont le stockage est un S3 (« backend
// type=s3,client=…,bucket=… » dans leur section, avant ou après « path »).
func datastoresS3(b []byte) map[string]bool {
	out := map[string]bool{}
	sc := bufio.NewScanner(bytes.NewReader(b))
	nom := ""
	for sc.Scan() {
		l := sc.Text()
		if l != "" && l[0] != ' ' && l[0] != '\t' {
			// Nouvelle section : « datastore: nom », ou une autre sorte.
			nom = ""
			if strings.HasPrefix(l, "datastore:") {
				nom = strings.TrimSpace(strings.TrimPrefix(l, "datastore:"))
			}
			continue
		}
		champs := strings.Fields(l)
		if nom == "" || len(champs) < 2 || champs[0] != "backend" {
			continue
		}
		for _, v := range strings.Split(champs[1], ",") {
			if strings.TrimSpace(v) == "type=s3" {
				out[nom] = true
			}
		}
	}
	return out
}

// texteSur : texte court, UTF-8, sans caractère de contrôle.
func texteSur(s string, max int) bool {
	if s == "" || len(s) > max || !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

// Un datastore sur un partage réseau mort ne répond jamais (SPEC § 625) : sa place
// est demandée d'abord, c'est elle qui le dit vite. Puis les groupes, longs à
// lire sur un gros disque lent.
var (
	delaiPlacePBS   = 10 * time.Second // par datastore
	delaiGroupesPBS = 2 * time.Minute  // en tout
)

// lireDatastoresPBS : rien hors d'un PBS (fichier absent). Un datastore muet est
// rendu sans sa place ni ses groupes, comme un datastore illisible.
func lireDatastoresPBS() ([]DatastorePBS, error) {
	b, err := lireBorne(configDatastoresPBS, tailleConfigPBS)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []DatastorePBS
	reste, fin := MaxGroupesPBS, time.Now().Add(delaiGroupesPBS)
	var muets []string
	s3 := datastoresS3(b)
	for _, d := range lireConfigDatastores(b) {
		if len(out) >= MaxDatastoresPBS {
			break
		}
		ds := DatastorePBS{Nom: d[0], S3: s3[d[0]]}
		p, err := auPlus(min(delaiPlacePBS, time.Until(fin)), func() ([2]uint64, error) {
			t, l := placePBS(d[1])
			return [2]uint64{t, l}, nil
		})
		if err != nil {
			muets, out = append(muets, d[0]), append(out, ds)
			continue
		}
		ds.Total, ds.Libre = p[0], p[1]
		// Racine fermée sur le datastore (SPEC § 274) : un dossier changé en
		// lien pendant la lecture ne fait plus lire ailleurs par root.
		// reste est une copie : une lecture abandonnée ne touche plus à rien.
		type lecture struct {
			groupes []GroupePBS
			tronque bool
			reste   int
		}
		g, err := auPlus(time.Until(fin), func() (x lecture, err error) {
			x.reste = reste
			if r, err := os.OpenRoot(d[1]); err == nil {
				x.groupes, x.tronque = groupesPBS(r, ".", "", 0, &x.reste)
				_ = r.Close()
			}
			return x, nil
		})
		if err != nil {
			muets = append(muets, d[0])
		} else {
			ds.Groupes, ds.Tronque, reste = g.groupes, g.tronque, g.reste
		}
		out = append(out, ds)
	}
	if len(muets) > 0 {
		return out, fmt.Errorf("%w : %s", errMuet, strings.Join(muets, ", "))
	}
	return out, nil
}

// placePBS : remplacée dans les tests.
var placePBS = placeDossier

// typesGroupePBS : types de groupes de PBS.
var typesGroupePBS = []string{"vm", "ct", "host"}

// groupesPBS : groupes sous base (espace de noms ns), puis ceux des espaces
// de noms imbriqués. reste : groupes encore permis (tous datastores).
func groupesPBS(r *os.Root, base, ns string, profondeur int, reste *int) ([]GroupePBS, bool) {
	var out []GroupePBS
	for _, typ := range typesGroupePBS {
		ids, err := dossiers(r, filepath.Join(base, typ))
		if err != nil {
			continue
		}
		for _, id := range ids {
			if *reste <= 0 {
				return out, true
			}
			if !texteSur(id, 128) {
				continue
			}
			g := GroupePBS{NS: ns, Type: typ, ID: id}
			dir := filepath.Join(base, typ, id)
			g.Derniere, g.Nombre = instantanesPBS(r, dir)
			if n, err := lireDansRacine(r, filepath.Join(dir, "notes"), tailleNotesPBS); err == nil {
				g.Notes = premiereLigne(n, longueurNotesPBS)
			}
			*reste--
			out = append(out, g)
		}
	}
	if profondeur >= profondeurNSPBS {
		return out, false
	}
	sous, err := dossiers(r, filepath.Join(base, "ns"))
	if err != nil {
		return out, false
	}
	for _, n := range sous {
		if !texteSur(n, 32) {
			continue
		}
		nom := n
		if ns != "" {
			nom = ns + "/" + n
		}
		gs, t := groupesPBS(r, filepath.Join(base, "ns", n), nom, profondeur+1, reste)
		out = append(out, gs...)
		if t {
			return out, true
		}
	}
	return out, false
}

// lireDansRacine : fichier ordinaire de max octets au plus, dans la racine r.
func lireDansRacine(r *os.Root, chemin string, max int64) ([]byte, error) {
	f, err := r.OpenFile(chemin, drapeauxSansLien, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() || info.Size() > max {
		return nil, errors.New("pas un fichier ordinaire de taille raisonnable")
	}
	return io.ReadAll(io.LimitReader(f, max))
}

// dossiers : noms des vrais dossiers (pas de lien), triés, sans « . ».
func dossiers(r *os.Root, chemin string) ([]string, error) {
	f, err := r.OpenFile(chemin, drapeauxSansLien, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	es, err := f.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range es {
		if e.Type().IsDir() && !strings.HasPrefix(e.Name(), ".") {
			out = append(out, e.Name())
		}
	}
	sort.Strings(out)
	return out, nil
}

// instantanesPBS : date du dernier instantané complet (manifeste
// « index.json.blob » présent : une sauvegarde en cours n'en a pas encore)
// et nombre d'instantanés.
func instantanesPBS(r *os.Root, dir string) (time.Time, int) {
	noms, err := dossiers(r, dir)
	if err != nil {
		return time.Time{}, 0
	}
	var dates []time.Time
	for _, n := range noms {
		if t, err := time.Parse("2006-01-02T15:04:05Z", n); err == nil {
			dates = append(dates, t)
		}
	}
	sort.Slice(dates, func(i, j int) bool { return dates[i].After(dates[j]) })
	for _, t := range dates {
		m, err := r.Lstat(filepath.Join(dir, t.Format("2006-01-02T15:04:05Z"), "index.json.blob"))
		if err == nil && m.Mode().IsRegular() {
			return t, len(dates)
		}
	}
	return time.Time{}, len(dates)
}

// premiereLigne : première ligne non vide, sans caractère de contrôle,
// coupée à max caractères.
func premiereLigne(b []byte, max int) string {
	for _, l := range strings.Split(string(b), "\n") {
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		l = strings.Map(func(r rune) rune {
			if r < 0x20 || r == 0x7f || r == utf8.RuneError {
				return -1
			}
			return r
		}, l)
		if r := []rune(l); len(r) > max {
			l = string(r[:max]) + "…"
		}
		return l
	}
	return ""
}
