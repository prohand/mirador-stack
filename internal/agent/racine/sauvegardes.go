// SPDX-License-Identifier: GPL-3.0-or-later

package racine

import (
	"bufio"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Détail des sauvegardes Proxmox VE (SPEC § 89, retour du 20/11 : « pas
// possible de récupérer d'autres infos utiles ? ») : pour la dernière
// exécution de chaque sauvegarde vzdump, l'assistant root lit
//   - son journal (/var/log/pve/tasks/<x>/<UPID> ; au-delà de 512 Kio, le
//     début et la fin seulement) :
//     stockage, chaque VM ou conteneur (OK ou échec, durée, taille,
//     message d'erreur) ;
//   - les travaux planifiés (/etc/pve/jobs.cfg) : planning, stockage,
//     commentaire ; prochaine exécution pour les plannings simples.
// Lecture seule ; aucun programme lancé.

// VMSauvegarde : une VM ou un conteneur dans une sauvegarde.
type VMSauvegarde struct {
	ID      string  `json:"id"`
	Type    string  `json:"type,omitempty"` // qemu ou lxc
	Nom     string  `json:"nom,omitempty"`
	OK      bool    `json:"ok"`
	Duree   int     `json:"duree,omitempty"`  // secondes
	Octets  float64 `json:"octets,omitempty"` // taille écrite ou transférée
	Message string  `json:"message,omitempty"`
	// Partie vraiment écrite sur le stockage, et taille de la VM ou du
	// conteneur (SPEC § 626) ; Total à zéro : le journal ne le dit pas.
	Envoye float64 `json:"envoye,omitempty"`
	Total  float64 `json:"total,omitempty"`
	// sansFin : ligne de début lue, pas encore de ligne de fin (lecture).
	sansFin bool
	lu      tailleLue
}

// tailleLue : ce que le journal dit de la taille d'une VM, ligne après ligne.
//
//	VM vers un PBS   : « using fast incremental mode (dirty-bitmap), 1.2 GiB
//	                   dirty of 32.0 GiB total », « reused 30.9 GiB (96%) »,
//	                   « transferred 1.24 GiB in 18 seconds » ;
//	conteneur → PBS  : « root.pxar: had to backup 86 MiB of 1.2 GiB » par archive ;
//	VM vers un dossier : « transferred 32.00 GiB », « archive file size: 4.12GB » ;
//	conteneur → dossier : « Total bytes written: 1221120000 », puis l'archive.
type tailleLue struct {
	disque, lus, repris, archive float64
	envoye, total                float64 // conteneur vers un PBS : somme des archives
	pbs                          bool
}

// compter : taille envoyée et taille de la VM, d'après les lignes lues. Le
// journal arrondit au centième : 10 Mo près pour des Go.
func (v *VMSauvegarde) compter() {
	x := v.lu
	disque := max(x.disque, x.lus)
	switch {
	case x.total > 0:
		v.Envoye, v.Total = x.envoye, x.total
	case x.archive > 0 && disque > 0:
		v.Envoye, v.Total = x.archive, disque
	case x.archive == 0 && x.pbs && x.lus > 0:
		if x.repris > disque { // ligne « dirty » pas lue (journal trop long)
			disque = x.lus + x.repris
		}
		v.Envoye, v.Total = min(x.lus, max(0, disque-x.repris)), disque
	}
	// Vers un PBS, la quantité lue change d'un jour à l'autre (tout après un
	// redémarrage de la VM, sinon le peu qui a changé) : « Taille en baisse »
	// partait à tort. La taille de la VM, elle, ne bouge pas.
	if v.Total > 0 && x.archive == 0 {
		v.Octets = v.Total
	}
}

// lireTaille : une ligne du journal qui parle de taille.
func (v *VMSauvegarde) lireTaille(l string) {
	if m := reTaille.FindStringSubmatch(l); m != nil {
		v.Octets = tailleOctets(m[1], m[2])
	}
	x := &v.lu
	if m := reArchivePBS.FindStringSubmatch(l); m != nil {
		x.envoye += tailleOctets(m[1], m[2])
		x.total += tailleOctets(m[3], m[4])
	} else if m := reTransfere.FindStringSubmatch(l); m != nil {
		x.lus = tailleOctets(m[1], m[2])
	} else if m := reRepris.FindStringSubmatch(l); m != nil {
		x.repris, x.pbs = tailleOctets(m[1], m[2]), true
	} else if m := reBitmap.FindStringSubmatch(l); m != nil {
		x.disque, x.pbs = tailleOctets(m[1], m[2]), true
	} else if m := reTailleArchive.FindStringSubmatch(l); m != nil {
		x.archive = tailleOctets(m[1], m[2])
	} else if m := reTar.FindStringSubmatch(l); m != nil {
		x.disque = tailleOctets(m[1], "B")
	} else if strings.Contains(l, "creating Proxmox Backup Server archive") {
		x.pbs = true
	}
}

// DetailSauvegarde : détail de la dernière exécution d'une sauvegarde vzdump.
type DetailSauvegarde struct {
	Stockage    string         `json:"stockage,omitempty"`
	Planning    string         `json:"planning,omitempty"`    // « 02:00 », « sat 03:00 »… (jobs.cfg)
	Commentaire string         `json:"commentaire,omitempty"` // commentaire du travail planifié
	Prochaine   time.Time      `json:"prochaine,omitempty"`   // d'après le planning (formes simples)
	VMs         []VMSauvegarde `json:"vms,omitempty"`
	// Erreurs : lignes « ERROR » du journal (20 au plus, SPEC § 93).
	Erreurs []string `json:"erreurs,omitempty"`
	// Resume : chiffres utiles des tâches Proxmox Backup Server (SPEC § 95) :
	// place libérée, instantanés vérifiés, supprimés…
	Resume []InfoTache `json:"resume,omitempty"`
}

// InfoTache : un chiffre du résumé (« Place libérée » : « 1.2 GiB »).
type InfoTache struct {
	Nom    string `json:"nom"`
	Valeur string `json:"valeur"`
}

// Fichiers lus (variables : remplacées dans les tests).
var (
	dossierTachesPVE = "/var/log/pve/tasks"
	travauxPVE       = "/etc/pve/jobs.cfg"
)

const (
	journalLuMax = 256 << 10 // octets lus au début, puis à la fin, d'un journal
	maxVMs       = 200
	maxErreurs   = 20
)

var (
	reStockage = regexp.MustCompile(`--storage\s+(\S+)`)
	reDebutVM  = regexp.MustCompile(`^INFO: Starting Backup of VM (\d+) \((qemu|lxc)\)`)
	reNomVM    = regexp.MustCompile(`^INFO: (?:VM|CT) Name: (.+)$`)
	reFinVM    = regexp.MustCompile(`^INFO: Finished Backup of VM (\d+) \((\d+):(\d+):(\d+)\)`)
	reEchecVM  = regexp.MustCompile(`^ERROR: Backup of VM (\d+) failed - (.+)$`)
	reTaille   = regexp.MustCompile(`(?:archive file size:|transferred|had to backup)\s+([\d.]+)\s*([KMGT]i?B|B)\b`)
	// Taille envoyée (SPEC § 626), voir tailleLue.
	reArchivePBS    = regexp.MustCompile(`: had to (?:backup|upload) ([\d.]+) ([KMGT]i?B|B) of ([\d.]+) ([KMGT]i?B|B)\b`)
	reTransfere     = regexp.MustCompile(`^INFO: transferred ([\d.]+) ([KMGT]i?B|B)\b`)
	reRepris        = regexp.MustCompile(`^INFO: backup was done incrementally, reused ([\d.]+) ([KMGT]i?B|B)\b`)
	reBitmap        = regexp.MustCompile(`\(dirty-bitmap\), .+ dirty of ([\d.]+) ([KMGT]i?B|B) total`)
	reTailleArchive = regexp.MustCompile(`^INFO: archive file size: ([\d.]+)\s*([KMGT]i?B|B)\b`)
	reTar           = regexp.MustCompile(`^INFO: Total bytes written: (\d+)\b`)
)

// cheminJournal : fichier du journal d'une tâche, d'après son UPID. Proxmox
// range les journaux dans un sous-dossier nommé d'un chiffre hexadécimal
// (celui de la fin de l'heure de début) : les 16 sont essayés.
func cheminJournal(upid string) string {
	if upid == "" || strings.ContainsAny(upid, "/\x00") {
		return ""
	}
	for _, d := range "0123456789ABCDEF" {
		c := filepath.Join(dossierTachesPVE, string(d), upid)
		if st, err := os.Lstat(c); err == nil && st.Mode().IsRegular() {
			return c
		}
	}
	return ""
}

// lireDebut : les n premiers octets d'un fichier (même règle que lireFin).
func lireDebut(chemin string, n int64) ([]byte, error) {
	fd, err := ouvrirSur(chemin, false, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = fd.Close() }()
	b := make([]byte, n)
	k, err := fd.Read(b)
	if k > 0 {
		return b[:k], nil
	}
	return nil, err
}

// lireDebutEtFin : un journal en une seule partie s'il tient en 2×n octets ;
// sinon ses n premiers et ses n derniers octets, en deux parties, sans les
// lignes coupées (les résultats sont à la fin d'un journal, et une VM dont
// la fin n'a pas été lue n'est ni réussie ni en échec : bug n° 4 du 25/12).
// Au plus 2×n octets en mémoire. Même règle que lireFin pour l'ouverture.
func lireDebutEtFin(chemin string, n int64) ([][]byte, error) {
	fd, err := ouvrirSur(chemin, false, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = fd.Close() }()
	st, err := fd.Stat()
	if err != nil {
		return nil, err
	}
	if st.Size() <= 2*n {
		b, err := io.ReadAll(io.LimitReader(fd, 2*n))
		if err != nil {
			return nil, err
		}
		return [][]byte{b}, nil
	}
	debut, fin := make([]byte, n), make([]byte, n)
	if _, err := io.ReadFull(fd, debut); err != nil {
		return nil, err
	}
	if _, err := fd.Seek(st.Size()-n, io.SeekStart); err != nil {
		return nil, err
	}
	if _, err := io.ReadFull(fd, fin); err != nil {
		return nil, err
	}
	debut = debut[:bytes.LastIndexByte(debut, '\n')+1]
	fin = fin[bytes.IndexByte(fin, '\n')+1:]
	return [][]byte{debut, fin}, nil
}

// tailleOctets : « 4.12GB », « 32.00 GiB » → octets.
func tailleOctets(v, unite string) float64 {
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return 0
	}
	mult := map[string]float64{"B": 1, "KB": 1 << 10, "KiB": 1 << 10, "MB": 1 << 20, "MiB": 1 << 20,
		"GB": 1 << 30, "GiB": 1 << 30, "TB": 1 << 40, "TiB": 1 << 40}[unite]
	return f * mult
}

// analyserJournalSauvegarde : stockage et VM d'un journal vzdump. Deux
// parties : journal trop long, le milieu n'a pas été lu (lireDebutEtFin).
// La VM en cours à la coupure n'est alors gardée que si sa ligne de fin est
// lue plus loin ; celles du milieu ne sont pas citées.
func analyserJournalSauvegarde(parties ...[]byte) DetailSauvegarde {
	var d DetailSauvegarde
	coupees := map[string]bool{} // VM en cours à la coupure
	for i, b := range parties {
		if i > 0 {
			for _, v := range d.VMs {
				coupees[v.ID] = v.sansFin
			}
		}
		analyserPartieSauvegarde(&d, b, i > 0)
	}
	d.VMs = slices.DeleteFunc(d.VMs, func(v VMSauvegarde) bool { return v.sansFin && coupees[v.ID] })
	return d
}

// analyserPartieSauvegarde complète d ; milieu : la partie commence au
// milieu d'une VM dont le début n'a pas été lu.
func analyserPartieSauvegarde(d *DetailSauvegarde, b []byte, milieu bool) {
	parID := map[string]int{}
	for i, v := range d.VMs {
		parID[v.ID] = i
	}
	vm := func(id string) *VMSauvegarde {
		if i, ok := parID[id]; ok {
			return &d.VMs[i]
		}
		if len(d.VMs) >= maxVMs {
			return nil
		}
		d.VMs = append(d.VMs, VMSauvegarde{ID: id})
		parID[id] = len(d.VMs) - 1
		return &d.VMs[len(d.VMs)-1]
	}
	var courante *VMSauvegarde
	// VM dont seule la fin est dans cette partie : son nom et sa taille sont
	// notés ici, puis repris quand sa ligne de fin donne son numéro.
	var sansDebut VMSauvegarde
	if milieu {
		courante = &sansDebut
	}
	finie := func(id string) *VMSauvegarde {
		v := vm(id)
		if v != nil {
			v.sansFin = false
			if courante == &sansDebut {
				if sansDebut.Nom != "" {
					v.Nom = sansDebut.Nom
				}
				if sansDebut.Octets > 0 {
					v.Octets, v.lu = sansDebut.Octets, sansDebut.lu
				}
			}
		}
		return v
	}
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 0, 4096), 64<<10)
	for sc.Scan() {
		l := strings.TrimSpace(sc.Text())
		// Les lignes du journal sont précédées de l'heure sur certaines versions.
		if i := strings.Index(l, "INFO: "); i > 0 && i < 30 {
			l = l[i:]
		} else if i := strings.Index(l, "ERROR: "); i > 0 && i < 30 {
			l = l[i:]
		}
		// « ERROR: … » et « TASK ERROR: … » (ramené à « ERROR: » ci-dessus).
		if e, ok := strings.CutPrefix(l, "ERROR: "); ok && len(d.Erreurs) < maxErreurs {
			d.Erreurs = append(d.Erreurs, raccourcirTexte(e, 160))
		}
		switch {
		case d.Stockage == "" && strings.Contains(l, "starting new backup job: vzdump"):
			if m := reStockage.FindStringSubmatch(l); m != nil {
				d.Stockage = raccourcirTexte(m[1], 64)
			}
		case reDebutVM.MatchString(l):
			m := reDebutVM.FindStringSubmatch(l)
			if courante = vm(m[1]); courante != nil {
				courante.Type, courante.sansFin, courante.lu = m[2], true, tailleLue{}
			}
		case reNomVM.MatchString(l):
			if courante != nil {
				courante.Nom = raccourcirTexte(reNomVM.FindStringSubmatch(l)[1], 64)
			}
		case reFinVM.MatchString(l):
			m := reFinVM.FindStringSubmatch(l)
			if v := finie(m[1]); v != nil {
				h, _ := strconv.Atoi(m[2])
				mi, _ := strconv.Atoi(m[3])
				s, _ := strconv.Atoi(m[4])
				v.OK, v.Duree = true, h*3600+mi*60+s
				v.compter()
			}
			courante = nil
		case reEchecVM.MatchString(l):
			m := reEchecVM.FindStringSubmatch(l)
			if v := finie(m[1]); v != nil {
				v.OK, v.Message = false, raccourcirTexte(m[2], 120)
			}
			courante = nil
		default:
			if courante != nil {
				courante.lireTaille(l)
			}
		}
	}
}

