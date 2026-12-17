// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/server/taches"
)

// Page « Sauvegardes » (SPEC § 236) : toutes les sources au même endroit,
// par site, couverture, stockage, menu.
func TestPageSauvegardes(t *testing.T) {
	b := nouveauBanc(t)
	m := b.h.maintenant()
	for _, x := range []string{
		`INSERT INTO machines(nom, statut, type, site, cree_le, vu_le) VALUES ('pve1', 'approuvee', 'agent', 'Paris', 1, 1)`,
		`INSERT INTO machines(nom, statut, type, site, cree_le, vu_le) VALUES ('web1', 'approuvee', 'agent', 'Lyon', 1, 1)`,
		`INSERT INTO machines(nom, statut, type, site, cree_le, vu_le) VALUES ('web2', 'approuvee', 'agent', 'Paris', 1, 1)`,
		`INSERT INTO machines(nom, statut, type, site, cree_le, vu_le) VALUES ('nas', 'approuvee', 'agent', 'Lyon', 1, 1)`,
		`INSERT INTO machines(nom, statut, type, site, cree_le, vu_le) VALUES ('srv-07', 'approuvee', 'agent', 'Lyon', 1, 1)`,
		`INSERT INTO machines(nom, statut, type, site, cree_le, vu_le) VALUES ('switch', 'approuvee', 'equipement', 'Lyon', 1, 1)`,
	} {
		if _, err := b.c.db.Exec(x); err != nil {
			t.Fatal(err)
		}
	}
	fin := float64(m.Add(-2 * time.Hour).Unix())
	et := func(nom string, l ...string) []string { return append([]string{"__name__", nom, "job", "node"}, l...) }
	b.metriquesSimulees(t, []serieTest{
		// restic sur web1 (timer systemd) : détecté, pas encore suivi.
		{et("mirador_tache_fin_timestamp_seconds", "instance", "web1", "source", "systemd", "tache", "restic-backup.timer"), constante(fin)},
		{et("mirador_tache_code", "instance", "web1", "source", "systemd", "tache", "restic-backup.timer"), constante(0)},
		// Un timer qui n'est pas une sauvegarde.
		{et("mirador_tache_fin_timestamp_seconds", "instance", "web1", "source", "systemd", "tache", "certbot.timer"), constante(fin)},
		{et("mirador_tache_code", "instance", "web1", "source", "systemd", "tache", "certbot.timer"), constante(0)},
		// vzdump sur pve1, en échec, avec la VM web2.
		{et("mirador_tache_fin_timestamp_seconds", "instance", "pve1", "source", "pve", "tache", "vzdump"), constante(fin)},
		{et("mirador_tache_code", "instance", "pve1", "source", "pve", "tache", "vzdump"), constante(1)},
		{et("mirador_tache_vm", "instance", "pve1", "source", "pve", "tache", "vzdump", "vm", "102", "nom", "web2", "type", "qemu"), constante(0)},
		// Fichier de sauvegarde contrôlé sur nas.
		{et("mirador_check_ok", "instance", "nas", "modele", "sauvegarde", "type", "fichier", "nom", "f", "cible", "/srv/base.sql.gz"), constante(1)},
		{et("mirador_check_fichier_age_secondes", "instance", "nas", "modele", "sauvegarde", "type", "fichier", "nom", "f", "cible", "/srv/base.sql.gz"), constante(3600)},
		{et("mirador_check_fichier_taille_octets", "instance", "nas", "modele", "sauvegarde", "type", "fichier", "nom", "f", "cible", "/srv/base.sql.gz"), constante(840 << 20)},
		// Veeam Agent sur un poste Windows (journal d'événements, partie 5).
		{et("mirador_tache_fin_timestamp_seconds", "instance", "pc-compta", "source", "windows", "tache", "Veeam Agent"), constante(fin)},
		{et("mirador_tache_code", "instance", "pc-compta", "source", "windows", "tache", "Veeam Agent"), constante(0)},
		// Datastore PBS.
		{et("mirador_pbs_datastore_octets", "instance", "pbs1", "datastore", "principal", "type", "total"), constante(1 << 40)},
		{et("mirador_pbs_datastore_octets", "instance", "pbs1", "datastore", "principal", "type", "libre"), constante(400 << 30)},
		// Datastore sur S3 : le cache local se remplit (1 Mo de moins toutes
		// les 30 s) ; pas de « plein dans » (retour du 17/12).
		{et("mirador_pbs_datastore_octets", "instance", "pbs1", "datastore", "s3-offsite", "type", "total"), constante(16 << 30)},
		{et("mirador_pbs_datastore_octets", "instance", "pbs1", "datastore", "s3-offsite", "type", "libre"), func(k int) float64 { return float64(10<<30) - float64(k)*(1<<20) }},
		{et("mirador_pbs_datastore_s3", "instance", "pbs1", "datastore", "s3-offsite"), constante(1)},
		// Le même, sans la série s3 (agent plus ancien) : prévision gardée.
		{et("mirador_pbs_datastore_octets", "instance", "pbs1", "datastore", "local2", "type", "total"), constante(16 << 30)},
		{et("mirador_pbs_datastore_octets", "instance", "pbs1", "datastore", "local2", "type", "libre"), func(k int) float64 { return float64(10<<30) - float64(k)*(1<<20) }},
	})
	ctx := context.Background()
	if err := taches.Suivre(ctx, b.db, taches.Tache{Source: "pve", Machine: "pve1", Nom: "vzdump", Marge: time.Hour, Gravite: "critical"}, m.Add(-48*time.Hour)); err != nil {
		t.Fatal(err)
	}
	// Signal curl « Sauvegarde NAS », pas encore reçu.
	if _, err := taches.CreerPing(ctx, b.db, taches.Tache{Nom: "Sauvegarde NAS (borgmatic)", Machine: "nas", Periode: 24 * time.Hour, Marge: time.Hour, Gravite: "warning"}, m); err != nil {
		t.Fatal(err)
	}
	c, _ := b.premierAdmin("admin", mdpAdmin)
	code, page, _ := b.get(c, "/backups")
	if code != http.StatusOK {
		t.Fatalf("page : %d", code)
	}
	for _, attendu := range []string{
		`href="/backups" title="Sauvegardes"`,    // entrée du menu
		"vzdump", "Proxmox VE", "Échec · code 1", // tâche Proxmox suivie
		"Sauvegarde NAS (borgmatic)", "borgmatic", // signal curl reconnu
		"/srv/base.sql.gz", "840,0 Mo", // fichier contrôlé
		"restic-backup.timer", ">restic<", "Détectées sur les machines, pas encore suivies", // proposée
		"Veeam Agent", ">Veeam<", // journal Windows
		"Machines sans aucune sauvegarde connue", "srv-07", // couverture
		"pbs1 / principal", "61 %", // stockage
		"pbs1 / s3-offsite</strong> <span class=\"pastille\"", "cache S3", "cache local :", "sans objet (cache vidé par PBS)",
		"Par site", "Paris", "Lyon", "1 en échec",
	} {
		if !strings.Contains(page, attendu) {
			t.Errorf("page : %q absent", attendu)
		}
	}
	// Prévision « plein dans » : pour local2 seulement, pas pour le cache S3.
	if n := strings.Count(page, `<span class="texte-erreur">environ `); n != 1 {
		t.Errorf("prévisions de remplissage : %d, attendu 1 (local2)", n)
	}
	for _, absent := range []string{"certbot.timer", ">switch<"} {
		if strings.Contains(page, absent) {
			t.Errorf("page : %q ne doit pas y être", absent)
		}
	}
	// web2 est couverte par la sauvegarde Proxmox (VM du même nom), web1 et
	// pve1 par leur propre sauvegarde, nas par son fichier.
	i := strings.Index(page, "Machines sans aucune sauvegarde connue")
	if j := strings.Index(page[i:], "</ul>"); j > 0 {
		bloc := page[i : i+j]
		for _, n := range []string{"web2", "web1", "pve1", ">nas<"} {
			if strings.Contains(bloc, n) {
				t.Errorf("couverture : %s signalée à tort", n)
			}
		}
	}
	// Filtre « en problème » : l'échec reste, le fichier OK disparaît.
	_, page, _ = b.get(c, "/backups?filtre=probleme")
	if !strings.Contains(page, "vzdump") || strings.Contains(page, "840,0 Mo") {
		t.Error("filtre en problème")
	}
	// Filtre par site.
	_, page, _ = b.get(c, "/backups?site=Lyon")
	if strings.Contains(page, "Échec · code 1") || !strings.Contains(page, "/srv/base.sql.gz") {
		t.Error("filtre par site")
	}
	// Site inconnu : ignoré.
	if _, page, _ = b.get(c, "/backups?site=%3Cx%3E"); !strings.Contains(page, "vzdump") {
		t.Error("site inconnu : la page entière attendue")
	}
	// Suivre la sauvegarde proposée : retour sur la page Sauvegardes.
	csrf := b.csrf(c, "/backups")
	_, _, h := b.post(c, "/tasks", url.Values{"csrf": {csrf}, "action": {"suivre"}, "retour": {"/backups"}, "nom": {"restic-backup.timer"},
		"source": {"systemd"}, "machine": {"web1"}, "periode": {"0"}, "marge": {"1"}, "gravite": {"warning"}})
	if h.Get("Location") != "/backups" {
		t.Errorf("retour : %q", h.Get("Location"))
	}
	// Adresse de retour étrangère : ignorée.
	_, _, h = b.post(c, "/tasks", url.Values{"csrf": {csrf}, "action": {"modifier"}, "retour": {"/backups//exemple.org"}, "id": {"1"}})
	if strings.Contains(h.Get("Location"), "exemple") {
		t.Errorf("retour étranger suivi : %q", h.Get("Location"))
	}
	// « Non » forcé : la tâche sort de la page.
	ts, _ := taches.Lister(ctx, b.db)
	var id string
	for _, x := range ts {
		if x.Nom == "restic-backup.timer" {
			id = strconv.FormatInt(x.ID, 10)
		}
	}
	b.post(c, "/tasks", url.Values{"csrf": {csrf}, "action": {"modifier"}, "retour": {"/backups"}, "id": {id}, "source": {"systemd"},
		"nom": {"restic-backup.timer"}, "periode": {"0"}, "marge": {"1"}, "gravite": {"warning"}, "sauvegarde": {"-1"}})
	if _, page, _ = b.get(c, "/backups"); strings.Contains(page, "restic-backup.timer") {
		t.Error("« non » forcé : la tâche est encore dans la page")
	}
	// Machine exclue de la couverture (code 2FA demandé).
	_, _, h = b.post(c, "/backups", url.Values{"csrf": {csrf}, "action": {"exclure_machine"}, "machine": {"srv-07"}, "motif": {"poste de test"}})
	if cv := b.c.lireCouverture(ctx); cv.Exclus["srv-07"] != "poste de test" {
		t.Errorf("srv-07 non exclue (%s) : %+v", h.Get("Location"), cv)
	}
	if _, page, _ = b.get(c, "/backups"); !strings.Contains(page, "1 machine exclue") {
		t.Errorf("machine exclue absente :\n%s", extrait(page, "exclue"))
	}
	// Couverture désactivée.
	b.post(c, "/backups", url.Values{"csrf": {csrf}, "action": {"couverture"}, "actif": {"0"}})
	if _, page, _ = b.get(c, "/backups"); !strings.Contains(page, "Recherche des machines sans sauvegarde désactivée") {
		t.Error("couverture : désactivation ignorée")
	}
	// Liste des mots : « copie » ajouté, la tâche « copie-nuit » devient une sauvegarde.
	b.post(c, "/backups", url.Values{"csrf": {csrf}, "action": {"mots"}, "mots": {"copie\nrestic"}})
	if l := taches.LireMots(ctx, b.db); len(l) != 2 {
		t.Errorf("mots : %v", l)
	}
}

