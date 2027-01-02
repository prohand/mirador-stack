// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"encoding/json"
	"html"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/crowdsec"
	"mirador-stack/internal/server/crowdsec/fausselapi"
)

// Seconde relecture (SPEC § 615) : schéma réseau, CrowdSec et audit.

// Une adresse publique dans un sous-réseau de l'IPAM y est dessinée ; une
// lecture en panne n'est pas « IPAM désactivé ».
func TestSchemaPubliqueDansSousReseau(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	b.machinesApprouvees(t, "pve1", "vps1")
	b.ipamDonnees(t)
	b.activerIpamTest(t, cl)
	ts := b.h.maintenant().Unix()
	if _, err := b.db.Exec(`INSERT INTO ipam_reseaux(prefixe, debut, fin, nom, site, premiere, derniere) VALUES ('203.0.113.0/28', ?, ?, 'fournisseur', '', ?, ?)`,
		ipamOctets("203.0.113.0"), ipamOctets("203.0.113.15"), ts-86400, ts); err != nil {
		t.Fatal(err)
	}
	_, corps, _ := b.get(cl, "/network-map?vue=logique")
	pageContient(t, corps, []string{"203.0.113.0/28", ">vps1<"}, []string{"Adresses publiques"})
	if _, err := b.db.Exec(`ALTER TABLE ipam_adresses RENAME TO ipam_ailleurs`); err != nil {
		t.Fatal(err)
	}
	_, corps, _ = b.get(cl, "/network-map?vue=logique")
	pageContient(t, corps, []string{"pas pu être lues"}, []string{"a besoin de l&#39;IPAM"})
}

// Site choisi : la légende des VLAN ne montre que ses câbles. L'export ne
// garde aucun lien, ni de câble en double entre un site et son switch.
func TestSchemaPhysiqueSiteEtExports(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	b.machinesApprouvees(t, "sw-coeur", "sw-bureau", "pve1", "nas")
	series := seriesVLANTest()
	s := func(nom, inst string, v ...string) []string {
		return append([]string{"__name__", nom, "instance", inst}, v...)
	}
	// Un autre site, relié à rien : sw-loin et sa machine, VLAN 77.
	series = append(series,
		serieTest{s("mirador_adresse_info", "loin1", "mac", "00:aa:bb:cc:ee:01", "adresse", "10.9.0.2"), constante(1)},
		serieTest{s("mirador_topo_equipement_info", "sw-loin", "chassis", "00:11:22:00:00:77", "nom", "sw-loin"), constante(1)},
		serieTest{s("mirador_topo_port_info", "sw-loin", "ifIndex", "3", "ifName", "p3", "type", "6"), constante(1)},
		serieTest{s("mirador_topo_port_macs", "sw-loin", "ifIndex", "3"), constante(1)},
		serieTest{s("mirador_topo_mac_info", "sw-loin", "ifIndex", "3", "mac", "00:aa:bb:cc:ee:01"), constante(1)},
		serieTest{s("mirador_topo_port_vlan", "sw-loin", "ifIndex", "3", "vlan", "77"), constante(1)})
	b.machinesApprouvees(t, "sw-loin", "loin1")
	if _, err := b.db.Exec(`UPDATE machines SET site = CASE WHEN nom LIKE '%loin%' THEN 'loin' ELSE 'maison' END`); err != nil {
		t.Fatal(err)
	}
	b.metriquesSimulees(t, series)
	_, corps, _ := b.get(cl, "/network-map?vue=physique")
	pageContient(t, corps, []string{"VLAN 77", "VLAN 10"}, nil)
	_, corps, _ = b.get(cl, "/network-map?vue=physique&site=maison")
	pageContient(t, corps, []string{"VLAN 10"}, []string{"VLAN 77"})

	_, svg, _ := b.get(cl, "/network-map/export?format=svg&vue=physique")
	pageContient(t, svg, []string{"VLAN 77"}, []string{`href="/`, "<a "})
	_, corps, _ = b.get(cl, "/network-map/export?format=json&vue=physique")
	var x exportJSON
	if err := json.Unmarshal([]byte(corps), &x); err != nil {
		t.Fatal(err)
	}
	contient, entre := 0, map[string]int{}
	for _, l := range x.Liens {
		entre[l.Source+" "+l.Cible]++
		if l.Genre == "contient" {
			contient++
		}
	}
	for cle, n := range entre {
		if n > 1 {
			t.Errorf("%s : %d liens", cle, n)
		}
	}
	if contient == 0 {
		t.Error("aucun site relié à ses appareils")
	}
}

