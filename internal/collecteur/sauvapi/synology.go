// SPDX-License-Identifier: GPL-3.0-or-later

package sauvapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/totp"
)

// NAS Synology : Hyper Backup et Active Backup for Business, par l'API web de
// DSM (port 5001), SPEC § 628. Appels, champs et codes d'erreur repris de
// gladys-synology (même auteur, Apache-2.0), réécrits en Go ; le code 2FA
// calculé à chaque connexion remplace l'appareil de confiance gardé.
//
// Appels faits, tous en lecture (toujours en POST : ni mot de passe ni session
// dans une adresse, donc dans aucun journal) :
//   - SYNO.API.Info query : API présentes, chemins, versions ;
//   - SYNO.API.Auth login, logout : session ;
//   - SYNO.Core.System info : modèle, version de DSM, heure du NAS ;
//   - SYNO.Backup.Task list, status ; SYNO.Backup.Version list ;
//   - SYNO.ActiveBackup.Task list.
//
// DSM ne documente pas les API de ces deux paquets : chaque champ absent est
// « inconnu », jamais zéro, et un résultat inconnu ne devient ni une réussite
// ni un échec.

const (
	sourceHyperBackup  = "hyperbackup"
	sourceActiveBackup = "activebackup"

	maxSynology = 200 // travaux lus par outil
	// relireAPIs : liste des API et heure du NAS relues à ce rythme.
	relireAPIs = time.Hour
	// relireVersions : compter les versions d'une tâche Hyper Backup peut
	// faire ouvrir sa destination (autre NAS, nuage) : après une nouvelle
	// sauvegarde, sinon toutes les 6 h.
	relireVersions = 6 * time.Hour
	// pauseRefus : DSM bloque une adresse après quelques connexions
	// refusées. Dès le deuxième refus de suite, un essai par demi-heure. Un
	// réglage changé relance la lecture tout de suite.
	pauseRefus = 30 * time.Minute
)

// reCheminDSM : chemin d'une API annoncé par le NAS.
var reCheminDSM = regexp.MustCompile(`^[A-Za-z0-9_-]+(/[A-Za-z0-9_-]+){0,4}\.cgi$`)

type (
	apiDSM struct {
		Chemin string `json:"path"`
		Min    int    `json:"minVersion"`
		Max    int    `json:"maxVersion"`
	}
	// erreurDSM : refus d'une API (« success » faux).
	erreurDSM struct {
		api  string
		code int
	}
	versionsLues struct {
		derniere string // last_bkp_time lu en même temps
		nombre   int    // -1 : inconnu
		le       time.Time
	}
	synology struct {
		c      *client
		heure  func() time.Time
		apis   map[string]apiDSM
		apisLe time.Time
		info   string         // « DS920+ · DSM 7.2.2 »
		fuseau *time.Location // celui du NAS (dates Hyper Backup sans fuseau)
		sid    string
		// Connexions refusées de suite, et reprise après une pause.
		refus   int
		reprise time.Time
		dernier error
		// finies : dernière exécution terminée de chaque tâche, montrée
		// pendant qu'une autre tourne.
		finies   map[string]Travail
		versions map[string]versionsLues
		lus      map[string]bool // outils déjà lus une fois
		// statutSimple : ce DSM refuse la liste longue des champs demandés.
		statutSimple bool
	}
)

func (e *erreurDSM) Error() string { return e.api + " : erreur DSM " + strconv.Itoa(e.code) }

func nouveauSynology(c *client) *synology {
	return &synology{c: c, heure: time.Now, fuseau: time.Local, finies: map[string]Travail{},
		versions: map[string]versionsLues{}, lus: map[string]bool{}}
}

// souple : valeur simple écrite en texte, en nombre ou en booléen selon la
// version de DSM ; un objet ou une liste compte comme absent.
type souple string

func (s *souple) UnmarshalJSON(b []byte) error {
	*s = ""
	switch b = bytes.TrimSpace(b); {
	case len(b) == 0 || b[0] == '{' || b[0] == '[' || string(b) == "null":
		return nil
	case b[0] == '"':
		var t string
		if err := json.Unmarshal(b, &t); err != nil {
			return err
		}
		*s = souple(strings.TrimSpace(t))
	default:
		*s = souple(b)
	}
	return nil
}

