// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/modeles"
)

// Page « Configuration des agents » (SPEC § 568) : champs rangés par sujet,
// et dans chaque champ vide la valeur utilisée, avec d'où elle vient.

// groupeChamps : un sujet de la page, replié s'il n'a rien de réglé ici.
type groupeChamps struct {
	Titre, Icone, Aide string
	Noms               []string
	Champs             []champAgent
	Regles             int // champs réglés dans cette portée
}

var groupesAgent = []groupeChamps{
	{Titre: "Rythme", Icone: "horloge", Aide: "métriques, données lentes, disques Proxmox",
		Noms: []string{"intervalle", "intervalle_lent", "proxmox_disques", "recuperation"}},
	{Titre: "Ce qui est relevé", Icone: "activite", Aide: "métriques, systemd, mises à jour, fichiers",
		Noms: []string{"metriques", "systemd", "systemd_ignorer", "mises_a_jour", "fichiers_surveilles"}},
	{Titre: "Disques et réseau laissés de côté", Icone: "disque", Aide: "montages, systèmes de fichiers, disques, interfaces",
		Noms: []string{"exclure_montages", "exclure_types_fs", "exclure_disques", "exclure_interfaces"}},
	{Titre: "Logs", Icone: "logs", Aide: "journal, Docker, débit, bruit",
		Noms: []string{"journal", "logs_docker", "logs_debit", "logs_rafale", "logs_bruit"}},
	{Titre: "Masquage des secrets", Icone: "cadenas", Aide: "mots de passe, clés, expressions à vous",
		Noms: []string{"masquage", "masquage_perso"}},
	{Titre: "Envoi au serveur", Icone: "envoi", Aide: "tampons, proxy, journal de l'agent",
		Noms: []string{"tampon_metriques", "tampon_logs", "proxy", "niveau_log"}},
}

// nomsChampsAgent : champs réaffichés après un refus. Pas le proxy : refusé
// justement quand il contient un mot de passe.
func nomsChampsAgent() []string {
	var l []string
	for _, ch := range champsAgent {
		if ch.Nom != "proxy" {
			l = append(l, ch.Nom)
		}
	}
	return l
}

// choixPortee : une ligne de la liste « Portée ». Rang : 0 par défaut,
// 1 groupe, 2 machine (sous-titres de la liste).
type choixPortee struct {
	Valeur, Nom    string
	Rang           int
	Actif, Reglee  bool
	Debut, FinRang bool // premier et dernier de son rang
}

func choixPortees(l i18n.Langue, d donneesAgents) []choixPortee {
	reglees := map[string]bool{}
	for _, p := range d.Portees {
		reglees[p.Valeur] = true
	}
	out := []choixPortee{{Valeur: "defaut", Nom: i18n.T(l, "Par défaut")}}
	for _, g := range d.Groupes {
		out = append(out, choixPortee{Valeur: "groupe:" + g.Nom, Nom: g.Nom, Rang: 1})
	}
	for _, m := range d.Machines {
		out = append(out, choixPortee{Valeur: "machine:" + strconv.FormatInt(m.ID, 10), Nom: m.Nom, Rang: 2})
	}
	connue := func(p string) bool {
		return slices.ContainsFunc(out, func(x choixPortee) bool { return x.Valeur == p })
	}
	// Réglages d'un groupe ou d'une machine qui n'existe plus : encore choisissables.
	restes := make([]string, 0, len(d.Portees)+1)
	for _, p := range d.Portees {
		restes = append(restes, p.Valeur)
	}
	for _, p := range append(restes, d.Portee) {
		if !connue(p) {
			rang := 2
			if strings.HasPrefix(p, "groupe:") {
				rang = 1
			}
			out = append(out, choixPortee{Valeur: p, Nom: porteeLisibleL(l, p, d.nomsMachines), Rang: rang})
		}
	}
	slices.SortStableFunc(out, func(a, b choixPortee) int { return a.Rang - b.Rang })
	for i := range out {
		out[i].Actif, out[i].Reglee = out[i].Valeur == d.Portee, reglees[out[i].Valeur]
		out[i].Debut = i == 0 || out[i-1].Rang != out[i].Rang
		out[i].FinRang = i == len(out)-1 || out[i+1].Rang != out[i].Rang
	}
	return out
}

// niveauConfig : un niveau au-dessus de la portée, du plus proche au plus loin.
type niveauConfig struct {
	Titre string
	Vals  map[string]any
}

// niveauxAuDessus : ce dont hérite une portée, dans l'ordre de
// flotte.ConfigMachine (machine < groupe < modèles < défaut).
func (c *Console) niveauxAuDessus(ctx context.Context, l i18n.Langue, portee string, m *flotte.InfoMachine) []niveauConfig {
	var out []niveauConfig
	if portee == "defaut" {
		return nil
	}
	if m != nil {
		if m.Groupe != "" {
			out = append(out, niveauConfig{i18n.Tf(l, "réglé pour le groupe %s", m.Groupe), c.lirePortee(ctx, "groupe:"+m.Groupe)})
		}
		if effs, err := modeles.Effectifs(ctx, c.db, m.ID, m.Groupe); err == nil {
			if brut, err := modeles.ConfigEffective(effs); err == nil {
				vals := map[string]any{}
				for k, v := range brut {
					var x any
					if json.Unmarshal(v, &x) == nil {
						vals[k] = x
					}
				}
				out = append(out, niveauConfig{i18n.T(l, "donné par un modèle de surveillance"), vals})
			}
		}
	}
	return append(out, niveauConfig{i18n.T(l, "réglé dans « Par défaut »"), c.lirePortee(ctx, "defaut")})
}

