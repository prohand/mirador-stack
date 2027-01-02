// SPDX-License-Identifier: GPL-3.0-or-later

package ipam

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"net"
	"net/netip"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/charge"
	"mirador-stack/internal/server/heuresure"
)

// Rythme : un tour toutes les 5 minutes (les agents relisent leurs adresses
// toutes les 5 minutes).
const Rythme = 5 * time.Minute

// fenetre : une série vue dans ce délai compte comme présente.
const fenetre = "15m"

// Lecteur : requêtes instantanées sur les métriques.
type Lecteur interface {
	Instant(ctx context.Context, expr string, t time.Time) ([]alertes.Echantillon, error)
}

// Suivi : tour de fond qui range les adresses vues.
type Suivi struct {
	DB      *sql.DB
	Lecteur Lecteur
	Journal *slog.Logger
	// Signaler : envoie l'alerte « appareil inconnu » (canal habituel,
	// gravité avertissement) ; nil : pas d'alerte. Langue : langue des
	// messages (Réglages › Interface).
	Signaler func(ctx context.Context, groupe, texte string) bool
	Langue   func(ctx context.Context) i18n.Langue
}

// Boucle : un tour toutes les 5 minutes jusqu'à l'arrêt (le premier une
// minute après le démarrage, le temps que les agents envoient).
func (s *Suivi) Boucle(ctx context.Context) {
	if s.Journal == nil {
		s.Journal = slog.New(slog.DiscardHandler)
	}
	minuterie := time.NewTimer(time.Minute)
	defer minuterie.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-minuterie.C:
			if err := s.Tour(ctx, heuresure.Maintenant()); err != nil {
				s.Journal.Warn("adresses IP", "erreur", err)
			}
			minuterie.Reset(Rythme)
		}
	}
}

// Etat : résultat du dernier tour, montré dans la page (bloc « Sources »).
type Etat struct {
	Le      int64 `json:"le"`
	Agents  int   `json:"agents"`   // machines qui ont envoyé des adresses
	AvecMAC int   `json:"avec_mac"` // dont avec préfixe et MAC (agent à jour)
	UniFi   int   `json:"unifi"`    // appareils UniFi (bornes, switchs, passerelles)
	// ClientsUniFi : clients UniFi avec une IP (téléphones, PC… ; 0.6.51).
	ClientsUniFi int `json:"clients_unifi"`
	// ConnusUniFi : clients connus d'UniFi avec un nom saisi, connectés ou
	// non (SPEC § 187 ; collecteur 0.7.12).
	ConnusUniFi int    `json:"connus_unifi,omitempty"`
	Voisins     int    `json:"voisins"`  // voisins ARP / NDP (étape 2)
	Etendues    int    `json:"etendues"` // étendues Leazone
	VLANs       int    `json:"vlans"`    // réseaux des VLAN Leazone (SPEC § 166)
	Baux        int    `json:"baux"`     // baux Leazone
	Ping        int    `json:"ping"`     // adresses qui répondent au ping
	Erreur      string `json:"erreur,omitempty"`
	Plafond     bool   `json:"plafond,omitempty"` // limite d'adresses atteinte
	Adresses    int    `json:"adresses"`
}

// LireEtat : état du dernier tour (vide s'il n'y en a pas encore eu).
func LireEtat(ctx context.Context, db *sql.DB) Etat {
	var s string
	var e Etat
	if db.QueryRowContext(ctx, `SELECT valeur FROM reglages WHERE cle = ?`, cleEtat).Scan(&s) == nil {
		_ = json.Unmarshal([]byte(s), &e)
	}
	return e
}

// vue : une adresse vue pendant ce tour.
type vue struct {
	ip                netip.Addr
	bits              int // 0 = préfixe inconnu
	mac, nom, machine string
	iface, site       string
	source            int
	genre             int // origine du nom (genreAlias…), pour choisirNoms
	// origines : machines qui ont vu l'adresse (voisins). Voir partOrigine.
	origines []string
}

// quiVoit : origine rangée avec une adresse nouvelle : une machine qui l'a
// vue et n'a pas encore pris sa part, sinon la source (« s:4 »).
func (v *vue) quiVoit(nb map[string]int, part int) string {
	for _, o := range v.origines {
		if nb[o] < part {
			return o
		}
	}
	switch {
	case len(v.origines) > 0:
		return v.origines[0]
	case v.machine != "":
		return v.machine
	}
	return "s:" + strconv.Itoa(v.source)
}

