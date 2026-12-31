// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"encoding/csv"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/prometheus/tsdb"

	"mirador-stack/internal/server/alertes"
	essais "mirador-stack/internal/sondes"

	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/modeles"
	"mirador-stack/internal/server/notif"
	"mirador-stack/internal/server/stockage"
	"mirador-stack/internal/server/stockage/journaux"
)

// Revue du 25/12, lot 7 : un test par bug corrigé.

// formulaireVers : champs du formulaire envoyé à cette adresse.
func formulaireVers(t *testing.T, corps, action string) url.Values {
	t.Helper()
	i := strings.Index(corps, `action="`+action+`"`)
	if i < 0 {
		t.Fatalf("formulaire %s absent", action)
	}
	d := strings.LastIndex(corps[:i], "<form")
	return champsFormulaire(t, "<form data-choisi "+corps[d+5:], "data-choisi")
}

// N° 21 : vue filtrée par gravité, « Acquitter les N » ne touche que les N
// alertes montrées.
func TestGroupeAlertesFiltreGravite(t *testing.T) {
	b := nouveauBanc(t)
	m := b.h.maintenant()
	var regles []alertes.Regle
	for nom, g := range map[string]string{"InfoA": "info", "InfoB": "info", "DisquePlein": "critical", "RaidDegrade": "critical"} {
		regles = append(regles, alertes.Regle{Nom: nom, Groupe: "perso", Expr: "up == 0", Gravite: g, Active: true, Intervalle: alertes.Duree(time.Minute)})
	}
	if _, err := alertes.Enregistrer(t.Context(), b.db, regles, "test", m); err != nil {
		t.Fatal(err)
	}
	ajouter := func(regle, machine, g string) {
		if _, err := b.db.Exec(`INSERT INTO alertes(regle, etiquettes, gravite, etat, debut, active_le) VALUES (?, ?, ?, 'active', ?, ?)`,
			regle, fmt.Sprintf(`{"alertname":%q,"instance":%q,"severity":%q}`, regle, machine, g), g, m.UnixMilli(), m.UnixMilli()); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 32 { // assez d'alertes pour montrer les boutons de groupe
		ajouter("InfoA", fmt.Sprintf("vm%d", i), "info")
	}
	ajouter("InfoA", "srv1", "info")
	ajouter("InfoB", "srv1", "info")
	ajouter("DisquePlein", "srv1", "critical")
	ajouter("RaidDegrade", "srv1", "critical")
	vides, err := tsdb.Open(t.TempDir(), nil, nil, tsdb.DefaultOptions(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = vides.Close() })
	if b.c.opt.Alertes, err = alertes.Nouveau(t.Context(), alertes.Options{DB: b.db, Donnees: vides, Maintenant: b.h.maintenant}); err != nil {
		t.Fatal(err)
	}
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(c, "/alerts?vue=machine&gravite=info")
	if strings.Count(corps, "Acquitter les 2") != 1 {
		t.Fatal("bouton « Acquitter les 2 » attendu une fois (srv1)")
	}
	v := formulaireVers(t, corps[strings.LastIndex(corps[:strings.Index(corps, "Acquitter les 2")], "<form"):], "/alerts/group")
	v.Set("csrf", b.csrf(c, "/account"))
	v.Set("action", "acquitter")
	b.post(c, "/alerts/group", v)
	prises := func(g string) (n int) {
		_ = b.db.QueryRow(`SELECT COUNT(*) FROM alertes WHERE acquittee_par != '' AND gravite = ?`, g).Scan(&n)
		return n
	}
	if i, cr := prises("info"), prises("critical"); i != 2 || cr != 0 {
		t.Errorf("prises en charge : %d infos et %d critiques, attendu 2 et 0", i, cr)
	}
	// Sans filtre : tout le groupe, comme avant (il reste les 2 critiques).
	v.Set("gravite", "")
	b.post(c, "/alerts/group", v)
	if i, cr := prises("info"), prises("critical"); i != 2 || cr != 2 {
		t.Errorf("sans filtre : %d infos et %d critiques, attendu 2 et 2", i, cr)
	}
}

// N° 22 : les dépendances d'un site suivent son nouveau nom, sans doublon à
// la fusion ; la sourdine est relue.
func TestRenommerSiteDependances(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	csrf := b.csrf(c, "/settings/sites")
	poster := func(v url.Values) {
		v.Set("csrf", csrf)
		b.post(c, "/settings/sites", v)
	}
	for _, s := range []string{"maison", "bureau"} {
		poster(url.Values{"liste": {"sites"}, "action": {"ajouter"}, "valeur": {s}})
	}
	for _, x := range [][2]string{{"site:maison", "box"}, {"site:maison", "coeur"}, {"site:bureau", "box"}, {"groupe:maison", "box"}} {
		if _, err := notif.AjouterDependance(t.Context(), b.db, x[0], x[1], "test", "", b.h.maintenant()); err != nil {
			t.Fatal(err)
		}
	}
	lire := func() string {
		rows, err := b.db.Query(`SELECT enfant || '<' || parent FROM dependances ORDER BY 1`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var l []string
		for rows.Next() {
			var s string
			_ = rows.Scan(&s)
			l = append(l, s)
		}
		return strings.Join(l, " ")
	}
	generation := func() (n int) {
		_ = b.db.QueryRow(`SELECT valeur FROM generations WHERE nom = 'sourdine'`).Scan(&n)
		return n
	}
	if _, corps, _ := b.get(c, "/settings/sites?liste=sites&renommer=maison"); !strings.Contains(corps, "2 dépendances de ce site suivent") {
		t.Error("impact : dépendances pas annoncées")
	}
	avant := generation()
	poster(url.Values{"liste": {"sites"}, "action": {"renommer"}, "valeur": {"maison"}, "nouveau": {"domicile"}})
	if l := lire(); l != "groupe:maison<box site:bureau<box site:domicile<box site:domicile<coeur" {
		t.Errorf("après renommage : %s", l)
	}
	if generation() <= avant {
		t.Error("sourdine pas relue après le renommage")
	}
	poster(url.Values{"liste": {"sites"}, "action": {"renommer"}, "valeur": {"domicile"}, "nouveau": {"bureau"}, "fusionner": {"1"}})
	if l := lire(); l != "groupe:maison<box site:bureau<box site:bureau<coeur" {
		t.Errorf("après fusion : %s", l)
	}
}

// N° 39 : décocher le webhook ou le heartbeat garde leur adresse et leur
// secret, comme pour les autres canaux.
func TestDecocherWebhookGardeAdresse(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	envoyer := func(f func(url.Values)) notif.Canaux {
		t.Helper()
		_, corps, _ := b.get(c, "/settings/notifications")
		v := champsFormulaire(t, corps, "data-barre-enregistrer")
		v.Set("csrf", b.csrf(c, "/settings/notifications"))
		f(v)
		b.post(c, "/settings/notifications", v)
		r, err := notif.LireReglages(t.Context(), b.db)
		if err != nil {
			t.Fatal(err)
		}
		return r.Canaux
	}
	// Jamais renseignés : rien n'est enregistré.
	if cn := envoyer(func(url.Values) {}); cn.Webhook != nil || cn.Heartbeat != nil {
		t.Fatalf("canaux vides enregistrés : %+v %+v", cn.Webhook, cn.Heartbeat)
	}
	plein := envoyer(func(v url.Values) {
		v.Set("wh_actif", "1")
		v.Set("wh_url", "https://hook.exemple.fr/abc")
		v.Set("wh_secret", "valeur-inventee")
		v.Set("hb_actif", "1")
		v.Set("hb_url", "https://hb.exemple.fr/ping")
	})
	if plein.Webhook == nil || plein.Heartbeat == nil || !plein.Webhook.Actif || !plein.Heartbeat.Actif {
		t.Fatalf("canaux pas enregistrés : %+v %+v", plein.Webhook, plein.Heartbeat)
	}
	coupe := envoyer(func(v url.Values) { v.Del("wh_actif"); v.Del("hb_actif") })
	if w := coupe.Webhook; w == nil || w.Actif || w.URL != plein.Webhook.URL || w.Secret != plein.Webhook.Secret {
		t.Errorf("webhook décoché : %+v, attendu l'adresse et le secret gardés", w)
	}
	if h := coupe.Heartbeat; h == nil || h.Actif || h.URL != plein.Heartbeat.URL {
		t.Errorf("heartbeat décoché : %+v, attendu l'adresse gardée", h)
	}
	remis := envoyer(func(v url.Values) { v.Set("wh_actif", "1"); v.Set("hb_actif", "1") })
	if remis.Webhook == nil || !remis.Webhook.Actif || remis.Webhook.URL != plein.Webhook.URL || remis.Heartbeat == nil || !remis.Heartbeat.Actif {
		t.Errorf("recochés sans rien ressaisir : %+v %+v", remis.Webhook, remis.Heartbeat)
	}
}

// N° 40 : la copie d'un modèle livré, puis sa modification, gardent tous les
// champs des règles (marge de retour, rythme, étiquettes) et l'icône.
func TestCopieModeleGardeTout(t *testing.T) {
	b := nouveauBanc(t)
	t.Cleanup(func() { // les modèles personnels sont en mémoire, communs aux tests
		_, _ = b.db.Exec(`DELETE FROM modeles_perso`)
		_ = modeles.ChargerPerso(context.Background(), b.db)
	})
	c, _ := b.premierAdmin("admin", mdpAdmin)
	marges, rythmes, etiquettes := 0, 0, 0
	for _, src := range modeles.Fournis() {
		if len(src.Regles) == 0 {
			continue
		}
		nom := src.Nom + "-perso"
		attendu := modeles.Copie(src, nom, "Copie")
		verifier := func(quand string) {
			t.Helper()
			m := modeles.Trouver(nom)
			if m == nil {
				t.Fatalf("%s : %s pas enregistré", nom, quand)
			}
			if m.Icone != attendu.Icone {
				t.Errorf("%s : icône %q, attendu %q (%s)", nom, m.Icone, attendu.Icone, quand)
			}
			if len(m.Regles) != len(attendu.Regles) {
				t.Fatalf("%s : %d règles, attendu %d (%s)", nom, len(m.Regles), len(attendu.Regles), quand)
			}
			for i, r := range m.Regles {
				a := attendu.Regles[i]
				if !reflect.DeepEqual(r, a) {
					t.Errorf("%s : %s\n   lu      %+v\n   attendu %+v", nom, quand, r, a)
				}
				if a.MargeRetour != 0 {
					marges++
				}
				if a.Intervalle != "" {
					rythmes++
				}
				etiquettes += len(a.Etiquettes)
			}
		}
		for _, page := range []string{"/templates/new?depuis=" + src.Nom, "/templates/custom/" + nom} { // copie, puis modification
			_, corps, _ := b.get(c, page)
			v := formulaireVers(t, corps, "/templates/custom")
			v.Set("csrf", b.csrf(c, "/account"))
			b.post(c, "/templates/custom", v)
			verifier(page)
		}
	}
	if marges == 0 || rythmes == 0 || etiquettes == 0 {
		t.Errorf("le test ne prouve rien : %d marges, %d rythmes, %d étiquettes", marges, rythmes, etiquettes)
	}
	// Marge illisible : refusée, saisie gardée.
	_, corps, _ := b.get(c, "/templates/custom/linux-perso")
	v := formulaireVers(t, corps, "/templates/custom")
	v.Set("csrf", b.csrf(c, "/account"))
	v["r_marge"][0] = "beaucoup"
	if _, corps, _ = b.post(c, "/templates/custom", v); !strings.Contains(corps, "marge de retour : nombre attendu") {
		t.Error("marge illisible acceptée")
	}
}

// N° 81 : un groupe dont les sondes sont sans nouvelles n'est ni replié ni
// « Tout va bien ».
func TestGroupeSondesMuettes(t *testing.T) {
	b := nouveauBanc(t)
	var liste []essais.Sonde
	var series []serieTest
	arret := 25*120 - 100 // plus de point depuis 50 min
	for i := range 40 {
		machine, f := "nas", constante(1)
		if i >= 20 {
			machine = "web1"
			f = func(k int) float64 {
				if k > arret {
					return math.NaN()
				}
				return 1
			}
		}
		nom := fmt.Sprintf("TCP %d - %s", 1000+i, machine)
		liste = append(liste, essais.Sonde{Nom: nom, Type: essais.TCP, Cible: fmt.Sprintf("192.168.1.5:%d", 1000+i), Depuis: "lan", Machine: machine})
		series = append(series, serieTest{[]string{"__name__", "mirador_sonde_succes", "instance", "lan", "job", "sondes", "sonde", nom}, f})
	}
	b.machinesApprouvees(t, "nas", "web1")
	if _, err := b.db.Exec(`INSERT INTO machines(nom, statut, type, cree_le, vu_le) VALUES ('lan', 'approuvee', 'collecteur', 1, 1)`); err != nil {
		t.Fatal(err)
	}
	if err := flotte.EnregistrerSondes(t.Context(), b.db, liste, "test", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	b.metriquesSimulees(t, series)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(c, "/probes")
	groupes := strings.Split(corps, `<details class="groupe-sondes"`)[1:]
	if len(groupes) != 2 {
		t.Fatalf("%d groupes, attendu 2", len(groupes))
	}
	g := groupes[0]
	if !strings.Contains(g, "web1") || !strings.Contains(g, `<span class="pastille attention">20 sans nouvelles</span>`) ||
		strings.Contains(g, "Tout va bien") || !strings.HasPrefix(g, " open") || !strings.Contains(g, "TCP 1020") {
		t.Errorf("groupe muet : en tête, ouvert et signalé attendu : %.400s", g)
	}
	if !strings.Contains(groupes[1], "Tout va bien") || strings.HasPrefix(groupes[1], " open") {
		t.Error("groupe sans problème : toujours replié")
	}
}

// N° 82 : au-delà de 200 lignes en 30 s, le direct n'annonce une rafale que
// si des lignes manquent vraiment.
func TestDirectRafaleSeulementSiLignesPerdues(t *testing.T) {
	b := nouveauBanc(t)
	m := b.h.maintenant()
	jx, err := journaux.Ouvrir(journaux.Options{Dossier: t.TempDir(), Maintenant: b.h.maintenant})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = jx.Fermer() })
	b.c.opt.Logs = jx
	f, _ := lireFiltresLogs(url.Values{"periode": {"1h"}}, m)
	suivi := &suiviDirect{vus: map[cleLigneVue]bool{}, debut: m.UnixMilli()}
	depuis, n := m.UnixMilli(), 0
	// ecrire n lignes dans la seconde s, puis relire comme le flux.
	passage := func(s, nb int) (lues int, rafale bool) {
		t.Helper()
		var ls []stockage.Ligne
		for i := range nb {
			ls = append(ls, stockage.Ligne{T: m.UnixMilli() + int64(s)*1000 + int64(i)*999/int64(nb) + 1, Msg: fmt.Sprintf("ligne %d", n), Champs: map[string]string{"host": "web1"}})
			n++
		}
		if err := jx.Ecrire(t.Context(), ls); err != nil {
			t.Fatal(err)
		}
		out, err := b.c.lignesDepuis(t.Context(), f, depuis, m.Add(time.Duration(s+1)*time.Second), suivi)
		if err != nil {
			t.Fatal(err)
		}
		depuis = out.Fin
		for _, l := range out.Lignes {
			if l.Host == "mirador" {
				rafale = true
			} else {
				lues++
			}
		}
		return lues, rafale
	}
	total, avertis := 0, 0
	for s := range 60 { // 10 lignes par seconde : 300 dans la marge relue
		l, r := passage(s, 10)
		total += l
		if r {
			avertis++
		}
	}
	if total != 600 || avertis != 0 {
		t.Errorf("débit régulier : %d lignes sur 600 et %d avertissements, attendu 600 et 0", total, avertis)
	}
	if l, r := passage(60, 250); l != 200 || !r {
		t.Errorf("vraie rafale : %d lignes, avertie %v ; attendu 200 et l'avertissement", l, r)
	}
	if l, r := passage(61, 10); l != 10 || r {
		t.Errorf("après la rafale : %d lignes, avertie %v ; attendu 10 sans avertissement", l, r)
	}
}

// N° 83 : un export incomplet le dit toujours à la dernière ligne.
func TestExportLogsIncompletLeDit(t *testing.T) {
	for _, x := range []struct {
		r journaux.Resultat
		v string
	}{
		{journaux.Resultat{}, ""},
		{journaux.Resultat{Tronque: true}, texteExportLimite},
		{journaux.Resultat{Tronque: true, Arrete: true}, texteExportArrete},
		{journaux.Resultat{Tronque: true, TropLourd: true}, texteExportCoupe},
	} {
		if n := noteExport(x.r); n != x.v {
			t.Errorf("%+v : %q, attendu %q", x.r, n, x.v)
		}
	}
	b := nouveauBanc(t)
	m := b.h.maintenant()
	jx, err := journaux.Ouvrir(journaux.Options{Dossier: t.TempDir(), Maintenant: b.h.maintenant})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = jx.Fermer() })
	b.c.opt.Logs = jx
	c, _ := b.premierAdmin("admin", mdpAdmin)
	ecrire := func(nb int) {
		var ls []stockage.Ligne
		for i := range nb {
			ls = append(ls, stockage.Ligne{T: m.Add(-time.Minute).UnixMilli() + int64(i), Msg: "bonjour", Champs: map[string]string{"host": "web1"}})
		}
		if err := jx.Ecrire(t.Context(), ls); err != nil {
			t.Fatal(err)
		}
	}
	derniere := func(format string) string {
		_, corps, _ := b.get(c, "/logs/export?periode=1h&format="+format)
		l := strings.Split(strings.TrimSpace(corps), "\n")
		return l[len(l)-1]
	}
	ecrire(10)
	for _, f := range []string{"csv", "txt"} {
		if d := derniere(f); !strings.Contains(d, "bonjour") {
			t.Errorf("export complet (%s) : dernière ligne %q", f, d)
		}
	}
	ecrire(exportMax)
	for _, f := range []string{"csv", "txt"} {
		if d := derniere(f); !strings.Contains(d, "Export limité à 10 000 lignes") {
			t.Errorf("export coupé (%s) : dernière ligne %q", f, d)
		}
	}
}