// CrowdSec : une adresse bannie deux fois compte une fois, une alerte couverte
// par une plage se débannit par la plage, la vue par adresse garde ses filtres.
func TestCrowdsecRelecture(t *testing.T) {
	b := nouveauBanc(t)
	b.h.avancer(time.Since(b.h.maintenant()))
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	s, faux, adresse := b.crowdsecEssai(t)
	t0 := b.h.maintenant()
	faux.Mu.Lock()
	faux.Mesures = "cs_parser_hits_total{source=\"/var/log/a\",type=\"syslog\"} 900\ncs_parser_hits_ok_total{source=\"/var/log/a\",type=\"syslog\"} 450\n" +
		"cs_bucket_poured_total{name=\"crowdsecurity/ssh-bf\"} 30\ncs_buckets{name=\"crowdsecurity/ssh-bf\"} 7\n"
	faux.Mu.Unlock()
	fin := func() []fausselapi.Decision { return []fausselapi.Decision{{Fin: t0.Add(3 * time.Hour)}} }
	faux.Ajouter(fausselapi.Alerte{T: t0.Add(-time.Hour), Scenario: "crowdsecurity/ssh-bf", Machine: "vps", Valeur: "203.0.113.66", N: 6, Decisions: fin()})
	faux.Ajouter(fausselapi.Alerte{T: t0.Add(-time.Hour), Scenario: "crowdsecurity/http-probing", Machine: "web", Valeur: "203.0.113.66", N: 11, Decisions: fin()})
	faux.Ajouter(fausselapi.Alerte{T: t0.Add(-time.Hour), Scenario: "crowdsecurity/http-probing", Machine: "web", Valeur: "192.0.2.77", N: 11})
	envoyer := func(v url.Values) string {
		t.Helper()
		v.Set("csrf", b.csrf(cl, cheminCrowdsec))
		_, _, h := b.post(cl, cheminCrowdsec, v)
		_, corps, _ := b.get(cl, h.Get("Location"))
		return corps
	}
	page := func(chemin string) string {
		t.Helper()
		code, corps, _ := b.get(cl, chemin)
		if code != http.StatusOK {
			t.Fatal(chemin, code)
		}
		return corps
	}
	envoyer(url.Values{"action": {"enregistrer"}, "adresse": {adresse}, "compte": {fausselapi.Compte}, "mdp": {fausselapi.MotDePasse}, "mesures": {adresse + "/metrics"}})
	tour := func(d time.Duration) {
		t.Helper()
		if err := s.Tour(t.Context(), t0.Add(d)); err != nil {
			t.Fatal(err)
		}
	}
	tour(0)
	if n := len(s.Actives(t0)); n != 2 {
		t.Fatalf("%d bannissements, deux attendus", n)
	}
	pageContient(t, page(cheminCrowdsec), []string{"<b>1</b><span>adresse bannie en ce moment"}, nil)

	// Un seul relevé : le bandeau compte comme le tableau, depuis le démarrage.
	d := b.c.mesuresCrowdsec(0, false)
	if d == nil || d.Lues != 900 || d.Part != 50 {
		t.Errorf("premier relevé : %+v", d)
	}
	// Une heure de relevés : « en cours » reste un niveau.
	for i := 1; i <= 7; i++ {
		tour(time.Duration(i) * 6 * time.Minute)
	}
	scenarios := b.c.mesuresCrowdsec(0, false).Agents[0].Scenarios
	if len(scenarios) != 1 || scenarios[0].C != 7 || scenarios[0].B != 0 {
		t.Errorf("seaux en cours : %+v", scenarios)
	}

	// Par adresse : le lien garde les filtres.
	corps := html.UnescapeString(page(cheminCrowdsec + "?vue=alertes&ranger=adresse&scenario=crowdsecurity/http-probing&machine=web"))
	if !strings.Contains(corps, "machine=web&") || !strings.Contains(corps, "ip=203.0.113.66&machine=web&periode=") || !strings.Contains(corps, "scenario=crowdsecurity%2Fhttp-probing&vue=alertes") {
		t.Error("vue par adresse : filtres perdus dans les liens")
	}

	// Bannie par une plage : c'est la plage qu'on retire.
	envoyer(url.Values{"action": {"bannir"}, "ip": {"192.0.2.0/24"}, "duree": {"1j"}})
	if x := s.Active("192.0.2.0/25", t0); x == nil || x.Valeur != "192.0.2.0/24" {
		t.Errorf("plage dans une plage : %+v", x)
	}
	if s.Active("192.0.0.0/16", t0) != nil {
		t.Error("une plage plus large n'est pas couverte")
	}
	l, err := s.Alertes(t.Context(), crowdsec.Filtre{Valeur: "192.0.2.77"}, 0, 5)
	if err != nil || len(l) != 1 {
		t.Fatal(len(l), err)
	}
	pageContient(t, page(cheminCrowdsec+"/alert/"+strconv.FormatInt(l[0].ID, 10)), []string{"Bannie par la plage", `name="cible" value="192.0.2.0/24"`}, []string{`name="cible" value="192.0.2.77"`})
	pageContient(t, envoyer(url.Values{"action": {"debannir"}, "cible": {"192.0.2.77"}}), []string{"message erreur", "ien à débannir"}, nil)

	// Un captcha plus long ne cache pas le bannissement.
	envoyer(url.Values{"action": {"bannir"}, "ip": {"203.0.113.66"}, "mesure": {"captcha"}, "duree": {"7j"}})
	if x := s.Active("203.0.113.66", t0); x == nil || x.Genre != "ban" {
		t.Errorf("captcha préféré : %+v", x)
	}
	// Le bannissement fini, le captcha est trouvé sans attendre la prochaine
	// lecture.
	if x := s.Active("203.0.113.66", t0); x != nil {
		if y := s.Active("203.0.113.66", time.Unix(x.Fin+1, 0)); y == nil || y.Genre != "captcha" {
			t.Errorf("captcha après le bannissement : %+v", y)
		}
	}
	// Débannie : son alerte dit « a été bannie », pas « pas bannie ».
	envoyer(url.Values{"action": {"debannir"}, "cible": {"203.0.113.66"}})
	envoyer(url.Values{"action": {"debannir"}, "cible": {"192.0.2.0/24"}})
	pageContient(t, page(cheminCrowdsec+"?vue=alertes&ip=203.0.113.66"), []string{">a été bannie<"}, []string{">pas bannie<"})
}

