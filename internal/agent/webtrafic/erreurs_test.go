// SPDX-License-Identifier: GPL-3.0-or-later

package webtrafic

import (
	"strconv"
	"testing"
	"time"

	"mirador-stack/internal/protocole"
)

// Erreurs 5xx gardées pour le serveur (SPEC § 219.17) : rien tant que le
// serveur ne l'a pas demandé ; seulement les 5xx ; 200 par envoi, le
// reste compté ; adresse selon le réglage ; rien si le détail est coupé.
func TestErreurs5xx(t *testing.T) {
	l := Nouveau(Options{Adresses: AdressesMasquees})
	s := &source{id: "fichier:/var/log/nginx/access.log", serveur: "nginx", an: Analyseur{Serveur: "nginx"}}
	ligne := func(code int) string {
		return `198.51.100.7 - - [14/Dec/2026:12:00:00 +0000] "GET /api/x?token=abc HTTP/1.1" ` + strconv.Itoa(code) +
			` 120 "-" "Mozilla/5.0 (X11; Linux x86_64; rv:120.0) Gecko/20100101 Firefox/120.0"`
	}
	l.traiter(s, ligne(502), true)
	if e := l.Erreurs5xx(); len(e.Lignes) != 0 || e.Perdues != 0 {
		t.Fatalf("gardée sans demande du serveur : %+v", e)
	}
	l.GarderErreurs(true)
	l.traiter(s, ligne(502), true)
	l.traiter(s, ligne(404), true)
	l.traiter(s, ligne(200), true)
	e := l.Erreurs5xx()
	if len(e.Lignes) != 1 {
		t.Fatalf("5xx : %+v", e)
	}
	x := e.Lignes[0]
	if x.Code != 502 || x.Chemin != "/api/x" || x.Client != "198.51.100.x" || x.Logiciel != "Firefox" || x.Methode != "GET" || x.T <= 0 {
		t.Fatalf("ligne : %+v", x)
	}
	if err := e.Valider(); err != nil {
		t.Fatalf("refusée par le serveur : %v", err)
	}
	// Vidées à la lecture.
	if e := l.Erreurs5xx(); len(e.Lignes) != 0 {
		t.Fatalf("pas vidées : %d", len(e.Lignes))
	}
	// Borne : 200, le reste compté.
	for range protocole.ErreursWebLignes + 7 {
		l.traiter(s, ligne(503), true)
	}
	if e := l.Erreurs5xx(); len(e.Lignes) != protocole.ErreursWebLignes || e.Perdues != 7 {
		t.Fatalf("borne : %d lignes, %d perdues", len(e.Lignes), e.Perdues)
	}
	// Coupé par le serveur : ce qui attendait est oublié.
	l.traiter(s, ligne(500), true)
	l.GarderErreurs(false)
	l.traiter(s, ligne(500), true)
	if e := l.Erreurs5xx(); len(e.Lignes) != 0 || e.Perdues != 0 {
		t.Fatalf("après coupure : %+v", e)
	}
	// Détail coupé : jamais, même si le serveur le demande.
	l2 := Nouveau(Options{SansDetail: true})
	l2.GarderErreurs(true)
	l2.traiter(s, ligne(502), true)
	if e := l2.Erreurs5xx(); len(e.Lignes) != 0 {
		t.Fatalf("détail coupé : %+v", e)
	}
}

// BenchmarkErreurs5xx : coût d'une 5xx gardée (réglage coché) ; mémoire
// au plus : 200 lignes en attente.
func BenchmarkErreurs5xx(b *testing.B) {
	l := Nouveau(Options{})
	l.GarderErreurs(true)
	r := requeteTest("a.example.org", "/api/v2/commandes/12345/paiement?jeton=abc", "198.51.100.7", "Mozilla/5.0 Firefox/120.0", 502, 0.3)
	b.ReportAllocs()
	for b.Loop() {
		l.err.ajouter(r, &l.opt, time.Now())
		if len(l.err.lignes) == protocole.ErreursWebLignes {
			l.Erreurs5xx()
		}
	}
}
