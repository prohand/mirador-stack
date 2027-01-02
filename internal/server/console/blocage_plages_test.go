// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	scriptblocage "mirador-stack/deploy/blocage"
	"mirador-stack/internal/server/base"
	"mirador-stack/internal/server/fluxbloques"
)

// Plages (SPEC § 325) : proposées dès 3 adresses du même réseau, jamais avec
// une adresse protégée dedans, jamais publiées sans confirmation.
func TestPlagesBlocage(t *testing.T) {
	b := nouveauBanc(t)
	ctx := context.Background()
	db, err := base.Ouvrir(filepath.Join(t.TempDir(), "flux.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	e, err := fluxbloques.Nouveau(ctx, fluxbloques.Options{DB: db, Maintenant: b.h.maintenant})
	if err != nil {
		t.Fatal(err)
	}
	so, _ := fluxbloques.Nouveau(ctx, fluxbloques.Options{Maintenant: b.h.maintenant})
	b.c.opt.Flux = fluxbloques.NouveauFlux(e, so)
	h := b.h.maintenant().Unix()/3600*3600 - 3600
	for _, ip := range []string{
		"45.0.0.1", "45.0.0.2", "45.0.0.3", "45.0.0.4", "45.0.0.5", // proposée
		"45.0.1.1", "45.0.1.2", // 2 adresses : trop peu
		"45.0.2.1", "45.0.2.2", "45.0.2.3", // une adresse protégée dedans
		"2a00:1:2:3::1", "2a00:1:2:3::2", "2a00:1:2:3::3", // proposée
		"64:ff9b::2d00:1", "64:ff9b::2d00:2", "64:ff9b::2d00:3", // traduction IPv4 : jamais
		"8.8.8.1", "8.8.8.2", "8.8.8.3", // résolveur public dedans
	} {
		if _, err := db.Exec(`INSERT INTO heures(heure, genre, a, b, n) VALUES (?, 'i', ?, 'fw', 900)`, h, ip); err != nil {
			t.Fatal(err)
		}
	}
	r := blocageDefaut()
	r.Actif, r.Auto, r.Exclus = true, true, "45.0.2.200"
	jeton, empreinte, _ := nouveauJetonBlocage()
	r.Jeton = empreinte
	if err := b.c.ecrireBlocage(ctx, r, "test", "test", "", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	l, err := b.c.calculerBlocage(ctx, r, b.h.maintenant())
	if err != nil || len(l.Plages) != 0 {
		t.Fatalf("plage publiée sans confirmation : %v %v", l.Plages, err)
	}
	var vues []string
	for _, p := range l.PlagesProposees {
		vues = append(vues, fmt.Sprintf("%s %d %d", p.Plage, p.Nb, p.N))
	}
	if voulu := []string{"45.0.0.0/24 5 4500", "2a00:1:2:3::/64 3 2700"}; !slices.Equal(vues, voulu) {
		t.Fatalf("proposées : %q", vues)
	}

	cl, _ := b.premierAdmin("admin", mdpAdmin)
	envoyer := func(action string, v url.Values) {
		v.Set("csrf", b.csrf(cl, "/blocked-flows?vue=blocage"))
		v.Set("action", action)
		b.post(cl, "/blocked-flows/block", v)
	}
	if _, corps, _ := b.get(cl, "/blocked-flows?vue=blocage"); !strings.Contains(corps, `name="plage" value="45.0.0.0/24"`) {
		t.Fatal("plage absente de la page")
	}
	for _, p := range []string{"45.0.2.0/24", "45.0.0.0/16", "45.0.0.1/24", "10.0.0.0/24", "8.8.8.0/24", "::/0", "x"} {
		envoyer("confirmer", url.Values{"plage": {p, "45.0.0.0/24"}})
		if r := b.c.lireBlocage(ctx); len(r.Plages) != 0 {
			t.Fatalf("%s acceptée : %+v", p, r.Plages)
		}
	}
	envoyer("confirmer", url.Values{"plage": {"45.0.0.0/24", "2a00:1:2:3::/64"}})

	// Script à jour : réseaux tels quels, sans leurs adresses une à une.
	chemin := "/blocklist/" + jeton + ".txt"
	motif := regexp.MustCompile(`grep -Evq '([^']+)'`).FindSubmatch(scriptblocage.Script)
	accepte := regexp.MustCompile(string(motif[1]))
	code, liste, _ := b.get(b.client(), chemin+"?plages=1")
	lignes := strings.Fields(liste)
	if code != http.StatusOK || !slices.Contains(lignes, "45.0.0.0/24") || !slices.Contains(lignes, "2a00:1:2:3::/64") || slices.Contains(lignes, "45.0.0.1") {
		t.Fatalf("liste avec plages : %d %q", code, liste)
	}
	for _, x := range lignes {
		if !accepte.MatchString(x) {
			t.Errorf("ligne refusée par le script : %q", x)
		}
	}
	for _, x := range []string{"45.0.0.0/8", "45.0.0.0/23", "2a00::/32", "2a00::/63", "0.0.0.0/0", "::/0"} {
		if accepte.MatchString(x) {
			t.Errorf("réseau trop large accepté par le script : %q", x)
		}
	}
	// Script plus ancien : que des adresses.
	_, liste, _ = b.get(b.client(), chemin)
	if strings.Contains(liste, "/") || !strings.Contains(liste, "45.0.0.0\n") || !strings.Contains(liste, "45.0.0.255\n") || strings.Contains(liste, "45.0.1.0\n") {
		t.Errorf("liste sans plages : %q", liste)
	}
	// Une adresse à soi dans la plage, dite après coup : plage plus publiée.
	r = b.c.lireBlocage(ctx)
	r.Exclus += "\n45.0.0.77"
	if l, err := b.c.calculerBlocage(ctx, r, b.h.maintenant()); err != nil || len(l.Plages) != 1 || l.Ecartees == 0 {
		t.Errorf("plage avec une adresse protégée : %v %v", l.Plages, err)
	}
	if l, _ := b.c.calculerBlocage(ctx, r, b.h.maintenant().Add(8*24*time.Hour)); len(l.Plages) != 0 {
		t.Errorf("plage finie encore publiée : %v", l.Plages)
	}
	envoyer("retirer", url.Values{"ip": {"45.0.0.0/24"}})
	envoyer("proteger", url.Values{"plage": {"2a00:1:2:3::/64"}})
	if r := b.c.lireBlocage(ctx); len(r.Plages) != 1 || r.Exclus != "45.0.2.200\n2a00:1:2:3::/64" {
		t.Errorf("retirée puis protégée : %+v %q", r.Plages, r.Exclus)
	}
}

// Lecture sans « plages=1 » : jamais plus de lignes que n'en accepte un
// script plus ancien.
func TestLignesBlocageBornees(t *testing.T) {
	var l listeCalculee
	for i := range maxPlages {
		l.Plages = append(l.Plages, netip.PrefixFrom(netip.AddrFrom4([4]byte{45, 0, byte(i), 0}), 24))
	}
	for i := range maxBlocage {
		l.Publiees = append(l.Publiees, fmt.Sprintf("46.0.%d.%d", i/250, i%250))
	}
	if n := strings.Count(lignesBlocage(l, false), "\n"); n > maxLignesBlocage || n < maxBlocage+256 {
		t.Errorf("%d lignes", n)
	}
	if n := strings.Count(lignesBlocage(l, true), "\n"); n != maxPlages+maxBlocage {
		t.Errorf("avec plages : %d lignes", n)
	}
}

// Adresse de lecture sur l'adresse des agents quand elle est réglée (SPEC § 324).
func TestBlocageParAgents(t *testing.T) {
	b := nouveauBanc(t)
	ctx := context.Background()
	r := blocageDefaut()
	r.Actif = true
	jeton, empreinte, _ := nouveauJetonBlocage()
	r.Jeton = empreinte
	if err := b.c.ecrireBlocage(ctx, r, "test", "test", "", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	cl, secret := b.premierAdmin("admin", mdpAdmin)
	page := func() string { _, c, _ := b.get(cl, "/blocked-flows?vue=blocage"); return c }
	if c := page(); strings.Contains(c, "/api/agent/blocklist/") || !strings.Contains(c, "/blocklist/install.sh") {
		t.Error("adresse des agents pas réglée : lecture par l'interface attendue")
	}
	if _, err := b.c.db.Exec(`INSERT INTO reglages(cle, valeur, modifie_le) VALUES ('interface', '{"fuseau":"Europe/Paris","theme":"auto","geoip":true,"menu":"gauche","ingestion":"https://agents.example.org"}', 1)
		ON CONFLICT(cle) DO UPDATE SET valeur = excluded.valeur`); err != nil {
		t.Fatal(err)
	}
	if c := page(); !strings.Contains(c, "https://agents.example.org/api/agent/blocklist/install.sh") {
		t.Error("lecture par l'adresse des agents absente de la page")
	}
	_, corps, _ := b.post(cl, "/blocked-flows/block", url.Values{"csrf": {b.csrf(cl, "/blocked-flows?vue=blocage")}, "action": {"jeton"}, "code": {b.code(secret)}})
	if !regexp.MustCompile(`https://agents\.example\.org/api/agent/blocklist/[A-Za-z0-9_-]+\.txt`).MatchString(corps) {
		t.Error("adresse de lecture créée ailleurs que sur l'adresse des agents")
	}
	_ = jeton
}
