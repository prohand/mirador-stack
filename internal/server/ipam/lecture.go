// SPDX-License-Identifier: GPL-3.0-or-later

package ipam

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"net/netip"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Adresse : une ligne de la liste (une adresse, une MAC).
type Adresse struct {
	IP       netip.Addr
	MAC      string
	Nom      string
	Machine  string
	Iface    string
	Site     string
	Sources  int
	Premiere time.Time
	Derniere time.Time
	Note     string
	// Nom saisi à la main (SPEC § 164) : nom par défaut, affiché seulement
	// si aucune source (UniFi, DHCP) n'en donne un. NomTrouve : celui des
	// sources. Nom : celui affiché (trouvé, sinon saisi).
	NomSaisi  string
	NomTrouve string
	Conflit   bool // la même adresse vue avec une autre MAC récemment
	Libre     bool // pas vue depuis LibreJours
}

// Inconnue : ni machine du parc, ni nom, ni note (une note la rend connue).
func (a Adresse) Inconnue() bool { return a.Machine == "" && a.Nom == "" && a.Note == "" }

// Reseau : un sous-réseau et son occupation.
type Reseau struct {
	Prefixe   netip.Prefix
	Nom       string // note, sinon nom trouvé
	NomTrouve string
	Note      string
	Site      string
	Derniere  time.Time
	// Étendue Leazone (étape 2) : VLAN (0 : inconnu) et plage DHCP.
	VLAN int
	// VLANTrouve : celui des sources ; VLANSaisi : à la main, passe devant
	// (SPEC § 447).
	VLANTrouve, VLANSaisi int
	DHCPDebut, DHCPFin    string
	// Manuel : créé à la main (SPEC § 165) : jamais effacé par le ménage,
	// supprimable par un administrateur.
	Manuel bool
	// Type (SPEC § 229) : Genre choisi à la main (vide : automatique),
	// GenreAuto deviné ; GenreEffectif donne celui qui compte.
	Genre, GenreAuto string
	Taille           int // adresses utilisables (-1 : IPv6)
	Utilisees        int // vues depuis moins de LibreJours
	Pct              int
	Plein            bool
	// PremieresLibres : « 192.168.10.63 à .99 » (IPv4 seulement).
	PremieresLibres     string
	Inconnues, Conflits int
}

// Resume : chiffres du haut de la page.
type Resume struct {
	Reseaux, ReseauxIPv4, ReseauxIPv6, Pleins int
	Vues, VuesAujourdhui                      int
	Inconnues, Conflits                       int
}

// conflitDelai : deux MAC vues pour la même adresse dans ce délai l'une de
// l'autre = conflit (une adresse qui passe d'un appareil à l'autre une fois
// n'en est pas un, mais deux MAC actives en même temps, si).
const conflitDelai = time.Hour

// ensemble : deux adresses vues à moins de ce délai l'une de l'autre sont
// vues « en même temps » (un tour de relevé et sa fenêtre de 15 min).
const ensemble = 20 * time.Minute