// valeursDefaut : valeurs écrites dans l'agent (et le collecteur), lues une
// fois ; les noms des champs sont ceux de la configuration distante.
var valeursDefaut = sync.OnceValue(func() map[bool]map[string]any {
	out := map[bool]map[string]any{}
	for collecteur, a := range map[bool]config.Agent{false: config.Defaut(), true: config.DefautCollecteur()} {
		m := map[string]any{}
		if b, err := json.Marshal(a); err == nil {
			_ = json.Unmarshal(b, &m)
		}
		m["recuperation"] = "5m" // rythme de l'agent (distant.Lien)
		out[collecteur] = m
	}
	return out
})

// defautAgent : valeur de l'agent quand rien n'est réglé dans l'interface.
// connu : faux si elle dépend du système et n'est pas la même que sous Linux.
func defautAgent(nom string, m *flotte.InfoMachine) (v any, connu bool) {
	v = valeursDefaut()[m != nil && m.Type == "collecteur"][nom]
	if m == nil || m.Systeme() == "linux" {
		return v, true
	}
	switch nom {
	case "systemd", "mises_a_jour", "logs_docker":
		return false, true
	case "logs_bruit":
		return "", true
	case "exclure_montages", "exclure_types_fs", "exclure_interfaces":
		return "", m.Systeme() != "freebsd"
	}
	return v, true
}

// texteChamp : valeur d'un document comme on l'écrit dans le formulaire.
func texteChamp(ch champAgent, v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case bool:
		if x {
			return "oui"
		}
		return "non"
	case float64:
		switch ch.Genre {
		case "mio":
			x = float64(int(x/(1<<20)*100)) / 100
		case "duree":
			return dureeSaisie(time.Duration(x))
		}
		return strconv.FormatFloat(x, 'f', -1, 64)
	case []any:
		s := make([]string, 0, len(x))
		for _, e := range x {
			s = append(s, fmt.Sprint(e))
		}
		if ch.Nom == "masquage_perso" {
			return strings.Join(s, "\n")
		}
		return strings.Join(s, ", ")
	}
	return fmt.Sprint(v)
}

// champsDe : les champs d'une portée, par sujet, avec leur valeur héritée.
func (c *Console) champsDe(q *req, portee string, machines []flotte.InfoMachine) []groupeChamps {
	ctx := q.r.Context()
	var m *flotte.InfoMachine
	if id, ok := strings.CutPrefix(portee, "machine:"); ok {
		for i := range machines {
			if strconv.FormatInt(machines[i].ID, 10) == id {
				m = &machines[i]
			}
		}
	}
	ici, dessus := c.lirePortee(ctx, portee), c.niveauxAuDessus(ctx, q.l, portee, m)
	// Expressions de masquage : leur nombre seulement pour un compte « lecture »
	// (SPEC § 625), ici comme dans le journal d'audit.
	lisible := func(ch champAgent, v any) string {
		if l, ok := v.([]any); ok && len(l) > 0 && ch.Nom == "masquage_perso" && !q.admin() {
			return nombreExpressions(len(l))
		}
		return texteChamp(ch, v)
	}
	par := map[string]champAgent{}
	for _, ch := range champsAgent {
		if v, ok := ici[ch.Nom]; ok {
			ch.Valeur = lisible(ch, v)
			// Liste vide réglée ici (elle remplace celle du groupe) : « rien »,
			// pour ne pas la confondre avec une valeur héritée.
			if l, ok := v.([]any); ok && len(l) == 0 {
				ch.Valeur = q.T("rien")
			}
		}
		v, connu := defautAgent(ch.Nom, m)
		ch.Herite, ch.Source = texteChamp(ch, v), q.T("défaut de l'agent")
		if ch.Nom == "proxy" {
			ch.Source = q.T("réglage de la machine (agent.conf)")
		}
		for _, n := range dessus {
			if v, ok := n.Vals[ch.Nom]; ok {
				ch.Herite, ch.Source, connu = lisible(ch, v), n.Titre, true
				break
			}
		}
		switch {
		case !connu:
			ch.Herite = q.T("propre à ce système")
		case ch.Genre == "bool":
			ch.Herite = q.T(ch.Herite)
		case ch.Herite == "":
			ch.Herite = q.T("rien")
		}
		par[ch.Nom] = ch
	}
	out := make([]groupeChamps, 0, len(groupesAgent))
	for _, g := range groupesAgent {
		for _, nom := range g.Noms {
			ch := par[nom]
			g.Champs = append(g.Champs, ch)
			if ch.Valeur != "" {
				g.Regles++
			}
		}
		out = append(out, g)
	}
	return out
}