func raccourcirTexte(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) > n {
		s = strings.ToValidUTF8(s[:n], "")
	}
	return s
}

// travailPVE : un travail de sauvegarde planifié (jobs.cfg).
type travailPVE struct {
	ID, Planning, Stockage, Commentaire string
	Actif                               bool
	// Sélection (SPEC § 95, VM oubliées) : « tout » (sauf Exclues), une
	// liste de VM, ou un pool ; Noeud : travail limité à un nœud.
	Tout         bool
	VMs, Exclues []string
	Pool, Noeud  string
}

// lireTravaux : travaux « vzdump: » de jobs.cfg.
func lireTravaux(b []byte) []travailPVE {
	var out []travailPVE
	var cur *travailPVE
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		l := sc.Text()
		if strings.TrimSpace(l) == "" {
			cur = nil
			continue
		}
		if !strings.HasPrefix(l, " ") && !strings.HasPrefix(l, "\t") {
			cur = nil
			if id, ok := strings.CutPrefix(l, "vzdump:"); ok {
				out = append(out, travailPVE{ID: strings.TrimSpace(id), Actif: true})
				cur = &out[len(out)-1]
			}
			continue
		}
		if cur == nil {
			continue
		}
		cle, val, _ := strings.Cut(strings.TrimSpace(l), " ")
		val = strings.TrimSpace(val)
		switch cle {
		case "schedule":
			cur.Planning = raccourcirTexte(val, 64)
		case "storage":
			cur.Stockage = raccourcirTexte(val, 64)
		case "comment":
			cur.Commentaire = raccourcirTexte(val, 100)
		case "enabled":
			cur.Actif = val != "0"
		case "all":
			cur.Tout = val == "1"
		case "vmid":
			cur.VMs = listeIDs(val)
		case "exclude":
			cur.Exclues = listeIDs(val)
		case "pool":
			cur.Pool = raccourcirTexte(val, 64)
		case "node":
			cur.Noeud = raccourcirTexte(val, 64)
		}
	}
	return out
}