// Adresse de signal compatible Healthchecks.io et Uptime Kuma, taille et
// nombre de fichiers (SPEC § 236).
func TestPingCompatible(t *testing.T) {
	b := nouveauBanc(t)
	c, _ := b.premierAdmin("admin", mdpAdmin)
	csrf := b.csrf(c, "/backups")
	_, corps, _ := b.post(c, "/backups", url.Values{"csrf": {csrf}, "action": {"creer"}, "nom": {"Copie NAS"},
		"periode": {"86400"}, "marge": {"1"}, "gravite": {"warning"}})
	adresse := trouver(t, reURLPing, corps)
	chemin := adresse[strings.Index(adresse, "/ping/"):]
	ctx := context.Background()
	ts, _ := taches.Lister(ctx, b.db)
	if len(ts) != 1 || ts[0].Sauvegarde != 1 {
		t.Fatalf("création depuis Sauvegardes : « oui » attendu : %+v", ts)
	}
	anonyme := b.client()
	etat := func() taches.Tache { ts, _ := taches.Lister(ctx, b.db); return ts[0] }
	cas := []struct {
		chemin string
		code   int // code HTTP
		verif  func(x taches.Tache) bool
	}{
		{chemin + "/start", 200, func(x taches.Tache) bool { return !x.Releve.Debut.IsZero() && x.Releve.Fin.IsZero() }},
		{chemin + "/log", 200, func(x taches.Tache) bool { return x.Releve.Fin.IsZero() }},
		{chemin + "/fail", 200, func(x taches.Tache) bool { return x.Releve.Code == 1 }},
		{chemin + "/0?bytes=2048&files=12", 200, func(x taches.Tache) bool {
			o, ok := x.Releve.Taille()
			return x.Releve.Code == 0 && ok && o == 2048 && x.Releve.Fichiers == 12
		}},
		{chemin + "/7", 200, func(x taches.Tache) bool { return x.Releve.Code == 7 }},
		{chemin + "?status=down&msg=disque%20plein", 200, func(x taches.Tache) bool { return x.Releve.Code == 1 && x.Releve.Message == "disque plein" }},
		{chemin + "?status=up&octets=10&fichiers=3&duration=60", 200, func(x taches.Tache) bool {
			return x.Releve.Code == 0 && x.Releve.Fin.Sub(x.Releve.Debut) == time.Minute
		}},
		{chemin + "?octets=-1", 400, nil},
		{chemin + "?octets=abc", 400, nil},
		{chemin + "?fichiers=99999999999999", 400, nil},
		{chemin + "/256", 400, nil},
		{chemin + "/inconnu", 404, nil},
		{"/ping/jeton-inconnu-jeton-inconnu/log", 404, nil},
	}
	for _, x := range cas {
		code, _, _ := b.get(anonyme, x.chemin)
		if code != x.code {
			t.Errorf("%s : %d, attendu %d", x.chemin, code, x.code)
			continue
		}
		if x.verif != nil && !x.verif(etat()) {
			t.Errorf("%s : état %+v", x.chemin, etat().Releve)
		}
	}
	// La page montre la taille et le nombre de fichiers du dernier signal.
	if _, page, _ := b.get(c, "/backups"); !strings.Contains(page, "10 octets") || !strings.Contains(page, "3 fichiers") {
		t.Errorf("taille ou fichiers absents :\n%s", extrait(page, "Copie NAS"))
	}
}

