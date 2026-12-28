// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"time"

	"mirador-stack/internal/server/alertes"

	"github.com/prometheus/prometheus/storage"
)

// Revue du 27/12 (SPEC § 468) : serveur éteint, appareil muet, relevé lent.
func TestEnergieEteintEtMuet(t *testing.T) {
	b, serie := bancMesures(t, "srv1", "srv2", "lent", "muet")
	t0 := b.h.maintenant()
	bmc := func(m string) []string {
		return []string{"__name__", "mirador_bmc_puissance_watts", "instance", m, "job", "bmc"}
	}
	for m := 1200; m >= 0; m -= 3 {
		b.h.avancer(t0.Add(-time.Duration(m) * time.Minute).Sub(b.h.maintenant()))
		serie(100, bmc("srv1")...)
		if m < 9 { // éteint depuis 8 minutes
			serie(0, bmc("srv2")...)
		} else {
			serie(200, bmc("srv2")...)
		}
		if m%15 == 12 { // carte relevée toutes les 15 min
			serie(50, bmc("lent")...)
		}
		if m > 60 {
			serie(40, bmc("muet")...)
		}
	}
	par := map[string]sourceEnergie{}
	for _, s := range b.c.lireEnergie(t.Context(), reglageEnergie{}, t0) {
		par[s.Machine] = s
	}
	if s := par["srv2"]; s.Watts != 0 || s.Jour < 195 || s.Mois < 195 || !s.Compte {
		t.Errorf("serveur éteint : %+v", s)
	}
	if s := par["lent"]; s.Watts != 50 || s.Jour != 50 || s.Mois != 50 || s.Muette {
		t.Errorf("relevé toutes les 15 min : %+v", s)
	}
	if s := par["muet"]; s.Watts != -1 || s.Mois != 40 || !s.Muette {
		t.Errorf("muet : %+v", s)
	}
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(c, cheminEnergie)
	pageContient(t, corps, []string{"150 W<small>sans les appareils muets"}, nil)
}

// Tout est muet : un tiret, pas « 0 W ».
func TestEnergieToutMuet(t *testing.T) {
	b, serie := bancMesures(t, "nas1")
	t0 := b.h.maintenant()
	for m := 600; m >= 30; m -= 3 {
		b.h.avancer(t0.Add(-time.Duration(m) * time.Minute).Sub(b.h.maintenant()))
		serie(66, "__name__", "mirador_onduleur_watts", "instance", "nas1", "job", "snmp")
	}
	b.h.avancer(t0.Sub(b.h.maintenant()))
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(c, cheminEnergie)
	pageContient(t, corps, []string{"<dd>—</dd>", "66 W"}, []string{"<dd>0 W"})
}

// Deux sites avec le même réseau : la plage pleine reste visible.
func TestPlacesDHCPMemeReseau(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "l1", "l2")
	p := func(inst, quoi string, v float64) serieTest {
		return serieTest{[]string{"__name__", "mirador_dhcp_etendue_" + quoi, "instance", inst, "reseau", "192.168.1.0/24", "nom", "LAN"}, constante(v)}
	}
	b.metriquesSimulees(t, []serieTest{p("l1", "adresses", 50), p("l1", "prises", 50), p("l2", "adresses", 200), p("l2", "prises", 10)})
	if x := b.c.placesDHCP(t.Context(), b.h.maintenant())["192.168.1.0/24"]; x != (placeDHCP{Prises: 50, Total: 50, Pct: 100, Classe: "erreur"}) {
		t.Errorf("%+v", x)
	}
}

type basePanne struct{}

func (basePanne) Querier(int64, int64) (storage.Querier, error) { return nil, errors.New("panne") }

// Lecture ratée : la page le dit au lieu de conseiller « --dhcp ».
func TestIpamLectureRatee(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "c1")
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	b.cocherIpam(t)
	b.c.lecteur = alertes.NouveauLecteur(basePanne{}, nil)
	_, corps, _ := b.get(cl, "/ipam")
	pageContient(t, corps, []string{"Une lecture a échoué", "Pas lu cette fois"}, []string{"<code>--dhcp</code>"})
}

// Ctrl+K : un compte en lecture ne se voit proposer que des pages qu'il peut
// ouvrir ; Messagerie et Tunnels, seulement si un serveur est réglé.
func TestAllerSeulementOuvert(t *testing.T) {
	b := nouveauBanc(t)
	adm, _ := b.premierAdmin("admin", mdpAdmin)
	lect := b.connecterLecture(t)
	for nom, c := range map[string]*http.Client{"admin": adm, "lecture": lect} {
		_, brut, _ := b.get(c, "/data/goto")
		var ds []destination
		if err := json.Unmarshal([]byte(brut), &ds); err != nil {
			t.Fatal(err)
		}
		vus := map[string]bool{}
		for _, d := range ds {
			if d.Genre != "Page" && d.Genre != "Réglage" {
				continue
			}
			vus[d.Lien] = true
			if code, _, _ := b.get(c, d.Lien); code != http.StatusOK {
				t.Errorf("%s : %s (%s) → %d", nom, d.Titre, d.Lien, code)
			}
		}
		if vus["/cybersecurity"] != (nom == "admin") || vus[cheminMail] || vus[cheminTunnels] || !vus["/outages"] {
			t.Errorf("%s : %v", nom, vus)
		}
	}
}

// Trafic web : la ligne « autres » ne mène pas à une liste toujours vide.
func TestLienErreursTW(t *testing.T) {
	if l := lienErreursTW("a.example.org", "vps"); l != "/web-traffic/requests?machine=vps&site=a.example.org&vue=24h" {
		t.Error(l)
	}
	if l := lienErreursTW("autres", "vps"); l != "" {
		t.Error(l)
	}
}

// Base d'un conteneur connu par son seul identifiant : pas de fiche, pas de lien.
func TestLienConteneurInconnu(t *testing.T) {
	if l := (baseFichier{Machine: "h", Conteneur: "0123456789ab"}).LienConteneur(); l != "" {
		t.Error(l)
	}
	if l := (baseFichier{Machine: "h", Conteneur: "maison"}).LienConteneur(); l != "/containers/h/maison" {
		t.Error(l)
	}
}