// Audit lu par un compte « lecture » : ce qui vient des pages réservées aux
// administrateurs est masqué partout (page, CSV, Événements, recherche).
func TestAuditMasquePourLecture(t *testing.T) {
	b := nouveauBanc(t)
	adm, _ := b.premierAdmin("admin", mdpAdmin)
	lea := b.connecterLecture(t)
	const envoyeur = "198.51.100.77"
	reserves := []string{"jean@exemple.fr", "203.0.113.9", "2001:db8:5::7", "compta-interne", "rapports@exemple.fr", "imap.exemple.fr",
		"192.0.2.0/24", "2001:db8:9::/48", "192.0.2.44", "198.51.100.200", "bureau-notaire", "bob-local", "portable-lea", "SHA256:essai", "sujet-7f3a", envoyeur}
	for _, x := range [][5]string{
		{"mail_bloquer", "Serveur A · 203.0.113.9, 2001:db8:5::7", "", "fait", ""},
		{"mail_boite_couper", "Serveur A · jean@exemple.fr, compta-interne", "", "boîte compta-interne : refusé par 203.0.113.9", ""},
		{"mail_envoi_refuse", "signature fausse", "", "", envoyeur},
		{"rapports_regles", "rapports@exemple.fr · imap.exemple.fr", "", "", ""},
		{"cyber_accepte", "sudo|web1|bob-local", "", "", ""},
		{"cyber_accepte", "net|203.0.113.9|443", "", "", ""},
		{"cle_ssh_nom", "SHA256:essai : portable-lea", "", "", ""},
		{"ssh_adresse_connue", "192.0.2.44 (toutes les machines)", "", "", ""},
		{"reglages_securite", "securite", `{"echecs":5,"ips":""}`, `{"echecs":7,"ips":"192.0.2.0/24, 2001:db8:9::/48"}`, ""},
		{"utilisateur_oidc_delie", "lea", "sujet-7f3a", "", ""},
		{"blocage_reglages", "", "", `{"actif":true,"exclus":"198.51.100.200 # bureau-notaire","ajouts":[{"ip":"45.0.0.9","jusqu":1767000000,"par":"web:admin"}]}`, ""},
		{"machine_notes", "web1", "", "adresse 10.1.2.3", ""},
	} {
		if err := Auditer(t.Context(), b.db, "web:admin", x[0], x[1], x[2], x[3], x[4], b.h.maintenant()); err != nil {
			t.Fatal(err)
		}
	}
	page := func(cl *http.Client, chemin string) string {
		t.Helper()
		code, corps, _ := b.get(cl, chemin)
		if code != http.StatusOK {
			t.Fatalf("%s : %d", chemin, code)
		}
		return corps
	}
	for _, chemin := range []string{"/audit", "/audit.csv", "/audit?auto=1&periode=tout", "/events"} {
		corps := page(lea, chemin)
		for _, x := range reserves {
			if strings.Contains(corps, x) {
				t.Errorf("%s : %q montré au rôle lecture", chemin, x)
			}
		}
		// L'audit garde son intérêt : action, serveur, auteur, autres lignes.
		for _, x := range []string{"Serveur A · •••", "sudo|•••", "web1"} {
			if !strings.Contains(corps, x) {
				t.Errorf("%s : %q absent pour le rôle lecture", chemin, x)
			}
		}
	}
	corps := page(lea, "/audit")
	for _, x := range []string{"echecs", "10.1.2.3", "45.0.0.9", "réservé aux administrateurs", `<ins>fait</ins>`} {
		if !strings.Contains(corps, x) {
			t.Errorf("audit en lecture : %q devrait rester lisible", x)
		}
	}
	// L'administrateur voit tout, et rien n'a changé dans la base.
	csvAdm := page(adm, "/audit.csv")
	for _, x := range reserves {
		if !strings.Contains(csvAdm, x) {
			t.Errorf("CSV de l'administrateur : %q absent", x)
		}
	}
	if c := page(adm, "/audit"); strings.Contains(c, masqueAudit) || !strings.Contains(c, "jean@exemple.fr") {
		t.Error("audit de l'administrateur masqué")
	}
	if !strings.Contains(page(adm, "/events"), "jean@exemple.fr") {
		t.Error("événements de l'administrateur masqués")
	}
	// Recherche : le nombre de lignes ne laisse pas deviner la valeur.
	lignes := func(cl *http.Client, q string) int {
		t.Helper()
		r := csv.NewReader(strings.NewReader(page(cl, "/audit.csv?q="+url.QueryEscape(q))))
		r.Comma = ';'
		l, err := r.ReadAll()
		if err != nil {
			t.Fatal(err)
		}
		return len(l) - 1
	}
	for _, x := range reserves[:len(reserves)-2] { // sujet (avant) et envoyeur (adresse) : jamais cherchés
		if n := lignes(lea, x); n != 0 {
			t.Errorf("recherche %q en lecture : %d ligne(s) trouvée(s)", x, n)
		}
		if n := lignes(adm, x); n == 0 {
			t.Errorf("recherche %q de l'administrateur : rien trouvé", x)
		}
		if c := page(lea, "/events?element="+url.QueryEscape(x)); strings.Contains(c, "Serveur A") || strings.Contains(c, "sudo|") {
			t.Errorf("événements : %q trouvé en lecture", x)
		}
	}
	for q, n := range map[string]int{"mail_": 3, "10.1.2.3": 1, "web1": 1} {
		if v := lignes(lea, q); v != n {
			t.Errorf("recherche %q en lecture : %d, attendu %d", q, v, n)
		}
	}
}

func TestSansAdresses(t *testing.T) {
	for avant, apres := range map[string]string{
		"boîte jean.dupont+x@mail.exemple.fr: refusée": "boîte •••: refusée",
		"10.0.0.5:443 et 192.0.2.0/24":                 "•••:443 et •••",
		`{"ips":"2001:db8::1/64","echecs":5}`:          `{"ips":"•••","echecs":5}`,
		"vers [2001:db8:0:1:2:3:4:5]:22":               "vers [•••]:22",
		"::1 fe80::1%eth0 ::ffff:192.0.2.1":            "••• ••• •••",
		"à 12:30:05, version 1.2.3, port 22":           "à 12:30:05, version 1.2.3, port 22",
	} {
		if v := sansAdresses(avant); v != apres {
			t.Errorf("%q → %q, attendu %q", avant, v, apres)
		}
	}
}
