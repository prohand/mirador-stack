// SPDX-License-Identifier: GPL-3.0-or-later

package webtrafic

import (
	"testing"
	"time"
)

// Revue du 16/12, SPEC § 230.3 : acquittement par identité. File pleine
// (maxFinies) ; une heure finit pendant l'envoi et pousse la plus vieille
// dehors : après l'accusé de réception, la nouvelle heure reste en file.
func TestHeuresRecuesParIdentite(t *testing.T) {
	debut := time.Unix(1_765_000_800, 0) // heure ronde
	c, h := classementsTest(debut)
	o := &Options{}
	heure := func(i int) {
		h.t = debut.Add(time.Duration(i)*time.Hour + time.Minute)
		c.Ajouter(requeteTest("a.example.org", "/", "192.0.2.10", "curl/8.0", 200, 0.01), "a.example.org", "nginx", o)
	}
	for i := 0; i <= maxFinies; i++ {
		heure(i)
	}
	envoyees := c.Finies(false) // les 24 heures finies
	if len(envoyees) != maxFinies {
		t.Fatalf("%d heures en file", len(envoyees))
	}
	heure(maxFinies + 1) // une heure de plus finit pendant l'envoi
	c.Recues(envoyees)
	reste := c.Finies(false)
	if len(reste) != 1 || reste[0].Heure != debut.Add(time.Duration(maxFinies)*time.Hour).Unix() {
		t.Fatalf("après l'accusé : %d heure(s) %+v (attendu la seule heure nouvelle)", len(reste), reste)
	}
	// Accusé d'un envoi déjà oublié : rien d'autre n'est retiré.
	c.Recues(envoyees[:1])
	if len(c.Finies(false)) != 1 {
		t.Error("un autre envoi retiré")
	}
}
