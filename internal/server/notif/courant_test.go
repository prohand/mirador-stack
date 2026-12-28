// SPDX-License-Identifier: GPL-3.0-or-later

package notif

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"

	"mirador-stack/internal/server/alertes"
)

const regleOnduleur = "NasOnduleurSurBatterie"

// Coupure complète : un message pour le site, les machines qui s'éteignent
// réunies dans sa suite, le NAS qui s'éteint n'est pas « courant revenu »,
// puis un message au retour.
func TestCoupureCourant(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesSite(time.Minute, "pve", "maison", "nas", "maison", "dns", "maison", "vps", "ovh")
	etat := OnduleurBatterie
	b.g.opt.Onduleur = func(_ context.Context, m string, _ time.Time) EtatOnduleur {
		if m != "nas" {
			t.Errorf("onduleur de %q relu", m)
		}
		return etat
	}
	t0 := b.horloge
	ups := alerte(1, regleOnduleur, alertes.Critique, "nas", t0, "upsInfoStatus", "OB DISCHRG")
	b.debut(ups)
	m := b.avancer(15 * time.Second)
	if len(m) != 1 || m[0].Site != "maison" || m[0].Courant == nil || m[0].TitreSite() != "Coupure de courant : site maison" {
		t.Fatalf("onduleur sur batterie : %+v", m)
	}
	texte := Texte(m[0], Mise{Lien: "https://mirador.exemple"})
	for _, x := range []string{"Coupure de courant : site maison", "Onduleur sur batterie : nas", "/outages?site=maison"} {
		if !strings.Contains(texte, x) {
			t.Errorf("%q absent de\n%s", x, texte)
		}
	}
	// Une seule machine sur trois tombe : dans la coupure, sans message à elle.
	// Le vps d'un autre site garde le sien.
	b.debut(alerte(2, "AgentMuet", alertes.Critique, "dns", b.horloge))
	b.debut(alerte(3, "AgentMuet", alertes.Critique, "vps", b.horloge))
	if m = b.avancer(10 * time.Minute); len(m) != 1 || m[0].Site != "" || m[0].Actives[0].Machine() != "vps" {
		t.Fatalf("dns dans la coupure, vps à part : %+v", m)
	}
	pve := alerte(4, "AgentMuet", alertes.Critique, "pve", b.horloge)
	b.debut(pve)
	m = b.avancer(5 * time.Minute)
	if len(m) != 1 || m[0].Nouvelles != 2 || m[0].TitreSite() != "Coupure de courant : site maison (machines muettes : 2)" {
		t.Fatalf("machines éteintes, un seul message : %+v", m)
	}
	// Batterie faible : autre étiquette, même onduleur, aucun message.
	b.fin(ups)
	b.avancer(5 * time.Second)
	faible := alerte(5, regleOnduleur, alertes.Critique, "nas", b.horloge, "upsInfoStatus", "OB LB")
	b.debut(faible)
	if m = b.avancer(20 * time.Minute); len(m) != 0 {
		t.Fatalf("batterie faible annoncée comme une autre coupure : %+v", m)
	}
	// Le NAS s'éteint : son alerte se ferme, le courant n'est pas revenu.
	etat = OnduleurAbsent
	b.fin(faible)
	if m = b.avancer(20 * time.Minute); len(m) != 0 {
		t.Fatalf("NAS éteint pris pour un retour du courant : %+v", m)
	}
	m = b.avancer(80 * time.Minute) // rappel des critiques
	if len(m) != 1 && len(m) != 2 {
		t.Fatalf("rappel : %+v", m)
	}
	var rappel *Message
	for _, x := range m {
		if x.Courant != nil {
			rappel = x
		}
	}
	if rappel == nil || !rappel.Courant.Perdu || rappel.Courant.Revenu || !strings.Contains(Texte(rappel, Mise{}), "L'onduleur ne répond plus") {
		t.Fatalf("rappel de la coupure : %+v", rappel)
	}
	// Retour du courant : le NAS répond, pve revient, dns reste éteint.
	etat = OnduleurSecteur
	b.avancer(35 * time.Second)
	b.fin(pve)
	b.avancer(4 * time.Minute)
	m = b.avancer(2 * time.Minute)
	if len(m) != 1 || m[0].Courant == nil || !m[0].Courant.Revenu || m[0].TitreSite() != "Courant revenu : site maison (encore muettes : 1)" {
		t.Fatalf("retour : %+v", m)
	}
	texte = Texte(m[0], Mise{})
	for _, x := range []string{"Courant revenu : site maison", "Encore muettes, à rallumer peut-être : dns", "Machines revenues : pve", "Coupure de 2 h"} {
		if !strings.Contains(texte, x) {
			t.Errorf("%q absent de\n%s", x, texte)
		}
	}
	b.fin(b.actives[0]) // dns
	m = b.avancer(6 * time.Minute)
	if len(m) != 1 || m[0].Type != TypeResolution || m[0].TitreSite() != "Courant revenu : site maison" {
		t.Fatalf("dernière machine : %+v", m)
	}
	b.avancer(20 * time.Minute)
	if len(b.g.courants) != 0 || len(b.g.deplacees) != 0 {
		t.Errorf("restes : %v %v", b.g.courants, b.g.deplacees)
	}
}

