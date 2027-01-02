// SPDX-License-Identifier: GPL-3.0-or-later

package ipam

import (
	"context"
	"database/sql"
	"errors"
	"net/netip"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
)

// Étape 2 (SPEC § 163) : voisins ARP / NDP, Leazone (DHCP), scan ping,
// alerte « appareil inconnu ».

// Fenêtres de lecture : une série vue dans ce délai compte comme présente.
const (
	fenetreVoisins = "15m" // envoyés toutes les 5 min, comme les adresses
	fenetreLeazone = "35m" // relevé toutes les 1 à 30 min
)

// interfacesVirtuelles : ponts et liens des conteneurs et des VM locales
// (Docker, Podman, LXC, LXD, Incus, libvirt, Kubernetes). Leurs adresses et
// leurs voisins sont internes à la machine (réseau de ses conteneurs), pas
// le réseau local : on les ignore dès la requête (moins de séries lues).
// Les ponts Proxmox (vmbr*) ne sont pas dedans : ils portent l'adresse de
// l'hôte sur le vrai réseau.
const interfacesVirtuelles = `docker.*|br-.*|veth.*|cni.*|virbr.*|lxcbr.*|lxdbr.*|incusbr.*|podman.*|cali.*|flannel.*`

// lireVoisins : voisins vus par les agents et les collecteurs
// (mirador_voisin_info). Pas de nom ni de machine : un voisin qui est une
// machine du parc est complété par la source « agents » (même adresse et
// même MAC).
func (s *Suivi) lireVoisins(ctx context.Context, t time.Time) ([]vue, error) {
	ech, err := s.lire(ctx, `max by (instance, site, adresse, mac) (last_over_time(mirador_voisin_info{interface!~"`+interfacesVirtuelles+`"}[`+fenetreVoisins+`]))`, t)
	if err != nil {
		return nil, err
	}
	// Un voisin est vu par plusieurs machines : une seule ligne, avec les
	// machines qui l'ont vu, dans l'ordre des noms.
	slices.SortFunc(ech, func(a, b alertes.Echantillon) int {
		return strings.Compare(a.Etiquettes.Get("instance"), b.Etiquettes.Get("instance"))
	})
	type cle struct {
		ip        netip.Addr
		mac, site string
	}
	vus := map[cle]int{} // indice dans out
	var out []vue
	for _, e := range ech {
		et := e.Etiquettes.Get
		ip, err := netip.ParseAddr(et("adresse"))
		mac := macValide(et("mac"))
		if err != nil || mac == "" || !adresseUtile(ip) {
			continue
		}
		k := cle{ip.Unmap(), mac, et("site")}
		if i, ok := vus[k]; ok {
			out[i].origines = append(out[i].origines, et("instance"))
			continue
		}
		vus[k] = len(out)
		out = append(out, vue{ip: k.ip, mac: mac, site: k.site, source: SourceVoisin, origines: []string{et("instance")}})
	}
	return out, nil
}

// lireLeazone : baux (adresse, MAC, nom d'hôte) et étendues (sous-réseau,
// nom, VLAN, plage DHCP) lus par le collecteur.
func (s *Suivi) lireLeazone(ctx context.Context, t time.Time) ([]vue, []reseauTrouve, error) {
	baux, err := s.lire(ctx, `max by (adresse, mac, nom) (last_over_time(mirador_dhcp_bail_info[`+fenetreLeazone+`]))`, t)
	if err != nil {
		return nil, nil, err
	}
	var vues []vue
	for _, e := range baux {
		et := e.Etiquettes.Get
		ip, err := netip.ParseAddr(et("adresse"))
		if err != nil || !adresseUtile(ip) {
			continue
		}
		vues = append(vues, vue{ip: ip.Unmap(), mac: macValide(et("mac")), nom: borne(et("nom"), 64), source: SourceDHCP, genre: genreBail})
	}
	ets, err := s.lire(ctx, `max by (reseau, nom, vlan, debut, fin) (last_over_time(mirador_dhcp_etendue_info[`+fenetreLeazone+`]))`, t)
	if err != nil {
		return vues, nil, err
	}
	var etendues []reseauTrouve
	for _, e := range ets {
		et := e.Etiquettes.Get
		p, err := netip.ParsePrefix(et("reseau"))
		if err != nil || p != p.Masked() || !ReseauGarde(p) {
			continue
		}
		r := reseauTrouve{p: p, nom: borne(et("nom"), 80), etendue: true}
		if v, err := strconv.Atoi(et("vlan")); err == nil && v >= 1 && v <= 4094 {
			r.vlan = v
		}
		// Plage DHCP : deux adresses du sous-réseau, dans l'ordre.
		d, errD := netip.ParseAddr(et("debut"))
		f, errF := netip.ParseAddr(et("fin"))
		if errD == nil && errF == nil && p.Contains(d.Unmap()) && p.Contains(f.Unmap()) && d.Compare(f) <= 0 {
			r.dhcpDebut, r.dhcpFin = d.Unmap().String(), f.Unmap().String()
		}
		if r.nom == "" {
			r.nom = p.String()
		}
		etendues = append(etendues, r)
	}
	return vues, etendues, nil
}

