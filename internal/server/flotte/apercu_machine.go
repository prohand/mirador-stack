// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/ipam"
)

// Aperçu avant de renommer ou de supprimer une machine (SPEC § 278) : ce
// qui la cite dans la base. Lecture seule. Ce sont les mêmes endroits que
// renommerReferences et oublierReferences : TestApercuMachine vérifie que
// l'aperçu ne trouve plus rien à l'ancien nom après un renommage, et rien
// du tout après une suppression.

// ApercuMachine : combien de choses citent la machine.
type ApercuMachine struct {
	Taches       int      // tâches planifiées lues par l'agent
	Pings        int      // tâches « ping » rattachées à la main
	Sondes       int      // sondes rattachées à la machine
	SondesDepuis int      // sondes faites depuis ce collecteur (bloquent la suppression)
	Equipements  int      // équipements relevés par ce collecteur
	Releves      int      // relevés de cet équipement réglés sur les collecteurs (SNMP, UniFi, syslog…)
	Acceptes     int      // points de cybersécurité acceptés (« C'est voulu »)
	Vagues       int      // vagues du déploiement en cours qui la visent par son nom
	Maintenances int      // maintenances « machine:NOM »
	Dependances  int      // dépendances où elle est parent ou enfant
	SSHConnues   int      // adresses SSH « connues » propres à la machine
	Webhooks     int      // sources de webhooks rattachées à la main
	Exclusions   int      // règles d'où elle est exclue (« sauf pour »)
	Invites      int      // VM et conteneurs exclus des alertes de sauvegarde
	Applications []string // applications qui la contiennent
	Reglages     int      // étiquettes, objectifs, couverture des sauvegardes, pare-feu, IPAM, dépendances entre conteneurs
	Changements  int      // historique des changements
	Carnet       int      // carnet d'interventions (SPEC § 498)
	AnciensNoms  []string
}

// comptesMachine : requêtes à un paramètre, le nom de la machine.
var comptesMachine = []struct {
	sql string
	ou  func(*ApercuMachine) *int
}{
	{`SELECT COUNT(*) FROM taches WHERE machine = ? AND source != 'ping'`, func(a *ApercuMachine) *int { return &a.Taches }},
	{`SELECT COUNT(*) FROM taches WHERE machine = ? AND source = 'ping'`, func(a *ApercuMachine) *int { return &a.Pings }},
	{`SELECT COUNT(*) FROM maintenances WHERE cible = 'machine:' || ?`, func(a *ApercuMachine) *int { return &a.Maintenances }},
	{`SELECT COUNT(*) FROM dependances WHERE parent = ?1 OR enfant = 'machine:' || ?1`, func(a *ApercuMachine) *int { return &a.Dependances }},
	{`SELECT COUNT(*) FROM ssh_connues WHERE machine = ?`, func(a *ApercuMachine) *int { return &a.SSHConnues }},
	{`SELECT COUNT(*) FROM webhooks_entrants_machines WHERE machine = ?`, func(a *ApercuMachine) *int { return &a.Webhooks }},
	{`SELECT COUNT(*) FROM changements WHERE machine = ?`, func(a *ApercuMachine) *int { return &a.Changements }},
	{`SELECT COUNT(*) FROM interventions i JOIN machines m ON m.id = i.machine_id WHERE m.nom = ?`, func(a *ApercuMachine) *int { return &a.Carnet }},
	{`SELECT COUNT(*) FROM equipements_collecteur e JOIN machines m ON m.id = e.collecteur_id WHERE m.nom = ?`,
		func(a *ApercuMachine) *int { return &a.Equipements }},
}

// Apercu : ce qui cite la machine nom. Une machine inconnue donne des zéros.
func Apercu(ctx context.Context, db *sql.DB, nom string) (ApercuMachine, error) {
	var a ApercuMachine
	for _, r := range comptesMachine {
		if err := db.QueryRowContext(ctx, r.sql, nom).Scan(r.ou(&a)); err != nil {
			return a, err
		}
	}
	id, err := IDMachine(ctx, db, nom)
	if err == nil {
		if a.AnciensNoms, err = AnciensNoms(ctx, db, id); err != nil {
			return a, err
		}
	} else if !errors.Is(err, ErrMachineInconnue) {
		return a, err
	}
	sondes, err := LireSondes(ctx, db)
	if err != nil {
		return a, err
	}
	for _, s := range sondes {
		if s.Machine == nom {
			a.Sondes++
		}
		if s.Depuis == nom {
			a.SondesDepuis++
		}
	}
	a.Exclusions = alertes.CompterCibleSauf(ctx, db, nom)
	invites, err := alertes.LireInvitesExclus(ctx, db)
	if err != nil {
		return a, err
	}
	for _, e := range invites {
		if e.Machine == nom {
			a.Invites++
		}
	}
	if a.Releves, err = compterReleves(ctx, db, nom); err != nil {
		return a, err
	}
	d, err := LireDeploiement(ctx, db)
	if err != nil {
		return a, err
	}
	if d != nil && !d.Fini {
		for _, v := range d.Vagues {
			if v.Genre == "machine" && v.Valeur == nom {
				a.Vagues++
			}
		}
	}
	return a, a.lireReglages(ctx, db, nom)
}

