// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"bytes"
	"compress/gzip"
	"context"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/prometheus/prometheus/model/labels"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/base"
	"mirador-stack/internal/server/fluxbloques"
	"mirador-stack/internal/server/geoip"
	"mirador-stack/internal/server/stockage"
)

// SPEC § 455 : barres en part du plus bloqué ; rien pour zéro blocage.
func TestPartsBlocage(t *testing.T) {
	l := []adresseProposee{{N: 200}, {N: 50}, {N: 1}, {N: 0, SSH: 40}}
	partsBlocage(l, func(x *adresseProposee) (int, *int) { return x.N, &x.Part })
	var parts []int
	for _, x := range l {
		parts = append(parts, x.Part)
	}
	if !slices.Equal(parts, []int{100, 25, 1, 0}) {
		t.Errorf("parts : %v", parts)
	}
	partsBlocage([]adresseProposee{{SSH: 3}}, func(x *adresseProposee) (int, *int) { return x.N, &x.Part }) // tout à zéro
}

// La page complète : chiffres, groupes avec leurs pays, une barre d'actions
// par liste, publiées ; un compte en lecture n'a ni case ni bouton.
func TestPageBlocage(t *testing.T) {
	b := nouveauBanc(t)
	ctx, m := context.Background(), b.h.maintenant()
	db, err := base.Ouvrir(filepath.Join(t.TempDir(), "flux.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ssh, err := fluxbloques.NouveauxEchecsSSH(ctx, db, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	ssh.Maintenant = b.h.maintenant
	b.c.opt.Flux = &fluxbloques.Flux{SSH: ssh}
	for _, ip := range []string{"45.1.2.3", "45.1.2.4", "46.7.7.7"} {
		for range 40 {
			ssh.Lignes([]stockage.Ligne{{Msg: "Failed password for root from " + ip + " port 4 ssh2",
				Champs: map[string]string{"job": "journal", "unit": "ssh.service", "host": "vps1"}}})
		}
	}
	ssh.Ecrire(ctx)
	dossier := t.TempDir()
	var z bytes.Buffer
	zw := gzip.NewWriter(&z)
	_, _ = zw.Write([]byte("45.1.0.0,45.1.255.255,64510,\"Exemple Cloud\"\n46.7.0.0,46.7.255.255,64511,\"Autre SARL\"\n"))
	_ = zw.Close()
	if err := os.WriteFile(filepath.Join(dossier, "dbip-asn-lite.csv.gz"), z.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	b.c.opt.Reseaux = &geoip.Base{Dossier: dossier, Journal: slog.New(slog.DiscardHandler), Reseaux: true}
	r := blocageDefaut()
	r.Actif = true
	r.Ajouts = []AjoutBlocage{{IP: "45.7.7.7", Jusqu: toujoursBlocage, Par: "admin"}}
	r.Plages = []AjoutBlocage{{IP: "45.8.8.0/24", Jusqu: m.Add(unJour).Unix(), Par: "admin"}}
	if err := b.c.ecrireBlocage(ctx, r, "test", "test", "", m); err != nil {
		t.Fatal(err)
	}
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(cl, "/blocked-flows?vue=blocage")
	corps = strings.ReplaceAll(corps, "&#39;", "'")
	for _, x := range []string{`<b>1</b><span>adresse bloquée</span>`, `<b>1</b><span>plage bloquée</span>`, `<div class="flux-case attention"><b>3</b><span>À confirmer</span>`,
		`<use href="#i-globe"></use></svg>Monde</a>`, `<use href="#i-bouclier"></use></svg>Liste de blocage`, // onglets : icônes dessinées (SPEC § 457)
		`<b>Exemple Cloud</b>`, "2 adresses", "80 SSH ratées", "Autres adresses", "Adresses publiées (2)", "Bloquer les adresses cochées", `value="45.8.8.0/24"`} {
		if !strings.Contains(corps, x) {
			t.Errorf("absent : %s", x)
		}
	}
	if n := strings.Count(corps, "data-compte-coches"); n != 1 {
		t.Errorf("%d barre(s) d'actions, une voulue", n)
	}
	// Liste simple : les mêmes adresses, sans groupe.
	if _, s, _ := b.get(cl, "/blocked-flows?vue=blocage&liste=simple"); strings.Contains(s, `class="bl-groupe"`) || strings.Count(s, `name="ip" value="45.1.2.`) != 2 {
		t.Error("liste simple")
	}
	_, s, _ := b.get(b.connecterLecture(t), "/blocked-flows?vue=blocage")
	if !strings.Contains(s, "45.1.2.3") || strings.Contains(s, "data-cocher") || strings.Contains(s, `name="action"`) || strings.Contains(s, "lecteurs à jour") {
		t.Error("compte en lecture : adresses sans case ni bouton attendues")
	}
}

// SPEC § 456 : requêtes par minute de chaque point, pour savoir ce que vaut
// un p95 ; un instant jamais relevé reste à zéro.
func TestCourbeTempsNombre(t *testing.T) {
	serie := func(le string, v ...float64) alertes.Courbe {
		return alertes.Courbe{Etiquettes: labels.FromStrings("le", le), T: []int64{1000, 2000, 3000}, V: v}
	}
	j := jsonLatenceTW(&req{l: i18n.FR}, []int64{1000, 2000, 3000, 4000}, latenceTW([]alertes.Courbe{serie("2.5", 0.5, 0, 0.0251), serie("+Inf", 0.5, 0, math.NaN())}), nil)
	if !j.Fourchette || !slices.Equal(j.Nb, []float64{30, 0, 0, 0}) || !slices.Equal(j.Calme, []int{1}) {
		t.Errorf("%+v", j)
	}
}
