// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"math"
	"mirador-stack/internal/server/ingestion"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/agent/logs"
	"mirador-stack/internal/heure"
	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/notif"
	"mirador-stack/internal/server/sauvegarde"
	"mirador-stack/internal/server/secrets"
)

func (c *Console) routesReglages() {
	m := c.mux
	m.HandleFunc("GET /settings", c.lecture(c.pageReglages))
	m.HandleFunc("GET /settings/export", c.lecture(func(q *req) { c.rendre(q, "export", "Export / import", "reglages", nil) }))
	m.HandleFunc("GET /settings/notifications", c.lecture(c.pageNotifications))
	m.HandleFunc("POST /settings/notifications", c.admin(c.postNotifications))
	m.HandleFunc("GET /settings/notifications/templates", c.lecture(c.pageModelesMsg))
	m.HandleFunc("POST /settings/notifications/templates", c.admin(c.postModelesMsg))
	m.HandleFunc("GET /settings/retention", c.lecture(c.pageConservation))
	m.HandleFunc("POST /settings/retention", c.admin(c.postConservation))
	m.HandleFunc("GET /settings/server", c.lecture(c.pageMajServeur))
	m.HandleFunc("POST /settings/server", c.admin(c.postMajServeur))
	m.HandleFunc("GET /settings/backups", c.lecture(c.pageSauvegardes))
	m.HandleFunc("GET /settings/backups/download/{nom}", c.admin(c.telechargerSauvegarde))
	m.HandleFunc("POST /settings/backups", c.admin(c.postSauvegardes))
	m.HandleFunc("GET /settings/certificates", c.lecture(c.pageCertificats))
	m.HandleFunc("POST /settings/certificates", c.admin(c.postCertificats))
	m.HandleFunc("GET /settings/sites", c.lecture(c.pageSites))
	m.HandleFunc("POST /settings/sites", c.admin(c.postSites))
	m.HandleFunc("GET /settings/agents", c.lecture(c.pageAgents))
	m.HandleFunc("POST /settings/agents", c.admin(c.postAgents))
	m.HandleFunc("POST /settings/agents/masking", c.lecture(avecPlace(c.placesMasquage, c.postTestMasquage)))
	m.HandleFunc("GET /settings/interface", c.lecture(c.pageInterface))
	m.HandleFunc("POST /settings/interface", c.admin(c.postInterface))
	m.HandleFunc("GET "+cheminFonctions, c.lecture(c.pageFonctions))
	m.HandleFunc("POST "+cheminFonctions, c.admin(c.postFonctions))
	m.HandleFunc("GET /settings/status-page", c.lecture(c.pageStatutReglage))
	m.HandleFunc("POST /settings/status-page", c.admin(c.postStatut))
	m.HandleFunc("GET "+cheminDomotique, c.admin(c.pageDomotique)) // SPEC § 555
	m.HandleFunc("POST "+cheminDomotique, c.admin(c.postDomotique))
	m.HandleFunc("GET /settings/sso", c.admin(c.pageOIDC)) // connexion unique (SPEC § 177)
	m.HandleFunc("POST /settings/sso", c.admin(c.postOIDC))
	m.HandleFunc("GET /settings/olvid", c.admin(c.pageOlvid)) // lien d'invitation, contacts : admins seulement
	m.HandleFunc("POST /settings/olvid", c.admin(c.postOlvid))
	m.HandleFunc("GET /settings/olvid/install", c.admin(c.pageInstallerOlvid))
	m.HandleFunc("POST /settings/olvid/install", c.admin(c.postInstallerOlvid))
	m.HandleFunc("GET /audit", c.lecture(c.pageAudit))
	m.HandleFunc("GET /audit.csv", c.lecture(c.csvAudit))
	m.HandleFunc("GET /settings/export.yaml", c.admin(c.exportConfiguration))
	m.HandleFunc("POST /settings/export.yaml", c.admin(c.exportConfiguration)) // avec les secrets chiffrés : code 2FA
	m.HandleFunc("POST /settings/import", c.admin(c.postImporterConfiguration))
}

// champs : lecture des formulaires.
type champs struct{ q *req }

func (f champs) texte(k string) string { return strings.TrimSpace(f.q.r.PostFormValue(k)) }

// present : le champ fait partie du formulaire envoyé (même vide).
func (f champs) present(k string) bool { _, ok := f.q.r.PostForm[k]; return ok }
func (f champs) coche(k string) bool   { return f.q.r.PostFormValue(k) != "" }
func (f champs) liste(k string) []string {
	var out []string
	for _, x := range strings.FieldsFunc(f.texte(k), func(r rune) bool { return r == ',' || r == '\n' || r == ' ' }) {
		if x = strings.TrimSpace(x); x != "" {
			out = append(out, x)
		}
	}
	return out
}
func (f champs) duree(k string, errs *[]error) alertes.Duree {
	d, err := alertes.LireDuree(f.texte(k))
	if err != nil {
		*errs = append(*errs, fmt.Errorf("%s : durée illisible (ex. 30s, 5m, 2h)", k))
	}
	return d
}
func (f champs) entier(k string, errs *[]error) int {
	n, err := strconv.Atoi(f.texte(k))
	if err != nil {
		*errs = append(*errs, fmt.Errorf("%s : nombre entier attendu", k))
	}
	return n
}

// secret : champ vide = garder le secret enregistré (« écriture seule »).
func (f champs) secret(k string) string {
	if v := f.texte(k); v != "" {
		return v
	}
	return "***"
}

// --- Notifications ---------------------------------------------------------------------

type testCanal struct {
	ID                    int64
	Canal, Statut, Erreur string
	Demande, Fait         int64
}

type donneesNotif struct {
	Resume     ReglageResume // résumé de la semaine (27/11)
	Jours      []string      // lundi … dimanche (index 1 à 7)
	ServicesHB []notif.ServiceHeartbeat
	// FormatsWebhook : formats du canal webhook (SPEC § 81).
	FormatsWebhook [][2]string
	Testables      []string       // canaux configurés et actifs (boutons « Tester »)
	R              notif.Reglages // secrets masqués
	Defaut         notif.Reglages
	Etat           []notif.EtatCanal
	EtatPar        map[string]notif.EtatCanal // état de chaque canal actif, par nom (cartes, SPEC § 38)
	HbOK           time.Time
	HbErr          string
	File           int
	Tests          []testCanal
	Canaux         []string
	// AppareilsPush : appareils abonnés aux notifications de l'application
	// (tous comptes actifs), SPEC § 35.
	AppareilsPush int
	// Dernier : dernier message envoyé (ou calculé en mode ombre), pour le
	// résumé en haut de la page (retour du 21/11).
	Dernier *dernierEnvoi
	// Actifs : canaux configurés et actifs, par nom (résumé du haut).
	Actifs map[string]bool
	// Destinataires par site ou groupe (SPEC § 205) : liste en clair,
	// canaux possibles (nom, libellé) et suggestions de cibles.
	Dest       []vueDestinataire
	CanauxDest [][2]string
	CiblesDest []cibleDest
	// FDest : formulaire (modification : ?modifier_dest=N, SPEC § 216).
	FDest formDest
	// Page simplifiée (SPEC § 262) : canaux réglés d'abord puis cartes
	// « Ajouter un canal », guide tant que l'envoi n'est pas actif, bloc
	// « Avancé » de « Quand prévenir » ouvert seul s'il est changé.
	Liste             []canalVue
	NbRegles, NbAjout int
	Guide             *guideNotif
	AvanceModifie     bool
}

// vueDestinataire : une ligne ; Machines : machines du parc visées
// aujourd'hui (« site lyon → 42 machines », SPEC § 216).
type vueDestinataire struct {
	Cible, Canal, Adresse, Note string
	Machines                    int
}

// cibleDest : suggestion de cible avec son nombre de machines.
type cibleDest struct {
	Valeur, Texte string
}

// formDest : formulaire d'ajout (Index -1) ou de modification.
type formDest struct {
	Index                       int
	Cible, Canal, Adresse, Note string
}

// libellesCanauxDest : nom des canaux qui portent un destinataire.
var libellesCanauxDest = map[string]string{notif.NomTelegram: "Telegram", notif.NomEmail: "Mail", notif.NomNtfy: "ntfy"}

type dernierEnvoi struct {
	Le                           int64
	Canal, Gravite, Type, Statut string
}

// canauxActifs : canaux réglés et activés, dans l'ordre de la page.
func canauxActifs(cn notif.Canaux) []string {
	var out []string
	for _, x := range []struct {
		nom   string
		actif bool
	}{{notif.NomTelegram, cn.Telegram != nil && cn.Telegram.Actif}, {notif.NomOlvid, cn.Olvid != nil && cn.Olvid.Actif},
		{notif.NomNtfy, cn.Ntfy != nil && cn.Ntfy.Actif}, {notif.NomEmail, cn.Email != nil && cn.Email.Actif},
		{notif.NomApplication, cn.Application != nil && cn.Application.Actif}, {notif.NomWebhook, cn.Webhook != nil && cn.Webhook.Actif}} {
		if x.actif {
			out = append(out, x.nom)
		}
	}
	return out
}

