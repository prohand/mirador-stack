// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/stockage"
	"mirador-stack/internal/server/stockage/journaux"
)

// Origine d'une ligne : unité, sinon conteneur, sinon programme (§ 247).
func TestOrigineLog(t *testing.T) {
	cas := []struct {
		champs map[string]string
		veut   string
	}{
		{map[string]string{"unit": "ssh.service", "ident": "sshd"}, "ssh.service"},
		{map[string]string{"container": "web"}, "web"},
		{map[string]string{"ident": "kernel"}, "kernel"},
		{map[string]string{"job": "journal"}, ""},
	}
	for _, c := range cas {
		if got := origineLog(c.champs); got != c.veut {
			t.Errorf("origineLog(%v) = %q, veut %q", c.champs, got, c.veut)
		}
	}
}

// « stderr » montré seulement si le niveau est grave ou inconnu (§ 330).
func TestFluxLog(t *testing.T) {
	cas := []struct{ flux, niveau, veut string }{
		{"stderr", "info", ""},
		{"stderr", "INFO", ""},
		{"stderr", "notice", ""},
		{"stderr", "debug", ""},
		{"stderr", "warning", "stderr"},
		{"stderr", "err", "stderr"},
		{"stderr", "", "stderr"},
		{"stdout", "", ""},
		{"stdout", "err", ""},
		{"", "err", ""}, // pas un conteneur
	}
	for _, c := range cas {
		champs := map[string]string{"stream": c.flux}
		if c.niveau != "" {
			champs["level"] = c.niveau
		}
		if got := fluxLog(champs); got != c.veut {
			t.Errorf("fluxLog(%q, %q) = %q, veut %q", c.flux, c.niveau, got, c.veut)
		}
	}
}

// Onglets : Équipements seulement s'il y a du syslog ; changer de source
// retire le filtre de l'autre source (unité ↔ conteneur).
func TestOngletsSources(t *testing.T) {
	id := func(s string) string { return s }
	v := url.Values{"job": {"journal"}, "unit": {"ssh.service"}, "host": {"pc"}}
	o := ongletsSources(v, []string{"journal", "docker"}, id)
	var titres []string
	for _, x := range o {
		titres = append(titres, x.Titre)
	}
	if strings.Join(titres, ",") != "Tout,Système,Docker" {
		t.Fatalf("onglets : %v", titres)
	}
	if !o[1].Actif || o[0].Actif {
		t.Error("onglet actif")
	}
	if strings.Contains(o[2].Lien, "unit=") || !strings.Contains(o[2].Lien, "job=docker") || !strings.Contains(o[2].Lien, "host=pc") {
		t.Errorf("lien Docker : %s", o[2].Lien)
	}
	if strings.Contains(o[0].Lien, "job=") || !strings.Contains(o[0].Lien, "unit=ssh.service") {
		t.Errorf("lien Tout : %s", o[0].Lien)
	}
	o = ongletsSources(url.Values{}, []string{"docker", "syslog", "fichier"}, id)
	titres = titres[:0]
	for _, x := range o {
		titres = append(titres, x.Titre)
	}
	if strings.Join(titres, ",") != "Tout,Système,Docker,Équipements,fichier" {
		t.Fatalf("onglets : %v", titres)
	}
}

// Page : onglets, pastille de source, programme d'une ligne sans unité,
// stderr d'un conteneur, filtre Conteneur visible sur l'onglet Docker ;
// mode direct : mêmes informations.
func TestPageLogsSources(t *testing.T) {
	b := nouveauBanc(t)
	m := b.h.maintenant()
	jx, err := journaux.Ouvrir(journaux.Options{Dossier: t.TempDir(), Maintenant: b.h.maintenant})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = jx.Fermer() })
	b.c.opt.Logs = jx
	_ = jx.Ecrire(context.Background(), []stockage.Ligne{
		{T: m.Add(-3 * time.Minute).UnixMilli(), Msg: "level=error msg=échec", Champs: map[string]string{"host": "web1", "job": "docker", "container": "app", "stream": "stderr", "level": "err"}},
		{T: m.Add(-2 * time.Minute).UnixMilli(), Msg: "Out of memory: Killed process 42", Champs: map[string]string{"host": "web1", "job": "journal", "ident": "kernel", "level": "err"}},
	})
	c, _ := b.premierAdmin("admin", mdpAdmin)
	code, corps, _ := b.get(c, "/logs?periode=1h")
	if code != 200 {
		t.Fatalf("code %d", code)
	}
	for _, attendu := range []string{
		`<nav class="logs-sources"`, `>Système</a>`, `>Docker</a>`,
		`<span class="logs-src src-docker" title="Docker">Docker</span> app <span class="logs-flux"`, `>stderr</span>`,
		`<span class="logs-src src-systeme" title="Système">Système</span> kernel`,
	} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("page : %q absent", attendu)
		}
	}
	if strings.Contains(corps, `>Équipements</a>`) {
		t.Error("onglet Équipements sans ligne syslog")
	}
	// Onglet Docker : filtre Conteneur dans la première ligne de filtres,
	// avant « Plus de filtres ».
	_, corps, _ = b.get(c, "/logs?periode=1h&job=docker")
	i, j := strings.Index(corps, `<select name="container">`), strings.Index(corps, `class="logs-plus"`)
	if i < 0 || j < 0 || i > j {
		t.Errorf("filtre Conteneur pas en évidence (%d, %d)", i, j)
	}
	if strings.Contains(corps, "kernel") {
		t.Error("onglet Docker : ligne du journal affichée")
	}

	f, _ := lireFiltresLogs(url.Values{"periode": {"1h"}}, m)
	rep, err := b.c.lignesDepuis(context.Background(), f, m.Add(-10*time.Minute).UnixMilli(), m, nil)
	if err != nil || len(rep.Lignes) != 2 {
		t.Fatalf("direct : %+v %v", rep, err)
	}
	js, _ := json.Marshal(rep.Lignes)
	for _, attendu := range []string{`"source":"Docker","classe_source":"src-docker","flux":"stderr"`, `"origine":"kernel"`} {
		if !strings.Contains(string(js), attendu) {
			t.Errorf("direct : %s absent de %s", attendu, js)
		}
	}
}
