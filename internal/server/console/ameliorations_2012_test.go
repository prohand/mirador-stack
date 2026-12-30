// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"net/url"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/notif"
	essais "mirador-stack/internal/sondes"
)

// Notes libres d'une machine (demande du 20/12, SPEC § 248.1) : écrites par
// un administrateur, audit sans le texte, montrées au-dessus des onglets et
// sur la page d'une alerte, refusées au-delà de 4 000 caractères, gardées
// telles que saisies après un refus, interdites aux comptes en lecture.
func TestNotesMachine(t *testing.T) {
	b := nouveauBanc(t)
	adm, _ := b.premierAdmin("admin", mdpAdmin)
	b.machinesApprouvees(t, "nas")
	// Sans notes : bloc dans l'onglet Réglages seulement.
	_, page, _ := b.get(adm, "/machines/nas")
	if !strings.Contains(page, `id="notes"`) || !strings.Contains(page, "Pas de mot de passe ici") {
		t.Fatal("bloc Notes absent pour un administrateur")
	}
	texte := "Baie 2, étagère du haut.\nContact : service info <script>x</script>"
	b.post(adm, "/machines/nas", url.Values{"csrf": {b.csrf(adm, "/machines/nas")}, "action": {"notes"}, "notes": {texte}})
	_, page, _ = b.get(adm, "/machines/nas")
	if !strings.Contains(page, "Baie 2, étagère du haut.") || strings.Contains(page, "<script>x</script>") {
		t.Fatal("notes absentes ou non échappées")
	}
	// Notes écrites : en Vue d'ensemble, avant le panneau Réglages (SPEC § 261).
	if i, j := strings.Index(page, `id="notes"`), strings.Index(page, `data-panneau-onglet="reglages"`); i < 0 || j < 0 || i > j ||
		i < strings.Index(page, `data-panneau-onglet="vue"`) {
		t.Error("notes écrites : bloc attendu dans « Vue d'ensemble »")
	}
	if b.nbAudit("machine_notes") != 1 {
		t.Error("modification des notes non auditée")
	}
	var apres string
	_ = b.db.QueryRow(`SELECT apres FROM audit WHERE action = 'machine_notes'`).Scan(&apres)
	if strings.Contains(apres, "Baie") {
		t.Errorf("le texte des notes ne doit pas être copié dans l'audit : %q", apres)
	}
	// Trop long : refus, saisie gardée, notes d'avant intactes.
	long := strings.Repeat("é", 4001)
	b.post(adm, "/machines/nas", url.Values{"csrf": {b.csrf(adm, "/machines/nas")}, "action": {"notes"}, "notes": {long}})
	_, page, _ = b.get(adm, "/machines/nas")
	if !strings.Contains(page, "Notes trop longues") || !strings.Contains(page, long) {
		t.Errorf("refus des notes trop longues : message %v, saisie %v", strings.Contains(page, "notes trop longues"), strings.Contains(page, long))
	}
	// Page d'une alerte de la machine : notes rappelées.
	r, err := b.db.Exec(`INSERT INTO alertes(regle, etiquettes, gravite, etat, debut, active_le)
		VALUES ('DisquePlein', '{"alertname":"DisquePlein","instance":"nas","severity":"critical"}', 'critical', 'active', 1, 1)`)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := r.LastInsertId()
	if _, page, _ := b.get(adm, "/alerts/"+itoa(id)); !strings.Contains(page, "Notes sur nas") {
		t.Error("notes de la machine absentes de la page de l'alerte")
	}
	// Compte en lecture : notes visibles, pas de formulaire, écriture refusée.
	lea := b.connecterLecture(t)
	_, page, _ = b.get(lea, "/machines/nas")
	if !strings.Contains(page, "Baie 2") || strings.Contains(page, `value="notes"`) {
		t.Error("lecture : notes attendues sans formulaire")
	}
	if code, _, _ := b.post(lea, "/machines/nas", url.Values{"csrf": {b.csrf(lea, "/machines/nas")}, "action": {"notes"}, "notes": {"pirate"}}); code == 303 {
		var n string
		_ = b.db.QueryRow(`SELECT notes FROM machines WHERE nom = 'nas'`).Scan(&n)
		if n == "pirate" {
			t.Error("un compte en lecture a pu changer les notes")
		}
	}
}

