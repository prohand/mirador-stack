// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/tsdb"
)

// Règles du trafic web (SPEC § 219, lot 3) : groupe « web », expressions
// valides, et chacune ne voit que le site en défaut.
func TestReglesTraficWeb(t *testing.T) {
	regles := map[string]Regle{}
	for _, x := range ReglesMirador() {
		if x.Groupe == "web" {
			regles[x.Nom] = x
		}
	}
	attendues := map[string]string{"TraficWebErreurs": Avertissement, "TraficWebLent": Avertissement, "TraficWebSilence": Avertissement,
		"TraficWebScan": Info, "JournalAccesIllisible": Info}
	if len(regles) != len(attendues) {
		t.Fatalf("%d règles « web »", len(regles))
	}
	for nom, g := range attendues {
		r, ok := regles[nom]
		if !ok || r.Gravite != g || !r.Active || Libelle(nom) == nom {
			t.Errorf("%s : %+v, libellé %q", nom, r, Libelle(nom))
		}
		if _, err := AnalyserExpr(r.Expr); err != nil {
			t.Errorf("%s : %v", nom, err)
		}
	}

	ctx := context.Background()
	// Points sur 25 h (comparaison avec la veille) : fenêtre hors ordre
	// élargie.
	o := tsdb.DefaultOptions()
	o.OutOfOrderTimeWindow = (48 * time.Hour).Milliseconds()
	donnees, err := tsdb.Open(t.TempDir(), nil, nil, o, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { donnees.Close() })
	maintenant := time.Now().Truncate(time.Minute)
	debut := maintenant.Add(-25 * time.Hour)
	pas := 30 * time.Second
	// compteur : n requêtes par seconde depuis le début ; arret : plus
	// rien après cette heure (valeur figée).
	compteur := func(n float64, arret time.Time) func(time.Time) float64 {
		return func(x time.Time) float64 {
			if !arret.IsZero() && x.After(arret) {
				x = arret
			}
			return float64(x.Sub(debut)/time.Second) * n
		}
	}
	req := func(site, classe string, n float64, arret time.Time) {
		ecrirePoints(t, donnees, labels.FromStrings("__name__", "mirador_web_requetes_total", "instance", "web1", "site", site, "serveur", "nginx", "classe", classe),
			debut, maintenant, pas, compteur(n, arret))
	}
	// ok : 10 req/s, 1 % de 5xx, rapide.
	req("ok.example.org", "2xx", 9.9, time.Time{})
	req("ok.example.org", "5xx", 0.1, time.Time{})
	// casse : 2 req/s, 20 % de 5xx.
	req("casse.example.org", "2xx", 1.6, time.Time{})
	req("casse.example.org", "5xx", 0.4, time.Time{})
	// petit : 50 % de 5xx mais 0,1 req/s : pas d'alerte.
	req("petit.example.org", "2xx", 0.05, time.Time{})
	req("petit.example.org", "5xx", 0.05, time.Time{})
	// muet : actif hier, plus rien depuis 40 min.
	req("muet.example.org", "2xx", 1, maintenant.Add(-40*time.Minute))
	// Paris : lieu de la machine, pris pour un site jusqu'à la mise à jour
	// du serveur (SPEC § 461) : ce faux site s'arrête, sans alerte.
	req("Paris", "2xx", 1, maintenant.Add(-40*time.Minute))
	// rafale : site peu visité, 25 requêtes d'un coup toutes les 50 min
	// (retour du 15/12, Pulseheberg-paris : 21,72 requêtes hier au même
	// quart d'heure, puis 15 min sans rien). Une rafale hier 5 min avant
	// l'heure, la dernière aujourd'hui il y a 45 min : l'ancienne règle
	// sonnait, la nouvelle non (des quarts d'heure vides hier aussi).
	premiere := maintenant.Add(-time.Minute - 24*time.Hour - 5*time.Minute)
	ecrirePoints(t, donnees, labels.FromStrings("__name__", "mirador_web_requetes_total", "instance", "web1", "site", "rafale.example.org", "serveur", "nginx", "classe", "2xx"),
		debut, maintenant, pas, func(x time.Time) float64 {
			n := x.Sub(premiere) / (50 * time.Minute)
			if x.Before(premiere) {
				n-- // division vers zéro : rafale précédente
			}
			return 25 * float64(100+n)
		})
	// autres : jamais en silence.
	req("autres", "2xx", 1, maintenant.Add(-40*time.Minute))
	// Durées : ok rapide (tout ≤ 0,1 s), lent (tout entre 1 et 2,5 s).
	seau := func(site, le string, n float64) {
		ecrirePoints(t, donnees, labels.FromStrings("__name__", "mirador_web_duree_secondes_bucket", "instance", "web1", "site", site, "serveur", "nginx", "le", le),
			debut, maintenant, pas, compteur(n, time.Time{}))
	}
	compte := func(site string, n float64) {
		ecrirePoints(t, donnees, labels.FromStrings("__name__", "mirador_web_duree_secondes_count", "instance", "web1", "site", site, "serveur", "nginx"),
			debut, maintenant, pas, compteur(n, time.Time{}))
	}
	for _, le := range []string{"0.1", "1", "2.5", "+Inf"} {
		seau("ok.example.org", le, 10)
	}
	compte("ok.example.org", 10)
	seau("casse.example.org", "0.1", 0)
	seau("casse.example.org", "1", 0)
	seau("casse.example.org", "2.5", 2)
	seau("casse.example.org", "+Inf", 2)
	compte("casse.example.org", 2)
	// Sources et balayage.
	info := func(source, etat string) {
		ecrirePoints(t, donnees, labels.FromStrings("__name__", "mirador_web_source_info", "instance", "web1", "site", "Paris", "source", source, "serveur", "nginx",
			"format", "combined", "etat", etat, "duree", "1", "hote", "1"), maintenant.Add(-time.Hour), maintenant, pas, func(time.Time) float64 { return 1 })
	}
	info("fichier:/var/log/nginx/access.log", "lu")
	info("fichier:/var/log/nginx/autre.log", "illisible")
	ecrirePoints(t, donnees, labels.FromStrings("__name__", "mirador_web_4xx_adresse_max", "instance", "web1", "adresse", "203.0.113.x"),
		maintenant.Add(-time.Hour), maintenant, pas, func(time.Time) float64 { return 450 })
	ecrirePoints(t, donnees, labels.FromStrings("__name__", "mirador_web_4xx_adresse_max", "instance", "web2", "adresse", "198.51.100.1"),
		maintenant.Add(-time.Hour), maintenant, pas, func(time.Time) float64 { return 12 })

	m, err := Nouveau(ctx, Options{DB: baseTest(t), Donnees: donnees})
	if err != nil {
		t.Fatal(err)
	}
	quand := maintenant.Add(-time.Minute)
	voit := func(nom, etiquette string) []string {
		t.Helper()
		res, err := m.requete(ctx, regles[nom].Expr, quand)
		if err != nil {
			t.Fatalf("%s : %v", nom, err)
		}
		var out []string
		for _, r := range res {
			out = append(out, r.etq.Get(etiquette))
		}
		slices.Sort(out)
		return out
	}
	for _, c := range []struct {
		nom, etiquette string
		attendu        []string
	}{
		{"TraficWebErreurs", "site", []string{"casse.example.org"}},
		{"TraficWebLent", "site", []string{"casse.example.org"}},
		{"TraficWebSilence", "site", []string{"muet.example.org"}},
		{"TraficWebScan", "adresse", []string{"203.0.113.x"}},
		{"JournalAccesIllisible", "source", []string{"fichier:/var/log/nginx/autre.log"}},
	} {
		if g := voit(c.nom, c.etiquette); !slices.Equal(g, c.attendu) {
			t.Errorf("%s : %v, attendu %v", c.nom, g, c.attendu)
		}
	}
}
