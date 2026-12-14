// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/direct"
)

// Direct (SPEC § 97), côté serveur : une page qui s'abonne réveille l'agent
// en attente ; la réponse donne les secondes ; les relevés sont acceptés
// pendant la demande, refusés (« 0 ») sinon ; un relevé invalide est refusé.
func TestDirectServeur(t *testing.T) {
	b := nouveauBanc(t)
	hub := direct.Nouveau()
	b.f.opt.Direct = hub
	token, _ := TokenManuel(ctx, b.db, "pc", "admin", t0)
	id, _ := IDMachine(ctx, b.db, "pc")
	releve := []byte(`{"t":1,"cpu":12.5,"coeurs":4,"charge":0.5,"mem_utilisee":1,"mem_totale":2,"net_recu":0,"net_envoye":0,"disque_lu":0,"disque_ecrit":0}`)
	// Sans page : relevé ignoré, l'agent s'arrête.
	if w := b.requete(http.MethodPost, protocole.CheminDirect, token, releve, ""); w.Code != http.StatusNoContent || w.Header().Get(protocole.EnteteDirect) != "0" {
		t.Fatalf("sans demande : %d %q", w.Code, w.Header().Get(protocole.EnteteDirect))
	}
	w := b.requete(http.MethodGet, protocole.CheminConfig, token, nil, "")
	etag := w.Header().Get("ETag")
	// Agent en attente ; une page s'abonne 200 ms après : réponse aussitôt.
	abonne := make(chan *direct.Abonne, 1)
	go func() { time.Sleep(200 * time.Millisecond); a, _, _ := hub.Abonner(id); abonne <- a }()
	debut := time.Now()
	w = b.requete(http.MethodGet, protocole.CheminConfig, token, nil, "", "If-None-Match", etag, protocole.EnteteAttendre, "3")
	if d := time.Since(debut); w.Code != http.StatusNotModified || d > 1500*time.Millisecond || w.Header().Get(protocole.EnteteDirect) == "" {
		t.Fatalf("réveil : %d après %v, direct %q", w.Code, d, w.Header().Get(protocole.EnteteDirect))
	}
	a := <-abonne // la page est abonnée (synchronisé : pas d'accès concurrent)
	// Direct demandé mais pas encore commencé : pas d'attente.
	debut = time.Now()
	_ = b.requete(http.MethodGet, protocole.CheminConfig, token, nil, "", "If-None-Match", etag, protocole.EnteteAttendre, "3")
	if time.Since(debut) > time.Second {
		t.Error("l'agent pas encore en direct a attendu")
	}
	// Relevé pendant la demande : transmis à la page.
	w = b.requete(http.MethodPost, protocole.CheminDirect, token, releve, "")
	if w.Code != http.StatusNoContent || w.Header().Get(protocole.EnteteDirect) == "0" {
		t.Fatalf("relevé : %d %q", w.Code, w.Header().Get(protocole.EnteteDirect))
	}
	if d := <-a.C; d.CPU != 12.5 {
		t.Errorf("relevé transmis : %+v", d)
	}
	// Agent déjà en direct : il attend normalement.
	debut = time.Now()
	_ = b.requete(http.MethodGet, protocole.CheminConfig, token, nil, "", "If-None-Match", etag, protocole.EnteteAttendre, "2",
		protocole.EnteteDirectActif, "1")
	if time.Since(debut) < 1900*time.Millisecond {
		t.Error("agent déjà en direct : réponse sans attente")
	}
	// Relevé invalide, trop gros, ou sans token.
	for _, c := range [][]byte{[]byte(`{"cpu":500}`), []byte(`{"inconnu":1}`), []byte(`{"cpu":1,"processus":[{"pid":1,"nom":"` + strings.Repeat("a", 9000) + `"}]}`)} {
		if w := b.requete(http.MethodPost, protocole.CheminDirect, token, c, ""); w.Code != http.StatusBadRequest {
			t.Errorf("relevé invalide accepté : %d", w.Code)
		}
	}
	if w := b.requete(http.MethodPost, protocole.CheminDirect, "", releve, ""); w.Code != http.StatusUnauthorized {
		t.Errorf("sans token : %d", w.Code)
	}
}

// Grand parc (SPEC § 141) : « Actualiser » une machine ne réveille qu'elle.
func TestSignalParMachine(t *testing.T) {
	a, b := attenteSignalMachine(9001), attenteSignalMachine(9002)
	DemanderActualisation(9002, time.Now())
	select {
	case <-a:
		t.Fatal("la machine 9001 réveillée pour 9002")
	default:
	}
	select {
	case <-b:
	default:
		t.Fatal("la machine 9002 pas réveillée")
	}
	DemanderVerification(9001, time.Now())
	select {
	case <-a:
	default:
		t.Fatal("vérification de 9001 : pas réveillée")
	}
}

