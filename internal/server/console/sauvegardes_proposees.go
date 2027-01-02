// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/server/taches"
)

// Sauvegardes détectées, pas encore suivies (SPEC § 626) : nom lisible,
// VM supprimées cachées, doublons d'une sauvegarde déjà suivie rangés à part.

// proposeeSauv : sauvegarde détectée sur une machine, pas encore suivie.
type proposeeSauv struct {
	tacheDetectee
	Outil string
	// Titre « CT 200 » et nom de l'invité, à la place du nom technique ; Titre
	// vide : le nom de la tâche est déjà le bon.
	Titre, Invite, Sous string
	// CouvertePar : sauvegarde suivie qui contient déjà cette copie.
	CouvertePar string
}

// CleLot : ce que la case à cocher envoie.
func (p proposeeSauv) CleLot() string { return taches.CleAgent(p.Machine, p.Source, p.Nom) }

// Court : nom dans le résumé replié et pour les lecteurs d'écran.
func (p proposeeSauv) Court() string {
	if p.Titre == "" {
		return p.Affiche()
	}
	return strings.TrimSpace(p.Titre + " " + p.Invite)
}

// invitesPVE : VM et conteneurs connus des Proxmox VE suivis.
type invitesPVE struct {
	par     map[string]map[string]inviteVu // machine → numéro
	cluster map[string]string              // machine → cluster
	tous    map[string][]inviteVu          // numéro → tous les Proxmox
}

type inviteVu struct{ typ, nom string } // typ : vm, ct

func (c *Console) invitesConnus(ctx context.Context, t time.Time) invitesPVE {
	inv := invitesPVE{par: map[string]map[string]inviteVu{}, cluster: map[string]string{}, tous: map[string][]inviteVu{}}
	ech, err := c.instantParc(ctx, `{__name__=~"mirador_pve_invite_info|mirador_pve_cluster_info"}`, t)
	if err != nil {
		return inv
	}
	for _, e := range ech {
		m := e.Etiquettes.Get("instance")
		if e.Etiquettes.Get("__name__") == "mirador_pve_cluster_info" {
			inv.cluster[m] = e.Etiquettes.Get("cluster")
			continue
		}
		x := inviteVu{"vm", e.Etiquettes.Get("nom")}
		if e.Etiquettes.Get("type") == "lxc" {
			x.typ = "ct"
		}
		id := e.Etiquettes.Get("id")
		if inv.par[m] == nil {
			inv.par[m] = map[string]inviteVu{}
		}
		if _, vu := inv.par[m][id]; !vu {
			inv.tous[id] = append(inv.tous[id], x)
		}
		inv.par[m][id] = x
	}
	return inv
}

// pour : les VM portant ce numéro, vues depuis une machine. Un Proxmox ne
// sauvegarde que ses VM et celles de son cluster (une VM peut avoir changé de
// nœud). Un PBS, ou un Proxmox dont la liste n'est pas lue : tout le parc.
func (inv invitesPVE) pour(source, machine, id string) []inviteVu {
	siens := inv.par[machine]
	if source != "pve" || len(siens) == 0 {
		return inv.tous[id]
	}
	var out []inviteVu
	for m, ids := range inv.par {
		if m == machine || (inv.cluster[machine] != "" && inv.cluster[m] == inv.cluster[machine]) {
			if x, ok := ids[id]; ok {
				out = append(out, x)
			}
		}
	}
	return out
}

// groupePBS : ce que copie une tâche d'une seule VM.
type groupePBS struct{ datastore, espace, genre, num string } // genre : vm, ct, host ; "" : VM ou conteneur

// lireGroupe : « backup principal:ct-107 » (PBS), « vzdump 107 » (PVE).
func lireGroupe(source, nom string) (g groupePBS, ok bool) {
	typ, id, _ := strings.Cut(nom, " ")
	switch {
	case source == "pve" && typ == "vzdump" && estNumero(id):
		return groupePBS{num: id}, true
	case source != "pbs" || typ != "backup":
		return g, false
	}
	id = taches.Desechapper(id)
	i := strings.LastIndex(id, ":")
	if i < 0 {
		return g, false
	}
	g.datastore, g.espace, _ = strings.Cut(id[:i], ":")
	groupe := id[i+1:] // « ct-107 » (le / de ct/107 devient -)
	j := strings.IndexAny(groupe, "-/")
	if j < 0 {
		return g, false
	}
	g.genre, g.num = groupe[:j], groupe[j+1:]
	switch g.genre {
	case "vm", "ct":
		return g, estNumero(g.num)
	case "host":
		return g, g.num != ""
	}
	return g, false
}

func estNumero(s string) bool { return s != "" && strings.Trim(s, "0123456789") == "" }