// Cas voisins : sans site, panne plus ancienne que la coupure, règle retirée.
func TestCoupureCourantLimites(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesSite(time.Minute, "nas", "", "pc", "maison", "nas2", "maison")
	b.debut(alerte(1, "AgentMuet", alertes.Critique, "pc", b.horloge))
	b.avancer(3 * time.Minute)
	b.avancer(time.Hour)
	b.debut(alerte(2, regleOnduleur, alertes.Critique, "nas", b.horloge))
	ups := alerte(3, regleOnduleur, alertes.Critique, "nas2", b.horloge)
	b.debut(ups)
	m := b.avancer(15 * time.Second)
	if len(m) != 2 {
		t.Fatalf("deux onduleurs : %+v", m)
	}
	for _, x := range m {
		if len(x.Actives) != 1 || (x.Courant != nil) != (x.Actives[0].Machine() == "nas2") {
			t.Errorf("sans site : message normal ; pc, muet avant, hors de la coupure : %+v", x)
		}
	}
	// Coupure courte : une machine vue muette juste après y est rattachée.
	b.fin(ups)
	b.avancer(6 * time.Minute)
	b.machinesSite(time.Minute, "tv", "maison")
	b.debut(alerte(4, "AgentMuet", alertes.Critique, "tv", b.horloge))
	m = b.avancer(15 * time.Second)
	if len(m) != 1 || m[0].Courant == nil || !m[0].Courant.Revenu || !strings.Contains(Texte(m[0], Mise{}), "Encore muettes, à rallumer peut-être : tv") {
		t.Fatalf("machine muette après une coupure courte : %+v", m)
	}
	r := ReglagesDefaut()
	r.PoserCourantes(ReglesCourantDefaut())
	if r.ReglesCourant != nil {
		t.Error("liste fournie enregistrée : la base ne serait plus lue par la version d'avant")
	}
	r.PoserCourantes([]string{"aucune"})
	if l := r.Courantes(); len(l) != 1 || l[0] != "aucune" {
		t.Errorf("liste : %v", l)
	}
}

// Redémarrage du serveur pendant la coupure : pas de second message, et la
// suite reste dans le même groupe.
func TestCoupureCourantRedemarrage(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesSite(time.Minute, "pve", "maison", "nas", "maison")
	ups := alerte(1, regleOnduleur, alertes.Critique, "nas", b.horloge)
	b.debut(ups)
	m := b.avancer(15 * time.Second)
	if len(m) != 1 {
		t.Fatalf("%+v", m)
	}
	if err := NoterEnvoi(context.Background(), b.db, Envoi{Le: b.horloge, Canal: "test", Groupe: m[0].GroupeNote, Statut: "ok"}); err != nil {
		t.Fatal(err)
	}
	b.horloge = b.horloge.Add(time.Minute)
	g, err := Nouveau(context.Background(), b.g.opt)
	if err != nil {
		t.Fatal(err)
	}
	b.g = g
	if m = b.avancer(10 * time.Second); len(m) != 0 {
		t.Fatalf("message renvoyé au redémarrage : %+v", m)
	}
	b.fin(ups)
	m = b.avancer(6 * time.Minute)
	if len(m) != 1 || m[0].Courant == nil || m[0].Type != TypeResolution {
		t.Fatalf("retour après redémarrage : %+v", m)
	}
}

// SPEC § 468 : coupure acquittée, puis le NAS s'éteint et ferme son alerte ;
// l'acquittement tient, aucun rappel.
func TestCoupureAcquitteePuisNASEteint(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesSite(time.Minute, "nas", "maison")
	etat := OnduleurBatterie
	b.g.opt.Onduleur = func(context.Context, string, time.Time) EtatOnduleur { return etat }
	ups := alerte(1, regleOnduleur, alertes.Critique, "nas", b.horloge)
	b.debut(ups)
	b.avancer(15 * time.Second)
	poser := func(etatAlerte string, fin time.Time) {
		t.Helper()
		f := int64(0)
		if !fin.IsZero() {
			f = ms(fin)
		}
		if _, err := b.db.Exec(`INSERT OR REPLACE INTO alertes(id, regle, etiquettes, gravite, etat, debut, active_le, fin, acquittee_le, acquittee_par)
			VALUES (1, ?, '{}', 'critical', ?, ?, ?, ?, ?, 'admin')`, regleOnduleur, etatAlerte, ms(ups.Debut), ms(ups.ActiveLe), f, ms(b.horloge)); err != nil {
			t.Fatal(err)
		}
	}
	poser("active", time.Time{})
	if m := b.avancer(3 * time.Hour); len(m) != 0 {
		t.Fatalf("rappel d'une coupure acquittée : %+v", m)
	}
	etat = OnduleurAbsent
	poser("resolue", b.horloge)
	b.fin(ups)
	if m := b.avancer(6 * time.Hour); len(m) != 0 {
		t.Fatalf("rappel après l'arrêt du NAS : %+v", m)
	}
}

