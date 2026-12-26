// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/tsdb"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/servicesmetier"
	essais "mirador-stack/internal/sondes"
)

// Page Sondes (SPEC § 48) : ajout (code 2FA), état, retrait.
func TestPageSondes(t *testing.T) {
	b := nouveauBanc(t)
	t0 := b.h.maintenant() // dernier point simulé
	s := func(sonde, nom string, v float64, extra ...string) serieTest {
		return serieTest{append([]string{"__name__", nom, "instance", "mirador-server", "job", "sondes", "sonde", sonde}, extra...), constante(v)}
	}
	b.metriquesSimulees(t, []serieTest{
		s("Nextcloud", "mirador_sonde_succes", 0), s("Nextcloud", "mirador_sonde_duree_secondes", 0.9),
		s("Nextcloud", "mirador_sonde_erreur", 1, "erreur", "code 502"),
		s("Vaultwarden", "mirador_sonde_succes", 1), s("Vaultwarden", "mirador_sonde_duree_secondes", 0.041),
		s("Vaultwarden", "mirador_sonde_lente", 0), s("Vaultwarden", "mirador_sonde_code_http", 200),
	})
	cl, secret := b.premierAdmin("admin", mdpAdmin)
	ajouter := func(champs url.Values) string {
		champs.Set("csrf", b.csrf(cl, "/probes"))
		champs.Set("action", "ajouter")
		champs.Set("code", b.code(secret))
		b.post(cl, "/probes", champs)
		_, corps, _ := b.get(cl, "/probes")
		return corps
	}
	ajouter(url.Values{"nom": {"Nextcloud"}, "type": {"http"}, "cible": {"https://cloud.exemple.fr/status.php"}, "depuis": {"serveur"},
		"code_http": {"200"}, "contenu": {"installed"}})
	b.h.avancer(31 * time.Second) // code TOTP suivant (anti-rejeu)
	corps := ajouter(url.Values{"nom": {"Vaultwarden"}, "type": {"http"}, "cible": {"https://pass.exemple.fr/alive"}, "depuis": {"serveur"},
		"champ_json": {"status"}, "valeur_json": {"ok"}, "certificat": {"1"}, "certificat_jours": {"21"}})
	for _, attendu := range []string{`">Sondes</h1>`, "Échec : code 502", "OK · </span>41 ms<", `<span class="pastille code-sonde ok">Code 200</span>`, "code 200 · contient « installed »",
		"JSON status = « ok » · alerte 21 j avant l&#39;expiration du certificat",
		`class="tuile critique"`, "La plus lente", `name="nom" value="Nextcloud"`} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("page des sondes : %q absent", attendu)
		}
	}
	// Dernier essai et prochain (retour du 12/12) : dernier point lu
	// (horodatage simulé : heure du remplissage). Le prochain est vérifié
	// dans TestHeuresEssai (ici, l'horloge du banc a déjà avancé).
	if !strings.Contains(corps, `<small class="doux heures-essai">Dernier essai `+t0.In(Fuseau()).Format("15:04:05")+"<br>") {
		t.Error("heures des essais absentes")
	}
	if strings.Index(corps, "Nextcloud</strong>") > strings.Index(corps, "Vaultwarden</strong>") {
		t.Error("la sonde en échec doit venir en premier")
	}
	// Recherche et filtre « en problème » (grand parc, SPEC § 141).
	for chemin, garde := range map[string]string{"/probes?q=PASS.exemple": "Vaultwarden", "/probes?filtre=probleme": "Nextcloud"} {
		_, c, _ := b.get(cl, chemin)
		autre := map[string]string{"Vaultwarden": "Nextcloud", "Nextcloud": "Vaultwarden"}[garde]
		if !strings.Contains(c, garde+"</strong>") || strings.Contains(c, autre+"</strong>") || !strings.Contains(c, "1 sonde(s) masquée(s)") {
			t.Errorf("%s : filtre mal appliqué", chemin)
		}
	}
	// Tuiles cliquables (demande du 10/12) : OK, En échec, Lentes filtrent la
	// liste ; les compteurs ne changent pas ; la tuile choisie ramène à tout.
	for chemin, garde := range map[string]string{"/probes?filtre=ok": "Vaultwarden", "/probes?filtre=echec": "Nextcloud"} {
		_, c, _ := b.get(cl, chemin)
		autre := map[string]string{"Vaultwarden": "Nextcloud", "Nextcloud": "Vaultwarden"}[garde]
		if !strings.Contains(c, garde+"</strong>") || strings.Contains(c, autre+"</strong>") || !strings.Contains(c, "<small>OK</small><b>1</b>") {
			t.Errorf("%s : tuile mal appliquée", chemin)
		}
		if !strings.Contains(c, `href="/probes" aria-current="true"`) {
			t.Errorf("%s : la tuile choisie doit ramener à toutes les sondes", chemin)
		}
	}
	if _, c, _ := b.get(cl, "/probes?filtre=lente&q=pass"); strings.Contains(c, "</strong></a></td>") || !strings.Contains(c, `href="/probes?q=pass" aria-current="true"`) {
		t.Error("tuile Lentes : aucune sonde lente attendue, recherche gardée")
	}
	if _, c, _ := b.get(cl, "/probes"); !strings.Contains(c, `<a class="tuile critique" href="/probes?filtre=echec">`) {
		t.Error("tuile En échec non cliquable")
	}
	if _, c, _ := b.get(cl, "/probes?filtre=nimporte"); !strings.Contains(c, "Nextcloud</strong>") || !strings.Contains(c, "Vaultwarden</strong>") {
		t.Error("filtre inconnu : toutes les sondes attendues")
	}
	if _, c, _ := b.get(cl, "/probes?q=introuvable"); !strings.Contains(c, "Aucune sonde pour ce filtre.") {
		t.Error("recherche sans résultat")
	}
	// Refus : collecteur inconnu, cible invalide.
	b.h.avancer(31 * time.Second)
	ajouter(url.Values{"nom": {"X"}, "type": {"tcp"}, "cible": {"a:22"}, "depuis": {"inconnu"}})
	b.h.avancer(31 * time.Second)
	ajouter(url.Values{"nom": {"Y"}, "type": {"http"}, "cible": {"ftp://a"}, "depuis": {"serveur"}})
	liste, _ := flotte.LireSondes(t.Context(), b.c.db)
	if len(liste) != 2 {
		t.Fatalf("sondes enregistrées : %+v", liste)
	}
	// Retrait.
	b.h.avancer(31 * time.Second)
	b.post(cl, "/probes", url.Values{"csrf": {b.csrf(cl, "/probes")}, "action": {"supprimer"}, "nom": {"Nextcloud"}, "code": {b.code(secret)}})
	if liste, _ := flotte.LireSondes(t.Context(), b.c.db); len(liste) != 1 || liste[0].Nom != "Vaultwarden" {
		t.Fatalf("après retrait : %+v", liste)
	}
	// Menu : compteur des sondes en échec.
	_, corps, _ = b.get(cl, "/")
	if !strings.Contains(corps, `href="/probes"`) {
		t.Error("entrée Sondes absente du menu")
	}
}