// inviteSupprime : la tâche concerne-t-elle une VM ou un conteneur qui
// n'existe plus ? Oui si Proxmox est suivi, que ce numéro n'y est plus, et
// que la dernière sauvegarde date de plus de 36 h (une sauvegarde
// quotidienne manquée). La condition d'âge protège un PBS qui reçoit aussi
// les sauvegardes d'un Proxmox non suivi par mirador : ses sauvegardes
// récentes restent visibles. Les « vzdump 109 » de Proxmox VE aussi depuis
// SPEC § 626 (retour du 02/01 : VM supprimées encore proposées).
func inviteSupprime(d *taches.Detectee, inv invitesPVE, t time.Time) bool {
	g, ok := lireGroupe(d.Source, d.Nom)
	if !ok || g.genre == "host" || len(inv.tous) == 0 {
		return false
	}
	return len(inv.pour(d.Source, d.Machine, g.num)) == 0 && (d.Releve.Fin.IsZero() || t.Sub(d.Releve.Fin) > pbsRetard)
}

// nommer : « CT 200 » et le nom de l'invité, plutôt que « backup
// principal:ct-200 ». Le nom n'est donné que si un seul invité a ce numéro.
func (p *proposeeSauv) nommer(q *req, inv invitesPVE) {
	g, ok := lireGroupe(p.Source, p.Nom)
	if !ok {
		p.Sous = p.Description
		return
	}
	connus := inv.pour(p.Source, p.Machine, g.num)
	genre := g.genre
	if genre == "" && len(connus) == 1 {
		genre = connus[0].typ
	}
	if len(connus) == 1 && connus[0].typ == genre {
		p.Invite = connus[0].nom
	}
	switch genre {
	case "host":
		p.Titre, p.Invite = q.T("Machine"), g.num
	case "vm":
		p.Titre = "VM " + g.num
	case "ct":
		p.Titre = q.T("CT") + " " + g.num
	default:
		p.Titre = q.Tf("VM ou CT %s", g.num)
	}
	if g.datastore == "" {
		p.Sous = q.T("Sauvegarde d'une seule VM ou d'un seul conteneur")
		return
	}
	p.Sous = q.Tf("Datastore %s", g.datastore)
	if g.espace != "" {
		p.Sous += " / " + g.espace
	}
}

// suivieVzdump : une sauvegarde Proxmox suivie, et ses exécutions connues.
type suivieVzdump struct {
	t       taches.Tache
	passees []taches.Execution
}

// suiviesParVM : « vm/101 » → sauvegardes Proxmox suivies qui la contiennent.
func suiviesParVM(suivies []ligneTache, hist map[string][]taches.Execution) map[string][]suivieVzdump {
	out := map[string][]suivieVzdump{}
	for _, l := range suivies {
		if l.T.Source != "pve" || !strings.HasPrefix(l.T.Nom, "vzdump") {
			continue
		}
		s := suivieVzdump{l.T, avecDerniere(hist[l.T.Cle], l.T.Releve)}
		for _, v := range l.T.Releve.VMs {
			k := genreVM(v.Type) + "/" + v.ID
			out[k] = append(out[k], s)
		}
	}
	return out
}

func genreVM(typ string) string {
	if typ == "lxc" {
		return "ct"
	}
	return "vm"
}

// couvertePar : la sauvegarde suivie qui contient déjà cette copie, sinon "".
//
//   - Reçue par un PBS : la VM est dans la sauvegarde suivie, et une copie est
//     arrivée pendant une de ses exécutions. Une tâche en échec ou arrêtée
//     alors que Proxmox dit « réussi » reste proposée : elle dit autre chose.
//   - « vzdump 101 » : lancée à part, il y a plus de 36 h, et la sauvegarde
//     suivie a réussi depuis.
//
// Numéro porté par plusieurs VM du parc : dans le doute, rien n'est rangé.
func couvertePar(d *taches.Detectee, hist []taches.Execution, par map[string][]suivieVzdump, inv invitesPVE, t time.Time) string {
	g, ok := lireGroupe(d.Source, d.Nom)
	if !ok || g.genre == "host" || d.Releve.Fin.IsZero() || len(inv.pour(d.Source, d.Machine, g.num)) > 1 {
		return ""
	}
	genres := []string{g.genre}
	if g.genre == "" {
		genres = []string{"vm", "ct"}
	}
	for _, genre := range genres {
		for _, s := range par[genre+"/"+g.num] {
			reussie := slices.ContainsFunc(s.t.Releve.VMs, func(v taches.VMReleve) bool { return v.ID == g.num && genreVM(v.Type) == genre && v.OK })
			if d.Source == "pve" {
				if reussie && s.t.Machine == d.Machine && d.Releve.Prochaine.IsZero() && t.Sub(d.Releve.Fin) > pbsRetard && s.t.Releve.Fin.After(d.Releve.Fin) {
					return s.t.Affiche()
				}
				continue
			}
			if reussie && (d.Releve.Code != 0 || (!s.t.Releve.Debut.IsZero() && d.Releve.Fin.Before(s.t.Releve.Debut.Add(-margeCopie)))) {
				continue
			}
			for _, copie := range avecDerniere(hist, d.Releve) {
				if slices.ContainsFunc(s.passees, func(e taches.Execution) bool {
					return !e.Debut.IsZero() && !copie.Fin.Before(e.Debut.Add(-margeCopie)) && !copie.Fin.After(e.Fin.Add(margeCopie))
				}) {
					return s.t.Affiche()
				}
			}
		}
	}
	return ""
}

