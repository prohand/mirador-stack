// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/netip"
	"strings"
	"testing"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/messagerie"
)

// Un conflit en IPv6 se voit aussi dans le schéma (SPEC § 596).
func TestSchemaConflitIPv6(t *testing.T) {
	b := nouveauBanc(t)
	adm, _ := b.premierAdmin("admin", mdpAdmin)
	b.activerIpamTest(t, adm)
	s := b.h.maintenant().Unix()
	for _, r := range []string{"fd00::/64", "2001:db8:1:2::/64"} { // privé et public
		p := netip.MustParsePrefix(r)
		debut := p.Addr().As16()
		fin := debut
		for i := 8; i < 16; i++ {
			fin[i] = 0xff
		}
		if _, err := b.db.Exec(`INSERT INTO ipam_reseaux(prefixe, debut, fin, nom, site, premiere, derniere) VALUES (?, ?, ?, '', '', ?, ?)`, r, debut[:], fin[:], s-3600, s); err != nil {
			t.Fatal(err)
		}
		ip := p.Addr().Next()
		o := ip.As16()
		for _, mac := range []string{"aa:bb:cc:00:00:01", "aa:bb:cc:00:00:02"} {
			if _, err := b.db.Exec(`INSERT INTO ipam_adresses(octets, mac, adresse, nom, machine, interface, site, sources, premiere, derniere) VALUES (?, ?, ?, 'nas', '', '', '', 4, ?, ?)`, o[:], mac, ip.String(), s-3600, s); err != nil {
				t.Fatal(err)
			}
		}
	}
	_, page, _ := b.get(adm, "/network-map")
	pageContient(t, page, []string{"dont 2 en IPv6 (voir l&#39;IPAM)"}, nil)
	_, page, _ = b.get(adm, "/ipam")
	if !strings.Contains(page, `class="kpi kpi-erreur"`) {
		t.Error("IPAM : conflits attendus")
	}
}

// Onglet État de Messagerie : la mise à jour seule reste en bleu.
func TestPastilleEtatMail(t *testing.T) {
	d := donneesMail{E: messagerie.Etat{Version: "2026-11", Derniere: "2026-12a"}}
	if p := pastilleEtatMail(d, i18n.FR); p.N != 1 || p.Classe != "info" {
		t.Errorf("mise à jour seule : %+v", p)
	}
	d.Arretes = 1
	if p := pastilleEtatMail(d, i18n.FR); p.N != 2 || p.Classe != "erreur" || !strings.HasPrefix(p.Titre, "1 conteneur arrêté") {
		t.Errorf("conteneur arrêté : %+v", p)
	}
	d = donneesMail{V: []serveurVu{{Nom: "a", Interne: true}, {Nom: "b", Attente: true}}}
	if p := pastilleEtatMail(d, i18n.FR); p.N != 0 {
		t.Errorf("pas vérifiés : rien à compter, %+v", p)
	}
	d.V = append(d.V, serveurVu{Nom: "c"})
	if p := pastilleEtatMail(d, i18n.FR); p.N != 1 || p.Classe != "attention" {
		t.Errorf("sans adresse : %+v", p)
	}
}

func TestTailleDF(t *testing.T) {
	for entree, attendu := range map[string]string{"65G / 105G": "65 Go / 105 Go", "1.5T / 2T": "1,5 To / 2 To", "62%": "62 %", "0 / 512M": "0 / 512 Mo", "": ""} {
		if x := tailleDF(entree); x != attendu {
			t.Errorf("%q : %q, %q attendu", entree, x, attendu)
		}
	}
	if x := i18n.Valeur(i18n.EN, tailleDF("1.5T / 2T")); x != "1.5 TB / 2 TB" {
		t.Error("anglais :", x)
	}
}

// Apparence Sobre : au téléphone, la rangée de chiffres défile au lieu de
// faire déborder la page.
func TestPucesSobreDefilent(t *testing.T) {
	css, err := fichiers.ReadFile("statique/mirador.css")
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range strings.Split(string(css), "\n") {
		if strings.Contains(l, `"sobre"] .kpis.en-puces {`) && strings.Contains(l, "overflow: visible") && !strings.Contains(l, "min-width: 641px") {
			t.Error("débordement au téléphone :", l)
		}
	}
}
