// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"math"
	"net/netip"
	"os"
	"slices"
	"testing"
	"time"

	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/stockage"
	"mirador-stack/internal/server/traficweb"
)

// historiqueWebDemo : deux jours et demi de compteurs pour les sites de la
// démo (données inventées) : un site en erreur, un lent, un qui reçoit
// quatre fois plus que la veille, un qui se tait. À écrire en premier : le
// stockage refuse les points trop vieux par rapport aux autres.
func historiqueWebDemo(ctx context.Context, t *testing.T, s *Serveur, now time.Time) (out []stockage.Serie) {
	if os.Getenv("DEMO_TRAFIC_WEB") == "" {
		return nil
	}
	const jours = 2.5
	compteur := func(nom, machine string, debit func(t time.Time) float64, etq ...string) {
		sr := stockage.Serie{Labels: []stockage.Label{{Nom: "__name__", Valeur: nom}, {Nom: "instance", Valeur: machine}, {Nom: "job", Valeur: "node"}}}
		for j := 0; j+1 < len(etq); j += 2 {
			sr.Remplacer(etq[j], etq[j+1])
		}
		n, avant := 0.0, now.Add(-time.Duration(jours*24)*time.Hour)
		for x := avant; !x.After(now.Add(-2 * time.Minute)); {
			pas := 5 * time.Minute
			if x.After(now.Add(-2 * time.Hour)) {
				pas = 30 * time.Second
			}
			n += debit(x) * x.Sub(avant).Seconds()
			avant = x
			sr.Points = append(sr.Points, stockage.Point{T: x.UnixMilli(), V: math.Round(n)})
			x = x.Add(pas)
		}
		out = append(out, sr)
	}
	jour := func(x time.Time) float64 { return 1 + 0.6*math.Sin(float64(x.Unix()%86400)/86400*2*math.Pi-2) }
	for _, x := range []struct {
		machine, serveur, site string
		debit, erreurs, lent   float64
	}{
		{"web-01", "nginx", "shop.example.com", 1.6, 0.09, 0.4}, {"web-01", "nginx", "api.example.com", 2.1, 0.002, 1.6}, {"edge-01", "traefik", "cloud.example.net", 2.3, 0.004, 0.5},
		{"web-02", "caddy", "www.example.org", 4.2, 0.001, 0.2}, {"web-02", "caddy", "old.example.org", 0.4, 0, 0.2},
	} {
		debit := func(part float64) func(time.Time) float64 {
			return func(q time.Time) float64 {
				k := 1.0
				switch {
				case x.site == "old.example.org" && q.After(now.Add(-6*time.Hour)):
					return 0
				case x.site == "cloud.example.net" && q.After(now.Add(-100*time.Minute)):
					k = 4
				}
				return x.debit * jour(q) * part * k
			}
		}
		e := []string{"site", x.site, "serveur", x.serveur}
		for classe, part := range map[string]float64{"2xx": 0.86 - x.erreurs, "3xx": 0.08, "4xx": 0.06, "5xx": x.erreurs} {
			compteur("mirador_web_requetes_total", x.machine, debit(part), append(e, "classe", classe)...)
		}
		for le, b := range map[string]float64{"0.05": 0.05, "0.1": 0.1, "0.25": 0.25, "0.5": 0.5, "1": 1, "2.5": 2.5, "5": 5, "10": 10, "30": 30, "+Inf": 99} {
			compteur("mirador_web_duree_secondes_bucket", x.machine, debit(1-math.Exp(-3*b/x.lent)), append(e, "le", le)...)
		}
		if x.serveur != "caddy" { // qui a répondu (SPEC § 599)
			part := map[string]float64{"api.example.com": 0.94, "cloud.example.net": 0.22}[x.site]
			if part == 0 {
				part = 0.6
			}
			compteur("mirador_web_app_secondes_total", x.machine, debit(part*x.lent), append(e, "part", "application")...)
			compteur("mirador_web_app_secondes_total", x.machine, debit(x.lent), append(e, "part", "total")...)
			for o, p := range map[string]float64{"application": 0.2, "proxy": 0.02, "muette": 0.78} {
				compteur("mirador_web_5xx_total", x.machine, debit(x.erreurs*p), append(e, "origine", o)...)
			}
		}
		compteur("mirador_web_octets_total", x.machine, debit(42000), append(e, "sens", "envoye")...)
		compteur("mirador_web_octets_total", x.machine, debit(900), append(e, "sens", "recu")...)
	}
	// Site peu visité (SPEC § 445) : trois visites par heure, avec des minutes
	// vides entre elles, et quelques réponses de plus de 30 s.
	for le, part := range map[string]float64{"0.05": 0.3, "0.1": 0.6, "0.25": 0.7, "0.5": 0.75, "1": 0.8, "2.5": 0.82, "5": 0.85, "10": 0.88, "30": 0.9, "+Inf": 1} {
		visite := func(q time.Time) float64 {
			if m := q.Minute() % 20; m < 6 {
				if m == 3 { // les réponses lentes ensemble
					return 0.2 * part * part
				}
				return 0.2 * math.Min(1, part/0.8)
			}
			return 0
		}
		compteur("mirador_web_duree_secondes_bucket", "edge-01", visite, "site", "quiet.example.org", "serveur", "traefik", "le", le)
		if le == "+Inf" {
			compteur("mirador_web_requetes_total", "edge-01", visite, "site", "quiet.example.org", "serveur", "traefik", "classe", "2xx")
		}
	}
	if err := s.met.Ecrire(ctx, out); err != nil {
		t.Log("historique du trafic web :", err)
	}
	// À prolonger pendant la démo, sauf le site qui se tait.
	return slices.DeleteFunc(out, func(x stockage.Serie) bool {
		return slices.ContainsFunc(x.Labels, func(l stockage.Label) bool { return l.Valeur == "old.example.org" })
	})
}