func (c *Console) pageNotifications(q *req) {
	ctx := q.r.Context()
	r, err := notif.LireReglages(ctx, c.db)
	if err != nil {
		c.flash(q, "", err.Error())
	}
	d := donneesNotif{R: r.Masques(), Defaut: notif.ReglagesDefaut(), Canaux: []string{notif.NomTelegram, notif.NomOlvid, notif.NomNtfy, notif.NomEmail, notif.NomApplication, notif.NomWebhook},
		ServicesHB: notif.ServicesHeartbeat, FormatsWebhook: notif.FormatsWebhook}
	if c.opt.Postier != nil {
		d.Etat, d.HbOK, d.HbErr = c.opt.Postier.Etat()
		d.File = c.opt.Postier.TailleFile(ctx)
	}
	d.EtatPar = map[string]notif.EtatCanal{}
	for _, e := range d.Etat {
		d.EtatPar[e.Nom] = e
	}
	// Rôle lecture : le sujet ntfy (chemin de l'adresse) n'est pas montré.
	// Sans jeton, le connaître suffit pour lire les alertes ou en publier
	// de fausses (audit du 16/11, SPEC § 34).
	if !q.admin() && d.R.Canaux.Ntfy != nil && d.R.Canaux.Ntfy.URL != "" {
		if u, err := url.Parse(d.R.Canaux.Ntfy.URL); err == nil && u.Host != "" {
			d.R.Canaux.Ntfy.URL = u.Scheme + "://" + u.Host + "/" + secrets.Masque
		} else {
			d.R.Canaux.Ntfy.URL = secrets.Masque
		}
	}
	rows, err := c.db.QueryContext(ctx, `SELECT id, canal, demande_le, fait_le, statut, erreur FROM tests_canaux ORDER BY id DESC LIMIT 10`)
	if err == nil {
		for rows.Next() {
			var t testCanal
			if rows.Scan(&t.ID, &t.Canal, &t.Demande, &t.Fait, &t.Statut, &t.Erreur) == nil {
				d.Tests = append(d.Tests, t)
			}
		}
		c.lectureIncomplete(rows.Err(), "pageNotifications")
		_ = rows.Close() // lecture seule : une erreur de fermeture est sans effet
	}
	for _, nom := range canauxActifs(d.R.Canaux) {
		if d.Actifs == nil {
			d.Actifs = map[string]bool{}
		}
		d.Actifs[nom] = true
		d.Testables = append(d.Testables, nom)
	}
	// Des canaux non décrits s'affichent quand même (formulaire vide).
	if d.R.Canaux.Telegram == nil {
		d.R.Canaux.Telegram = &notif.Telegram{}
	}
	if d.R.Canaux.Ntfy == nil {
		d.R.Canaux.Ntfy = &notif.Ntfy{}
	}
	if d.R.Canaux.Email == nil {
		d.R.Canaux.Email = &notif.Email{Securite: "starttls"}
	}
	if d.R.Canaux.Olvid == nil {
		d.R.Canaux.Olvid = &notif.Olvid{Confirmation: alertes.Duree(30 * time.Second)}
	}
	if d.R.Canaux.Heartbeat == nil {
		d.R.Canaux.Heartbeat = &notif.Heartbeat{Intervalle: alertes.Duree(time.Minute)}
	}
	if d.R.Canaux.Application == nil {
		d.R.Canaux.Application = &notif.Application{Copie: true} // copie cochée d'avance
	}
	if d.R.Canaux.Webhook == nil {
		d.R.Canaux.Webhook = &notif.Webhook{Format: notif.FormatJSON}
	}
	c.destinatairesVue(q, &d)
	d.AppareilsPush = notif.NombreAppareilsPush(ctx, c.db)
	var de dernierEnvoi
	if c.db.QueryRowContext(ctx, `SELECT le, canal, gravite, type, statut FROM envois WHERE type NOT IN ('test') ORDER BY id DESC LIMIT 1`).
		Scan(&de.Le, &de.Canal, &de.Gravite, &de.Type, &de.Statut) == nil {
		d.Dernier = &de
	}
	d.Resume, d.Jours = c.lireResume(ctx), joursResume
	d.Liste, d.NbRegles, d.NbAjout = canauxVue(d.R.Canaux, c.modulesCaches()["olvid"])
	if d.R.Mode != notif.Actif {
		d.Guide = &guideNotif{Canal: d.NbRegles > 0, Teste: testReussi(d.Tests)}
	}
	d.AvanceModifie = routageAvanceModifie(d.R, d.Defaut)
	c.rendre(q, "notifications", "Notifications", "reglages", d)
}

