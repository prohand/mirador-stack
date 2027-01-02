// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/flotte"
	essais "mirador-stack/internal/sondes"
)

// SPEC § 491 : état d'un disque, du plus grave au plus léger ; hausse sur 28
// jours ; disque retiré depuis : pas montré.
func TestPageDisques(t *testing.T) {
	b, serie := bancMesures(t, "pve1", "nas1")
	attr := func(disque, nom string, v float64) {
		serie(v, "__name__", "smartctl_device_attribute", "instance", "pve1", "device", disque, "attribute_name", nom, "attribute_value_type", "raw")
	}
	sante := func(disque string, v float64) {
		serie(v, "__name__", "smartctl_device_smart_status", "instance", "pve1", "device", disque)
	}
	attr("sdb", smartRealloues, 4)
	attr("sdc", smartRealloues, 8)
	attr("retire", smartRealloues, 8)
	attr("sdf", smartCable, 10)
	b.h.avancer(28 * 24 * time.Hour)
	for d, v := range map[string]float64{"sda": 1, "sdb": 1, "sdc": 1, "sdd": 1, "sde": 0, "sdf": 1, "nvme0": 1} {
		sante(d, v)
	}
	serie(36, "__name__", "smartctl_device_temperature", "instance", "pve1", "device", "sda", "temperature_type", "current")
	serie(2.5*365.25*86400, "__name__", "smartctl_device_power_on_seconds", "instance", "pve1", "device", "sda")
	attr("sdb", smartRealloues, 4) // stable
	attr("sdc", smartRealloues, 12)
	attr("sdd", smartAttente, 1)
	attr("sdd", smartNonCorrige, 3)
	attr("sdd", smartIllisibles, 2)
	attr("sdf", smartCable, 14)
	serie(15, "__name__", "smartctl_device_available_spare", "instance", "pve1", "device", "nvme0")
	nas := func(nom string, v float64, etq ...string) {
		serie(v, append([]string{"__name__", nom, "instance", "nas1", "job", "snmp", "diskID", "Disk 1"}, etq...)...)
	}
	nas("diskModel", 1, "diskModel", "WD40EFRX ")
	nas("diskHealthStatus", 2)
	nas("diskStatus", 1)
	nas("diskRemainLife", -1)

	attendu := map[string]string{"sda": "ok|", "sdb": "info|4 secteurs remplacés, sans hausse", "sdc": "attention|+4 secteurs remplacés en 28 jours",
		"sdd": "attention|1 secteur en attente, 3 erreurs non corrigées", "sde": "erreur|SMART annonce une panne", "sdf": "info|+4 erreurs de câble en 28 jours",
		"nvme0": "attention|réserve à 15 %", "Disk 1": "attention|le NAS avertit"}
	l := b.c.lireDisques(t.Context(), b.h.maintenant())
	for _, d := range l {
		var textes []string
		for _, r := range d.Raisons {
			textes = append(textes, r.texte(i18n.FR))
			if x := r.texte(i18n.EN); x == "" || x == r.texte(i18n.FR) {
				t.Errorf("%s : pas traduit : %q", d.Nom, x)
			}
		}
		if got := d.Etat + "|" + strings.Join(textes, ", "); got != attendu[d.Nom] {
			t.Errorf("%s : %q, %q attendu", d.Nom, got, attendu[d.Nom])
		}
	}
	if len(l) != len(attendu) || l[0].Nom != "sde" || l[len(l)-1].Nom != "sda" {
		t.Errorf("ordre ou nombre : %+v", l)
	}
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(c, cheminDisques)
	pageContient(t, corps, []string{"sudo smartctl -t long /dev/sdd", "WD40EFRX", "2,5 ans", "en panne", `href="/deadlines"`, `aria-current="page" href="/disks"`}, []string{"/dev/Disk", "retire", "incomplète"})
}

func TestPageDisquesVide(t *testing.T) {
	b, _ := bancMesures(t, "web1")
	c, _ := b.premierAdmin("admin", mdpAdmin)
	for _, p := range []struct{ chemin, texte string }{{cheminDisques, "Aucun disque lu"}, {cheminTailleVM, "Aucune VM en marche"},
		{cheminConnexion, "Aucune sonde ping vers Internet"}, {cheminEcheances, "Rien n'arrive à sa fin"}, {cheminRapportParc, "Aucun échec ni retard"}} {
		code, corps, _ := b.get(c, p.chemin)
		if code != 200 {
			t.Errorf("%s : %d", p.chemin, code)
		}
		pageContient(t, strings.ReplaceAll(corps, "&#39;", "'"), []string{p.texte}, []string{"incomplète"})
	}
}

