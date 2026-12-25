// SPDX-License-Identifier: GPL-3.0-or-later

package fluxbloques

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"mirador-stack/internal/server/base"
	"mirador-stack/internal/server/stockage"
)

func echecsTest(t *testing.T) *EchecsSSH {
	t.Helper()
	db, err := base.Ouvrir(filepath.Join(t.TempDir(), "flux.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	e, err := NouveauxEchecsSSH(context.Background(), db, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// Revue du 25/12, n° 10 : un mot de passe refusé écrit « Failed … » puis la
// fermeture. L'essai était compté deux fois.
func TestUnEssaiSSHCompteUneFois(t *testing.T) {
	const (
		echec   = "Failed password for root from 45.1.2.3 port %d ssh2"
		vide    = "Failed none for invalid user admin from 45.1.2.3 port %d ssh2"
		invalid = "Failed password for invalid user admin from 45.1.2.3 port %d ssh2"
		ferme   = "Connection closed by authenticating user root 45.1.2.3 port %d [preauth]"
		fermeI  = "Disconnected from invalid user admin 45.1.2.3 port %d [preauth]"
		trop    = "Disconnecting authenticating user root 45.1.2.3 port %d: Too many authentication failures [preauth]"
	)
	type l struct {
		s    int // secondes
		msg  string
		port int
	}
	for nom, c := range map[string]struct {
		lignes []l
		veut   int
	}{
		"essai puis fermeture":               {[]l{{0, echec, 5}, {1, ferme, 5}}, 1},
		"fermeture reçue avant l'essai":      {[]l{{1, ferme, 5}, {0, echec, 5}}, 1},
		"même seconde, désordre":             {[]l{{1, ferme, 5}, {1, echec, 5}}, 1},
		"fermeture reçue avant trois":        {[]l{{4, ferme, 5}, {0, echec, 5}, {2, echec, 5}, {3, echec, 5}}, 3},
		"trois essais":                       {[]l{{0, echec, 5}, {2, echec, 5}, {4, echec, 5}, {5, ferme, 5}}, 3},
		"six essais, trop":                   {[]l{{0, echec, 5}, {1, echec, 5}, {2, echec, 5}, {3, echec, 5}, {4, echec, 5}, {5, echec, 5}, {5, trop, 5}}, 6},
		"trop d'essais seulement":            {[]l{{0, trop, 5}, {1, ferme, 5}}, 1},
		"fermeture seule":                    {[]l{{0, ferme, 5}}, 1},
		"deux ports":                         {[]l{{0, ferme, 5}, {0, ferme, 6}, {1, echec, 7}, {1, ferme, 7}}, 3},
		"question none puis essai":           {[]l{{0, vide, 5}, {3, invalid, 5}, {4, fermeI, 5}}, 1},
		"question none seule":                {[]l{{0, vide, 5}, {3, fermeI, 5}}, 1},
		"port repris plus tard":              {[]l{{0, ferme, 5}, {3600, ferme, 5}}, 2},
		"port fixe, fermetures seules":       {[]l{{0, ferme, 5}, {10, ferme, 5}, {20, ferme, 5}}, 3},
		"port fixe, essai après fermeture":   {[]l{{0, echec, 5}, {1, ferme, 5}, {9, echec, 5}, {10, ferme, 5}}, 2},
		"port fixe, essai après seule":       {[]l{{0, ferme, 5}, {9, echec, 5}, {10, ferme, 5}}, 2},
		"attente de deux minutes au clavier": {[]l{{0, echec, 5}, {119, echec, 5}, {120, ferme, 5}}, 2},
	} {
		// Ensemble, ou une ligne par lot.
		for _, ensemble := range []bool{true, false} {
			e := echecsTest(t)
			appels := 0
			e.Apres = func(string, string, time.Time) { appels++ }
			var lot []stockage.Ligne
			for _, x := range c.lignes {
				g := ligneSSHD("vps", fmt.Sprintf(x.msg, x.port), "ident", "sshd-session")
				g.T = 1_790_000_000_000 + int64(x.s)*1000
				if lot = append(lot, g); !ensemble {
					e.Lignes(lot)
					e.Ecrire(context.Background()) // l'écriture entre deux n'oublie rien
					lot = nil
				}
			}
			e.Lignes(lot)
			n, err := e.Echecs(context.Background(), time.Unix(0, 0), "45.1.2.3")
			if err != nil || n != c.veut || appels != c.veut {
				t.Errorf("%s (ensemble %v) : %d compté, %d dans la chronologie, %v ; attendu %d", nom, ensemble, n, appels, err, c.veut)
			}
		}
	}
}

// Le nom d'utilisateur est choisi par l'inconnu : seule la fin compte.
func TestSSHTropEssaisNomPiege(t *testing.T) {
	for msg, veut := range map[string]string{
		"Disconnecting invalid user x 45.1.2.5 port 7: Too many authentication failures [preauth]":                                                                                                     "45.1.2.5",
		"Disconnecting invalid user x 9.9.9.9 port 1: Too many authentication failures [preauth] 45.1.2.6 port 7: Too many authentication failures":                                                    "45.1.2.6",
		"Disconnecting invalid user x 45.1.2.5 port 7: Change of username or service not allowed: (x,ssh-connection) -> (y 9.9.9.9 port 1: Too many authentication failures,ssh-connection) [preauth]": "",
		"Connection closed by invalid user x 9.9.9.9 port 1: Too many authentication failures 45.1.2.7 port 8 [preauth]":                                                                               "45.1.2.7",
		"Connection closed by invalid user x 45.1.2.7 port 70000 [preauth]":                                                                                                                            "",
	} {
		a, ok := LireSSHRate(ligneSSHD("vps", msg))
		if ok != (veut != "") || ok && a.String() != veut {
			t.Errorf("%q : %v %v, attendu %q", msg, a, ok, veut)
		}
	}
}

func TestConnexionsSSHBornees(t *testing.T) {
	e := echecsTest(t)
	for i := range 3 * maxConnexionsSSH {
		l := ligneSSHD("vps", fmt.Sprintf("Failed password for root from 45.1.2.3 port %d ssh2", 1000+i))
		l.T = int64(i)
		e.Lignes([]stockage.Ligne{l})
	}
	if n := len(e.recentes) + len(e.anciennes); n > 2*maxConnexionsSSH {
		t.Errorf("%d connexions en mémoire", n)
	}
	e.Ecrire(context.Background())
	e.Ecrire(context.Background())
	if n := len(e.recentes) + len(e.anciennes); n != 0 {
		t.Errorf("%d connexions gardées sans trafic", n)
	}
}