// entier : nombre entier positif ; -1 si absent ou illisible.
func (s souple) entier() int {
	n, err := strconv.Atoi(string(s))
	if err != nil || n < 0 {
		return -1
	}
	return n
}

func premier(v ...souple) souple {
	for _, x := range v {
		if x != "" {
			return x
		}
	}
	return ""
}

// causeDSM : erreur repérable d'un code DSM. Les codes 400 à 410 ne parlent
// de la connexion que pour SYNO.API.Auth.
func causeDSM(api string, code int) error {
	var cause error
	switch {
	case code == 105:
		cause = errDroits
	case api != "SYNO.API.Auth":
	case code == 400 || code == 401: // mot de passe faux, compte désactivé
		cause = errIdentifiants
	case code == 402:
		cause = errDroits
	case code == 403 || code == 404 || code == 406:
		cause = errCode2FA
	case code == 407:
		cause = errBloque
	case code >= 408 && code <= 410:
		cause = errMdpExpire
	}
	if cause == nil {
		return &erreurDSM{api, code}
	}
	return fmt.Errorf("%w (%s, code DSM %d)", cause, api, code)
}

// sessionPerdue : la session n'est plus reconnue, une connexion suffit.
func sessionPerdue(err error) bool {
	var e *erreurDSM
	return errors.As(err, &e) && (e.code == 106 || e.code == 107 || e.code == 119 || e.code == 498)
}

// appeler : un appel, dans la version demandée si le NAS la connaît.
func (s *synology) appeler(ctx context.Context, api, methode string, version int, plus url.Values, v any) error {
	a, ok := s.apis[api]
	if !ok {
		return &erreurDSM{api, 102}
	}
	if a.Max > 0 {
		version = min(version, a.Max)
	}
	f := url.Values{"api": {api}, "method": {methode}, "version": {strconv.Itoa(max(version, a.Min, 1))}}
	for k, x := range plus {
		f[k] = x
	}
	return s.poster(ctx, a.Chemin, api, f, v)
}

func (s *synology) poster(ctx context.Context, chemin, api string, f url.Values, v any) error {
	var r struct {
		Succes  bool            `json:"success"`
		Donnees json.RawMessage `json:"data"`
		Erreur  struct {
			Code int `json:"code"`
		} `json:"error"`
	}
	if err := s.c.appel(ctx, http.MethodPost, "/webapi/"+chemin, strings.NewReader(f.Encode()),
		"application/x-www-form-urlencoded", &r); err != nil {
		return err
	}
	if !r.Succes {
		return causeDSM(api, r.Erreur.Code)
	}
	if v != nil && len(r.Donnees) > 0 && json.Unmarshal(r.Donnees, v) != nil {
		return errReponse
	}
	return nil
}

// lire : un appel dans la session ; session perdue (NAS redémarré) : une
// nouvelle connexion, une fois.
func (s *synology) lire(ctx context.Context, api, methode string, version int, plus url.Values, v any) error {
	f := url.Values{"_sid": {s.sid}}
	for k, x := range plus {
		f[k] = x
	}
	err := s.appeler(ctx, api, methode, version, f, v)
	if sessionPerdue(err) {
		s.sid = ""
		if err = s.connecter(ctx); err == nil {
			f.Set("_sid", s.sid)
			err = s.appeler(ctx, api, methode, version, f, v)
		}
	}
	return err
}

