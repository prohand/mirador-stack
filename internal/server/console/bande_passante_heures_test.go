// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/flotte"
)

// Compteur qui repart de zéro au pas kReset (redémarrage de la machine).
func compteurRemisAZero(bps float64, kReset int) func(int) float64 {
	return func(k int) float64 {
		if k >= kReset {
			k -= kReset
		}
		return float64(k) * bps / 8 * 30
	}
}

// bancPrecalculBP : parc simulé (25 h de relevés jusqu'à 12:37), plus une
// machine « reboot » dont le compteur repart de zéro à 06:14 (juste avant
// un point de la sous-requête de 15 min : la lecture directe perd ~14 min).
func bancPrecalculBP(t *testing.T) (*banc, map[string]flotte.InfoMachine) {
	t.Helper()
	b := nouveauBanc(t)
	b.h.avancer(37 * time.Minute) // 12:37 : une heure en cours entamée
	// Relevés depuis 11:37 la veille : 06:14 = 18 h 37 min plus tard = pas 2 234.
	reboot := []string{"__name__", "node_network_receive_bytes_total", "instance", "reboot", "device", "eth0"}
	parcBP(t, b, serieTest{reboot, compteurRemisAZero(8e6, 2234)})
	ms, err := b.c.machines(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	fiches := map[string]flotte.InfoMachine{}
	for _, m := range ms {
		fiches[m.Nom] = m
	}
	return b, fiches
}

// remplirBP : calcule toutes les heures manquantes (comme la tâche de fond).
func remplirBP(t *testing.T, b *banc, at time.Time) int {
	t.Helper()
	n := 0
	for {
		fait, _, err := b.c.precalculerHeureBP(context.Background(), at)
		if err != nil {
			t.Fatal(err)
		}
		if !fait {
			return n
		}
		n++
	}
}

// comparerBP : mêmes classements (noms, ordre), volumes à tol près (relatif).
func comparerBP(t *testing.T, quoi string, a, b *mesuresBP, tol float64) {
	t.Helper()
	listes := []struct {
		nom  string
		x, y []conso
	}{{"machines", a.Machines, b.Machines}, {"invités", a.Invites, b.Invites}, {"UniFi", a.Unifi, b.Unifi}, {"Docker", a.Docker, b.Docker}}
	ecart := 0.0 // plus grand écart relatif
	defer func() { t.Logf("%s : plus grand écart %.4f %%", quoi, 100*ecart) }()
	for _, l := range listes {
		if len(l.x) != len(l.y) {
			t.Errorf("%s, %s : %d lignes contre %d", quoi, l.nom, len(l.x), len(l.y))
			continue
		}
		for i := range l.x {
			x, y := l.x[i], l.y[i]
			if x.Nom != y.Nom || x.Detail != y.Detail || x.Lien != y.Lien || x.Courbe != y.Courbe {
				t.Errorf("%s, %s, ligne %d : %+v contre %+v", quoi, l.nom, i, x, y)
			}
			for _, v := range [][2]float64{{x.Recu, y.Recu}, {x.Envoye, y.Envoye}} {
				d := math.Abs(v[0] - v[1])
				ecart = math.Max(ecart, d/math.Max(math.Abs(v[0]), 1))
				if d > tol*math.Max(math.Abs(v[0]), 1) {
					t.Errorf("%s, %s, %s : %.0f contre %.0f (écart %.3f %%)", quoi, l.nom, x.Nom, v[0], v[1], 100*d/v[0])
				}
			}
		}
	}
	if strings.Join(a.DockerSansReseau, ",") != strings.Join(b.DockerSansReseau, ",") {
		t.Errorf("%s : Docker sans réseau %v contre %v", quoi, a.DockerSansReseau, b.DockerSansReseau)
	}
}

// sansReboot : sans la machine au compteur remis à zéro (mieux comptée
// par le précalcul que par la lecture directe : comparée à part).
func sansReboot(m *mesuresBP) *mesuresBP {
	x := *m
	x.Machines = nil
	for _, c := range m.Machines {
		if c.Nom != "reboot" {
			x.Machines = append(x.Machines, c)
		}
	}
	return &x
}

func trouverBP(l []conso, nom string) conso {
	for _, x := range l {
		if x.Nom == nom {
			return x
		}
	}
	return conso{}
}

func periodeBPDe(cle string) periodeBP {
	for _, p := range periodesBP {
		if p.Cle == cle {
			return p
		}
	}
	panic(cle)
}

// Même classement que la lecture directe (requête sur toute la période),
// aux remises à zéro de compteur près, désormais mieux comptées.
func TestPrecalculBPMemesResultats(t *testing.T) {
	b, fiches := bancPrecalculBP(t)
	ctx, at := context.Background(), b.h.maintenant()
	// 7 jours : 168 heures (la plupart sans relevés, gardées vides).
	if n := remplirBP(t, b, at); n != 168 {
		t.Fatalf("remplissage : %d heures (168 attendues)", n)
	}
	if e := b.c.EtatBandePassante(); e.Heures != 168 || e.Elements == 0 || e.Octets <= 0 {
		t.Errorf("état : %+v", e)
	}
	for _, cle := range []string{"24h", "7j"} {
		p := periodeBPDe(cle)
		direct := b.c.lireMesuresBP(ctx, p, at, fiches, false)
		pre := b.c.lireMesuresBP(ctx, p, at, fiches, true)
		if direct.Erreur != "" || pre.Erreur != "" {
			t.Fatalf("%s : erreurs %q / %q", cle, direct.Erreur, pre.Erreur)
		}
		if pre.Calcul != 0 {
			t.Errorf("%s : %d heures en calcul (0 attendue)", cle, pre.Calcul)
		}
		if len(pre.Machines) < 8 || len(pre.Invites) != 2 || len(pre.Unifi) != 1 || len(pre.Docker) != 1 {
			t.Fatalf("%s : classements incomplets %+v", cle, pre)
		}
		// Mesuré : écart < 0,0001 % (stockage des heures en float32) ;
		// « reboot » à part : comparée plus bas.
		comparerBP(t, cle, sansReboot(direct), sansReboot(pre), 1e-5)
	}
	// Remise à zéro (24 h) : vrai volume = 24 h à 1 Mo/s moins un pas de
	// 30 s ; la lecture directe (un point par 15 min) en perd ~14 min.
	p := periodeBPDe("24h")
	vrai := 1e6*86400 - 1e6*30
	pre := trouverBP(b.c.lireMesuresBP(ctx, p, at, fiches, true).Machines, "reboot").Recu
	direct := trouverBP(b.c.lireMesuresBP(ctx, p, at, fiches, false).Machines, "reboot").Recu
	t.Logf("remise à zéro : précalcul %.4f %%, lecture directe %.4f %% du vrai volume", 100*(pre-vrai)/vrai, 100*(direct-vrai)/vrai)
	if math.Abs(pre-vrai)/vrai > 0.001 {
		t.Errorf("remise à zéro, précalcul : %.0f (vrai %.0f, écart %.2f %%)", pre, vrai, 100*(pre-vrai)/vrai)
	}
	if (vrai-direct)/vrai < 0.005 {
		t.Errorf("remise à zéro, lecture directe : %.0f (vrai %.0f) : perte de ~14 min attendue", direct, vrai)
	}
}

// Heures pas encore calculées (remplissage en cours, calcul en retard) :
// lues directement, le résultat reste le même, et la page le dit.
func TestPrecalculBPHeuresManquantes(t *testing.T) {
	b, fiches := bancPrecalculBP(t)
	ctx, at := context.Background(), b.h.maintenant()
	p := periodeBPDe("24h")
	direct := b.c.lireMesuresBP(ctx, p, at, fiches, false)
	// Rien de calculé : les 24 heures sont lues directement.
	rien := b.c.lireMesuresBP(ctx, p, at, fiches, true)
	if rien.Calcul != 24 {
		t.Errorf("rien de calculé : %d heures en calcul (24 attendues)", rien.Calcul)
	}
	comparerBP(t, "rien de calculé", direct, rien, 1e-5)
	// Tout calculé, puis trois heures oubliées : une au milieu (trou) et
	// les deux dernières (lues avec l'heure en cours).
	remplirBP(t, b, at)
	h := debutHeure(at)
	b.c.heuresBP.mu.Lock()
	for _, x := range []int64{h - 10*3600, h - 2*3600, h - 3600} {
		delete(b.c.heuresBP.heures, x)
	}
	b.c.heuresBP.mu.Unlock()
	trous := b.c.lireMesuresBP(ctx, p, at, fiches, true)
	if trous.Calcul != 3 {
		t.Errorf("trois heures oubliées : %d en calcul", trous.Calcul)
	}
	comparerBP(t, "heures manquantes", sansReboot(direct), sansReboot(trous), 1e-5)
	// Deux trous séparés : lus d'un seul bloc (heures calculées au milieu
	// laissées de côté), sans compter deux fois.
	b.c.heuresBP.mu.Lock()
	delete(b.c.heuresBP.heures, h-20*3600)
	b.c.heuresBP.mu.Unlock()
	deux := b.c.lireMesuresBP(ctx, p, at, fiches, true)
	if deux.Calcul != 4 {
		t.Errorf("quatre heures oubliées : %d en calcul", deux.Calcul)
	}
	comparerBP(t, "deux trous", sansReboot(direct), sansReboot(deux), 1e-5)
	// Retard normal (dernière heure pas encore calculée, < 10 min après
	// sa fin) : pas signalé.
	remplirBP(t, b, at)
	b.c.heuresBP.mu.Lock()
	delete(b.c.heuresBP.heures, h-3600)
	b.c.heuresBP.mu.Unlock()
	if m := b.c.lireMesuresBP(ctx, p, time.Unix(h+5*60, 0), fiches, true); m.Calcul != 0 {
		t.Errorf("retard normal : %d heure(s) signalée(s)", m.Calcul)
	}
}

// Page : « calcul en cours » tant que des heures manquent, plus rien
// ensuite ; mêmes chiffres.
func TestPrecalculBPPage(t *testing.T) {
	b, _ := bancPrecalculBP(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	code, corps, _ := b.get(cl, "/bandwidth?periode=24h")
	if code != http.StatusOK || !strings.Contains(corps, "calcul en cours : 24 heures") {
		t.Error("« calcul en cours : 24 heures » absent")
	}
	remplirBP(t, b, b.h.maintenant())
	b.c.cacheBP = cacheBP{}
	_, corps, _ = b.get(cl, "/bandwidth?periode=24h")
	if strings.Contains(corps, "calcul en cours") {
		t.Error("« calcul en cours » affiché alors que tout est calculé")
	}
	// Un onglet par source (SPEC § 260) ; 24 h : volume (10 Mbit/s pendant 24 h = 108 Go).
	for vue, att := range map[string][]string{
		"":       {`<a href="/machines/nas">nas</a>`, "100,6 Go", `periode=24h#r-reseau">Courbe ›</a>`},
		"vm":     {`<a href="/machines/jellyfin">jellyfin</a>`, "VM 101 · pve1", "LXC 202"},
		"lan":    {"iphone-lea", "Wi-Fi · ap-salon"},
		"docker": {`<a href="/containers/web1/nginx">nginx</a>`, "web1 · site"},
	} {
		_, corps, _ = b.get(cl, "/bandwidth?periode=24h&vue="+vue)
		for _, attendu := range att {
			if !strings.Contains(corps, attendu) {
				t.Errorf("page précalculée (%s) : %q absent", vue, attendu)
			}
		}
	}
}

// Tâche de fond : la plus récente d'abord, 2 min après la fin de l'heure,
// purge au-delà de 8 jours, arrêt propre.
func TestPrecalculBPOrdreEtPurge(t *testing.T) {
	b, _ := bancPrecalculBP(t)
	ctx := context.Background()
	h := debutHeure(b.h.maintenant()) // 12:00
	// 13:01 : l'heure 12:00 n'est pas encore finie depuis 2 min : 11:00 d'abord.
	if fait, _, err := b.c.precalculerHeureBP(ctx, time.Unix(h+3600+60, 0)); !fait || err != nil {
		t.Fatal(fait, err)
	}
	if !b.c.heuresBP.present(h-3600) || b.c.heuresBP.present(h) {
		t.Error("13:01 : 11:00 attendue, pas 12:00")
	}
	// 13:02 : 12:00 calculée.
	b.c.precalculerHeureBP(ctx, time.Unix(h+3600+120, 0))
	if !b.c.heuresBP.present(h) {
		t.Error("13:02 : 12:00 attendue")
	}
	remplirBP(t, b, time.Unix(h+3600+120, 0))
	avant := b.c.EtatBandePassante()
	// Neuf jours plus tard : tout ce qui a plus de 8 jours est oublié, le
	// dictionnaire est refait.
	plusTard := time.Unix(h+9*24*3600+600, 0)
	if _, _, err := b.c.precalculerHeureBP(ctx, plusTard); err != nil {
		t.Fatal(err)
	}
	limite := debutHeure(plusTard) - heuresGardeesBP*3600
	b.c.heuresBP.mu.RLock()
	for x := range b.c.heuresBP.heures {
		if x < limite {
			t.Errorf("heure %d gardée (limite %d)", x, limite)
		}
	}
	b.c.heuresBP.mu.RUnlock()
	if e := b.c.EtatBandePassante(); e.Elements >= avant.Elements || e.Heures > heuresGardeesBP {
		t.Errorf("purge : %+v (avant %+v)", e, avant)
	}
	// Arrêt : la boucle rend la main.
	ctx2, arret := context.WithCancel(ctx)
	fin := make(chan struct{})
	go func() { b.c.BoucleBandePassante(ctx2); close(fin) }()
	arret()
	select {
	case <-fin:
	case <-time.After(5 * time.Second):
		t.Fatal("la boucle ne s'arrête pas")
	}
}

// Mémoire bornée et machines renommées.
func TestHeuresBPDictionnaire(t *testing.T) {
	var hb heuresBP
	// Machine renommée après le calcul : comptée sous son nom actuel.
	hb.enregistrer(3600, map[serieBP]volumeBP{{Genre: genreMachineBP, Instance: "ancien"}: {Recu: 10, Envoye: 1}})
	hb.enregistrer(7200, map[serieBP]volumeBP{{Genre: genreMachineBP, Instance: "nouveau"}: {Recu: 5}})
	v := nouveauxVolumesBP()
	hb.ajouterA(v, []int64{3600, 7200}, []float64{0.5, 1}, map[string]string{"ancien": "nouveau"})
	if x := v.vol[serieBP{Genre: genreMachineBP, Instance: "nouveau"}]; x == nil || x.Recu != 10 || x.Envoye != 0.5 || len(v.vol) != 1 {
		t.Errorf("renommage, prorata : %+v", v.vol)
	}
	// Dictionnaire plein : les nouveaux éléments sont écartés (comptés).
	trop := map[serieBP]volumeBP{}
	for i := 0; i < seriesMaxBP+10; i++ {
		trop[serieBP{Genre: genreDockerBP, Instance: "ci", Cle: fmt.Sprintf("job-%d", i)}] = volumeBP{Recu: 1}
	}
	hb.enregistrer(10800, trop)
	if e := hb.etat(); e.Elements != seriesMaxBP || hb.ecartes != 12 {
		t.Errorf("plafond : %d éléments, %d écartés", e.Elements, hb.ecartes)
	}
	// Purge : le dictionnaire ne garde que ce qui sert encore.
	hb.purger(7200)
	if e := hb.etat(); e.Heures != 2 || e.Elements != seriesMaxBP-1 {
		t.Errorf("après purge : %+v", e)
	}
	hb.purger(10800)
	if e := hb.etat(); e.Heures != 1 || e.Elements != seriesMaxBP-2 {
		t.Errorf("après purge : %+v", e)
	}
}

// fenetreBP : tous les points jusqu'à 2 h, sous-requête au-delà.
func TestFenetreBP(t *testing.T) {
	for d, attendu := range map[int64]string{37 * 60: "2220s", 7200: "7200s", 3 * 3600: "10800s:15m", 25 * 3600: "90000s:15m", 100 * 3600: "360000s:1h"} {
		if x := fenetreBP(d); x != attendu {
			t.Errorf("fenetreBP(%d) = %s (attendu %s)", d, x, attendu)
		}
	}
	if debutHeure(time.Unix(7199, 0)) != 3600 || debutHeure(time.Unix(7200, 0)) != 7200 {
		t.Error("debutHeure")
	}
}