// lirePing : adresses qui ont répondu au dernier scan ping (fenêtre : un
// intervalle de scan, plus 15 min).
func (s *Suivi) lirePing(ctx context.Context, t time.Time, heures int) ([]vue, error) {
	fen := strconv.Itoa(heures*60+15) + "m"
	ech, err := s.lire(ctx, `max by (adresse) (last_over_time(mirador_ipam_ping_vu[`+fen+`]))`, t)
	if err != nil {
		return nil, err
	}
	var out []vue
	for _, e := range ech {
		ip, err := netip.ParseAddr(e.Etiquettes.Get("adresse"))
		if err != nil || !ip.Unmap().Is4() || !adresseUtile(ip) {
			continue
		}
		out = append(out, vue{ip: ip.Unmap(), source: SourcePing})
	}
	return out, nil
}

// adresseUtile : ni boucle locale, ni lien local, ni multidiffusion, ni
// adresse non spécifiée.
func adresseUtile(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip.IsValid() && !ip.IsLoopback() && !ip.IsLinkLocalUnicast() && !ip.IsMulticast() && !ip.IsUnspecified()
}

// avecEtendues : sous-réseaux des agents complétés par les étendues
// Leazone (même préfixe : nom, VLAN et plage de l'étendue ; site des
// agents gardé). Une étendue sans agent dedans devient un sous-réseau.
func avecEtendues(reseaux, etendues []reseauTrouve) []reseauTrouve {
	if len(etendues) == 0 {
		return reseaux
	}
	par := map[netip.Prefix]int{}
	for i, r := range reseaux {
		par[r.p] = i
	}
	for _, e := range etendues {
		if i, ok := par[e.p]; ok {
			trouve := reseaux[i]
			reseaux[i] = e
			reseaux[i].site, reseaux[i].sites, reseaux[i].origine = trouve.site, trouve.sites, trouve.origine
			continue
		}
		par[e.p] = len(reseaux)
		reseaux = append(reseaux, e)
	}
	sort.Slice(reseaux, func(i, j int) bool { return reseaux[i].p.String() < reseaux[j].p.String() })
	return reseaux
}

// lireVLANsLeazone : réseaux des VLAN du serveur Leazone (numéro, nom),
// même sans étendue DHCP (SPEC § 166). Mêmes tailles qu'un sous-réseau
// trouvé (ReseauGarde).
func (s *Suivi) lireVLANsLeazone(ctx context.Context, t time.Time) ([]reseauTrouve, error) {
	ech, err := s.lire(ctx, `max by (reseau, nom, vlan) (last_over_time(mirador_dhcp_vlan_info[`+fenetreLeazone+`]))`, t)
	if err != nil {
		return nil, err
	}
	var out []reseauTrouve
	for _, e := range ech {
		et := e.Etiquettes.Get
		p, err := netip.ParsePrefix(et("reseau"))
		if err != nil || p != p.Masked() || !ReseauGarde(p) {
			continue
		}
		v, err := strconv.Atoi(et("vlan"))
		if err != nil || v < 1 || v > 4094 {
			continue
		}
		out = append(out, reseauTrouve{p: p, nom: borne(et("nom"), 80), vlan: v, vlanLeazone: true})
	}
	return out, nil
}

