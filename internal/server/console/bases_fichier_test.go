// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"slices"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/alertes"
)

func TestPageBasesFichier(t *testing.T) {
	b, serie := bancMesures(t, "hote1", "hote2")
	t0 := b.h.maintenant()
	base := func(ilya time.Duration, machine, chemin, conteneur, moteur, programme string, octets, journal float64) {
		b.h.avancer(t0.Add(-ilya).Sub(b.h.maintenant()))
		ou := []string{"instance", machine, "job", "node", "chemin", chemin, "conteneur", conteneur}
		serie(1, append([]string{"__name__", "mirador_base_fichier_info", "moteur", moteur, "programme", programme}, ou...)...)
		for nom, v := range map[string]float64{"octets": octets, "journal_octets": journal, "ouverte": 1, "ecriture_timestamp_seconds": float64(t0.Add(-2 * time.Hour).Unix())} {
			serie(v, append([]string{"__name__", "mirador_base_fichier_" + nom}, ou...)...)
		}
	}
	base(7*24*time.Hour, "hote1", "/config/home.db", "maison", "sqlite", "python3", 1e9, 0)
	base(24*time.Hour, "hote1", "/config/home.db", "maison", "sqlite", "python3", 2e9, 0)
	base(7*time.Hour, "hote2", "/srv/x/photos.db", "", "sqlite", "photos", 1e8, 3e9)
	base(2*time.Minute, "hote1", "/config/home.db", "maison", "sqlite", "ancien", 6e9, 0)
	base(0, "hote1", "/config/home.db", "maison", "sqlite", "python3", 6e9, 0)
	base(0, "hote2", "/srv/x/photos.db", "", "sqlite", "photos", 1e8, 3e9)
	base(0, "hote2", "/srv/ventes.duckdb", "", "duckdb", "java", 5e6, 0)
	base(0, "hote2", "/var/lib/<b>petite.db", "", "sqlite", "p", 5e4, 0)
	base(0, "hote2", "/x.db", "", "inconnu", "p", 5e9, 0)
	// Bases du système (SPEC § 622) : une ligne pour toutes les machines. Dans
	// un conteneur, ou avec un journal qui déborde, elles restent en vue.
	for _, m := range []string{"hote1", "hote2"} {
		base(0, m, "/var/cache/fwupd/quirks.db", "", "sqlite", "fwupd", 8<<20, 0)
	}
	base(0, "hote1", "/var/cache/appli/vignettes.sqlite", "maison", "sqlite", "appli", 3e6, 0)
	base(0, "hote1", "/var/cache/perdu/gros.db", "", "sqlite", "perdu", 2e6, 2e9)

	b.c.noterBases(t.Context(), b.h.maintenant())
	if !b.c.basesVues.Load() {
		t.Error("entrée du menu absente")
	}
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(c, cheminBases)
	pageContient(t, corps, []string{
		`<strong>home.db</strong> <small class="doux">SQLite</small>`, `<a href="/containers/hote1/maison">maison</a>`, "+ 4,7 Go en 7 jours",
		"<strong>ventes.duckdb</strong>", "DuckDB</small>", "journal 2,8 Go", "sans sauvegarde connue",
		"Petites bases, moins de 1 Mo (1)", "&lt;b&gt;petite.db",
	}, []string{"ancien", "x.db</strong>", "<b>petite.db"})
	avant, systeme, ok := strings.Cut(corps, `id="bases-systeme"`)
	if !ok || strings.Count(corps, "<strong>quirks.db</strong>") != 1 || !strings.Contains(systeme, "<strong>quirks.db</strong>") ||
		!strings.Contains(systeme, "Bases du système (1)") || !strings.Contains(systeme, "16,0 Mo") || !strings.Contains(avant, "<strong>vignettes.sqlite</strong>") || !strings.Contains(avant, "<strong>gros.db</strong>") {
		t.Error("bases du système mal rangées")
	}
	if strings.Index(corps, "home.db") > strings.Index(corps, "ventes.duckdb") {
		t.Error("la plus grosse doit être en premier")
	}
	if !b.c.fichiersDuConteneur(t.Context(), "hote1", "maison", b.h.maintenant()) || b.c.fichiersDuConteneur(t.Context(), "hote2", "maison", b.h.maintenant()) {
		t.Error("lien depuis la fiche du conteneur")
	}
	vues := 0
	for _, r := range alertes.ReglesMirador() {
		chemin := map[string]string{"FichierBaseGrossitVite": "/config/home.db", "JournalBaseGonfle": "/srv/x/photos.db"}[r.Nom]
		if chemin == "" {
			continue
		}
		vues++
		ech, err := b.c.instant(t.Context(), r.Expr, b.h.maintenant())
		// gros.db, plus haut, a aussi un journal trop gros.
		ech = slices.DeleteFunc(ech, func(e alertes.Echantillon) bool { return strings.HasSuffix(e.Etiquettes.Get("chemin"), "/gros.db") })
		if err != nil || len(ech) != 1 || ech[0].Etiquettes.Get("chemin") != chemin {
			t.Errorf("%s : %v (%v)", r.Nom, ech, err)
		}
	}
	if vues != 2 {
		t.Errorf("%d règles sur 2", vues)
	}
}

// SPEC § 434 : une machine où l'on ne cherche pas est dite, avec la raison.
func TestBasesNonCherchees(t *testing.T) {
	b, serie := bancMesures(t, "a1", "a2", "a3", "a4", "a5", "win")
	t0 := b.h.maintenant()
	for _, m := range []string{"a1", "a2", "a3", "a4", "a5"} {
		serie(1, "__name__", "node_os_info", "instance", m, "job", "node", "id", "debian")
	}
	for m, x := range map[string]struct {
		age     float64
		version string
	}{"a1": {60, "0.40.0"}, "a2": {60, "0.38.1"}, "a3": {60, "0.40.0"}, "a4": {9e5, "0.40.0"}} { // a5 : pas d'assistant
		serie(x.age, "__name__", "mirador_agent_root_age_seconds", "instance", m, "job", "node")
		serie(1, "__name__", "mirador_agent_root_info", "instance", m, "job", "node", "version", x.version)
	}
	serie(0, "__name__", "mirador_bases_fichier_refus", "instance", "a1", "job", "node")
	serie(12, "__name__", "mirador_bases_fichier_refus", "instance", "a3", "job", "node")
	got := ""
	for _, x := range b.c.basesNonCherchees(t.Context(), t0) {
		got += x.Machine + " " + x.Raison + ";"
	}
	if got != "a2 assistant root trop ancien;a3 installation trop ancienne : il manque un droit à l'assistant root;a4 assistant root arrêté;a5 assistant root pas installé;" {
		t.Error(got)
	}
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(c, cheminBases)
	pageContient(t, corps, []string{"Pas cherchées, ou pas partout : 4 machines", "12 programme", "mirador-agent-install.sh --serveur"}, nil)
}