// classementsWebDemo : classements des heures passées et erreurs 5xx.
func classementsWebDemo(ctx context.Context, t *testing.T, s *Serveur, now time.Time) {
	// Classements des heures passées et quelques erreurs 5xx.
	var web1 int64
	_ = s.db.QueryRow(`SELECT id FROM machines WHERE nom = 'web-01'`).Scan(&web1)
	d := func(nom string, n, e int) protocole.DirectCompte {
		return protocole.DirectCompte{Nom: nom, N: n, E4xx: e}
	}
	pays := map[string]string{"203.0.113.9": "CA", "198.51.100.4": "FR", "192.0.2.77": "BE"}
	for h := 1; h <= 26; h++ {
		if err := traficweb.EnregistrerHeure(ctx, s.db, web1, &protocole.TraficWebHeure{Heure: now.Truncate(time.Hour).Unix() - int64(h)*3600, Sites: []protocole.TraficWebHeureSite{
			{Site: "shop.example.com", Serveur: "nginx", Requetes: 5600, Chemins: []protocole.DirectCompte{d("/", 1700, 0), d("/products/…", 1500, 0), d("/cart", 480, 0), d("/wp-login.php", 340, 340)},
				Clients:   []protocole.DirectCompte{d("198.51.100.4", 900, 4), d("203.0.113.9", 340, 340), d("192.0.2.77", 310, 0)},
				Logiciels: []protocole.DirectCompte{d("Chrome", 3200, 0), d("Firefox", 1100, 0), d("robot Googlebot", 500, 0), d("curl", 340, 0)},
				Codes:     []protocole.DirectCompte{d("200", 4300, 0), d("304", 400, 0), d("404", 390, 0), d("504", 480, 0)}}}},
			func(a netip.Addr) string { return pays[a.String()] }, time.Local); err != nil {
			t.Fatal(err)
		}
	}
	var lignes []protocole.DirectLigne
	for k := range 40 {
		l := protocole.DirectLigne{T: now.Add(-time.Duration(k*k) * time.Minute / 2).UnixMilli(), Site: "shop.example.com", Methode: "POST", Chemin: []string{"/cart", "/account/login", "/search"}[k%3],
			Code: []int{504, 504, 500}[k%3], Duree: 30.1, Octets: 560, Client: "198.51.100.4", Logiciel: "Chrome", Origine: protocole.OrigineMuette, DureeApp: 30}
		if l.Code == 500 {
			l.Duree, l.DureeApp, l.Origine = 0.2+float64(k)/20, 0.19+float64(k)/20, protocole.OrigineApp
		}
		lignes = append(lignes, l)
	}
	if err := traficweb.EnregistrerErreurs(ctx, s.db, web1, lignes, 0, now); err != nil {
		t.Fatal(err)
	}
	_, _ = s.db.Exec(`INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, '{"erreurs_24h":true}', 0, 'demo') ON CONFLICT(cle) DO NOTHING`, traficweb.Cle)
}
