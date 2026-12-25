// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/prometheus/prometheus/tsdb"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/auth"
	"mirador-stack/internal/server/base"
	"mirador-stack/internal/server/fluxbloques"
)

// Pages en direct (SPEC § 317) : un compte prend la moitié des places au
// plus ; un autre en trouve encore.
func TestPlacesFlux(t *testing.T) {
	p := nouvellesPlaces(2)
	demander := func(compte int64) (int, func()) {
		w := httptest.NewRecorder()
		q := &req{w: w, r: httptest.NewRequest(http.MethodGet, "/x", nil), u: auth.Utilisateur{ID: compte}}
		liberer, ok := placeFlux(q, p)
		if !ok {
			return w.Code, nil
		}
		return 0, liberer
	}
	_, l1 := demander(1)
	_, l2 := demander(1)
	if l1 == nil || l2 == nil {
		t.Fatal("places refusées")
	}
	if c, _ := demander(1); c != http.StatusTooManyRequests {
		t.Errorf("3e page du même compte : %d", c)
	}
	if c, l := demander(2); c != 0 || l == nil {
		t.Errorf("autre compte : %d", c)
	}
	l1()
	if c, _ := demander(1); c != 0 {
		t.Errorf("place rendue : %d", c)
	}
}

// Page quittée pendant un calcul partagé : rien d'incomplet n'est gardé pour
// les autres (SPEC § 317).
func TestCachesPageQuittee(t *testing.T) {
	b := nouveauBanc(t)
	db, err := tsdb.Open(t.TempDir(), nil, nil, tsdb.DefaultOptions(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	b.c.lecteur = alertes.NouveauLecteur(db, nil)
	quittee, stop := context.WithCancel(context.Background())
	stop()
	m := b.h.maintenant()
	b.c.previsionsDisques(quittee, "", m)
	b.c.previsionsRAID(quittee, m)
	b.c.annotationsMachine(quittee, "pc", m.Add(-time.Hour), m)
	b.c.resumeDe(quittee, &Tableau{Nom: "t"}, m)
	if n := len(b.c.prevDisques.tout) + len(b.c.annot.tout) + len(b.c.resumesTab.tout); n != 0 {
		t.Errorf("%d résultat(s) incomplet(s) gardé(s)", n)
	}
	b.c.previsionsDisques(context.Background(), "", m)
	if len(b.c.prevDisques.tout) != 1 {
		t.Error("résultat complet pas gardé")
	}
}

// Liste de blocage : la page quittée ne vide pas la liste, une base en
// erreur non plus ; sans liste précédente, c'est une erreur.
func TestListeBlocageLectureRatee(t *testing.T) {
	b := nouveauBanc(t)
	db, err := base.Ouvrir(t.TempDir() + "/flux.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m := b.h.maintenant()
	e, err := fluxbloques.Nouveau(context.Background(), fluxbloques.Options{DB: db, Maintenant: b.h.maintenant})
	if err != nil {
		t.Fatal(err)
	}
	b.c.opt.Flux = fluxbloques.NouveauFlux(e, e)
	r := blocageDefaut()
	r.Ajouts = []AjoutBlocage{{IP: "45.0.0.3", Jusqu: m.Add(time.Hour).Unix()}}
	if err := b.c.ecrireBlocage(context.Background(), r, "test", "test", "", m); err != nil {
		t.Fatal(err)
	}
	quittee, stop := context.WithCancel(context.Background())
	stop()
	if l, err := b.c.listeBlocage(quittee, m); err != nil || len(l.Publiees) != 1 {
		t.Fatalf("page quittée : %v %v", l, err)
	}
	db.Close()
	if l, err := b.c.listeBlocage(context.Background(), m.Add(time.Hour/2)); err != nil || len(l.Publiees) != 1 {
		t.Errorf("base en erreur : %v %v, liste précédente attendue", l, err)
	}
	b.c.blocage.oublier() // réglages changés : la précédente ne vaut plus
	if _, err := b.c.listeBlocage(context.Background(), m.Add(time.Hour/2)); err == nil {
		t.Error("liste vide rendue sans erreur")
	}
}