func (c *Console) postNotifications(q *req) {
	ctx := q.r.Context()
	f := champs{q}
	action := f.texte("action")
	vers := "/settings/notifications" // page de retour (autre pour « lien » et « regles_panne »)
	err := func() (string, error) {
		switch {
		case strings.HasPrefix(action, "tester:"):
			canal := strings.TrimPrefix(action, "tester:")
			if _, err := notif.DemanderTest(ctx, c.db, canal, q.t); err != nil {
				return "", err
			}
			return "test demandé : le résultat s'affiche ci-dessous dans quelques secondes (recharger la page)", nil
		case action == "test-effacer":
			id, _ := strconv.ParseInt(f.texte("id"), 10, 64)
			_, err := c.db.ExecContext(ctx, `DELETE FROM tests_canaux WHERE id = ? AND fait_le > 0`, id)
			return "test supprimé", err
		case action == "tests-effacer":
			_, err := c.db.ExecContext(ctx, `DELETE FROM tests_canaux WHERE fait_le > 0`)
			return "tests terminés supprimés", err
		case action == "destinataire-tester":
			// Test d'un destinataire (SPEC § 205) : un message, sans code
			// (comme « Tester » d'un canal).
			if c.opt.Postier == nil {
				return "", errors.New("service de notification absent")
			}
			i, _ := strconv.Atoi(f.texte("index"))
			if err := c.opt.Postier.TesterDestinataire(ctx, i); err != nil {
				return "", fmt.Errorf("test du destinataire : %w", err)
			}
			return "message de test envoyé au destinataire", nil
		case action == "tester-heartbeat":
			if c.opt.Postier == nil {
				return "", errors.New("heartbeat : service de notification absent")
			}
			if err := c.opt.Postier.TesterHeartbeat(ctx); err != nil {
				return "", err
			}
			return "heartbeat envoyé : le service a répondu", nil
		}
		// Résumé de la semaine (27/11) : réglage sans secret, sans code.
		switch action {
		case "resume":
			j, _ := strconv.Atoi(f.texte("jour"))
			avant := resumeDefaut()
			if lu, err := lireJSONReglage(ctx, c.db, cleResume, &avant); err != nil && !lu {
				return "", errReglage(err)
			}
			r := ReglageResume{Actif: f.coche("actif"), Jour: j, Heure: f.texte("heure"), SansMois: avant.SansMois}
			if err := c.ecrireResume(ctx, r, q.qui(), q.ip.String(), q.t); err != nil {
				return "", err
			}
			if !r.Actif {
				return "résumé de la semaine désactivé", nil
			}
			return "résumé de la semaine : chaque " + r.NomJour() + " à " + r.Heure, nil
		case "resume-essai":
			if c.informer == nil {
				return "", errors.New("service de notification absent")
			}
			if !c.informer(ctx, "resume-semaine", c.texteResume(ctx, q.t)) {
				return "", errors.New("résumé pas encore envoyé : aucun canal n'a répondu. Il partira seul dès qu'un canal marchera (voir l'historique des envois)")
			}
			return "résumé envoyé (en mode ombre : noté dans l'historique des envois seulement)", nil
		case "mois-essai":
			if c.informer == nil {
				return "", errors.New("service de notification absent")
			}
			texte, err := c.essaiRapport(ctx, q.t)
			if err != nil {
				return "", err
			}
			if !c.informer(ctx, "rapport-securite", texte) {
				return "", errors.New("rapport pas encore envoyé : aucun canal n'a répondu. Il partira seul dès qu'un canal marchera (voir l'historique des envois)")
			}
			return "rapport envoyé (en mode ombre : noté dans l'historique des envois seulement)", nil
		}
		if err := c.verifierCode(q); err != nil {
			return "", err
		}
		r, err := notif.LireReglages(ctx, c.db)
		if err != nil {
			return "", err
		}
		ok := "réglages des notifications enregistrés (appliqués en 5 s au plus)"
		// Résumé de la semaine : depuis SPEC § 262, ses champs sont dans le
		// grand formulaire (un seul bouton « Enregistrer » pour la page).
		var resume *ReglageResume
		switch action {
		case "mode", "mode:" + notif.Actif, "mode:" + notif.Ombre:
			// Bouton « Activer l'envoi » / « Passer en ombre » (SPEC § 38).
			// Depuis SPEC § 262, le bouton est dans le grand formulaire et
			// porte le mode dans l'action ; seul le mode change.
			r.Mode = f.texte("mode")
			if m, b := strings.CutPrefix(action, "mode:"); b {
				r.Mode = m
			}
			ok = "mode des notifications : " + r.Mode
		case "lien":
			// Une seule saisie (SPEC § 452) : celle de Réglages › Interface.
			return "", errors.New("adresse de l'interface : elle se règle dans Réglages › Interface")
		case "regles_panne":
			// Dépendances, réglées dans Alertes › Silences et maintenances (SPEC § 38).
			vers = "/mute#dependances" // un refus aussi revient au formulaire
			panne, courant := f.liste("regles_panne"), r.Courantes()
			if f.present("regles_courant") { // SPEC § 436
				courant = listeCourant(f.liste("regles_courant"))
			}
			if err := c.verifierNomsRegles(ctx, append(slices.Clone(panne), courant...), append(slices.Clone(r.ReglesPanne), r.Courantes()...)); err != nil {
				return "", err
			}
			r.ReglesPanne = panne
			r.PoserCourantes(courant)
			ok = "règles « machine en panne » enregistrées"
		case "defaut":
			// Seulement ce qui règle « quand prévenir ». Le reste est gardé
			// (revue du 02/01) : avant, le mode repassait en ombre (plus aucun
			// envoi), et l'adresse, le fuseau, la langue (Réglages › Interface),
			// les règles de panne et les modèles de messages étaient perdus.
			d := notif.ReglagesDefaut()
			r.GrouperPar, r.Routes, r.HeuresCalmes = d.GrouperPar, d.Routes, d.HeuresCalmes
			r.SansExtraitsLogs, r.Condense = d.SansExtraitsLogs, d.Condense
			ok = "valeurs par défaut rétablies (canaux, mode et modèles de messages gardés)"
		case "destinataire-ajouter":
			d := notif.Destinataire{Cible: f.texte("cible"), Canal: f.texte("canal"), Adresse: f.texte("adresse"), Note: f.texte("note")}
			if err := d.Valider(); err != nil {
				return "", err
			}
			r.Destinataires = append(r.Destinataires, d)
			ok = fmt.Sprintf("destinataire ajouté pour %s", d.Cible)
		case "destinataire-modifier":
			// Modification en place (SPEC § 216) ; l'audit des réglages
			// garde l'avant et l'après (EcrireReglages).
			i, err := strconv.Atoi(f.texte("index"))
			if err != nil || i < 0 || i >= len(r.Destinataires) {
				return "", errors.New("destinataire inconnu (page rechargée entre-temps ?)")
			}
			d := notif.Destinataire{Cible: f.texte("cible"), Canal: f.texte("canal"), Adresse: f.texte("adresse"), Note: f.texte("note")}
			if err := d.Valider(); err != nil {
				vers = "/settings/notifications?modifier_dest=" + strconv.Itoa(i)
				return "", err
			}
			r.Destinataires[i] = d
			ok = fmt.Sprintf("destinataire modifié pour %s", d.Cible)
		case "destinataire-retirer":
			i, err := strconv.Atoi(f.texte("index"))
			if err != nil || i < 0 || i >= len(r.Destinataires) {
				return "", errors.New("destinataire inconnu (page rechargée entre-temps ?)")
			}
			ok = fmt.Sprintf("destinataire retiré : %s", r.Destinataires[i].Cible)
			r.Destinataires = slices.Delete(r.Destinataires, i, i+1)
		case "inverser":
			if r.Canaux.Secours == "" {
				return "", errors.New("aucun canal de secours à inverser")
			}
			r.Canaux.Principal, r.Canaux.Secours = r.Canaux.Secours, r.Canaux.Principal
			ok = "canaux inversés : principal " + r.Canaux.Principal + ", secours " + r.Canaux.Secours
		default:
			var errs []error
			// Mode, adresse de l'interface, fuseau et dépendances ne sont
			// plus dans ce formulaire (SPEC § 38) : gardés s'ils sont absents.
			if f.present("mode") {
				r.Mode = f.texte("mode")
			}
			if f.present("fuseau") {
				r.Fuseau = f.texte("fuseau")
			}
			if f.present("regles_panne") {
				r.ReglesPanne = f.liste("regles_panne")
			}
			r.GrouperPar = f.liste("grouper_par")
			r.SansExtraitsLogs = !f.coche("extraits_logs") // SPEC § 41
			if f.present("calme_debut") {                  // heures calmes (revue du 29/11)
				r.HeuresCalmes = &notif.HeuresCalmes{Actif: f.coche("calme_actif"),
					Debut: f.texte("calme_debut"), Fin: f.texte("calme_fin")}
			}
			if f.present("resume_heure") {
				j, _ := strconv.Atoi(f.texte("resume_jour"))
				resume = &ReglageResume{Actif: f.coche("resume_actif"), Jour: j, Heure: f.texte("resume_heure"), SansMois: !f.coche("resume_mois")}
				if err := resume.valider(); err != nil {
					errs = append(errs, err)
				}
			}
			if f.present("condense_heure") { // condensé quotidien des infos (SPEC § 224.13)
				r.Condense = &notif.Condense{Actif: f.coche("condense_actif"), Heure: f.texte("condense_heure")}
			}
			for _, g := range []string{alertes.Critique, alertes.Avertissement, alertes.Info} {
				r.Routes[g] = notif.Route{Attente: f.duree("attente_"+g, &errs), Intervalle: f.duree("intervalle_"+g, &errs),
					Rappel: f.duree("rappel_"+g, &errs), Son: f.coche("son_" + g), Escalade: f.duree("escalade_"+g, &errs)}
			}
			cn := &r.Canaux
			// Réglages d'avant : leur adresse est un secret, jamais renvoyé
			// à la page. Le champ vide veut dire « inchangée », pas « rien ».
			avantWebhook, avantHeartbeat := cn.Webhook, cn.Heartbeat
			cn.Principal, cn.Secours = f.texte("principal"), f.texte("secours")
			// Un seul canal à la fois (réponse du 10/11) : jamais d'envoi sur
			// tous les canaux en même temps ; le secours ne sert qu'en panne.
			cn.Tous = []string{}
			cn.Echecs, cn.Retours = f.entier("echecs", &errs), f.entier("retours", &errs)
			cn.VerifTelegram, cn.VerifAutres = f.duree("verif_telegram", &errs), f.duree("verif_autres", &errs)
			// Une seule case pour tous les canaux (SPEC § 452). Écrite aussi
			// dans le webhook : le contrôle de http:// la lit là, et une
			// version d'avant garde le même comportement.
			cn.ReseauPrive = f.coche("reseau_prive")
			var ids []int64
			for _, x := range f.liste("tg_acquitteurs") {
				n, e := strconv.ParseInt(x, 10, 64)
				if e != nil {
					errs = append(errs, errors.New("acquitteurs Telegram : identifiants numériques"))
				}
				ids = append(ids, n)
			}
			cn.Telegram = &notif.Telegram{Actif: f.coche("tg_actif"), Jeton: f.secret("tg_jeton"), Chat: f.texte("tg_chat"),
				Acquitter: f.coche("tg_acquitter"), Acquitteurs: ids}
			cn.Ntfy = &notif.Ntfy{Actif: f.coche("ntfy_actif"), URL: f.texte("ntfy_url"), Jeton: f.secret("ntfy_jeton")}
			cn.Email = &notif.Email{Actif: f.coche("mail_actif"), Serveur: f.texte("mail_serveur"), Securite: f.texte("mail_securite"),
				Utilisateur: f.texte("mail_utilisateur"), MotDePasse: f.secret("mail_mdp"), De: f.texte("mail_de"), A: f.liste("mail_a")}
			disc, _ := strconv.ParseUint(f.texte("olvid_discussion"), 10, 64)
			cn.Olvid = &notif.Olvid{Actif: f.coche("olvid_actif"), Adresse: f.texte("olvid_adresse"), Cle: f.secret("olvid_cle"),
				Discussion: disc, Confirmation: f.duree("olvid_confirmation", &errs)}
			cn.Heartbeat = &notif.Heartbeat{Actif: f.coche("hb_actif"), Service: f.texte("hb_service"), URL: f.secret("hb_url"), Intervalle: f.duree("hb_intervalle", &errs)}
			cn.Webhook = &notif.Webhook{Actif: f.coche("wh_actif"), URL: f.secret("wh_url"), Format: f.texte("wh_format"),
				Secret: f.secret("wh_secret"), ReseauPrive: cn.ReseauPrive}
			if !cn.Webhook.Actif && f.texte("wh_url") == "" && (avantWebhook == nil || avantWebhook.URL == "") {
				cn.Webhook = nil
			}
			// Application (push) : rien à saisir, deux cases.
			avantApp := cn.Application
			cn.Application = &notif.Application{Actif: f.coche("app_actif"), Copie: f.coche("app_copie")}
			if !cn.Application.Actif && avantApp == nil {
				cn.Application = nil // jamais activé : rien à enregistrer
			}
			// Un canal jamais renseigné ne s'enregistre pas (pas de bloc vide à valider).
			if !cn.Ntfy.Actif && cn.Ntfy.URL == "" {
				cn.Ntfy = nil
			}
			if !cn.Email.Actif && cn.Email.Serveur == "" {
				cn.Email = nil
			}
			if !cn.Olvid.Actif && cn.Olvid.Adresse == "" {
				cn.Olvid = nil
			}
			if !cn.Heartbeat.Actif && f.texte("hb_url") == "" && (avantHeartbeat == nil || avantHeartbeat.URL == "") {
				cn.Heartbeat = nil
			}
			if !cn.Telegram.Actif && cn.Telegram.Chat == "" && f.texte("tg_jeton") == "" {
				cn.Telegram = nil
			}
			if err := errors.Join(errs...); err != nil {
				return "", err
			}
		}
		if err := notif.EcrireReglages(ctx, c.db, r, c.opt.Cle, q.qui(), q.t); err != nil {
			return "", err
		}
		if resume != nil && *resume != c.lireResume(ctx) {
			// Écrit (et audité) seulement s'il change.
			return ok, c.ecrireResume(ctx, *resume, q.qui(), q.ip.String(), q.t)
		}
		return ok, nil
	}
	ok, e := err()
	c.retour(q, vers, e, ok)
}

// --- Conservation des données ------------------------------------------------------------

type donneesConservation struct {
	C, Defaut               Conservation
	Attente                 *ReductionEnAttente
	Etat                    EtatStockage
	Cartes                  []carteConservation // métriques brutes, agrégées, logs
	Disque                  vueDisque
	OptAudit, OptHistorique []optionDuree
	AttenteTexte            string      // réduction programmée, en clair
	Parc                    vueParc     // taille du parc (SPEC § 141)
	Mails                   []mailGarde // administrateurs seulement (SPEC § 418)
	MailRapports            int64       // base des rapports DMARC et TLS
}

