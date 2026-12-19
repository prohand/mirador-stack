// SPDX-License-Identifier: GPL-3.0-or-later

package collecteur

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/agent/metrics"
	essais "mirador-stack/internal/sondes"
)

// SPEC § 181 (revue du 10/12) : contenu attendu des sondes du collecteur,
// un changement par heure au plus (même règle que les checks de l'agent).
func TestGardeContenuDelai(t *testing.T) {
	g := GardeContenu{Fichier: filepath.Join(t.TempDir(), "sondes-contenu.json")}
	h := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	page := essais.Sonde{Nom: "page", Type: essais.HTTP, Cible: "http://192.168.1.5/", Contenu: "secret=a"}
	simple := essais.Sonde{Nom: "simple", Type: essais.TCP, Cible: "192.168.1.5:22"}
	// Première configuration : acceptée.
	eff, revoir := g.appliquer([]essais.Sonde{page, simple}, h)
	if len(eff) != 2 || eff[0].Contenu != "secret=a" || !revoir.IsZero() {
		t.Fatalf("première configuration : %+v %v", eff, revoir)
	}
	// 10 min plus tard (redémarrage du collecteur) : motif changé et sonde
	// nouvelle avec motif. L'ancien motif reste, la nouvelle attend ; la
	// sonde sans motif n'est pas touchée.
	page2 := page
	page2.Contenu = "secret=b"
	json := essais.Sonde{Nom: "api", Type: essais.HTTP, Cible: "http://192.168.1.6/", ChampJSON: "jeton.0"}
	eff, revoir = g.appliquer([]essais.Sonde{page2, simple, json}, h.Add(10*time.Minute))
	if len(eff) != 2 || eff[0].Contenu != "secret=a" || eff[1].Nom != "simple" || !revoir.Equal(h.Add(time.Hour)) {
		t.Fatalf("changement trop tôt : %+v %v", eff, revoir)
	}
	// DNS : même règle (adresse attendue).
	dns := essais.Sonde{Nom: "dns", Type: essais.DNS, Cible: "192.168.1.1", Question: "nas.lan", Contenu: "192.168.1.9"}
	eff, _ = g.appliquer([]essais.Sonde{page2, simple, json, dns}, h.Add(20*time.Minute))
	if len(eff) != 2 {
		t.Fatalf("sonde DNS nouvelle non mise de côté : %+v", eff)
	}
	// Une heure après le changement accepté : un seul motif passe (le
	// premier de la liste), les autres attendent leur tour (revue du 16/12,
	// SPEC § 230 : chaque motif compte).
	eff, revoir = g.appliquer([]essais.Sonde{page2, simple, json, dns}, h.Add(61*time.Minute))
	if len(eff) != 2 || eff[0].Contenu != "secret=b" || !revoir.Equal(h.Add(121*time.Minute)) {
		t.Fatalf("après une heure : %+v %v", eff, revoir)
	}
	page3 := page2
	page3.Contenu = "secret=c"
	eff, _ = g.appliquer([]essais.Sonde{page3, simple, json, dns}, h.Add(70*time.Minute))
	if eff[0].Contenu != "secret=b" {
		t.Fatalf("deuxième changement trop tôt accepté : %q", eff[0].Contenu)
	}
	// Heure suivante : la sonde JSON ; puis la sonde DNS.
	eff, revoir = g.appliquer([]essais.Sonde{page2, simple, json, dns}, h.Add(122*time.Minute))
	if len(eff) != 3 || eff[2].Nom != "api" || !revoir.Equal(h.Add(182*time.Minute)) {
		t.Fatalf("deuxième heure : %+v %v", eff, revoir)
	}
	eff, revoir = g.appliquer([]essais.Sonde{page2, simple, json, dns}, h.Add(183*time.Minute))
	if len(eff) != 4 || !revoir.IsZero() {
		t.Fatalf("troisième heure : %+v %v", eff, revoir)
	}
	// Valeur JSON changée : c'est aussi un changement de motif.
	json2 := json
	json2.ValeurJSON = "x"
	eff, _ = g.appliquer([]essais.Sonde{page2, simple, json2, dns}, h.Add(190*time.Minute))
	if eff[2].Nom != "api" || eff[2].ValeurJSON != "" {
		t.Fatalf("valeur JSON changée trop tôt : %+v", eff[2])
	}
}