// Onglet « Système » (SPEC § 248.2) : tuiles du résumé, bloc des paquets
// ouvert d'office dès qu'un paquet de sécurité attend (sans alerte).
func TestResumeSysteme(t *testing.T) {
	d := donneesMachine{Paquets: &vuePaquets{Nombre: 9, NbSecurite: 1}, Services: &vueServices{NbActifs: 4, NbEchec: 1}}
	tu := resumeSystemeL(&d, "fr")
	if len(tu) != 2 || tu[0].Valeur != "9 à mettre à jour" || tu[0].Classe != "avert" || tu[1].Classe != "critique" || tu[1].Note != "1 en échec" {
		t.Fatalf("tuiles : %+v", tu)
	}
	if tu := resumeSystemeL(&donneesMachine{Paquets: &vuePaquets{}}, "fr"); tu != nil {
		t.Error("un seul bloc : pas de résumé attendu")
	}
	en := resumeSystemeL(&d, "en")
	if en[0].Valeur != "9 to update" || en[1].Valeur != "4 active" {
		t.Errorf("anglais : %+v", en)
	}
}

// Inventaire (SPEC § 248.3) : bloc de la page machine, onglet du parc,
// recherche, export CSV protégé contre les formules, anglais.
func TestInventaire(t *testing.T) {
	b := nouveauBanc(t)
	adm, _ := b.premierAdmin("admin", mdpAdmin)
	b.machinesApprouvees(t, "srv1", "vieux")
	_, _ = b.db.Exec(`UPDATE machines SET version_agent = '0.17.0', site = 'maison'`)
	b.metriquesSimulees(t, []serieTest{
		{[]string{"__name__", "node_dmi_info", "instance", "srv1", "sys_vendor", "Dell Inc.", "product_name", "PowerEdge R720",
			"chassis_type", "23", "board_vendor", "Dell Inc.", "board_name", "0X3D66", "bios_vendor", "Dell Inc.", "bios_version", "2.9.0", "bios_date", "12/06/2019"}, constante(1)},
		{[]string{"__name__", "node_os_info", "instance", "srv1", "id", "debian", "pretty_name", "Debian GNU/Linux 12 (bookworm)", "version_id", "12"}, constante(1)},
		{[]string{"__name__", "node_cpu_info", "instance", "srv1", "cpu", "0", "vendor", "GenuineIntel", "model_name", "=Xeon E5-2650"}, constante(1)},
		{[]string{"__name__", "node_uname_info", "instance", "srv1", "sysname", "Linux", "release", "6.1.0-28-amd64", "machine", "x86_64"}, constante(1)},
		{[]string{"__name__", "node_memory_MemTotal_bytes", "instance", "srv1"}, constante(64 << 30)},
		{[]string{"__name__", "node_cpu_seconds_total", "instance", "srv1", "cpu", "0", "mode", "idle"}, constante(1)},
		{[]string{"__name__", "node_cpu_seconds_total", "instance", "srv1", "cpu", "1", "mode", "idle"}, constante(1)},
	})
	_, page, _ := b.get(adm, "/machines/srv1")
	for _, attendu := range []string{`id="inventaire"`, "PowerEdge R720", "Serveur en baie", "0X3D66", "2019-12-06", "Debian GNU/Linux 12 (bookworm)", "=Xeon E5-2650"} {
		if !strings.Contains(page, attendu) {
			t.Errorf("page machine : %q absent", attendu)
		}
	}
	_, page, _ = b.get(adm, "/inventory")
	if !strings.Contains(page, "PowerEdge R720") || !strings.Contains(page, "1 machine(s) sans inventaire") && !strings.Contains(page, "machine sans inventaire") || !strings.Contains(page, ">vieux<") {
		t.Errorf("onglet Inventaire incomplet")
	}
	if _, page, _ = b.get(adm, "/inventory?q=dell"); !strings.Contains(page, "srv1") {
		t.Error("recherche « dell » : srv1 attendu")
	}
	if _, page, _ = b.get(adm, "/inventory?q=zzz"); strings.Contains(page, "PowerEdge") {
		t.Error("recherche sans résultat : ligne affichée")
	}
	_, csv, h := b.get(adm, "/inventory?format=csv")
	if !strings.HasPrefix(h.Get("Content-Type"), "text/csv") || !strings.Contains(csv, "'=Xeon E5-2650") || !strings.Contains(csv, "68719476736") {
		t.Errorf("CSV : %s", csv)
	}
	// Anglais.
	b.post(adm, "/account/language", url.Values{"csrf": {b.csrf(adm, "/account")}, "langue": {"en"}, "retour": {"/"}})
	if _, page, _ = b.get(adm, "/inventory"); !strings.Contains(page, "Rack server") || !strings.Contains(page, "Vendor and model") {
		t.Error("inventaire en anglais : traductions absentes")
	}
}

