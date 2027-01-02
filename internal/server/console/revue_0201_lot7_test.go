// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/logalertes"
	"mirador-stack/internal/server/messagerie"
	"mirador-stack/internal/server/notif"
	"mirador-stack/internal/server/stockage"
	"mirador-stack/internal/server/stockage/journaux"
)

// Corrections de la revue du 02/01/2027, interface web (fichiers g à p).

func (b *banc) poserLogs(t *testing.T, ls []stockage.Ligne) {
	t.Helper()
	jx, err := journaux.Ouvrir(journaux.Options{Dossier: t.TempDir(), Maintenant: b.h.maintenant})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = jx.Fermer() })
	b.c.opt.Logs = jx
	if err := jx.Ecrire(t.Context(), ls); err != nil {
		t.Fatal(err)
	}
}

// N° 14 : les pages trient leur liste ; celle gardée en mémoire n'est pas à elles.
func TestRequetesMemoirePasTriee(t *testing.T) {
	b := nouveauBanc(t)
	var s []serieTest
	for i := range 40 {
		s = append(s, serieTest{[]string{"__name__", "essai_place", "instance", fmt.Sprintf("m%02d", i)}, constante(float64(i))})
	}
	b.metriquesSimulees(t, s)
	m := b.h.maintenant()
	abimer := func(l []alertes.Echantillon) {
		for i := range l {
			l[i].Valeur = -1
		}
	}
	intact := func(quand string) {
		t.Helper()
		l, err := b.c.instant(t.Context(), "essai_place", m)
		if err != nil || len(l) != 40 || slices.ContainsFunc(l, func(e alertes.Echantillon) bool { return e.Valeur < 0 }) {
			t.Errorf("%s : liste en mémoire changée par une page (%d lignes, %v)", quand, len(l), err)
		}
	}
	premiere, _ := b.c.instant(t.Context(), "essai_place", m)
	abimer(premiere)
	intact("après le calcul")
	deuxieme, _ := b.c.instant(t.Context(), "essai_place", m)
	abimer(deuxieme)
	intact("après une lecture en mémoire")

	// Plusieurs personnes à la fois (à lancer aussi avec -race).
	tab := &Tableau{Periode: "1h"}
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() { b.c.verifierRequete(t.Context(), i18n.FR, tab, "essai_place", "", m) })
	}
	wg.Wait()
	intact("après quatre pages à la fois")
}