// Les plafonds se saisissent en Mio.
func (f champs) mio(k string, errs *[]error) int64 {
	n, err := strconv.ParseInt(f.texte(k), 10, 64)
	if err != nil || n < 0 {
		*errs = append(*errs, fmt.Errorf("%s : nombre de Mo (0 = sans plafond)", k))
	}
	return n << 20
}

func (c *Console) donneesConservation(q *req) donneesConservation {
	ctx := q.r.Context()
	d := donneesConservation{Defaut: ConservationDefaut(), Etat: c.etatStockage(q.t)}
	var err error
	if d.C, err = LireConservation(ctx, c.db); err != nil {
		if _, err2 := conservationAvant(ctx, c.db, Conservation{}); err2 != nil {
			err = err2 // dit comment en sortir
		}
		c.flash(q, "", err.Error())
	}
	d.Attente, _ = LireAttente(ctx, c.db)
	d.Cartes, d.Disque = c.cartesConservation(d.Etat, d.C, q.t)
	d.OptAudit, d.OptHistorique = optionsDuree(joursAudit, d.C.Audit), optionsDuree(joursHistorique, d.C.Historique)
	if a := d.Attente; a != nil {
		d.AttenteTexte = texteChangements(q.l, d.C, a.Valeur)
	}
	d.Parc = c.vueTailleParc(ctx)
	if q.admin() {
		d.Mails = c.mailsGardes(ctx, q)
		d.MailRapports = tailleFichiers(c.opt.Donnees, "mail-rapports.db")
	}
	return d
}

// texteChangements : « logs 30 j → 14 j · plafond des logs 4 Go → 2 Go »,
// dans la langue lg (durées et tailles écrites à l'anglaise en anglais).
func texteChangements(lg i18n.Langue, a, n Conservation) string {
	var l []string
	dur := func(nom string, x, y alertes.Duree) {
		if x != y {
			l = append(l, i18n.T(lg, nom)+" "+i18n.Valeur(lg, dureeCourte(x))+" → "+i18n.Valeur(lg, dureeCourte(y)))
		}
	}
	pla := func(nom string, x, y int64) {
		if x != y {
			txt := func(v int64) string {
				if v == 0 {
					return i18n.T(lg, "sans plafond")
				}
				return i18n.Valeur(lg, goTexte(v)+" Go")
			}
			l = append(l, i18n.T(lg, nom)+" "+txt(x)+" → "+txt(y))
		}
	}
	dur("métriques brutes", a.Brut, n.Brut)
	dur("métriques agrégées", a.Agrege, n.Agrege)
	dur("logs", a.Logs, n.Logs)
	dur("journal d'audit", a.Audit, n.Audit)
	dur("alertes et envois", a.Historique, n.Historique)
	pla("plafond des métriques brutes", a.MaxBrut, n.MaxBrut)
	pla("plafond des agrégats", a.MaxAgrege, n.MaxAgrege)
	pla("plafond des logs", a.MaxLogs, n.MaxLogs)
	return strings.Join(l, " · ")
}

func (c *Console) pageConservation(q *req) {
	c.rendre(q, "conservation", "Conservation des données", "reglages", c.donneesConservation(q))
}

func (c *Console) postConservation(q *req) {
	f := champs{q}
	ctx := q.r.Context()
	switch f.texte("action") {
	case "annuler":
		c.retour(q, "/settings/retention", AnnulerReduction(ctx, c.db, q.qui(), q.ip.String(), q.t), "réduction annulée : rien n'a été supprimé")
		return
	case "taille_parc":
		// Vide = automatique.
		n := 0
		var err error
		if x := f.texte("taille_parc"); x != "" {
			if n, err = strconv.Atoi(x); err != nil {
				err = errors.New("taille du parc : un nombre de machines (vide = automatique)")
			}
		}
		if err == nil {
			err = EcrireTailleParc(ctx, c.db, n, q.qui(), q.t)
		}
		if err == nil && c.opt.Redimensionner != nil {
			c.opt.Redimensionner()
		}
		ok := "taille du parc : automatique"
		if n > 0 {
			ok = "taille du parc : prévue pour " + strconv.Itoa(n) + " machines"
		}
		c.retour(q, "/settings/retention", err, ok+" (appliqué tout de suite)")
		return
	}
	var errs []error
	// Plafonds en Go (page du 21/11) ; en Mio pour l'ancien formulaire.
	plafond := func(k string) int64 {
		if q.r.PostForm.Has(k + "_go") {
			return f.gio(k+"_go", &errs)
		}
		return f.mio(k, &errs)
	}
	n := Conservation{Brut: f.duree("brut", &errs), Agrege: f.duree("agrege", &errs), Logs: f.duree("logs", &errs),
		MaxBrut: plafond("max_brut"), MaxAgrege: plafond("max_agrege"), MaxLogs: plafond("max_logs")}
	// Audit et historique : champ absent (ancien formulaire, script) = inchangé.
	defaut := f.texte("action") == "defaut"
	if defaut {
		n = ConservationDefaut()
	}
	actuel, err := conservationAvant(ctx, c.db, n)
	if err != nil { // rien n'est enregistré à partir de valeurs par défaut (SPEC § 612)
		c.retour(q, "/settings/retention", err, "")
		return
	}
	if !defaut {
		n.Audit, n.Historique = actuel.Audit, actuel.Historique
	}
	if f.texte("audit") != "" {
		n.Audit = f.duree("audit", &errs)
	}
	if f.texte("historique") != "" {
		n.Historique = f.duree("historique", &errs)
	}
	if defaut {
		n, errs = ConservationDefaut(), nil
	}
	// Messagerie (SPEC § 420) : dans le même formulaire. « Valeurs par défaut »
	// n'y touche pas.
	var mails map[string]int
	var moinsDeMails bool
	if !defaut {
		var err error
		if mails, moinsDeMails, err = c.changementsMail(ctx, f); err != nil {
			errs = append(errs, err)
		}
	}
	err = errors.Join(append(errs, n.Valider())...)
	seulementMails := false // le reste n'a pas bougé : une réduction en attente le reste
	if err == nil {
		seulementMails = len(mails) > 0 && n == actuel
		if reduit := actuel.reduit(n); reduit || moinsDeMails {
			// Garde-fou du brief : confirmation + 2FA avant toute réduction.
			if !f.coche("confirmer") {
				quoi := q.T("messages")
				if reduit {
					quoi = texteChangements(q.l, actuel, n)
				}
				err = fmt.Errorf("cette modification supprimera des données (%s) : cocher la confirmation", quoi)
			} else {
				err = c.verifierCode(q)
			}
		}
	}
	ok := "réglages enregistrés et appliqués"
	if err == nil && len(mails) > 0 {
		err = c.garderMails(q, mails)
	}
	if err == nil && !seulementMails {
		var attente bool
		enCours, _ := LireAttente(ctx, c.db)
		if attente, err = EcrireConservation(ctx, c.db, n, q.qui(), q.ip.String(), q.t); err == nil && attente {
			ok = "réduction programmée dans 5 minutes : elle peut encore être annulée"
			if enCours != nil {
				ok += " (elle remplace la réduction qui attendait)"
			}
		} else if err == nil {
			c.appliquerConservation(ctx, q.t)
			if enCours != nil {
				ok += " ; la réduction qui attendait est annulée (refaire la réduction si elle est toujours voulue)"
			}
		}
	}
	if moinsDeMails && !seulementMails {
		ok = q.T(ok) + q.T(" ; pour les messages, effet dans l'heure")
	}
	c.retour(q, "/settings/retention", err, ok)
}

// --- Sauvegardes ---------------------------------------------------------------------------

type donneesSauvegardes struct {
	R          sauvegarde.Reglages // masqués
	Defaut     sauvegarde.Reglages
	Historique []sauvegarde.Execution
	Archives   []sauvegarde.Archive
	// Résumé (retour du 21/11, maquette validée) : dernière exécution,
	// prochaine, copie hors du VPS ; heure affichée dans le fuseau de
	// l'interface (enregistrée en UTC).
	Derniere            *sauvegarde.Execution
	Prochaine           time.Time
	HeureLocale, Fuseau string
	Heures              []string
	HorsVPS, SFTP, S3   bool
	Relecture           *sauvegarde.Relecture // SPEC § 520 ; nil : pas encore faite
	Distantes           []copieDistante       // SPEC § 532
	TailleArchives      int64
	// ATelecharger : fichier d'une exécution → nom de l'archive encore sur
	// le VPS (lien « Télécharger », retour du 25/11).
	ATelecharger map[string]string
}

// heureLocale : « HH:MM » UTC → heure du fuseau (aujourd'hui).
func heureLocale(utc string, loc *time.Location, t time.Time) string {
	h, err := time.Parse("15:04", utc)
	if err != nil {
		return utc
	}
	u := t.UTC()
	return time.Date(u.Year(), u.Month(), u.Day(), h.Hour(), h.Minute(), 0, 0, time.UTC).In(loc).Format("15:04")
}

// copieDistante : une destination et sa dernière relecture (Le = 0 : aucune).
type copieDistante struct {
	Nom string
	sauvegarde.RelectureDistante
}