// SPEC § 468 : redémarrage après l'arrêt du NAS et un message sur une autre
// machine : la coupure continue. Si le retour a déjà été dit, il ne l'est pas
// deux fois.
func TestCoupureRedemarrageNASEteint(t *testing.T) {
	for _, dit := range []bool{false, true} {
		b := nouveauBanc(t)
		b.machinesSite(time.Minute, "nas", "maison", "pve", "maison", "dns", "maison")
		etat := OnduleurAbsent
		b.g.opt.Onduleur = func(context.Context, string, time.Time) EtatOnduleur { return etat }
		noter := func(texte string) {
			t.Helper()
			if err := NoterEnvoi(t.Context(), b.db, Envoi{Le: b.horloge, Canal: "test", Groupe: "courant:maison", Statut: "ok", Texte: texte}); err != nil {
				t.Fatal(err)
			}
		}
		ups := alerte(1, regleOnduleur, alertes.Critique, "nas", b.horloge)
		b.debut(ups)
		b.avancer(15 * time.Second)
		noter("🔴 Coupure de courant : site maison")
		b.avancer(time.Minute)
		if _, err := b.db.Exec(`INSERT INTO alertes(id, regle, etiquettes, gravite, etat, debut, active_le, fin) VALUES (1, ?, ?, 'critical', 'resolue', ?, ?, ?)`,
			regleOnduleur, `{"alertname":"`+regleOnduleur+`","severity":"critical","instance":"nas"}`, ms(ups.Debut), ms(ups.ActiveLe), ms(b.horloge)); err != nil {
			t.Fatal(err)
		}
		b.fin(ups)
		pve := alerte(2, "AgentMuet", alertes.Critique, "pve", b.horloge)
		b.debut(pve)
		b.horloge = b.horloge.Add(time.Minute)
		if dit {
			noter("🟠 Courant revenu : site maison")
		} else {
			noter("🔴 Coupure de courant : site maison (machines muettes : 1)")
		}
		b.horloge = b.horloge.Add(time.Minute)
		g, err := Nouveau(t.Context(), b.g.opt)
		if err != nil {
			t.Fatal(err)
		}
		b.g = g
		if m := b.avancer(time.Minute); len(m) != 0 {
			t.Fatalf("message au redémarrage (retour dit : %v) : %+v", dit, m)
		}
		if dit {
			continue
		}
		b.debut(alerte(3, "AgentMuet", alertes.Critique, "dns", b.horloge))
		m := b.avancer(20 * time.Minute)
		if len(m) != 1 || m[0].Courant == nil || m[0].Courant.Revenu || !m[0].Courant.Perdu {
			t.Fatalf("la suite de la coupure : %+v", m)
		}
		etat = OnduleurSecteur
		b.avancer(35 * time.Second)
		m = b.avancer(6 * time.Minute) // les autres machines sont attendues
		if len(m) != 1 || !m[0].Courant.Revenu || m[0].Courant.Depuis.IsZero() {
			t.Fatalf("retour : %+v", m)
		}
	}
}

// Coût du parcours fait toutes les 5 s : 300 alertes en cours, une coupure.
func BenchmarkSuivreCourant(b *testing.B) {
	t0 := time.Now()
	g := &Aiguilleur{groupes: map[string]*groupe{}, courants: map[string]*coupureCourant{"maison": {debut: t0}},
		sourdine: &Sourdine{reglesPanne: map[string]bool{"AgentMuet": true}, reglesCourant: map[string]bool{regleOnduleur: true}, siteMachine: map[string]string{"nas": "maison"}}}
	for i := range 300 {
		a := alerte(int64(i), "CpuEleve", alertes.Critique, "m"+strconv.Itoa(i), t0)
		g.groupeDe(a, t0).alertes[a.Etiquettes] = &suivi{a: a}
	}
	ups := alerte(999, regleOnduleur, alertes.Critique, "nas", t0)
	g.deplacees = map[labels.Labels]string{}
	g.groupeDe(ups, t0).alertes[ups.Etiquettes] = &suivi{a: ups}
	b.ReportAllocs()
	for b.Loop() {
		g.suivreCourant(t0)
	}
}