// decouvrir : API présentes sur ce NAS (sans session).
func (s *synology) decouvrir(ctx context.Context) error {
	if s.apis != nil && s.heure().Sub(s.apisLe) < relireAPIs {
		return nil
	}
	lues := map[string]apiDSM{}
	if err := s.poster(ctx, "query.cgi", "SYNO.API.Info", url.Values{"api": {"SYNO.API.Info"}, "version": {"1"}, "method": {"query"},
		"query": {"SYNO.API.Auth,SYNO.Core.System,SYNO.Backup.Task,SYNO.Backup.Version,SYNO.ActiveBackup.Task"}}, &lues); err != nil {
		return err
	}
	for nom, a := range lues {
		if !reCheminDSM.MatchString(a.Chemin) {
			delete(lues, nom)
		}
	}
	if _, ok := lues["SYNO.API.Auth"]; !ok {
		return errAPI
	}
	s.apis, s.apisLe, s.info = lues, s.heure(), "" // version et heure du NAS : relues aussi
	return nil
}

// connecter : ouvre une session s'il n'y en a pas.
func (s *synology) connecter(ctx context.Context) error {
	if s.sid != "" {
		return nil
	}
	if s.dernier != nil && s.heure().Before(s.reprise) {
		return s.dernier
	}
	f := url.Values{"account": {s.c.cfg.Utilisateur}, "passwd": {s.c.cfg.MotDePasse}, "session": {"Mirador"}, "format": {"sid"}}
	if s.c.cfg.Cle2FA != "" {
		code, err := totp.A(s.c.cfg.Cle2FA, s.heure())
		if err != nil {
			return errCode2FA
		}
		f.Set("otp_code", code)
	}
	var r struct {
		SID string `json:"sid"`
	}
	err := s.appeler(ctx, "SYNO.API.Auth", "login", 6, f, &r)
	if err == nil && r.SID == "" {
		err = errReponse
	}
	if errors.Is(err, errIdentifiants) || errors.Is(err, errCode2FA) || errors.Is(err, errBloque) || errors.Is(err, errMdpExpire) || errors.Is(err, errDroits) {
		if s.refus++; s.refus > 1 {
			s.dernier, s.reprise = err, s.heure().Add(pauseRefus)
		}
		return err
	}
	if err != nil {
		return err
	}
	s.sid, s.refus, s.dernier = r.SID, 0, nil
	return nil
}

func (s *synology) releve(ctx context.Context) (*Releve, error) {
	if strings.HasPrefix(s.c.cfg.Cle2FA, config.PrefixeSecretChiffre) {
		return nil, errSecret
	}
	if err := s.decouvrir(ctx); err != nil {
		return nil, err
	}
	_, hyper := s.apis["SYNO.Backup.Task"]
	_, active := s.apis["SYNO.ActiveBackup.Task"]
	if !hyper && !active {
		s.apis = nil // un paquet installé entre-temps est vu à la prochaine lecture
		return nil, errSansOutil
	}
	if err := s.connecter(ctx); err != nil {
		return nil, err
	}
	s.lireSysteme(ctx)
	r := &Releve{Version: s.info}
	var echec, jamaisLu error
	for _, o := range []struct {
		present bool
		source  string
		lire    func(context.Context) ([]Travail, error)
	}{{hyper, sourceHyperBackup, s.hyperBackup}, {active, sourceActiveBackup, s.activeBackup}} {
		if !o.present {
			continue
		}
		ts, err := o.lire(ctx)
		r.Travaux = append(r.Travaux, ts...)
		var refus *erreurDSM
		switch {
		case err == nil:
			s.lus[o.source] = true
		case errors.As(err, &refus) && !s.lus[o.source]:
			jamaisLu = err // paquet installé, pas encore activé : ne gêne pas l'autre
		default:
			echec = err
		}
	}
	if echec == nil && len(s.lus) == 0 {
		echec = jamaisLu
	}
	return r, echec
}

// lireSysteme : modèle, version de DSM et fuseau du NAS (facultatif).
func (s *synology) lireSysteme(ctx context.Context) {
	if s.info != "" {
		return
	}
	var r struct {
		Modele  souple `json:"model"`
		Version souple `json:"firmware_ver"`
		Heure   souple `json:"time"`
	}
	if s.lire(ctx, "SYNO.Core.System", "info", 3, nil, &r) != nil {
		return
	}
	s.info = strings.Trim(propre(string(r.Modele))+" · "+propre(string(r.Version)), " ·")
	s.fuseau = fuseauNAS(string(r.Heure), s.heure())
}