// Refus local : MIRADOR_CHECKS_CONTIENT=non dans le fichier du collecteur,
// les sondes avec contenu attendu ne sont jamais faites ; les autres oui.
func TestSansContenuLocal(t *testing.T) {
	lu, err := config.LireDepuis(strings.NewReader("MIRADOR_NOM=col\nMIRADOR_SERVEUR=https://mirador.exemple.org\nMIRADOR_CHECKS_CONTIENT=non\n"), config.DefautCollecteur())
	if err != nil {
		t.Fatal(err)
	}
	if lu.ChecksContient || !config.DefautCollecteur().ChecksContient {
		t.Fatal("MIRADOR_CHECKS_CONTIENT=non non lu, ou contenu refusé par défaut")
	}
	cfg := lu
	cfg.FichierConfigDistante = filepath.Join(t.TempDir(), "config-distante.json")
	cfg.Collecteur.Services = []essais.Sonde{
		{Nom: "page", Type: essais.HTTP, Cible: "http://127.0.0.1:1/", Depuis: "lan", Contenu: "secret"},
		{Nom: "api", Type: essais.HTTP, Cible: "http://127.0.0.1:1/", Depuis: "lan", ChampJSON: "a"},
		{Nom: "port", Type: essais.TCP, Cible: "127.0.0.1:1", Depuis: "lan"},
	}
	decl := &Declencheurs{}
	for _, s := range cfg.Collecteur.Services {
		decl.Canal(s.Nom)
	}
	decl.Declencher([]string{"page", "api", "port"}) // essais tout de suite
	var mu sync.Mutex
	vus := map[string]bool{}
	ctx, fin := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer fin()
	TournerReleves(ctx, cfg, func(b *metrics.Batch) {
		mu.Lock()
		defer mu.Unlock()
		for _, l := range b.Common {
			if l.Name == "sonde" {
				vus[l.Value] = true
			}
		}
	}, nil, decl)
	if vus["page"] || vus["api"] || !vus["port"] {
		t.Errorf("sondes faites : %v (attendu : port seulement)", vus)
	}
}

// « Vérifier maintenant » : une fois par minute au plus par sonde.
func TestDeclencherDebit(t *testing.T) {
	h := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	d := &Declencheurs{Maintenant: func() time.Time { return h }}
	ch := d.Canal("Box")
	recus := 0
	for range 120 {
		h = h.Add(time.Second)
		d.Declencher([]string{"Box"})
		select {
		case <-ch:
			recus++
		default:
		}
	}
	if recus != 2 { // à 1 s puis à 61 s
		t.Errorf("%d essais en 2 min (attendu 2)", recus)
	}
}

// Texte interdit (SPEC § 244) : même oracle que le contenu attendu, donc
// même délai d'une heure entre deux changements.
func TestGardeContenuInterdit(t *testing.T) {
	g := GardeContenu{Fichier: filepath.Join(t.TempDir(), "sondes-contenu.json")}
	h := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	page := essais.Sonde{Nom: "page", Type: essais.HTTP, Cible: "http://192.168.1.5/", ContenuInterdit: "secret=a"}
	if eff, _ := g.appliquer([]essais.Sonde{page}, h); len(eff) != 1 || eff[0].ContenuInterdit != "secret=a" {
		t.Fatalf("première configuration : %+v", eff)
	}
	page.ContenuInterdit = "secret=b"
	if eff, _ := g.appliquer([]essais.Sonde{page}, h.Add(10*time.Minute)); len(eff) != 1 || eff[0].ContenuInterdit != "secret=a" {
		t.Fatalf("changement accepté trop tôt : %+v", eff)
	}
	if eff, _ := (GardeContenu{SansContenu: true}).appliquer([]essais.Sonde{page}, h); len(eff) != 0 {
		t.Fatalf("MIRADOR_CHECKS_CONTIENT=non : sonde faite quand même : %+v", eff)
	}
}