// margeCopie : horloges du Proxmox et du PBS pas tout à fait pareilles.
const margeCopie = 5 * time.Minute

// proposerSauvegardes remplit les listes « pas encore suivies » et « déjà
// couvertes ».
func (d *vueSauvegardes) proposerSauvegardes(q *req, dt donneesTaches, cv reglageCouverture, inv invitesPVE, mots []string) {
	par := suiviesParVM(dt.Suivies, dt.hist)
	for _, x := range dt.Detectees { // celles du système (DuSysteme) ne sont jamais proposées
		o, ok := taches.Reconnue(x.Source, x.Nom, mots)
		if !ok {
			continue
		}
		cle := taches.CleAgent(x.Machine, x.Source, x.Nom)
		// SPEC § 238 : ignorée par l'utilisateur, ou VM qui n'existe plus.
		if _, ignoree := cv.Ignorees[cle]; ignoree {
			continue
		}
		if inviteSupprime(&x.Detectee, inv, q.t) {
			d.NbSupprimees++
			continue
		}
		if o == "" {
			o = x.SourceTexte
		}
		p := proposeeSauv{tacheDetectee: x, Outil: o}
		p.nommer(q, inv)
		if p.CouvertePar = couvertePar(&x.Detectee, dt.hist[cle], par, inv, q.t); p.CouvertePar != "" {
			d.Couvertes = append(d.Couvertes, p)
		} else {
			d.Proposees = append(d.Proposees, p)
		}
	}
	sort.SliceStable(d.Couvertes, func(i, j int) bool { return comparerNaturel(d.Couvertes[i].Court(), d.Couvertes[j].Court()) < 0 })
}

// maxLotSauv : sauvegardes suivies d'un coup, au plus.
const maxLotSauv = 200

// suivreLot : « Suivre la sélection ». Réglages de départ de chaque outil
// (chaque jour, marge 2 h ; selon le timer pour systemd), modifiables
// ensuite. Seules les tâches vraiment détectées sont prises.
func (c *Console) suivreLot(q *req, f url.Values) (string, error) {
	cles := f["lot"]
	if len(cles) == 0 {
		return "", errors.New("aucune sauvegarde cochée")
	}
	if len(cles) > maxLotSauv {
		return "", errors.New("200 sauvegardes au plus à la fois")
	}
	ctx := q.r.Context()
	det, lus := c.relevesTaches(q, "")
	if !lus {
		return "", errors.New("relevés illisibles pour l'instant : réessayer dans une minute")
	}
	n := 0
	var premiere error
	for _, cle := range cles {
		x := det[cle]
		if x == nil || x.Source == taches.SourcePing {
			premiere = premierNonNul(premiere, errors.New("une des sauvegardes n'est plus détectée"))
			continue
		}
		t := tacheDetecteeDefaut(x.Source, x.Nom)
		t.Machine = x.Machine
		if err := taches.Suivre(ctx, c.db, t, q.t); err != nil {
			premiere = premierNonNul(premiere, err)
			continue
		}
		n++
		_ = Auditer(ctx, c.db, q.qui(), "tache_suivie", t.Machine+" "+t.Nom, "", "", q.ip.String(), q.t)
	}
	if n == 0 {
		return "", premiere
	}
	msg := strconv.Itoa(n) + " sauvegarde(s) suivie(s)"
	if premiere != nil {
		return "", errors.New(msg + ". Le reste a été refusé : " + premiere.Error())
	}
	return msg, nil
}

func premierNonNul(a, b error) error {
	if a != nil {
		return a
	}
	return b
}

// tacheDetecteeDefaut : réglages de départ d'une tâche détectée. nom
// (facultatif) : montré dans « Nom affiché » du formulaire « Suivre ».
func tacheDetecteeDefaut(source string, nom ...string) taches.Tache {
	t := taches.Tache{Source: source, Periode: 24 * time.Hour, Marge: 2 * time.Hour, Gravite: "warning"}
	if len(nom) > 0 {
		t.Nom = nom[0]
	}
	if source == "systemd" {
		t.Periode, t.Marge = 0, time.Hour
	}
	return t
}
