// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"mirador-stack/internal/server/modeles"
	essais "mirador-stack/internal/sondes"
)

// Partie « modeles » de l'export (SPEC § 589) : modèles personnels, modèles
// appliqués, seuils, listes et services attendus. Les machines y sont
// désignées par leur nom, comme dans le reste du fichier.

type modelesExport struct {
	Auto       bool                   `json:"auto"` // appliquer seul les modèles détectés
	Personnels []json.RawMessage      `json:"personnels"`
	Services   map[string][]string    `json:"services"` // listes changées dans l'interface
	Attribues  []modeleAttribueExport `json:"attribues"`
}

type modeleAttribueExport struct {
	Cible  string              `json:"cible"` // parc, groupe:NOM ou machine:NOM
	Modele string              `json:"modele"`
	Etat   string              `json:"etat"`
	Seuils map[string]float64  `json:"seuils,omitempty"`
	Listes map[string][]string `json:"listes,omitempty"`
}

// reAdresseMasquee : adresse dont la partie secrète (« ?token=… ») a été
// retirée par CibleSansSecret.
var reAdresseMasquee = regexp.MustCompile(`(?i)https?://[^\s"]*…`)

var errAdresseMasquee = errors.New("adresse avec un secret, retiré de l'export : à saisir à la main dans Modèles")

// modelesActuels : ce que l'export contient. masquer faux : adresses entières,
// pour les comparaisons de l'import seulement.
func (c *Console) modelesActuels(ctx context.Context, masquer bool) (*modelesExport, error) {
	x := &modelesExport{Auto: modeles.LireAuto(ctx, c.db), Personnels: []json.RawMessage{}, Attribues: []modeleAttribueExport{}}
	for _, m := range modeles.Tous() {
		if !m.Perso {
			continue
		}
		brut, err := json.Marshal(m)
		if err != nil {
			return nil, err
		}
		if masquer {
			brut = []byte(essais.JSONSansSecret(string(brut)))
		}
		x.Personnels = append(x.Personnels, brut)
	}
	var err error
	if x.Services, err = modeles.ServicesChanges(ctx, c.db); err != nil {
		return nil, err
	}
	ms, err := c.machines(ctx)
	if err != nil {
		return nil, err
	}
	noms := map[string]string{}
	for _, m := range ms {
		noms[modeles.PorteeMachine(m.ID)] = m.Nom
	}
	as, err := modeles.ListerTout(ctx, c.db)
	if err != nil {
		return nil, err
	}
	for _, a := range as {
		cible := a.Portee
		if strings.HasPrefix(cible, "machine:") {
			if noms[cible] == "" {
				continue // reste d'une machine supprimée
			}
			cible = "machine:" + noms[cible]
		}
		if modeles.Trouver(a.Modele) == nil {
			continue // modèle d'une autre version de Mirador : sans effet ici
		}
		if masquer {
			for nom, l := range a.Listes {
				l = slices.Clone(l)
				for i := range l {
					l[i] = essais.TexteSansSecret(l[i])
				}
				a.Listes[nom] = l
			}
		}
		x.Attribues = append(x.Attribues, modeleAttribueExport{cible, a.Modele, a.Etat, a.Parametres, a.Listes})
	}
	return x, nil
}

