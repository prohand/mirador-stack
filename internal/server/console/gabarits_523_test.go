// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"errors"
	"html/template"
	"io"
	"runtime"
	"sync"
	"testing"

	"mirador-stack/internal/i18n"
)

// SPEC § 523 : les pages sont préparées à leur première ouverture. Ce test les
// prépare toutes, dans les deux langues : une faute de gabarit se voit ici.
// L'échappement (fautes de contexte HTML) ne se fait qu'à l'affichage : chaque
// page est affichée sans données.
func TestToutesLesPages(t *testing.T) {
	for _, l := range []i18n.Langue{i18n.FR, i18n.EN} {
		g, err := chargerGabarits(l)
		if err != nil {
			t.Fatal(err)
		}
		if len(g.noms) < 100 {
			t.Errorf("%d pages trouvées", len(g.noms))
		}
		for nom := range g.noms {
			p, err := g.page(nom)
			if err != nil {
				t.Errorf("%s : %v", l, err)
				continue
			}
			// Erreur d'échappement seulement : sans données, l'affichage lui-même
			// échoue souvent, c'est normal.
			var faute *template.Error
			if err := p.Execute(io.Discard, nil); errors.As(err, &faute) {
				t.Errorf("%s, %s : %v", l, nom, err)
			}
		}
		if len(g.prets) != maxPagesPretes {
			t.Errorf("%d pages gardées, %d au plus attendues", len(g.prets), maxPagesPretes)
		}
		if p, err := g.page("inconnue"); p != nil || err != nil {
			t.Error("page inconnue")
		}
	}
}

// La page la moins demandée est oubliée, jamais celle qu'on vient d'ouvrir ;
// plusieurs demandes à la fois.
func TestPagesOubliees(t *testing.T) {
	g, err := chargerGabarits(i18n.FR)
	if err != nil {
		t.Fatal(err)
	}
	garde, _ := g.page("accueil")
	var tous sync.WaitGroup
	for nom := range g.noms {
		tous.Go(func() { _, _ = g.page(nom) })
		tous.Go(func() { _, _ = g.page("accueil") })
	}
	tous.Wait()
	if p, _ := g.page("accueil"); p != garde {
		t.Error("page très demandée oubliée")
	}
}

func BenchmarkPreparerPage(b *testing.B) {
	g, err := chargerGabarits(i18n.FR)
	if err != nil {
		b.Fatal(err)
	}
	for b.Loop() {
		t, err := g.preparer(g.noms["machines"])
		if err != nil {
			b.Fatal(err)
		}
		runtime.KeepAlive(t)
	}
}