// N° 10 : « Rétablir les valeurs par défaut » ne coupe pas les envois.
func TestNotificationsDefautGardeLeReste(t *testing.T) {
	b := nouveauBanc(t)
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	ctx := t.Context()
	r, err := notif.LireReglages(ctx, b.db)
	if err != nil {
		t.Fatal(err)
	}
	r.Mode, r.Lien, r.Fuseau, r.Langue = notif.Actif, "https://mirador.exemple.fr", "America/New_York", "en"
	r.Modeles = map[string]notif.Modele{notif.ModeleAlerte: {Corps: "à moi"}}
	r.ReglesPanne, r.GrouperPar = []string{"MaPanne"}, []string{"site"}
	r.SansExtraitsLogs = true
	r.Canaux.Ntfy = &notif.Ntfy{Actif: true, URL: "https://ntfy.exemple.fr/sujet"}
	r.Canaux.Principal = notif.NomNtfy
	if err := notif.EcrireReglages(ctx, b.db, r, b.c.opt.Cle, "web:admin", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	b.post(cl, "/settings/notifications", url.Values{"csrf": {b.csrf(cl, "/settings/notifications")}, "action": {"defaut"}})
	n, err := notif.LireReglages(ctx, b.db)
	if err != nil {
		t.Fatal(err)
	}
	if n.Mode != notif.Actif || n.Lien != r.Lien || n.Fuseau != r.Fuseau || n.Langue != "en" || len(n.Modeles) != 1 ||
		!slices.Equal(n.ReglesPanne, r.ReglesPanne) || n.Canaux.Principal != notif.NomNtfy {
		t.Errorf("perdu : mode=%q lien=%q fuseau=%q langue=%q modèles=%d panne=%v principal=%q", n.Mode, n.Lien, n.Fuseau, n.Langue, len(n.Modeles), n.ReglesPanne, n.Canaux.Principal)
	}
	if slices.Equal(n.GrouperPar, r.GrouperPar) || n.SansExtraitsLogs {
		t.Errorf("pas remis par défaut : %v %v", n.GrouperPar, n.SansExtraitsLogs)
	}
}

// N° 11, 58 et 65 : ce qui suit une machine renommée depuis l'interface.
func TestRenommerSuitLogsEtAlertes(t *testing.T) {
	b := nouveauBanc(t)
	admin, secret := b.premierAdmin("admin", mdpAdmin)
	m := b.h.maintenant()
	suivi := &logalertes.Suivi{}
	b.c.opt.LogAlertes = suivi
	b.poserLogs(t, []stockage.Ligne{
		{T: m.Add(-3 * time.Minute).UnixMilli(), Msg: "LIGNEVIEUX", Champs: map[string]string{"host": "vieux", "job": "journal"}},
		{T: m.Add(-2 * time.Minute).UnixMilli(), Msg: "LIGNEAUTRE", Champs: map[string]string{"host": "autre", "job": "journal"}},
	})
	b.executer(t, `INSERT INTO machines(nom, statut, type, site, groupe, cree_le, vu_le) VALUES
		('vieux', 'approuvee', 'agent', 'paris', 'web', 1, ?1), ('autre', 'approuvee', 'agent', 'lyon', 'web', 1, ?1)`, m.Unix())
	poser := func(id int, machine string, debut time.Time) {
		b.executer(t, `INSERT INTO alertes(id, regle, etiquettes, gravite, etat, debut, active_le, fin) VALUES (?, 'DisquePlein', ?, 'critical', 'resolue', ?, ?, ?)`,
			id, `{"alertname":"DisquePlein","instance":"`+machine+`"}`, debut.UnixMilli(), debut.UnixMilli(), debut.Add(time.Minute).UnixMilli())
	}
	poser(1, "vieux", m.Add(-5*time.Hour))
	poser(2, "autre", m.Add(-5*time.Hour))
	// Une machine supprimée s'appelait déjà « vieux » : son alerte reste cachée.
	poser(3, "vieux", m.Add(-50*time.Hour))
	b.executer(t, `INSERT INTO noms_supprimes(nom, le) VALUES ('vieux', ?)`, m.Add(-40*time.Hour).UnixMilli())
	b.executer(t, `INSERT INTO alertes_logs(nom, requete, seuil, minutes, gravite, par, modifie_le) VALUES ('err', 'host=vieux&level=err%2B', 1, 5, 'warning', 'a', 1), ('sauf', 'q=erreur&sans=host%3Avieux', 1, 5, 'warning', 'a', 1)`)

	b.executer(t, `INSERT INTO recherches_logs(utilisateur_id, nom, requete, cree_le) SELECT id, 'la mienne', 'host=vieux&periode=24h', 1 FROM utilisateurs WHERE nom = 'admin'`)
	lea, _ := b.compteAvec2FA(admin, secret, "lea", "lecture", "mot de passe de lea")
	b.h.avancer(31 * time.Second)
	b.post(admin, "/users", url.Values{"csrf": {b.csrf(admin, "/users")}, "action": {"perimetre"}, "nom": {"lea"}, "perimetre": {"site:paris"}, "code": {b.code(secret)}})
	b.h.avancer(31 * time.Second)
	_, apercu, _ := b.get(admin, "/machines/vieux/rename?nouveau=neuf")
	if strings.Contains(apercu, "À corriger à la main") || !strings.Contains(apercu, "2 alertes sur les logs") || !strings.Contains(apercu, "1 recherche de logs enregistrée") {
		t.Error("aperçu : les alertes et recherches de logs suivent toutes seules")
	}
	b.post(admin, "/machines/vieux", url.Values{"csrf": {b.csrf(admin, "/machines/vieux/rename?nouveau=neuf")}, "action": {"renommer"}, "nouveau": {"neuf"}, "code": {b.code(secret)}})

	var l1, l2, l3 string
	_ = b.db.QueryRow(`SELECT requete FROM alertes_logs WHERE nom = 'err'`).Scan(&l1)
	_ = b.db.QueryRow(`SELECT requete FROM alertes_logs WHERE nom = 'sauf'`).Scan(&l2)
	_ = b.db.QueryRow(`SELECT requete FROM recherches_logs`).Scan(&l3)
	if l1 != "host=neuf&level=err%2B" || l2 != "q=erreur&sans=host%3Aneuf" || l3 != "host=neuf&periode=24h" {
		t.Errorf("adresses : %s ; %s ; %s", l1, l2, l3)
	}
	// Le suivi des lignes en cours aussi, tout de suite.
	suivi.Lignes([]stockage.Ligne{{T: b.h.maintenant().UnixMilli(), Msg: "panne", Champs: map[string]string{"host": "neuf", "level": "err"}}}, b.h.maintenant())
	if d := suivi.Depassements(b.h.maintenant()); len(d) != 1 || d[0].Regle != "err" {
		t.Errorf("l'alerte ne suit pas les nouvelles lignes : %+v", d)
	}
	// Exclure la machine : ses lignes d'avant aussi.
	_, avec, _ := b.get(admin, "/logs?host=neuf&periode=1h")
	_, sans, _ := b.get(admin, "/logs?sans=host:neuf&periode=1h")
	if !strings.Contains(avec, "LIGNEVIEUX") || strings.Contains(sans, "LIGNEVIEUX") || !strings.Contains(sans, "LIGNEAUTRE") {
		t.Error("« sans=host:neuf » laisse les lignes de l'ancien nom")
	}

	// Compte limité à paris : l'alerte d'avant reste à lui, pas les autres.
	for id, attendu := range map[string]int{"1": http.StatusOK, "2": http.StatusNotFound, "3": http.StatusNotFound} {
		if code, _, _ := b.get(lea, "/alerts/"+id); code != attendu {
			t.Errorf("compte limité, alerte %s : %d, attendu %d", id, code, attendu)
		}
	}
	for _, page := range []string{"/alerts", "/alerts?machine=neuf", "/alerts?machine=vieux", "/machines/neuf"} {
		_, corps, _ := b.get(lea, page)
		if !strings.Contains(corps, `/alerts/1"`) || strings.Contains(corps, `/alerts/2"`) || strings.Contains(corps, `/alerts/3"`) {
			t.Errorf("compte limité, %s : alerte 1 attendue, et elle seule", page)
		}
	}
	// Courbe : bande d'alerte sous l'ancien nom.
	if a := b.c.annotationsMachine(t.Context(), "neuf", m.Add(-6*time.Hour), m); a == nil || len(a.Alertes) != 1 {
		t.Errorf("courbe : %+v", a)
	}

	// Machine d'un autre site qui porte aujourd'hui l'ancien nom (refusé par
	// l'interface, forcé ici) : ses alertes ne sont jamais montrées.
	b.executer(t, `INSERT INTO machines(nom, statut, type, site, cree_le, vu_le) VALUES ('vieux', 'approuvee', 'agent', 'lyon', 1, 1)`)
	poser(4, "vieux", m.Add(-time.Minute))
	if code, _, _ := b.get(lea, "/alerts/4"); code != http.StatusNotFound {
		t.Errorf("alerte d'une autre machine ouverte au compte limité : %d", code)
	}
	if _, corps, _ := b.get(lea, "/alerts"); strings.Contains(corps, `/alerts/4"`) {
		t.Error("alerte d'une autre machine dans la liste du compte limité")
	}
}

// Un périmètre vide ne trouve aucune alerte (une liste nil les montrerait toutes).
func TestPerimetreVideSansAlerte(t *testing.T) {
	if l := (&perimetreReq{}).nomsHistorique(); l == nil || len(l) != 0 {
		t.Errorf("noms cherchés : %#v", l)
	}
}

// N° 15 : le nom court ne mélange pas deux machines.
func TestSauvegardeCouverteNomCourt(t *testing.T) {
	cv := couvertes([]ligneSauv{{Machine: "192.168.1.5"}, {Machine: "srv.paris"}, {Machine: "Web1"}, {Machine: "db.exemple.lan"}}, nil, nil)
	for nom, attendu := range map[string]bool{
		"srv.paris": true, "SRV.Paris": true, "192.168.1.5": true, "web1": true,
		"web1.exemple.lan": true, "db": true, "db.exemple.lan": true, // écrit avec ou sans son domaine
		"srv.lyon": false, "192.168.1.9": false, "192": false, "db.autre.lan": false, "web2": false,
	} {
		if estCouverte(cv, nom) != attendu {
			t.Errorf("%s : couverte=%v, attendu %v", nom, !attendu, attendu)
		}
	}
}

// N° 66 : la recherche d'Intégrations ne filtre pas les sauvegardes.
func TestIntegrationsRechercheSauvegardes(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	m := b.h.maintenant()
	b.machinesApprouvees(t, "web1")
	tache := []string{"instance", "web1", "source", "systemd", "tache", "restic-nuit.timer"}
	b.metriquesSimulees(t, []serieTest{
		{append([]string{"__name__", "mirador_tache_fin_timestamp_seconds"}, tache...), constante(float64(m.Unix() - 3600))},
		{append([]string{"__name__", "mirador_tache_code"}, tache...), constante(0)}})
	b.executer(t, `INSERT INTO taches(cle, source, machine, nom, periode, marge, gravite, cree_le) VALUES ('web1|systemd|restic-nuit.timer', 'systemd', 'web1', 'restic-nuit.timer', 86400, 3600, 'warning', 1)`)
	for _, page := range []string{"/integrations", "/integrations?q=sauvegardes"} {
		_, corps, _ := b.get(c, page)
		_, famille, _ := strings.Cut(corps, `data-int-famille="Sauvegardes"`)
		if !strings.Contains(famille, "1 en service") || !strings.Contains(famille, "Autres outils") {
			t.Errorf("%s : carte « Autres outils » en service absente", page)
		}
	}
}

// N° 59 : « Voir autour » sur une machine très bavarde.
func TestLogsAutourPremiereMinuteDeborde(t *testing.T) {
	b := nouveauBanc(t)
	m := b.h.maintenant().Add(-30 * time.Minute)
	var ls []stockage.Ligne
	for i := range 3000 {
		ls = append(ls, stockage.Ligne{T: m.Add(time.Duration(i) * 15 * time.Millisecond).UnixMilli(), Msg: fmt.Sprintf("ligne%05d", i), Champs: map[string]string{"host": "web1", "job": "journal"}})
	}
	b.poserLogs(t, ls)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.get(c, "/logs?"+url.Values{"autour": {fmt.Sprint(m.Add(1500 * time.Millisecond).UnixMilli())}, "host": {"web1"}}.Encode())
	for _, l := range []string{"ligne00080", "ligne00099", "ligne00100", "ligne00101", "ligne00120"} {
		if !strings.Contains(corps, l) {
			t.Errorf("%s absente autour de ligne00100", l)
		}
	}
	if strings.Contains(corps, "ligne00121") || strings.Contains(corps, "ligne00079") {
		t.Error("plus de 20 lignes de chaque côté")
	}
}

// N° 60 : anciennes adresses « mots= » et « contient= ».
func TestRechercheGardeMotsEtContient(t *testing.T) {
	s, f, err := requeteAlerte("mots=203.0.113.7&contient=refus&host=web1&periode=24h")
	if err != nil || s != "contient=refus&host=web1&mots=203.0.113.7" || f.Mots != "203.0.113.7" || f.Contient != "refus" {
		t.Errorf("%q %+v %v", s, f, err)
	}
}

// N° 61 : un texte sans aucun mot est refusé, sauf pour l'alerte déjà là.
func TestAlerteLogsSansMot(t *testing.T) {
	for brut, permis := range map[string]bool{"q=---": false, "q=%21%21%21": false, "host=web1&q=---": false, "mots=%3F": false,
		"q=%22---%22": true, "q=erreur+---": true, "host=web1": true} {
		if _, _, err := requeteNouvelleAlerte(brut); (err == nil) != permis {
			t.Errorf("%s : %v, permis attendu %v", brut, err, permis)
		}
	}
	b := nouveauBanc(t)
	b.c.opt.LogAlertes = &logalertes.Suivi{}
	b.poserLogs(t, nil)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	b.executer(t, `INSERT INTO alertes_logs(id, nom, requete, seuil, minutes, gravite, par, modifie_le) VALUES (7, 'ancienne', 'q=---', 5, 5, 'warning', 'a', 1)`)
	envoi := url.Values{"csrf": {b.csrf(c, "/logs/alerts")}, "action": {"modifier"}, "id": {"7"}, "nom": {"ancienne"}, "requete": {"q=---"}, "seuil": {"9"}, "minutes": {"5"}, "gravite": {"warning"}}
	b.post(c, "/logs/alerts", envoi)
	var seuil int
	if _ = b.db.QueryRow(`SELECT seuil FROM alertes_logs WHERE id = 7`).Scan(&seuil); seuil != 9 {
		t.Errorf("seuil de l'alerte déjà enregistrée : %d, attendu 9", seuil)
	}
	envoi.Set("action", "ajouter")
	envoi.Set("nom", "nouvelle")
	b.post(c, "/logs/alerts", envoi)
	var n int
	if _ = b.db.QueryRow(`SELECT count(*) FROM alertes_logs`).Scan(&n); n != 1 {
		t.Errorf("nouvelle alerte sans mot acceptée (%d alertes)", n)
	}
}

// N° 62 : le jour de fin est écrit s'il est différent.
func TestPeriodeEnClair(t *testing.T) {
	de := time.Date(2027, 1, 1, 22, 0, 0, 0, time.UTC)
	for duree, attendu := range map[time.Duration]string{time.Hour: "01/01 22:00 → 23:00", 5 * time.Hour: "01/01 22:00 → 02/01 03:00", 48 * time.Hour: "01/01 22:00 → 03/01 22:00"} {
		if s := periodeEnClair(de, de.Add(duree), time.UTC); s != attendu {
			t.Errorf("%s : %q, attendu %q", duree, s, attendu)
		}
	}
}

// N° 67 : machine au nom à point, seuil du modèle tracé.
func TestSeuilModeleNomAPoint(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "web1", "srv.lan")
	b.executer(t, `INSERT INTO modeles_attribues(portee, modele, etat, parametres, modifie_par, modifie_le) SELECT 'machine:'||id, 'linux', 'actif', '{}', 'x', 1 FROM machines`)
	for nom, attendu := range map[string]bool{"web1": true, "srv.lan": true, "web1|srv.lan": false, ".*": false, ".+": false, "": false} {
		if v := b.c.seuilModele(t.Context(), &SeuilModele{Modele: "linux", Parametre: "cpu_pct"}, nom); (v != nil) != attendu {
			t.Errorf("%q : seuil %v, attendu %v", nom, v != nil, attendu)
		}
	}
}

