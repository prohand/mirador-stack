// SPDX-License-Identifier: GPL-3.0-or-later

package console

// Actions de masse de la page Machines (SPEC § 141, maquette validée le
// 27/11) : approuver toutes les machines en attente (site, type et groupe
// gardés), actualiser, changer site / type / groupe, assigner une version
// (code 2FA, comme sur la page des mises à jour). Rien n'est exécuté sur les
// machines : seuls la configuration et l'inventaire du serveur changent.

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"mirador-stack/internal/server/flotte"
)

// garderValeur : choix « ne pas changer » des listes de l'action de masse.
const garderValeur = "="

// maxMasse : machines traitées par une action (formulaire borné).
const maxMasse = 5000

func (c *Console) postMachinesMasse(q *req) {
	ctx := q.r.Context()
	f := func(k string) string { return strings.TrimSpace(q.r.PostFormValue(k)) }
	noms := q.r.PostForm["m"]
	if len(noms) > maxMasse {
		c.retour(q, "/machines", fmt.Errorf("au plus %d machines par action", maxMasse), "")
		return
	}
	ms, err := c.machines(ctx)
	if err != nil {
		c.retour(q, "/machines", err, "")
		return
	}
	parNom := map[string]flotte.InfoMachine{}
	for _, m := range ms {
		parNom[m.Nom] = m
	}
	choisies := func() ([]flotte.InfoMachine, error) {
		var out []flotte.InfoMachine
		for _, n := range noms {
			m, ok := parNom[n]
			if !ok || m.Statut != "approuvee" {
				return nil, fmt.Errorf("machine %q inconnue ou pas approuvée", n)
			}
			out = append(out, m)
		}
		if len(out) == 0 {
			return nil, errors.New("aucune machine cochée")
		}
		return out, nil
	}
	var errs []error
	n := 0
	ok := ""
	switch f("action") {
	case "approuver_tout":
		if e := c.verifierCode(q); e != nil {
			c.retour(q, "/machines", e, "")
			return
		}
		// Seulement les demandes vues à l'écran (identifiant ≤ jusqua) : une
		// demande arrivée entre-temps attend un autre clic (revue du 09/12, M3).
		jusqua, e := strconv.ParseInt(f("jusqua"), 10, 64)
		if e != nil || jusqua <= 0 {
			c.retour(q, "/machines", errors.New("liste des machines en attente périmée : recharger la page"), "")
			return
		}
		for _, m := range ms {
			if m.Statut == "en_attente" && m.ID <= jusqua {
				if e := flotte.Approuver(ctx, c.db, m.Nom, true, q.qui(), q.t); e != nil {
					errs = append(errs, fmt.Errorf("%s : %w", m.Nom, e))
					continue
				}
				n++
			}
		}
		// Marques « (s) » accordées à l'affichage (flash), après traduction.
		ok = fmt.Sprintf("%d machine(s) approuvée(s) : elles reçoivent leur token à la prochaine demande", n)
		if n == 1 {
			ok = fmt.Sprintf("%d machine(s) approuvée(s) : elle reçoit son token à la prochaine demande", n)
		}
	case "actualiser":
		sel, e := choisies()
		if e != nil {
			c.retour(q, "/machines", e, "")
			return
		}
		for _, m := range sel {
			flotte.DemanderActualisation(m.ID, q.t)
			n++
		}
		ok = fmt.Sprintf("%d machine(s) actualisée(s) : configuration relue dans la seconde (agents en attente)", n)
	case "etiquettes":
		sel, e := choisies()
		if e == nil {
			e = c.verifierCode(q)
		}
		if e != nil {
			c.retour(q, "/machines", e, "")
			return
		}
		l := c.lireListes(ctx)
		for _, m := range sel {
			site, env, groupe := f("site"), f("env"), f("groupe")
			if site == garderValeur {
				site = m.Site
			}
			if env == garderValeur {
				env = m.Env
			}
			if groupe == garderValeur {
				groupe = m.Groupe
			}
			if site == m.Site && env == m.Env && groupe == m.Groupe {
				continue
			}
			if e := l.verifierChoix(site, env, groupe, m.Site, m.Env, m.Groupe); e != nil {
				errs = append(errs, e)
				break
			}
			if e := flotte.DefinirEtiquettes(ctx, c.db, m.Nom, site, env, groupe, q.qui(), q.t); e != nil {
				errs = append(errs, fmt.Errorf("%s : %w", m.Nom, e))
				continue
			}
			n++
		}
		ok = fmt.Sprintf("site, type ou groupe changé sur %d machine(s)", n)
	case "version":
		sel, e := choisies()
		if e == nil {
			e = c.verifierCode(q)
		}
		v := f("version")
		if e == nil && v != "" {
			vs, _ := flotte.ListerVersions(ctx, c.db)
			if !slices.ContainsFunc(vs, func(x flotte.VersionPubliee) bool { return x.Version == v }) {
				e = fmt.Errorf("version %q inconnue", v)
			}
		}
		if e != nil {
			c.retour(q, "/machines", e, "")
			return
		}
		for _, m := range sel {
			if err := flotte.DefinirCible(ctx, c.db, m.ID, v, q.qui(), q.t); err != nil {
				errs = append(errs, fmt.Errorf("%s : %w", m.Nom, err))
				continue
			}
			n++
		}
		ok = fmt.Sprintf("version %s assignée à %d machine(s) (mise à jour dans la fenêtre horaire)", v, n)
		if v == "" {
			ok = fmt.Sprintf("version propre retirée sur %d machine(s) : elles suivent la version du parc", n)
		}
	default:
		errs = append(errs, errors.New("action inconnue"))
	}
	c.retour(q, "/machines", errors.Join(errs...), ok)
}