func (c *Console) pageSauvegardes(q *req) {
	ctx := q.r.Context()
	r, err := sauvegarde.LireReglages(ctx, c.db)
	if err != nil {
		c.flash(q, "", err.Error())
	}
	d := donneesSauvegardes{R: r.Masques(), Defaut: sauvegarde.ReglagesDefaut()}
	d.Historique, _ = sauvegarde.Historique(ctx, c.db, 30)
	d.Archives, _ = sauvegarde.Lister(sauvegarde.DossierArchives(c.opt.Donnees))
	if r, ok, err := sauvegarde.LireRelecture(ctx, c.db); err == nil && ok {
		d.Relecture = &r
	}
	distantes, _ := sauvegarde.LireRelecturesDistantes(ctx, c.db)
	for _, nom := range r.NomsDistantes() {
		d.Distantes = append(d.Distantes, copieDistante{nom, distantes[nom]})
	}
	d.SFTP = d.R.SFTP != nil && d.R.SFTP.Hote != ""
	d.S3 = d.R.S3 != nil && d.R.S3.Adresse != ""
	d.HorsVPS = d.SFTP || d.S3
	if d.R.SFTP == nil {
		d.R.SFTP = &sauvegarde.SFTP{}
	}
	if d.R.S3 == nil {
		d.R.S3 = &sauvegarde.S3{}
	}
	if len(d.Historique) > 0 {
		d.Derniere = &d.Historique[0]
	}
	loc := fuseau.Load()
	d.Fuseau = loc.String()
	// Heure de la prochaine sauvegarde, dans le fuseau de l'interface
	// (SPEC § 245 : l'heure est gardée dans son fuseau, plus en UTC).
	d.HeureLocale = r.Prevue(q.t).In(loc).Format("15:04")
	if d.R.Actif {
		d.Prochaine = r.Prochaine(q.t)
	}
	for m := 0; m < 24*60; m += 15 {
		d.Heures = append(d.Heures, fmt.Sprintf("%02d:%02d", m/60, m%60))
	}
	if !slices.Contains(d.Heures, d.HeureLocale) {
		d.Heures = append(d.Heures, d.HeureLocale)
		sort.Strings(d.Heures)
	}
	presentes := map[string]bool{}
	for _, a := range d.Archives {
		d.TailleArchives += a.Taille
		presentes[a.Nom] = true
	}
	d.ATelecharger = map[string]string{}
	for _, e := range d.Historique {
		if n := filepath.Base(e.Fichier); e.Fichier != "" && presentes[n] {
			d.ATelecharger[e.Fichier] = n
		}
	}
	c.rendre(q, "sauvegardes", "Sauvegarde de Mirador", "reglages", d)
}

func (c *Console) sauvegardeIntrouvable(q *req) {
	c.introuvable(q, "Sauvegarde introuvable", "reglages", "Cette sauvegarde n'est plus sur le serveur, ou l'adresse est fausse.", lienAide{"/settings/backups", "Sauvegarde de Mirador"})
}

// telechargerSauvegarde : archive locale envoyée au navigateur (copie hors
// du VPS à la main, retour du 25/11). Elle est chiffrée avec la clé des
// secrets (illisible sans elle) ; réservé aux admins, noté dans l'audit.
func (c *Console) telechargerSauvegarde(q *req) {
	nom := q.r.PathValue("nom")
	if !sauvegarde.NomValide(nom) {
		c.sauvegardeIntrouvable(q)
		return
	}
	f, err := os.Open(filepath.Join(sauvegarde.DossierArchives(c.opt.Donnees), nom)) // #nosec G304 -- nom vérifié (motif strict, sans dossier)
	if err != nil {
		c.sauvegardeIntrouvable(q)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		c.sauvegardeIntrouvable(q)
		return
	}
	// Pas de ligne d'audit, pas de téléchargement (SPEC § 181, revue du
	// 10/12 : l'erreur était ignorée).
	if err := Auditer(q.r.Context(), c.db, q.qui(), "sauvegarde_telechargee", nom, "", sauvegarde.FormatTaille(info.Size()), q.ip.String(), q.t); err != nil {
		http.Error(q.w, q.T("journal d'audit indisponible : téléchargement refusé"), http.StatusInternalServerError)
		return
	}
	q.w.Header().Set("Content-Type", "application/octet-stream")
	q.w.Header().Set("Content-Disposition", `attachment; filename="`+nom+`"`)
	q.w.Header().Set("Cache-Control", "no-store")
	q.w.Header().Set("X-Content-Type-Options", "nosniff")
	envoyerFichier(q.w, q.r, nom, info.ModTime(), f)
}

// delaiMorceau : temps laissé au navigateur pour recevoir chaque morceau
// (32 Kio au plus) d'un gros téléchargement.
const delaiMorceau = time.Minute

// envoyerFichier : http.ServeContent pour un gros fichier (sauvegarde, MSI).
// Le serveur coupe toute réponse après 60 s (délai d'écriture, contre les
// clients lents) : une sauvegarde de plusieurs Go sur une liaison lente
// arrivait tronquée (revue du 17/12). Ici, le délai est renouvelé avant
// chaque morceau, comme les flux en direct : un client qui lit, même
// lentement, reçoit tout ; un client qui ne lit plus est coupé au bout
// d'une minute (pas de connexion retenue sans fin).
func envoyerFichier(w http.ResponseWriter, r *http.Request, nom string, modif time.Time, f io.ReadSeeker) {
	http.ServeContent(ecrivainPatient{ResponseWriter: w, rc: http.NewResponseController(w)}, r, nom, modif, f)
}

// ecrivainPatient : renouvelle le délai d'écriture avant chaque morceau.
// Il n'expose que Header, Write et WriteHeader : io.Copy passe donc bien
// par Write, morceau par morceau.
type ecrivainPatient struct {
	http.ResponseWriter
	rc *http.ResponseController
}

func (e ecrivainPatient) Write(p []byte) (int, error) {
	_ = e.rc.SetWriteDeadline(time.Now().Add(delaiMorceau))
	return e.ResponseWriter.Write(p)
}

func (c *Console) postSauvegardes(q *req) {
	ctx := q.r.Context()
	f := champs{q}
	err := func() (string, error) {
		// Aussi pour « Sauvegarder maintenant » (SPEC § 315) : chaque
		// sauvegarde pousse la plus ancienne vers la sortie.
		if err := c.verifierCode(q); err != nil {
			return "", err
		}
		if f.texte("action") == "maintenant" {
			// SPEC § 263 : sans cases sur la page, même contenu que la
			// sauvegarde planifiée (tuile « Contenu ») ; les cases restent
			// acceptées si elles sont envoyées.
			met, logs := f.coche("metriques"), f.coche("logs")
			if !f.present("metriques") && !f.present("logs") {
				if r, err := sauvegarde.LireReglages(ctx, c.db); err == nil {
					met, logs = r.Metriques, r.Logs
				}
			}
			_, err := sauvegarde.Demander(ctx, c.db, "interface", met, logs, q.t)
			if err == nil {
				err = Auditer(ctx, c.db, q.qui(), "sauvegarde_demandee", "", "", "", q.ip.String(), q.t)
			}
			return "sauvegarde demandée : faite par le serveur dans la minute (historique ci-dessous)", err
		}
		var errs []error
		heure, lieu := f.texte("heure"), ""          // « heure » seule : UTC
		if hl := f.texte("heure_locale"); hl != "" { // page du 21/11 : heure du fuseau
			// Gardée telle quelle avec son fuseau (SPEC § 245) : la
			// sauvegarde part à la même heure l'été et l'hiver.
			heure, lieu = hl, fuseau.Load().String()
		}
		r := sauvegarde.Reglages{Actif: f.coche("actif"), Heure: heure, Fuseau: lieu, Conserver: f.entier("conserver", &errs),
			Metriques: f.coche("metriques"), Logs: f.coche("logs")}
		if f.texte("action") == "defaut" {
			r, errs = sauvegarde.ReglagesDefaut(), nil
		}
		if f.texte("sftp_hote") != "" {
			r.SFTP = &sauvegarde.SFTP{Hote: f.texte("sftp_hote"), Utilisateur: f.texte("sftp_utilisateur"), Dossier: f.texte("sftp_dossier"),
				EmpreinteHote: f.texte("sftp_empreinte"), CleSSH: f.secret("sftp_cle")}
		}
		if f.texte("s3_adresse") != "" {
			r.S3 = &sauvegarde.S3{Adresse: f.texte("s3_adresse"), Region: f.texte("s3_region"), Seau: f.texte("s3_seau"),
				Prefixe: f.texte("s3_prefixe"), CleAcces: f.texte("s3_cle_acces"), Secret: f.secret("s3_secret"), StyleHote: f.coche("s3_style_hote")}
		}
		if err := errors.Join(errs...); err != nil {
			return "", err
		}
		avant, err := sauvegarde.LireReglages(ctx, c.db)
		if err != nil {
			return "", err
		}
		if r, err = sauvegarde.PreparerSecrets(r, avant, c.opt.Cle); err != nil {
			return "", err
		}
		return "réglages des sauvegardes enregistrés", sauvegarde.EcrireReglages(ctx, c.db, r, q.qui(), q.t)
	}
	ok, e := err()
	c.retour(q, "/settings/backups", e, ok)
}

// --- Configuration des agents -----------------------------------------------------------
//
// Valeurs typées seulement (brief) : chaque champ du formulaire correspond à
// un champ du document de configuration distante ; vide = hérité de la
// portée au-dessus (défaut → groupe → machine). Le document est revérifié
// avec le code de l'agent avant d'être enregistré.

type champAgent struct {
	Nom, Titre, Genre, Aide string // genre : duree, entier, reel, mio, texte, bool, liste
	Valeur                  string // réglée ici ; vide = héritée
	Herite, Source          string // valeur utilisée quand le champ est vide, et d'où elle vient (SPEC § 568)
}

// Longue : valeur héritée trop longue pour tenir dans le champ.
func (ch champAgent) Longue() bool { return len([]rune(ch.Herite)) > 60 }