var joursPVE = map[string]time.Weekday{"sun": time.Sunday, "mon": time.Monday, "tue": time.Tuesday, "wed": time.Wednesday,
	"thu": time.Thursday, "fri": time.Friday, "sat": time.Saturday}

// prochainePVE : prochaine exécution d'un planning Proxmox simple :
// « HH:MM », « daily », « jours HH:MM » (jours : « sat », « mon,wed »,
// « mon..fri »). Autre forme : zéro (planning seulement affiché).
func prochainePVE(planning string, apres time.Time) time.Time {
	p := strings.TrimSpace(strings.ToLower(planning))
	switch p {
	case "daily":
		p = "00:00"
	case "weekly":
		p = "mon 00:00"
	}
	champs := strings.Fields(p)
	jours := map[time.Weekday]bool{}
	heure := ""
	switch len(champs) {
	case 1:
		heure = champs[0]
		for j := time.Sunday; j <= time.Saturday; j++ {
			jours[j] = true
		}
	case 2:
		heure = champs[1]
		for _, part := range strings.Split(champs[0], ",") {
			if a, z, ok := strings.Cut(part, ".."); ok {
				ja, oka := joursPVE[a]
				jz, okz := joursPVE[z]
				if !oka || !okz {
					return time.Time{}
				}
				for j := ja; ; j = (j + 1) % 7 {
					jours[j] = true
					if j == jz {
						break
					}
				}
			} else if j, ok := joursPVE[part]; ok {
				jours[j] = true
			} else {
				return time.Time{}
			}
		}
	default:
		return time.Time{}
	}
	h, err := time.Parse("15:04", heure)
	if err != nil {
		if h, err = time.Parse("15:4", heure); err != nil {
			return time.Time{}
		}
	}
	loc := apres.Location()
	for k := 0; k <= 7; k++ {
		j := apres.AddDate(0, 0, k)
		c := time.Date(j.Year(), j.Month(), j.Day(), h.Hour(), h.Minute(), 0, 0, loc)
		if jours[c.Weekday()] && c.After(apres) {
			return c
		}
	}
	return time.Time{}
}

