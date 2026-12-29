// SPDX-License-Identifier: GPL-3.0-or-later

package direct

import (
	"testing"
	"time"

	"mirador-stack/internal/protocole"
)

// Demande posée par une page, prolongée par les relevés tant qu'elle
// regarde, arrêtée 30 s après son départ ; relevés gardés 5 min.
func TestHub(t *testing.T) {
	h := Nouveau()
	m := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	h.maintenant = func() time.Time { return m }
	if h.Reste(1) != 0 || h.Recevoir(1, protocole.Direct{}) != 0 {
		t.Fatal("relevé accepté sans demande")
	}
	sig := h.Signal(1)
	a, avant, ok := h.Abonner(1)
	if !ok || len(avant) != 0 || h.Reste(1) != 30 {
		t.Fatalf("abonnement : %v %d", ok, h.Reste(1))
	}
	select {
	case <-sig:
	default:
		t.Error("agent non réveillé")
	}
	m = m.Add(20 * time.Second)
	if r := h.Recevoir(1, protocole.Direct{CPU: 5}); r != 30 {
		t.Errorf("demande non prolongée : %d", r)
	}
	if d := <-a.C; d.CPU != 5 {
		t.Errorf("relevé non transmis : %+v", d)
	}
	h.Desabonner(a)
	m = m.Add(20 * time.Second)
	if r := h.Recevoir(1, protocole.Direct{}); r != 10 {
		t.Errorf("sans page : %d s restantes (10 attendues)", r)
	}
	m = m.Add(11 * time.Second)
	if h.Reste(1) != 0 || h.Recevoir(1, protocole.Direct{}) != 0 {
		t.Error("direct encore demandé 30 s après le départ de la page")
	}
	// Page lente : relevés perdus pour elle, jamais de blocage.
	b, avant, _ := h.Abonner(1)
	if len(avant) != 2 {
		t.Errorf("%d relevés déjà en mémoire (2 attendus)", len(avant))
	}
	for i := 0; i < Gardes+20; i++ {
		h.Recevoir(1, protocole.Direct{})
	}
	if _, avant, _ := h.Abonner(1); len(avant) != Gardes {
		t.Errorf("%d relevés gardés", len(avant))
	}
	h.Desabonner(b)
	h.Desabonner(b) // deux fois : sans effet
	if h.NbAbonnes() != 1 {
		t.Errorf("%d abonnés", h.NbAbonnes())
	}
}

// SPEC § 183 (retour du 10/12) : l'agent ne répond pas dans les 30 s qui
// suivent l'ouverture de la page (serveur redémarré : il redemande sa
// configuration jusqu'à 6 min plus tard). Tant que la page regarde, la
// demande reste posée : l'agent qui revient reçoit encore « direct », et ses
// relevés sont acceptés. Page partie : arrêt dans les 30 s, comme avant.
func TestHubAgentEnRetard(t *testing.T) {
	h := Nouveau()
	m := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	h.maintenant = func() time.Time { return m }
	a, _, _ := h.Abonner(1)
	m = m.Add(5 * time.Minute) // aucun relevé pendant 5 min
	if r := h.Reste(1); r != 30 {
		t.Fatalf("page toujours ouverte, agent en retard : %d s restantes (30 attendues)", r)
	}
	if r := h.Recevoir(1, protocole.Direct{CPU: 7}); r != 30 {
		t.Fatalf("relevé de l'agent revenu : %d", r)
	}
	if d := <-a.C; d.CPU != 7 {
		t.Errorf("relevé non transmis : %+v", d)
	}
	h.Desabonner(a)
	m = m.Add(31 * time.Second)
	if h.Reste(1) != 0 || h.Recevoir(1, protocole.Direct{}) != 0 {
		t.Error("direct encore demandé 30 s après le départ de la page")
	}
}

func TestHubMaxAbonnes(t *testing.T) {
	h := Nouveau()
	for i := 0; i < MaxAbonnes; i++ {
		if _, _, ok := h.Abonner(int64(i)); !ok {
			t.Fatal("refus trop tôt")
		}
	}
	if _, _, ok := h.Abonner(999); ok {
		t.Error("au-delà de MaxAbonnes : accepté")
	}
}