// champsAgent : dans l'ordre de la page ; groupesAgent les range par sujet.
var champsAgent = []champAgent{
	{Nom: "intervalle", Titre: "Intervalle de collecte", Genre: "duree", Aide: "10s à 1m (défaut 30s)"},
	{Nom: "intervalle_lent", Titre: "Intervalle des données lentes", Genre: "duree", Aide: "SMART, mises à jour, certificats"},
	{Nom: "proxmox_disques", Titre: "Disques des VM Proxmox", Genre: "duree", Aide: "nœuds Proxmox : mesure par l'assistant root, 1m à 15m (défaut 5m)"},
	{Nom: "recuperation", Titre: "Récupération de la configuration", Genre: "duree", Aide: "toutes les 5 à 60 min"},
	{Nom: "metriques", Titre: "Métriques de la machine", Genre: "bool", Aide: "non = logs seulement (l'agent n'envoie que ses propres métriques)"},
	{Nom: "systemd", Titre: "Collecte systemd", Genre: "bool"},
	{Nom: "systemd_ignorer", Titre: "Unités systemd ignorées", Genre: "liste", Aide: "séparées par des virgules"},
	{Nom: "mises_a_jour", Titre: "Mises à jour en attente", Genre: "bool"},
	{Nom: "fichiers_surveilles", Titre: "Fichiers et dossiers à surveiller", Genre: "liste", Aide: "séparés par des virgules, ex. /etc/nginx, /opt/appli ; alerte si un fichier est ajouté, changé ou supprimé"},
	{Nom: "exclure_montages", Titre: "Montages exclus (expression)", Genre: "texte"},
	{Nom: "exclure_types_fs", Titre: "Types de systèmes de fichiers exclus (expression)", Genre: "texte"},
	{Nom: "exclure_disques", Titre: "Disques exclus (expression)", Genre: "texte"},
	{Nom: "exclure_interfaces", Titre: "Interfaces réseau exclues (expression)", Genre: "texte"},
	{Nom: "journal", Titre: "Logs du journal", Genre: "bool", Aide: "non avec « Logs Docker » non = métriques seulement"},
	{Nom: "logs_docker", Titre: "Logs Docker", Genre: "bool"},
	{Nom: "logs_debit", Titre: "Débit de logs (lignes/s)", Genre: "reel"},
	{Nom: "logs_rafale", Titre: "Rafale de logs (lignes)", Genre: "reel"},
	{Nom: "logs_bruit", Titre: "Lignes de bruit écartées (expression)", Genre: "texte"},
	{Nom: "masquage", Titre: "Modèles de masquage", Genre: "liste", Aide: "parmi : " + strings.Join(logs.ModelesDisponibles(), ", ")},
	{Nom: "masquage_perso", Titre: "Masquages personnalisés (expressions, 10 au plus)", Genre: "liste", Aide: "une par ligne"},
	{Nom: "tampon_metriques", Titre: "Tampon des métriques (Mo)", Genre: "mio", Aide: "1 à 64"},
	{Nom: "tampon_logs", Titre: "Tampon des logs (Mo)", Genre: "mio", Aide: "1 à 64"},
	{Nom: "proxy", Titre: "Proxy HTTP(S) vers ce serveur", Genre: "texte", Aide: "http://hôte:port, https://, socks5:// ou « direct » ; vide = réglage local (MIRADOR_PROXY ou HTTPS_PROXY). Sans identifiant (agent.conf pour un proxy avec mot de passe). Serveur injoignable par ce proxy pendant 5 min : l'agent revient à son réglage local."},
	{Nom: "niveau_log", Titre: "Niveau du journal de l'agent", Genre: "texte", Aide: "debug, info, warn, error"},
}

type donneesAgents struct {
	Portee, Doc  string
	PorteeTitre  string        // « Machine pve1 » au lieu de « machine:2 »
	Portees      []porteeAgent // portées déjà réglées
	nomsMachines map[string]string
	Champs       []groupeChamps
	Machines     []flotte.InfoMachine
	Modeles      []string
	Ligne, Masq  string
	Perso        string          // essai du masquage : expressions tapées
	Decoches     map[string]bool // et modèles décochés
	Groupes      []groupeAgents  // groupes de configuration et leurs machines
	Choix        []choixPortee   // liste « Portée » : par défaut, groupes, machines
}

type porteeAgent struct{ Valeur, Titre string }

type groupeAgents struct {
	Nom      string
	Machines []string
}

func (c *Console) lirePortee(ctx context.Context, portee string) map[string]any {
	var doc string
	_ = c.db.QueryRowContext(ctx, `SELECT valeur FROM reglages WHERE cle = ?`, "config_agent:"+portee).Scan(&doc)
	m := map[string]any{}
	_ = json.Unmarshal([]byte(doc), &m)
	return m
}

func (c *Console) donneesAgents(q *req, portee string) donneesAgents {
	ctx := q.r.Context()
	if flotte.ValiderPortee(portee) != nil {
		portee = "defaut"
	}
	d := donneesAgents{Portee: portee, Modeles: logs.ModelesDisponibles()}
	d.nomsMachines = c.nomsMachinesParID(ctx)
	d.PorteeTitre = porteeLisibleL(q.l, portee, d.nomsMachines)
	rows, err := c.db.QueryContext(ctx, `SELECT substr(cle, 14) FROM reglages WHERE cle LIKE 'config\_agent:%' ESCAPE '\' ORDER BY cle`)
	if err == nil {
		for rows.Next() {
			var p string
			if rows.Scan(&p) == nil {
				d.Portees = append(d.Portees, porteeAgent{Valeur: p, Titre: porteeLisibleL(q.l, p, d.nomsMachines)})
			}
		}
		c.lectureIncomplete(rows.Err(), "donneesAgents")
		_ = rows.Close() // lecture seule : une erreur de fermeture est sans effet
	}
	d.Machines, _ = c.machines(ctx)
	for _, g := range c.lireListes(ctx).Groupes {
		ga := groupeAgents{Nom: g}
		for _, m := range d.Machines {
			if m.Groupe == g {
				ga.Machines = append(ga.Machines, m.Nom)
			}
		}
		d.Groupes = append(d.Groupes, ga)
	}
	d.Choix = choixPortees(q.l, d)
	d.Champs = c.champsDe(q, portee, d.Machines)
	return d
}

func (c *Console) pageAgents(q *req) {
	c.rendre(q, "agents", "Configuration des agents", "machines", c.donneesAgents(q, q.r.URL.Query().Get("portee")))
}

func (c *Console) postAgents(q *req) {
	f := champs{q}
	portee := f.texte("portee")
	vers := "/settings/agents?portee=" + portee
	err := func() error {
		if err := flotte.ValiderPortee(portee); err != nil {
			return err
		}
		// Code 2FA : la configuration distante change le comportement de
		// toute une partie de la flotte (dont le masquage des secrets dans les
		// logs) ; revue de sécurité du 11/11.
		if err := c.verifierCode(q); err != nil {
			return err
		}
		doc := map[string]any{}
		// Tout ce que ce formulaire ne gère pas est gardé tel quel, y compris
		// pour « Tout hériter » : choix de surveillance (page de chaque
		// machine, SPEC § 19 et 21) et, relecture du 21/11, la clé
		// « collecteur » (SNMP, UniFi, syslog) qui était effacée.
		gere := map[string]bool{}
		for _, ch := range champsAgent {
			gere[ch.Nom] = true
		}
		enPlace := map[string]any{}
		if err := lireReglageSur(q.r.Context(), c.db, "config_agent:"+portee, &enPlace); err != nil {
			return err
		}
		for k, v := range enPlace {
			if !gere[k] {
				doc[k] = v
			}
		}
		if f.texte("action") != "retirer" {
			for _, ch := range champsAgent {
				v := f.texte(ch.Nom)
				if v == "" {
					continue // hérité
				}
				switch ch.Genre {
				case "entier":
					n, err := strconv.Atoi(v)
					if err != nil {
						return fmt.Errorf("%s : nombre entier", ch.Titre)
					}
					doc[ch.Nom] = n
				case "mio":
					// L'agent compte en octets : « 16 » était refusé (SPEC § 568).
					x, err := lireNombre(v)
					if err != nil || x < 1 || x > 64 {
						return fmt.Errorf("%s : de 1 à 64", ch.Titre)
					}
					doc[ch.Nom] = int(x * (1 << 20))
				case "reel":
					x, err := lireNombre(v)
					if err != nil {
						return fmt.Errorf("%s : nombre", ch.Titre)
					}
					doc[ch.Nom] = x
				case "bool":
					doc[ch.Nom] = v == "oui"
				case "liste":
					sep := ","
					if ch.Nom == "masquage_perso" {
						sep = "\n" // comme l'essai (postTestMasquage)
					}
					if v == q.T("rien") {
						v = "" // liste vide réglée ici : rien n'est hérité
					}
					doc[ch.Nom] = append([]string{}, decouperListe(v, sep)...) // jamais null
				default:
					doc[ch.Nom] = v
				}
			}
		}
		b, _ := json.Marshal(doc)
		if len(doc) == 0 {
			b = []byte("{}")
		}
		return flotte.DefinirConfig(q.r.Context(), c.db, portee, b, q.qui(), q.t)
	}()
	c.retour(q, vers, err, "configuration enregistrée : les agents la prennent à leur prochaine demande (5 min au plus)")
}

// lireNombre : nombre saisi, virgule permise. « NaN » et « Inf », que Go sait
// lire, passent à travers les contrôles de bornes et cassent le JSON : refusés.
func lireNombre(s string) (float64, error) {
	v, err := strconv.ParseFloat(strings.Replace(strings.TrimSpace(s), ",", ".", 1), 64)
	if err == nil && (math.IsNaN(v) || math.IsInf(v, 0)) {
		err = errors.New("nombre attendu")
	}
	return v, err
}

