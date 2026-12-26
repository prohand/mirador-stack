// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"encoding/csv"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
)

// Inventaire matériel et système (demande du 20/12, SPEC § 248.3) : ce que
// l'agent lit dans /sys/class/dmi/id, /etc/os-release et /proc/cpuinfo
// (séries node_dmi_info, node_os_info, node_cpu_info), plus le noyau, les
// cœurs et la mémoire déjà connus. Un bloc sur la page de la machine
// (onglet « Système ») et un onglet « Inventaire » sous Machines, avec un
// export CSV. Rien en base : tout est lu dans les métriques.

// inventaireMachine : une ligne de l'inventaire.
type inventaireMachine struct {
	Machine, Site                string
	Fabricant, Modele, Type      string
	CarteMere                    string
	BIOS, BIOSDate               string
	Processeur                   string
	Coeurs                       int
	Memoire                      string
	memoireOctets                float64
	Systeme, Noyau, Architecture string
	Horloge                      horlogeMachine // mise à l'heure (SPEC § 410 et 426)
	vu                           bool           // au moins une série d'inventaire reçue
}

// typesChassis : table SMBIOS des boîtiers, rangée en quelques familles.
var typesChassis = map[int]string{
	3: "Bureau", 4: "Bureau", 5: "Bureau", 6: "Bureau", 7: "Bureau", 13: "Bureau", 15: "Bureau", 16: "Bureau",
	24: "Bureau", 35: "Mini PC", 36: "Mini PC",
	8: "Portable", 9: "Portable", 10: "Portable", 14: "Portable", 30: "Tablette", 31: "Portable", 32: "Portable",
	17: "Serveur", 23: "Serveur en baie", 25: "Serveur", 28: "Lame", 29: "Lame",
	33: "Embarqué", 34: "Embarqué",
	1: "Autre", // machines virtuelles (QEMU, Proxmox) disent souvent « Other »
}

// nomMateriel : « fabricant modèle », sans répéter le fabricant quand le modèle
// commence déjà par lui (« HP » + « HP EliteDesk 800 » : « HP EliteDesk 800 »).
func nomMateriel(fabricant, modele string) string {
	f, m := strings.TrimSpace(fabricant), strings.TrimSpace(modele)
	if n := len(f); n > 0 && len(m) >= n && strings.EqualFold(m[:n], f) && (len(m) == n || m[n] == ' ') {
		return m
	}
	return strings.TrimSpace(f + " " + m)
}

// Materiel : fabricant et modèle, pour l'affichage (l'export CSV garde les deux colonnes).
func (i inventaireMachine) Materiel() string { return nomMateriel(i.Fabricant, i.Modele) }

// metriquesInventaire : séries lues pour l'inventaire.
const metriquesInventaire = `node_dmi_info|node_os_info|node_cpu_info|node_uname_info|node_memory_MemTotal_bytes|` + metriquesHorloge

// remplirInventaire : ajoute à inv ce que dit une série.
func remplirInventaire(inv *inventaireMachine, e alertes.Echantillon, l i18n.Langue) {
	et := e.Etiquettes
	switch et.Get("__name__") {
	case "node_dmi_info":
		inv.vu = true
		inv.Fabricant = et.Get("sys_vendor")
		inv.Modele = et.Get("product_name")
		if n, err := strconv.Atoi(et.Get("chassis_type")); err == nil && typesChassis[n] != "" {
			inv.Type = i18n.T(l, typesChassis[n])
		}
		inv.CarteMere = nomMateriel(et.Get("board_vendor"), et.Get("board_name"))
		if inv.CarteMere == inv.Fabricant { // fabricant seul : rien de plus que la ligne au-dessus
			inv.CarteMere = ""
		}
		inv.BIOS = strings.TrimSpace(et.Get("bios_vendor") + " " + et.Get("bios_version"))
		inv.BIOSDate = dateBIOS(et.Get("bios_date"))
	case "node_os_info":
		inv.vu = true
		inv.Systeme = et.Get("pretty_name")
		if inv.Systeme == "" {
			inv.Systeme = strings.TrimSpace(et.Get("name") + " " + et.Get("version_id"))
		}
	case "node_cpu_info":
		inv.vu = true
		inv.Processeur = et.Get("model_name")
		if inv.Processeur == "" {
			inv.Processeur = et.Get("vendor")
		}
	case "node_uname_info":
		inv.Noyau = strings.TrimSpace(et.Get("sysname") + " " + et.Get("release"))
		inv.Architecture = et.Get("machine")
		if et.Get("sysname") == "Windows" { // pas de node_os_info
			inv.Systeme = et.Get("version")
		}
	case "mirador_heure_synchronisee", "mirador_heure_source_info":
		inv.vu = true // Windows avant le § 432 : pas d'autre inventaire
		inv.Horloge.lire(e)
	case "mirador_machine_decalage_horloge_secondes":
		inv.Horloge.lire(e)
	case "node_memory_MemTotal_bytes":
		inv.memoireOctets = e.Valeur
		inv.Memoire = i18n.Valeur(l, tailleLisible(int64(e.Valeur)))
	}
}