// Modifier une sonde (retour du 19/11) : cible HTTPS changée pour le nom du
// site, renommage suivi par les services et les étiquettes ; machine gardée.
func TestModifierSonde(t *testing.T) {
	b := nouveauBanc(t)
	ctx := t.Context()
	if _, err := b.c.db.Exec(`INSERT INTO machines(nom, statut, type, site, cree_le) VALUES ('lan', 'approuvee', 'collecteur', 'maison', 1)`); err != nil {
		t.Fatal(err)
	}
	if err := flotte.EnregistrerSondes(ctx, b.c.db, []essais.Sonde{{Nom: "dhcp-2 HTTPS 443", Type: essais.HTTP,
		Cible: "https://192.168.35.250/", Depuis: "lan", NonVerifie: true, Machine: "dhcp-2"}}, "test", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	if err := servicesmetier.Enregistrer(ctx, b.c.db, []servicesmetier.Service{{Nom: "DNS",
		Composants: []servicesmetier.Composant{{Sorte: "sonde", Nom: "dhcp-2 HTTPS 443", Cle: true}}}}, "test", "", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	cl, secret := b.premierAdmin("admin", mdpAdmin)
	// Étiquette posée directement (même format que l'interface, § 59).
	_, _ = b.c.db.Exec(`INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES ('etiquettes_elements', '{"s:dhcp-2 HTTPS 443":{"role":"dns"}}', 1, 'test')
		ON CONFLICT(cle) DO UPDATE SET valeur = excluded.valeur`)
	_, corps, _ := b.get(cl, "/probes/dhcp-2%20HTTPS%20443")
	for _, attendu := range []string{`id="modifier"`, `name="ancien" value="dhcp-2 HTTPS 443"`, `value="https://192.168.35.250/"`, `name="non_verifie" value="1" checked`,
		`class="machine-liee" href="/machines/dhcp-2#sondes"`, `<b>dhcp-2</b>`, `Essai fait depuis</span><span class="seul-tel">depuis</span></small><a href="/machines/lan"><b>lan</b></a>`, `<details class="carte" id="modifier">`} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("fiche de la sonde : %q absent", attendu)
		}
	}
	b.post(cl, "/probes", url.Values{"csrf": {b.csrf(cl, "/probes")}, "action": {"modifier"}, "ancien": {"dhcp-2 HTTPS 443"},
		"nom": {"DNS02 interface"}, "type": {"http"}, "cible": {"https://dns02.lan/"}, "depuis": {"lan"}, "code": {b.code(secret)}})
	l, _ := flotte.LireSondes(ctx, b.c.db)
	if len(l) != 1 || l[0].Nom != "DNS02 interface" || l[0].Cible != "https://dns02.lan/" || l[0].NonVerifie || l[0].Machine != "dhcp-2" {
		t.Fatalf("sonde modifiée : %+v", l)
	}
	if svcs, _ := servicesmetier.Lire(ctx, b.c.db); svcs[0].Composants[0].Nom != "DNS02 interface" {
		t.Errorf("service non suivi : %+v", svcs)
	}
	etq := b.c.lireEtiquettes(ctx)
	if etq["s:DNS02 interface"]["role"] != "dns" || etq["s:dhcp-2 HTTPS 443"] != nil {
		t.Errorf("étiquettes non suivies : %v", etq)
	}
	// Machine liée changée par le formulaire, puis retirée (retour du 20/11).
	b.h.avancer(31 * time.Second)
	b.post(cl, "/probes", url.Values{"csrf": {b.csrf(cl, "/probes")}, "action": {"modifier"}, "ancien": {"DNS02 interface"},
		"nom": {"DNS02 interface"}, "type": {"http"}, "cible": {"https://dns02.lan/"}, "depuis": {"lan"}, "machine": {"lan"}, "code": {b.code(secret)}})
	if l, _ = flotte.LireSondes(ctx, b.c.db); l[0].Machine != "lan" {
		t.Fatalf("machine liée non changée : %+v", l[0])
	}
	if _, page, _ := b.get(cl, "/probes"); !strings.Contains(page, `<th>Machine</th>`) || !strings.Contains(page, `class="machine-liee petite" href="/machines/lan#sondes"`) {
		t.Error("colonne Machine absente de la liste des sondes")
	}
	b.h.avancer(31 * time.Second)
	b.post(cl, "/probes", url.Values{"csrf": {b.csrf(cl, "/probes")}, "action": {"modifier"}, "ancien": {"DNS02 interface"},
		"nom": {"DNS02 interface"}, "type": {"http"}, "cible": {"https://dns02.lan/"}, "depuis": {"lan"}, "machine": {""}, "code": {b.code(secret)}})
	if l, _ = flotte.LireSondes(ctx, b.c.db); l[0].Machine != "" {
		t.Fatalf("machine liée non retirée : %+v", l[0])
	}
	if _, page, _ := b.get(cl, "/probes/DNS02%20interface"); !strings.Contains(page, `machine-liee aucune`) {
		t.Error("fiche : « aucune machine » non montré")
	}
	// Nom déjà pris : refusé, rien ne change.
	_ = flotte.EnregistrerSondes(ctx, b.c.db, append(l, essais.Sonde{Nom: "Autre", Type: essais.Ping, Cible: "192.168.35.1", Depuis: "lan"}), "test", b.h.maintenant())
	b.h.avancer(31 * time.Second)
	b.post(cl, "/probes", url.Values{"csrf": {b.csrf(cl, "/probes")}, "action": {"modifier"}, "ancien": {"Autre"},
		"nom": {"DNS02 interface"}, "type": {"ping"}, "cible": {"192.168.35.1"}, "depuis": {"lan"}})
	if l, _ := flotte.LireSondes(ctx, b.c.db); len(l) != 2 {
		t.Errorf("nom en double accepté : %+v", l)
	}
}