// completerSauvegardes : détail des sauvegardes vzdump de la liste (journal
// de la dernière exécution, travail planifié correspondant).
func completerSauvegardes(taches []TacheProxmox, maintenant time.Time) {
	var travaux []travailPVE
	if b, err := lireDebut(travauxPVE, 64<<10); err == nil {
		for _, t := range lireTravaux(b) {
			if t.Actif {
				travaux = append(travaux, t)
			}
		}
	}
	sort.Slice(travaux, func(i, j int) bool { return travaux[i].ID < travaux[j].ID })
	for i := range taches {
		t := &taches[i]
		if t.Source != "pve" || !strings.HasPrefix(t.Nom, "vzdump") {
			continue
		}
		var d DetailSauvegarde
		if c := cheminJournal(t.upid); c != "" {
			if parties, err := lireDebutEtFin(c, journalLuMax); err == nil {
				d = analyserJournalSauvegarde(parties...)
			}
		}
		// Travail planifié : « vzdump » sans numéro = sauvegarde planifiée.
		// Celui qui vise le même stockage, sinon le seul ; la prochaine
		// exécution est la plus proche des travaux retenus.
		if t.Nom == "vzdump" && len(travaux) > 0 {
			var retenus []travailPVE
			for _, w := range travaux {
				if d.Stockage != "" && w.Stockage == d.Stockage {
					retenus = append(retenus, w)
				}
			}
			if len(retenus) == 0 && len(travaux) == 1 {
				retenus = travaux
			}
			var plannings, commentaires []string
			for _, w := range retenus {
				if w.Planning != "" {
					plannings = append(plannings, w.Planning)
				}
				if w.Commentaire != "" {
					commentaires = append(commentaires, w.Commentaire)
				}
				if p := prochainePVE(w.Planning, maintenant); !p.IsZero() && (d.Prochaine.IsZero() || p.Before(d.Prochaine)) {
					d.Prochaine = p
				}
				if d.Stockage == "" {
					d.Stockage = w.Stockage
				}
			}
			d.Planning = raccourcirTexte(strings.Join(plannings, " ; "), 100)
			d.Commentaire = raccourcirTexte(strings.Join(commentaires, " ; "), 100)
		}
		if d.Stockage != "" || len(d.VMs) > 0 || d.Planning != "" || len(d.Erreurs) > 0 {
			t.Detail = &d
		}
	}
}