// Un nom de disque sorti d'un agent n'entre pas dans une commande.
func TestPeripherique(t *testing.T) {
	for nom, veut := range map[string]string{"sda": "/dev/sda", "nvme0": "/dev/nvme0", "sda; reboot": "", "../x": "", "": ""} {
		if g := (disqueParc{Nom: nom}).Peripherique(); g != veut {
			t.Errorf("%q : %q", nom, g)
		}
	}
}

// SPEC § 503 : un disque qui dort n'est plus lu ; il reste dans la liste une
// semaine, sans sa température.
func TestDisqueEnVeille(t *testing.T) {
	b, serie := bancMesures(t, "nas1")
	lire := func(d string) {
		serie(1, "__name__", "smartctl_device_smart_status", "instance", "nas1", "device", d)
		serie(31, "__name__", "smartctl_device_temperature", "instance", "nas1", "device", d, "temperature_type", "current")
	}
	lire("sda")
	b.h.avancer(5 * 24 * time.Hour)
	lire("sdb")
	l := b.c.lireDisques(t.Context(), b.h.maintenant())
	if len(l) != 2 || l[0].Nom != "sda" || !l[0].Dort || l[0].Temp > 0 || l[0].Etat != "ok" || l[1].Dort || l[1].Temp != 31 {
		t.Errorf("%+v", l)
	}
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(c, cheminDisques)
	pageContient(t, corps, []string{"en veille ou éteint", "Rien depuis 7 jours"}, []string{"incomplète"})
	b.h.avancer(3 * 24 * time.Hour)
	if l = b.c.lireDisques(t.Context(), b.h.maintenant()); len(l) != 1 {
		t.Errorf("huit jours après : %+v", l)
	}
}

// SPEC § 618 : deux disques du même nom sur deux machines ; celui qui dort ne
// change rien à celui qui tourne.
func TestDisqueEnVeilleMemeNom(t *testing.T) {
	b, serie := bancMesures(t, "nas1", "nas2")
	lire := func(m, d string, temp float64) {
		serie(1, "__name__", "smartctl_device_smart_status", "instance", m, "device", d)
		serie(temp, "__name__", "smartctl_device_temperature", "instance", m, "device", d, "temperature_type", "current")
		serie(4, "__name__", "smartctl_device_attribute", "instance", m, "device", d, "attribute_name", smartRealloues, "attribute_value_type", "raw")
		serie(9, "__name__", "smartctl_device_attribute", "instance", m, "device", d, "attribute_name", "Power_Cycle_Count", "attribute_value_type", "raw")
	}
	lire("nas1", "sda", 31)
	lire("nas2", "sdb", 32)
	b.h.avancer(5 * 24 * time.Hour)
	lire("nas2", "sda", 40)
	lire("nas1", "sdb", 41)
	var vu []string
	for _, d := range b.c.lireDisques(t.Context(), b.h.maintenant()) {
		vu = append(vu, fmt.Sprintf("%s/%s dort=%v %v", d.Machine, d.Nom, d.Dort, d.Temp))
	}
	slices.Sort(vu)
	veut := []string{"nas1/sda dort=true -1", "nas1/sdb dort=false 41", "nas2/sda dort=false 40", "nas2/sdb dort=true -1"}
	if !slices.Equal(vu, veut) {
		t.Errorf("%q", vu)
	}
}

