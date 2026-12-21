// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Groupes par état de la page Éléments (SPEC § 272) : problèmes ouverts,
// « Au repos » et « Tout va bien » repliés sauf recherche, sorte ou étiquette.
func TestGroupesElements(t *testing.T) {
	lignes := []element{
		{Nom: "a", Classe: "cr", Etat: "Échec"}, {Nom: "b", Classe: "av", Etat: "Lente"},
		{Nom: "c", Classe: "mu", Etat: "Pas encore d'essai"}, {Nom: "d", Classe: "mu", Etat: "Pas encore d'essai"},
		{Nom: "e", Classe: "mu", Etat: "En pause"}, {Nom: "f", Classe: "ma", Etat: "Maintenance"},
		{Nom: "g", Classe: "mu", Etat: "Muette"}, {Nom: "h", Classe: "ok", Etat: "En ligne"},
	}
	g := groupesElements(lignes, false)
	if len(g) != 3 || g[0].Cle != "pb" || g[1].Cle != "repos" || g[2].Cle != "ok" {
		t.Fatalf("groupes : %+v", g)
	}
	if len(g[0].Lignes) != 2 || len(g[1].Lignes) != 5 || len(g[2].Lignes) != 1 {
		t.Errorf("lignes : %d, %d, %d", len(g[0].Lignes), len(g[1].Lignes), len(g[2].Lignes))
	}
	if !g[0].Ouvert || g[1].Ouvert || g[2].Ouvert {
		t.Error("seul « À regarder » doit être ouvert")
	}
	// Détail du repos : 3 états au plus, le plus courant d'abord.
	if len(g[1].Detail) != 3 || g[1].Detail[0] != (compteEtat{"Pas encore d'essai", 2}) {
		t.Errorf("détail : %+v", g[1].Detail)
	}
	for _, x := range groupesElements(lignes, true) {
		if !x.Ouvert {
			t.Errorf("%s fermé malgré une recherche", x.Cle)
		}
	}
	if groupesElements(nil, false) != nil {
		t.Error("aucune ligne : aucun groupe")
	}
}

// Rendu de la page (SPEC § 272) : titre en info-bulle, champs sans
// libellé au-dessus, sorte sous le nom, pastille pour les problèmes seulement.
func TestGabaritElementsSimple(t *testing.T) {
	b := nouveauBanc(t)
	lignes := []element{
		{Nom: "pve1", Sorte: sorteMachine, Classe: "cr", Etat: "Critique", Lien: "/machines/pve1"},
		{Nom: "PING", Sorte: sorteSonde + " ping", Classe: "mu", Etat: "Pas encore d'essai", Lien: "/probes/PING"},
		{Nom: "fw", Sorte: sorteEquipement, Classe: "ok", Etat: "En ligne", Lien: "/machines/fw"},
	}
	d := donneesElements{Lignes: lignes, Compte: map[string]int{"": 3}, Page: 1, Pages: 1, Total: 3, Groupes: groupesElements(lignes, false)}
	w := httptest.NewRecorder()
	b.c.pages.executer(w, http.StatusOK, "elements", Page{CSRF: "jeton", Admin: true, D: d})
	p := w.Body.String()
	for _, attendu := range []string{
		`<h1 title="Tout ce que mirador surveille`,
		`aria-label="Chercher" placeholder="Chercher : nom, état, machine liée…"`,
		`<details class="carte groupe-elements g-pb" open><summary><b>À regarder</b> <span class="nb">1</span>`,
		`<details class="carte groupe-elements g-repos"><summary><b>Au repos</b> <span class="nb">1</span><small class="detail-groupe">Pas encore d'essai 1</small>`,
		`<details class="carte groupe-elements g-ok"><summary>`,
		`<strong>pve1</strong></a> <small class="sorte-elt">Machine</small>`,
		`<span class="pastille erreur">Critique</span>`,
		`<span class="etat-repos">Pas encore d'essai</span>`,
		`<span class="etat-ok">En ligne</span>`,
	} {
		if !strings.Contains(p, attendu) {
			t.Errorf("%q absent", attendu)
		}
	}
	for _, absent := range []string{`<p class="sous">`, `<th>Sorte</th>`, `data-cartes`, `<label>Chercher`} {
		if strings.Contains(p, absent) {
			t.Errorf("%q encore présent", absent)
		}
	}
}