// Mode « réseau seulement » (page Bande passante, demande du 30/11) : dit
// à l'agent dans la réponse à la configuration et à chaque relevé ; une
// page de la machine ouverte : plus rien (relevé complet) ; un ancien agent
// qui envoie quand même le relevé complet est accepté.
func TestDirectModeReseau(t *testing.T) {
	b := nouveauBanc(t)
	hub := direct.Nouveau()
	b.f.opt.Direct = hub
	token, _ := TokenManuel(ctx, b.db, "pc", "admin", t0)
	id, _ := IDMachine(ctx, b.db, "pc")
	complet := []byte(`{"t":1,"cpu":12.5,"coeurs":4,"charge":0.5,"mem_utilisee":1,"mem_totale":2,"net_recu":10,"net_envoye":1,"disque_lu":0,"disque_ecrit":0,"processus":[{"pid":1,"nom":"init","cpu":0,"mem":1}]}`)
	reseau := []byte(`{"t":2,"cpu":0,"coeurs":0,"charge":0,"mem_utilisee":0,"mem_totale":0,"net_recu":20,"net_envoye":2,"disque_lu":0,"disque_ecrit":0,"reseau":true}`)
	a, _ := hub.AbonnerReseau([]int64{id})
	w := b.requete(http.MethodGet, protocole.CheminConfig, token, nil, "")
	if w.Header().Get(protocole.EnteteDirect) == "" || w.Header().Get(protocole.EnteteDirectMode) != protocole.DirectModeReseau {
		t.Fatalf("configuration : direct %q, mode %q", w.Header().Get(protocole.EnteteDirect), w.Header().Get(protocole.EnteteDirectMode))
	}
	// Ancien agent : relevé complet, accepté (la page n'en lit que le réseau).
	w = b.requete(http.MethodPost, protocole.CheminDirect, token, complet, "")
	if w.Code != http.StatusNoContent || w.Header().Get(protocole.EnteteDirectMode) != protocole.DirectModeReseau {
		t.Errorf("relevé complet : %d %q", w.Code, w.Header().Get(protocole.EnteteDirectMode))
	}
	w = b.requete(http.MethodPost, protocole.CheminDirect, token, reseau, "")
	if d, _ := hub.Dernier(id); w.Code != http.StatusNoContent || !d.Reseau || d.NetRecu != 20 {
		t.Errorf("relevé réseau : %d %+v", w.Code, d)
	}
	// Une page de la machine s'ouvre : relevé complet (plus d'en-tête).
	p, _, _ := hub.Abonner(id)
	w = b.requete(http.MethodPost, protocole.CheminDirect, token, reseau, "")
	if w.Header().Get(protocole.EnteteDirectMode) != "" {
		t.Errorf("page de machine ouverte : mode %q", w.Header().Get(protocole.EnteteDirectMode))
	}
	if w = b.requete(http.MethodGet, protocole.CheminConfig, token, nil, ""); w.Header().Get(protocole.EnteteDirectMode) != "" {
		t.Error("configuration : le relevé complet doit gagner")
	}
	hub.Desabonner(p)
	hub.Desabonner(a)
}

// Trafic web en direct (SPEC § 219, lot 2) : mode « web » demandé ;
// lignes remises à l'heure du serveur ; trafic web refusé quand aucune
// page Trafic web ne regarde ; relevé trop gros ou invalide refusé.
func TestDirectModeWeb(t *testing.T) {
	b := nouveauBanc(t)
	hub := direct.Nouveau()
	b.f.opt.Direct = hub
	token, _ := TokenManuel(ctx, b.db, "pc", "admin", t0)
	id, _ := IDMachine(ctx, b.db, "pc")
	web := func(t int64, code int) []byte {
		return []byte(`{"t":` + strconv.FormatInt(t, 10) + `,"cpu":0,"coeurs":0,"charge":0,"mem_utilisee":0,"mem_totale":0,"net_recu":1,"net_envoye":1,"disque_lu":0,"disque_ecrit":0,"reseau":true,` +
			`"web":{"vues":1,"sites":[{"site":"a.example.org","serveur":"nginx","classes":[1,0,0,0,0,0],"envoye":10,"seaux":[1,0,0,0,0,0,0,0,0]}],` +
			`"lignes":[{"t":` + strconv.FormatInt(t-500, 10) + `,"site":"a.example.org","chemin":"/","code":` + strconv.Itoa(code) + `,"duree":0.01,"octets":10}]}}`)
	}
	// Une page de la machine seulement : trafic web non gardé.
	p, _, _ := hub.Abonner(id)
	if w := b.requete(http.MethodPost, protocole.CheminDirect, token, web(1000, 200), ""); w.Code != http.StatusNoContent || len(hub.WebDepuis(id, 0)) != 0 {
		t.Fatalf("sans page Trafic web : %d, %d gardé(s)", w.Code, len(hub.WebDepuis(id, 0)))
	}
	hub.Desabonner(p)
	a, _ := hub.AbonnerWeb([]int64{id})
	defer hub.Desabonner(a)
	w := b.requete(http.MethodGet, protocole.CheminConfig, token, nil, "")
	if w.Header().Get(protocole.EnteteDirectMode) != protocole.DirectModeWeb {
		t.Fatalf("configuration : mode %q", w.Header().Get(protocole.EnteteDirectMode))
	}
	if w = b.requete(http.MethodPost, protocole.CheminDirect, token, web(1000, 200), ""); w.Code != http.StatusNoContent {
		t.Fatalf("relevé web : %d %s", w.Code, w.Body)
	}
	pts := hub.WebDepuis(id, 0)
	if len(pts) != 1 || pts[0].Web.Vues != 1 {
		t.Fatalf("gardés : %+v", pts)
	}
	// Heure de l'agent 1 000 ms, ligne à 500 ms : 500 ms avant l'heure du serveur.
	if l := pts[0].Web.Lignes[0]; pts[0].T-l.T != 500 {
		t.Errorf("ligne : %d ms avant le relevé, attendu 500", pts[0].T-l.T)
	}
	if w = b.requete(http.MethodPost, protocole.CheminDirect, token, web(1000, 1200), ""); w.Code != http.StatusBadRequest {
		t.Errorf("code 1200 accepté : %d", w.Code)
	}
	gros := append([]byte(`{"t":1,"web":{"vues":0},"x":"`), []byte(strings.Repeat("a", protocole.TailleMaxDirectRequetes))...)
	gros = append(gros, []byte(`"}`)...)
	if w = b.requete(http.MethodPost, protocole.CheminDirect, token, gros, ""); w.Code != http.StatusBadRequest {
		t.Errorf("relevé de plus de 128 Kio accepté : %d", w.Code)
	}
}

