// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"encoding/json"
	"html"
	"net/http"
	"regexp"
	"strings"
	"testing"
)

var reCourbeDansPage = regexp.MustCompile(`data-courbe="([^"]+)" data-json="([^"]+)"`)

// Courbes dans la page (R2, SPEC § 200) : les premières courbes d'un
// tableau arrivent avec leurs données, les mêmes que celles demandées à
// part ; pas plus de 4 ; rien dans un préchargement.
func TestCourbesDansLaPage(t *testing.T) {
	b := nouveauBanc(t)
	parcLinux(b, t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(cl, "/dashboards/serveurs-linux?instance=web1&periode=6h")
	trouves := reCourbeDansPage.FindAllStringSubmatch(corps, -1)
	if len(trouves) == 0 || len(trouves) > courbesDansLaPageMax {
		t.Fatalf("%d courbe(s) dans la page", len(trouves))
	}
	taille := 0
	for _, x := range trouves {
		taille += len(x[2])
	}
	t.Logf("%d courbe(s) dans la page : %d octets de plus (avant gzip), page %d octets", len(trouves), taille, len(corps))
	source, dansPage := html.UnescapeString(trouves[0][1]), html.UnescapeString(trouves[0][2])
	var a, d jsonCourbe
	if err := json.Unmarshal([]byte(dansPage), &a); err != nil || len(a.Series) == 0 {
		t.Fatalf("données dans la page : %v %s", err, dansPage[:min(len(dansPage), 200)])
	}
	resp, brut := b.getAvec(cl, source)
	if resp.StatusCode != http.StatusOK || json.Unmarshal(brut, &d) != nil {
		t.Fatalf("demande à part : %d", resp.StatusCode)
	}
	if len(a.X) != len(d.X) || a.X[0] != d.X[0] || len(a.Series) != len(d.Series) || a.Series[0].Nom != d.Series[0].Nom {
		t.Error("données dans la page différentes de celles demandées à part")
	}
	_, pre := b.getAvec(cl, "/dashboards/serveurs-linux?instance=web1&periode=6h", "Sec-Purpose", "prefetch")
	if strings.Contains(string(pre), "data-json=") {
		t.Error("courbes calculées pour un préchargement")
	}
}