// SPEC § 618 : passé une heure, l'ancien calcul est montré tout de suite et le
// nouveau se fait derrière ; un calcul raté derrière ne change pas l'ancien.
func TestTailleVMRefaiteDerriere(t *testing.T) {
	b, serie := bancMesures(t, "pve1", "web")
	secondes := 0.0
	relever := func(n int) {
		for range n {
			b.h.avancer(15 * time.Minute)
			secondes += 900
			for n, v := range map[string]float64{"info": 1, "en_marche": 1, "coeurs": 2, "cpu_secondes_total": secondes, "memoire_max_octets": 4 * gio} {
				serie(v, "__name__", "mirador_pve_invite_"+n, "instance", "pve1", "id", "101", "type", "qemu", "nom", "web")
			}
			serie(8*gio, "__name__", "node_memory_MemTotal_bytes", "instance", "web")
			serie(6*gio, "__name__", "node_memory_MemAvailable_bytes", "instance", "web")
		}
	}
	demi := func() int {
		b.c.tailleVM.mu.Lock()
		defer b.c.tailleVM.mu.Unlock()
		return b.c.tailleVM.v.cpu["pve1\x00101"].N
	}
	attendre := func() {
		for range 500 {
			b.c.derriere.mu.Lock()
			n := len(b.c.derriere.enCours)
			b.c.derriere.mu.Unlock()
			if n == 0 {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("calcul jamais fini")
	}
	relever(10 * 24 * 4)
	c, secret := b.premierAdmin("admin", mdpAdmin)
	b.get(c, cheminTailleVM)
	n := demi()
	if n < 400 {
		t.Fatalf("%d demi-heures", n)
	}
	relever(8 * 4)
	c = b.connecter("admin", mdpAdmin, secret) // session fermée après 8 h
	bon := b.c.lecteur
	b.c.lecteur = alertes.NouveauLecteur(stockageCasse{b.mesures, "node_memory_MemAvailable_bytes"}, nil)
	_, corps, _ := b.get(c, cheminTailleVM)
	pageContient(t, corps, []string{"web"}, []string{"incomplète"})
	if attendre(); demi() != n {
		t.Errorf("calcul raté gardé : %d puis %d", n, demi())
	}
	b.c.lecteur = bon
	relever(1)
	b.get(c, cheminTailleVM)
	if attendre(); demi() < n+15 {
		t.Errorf("pas refait : %d puis %d", n, demi())
	}
}

// SPEC § 503 : une VM agrandie n'est pas jugée sur son ancienne taille ; une
// lecture ratée avant n'est pas gardée une heure.
func TestTailleVMChangee(t *testing.T) {
	b, serie := bancMesures(t, "pve1")
	secondes := 0.0
	relever := func(d time.Duration, coeurs, usage float64) {
		b.h.avancer(d)
		secondes += d.Seconds() * usage
		for n, v := range map[string]float64{"info": 1, "en_marche": 1, "coeurs": coeurs, "cpu_secondes_total": secondes, "memoire_max_octets": 4 * gio, "memoire_octets": gio} {
			serie(v, "__name__", "mirador_pve_invite_"+n, "instance", "pve1", "id", "101", "type", "qemu", "nom", "web")
		}
	}
	for range 10 * 24 * 4 {
		relever(15*time.Minute, 2, 1.98)
	}
	for range 10 * 24 * 4 { // agrandie il y a dix jours
		relever(15*time.Minute, 8, 3)
	}
	c, _ := b.premierAdmin("admin", mdpAdmin)
	// Une lecture ratée : page incomplète, rien n'est gardé.
	bon := b.c.lecteur
	relever(15*time.Minute, 8, 3) // au-delà du cache de lecture
	b.c.lecteur = alertes.NouveauLecteur(stockageCasse{b.mesures, "mirador_pve_invite_info"}, nil)
	_, corps, _ := b.get(c, cheminTailleVM)
	pageContient(t, corps, []string{"incomplète"}, nil)
	if b.c.lecteur = bon; !b.c.tailleVM.expire.IsZero() {
		t.Error("résultat incomplet gardé")
	}
	relever(15*time.Minute, 8, 3)
	_, corps, _ = b.get(c, cheminTailleVM)
	pageContient(t, corps, []string{"web"}, []string{"trop petite", "trop tôt", "incomplète"})
	// Agrandie à l'instant : trop tôt, même avec le calcul gardé en mémoire.
	relever(15*time.Minute, 12, 3)
	_, corps, _ = b.get(c, cheminTailleVM)
	pageContient(t, corps, []string{"trop tôt"}, []string{"trop petite", "trop grande"})
}

// SPEC § 492 : avis et tailles conseillées.
func TestJugerTailleVM(t *testing.T) {
	plein := joursTailleVM * 48
	u := func(haut, pic float64, n int) usageVM { return usageVM{haut, pic, n} }
	for _, x := range []struct {
		nom            string
		l              ligneTailleVM
		cpu, mem       string
		coeurs         int
		memGio         float64
		cmdCPU, cmdMem string
	}{
		{"trop grande", ligneTailleVM{ID: "101", Plateforme: "Proxmox", Machine: "web", Coeurs: 8, MemMax: 16 * gio, CPU: u(.05, .2, plein), Mem: u(.2, .25, plein)},
			"grand", "grand", 3, 5, "qm set 101 --sockets 1 --cores 3", "qm set 101 --memory 5120"},
		{"conteneur trop petit", ligneTailleVM{ID: "102", Plateforme: "Proxmox", LXC: true, Coeurs: 1, MemMax: gio, CPU: u(.95, 1, plein), Mem: u(.95, .99, plein)},
			"petit", "petit", 2, 1.5, "pct set 102 --cores 2", "pct set 102 --memory 1536"},
		{"bien", ligneTailleVM{ID: "103", Plateforme: "Proxmox", Machine: "x", Coeurs: 2, MemMax: 4 * gio, CPU: u(.4, .7, plein), Mem: u(.7, .75, plein)}, "ok", "ok", 0, 0, "", ""},
		{"trop tôt, sans agent", ligneTailleVM{ID: "104", Plateforme: "Proxmox", Coeurs: 4, MemMax: 8 * gio, CPU: u(.01, .02, 100)}, "tot", "agent", 0, 0, "", ""},
		{"gain trop faible", ligneTailleVM{ID: "105", Plateforme: "Proxmox", LXC: true, Coeurs: 1, MemMax: gio, CPU: u(0, .01, plein), Mem: u(.1, .1, plein)}, "ok", "ok", 0, 0, "", ""},
		{"autre plateforme : pas de commande", ligneTailleVM{ID: "7", Plateforme: "ESXi", Coeurs: 4, CPU: u(0, .01, plein)}, "grand", "", 1, 0, "", ""},
		{"numéro bizarre", ligneTailleVM{ID: "1; reboot", Plateforme: "Proxmox", Coeurs: 4, CPU: u(0, .01, plein)}, "grand", "", 1, 0, "", ""},
	} {
		l := x.l
		l.juger()
		if l.EtatCPU != x.cpu || l.EtatMem != x.mem || l.CoeursMieux != x.coeurs || l.MemMieux != x.memGio*gio || l.CommandeCPU != x.cmdCPU || l.CommandeMem != x.cmdMem {
			t.Errorf("%s : %+v", x.nom, l)
		}
	}
	if g := usageDe([]int64{1, 2, 3, 4, 5, 0}, []float64{math.NaN(), 1, 0.5, math.Inf(1), -1, 7}, 1); g.N != 2 || g.Pic != 1 {
		t.Errorf("usageDe : %+v", g)
	}
}

func TestPageTailleVM(t *testing.T) {
	b, serie := bancMesures(t, "pve1", "web")
	inv := func(nom string, v float64, id, typ string, etq ...string) {
		serie(v, append([]string{"__name__", nom, "instance", "pve1", "id", id, "type", typ}, etq...)...)
	}
	secondes := 0.0
	for range 10 * 24 * 4 { // dix jours, un point tous les quarts d'heure
		b.h.avancer(15 * time.Minute)
		secondes += 900 * 0.4 // 0,4 cœur sur 8
		for _, x := range [][2]string{{"101", "qemu"}, {"102", "lxc"}, {"103", "qemu"}} {
			inv("mirador_pve_invite_info", 1, x[0], x[1], "nom", map[string]string{"101": "web", "102": "dns", "103": "boite"}[x[0]])
			inv("mirador_pve_invite_en_marche", 1, x[0], x[1])
			inv("mirador_pve_invite_coeurs", 8, x[0], x[1])
			inv("mirador_pve_invite_cpu_secondes_total", secondes, x[0], x[1])
			inv("mirador_pve_invite_memoire_max_octets", 8*gio, x[0], x[1])
			inv("mirador_pve_invite_memoire_octets", 7.9*gio, x[0], x[1]) // cache compris pour les VM
		}
		serie(8*gio, "__name__", "node_memory_MemTotal_bytes", "instance", "web")
		serie(6*gio, "__name__", "node_memory_MemAvailable_bytes", "instance", "web")
		serie(16*gio, "__name__", "node_memory_MemTotal_bytes", "instance", "pve1")
	}
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(c, cheminTailleVM)
	pageContient(t, corps, []string{"qm set 101 --sockets 1 --cores 1", "qm set 101 --memory 2560", // 2 Go utiles, vus de dedans, avec 25 % de marge
		"pct set 102 --cores 1", "pct set 102 --memory 10240", "pas d'agent dedans", "150 %"},
		[]string{"qm set 103 --memory", "incomplète", "trop tôt"})
}

// SPEC § 493 : ce qui est dehors.
func TestDehors(t *testing.T) {
	for cible, veut := range map[string]bool{"1.1.1.1": true, "2606:4700:4700::1111": true, "[2606:4700:4700::1111]": true, "example.org": true, "www.example.org": true,
		"192.168.1.1": false, "10.0.0.1": false, "100.64.0.1": false, "fd00::1": false, "nas": false, "nas.lan": false, "box.home": false, "127.0.0.1": false, "169.254.1.1": false} {
		if dehors(cible) != veut {
			t.Errorf("%s : %v", cible, !veut)
		}
	}
}

// À chaque heure, la meilleure des cibles : une cible en panne n'accuse pas
// la connexion ; un essai sans réponse, qui n'écrit pas de perte, compte.
func TestLienInternet(t *testing.T) {
	ancien := fuseau.Load()
	defer fuseau.Store(ancien)
	fuseau.Store(time.UTC)
	debut := time.Date(2026, 12, 7, 1, 0, 0, 0, time.UTC) // lundi, heure finie à 1 h
	fin := debut.Add(167 * time.Hour)
	nan := math.NaN()
	a, z := map[int64]mesureHeure{}, map[int64]mesureHeure{}
	for i := range 168 {
		h := debut.Add(time.Duration(i) * time.Hour).Unix()
		a[h], z[h] = mesureHeure{1, 0, 0.010}, mesureHeure{0, nan, 5} // z toujours en panne
	}
	mardi := time.Date(2026, 12, 8, 21, 0, 0, 0, time.UTC).Unix() // 20 h – 21 h
	a[mardi] = mesureHeure{0.5, 0.2, 0.2}
	z[mardi] = mesureHeure{0, nan, 5}
	mercredi := time.Date(2026, 12, 9, 4, 0, 0, 0, time.UTC).Unix()
	a[mercredi], z[mercredi] = mesureHeure{0, nan, 5}, mesureHeure{1, 0, 0.030} // l'autre répond : pas une coupure
	ss := []essais.Sonde{{Nom: "a", Cible: "1.1.1.1"}, {Nom: "z", Cible: "9.9.9.9"}}
	m := map[string]map[int64]mesureHeure{cleSonde("col", "a") + "\x001.1.1.1": a, cleSonde("col", "z") + "\x009.9.9.9": z}
	l := lienDe(i18n.FR, "col", "maison", ss, m, debut, fin)
	if l.Heures != 168 || l.HeuresPerte != 1 || math.Abs(l.PerteMax-0.6) > 1e-9 || l.Etat != "ok" || l.Coupe != 30*time.Minute || l.Habituel != 10*time.Millisecond {
		t.Errorf("connexion : %+v", l)
	}
	if l.Creneau != "mardi, 20 h – 21 h" || len(l.Pires) != 1 || l.Pires[0].Le.Unix() != mardi-3600 {
		t.Errorf("créneau : %q %+v", l.Creneau, l.Pires)
	}
	if x := l.Semaine[1].Cellules[20]; x.Classe != "ch-5" || !strings.Contains(x.Titre, "60 % perdus") {
		t.Errorf("case du mardi : %+v", x)
	}
	if l.Cibles[1].Perte < 0.99 || l.Cibles[0].Perte > 0.02 {
		t.Errorf("cibles : %+v", l.Cibles)
	}
	seule := lienDe(i18n.FR, "col", "", ss[1:], m, debut, fin)
	if seule.Etat != "erreur" || seule.Coupe != 167*time.Hour {
		t.Errorf("une seule cible : %s %v", seule.Etat, seule.Coupe)
	}
	if vide := lienDe(i18n.FR, "col", "", ss, nil, debut, fin); vide.Etat != "" || vide.Heures != 0 {
		t.Errorf("sans mesure : %+v", vide)
	}
}

func poserSondes(t *testing.T, b *banc, ss ...essais.Sonde) {
	t.Helper()
	if err := flotte.EnregistrerSondes(t.Context(), b.c.db, ss, "test", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
}

func TestPageInternet(t *testing.T) {
	b, serie := bancMesures(t, "col")
	b.executer(t, `UPDATE machines SET type = 'collecteur'`)
	poserSondes(t, b, essais.Sonde{Nom: "cloudflare", Type: essais.Ping, Cible: "1.1.1.1", Depuis: "col"}, essais.Sonde{Nom: "box", Type: essais.Ping, Cible: "192.168.1.1", Depuis: "col"})
	for i := range 6 * 24 {
		b.h.avancer(10 * time.Minute)
		etq := []string{"instance", "col", "sonde", "cloudflare", "type", "ping", "cible", "1.1.1.1"}
		ok := 1.0
		if i/6 == 10 {
			ok = 0
		} else {
			serie(0, append([]string{"__name__", "mirador_sonde_perte_ratio"}, etq...)...)
		}
		serie(ok, append([]string{"__name__", "mirador_sonde_succes"}, etq...)...)
		serie(0.012, append([]string{"__name__", "mirador_sonde_duree_secondes"}, etq...)...)
	}
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(c, cheminConnexion)
	pageContient(t, corps, []string{"Depuis col", "mauvaise", "12 ms", "Une seule cible", "<polyline", "aucune réponse"}, []string{"192.168.1.1", "incomplète"})
	_, corps, _ = b.get(c, "/probes")
	pageContient(t, corps, []string{`href="/internet"`}, nil)
}

// SPEC § 494 et 495 : échéances par date, puis le mois du parc, figé une fois.
func TestEcheancesEtRapport(t *testing.T) {
	b, serie := bancMesures(t, "web1", "nas1")
	b.h.avancer(time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC).Sub(b.h.maintenant()))
	ctx := t.Context()
	poserSondes(t, b, essais.Sonde{Nom: "site", Type: essais.HTTP, Cible: "https://www.example.org/a", Depuis: "serveur"}, essais.Sonde{Nom: "site bis", Type: essais.HTTP, Cible: "https://www.example.org/b", Depuis: "serveur"})
	mesurer := func() {
		t0 := b.h.maintenant()
		fin := func(j int) float64 { return float64(t0.AddDate(0, 0, j).Unix()) }
		for n, j := range map[string]int{"site": 40, "site bis": 5} {
			serie(fin(j), "__name__", "mirador_sonde_certificat_fin_timestamp_seconds", "instance", instanceDe(essais.Sonde{Depuis: "serveur"}), "sonde", n, "type", "http", "cible", "https://www.example.org/"+map[string]string{"site": "a", "site bis": "b"}[n])
		}
		serie(fin(800), "__name__", "ssl_cert_not_after_timestamp_seconds", "instance", "nas1", "path", "/etc/ssl/loin.pem")
		serie(fin(60), "__name__", "ssl_cert_not_after_timestamp_seconds", "instance", "nas1", "path", "/etc/ssl/nas.pem")
		serie(1, "__name__", "node_os_info", "instance", "web1", "id", "debian", "version_id", "11", "pretty_name", "Debian 11")
		serie(3, "__name__", "apt_upgrades_security_pending", "instance", "web1")
		serie(0, "__name__", "smartctl_device_smart_status", "instance", "nas1", "device", "sda")
	}
	mesurer()
	if err := flotte.DefinirEcheances(ctx, b.c.db, "nas1", flotte.Echeances{Garantie: "2027-02-15", GarantieNote: "contrat 42"}, "test", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	p, _ := json.Marshal([]Personne{{ID: "p1", Nom: "Camille", Prevu: "2027-01-10"}})
	b.executer(t, `INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, ?, 0, 't')`, clePersonnes, string(p))
	d := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC).UnixMilli()
	b.executer(t, `UPDATE machines SET cree_le = ?`, time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC).Unix())
	for _, x := range []string{`AgentMuet|critical|{"instance":"web1"}`, `TacheEnEchec|warning|{"instance":"nas1","tache":"vzdump"}`, `Info|info|{"instance":"nas1"}`} {
		f := strings.Split(x, "|")
		b.executer(t, `INSERT INTO alertes(regle, gravite, etiquettes, etat, debut, active_le, fin) VALUES (?, ?, ?, 'resolue', ?, ?, ?)`,
			f[0], f[1], f[2], d, d, d+3_600_000)
	}
	c, secret := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(c, cheminEcheances)
	pageContient(t, corps, []string{"Dépassées", "Debian 11", "Camille", "www.<wbr>example.<wbr>org", ">5 j<", "contrat 42", "15/02/2027", "nas.<wbr>pem", "1 échéance à plus d"}, []string{"Plus tard", "loin.pem", ">40 j<", "incomplète"})
	_, corps, _ = b.get(c, cheminEcheances+"?genre=garantie")
	pageContient(t, corps, []string{"contrat 42"}, []string{"Camille", "Debian 11"})

	voir := func(corps string) {
		t.Helper()
		pageContient(t, corps, []string{"décembre 2026", "nas1 · vzdump", "1 h", "SMART annonce une panne", "contrat 42", "machine"}, []string{"Camille", "incomplète"})
	}
	_, corps, _ = b.get(c, cheminRapportParc)
	voir(corps)
	pageContient(t, corps, []string{"Mois en cours"}, []string{"Mois fini"})

	// Le 1er janvier : figé une heure après la fin du mois, une seule fois.
	b.h.avancer(time.Date(2026, 12, 31, 22, 30, 0, 0, time.UTC).Sub(b.h.maintenant()))
	mesurer()
	b.h.avancer(20 * time.Minute)
	b.c.tourRapportParc(ctx, b.h.maintenant())
	if _, trouve, _ := b.c.lireRapportParc(ctx, "2026-12"); trouve {
		t.Fatal("écrit avant la fin du mois")
	}
	b.h.avancer(20 * time.Minute) // 0 h 10, heure de Paris : le mois en cours n'a encore aucune heure entière
	suivi, lectures := suivreLectures(ctx)
	if b.c.calculerRapportParc(suivi, "2027-01", b.h.maintenant()); lectures.ratee.Load() {
		t.Error("premières minutes du mois : dit incomplet")
	}
	b.h.avancer(160 * time.Minute)
	// Une lecture de la base ratée : rien n'est figé.
	b.executer(t, `ALTER TABLE maintenances RENAME TO cachee`)
	b.c.tourRapportParc(ctx, b.h.maintenant())
	b.executer(t, `ALTER TABLE cachee RENAME TO maintenances`)
	if _, trouve, _ := b.c.lireRapportParc(ctx, "2026-12"); trouve {
		t.Fatal("rapport figé malgré une lecture ratée")
	}
	b.c.rapportParcEssai = time.Time{}
	b.c.tourRapportParc(ctx, b.h.maintenant())
	r, trouve, err := b.c.lireRapportParc(ctx, "2026-12")
	if !trouve || err != nil || !r.Fini || r.Alertes != 2 || r.Critiques != 1 || r.Machines != 2 || r.Arret != 3600 || len(r.Disques) != 1 || len(r.Securite) != 1 || r.NbTaches != 1 {
		t.Fatalf("rapport figé : %v %v %+v", trouve, err, r)
	}
	b.executer(t, `DELETE FROM alertes`)
	b.c.rapportParcMois = ""
	b.c.rapportParcEssai = time.Time{}
	b.c.tourRapportParc(ctx, b.h.maintenant())
	c = b.connecter("admin", mdpAdmin, secret)
	_, corps, _ = b.get(c, cheminRapportParc+"?mois=2026-12")
	voir(corps)
	pageContient(t, corps, []string{"Mois fini"}, nil)
	_, corps, _ = b.get(c, cheminRapportParc)
	pageContient(t, corps, []string{"janvier 2027", "décembre 2026"}, nil)
	_, corps, _ = b.get(c, cheminRapportParc+"?mois="+url.QueryEscape("2020-01"))
	pageContient(t, corps, []string{"Pas de rapport pour ce mois"}, nil)
}
