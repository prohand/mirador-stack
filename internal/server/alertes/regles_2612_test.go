// SPDX-License-Identifier: GPL-3.0-or-later

package alertes

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
)

// serieFixe : « nom clé valeur clé valeur… » tenue à v pendant 10 min.
type serieFixe struct {
	s string
	v float64
}

// valeursRegle : ce que rend l'expression d'une règle fournie, en
// « étiquettes demandées » → valeur.
func valeursRegle(t *testing.T, nom string, cles []string, series ...serieFixe) map[string]float64 {
	t.Helper()
	db := tsdbTest(t)
	t0 := time.Now().Truncate(time.Minute)
	for _, s := range series {
		m := strings.Fields(s.s)
		ecrirePoints(t, db, labels.FromStrings(append([]string{"__name__"}, m...)...), t0.Add(-10*time.Minute), t0, time.Minute,
			func(time.Time) float64 { return s.v })
	}
	ech, err := NouveauLecteur(db, nil).Instant(context.Background(), regleFournie(t, nom).Expr, t0)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]float64{}
	for _, e := range ech {
		var l []string
		for _, c := range cles {
			l = append(l, e.Etiquettes.Get(c))
		}
		out[strings.Join(l, " ")] = e.Valeur
	}
	return out
}

func attendreVus(t *testing.T, quoi string, vus map[string]float64, attendus ...string) {
	t.Helper()
	var l []string
	for k := range vus {
		l = append(l, k)
	}
	slices.Sort(l)
	if !slices.Equal(l, attendus) {
		t.Errorf("%s : %q, attendu %q", quoi, l, attendus)
	}
}

// SPEC § 408 : une seule alerte par cluster ; l'avis d'un nœud isolé (sans
// quorum) sur les autres est écarté.
func TestReglesCluster(t *testing.T) {
	const q, n = "mirador_pve_cluster_quorum cluster a instance ", "mirador_pve_noeud_en_ligne cluster a instance "
	series := []serieFixe{
		{q + "pve1", 1}, {q + "pve2", 1}, {q + "pve3", 0},
		{n + "pve1 noeud pve2", 1}, {n + "pve1 noeud pve3", 0}, {n + "pve2 noeud pve1", 1}, {n + "pve2 noeud pve3", 0},
		{n + "pve3 noeud pve1", 0}, {n + "pve3 noeud pve2", 0},
	}
	if v := valeursRegle(t, "ProxmoxQuorumPerdu", []string{"cluster"}, series...); len(v) != 1 || v["a"] != 1 {
		t.Errorf("quorum : %v", v)
	}
	attendreVus(t, "nœuds", valeursRegle(t, "ProxmoxNoeudHorsCluster", []string{"cluster", "noeud"}, series...), "a pve3")
	const r = "mirador_pve_replication_echecs instance pve1 cible pve2 id "
	v := valeursRegle(t, "ProxmoxReplicationEnEchec", []string{"id", "nom", "cible"},
		serieFixe{r + "100", 3}, serieFixe{r + "101", 1}, serieFixe{r + "102", 0},
		serieFixe{"mirador_pve_invite_info instance pve1 type qemu id 100 nom web", 1},
		serieFixe{"mirador_pve_invite_info instance pve1 type qemu id 101 nom dns", 1})
	if len(v) != 1 || v["100 web pve2"] != 3 {
		t.Errorf("réplications : %v", v)
	}
}

func TestRegleHeure(t *testing.T) {
	attendreVus(t, "heure", valeursRegle(t, "HeureNonSynchronisee", []string{"instance"},
		serieFixe{"mirador_heure_synchronisee instance a job agent", 0}, serieFixe{"mirador_heure_synchronisee instance b job agent", 1}), "a")
}

// SPEC § 409 : presque pleine et pleine ne sonnent jamais ensemble ; un
// serveur confirmé pour un collecteur reste inconnu pour un autre.
func TestReglesDHCP(t *testing.T) {
	var series []serieFixe
	for r, prises := range map[string]float64{"r80": 80, "r90": 90, "r95": 95, "r100": 100} {
		series = append(series, serieFixe{"mirador_dhcp_etendue_prises instance dhcp1 nom n reseau " + r, prises},
			serieFixe{"mirador_dhcp_etendue_adresses instance dhcp1 nom n reseau " + r, 100})
	}
	attendreVus(t, "presque pleine", valeursRegle(t, "DhcpPlagePresquePleine", []string{"reseau"}, series...), "r95")
	attendreVus(t, "pleine", valeursRegle(t, "DhcpPlagePleine", []string{"reseau"}, series...), "r100")

	vu := func(col, serveur string) serieFixe {
		return serieFixe{"mirador_dhcp_serveur_vu instance " + col + " collecteur " + col + " interface eth0 serveur " + serveur, 1}
	}
	attendreVus(t, "inconnus", valeursRegle(t, "DhcpServeurInconnu", []string{"collecteur", "serveur"},
		vu("c1", "192.168.1.1"), vu("c2", "192.168.1.1"), vu("c1", "192.168.1.2"), vu("c1", "192.168.1.66"),
		serieFixe{MetriqueDHCPConnu + " collecteur c1 serveur 192.168.1.1", 1},
		serieFixe{"mirador_dhcp_serveur_leazone collecteur c1 instance dhcp1 job leazone serveur 192.168.1.2", 1}),
		"c1 192.168.1.66", "c2 192.168.1.1")
}

// SPEC § 411 : un tunnel coupé, et un serveur muet.
func TestReglesPangolin(t *testing.T) {
	series := []serieFixe{{"mirador_pangolin_tunnel serveur a site bureau", 0}, {"mirador_pangolin_tunnel serveur a site atelier", 1},
		{"mirador_pangolin_joignable serveur a", 1}, {"mirador_pangolin_joignable serveur b", 0}}
	attendreVus(t, "coupé", valeursRegle(t, "TunnelCoupe", []string{"serveur", "site"}, series...), "a bureau")
	attendreVus(t, "muet", valeursRegle(t, "PangolinIllisible", []string{"serveur"}, series...), "b")
}

// SPEC § 559 : trois arrêts imprévus en une heure.
func TestRegleAgentEnBoucle(t *testing.T) {
	const m = "mirador_machine_agent_arrets_heure programme mirador-agent instance "
	attendreVus(t, "boucle", valeursRegle(t, "AgentPlanteEnBoucle", []string{"instance"}, serieFixe{m + "a", 2}, serieFixe{m + "b", 3}, serieFixe{m + "c", 9}), "b", "c")
}
