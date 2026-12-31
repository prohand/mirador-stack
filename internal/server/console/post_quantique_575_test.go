// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"testing"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/flotte"
	essais "mirador-stack/internal/sondes"
)

// SPEC § 575 : liaison des agents sur la fiche et dans Santé de Mirador.
func TestLiaisonAgents(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "nas", "pve1", "vieux")
	b.executer(t, "UPDATE machines SET version_agent = '0.59.0'")
	b.executer(t, "UPDATE machines SET echange_tls = 'X25519MLKEM768' WHERE nom = 'nas'")
	b.executer(t, "UPDATE machines SET echange_tls = 'X25519' WHERE nom = 'pve1'")
	cl, _ := b.premierAdmin("admin", "un mot de passe long 1")
	_, corps, _ := b.get(cl, "/mirador-health")
	pageContient(t, corps, []string{"<b>1 / 2</b><small>post-quantique</small>", ">X25519MLKEM768</small>", "classique</span> <small class=\"doux\">X25519</small>", "inconnue"}, nil)
	for m, veut := range map[string]string{"nas": "post-quantique</span>", "pve1": "classique</span>", "vieux": "inconnue"} {
		_, corps, _ := b.get(cl, "/machines/"+m)
		pageContient(t, corps, []string{"Liaison avec le serveur", veut, "#post-quantique"}, nil)
	}
	// Agents plus anciens seulement : pas de compteur « 0 / 0 ».
	b.executer(t, "UPDATE machines SET echange_tls = ''")
	_, corps, _ = b.get(cl, "/mirador-health")
	pageContient(t, corps, []string{"inconnue"}, []string{"<small>post-quantique</small>"})
}

func TestPucePostQuantique(t *testing.T) {
	s := essais.Sonde{Nom: "site", Type: essais.HTTP, Cible: "https://site.example.org/"}
	for v, veut := range map[float64]string{1: "post-quantique : oui", 0: "post-quantique : non"} {
		_, _, p := pucesSondeL(i18n.FR, s, map[string]map[string]alertes.Echantillon{"pq": {"k": {Valeur: v}}}, "k", time.Now())
		if len(p) != 1 || p[0].Texte != veut || p[0].Classe != "" {
			t.Errorf("%v : %+v", v, p)
		}
	}
	if _, _, p := pucesSondeL(i18n.FR, s, nil, "k", time.Now()); len(p) != 0 {
		t.Errorf("collecteur plus ancien : %+v", p)
	}
}

// Fiche d'une sonde : la cible réglée compte, pas une ancienne.
func TestFicheSondePostQuantique(t *testing.T) {
	b := nouveauBanc(t)
	s := essais.Sonde{Nom: "site", Type: essais.HTTP, Cible: "https://site.example.org/", Depuis: essais.ServeurLocal}
	if err := flotte.EnregistrerSondes(t.Context(), b.db, []essais.Sonde{s}, "test", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	b.metriquesSimulees(t, []serieTest{
		{[]string{"__name__", "mirador_sonde_post_quantique", "instance", instanceServeur, "sonde", "site", "type", "http", "cible", s.Cible}, constante(0)},
		{[]string{"__name__", "mirador_sonde_post_quantique", "instance", instanceServeur, "sonde", "site", "type", "http", "cible", "https://avant.example.org/"}, constante(1)},
	})
	cl, _ := b.premierAdmin("admin", "un mot de passe long 1")
	_, corps, _ := b.get(cl, "/probes/site")
	pageContient(t, corps, []string{`<span class="puce-info">post-quantique : non</span>`}, []string{"post-quantique : oui"})
}
