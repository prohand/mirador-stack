// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/tsdb"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/fluxbloques"
)

// N° 36 : après un renommage dans l'interface, la lecture du pare-feu et
// les points acceptés (clé courte ou raccourcie) suivent tout de suite ; une
// nouvelle machine à l'ancien nom n'en hérite pas.
func TestRevue2512RenommerPage(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "web1")
	db, err := tsdb.Open(t.TempDir(), nil, nil, tsdb.DefaultOptions(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	b.c.lecteur = alertes.NouveauLecteur(db, nil)
	b.c.opt.Flux = &fluxbloques.Flux{}
	long := strings.Repeat("/srv/dossier ", 25)
	relever := func(machine string) {
		app := db.Appender(t.Context())
		for nom, detail := range map[string]string{"court": "", "long": long} {
			e := labels.FromStrings("__name__", "node_docker_container_risk", "instance", machine, "name", nom, "risk", "hote", "detail", detail)
			if _, err := app.Append(0, e, b.h.maintenant().Add(-10*time.Second).UnixMilli(), 1); err != nil {
				t.Fatal(err)
			}
		}
		if err := app.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	lignes := func() (l []ligneCyber) {
		for _, g := range b.c.lirePointsCyber(t.Context(), b.h.maintenant()).Groupes {
			for _, x := range g.Lignes {
				if x.Objet == "court" || x.Objet == "long" {
					l = append(l, x)
				}
			}
		}
		return l
	}
	relever("web1") // avant la première page : réponse gardée en cache
	c, secret := b.premierAdmin("admin", mdpAdmin)
	points := lignes()
	if len(points) != 2 || len(points[0].Cle) == len(points[1].Cle) {
		t.Fatalf("banc : %+v", points)
	}
	for _, x := range points {
		b.post(c, "/cybersecurity", url.Values{"csrf": {b.csrf(c, "/cybersecurity")}, "action": {"accepter"}, "cle": {x.Cle}, "texte": {"Conteneurs"}})
	}
	if l := lignes(); len(l) != 0 {
		t.Fatalf("pas acceptés : %+v", l)
	}
	if _, err := b.db.Exec(`INSERT INTO reglages(cle, valeur, modifie_le) VALUES ('parefeu', '{"web1":{"lecture":"non"}}', 1)`); err != nil {
		t.Fatal(err)
	}
	b.c.chargerPareFeu(t.Context())
	attendu := b.c.opt.Flux.Reglage("web1")

	b.h.avancer(31 * time.Second)
	b.post(c, "/machines/web1", url.Values{"csrf": {b.csrf(c, "/machines/web1/rename?nouveau=proxy")}, "action": {"renommer"}, "nouveau": {"proxy"}, "code": {b.code(secret)}})
	if r := b.c.opt.Flux.Reglage("proxy"); !reflect.DeepEqual(r, attendu) || reflect.DeepEqual(r, fluxbloques.ReglageDefaut()) {
		t.Errorf("lecture du pare-feu : %+v, attendu %+v", r, attendu)
	}
	b.h.avancer(time.Minute) // cache des requêtes
	relever("proxy")
	if l := lignes(); len(l) != 0 {
		t.Errorf("points acceptés perdus au renommage : %+v", l)
	}
	// Une autre machine prend l'ancien nom (historique purgé) : elle a ses
	// propres points, et « C'est voulu » chez elle ne retire pas celui de proxy.
	if _, err := b.db.Exec(`DELETE FROM noms_anciens`); err != nil {
		t.Fatal(err)
	}
	b.machinesApprouvees(t, "web1")
	b.c.suivreNoms(t.Context())
	b.h.avancer(time.Minute)
	relever("web1")
	l := lignes()
	if len(l) != 2 || l[0].Machine != "web1" || l[1].Machine != "web1" {
		t.Fatalf("nouvelle web1 : %+v", l)
	}
	for _, x := range l {
		b.post(c, "/cybersecurity", url.Values{"csrf": {b.csrf(c, "/cybersecurity")}, "action": {"accepter"}, "cle": {x.Cle}, "texte": {"Conteneurs"}})
	}
	if l := lignes(); len(l) != 0 {
		t.Errorf("accepté chez web1 : %+v", l)
	}
}

// Tout genre de point est classé : avec une machine (la clé suit un
// renommage) ou sans. Un nouveau genre oublié fait échouer ce test.
func TestRevue2512GenresCyber(t *testing.T) {
	sans := []string{"ct*", "sudo*", "bilan*", "oubli*", "tls", "hsts", "listee", "mail", "mail!", "mailvol", "net",
		"ns", "certif", "sauv-vm", "sauv-une", "sauv-rien", "faille", "caa", "parti-mirador", "parti-boite", "depart", "mirador-oubli", "mail-oubli", "mirador-2fa", "mail-transfert", "mail-version", "mail-alias", "cle-courte"} // sauv-… : clés de suivi, sans machine
	fichiers, _ := filepath.Glob("cyber*.go")
	re, vus := regexp.MustCompile(`"([a-z][a-z!*-]*)\|"`), 0
	for _, f := range fichiers {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range re.FindAllStringSubmatch(string(b), -1) {
			vus++
			if avec := flotte.MachineDeCle(m[1]+"|web1|x") == "web1"; avec == slices.Contains(sans, m[1]) {
				t.Errorf("%s : genre %q (machine : %v)", f, m[1], avec)
			}
		}
	}
	if vus < 15 {
		t.Errorf("%d genres vus", vus)
	}
}

// N° 35 : le déploiement suit un groupe ou un site renommé.
func TestRevue2512VaguesSite(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	csrf := b.csrf(c, "/settings/sites")
	for _, x := range [][2]string{{"sites", "labo"}, {"groupes", "labo"}} {
		b.post(c, "/settings/sites", url.Values{"csrf": {csrf}, "liste": {x[0]}, "action": {"ajouter"}, "valeur": {x[1]}})
	}
	if _, err := b.db.Exec(`INSERT INTO reglages(cle, valeur, modifie_le) VALUES ('maj.vagues', '{"version":"0.7.0","vagues":[{"genre":"site","valeur":"labo","lancee":1,"saine":0},{"genre":"groupe","valeur":"labo"},{"genre":"tout"}],"pause":true}', 1)`); err != nil {
		t.Fatal(err)
	}
	for _, x := range [][2]string{{"sites", "essai"}, {"groupes", "tests"}} {
		b.post(c, "/settings/sites", url.Values{"csrf": {csrf}, "liste": {x[0]}, "action": {"renommer"}, "valeur": {"labo"}, "nouveau": {x[1]}})
	}
	d, err := flotte.LireDeploiement(t.Context(), b.db)
	if err != nil || d == nil {
		t.Fatal(err)
	}
	if d.Vagues[0].Valeur != "essai" || d.Vagues[1].Valeur != "tests" || d.Vagues[0].Lancee != 1 || !d.Pause {
		t.Errorf("déploiement : %+v", d)
	}
}

// N° 37 : métriques brutes, 2 jours au moins. « 1 jour » déjà enregistré :
// lu comme 2 jours, et la page s'enregistre sans erreur.
func TestRevue2512BrutDeuxJours(t *testing.T) {
	b := nouveauBanc(t)
	jour := alertes.Duree(24 * time.Hour)
	if n := ConservationDefaut(); true {
		if n.Brut = jour; n.Valider() == nil {
			t.Error("1 jour accepté : les agrégats ne seraient jamais calculés")
		}
		if n.Brut = 2 * jour; n.Valider() != nil {
			t.Error("2 jours refusés")
		}
	}
	if _, err := b.db.Exec(`INSERT INTO reglages(cle, valeur, modifie_le) VALUES ('conservation', '{"brut":"1d","agrege":"30d","logs":"1d","audit":"365d","historique":"180d"}', 1)`); err != nil {
		t.Fatal(err)
	}
	c, err := LireConservation(t.Context(), b.db)
	if err != nil || c.Brut != 2*jour || c.Logs != jour {
		t.Errorf("1 jour enregistré : %+v %v", c, err)
	}
	if err := c.Valider(); err != nil {
		t.Error(err)
	}
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(cl, "/settings/retention")
	brut := corps[strings.Index(corps, `name="brut"`):]
	brut = brut[:strings.Index(brut, "</select>")]
	if strings.Contains(brut, `value="1d"`) || !strings.Contains(brut, `<option value="2d" data-sec="172800" selected>`) {
		t.Errorf("choix proposés : %s", brut)
	}
}
