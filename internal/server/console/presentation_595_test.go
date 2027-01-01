// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"io/fs"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/alertes"
)

// TestPresentation595 : sept points (SPEC § 595).
func TestPresentation595(t *testing.T) {
	lire := func(f string) string {
		g, err := fs.ReadFile(fichiers, f)
		if err != nil {
			t.Fatal(err)
		}
		return string(g)
	}
	// 1. Plus aucune unité « Gio » à l'écran ni dans les courbes.
	pages, err := fs.Glob(fichiers, "gabarits/pages/*.html")
	if err != nil {
		t.Fatal(err)
	}
	unites := regexp.MustCompile(`\b[KMGT]i(o|B)\b`)
	for _, f := range append(pages, "statique/graphes.js") {
		if x := unites.FindString(lire(f)); x != "" {
			t.Errorf("%s : %q, prendre Ko, Mo, Go", f, x)
		}
	}
	// 5 et 6. Bandeau commun, filtres qui agissent au choix.
	for page, attendus := range map[string][]string{
		"disques":      {`class="kpis kpis-disques"`, `{{if $d.Remplacer}} kpi-attention{{end}}`},
		"taille-vm":    {`class="kpis kpis-vm"`},
		"place-docker": {`class="kpis kpis-place"`},
		"envois":       {`name="canal" data-envoi-auto`, `name="statut" data-envoi-auto`},
		"evenements":   {`name="type" data-envoi-auto`, `name="periode" data-envoi-auto`, `name="auto" value="1" data-envoi-auto`},
		"cyber":        {`name="quoi" data-envoi-auto`, `name="ip" data-envoi-auto`},
		"crowdsec":     {`name="fin" data-envoi-auto`, `name="periode" data-envoi-auto`, `name="bannies" data-envoi-auto`},
	} {
		g := lire("gabarits/pages/" + page + ".html")
		for _, a := range attendus {
			if !strings.Contains(g, a) {
				t.Errorf("%s : %q absent", page, a)
			}
		}
		sans := strings.ReplaceAll(g, `<noscript><button class="secondaire">{{t "Filtrer"}}</button></noscript>`, "")
		if strings.Contains(sans, `{{t "Filtrer"}}</button>`) {
			t.Errorf("%s : bouton « Filtrer » encore montré", page)
		}
	}
}

// 2. Place prévue : ce qui n'est pas encore mesuré est dit, pas oublié.
func TestPlacePrevueNonMesuree(t *testing.T) {
	b := nouveauBanc(t)
	jours := alertes.Duree(7 * 24 * time.Hour)
	cons := Conservation{Brut: jours, Agrege: jours, Logs: jours}
	_, d := b.c.cartesConservation(EtatStockage{BrutParJour: 10, AgregeParJour: 10}, cons, time.Now())
	if len(d.NonMesures) != 1 || d.NonMesures[0] != "Logs" {
		t.Errorf("pas encore mesurés : %v, attendu les logs seuls", d.NonMesures)
	}
	if _, d = b.c.cartesConservation(EtatStockage{BrutParJour: 10, AgregeParJour: 10, LogsParJour: 10}, cons, time.Now()); len(d.NonMesures) != 0 {
		t.Errorf("tout est mesuré : %v", d.NonMesures)
	}
	// 7. Fiche d'un domaine : même chemin en haut que les autres fiches.
	r, err := http.NewRequest(http.MethodGet, "/domains/exemple.org", nil)
	if err != nil {
		t.Fatal(err)
	}
	if fil := b.c.filAriane(&req{r: r}, false); len(fil) != 1 || fil[0].Lien != "/domains" {
		t.Errorf("chemin de la fiche d'un domaine : %v", fil)
	}
}