// Couleur du code de retour HTTP sous l'état (retour du 19/11).
func TestCouleurCodeSonde(t *testing.T) {
	s := essais.Sonde{Nom: "S", Type: essais.HTTP, Depuis: "lan"}
	for code, classe := range map[float64]string{200: "ok", 204: "ok", 301: "info", 404: "attention", 503: "erreur"} {
		lues := map[string]map[string]alertes.Echantillon{"code": {cleSonde("lan", "S"): {Valeur: code}}}
		if txt, c := codeSondeLu(lues, s); c != classe || !strings.HasPrefix(txt, "Code ") {
			t.Errorf("code %v : %q %q, attendu %q", code, txt, c, classe)
		}
	}
	if txt, _ := codeSondeLu(map[string]map[string]alertes.Echantillon{}, essais.Sonde{Type: essais.TCP}); txt != "" {
		t.Error("TCP : pas de code")
	}
}

// Règle SondeCertificatBientotExpire (SPEC § 81) : seuil propre à chaque
// sonde, valeur en jours.
func TestRegleCertificatSonde(t *testing.T) {
	db, err := tsdb.Open(t.TempDir(), nil, nil, tsdb.DefaultOptions(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m := time.Now()
	app := db.Appender(context.Background())
	ajout := func(sonde, nom string, v float64) {
		_, _ = app.Append(0, labels.FromStrings("__name__", nom, "instance", "lan", "job", "sondes", "sonde", sonde, "type", "http", "cible", "https://"+sonde), m.UnixMilli(), v)
	}
	ajout("bientot", "mirador_sonde_certificat_fin_timestamp_seconds", float64(m.Add(10*24*time.Hour).Unix()))
	ajout("bientot", "mirador_sonde_certificat_alerte_jours", 14)
	ajout("loin", "mirador_sonde_certificat_fin_timestamp_seconds", float64(m.Add(10*24*time.Hour).Unix()))
	ajout("loin", "mirador_sonde_certificat_alerte_jours", 7)
	_ = app.Commit()
	l := alertes.NouveauLecteur(db, nil)
	for _, r := range alertes.ReglesMirador() {
		if r.Nom != "SondeCertificatBientotExpire" {
			continue
		}
		ech, err := l.Instant(context.Background(), r.Expr, m)
		if err != nil || len(ech) != 1 || ech[0].Etiquettes.Get("sonde") != "bientot" || ech[0].Valeur < 9.9 || ech[0].Valeur > 10 {
			t.Fatalf("%v %+v", err, ech)
		}
		return
	}
	t.Fatal("règle absente")
}

// Colonne « Cible » allégée (SPEC § 89) : réglages par défaut masqués,
// jours restants du certificat, cadenas pour HTTPS.
func TestPucesSonde(t *testing.T) {
	m := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	k := cleSonde("lan", "HA")
	lues := map[string]map[string]alertes.Echantillon{"certif": {k: {Valeur: float64(m.Add(62*24*time.Hour + time.Hour).Unix())}}}
	s := essais.Sonde{Nom: "HA", Type: essais.HTTP, Cible: "https://ha.lan:8123/api/", Depuis: "lan", NonVerifie: true, ChampJSON: "message", ValeurJSON: "API running."}
	cible, https, p := pucesSonde(s, lues, k, m)
	textes := ""
	for _, x := range p {
		textes += x.Texte + "|"
	}
	if cible != "ha.lan:8123/api/" || !https || textes != "JSON message = « API running. »|certificat non vérifié|certificat : 62 j|" {
		t.Errorf("HTTPS : %q %v %q", cible, https, textes)
	}
	lues["certif"][k] = alertes.Echantillon{Valeur: float64(m.Add(5 * 24 * time.Hour).Unix())}
	if _, _, p = pucesSonde(s, lues, k, m); p[len(p)-1].Classe != "at" {
		t.Errorf("certificat bientôt expiré : %+v", p)
	}
	d := essais.Sonde{Type: essais.DNS, Cible: "192.168.1.2", Question: "nas.lan", Contenu: "192.168.1.5", Intervalle: "5m", Depuis: "lan"}
	if _, https, p = pucesSonde(d, nil, "", m); https || len(p) != 2 || p[0].Texte != "nas.lan → 192.168.1.5" || p[1].Texte != "toutes les 5 min" {
		t.Errorf("DNS : %+v", p)
	}
}

// Heures du dernier essai et du prochain (retour du 12/12) : intervalle de
// la sonde ; heure prévue dépassée signalée ; rien sans essai lu.
func TestHeuresEssai(t *testing.T) {
	d := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	lues := map[string]map[string]alertes.Echantillon{"dernier": {"k": {Valeur: float64(d.Unix())}}}
	s := essais.Sonde{Nom: "x", Intervalle: "5m"}
	der, pro, passe := heuresEssai(lues, s, "k", d.Add(time.Minute))
	if der != d.In(Fuseau()).Format("15:04:05") || pro != d.Add(5*time.Minute).In(Fuseau()).Format("15:04:05") || passe {
		t.Errorf("intervalle 5 min : %q %q %v", der, pro, passe)
	}
	if _, _, passe := heuresEssai(lues, s, "k", d.Add(6*time.Minute)); !passe {
		t.Error("heure prévue dépassée : « imminent » attendu")
	}
	if der, pro, _ := heuresEssai(lues, s, "autre", d); der != "" || pro != "" {
		t.Error("sans essai lu : rien à montrer")
	}
}

// Beaucoup de sondes (retour du 12/12) : au-delà de 30, rangées par
// machine (ou adresse visée), groupes à problème d'abord, groupes sans
// problème repliés et non envoyés ; vue « Liste » au choix ; lien d'un
// groupe replié vers ses sondes.
func TestSondesParMachine(t *testing.T) {
	b := nouveauBanc(t)
	var liste []essais.Sonde
	var series []serieTest
	ajout := func(nom, machine, cible string, ok float64) {
		liste = append(liste, essais.Sonde{Nom: nom, Type: essais.TCP, Cible: cible, Depuis: "lan", Machine: machine})
		series = append(series, serieTest{[]string{"__name__", "mirador_sonde_succes", "instance", "lan", "job", "sondes", "sonde", nom}, constante(ok)})
	}
	for i := range 20 {
		ajout(fmt.Sprintf("TCP %d - nas", 1000+i), "nas", fmt.Sprintf("192.168.1.5:%d", 1000+i), 1)
	}
	for i := range 15 {
		v := 1.0
		if i == 3 {
			v = 0 // une sonde de web1 en échec
		}
		ajout(fmt.Sprintf("TCP %d - web1", 2000+i), "web1", fmt.Sprintf("192.168.1.6:%d", 2000+i), v)
	}
	for i := range 5 {
		ajout(fmt.Sprintf("TCP %d - 192.168.1.30", 3000+i), "", fmt.Sprintf("192.168.1.30:%d", 3000+i), 1)
	}
	b.machinesApprouvees(t, "nas", "web1")
	if _, err := b.c.db.Exec(`INSERT INTO machines(nom, statut, type, cree_le, vu_le) VALUES ('lan', 'approuvee', 'collecteur', 1, 1)`); err != nil {
		t.Fatal(err)
	}
	if err := flotte.EnregistrerSondes(t.Context(), b.c.db, liste, "test", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	b.metriquesSimulees(t, series)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(cl, "/probes")
	for _, attendu := range []string{`class="actif" href="/probes?vue=machine"`, "plus de 30 sondes : rangées par machine",
		`<span class="pastille erreur">1 en échec</span>`, `<details class="groupe-sondes" data-memoire-ouvert="sondes:nas">`,
		`<details class="groupe-sondes" open data-memoire-ferme="sondes:web1">`, "TCP 1000 - nas", "(sans machine)", `title="TCP 2003 - web1"><strong>TCP 2003</strong>`} {
		if !strings.Contains(corps, attendu) {
			t.Errorf("vue par machine : %q absent", attendu)
		}
	}
	if i := strings.Index(corps, `class="groupe-sondes"`); i < 0 || !strings.Contains(corps[i:], `<table class="tab-so" data-cartes data-sans-filtre>`) || strings.Contains(corps[i:], `machine-liee petite`) {
		t.Error("tableau d'un groupe : sans colonne Machine ni filtre répété")
	}
	if i, j := strings.Index(corps, `"sondes:web1"`), strings.Index(corps, `"sondes:nas"`); i < 0 || j < 0 || i > j {
		t.Error("groupe à problème d'abord")
	}
	// Vue « Liste » choisie : toutes les lignes, sans groupes.
	_, corps, _ = b.get(cl, "/probes?vue=liste")
	if strings.Contains(corps, `class="groupe-sondes"`) || !strings.Contains(corps, "TCP 1000 - nas</strong>") || !strings.Contains(corps, `name="vue" value="liste"`) {
		t.Error("vue liste : toutes les sondes, choix gardé dans la recherche")
	}
	// Lien d'un groupe sans machine : ses 5 sondes seulement.
	_, corps, _ = b.get(cl, "/probes?hote=192.168.1.30&vue=liste")
	if strings.Count(corps, "- 192.168.1.30</strong>") != 5 || strings.Contains(corps, "- nas</strong>") || !strings.Contains(corps, "l&#39;adresse « 192.168.1.30 »") {
		t.Error("filtre sur l'adresse")
	}
	// Peu de sondes (recherche) : liste d'office.
	_, corps, _ = b.get(cl, "/probes?q=web1")
	if strings.Contains(corps, `class="groupe-sondes"`) || strings.Count(corps, "- web1</strong>") != 15 {
		t.Error("15 sondes montrées : liste attendue")
	}
}

// Dispo 24 h avec beaucoup de sondes (retour du 12/12) : tous les points
// tant qu'ils tiennent sous la limite, sinon un point toutes les N min.
func TestExprDispo24h(t *testing.T) {
	if e := exprDispo24h(50); !strings.Contains(e, "[24h])") {
		t.Errorf("50 sondes : %s", e)
	}
	if e := exprDispo24h(1000); !strings.Contains(e, "[24h:5m]") {
		t.Errorf("1 000 sondes : %s", e)
	}
	if e := exprDispo24h(200); !strings.Contains(e, "[24h:1m]") {
		t.Errorf("200 sondes : %s", e)
	}
}

// Vue « Liste » choisie avec des centaines de sondes (retour du 12/12) :
// 250 lignes au plus, sondes en problème d'abord, le reste annoncé.
func TestSondesListeLimitee(t *testing.T) {
	b := nouveauBanc(t)
	if _, err := b.c.db.Exec(`INSERT INTO machines(nom, statut, type, cree_le, vu_le) VALUES ('lan', 'approuvee', 'collecteur', 1, 1)`); err != nil {
		t.Fatal(err)
	}
	var liste []essais.Sonde
	var series []serieTest
	for i := range MaxLignesListe + 10 {
		nom := fmt.Sprintf("TCP %d - 10.0.0.1", 1000+i)
		liste = append(liste, essais.Sonde{Nom: nom, Type: essais.TCP, Cible: fmt.Sprintf("10.0.0.1:%d", 1000+i), Depuis: "lan"})
		v := 1.0
		if i == MaxLignesListe+5 {
			v = 0 // la dernière par nom, en échec : montrée quand même
		}
		series = append(series, serieTest{[]string{"__name__", "mirador_sonde_succes", "instance", "lan", "job", "sondes", "sonde", nom}, constante(v)})
	}
	if err := flotte.EnregistrerSondes(t.Context(), b.c.db, liste, "test", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	b.metriquesSimulees(t, series)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(cl, "/probes?vue=liste")
	// Vue par machine, trop de sondes : les groupes sans problème n'envoient qu'un lien.
	gs := grouperSondes([]ligneSonde{{S: essais.Sonde{Machine: "a"}}, {S: essais.Sonde{Machine: "b"}}}, true)
	if len(gs) != 2 || !gs[0].Replie || len(gs[0].Lignes) != 1 {
		t.Errorf("peu de sondes : lignes gardées : %+v", gs)
	}
	beaucoup := make([]ligneSonde, MaxLignesListe+1)
	for i := range beaucoup {
		beaucoup[i].S.Machine = []string{"a", "b"}[i%2]
	}
	if gs = grouperSondes(beaucoup, true); len(gs) != 2 || !gs[0].Replie || gs[0].Lignes != nil || gs[0].Lien == "" {
		t.Error("beaucoup de sondes : un lien seulement")
	}
	if n := strings.Count(corps, `<tr id="sonde-`); n != MaxLignesListe {
		t.Errorf("lignes montrées : %d", n)
	}
	if !strings.Contains(corps, "10 autres sondes non montrées") || !strings.Contains(corps, fmt.Sprintf("TCP %d - 10.0.0.1</strong>", 1000+MaxLignesListe+5)) {
		t.Error("reste annoncé, sonde en échec montrée")
	}
}

// Nom court (retour du 12/12) : « - machine » retiré là où la machine est
// déjà affichée ; nom choisi à la main inchangé.
func TestNomCourtSonde(t *testing.T) {
	for _, c := range [][3]string{
		{"SSH - nas", "nas", "SSH"}, {"PING 10.0.0.5 - nas", "nas", "PING 10.0.0.5"},
		{"Nextcloud", "nas", "Nextcloud"}, {"SSH - nas", "", "SSH - nas"}, {"SSH - nas2", "nas", "SSH - nas2"}, {" - nas", "nas", " - nas"},
	} {
		if got := nomCourtSonde(c[0], c[1]); got != c[2] {
			t.Errorf("%q, %q : %q au lieu de %q", c[0], c[1], got, c[2])
		}
	}
}