// fuseauNAS : Hyper Backup écrit ses heures sans fuseau. L'écart entre
// l'heure affichée par le NAS et la nôtre le donne, au quart d'heure près. Même
// écart que le collecteur : son fuseau, qui connaît l'heure d'été.
func fuseauNAS(heure string, t time.Time) *time.Location {
	h := dateDSM(heure, time.UTC)
	if h.IsZero() {
		return time.Local
	}
	ecart := h.Sub(t).Round(15 * time.Minute)
	if ecart < -14*time.Hour || ecart > 14*time.Hour {
		return time.Local
	}
	if _, ici := t.In(time.Local).Zone(); int(ecart.Seconds()) == ici {
		return time.Local
	}
	return time.FixedZone("NAS", int(ecart.Seconds()))
}

// dateDSM : heure Unix (Active Backup) ou « 2026/12/19 03:05 » (Hyper Backup).
func dateDSM(s string, l *time.Location) time.Time {
	s = strings.ReplaceAll(strings.TrimSpace(s), "-", "/")
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		if n > 1e12 { // millisecondes
			n /= 1000
		}
		if n < 946684800 || n > 1e11 { // avant 2000 : « jamais »
			return time.Time{}
		}
		return time.Unix(n, 0)
	}
	for _, f := range []string{"2006/1/2 15:4:5", "2006/1/2 15:4"} {
		if t, err := time.ParseInLocation(f, s, l); err == nil && t.Year() >= 2000 {
			return t
		}
	}
	return time.Time{}
}

// Issues d'une exécution (mêmes codes que les autres tâches).
const (
	issueReussie = 0
	issueEchec   = 1
	issueErreurs = 2  // faite en partie : des données manquent
	issueInconnu = -1 // en cours, jamais faite ou mot inconnu
)

// Messages : l'API ne donne pas le texte de l'erreur, seulement le résultat.
// Traduits par le serveur.
const (
	messageAnnulee = "Sauvegarde annulée"
	messagePartie  = "Faite en partie : des données manquent"
	messageEchec   = "Échec signalé par le NAS : voir le journal du paquet dans DSM"
)

// issueDSM : résultat écrit en toutes lettres.
func issueDSM(mot string) (code int, message string) {
	switch strings.NewReplacer(" ", "_", "-", "_").Replace(strings.ToLower(strings.TrimSpace(mot))) {
	case "success", "succeeded", "done", "ok", "completed", "finished":
		return issueReussie, ""
	case "partial", "partial_success", "partially_completed":
		return issueErreurs, messagePartie
	case "fail", "failed", "failure", "error", "aborted", "interrupted", "timeout":
		return issueEchec, messageEchec
	case "cancel", "cancelled", "canceled":
		return issueEchec, messageAnnulee
	}
	return issueInconnu, ""
}

// enCoursDSM : la tâche sauvegarde en ce moment.
func enCoursDSM(mots ...souple) bool {
	for _, m := range mots {
		switch strings.ToLower(string(m)) {
		case "backup", "backingup", "backing_up", "running", "resuming":
			return true
		}
	}
	return false
}

// conclure : garde une exécution terminée ; sinon (en cours, résultat
// inconnu) montre la dernière connue.
func (s *synology) conclure(cle string, t Travail, code int, message string, enCours bool) Travail {
	if code != issueInconnu && !t.Fin.IsZero() {
		if t.Debut.IsZero() || t.Debut.After(t.Fin) {
			t.Debut = t.Fin
		}
		t.Code, t.Message = code, message
		s.finies[cle] = t
		if enCours {
			t.EnCours = true
		}
		return t
	}
	debut, avant := t.Debut, s.finies[cle]
	t.Debut, t.Fin, t.Code, t.Message = avant.Debut, avant.Fin, avant.Code, avant.Message
	if t.Resume == nil {
		t.Resume = avant.Resume
	}
	if enCours {
		t.EnCours = true
		if debut.After(t.Fin) {
			t.Debut = debut
		}
	}
	return t
}

