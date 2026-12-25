// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/flotte"
	essais "mirador-stack/internal/sondes"
)

// Page Sondes (SPEC § 339) : barre des 24 h (heure coupée, heure un peu
// touchée, heures sans essai) et filtre par étiquette.
func TestSondesFriseEtEtiquettes(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "nas")
	liste := []essais.Sonde{
		{Nom: "Bonne", Type: essais.Ping, Cible: "192.0.2.1", Depuis: "serveur", Machine: "nas"},
		{Nom: "Coupee", Type: essais.Ping, Cible: "192.0.2.2", Depuis: "serveur"},
		{Nom: "Neuve", Type: essais.Ping, Cible: "192.0.2.3", Depuis: "serveur"},
	}
	if err := flotte.EnregistrerSondes(t.Context(), b.c.db, liste, "test", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	if _, err := b.c.db.Exec(`INSERT INTO reglages(cle, valeur, modifie_le) VALUES (?, ?, 1)`, cleEtiquettes,
		`{"m:nas":{"role":"stockage"},"s:Coupee":{"lieu":"dehors"},"s:Bonne":{"lieu":"maison"}}`); err != nil {
		t.Fatal(err)
	}
	serie := func(sonde, cible string, f func(int) float64) serieTest {
		return serieTest{[]string{"__name__", "mirador_sonde_succes", "instance", "mirador-server", "job", "sondes", "sonde", sonde, "type", "ping", "cible", cible}, f}
	}
	// Un point toutes les 30 s sur 25 h ; k = 3000 : maintenant (12:00 UTC).
	b.metriquesSimulees(t, []serieTest{serie("Bonne", "192.0.2.1", constante(1)), serie("Coupee", "192.0.2.2", func(k int) float64 {
		switch {
		case k > 3000-120: // la dernière heure : coupée
			return 0
		case k == 3000-121: // l'heure d'avant : un essai raté
			return 0
		}
		return 1
	})})
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(cl, "/probes")
	ligne := func(nom string) string {
		i := strings.Index(corps, `id="sonde-`+ancre(nom)+`"`)
		if i < 0 {
			return ""
		}
		return corps[i : i+strings.Index(corps[i:], "</tr>")]
	}
	if l := ligne("Bonne"); strings.Count(l, "h4v9h-4z") != 24 || !strings.Contains(l, "<title>24 h : aucun essai raté</title>") {
		t.Errorf("24 heures bonnes attendues : %s", l)
	}
	f := Fuseau()
	h := func(heures int) string {
		return b.h.maintenant().Add(time.Duration(heures) * time.Hour).In(f).Format("15:04")
	}
	l := ligne("Coupee")
	for _, attendu := range []string{`<path class="deg" d="M110 1h4v11h-4z"/>`, `<path class="pan" d="M115 0h4v12h-4z"/>`,
		h(-1) + " à " + h(0) + " : 0 %"} {
		if !strings.Contains(l, attendu) {
			t.Errorf("sonde coupée : %q absent dans %s", attendu, l)
		}
	}
	if strings.Contains(ligne("Neuve"), "frise-24h") {
		t.Error("jamais essayée : pas de barre")
	}
	// Étiquettes : celles de la sonde et de sa machine.
	for _, attendu := range []string{`href="/probes?etiquette=lieu%3Ddehors"`, `href="/probes?etiquette=role%3Dstockage"`} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("puce %q absente", attendu)
		}
	}
	for chemin, garde := range map[string]string{"/probes?etiquette=role%3Dstockage": "Bonne", "/probes?etiquette=lieu%3Ddehors&filtre=echec": "Coupee"} {
		_, corps, _ = b.get(cl, chemin)
		for _, nom := range []string{"Bonne", "Coupee", "Neuve"} {
			if (ligne(nom) != "") != (nom == garde) {
				t.Errorf("%s : seule %s attendue (%s)", chemin, garde, nom)
			}
		}
		if !strings.Contains(corps, `aria-current="true"`) || !strings.Contains(corps, `name="etiquette"`) {
			t.Errorf("%s : filtre choisi non montré ou perdu à la recherche", chemin)
		}
	}
	// Étiquette inconnue, balise comprise : rien, et texte échappé.
	if _, c, _ := b.get(cl, "/probes?etiquette=<b>x"); strings.Contains(c, "<b>x") || !strings.Contains(c, "Aucune sonde pour ce filtre.") {
		t.Error("étiquette inconnue")
	}
}

// Coût de la barre (lancé à la main) : MESURE_FRISE=1000 go test -run TestMesureFrise -v
func TestMesureFrise(t *testing.T) {
	if os.Getenv("MESURE_FRISE") == "" {
		t.Skip("mesure : MESURE_FRISE=1")
	}
	b, nb := nouveauBanc(t), 1000
	if n, err := strconv.Atoi(os.Getenv("MESURE_FRISE")); err == nil && n > 1 {
		nb = n
	}
	var series []serieTest
	for i := range nb {
		series = append(series, serieTest{[]string{"__name__", "mirador_sonde_succes", "instance", "lan", "sonde", fmt.Sprintf("s%d", i), "type", "tcp", "cible", "192.0.2.1:1"}, func(k int) float64 { return float64(min(k%500, 1)) }})
	}
	b.metriquesSimulees(t, series)
	for _, x := range []string{"barre", "dispo"} {
		r := testing.Benchmark(func(bb *testing.B) {
			bb.ReportAllocs()
			for range bb.N {
				if x == "dispo" {
					_, _ = b.c.lecteur.Instant(t.Context(), exprDispo24h(nb), b.h.maintenant())
				} else if fs, _ := b.c.frisesSondes(t.Context(), b.h.maintenant()); len(fs) != nb {
					bb.Fatal(len(fs))
				}
			}
		})
		t.Log(x, r.String(), r.MemString())
	}
}