// partOrigine : part des plafonds qu'une même origine peut prendre avec de
// nouvelles lignes (SPEC § 318) : 80 % des adresses, la moitié des
// sous-réseaux. Une machine ne remplit donc pas la table toute seule.
func partOrigine(l Limites) Limites {
	return Limites{Adresses: l.Adresses * 4 / 5, Reseaux: l.Reseaux / 2}
}

// parOrigine : nombre de lignes de chaque origine.
func parOrigine(ctx context.Context, db *sql.DB, table string) (map[string]int, error) {
	rows, err := db.QueryContext(ctx, `SELECT origine, COUNT(*) FROM `+table+` GROUP BY origine`) // #nosec G202 -- nom écrit dans le code
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var o string
		var n int
		if err := rows.Scan(&o, &n); err != nil {
			return nil, err
		}
		out[o] = n
	}
	return out, rows.Err()
}

// Tour : lit les sources, range les adresses et les sous-réseaux, efface
// l'ancien. Rien si l'IPAM est désactivé.
func (s *Suivi) Tour(ctx context.Context, t time.Time) error {
	reg, err := Lire(ctx, s.DB)
	if err != nil || !reg.Actif {
		return err
	}
	defer charge.Noter(charge.Fond, time.Now())
	etat := Etat{Le: t.Unix()}
	sites, err := sitesMachines(ctx, s.DB)
	if err != nil {
		return err
	}
	var vues []vue
	var erreurs []string
	if reg.Agents {
		v, nb, avecMAC, err := s.lireAgents(ctx, t, sites)
		vues, etat.Agents, etat.AvecMAC = append(vues, v...), nb, avecMAC
		if err != nil {
			erreurs = append(erreurs, "agents : "+err.Error())
		}
	}
	var connusUniFi map[string]string
	if reg.UniFi {
		v, clients, connus, err := s.lireUniFi(ctx, t)
		vues, etat.UniFi, etat.ClientsUniFi = append(vues, v...), len(v)-clients, clients
		connusUniFi, etat.ConnusUniFi = connus, len(connus)
		if err != nil {
			erreurs = append(erreurs, "UniFi : "+err.Error())
		}
	}
	if reg.Voisins {
		v, err := s.lireVoisins(ctx, t)
		vues, etat.Voisins = append(vues, v...), len(v)
		if err != nil {
			erreurs = append(erreurs, "voisins : "+err.Error())
		}
	}
	var etendues, vlans []reseauTrouve
	if reg.Leazone {
		v, e, err := s.lireLeazone(ctx, t)
		vues, etendues, etat.Baux, etat.Etendues = append(vues, v...), e, len(v), len(e)
		if err != nil {
			erreurs = append(erreurs, "Leazone : "+err.Error())
		}
		if vlans, err = s.lireVLANsLeazone(ctx, t); err != nil {
			erreurs = append(erreurs, "Leazone (VLAN) : "+err.Error())
		}
		etat.VLANs = len(vlans)
	}
	if reg.Ping {
		v, err := s.lirePing(ctx, t, reg.PingHeures)
		vues, etat.Ping = append(vues, v...), len(v)
		if err != nil {
			erreurs = append(erreurs, "ping : "+err.Error())
		}
	}
	etat.Erreur = strings.Join(erreurs, " ; ")
	var n int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM machines`).Scan(&n); err != nil {
		return err
	}
	lim := LimitesPour(n)
	var deja, dejaR int
	if err := s.DB.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM ipam_adresses), (SELECT COUNT(*) FROM ipam_reseaux)`).Scan(&deja, &dejaR); err != nil {
		return err
	}
	part := partOrigine(lim)
	nbA, errA := parOrigine(ctx, s.DB, "ipam_adresses")
	nbR, errR := parOrigine(ctx, s.DB, "ipam_reseaux")
	if err := errors.Join(errA, errR); err != nil {
		return err
	}
	reseaux := avecVLANs(avecEtendues(reseauxDe(vues), etendues), vlans)
	connus, err := prefixesConnus(ctx, s.DB, reseaux)
	if err != nil {
		return err
	}
	vues = trierVues(vues, connus)
	nommerParMAC(vues, connusUniFi)
	choisirNoms(vues, reg.NomsPriorite)
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // sans effet après Commit
	ts := t.Unix()
	for _, v := range vues {
		o := octets(v.ip)
		// Sans MAC (scan ping, agent ancien) : l'adresse déjà connue avec
		// une MAC (la plus récente) est marquée vue, sans ligne de plus.
		if v.mac == "" {
			res, err := tx.ExecContext(ctx, `UPDATE ipam_adresses SET derniere = ?, sources = sources | ?
				WHERE octets = ? AND mac = (SELECT mac FROM ipam_adresses WHERE octets = ? AND mac != '' ORDER BY derniere DESC LIMIT 1)`,
				t.Unix(), v.source, o, o)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n > 0 {
				continue
			}
		}
		// Existe déjà (mise à jour) ou place libre (ajout) ?
		var existe int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM ipam_adresses WHERE octets = ? AND mac = ?`, o, v.mac).Scan(&existe); err != nil {
			return err
		}
		qui := v.quiVoit(nbA, part.Adresses)
		if existe == 0 && (deja >= lim.Adresses || nbA[qui] >= part.Adresses) {
			etat.Plafond = true
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO ipam_adresses(octets, mac, adresse, nom, machine, interface, site, sources, premiere, derniere, origine)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(octets, mac) DO UPDATE SET adresse = excluded.adresse,
				nom = CASE WHEN excluded.nom != '' THEN excluded.nom ELSE ipam_adresses.nom END,
				machine = CASE WHEN excluded.machine != '' THEN excluded.machine ELSE ipam_adresses.machine END,
				interface = CASE WHEN excluded.interface != '' THEN excluded.interface ELSE ipam_adresses.interface END,
				site = CASE WHEN excluded.site != '' THEN excluded.site ELSE ipam_adresses.site END,
				sources = ipam_adresses.sources | excluded.sources, derniere = excluded.derniere`,
			o, v.mac, v.ip.String(), v.nom, v.machine, v.iface, v.site, v.source, ts, ts, qui); err != nil {
			return err
		}
		deja += 1 - existe
		nbA[qui] += 1 - existe
		// MAC connue maintenant : la ligne « MAC inconnue » de la même
		// adresse (agent d'avant la mise à jour) n'a plus lieu d'être.
		if v.mac != "" {
			if _, err := tx.ExecContext(ctx, `DELETE FROM ipam_adresses WHERE octets = ? AND mac = ''`, o); err != nil {
				return err
			}
		}
	}
	if err := nommerAnciennes(ctx, tx, connusUniFi); err != nil {
		return err
	}
	for _, r := range reseaux {
		d, f := bornes(r.p)
		existe := 1
		var ancien reseauRange
		if err := tx.QueryRowContext(ctx, `SELECT site, manuel, origine FROM ipam_reseaux WHERE prefixe = ?`, r.p.String()).
			Scan(&ancien.site, &ancien.manuel, &ancien.origine); errors.Is(err, sql.ErrNoRows) {
			existe = 0
		} else if err != nil {
			return err
		} else {
			r.site = ancien.choisirSite(r, sites)
		}
		// Dernier dixième : gardé pour les sous-réseaux créés à la main.
		if existe == 0 && (dejaR >= lim.Reseaux*9/10 || nbR[r.origine] >= part.Reseaux) {
			etat.Plafond = true
			continue
		}
		// Étendue Leazone : nom, VLAN et plage DHCP la remplacent. Sous-réseau
		// déjà nommé par une étendue mais pas lue ce tour-ci (Leazone
		// injoignable) : nom, VLAN et plage gardés.
		if _, err := tx.ExecContext(ctx, `INSERT INTO ipam_reseaux(prefixe, debut, fin, nom, site, vlan, dhcp_debut, dhcp_fin, premiere, derniere, origine)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(prefixe) DO UPDATE SET
				nom = CASE WHEN ? OR ipam_reseaux.dhcp_debut = '' THEN excluded.nom ELSE ipam_reseaux.nom END,
				vlan = CASE WHEN ? OR ? THEN excluded.vlan ELSE ipam_reseaux.vlan END,
				dhcp_debut = CASE WHEN ? THEN excluded.dhcp_debut ELSE ipam_reseaux.dhcp_debut END,
				dhcp_fin = CASE WHEN ? THEN excluded.dhcp_fin ELSE ipam_reseaux.dhcp_fin END,
				site = excluded.site,
				origine = CASE WHEN ipam_reseaux.origine = '' THEN excluded.origine ELSE ipam_reseaux.origine END,
				derniere = excluded.derniere`,
			r.p.String(), d, f, r.nom, r.site, r.vlan, r.dhcpDebut, r.dhcpFin, ts, ts, r.origine,
			r.etendue, r.etendue, r.vlanLeazone, r.etendue, r.etendue); err != nil {
			return err
		}
		dejaR += 1 - existe
		nbR[r.origine] += 1 - existe
	}
	if err := oublierVirtuels(ctx, tx, ts); err != nil {
		return err
	}
	// Ménage : ce qui n'a pas été vu depuis l'historique choisi.
	limite := t.Add(-time.Duration(reg.HistoriqueJours) * 24 * time.Hour).Unix()
	if _, err := tx.ExecContext(ctx, `DELETE FROM ipam_adresses WHERE derniere < ?`, limite); err != nil {
		return err
	}
	// Sous-réseau créé à la main (SPEC § 165) : gardé.
	if _, err := tx.ExecContext(ctx, `DELETE FROM ipam_reseaux WHERE derniere < ? AND manuel = 0`, limite); err != nil {
		return err
	}
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM ipam_adresses`).Scan(&etat.Adresses); err != nil {
		return err
	}
	var inconnus []inconnu
	if reg.AlerteInconnu && s.Signaler != nil {
		if inconnus, err = nouveauxInconnus(ctx, tx, t); err != nil {
			return err
		}
	}
	b, _ := json.Marshal(etat)
	if _, err := tx.ExecContext(ctx, `INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, ?, ?, 'mirador')
		ON CONFLICT(cle) DO UPDATE SET valeur = excluded.valeur, modifie_le = excluded.modifie_le`, cleEtat, string(b), ts); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	// Après Commit : l'envoi peut prendre du temps (base libérée).
	if len(inconnus) > 0 {
		s.alerter(ctx, inconnus)
	}
	return nil
}

// lire : requête instantanée.
func (s *Suivi) lire(ctx context.Context, expr string, t time.Time) ([]alertes.Echantillon, error) {
	if s.Lecteur == nil {
		return nil, errors.New("pas de lecteur de métriques")
	}
	return s.Lecteur.Instant(ctx, expr, t)
}

// lireAgents : adresses des interfaces des machines (mirador_adresse_info).
// nb : machines vues ; avecMAC : celles qui envoient préfixe et MAC.
func (s *Suivi) lireAgents(ctx context.Context, t time.Time, sites map[string]string) (out []vue, nb, avecMAC int, err error) {
	// Ponts internes (Docker, LXD…) ignorés : leur réseau n'existe que dans
	// la machine (sinon « lxdbr0 de z2m » apparaît comme un sous-réseau).
	ech, err := s.lire(ctx, `max by (instance, site, interface, adresse, prefixe, mac) (last_over_time(mirador_adresse_info{interface!~"`+interfacesVirtuelles+`"}[`+fenetre+`]))`, t)
	if err != nil {
		return nil, 0, 0, err
	}
	machines, completes := map[string]bool{}, map[string]bool{}
	for _, e := range ech {
		et := e.Etiquettes.Get
		ip, err := netip.ParseAddr(et("adresse"))
		inst := et("instance")
		if err != nil || inst == "" || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsUnspecified() || ip.IsMulticast() {
			continue
		}
		v := vue{ip: ip.Unmap(), machine: inst, iface: et("interface"), site: et("site"), source: SourceAgent, mac: macValide(et("mac"))}
		// Site : celui de la fiche, pas celui qu'annonce la machine (SPEC § 319).
		if st, ok := sites[inst]; ok {
			v.site = st
		}
		if b, err := strconv.Atoi(et("prefixe")); err == nil && b > 0 && b <= ip.BitLen() {
			v.bits = b
			completes[inst] = true
		}
		machines[inst] = true
		out = append(out, v)
	}
	return out, len(machines), len(completes), nil
}

// lireUniFi : appareils UniFi (bornes, switchs, passerelles) et clients
// connectés (téléphones, PC… ; série envoyée par le collecteur depuis la
// 0.6.51, SPEC § 163) : IP, MAC, nom.
// Rend aussi le nombre de clients gardés (les derniers de la liste), et les
// noms des clients connus d'UniFi par MAC, connectés ou non (SPEC § 187).
func (s *Suivi) lireUniFi(ctx context.Context, t time.Time) ([]vue, int, map[string]string, error) {
	ech, err := s.lire(ctx, `max by (name, ip, mac, site_name) (last_over_time(unpoller_device_info[`+fenetre+`]))`, t)
	if err != nil {
		return nil, 0, nil, err
	}
	clients, err := s.lire(ctx, `max by (name, alias, ip, mac, site_name) (last_over_time(mirador_unifi_client_info[`+fenetre+`]))`, t)
	if err != nil {
		return nil, 0, nil, err
	}
	connus, err := s.lireConnusUniFi(ctx, t)
	if err != nil {
		return nil, 0, nil, err
	}
	nbAppareils := len(ech)
	ech = append(ech, clients...)
	var out []vue
	nbClients := 0
	for i, e := range ech {
		et := e.Etiquettes.Get
		ip, err := netip.ParseAddr(et("ip"))
		if err != nil || ip.IsLoopback() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() {
			continue
		}
		// Nom d'un appareil UniFi (borne, switch) : donné dans le contrôleur,
		// comme un alias. Client : alias saisi, sauf « alias="false" » (nom
		// d'hôte vu par UniFi ; collecteur 0.6.52 et plus). Sans
		// l'étiquette (collecteur plus ancien) : compté comme alias.
		genre := genreAlias
		if i >= nbAppareils && et("alias") == "false" {
			genre = genreHote
		}
		out = append(out, vue{ip: ip.Unmap(), mac: macValide(et("mac")), nom: borne(et("name"), 64), site: et("site_name"), source: SourceUniFi, genre: genre})
		if i >= nbAppareils {
			nbClients++
		}
	}
	return out, nbClients, connus, nil
}

// maxConnusUniFi : noms de clients connus gardés au plus (comme le
// collecteur, par contrôleur ; large pour plusieurs contrôleurs).
const maxConnusUniFi = 10000

// lireConnusUniFi : nom saisi dans UniFi de chaque MAC connue du contrôleur,
// que l'appareil soit connecté ou non (série du collecteur 0.7.12 et plus,
// SPEC § 187). Une MAC à deux noms (deux sites) garde le premier par ordre
// alphabétique, pour un résultat stable.
func (s *Suivi) lireConnusUniFi(ctx context.Context, t time.Time) (map[string]string, error) {
	ech, err := s.lire(ctx, `max by (name, mac) (last_over_time(mirador_unifi_client_connu[`+fenetre+`]))`, t)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, e := range ech {
		mac, nom := macValide(e.Etiquettes.Get("mac")), borne(e.Etiquettes.Get("name"), 64)
		if mac == "" || nom == "" {
			continue
		}
		if prec, ok := out[mac]; ok && prec <= nom {
			continue
		}
		if _, ok := out[mac]; !ok && len(out) >= maxConnusUniFi {
			continue
		}
		out[mac] = nom
	}
	return out, nil
}

// nommerAnciennes : les adresses déjà rangées, sans nom, dont la MAC a un
// nom dans UniFi le prennent (SPEC § 187), même si elles n'ont pas été vues
// pendant ce tour (appareil hors ligne : l'aspirateur vu par ARP il y a
// deux jours). Une lecture des lignes sans nom, puis une mise à jour par
// clé primaire pour celles dont la MAC est connue : pas de recherche par MAC
// (la MAC n'a pas d'index à elle).
func nommerAnciennes(ctx context.Context, tx *sql.Tx, connus map[string]string) error {
	if len(connus) == 0 {
		return nil
	}
	type ligne struct {
		octets []byte
		mac    string
	}
	var aNommer []ligne
	rows, err := tx.QueryContext(ctx, `SELECT octets, mac FROM ipam_adresses WHERE nom = '' AND mac != ''`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var l ligne
		if err := rows.Scan(&l.octets, &l.mac); err != nil {
			_ = rows.Close()
			return err
		}
		if _, ok := connus[l.mac]; ok {
			aNommer = append(aNommer, l)
		}
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, l := range aNommer {
		if _, err := tx.ExecContext(ctx, `UPDATE ipam_adresses SET nom = ? WHERE octets = ? AND mac = ? AND nom = ''`,
			connus[l.mac], l.octets, l.mac); err != nil {
			return err
		}
	}
	return nil
}

// nommerParMAC : une adresse sans nom (vue par ARP, DHCP sans nom d'hôte,
// agent…) prend le nom saisi dans UniFi pour sa MAC (SPEC § 187). Compté
// comme un alias : choisirNoms le classe ensuite avec les autres noms de la
// même adresse, selon la priorité réglée.
func nommerParMAC(vues []vue, connus map[string]string) {
	for i := range vues {
		if vues[i].nom != "" || vues[i].mac == "" {
			continue
		}
		if nom, ok := connus[vues[i].mac]; ok {
			vues[i].nom, vues[i].genre = nom, genreAlias
		}
	}
}

// macValide : MAC en minuscules « aa:bb:cc:dd:ee:ff », ou "".
func macValide(m string) string {
	hw, err := net.ParseMAC(strings.TrimSpace(m))
	if err != nil || len(hw) != 6 {
		return ""
	}
	s := hw.String()
	if s == "00:00:00:00:00:00" {
		return ""
	}
	return s
}

// borne : texte coupé à n caractères.
func borne(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) > n {
		r = r[:n]
	}
	return string(r)
}

// reseauTrouve : un sous-réseau tiré des adresses des agents, ou une
// étendue DHCP de Leazone (etendue vrai : nom, VLAN et plage).
type reseauTrouve struct {
	p                  netip.Prefix
	nom, site          string
	vlan               int
	dhcpDebut, dhcpFin string
	etendue            bool
	// vlanLeazone : numéro de VLAN lu dans /vlans de Leazone (SPEC § 166) :
	// il remplace celui en base, comme celui d'une étendue.
	vlanLeazone bool
	origine     string         // machine qui l'a fait connaître (vide : Leazone)
	sites       map[string]int // sites des machines qui y sont, et leur nombre
}

// reseauRange : sous-réseau déjà en base.
type reseauRange struct {
	site, origine string
	manuel        bool
}

// choisirSite : le site décide quels collecteurs font le ping du sous-réseau.
// Celui d'un sous-réseau créé à la main ne change pas. Sinon, le site rangé
// est gardé tant qu'une machine de ce site est dans le sous-réseau, ou qu'une
// seule machine, qui ne l'a pas fait connaître, en annonce un autre (SPEC
// § 319). Site renommé ou retiré : le nouveau est pris.
func (a reseauRange) choisirSite(r reseauTrouve, sites map[string]string) string {
	switch {
	case a.manuel, r.site == "":
		return a.site
	case a.site == "" || a.site == r.site:
		return r.site
	case r.sites[a.site] > 0:
		return a.site
	}
	n := 0
	for _, x := range r.sites {
		n += x
	}
	if n < 2 && a.origine != "" && r.origine != a.origine {
		for _, s := range sites {
			if s == a.site {
				return a.site
			}
		}
	}
	return r.site
}

// plusFrequent : le site du plus grand nombre de machines (égalité : ordre
// des noms).
func plusFrequent(sites map[string]int) string {
	out := ""
	for _, s := range slices.Sorted(maps.Keys(sites)) {
		if sites[s] > sites[out] {
			out = s
		}
	}
	return out
}

// sitesMachines : site de chaque machine, d'après sa fiche.
func sitesMachines(ctx context.Context, db *sql.DB) (map[string]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT nom, site FROM machines`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var n, s string
		if err := rows.Scan(&n, &s); err != nil {
			return nil, err
		}
		out[n] = s
	}
	return out, rows.Err()
}