// listeIDs : « 100,101 102 » → [100 101 102] (identifiants valides seulement).
func listeIDs(v string) []string {
	var out []string
	for _, x := range strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == ' ' || r == ';' }) {
		if reIDPVE.MatchString(x) && len(out) < maxInvitesPVE {
			out = append(out, x)
		}
	}
	return out
}

// --- VM oubliées (SPEC § 95) ---------------------------------------------------------
//
// Une VM ou un conteneur de ce nœud qu'aucun travail de sauvegarde actif ne
// couvre. Lecture seule de /etc/pve/jobs.cfg et /etc/pve/user.cfg (pools).

var utilisateursPVE = "/etc/pve/user.cfg"

// lirePools : membres de chaque pool (« pool:<nom>:<commentaire>:<vm,…>:<stockages>: »).
func lirePools(b []byte) map[string][]string {
	out := map[string][]string{}
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 0, 4096), 1<<20)
	for sc.Scan() {
		champs := strings.Split(sc.Text(), ":")
		if len(champs) >= 4 && champs[0] == "pool" && champs[1] != "" {
			out[champs[1]] = listeIDs(champs[3])
		}
	}
	return out
}

// sansSauvegarde : invités du nœud qu'aucun travail actif ne couvre. ok faux :
// rien à dire (aucun travail de sauvegarde, ou pool introuvable : on ne
// signale pas une VM peut-être couverte).
func sansSauvegarde(invites []Invite, noeud string, travaux []travailPVE, pools map[string][]string) ([]string, bool) {
	couvert := map[string]bool{}
	actifs := 0
	for _, w := range travaux {
		if !w.Actif || (w.Noeud != "" && w.Noeud != noeud) {
			continue
		}
		actifs++
		switch {
		case w.Tout:
			exclues := map[string]bool{}
			for _, x := range w.Exclues {
				exclues[x] = true
			}
			for _, inv := range invites {
				if !exclues[inv.ID] {
					couvert[inv.ID] = true
				}
			}
		case w.Pool != "":
			membres, ok := pools[w.Pool]
			if !ok {
				return nil, false
			}
			for _, x := range membres {
				couvert[x] = true
			}
		}
		for _, x := range w.VMs {
			couvert[x] = true
		}
	}
	if actifs == 0 {
		return nil, false
	}
	out := []string{}
	for _, inv := range invites {
		if !couvert[inv.ID] {
			out = append(out, inv.ID)
		}
	}
	return out, true
}

// couvertureSauvegardes : remplit SansSauvegarde du nœud (fichiers illisibles : rien).
func couvertureSauvegardes(p *Proxmox) {
	if p == nil {
		return
	}
	b, err := lireDebut(travauxPVE, 256<<10)
	if err != nil {
		return
	}
	travaux := lireTravaux(b)
	pools := map[string][]string{}
	if u, err := lireDebut(utilisateursPVE, 1<<20); err == nil {
		pools = lirePools(u)
	}
	p.SansSauvegarde, p.CouvertureLue = sansSauvegarde(p.Invites, p.Noeud, travaux, pools)
}