type tacheHB struct {
	ID       souple `json:"task_id"`
	IDCourt  souple `json:"id"`
	Nom      souple `json:"name"`
	NomLong  souple `json:"task_name"`
	Etat     souple `json:"state"`
	Statut   souple `json:"status"`
	Resultat souple `json:"last_bkp_result"`
	Derniere souple `json:"last_bkp_time"`
	Fin      souple `json:"last_bkp_end_time"`
	Suivante souple `json:"next_bkp_time"`
}

// hyperBackup : une liste, puis l'état de chaque tâche.
func (s *synology) hyperBackup(ctx context.Context) ([]Travail, error) {
	var l struct {
		Taches listeBornee[tacheHB] `json:"task_list"`
		Autre  listeBornee[tacheHB] `json:"tasks"`
	}
	if err := s.lire(ctx, "SYNO.Backup.Task", "list", 1, nil, &l); err != nil {
		return nil, err
	}
	liste := l.Taches
	if liste == nil {
		liste = l.Autre
	}
	liste = liste[:min(len(liste), maxSynology)]
	var out []Travail
	var echec error
	presentes := map[string]bool{}
	noms := map[string]bool{}
	for i := range liste {
		t := liste[i]
		id := string(premier(t.ID, t.IDCourt))
		nom := nomUnique(noms, string(premier(t.NomLong, t.Nom)), id)
		if nom == "" {
			continue
		}
		if id != "" {
			if err := s.statutHB(ctx, id, &t); err != nil && echec == nil {
				var refus *erreurDSM
				if !errors.As(err, &refus) { // réseau ou droits : à montrer
					echec = err
				}
			}
		}
		cle := sourceHyperBackup + "\x00" + id + "\x00" + nom
		presentes[cle] = true
		x := Travail{Nom: nom, Source: sourceHyperBackup, Debut: dateDSM(string(t.Derniere), s.fuseau),
			Fin: dateDSM(string(t.Fin), s.fuseau), Prochaine: dateDSM(string(t.Suivante), s.fuseau)}
		if x.Fin.Before(x.Debut) { // fin absente, ou celle d'une exécution d'avant
			x.Fin = x.Debut
		}
		if n := s.versionsHB(ctx, id, string(t.Derniere)); n >= 0 {
			x.Resume = []Info{{"Versions gardées", strconv.Itoa(n)}}
		}
		code, message := issueDSM(string(t.Resultat))
		out = append(out, s.conclure(cle, x, code, message, enCoursDSM(t.Resultat, t.Statut)))
	}
	s.oublier(sourceHyperBackup, presentes, echec)
	return out, echec
}

// statutHB : résultat et heures d'une tâche, ajoutés à sa ligne.
func (s *synology) statutHB(ctx context.Context, id string, t *tacheHB) error {
	champs := `["last_bkp_result","last_bkp_time","last_bkp_end_time","next_bkp_time"]`
	if s.statutSimple {
		champs = `["last_bkp_result","last_bkp_time"]`
	}
	err := s.lire(ctx, "SYNO.Backup.Task", "status", 1, url.Values{"task_id": {id}, "additional": {champs}}, t)
	var refus *erreurDSM
	if errors.As(err, &refus) && !s.statutSimple {
		// Champs en trop pour ce DSM : ceux lus par gladys-synology.
		if err = s.lire(ctx, "SYNO.Backup.Task", "status", 1, url.Values{"task_id": {id}, "additional": {`["last_bkp_result","last_bkp_time"]`}}, t); err == nil {
			s.statutSimple = true
		}
	}
	return err
}

// versionsHB : nombre de versions gardées ; -1 si DSM ne le dit pas. Un
// échec garde le dernier nombre connu et ne gêne jamais le reste.
func (s *synology) versionsHB(ctx context.Context, id, derniere string) int {
	if _, ok := s.apis["SYNO.Backup.Version"]; !ok || id == "" {
		return -1
	}
	v, connu := s.versions[id]
	if connu && v.derniere == derniere && s.heure().Sub(v.le) < relireVersions {
		return v.nombre
	}
	if !connu {
		v.nombre = -1
	}
	var r struct {
		Total souple                `json:"total"`
		Liste listeBornee[struct{}] `json:"version_info_list"`
	}
	// « list » n'existe qu'à partir de la version 2 (la 1 répond 103).
	if s.lire(ctx, "SYNO.Backup.Version", "list", 2, url.Values{"task_id": {id}}, &r) == nil {
		if n := r.Total.entier(); n >= 0 {
			v.nombre = n
		} else if r.Liste != nil {
			v.nombre = len(r.Liste)
		}
	}
	v.derniere, v.le = derniere, s.heure()
	s.versions[id] = v
	return v.nombre
}

