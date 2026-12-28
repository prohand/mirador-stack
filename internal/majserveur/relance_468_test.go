// SPDX-License-Identifier: GPL-3.0-or-later

package majserveur

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// dockerPanne : des commandes échouent ; comme le vrai, plus rien ne marche
// quand le délai du contexte est passé.
type dockerPanne struct {
	*dockerSimule
	panne map[string]func() // début de commande → effet, puis erreur
}

func (d *dockerPanne) Lancer(ctx context.Context, args ...string) (string, error) {
	l := strings.Join(args, " ")
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	for debut, effet := range d.panne {
		if strings.HasPrefix(l, debut) {
			effet()
			return "", errors.New("en panne")
		}
	}
	return d.dockerSimule.Lancer(ctx, args...)
}

// Mise à jour abandonnée avant tout changement : le serveur est relancé, même
// si le délai global vient d'expirer ; sinon l'état le dit (SPEC § 468).
func TestRelanceApresEchec(t *testing.T) {
	for _, x := range []struct {
		nom, panne string
		sansUp     bool
		attendu    string
	}{
		{"copie", "cp ", false, "copie de la base impossible, serveur relancé sans changement"},
		{"arrêt", "compose stop", false, "arrêt du serveur impossible, serveur relancé sans changement"},
		{"copie et relance", "cp ", true, "n'a PAS pu être relancé"},
	} {
		t.Run(x.nom, func(t *testing.T) {
			b := nouveauBanc(t)
			ctx, expire := context.WithCancel(t.Context())
			defer expire()
			d := &dockerPanne{b.d, map[string]func(){x.panne: expire}}
			if x.sansUp {
				d.panne["compose up"] = func() {}
			}
			b.h.Docker = d
			b.publier(t, "0.6.0")
			b.demander(t, "0.6.0")
			if b.h.Appliquer(ctx) == nil {
				t.Fatal("réussie")
			}
			if e := b.etat(t); e.Etat != EtatEchec || !strings.Contains(e.Message, x.attendu) {
				t.Errorf("état : %+v", e)
			}
			if relance := strings.Contains(strings.Join(b.d.appels, "\n"), "compose up"); relance == x.sansUp {
				t.Errorf("relancé : %v", relance)
			}
		})
	}
}

// Retour arrière sans la base d'avant : dit dans le message final.
func TestRetourSansBase(t *testing.T) {
	b := nouveauBanc(t)
	b.d.demarre["0.6.0"] = false
	d := &dockerPanne{b.d, map[string]func(){}}
	d.panne["cp -a "+b.h.R.DossierSauvegardes] = func() {}
	b.h.Docker = d
	b.publier(t, "0.6.0")
	b.demander(t, "0.6.0")
	if b.h.Appliquer(t.Context()) == nil {
		t.Fatal("réussie")
	}
	if e := b.etat(t); !strings.Contains(e.Message, "base d'avant NON remise") {
		t.Errorf("état : %+v", e)
	}
}
