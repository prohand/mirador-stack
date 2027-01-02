// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/taches"
)

// SPEC § 627 : une ligne par travail, les élagages VM par VM réunis, les
// problèmes en premier, les travaux supprimés oubliés.
func TestEntretiensPBS(t *testing.T) {
	m := time.Unix(1_800_000_000, 0)
	det := map[string]*taches.Detectee{}
	tache := func(nom string, il time.Duration, r taches.Releve) {
		r.Fin, r.Debut = m.Add(-il), m.Add(-il-10*time.Minute)
		x := &taches.Detectee{Machine: "pbs1", Source: "pbs", Nom: nom, Releve: r}
		det[x.Cle()] = x
	}
	sup := func(n, g string) []taches.InfoReleve {
		return []taches.InfoReleve{{Nom: "Sauvegardes supprimées", Valeur: n}, {Nom: "Sauvegardes gardées", Valeur: g}}
	}
	tache("garbage_collection principal", 4*time.Hour, taches.Releve{})
	tache("verificationjob principal:v-neuf", 3*time.Hour, taches.Releve{Code: 1, Erreurs: []string{"vérification en échec : vm/101/2027-01-01T01:00:00Z",
		"vérification en échec : vm/101/2026-12-31T01:00:00Z", "vérification en échec : host/portable/2026-12-31T01:00:00Z", "autre erreur"}})
	tache("verificationjob principal:v-supprime", 60*24*time.Hour, taches.Releve{Code: 1})
	tache(`prune principal:vm\x2d101`, 6*time.Hour, taches.Releve{Resume: sup("1", "7")})
	tache(`prune principal:ct\x2d105`, 7*time.Hour, taches.Releve{Resume: sup("≥ 2", "9")})
	tache(`prune principal:ct\x2d119`, 200*time.Hour, taches.Releve{Resume: sup("5", "5")}) // VM supprimée depuis
	tache("prunejob copie:s-1", 40*24*time.Hour, taches.Releve{Resume: sup("12", "310")})   // ne tourne plus
	tache("verify principal", 20*24*time.Hour, taches.Releve{Code: 1})                      // à la main, refait depuis
	tache("backup principal:vm-101", time.Hour, taches.Releve{})
	inv := invitesPVE{tous: map[string][]inviteVu{"101": {{"vm", "web"}}}}
	q := &req{r: httptest.NewRequest("GET", "/backups", nil), t: m, l: i18n.FR}
	ls := entretiensPBS(q, donneesTaches{det: det}, inv)
	var vus []string
	for _, l := range ls {
		vus = append(vus, l.Datastore+" "+l.Genre+" "+l.Etat())
	}
	if attendu := []string{"principal verif en échec", "copie elagage ancien", "principal elagage OK", "principal gc OK"}; !slices.Equal(vus, attendu) {
		t.Fatalf("lignes : %q, attendu %q", vus, attendu)
	}
	if v := ls[0]; !slices.Equal(v.Abimees, []string{"VM 101 web (2)", "portable"}) || v.Sous != "travail v-neuf" {
		t.Errorf("vérification : %+v", v)
	}
	if p := ls[2]; !p.Reunie || len(p.Puces) != 2 || p.Puces[0].Texte != "Sauvegardes supprimées : ≥ 3" || p.Puces[1].Texte != "Sauvegardes gardées : 16" {
		t.Errorf("élagages réunis : %+v", p)
	}
	b := bilansEntretien(ls)
	if len(b) != 3 || b[0].Etat != "en échec" || b[1].Etat != "ancien" || b[2].Etat != "OK" {
		t.Errorf("bilan : %+v", b)
	}
	// Un élagage d'une VM en échec : l'erreur à ouvrir est la sienne.
	tache(`prune principal:ct\x2d105`, 7*time.Hour, taches.Releve{Code: 1})
	if l := entretiensPBS(q, donneesTaches{det: det}, inv); !slices.ContainsFunc(l, func(l ligneEntretien) bool {
		return l.Reunie && l.Code == 1 && strings.Contains(l.Nom, "105")
	}) {
		t.Errorf("échec d'une VM perdu : %+v", l)
	}
}

func TestValeurPBS(t *testing.T) {
	for v, x := range map[string][2]string{"345.6 GiB (7.39%)": {"345,6 Go (7,39 %)", "345.6 GB (7.39%)"}, "13.53": {"13,53", "13.53"}, "≥ 48": {"≥ 48", "≥ 48"}} {
		if fr, en := valeurPBS(i18n.FR, v), valeurPBS(i18n.EN, v); fr != x[0] || en != x[1] {
			t.Errorf("%q : %q et %q", v, fr, en)
		}
	}
}

func TestReglageEntretien(t *testing.T) {
	m := time.Unix(1_800_000_000, 0)
	for nom, x := range map[string]struct {
		heures  []int
		periode time.Duration
	}{
		"une seule fois": {[]int{0}, 7 * 24 * time.Hour},
		"chaque jour":    {[]int{0, 24, 49}, 24 * time.Hour},
		"chaque semaine": {[]int{0, 168, 336}, 7 * 24 * time.Hour},
		"chaque mois":    {[]int{0, 720}, 31 * 24 * time.Hour},
	} {
		var h []taches.Execution
		for _, n := range x.heures {
			h = append(h, taches.Execution{Fin: m.Add(time.Duration(n) * time.Hour)})
		}
		r := reglageEntretien("prunejob a:b", h)
		if r.Periode != x.periode || taches.Verifier(r) != nil {
			t.Errorf("%s : %v (%v)", nom, r.Periode, taches.Verifier(r))
		}
	}
}

// La page : colonne Élagage, bloc « Entretien des datastores », ligne de
// rappel dans l'onglet Sauvegardes.
func TestPageEntretien(t *testing.T) {
	b := nouveauBanc(t)
	m := b.h.maintenant()
	fin := float64(m.Add(-2 * time.Hour).Unix())
	et := func(nom string, l ...string) []string {
		return append([]string{"__name__", nom, "job", "node", "instance", "pbs1"}, l...)
	}
	series := []serieTest{
		{et("mirador_pbs_datastore_octets", "datastore", "principal", "type", "total"), constante(1 << 40)},
		{et("mirador_pbs_datastore_octets", "datastore", "principal", "type", "libre"), constante(400 << 30)},
	}
	for nom, code := range map[string]float64{"prunejob principal:s-1": 0, "verificationjob principal:v-1": 1} {
		series = append(series, serieTest{et("mirador_tache_fin_timestamp_seconds", "source", "pbs", "tache", nom), constante(fin)},
			serieTest{et("mirador_tache_code", "source", "pbs", "tache", nom), constante(code)})
	}
	series = append(series, serieTest{et("mirador_tache_resume", "source", "pbs", "tache", "prunejob principal:s-1", "rang", "1", "nom", "Sauvegardes supprimées", "valeur", "12"), constante(1)})
	b.metriquesSimulees(t, series)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	code, page, _ := b.get(c, "/backups")
	if code != http.StatusOK {
		t.Fatalf("page : %d", code)
	}
	for _, attendu := range []string{`id="entretien"`, "Sauvegardes supprimées : 12", "travail s-1", `class="bilan-entretien"`, `value="/backups#stockage"`, "/tasks/error?cle="} {
		if !strings.Contains(page, attendu) {
			t.Errorf("page : %q absent", attendu)
		}
	}
}