// N° 68 : l'aperçu d'un canal montre ce qui part vraiment.
func TestApercuModeleGeneral(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	r, err := notif.LireReglages(t.Context(), b.db)
	if err != nil {
		t.Fatal(err)
	}
	r.Modeles = map[string]notif.Modele{notif.ModeleAlerte: {Corps: "LEGENERAL"}, notif.CleModele(notif.ModeleAlerte, notif.NomOlvid): {Corps: "POUROLVID"}}
	if err := notif.EcrireReglages(t.Context(), b.db, r, b.c.opt.Cle, "web:admin", b.h.maintenant()); err != nil {
		t.Fatal(err)
	}
	panneau := func(corps, canal string) string {
		_, p, _ := strings.Cut(corps, `id="apercu-`+canal+`"`)
		p, _, _ = strings.Cut(p, `data-panneau-onglet=`)
		return p
	}
	for _, canal := range []string{"", notif.NomTelegram, notif.NomOlvid} {
		_, corps, _ := b.get(c, "/settings/notifications/templates?type=alerte&canal="+canal)
		if !strings.Contains(panneau(corps, notif.NomTelegram), "LEGENERAL") || !strings.Contains(panneau(corps, notif.NomOlvid), "POUROLVID") {
			t.Errorf("canal %q : aperçu différent de l'envoi", canal)
		}
	}
}

