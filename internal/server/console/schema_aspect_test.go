// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/flotte"
)

// Couleur des VLAN choisie toute seule (SPEC § 254.1) : VLAN triés, rang
// modulo 6 ; VLAN inconnu ou absent : pas de couleur.
func TestPaletteVLAN(t *testing.T) {
	p := nouvellePalette(nil, []int{30, 10, 20, 10, 0, -4})
	for v, cl := range map[int]string{10: "vl0", 20: "vl1", 30: "vl2", 99: "", 0: ""} {
		if p.classe(v) != cl {
			t.Errorf("classe(%d) = %q, attendu %q", v, p.classe(v), cl)
		}
	}
	// Au-delà de 6 VLAN, les couleurs reviennent.
	p = nouvellePalette(nil, []int{1, 2, 3, 4, 5, 6, 7})
	if p.classe(7) != "vl0" || p.classe(6) != "vl5" {
		t.Errorf("palette de 7 VLAN : %q %q", p.classe(7), p.classe(6))
	}
	var nul *paletteVLAN
	if nul.classe(10) != "" {
		t.Error("palette absente : couleur inattendue")
	}
	p.noms[3] = "Maison"
	if p.libelle(3) != "VLAN 3 · Maison" || p.libelle(4) != "VLAN 4" {
		t.Errorf("libellés : %q %q", p.libelle(3), p.libelle(4))
	}
}

// Épaisseur du câble selon la vitesse (SPEC § 254.2).
func TestClasseVitesse(t *testing.T) {
	for mbps, cl := range map[float64]string{0: "", -1: "", 10: "v100", 100: "v100", 1000: "v1g", 2500: "v25g", 5000: "v25g", 10000: "v10g", 40000: "v10g"} {
		if classeVitesse(mbps) != cl {
			t.Errorf("classeVitesse(%v) = %q, attendu %q", mbps, classeVitesse(mbps), cl)
		}
	}
}

// Machine muette (SPEC § 254.3) : approuvée et sans nouvelles depuis plus
// de delaiMuette ; elle passe en alerte. Une machine en attente ne compte pas.
func TestNoterMuettes(t *testing.T) {
	t0 := time.Unix(1_800_000_000, 0)
	e := etatsAlertes{machines: map[string]int{}}
	e.noterMuettes([]flotte.InfoMachine{
		{Nom: "a", Statut: "approuvee", VuLe: t0.Add(-time.Minute).Unix()},
		{Nom: "b", Statut: "approuvee", VuLe: t0.Add(-time.Hour).Unix()},
		{Nom: "c", Statut: "en_attente", VuLe: t0.Add(-time.Hour).Unix()},
	}, t0)
	if e.muettes["a"] || !e.muettes["b"] || e.muettes["c"] || e.machines["b"] != 2 {
		t.Errorf("muettes : %v, états : %v", e.muettes, e.machines)
	}
}

// VLAN des câbles (SPEC § 254.7) : un câble prend le VLAN de son port
// d'accès ; un port tagué en fait un trunk ; un seul VLAN sans trunk :
// pas de couleur (rien à distinguer).
func TestNoterVLANs(t *testing.T) {
	sw := &appareilPhys{machine: "sw"}
	a, b := &appareilPhys{nom: "a"}, &appareilPhys{nom: "b"}
	construire := func(vlanA, vlanB, taguesB int) *physique {
		p := &physique{ports: map[string]map[string]*portReleve{"sw": {
			"1": {nom: "p1", vlan: vlanA},
			"2": {nom: "p2", vlan: vlanB, tagues: taguesB},
		}}}
		p.liens = []*lienPhys{{a: sw, portA: "p1", b: a}, {a: sw, portA: "p2", b: b}}
		p.noterVLANs()
		return p
	}
	// Deux VLAN d'accès : chaque câble a le sien.
	p := construire(10, 20, 0)
	if p.liens[0].vlan != 10 || p.liens[1].vlan != 20 || p.liens[1].trunk {
		t.Errorf("deux VLAN : %+v %+v", *p.liens[0], *p.liens[1])
	}
	if v, tr := p.vlansCables(); len(v) != 2 || tr {
		t.Errorf("vlansCables : %v %v", v, tr)
	}
	// Un seul VLAN : aucune couleur.
	p = construire(10, 10, 0)
	if p.liens[0].vlan != 0 || p.liens[1].vlan != 0 {
		t.Error("un seul VLAN : couleur inattendue")
	}
	// Un VLAN et un trunk : le trunk suffit à colorer.
	p = construire(10, 1, 3)
	if p.liens[0].vlan != 10 || !p.liens[1].trunk || p.liens[1].vlan != 0 {
		t.Errorf("trunk : %+v %+v", *p.liens[0], *p.liens[1])
	}
	if v, tr := p.vlansCables(); len(v) != 1 || !tr {
		t.Errorf("vlansCables avec trunk : %v %v", v, tr)
	}

	// Classe du câble : vitesse, VLAN ou trunk, muette ; pas de VLAN dans
	// l'onglet Débits.
	etats := etatsAlertes{palette: nouvellePalette(nil, []int{10}), muettes: map[string]bool{"x": true}}
	p.liens[0].vitesse = 1000
	if cl := classeCable(p.liens[0], &appareilPhys{}, etats, false); cl != "v1g vlan vl0" {
		t.Errorf("câble d'accès : %q", cl)
	}
	if cl := classeCable(p.liens[0], &appareilPhys{}, etats, true); cl != "v1g" {
		t.Errorf("câble dans Débits : %q", cl)
	}
	if cl := classeCable(p.liens[1], &appareilPhys{machine: "x"}, etats, false); cl != "trunk muette" {
		t.Errorf("trunk vers une machine muette : %q", cl)
	}
}

