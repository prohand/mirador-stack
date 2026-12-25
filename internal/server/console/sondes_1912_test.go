// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"math"
	"net/url"
	"strings"
	"testing"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/flotte"
	essais "mirador-stack/internal/sondes"
)

// seul : une valeur à un seul instant, il y a minutes min (points simulés
// toutes les 30 s sur 25 h ; le dernier, k = 3000, est « maintenant »).
func seul(minutes int, v float64) func(int) float64 {
	return func(k int) float64 {
		if k == 3000-2*minutes {
			return v
		}
		return math.NaN()
	}
}

// Retour du 19/12 (SPEC § 244) : sonde réglée à 10 min (point il y a
// 7 min : OK, pas « Pas encore d'essai ») ; collecteur arrêté (sans
// nouvelles) ; ancienne cible écartée ; raison la plus récente ; pause ;
// tuile « La plus lente ».
func TestSondesRetour1912(t *testing.T) {
	b := nouveauBanc(t)
	if _, err := b.c.db.Exec(`INSERT INTO machines(nom, statut, type, cree_le, vu_le) VALUES ('lan', 'approuvee', 'collecteur', 1, 1)`); err != nil {
		t.Fatal(err)
	}
	liste := []essais.Sonde{
		{Nom: "Lent", Type: essais.Ping, Cible: "192.168.1.5", Depuis: "lan", Intervalle: "10m"},
		{Nom: "Muet", Type: essais.Ping, Cible: "192.168.1.6", Depuis: "lan"},
		{Nom: "Site", Type: essais.HTTP, Cible: "http://nouveau/", Depuis: "lan"},
		{Nom: "Panne", Type: essais.HTTP, Cible: "http://panne/", Depuis: "lan"},
		{Nom: "Repos", Type: essais.TCP, Cible: "192.168.1.7:22", Depuis: "lan", Pause: true},
		{Nom: "Local", Type: essais.Ping, Cible: "192.168.1.8", Depuis: "lan"},
	}
	if err := flotte.EnregistrerSondes(t.Context(), b.c.db, liste, "test", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	e := func(nom, sonde, typ, cible string, extra ...string) []string {
		return append([]string{"__name__", nom, "instance", "lan", "job", "sondes", "sonde", sonde, "type", typ, "cible", cible}, extra...)
	}
	b.metriquesSimulees(t, []serieTest{
		{e("mirador_sonde_succes", "Lent", "ping", "192.168.1.5"), seul(7, 1)},
		{e("mirador_sonde_duree_secondes", "Lent", "ping", "192.168.1.5"), seul(7, 0.250)},
		{e("mirador_sonde_perte_ratio", "Lent", "ping", "192.168.1.5"), seul(7, 1.0/3)},
		{e("mirador_sonde_succes", "Muet", "ping", "192.168.1.6"), seul(30, 1)},
		{e("mirador_sonde_succes", "Site", "http", "http://ancien/"), seul(1, 0)},
		{e("mirador_sonde_succes", "Site", "http", "http://nouveau/"), seul(1, 1)},
		{e("mirador_sonde_duree_secondes", "Site", "http", "http://nouveau/"), seul(1, 0.012)},
		{e("mirador_sonde_succes", "Local", "ping", "192.168.1.8"), constante(1)},
		{e("mirador_sonde_duree_secondes", "Local", "ping", "192.168.1.8"), constante(0.00031)},
		{e("mirador_sonde_succes", "Panne", "http", "http://panne/"), constante(0)},
		{e("mirador_sonde_erreur", "Panne", "http", "http://panne/", "erreur", "code 502"), func(k int) float64 {
			if k < 2990 {
				return 1
			}
			return math.NaN()
		}},
		{e("mirador_sonde_erreur", "Panne", "http", "http://panne/", "erreur", "pas de réponse en 10s"), func(k int) float64 {
			if k >= 2990 {
				return 1
			}
			return math.NaN()
		}},
		{e("mirador_sonde_succes", "Repos", "tcp", "192.168.1.7:22"), constante(0)},
	})
	cl, secret := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(cl, "/probes")
	ligne := func(nom string) string {
		i := strings.Index(corps, `id="sonde-`+ancre(nom)+`"`)
		if i < 0 {
			t.Fatalf("ligne %s absente", nom)
		}
		j := strings.Index(corps[i:], "</tr>")
		return corps[i : i+j]
	}
	for nom, attendu := range map[string]string{
		"Lent":  "OK · </span>250 ms<",
		"Muet":  "Sans nouvelles",
		"Site":  "OK · </span>12 ms<",
		"Panne": "Échec : pas de réponse en 10s",
		"Repos": "En pause",
	} {
		if l := ligne(nom); !strings.Contains(l, attendu) {
			t.Errorf("%s : %q attendu dans %s", nom, attendu, l)
		}
	}
	if l := ligne("Local"); !strings.Contains(l, "OK · </span>0,3 ms<") { // « 0 ms » avant (SPEC § 299)
		t.Errorf("ping local : « OK · 0,3 ms » attendu dans %s", l)
	}
	if !strings.Contains(ligne("Lent"), "perte 33 %") {
		t.Error("perte du ping absente")
	}
	if !strings.Contains(ligne("Repos"), `value="reprendre"`) || strings.Contains(ligne("Repos"), "Vérifier maintenant") {
		t.Error("sonde en pause : « Reprendre » à la place de « Vérifier maintenant »")
	}
	if !strings.Contains(corps, "<small>La plus lente</small><b>250 ms</b>") || !strings.Contains(corps, "1 sans nouvelles · 1 en pause") {
		t.Error("tuiles : plus lente, sans nouvelles, en pause")
	}
	if n := b.c.nbSondesEnEchec(t.Context(), b.h.maintenant()); n != 1 {
		t.Errorf("menu : 1 sonde en échec attendue (Panne), pas %d", n)
	}
	// Pause puis reprise par le bouton (code 2FA).
	b.post(cl, "/probes", url.Values{"csrf": {b.csrf(cl, "/probes")}, "action": {"pause"}, "nom": {"Panne"}, "retour": {"/probes"}, "code": {b.code(secret)}})
	l, _ := flotte.LireSondes(t.Context(), b.c.db) // triées par nom : Lent, Local, Muet, Panne…
	if l[3].Nom != "Panne" || !l[3].Pause {
		t.Fatalf("pause non enregistrée : %+v", l[3])
	}
	if n := b.c.nbSondesEnEchec(t.Context(), b.h.maintenant()); n != 0 {
		t.Errorf("sonde en pause comptée en échec : %d", n)
	}
}

// État d'une sonde en anglais : point décimal aussi (SPEC § 299).
func TestTexteSondeAnglais(t *testing.T) {
	for fr, en := range map[string]string{"OK · 0,3 ms": "OK · 0.3 ms", "OK · 1,2 s": "OK · 1.2 s", "OK · 45 ms": "OK · 45 ms", "Lente · 1,2 s": "Slow · 1.2 s"} {
		if got := i18n.Message(i18n.EN, fr); got != en {
			t.Errorf("Message(%q) = %q, attendu %q", fr, got, en)
		}
	}
}
