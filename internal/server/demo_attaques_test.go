// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"fmt"
	"math/rand/v2"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mirador-stack/internal/server/attaques"
	"mirador-stack/internal/server/cyber"
	"mirador-stack/internal/server/flotte"
)

// attaquesDemo : essais inventés pour la carte des attaques et le grand écran
// (SPEC § 510) : depuis hier, la dernière heure, puis en direct.
func attaquesDemo(t *testing.T, s *Serveur) {
	t.Helper()
	r := rand.New(rand.NewPCG(51, 28))
	now := time.Now()
	prefixes := []string{"185.220", "185.220", "185.220", "45.143", "45.143", "89.248", "167.94", "167.94", "45.1", "177.71", "103.145", "14.162", "159.89", "61.177"}
	ip := func() string {
		return fmt.Sprintf("%s.%d.%d", prefixes[r.IntN(len(prefixes))], 40+r.IntN(2), r.IntN(12)+1)
	}
	genres := []string{"sql", "fichier", "chemin", "script"}
	for i := range 26 {
		le := now.Add(-time.Duration(i*50) * time.Minute)
		_, _ = s.dbFlux[0].Exec(`INSERT OR IGNORE INTO ssh_echecs(jour, ip, machine, n) VALUES (?, ?, 'vps-web', ?)`, now.Unix()/86400*86400, ip(), 3+r.IntN(60))
		s.evenements.Noter(cyber.Evenement{Type: cyber.WebAttaque, Machine: "vps-web", Adresse: ip(), Detail: genres[i%4] + " · www.exemple.org/ · 404", N: 4 + r.IntN(30), Dernier: le})
	}
	s.evenements.Ecrire(context.Background(), now)
	// Les jours d'avant, pour la comparaison et la vue sur 7 jours (SPEC § 515) :
	// Singapour (159.89) n'apparaît que depuis hier.
	prefixes = prefixes[:len(prefixes)-2]
	for jour := 1; jour < 7; jour++ {
		switch jour {
		case 1:
			prefixes = append(prefixes, "159.89", "61.177", "185.220")
		case 2:
			prefixes = []string{"185.220", "45.143", "89.248", "167.94", "45.1", "177.71", "103.145", "14.162", "61.177"}
		}
		for i := range 14 + 10*(jour%2) {
			machine := []string{"vps-web", "nas-backup", "vps-web"}[i%3]
			_, _ = s.dbFlux[0].Exec(`INSERT OR IGNORE INTO ssh_echecs(jour, ip, machine, n) VALUES (?, ?, ?, ?)`, now.Unix()/86400*86400-int64(jour)*86400, ip(), machine, 3+r.IntN(60))
		}
	}
	prefixes = append(prefixes, "159.89")
	// Une attaque sur SSH il y a trois heures (SPEC § 516).
	_, _ = s.dbFlux[0].Exec(`UPDATE ssh_heures SET heure = ?1 WHERE machine = ''`, now.Unix()/3600*3600-6*86400)
	for i := range 6 * 24 {
		n := 4 + r.IntN(20)
		if i == 3 {
			n = 412
		}
		_, _ = s.dbFlux[0].Exec(`INSERT OR IGNORE INTO ssh_heures(heure, machine, n) VALUES (?, 'vps-web', ?)`, now.Unix()/3600*3600-int64(i)*3600, n)
	}
	// Versions de l'agent : la plus ancienne sans son programme (SPEC § 518).
	for i, v := range []string{"0.48.0", "0.49.0"} {
		_, _ = s.db.Exec(`INSERT OR IGNORE INTO versions_binaires(produit, version, architecture, sha256, taille, signature, publiee_le, publiee_par)
			VALUES ('mirador-agent', ?, 'amd64', 'x', 7, 's', ?, ?)`, v, now.Unix()-int64(2-i)*3600, flotte.ParGitHub("admin", "prohand/mirador-stack"))
	}
	_ = os.MkdirAll(s.chemin("versions"), 0o700)
	_ = os.WriteFile(filepath.Join(s.chemin("versions"), "mirador-agent-0.49.0-linux-amd64"), []byte("x"), 0o600)
	// Réseaux bloqués depuis la carte (SPEC § 517) ; vus à l'instant : pas recomptés.
	_, _ = s.db.Exec(`INSERT OR REPLACE INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES ('cyber.reseaux_bloques', ?, ?, 'demo')`, fmt.Sprintf(
		`[{"nom":"Exemple Cloud SAS","le":%d,"ips":["198.51.100.1","198.51.100.2"]},
		{"nom":"Hébergeur Exemple BV","le":%d,"ips":["203.0.113.1","203.0.113.2","203.0.113.3"],"vu":%d,"passees":7,"a_bloquer":5,"pays":"NL","encore":2,"machines":["nas-backup"]},
		{"nom":"Reseau Test Ltd","le":%d,"ips":["203.0.113.40"],"vu":%[3]d}]`, now.Unix(), now.Unix()-5*86400, now.Unix(), now.Unix()-12*86400), now.Unix())
	essai := func(le time.Time) attaques.Evenement {
		e := attaques.Evenement{IP: ip(), Le: le}
		switch x := r.IntN(10); {
		case x < 4:
			e.Genre, e.Lieu, e.Detail = attaques.Messagerie, "Mailcow", "smtp"
		case x < 7:
			e.Genre, e.Lieu = attaques.SSH, "vps-web"
		case x < 9:
			e.Genre, e.Lieu, e.Detail, e.N = attaques.Web, "www.exemple.org", genres[r.IntN(4)], 1+r.IntN(6)
		default:
			e.Genre, e.Lieu, e.Detail, e.Banni = attaques.CrowdSec, "traefik", "crowdsecurity/http-probing", true
		}
		return e
	}
	for i := 58; i > 0; i-- {
		s.attaques.Noter(essai(now.Add(-time.Duration(i) * time.Minute)))
	}
	go func() {
		for k := 0; ; k++ {
			time.Sleep(700 * time.Millisecond)
			pf, f := tirageFlux(r)
			if k%9 == 0 {
				f.IP = netip.MustParseAddr("198.51.7." + fmt.Sprint(k%40+1)) // tout près de la maison
			}
			s.flux.Entrants.Recevoir(pf, f, time.Now())
			if k%6 == 0 {
				s.attaques.Noter(essai(time.Now()))
			}
		}
	}()
}