// Page Requêtes (SPEC § 219.16) : mode « requetes » et filtre envoyés à
// l'agent ; deux pages aux filtres différents : pas de filtre (chaque page
// filtre de son côté) ; relevé de 200 lignes accepté.
func TestDirectModeRequetes(t *testing.T) {
	b := nouveauBanc(t)
	hub := direct.Nouveau()
	b.f.opt.Direct = hub
	token, _ := TokenManuel(ctx, b.db, "pc", "admin", t0)
	id, _ := IDMachine(ctx, b.db, "pc")
	a, _ := hub.AbonnerRequetes([]int64{id}, "codes=err")
	w := b.requete(http.MethodGet, protocole.CheminConfig, token, nil, "")
	if w.Header().Get(protocole.EnteteDirectMode) != "web,requetes" || w.Header().Get(protocole.EnteteDirectFiltre) != "codes=err" {
		t.Fatalf("configuration : mode %q, filtre %q", w.Header().Get(protocole.EnteteDirectMode), w.Header().Get(protocole.EnteteDirectFiltre))
	}
	var l strings.Builder
	for i := 0; i < protocole.DirectRequetesLignes; i++ {
		if i > 0 {
			l.WriteString(",")
		}
		l.WriteString(`{"t":1,"site":"a.example.org","chemin":"/` + strings.Repeat("x", 190) + `","code":500,"duree":0.01,"octets":10,"client":"2001:db8:1234:5678:9abc:def0:1234:5678","logiciel":"Firefox"}`)
	}
	releve := []byte(`{"t":1000,"reseau":true,"web":{"vues":300,"requetes":true,"filtre":"codes=err","retenues":250,"lignes":[` + l.String() + `]}}`)
	if len(releve) <= protocole.TailleMaxDirectWeb {
		t.Fatalf("relevé de test trop petit : %d", len(releve))
	}
	if w = b.requete(http.MethodPost, protocole.CheminDirect, token, releve, ""); w.Code != http.StatusNoContent || w.Header().Get(protocole.EnteteDirectFiltre) != "codes=err" {
		t.Fatalf("relevé de 200 lignes : %d %s", w.Code, w.Body)
	}
	if pts := hub.WebDepuis(id, 0); len(pts) != 1 || len(pts[0].Web.Lignes) != protocole.DirectRequetesLignes || pts[0].Web.Retenues != 250 {
		t.Fatalf("gardé : %+v", pts)
	}
	// Deuxième page, autre filtre : plus de filtre pour l'agent.
	a2, _ := hub.AbonnerRequetes([]int64{id}, "site=b.example.org")
	if w = b.requete(http.MethodGet, protocole.CheminConfig, token, nil, ""); w.Header().Get(protocole.EnteteDirectFiltre) != "" ||
		w.Header().Get(protocole.EnteteDirectMode) != "web,requetes" {
		t.Errorf("deux filtres : mode %q, filtre %q", w.Header().Get(protocole.EnteteDirectMode), w.Header().Get(protocole.EnteteDirectFiltre))
	}
	hub.Desabonner(a2)
	hub.Desabonner(a)
	// Plus de page : ni mode ni filtre.
	if w = b.requete(http.MethodGet, protocole.CheminConfig, token, nil, ""); w.Header().Get(protocole.EnteteDirectFiltre) != "" ||
		strings.Contains(w.Header().Get(protocole.EnteteDirectMode), "requetes") {
		t.Errorf("après la page : mode %q", w.Header().Get(protocole.EnteteDirectMode))
	}
}