// Une durée énorme débordait et redevenait courte.
func TestDureeEcriteDebordement(t *testing.T) {
	for _, x := range []string{"213504j", "5124096h", "307445735m", "0h", "367j"} {
		if d, err := dureeEcrite(x); err == nil {
			t.Errorf("%s accepté : %s", x, d)
		}
	}
	if d, err := dureeEcrite("36h"); err != nil || d != 36*time.Hour {
		t.Error(d, err)
	}
}

// Le filtre d'une catégorie montre exactement les actions qui en portent
// l'étiquette ; « Autres » montre le reste.
func TestAuditFiltreCommeEtiquette(t *testing.T) {
	b := nouveauBanc(t)
	codes := []string{"comptes", "cle", "reglagesXsecurite"}
	for a := range phrasesAudit {
		codes = append(codes, a)
	}
	for _, a := range codes {
		if _, err := b.db.Exec(`INSERT INTO audit(le, qui, action, objet) VALUES (1, 'essai', ?, '')`, a); err != nil {
			t.Fatal(err)
		}
	}
	vus := 0
	for _, c := range append([]categorieAudit{autresAudit}, categoriesAudit...) {
		f := filtreAudit{Categorie: c.Cle, Auto: true, Qui: "essai"}
		cond, args := f.condition(b.h.maintenant(), true)
		rows, err := b.db.Query(`SELECT action FROM audit WHERE `+cond, args...) // #nosec G202 -- condition écrite par le code, valeurs à part
		if err != nil {
			t.Fatal(c.Cle, err)
		}
		n := 0
		for rows.Next() {
			var a string
			if err := rows.Scan(&a); err != nil {
				t.Fatal(err)
			}
			if x := categorieDe(a); x.Cle != c.Cle {
				t.Errorf("filtre %s : montre %s, rangé dans %s", c.Cle, a, x.Cle)
			}
			n++
		}
		rows.Close()
		if err := rows.Err(); err != nil || n == 0 {
			t.Errorf("filtre %s : %d lignes, %v", c.Cle, n, err)
		}
		vus += n
	}
	if vus != len(codes) {
		t.Errorf("%d actions montrées, %d écrites", vus, len(codes))
	}
}
