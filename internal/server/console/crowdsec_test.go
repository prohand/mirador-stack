// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/base"
	"mirador-stack/internal/server/crowdsec"
	"mirador-stack/internal/server/crowdsec/fausselapi"
)

// crowdsecEssai : un CrowdSec simulé, relié au banc.
func (b *banc) crowdsecEssai(t *testing.T) (*crowdsec.Suivi, *fausselapi.Serveur, string) {
	t.Helper()
	faux := &fausselapi.Serveur{Blanches: map[string]string{"198.51.100.0/28": "bureau"}}
	srv := httptest.NewTLSServer(faux)
	t.Cleanup(srv.Close)
	db, err := base.Ouvrir(filepath.Join(t.TempDir(), "crowdsec.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	s := &crowdsec.Suivi{DB: db, Reglages: b.db, Cle: cleTest, Journal: b.c.journal, HTTP: srv.Client()}
	if err := s.Ouvrir(t.Context()); err != nil {
		t.Fatal(err)
	}
	b.c.opt.Crowdsec = s
	return s, faux, srv.URL
}

// Page « CrowdSec » (SPEC § 504) : réglage essayé avant d'être gardé, lecture,
// bannir et débannir avec les protections de mirador, croisements, retrait.
func TestPageCrowdsec(t *testing.T) {
	b := nouveauBanc(t)
	b.h.avancer(time.Since(b.h.maintenant())) // le faux CrowdSec vit à l'heure réelle
	cl, secret := b.premierAdmin("admin", mdpAdmin)
	if code, _, _ := b.get(cl, cheminCrowdsec); code != http.StatusNotFound {
		t.Error("sans suivi", code)
	}
	s, faux, adresse := b.crowdsecEssai(t)
	t0 := b.h.maintenant()
	faux.Ajouter(fausselapi.Alerte{T: t0.Add(-time.Hour), Scenario: "crowdsecurity/ssh-bf", Machine: "vps", Valeur: "203.0.113.66", Pays: "NL", AS: "<b>Mauvais", N: 6,
		Evenements: []map[string]string{{"log_type": "ssh_failed-auth", "target_user": "<i>root"}},
		Decisions:  []fausselapi.Decision{{Origine: "crowdsec", Scenario: "crowdsecurity/ssh-bf", Fin: t0.Add(3 * time.Hour)}}})
	faux.Ajouter(fausselapi.Alerte{T: t0.Add(-2 * time.Hour), Scenario: "crowdsecurity/http-probing", Machine: "web", Valeur: "203.0.113.80", Pays: "US", N: 11})
	page := func(chemin string) string {
		t.Helper()
		code, corps, _ := b.get(cl, chemin)
		if code != http.StatusOK {
			t.Fatalf("%s : %d\n%s", chemin, code, raccourcirTexte(corps, 500))
		}
		return corps
	}
	envoyer := func(v url.Values) string {
		t.Helper()
		v.Set("csrf", b.csrf(cl, cheminCrowdsec))
		_, _, h := b.post(cl, cheminCrowdsec, v)
		if !strings.HasPrefix(h.Get("Location"), "/") {
			t.Fatalf("retour : %q", h.Get("Location"))
		}
		return page(h.Get("Location"))
	}

	// Pas réglé : seulement la connexion.
	pageContient(t, page(cheminCrowdsec), []string{"cscli machines add mirador", "Tester et enregistrer"}, []string{`href="/crowdsec"`, "Bannissements en cours"})
	regler := func(mdp string) url.Values {
		return url.Values{"action": {"enregistrer"}, "adresse": {adresse + "/v1/"}, "compte": {fausselapi.Compte}, "mdp": {mdp}}
	}
	pageContient(t, envoyer(regler("faux")), []string{"message erreur"}, []string{`href="/crowdsec"`})
	pageContient(t, envoyer(regler("")), []string{"Mot de passe à saisir"}, nil)
	pageContient(t, envoyer(regler(fausselapi.MotDePasse)), []string{"CrowdSec enregistré : 2 alertes depuis hier", `href="/crowdsec"`}, []string{fausselapi.MotDePasse})
	var brut string
	if err := b.db.QueryRow(`SELECT valeur FROM reglages WHERE cle = ?`, crowdsec.CleReglage).Scan(&brut); err != nil || strings.Contains(brut, fausselapi.MotDePasse) {
		t.Errorf("mot de passe en clair ? %v %s", err, brut)
	}
	// Autre adresse : le mot de passe gardé n'y part pas.
	v := regler("")
	v.Set("adresse", "https://ailleurs.example")
	pageContient(t, envoyer(v), []string{"saisir aussi le mot de passe"}, nil)
	pageContient(t, envoyer(regler("")), []string{"CrowdSec enregistré"}, nil)

	lire := func() {
		t.Helper()
		if err := s.Tour(t.Context(), b.h.maintenant()); err != nil {
			t.Fatal(err)
		}
	}
	lire()
	pageContient(t, page(cheminCrowdsec), []string{`title="crowdsecurity/ssh-bf"`, "ssh-bf", "1 avec bannissement", "adresse bannie", "flux-monde", "Pays-Bas", "Adresses les plus insistantes", "&lt;b&gt;Mauvais"}, []string{"<b>Mauvais"})
	for _, p := range periodesCrowdsec {
		page(cheminCrowdsec + "?periode=" + p.Cle)
	}
	pageContient(t, page(cheminCrowdsec+"?vue=bannissements"), []string{"203.0.113.66", "un scénario"}, []string{"203.0.113.80"})
	pageContient(t, page(cheminCrowdsec+"?vue=bannissements&q=rien"), []string{"Rien pour ce filtre."}, []string{"203.0.113.66"})
	pageContient(t, page(cheminCrowdsec+"?vue=alertes"), []string{"203.0.113.66", "203.0.113.80", "2 adresses"}, nil)
	pageContient(t, page(cheminCrowdsec+"?vue=alertes&bannies=non&machine=web"), []string{"203.0.113.80"}, []string{"203.0.113.66"})
	pageContient(t, page(cheminCrowdsec+"?vue=bannissements&fin=24h"), []string{"203.0.113.66"}, nil)
	pageContient(t, page(cheminCrowdsec+"?vue=bannissements&fin=1h"), []string{"Rien pour ce filtre."}, []string{"203.0.113.66"})
	pageContient(t, page(cheminCrowdsec+"?vue=alertes&ranger=adresse"), []string{"203.0.113.66", `name="ip" value="203.0.113.80"`, "jamais bannie"}, []string{`name="ip" value="203.0.113.66"`})
	pageContient(t, page(cheminCrowdsec+"?vue=alertes&revenues=1"), []string{"Rien pour ce filtre.", "après un bannissement"}, nil)
	pageContient(t, page(cheminCrowdsec+"?vue=listes"), []string{"198.51.100.0/28", "cscli allowlists add"}, nil)
	l, err := s.Alertes(t.Context(), crowdsec.Filtre{Valeur: "203.0.113.66"}, 0, 5)
	if err != nil || len(l) != 1 {
		t.Fatal(len(l), err)
	}
	detail := cheminCrowdsec + "/alert/" + strconv.FormatInt(l[0].ID, 10)
	pageContient(t, page(detail), []string{"<code>&lt;i&gt;root</code>", "Type de log", "en cours", "https://app.crowdsec.net/hub/author/crowdsecurity/scenarios/ssh-bf"}, []string{"<i>root"})
	if code, _, _ := b.get(cl, cheminCrowdsec+"/alert/999999"); code != http.StatusNotFound {
		t.Error("alerte inconnue", code)
	}
	pageContient(t, page("/crowdsec.csv?vue=alertes"), []string{"date,scenario,adresse", "crowdsecurity/http-probing,203.0.113.80,US"}, nil)
	pageContient(t, page("/crowdsec.csv?vue=bannissements"), []string{"debut,fin,genre", "203.0.113.66"}, []string{"203.0.113.80"})

	pageContient(t, page("/crowdsec.json?vue=alertes"), []string{`"adresse":"203.0.113.80"`, `"scenario":"crowdsecurity/http-probing"`}, nil)

	// Croisements.
	pageContient(t, page("/address?ip=203.0.113.66"), []string{`id="crowdsec"`, "Débannir", "ssh-bf"}, []string{"Bannir dans CrowdSec"})
	pageContient(t, page("/address?ip=203.0.113.80"), []string{`id="crowdsec"`, "Bannir dans CrowdSec"}, nil)
	pageContient(t, page("/cybersecurity?vue=adresses"), []string{"bannie par CrowdSec"}, nil)
	pageContient(t, page("/cybersecurity?vue=chronologie&ip=203.0.113.66"), []string{"crowdsecurity/ssh-bf · bannie"}, nil)
	pageContient(t, page("/integrations"), []string{"CrowdSec", "1 bannissement en cours"}, nil)

	// Bannir : protections, puis pour de bon.
	bannir := func(ip, duree string) string {
		return envoyer(url.Values{"action": {"bannir"}, "ip": {ip}, "duree": {duree}, "raison": {"essai"}})
	}
	for ip, attendu := range map[string]string{"198.51.100.3": "liste blanche", "10.0.0.1": "message erreur", "127.0.0.1": "message erreur", "203.0.113.0/8": "message erreur", "rien": "message erreur", "0.0.0.0/0": "message erreur"} {
		pageContient(t, bannir(ip, "7j"), []string{attendu}, []string{"dresse bannie : CrowdSec"})
	}
	pageContient(t, bannir("203.0.113.90", "100a"), []string{"Durée inconnue"}, nil)
	pageContient(t, bannir("203.0.113.90", "7j"), []string{"dresse bannie : CrowdSec", "203.0.113.90", "à la main", "essai"}, nil)
	pageContient(t, bannir("192.0.2.0/24", "1j"), []string{"dresse bannie : CrowdSec", "192.0.2.0/24"}, nil)
	if s.Active("192.0.2.77", b.h.maintenant()) == nil {
		t.Error("la plage doit couvrir ses adresses")
	}
	pageContient(t, page(cheminCrowdsec+"?vue=bannissements&q=192.0.2.77"), []string{"192.0.2.0/24"}, []string{"203.0.113.90"})
	// Plusieurs à la fois : tout est vérifié avant le premier.
	plusieurs := func(ips ...string) string {
		return envoyer(url.Values{"action": {"bannir"}, "ip": ips, "duree": {"7j"}, "retour": {cheminCrowdsec + "?vue=bannissements"}})
	}
	pageContient(t, plusieurs("203.0.113.101", "127.0.0.1"), []string{"127.0.0.1 :", "message erreur"}, []string{`value="203.0.113.101"`})
	pageContient(t, plusieurs(), []string{"Rien de coché"}, nil)
	beaucoup := make([]string, 21)
	for i := range beaucoup {
		beaucoup[i] = "203.0.113." + strconv.Itoa(150+i)
	}
	pageContient(t, plusieurs(beaucoup...), []string{"Vingt adresses au plus"}, []string{`value="203.0.113.150"`})
	pageContient(t, plusieurs("203.0.113.101", "203.0.113.102", "203.0.113.102"), []string{"2 adresses bannies", `value="203.0.113.101"`, `value="203.0.113.102"`}, nil)
	pageContient(t, envoyer(url.Values{"action": {"debannir"}, "cible": {"203.0.113.101", "203.0.113.102"}}), []string{"2 bannissements retirés"}, nil)
	// Débannir : une partie cochée, ou rien.
	pageContient(t, envoyer(url.Values{"action": {"debannir"}}), []string{"Rien de coché"}, nil)
	pageContient(t, envoyer(url.Values{"action": {"debannir"}, "cible": {"203.0.113.90", "192.0.2.0/24"}}), []string{"2 bannissements retirés"}, []string{`value="203.0.113.90"`})
	pageContient(t, envoyer(url.Values{"action": {"debannir"}, "cible": {"203.0.113.66"}, "retour": {"/address?ip=203.0.113.66"}}), []string{"1 bannissement retiré", "Bannir dans CrowdSec"}, nil)
	// Retour : jamais ailleurs que dans mirador.
	for _, x := range []string{"https://mauvais.example", "//mauvais.example", "/address?ip=\r\nX: y", "/logout"} {
		w := url.Values{"csrf": {b.csrf(cl, cheminCrowdsec)}, "action": {"debannir"}, "retour": {x}}
		if _, _, h := b.post(cl, cheminCrowdsec, w); !strings.HasPrefix(h.Get("Location"), cheminCrowdsec+"?vue=bannissements") {
			t.Errorf("retour %q : %q", x, h.Get("Location"))
		}
	}
	if n, m := b.nbAudit("crowdsec_bannir"), b.nbAudit("crowdsec_debannir"); n < 4 || m != 3 {
		t.Errorf("audit : %d bannissements, %d retraits", n, m)
	}

	// Hors du mode administrateur, puis compte en lecture : rien ne part.
	avant := len(faux.Demandes)
	b.post(cl, "/admin-mode/exit", url.Values{"csrf": {b.csrf(cl, cheminCrowdsec)}})
	b.post(cl, cheminCrowdsec, url.Values{"csrf": {b.csrf(cl, cheminCrowdsec)}, "action": {"bannir"}, "ip": {"203.0.113.91"}, "duree": {"7j"}})
	if s.Active("203.0.113.91", b.h.maintenant()) != nil || len(faux.Demandes) != avant {
		t.Error("banni sans code 2FA")
	}
	b.post(cl, "/admin-mode/open", url.Values{"csrf": {b.csrf(cl, cheminCrowdsec)}, "code": {b.code(secret)}})
	lea := b.connecterLecture(t)
	for _, x := range []string{cheminCrowdsec, detail, "/crowdsec.csv", "/crowdsec.json"} {
		if code, _, _ := b.get(lea, x); code != http.StatusForbidden {
			t.Errorf("%s en lecture : %d", x, code)
		}
	}
	if code, _, _ := b.post(lea, cheminCrowdsec, url.Values{"action": {"retirer"}}); code != http.StatusForbidden {
		t.Error("action en lecture", code)
	}
	if !s.Regle() {
		t.Fatal("réglage perdu")
	}

	// Panne dite, puis retrait : base vidée.
	faux.Mu.Lock()
	faux.Panne = http.StatusBadGateway
	faux.Mu.Unlock()
	b.h.avancer(20 * time.Minute)
	_ = s.Tour(t.Context(), b.h.maintenant())
	pageContient(t, page(cheminCrowdsec), []string{"CrowdSec ne répond pas comme attendu"}, nil)
	pageContient(t, page("/mirador-health"), []string{"CrowdSec"}, nil)
	pageContient(t, envoyer(url.Values{"action": {"retirer"}}), []string{"plus suivi : mot de passe et alertes effacés", "Tester et enregistrer"}, []string{`href="/crowdsec"`})
	if n, _, _, err := s.Total(t.Context(), crowdsec.Filtre{Simulees: true}); n != 0 || err != nil {
		t.Error("alertes gardées", n, err)
	}
	pageContient(t, page("/address?ip=203.0.113.66"), nil, []string{`id="crowdsec"`})
}

// À regarder (SPEC § 505) : machine muette, adresse revenue, jamais bannie,
// scénario nouveau ; rien sur un historique trop court.
func TestConstatsCrowdsec(t *testing.T) {
	b := nouveauBanc(t)
	b.h.avancer(time.Since(b.h.maintenant()))
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	s, faux, adresse := b.crowdsecEssai(t)
	t0 := b.h.maintenant()
	alerte := func(ilYA time.Duration, scenario, machine, ip string, bans ...time.Duration) {
		a := fausselapi.Alerte{T: t0.Add(-ilYA), Scenario: scenario, Machine: machine, Valeur: ip, Pays: "NL", N: 5}
		for _, d := range bans {
			a.Decisions = append(a.Decisions, fausselapi.Decision{Origine: "crowdsec", Scenario: scenario, Fin: t0.Add(d)})
		}
		faux.Ajouter(a)
	}
	for i := range 12 {
		alerte(30*time.Hour+time.Duration(i)*time.Minute, "crowdsecurity/ssh-bf", "muette", "203.0.113.7")
		alerte(time.Duration(i+1)*time.Minute, "crowdsecurity/http-neuf", "web", "203.0.113.8")
	}
	b.post(cl, cheminCrowdsec, url.Values{"csrf": {b.csrf(cl, cheminCrowdsec)}, "action": {"enregistrer"}, "adresse": {adresse}, "compte": {fausselapi.Compte}, "mdp": {fausselapi.MotDePasse}})
	lire := func() string {
		t.Helper()
		if err := s.Tour(t.Context(), b.h.maintenant()); err != nil {
			t.Fatal(err)
		}
		_, corps, _ := b.get(cl, cheminCrowdsec)
		return corps
	}
	muette, neuf, insiste := "muette ne signale plus rien, contre 11 alertes", "Nouveau : http-neuf, 12 alertes", "203.0.113.8 insiste : 12 alertes, jamais bannie"
	pageContient(t, lire(), []string{insiste}, []string{muette, neuf, "Écarts"})
	// L'historique couvre maintenant la veille.
	if _, err := s.DB.Exec(`UPDATE alertes SET t = ? WHERE id = (SELECT id FROM alertes WHERE machine = 'muette' ORDER BY t LIMIT 1)`, t0.Add(-50*time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	pageContient(t, lire(), []string{insiste, muette, neuf, "Écarts"}, []string{"Revenues"})
	// Bannie il y a trois heures pour une heure, elle recommence.
	if _, err := s.DB.Exec(`INSERT INTO decisions(id, alerte, debut, fin, genre, portee, valeur, origine, scenario) VALUES (9999, 0, ?, ?, 'ban', 'Ip', '203.0.113.8', 'crowdsec', 'x')`, t0.Add(-3*time.Hour).Unix(), t0.Add(-2*time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	pageContient(t, lire(), []string{"un bannissement : 1 adresse."}, nil)
}

func TestScenarioCS(t *testing.T) {
	for x, y := range map[string][2]string{
		"crowdsecurity/ssh-bf":                        {"ssh-bf", "https://app.crowdsec.net/hub/author/crowdsecurity/scenarios/ssh-bf"},
		"crowdsecurity/vpatch-env-access":             {"vpatch-env-access", "https://app.crowdsec.net/hub/author/crowdsecurity/waf-rules/vpatch-env-access"},
		"crowdsecurity/suspicious-browser-submission": {"suspicious-browser-submission", ""},
		"moi/ssh":                       {"moi/ssh", ""},
		"crowdsecurity/../x":            {"../x", ""},
		"manual 'ban' from 'localhost'": {"bannissement à la main", ""},
	} {
		if scenarioCS(x) != y[0] || ficheScenario(x) != y[1] {
			t.Errorf("%s : %q %q", x, scenarioCS(x), ficheScenario(x))
		}
	}
}