// N° 69 : l'essai du masquage découpe par ligne, comme l'enregistrement.
func TestEssaiMasquageParLigne(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	_, corps, _ := b.post(c, "/settings/agents/masking", url.Values{"csrf": {b.csrf(c, "/settings/agents")}, "portee": {"defaut"},
		"perso": {"Jean Dupont\r\n[A-Z]{2,4}[0-9]+"}, "ligne": {"client Jean Dupont AB1234 fin"}})
	if !strings.Contains(corps, "client *** *** fin") {
		i := strings.Index(corps, "client ")
		t.Errorf("essai : %q", corps[max(i, 0):max(i, 0)+60])
	}
}

// N° 70 : le lien de retour mène à une page.
func TestSauvegardeIntrouvableLien(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	q := "/settings/backups"
	if code, _, _ := b.get(c, q); code != http.StatusOK {
		t.Fatalf("%s : %d", q, code)
	}
	_, corps, _ := b.get(c, "/settings/backups/download/mirador-20270101-000000.sauvegarde")
	if strings.Contains(corps, `"/settings/backup"`) {
		t.Error("lien vers une page qui n'existe pas")
	}
}

// Doute prouvé : un réglage non relu n'est jamais réécrit par-dessus.
func TestReglageNonReluPasEcrase(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "web1")
	c, _ := b.premierAdmin("admin", mdpAdmin)
	lire := func(cle string) (v string) {
		_ = b.db.QueryRow(`SELECT valeur FROM reglages WHERE cle = ?`, cle).Scan(&v)
		return v
	}
	// Contenu abîmé : chaque formulaire ne change qu'une ligne, le reste doit rester.
	for _, x := range []struct {
		cle, valeur, page, action string
		v                         url.Values
	}{
		{cleCouverture, `{"actif":"abîmé","exclus":{"nas":"voulu"}}`, "/backups", "/backups", url.Values{"action": {"couverture"}, "actif": {"1"}}},
		{cleObjectifs, `{"m:nas":99.9,"m:web1":"abîmé"}`, "/uptime", "/uptime", url.Values{"cle": {"m:web1"}, "objectif": {"99,5"}}},
		{cleEtiquettes, `{"m:nas":{"role":"sauvegarde"},"m:web1":"abîmé"}`, "/uptime", "/labels", url.Values{"element": {"m:web1"}, "etiquettes": {"role=web"}}},
		{cleStatut, `{"applications":"abîmé","jeton":"un-jeton"}`, "/settings/status-page", "/settings/status-page", url.Values{"action": {"enregistrer"}, "titre": {"x"}}},
		{"config_agent:defaut", `{"collecteur":{"snmp":true}`, "/settings/agents", "/settings/agents", url.Values{"portee": {"defaut"}}},
	} {
		b.executer(t, `INSERT INTO reglages(cle, valeur, modifie_le) VALUES (?1, ?2, 1) ON CONFLICT(cle) DO UPDATE SET valeur = ?2`, x.cle, x.valeur)
		x.v.Set("csrf", b.csrf(c, x.page))
		code, _, _ := b.post(c, x.action, x.v)
		if code == http.StatusNotFound || code == http.StatusForbidden {
			t.Errorf("%s : formulaire non essayé (%d)", x.action, code)
		}
		if lire(x.cle) != x.valeur {
			t.Errorf("%s écrasé : %s", x.cle, lire(x.cle))
		}
	}
	// Base muette : lecture refusée, puis écriture possible.
	muette, arret := context.WithCancel(t.Context())
	arret()
	ctx, t0 := t.Context(), b.h.maintenant()
	avant := lire("interface")
	if r := lireInterface(muette, b.db); !r.rate || !errors.Is(b.c.enregistrerInterface(ctx, r, r, "essai", "", t0), errReglageNonRelu) || lire("interface") != avant {
		t.Error("interface : réglages par défaut écrits après une lecture ratée")
	}
	if l := b.c.lireListes(muette); !l.rate {
		t.Error("sites : lecture ratée non vue")
	}
	if r := b.c.lireOIDC(muette); !r.rate {
		t.Error("connexion unique : lecture ratée non vue")
	}
	if _, err := lireReglagesPareFeu(muette, b.db); err == nil {
		t.Error("pare-feu : lecture ratée non vue")
	}
	// Rien d'enregistré n'est pas une erreur.
	b.executer(t, `DELETE FROM reglages WHERE cle = ?`, cleCouverture)
	if r := b.c.lireCouverture(ctx); r.rate || b.c.ecrireCouverture(ctx, r, "essai", t0) != nil {
		t.Error("premier enregistrement refusé")
	}
}