// Relecture du 21/11 : 10 min après la fin du direct, les relevés gardés
// sont rendus, même si l'agent attend encore sa configuration (sa machine
// reste connue pour pouvoir le réveiller).
func TestHubRendRelevesApresDirect(t *testing.T) {
	h := Nouveau()
	m := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	h.maintenant = func() time.Time { return m }
	a, _, _ := h.Abonner(1)
	for i := 0; i < 50; i++ {
		h.Recevoir(1, protocole.Direct{})
	}
	h.Desabonner(a)
	for i := 0; i < 30; i++ { // l'agent attend sa configuration chaque minute
		m = m.Add(time.Minute)
		h.Signal(1)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if e := h.machines[1]; e == nil || e.points != nil {
		t.Errorf("après 30 min : machine %v, relevés gardés %v", e != nil, e != nil && e.points != nil)
	}
}

// Page Bande passante en direct (demande du 30/11) : une place pour 20
// machines au plus, « réseau seulement » tant qu'aucune page de machine ne
// regarde (le relevé complet gagne), relevés partiels jamais envoyés à une
// page de machine ni dans son historique.
func TestHubReseau(t *testing.T) {
	h := Nouveau()
	if _, ok := h.AbonnerReseau(nil); ok {
		t.Error("liste vide acceptée")
	}
	trop := make([]int64, MaxMachinesReseau+1)
	for i := range trop {
		trop[i] = int64(i + 1)
	}
	if _, ok := h.AbonnerReseau(trop); ok {
		t.Error("21 machines acceptées")
	}
	a, ok := h.AbonnerReseau([]int64{1, 2, 2})
	if !ok || h.NbAbonnes() != 1 || h.Reste(1) == 0 || h.Reste(2) == 0 || h.Reste(3) != 0 {
		t.Fatalf("abonnement : %v, %d page(s)", ok, h.NbAbonnes())
	}
	if !h.Reseau(1) || !h.Reseau(2) || h.Reseau(3) {
		t.Error("réseau seulement attendu pour 1 et 2")
	}
	// Relevé partiel : gardé, lu par Dernier et Historique.
	h.Recevoir(1, protocole.Direct{T: 10, NetRecu: 100, NetEnvoye: 5, Reseau: true})
	if d, ok := h.Dernier(1); !ok || d.NetRecu != 100 {
		t.Errorf("dernier : %+v", d)
	}
	if hs := h.Historique(1, 0); len(hs) != 1 || hs[0] != [3]float64{10, 100, 5} {
		t.Errorf("historique : %v", hs)
	}
	if hs := h.Historique(1, 10); len(hs) != 0 {
		t.Errorf("historique après 10 : %v", hs)
	}
	// Une page de la machine 1 s'ouvre : relevé complet ; l'historique ne
	// lui donne pas le relevé partiel.
	p, avant, _ := h.Abonner(1)
	if h.Reseau(1) || !h.Reseau(2) || len(avant) != 0 || h.NbAbonnes() != 2 {
		t.Errorf("page de machine : réseau %v, %d relevés, %d pages", h.Reseau(1), len(avant), h.NbAbonnes())
	}
	h.Recevoir(1, protocole.Direct{T: 11, NetRecu: 1, Reseau: true})
	h.Recevoir(1, protocole.Direct{T: 12, CPU: 9})
	if d := <-p.C; d.CPU != 9 || len(p.C) != 0 {
		t.Errorf("page de machine : %+v (relevé complet seulement)", d)
	}
	h.Desabonner(p)
	if !h.Reseau(1) {
		t.Error("page de machine fermée : réseau seulement attendu")
	}
	h.Desabonner(a)
	h.Desabonner(a)
	if h.NbAbonnes() != 0 || h.Reseau(1) {
		t.Errorf("après départ : %d pages", h.NbAbonnes())
	}
	// La page Bande passante compte pour une page parmi les 50.
	for i := 0; i < MaxAbonnes-1; i++ {
		h.Abonner(int64(100 + i))
	}
	if _, ok := h.AbonnerReseau([]int64{1}); !ok {
		t.Error("50e page refusée")
	}
	if _, ok := h.AbonnerReseau([]int64{1}); ok {
		t.Error("51e page acceptée")
	}
}

// Page Trafic web (SPEC § 219, lot 2) : mode demandé à l'agent selon les
// pages ouvertes, trafic web gardé 2 min à part.
func TestHubWeb(t *testing.T) {
	h := Nouveau()
	m := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	h.maintenant = func() time.Time { return m }
	if h.Mode(1) != "" {
		t.Fatal("mode sans page")
	}
	w, ok := h.AbonnerWeb([]int64{1, 2})
	if !ok || h.Mode(1) != protocole.DirectModeWeb || h.Reseau(1) {
		t.Fatalf("page Trafic web : %v %q", ok, h.Mode(1))
	}
	bp, _ := h.AbonnerReseau([]int64{1})
	if h.Mode(1) != "reseau,web" || h.Mode(2) != protocole.DirectModeWeb {
		t.Errorf("avec Bande passante : %q %q", h.Mode(1), h.Mode(2))
	}
	p, _, _ := h.Abonner(1)
	if h.Mode(1) != "complet,web" {
		t.Errorf("avec la page de la machine : %q", h.Mode(1))
	}
	// Relevé avec trafic web : gardé à part, retiré du relevé de la page.
	h.Recevoir(1, protocole.Direct{T: 1000, CPU: 5, Web: &protocole.DirectWeb{Vues: 3}})
	if d := <-p.C; d.Web != nil || d.CPU != 5 {
		t.Errorf("page de machine : %+v", d)
	}
	if d, _ := h.Dernier(1); d.Web != nil {
		t.Error("trafic web gardé dans les relevés")
	}
	ligne := []protocole.DirectLigne{{Site: "a"}}
	for i := int64(2); i <= GardesWeb+10; i++ {
		h.Recevoir(1, protocole.Direct{T: i * 1000, Web: &protocole.DirectWeb{Vues: int(i), Lignes: ligne,
			Sites: []protocole.DirectWebSite{{Site: "a"}}, Clients: []protocole.DirectCompte{{Nom: "x", N: 1}}}})
	}
	pts := h.WebDepuis(1, 0)
	if len(pts) != GardesWeb || pts[len(pts)-1].Web.Vues != GardesWeb+10 || pts[0].T != 11000 {
		t.Fatalf("gardés : %d, premier %d", len(pts), pts[0].T)
	}
	// Détail (lignes, classements) : les DetailWeb derniers seulement ; les
	// compteurs des sites restent.
	for i, p := range pts {
		detail := p.Web.Lignes != nil || p.Web.Clients != nil
		if detail != (i >= len(pts)-DetailWeb) || len(p.Web.Sites) != 1 {
			t.Fatalf("relevé %d sur %d : détail %v, %d site(s)", i, len(pts), detail, len(p.Web.Sites))
		}
	}
	if n := len(h.WebDepuis(1, (GardesWeb+8)*1000)); n != 2 {
		t.Errorf("depuis : %d", n)
	}
	h.Desabonner(p)
	h.Desabonner(bp)
	if h.Mode(1) != protocole.DirectModeWeb {
		t.Errorf("après fermeture des autres pages : %q", h.Mode(1))
	}
	h.Desabonner(w)
	if h.Mode(1) != "" || h.NbAbonnes() != 0 {
		t.Errorf("tout fermé : %q, %d", h.Mode(1), h.NbAbonnes())
	}
	// Direct fini depuis plus de 10 min : relevés web rendus.
	m = m.Add(20 * time.Minute)
	h.Signal(3) // ménage
	if len(h.WebDepuis(1, 0)) != 0 {
		t.Error("trafic web gardé après le direct")
	}
}

// Page Requêtes (SPEC § 219.16) : mode « requetes » en plus de « web »,
// filtre commun des pages, une place par page.
func TestHubRequetes(t *testing.T) {
	h := Nouveau()
	w, _ := h.AbonnerWeb([]int64{1})
	if h.Mode(1) != protocole.DirectModeWeb || h.Filtre(1) != "" {
		t.Fatalf("page Trafic : mode %q, filtre %q", h.Mode(1), h.Filtre(1))
	}
	a, ok := h.AbonnerRequetes([]int64{1, 2}, "codes=err")
	if !ok || h.Mode(1) != "web,requetes" || h.Filtre(1) != "codes=err" || h.Filtre(2) != "codes=err" || h.NbAbonnes() != 2 {
		t.Fatalf("page Requêtes : mode %q, filtre %q, %d pages", h.Mode(1), h.Filtre(1), h.NbAbonnes())
	}
	b, _ := h.AbonnerRequetes([]int64{1}, "codes=err")
	if h.Filtre(1) != "codes=err" {
		t.Error("même filtre : perdu")
	}
	c, _ := h.AbonnerRequetes([]int64{1}, "")
	if h.Filtre(1) != "" || h.Filtre(2) != "codes=err" {
		t.Errorf("filtres différents : %q %q", h.Filtre(1), h.Filtre(2))
	}
	if p, _, _ := h.Abonner(1); h.Mode(1) != "complet,web,requetes" {
		t.Errorf("page de la machine en plus : %q", h.Mode(1))
	} else {
		h.Desabonner(p)
	}
	for _, x := range []*Abonne{a, b, c, w} {
		h.Desabonner(x)
	}
	if h.Mode(1) != "" || h.Filtre(1) != "" || h.NbAbonnes() != 0 {
		t.Errorf("après : mode %q, %d pages", h.Mode(1), h.NbAbonnes())
	}
}

// Page Conteneurs (SPEC § 526) : le mot s'ajoute à « reseau » ou « complet »
// (un ancien agent l'ignore) ; seul le dernier relevé des conteneurs est gardé.
func TestHubConteneurs(t *testing.T) {
	h := Nouveau()
	m := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	h.maintenant = func() time.Time { return m }
	a, ok := h.AbonnerConteneurs([]int64{1, 2})
	if !ok || h.Mode(1) != "reseau,conteneurs" {
		t.Fatalf("mode : %q", h.Mode(1))
	}
	if reseau, web := protocole.LireModeDirect(h.Mode(1)); !reseau || web || !protocole.LireModeConteneurs(h.Mode(1)) {
		t.Error("mode mal relu")
	}
	w, _ := h.AbonnerWeb([]int64{1})
	if h.Mode(1) != "web,conteneurs" {
		t.Errorf("avec Trafic web : %q", h.Mode(1))
	}
	p, _, _ := h.Abonner(1)
	if h.Mode(1) != "complet,web,conteneurs" {
		t.Errorf("avec la page de la machine : %q", h.Mode(1))
	}
	h.Desabonner(w)
	if h.Mode(1) != "complet,conteneurs" {
		t.Errorf("sans Trafic web : %q", h.Mode(1))
	}
	h.Recevoir(1, protocole.Direct{T: 1000, CPU: 5, Conteneurs: []protocole.ConteneurDirect{{Nom: "a", CPU: 3}}})
	if d := <-p.C; d.Conteneurs != nil || d.CPU != 5 {
		t.Errorf("page de la machine : %+v", d)
	}
	h.Recevoir(1, protocole.Direct{T: 2000, CPU: 5}) // agent trop ancien, ou rien à dire : le dernier reste
	if l, le := h.Conteneurs(1); len(l) != 1 || le != 1000 {
		t.Errorf("gardés : %+v à %d", l, le)
	}
	if l, _ := h.Conteneurs(9); l != nil {
		t.Error("machine inconnue")
	}
	h.Desabonner(p)
	h.Desabonner(a)
	if h.Mode(1) != "" || h.NbAbonnes() != 0 {
		t.Errorf("tout fermé : %q", h.Mode(1))
	}
	m = m.Add(20 * time.Minute)
	h.Signal(1)
	h.menageLe = time.Time{}
	h.Signal(1)
	if l, _ := h.Conteneurs(1); l != nil {
		t.Error("conteneurs gardés après le direct")
	}
}
