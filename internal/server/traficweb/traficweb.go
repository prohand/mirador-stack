// SPDX-License-Identifier: GPL-3.0-or-later

// Package traficweb : réglages du module « Trafic web » côté serveur
// (SPEC § 219) : module actif ou non, machines exclues, sources décochées.
// Lus par la fusion de la configuration des agents (flotte) et par la
// console. Aucune valeur n'ouvre de fichier : les sources décochées ne
// servent qu'à comparer, chez l'agent.
package traficweb

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"mirador-stack/internal/agent/config"
)

const (
	// Cle : réglages du module dans la table reglages.
	Cle = "trafic_web"
	// CleModule : clé du module (Réglages › Interface › Modules). Module
	// « à activer » : décoché tant qu'il n'est pas dans la liste « actifs »
	// des modules, même après une mise à jour (SPEC § 219.8).
	CleModule = "trafic_web"
	// cleModules : liste des modules (écrite par la console).
	cleModules = "modules"

	maxMachines = 10000
	maxSources  = 200 // par machine, comme trafic_web_ignorer chez l'agent
)

// Reglages : ce qui est réglé en plus du module lui-même.
type Reglages struct {
	// MachinesExclues : identifiants des machines dont l'agent ne lit rien
	// (onglet « Trafic web » de la page de la machine).
	MachinesExclues []int64 `json:"machines_exclues"`
	// SourcesIgnorees : par machine (identifiant en texte), sources
	// décochées (« fichier:/chemin », « docker:nom », « journal:prog »).
	SourcesIgnorees map[string][]string `json:"sources_ignorees"`
	// SansDetail : case « Chemins, adresses et défilé » décochée (SPEC
	// § 219.8) : seuls les compteurs par minute restent.
	SansDetail bool `json:"sans_detail,omitempty"`
	// Adresses : adresses des clients : "" (entières), « masquees » ou
	// « aucune » (SPEC § 219.10), appliqué par les agents.
	Adresses string `json:"adresses,omitempty"`
}

// Valeurs du réglage « Adresses des clients ».
const (
	AdressesEntieres = ""
	AdressesMasquees = "masquees"
	AdressesAucune   = "aucune"
)

// Defaut : rien d'exclu.
func Defaut() Reglages {
	return Reglages{MachinesExclues: []int64{}, SourcesIgnorees: map[string][]string{}}
}

// Valider : bornes et format des sources (les mêmes règles que l'agent).
func (r Reglages) Valider() error {
	if len(r.MachinesExclues) > maxMachines || len(r.SourcesIgnorees) > maxMachines {
		return fmt.Errorf("trafic web : %d machines au plus", maxMachines)
	}
	switch r.Adresses {
	case AdressesEntieres, AdressesMasquees, AdressesAucune:
	default:
		return fmt.Errorf("trafic web : adresses %q inconnu", r.Adresses)
	}
	for m, l := range r.SourcesIgnorees {
		if id, err := strconv.ParseInt(m, 10, 64); err != nil || id <= 0 {
			return fmt.Errorf("trafic web : machine %q invalide", m)
		}
		if len(l) > maxSources {
			return fmt.Errorf("trafic web : %d sources au plus par machine", maxSources)
		}
		for _, s := range l {
			if err := config.ValiderSourceWeb(s); err != nil {
				return err
			}
		}
	}
	return nil
}

// Lire : réglages (défaut si rien n'est enregistré).
func Lire(ctx context.Context, db *sql.DB) (Reglages, error) {
	r := Defaut()
	var s string
	err := db.QueryRowContext(ctx, `SELECT valeur FROM reglages WHERE cle = ?`, Cle).Scan(&s)
	if errors.Is(err, sql.ErrNoRows) {
		return r, nil
	}
	if err != nil {
		return Defaut(), err
	}
	dec := json.NewDecoder(strings.NewReader(s))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&r); err != nil || r.Valider() != nil {
		return Defaut(), errors.New("réglages du trafic web abîmés en base")
	}
	if r.SourcesIgnorees == nil {
		r.SourcesIgnorees = map[string][]string{}
	}
	if r.MachinesExclues == nil {
		r.MachinesExclues = []int64{}
	}
	return r, nil
}

// JSON : texte à enregistrer (listes triées, sans doublon, vides retirées).
func (r Reglages) JSON() string {
	r.MachinesExclues = slices.Clone(r.MachinesExclues)
	slices.Sort(r.MachinesExclues)
	r.MachinesExclues = slices.Compact(r.MachinesExclues)
	if r.MachinesExclues == nil {
		r.MachinesExclues = []int64{}
	}
	s := make(map[string][]string, len(r.SourcesIgnorees))
	for m, l := range r.SourcesIgnorees {
		l = slices.Clone(l)
		slices.Sort(l)
		if l = slices.Compact(l); len(l) > 0 {
			s[m] = l
		}
	}
	r.SourcesIgnorees = s
	b, _ := json.Marshal(r)
	return string(b)
}

// ModuleActif : le module est-il coché ? Faux si la base ne répond pas :
// dans le doute, les agents ne lisent rien.
func ModuleActif(ctx context.Context, db *sql.DB) bool {
	var s string
	if err := db.QueryRowContext(ctx, `SELECT valeur FROM reglages WHERE cle = ?`, cleModules).Scan(&s); err != nil {
		return false
	}
	var m struct {
		Actifs []string `json:"actifs"`
	}
	// Pas de DisallowUnknownFields : la liste des modules a d'autres champs.
	if json.Unmarshal([]byte(s), &m) != nil {
		return false
	}
	return slices.Contains(m.Actifs, CleModule)
}

// Exclue : la machine est-elle exclue ?
func (r Reglages) Exclue(machine int64) bool { return slices.Contains(r.MachinesExclues, machine) }

// Ignorees : sources décochées d'une machine.
func (r Reglages) Ignorees(machine int64) []string {
	return r.SourcesIgnorees[strconv.FormatInt(machine, 10)]
}

// Agent : ce que la configuration d'une machine reçoit.
type Agent struct {
	Actif      bool     // module coché et machine non exclue
	Ignorer    []string // sources décochées
	SansDetail bool
	Adresses   string
}

// PourAgent : ce que la configuration d'une machine reçoit. Module coché et
// machine non exclue : lecture, la liste des sources décochées, et les
// réglages du détail et des adresses.
func PourAgent(ctx context.Context, db *sql.DB, machine int64) Agent {
	if !ModuleActif(ctx, db) {
		return Agent{}
	}
	r, err := Lire(ctx, db)
	if err != nil || r.Exclue(machine) {
		return Agent{}
	}
	return Agent{Actif: true, Ignorer: r.Ignorees(machine), SansDetail: r.SansDetail, Adresses: r.Adresses}
}