// decouperListe : valeurs séparées par sep, sans les vides. Les règles de
// masquage vont par ligne : un espace ou une virgule en font partie.
func decouperListe(v, sep string) []string {
	var l []string
	for _, e := range strings.Split(v, sep) {
		if e = strings.TrimSpace(e); e != "" {
			l = append(l, e)
		}
	}
	return l
}

// postTestMasquage : « je colle une ligne, je vois le résultat » (brief), avec
// le code de masquage de l'agent lui-même.
// Un essai à la fois par compte (SPEC § 305).
func (c *Console) postTestMasquage(q *req) {
	f := champs{q}
	d := c.donneesAgents(q, f.texte("portee"))
	d.Ligne = q.r.PostFormValue("ligne")
	if len(d.Ligne) > 4096 {
		d.Ligne = d.Ligne[:4096]
	}
	// Le formulaire revient tel qu'envoyé, à côté de son résultat.
	d.Perso, d.Decoches = q.r.PostFormValue("perso"), map[string]bool{}
	for _, m := range d.Modeles {
		d.Decoches[m] = !slices.Contains(q.r.PostForm["modeles"], m)
	}
	m, err := logs.NewMasqueur(q.r.PostForm["modeles"], decouperListe(q.r.PostFormValue("perso"), "\n"))
	if err != nil {
		c.flash(q, "", err.Error())
	} else {
		d.Masq = m.Masquer(d.Ligne)
	}
	c.rendre(q, "agents", "Configuration des agents", "machines", d)
}

// --- Interface : fuseau, thème, mode debug temporaire ------------------------------------

// ReglagesInterface : clé « interface ».
type ReglagesInterface struct {
	Fuseau      string `json:"fuseau"`
	Theme       string `json:"theme"`        // auto, clair, sombre
	DebugJusqua int64  `json:"debug_jusqua"` // journal du serveur en « debug » jusqu'à (secondes Unix)
	GeoIP       bool   `json:"geoip"`        // base GéoIP téléchargée chaque mois (pays des flux bloqués)
	// CVE : failles corrigées par les mises à jour de sécurité, demandées
	// à OSV.dev (SPEC § 248.7). Désactivé par défaut : envoie dehors le nom
	// et la version des paquets.
	CVE bool `json:"cve,omitempty"`
	// Malveillants : listes publiques d'adresses téléchargées chaque jour
	// (SPEC § 356). Désactivé par défaut.
	Malveillants bool `json:"malveillants,omitempty"`
	// Certificats et ImagesDocker : certificats créés pour vos domaines et
	// images Docker plus récentes (SPEC § 395 et 400). Désactivés par défaut :
	// le nom des domaines ou des images sort du serveur.
	Certificats  bool   `json:"certificats,omitempty"`
	ImagesDocker bool   `json:"images_docker,omitempty"`
	PaysCarte    string `json:"pays_carte"`  // pays des pare-feu : arrivée des traits de la carte des flux bloqués
	Menu         string `json:"menu"`        // gauche (défaut) ou haut
	MenuReplie   bool   `json:"menu_replie"` // menu latéral replié par défaut
	// Densite : « » (confortable, défaut) ou « compacte » : marges et
	// lignes de tableau resserrées, plus de lignes à l'écran (SPEC § 226.12).
	Densite string `json:"densite,omitempty"`
	// Ingestion : adresse publique d'ingestion (https://hôte[:port]) que les
	// agents utilisent ; sert à afficher la commande d'installation complète.
	Ingestion string `json:"ingestion,omitempty"`
	// Explorer : page de requêtes PromQL libres pour les administrateurs
	// (SPEC § 149) ; désactivée par défaut.
	Explorer bool `json:"explorer,omitempty"`
	// LangueMessages : langue des messages envoyés (Telegram, e-mails…), du
	// résumé de la semaine et de la page de statut publique ; « » ou « fr » :
	// français (SPEC § 159). Indépendante de la langue de chaque compte.
	LangueMessages string `json:"langue_messages,omitempty"`
}

func interfaceDefaut() ReglagesInterface {
	// Fuseau : celui du serveur ; pays de la carte : aucun (SPEC § 167).
	return ReglagesInterface{Fuseau: heure.FuseauDefaut(), Theme: "auto", GeoIP: true, Menu: "gauche"}
}

// normaliserIngestion : « https://hôte[:port] » seul (pas de chemin, de
// paramètres ni d'identifiants) ; vide = pas encore renseignée.
func normaliserIngestion(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", nil
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	// Revue du 09/12 (M1) : l'adresse est recopiée telle quelle dans les
	// commandes d'installation (bash, PowerShell, msiexec) que l'on colle
	// en root : seuls lettres, chiffres, points, tirets et port numérique
	// (url.Parse accepte « $( ) ; ' » dans un nom d'hôte).
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || len(s) > 200 ||
		!ingestion.HoteValide(strings.ToLower(u.Host)) {
		return "", errors.New("adresse d'ingestion : https://hôte ou https://hôte:port attendu (sans chemin)")
	}
	return "https://" + u.Host, nil
}

func (r ReglagesInterface) valider() error {
	if _, err := time.LoadLocation(r.Fuseau); err != nil || r.Fuseau == "" {
		return fmt.Errorf("fuseau %q inconnu (ex. Europe/Paris)", r.Fuseau)
	}
	if r.Theme != "auto" && r.Theme != "clair" && r.Theme != "sombre" {
		return errors.New("thème : auto, clair ou sombre")
	}
	if r.LangueMessages != "" && !i18n.Valide(r.LangueMessages) {
		return errors.New("langue des messages : fr ou en")
	}
	if r.Menu != "gauche" && r.Menu != "haut" {
		return errors.New("menu : gauche ou haut")
	}
	if r.Densite != "" && r.Densite != "compacte" {
		return errors.New("densité : confortable ou compacte")
	}
	if _, ok := nomsPays[r.PaysCarte]; !ok && r.PaysCarte != "" {
		return errors.New("pays des pare-feu : code à 2 lettres (ex. FR)")
	}
	if n, err := normaliserIngestion(r.Ingestion); err != nil || n != r.Ingestion {
		return errors.New("adresse d'ingestion : https://hôte ou https://hôte:port attendu (sans chemin)")
	}
	return nil
}

// densiteDe : valeur du formulaire → valeur gardée (« confortable » = défaut,
// écrit vide ; une valeur inconnue est gardée telle quelle pour que valider
// la refuse).
func densiteDe(v string) string {
	if v == "confortable" {
		return ""
	}
	return v
}

func lireInterface(ctx context.Context, db *sql.DB) ReglagesInterface {
	r, _, err := lireInterfaceSur(ctx, db)
	if err != nil {
		return interfaceDefaut()
	}
	return r
}

// lireInterfaceSur : à utiliser avant d'écrire, voir reglage_sur.go. abime : lu,
// mais pas utilisable (« Valeurs par défaut » peut alors le remplacer).
func lireInterfaceSur(ctx context.Context, db *sql.DB) (r ReglagesInterface, abime bool, err error) {
	r = interfaceDefaut()
	if abime, err = lireJSONReglage(ctx, db, "interface", &r); err != nil {
		return interfaceDefaut(), abime, errReglage(err)
	}
	// Adresse d'ingestion enregistrée avant le contrôle strict (revue du
	// 09/12, M1) et refusée maintenant : on l'oublie (à ressaisir) sans
	// perdre le reste des réglages (fuseau, thème…).
	if _, err := normaliserIngestion(r.Ingestion); err != nil {
		r.Ingestion = ""
	}
	if err := r.valider(); err != nil {
		return interfaceDefaut(), true, errReglage(err)
	}
	return r, false, nil
}

// appliquerInterface : fuseau d'affichage, thème, niveau du journal.
func (c *Console) appliquerInterface(ctx context.Context, t time.Time) {
	r, _, err := lireInterfaceSur(ctx, c.db)
	if p := c.interfaceCourante.Load(); err != nil && p != nil {
		r = *p // lecture ratée : ceux d'avant restent, relus au prochain passage
	}
	if l, err := time.LoadLocation(r.Fuseau); err == nil {
		fuseau.Store(l)
	}
	c.interfaceCourante.Store(&r)
	if c.opt.Niveau != nil {
		voulu := slog.LevelInfo
		if t.Unix() < r.DebugJusqua {
			voulu = slog.LevelDebug
		}
		if c.opt.Niveau.Level() != voulu {
			c.opt.Niveau.Set(voulu)
			c.journal.Info("niveau du journal du serveur", "niveau", voulu.String())
		}
	}
}

type donneesInterface struct {
	ReglagesInterface
	// Réglés ici depuis le 16/11 (SPEC § 38), gardés dans les réglages des
	// notifications : adresse de l'interface (lien dans les messages) et
	// fuseau des messages, s'il diffère encore de celui de l'interface.
	Lien, FuseauMessages string
	Fuseaux              []string
	// SSO : la connexion unique, active, utilise cette adresse (code 2FA
	// demandé pour la changer, SPEC § 452).
	SSO bool
}

// pageStatutReglage : Réglages › Page de statut (onglet à part, demande du 21/11).
func (c *Console) pageStatutReglage(q *req) {
	c.rendre(q, "statut-reglages", "Page de statut", "reglages", c.donneesStatutReglage(q))
}

func (c *Console) pageInterface(q *req) {
	d := donneesInterface{ReglagesInterface: lireInterface(q.r.Context(), c.db)}
	if rn, err := notif.LireReglages(q.r.Context(), c.db); err == nil {
		d.Lien = rn.Lien
		if rn.Fuseau != d.Fuseau {
			d.FuseauMessages = rn.Fuseau
		}
	}
	if o := c.lireOIDC(q.r.Context()); o.Actif && o.suitLien(d.Lien) {
		d.SSO = q.admin()
	}
	d.Fuseaux = slices.Clone(heure.Fuseaux)
	if !slices.Contains(d.Fuseaux, d.Fuseau) {
		d.Fuseaux = append([]string{d.Fuseau}, d.Fuseaux...)
	}
	c.rendre(q, "interface", "Interface", "reglages", d)
}

