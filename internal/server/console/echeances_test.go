// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/url"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/flotte"
)

func TestNouvelleDateFin(t *testing.T) {
	le := time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)
	for _, x := range []struct {
		t     time.Time
		jours int
	}{
		{time.Date(2026, 12, 22, 0, 10, 0, 0, fuseau.Load()), 0},
		{time.Date(2026, 12, 22, 23, 50, 0, 0, fuseau.Load()), 0},
		{time.Date(2026, 12, 23, 0, 10, 0, 0, fuseau.Load()), -1},
		{time.Date(2026, 9, 1, 12, 0, 0, 0, fuseau.Load()), 112}, // passage à l'heure d'hiver
	} {
		if d := nouvelleDateFin(le, x.t); d.Jours != x.jours || d.Passee() != (x.jours < 0) {
			t.Errorf("%s : %+v", x.t, d)
		}
	}
	if nouvelleDateFin(time.Time{}, le).Connue() {
		t.Error("sans date : connue")
	}
}

// Garantie et fin de support (SPEC § 280) : date du système, date saisie,
// inventaire, vue d'ensemble, résumé, module décoché.
func TestEcheancesMachine(t *testing.T) {
	b := nouveauBanc(t)
	ctx := t.Context()
	b.machinesApprouvees(t, "vieux", "pve", "neuf", "win", "nas")
	_, _ = b.db.Exec(`UPDATE machines SET version_agent = '0.22.0' WHERE nom <> 'nas'`)
	m := b.h.maintenant()
	os := func(nom, id, version, joli string) serieTest {
		return serieTest{[]string{"__name__", "node_os_info", "instance", nom, "id", id, "version_id", version, "pretty_name", joli}, constante(1)}
	}
	b.metriquesSimulees(t, []serieTest{
		os("vieux", "debian", "8", "Debian GNU/Linux 8 (jessie)"),
		os("pve", "debian", "12", "Debian GNU/Linux 12 (bookworm)"),
		{[]string{"__name__", "mirador_pve_invite_info", "instance", "pve", "id", "100"}, constante(1)},
		os("neuf", "arch", "", "Arch Linux"),
		{[]string{"__name__", "node_uname_info", "instance", "win", "sysname", "Windows", "release", "10.0.20348", "version", "Windows Server 2022 Standard 21H2 (20348.1)"}, constante(1)},
	})
	es := b.c.echeances(ctx, i18n.FR, "", m)
	jour := func(nom string) string {
		if e := es[nom]; e != nil && e.Support.Connue() {
			return e.Support.ISO()
		}
		return ""
	}
	for nom, attendu := range map[string]string{"vieux": "2020-06-30", "pve": "2026-08-31", "neuf": "", "win": "2031-10-14", "nas": ""} {
		if v := jour(nom); v != attendu {
			t.Errorf("%s : %q, attendu %q", nom, v, attendu)
		}
	}
	if len(b.c.echeances(ctx, i18n.FR, "pve", m)) != 1 {
		t.Error("une seule machine demandée")
	}
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	verifier := func(page string, presents, absents []string) {
		t.Helper()
		_, corps, _ := b.get(cl, page)
		for _, x := range presents {
			if !strings.Contains(corps, x) {
				t.Errorf("%s : %q absent", page, x)
			}
		}
		for _, x := range absents {
			if strings.Contains(corps, x) {
				t.Errorf("%s : %q en trop", page, x)
			}
		}
	}
	verifier("/machines/vieux", []string{`id="echeances"`, "système sans support", "30/06/2020", "Debian GNU/Linux 8"}, nil)
	verifier("/inventory", []string{`id="echeances"`, `/machines/vieux#echeances`, "support fini le 30/06/2020"}, []string{`/machines/win#echeances`, `/machines/nas#echeances`})
	verifier("/", []string{"sans support, ou bientôt"}, nil)

	// Équipement : dates saisies.
	envoyer := func(nom string, v url.Values) {
		t.Helper()
		v.Set("csrf", b.csrf(cl, "/machines/"+nom))
		v.Set("action", "echeances")
		b.post(cl, "/machines/"+nom, v)
	}
	bientot := m.AddDate(0, 0, 40).Format(time.DateOnly)
	envoyer("nas", url.Values{"garantie": {bientot}, "garantie_note": {"Contrat\n<42>"}, "support": {"2031-01-01"}})
	verifier("/machines/nas", []string{"fin de garantie proche", "Contrat &lt;42&gt;", "01/01/2031", "date saisie"}, nil)
	verifier("/inventory", []string{`/machines/nas#echeances`}, nil)
	if s := b.c.ligneResumeEcheances(ctx, m, i18n.FR); !strings.Contains(s, "nas garantie jusqu'au") || strings.Contains(s, "vieux") {
		t.Errorf("résumé : %q", s)
	}
	// Refusés : rien ne change.
	envoyer("nas", url.Values{"garantie": {"31/12/2027"}})
	envoyer("nas", url.Values{"garantie": {"0001-01-01"}})
	envoyer("nas", url.Values{"garantie_note": {strings.Repeat("x", 201)}})
	if e, _ := flotte.ToutesEcheances(ctx, b.db); e["nas"].Garantie != bientot || e["nas"].GarantieNote != "Contrat <42>" {
		t.Errorf("saisie refusée enregistrée : %+v", e["nas"])
	}
	// Une date saisie passe devant celle du système (support payant) et suit
	// un renommage.
	envoyer("vieux", url.Values{"support": {"2030-01-01"}})
	if err := flotte.Renommer(ctx, b.db, "vieux", "jessie", "test", m); err != nil {
		t.Fatal(err)
	}
	if e := b.c.echeances(ctx, i18n.FR, "jessie", m)["jessie"]; e == nil || !e.SupportSaisi || e.Support.ISO() != "2030-01-01" {
		t.Errorf("date saisie après renommage : %+v", e)
	}
	// Module décoché : plus rien nulle part, formulaire refusé, dates gardées.
	if err := b.c.ecrireModules(ctx, ReglagesModules{Caches: []string{cleModuleEcheances}}, "test", "", m); err != nil {
		t.Fatal(err)
	}
	verifier("/machines/nas", nil, []string{`id="echeances"`, "fin de garantie proche"})
	verifier("/inventory", nil, []string{`id="echeances"`, "support jusqu", "support fini"})
	verifier("/", nil, []string{"sans support, ou bientôt"})
	if _, csv, _ := b.get(cl, "/inventory?format=csv"); strings.Contains(csv, "Fin de support") {
		t.Error("CSV : colonnes du module décoché")
	}
	if s := b.c.ligneResumeEcheances(ctx, m, i18n.FR); s != "" {
		t.Errorf("résumé, module décoché : %q", s)
	}
	envoyer("nas", url.Values{"garantie": {""}})
	_ = b.c.ecrireModules(ctx, ReglagesModules{}, "test", "", m)
	if e, _ := flotte.ToutesEcheances(ctx, b.db); e["nas"].Garantie != bientot {
		t.Error("dates perdues avec le module décoché")
	}
	if _, csv, _ := b.get(cl, "/inventory?format=csv"); !strings.Contains(csv, "Fin de support") || !strings.Contains(csv, "2026-08-31") {
		t.Errorf("CSV : %s", csv)
	}
}
