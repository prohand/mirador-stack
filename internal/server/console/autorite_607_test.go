// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/flotte"
	essais "mirador-stack/internal/sondes"
)

// SPEC § 607 : pastille de la page Sondes et de la fiche, seulement si le
// certificat sert encore le jour où Chrome le refuse.
func TestPastilleRefusChrome(t *testing.T) {
	refus := float64(essais.RefusP256.Unix())
	s := essais.Sonde{Nom: "site", Type: essais.HTTP, Cible: "https://site.example.org/", Depuis: essais.ServeurLocal}
	for _, x := range []struct {
		p256, fin float64
		veut      bool
	}{{1, refus + 86400, true}, {1, refus - 86400, false}, {0, refus + 86400, false}} {
		lues := map[string]map[string]alertes.Echantillon{"p256": {"k": {Valeur: x.p256}}, "certif": {"k": {Valeur: x.fin}}}
		_, _, p := pucesSondeL(i18n.FR, s, lues, "k", time.Now())
		vu := false
		for _, y := range p {
			vu = vu || y.Texte == texteRefusChrome && y.Classe == "at"
		}
		if vu != x.veut {
			t.Errorf("%+v : %+v", x, p)
		}
		b := nouveauBanc(t)
		if err := flotte.EnregistrerSondes(t.Context(), b.db, []essais.Sonde{s}, "test", b.h.maintenant()); err != nil {
			t.Fatal(err)
		}
		serie := func(nom string, v float64) serieTest {
			return serieTest{[]string{"__name__", nom, "instance", instanceServeur, "sonde", "site", "type", "http", "cible", s.Cible}, constante(v)}
		}
		b.metriquesSimulees(t, []serieTest{serie("mirador_sonde_autorite_p256", x.p256), serie("mirador_sonde_certificat_fin_timestamp_seconds", x.fin)})
		cl, _ := b.premierAdmin("admin", "un mot de passe long 1")
		_, corps, _ := b.get(cl, "/probes/site")
		if strings.Contains(corps, `<span class="puce-info at">`+texteRefusChrome+`</span>`) != x.veut {
			t.Errorf("fiche : %+v", x)
		}
	}
}