// Barres CPU et mémoire (SPEC § 254.5) : seuils 75 et 90 %, mesure
// inconnue absente.
func TestBarresCharge(t *testing.T) {
	if barres(0, 0, 200, chargeMachine{-1, -1}) != nil {
		t.Error("sans mesure : pas de barre")
	}
	b := barres(0, 50, 300, chargeMachine{cpu: 80, mem: 95})
	if len(b) != 2 || b[0].Lab != "CPU" || b[0].Classe != "haut" || b[1].Classe != "tres" || b[1].Pct != "95 %" {
		t.Fatalf("barres : %+v", b)
	}
	if b[0].BV <= 0 || b[0].BV > b[0].BL || b[1].BX <= b[0].BX {
		t.Errorf("places des barres : %+v", b)
	}
	if b := barres(0, 50, 300, chargeMachine{cpu: 12, mem: -1}); len(b) != 1 || b[0].Classe != "" {
		t.Errorf("CPU seul : %+v", b)
	}
	// Invité arrêté : rien ; en marche : mesure de l'hyperviseur.
	if ch := chargeInvite(&invite{cpu: 0.5, mem: 1, memMax: 4}, etatsAlertes{}); ch.cpu != -1 || ch.mem != -1 {
		t.Errorf("invité arrêté : %+v", ch)
	}
	if ch := chargeInvite(&invite{enMarche: true, cpu: 0.5, mem: 1, memMax: 4}, etatsAlertes{}); ch.cpu != 50 || ch.mem != 25 {
		t.Errorf("invité en marche : %+v", ch)
	}
}

// Puce avec point d'état et adresse IP en chasse fixe (SPEC § 254.4).
func TestPuceEtat(t *testing.T) {
	p := puceEtat(0, 0, 260, "nas-backup", "", "ko", "192.168.1.5", "muette", "")
	if p.Fin != "192.168.1.5" || !p.Mono || p.Point != "ko" || p.Classe != "muette" || !strings.Contains(p.Aide, "192.168.1.5") {
		t.Errorf("puce : %+v", p)
	}
	// Une fin donnée (port) passe avant l'adresse et n'est pas en chasse fixe.
	if p := puceEtat(0, 0, 260, "nas", "p2", "ok", "192.168.1.4", "", ""); p.Fin != "p2" || p.Mono {
		t.Errorf("puce avec port : %+v", p)
	}
}

// Panneau « Réseaux » (SPEC § 254.1) : une ligne par VLAN et le trunk,
// sous le dessin, qui grandit d'autant.
func TestPanneauReseaux(t *testing.T) {
	b := nouveauBanc(t)
	q := &req{r: httptest.NewRequest(http.MethodGet, "/network-map", nil), t: b.h.maintenant()}
	pal := nouvellePalette(nil, []int{10, 20})
	pal.noms[10], pal.prefixes[10] = "Maison", "192.168.1.0/24"
	d := &dessinSchema{L: 900, H: 400}
	ajouterPanneau(q, d, pal, []int{10, 20}, true)
	pa := d.Panneau
	if pa == nil || len(pa.Lignes) != 3 || pa.Lignes[0].Classe != "vl0" || pa.Lignes[2].Classe != "trunk" {
		t.Fatalf("panneau : %+v", pa)
	}
	if pa.Y < 400 || d.H < pa.Y+pa.H || pa.Lignes[0].Prefixe != "192.168.1.0/24" {
		t.Errorf("place du panneau : %+v, H = %v", pa, d.H)
	}
	// Le titre ne touche pas la première ligne.
	if pa.Lignes[0].CY < pa.Y+20 {
		t.Errorf("première ligne trop haute : %v (panneau à %v)", pa.Lignes[0].CY, pa.Y)
	}
	// Rien à montrer : pas de panneau.
	d = &dessinSchema{L: 900, H: 400}
	ajouterPanneau(q, d, pal, nil, false)
	if d.Panneau != nil || d.H != 400 {
		t.Error("panneau vide dessiné")
	}
}