// dateBIOS : « 12/06/2019 » (mois/jour/année, format SMBIOS) → « 2019-12-06 »,
// triable et sans ambiguïté ; autre forme : telle quelle.
func dateBIOS(s string) string {
	if t, err := time.Parse("01/02/2006", s); err == nil {
		return t.Format("2006-01-02")
	}
	return s
}

// inventaireDe : bloc de la page d'une machine, d'après les séries déjà
// lues pour la page ; nil si l'agent n'envoie pas d'inventaire (agent
// d'avant la 0.19, FreeBSD).
func inventaireDe(ech []alertes.Echantillon, coeurs int, l i18n.Langue) *inventaireMachine {
	inv := &inventaireMachine{Coeurs: coeurs}
	for _, e := range ech {
		remplirInventaire(inv, e, l)
	}
	if !inv.vu {
		return nil
	}
	return inv
}

// donneesInventaire : onglet « Inventaire » de la page Machines.
type donneesInventaire struct {
	Lignes      []inventaireMachine
	Recherche   string
	Muettes     map[string]int64 // muettes : dernière donnée (SPEC § 282)
	SansInfo    []string         // machines à agent sans inventaire (agent ancien, FreeBSD…)
	Heures      []filtreHeure    // « à l'heure », « arrêtée »… (SPEC § 426)
	Heure       string           // filtre choisi
	Modeles     int              // modèles différents
	Systemes    []compteTexte
	NbAvecInfos int
	// Garantie et fin de support (SPEC § 280) ; vides si le module est décoché.
	APrevoir  []*echeanceMachine
	Echeances map[string]*echeanceMachine
}

// compteTexte : une valeur et son nombre de machines.
type compteTexte struct {
	Texte string
	N     int
}

// inventaireParc : toutes les machines à agent approuvées du périmètre.
// Séries des 2 dernières heures (l'agent n'envoie une valeur inchangée que
// toutes les 2 min, une machine éteinte depuis peu reste listée).
func (c *Console) inventaireParc(ctx context.Context, t time.Time, l i18n.Langue) ([]inventaireMachine, []string) {
	ms, _ := c.machines(ctx)
	par := map[string]*inventaireMachine{}
	var agents []string
	for _, m := range ms {
		if m.Type == "agent" && m.Statut == "approuvee" && m.Version != "" {
			par[m.Nom] = &inventaireMachine{Machine: m.Nom, Site: m.Site}
			agents = append(agents, m.Nom)
		}
	}
	if len(par) == 0 {
		return nil, nil
	}
	if ech, err := c.instant(ctx, `last_over_time({__name__=~"`+metriquesInventaire+`"}[2h])`, t); err == nil {
		for _, e := range c.uneParMachine(ctx, ech, "2h:1m", t) {
			if inv := par[e.Etiquettes.Get("instance")]; inv != nil {
				remplirInventaire(inv, e, l)
			}
		}
	}
	// Muette depuis plus longtemps : ses dernières valeurs connues (7 jours,
	// SPEC § 282) ; avant, elle disparaissait de l'inventaire.
	var anciennes []machineMuette
	for _, m := range c.muettes(ctx, t) {
		if inv := par[m.Nom]; inv != nil && !inv.vu {
			anciennes = append(anciennes, m)
		}
	}
	for _, e := range c.uneParMachine(ctx, c.dernieresDe(ctx, anciennes, metriquesInventaire, t), "7d:5m", t) {
		if inv := par[e.Etiquettes.Get("instance")]; inv != nil {
			remplirInventaire(inv, e, l)
		}
	}
	if ech, err := c.instant(ctx, `count by (instance) (last_over_time(node_cpu_seconds_total{mode="idle"}[2h]))`, t); err == nil {
		for _, e := range ech {
			if inv := par[e.Etiquettes.Get("instance")]; inv != nil {
				inv.Coeurs = int(e.Valeur)
			}
		}
	}
	// Cœurs des mêmes machines muettes : une série par cœur.
	coeurs := map[string]int{}
	for _, e := range c.dernieresDe(ctx, anciennes, "node_cpu_seconds_total", t) {
		if e.Etiquettes.Get("mode") == "idle" {
			coeurs[e.Etiquettes.Get("instance")]++
		}
	}
	for nom, n := range coeurs {
		if inv := par[nom]; inv != nil && inv.Coeurs == 0 {
			inv.Coeurs = n
		}
	}
	var out []inventaireMachine
	var sans []string
	sort.Strings(agents)
	for _, nom := range agents {
		if inv := par[nom]; inv.vu {
			out = append(out, *inv)
		} else {
			sans = append(sans, nom)
		}
	}
	return out, sans
}

