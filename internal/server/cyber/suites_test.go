// SPDX-License-Identifier: GPL-3.0-or-later

package cyber

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"mirador-stack/internal/server/base"
	"mirador-stack/internal/server/changements"
	"mirador-stack/internal/server/stockage"
)

func ouvrir(t *testing.T) *Evenements {
	t.Helper()
	db, err := base.Ouvrir(filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := base.Migrer(context.Background(), db, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	return &Evenements{DB: db, Journal: slog.New(slog.DiscardHandler)}
}

func TestEvenementsRegroupes(t *testing.T) {
	e, ctx := ouvrir(t), context.Background()
	t0 := time.Date(2026, 12, 20, 3, 0, 0, 0, time.UTC)
	for i := range 300 { // 300 essais en 5 minutes : une ligne
		e.Noter(Evenement{Type: SSHRate, Machine: "vps", Adresse: "203.0.113.7", Dernier: t0.Add(time.Duration(i) * time.Second)})
	}
	e.Noter(Evenement{Type: Sudo, Machine: "vps", Compte: "admin", Detail: "/usr/bin/apt\n", Dernier: t0.Add(20 * time.Minute)})
	e.Noter(Evenement{Type: Sudo, Dernier: t0}) // sans machine : laissé
	e.Ecrire(ctx, t0)
	e.Noter(Evenement{Type: SSHRate, Machine: "vps", Adresse: "203.0.113.7", N: 5, Dernier: t0.Add(6 * time.Minute)})
	e.Ecrire(ctx, t0)
	f := Filtre{Debut: t0, Fin: t0.Add(time.Hour)}
	l, err := Lister(ctx, e.DB, f)
	if err != nil || len(l) != 2 || l[1].N != 305 || !l[1].Premier.Equal(t0) || !l[1].Dernier.Equal(t0.Add(6*time.Minute)) || l[0].Detail != "/usr/bin/apt " {
		t.Fatalf("lu : %+v (%v)", l, err)
	}
	if f.SansBruit = true; true {
		if l, _ = Lister(ctx, e.DB, f); len(l) != 1 {
			t.Errorf("sans les essais : %+v", l)
		}
	}
	if l, _ = Somme(ctx, e.DB, SSHRate, t0.Add(-time.Minute), 300, 10); len(l) != 1 || l[0].N != 305 {
		t.Errorf("somme : %+v", l)
	}
	// Une attaque très variée ne remplit pas la base.
	for i := range 3 * maxParMachine {
		e.Noter(Evenement{Type: WebAttaque, Machine: "web", Adresse: "198.51.100.9", Detail: "fichier · /" + time.Duration(i).String(), Dernier: t0})
	}
	e.Ecrire(ctx, t0)
	var n, total int
	_ = e.DB.QueryRow(`SELECT count(*), sum(n) FROM cyber_evenements WHERE type = 'web'`).Scan(&n, &total)
	if n > maxParMachine+1 || total != 3*maxParMachine {
		t.Errorf("attaques : %d lignes, %d requêtes", n, total)
	}
	// Des milliers d'adresses : sans détail, puis sans adresse.
	for i := range 3 * maxParMachine {
		e.Noter(Evenement{Type: WinRate, Machine: "win", Adresse: fmt.Sprintf("198.51.%d.%d", i/250, i%250), Dernier: t0})
	}
	e.Ecrire(ctx, t0)
	_ = e.DB.QueryRow(`SELECT count(*), sum(n) FROM cyber_evenements WHERE type = 'win_rate'`).Scan(&n, &total)
	if n > 2*maxParMachine+1 || total != 3*maxParMachine {
		t.Errorf("adresses : %d lignes, %d essais", n, total)
	}
	if err := Purger(ctx, e.DB, t0.Add(GardeBruyants+time.Hour)); err != nil {
		t.Fatal(err)
	}
	if l, _ = Lister(ctx, e.DB, Filtre{Debut: t0, Fin: t0.Add(time.Hour)}); len(l) != 1 || l[0].Type != Sudo {
		t.Errorf("essais ratés gardés : %d", len(l))
	}
	if err := Purger(ctx, e.DB, t0.Add(GardeEvenements+time.Hour)); err != nil {
		t.Fatal(err)
	}
	if l, _ = Lister(ctx, e.DB, Filtre{Debut: t0, Fin: t0.Add(time.Hour)}); len(l) != 0 {
		t.Errorf("pas purgé : %+v", l)
	}
}

func TestHeuresInhabituelles(t *testing.T) {
	e, ctx := ouvrir(t), context.Background()
	t0 := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	noter := func(j, h int) bool {
		t.Helper()
		x, err := NoterHeure(ctx, e.DB, "vps", "admin", t0.AddDate(0, 0, j).Add(time.Duration(h)*time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	if noter(0, 9) || noter(1, 3) { // trop tôt pour juger
		t.Error("jugé sans habitude")
	}
	if _, err := e.DB.Exec(`DELETE FROM ssh_habitudes WHERE jour = 20261121`); err != nil {
		t.Fatal(err)
	}
	for j := 2; j < 20; j++ {
		if noter(j, 9+j%9) {
			t.Errorf("jour %d signalé", j)
		}
	}
	if noter(20, 8) || noter(20, 18) { // heure voisine
		t.Error("heure voisine signalée")
	}
	if !noter(20, 3) {
		t.Error("3 h du matin pas signalé")
	}
	if noter(21, 3) {
		t.Error("heure déjà vue signalée encore")
	}
	if elargir(1)&(1<<23) == 0 || elargir(1<<23)&1 == 0 || elargir(1<<23)&^toutesLesHeures != 0 {
		t.Errorf("minuit : %b", elargir(1<<23))
	}
}

func TestSuiteSuspecte(t *testing.T) {
	e, ctx := ouvrir(t), context.Background()
	t0 := time.Date(2026, 12, 20, 3, 0, 0, 0, time.UTC)
	entree := Evenement{Type: Entree, Machine: "vps", Adresse: "203.0.113.7", Compte: "admin", Detail: RaisonNouvelle, Dernier: t0}
	e.Noter(entree)
	entree.Machine = "calme"
	e.Noter(entree)
	e.Ecrire(ctx, t0)
	changer := func(machine, typ, detail string, le time.Time) {
		t.Helper()
		if _, err := e.DB.Exec(`INSERT INTO changements(machine, le, type, detail) VALUES (?, ?, ?, ?)`, machine, le.Unix(), typ, detail); err != nil {
			t.Fatal(err)
		}
	}
	changer("vps", changements.Compte, "Compte créé : avant", t0.Add(-time.Minute))
	changer("calme", changements.Port, "Port ouvert : tcp/80", t0.Add(time.Minute))
	changer("calme", changements.Droits, "bob ajouté au groupe sudo", t0.Add(2*time.Hour))
	if l, err := Suites(ctx, e.DB, t0.Add(3*time.Hour)); err != nil || len(l) != 0 {
		t.Fatalf("suite sans raison : %+v (%v)", l, err)
	}
	changer("vps", changements.Fichier, "Clés SSH de root changées", t0.Add(10*time.Minute))
	changer("vps", changements.Droits, "bob ajouté au groupe sudo", t0.Add(20*time.Minute))
	l, err := Suites(ctx, e.DB, t0.Add(3*time.Hour))
	if err != nil || len(l) != 1 || l[0].Machine != "vps" || len(l[0].Etapes) != 2 || l[0].Etapes[0] != "Clés SSH de root changées" {
		t.Fatalf("suite : %+v (%v)", l, err)
	}
	if l, _ = Suites(ctx, e.DB, t0.Add(25*time.Hour)); len(l) != 0 {
		t.Errorf("encore là après 24 h : %+v", l)
	}
}

func TestLireSudoEtWindows(t *testing.T) {
	lire := func(ident, unite, msg string) (Acces, bool) {
		return Lire(stockage.Ligne{Msg: msg, Champs: map[string]string{"job": "journal", "host": "vps", "ident": ident, "unit": unite}})
	}
	a, ok := lire("sudo", "", "   admin : TTY=pts/0 ; PWD=/home/admin ; USER=root ; COMMAND=/usr/bin/mysql -pMOTDEPASSE base")
	if !ok || a.Evenement != Sudo || a.Compte != "admin" || a.Detail != "/usr/bin/mysql" {
		t.Errorf("sudo : %+v %v", a, ok)
	}
	const audit = "Microsoft-Windows-Security-Auditing"
	for msg, veut := range map[string]Acces{
		"[4625] evenement=echec compte=administrateur adresse=203.0.113.7": {Evenement: WinRate, Compte: "administrateur", Adresse: "203.0.113.7"},
		`[4625] evenement=echec compte="jean paul \"x\""`:                  {Evenement: WinRate, Compte: `jean paul "x"`},
		"[4624] evenement=bureau compte=bob adresse=192.0.2.4":             {Evenement: WinOK, Compte: "bob", Adresse: "192.0.2.4"},
		"[4740] evenement=verrouille compte=bob par=PC$":                   {Evenement: WinVerrou, Compte: "bob"},
		"[1102] evenement=journal_efface par=bob":                          {Evenement: JournalVide, Compte: "bob"},
		"[4720] evenement=compte_cree compte=bob par=admin":                {Type: changements.Compte, Detail: "Compte créé : bob"},
		"[4732] evenement=groupe compte=bob groupe=Administrateurs":        {Type: changements.Droits, Detail: "bob ajouté au groupe Administrateurs"},
	} {
		if a, ok := lire(IdentWindows, audit, msg); !ok || a != veut {
			t.Errorf("%s : %+v %v", msg, a, ok)
		}
	}
	for _, msg := range []string{"[4625] texte libre", `[4625] evenement=echec compte="coupé`, "[9] evenement=autre", "evenement=echec"} {
		if a, ok := lire(IdentWindows, audit, msg); ok {
			t.Errorf("%q lu : %+v", msg, a)
		}
	}
	if _, ok := lire(IdentWindows, "faux.service", "[1102] evenement=journal_efface par=bob"); ok {
		t.Error("« logger -t Security » accepté")
	}
}

// Après un blocage (SPEC § 609) : 20 min de marge, une heure au plus, et les
// 403 d'un proxy branché sur CrowdSec ne comptent pas.
func TestApresBlocage(t *testing.T) {
	e, ctx := ouvrir(t), context.Background()
	t0 := time.Unix(1_800_000_000, 0)
	for _, x := range []struct {
		code string
		n    int
		il   time.Duration
	}{{"404", 1, 90 * time.Minute}, {"404", 10, 50 * time.Minute}, {"403", 100, 20 * time.Minute}, {"404", 1000, 20 * time.Minute}, {"0", 10000, 20 * time.Minute}} {
		e.Noter(Evenement{Type: WebAttaque, Machine: "web", Adresse: "198.51.100.9", Detail: "sql · x.example/ · " + x.code, N: x.n, Dernier: t0.Add(-x.il)})
	}
	e.Ecrire(ctx, t0)
	for _, x := range []struct {
		il       time.Duration
		crowdsec bool
		veut     int
	}{{5 * time.Hour, false, 11110}, {5 * time.Hour, true, 1010}, {50 * time.Minute, false, 11100}, {30 * time.Minute, false, 0}, {5 * time.Minute, false, 0}} {
		n, err := ApresBlocage(ctx, e.DB, WebAttaque, "web", "198.51.100.9", t0.Add(-x.il), t0, x.crowdsec)
		if err != nil || n != x.veut {
			t.Errorf("bloquée depuis %s (CrowdSec %v) : %d %v, attendu %d", x.il, x.crowdsec, n, err, x.veut)
		}
	}
}