// lireReglages : applications, étiquettes, objectifs de disponibilité et
// couverture des sauvegardes (réglages JSON, mêmes clés que reglagesDuNom).
func (a *ApercuMachine) lireReglages(ctx context.Context, db *sql.DB, nom string) error {
	var services []struct {
		Nom        string `json:"nom"`
		Composants []struct{ Sorte, Nom string }
	}
	if err := lireReglageJSON(ctx, db, "services_metier", &services); err != nil {
		return err
	}
	for _, s := range services {
		for _, c := range s.Composants {
			if c.Sorte == "machine" && c.Nom == nom || c.Sorte == "conteneur" && strings.HasPrefix(c.Nom, nom+"/") {
				a.Applications = append(a.Applications, s.Nom)
				break
			}
		}
	}
	slices.Sort(a.Applications)
	compter := func(m map[string]json.RawMessage, cle, prefixe string) {
		for k := range m {
			if k == cle || prefixe != "" && strings.HasPrefix(k, prefixe) {
				a.Reglages++
			}
		}
	}
	for _, r := range []string{"etiquettes_elements", "objectifs_disponibilite"} {
		var m map[string]json.RawMessage
		if err := lireReglageJSON(ctx, db, r, &m); err != nil {
			return err
		}
		compter(m, "m:"+nom, "c:"+nom+"/")
	}
	var couverture map[string]json.RawMessage
	if err := lireReglageJSON(ctx, db, "sauvegardes_couverture", &couverture); err != nil {
		return err
	}
	for champ, prefixe := range map[string]string{"exclus": "", "manuelles": "", "ignorees": nom + "|", "essais": nom + "|", "lieux": nom + "|"} {
		var m map[string]json.RawMessage
		if json.Unmarshal(couverture[champ], &m) == nil {
			cle := nom
			if prefixe != "" {
				cle = ""
			}
			compter(m, cle, prefixe)
		}
	}
	var acceptes json.RawMessage
	var pareFeu map[string]json.RawMessage
	var voisins struct {
		Exclus []string `json:"voisins_exclus"`
	}
	if err := errors.Join(lireReglageJSON(ctx, db, CleCyberAcceptes, &acceptes), lireReglageJSON(ctx, db, cleParefeu, &pareFeu),
		lireReglageJSON(ctx, db, ipam.Cle, &voisins)); err != nil {
		return err
	}
	a.Acceptes = compterAcceptes(string(acceptes), nom, time.Now())
	compter(pareFeu, nom, "")
	if slices.Contains(voisins.Exclus, nom) {
		a.Reglages++
	}
	var deps string // texte, pas du JSON
	if err := db.QueryRowContext(ctx, `SELECT valeur FROM reglages WHERE cle = ?`, cleDepConteneurs).Scan(&deps); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	_, n := suivreDepConteneurs(deps, nom, "")
	a.Reglages += n
	return nil
}

// lireReglageJSON : réglage absent ou abîmé : x reste vide, comme
// reecrireReglage qui le laisse alors tel quel.
func lireReglageJSON(ctx context.Context, db *sql.DB, cle string, x any) error {
	var v string
	err := db.QueryRowContext(ctx, `SELECT valeur FROM reglages WHERE cle = ?`, cle).Scan(&v)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err == nil {
		_ = json.Unmarshal([]byte(v), x)
	}
	return nil
}

// VerifierNouveauNom : pourquoi Renommer refuserait ce nom (nil : accepté).
func VerifierNouveauNom(ctx context.Context, db *sql.DB, nom, nouveau string) error {
	if !FormatNom.MatchString(nouveau) {
		return errNomInvalide
	}
	if nouveau == nom {
		return errors.New("le nouveau nom est le même que l'ancien")
	}
	id, err := IDMachine(ctx, db, nom)
	if err != nil {
		return err
	}
	return nomLibre(ctx, db, nouveau, id)
}