// lireAdresses : adresses entre deux bornes (16 octets), triées.
func lireAdresses(ctx context.Context, db *sql.DB, debut, fin []byte, reg Reglages, t time.Time) ([]Adresse, error) {
	rows, err := db.QueryContext(ctx, `SELECT a.octets, a.mac, a.nom, a.machine, a.interface, a.site, a.sources, a.premiere, a.derniere, COALESCE(n.note, ''), COALESCE(s.note, '')
		FROM ipam_adresses a LEFT JOIN ipam_notes n ON n.cle = 'a:' || a.adresse
		LEFT JOIN ipam_notes s ON s.cle = 'n:' || a.adresse
		WHERE a.octets BETWEEN ? AND ? ORDER BY a.octets, a.derniere DESC`, debut, fin)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // lecture seule
	var out []Adresse
	for rows.Next() {
		var o []byte
		var a Adresse
		var p, d int64
		if err := rows.Scan(&o, &a.MAC, &a.Nom, &a.Machine, &a.Iface, &a.Site, &a.Sources, &p, &d, &a.Note, &a.NomSaisi); err != nil {
			return nil, err
		}
		// Nom trouvé par une source d'abord ; le nom saisi sert par défaut.
		a.NomTrouve = a.Nom
		if a.Nom == "" {
			a.Nom = a.NomSaisi
		}
		a.IP, a.Premiere, a.Derniere = depuisOctets(o), time.Unix(p, 0), time.Unix(d, 0)
		a.Libre = t.Sub(a.Derniere) > time.Duration(reg.LibreJours)*24*time.Hour
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	marquerConflits(out)
	return out, nil
}

// marquerConflits : adresses vues avec deux MAC connues à moins d'une heure
// d'écart. Les lignes d'une même adresse se suivent, la plus récente d'abord,
// une par MAC : la plus proche dans le temps est donc la voisine, et une seule
// lecture suffit, même avec des milliers de MAC pour une adresse.
func marquerConflits(as []Adresse) {
	avant := -1 // ligne précédente avec une MAC, même adresse
	for i := range as {
		if avant >= 0 && as[avant].IP != as[i].IP {
			avant = -1
		}
		if as[i].MAC == "" {
			continue
		}
		if avant >= 0 && absDuree(as[avant].Derniere.Sub(as[i].Derniere)) <= conflitDelai {
			as[avant].Conflit, as[i].Conflit = true, true
		}
		avant = i
	}
}

func absDuree(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}

// toutes : toute la plage d'adresses.
var (
	octetsMin = make([]byte, 16)
	octetsMax = bytes.Repeat([]byte{0xff}, 16)
)

// Donnees : sous-réseaux et adresses, lus une fois pour la page (les
// limites, LimitesPour, bornent ce qui est lu).
type Donnees struct {
	reg      Reglages
	t        time.Time
	reseaux  []Reseau  // occupation calculée, triés
	adresses []Adresse // triées
	// reseauDe : pour chaque adresse lue, indice dans reseaux de son
	// sous-réseau le plus précis. Calculé une fois dans Charger (revue du
	// 16/12, SPEC § 230.4) : la liste de toutes les adresses demandait
	// ReseauDe pour chacune, soit adresses × sous-réseaux comparaisons.
	// -1 : adresse dans aucun sous-réseau.
	reseauDe map[netip.Addr]int
}

// Charger : lit tout (une requête pour les sous-réseaux, une pour les
// adresses).
func Charger(ctx context.Context, db *sql.DB, reg Reglages, t time.Time) (*Donnees, error) {
	rs, err := lireReseaux(ctx, db)
	if err != nil {
		return nil, err
	}
	as, err := lireAdresses(ctx, db, octetsMin, octetsMax, reg, t)
	if err != nil {
		return nil, err
	}
	v4 := indexV4(as)
	parIP := map[netip.Addr]int{}
	for i := range rs {
		dedans := dans(as, rs[i].Prefixe)
		occuper(&rs[i], dedans, reg)
		rs[i].GenreAuto = deviner(rs[i].Prefixe, dedans, v4)
		for _, a := range dedans {
			if j, ok := parIP[a.IP]; !ok || rs[i].Prefixe.Bits() > rs[j].Prefixe.Bits() {
				parIP[a.IP] = i
			}
		}
	}
	for _, a := range as {
		if _, ok := parIP[a.IP]; !ok {
			parIP[a.IP] = -1 // dans aucun sous-réseau
		}
	}
	return &Donnees{reg: reg, t: t, reseaux: rs, adresses: as, reseauDe: parIP}, nil
}

// Reseaux : sous-réseaux (filtrés par site si site n'est pas vide).
func (d *Donnees) Reseaux(site string) []Reseau {
	var out []Reseau
	for _, r := range d.reseaux {
		if site == "" || r.Site == site {
			out = append(out, r)
		}
	}
	return out
}

// Sites : sites des sous-réseaux et des adresses, triés.
func (d *Donnees) Sites() []string {
	vu := map[string]bool{}
	for _, r := range d.reseaux {
		vu[r.Site] = true
	}
	for _, a := range d.adresses {
		vu[a.Site] = true
	}
	delete(vu, "")
	out := make([]string, 0, len(vu))
	for s := range vu {
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

// lireReseaux : sous-réseaux en base, avec leur note.
func lireReseaux(ctx context.Context, db *sql.DB) ([]Reseau, error) {
	rows, err := db.QueryContext(ctx, `SELECT r.prefixe, r.nom, r.site, r.derniere, r.vlan, r.dhcp_debut, r.dhcp_fin, r.manuel, COALESCE(n.note, ''), COALESCE(g.genre, ''), COALESCE(v.vlan, 0)
		FROM ipam_reseaux r LEFT JOIN ipam_notes n ON n.cle = 'r:' || r.prefixe
		LEFT JOIN ipam_genres g ON g.prefixe = r.prefixe LEFT JOIN ipam_vlans v ON v.prefixe = r.prefixe`)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // lecture seule
	var out []Reseau
	for rows.Next() {
		var r Reseau
		var p string
		var d int64
		if err := rows.Scan(&p, &r.NomTrouve, &r.Site, &d, &r.VLANTrouve, &r.DHCPDebut, &r.DHCPFin, &r.Manuel, &r.Note, &r.Genre, &r.VLANSaisi); err != nil {
			return nil, err
		}
		pr, err := netip.ParsePrefix(p)
		if err != nil {
			continue
		}
		r.Prefixe, r.Derniere = pr, time.Unix(d, 0)
		r.VLAN = r.VLANTrouve
		if r.VLANSaisi > 0 { // SPEC § 447
			r.VLAN = r.VLANSaisi
		}
		r.Nom = r.NomTrouve
		if r.Note != "" {
			r.Nom = r.Note
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Tri par adresse (IPv4 d'abord), puis du plus grand au plus petit.
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i].Prefixe, out[j].Prefixe
		if c := a.Addr().Compare(b.Addr()); c != 0 {
			return c < 0
		}
		return a.Bits() < b.Bits()
	})
	return out, nil
}

// dans : adresses (triées) contenues dans p.
func dans(as []Adresse, p netip.Prefix) []Adresse {
	i := sort.Search(len(as), func(k int) bool { return as[k].IP.Compare(p.Masked().Addr()) >= 0 })
	j := i
	for j < len(as) && p.Contains(as[j].IP) {
		j++
	}
	return as[i:j]
}

// occuper : taux d'occupation, premières libres, inconnues, conflits.
func occuper(r *Reseau, as []Adresse, reg Reglages) {
	r.Taille = taille(r.Prefixe)
	utilisees := map[netip.Addr]bool{}
	inconnues, conflits := map[netip.Addr]bool{}, map[netip.Addr]bool{}
	for _, a := range as {
		if a.Libre {
			continue
		}
		utilisees[a.IP] = true
		if a.Inconnue() {
			inconnues[a.IP] = true
		}
		if a.Conflit {
			conflits[a.IP] = true
		}
	}
	r.Utilisees, r.Inconnues, r.Conflits = len(utilisees), len(inconnues), len(conflits)
	if r.Taille > 0 {
		r.Pct = min(100, r.Utilisees*100/r.Taille)
		r.Plein = r.Pct >= reg.PleinPct
		r.PremieresLibres = premieresLibres(r.Prefixe, utilisees)
	}
}

// premieresLibres : première plage libre (« 192.168.10.63 à .99 »), ou ""
// si tout est pris. IPv4 seulement (taille connue).
func premieresLibres(p netip.Prefix, prises map[netip.Addr]bool) string {
	p = p.Masked()
	if !p.Addr().Is4() {
		return ""
	}
	premiere, derniere := v4(p.Addr()), v4(dernierePrefixe(p))
	if p.Bits() <= 30 { // sans réseau ni diffusion
		premiere, derniere = premiere+1, derniere-1
	}
	// Calcul sur les adresses prises (triées), pas adresse par adresse :
	// un /8 presque vide faisait 16 millions de tours de boucle à chaque
	// lecture de la page (revue du 16/12, SPEC § 230.3).
	ps := make([]uint32, 0, len(prises))
	for a := range prises {
		if a.Is4() {
			if x := v4(a); x >= premiere && x <= derniere {
				ps = append(ps, x)
			}
		}
	}
	slices.Sort(ps)
	a := premiere
	for _, x := range ps {
		if x < a {
			continue
		}
		if x > a {
			return plageLibre(a, x-1) // [a, x-1] libre
		}
		if a == derniere {
			return "" // tout pris jusqu'au bout
		}
		a = x + 1
	}
	return plageLibre(a, derniere) // a ≤ derniere ici (sinon retour plus haut)
}

// plageLibre : « a » ou « a à .b ».
func plageLibre(a, fin uint32) string {
	da, df := depuisV4(a), depuisV4(fin)
	if a == fin {
		return da.String()
	}
	return da.String() + " à " + finCourte(da, df)
}

// v4 / depuisV4 : adresse IPv4 en nombre et retour.
func v4(a netip.Addr) uint32 {
	b := a.As4()
	return binary.BigEndian.Uint32(b[:])
}

func depuisV4(x uint32) netip.Addr {
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], x)
	return netip.AddrFrom4(b)
}

// finCourte : « .99 » quand les trois premiers octets sont les mêmes.
func finCourte(a, b netip.Addr) string {
	x, y := a.As4(), b.As4()
	if x[0] == y[0] && x[1] == y[1] && x[2] == y[2] {
		return "." + strconv.Itoa(int(y[3]))
	}
	return b.String()
}

// dernierePrefixe : dernière adresse d'un préfixe IPv4.
func dernierePrefixe(p netip.Prefix) netip.Addr {
	_, f := bornes(p)
	return depuisOctets(f)
}

// Detail : un sous-réseau et ses adresses (page du sous-réseau).
type Detail struct {
	Reseau
	Adresses []Adresse // toutes, triées (la page filtre et coupe)
}

// ErrInconnu : sous-réseau absent.
var ErrInconnu = errors.New("sous-réseau inconnu")

// LireDetail : un sous-réseau et ses adresses.
func LireDetail(ctx context.Context, db *sql.DB, reg Reglages, p netip.Prefix, t time.Time) (Detail, error) {
	rs, err := lireReseaux(ctx, db)
	if err != nil {
		return Detail{}, err
	}
	for _, r := range rs {
		if r.Prefixe != p {
			continue
		}
		d, f := bornes(p)
		as, err := lireAdresses(ctx, db, d, f, reg, t)
		if err != nil {
			return Detail{}, err
		}
		occuper(&r, as, reg)
		// IPv6 globale : les IPv4 des mêmes interfaces, lues à part.
		v4 := map[cleIface][]netip.Addr{}
		if !r.Prefixe.Addr().Is4() && !privee(r.Prefixe.Addr()) {
			if v4, err = compagnonsV4(ctx, db, d, f); err != nil {
				return Detail{}, err
			}
		}
		r.GenreAuto = deviner(r.Prefixe, as, v4)
		return Detail{Reseau: r, Adresses: as}, nil
	}
	return Detail{}, ErrInconnu
}

// HorsReseau : adresses PRIVÉES qui ne sont dans aucun sous-réseau connu
// (appareils d'un réseau sans agent, agents pas encore à jour). Les
// adresses publiques (VPS, hébergeurs) sont à part : Publiques (retour du
// 08/12 : elles n'ont pas à être « hors réseau »).
func (d *Donnees) HorsReseau() []Adresse { return d.horsReseau(false) }

// Toutes : toutes les adresses gardées, triées (liste « Toutes les
// adresses », retour du 08/12).
func (d *Donnees) Toutes() []Adresse { return d.adresses }

// ReseauDe : le plus petit sous-réseau connu qui contient ip.
func (d *Donnees) ReseauDe(ip netip.Addr) (Reseau, bool) {
	if i, ok := d.reseauDe[ip]; ok {
		if i < 0 {
			return Reseau{}, false
		}
		return d.reseaux[i], true
	}
	// Adresse qui n'a pas été lue : recherche dans la liste.
	var trouve Reseau
	ok := false
	for _, r := range d.reseaux {
		if r.Prefixe.Contains(ip) && (!ok || r.Prefixe.Bits() > trouve.Prefixe.Bits()) {
			trouve, ok = r, true
		}
	}
	return trouve, ok
}

// Publiques : adresses publiques qui ne sont dans aucun sous-réseau connu
// (adresse d'un VPS chez son hébergeur, IPv6 publique isolée).
func (d *Donnees) Publiques() []Adresse { return d.horsReseau(true) }

func (d *Donnees) horsReseau(publiques bool) []Adresse {
	var out []Adresse
	for _, a := range d.adresses {
		if privee(a.IP) == publiques {
			continue
		}
		if _, dedans := d.ReseauDe(a.IP); !dedans {
			out = append(out, a)
		}
	}
	return out
}

// LireResume : chiffres du haut de la page.
func (d *Donnees) Resume() Resume {
	var s Resume
	s.Reseaux = len(d.reseaux)
	for _, r := range d.reseaux {
		if r.Prefixe.Addr().Is4() {
			s.ReseauxIPv4++
		} else {
			s.ReseauxIPv6++
		}
		if r.Plein {
			s.Pleins++
		}
	}
	vues, jour, inconnues, conflits := map[netip.Addr]bool{}, map[netip.Addr]bool{}, map[netip.Addr]bool{}, map[netip.Addr]bool{}
	for _, a := range d.adresses {
		if a.Libre {
			continue
		}
		vues[a.IP] = true
		if d.t.Sub(a.Derniere) < 24*time.Hour {
			jour[a.IP] = true
		}
		if a.Inconnue() {
			inconnues[a.IP] = true
		}
		if a.Conflit {
			conflits[a.IP] = true
		}
	}
	s.Vues, s.VuesAujourdhui, s.Inconnues, s.Conflits = len(vues), len(jour), len(inconnues), len(conflits)
	return s
}

// Signal : une ligne de « À regarder ».
type Signal struct {
	Genre string // conflit, plein, change
	Texte string
	Lien  string // préfixe du sous-réseau concerné ("" : aucun)
}

// ARegarder : conflits, sous-réseaux presque pleins, appareils qui ont
// changé d'adresse dans les 7 derniers jours (20 lignes au plus).
func (d *Donnees) ARegarder() []Signal {
	rs, as, reg, t := d.reseaux, d.adresses, d.reg, d.t
	reseauDe := func(ip netip.Addr) string { // le plus petit, s'ils sont imbriqués
		if r, ok := d.ReseauDe(ip); ok {
			return r.Prefixe.String()
		}
		return ""
	}
	var out []Signal
	vuConflit := map[netip.Addr]bool{}
	for _, a := range as {
		if a.Conflit && !vuConflit[a.IP] {
			vuConflit[a.IP] = true
			out = append(out, Signal{"conflit", a.IP.String() + " vue avec plusieurs MAC à moins d'une heure d'écart", reseauDe(a.IP)})
		}
	}
	for _, r := range rs {
		if r.Plein {
			out = append(out, Signal{"plein", r.Prefixe.String() + " : " + strconv.Itoa(r.Pct) + " % utilisé (seuil " + strconv.Itoa(reg.PleinPct) + " %)", r.Prefixe.String()})
		}
	}
	// Même MAC, plusieurs adresses du même genre (IPv4 / IPv6) vues dans
	// les 7 jours : l'appareil a changé d'adresse, mais seulement si
	// l'ancienne n'était plus vue quand la nouvelle est apparue. Deux
	// adresses vues en même temps (interfaces VLAN d'une même carte, qui
	// partagent sa MAC : retour du 08/12, serveurs DHCP sur deux VLAN) ne
	// sont pas un changement.
	type mv struct {
		mac string
		v4  bool
	}
	parMAC := map[mv][]Adresse{}
	for _, a := range as {
		if a.MAC != "" && t.Sub(a.Derniere) < 7*24*time.Hour {
			k := mv{a.MAC, a.IP.Is4()}
			parMAC[k] = append(parMAC[k], a)
		}
	}
	var changes []Signal
	for _, l := range parMAC {
		if len(l) < 2 {
			continue
		}
		sort.Slice(l, func(i, j int) bool { return l[i].Derniere.Before(l[j].Derniere) })
		avant, apres := l[len(l)-2], l[len(l)-1]
		// Changement : l'ancienne n'est plus vue, et les deux n'ont été vues
		// ensemble qu'un court moment (le temps de la fenêtre de relevé).
		if t.Sub(avant.Derniere) <= ensemble || avant.Derniere.After(apres.Premiere.Add(ensemble)) {
			continue // vues en même temps : deux adresses, pas un changement
		}
		nom := apres.Machine
		if nom == "" {
			nom = apres.Nom
		}
		if nom == "" {
			nom = apres.MAC
		}
		changes = append(changes, Signal{"change", nom + " : " + avant.IP.String() + " → " + apres.IP.String(), reseauDe(apres.IP)})
	}
	sort.Slice(changes, func(i, j int) bool { return changes[i].Texte < changes[j].Texte })
	out = append(out, changes...)
	if len(out) > 20 {
		out = out[:20]
	}
	return out
}

// Chercher : adresses dont l'IP, la MAC, le nom, la machine ou la note
// contient q (200 au plus).
func (d *Donnees) Chercher(q string) []Adresse {
	q = strings.ToLower(strings.TrimSpace(q))
	if q == "" {
		return nil
	}
	var out []Adresse
	for _, a := range d.adresses {
		if strings.Contains(a.IP.String(), q) || strings.Contains(a.MAC, q) || strings.Contains(strings.ToLower(a.Nom), q) ||
			strings.Contains(strings.ToLower(a.Machine), q) || strings.Contains(strings.ToLower(a.Note), q) {
			out = append(out, a)
			if len(out) >= ParPage {
				break
			}
		}
	}
	return out
}

// --- Notes -----------------------------------------------------------------------------

// NoteMax : longueur d'une note (caractères).
const NoteMax = 200

// NomMax : longueur d'un nom saisi à la main (comme les noms des sources).
const NomMax = 64

// CleNote : « a:<adresse> » ou « r:<préfixe> », forme canonique ; erreur si
// le texte n'est ni une adresse ni un préfixe.
func CleNote(genre, valeur string) (string, error) {
	switch genre {
	case "a":
		a, err := netip.ParseAddr(strings.TrimSpace(valeur))
		if err != nil || a.Zone() != "" {
			return "", errors.New("adresse IP attendue")
		}
		return "a:" + a.Unmap().String(), nil
	case "r":
		p, err := netip.ParsePrefix(strings.TrimSpace(valeur))
		if err != nil || p != p.Masked() {
			return "", errors.New("sous-réseau attendu (ex. 192.168.10.0/24)")
		}
		return "r:" + p.String(), nil
	case "n": // nom saisi à la main pour une adresse (SPEC § 164)
		a, err := netip.ParseAddr(strings.TrimSpace(valeur))
		if err != nil || a.Zone() != "" {
			return "", errors.New("adresse IP attendue")
		}
		return "n:" + a.Unmap().String(), nil
	}
	return "", errors.New("note : genre inconnu")
}

// NettoyerNote : texte d'une note, sur une ligne, borné ; erreur s'il est
// trop long ou contient des caractères de contrôle.
func NettoyerNote(s string) (string, error) {
	s = strings.TrimSpace(s)
	if !utf8.ValidString(s) || utf8.RuneCountInString(s) > NoteMax {
		return "", errors.New("note : 200 caractères au plus")
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return "", errors.New("note : une seule ligne, sans caractère de contrôle")
		}
	}
	return s, nil
}

// LireNote : texte actuel d'une note ("" si aucune).
func LireNote(ctx context.Context, db *sql.DB, cle string) string {
	var n string
	_ = db.QueryRowContext(ctx, `SELECT note FROM ipam_notes WHERE cle = ?`, cle).Scan(&n)
	return n
}

// Execer : transaction ou base.
type Execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// EcrireNote : enregistre (ou efface, si vide) une note. L'audit est écrit
// par l'appelant dans la même transaction.
func EcrireNote(ctx context.Context, x Execer, cle, note, qui string, t time.Time) error {
	if note == "" {
		_, err := x.ExecContext(ctx, `DELETE FROM ipam_notes WHERE cle = ?`, cle)
		return err
	}
	_, err := x.ExecContext(ctx, `INSERT INTO ipam_notes(cle, note, par, le) VALUES (?, ?, ?, ?)
		ON CONFLICT(cle) DO UPDATE SET note = excluded.note, par = excluded.par, le = excluded.le`, cle, note, qui, t.Unix())
	return err
}
