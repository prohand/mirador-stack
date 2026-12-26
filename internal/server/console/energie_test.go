// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/url"
	"testing"
	"time"
)

// SPEC § 433 : watts donnés ou calculés avec la charge, double compte évité.
func TestPageEnergie(t *testing.T) {
	b, serie := bancMesures(t, "nas1", "nas2", "srv1", "srv2")
	t0 := b.h.maintenant()
	poser := func(ilya time.Duration, v float64, etq ...string) {
		b.h.avancer(t0.Add(-ilya).Sub(b.h.maintenant()))
		serie(v, etq...)
	}
	for m := 960; m >= 0; m -= 4 {
		d := time.Duration(m) * time.Minute
		poser(d, 20, "__name__", "upsInfoLoadValue", "instance", "nas1", "job", "snmp")
		poser(d, 0, "__name__", "upsInfoRealPowerValue", "instance", "nas1", "job", "snmp") // onduleur qui ne sait pas
		poser(d, 330, "__name__", "upsInfoRealPowerNominal", "instance", "nas1", "job", "snmp")
		poser(d, 40, "__name__", "upsInfoLoadValue", "instance", "nas2", "job", "snmp") // puissance inconnue
		poser(d, 120, "__name__", "mirador_bmc_puissance_watts", "instance", "srv1", "job", "bmc")
		poser(d, 55, "__name__", "network_ups_tools_ups_realpower", "instance", "srv2", "job", "nut", "ups", "baie")
		poser(d, 30, "__name__", "network_ups_tools_ups_load", "instance", "srv2", "job", "nut", "ups", "baie")
	}
	voir := func(r reglageEnergie, voulu map[string]float64, comptes string) {
		t.Helper()
		got := ""
		for _, s := range b.c.lireEnergie(t.Context(), r, t0) {
			if w := voulu[s.Cle]; s.Watts != w || (w >= 0 && (s.Mois < w-0.01 || s.Mois > w+0.01 || s.Jour < w-0.01 || s.Muette)) {
				t.Errorf("%s : %+v, %v W attendus", s.Cle, s, w)
			}
			if s.SansNominal != (voulu[s.Cle] < 0) {
				t.Errorf("%s : puissance à donner %v", s.Cle, s.SansNominal)
			}
			if s.Compte {
				got += s.Cle + " "
			}
		}
		if got != comptes {
			t.Errorf("comptés : %q, %q attendu", got, comptes)
		}
	}
	voir(reglageEnergie{}, map[string]float64{"ups|nas1|": 66, "ups|nas2|": -1, "bmc|srv1": 120, "ups|srv2|baie": 55}, "ups|nas1| ups|srv2|baie ")
	voir(reglageEnergie{Sources: map[string]reglageSourceEnergie{"ups|nas2|": {Nominal: 500}, "bmc|srv1": {Compte: "oui"}, "ups|srv2|baie": {Nominal: 200, Compte: "non"}}},
		map[string]float64{"ups|nas1|": 66, "ups|nas2|": 200, "bmc|srv1": 120, "ups|srv2|baie": 60}, "ups|nas2| ups|nas1| bmc|srv1 ")

	b.c.noterEnergie(t.Context(), t0)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(c, "/")
	pageContient(t, corps, []string{`href="/energy"`}, nil)
	_, corps, _ = b.get(c, cheminEnergie)
	pageContient(t, corps, []string{"121 W", "88 kWh", "puissance à donner", "déjà dans le chiffre de l", "vide = 330", "<polyline"}, []string{"Coût par mois"})
	csrf := trouver(t, reCSRF, corps)
	b.post(c, cheminEnergie, url.Values{"csrf": {csrf}, "prix": {"0,25"}, "devise": {"€"}, "nominal:ups|nas2|": {"500"}, "compte:bmc|srv1": {"n'importe"}})
	_, corps, _ = b.get(c, cheminEnergie)
	pageContient(t, corps, []string{"321 W", "234 kWh", "58,6 €", "Coût par mois", `value="0,25"`, `value="500"`}, []string{"puissance à donner"})
	for _, x := range []url.Values{{"prix": {"NaN"}}, {"prix": {"-1"}}, {"prix": {"0.2"}, "devise": {"<b>"}}, {"nominal:ups|nas1|": {"beaucoup"}}} {
		x.Set("csrf", csrf)
		b.post(c, cheminEnergie, x)
	}
	if r, err := b.c.lireReglageEnergie(t.Context()); err != nil || r.Prix != 0.25 || len(r.Sources) != 1 {
		t.Errorf("réglage changé par une saisie fausse : %+v (%v)", r, err)
	}
	// Coupée dans Réglages › Fonctions : ni menu, ni page, ni calcul ; les
	// réglages sont gardés et reviennent avec elle.
	basculer := func(caches ...string) {
		t.Helper()
		if err := b.c.ecrireModules(t.Context(), ReglagesModules{Caches: caches}, "test", "", t0); err != nil {
			t.Fatal(err)
		}
	}
	basculer(cleModuleEnergie)
	_, corps, _ = b.get(c, "/")
	pageContient(t, corps, nil, []string{`href="/energy"`})
	code, corps, _ := b.get(c, cheminEnergie)
	pageContient(t, corps, []string{"Cette page est désactivée", `/settings/features#energie`}, []string{"kWh"})
	if post, _, _ := b.post(c, cheminEnergie, url.Values{"csrf": {csrf}, "prix": {"1"}}); code != 404 || post != 404 {
		t.Errorf("page coupée : %d puis %d", code, post)
	}
	basculer()
	_, corps, _ = b.get(c, cheminEnergie)
	pageContient(t, corps, []string{"58,6 €"}, nil)
	_, corps, _ = b.get(c, cheminFonctions)
	pageContient(t, corps, []string{`name="module_energie"`}, nil)
}

// Rien de mesuré : pas d'entrée au menu, et la page dit comment faire.
func TestEnergieSansMesure(t *testing.T) {
	b, serie := bancMesures(t, "nas1")
	serie(330, "__name__", "upsInfoRealPowerNominal", "instance", "nas1", "job", "snmp")
	b.c.noterEnergie(t.Context(), b.h.maintenant())
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(c, "/")
	pageContient(t, corps, nil, []string{`href="/energy"`})
	_, corps, _ = b.get(c, cheminEnergie)
	pageContient(t, corps, []string{"Rien ne donne sa consommation"}, []string{"kWh"})
}
