// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"mirador-stack/internal/server/geoip"
	"mirador-stack/internal/server/taches"
)

// Revue du 25/12, n° 66 : l'échéance suit le fuseau réglé dans l'interface.
func TestEcheanceTacheFuseauInterface(t *testing.T) {
	ancien := fuseau.Load()
	defer fuseau.Store(ancien)
	paris, err := time.LoadLocation("Europe/Paris")
	if err != nil {
		t.Fatal(err)
	}
	fin := time.Date(2026, 10, 24, 3, 30, 0, 0, paris)
	for l, veut := range map[*time.Location]time.Duration{paris: 25 * time.Hour, time.UTC: 24 * time.Hour} {
		fuseau.Store(l)
		if d := taches.Echeance(taches.Tache{Periode: 24 * time.Hour}, taches.Releve{Fin: fin}).Sub(fin); d != veut {
			t.Errorf("%s : %s, attendu %s", l, d, veut)
		}
		if p, _ := prochaineTache(taches.Releve{Fin: fin}, 24*time.Hour); p.Sub(fin) != veut {
			t.Errorf("%s : prochaine après %s", l, p.Sub(fin))
		}
	}
}

// Revue du 25/12, n° 68 : deux clics en même temps sur « Bloquer » : le second
// écrivait sa copie du réglage par-dessus le premier.
func TestAjoutsBlocageEnMemeTemps(t *testing.T) {
	b := nouveauBanc(t)
	ctx, m := context.Background(), b.h.maintenant()
	r := blocageDefaut()
	r.Actif, r.Hetrix = true, true
	if err := b.c.ecrireBlocage(ctx, r, "test", "test", "", m); err != nil {
		t.Fatal(err)
	}
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	jeton := b.csrf(cl, "/blocked-flows?vue=blocage")
	const nb = 20
	// Chacun attend ici après avoir lu le réglage, avant de l'écrire.
	b.c.suiviHetrix.mu.Lock()
	var fini sync.WaitGroup
	for i := range nb {
		fini.Go(func() {
			b.post(cl, "/blocked-flows/block", url.Values{"csrf": {jeton}, "action": {"ajouter"}, "ip": {fmt.Sprintf("45.0.0.%d", i+1)}})
		})
	}
	time.Sleep(300 * time.Millisecond)
	b.c.suiviHetrix.mu.Unlock()
	fini.Wait()
	if n := len(b.c.lireBlocage(ctx).Ajouts); n != nb {
		t.Errorf("%d adresses gardées, attendu %d", n, nb)
	}
	if l, err := b.c.listeBlocage(ctx, m); err != nil || len(l.Publiees) != nb {
		t.Errorf("publiées : %d, %v", len(l.Publiees), err)
	}
}

// Réglage illisible (ou lecture ratée) : rien n'est écrit par-dessus, et les
// pare-feu reçoivent une erreur (ils gardent leurs adresses), pas « inconnu ».
func TestBlocageIllisibleNonEcrase(t *testing.T) {
	b := nouveauBanc(t)
	ctx := context.Background()
	cl, secret := b.premierAdmin("admin", mdpAdmin)
	const abime = `{"actif":true,"exclus":"45.0.0.9`
	if _, err := b.c.db.Exec(`INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, ?, 1, 'test')`, cleBlocage, abime); err != nil {
		t.Fatal(err)
	}
	valeur := func() (s string) {
		if err := b.c.db.QueryRowContext(ctx, `SELECT valeur FROM reglages WHERE cle = ?`, cleBlocage).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	base := url.Values{"csrf": {b.csrf(cl, "/blocked-flows?vue=blocage")}, "ip": {"45.0.0.1"}, "code": {b.code(secret)},
		"min_pare_feux": {"2"}, "min_blocages": {"500"}, "jours": {"7"}}
	for _, a := range []string{"reglages", "jeton", "ajouter", "confirmer", "proteger", "retirer"} {
		v := maps.Clone(base)
		v.Set("action", a)
		b.post(cl, "/blocked-flows/block", v)
		if s := valeur(); s != abime {
			t.Fatalf("%s : réglage remplacé par %s", a, s)
		}
	}
	if code, _, _ := b.get(b.client(), "/blocklist/x.txt"); code != 503 {
		t.Errorf("lecture de la liste : code %d, attendu 503", code)
	}
	// Champ d'une version plus récente (retour en arrière) : le réglage se lit,
	// et un changement garde le reste.
	b.executer(t, `UPDATE reglages SET valeur = '{"actif":true,"exclus":"45.0.0.9","champ_futur":1}' WHERE cle = '`+cleBlocage+`'`)
	if r, err := b.c.lireBlocageSur(ctx); err != nil || !r.Actif || r.Exclus != "45.0.0.9" {
		t.Errorf("champ d'une version plus récente : %+v %v", r, err)
	}
}

// Revue du 25/12, n° 69 : la page dit quand la base du mois n'est pas encore là.
func TestPageGeoIPMoisDernier(t *testing.T) {
	b := nouveauBanc(t)
	g := &geoip.Base{Dossier: t.TempDir(), Journal: slog.New(slog.DiscardHandler)}
	b.c.opt.GeoIP = g
	fichier := filepath.Join(g.Dossier, "dbip-country-lite.csv.gz")
	if err := os.WriteFile(fichier, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := b.h.maintenant()
	for date, veut := range map[time.Time]bool{m: false, m.AddDate(0, 0, -m.Day()): true} {
		if err := os.Chtimes(fichier, date, date); err != nil {
			t.Fatal(err)
		}
		if e := b.c.etatGeoIP(""); e.MoisDernier != veut {
			t.Errorf("base du %s : %v, attendu %v", date, e.MoisDernier, veut)
		}
	}
}