// avecVLANs : sous-réseaux complétés par les VLAN de Leazone (SPEC § 166).
// Une étendue passe devant (nom, plage) ; elle prend seulement le numéro
// de VLAN si elle n'en a pas. Sinon : numéro de VLAN, et nom du VLAN s'il
// en a un (sans nom : celui trouvé est gardé, ex. « vlan40 de dhcp-2 »).
// Un VLAN sans agent dedans devient un sous-réseau (« VLAN 40 » s'il n'a
// pas de nom).
func avecVLANs(reseaux, vlans []reseauTrouve) []reseauTrouve {
	if len(vlans) == 0 {
		return reseaux
	}
	par := map[netip.Prefix]int{}
	for i, r := range reseaux {
		par[r.p] = i
	}
	for _, v := range vlans {
		i, ok := par[v.p]
		switch {
		case !ok:
			if v.nom == "" {
				v.nom = "VLAN " + strconv.Itoa(v.vlan)
			}
			par[v.p] = len(reseaux)
			reseaux = append(reseaux, v)
		case reseaux[i].etendue:
			if reseaux[i].vlan == 0 {
				reseaux[i].vlan, reseaux[i].vlanLeazone = v.vlan, true
			}
		default:
			reseaux[i].vlan, reseaux[i].vlanLeazone = v.vlan, true
			if v.nom != "" {
				reseaux[i].nom = v.nom
			}
		}
	}
	sort.Slice(reseaux, func(i, j int) bool { return reseaux[i].p.String() < reseaux[j].p.String() })
	return reseaux
}

// prefixesConnus : sous-réseaux de ce tour et ceux déjà en base.
func prefixesConnus(ctx context.Context, db *sql.DB, reseaux []reseauTrouve) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, r := range reseaux {
		out = append(out, r.p)
	}
	rows, err := db.QueryContext(ctx, `SELECT prefixe FROM ipam_reseaux`)
	if err != nil {
		return nil, err
	}
	defer rows.Close() //nolint:errcheck // lecture seule
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		if p, err := netip.ParsePrefix(s); err == nil {
			out = append(out, p)
		}
	}
	return out, rows.Err()
}

// trierVues : voisins, baux et ping gardés seulement s'ils sont privés ou
// dans un sous-réseau connu (un VPS voit la passerelle publique de son
// hébergeur : ce n'est pas une adresse du parc). Les vues avec MAC passent
// d'abord : une vue sans MAC (ping) complète alors la ligne de la même
// adresse au lieu d'en créer une.
func trierVues(vues []vue, connus []netip.Prefix) []vue {
	dedans := func(ip netip.Addr) bool {
		for _, p := range connus {
			if p.Contains(ip) {
				return true
			}
		}
		return false
	}
	out := vues[:0]
	for _, v := range vues {
		if v.source&(SourceVoisin|SourceDHCP|SourcePing) != 0 && !privee(v.ip) && !dedans(v.ip) {
			continue
		}
		out = append(out, v)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].mac != "" && out[j].mac == "" })
	return out
}

// --- Alerte « appareil inconnu » ---------------------------------------------------

// presenceInconnu : un appareil inconnu est signalé après ce délai de
// présence (pas un appareil de passage).
const presenceInconnu = 10 * time.Minute

// inconnusMax : adresses citées au plus dans une notification.
const inconnusMax = 10

type inconnu struct{ adresse, mac string }