// reseauxDe : sous-réseaux des adresses des agents (avec préfixe). Privé :
// gardé. Public : gardé si deux machines au moins y sont, ou si l'une d'elles
// a aussi une adresse privée (machine du réseau local : son IPv6 publique
// est celle du LAN). Un VPS seul n'a que des adresses publiques : le réseau
// de son hébergeur n'est pas gardé. Pas de nom : l'ancien « <interface> de
// <machine> » faisait croire que le réseau appartenait à cette machine
// (« ens18 de ansible », demande du 13/12) ; le schéma et l'IPAM montrent
// alors le préfixe, et un nom vient d'une étendue DHCP ou d'une note.
func reseauxDe(vues []vue) []reseauTrouve {
	// Machine « du réseau local » pour ce préfixe (revue du 16/12, SPEC
	// § 230.3) : une IPv4 privée sur la MÊME interface, ou aucune IPv4
	// publique du tout (machine derrière la box). Avant, n'importe quelle
	// IPv4 privée comptait : un VPS avec un tunnel (wg0 en 10.x) faisait
	// garder le réseau public de son hébergeur. Les ponts Docker et LXD
	// sont déjà écartés à la lecture (interfacesVirtuelles).
	type cleIf struct{ machine, iface string }
	privees, publiques4 := map[cleIf]bool{}, map[string]bool{}
	for _, v := range vues {
		if v.source != SourceAgent || !v.ip.Unmap().Is4() {
			continue
		}
		if privee(v.ip) {
			privees[cleIf{v.machine, v.iface}] = true
		} else {
			publiques4[v.machine] = true
		}
	}
	avecPrivee := map[string]bool{}
	for c := range privees {
		avecPrivee[c.machine] = true
	}
	locale := func(v vue) bool {
		return privees[cleIf{v.machine, v.iface}] || (avecPrivee[v.machine] && !publiques4[v.machine])
	}
	type acc struct {
		machines map[string]bool
		sites    map[string]int // site → machines
		locale   bool           // une machine du réseau local y est (voir locale)
	}
	par := map[netip.Prefix]*acc{}
	for _, v := range vues {
		if v.source != SourceAgent || v.bits == 0 {
			continue
		}
		p, err := v.ip.Prefix(v.bits)
		if err != nil || !ReseauGarde(p) {
			continue
		}
		a := par[p]
		if a == nil {
			a = &acc{machines: map[string]bool{}, sites: map[string]int{}}
			par[p] = a
		}
		if !a.machines[v.machine] && v.site != "" {
			a.sites[v.site]++
		}
		a.machines[v.machine] = true
		a.locale = a.locale || locale(v)
	}
	var out []reseauTrouve
	for p, a := range par {
		if !privee(p.Addr()) && len(a.machines) < 2 && !a.locale {
			continue
		}
		// Origine : la seule machine, ou la première si plusieurs y sont.
		out = append(out, reseauTrouve{p: p, site: plusFrequent(a.sites), sites: a.sites, origine: slices.Min(slices.Collect(maps.Keys(a.machines)))})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].p.String() < out[j].p.String() })
	return out
}