type (
	resultatABB struct {
		Statut  souple `json:"status"`
		Debut   souple `json:"time_start"`
		Fin     souple `json:"time_end"`
		OK      souple `json:"success_count"`
		Erreurs souple `json:"error_count"`
		Alertes souple `json:"warning_count"`
		Octets  souple `json:"transfered_bytes"`
	}
	versionABB struct {
		Statut souple `json:"status"`
		Debut  souple `json:"time_start"`
		Fin    souple `json:"time_end"`
	}
	tacheABB struct {
		ID       souple                  `json:"task_id"`
		IDCourt  souple                  `json:"id"`
		NomLong  souple                  `json:"task_name"`
		Nom      souple                  `json:"name"`
		Statut   souple                  `json:"status"`
		Suivante souple                  `json:"next_trigger_time"`
		Dernier  objet[resultatABB]      `json:"last_result"`
		Versions listeBornee[versionABB] `json:"versions"`
	}
)

// objet : objet JSON ; toute autre forme compte comme absente.
type objet[T any] struct{ V T }

func (o *objet[T]) UnmarshalJSON(b []byte) error {
	if b = bytes.TrimSpace(b); len(b) == 0 || b[0] != '{' {
		return nil
	}
	return json.Unmarshal(b, &o.V)
}

func (s *synology) listeABB(ctx context.Context, plus url.Values) ([]tacheABB, error) {
	var l struct {
		Taches listeBornee[tacheABB] `json:"tasks"`
		Autre  listeBornee[tacheABB] `json:"task_list"`
	}
	if err := s.lire(ctx, "SYNO.ActiveBackup.Task", "list", 1, plus, &l); err != nil {
		return nil, err
	}
	if l.Taches == nil {
		l.Taches = l.Autre
	}
	return l.Taches, nil
}

// activeBackup : une seule liste, avec le dernier résultat de chaque tâche.
// Il manque sur une tâche : son détail est demandé à part.
func (s *synology) activeBackup(ctx context.Context) ([]Travail, error) {
	liste, err := s.listeABB(ctx, url.Values{"load_result": {"true"}, "load_status": {"true"}})
	if err != nil {
		return nil, err
	}
	liste = liste[:min(len(liste), maxSynology)]
	var out []Travail
	var echec error
	presentes := map[string]bool{}
	noms := map[string]bool{}
	for i := range liste {
		t := liste[i]
		id := string(premier(t.ID, t.IDCourt))
		nom := nomUnique(noms, string(premier(t.NomLong, t.Nom)), id)
		if nom == "" {
			continue
		}
		if n, err := strconv.Atoi(id); err == nil && t.Dernier.V.Statut == "" {
			detail, err := s.listeABB(ctx, url.Values{"load_verify_status": {"true"}, "load_versions": {"true"},
				"filter": {`{"task_id":` + strconv.Itoa(n) + `,"data_formats":[1,4]}`}})
			var refus *erreurDSM
			if err != nil && !errors.As(err, &refus) && echec == nil {
				echec = err
			}
			for _, d := range detail {
				if premier(d.ID, d.IDCourt) == premier(t.ID, t.IDCourt) {
					t.Dernier, t.Versions = d.Dernier, d.Versions
				}
			}
		}
		cle := sourceActiveBackup + "\x00" + id + "\x00" + nom
		presentes[cle] = true
		x := Travail{Nom: nom, Source: sourceActiveBackup, Prochaine: dateDSM(string(t.Suivante), s.fuseau)}
		code, message := issueInconnu, ""
		enCours := enCoursDSM(t.Statut)
		if d := t.Dernier.V; d.Statut != "" {
			x.Debut, x.Fin = dateDSM(string(d.Debut), s.fuseau), dateDSM(string(d.Fin), s.fuseau)
			code, message = issueABB(d.Statut)
			if code != issueInconnu {
				if x.Fin.IsZero() {
					x.Fin = x.Debut
				}
				x.Resume = resumeABB(d)
			} else if !x.Debut.IsZero() && x.Fin.IsZero() {
				enCours = true
			}
		} else {
			// Pas de résultat d'ensemble : la version la plus récente, si elle
			// est réussie (état 3, lu par gladys-synology).
			for _, v := range t.Versions {
				if fin := dateDSM(string(v.Fin), s.fuseau); v.Statut == "3" && fin.After(x.Fin) {
					x.Debut, x.Fin, code = dateDSM(string(v.Debut), s.fuseau), fin, issueReussie
				}
			}
		}
		out = append(out, s.conclure(cle, x, code, message, enCours))
	}
	s.oublier(sourceActiveBackup, presentes, echec)
	return out, echec
}

