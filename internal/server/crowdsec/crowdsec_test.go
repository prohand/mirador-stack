// SPDX-License-Identifier: GPL-3.0-or-later

package crowdsec

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"mirador-stack/internal/server/base"
	"mirador-stack/internal/server/crowdsec/fausselapi"
)

func banc(t *testing.T) (*Suivi, *fausselapi.Serveur) {
	t.Helper()
	faux := &fausselapi.Serveur{Blanches: map[string]string{"198.51.100.0/28": "bureau"}}
	srv := httptest.NewTLSServer(faux)
	t.Cleanup(srv.Close)
	d := t.TempDir()
	db, err := base.Ouvrir(filepath.Join(d, "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := base.Migrer(t.Context(), db, filepath.Join(d, "copies")); err != nil {
		t.Fatal(err)
	}
	cs, err := base.Ouvrir(filepath.Join(d, "crowdsec.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	s := &Suivi{DB: cs, Reglages: db, Cle: []byte(strings.Repeat("k", 32)), Journal: slog.New(slog.NewTextHandler(io.Discard, nil)), HTTP: srv.Client()}
	regler(t, s, Reglage{Adresse: srv.URL, Compte: fausselapi.Compte}, fausselapi.MotDePasse)
	if err := s.Ouvrir(t.Context()); err != nil {
		t.Fatal(err)
	}
	return s, faux
}

func regler(t *testing.T, s *Suivi, r Reglage, mdp string) {
	t.Helper()
	var err error
	if r.MotDePasse, err = Chiffrer(s.Cle, mdp); err != nil {
		t.Fatal(err)
	}
	r.ID = 1
	b, _ := json.Marshal(Config{Serveurs: []Reglage{r}, Dernier: 1})
	if _, err := s.Reglages.Exec(`INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, ?, 0, 'test')
		ON CONFLICT(cle) DO UPDATE SET valeur = excluded.valeur`, CleReglage, string(b)); err != nil {
		t.Fatal(err)
	}
}

func tour(t *testing.T, s *Suivi, le time.Time) Etat {
	t.Helper()
	if err := s.Tour(t.Context(), le); err != nil {
		t.Fatal(err)
	}
	return s.Etat()
}

func ecrire(texte string) *Requete {
	r, err := LireRequete(texte, Contexte{Lieu: DansAlertes})
	if err != nil {
		panic(err)
	}
	return r
}

func series(s *Suivi) map[string]float64 {
	m := map[string]float64{}
	s.Series(func(nom string, v float64, _ ...string) { m[nom] = v })
	return m
}

func TestLectureCrowdsec(t *testing.T) {
	s, faux := banc(t)
	t0 := time.Now()
	ssh := map[string]string{"service": "ssh", "target_user": "root", "source_ip": "192.0.2.1", "inutile": "x"}
	faux.Ajouter(fausselapi.Alerte{T: t0.Add(-40 * 24 * time.Hour), Scenario: "crowdsecurity/vieux", Machine: "vps1", Valeur: "192.0.2.9", N: 3})
	faux.Ajouter(fausselapi.Alerte{T: t0.Add(-5 * time.Minute), Scenario: "crowdsecurity/ssh-bf", Machine: "vps1", Valeur: "192.0.2.1", Pays: "FR", AS: "Hébergeur", N: 6,
		Evenements: []map[string]string{ssh, ssh}, Decisions: []fausselapi.Decision{{Fin: t0.Add(4 * time.Hour)}}})
	faux.Ajouter(fausselapi.Alerte{T: t0.Add(-4 * time.Minute), Scenario: "crowdsecurity/http-probing", Machine: "vps2", Valeur: "192.0.2.2", Simulee: true, Decisions: []fausselapi.Decision{{Fin: t0.Add(time.Hour)}}})
	faux.Ajouter(fausselapi.Alerte{T: t0.Add(-3 * time.Minute), Scenario: "crowdsecurity/plage", Machine: "vps2", Valeur: "203.0.113.0/24", Portee: "Range", Decisions: []fausselapi.Decision{{Fin: t0.Add(time.Hour)}}})

	neuves := 0 // pour le direct (SPEC § 510) : une alerte relue n'est pas annoncée
	s.ApresAlertes = func(l []Alerte) { neuves += len(l) }
	e := tour(t, s, t0)
	if e.Erreur != "" || !e.Essaye || e.Le.IsZero() || len(e.Listes) != 1 || len(e.Listes[0].Lignes) != 1 || e.Listes[0].Lignes[0].Fin != 0 {
		t.Fatalf("état : %+v", e)
	}
	l, err := s.Alertes(t.Context(), Filtre{}, 0, 10)
	if err != nil || len(l) != 2 || l[0].Valeur != "203.0.113.0/24" || l[1].Pays != "FR" || !l[1].Bannie || len(l[1].Detail.Evenements) != 2 {
		t.Fatalf("alertes : %v %+v", err, l)
	}
	if x := l[1].Detail.Evenements[0]; x.Le == 0 || !slices.Equal(x.Infos, []Info{{"service", "ssh"}, {"target_user", "root"}}) {
		t.Errorf("événement : %+v", x)
	}
	if ds := s.Actives(t0); len(ds) != 2 { // la simulée ne bannit personne
		t.Fatalf("en cours : %+v", ds)
	}
	for ip, oui := range map[string]bool{"192.0.2.1": true, "::ffff:192.0.2.1": true, "203.0.113.77": true, "192.0.2.2": false, "x": false} {
		if (s.Active(ip, t0) != nil) != oui {
			t.Errorf("%s banni : %v attendu", ip, oui)
		}
	}
	une := neuves
	tour(t, s, t0)
	if une != neuves {
		t.Errorf("%d alertes annoncées, puis %d", une, neuves)
	}
	if m := series(s); m["mirador_crowdsec_joignable"] != 1 || m["mirador_crowdsec_bannissements"] != 2 || m["mirador_crowdsec_alertes_heure"] != 2 {
		t.Errorf("séries : %v", m)
	}

	// L'historique, trois jours à la fois, jusqu'à 90 jours.
	for range 31 {
		tour(t, s, t0)
	}
	if v, _ := s.valeur(t.Context(), "histo.1"); v != "fini" {
		t.Errorf("historique pas fini : %s", v)
	}
	if n, _, _, _ := s.Total(t.Context(), Filtre{}); n != 3 {
		t.Errorf("%d alertes, 3 attendues", n)
	}
	// Ensuite : un signe de vie et une petite lecture par minute.
	faux.Mu.Lock()
	faux.Demandes = nil
	faux.Mu.Unlock()
	tour(t, s, t0.Add(time.Minute))
	if len(faux.Demandes) != 2 || faux.Demandes[0] != "GET /v1/heartbeat" || !strings.Contains(faux.Demandes[1], "since=960s") {
		t.Errorf("demandes d'une minute : %q", faux.Demandes)
	}

	// Rien de neuf : rien d'écrit.
	var avant, apres int
	_ = s.DB.QueryRow(`SELECT total_changes()`).Scan(&avant)
	if err := s.garder(t.Context(), l, t0); err != nil {
		t.Fatal(err)
	}
	_ = s.DB.QueryRow(`SELECT total_changes()`).Scan(&apres)
	if avant != apres {
		t.Errorf("%d lignes réécrites pour rien", apres-avant)
	}

	rangs, err := s.Classer(t.Context(), Filtre{}, "machine", 5)
	if err != nil || len(rangs) != 2 || rangs[0].Nom != "vps1" || rangs[0].N != 2 {
		t.Errorf("classement : %v %+v", err, rangs)
	}
	if _, err := s.Classer(t.Context(), Filtre{}, "id; DROP TABLE alertes", 5); err == nil {
		t.Error("colonne libre acceptée")
	}
	tr, err := s.ParTranche(t.Context(), Filtre{}, t0.Add(-time.Hour).Unix(), 600, 6)
	if err != nil || tr[5].Avec != 2 {
		t.Errorf("tranches : %v %+v", err, tr)
	}
	for f, n := range map[Filtre]int{{Requete: ecrire("ssh")}: 1, {Requete: ecrire("%")}: 0, {Serveur: 1}: 3, {Serveur: 2}: 0, {Pays: "FR"}: 1, {Bannies: "non"}: 1, {Simulees: true}: 4, {Machine: "vps2"}: 1} {
		if x, _, _, err := s.Total(t.Context(), f); err != nil || x != n {
			t.Errorf("%+v : %d, %d attendu (%v)", f, x, n, err)
		}
	}
}

func TestBannirCrowdsec(t *testing.T) {
	s, faux := banc(t)
	t0 := time.Now()
	tour(t, s, t0)
	ip := func(x string) netip.Prefix { p, _ := netip.ParseAddr(x); return netip.PrefixFrom(p, p.BitLen()) }
	if err := s.Bannir(t.Context(), 0, Mesure{ip("192.0.2.50"), "ban", "essai", 4 * time.Hour}, t0); err != nil {
		t.Fatal(err)
	}
	if err := s.Bannir(t.Context(), 0, Mesure{netip.MustParsePrefix("203.0.113.0/24"), "ban", "plage", time.Hour}, t0); err != nil {
		t.Fatal(err)
	}
	var permise ErrPermise
	if err := s.Bannir(t.Context(), 0, Mesure{ip("198.51.100.3"), "ban", "x", time.Hour}, t0); !errors.As(err, &permise) || !strings.Contains(err.Error(), "bureau") {
		t.Errorf("liste blanche : %v", err)
	}
	for _, d := range []time.Duration{0, 2 * DureeMax} {
		if s.Bannir(t.Context(), 0, Mesure{ip("192.0.2.51"), "ban", "x", d}, t0) == nil {
			t.Errorf("durée %s acceptée", d)
		}
	}
	tour(t, s, t0.Add(10*time.Second))
	d := s.Active("192.0.2.50", t0)
	if d == nil || d.Origine != "cscli" || d.Scenario != "mirador : essai" || d.Machine != fausselapi.Compte {
		t.Fatalf("banni : %+v", d)
	}
	if x := s.Active("203.0.113.9", t0); x == nil || x.Genre != "ban" {
		t.Errorf("plage : %+v", x)
	}
	depuis := func(x string) int64 { return s.BannieDepuis(netip.MustParseAddr(x), t0) }
	if depuis("192.0.2.50") != d.Debut || depuis("203.0.113.9") == 0 || depuis("192.0.2.99") != 0 {
		t.Errorf("bannie depuis : %d (attendu %d), plage %d", depuis("192.0.2.50"), d.Debut, depuis("203.0.113.9"))
	}
	if n, err := s.Debannir(t.Context(), "192.0.2.50"); err != nil || n != 1 {
		t.Fatalf("débanni : %d %v", n, err)
	}
	if s.Active("192.0.2.50", t0) != nil {
		t.Error("encore banni juste après")
	}
	tour(t, s, t0.Add(20*time.Second)) // la lecture ne le remet pas
	if s.Active("192.0.2.50", time.Now()) != nil {
		t.Error("banni à nouveau après la lecture")
	}
	_, _, ds, err := s.Adresse(t.Context(), "192.0.2.50", t0.Add(-time.Hour), 5)
	if err != nil || len(ds) != 1 || !ds[0].Levee {
		t.Errorf("historique : %v %+v", err, ds)
	}
	// Débanni ailleurs (cscli) : vu à la lecture complète suivante.
	faux.Mu.Lock()
	for i := range faux.Alertes {
		faux.Alertes[i].T = t0.Add(-time.Hour) // hors de la lecture courte
		for j := range faux.Alertes[i].Decisions {
			faux.Alertes[i].Decisions[j].Fin = t0
		}
	}
	faux.Mu.Unlock()
	tour(t, s, t0.Add(rythmeActives+time.Minute))
	if n := len(s.Actives(t0)); n != 0 {
		t.Errorf("%d bannissements, plus aucun attendu", n)
	}
	// Version ancienne, sans listes blanches : bannir marche quand même.
	faux.Mu.Lock()
	faux.SansListes = true
	faux.Mu.Unlock()
	if err := s.Bannir(t.Context(), 0, Mesure{ip("192.0.2.60"), "ban", "x", time.Hour}, t0); err != nil {
		t.Error(err)
	}
	if e := tour(t, s, t0.Add(2*time.Hour)); e.Erreur != "" || !strings.Contains(e.ListesErreur, "1.6.8") {
		t.Errorf("version ancienne : %+v", e)
	}
}

func TestPannesCrowdsec(t *testing.T) {
	s, faux := banc(t)
	t0 := time.Now()
	faux.Ajouter(fausselapi.Alerte{T: t0, Scenario: "a", Valeur: "192.0.2.1", Decisions: []fausselapi.Decision{{Fin: t0.Add(time.Hour)}}})
	tour(t, s, t0)
	poser := func(f func()) { faux.Mu.Lock(); f(); faux.Mu.Unlock() }
	poser(func() { faux.Jeton++ }) // CrowdSec redémarré : un jeton neuf, sans erreur
	if e := tour(t, s, t0.Add(time.Minute)); e.Erreur != "" {
		t.Error(e.Erreur)
	}
	poser(func() { faux.Panne = 502 })
	e := tour(t, s, t0.Add(10*time.Minute))
	if e.Erreur != "CrowdSec : réponse 502" || e.Le.Unix() != t0.Add(time.Minute).Unix() || s.Active("192.0.2.1", t0) == nil {
		t.Errorf("panne : %+v", e)
	}
	if m := series(s); m["mirador_crowdsec_joignable"] != 0 || len(m) != 1 {
		t.Errorf("séries en panne : %v", m)
	}
	poser(func() { faux.Panne = 0; faux.Demandes = nil })
	tour(t, s, t0.Add(20*time.Minute)) // tout ce qui a été manqué est relu
	if !slices.ContainsFunc(faux.Demandes, func(x string) bool { return strings.Contains(x, "since=2040s") }) {
		t.Errorf("rattrapage : %q", faux.Demandes)
	}
	regler(t, s, Reglage{Adresse: s.Etat().Adresse, Compte: fausselapi.Compte}, "faux")
	if e := tour(t, s, t0.Add(21*time.Minute)); !strings.Contains(e.Erreur, "refuse le compte") || strings.Contains(e.Erreur, "faux-") {
		t.Errorf("mot de passe faux : %q", e.Erreur)
	}
	if _, err := s.Reglages.Exec(`DELETE FROM reglages WHERE cle = ?`, CleReglage); err != nil {
		t.Fatal(err)
	}
	if err := s.Retirer(t.Context(), 1); err != nil {
		t.Fatal(err)
	}
	if n, _, _, _ := s.Total(t.Context(), Filtre{Simulees: true}); n != 0 || len(s.Actives(t0)) != 0 {
		t.Error("données gardées après le retrait")
	}
}

// Une réponse coupée ne lève aucun bannissement et ne passe pas pour complète.
func TestReponseCoupee(t *testing.T) {
	for brut, ok := range map[string]bool{`null`: true, `[]`: true, `[{"id":1,"decisions":null,"inconnu":{"a":[1]}}]`: true, `[{"id":1}`: false, `[{"id":1,"decisions":[{"id":2}`: false, `{"message":"x"}`: false, `<html>`: false, ``: false} {
		if err := parcourir(strings.NewReader(brut), func(*alerteLAPI) error { return nil }); (err == nil) != ok {
			t.Errorf("%q : %v", brut, err)
		}
	}
	// Connexion perdue ou délai : l'adresse est bonne, ce n'est pas elle qu'il
	// faut vérifier (SPEC § 625).
	for brut, attendu := range map[string]error{`[{"id":1,"scenario":"ab`: errCoupee, `[{"id":1}`: errCoupee, `<html>`: errIllisible, `{"message":"x"}`: errIllisible} {
		if err := parcourir(strings.NewReader(brut), func(*alerteLAPI) error { return nil }); !errors.Is(err, attendu) {
			t.Errorf("%q : %v", brut, err)
		}
	}
	lente := io.MultiReader(strings.NewReader(`[{"id":1},`), iotest.ErrReader(context.DeadlineExceeded))
	if err := parcourir(lente, func(*alerteLAPI) error { return nil }); !errors.Is(err, errCoupee) {
		t.Errorf("délai : %v", err)
	}
	// Liste importée : 50 000 décisions dans une alerte.
	var b strings.Builder
	b.WriteString(`[{"id":7,"start_at":"2026-12-28T10:00:00Z","decisions":[`)
	for i := range 50_000 {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, `{"id":%d,"duration":"4h0m0s","type":"ban","scope":"Ip","value":"10.0.%d.%d","origin":"cscli-import"}`, i+10, i>>8, i&255)
	}
	b.WriteString(`]}]`)
	if err := parcourir(strings.NewReader(b.String()), func(a *alerteLAPI) error {
		if len(a.Decisions) != maxParAlrt || a.Reste != 48_000 {
			t.Errorf("%d gardées, %d en plus", len(a.Decisions), a.Reste)
		}
		return nil
	}); err != nil {
		t.Error(err)
	}
}

func TestAdresseCrowdsec(t *testing.T) {
	for _, x := range []struct {
		s     string
		prive bool
		veut  string
	}{
		{"crowdsec.example.org", false, "https://crowdsec.example.org"}, {"https://X.example.org/lapi/", false, "https://x.example.org/lapi"}, {"https://x.example.org/v1/", false, "https://x.example.org"},
		{"http://10.0.0.5:8080/", true, "http://10.0.0.5:8080"}, {"http://10.0.0.5:8080", false, ""}, {"https://a:b@x.example.org", false, ""}, {"ftp://x", true, ""}, {"https://x?a=1", false, ""}, {"", false, ""},
	} {
		if r, err := Adresse(x.s, x.prive); r != x.veut || (err == nil) != (x.veut != "") {
			t.Errorf("%q : %q %v", x.s, r, err)
		}
	}
}

// Où mirador accepte de se connecter.
func TestAdressesPermises(t *testing.T) {
	joindre := func(adresse string, prive bool) error {
		ctx, fin := context.WithTimeout(t.Context(), 300*time.Millisecond)
		defer fin()
		_, err := nouveauClient(cible{Adresse: adresse, Prive: prive}, nil).connecter(ctx)
		return err
	}
	refuse := func(err error) bool { return err != nil && strings.Contains(err.Error(), "refusée (CrowdSec)") }
	for _, x := range []struct {
		a      string
		prive  bool
		refuse bool
	}{
		{"https://10.255.255.1", false, true}, {"https://10.255.255.1", true, false}, {"http://10.255.255.1", true, false},
		{"http://169.254.169.254", true, true}, {"http://127.0.0.1:1", true, true},
		{"http://8.8.8.8", true, true}, // en clair sur Internet
	} {
		if err := joindre(x.a, x.prive); refuse(err) != x.refuse {
			t.Errorf("%s (privé %v) : %v", x.a, x.prive, err)
		}
	}
}

func TestSilenceEtPic(t *testing.T) {
	s, faux := banc(t)
	t0 := time.Now()
	for i := range 100 { // 20 par jour, plus rien depuis 26 heures
		faux.Ajouter(fausselapi.Alerte{T: t0.Add(-26*time.Hour - time.Duration(i)*72*time.Minute), Scenario: "a", Valeur: fmt.Sprintf("192.0.2.%d", i)})
	}
	var e Etat
	for range 4 {
		e = tour(t, s, t0)
	}
	if !e.Silence || e.Habitude < 0.5 || e.Habitude > 1 || series(s)["mirador_crowdsec_silence"] != 1 {
		t.Errorf("silence : %+v", e)
	}
	faux.Ajouter(fausselapi.Alerte{T: t0, Scenario: "a", Valeur: "192.0.2.200"})
	if e = tour(t, s, t0.Add(time.Minute)); e.Silence || e.Heure != 1 {
		t.Errorf("revenu : %+v", e)
	}
}

func TestPurgeCrowdsec(t *testing.T) {
	s, _ := banc(t)
	t0 := time.Now()
	l := []Alerte{{ID: 1, T: t0.Add(-100 * 24 * time.Hour).Unix()}, {ID: 2, T: t0.Add(-40 * 24 * time.Hour).Unix(), Detail: Detail{Contexte: []Info{{"a", "b"}}}}, {ID: 3, T: t0.Unix(), Detail: Detail{Contexte: []Info{{"a", "b"}}}}}
	if err := errors.Join(s.garder(t.Context(), l, t0), s.purger(t.Context(), t0)); err != nil {
		t.Fatal(err)
	}
	r, err := s.Alertes(t.Context(), Filtre{}, 0, 9)
	if err != nil || len(r) != 2 || len(r[0].Detail.Contexte) != 1 || len(r[1].Detail.Contexte) != 0 {
		t.Errorf("%v %+v", err, r)
	}
}

// Page ouverte (SPEC § 525) : les alertes neuves arrivent entre deux tours, et
// un changement n'est annoncé qu'une fois.
func TestLectureRapide(t *testing.T) {
	s, faux := banc(t)
	t0 := time.Now()
	dits := 0
	s.ApresChange = func() { dits++ }
	if err := s.rapide(t.Context(), t0); err != nil || s.Etat().Essaye {
		t.Fatalf("lecture rapide avant le premier tour : %v", err)
	}
	dits = 0
	tour(t, s, t0)
	if dits > 1 {
		t.Errorf("premier tour annoncé %d fois", dits)
	}
	dits = 0
	tour(t, s, t0.Add(time.Minute))
	if err := s.rapide(t.Context(), t0.Add(75*time.Second)); err != nil || dits != 0 {
		t.Fatalf("rien de neuf : %d annonces, %v", dits, err)
	}
	faux.Ajouter(fausselapi.Alerte{T: t0, Scenario: "crowdsecurity/ssh-bf", Machine: "vps1", Valeur: "192.0.2.7", N: 6, Decisions: []fausselapi.Decision{{Fin: t0.Add(4 * time.Hour)}}})
	for range 3 {
		if err := s.rapide(t.Context(), t0.Add(90*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	if dits != 1 || s.Active("192.0.2.7", t0.Add(91*time.Second)) == nil || s.Etat().Heure != 1 {
		t.Errorf("alerte neuve : %d annonces, état %+v", dits, s.Etat())
	}
	if s.regarde(t0) {
		t.Error("page fermée, lecture rapide quand même")
	}
	s.Regarder(t0)
	if !s.regarde(t0.Add(30*time.Second)) || s.regarde(t0.Add(time.Minute)) {
		t.Error("page ouverte : durée de la lecture rapide")
	}
}