// Frise d'une machine (SPEC § 248.4) : alertes, changements et redémarrages
// des 7 jours, en tête de l'onglet Activité ; rien d'ancien ; pas de bloc
// sans événement.
func TestFriseMachine(t *testing.T) {
	b := nouveauBanc(t)
	adm, _ := b.premierAdmin("admin", mdpAdmin)
	b.machinesApprouvees(t, "web1", "calme")
	m := b.h.maintenant()
	_, _ = b.db.Exec(`INSERT INTO alertes(regle, etiquettes, gravite, etat, debut, active_le, fin) VALUES
		('CpuEleve', '{"alertname":"CpuEleve","instance":"web1"}', 'warning', 'resolue', ?, ?, ?),
		('Vieille', '{"alertname":"Vieille","instance":"web1"}', 'critical', 'resolue', ?, ?, ?)`,
		m.Add(-30*time.Hour).UnixMilli(), m.Add(-30*time.Hour).UnixMilli(), m.Add(-29*time.Hour).UnixMilli(),
		m.Add(-20*24*time.Hour).UnixMilli(), m.Add(-20*24*time.Hour).UnixMilli(), m.Add(-19*24*time.Hour).UnixMilli())
	_, _ = b.db.Exec(`INSERT INTO changements(machine, le, type, detail) VALUES ('web1', ?, 'redemarrage', 'Machine redémarrée'), ('web1', ?, 'paquets', 'openssl 3.0.15-1 → 3.0.15-2')`,
		m.Add(-50*time.Hour).Unix(), m.Add(-3*time.Hour).Unix())
	_, page, _ := b.get(adm, "/machines/web1")
	i := strings.Index(page, `id="frise-machine"`)
	if i < 0 {
		t.Fatal("frise absente")
	}
	frise := page[i:]
	frise = frise[:strings.Index(frise, "</section>")]
	for _, attendu := range []string{`class="g-warning"`, `class="c-redemarrage"`, `class="c-changement"`, "openssl", `href="#changements"`} {
		if !strings.Contains(frise, attendu) {
			t.Errorf("frise : %q absent", attendu)
		}
	}
	if strings.Contains(frise, "Vieille") || strings.Contains(frise, "g-critical") {
		t.Error("alerte de plus de 7 jours dessinée")
	}
	if _, page, _ := b.get(adm, "/machines/calme"); strings.Contains(page, `id="frise-machine"`) {
		t.Error("frise vide affichée")
	}
}

// Calendrier (SPEC § 248.5) : maintenance récurrente placée chaque jour
// voulu, fenêtre qui passe minuit sur deux jours, silence en cours, grille du
// lundi au dimanche, mois borné à ±2 ans.
func TestCalendrier(t *testing.T) {
	loc := fuseau.Load()
	maintenant := time.Date(2026, 12, 20, 10, 0, 0, 0, loc) // dimanche
	rec := &notif.Recurrence{Rythme: "semaine", Jours: []string{"dim"}, Heure: "23:00", Duree: alertes.Duree(2 * time.Hour), Fuseau: loc.String()}
	if err := rec.Valider(); err != nil {
		t.Fatal(err)
	}
	maints := []notif.Maintenance{{ID: 1, Cible: "machine:nas", Recurrence: rec}}
	sil := []notif.Silence{{ID: 2, Selecteur: `{instance="web1",alertname="CpuEleve"}`, Debut: maintenant.Add(-time.Hour), Fin: maintenant.Add(time.Hour)}}
	c := calendrierL("fr", "", sil, maints, maintenant)
	if c.Titre != "décembre 2026" || len(c.Semaines) != 5 || c.Semaines[0][0].Num != 30 || !c.Semaines[0][0].HorsMois {
		t.Fatalf("grille : %s, %d semaines, premier jour %d", c.Titre, len(c.Semaines), c.Semaines[0][0].Num)
	}
	// Dimanche 20/12 : maintenance de 23:00 et silence en cours ; lundi 21 : suite « … ».
	dim, lun := c.Semaines[2][6], c.Semaines[3][0]
	if dim.Num != 20 || !dim.Aujourdhui || len(dim.Elements) != 2 {
		t.Fatalf("dimanche 20 : %+v", dim)
	}
	var vuMaint, vuSilence bool
	for _, e := range dim.Elements {
		vuMaint = vuMaint || (e.Classe == "maint" && e.Heure == "23:00" && e.Texte == "nas")
		vuSilence = vuSilence || (e.Classe == "silence" && e.EnCours && e.Texte == "web1 · CPU élevé")
	}
	if !vuMaint || !vuSilence {
		t.Errorf("dimanche 20 : %+v", dim.Elements)
	}
	if lun.Num != 21 || len(lun.Elements) != 1 || lun.Elements[0].Heure != "…" {
		t.Errorf("lundi 21 (fin de la fenêtre de la veille) : %+v", lun.Elements)
	}
	// Grille du lundi 30/11 au dimanche 03/01 : dimanches 29/11 (fin le
	// 30 à 01:00), 6, 13, 20, 27/12 et 03/01.
	if c.NbMaint != 6 {
		t.Errorf("fenêtres de maintenance comptées : %d, 6 attendues", c.NbMaint)
	}
	// Mois hors bornes : mois courant.
	if c := calendrierL("en", "2031-01", nil, nil, maintenant); c.Titre != "December 2026" {
		t.Errorf("mois borné : %s", c.Titre)
	}
	if c := calendrierL("fr", "2027-02", nil, nil, maintenant); c.Titre != "février 2027" || c.Semaines[0][0].Num != 1 {
		t.Errorf("février 2027 : %s, premier %d", c.Titre, c.Semaines[0][0].Num)
	}
}