// issueABB : état d'une exécution Active Backup.
func issueABB(statut souple) (int, string) {
	switch statut {
	case "2":
		return issueReussie, ""
	case "3":
		return issueErreurs, messagePartie
	case "4":
		return issueEchec, messageEchec
	case "5":
		return issueEchec, messageAnnulee
	}
	return issueDSM(string(statut))
}

func resumeABB(d resultatABB) []Info {
	var out []Info
	for _, x := range []struct {
		nom string
		n   int
	}{{"Machines réussies", d.OK.entier()}, {"Erreurs", d.Erreurs.entier()}, {"Avertissements", d.Alertes.entier()}} {
		if x.n > 0 {
			out = append(out, Info{x.nom, strconv.Itoa(x.n)})
		}
	}
	if o, err := strconv.ParseFloat(string(d.Octets), 64); err == nil && o > 0 {
		out = append(out, Info{"Envoyé", tailleIEC(o)})
	}
	return out
}

// tailleIEC : « 8.7 GiB », la forme que le serveur sait déjà réécrire dans la
// langue de la page (chiffres de PBS).
func tailleIEC(o float64) string {
	u := []string{"B", "KiB", "MiB", "GiB", "TiB"}
	i := 0
	for o >= 1024 && i < len(u)-1 {
		o, i = o/1024, i+1
	}
	return strings.TrimSuffix(strconv.FormatFloat(o, 'f', 1, 64), ".0") + " " + u[i]
}

// nomUnique : nom affichable ; deux tâches du même nom se distinguent par
// leur numéro.
func nomUnique(vus map[string]bool, nom, id string) string {
	nom = propre(nom)
	if nom == "" && id != "" {
		nom = "n° " + propre(id)
	}
	if nom != "" && vus[nom] {
		nom += " (" + propre(id) + ")"
	}
	if nom == "" || vus[nom] {
		return ""
	}
	vus[nom] = true
	return nom
}

// oublier : tâches supprimées du NAS.
func (s *synology) oublier(source string, presentes map[string]bool, echec error) {
	if echec != nil {
		return
	}
	ids := map[string]bool{}
	for k := range presentes {
		ids[strings.Split(k, "\x00")[1]] = true
	}
	for k := range s.finies {
		if strings.HasPrefix(k, source+"\x00") && !presentes[k] {
			delete(s.finies, k)
		}
	}
	if source == sourceHyperBackup {
		for id := range s.versions {
			if !ids[id] {
				delete(s.versions, id)
			}
		}
	}
}

// fermer : la session est rendue (au mieux, 5 s au plus).
func (s *synology) fermer() {
	if s.sid == "" {
		return
	}
	ctx, fin := context.WithTimeout(context.Background(), 5*time.Second)
	defer fin()
	_ = s.appeler(ctx, "SYNO.API.Auth", "logout", 6, url.Values{"session": {"Mirador"}, "_sid": {s.sid}}, nil)
	s.sid = ""
}
