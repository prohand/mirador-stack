// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/storage"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/cyber"
	"mirador-stack/internal/server/flotte"
)

// Relecture des pages Cybersécurité (SPEC § 625).

// enPanne : les mesures ne répondent plus.
func (b *banc) enPanne() (retablir func()) {
	avant := b.c.lecteur
	b.c.lecteur = alertes.NouveauLecteur(storage.QueryableFunc(func(int64, int64) (storage.Querier, error) {
		return nil, errors.New("mesures en panne")
	}), nil)
	return func() { b.c.lecteur = avant }
}

// Le rapport d'un mois ne se fige pas sur une lecture ratée : il dirait pour
// toujours « 0 accès à fermer ».
func TestRapportPasFigeSurUneLectureRatee(t *testing.T) {
	b, serie := bancMesures(t, "web1")
	_, debut, _ := bornesMois(b.h.maintenant().In(fuseau.Load()).Format("2006-01"))
	t0 := debut.Add(3 * time.Hour) // début du mois suivant : l'autre est fini
	b.h.avancer(t0.Sub(b.h.maintenant()))
	serie(1, "__name__", "mirador_compte_local_info", "instance", "web1", "compte", "lea", "etat", "ouvert")
	mois := debut.AddDate(0, 0, -1).Format("2006-01")
	parti, _ := json.Marshal([]Personne{{ID: "1", Nom: "Léa", Comptes: []string{"lea"}, Depart: debut.Add(-48 * time.Hour).Unix()}})
	b.executer(t, `INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, ?, 0, 't')`, clePersonnes, string(parti))
	b.executer(t, `INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, ?, 0, 't')`, clePointsDepuis, debut.AddDate(0, -2, 0).Unix())

	retablir := b.enPanne()
	if err := b.c.figerRapport(t.Context(), t0); err != nil {
		t.Fatal(err)
	}
	if r, _, _ := b.c.lireRapport(t.Context(), mois); r.Fini {
		t.Fatalf("figé sans les mesures : %+v", r)
	}
	retablir()
	b.h.avancer(2 * time.Minute) // les lectures ratées sont gardées quelques secondes
	if err := b.c.figerRapport(t.Context(), b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	if r, _, _ := b.c.lireRapport(t.Context(), mois); !r.Fini || len(r.Departs) != 1 || r.Departs[0].Reste != 1 {
		t.Errorf("mesures revenues : %+v", r)
	}
}

// Résumé de la semaine : une lecture ratée est dite, pas tue.
func TestResumeSecuriteLectureRatee(t *testing.T) {
	b, _ := bancMesures(t, "web1")
	m := b.h.maintenant()
	defer b.enPanne()()
	for l, attendu := range map[i18n.Langue]string{i18n.FR: "une partie n'a pas pu être lue", i18n.EN: "part of it could not be read"} {
		if s := b.c.ligneResumeSecurite(t.Context(), m.Add(-7*unJour), m, l); !strings.Contains(s, attendu) {
			t.Errorf("%q", s)
		}
	}
}

// Chronologie d'une étape : des lignes plus récentes d'un autre genre prennent
// toute la place, la page le dit.
func TestChronoEtapeCoupee(t *testing.T) {
	b := nouveauBanc(t)
	m := b.h.maintenant()
	evenement := func(genre, detail string, le time.Time) {
		b.executer(t, `INSERT INTO cyber_evenements(seau, type, machine, detail, n, premiere, derniere) VALUES (?, ?, 'web1', ?, 1, ?, ?)`, le.Unix(), genre, detail, le.Unix(), le.Unix())
	}
	lire := func() donneesChrono {
		return b.c.chronoCyber(&req{r: httptest.NewRequest("GET", "/cybersecurity?vue=chronologie&etape=TA0001", nil), t: m, l: i18n.FR})
	}
	evenement("sudo", "x", m.Add(-20*time.Hour))
	if d := lire(); d.Coupe {
		t.Error("une seule ligne, dite coupée")
	}
	for i := range maxChrono + 20 {
		evenement("sudo", fmt.Sprint(i), m.Add(-time.Duration(i)*time.Second))
	}
	if d := lire(); !d.Coupe || d.Total != 0 {
		t.Errorf("coupée %v, %d lignes", d.Coupe, d.Total)
	}
}

// « Garantie et fin de support » décoché : ses points partent sans être réglés.
func TestSupportDecochePasRegle(t *testing.T) {
	b := nouveauBanc(t)
	if b.c.genresEteints(t.Context())["support"] != !b.c.echeancesActif() {
		t.Error("état de départ")
	}
	if err := b.c.ecrireModules(context.Background(), ReglagesModules{Caches: []string{cleModuleEcheances}}, "test", "", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	if !b.c.genresEteints(t.Context())["support"] {
		t.Error("fonction éteinte, ses points seraient comptés « réglés »")
	}
}

// Trace acceptée, puis machine renommée : l'alerte ne revient pas, même avec
// une clé trop longue pour être réécrite.
func TestTraceAccepteeApresRenommage(t *testing.T) {
	b := nouveauBanc(t)
	x := cyber.Trace{Machine: "ancien", Genre: cyber.TraceTmp, Objet: "/tmp/" + strings.Repeat("dossier/", 40) + "outil"}
	p, _ := json.Marshal([]pointAccepte{{flotte.PointAccepte{Cle: coupeCle(x.Cle()), Machine: "nouveau", Avant: "ancien"}}})
	b.executer(t, `INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, ?, 0, 't')`, cleCyberAcceptes, string(p))
	accepte, err := TracesAcceptees(t.Context(), b.db)
	if err != nil {
		t.Fatal(err)
	}
	if x.Machine = "nouveau"; !accepte(x) {
		t.Error("trace acceptée avant le renommage, alerte revenue")
	}
	if x.Machine = "autre"; accepte(x) {
		t.Error("acceptée aussi sur une autre machine")
	}
}

// Comptes à personne : tous comptés, même ceux que la liste ne montre pas.
func TestComptesAPersonneTousComptes(t *testing.T) {
	b, serie := bancMesures(t, "web1")
	for i := range maxComptesNus + 40 {
		serie(1, "__name__", "mirador_compte_local_info", "instance", "web1", "compte", fmt.Sprintf("u%03d", i), "etat", "ouvert")
	}
	if v := b.c.vuePersonnes(t.Context(), "", b.h.maintenant()); v.NbLibres != maxComptesNus+40 || len(v.Comptes) != maxComptesNus {
		t.Errorf("%d à personne, %d montrés", v.NbLibres, len(v.Comptes))
	}
}