// Doute prouvé : « NaN » passait les bornes ; pour un objectif de
// disponibilité, il effaçait tous les autres.
func TestNombreNaNRefuse(t *testing.T) {
	for _, s := range []string{"NaN", "nan", "Inf", "-inf", "", "x"} {
		if _, err := lireNombre(s); err == nil {
			t.Errorf("%q accepté", s)
		}
	}
	if v, err := lireNombre(" 2,5 "); err != nil || v != 2.5 {
		t.Errorf("2,5 : %v %v", v, err)
	}
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	b.executer(t, `INSERT INTO reglages(cle, valeur, modifie_le) VALUES (?, '{"m:nas":99.9}', 1)`, cleObjectifs)
	b.post(c, "/uptime", url.Values{"csrf": {b.csrf(c, "/uptime")}, "cle": {"m:web1"}, "objectif": {"NaN"}})
	if o, err := b.c.lireObjectifs(t.Context()); err != nil || o["m:nas"] != 99.9 || len(o) != 1 {
		t.Errorf("objectifs après « NaN » : %v %v", o, err)
	}
	if _, err := lireReglagesTache(url.Values{"nom": {"x"}, "periode": {"86400"}, "marge": {"NaN"}, "gravite": {"warning"}}); err == nil || !strings.Contains(err.Error(), "marge") {
		t.Errorf("marge NaN : %v", err)
	}
	if _, errs := lireSeuils("NaN ok"); len(errs) == 0 {
		t.Error("seuil de panneau NaN accepté")
	}
}

