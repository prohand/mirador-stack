// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"encoding/json"
	"net/netip"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/fluxbloques"
	"mirador-stack/internal/server/stockage"
)

func ligneNommee(t *testing.T, ls []ligneSante, nom string) ligneSante {
	t.Helper()
	for _, l := range ls {
		if l.Nom == nom {
			return l
		}
	}
	t.Fatalf("ligne %q absente", nom)
	return ligneSante{}
}

// Mémoire du conteneur (SPEC § 335) : 300 Mio pleins de fichiers = normal ;
// relectures sans arrêt ou mémoire propre trop haute = à regarder.
func TestSanteMemoireConteneur(t *testing.T) {
	const mio = 1 << 20
	for _, x := range []struct {
		nom              string
		total, fichiers  float64
		relusParPassage  float64 // toutes les 30 s
		etat, morceau    string
		demarrageIlYa1Mn bool
	}{
		{"pleine de fichiers", 295 * mio, 90 * mio, 0, "ok", "", false},
		{"relectures sans arrêt", 295 * mio, 60 * mio, 20 * mio, "attention", "limite trop basse", false},
		{"relectures du démarrage", 295 * mio, 60 * mio, 20 * mio, "ok", "", true},
		{"mémoire propre trop haute", 295 * mio, 10 * mio, 0, "attention", "presque pleine", false},
	} {
		t.Run(x.nom, func(t *testing.T) {
			b := nouveauBanc(t)
			b.c.opt.Debut = b.h.maintenant().Add(-24 * time.Hour)
			if x.demarrageIlYa1Mn {
				b.c.opt.Debut = b.h.maintenant().Add(-time.Minute)
			}
			serie := func(nom string, f func(int) float64) serieTest {
				return serieTest{[]string{"__name__", nom, "instance", "mirador-server", "job", "mirador"}, f}
			}
			fixe := func(v float64) func(int) float64 { return func(int) float64 { return v } }
			b.metriquesSimulees(t, []serieTest{
				serie("mirador_conteneur_memoire_octets", fixe(x.total)),
				serie("mirador_conteneur_memoire_fichiers_octets", fixe(x.fichiers)),
				serie("mirador_go_limite_conteneur_octets", fixe(300*mio)),
				serie("mirador_conteneur_relectures_octets_total", func(k int) float64 { return float64(k) * x.relusParPassage })})
			l, ok := b.c.ligneMemoireConteneur(t.Context(), b.h.maintenant())
			if !ok || l.Etat != x.etat || !strings.Contains(l.Alerte, x.morceau) || len(l.Chiffres) != 3 || l.Chiffres[0].Valeur != "295,0 Mo / 300,0 Mo" {
				t.Errorf("%+v", l)
			}
		})
	}
	b := nouveauBanc(t)
	if _, ok := b.c.ligneMemoireConteneur(t.Context(), b.h.maintenant()); ok {
		t.Error("ligne affichée hors conteneur")
	}
}