// Module Sauvegardes (SPEC § 236.9) : décoché, plus de page (404 avec le
// lien vers les réglages), ni d'entrée de menu, ni de formulaire ; les VM
// sans sauvegarde reviennent dans Tâches planifiées.
func TestModuleSauvegardes(t *testing.T) {
	b := nouveauBanc(t)
	b.metriquesSimulees(t, []serieTest{{[]string{"__name__", "mirador_pve_invite_sans_sauvegarde", "instance", "proxmox", "id", "200", "type", "qemu", "nom", "pbs"}, constante(1)}})
	b.machinesApprouvees(t, "proxmox")
	cl, _ := b.premierAdmin("admin", mdpAdmin)
	modules := func(sauvegardes bool) {
		t.Helper()
		v := url.Values{"csrf": {b.csrf(cl, "/settings/interface")}, "module_docker": {"1"}, "module_schema": {"1"}}
		if sauvegardes {
			v.Set("module_sauvegardes", "1")
		}
		if code, _, _ := b.post(cl, "/settings/interface/modules", v); code != http.StatusSeeOther {
			t.Fatalf("modules : %d", code)
		}
	}
	// Coché d'office.
	if code, corps, _ := b.get(cl, "/backups"); code != http.StatusOK || !strings.Contains(corps, `href="/backups"`) {
		t.Fatalf("module coché d'office : %d", code)
	}
	if _, corps, _ := b.get(cl, "/tasks"); strings.Contains(corps, "VM et conteneurs sans sauvegarde planifiée") {
		t.Error("module coché : bloc des VM encore dans Tâches planifiées")
	}

	modules(false)
	code, corps, _ := b.get(cl, "/backups")
	if code != http.StatusNotFound || !strings.Contains(corps, "Le module Sauvegardes est désactivé") || !strings.Contains(corps, `href="/settings/interface#modules"`) {
		t.Fatalf("module décoché : %d", code)
	}
	if strings.Contains(corps, `href="/backups"`) {
		t.Error("module décoché : entrée encore dans le menu")
	}
	if code, _, _ := b.post(cl, "/backups", url.Values{"csrf": {b.csrf(cl, "/tasks")}, "action": {"couverture"}, "actif": {"0"}}); code != http.StatusNotFound {
		t.Errorf("module décoché : formulaire %d", code)
	}
	if _, corps, _ := b.get(cl, "/tasks"); !strings.Contains(corps, "VM et conteneurs sans sauvegarde planifiée") || !strings.Contains(corps, `value="exclure_vm"`) {
		t.Error("module décoché : bloc des VM absent de Tâches planifiées")
	}
	if b.c.nbSauvegardesEnProbleme(t.Context(), time.Now()) != 0 {
		t.Error("module décoché : compteur calculé")
	}

	modules(true)
	if code, _, _ := b.get(cl, "/backups"); code != http.StatusOK {
		t.Errorf("module recoché : %d", code)
	}
}

// Réussies sur 24 h : la dernière exécution compte même si l'historique ne
// l'a pas encore notée, et une seule fois.
func TestAvecDerniere(t *testing.T) {
	m := time.Unix(1_000_000, 0)
	hist := []taches.Execution{{Fin: m.Add(-26 * time.Hour)}}
	if n := reussies24(avecDerniere(hist, taches.Releve{Fin: m.Add(-2 * time.Hour)}), m); n != 1 {
		t.Errorf("dernière absente de l'historique : %d", n)
	}
	hist = append(hist, taches.Execution{Fin: m.Add(-2 * time.Hour)})
	if n := reussies24(avecDerniere(hist, taches.Releve{Fin: m.Add(-2 * time.Hour)}), m); n != 1 {
		t.Errorf("dernière déjà notée : %d", n)
	}
	if n := reussies24(avecDerniere(nil, taches.Releve{Fin: m.Add(-time.Hour), Code: 1}), m); n != 0 {
		t.Errorf("dernière en échec : %d", n)
	}
}