// importerModeles ajoute ou remplace ce que contient le fichier ; le reste est
// gardé. Mêmes contrôles et même journal d'audit que la page Modèles.
func (c *Console) importerModeles(ctx context.Context, q *req, x *modelesExport, note func(nom string, err error), dejaLa func(nom string)) {
	ms, avant, err := c.photoModeles(ctx)
	var ici *modelesExport
	if err == nil {
		ici, err = c.modelesActuels(ctx, false)
	}
	if err != nil {
		note(q.T("modèles"), err)
		return
	}
	defer func() {
		// Les métriques envoyées suivent les modèles (SPEC § 27).
		if err := c.suivreTous(ctx, ms, avant, q.qui(), q.t); err != nil {
			c.journal.Warn("métriques des modèles non réglées", "erreur", err)
		}
		c.oublierAValider()
	}()

	// 1. Modèles personnels, avant de les appliquer.
	for _, brut := range x.Personnels {
		m, err := modeles.DecoderModele(brut)
		if err != nil {
			note(q.T("modèle personnel"), err)
			continue
		}
		nom := q.Tf("modèle personnel « %s »", m.Titre)
		if slices.ContainsFunc(ici.Personnels, func(i json.RawMessage) bool {
			return memeJSON(brut, i) || memeJSON(brut, []byte(essais.JSONSansSecret(string(i))))
		}) {
			dejaLa(nom)
			continue
		}
		if reAdresseMasquee.Match(brut) {
			err = errAdresseMasquee
		} else {
			err = modeles.EnregistrerPerso(ctx, c.db, m, q.qui(), q.t)
		}
		note(nom, err)
	}

	// 2. Services attendus.
	for _, nom := range slices.Sorted(maps.Keys(x.Services)) {
		l := slices.Sorted(slices.Values(x.Services[nom]))
		if a, ok := ici.Services[nom]; ok && slices.Equal(a, l) {
			dejaLa(q.Tf("services attendus du modèle %s", nom))
			continue
		}
		note(q.Tf("services attendus du modèle %s", nom), modeles.DefinirServices(ctx, c.db, nom, l, q.qui(), q.t))
	}

	// 3. Modèles appliqués et seuils : une ligne de rapport par cible.
	machines, err := c.machines(ctx)
	if err != nil {
		note(q.T("modèles"), err)
		return
	}
	ids := map[string]int64{}
	for _, m := range machines {
		ids[m.Nom] = m.ID
	}
	la := map[string]modeleAttribueExport{}
	for _, a := range ici.Attribues {
		la[a.Cible+" "+a.Modele] = a
	}
	var cibles []string
	parCible := map[string][]modeleAttribueExport{}
	for _, a := range x.Attribues {
		if parCible[a.Cible] == nil {
			cibles = append(cibles, a.Cible)
		}
		parCible[a.Cible] = append(parCible[a.Cible], a)
	}
	for _, cible := range cibles {
		nom := q.Tf("modèles de %s", cible)
		if cible == modeles.PorteeParc {
			nom = q.T("seuils de tout le parc")
		}
		portee := cible
		if machine, ok := strings.CutPrefix(cible, "machine:"); ok {
			if ids[machine] == 0 {
				note(nom, errors.New("machine inconnue ici"))
				continue
			}
			portee = "machine:" + strconv.FormatInt(ids[machine], 10)
		}
		changes, echecs := 0, 0
		for _, a := range parCible[cible] {
			actuel := la[cible+" "+a.Modele]
			err := rendreAdresses(&a, actuel)
			if cleImport(a) != cleImport(actuel) {
				e := errors.New("état invalide")
				if a.Etat != "" { // vide : Definir retirerait le modèle
					e = modeles.Definir(ctx, c.db, portee, a.Modele, a.Etat, a.Seuils, a.Listes, q.qui(), q.t)
				}
				if e == nil {
					changes++
				}
				err = errors.Join(e, err)
			}
			if err != nil {
				echecs++
				note(nom+" ("+a.Modele+")", err)
			}
		}
		groupe, deGroupe := strings.CutPrefix(cible, "groupe:")
		if changes > 0 && deGroupe {
			if err := c.ajouterGroupe(ctx, q, groupe); err != nil {
				echecs++
				note(nom, err)
			}
		}
		switch {
		case changes > 0:
			note(nom, nil)
		case echecs == 0:
			dejaLa(nom)
		}
	}
	if x.Auto != ici.Auto {
		note(q.T("application automatique des modèles"), modeles.DefinirAuto(ctx, c.db, x.Auto, q.qui(), q.t))
	}
}

// rendreAdresses : une adresse masquée dans le fichier est remplacée par celle
// d'ici si c'est la même ; sinon la ligne est laissée de côté et signalée.
func rendreAdresses(a *modeleAttribueExport, actuel modeleAttribueExport) (err error) {
	a.Listes = maps.Clone(a.Listes)
	for nom, l := range a.Listes {
		var gardees []string
		for _, ligne := range l {
			if reAdresseMasquee.MatchString(ligne) && !slices.Contains(actuel.Listes[nom], ligne) {
				i := slices.IndexFunc(actuel.Listes[nom], func(x string) bool { return essais.TexteSansSecret(x) == ligne })
				if i < 0 {
					err = errAdresseMasquee
					continue
				}
				ligne = actuel.Listes[nom][i]
			}
			gardees = append(gardees, ligne)
		}
		if gardees == nil {
			gardees = []string{} // liste vide : pareil dans le fichier et en base
		}
		a.Listes[nom] = gardees
	}
	return err
}

// ajouterGroupe : un groupe du fichier, inconnu ici, entre dans la liste des
// groupes ; sans cela, ses modèles ne se verraient nulle part.
func (c *Console) ajouterGroupe(ctx context.Context, q *req, groupe string) error {
	l := c.lireListes(ctx)
	if slices.Contains(l.Groupes, groupe) {
		return nil
	}
	l.Groupes = append(l.Groupes, groupe)
	return c.ecrireListes(ctx, l, q)
}

// memeJSON : même contenu, sans tenir compte de l'ordre des champs.
func memeJSON(a, b []byte) bool {
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return false
	}
	return cleImport(x) == cleImport(y)
}
