// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"html"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/tsdb"

	"mirador-stack/internal/server/alertes"
)

// « C'est voulu partout » (SPEC § 365) : un clic pour le même conteneur avec
// les mêmes droits sur toutes les machines ; un droit de plus, ou un autre
// conteneur, reste montré ; « Remettre » rend tout.
func TestVouluPartout(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "web1", "web2", "web3")
	db, err := tsdb.Open(t.TempDir(), nil, nil, tsdb.DefaultOptions(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m, app := b.h.maintenant(), db.Appender(t.Context())
	droit := func(machine, nom, risque, detail string) {
		e := labels.FromStrings("__name__", "node_docker_container_risk", "instance", machine, "name", nom, "risk", risque, "detail", detail)
		if _, err := app.Append(0, e, m.Add(-30*time.Second).UnixMilli(), 1); err != nil {
			t.Fatal(err)
		}
	}
	for _, x := range []string{"web1", "web2", "web3"} {
		droit(x, "proxy", "socket", "")
	}
	droit("web3", "proxy", "privilegie", "") // un droit de plus : autre ligne
	droit("web1", "seul", "hote", "/etc")
	if err := app.Commit(); err != nil {
		t.Fatal(err)
	}
	b.c.lecteur = alertes.NouveauLecteur(db, nil)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	page := func() string { _, x, _ := b.get(c, "/cybersecurity"); return x }
	corps := page()
	cles := regexp.MustCompile(`name="cle" value="(ct\*\|[^"]*)"`).FindAllStringSubmatch(corps, -1)
	if len(cles) != 1 || !strings.Contains(corps, `<span class="pastille">2 machines</span> <b>proxy</b>`) {
		t.Fatalf("un seul bouton « partout » attendu, pour 2 machines : %q", cles)
	}
	cle := html.UnescapeString(cles[0][1])
	poster := func(action string) {
		b.post(c, "/cybersecurity", url.Values{"csrf": {b.csrf(c, "/cybersecurity")}, "action": {action}, "cle": {cle}, "texte": {"Conteneurs"}})
	}
	poster("accepter")
	d := b.c.lirePointsCyber(t.Context(), m)
	var restent []string
	for _, g := range d.Groupes {
		for _, l := range g.Lignes {
			if l.Objet != "" {
				restent = append(restent, l.Machine+" "+l.Objet)
			}
		}
	}
	if strings.Join(restent, ", ") != "web1 seul, web3 proxy" {
		t.Errorf("restent : %q", restent)
	}
	if corps = page(); strings.Contains(corps, "C&#39;est voulu partout") || strings.Contains(corps, "C'est voulu partout") || !strings.Contains(corps, "toutes les machines</span>") {
		t.Error("bouton encore là, ou point accepté sans « toutes les machines »")
	}
	poster("remettre")
	if !strings.Contains(page(), `<b>proxy</b>`) {
		t.Error("« Remettre » sans effet")
	}
}

// Clé longue : un droit de plus à la fin change toujours la clé.
func TestCleLongue(t *testing.T) {
	long := "ct|web1|outil|" + strings.Repeat("dossier ", 40)
	a, b := coupeCle(long), coupeCle(long+"|mode privilégié ")
	if a == b || len(a) > 200 || len(b) > 200 {
		t.Errorf("%d %d %v", len(a), len(b), a == b)
	}
	if coupeCle("ct|m|n|accès au socket Docker ") != "ct|m|n|accès au socket Docker" {
		t.Error("espace au bout gardée")
	}
}