// Vue physique avec VLAN, trunk, façade du switch et machine muette
// (SPEC § 254) : classes dans la page, pas de style en ligne.
func TestSchemaPhysiqueVLAN(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	b.machinesApprouvees(t, "sw-coeur", "sw-bureau", "pve1", "nas", "vps1")
	// pve1 muette depuis une heure.
	if _, err := b.c.db.Exec(`UPDATE machines SET vu_le = ? WHERE nom = 'pve1'`, b.h.maintenant().Add(-time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	s := func(nom, inst string, v ...string) []string {
		return append([]string{"__name__", nom, "instance", inst}, v...)
	}
	series := append(seriesPhysiqueTest(),
		// sw-coeur : port 2 trunk vers sw-bureau, port 3 (pve1) VLAN 10,
		// port 4 (switch non géré) VLAN 20 ; sw-bureau : port 7 (nas) VLAN 10.
		serieTest{s("mirador_topo_port_vlan", "sw-coeur", "ifIndex", "2", "vlan", "1"), constante(1)},
		serieTest{s("mirador_topo_port_tagues", "sw-coeur", "ifIndex", "2"), constante(3)},
		serieTest{s("mirador_topo_port_vlan", "sw-coeur", "ifIndex", "3", "vlan", "10"), constante(1)},
		serieTest{s("mirador_topo_port_vlan", "sw-coeur", "ifIndex", "4", "vlan", "20"), constante(1)},
		serieTest{s("mirador_topo_port_vlan", "sw-bureau", "ifIndex", "7", "vlan", "10"), constante(1)},
		serieTest{s("ifOperStatus", "sw-coeur", "ifIndex", "5"), constante(2)},
	)
	b.metriquesSimulees(t, series)

	code, corps, _ := b.get(cl, "/network-map?vue=physique")
	if code != http.StatusOK {
		t.Fatalf("vue physique : %d", code)
	}
	u := html.UnescapeString(corps)
	for _, attendu := range []string{
		`sr-panneau`, "RÉSEAUX", "VLAN 10", "VLAN 20", "trunk : plusieurs VLAN",
		` trunk"`, ` vlan vl`, // câbles
		`muette`,     // pve1 sans nouvelles
		`class="ip"`, // adresse en chasse fixe
	} {
		if !strings.Contains(u, attendu) {
			t.Errorf("vue physique : %q absent", attendu)
		}
	}
	if strings.Contains(corps, "style=") {
		t.Error("style en ligne dans la page (CSP)")
	}

	// Façade de sw-coeur dans le volet : trunk, accès coloré, port éteint,
	// port de la machine muette.
	_, corps, _ = b.get(cl, "/network-map?vue=physique&sel=m:sw-coeur")
	for _, attendu := range []string{`sr-facade`, `class="pt trunk"`, `class="pt vlan vl`, `class="pt eteint"`, `class="pt muette"`, "sr-cle-facade"} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("façade de sw-coeur : %q absent", attendu)
		}
	}
	// Onglet Débits : ni panneau ni façade.
	_, corps, _ = b.get(cl, "/network-map?vue=debits&sel=m:sw-coeur")
	if strings.Contains(corps, "sr-panneau") || strings.Contains(corps, "sr-facade") {
		t.Error("onglet Débits : panneau ou façade inattendu")
	}
}

// Vue logique : cadre teinté à la couleur du VLAN de l'IPAM, panneau, et
// l'export SVG garde les règles du panneau.
func TestSchemaLogiqueVLAN(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	b.machinesApprouvees(t, "pve1", "vps1")
	b.ipamDonnees(t)
	if _, err := b.db.Exec(`UPDATE ipam_reseaux SET vlan = 10`); err != nil {
		t.Fatal(err)
	}
	b.activerIpamTest(t, cl)
	_, corps, _ := b.get(cl, "/network-map?vue=logique")
	for _, attendu := range []string{`vl0`, `class="bande"`, "sr-panneau", "VLAN 10", "192.168.10.0/24"} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("vue logique : %q absent", attendu)
		}
	}
	if strings.Contains(corps, "style=") {
		t.Error("style en ligne dans la page (CSP)")
	}
	code, svg, _ := b.get(cl, "/network-map/export?"+url.Values{"vue": {"logique"}, "format": {"svg"}}.Encode())
	if code != http.StatusOK {
		t.Fatalf("export SVG : %d", code)
	}
	if !strings.Contains(svg, ".sr-panneau") || !strings.Contains(svg, "--vl0") {
		t.Error("export SVG : règles du panneau ou couleurs absentes")
	}
}
