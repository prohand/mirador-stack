// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/i18n"
)

// Lecteurs de la liste : nom et paquets dits par le script, retard selon le
// rythme habituel, gardés après un redémarrage du serveur (SPEC § 326).
func TestLecteursBlocage(t *testing.T) {
	b := nouveauBanc(t)
	ctx := context.Background()
	m := b.h.maintenant()
	r := blocageDefaut()
	r.Actif = true
	jeton, empreinte, _ := nouveauJetonBlocage()
	r.Jeton = empreinte
	if err := b.c.ecrireBlocage(ctx, r, "test", "test", "", m); err != nil {
		t.Fatal(err)
	}
	lire := func(fin string) int {
		code, _, _ := b.get(b.client(), "/blocklist/"+jeton+".txt"+fin)
		return code
	}
	if lire("?plages=1&nom=vps1&bloques=120") != http.StatusOK || lire("?nom=%3Cb%3E&bloques=-5") != http.StatusOK {
		t.Fatal("lecture refusée")
	}
	if code, _, _ := b.get(b.client(), "/blocklist/faux.txt?nom=pirate"); code != http.StatusNotFound {
		t.Fatalf("mauvais jeton : %d", code)
	}
	vus := b.c.lecteursVus(ctx, nil, m)
	if len(vus) != 2 || !vus[0].Essai || !vus[1].Essai {
		t.Fatalf("lecteurs : %+v", vus)
	}
	if x := b.c.RetardsBlocage(ctx, m.Add(5*time.Hour)); len(x) != 0 {
		t.Errorf("essai isolé suivi : %v", x)
	}
	ip := netip.MustParseAddr("198.51.100.4")
	for k := 1; k <= 8; k++ { // toutes les 15 min pendant 2 h
		b.c.noterLecture(ctx, "vps1", ip, 10, 2, m.Add(time.Duration(k)*15*time.Minute))
	}
	for k := range 5 { // une fois par jour
		b.c.noterLecture(ctx, "opnsense", ip, 0, 0, m.Add(time.Duration(k-4)*unJour))
	}
	// Redémarrage : relus dans la base (écriture au plus toutes les 10 min).
	b.c.lecteursBlocage = lecteursBlocage{}
	b.c.chargerLecteurs(ctx, m.Add(2*time.Hour))
	etat := func(d time.Duration) string {
		x := b.c.RetardsBlocage(ctx, m.Add(d))
		return fmt.Sprint(x["vps1"], x["opnsense"])
	}
	if e := etat(4 * time.Hour); e != "false false" {
		t.Errorf("après 2 h sans lecture : %s", e)
	}
	if e := etat(6 * time.Hour); e != "true false" {
		t.Errorf("après 4 h : %s", e)
	}
	if e := etat(5 * unJour); e != "true true" {
		t.Errorf("après 5 jours : %s", e)
	}
	// Serveur arrêté 2 jours : personne n'est en retard à son retour.
	b.c.lecteursBlocage = lecteursBlocage{}
	b.c.chargerLecteurs(ctx, m.Add(2*unJour))
	if e := etat(2*unJour + time.Hour); e != "false false" {
		t.Errorf("après un arrêt du serveur : %s", e)
	}
	for _, v := range b.c.lecteursVus(ctx, nil, m.Add(2*time.Hour)) {
		if v.Nom == "vps1" && (v.Paquets < 190 || v.IP != "198.51.100.4") {
			t.Errorf("vps1 : %+v", v)
		}
	}
	if s := b.c.ligneResumeBlocage(ctx, m.Add(2*time.Hour), i18n.FR); !strings.Contains(s, "0 publiée(s), 0 à confirmer, ") || !strings.Contains(s, " paquets bloqués par vos VPS") {
		t.Errorf("résumé de la semaine : %q", s)
	}
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	b.post(cl, "/blocked-flows/block", url.Values{"csrf": {b.csrf(cl, "/blocked-flows?vue=blocage")}, "action": {"oublier_lecteur"}, "lecteur": {"vps1"}})
	if _, ok := b.c.RetardsBlocage(ctx, m.Add(6*time.Hour))["vps1"]; ok {
		t.Error("vps1 encore suivi")
	}
	// Bornés : 50 au plus, un nom faux est ignoré.
	for i := range 70 {
		b.c.noterLecture(ctx, fmt.Sprintf("n%d", i), ip, 0, 3, m.Add(time.Duration(i)*time.Second))
	}
	if n := len(b.c.lecteursVus(ctx, nil, m)); n > maxLecteursBlocage {
		t.Errorf("%d lecteurs", n)
	}
}

// Durée au choix, plus longue quand l'adresse revient.
func TestDureeBlocage(t *testing.T) {
	m := time.Unix(1_800_000_000, 0)
	var r ReglageBlocage
	jours := func(choix string, t0 time.Time) int64 {
		if err := r.bloquer(&r.Ajouts, "45.0.0.1", "admin", choix, t0, 10); err != nil {
			t.Fatal(err)
		}
		return (r.Ajouts[len(r.Ajouts)-1].Jusqu - t0.Unix()) / 86400
	}
	if a, p := jours("auto", m), jours("auto", m.Add(time.Hour)); a != 7 || p != 7 {
		t.Errorf("1er blocage puis prolongé : %d, %d jours", a, p)
	}
	t2 := m.Add(10 * unJour)
	if a := jours("", t2); a != 30 || r.Passees["45.0.0.1"].N != 2 {
		t.Errorf("2e blocage : %d jours, %+v", a, r.Passees)
	}
	t3 := t2.Add(40 * unJour)
	if a := jours("auto", t3); a != 90 {
		t.Errorf("3e blocage : %d jours", a)
	}
	if a := jours("1", t3.Add(100*unJour)); a != 1 {
		t.Errorf("1 jour : %d", a)
	}
	if a := jours("auto", t3.Add(300*unJour)); a != 7 {
		t.Errorf("après 90 jours sans blocage : %d jours", a)
	}
	jours("toujours", m)
	if r.Ajouts[len(r.Ajouts)-1].Jusqu != toujoursBlocage {
		t.Error("toujours")
	}
	if r.bloquer(&r.Ajouts, "45.0.0.2", "admin", "999", m, 10) == nil {
		t.Error("durée inconnue acceptée")
	}
	// Liste pleine : celui qui finit le plus tôt part, « toujours » reste.
	for i := range 20 {
		if err := r.bloquer(&r.Ajouts, fmt.Sprintf("45.0.1.%d", i), "admin", "30", m.Add(time.Duration(i)*time.Hour), 10); err != nil {
			t.Fatal(err)
		}
	}
	if len(r.Ajouts) != 10 || r.Ajouts[0].IP != "45.0.0.1" || r.Ajouts[9].IP != "45.0.1.19" {
		t.Errorf("liste pleine : %+v", r.Ajouts)
	}
}
