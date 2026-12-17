// SPDX-License-Identifier: GPL-3.0-or-later

package netflow

import (
	"fmt"
	"testing"
	"time"

	"mirador-stack/internal/protocole"
)

// Revue du 16/12, SPEC § 230.3 : un paquet dont l'heure a été lue juste
// avant la clôture de sa minute (ou une horloge qui recule) ne rouvre pas
// la minute close : sinon un second résumé de même début remplaçait le
// premier sur le serveur.
func TestMinuteCloseGardee(t *testing.T) {
	var a Agregat
	f := []Flux{{Src: ip("192.168.1.20"), Dst: ip("1.1.1.1"), Octets: 10, Proto: 17, PortDst: 53}}
	a.Ajouter("fw", f, t0)
	premiere := a.Clore(t0.Add(time.Minute))
	if len(premiere) != 1 || premiere[0].Debut != minute(t0) {
		t.Fatalf("première minute : %+v", premiere)
	}
	a.Ajouter("fw", f, t0.Add(20*time.Second)) // heure lue avant la clôture
	suite := a.Clore(t0.Add(2 * time.Minute))
	if len(suite) != 1 || suite[0].Debut != minute(t0)+protocole.DureeFenetreTrafic {
		t.Fatalf("minute close rouverte : %+v", suite)
	}
	// Revue du 17/12 : une horloge qui recule de plus d'une minute ne va
	// plus dans la minute qui suit la dernière close (tout le trafic du
	// recul s'y ajoutait) : le compte repart de l'heure du paquet (voir
	// TestHorlogeQuiRecule). La plus récente minute close (t0 + 1 min)
	// n'est jamais rouverte.
	a.Ajouter("fw", f, t0.Add(-time.Hour))
	if r := a.Clore(t0.Add(-time.Hour + time.Minute)); len(r) != 1 || r[0].Debut != minute(t0.Add(-time.Hour)) {
		t.Fatalf("horloge qui recule : %+v", r)
	}
	a.Ajouter("fw", f, t0.Add(time.Minute+30*time.Second)) // heure revenue : minute close
	if r := a.Clore(t0.Add(3 * time.Minute)); len(r) != 1 || r[0].Debut != minute(t0)+2*protocole.DureeFenetreTrafic {
		t.Fatalf("minute close rouverte après le recul : %+v", r)
	}
	// Marche normale ensuite : minute de l'heure du paquet.
	a.Ajouter("fw", f, t0.Add(5*time.Minute))
	if r := a.Clore(t0.Add(6 * time.Minute)); len(r) != 1 || r[0].Debut != minute(t0.Add(5*time.Minute)) {
		t.Fatalf("minute suivante : %+v", r)
	}
}

// Revue du 16/12, SPEC § 230.3 : file de 10 résumés PAR exportateur
// (bornée), et le résumé en cours d'envoi n'est jamais jeté.
func TestFileParExportateurs(t *testing.T) {
	resume := func(i int) protocole.TraficResume {
		return protocole.TraficResume{Debut: int64(i) * 60, Duree: 60, Exportateur: fmt.Sprint("fw", i%3)}
	}
	e := &Expediteur{Exportateurs: 3}
	for i := range 3*MaxFile + 2 {
		e.Ajouter(resume(i))
	}
	if e.EnFile() != 3*MaxFile || e.Perdus.Load() != 2 {
		t.Errorf("3 exportateurs : %d en file, %d perdus (attendu %d, 2)", e.EnFile(), e.Perdus.Load(), 3*MaxFile)
	}
	// Bornée : MaxFile × (exportateurs au plus de la configuration).
	trop := &Expediteur{Exportateurs: 1000}
	if n := trop.tailleFile(); n != MaxFile*maxExportateurs {
		t.Errorf("file de %d résumés pour 1000 exportateurs", n)
	}
	// Résumé en cours d'envoi : gardé quand la file déborde.
	e2 := &Expediteur{}
	for i := range MaxFile {
		e2.Ajouter(resume(i))
	}
	r, ok := e2.premier()
	if !ok || r.Debut != 0 {
		t.Fatal("premier")
	}
	e2.Ajouter(resume(100)) // pendant l'envoi
	e2.retirer(r)           // envoyé
	if e2.EnFile() != MaxFile-1 || e2.Perdus.Load() != 1 {
		t.Fatalf("après l'envoi : %d en file, %d perdus", e2.EnFile(), e2.Perdus.Load())
	}
	if p, _ := e2.premier(); p.Debut != 2*60 {
		t.Errorf("le plus ancien hors envoi aurait dû être jeté : premier %+v", p)
	}
}
