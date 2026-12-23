// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/stockage"
	"mirador-stack/internal/server/stockage/journaux"
)

// Places par compte (SPEC § 305) : un compte qui les prend toutes ne gêne
// que lui, et une place rendue sert de nouveau.
func TestPlacesCompte(t *testing.T) {
	p := nouvellesPlaces(2)
	ctx := context.Background()
	rendre, _ := p.prendre(ctx, 1, 0)
	if _, ok := p.prendre(ctx, 1, 0); !ok {
		t.Fatal("deuxième place refusée")
	}
	if _, ok := p.prendre(ctx, 1, time.Millisecond); ok {
		t.Error("troisième place donnée")
	}
	if _, ok := p.prendre(ctx, 2, 0); !ok {
		t.Error("autre compte gêné")
	}
	time.AfterFunc(20*time.Millisecond, rendre)
	if _, ok := p.prendre(ctx, 1, 5*time.Second); !ok {
		t.Error("place rendue pas reprise")
	}
	fini, annuler := context.WithCancel(ctx)
	annuler()
	if _, ok := p.prendre(fini, 1, time.Minute); ok {
		t.Error("requête abandonnée : place donnée")
	}
}

// Export : coupé à 16 Mio, et c'est dit en dernière ligne ; page Logs : les
// lignes lourdes ne la font pas refuser.
func TestLogsLourds(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	jx, err := journaux.Ouvrir(journaux.Options{Dossier: t.TempDir(), Maintenant: b.h.maintenant})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = jx.Fermer() })
	b.c.opt.Logs = jx
	debut := b.h.maintenant().Add(-30 * time.Minute).UnixMilli()
	ecrire := func(n, taille int) {
		t.Helper()
		var ls []stockage.Ligne
		for i := 0; i < n; i++ {
			debut++
			ls = append(ls, stockage.Ligne{T: debut, Msg: strings.Repeat("m", taille), Champs: map[string]string{"host": "web1", "job": "journal"}})
		}
		if err := jx.Ecrire(context.Background(), ls); err != nil {
			t.Fatal(err)
		}
	}
	ecrire(100, 200)
	for _, format := range []string{"csv", "txt"} {
		if code, corps, _ := b.get(c, "/logs/export?periode=1h&format="+format); code != http.StatusOK || strings.Contains(corps, "Export coupé") || strings.Count(corps, "web1") != 100 {
			t.Errorf("%s léger : %d, %d lignes", format, code, strings.Count(corps, "web1"))
		}
	}
	for i := 0; i < 20; i++ {
		ecrire(17, 60_000) // environ 1 Mio
	}
	for _, format := range []string{"csv", "txt"} {
		code, corps, _ := b.get(c, "/logs/export?periode=1h&format="+format)
		if code != http.StatusOK || !strings.Contains(corps[max(0, len(corps)-300):], "Export coupé à 16 Mio") || len(corps) > 17<<20 || len(corps) < 15<<20 {
			t.Errorf("%s lourd : %d, %d octets", format, code, len(corps))
		}
	}
	code, corps, _ := b.get(c, "/logs?periode=1h&limite=2000&replier=non")
	if code != http.StatusOK || !strings.Contains(corps, "mmmm") {
		t.Errorf("page Logs : %d", code)
	}
	// Paramètre inconnu ou trop long : pas recopié dans les liens des lignes
	// (seulement dans les quelques formulaires qui reviennent à la page).
	bourre := strings.Repeat("Z", 5000)
	if _, corps, _ := b.get(c, "/logs?periode=1h&limite=50&replier=non&zz="+bourre+"&tri="+bourre+"&host=web1"); strings.Count(corps, bourre) > 20 || strings.Count(corps, "host=web1") < 50 {
		t.Errorf("paramètres : recopiés %d fois, filtre gardé %d fois", strings.Count(corps, bourre), strings.Count(corps, "host=web1"))
	}
	// Places rendues à la fin.
	b.c.placesExport.mu.Lock()
	n := len(b.c.placesExport.parCompte)
	b.c.placesExport.mu.Unlock()
	if n != 1 || len(b.c.exports) != 0 {
		t.Errorf("places : %d compte(s), %d export(s) pas rendu(s)", n, len(b.c.exports))
	}
}

func TestParametresLogs(t *testing.T) {
	v := url.Values{"host": {"a", "b"}, "sans": {"unit:x", "unit:y"}, "q": {"é à"}, "zz": {"1"}, "periode": {"24h"}, "autour": {"12"}}
	if got := parametresLogs(v).Encode(); got != (url.Values{"host": {"a"}, "sans": {"unit:x", "unit:y"}, "q": {"é à"}, "periode": {"24h"}, "autour": {"12"}}).Encode() {
		t.Errorf("%s", got)
	}
	trop := url.Values{}
	for i := 0; i < 2000; i++ {
		trop.Add("sans", "unit:x")
	}
	w := parametresLogs(trop)
	if _, err := lireFiltresLogs(w, time.Now()); err == nil || len(w["sans"]) != exclusionsMax+1 {
		t.Errorf("%d exclusions, erreur %v", len(w["sans"]), err)
	}
}

// Essai du masquage (SPEC § 305) : des expressions qui correspondent à un
// texte vide ne font pas grossir le résultat sans fin.
func TestEssaiMasquageBorne(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	v := url.Values{"csrf": {b.csrf(c, "/settings/agents")}, "ligne": {strings.Repeat("a", 4096)}, "perso": {strings.Repeat("x*\n", 10)}}
	t0 := time.Now()
	if code, corps, _ := b.post(c, "/settings/agents/masking", v); code != http.StatusOK || len(corps) > 1<<20 {
		t.Errorf("%d, %d octets", code, len(corps))
	}
	if d := time.Since(t0); d > 20*time.Second {
		t.Errorf("%s", d)
	}
}
