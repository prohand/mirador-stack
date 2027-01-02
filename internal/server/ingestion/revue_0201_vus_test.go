// SPDX-License-Identifier: GPL-3.0-or-later

package ingestion

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"mirador-stack/internal/server/stockage"
)

// Écriture de « vue à » en échec : rien n'est perdu, et rien de plus récent
// n'est remplacé.
func TestVusGardesApresUnEchec(t *testing.T) {
	b := nouveauBanc(t, nil)
	if c := b.metriques(tokenPC, requeteSimple(reception.UnixMilli()), "ip", "203.0.113.50"); c != http.StatusNoContent {
		t.Fatal(c)
	}
	a := b.g.Auth()
	a.NoterVuEquipement("nouveau", 1000)
	coupe, annuler := context.WithCancel(context.Background())
	annuler()
	if a.EcrireVus(coupe) == nil {
		t.Fatal("écriture réussie avec un contexte fini")
	}
	a.NoterVuEquipement("nouveau", 2000)
	a.remettreVus(nil, map[string]int64{"nouveau": 1000})
	if err := a.EcrireVus(context.Background()); err != nil {
		t.Fatal(err)
	}
	for nom, attendu := range map[string]int64{"pc": reception.Unix(), "nouveau": 2000} {
		var vu int64
		if err := b.db.QueryRow(`SELECT vu_le FROM machines WHERE nom = ?`, nom).Scan(&vu); err != nil || vu != attendu {
			t.Errorf("%s : vu_le = %d, attendu %d (%v)", nom, vu, attendu, err)
		}
	}
}

type metriquesPleines struct{ stockage.Metriques }

func (metriquesPleines) Ecrire(context.Context, []stockage.Serie) error {
	return errors.New("disque plein")
}

// Rien d'écrit : l'équipement relevé par le collecteur n'est pas « vu ».
func TestEquipementPasVuSansEcriture(t *testing.T) {
	for _, plein := range []bool{true, false} {
		b := nouveauBanc(t, func(o *Options) {
			if plein {
				o.Metriques = metriquesPleines{o.Metriques}
			}
		})
		if _, err := b.db.Exec(`INSERT INTO machines(id, nom, statut, type, cree_le) VALUES (9, 'switch', 'approuvee', 'equipement', 1)`); err != nil {
			t.Fatal(err)
		}
		if _, err := b.db.Exec(`INSERT INTO equipements_collecteur(machine_id, collecteur_id, rattache_le) VALUES (9, 4, 1)`); err != nil {
			t.Fatal(err)
		}
		attendu, code := reception.Unix(), http.StatusNoContent
		if plein {
			attendu, code = 0, http.StatusServiceUnavailable
		}
		if c := b.metriques(tokenCollecteur, requeteSimple(reception.UnixMilli(), [2]string{"instance", "switch"})); c != code {
			t.Fatal(c)
		}
		if err := b.g.Auth().EcrireVus(context.Background()); err != nil {
			t.Fatal(err)
		}
		var vu int64
		_ = b.db.QueryRow(`SELECT vu_le FROM machines WHERE id = 9`).Scan(&vu)
		if vu != attendu {
			t.Errorf("disque plein %v : vu_le = %d, attendu %d", plein, vu, attendu)
		}
	}
}
