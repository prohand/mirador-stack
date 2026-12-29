// SPDX-License-Identifier: GPL-3.0-or-later

package racine

import (
	"cmp"
	"hash/fnv"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Ce qui remplit les disques (SPEC § 519) : les plus gros dossiers et fichiers,
// lus la nuit par l'assistant root. Seuls des noms et des tailles sortent d'ici,
// jamais un contenu. Lecture faite dans place_linux.go.

// Place : résultat d'une lecture.
type Place struct {
	Le       time.Time      `json:"le"`
	Duree    float64        `json:"duree"` // secondes
	Montages []PlaceMontage `json:"montages"`
}

// PlaceMontage : une partition.
type PlaceMontage struct {
	Montage string `json:"montage"`
	Occupe  int64  `json:"occupe"` // place prise au moment de la lecture
	// SansNom : place prise que la lecture n'a pas retrouvée. Le plus souvent
	// des fichiers effacés mais encore ouverts par un programme.
	SansNom int64          `json:"sans_nom,omitempty"`
	Raison  string         `json:"raison,omitempty"` // lecture pas finie
	Lignes  []PlaceDossier `json:"lignes,omitempty"`
}

// PlaceDossier : un dossier (avec tout ce qu'il contient) ou un gros fichier.
type PlaceDossier struct {
	Chemin  string `json:"chemin"`
	Octets  int64  `json:"octets"`
	Fichier bool   `json:"fichier,omitempty"`
}

const (
	maxPlaceDossiers  = 40        // par partition
	maxPlaceFichiers  = 10        // par partition
	maxPlaceMontages  = 10        // par machine, les plus pleines
	profondeurPlace   = 5         // /opt/pangolin/config/traefik/logs
	placeMini         = 100 << 20 // plus petit : pas montré
	partMini          = 100       // ni ce qui fait moins d'un centième du disque occupé
	maxLiensDurs      = 100000    // fichiers à plusieurs noms retenus, pour ne les compter qu'une fois
	delaiPlace        = 2 * time.Minute
	reposPlace        = 2 * time.Hour // entre deux lectures, même si le disque se remplit
	heurePlace        = 2             // à partir de 2 h du matin, heure de la machine
	etalementPlace    = 180           // minutes : les VM d'un même hôte ne lisent pas toutes ensemble
	fenetrePlace      = 4 * time.Hour
	agePlaceMax       = 30 * time.Hour // machine éteinte la nuit : lecture dans la journée
	hausseMiniPlace   = 1 << 30
	hausseMiniPartFS  = 20 // un vingtième de la partition
	raisonPlaceLent   = "lent"
	raisonPlaceGros   = "gros"
	raisonPlaceErreur = "illisible"
)

// typesPlace : disques locaux. Ni partage réseau (il a sa propre machine), ni
// mémoire, ni système de fichiers d'un programme (FUSE).
var typesPlace = map[string]bool{"ext2": true, "ext3": true, "ext4": true, "xfs": true, "btrfs": true, "zfs": true,
	"f2fs": true, "jfs": true, "reiserfs": true, "bcachefs": true, "vfat": true, "exfat": true, "ntfs3": true}

// reFichierTechnique : les fichiers dont le nom est donné. Le nom d'un film ou
// d'un document dirait ce que fait une personne : il compte dans son dossier.
var reFichierTechnique = regexp.MustCompile(`(?i)(?:\.(?:log|gz|zst|xz|bz2|lz4|lzo|tar|tgz|zip|7z|sql|dump|bak|old|orig|backup|db|db3|sqlite3?|wal|journal|jsonl?|csv|ibd|qcow2|raw|img|vmdk|vdi|vhdx?|vma|iso|swap|core|pcap|deb|rpm|tmp|part|bin|dat|data|sauvegarde)(?:[.-][0-9]{1,14})*|[.-]log[.-][0-9-]{1,14}|/(?:swapfile|swap\.img|core\.[0-9]+|syslog|messages)(?:\.[0-9]+)?)$`)

// placeDue : faut-il relire les disques à ce passage ? avant nil : jamais lus
// depuis le démarrage. occupe : place prise maintenant, par partition.
func placeDue(avant *Place, machine string, occupe map[string]place, maintenant time.Time) bool {
	if avant == nil {
		return true
	}
	age := maintenant.Sub(avant.Le)
	if age < 0 || age > agePlaceMax {
		return true
	}
	if age < reposPlace {
		return false
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(machine))
	debut := time.Date(maintenant.Year(), maintenant.Month(), maintenant.Day(), heurePlace, int(h.Sum32()%etalementPlace), 0, 0, maintenant.Location())
	if !maintenant.Before(debut) && maintenant.Before(debut.Add(fenetrePlace)) && avant.Le.Before(debut) {
		return true
	}
	// Le disque se remplit vite : la cause doit être visible tout de suite,
	// pas demain.
	for _, m := range avant.Montages {
		if x, ok := occupe[m.Montage]; ok && x.occupe-m.Occupe >= max(hausseMiniPlace, x.total/hausseMiniPartFS) {
			return true
		}
	}
	return false
}

// dernierePlace : dernière lecture, ou dernier essai s'il n'a pas abouti. Un
// essai raté n'a pas de partitions : un disque qui se remplit ne le relance pas.
func dernierePlace(r *Resultat) *Place {
	if r.PlaceEssai.IsZero() {
		return r.Place
	}
	return &Place{Le: r.PlaceEssai}
}

// place : partition, en octets.
type place struct{ total, occupe int64 }

// montageDisque : une ligne utile de mountinfo.
type montageDisque struct {
	chemin, typeFS, source string // source : numéro du disque
	racine                 string // dossier du disque monté là
}

// montagesDisque : partitions locales, une fois chacune, et tous les points de
// montage (à ne pas traverser). Texte de /proc/<pid>/mountinfo.
func montagesDisque(texte string) (disques []montageDisque, points map[string]bool) {
	points = map[string]bool{}
	var l []montageDisque
	for _, x := range strings.Split(texte, "\n") {
		avant, apres, ok := strings.Cut(x, " - ")
		c, d := strings.Fields(avant), strings.Fields(apres)
		if !ok || len(c) < 6 || len(d) < 2 {
			continue
		}
		m := montageDisque{chemin: decoderMontage(c[4]), typeFS: d[0], source: c[2], racine: decoderMontage(c[3])}
		points[m.chemin] = true
		if typesPlace[m.typeFS] {
			l = append(l, m)
		}
	}
	slices.SortStableFunc(l, func(a, b montageDisque) int {
		return cmp.Or(cmp.Compare(len(a.racine), len(b.racine)), cmp.Compare(len(a.chemin), len(b.chemin)))
	})
	for _, m := range l {
		// Morceau d'un disque déjà monté (« mount --bind ») : compté là-bas.
		// Deux sous-volumes Btrfs, eux, n'ont rien en commun.
		i := slices.IndexFunc(disques, func(k montageDisque) bool { return k.source == m.source && dansDossier(m.racine, k.racine) })
		if i < 0 {
			disques = append(disques, m)
			continue
		}
		if k := disques[i]; k.chemin != m.chemin && strings.TrimSuffix(k.chemin, "/")+"/"+strings.TrimPrefix(m.racine[len(k.racine):], "/") == m.chemin {
			delete(points, m.chemin) // monté à sa propre place : à lire
		}
	}
	return disques, points
}

// dansDossier : chemin est ce dossier, ou dessous.
func dansDossier(chemin, dossier string) bool {
	return chemin == dossier || strings.HasPrefix(chemin, strings.TrimSuffix(dossier, "/")+"/")
}

// decoderMontage : le noyau écrit « \040 » pour un espace.
func decoderMontage(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	return strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`).Replace(s)
}

// niveauxMontres : jusqu'où un dossier est nommé. Chez les personnes, un seul
// niveau sous leur dossier.
func niveauxMontres(chemin string) int {
	switch {
	case chemin == "/root" || strings.HasPrefix(chemin, "/root/"):
		return 2
	case chemin == "/home" || strings.HasPrefix(chemin, "/home/"):
		return 3
	case strings.HasPrefix(chemin, "/var/lib/docker/overlay2"):
		return 4 // dessous, des numéros qui changent à chaque mise à jour d'image
	}
	return profondeurPlace
}

// choisirPlace : garde les lignes utiles. Un dossier dont presque tout est dans
// un seul sous-dossier montré n'apprend rien : seul le sous-dossier reste.
func choisirPlace(l []PlaceDossier, occupe int64) []PlaceDossier {
	mini := max(placeMini, occupe/partMini)
	l = slices.DeleteFunc(l, func(x PlaceDossier) bool { return x.Octets < mini })
	slices.SortFunc(l, func(a, b PlaceDossier) int {
		return cmp.Or(cmp.Compare(b.Octets, a.Octets), cmp.Compare(a.Chemin, b.Chemin))
	})
	gros := map[string]int64{} // plus gros enfant direct
	for _, x := range l {
		if i := strings.LastIndexByte(x.Chemin, '/'); i >= 0 && !x.Fichier {
			gros[x.Chemin[:i]] = max(gros[x.Chemin[:i]], x.Octets)
		}
	}
	var out []PlaceDossier
	dossiers, fichiers := 0, 0
	for _, x := range l {
		switch {
		case x.Fichier:
			if fichiers++; fichiers > maxPlaceFichiers {
				continue
			}
		case gros[x.Chemin] > x.Octets/10*9:
			continue
		default:
			if dossiers++; dossiers > maxPlaceDossiers {
				continue
			}
		}
		out = append(out, x)
	}
	return out
}