// Failles corrigées (SPEC § 248.7) : réglage désactivé par défaut ; activé,
// la page de la machine montre les CVE lues en base, la plus grave d'abord,
// sans rien demander dehors à l'ouverture.
func TestFaillesPaquets(t *testing.T) {
	b := nouveauBanc(t)
	pq := func(nom, src, avant, apres, sec string) []string {
		l := []string{"__name__", "apt_upgrade_package", "instance", "web1", "package", nom, "from", avant, "to", apres, "security", sec}
		if src != "" {
			l = append(l, "source", src)
		}
		return l
	}
	b.metriquesSimulees(t, []serieTest{
		{[]string{"__name__", "node_cpu_seconds_total", "instance", "web1", "cpu", "0", "mode", "idle"}, func(k int) float64 { return float64(k) * 25 }},
		{[]string{"__name__", "node_os_info", "instance", "web1", "id", "debian", "version_id", "12", "pretty_name", "Debian GNU/Linux 12 (bookworm)"}, constante(1)},
		{[]string{"__name__", "apt_upgrades_pending", "instance", "web1"}, constante(3)},
		{[]string{"__name__", "apt_upgrades_security_pending", "instance", "web1"}, constante(2)},
		{pq("libssl3", "openssl", "3.0.11-1~deb12u2", "3.0.15-1~deb12u1", "1"), constante(1)},
		{pq("libexpat1", "", "2.5.0-1", "2.5.0-1+deb12u1", "1"), constante(1)},
		{pq("tzdata", "", "2025a", "2025b", "0"), constante(1)},
	})
	b.machinesApprouvees(t, "web1")
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	ctx := context.Background()
	if _, err := b.c.db.ExecContext(ctx, `INSERT INTO cve_paquets(ecosysteme, paquet, avant, apres, corrigees, verifie_le, vu_le)
		VALUES ('Debian:12', 'openssl', '3.0.11-1~deb12u2', '3.0.15-1~deb12u1', 'DEBIAN-CVE-2024-0727 DEBIAN-CVE-2024-9143', 1, 1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := b.c.db.ExecContext(ctx, `INSERT INTO cve_gravites(id, gravite, score, lu_le) VALUES
		('DEBIAN-CVE-2024-0727', 'moyenne', 5.5, 1), ('DEBIAN-CVE-2024-9143', 'haute', 0, 1)`); err != nil {
		t.Fatal(err)
	}
	// Désactivé : pas de colonne.
	_, page, _ := b.get(cl, "/machines/web1")
	if strings.Contains(page, "Failles corrigées") {
		t.Error("colonne des failles alors que le réglage est désactivé")
	}
	_, page, _ = b.get(cl, cheminFonctions)
	if !strings.Contains(page, `id="cve"`) || !strings.Contains(page, "api.osv.dev") {
		t.Error("OSV absent de Réglages › Fonctions")
	}
	b.post(cl, "/settings/features", url.Values{"csrf": {b.csrf(cl, "/settings/features")}, "action": {"fonctions"}, "cve": {"1"}})
	_, page, _ = b.get(cl, "/machines/web1")
	pqs := blocDetails(page, `id="paquets"`)
	for _, attendu := range []string{"Failles corrigées", "(openssl)", "2 CVE · gravité haute",
		`href="https://security-tracker.debian.org/tracker/CVE-2024-9143"`, "gravité moyenne · 5,5", "pas encore vérifié"} {
		if !strings.Contains(pqs, attendu) {
			t.Errorf("bloc Paquets : %q absent", attendu)
		}
	}
	if strings.Index(pqs, "CVE-2024-9143") > strings.Index(pqs, "CVE-2024-0727") {
		t.Error("la faille la plus grave d'abord")
	}
	// Décoché : tout est effacé.
	b.post(cl, "/settings/features", url.Values{"csrf": {b.csrf(cl, "/settings/features")}, "action": {"fonctions"}})
	var n int
	if err := b.c.db.QueryRowContext(ctx, `SELECT count(*) FROM cve_paquets`).Scan(&n); err != nil || n != 0 {
		t.Errorf("décoché : %d lignes gardées (%v)", n, err)
	}
}

// Chemin réseau d'une sonde (SPEC § 248.8) : dernière trace sur la fiche
// (la plus récente des deux), bouton pour une sonde du serveur, refusé
// pour une sonde de collecteur.
func TestCheminSonde(t *testing.T) {
	b := nouveauBanc(t)
	ctx := context.Background()
	m := b.h.maintenant()
	ancienne, recente := itoa(m.Add(-3*time.Hour).Unix()), itoa(m.Add(-time.Hour).Unix())
	saut := func(trace, n, adr string) []string {
		return []string{"__name__", "mirador_sonde_trace_saut", "instance", "mirador-server", "job", "sondes", "sonde", "Site", "trace", trace, "saut", n, "adresse", adr}
	}
	b.metriquesSimulees(t, []serieTest{
		{[]string{"__name__", "mirador_sonde_succes", "instance", "mirador-server", "sonde", "Site"}, constante(0)},
		{[]string{"__name__", "mirador_sonde_trace_atteinte", "instance", "mirador-server", "job", "sondes", "sonde", "Site", "trace", ancienne}, constante(1)},
		{saut(ancienne, "01", "192.0.2.99"), constante(0.001)},
		{[]string{"__name__", "mirador_sonde_trace_atteinte", "instance", "mirador-server", "job", "sondes", "sonde", "Site", "trace", recente}, constante(0)},
		{saut(recente, "01", "192.0.2.1"), constante(0.0004)},
		{saut(recente, "02", "*"), constante(0)},
		{saut(recente, "03", "198.51.100.7"), constante(0.023)},
	})
	if _, err := b.c.db.Exec(`INSERT INTO machines(nom, statut, type, cree_le, vu_le) VALUES ('collecteur-lan', 'approuvee', 'collecteur', 1, 1)`); err != nil {
		t.Fatal(err)
	}
	if err := flotte.EnregistrerSondes(ctx, b.c.db, []essais.Sonde{
		{Nom: "Site", Type: essais.HTTP, Cible: "https://exemple.fr/", Depuis: "serveur"},
		{Nom: "Lan", Type: essais.TCP, Cible: "192.168.1.5:22", Depuis: "collecteur-lan"},
	}, "test", m); err != nil {
		t.Fatal(err)
	}
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	_, page, _ := b.get(cl, "/probes/Site")
	for _, attendu := range []string{`id="chemin"`, "cible pas atteinte", `<li value="1"><code>` + string(avecFiches("192.0.2.1")) + `</code> <small class="doux">0,4 ms</small>`,
		`<li value="2"><span class="doux">*</span>`, "198.51.100.7", `action="/probes/Site/trace"`} {
		if !strings.Contains(page, attendu) {
			t.Errorf("fiche de la sonde : %q absent", attendu)
		}
	}
	if strings.Contains(page, "192.0.2.99") {
		t.Error("ancienne trace affichée")
	}
	b.post(cl, "/probes/Site/trace", url.Values{"csrf": {b.csrf(cl, "/probes/Site")}})
	select {
	case nom := <-flotte.TracesServeur():
		if nom != "Site" {
			t.Errorf("trace demandée pour %q", nom)
		}
	default:
		t.Error("trace non demandée")
	}
	// Sonde d'un collecteur : pas de bouton, demande refusée.
	_, page, _ = b.get(cl, "/probes/Lan")
	if strings.Contains(page, `/probes/Lan/trace`) {
		t.Error("bouton de trace pour une sonde de collecteur")
	}
	b.post(cl, "/probes/Lan/trace", url.Values{"csrf": {b.csrf(cl, "/probes/Lan")}})
	select {
	case <-flotte.TracesServeur():
		t.Error("trace demandée pour une sonde de collecteur")
	default:
	}
}