func (c *Console) postInterface(q *req) {
	f := champs{q}
	r, abime, err := lireInterfaceSur(q.r.Context(), c.db)
	if err != nil && (!abime || f.texte("action") != "defaut") {
		c.retour(q, "/settings/interface", err, "")
		return
	}
	avant := r
	suite := "" // ajouté au message « enregistré »
	switch f.texte("action") {
	case "debug":
		var errs []error
		m := f.entier("minutes", &errs)
		if len(errs) > 0 || m < 0 || m > 240 {
			c.retour(q, "/settings/interface", errors.New("mode debug : 0 à 240 minutes"), "")
			return
		}
		r.DebugJusqua = q.t.Add(time.Duration(m) * time.Minute).Unix()
	case "defaut":
		// Ni l'adresse du serveur ni les fonctions (Réglages › Fonctions) ne
		// sont des réglages d'affichage : gardées.
		garde := r
		r = interfaceDefaut()
		r.Ingestion, r.Explorer, r.CVE, r.Malveillants, r.GeoIP, r.PaysCarte, r.Certificats, r.ImagesDocker = garde.Ingestion, garde.Explorer, garde.CVE, garde.Malveillants, garde.GeoIP, garde.PaysCarte, garde.Certificats, garde.ImagesDocker
	case "general":
		// Fuseau, adresse de l'interface (lien des messages) et adresse
		// d'ingestion, un seul « Enregistrer » (retour du 21/11). L'adresse
		// d'ingestion est reprise dans une commande lancée en root : code
		// 2FA ou mode administration, demandé seulement si elle change.
		ing, e := normaliserIngestion(f.texte("ingestion"))
		if e != nil {
			c.retour(q, "/settings/interface", e, "")
			return
		}
		// Code aussi si le lien des messages change (relecture du 21/11 :
		// Réglages › Notifications le demandait, ce chemin non ; un lien
		// changé enverrait tous les destinataires vers un faux site).
		lien, lienAvant := sansBarre(f.texte("lien")), c.lienInterface(q.r.Context())
		if e = nil; lien != lienAvant {
			e = c.verifierLien(q, lienAvant, lien) // connexion unique : code frais
		} else if ing != r.Ingestion {
			e = c.verifierCode(q)
		}
		if e != nil {
			c.retour(q, "/settings/interface", e, "")
			return
		}
		r.Ingestion = ing
		r.Fuseau = f.texte("fuseau")
		// Langue des messages : son choix est dans ce formulaire (SPEC § 159).
		if f.present("langue_messages") {
			r.LangueMessages = f.texte("langue_messages")
		}
		if e := r.valider(); e != nil {
			c.retour(q, "/settings/interface", e, "")
			return
		}
		if lien != lienAvant {
			e := c.ecrireLien(q, lien)
			if e == nil {
				var retour string
				if retour, e = c.suivreLien(q, lienAvant, lien); retour != "" {
					suite = " ; " + q.Tf("connexion unique : déclarer la nouvelle adresse de retour chez le fournisseur, %s", retour)
				}
			}
			if e != nil {
				c.retour(q, "/settings/interface", e, "")
				return
			}
		}
	case "apparence":
		r.Theme, r.Menu, r.MenuReplie = f.texte("theme"), f.texte("menu"), f.coche("menu_replie")
		r.Densite = densiteDe(f.texte("densite"))
	case "adresse":
		// Cette adresse est reprise dans la commande d'installation, lancée
		// en root sur les machines : code 2FA ou mode administration
		// (audit du 16/11, SPEC § 34).
		if e := c.verifierCode(q); e != nil {
			c.retour(q, "/settings/interface", e, "")
			return
		}
		var e error
		if r.Ingestion, e = normaliserIngestion(f.texte("ingestion")); e != nil {
			c.retour(q, "/settings/interface", e, "")
			return
		}
	default:
		r.Fuseau, r.Theme = f.texte("fuseau"), f.texte("theme")
		r.Menu, r.MenuReplie = f.texte("menu"), f.coche("menu_replie")
		if f.present("langue_messages") {
			r.LangueMessages = f.texte("langue_messages")
		}
	}
	if err = r.valider(); err == nil {
		err = c.enregistrerInterface(q.r.Context(), avant, r, q.qui(), q.ip.String(), q.t)
	}
	if err == nil {
		err = c.alignerFuseauMessages(q.r.Context(), r.Fuseau, r.LangueMessages, q.qui(), q.t)
	}
	c.retour(q, "/settings/interface", err, q.T("réglages de l'interface enregistrés")+suite)
}

// ecrireLien : adresse de l'interface (gardée avec les réglages d'envoi).
func (c *Console) ecrireLien(q *req, lien string) error {
	rn, err := notif.LireReglages(q.r.Context(), c.db)
	if err != nil {
		return err
	}
	rn.Lien = lien
	return notif.EcrireReglages(q.r.Context(), c.db, rn, c.opt.Cle, q.qui(), q.t)
}

// alignerFuseauMessages : un seul fuseau (SPEC § 38) ; celui de l'interface
// sert aussi aux heures écrites dans les messages. La langue des messages
// (SPEC § 159), réglée au même endroit, suit le même chemin.
func (c *Console) alignerFuseauMessages(ctx context.Context, fuseau, langue, qui string, t time.Time) error {
	rn, err := notif.LireReglages(ctx, c.db)
	if err != nil || (rn.Fuseau == fuseau && rn.Langue == langue) {
		return err
	}
	rn.Fuseau, rn.Langue = fuseau, langue
	return notif.EcrireReglages(ctx, c.db, rn, c.opt.Cle, qui, t)
}

// enregistrerInterface : écrit les réglages (déjà validés) avec leur ligne
// d'audit, puis les applique. Sert au formulaire et à l'import.
func (c *Console) enregistrerInterface(ctx context.Context, avant, r ReglagesInterface, qui, adresse string, t time.Time) error {
	return c.appliquer(ctx, c.changerInterface(ctx, avant, r, qui, adresse, t))
}

func (c *Console) changerInterface(ctx context.Context, avant, r ReglagesInterface, qui, adresse string, t time.Time) reglageChange {
	b, _ := json.Marshal(r)
	a, _ := json.Marshal(avant)
	return reglageChange{
		ecrire: func(tx *sql.Tx) error {
			return errors.Join(ecrireReglage(ctx, tx, "interface", string(b), qui, t),
				Auditer(ctx, tx, qui, "reglages_interface", "interface", string(a), string(b), adresse, t))
		},
		suite: func() error {
			c.appliquerInterface(ctx, t)
			return nil
		}}
}

// --- Journal d'audit ----------------------------------------------------------------------

// destinatairesVue : carte « Destinataires par site ou groupe » (SPEC § 205).
// Rôle lecture : le sujet ntfy n'est pas montré (le connaître suffit pour
// lire les alertes, comme pour le canal ntfy).
func (c *Console) destinatairesVue(q *req, d *donneesNotif) {
	p, _ := c.parcChoix(q.r.Context())
	nb := func(cible string) int {
		if v, ok := strings.CutPrefix(cible, "site:"); ok {
			return p.nbSite[v]
		}
		return p.nbGroup[strings.TrimPrefix(cible, "groupe:")]
	}
	d.FDest.Index = -1
	if i, err := strconv.Atoi(q.r.URL.Query().Get("modifier_dest")); err == nil && i >= 0 && i < len(d.R.Destinataires) && q.admin() {
		x := d.R.Destinataires[i]
		d.FDest = formDest{Index: i, Cible: x.Cible, Canal: x.Canal, Adresse: x.Adresse, Note: x.Note}
	}
	for _, x := range d.R.Destinataires {
		v := vueDestinataire{Cible: texteCibleNotif(q, x.Cible), Canal: libellesCanauxDest[x.Canal], Adresse: x.Adresse, Note: x.Note,
			Machines: nb(x.Cible)}
		if x.Canal == notif.NomNtfy && !q.admin() {
			v.Adresse = secrets.Masque
		}
		d.Dest = append(d.Dest, v)
	}
	for _, n := range notif.CanauxDestinataires {
		if d.Actifs[n] {
			d.CanauxDest = append(d.CanauxDest, [2]string{n, libellesCanauxDest[n]})
		}
	}
	// Suggestions : chaque site et chaque groupe une fois, avec son nombre
	// de machines (comptes du parc, sans liste des machines).
	for _, s := range slices.SortedFunc(maps.Keys(p.nbSite), comparerNoms) {
		d.CiblesDest = append(d.CiblesDest, cibleDest{"site:" + s, accorderTexteL(q.l, q.Tf("site %s : %d machine(s)", s, p.nbSite[s]))})
	}
	for _, g := range slices.SortedFunc(maps.Keys(p.nbGroup), comparerNoms) {
		d.CiblesDest = append(d.CiblesDest, cibleDest{"groupe:" + g, accorderTexteL(q.l, q.Tf("groupe %s : %d machine(s)", g, p.nbGroup[g]))})
	}
}

// texteCibleNotif : « site:lyon » → « site lyon ».
func texteCibleNotif(q *req, cible string) string {
	if v, ok := strings.CutPrefix(cible, "site:"); ok {
		return q.Tf("site %s", v)
	}
	if v, ok := strings.CutPrefix(cible, "groupe:"); ok {
		return q.Tf("groupe %s", v)
	}
	return cible
}