// Doute prouvé : formulaire de messagerie sans numéro de serveur, avec et sans
// serveur enregistré (avant : panique).
func TestMailServeurVide(t *testing.T) {
	b := nouveauBanc(t)
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	b.messagerie(t, srv)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	var avant, apres string
	_ = b.db.QueryRow(`SELECT valeur FROM reglages WHERE cle = ?`, messagerie.CleReglage).Scan(&avant)
	for _, action := range []string{"retirer", "sans_actions"} {
		code, _, h := b.post(c, "/mail", url.Values{"csrf": {b.csrf(c, "/mail")}, "action": {action}, "serveur": {""}})
		if code != http.StatusSeeOther || h.Get("Location") == "" {
			t.Errorf("%s : %d", action, code)
		}
	}
	if _ = b.db.QueryRow(`SELECT valeur FROM reglages WHERE cle = ?`, messagerie.CleReglage).Scan(&apres); apres != avant {
		t.Error("serveurs changés")
	}
}

// Doute prouvé : « jusqu'à » avec le jour s'il est différent.
func TestPriseEnChargeAvecLeJour(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "web1")
	m := b.h.maintenant()
	b.executer(t, `INSERT INTO alertes(id, regle, etiquettes, gravite, etat, debut, active_le) VALUES (1, 'R', '{"instance":"web1"}', 'critical', 'active', ?, ?)`, m.UnixMilli(), m.UnixMilli())
	c, _ := b.premierAdmin("admin", mdpAdmin)
	b.post(c, "/alerts/1", url.Values{"csrf": {b.csrf(c, "/alerts/1")}, "action": {"acquitter"}, "duree_ack": {"24h"}})
	_, corps, _ := b.get(c, "/alerts/1")
	attendu := b.h.maintenant().Add(24 * time.Hour).In(fuseau.Load()).Format("02/01 15:04")
	if !strings.Contains(corps, "prise en charge jusqu&#39;à "+attendu) {
		t.Errorf("message sans le jour %s", attendu)
	}
}

