// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
	"mirador-stack/internal/server/alertes"
)

// Mise à l'heure du parc (SPEC § 426) : colonne de l'Inventaire, filtre,
// recherche par serveur de temps, export, fiche ; Windows compris.
func TestHeureDuParc(t *testing.T) {
	b := nouveauBanc(t)
	adm, _ := b.premierAdmin("admin", mdpAdmin)
	b.machinesApprouvees(t, "bonne", "arretee", "decalee", "win", "sanssource")
	_, _ = b.db.Exec(`UPDATE machines SET version_agent = '0.39.0'`)
	s := func(v float64, m, nom string, etq ...string) serieTest {
		return serieTest{append([]string{"__name__", nom, "instance", m}, etq...), constante(v)}
	}
	var series []serieTest
	for _, m := range []string{"bonne", "arretee", "decalee", "sanssource"} {
		series = append(series, s(1, m, "node_os_info", "pretty_name", "Debian 13"))
	}
	b.metriquesSimulees(t, append(series,
		s(1, "bonne", "mirador_heure_synchronisee"), s(1, "bonne", "mirador_heure_source_info", "service", "chrony", "serveur", "ntp.example.org"),
		s(-0.3, "bonne", "mirador_machine_decalage_horloge_secondes"),
		s(0, "arretee", "mirador_heure_synchronisee"), s(1, "arretee", "mirador_heure_source_info", "service", "systemd-timesyncd"),
		s(-12, "arretee", "mirador_machine_decalage_horloge_secondes"),
		s(1, "decalee", "mirador_heure_synchronisee"), s(-300, "decalee", "mirador_machine_decalage_horloge_secondes"),
		s(1, "win", "mirador_heure_synchronisee"), s(1, "win", "mirador_heure_source_info", "service", "w32time", "serveur", "<dc1>.example.org"),
		s(1, "win", "node_uname_info", "sysname", "Windows", "release", "10.0.20348", "version", "Windows Server 2022"),
	))
	_, page, _ := b.get(adm, "/inventory")
	pageContient(t, page, []string{"Heure (NTP)", "ntp.example.org · chrony", "aucun serveur de temps · systemd-timesyncd", "écart de 12 s", "écart de 5 min",
		"&lt;dc1&gt;.example.org · w32time", "Windows Server 2022", "décalée · 1", "arrêtée · 1", "à l'heure · 2", "pas lue · 1", `href="/inventory?heure=arretee"`},
		[]string{"<dc1>", "écart de 0"})
	_, page, _ = b.get(adm, "/inventory?heure=arretee")
	pageContient(t, page, []string{`>arretee<`, `aria-current="true"`, `format=csv&amp;heure=arretee`}, []string{`>bonne<`, `>win<`})
	_, page, _ = b.get(adm, "/inventory?q=ntp.example&heure=nimporte")
	pageContient(t, page, []string{`>bonne<`}, []string{`>arretee<`})
	_, csv, _ := b.get(adm, "/inventory?format=csv&heure=bonne")
	if !strings.Contains(csv, "à l'heure,ntp.example.org,0.3") || strings.Contains(csv, "decalee") || strings.Count(csv, "\n") != 3 {
		t.Errorf("CSV : %s", csv)
	}
	_, page, _ = b.get(adm, "/machines/bonne")
	pageContient(t, page, []string{"Mise à l'heure (NTP)", "ntp.example.org · chrony"}, []string{"écart de"})
	_, page, _ = b.get(adm, "/machines/win")
	pageContient(t, page, []string{"Matériel et système", "w32time"}, nil)
	if _, page, _ = b.get(adm, "/data/goto"); strings.HasPrefix(page, "[") && !strings.Contains(page, "NTP") {
		t.Error("« NTP » introuvable par la recherche rapide")
	}
}

func TestHorlogeValeursAbsurdes(t *testing.T) {
	for _, v := range []float64{math.NaN(), math.Inf(1), math.Inf(-1), 1e300} {
		var h horlogeMachine
		h.lire(alertes.Echantillon{Etiquettes: labels.FromStrings("__name__", "mirador_machine_decalage_horloge_secondes"), Valeur: v})
		if h.EcartConnu {
			t.Errorf("%v accepté", v)
		}
	}
	if h := (horlogeMachine{EcartConnu: true, Ecart: time.Minute}); h.Decalee() {
		t.Error("60 s : pas encore décalée (même seuil que l'alerte)")
	}
}