// pageInventaire : GET /inventory (?format=csv : tableur).
func (c *Console) pageInventaire(q *req) {
	lignes, sans := c.inventaireParc(q.r.Context(), q.t, q.l)
	d := donneesInventaire{Recherche: strings.TrimSpace(q.r.URL.Query().Get("q")), SansInfo: sans, NbAvecInfos: len(lignes),
		Echeances: c.echeances(q.r.Context(), q.l, "", q.t)}
	d.Muettes = map[string]int64{}
	for _, m := range c.muettes(q.r.Context(), q.t) {
		d.Muettes[m.Nom] = m.VuLe
	}
	d.APrevoir = echeancesAPrevoir(d.Echeances, (*echeanceMachine).aPrevoir)
	if len(d.Recherche) > 63 {
		d.Recherche = d.Recherche[:63]
	}
	if d.Recherche != "" {
		r := strings.ToLower(d.Recherche)
		garde := lignes[:0]
		for _, x := range lignes {
			if strings.Contains(strings.ToLower(strings.Join([]string{x.Machine, x.Site, x.Fabricant, x.Modele, x.Processeur,
				x.Systeme, x.Noyau, x.BIOS, x.CarteMere, x.Horloge.Serveur, x.Horloge.Service}, " ")), r) {
				garde = append(garde, x)
			}
		}
		lignes = garde
	}
	lignes, d.Heures, d.Heure = filtrerHeure(lignes, d.Recherche, q.r.URL.Query().Get("heure"))
	d.Lignes = lignes
	modeles, systemes := map[string]bool{}, map[string]int{}
	for _, x := range lignes {
		if x.Modele != "" {
			modeles[x.Fabricant+" "+x.Modele] = true
		}
		if x.Systeme != "" {
			systemes[x.Systeme]++
		}
	}
	d.Modeles = len(modeles)
	for s, n := range systemes {
		d.Systemes = append(d.Systemes, compteTexte{s, n})
	}
	sort.Slice(d.Systemes, func(i, j int) bool {
		if d.Systemes[i].N != d.Systemes[j].N {
			return d.Systemes[i].N > d.Systemes[j].N
		}
		return d.Systemes[i].Texte < d.Systemes[j].Texte
	})
	if q.r.URL.Query().Get("format") == "csv" {
		c.inventaireCSV(q, lignes, d.Echeances)
		return
	}
	c.rendre(q, "inventaire", "Inventaire", "machines", d)
}

// inventaireCSV : une ligne par machine (valeurs venues des machines :
// protégées contre les formules des tableurs, comme l'audit).
func (c *Console) inventaireCSV(q *req, lignes []inventaireMachine, es map[string]*echeanceMachine) {
	q.w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	q.w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="mirador-inventaire-%s.csv"`, q.t.Format("2006-01-02")))
	w := csv.NewWriter(q.w)
	titres := []string{q.T("Machine"), q.T("Site"), q.T("Fabricant"), q.T("Modèle matériel"), q.T("Type"), q.T("Carte mère"), q.T("BIOS"),
		q.T("Date du BIOS"), q.T("Processeur"), q.T("Cœurs"), q.T("Mémoire (octets)"), q.T("Système"), q.T("Noyau"), q.T("Architecture"),
		q.T("Mise à l'heure (NTP)"), q.T("Serveur de temps"), q.T("Écart d'heure (secondes)")}
	if es != nil { // module « Garantie et fin de support » coché
		titres = append(titres, q.T("Fin de support"), q.T("Fin de garantie"), q.T("Note de garantie"))
	}
	_ = w.Write(titres)
	for _, x := range lignes {
		ligne := []string{csvSur(x.Machine), csvSur(x.Site), csvSur(x.Fabricant), csvSur(x.Modele), csvSur(x.Type), csvSur(x.CarteMere),
			csvSur(x.BIOS), csvSur(x.BIOSDate), csvSur(x.Processeur), strconv.Itoa(x.Coeurs), strconv.FormatFloat(x.memoireOctets, 'f', 0, 64),
			csvSur(x.Systeme), csvSur(x.Noyau), csvSur(x.Architecture), q.T(x.Horloge.Libelle()), csvSur(x.Horloge.Serveur), x.Horloge.csvEcart()}
		if es != nil {
			var support, garantie, note string
			if e := es[x.Machine]; e != nil {
				note = csvSur(e.GarantieNote)
				if e.Support.Connue() {
					support = e.Support.ISO()
				}
				if e.Garantie.Connue() {
					garantie = e.Garantie.ISO()
				}
			}
			ligne = append(ligne, support, garantie, note)
		}
		_ = w.Write(ligne)
	}
	w.Flush()
}