// Doute prouvé : un modèle détecté après l'ouverture de la page n'est pas
// « ignoré » ; un modèle montré puis décoché l'est.
func TestModeleDetectePendantLaSaisie(t *testing.T) {
	b := nouveauBanc(t)
	b.machinesApprouvees(t, "web1")
	b.metriquesSimulees(t, []serieTest{
		{[]string{"__name__", "node_uname_info", "instance", "web1", "sysname", "Linux"}, constante(1)},
		{[]string{"__name__", "node_docker_up", "instance", "web1"}, constante(1)}})
	c, secret := b.premierAdmin("admin", mdpAdmin)
	_, page, _ := b.get(c, "/machines/web1")
	if !strings.Contains(page, `name="vu" value="linux"`) || !strings.Contains(page, `name="vus"`) {
		t.Fatal("la page ne dit pas ce qu'elle propose")
	}
	etat := func(modele string) (e string) {
		_ = b.db.QueryRow(`SELECT etat FROM modeles_attribues WHERE modele = ?`, modele).Scan(&e)
		return e
	}
	b.h.avancer(31 * time.Second)
	// La page ne montrait que « linux », décoché ; « docker » est venu après.
	b.post(c, "/machines/web1", url.Values{"csrf": {b.csrf(c, "/machines/web1")}, "action": {"modeles"}, "vus": {"1"}, "vu": {"linux"}, "code": {b.code(secret)}})
	if etat("linux") != "ignore" || etat("docker") != "" {
		t.Errorf("linux %q (ignore attendu), docker %q (rien attendu)", etat("linux"), etat("docker"))
	}
}

// Doute prouvé : au-delà de 500 groupes en tout, la fiche le dit.
func TestPBSGroupesAuDelaDits(t *testing.T) {
	b := nouveauBanc(t)
	var s []serieTest
	for i := range 501 {
		s = append(s, serieTest{[]string{"__name__", "mirador_pbs_groupe_instantanes", "instance", "pbs", "datastore", "d" + fmt.Sprint(i%2), "groupe", fmt.Sprintf("vm/%d", i)}, constante(1)})
	}
	b.metriquesSimulees(t, s)
	q := &req{r: httptest.NewRequest(http.MethodGet, "/machines/pbs", nil), t: b.h.maintenant(), l: i18n.FR}
	v := b.c.pbsDe(t.Context(), q, "pbs")
	if v == nil || !slices.ContainsFunc(v.Datastores, func(d datastorePBS) bool { return d.Tronque }) {
		t.Error("501 groupes : le dernier est laissé de côté sans le dire")
	}
}