func TestSanteAutresServices(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	ctx := context.Background()
	m := b.h.maintenant()
	b.c.opt.Debut = m.Add(-24 * time.Hour)
	noms := []string{"Flux bloqués", "Liste de blocage", "Webhooks entrants", "Adresses IP (IPAM)", "Pays et hébergeurs des adresses",
		"Failles des mises à jour (OSV.dev)", "Expiration des noms de domaine"}
	ls := b.c.lignesAutresServices(ctx, m)
	for _, n := range noms {
		if l := ligneNommee(t, ls, n); l.Etat != "eteint" || l.Sous == "" || l.Alerte != "" {
			t.Errorf("rien d'activé : %+v", l)
		}
	}

	mag := func() *fluxbloques.Magasin {
		x, err := fluxbloques.Nouveau(ctx, fluxbloques.Options{Maintenant: b.h.maintenant})
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	e, so := mag(), mag()
	e.Recevoir("fw", protocole.FluxBloque{Sens: "entrant", IP: netip.MustParseAddr("203.0.113.5"), Port: 22, Proto: "tcp", N: 3}, m)
	b.c.opt.Flux = fluxbloques.NouveauFlux(e, so)
	exec := func(q string, a ...any) {
		t.Helper()
		if _, err := b.c.db.Exec(q, a...); err != nil {
			t.Fatal(err)
		}
	}
	regler := func(cle, v string) {
		exec(`INSERT INTO reglages(cle, valeur, modifie_le) VALUES (?, ?, 0) ON CONFLICT(cle) DO UPDATE SET valeur = excluded.valeur`, cle, v)
	}
	regler("ipam", `{"actif":true}`)
	ip := netip.MustParseAddr("192.0.2.9").As16()
	exec(`INSERT INTO ipam_adresses(octets, adresse, premiere, derniere) VALUES (?, '192.0.2.9', 1, ?)`, ip[:], m.Add(-2*time.Hour).Unix())
	i := lireInterface(ctx, b.c.db)
	i.CVE = true
	brut, _ := json.Marshal(i)
	regler("interface", string(brut))
	exec(`INSERT INTO domaines(nom, expire, verifie_le, erreur) VALUES ('example.org', ?, ?, 'registre muet')`, m.Add(40*24*time.Hour).Unix(), m.Unix())

	ls = b.c.lignesAutresServices(ctx, m)
	if l := ligneNommee(t, ls, "Flux bloqués"); l.Etat != "ok" || l.Chiffres[0].Valeur != "3" || l.Chiffres[1].Valeur != "0" {
		t.Errorf("flux : %+v", l)
	}
	if l := ligneNommee(t, ls, "Adresses IP (IPAM)"); l.Etat != "attention" || !strings.Contains(l.Alerte, "2 h") {
		t.Errorf("IPAM muet : %+v", l)
	}
	if l := ligneNommee(t, ls, "Failles des mises à jour (OSV.dev)"); l.Etat != "ok" {
		t.Errorf("failles : %+v", l)
	}
	if l := ligneNommee(t, ls, "Expiration des noms de domaine"); l.Etat != "attention" || !strings.Contains(l.Alerte, "registre muet") {
		t.Errorf("domaines : %+v", l)
	}
	// Page entière, dans les deux langues.
	_, corps, _ := b.get(cl, "/mirador-health")
	for _, n := range noms {
		if !strings.Contains(corps, strings.ReplaceAll(n, "'", "&#39;")) {
			t.Errorf("page : %q absent", n)
		}
	}
	d := b.c.calculerSante(ctx, m)
	traduireSante(i18n.EN, &d)
	for _, k := range d.Cartes {
		for _, l := range k.Lignes {
			for _, s := range []string{l.Nom, l.Sous, l.Alerte} {
				if strings.ContainsAny(s, "éèàê") {
					t.Errorf("pas traduit : %q", s)
				}
			}
		}
	}
}

// Relevés des collecteurs absents avant le § 335.
func TestSanteLignesReleves(t *testing.T) {
	ko := ligneReleves(ligneSante{Nom: "Hôtes VMware"}, []releveVu{{"esx1", cellule{Classe: "ok"}}, {"esx2", cellule{Classe: "erreur"}}, {"esx3", cellule{Classe: "gris"}}}, "hôtes")
	if ko.Etat != "attention" || !strings.HasSuffix(ko.Alerte, " : esx2") || ko.Chiffres[0].Valeur != "3" || ko.Chiffres[1].Valeur != "1" {
		t.Errorf("%+v", ko)
	}
	if l := ligneReleves(ligneSante{}, nil, "x"); l.Etat != "eteint" || len(l.Chiffres) != 0 {
		t.Errorf("rien de réglé : %+v", l)
	}
	var s stockage.Sante
	m := time.Unix(1_800_000_000, 0)
	l := ligneSante{Etat: "ok"}
	s.Echec(m)
	if ecritureEnPanne(&l, &s, m.Add(30*time.Second)) || l.Etat != "ok" {
		t.Errorf("un échec de 30 s ne compte pas : %+v", l)
	}
	if !ecritureEnPanne(&l, &s, m.Add(5*time.Minute)) || l.Etat != "erreur" {
		t.Errorf("panne de 5 min : %+v", l)
	}
	if x := illisible(ligneSante{Etat: "eteint", Sous: "désactivé"}); x.Etat != "attention" || x.Sous != "" {
		t.Error("lecture en échec prise pour « pas utilisé »")
	}
}

// NetFlow : les flux arrivent, mais le serveur refuse les résumés.
func TestSanteNetFlowResumesRefuses(t *testing.T) {
	b := nouveauBanc(t)
	m := flotte.InfoMachine{Nom: "col"}
	v := vueCollecte{NetFlow: vueNetFlow{Regle: true, Classe: "ok", Etat: "Reçu", Detail: "100 flux/h"}}
	if l := ligneNommee(t, b.c.lignesReleves(t.Context(), m, v, b.h.maintenant()), "NetFlow (bande passante)"); l.Etat != "ok" || l.Sous != "Reçu · 100 flux/h" {
		t.Errorf("%+v", l)
	}
	b.metriquesSimulees(t, []serieTest{{[]string{"__name__", "mirador_collecteur_netflow_resumes_total", "instance", "col", "result", "rejected"}, func(k int) float64 { return float64(k) }}})
	if l := ligneNommee(t, b.c.lignesReleves(t.Context(), m, v, b.h.maintenant()), "NetFlow (bande passante)"); l.Etat != "attention" || !strings.Contains(l.Alerte, "résumés") {
		t.Errorf("%+v", l)
	}
	v.NetFlow.Classe, v.NetFlow.Etat = "erreur", "Écoute fermée"
	if l := ligneNommee(t, b.c.lignesReleves(t.Context(), m, v, b.h.maintenant()), "NetFlow (bande passante)"); l.Etat != "erreur" || l.Alerte != "Écoute fermée" {
		t.Errorf("%+v", l)
	}
}