// nouveauxInconnus : adresses inconnues (ni machine, ni nom trouvé ou
// saisi, ni note) vues
// à ce tour, présentes depuis 10 min, pas encore signalées ; marquées
// signalées dans la même transaction (une seule notification chacune).
func nouveauxInconnus(ctx context.Context, tx *sql.Tx, t time.Time) ([]inconnu, error) {
	ts := t.Unix()
	rows, err := tx.QueryContext(ctx, `SELECT a.octets, a.adresse, a.mac FROM ipam_adresses a
		LEFT JOIN ipam_notes n ON n.cle = 'a:' || a.adresse
		LEFT JOIN ipam_notes s ON s.cle = 'n:' || a.adresse
		WHERE a.machine = '' AND a.nom = '' AND n.note IS NULL AND s.note IS NULL AND a.alerte_le = 0
			AND a.premiere <= ? AND a.derniere = ?
		ORDER BY a.octets`, t.Add(-presenceInconnu).Unix(), ts)
	if err != nil {
		return nil, err
	}
	type cle struct {
		o   string
		mac string
	}
	var out []inconnu
	var cles []cle
	for rows.Next() {
		var o []byte
		var x inconnu
		if err := rows.Scan(&o, &x.adresse, &x.mac); err != nil {
			_ = rows.Close()
			return nil, err
		}
		out = append(out, x)
		cles = append(cles, cle{string(o), x.mac})
	}
	// rows.Err : une lecture coupée ne doit pas passer pour une liste
	// complète (revue du 16/12, SPEC § 230.3).
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	for _, c := range cles {
		if _, err := tx.ExecContext(ctx, `UPDATE ipam_adresses SET alerte_le = ? WHERE octets = ? AND mac = ?`, ts, []byte(c.o), c.mac); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// MarquerInconnusSignales : à l'activation de l'alerte, les appareils déjà
// inconnus ne sont pas signalés (pas de rafale) : seuls les nouveaux le
// seront.
func MarquerInconnusSignales(ctx context.Context, x Execer, t time.Time) error {
	_, err := x.ExecContext(ctx, `UPDATE ipam_adresses SET alerte_le = ? WHERE alerte_le = 0`, t.Unix())
	return err
}

// alerter : une notification pour les nouveaux inconnus de ce tour (10
// adresses citées au plus), dans la langue des messages.
func (s *Suivi) alerter(ctx context.Context, inconnus []inconnu) {
	l := i18n.Langue("")
	if s.Langue != nil {
		l = s.Langue(ctx)
	}
	var lignes []string
	for i, x := range inconnus {
		if i == inconnusMax {
			lignes = append(lignes, i18n.Tf(l, "… et %d autre(s)", len(inconnus)-inconnusMax))
			break
		}
		if x.mac != "" {
			lignes = append(lignes, "• "+x.adresse+" ("+x.mac+")")
		} else {
			lignes = append(lignes, "• "+x.adresse)
		}
	}
	titre := i18n.T(l, "🔎 Appareil inconnu sur le réseau (IPAM) :")
	if len(inconnus) > 1 {
		titre = i18n.Tf(l, "🔎 %d appareils inconnus sur le réseau (IPAM) :", len(inconnus))
	}
	texte := titre + "\n" + strings.Join(lignes, "\n") + "\n" + i18n.T(l, "Ni machine du parc, ni nom connu, présent depuis 10 min. Une note sur l'adresse le rend connu.")
	if !s.Signaler(ctx, "ipam-inconnu", texte) && s.Journal != nil {
		s.Journal.Warn("adresses IP : alerte « appareil inconnu » pas encore envoyée (gardée en file d'attente)", "adresses", len(inconnus))
	}
}

// --- Priorité des noms (SPEC § 164) -------------------------------------------------

// Origine d'un nom trouvé.
const (
	genreAucun = iota
	genreHote  // nom d'hôte vu par UniFi (le client n'a pas d'alias)
	genreBail  // nom d'hôte du bail DHCP (Leazone)
	genreAlias // alias saisi dans le contrôleur UniFi, ou nom d'un appareil UniFi
)

// rangNom : plus grand = gardé. Le nom d'hôte vu par UniFi passe toujours
// après le bail DHCP (il vient en général du même client, par un détour).
func rangNom(genre int, priorite string) int {
	switch {
	case genre == genreAlias && priorite == PrioriteDHCP:
		return 2
	case genre == genreBail && priorite == PrioriteDHCP:
		return 3
	case genre == genreAlias:
		return 3
	case genre == genreBail:
		return 2
	case genre == genreHote:
		return 1
	}
	return 0
}

// choisirNoms : pour chaque adresse et MAC, toutes les vues du tour
// prennent le meilleur nom trouvé (rangNom). Sans cela, le dernier nom
// écrit gagnerait (ordre de lecture des sources). À égalité, le premier
// lu est gardé. Une carte passagère, rien de gardé entre deux tours.
func choisirNoms(vues []vue, priorite string) {
	type cle struct {
		ip  netip.Addr
		mac string
	}
	meilleur := map[cle]int{} // indice de la vue au meilleur nom
	for i, v := range vues {
		if v.nom == "" || v.mac == "" {
			continue
		}
		k := cle{v.ip, v.mac}
		if j, ok := meilleur[k]; !ok || rangNom(v.genre, priorite) > rangNom(vues[j].genre, priorite) {
			meilleur[k] = i
		}
	}
	for i := range vues {
		if j, ok := meilleur[cle{vues[i].ip, vues[i].mac}]; ok {
			vues[i].nom = vues[j].nom
		}
	}
}