// virtuelle : nom d'un pont interne (Docker, LXD…), voir interfacesVirtuelles.
var virtuelle = regexp.MustCompile(`^(?:` + interfacesVirtuelles + `)$`)

// oublierVirtuels : retire tout de suite ce qu'avaient enregistré les
// versions d'avant (adresses prises sur un pont interne, et sous-réseau
// nommé « lxdbr0 de z2m ») au lieu d'attendre la fin de l'historique.
// Seulement ce qui n'a pas été revu à ce tour, jamais un réseau créé à la
// main.
func oublierVirtuels(ctx context.Context, tx *sql.Tx, ts int64) error {
	rows, err := tx.QueryContext(ctx, `SELECT octets, mac, interface FROM ipam_adresses WHERE interface != '' AND derniere < ?`, ts)
	if err != nil {
		return err
	}
	type adr struct {
		o        []byte
		mac, ifc string
	}
	var vues []adr
	for rows.Next() {
		var a adr
		if err := rows.Scan(&a.o, &a.mac, &a.ifc); err != nil {
			_ = rows.Close() // erreur de lecture déjà rendue
			return err
		}
		vues = append(vues, a)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	for _, a := range vues {
		if !virtuelle.MatchString(a.ifc) {
			continue
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM ipam_adresses WHERE octets = ? AND mac = ?`, a.o, a.mac); err != nil {
			return err
		}
	}
	rows, err = tx.QueryContext(ctx, `SELECT prefixe, nom FROM ipam_reseaux WHERE manuel = 0 AND dhcp_debut = '' AND derniere < ?`, ts)
	if err != nil {
		return err
	}
	var prefixes []string
	for rows.Next() {
		var p, nom string
		if err := rows.Scan(&p, &nom); err != nil {
			_ = rows.Close() // erreur de lecture déjà rendue
			return err
		}
		if ifc, _, ok := strings.Cut(nom, " de "); ok && virtuelle.MatchString(ifc) {
			prefixes = append(prefixes, p)
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	for _, p := range prefixes {
		if _, err := tx.ExecContext(ctx, `DELETE FROM ipam_reseaux WHERE prefixe = ?`, p); err != nil {
			return err
		}
	}
	return nil
}
