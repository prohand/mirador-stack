// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"log/slog"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	scriptblocage "mirador-stack/deploy/blocage"
	"mirador-stack/internal/server/base"
	"mirador-stack/internal/server/fluxbloques"
	"mirador-stack/internal/server/geoip"
	"mirador-stack/internal/server/stockage"
)

// Connexions SSH ratées proposées, jamais publiées toutes seules ; recherche
// d'une adresse (SPEC § 328).
func TestBlocageSSHEtRecherche(t *testing.T) {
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
	rates := func(ip string, n int) {
		for range n {
			ssh.Lignes([]stockage.Ligne{{Msg: "Failed password for root from " + ip + " port 4 ssh2",
				Champs: map[string]string{"job": "journal", "unit": "ssh.service", "host": "vps1"}}})
		}
	}
	rates("45.1.2.3", 40)
	rates("45.1.2.4", 19) // sous le seuil
	rates("45.9.9.9", 30) // protégée
	ssh.Ecrire(ctx)
	if _, err := b.db.Exec(`INSERT INTO ssh_adresses(machine, adresse, utilisateur, premiere, derniere) VALUES ('vps1', '45.1.2.3', 'admin', 1, 1)`); err != nil {
		t.Fatal(err)
	}
	r := blocageDefaut()
	r.Actif, r.Auto, r.Exclus = true, true, "45.9.9.9 # bureau"
	r.Ajouts = []AjoutBlocage{{IP: "45.7.7.7", Jusqu: toujoursBlocage, Par: "admin"}}
	r.Plages = []AjoutBlocage{{IP: "45.8.8.0/24", Jusqu: m.Add(unJour).Unix(), Par: "admin"}}
	if err := b.c.ecrireBlocage(ctx, r, "test", "test", "", m); err != nil {
		t.Fatal(err)
	}
	l, err := b.c.listeBlocage(ctx, m)
	if err != nil || len(l.Proposees) != 1 || l.Proposees[0].IP != "45.1.2.3" || l.Proposees[0].SSH != 40 || strings.Join(l.Publiees, " ") != "45.7.7.7" {
		t.Fatalf("liste : %+v, %v", l, err)
	}
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	for adresse, veut := range map[string]string{
		"45.7.7.7": "Fin : jamais.", "45.8.8.200": "bloquée par une plage", "45.9.9.9": "liste « Jamais bloquées »",
		"45.1.2.3": "connexion SSH réussie sur vps1", "45.1.2.4": "19 SSH ratées", "192.168.1.2": "réseau local",
		"1.1.1.1": "résolveur DNS public", "bidon": "adresse IP entière attendue", "::ffff:45.7.7.7": "Fin : jamais.",
	} {
		_, corps, _ := b.get(cl, "/blocked-flows?vue=blocage&adresse="+adresse)
		i := strings.Index(corps, `class="bl-trouve"`)
		if i < 0 {
			t.Errorf("%s : pas de réponse", adresse)
			continue
		}
		if s, _, _ := strings.Cut(corps[i:], "</div>"); !strings.Contains(strings.ReplaceAll(s, "&#39;", "'"), veut) {
			t.Errorf("%s : %q absent de %s", adresse, veut, s)
		}
	}
	// 0 : connexions SSH pas comptées.
	r.MinSSH = 0
	if err := b.c.ecrireBlocage(ctx, r, "test", "test", "", m); err != nil {
		t.Fatal(err)
	}
	if l, _ := b.c.listeBlocage(ctx, m); len(l.Proposees) != 0 {
		t.Errorf("SSH coupé : %+v", l.Proposees)
	}
	if r.MinSSH = 3; r.valider() == nil {
		t.Error("seuil de 3 accepté")
	}
}

func TestGrouperParReseau(t *testing.T) {
	x := func(ip string, as uint32, nom string, n int) adresseProposee {
		return adresseProposee{IP: ip, N: n, Reseau: geoip.Reseau{AS: as, Nom: nom}}
	}
	l := []adresseProposee{x("1", 7, "Seul", 9), x("2", 1, "Un", 5), x("3", 0, "", 50), x("4", 1, "Un", 6), x("5", 2, "Deux", 1), x("6", 2, "Deux", 1), x("7", 2, "Deux", 1)}
	g := grouperParReseau(l)
	if len(g) != 3 || g[0].Nom != "Deux" || g[1].Nom != "Un" || g[1].N != 11 || g[2].Nom != "" || len(g[2].Lignes) != 2 || g[2].Lignes[0].IP != "3" {
		t.Errorf("groupes : %+v", g)
	}
	if g := grouperParReseau(l[:3]); g != nil {
		t.Errorf("aucun hébergeur à deux adresses : %+v", g)
	}
}

// Version du script : dite, déduite, et jamais plus vieille que nécessaire
// dans le script livré.
func TestVersionScriptBlocage(t *testing.T) {
	for _, x := range []struct {
		url, agent, nom string
		veut            int
	}{{"/?v=3", "curl/8.5", "vps1", 3}, {"/", "curl/8.5", "vps1", 2}, {"/", "curl/8.5", "", 1}, {"/", "OPNsense", "", 0}, {"/?v=-2", "OPNsense", "opnsense", 0}} {
		q := httptest.NewRequest("GET", x.url, nil)
		q.Header.Set("User-Agent", x.agent)
		if v := versionScript(q, x.nom); v != x.veut {
			t.Errorf("%+v : %d", x, v)
		}
	}
	m := regexp.MustCompile(`(?m)^VERSION=(\d+)`).FindSubmatch(scriptblocage.Script)
	if m == nil {
		t.Fatal("version absente du script")
	}
	if v, _ := strconv.Atoi(string(m[1])); v < versionNecessaire {
		t.Errorf("script livré %d, nécessaire %d", v, versionNecessaire)
	}
	b := nouveauBanc(t)
	ctx, t0 := context.Background(), b.h.maintenant()
	for i, v := range map[int]int{1: 1, 2: 2, 3: 0} {
		for k := range 6 {
			b.c.noterLecture(ctx, "vps"+strconv.Itoa(i), netip.MustParseAddr("198.51.100.4"), 100, v, t0.Add(time.Duration(k)*15*time.Minute))
		}
	}
	for _, x := range b.c.lecteursVus(ctx, nil, t0.Add(2*time.Hour)) {
		if x.Ancien != (x.Nom == "vps1") || len(x.Jours) != joursBilan {
			t.Errorf("%s : ancien %v, %d jours", x.Nom, x.Ancien, len(x.Jours))
		}
	}
	if j, total, haut := b.c.bilanJours(ctx, t0.Add(2*time.Hour)); total != 1800 || haut == 0 || len(j) != joursBilan {
		t.Errorf("bilan : %d en tout, %d au plus, %d jours", total, haut, len(j))
	}
}
