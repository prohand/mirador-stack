// SPDX-License-Identifier: GPL-3.0-or-later

package sauvapi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/agent/metrics"
	"mirador-stack/internal/totp"
)

// Faux NAS Synology (SPEC § 628). Formes des réponses tirées des essais de
// gladys-synology. Aucun vrai NAS n'est contacté.

const cle2FATest = "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ" // #nosec G101 -- clé d'exemple de la RFC 6238

const (
	dsmAPIs = `{"SYNO.API.Auth":{"path":"entry.cgi","minVersion":1,"maxVersion":7},"SYNO.Core.System":{"path":"entry.cgi","minVersion":1,"maxVersion":3},
 "SYNO.Backup.Task":{"path":"entry.cgi","minVersion":1,"maxVersion":1},"SYNO.Backup.Version":{"path":"entry.cgi","minVersion":1,"maxVersion":2},
 "SYNO.ActiveBackup.Task":{"path":"entry.cgi","minVersion":1,"maxVersion":1}}`
	hbListe = `{"task_list":[{"task_id":1,"name":"Photos vers le nuage","state":"backupable","status":"none"},
 {"task_id":2,"name":"Documents","state":"backupable","status":"none"},{"task_id":3,"name":"Documents","state":"backupable","status":"none"},
 {"task_id":4,"name":"Jamais faite","state":"backupable","status":"none"}],"total":4}`
	abbListe = `{"tasks":[
 {"task_id":7,"task_name":"Hyper-V","status":"waiting","next_trigger_time":1797200000,"last_result":{"status":3,"time_start":1797110000,"time_end":1797113600,"success_count":2,"error_count":1,"warning_count":0,"transfered_bytes":9341553869}},
 {"task_id":8,"task_name":"Postes","status":"backingup","last_result":{"status":2,"time_start":1797100000,"time_end":1797101000,"success_count":5,"error_count":0}},
 {"task_id":9,"task_name":"Serveur fichiers","status":"waiting","last_result":{}}],"total":3}`
	abbDetail = `{"tasks":[{"task_id":9,"versions":[{"status":3,"time_start":1797000000,"time_end":1797000900},{"status":2,"time_start":1797050000,"time_end":1797050900}]}]}`
)

// fauxNAS : réponses réglables, appels notés.
type fauxNAS struct {
	faux
	apis, heure string
	statut      map[string]string // réponses de SYNO.Backup.Task status
	refusLogin  int               // code d'erreur de la connexion
	refusABB    int
	refusLong   bool // refuse la liste longue de champs
	perdue      bool // session oubliée une fois
	codes       []string
	pannes      bool // Active Backup : connexion coupée
}

func (f *fauxNAS) demarrer(t *testing.T) config.SauvegardeAPI {
	if f.apis == "" {
		f.apis = dsmAPIs
	}
	if f.statut == nil {
		f.statut = map[string]string{
			"1": `{"last_bkp_result":"done","last_bkp_time":"2026/12/19 03:00","last_bkp_end_time":"2026/12/19 03:42","next_bkp_time":"2026/12/20 03:00"}`,
			"2": `{"last_bkp_result":"failed","last_bkp_time":"2026/12/19 04:00","last_bkp_end_time":"2026/12/18 04:30"}`,
			"3": `{"last_bkp_result":"cancel","last_bkp_time":1797110000}`,
			"4": `{"last_bkp_result":"none","last_bkp_time":""}`,
		}
	}
	demarrer(t, &f.faux, func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		p := r.PostForm
		api, methode := p.Get("api"), p.Get("method")
		f.noter(api+" "+methode, r.URL.RawQuery+"|"+p.Encode())
		oui := func(s string) { _, _ = io.WriteString(w, `{"success":true,"data":`+s+`}`) }
		non := func(c int) { _, _ = fmt.Fprintf(w, `{"success":false,"error":{"code":%d}}`, c) }
		if r.Method != http.MethodPost || !strings.HasPrefix(r.URL.Path, "/webapi/") {
			w.WriteHeader(404)
			return
		}
		if api != "SYNO.API.Info" && api != "SYNO.API.Auth" {
			if f.perdue {
				f.perdue = false
				non(119)
				return
			}
			if p.Get("_sid") != "session-dsm" {
				non(106)
				return
			}
		}
		switch api + " " + methode {
		case "SYNO.API.Info query":
			oui(f.apis)
		case "SYNO.API.Auth login":
			f.codes = append(f.codes, p.Get("otp_code"))
			if f.refusLogin != 0 {
				non(f.refusLogin)
				return
			}
			oui(`{"sid":"session-dsm"}`)
		case "SYNO.API.Auth logout":
			oui(`{}`)
		case "SYNO.Core.System info":
			oui(`{"model":"DS920+","firmware_ver":"DSM 7.2.2-72806","time":"` + f.heure + `"}`)
		case "SYNO.Backup.Task list":
			oui(hbListe)
		case "SYNO.Backup.Task status":
			if f.refusLong && strings.Contains(p.Get("additional"), "next_bkp_time") {
				non(120)
				return
			}
			oui(f.statut[p.Get("task_id")])
		case "SYNO.Backup.Version list":
			if p.Get("version") != "2" {
				non(103)
				return
			}
			oui(`{"total":12,"version_info_list":[{}]}`)
		case "SYNO.ActiveBackup.Task list":
			switch {
			case f.pannes:
				w.WriteHeader(500)
			case f.refusABB != 0:
				non(f.refusABB)
			case p.Get("filter") != "":
				oui(abbDetail)
			default:
				oui(abbListe)
			}
		default:
			non(103)
		}
	})
	return config.SauvegardeAPI{Machine: "nas", Logiciel: config.LogicielSynology, Adresse: f.srv.URL, Utilisateur: "mirador", MotDePasse: "s&cret=1"}
}

func lecteurNAS(t *testing.T, cfg config.SauvegardeAPI, heure *time.Time) *synology {
	t.Helper()
	s := nouveauLecteur(nouveauClient(cfg)).(*synology)
	s.heure = func() time.Time { return *heure }
	return s
}

func TestSynology(t *testing.T) {
	maintenant := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	// Le NAS affiche deux heures d'avance sur UTC.
	f := &fauxNAS{heure: "2026-12-19 14:0:12"}
	cfg := f.demarrer(t)
	s := lecteurNAS(t, cfg, &maintenant)
	r, err := s.releve(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if r.Version != "DS920+ · DSM 7.2.2-72806" || len(r.Travaux) != 7 {
		t.Fatalf("relevé : %+v", r)
	}
	par := map[string]Travail{}
	for _, x := range r.Travaux {
		par[x.Source+"/"+x.Nom] = x
	}
	utc := func(s string) time.Time { return paris(s) }
	if x := par["hyperbackup/Photos vers le nuage"]; x.Code != 0 || !x.Debut.Equal(utc("2026-12-19T01:00:00Z")) || !x.Fin.Equal(utc("2026-12-19T01:42:00Z")) ||
		!x.Prochaine.Equal(utc("2026-12-20T01:00:00Z")) || len(x.Resume) != 1 || x.Resume[0] != (Info{"Versions gardées", "12"}) {
		t.Errorf("Hyper Backup réussie : %+v", x)
	}
	// Heure de fin d'une exécution d'avant : pas prise pour celle-ci.
	if x := par["hyperbackup/Documents"]; x.Code != 1 || !x.Fin.Equal(utc("2026-12-19T02:00:00Z")) {
		t.Errorf("Hyper Backup en échec : %+v", x)
	}
	if x := par["hyperbackup/Documents (3)"]; x.Code != 1 || x.Message != messageAnnulee || x.Fin.Unix() != 1797110000 {
		t.Errorf("Hyper Backup annulée, nom en double : %+v", x)
	}
	if x := par["hyperbackup/Jamais faite"]; !x.Fin.IsZero() || !x.Debut.IsZero() {
		t.Errorf("jamais faite : %+v", x)
	}
	if x := par["activebackup/Hyper-V"]; x.Code != 2 || x.Fin.Unix() != 1797113600 || x.Prochaine.Unix() != 1797200000 || len(x.Resume) != 3 ||
		x.Resume[1] != (Info{"Erreurs", "1"}) || x.Resume[2] != (Info{"Envoyé", "8.7 GiB"}) {
		t.Errorf("Active Backup partielle : %+v", x)
	}
	if x := par["activebackup/Postes"]; x.Code != 0 || !x.EnCours || x.Fin.Unix() != 1797101000 {
		t.Errorf("Active Backup en cours : %+v", x)
	}
	// Sans résultat d'ensemble : la version réussie la plus récente.
	if x := par["activebackup/Serveur fichiers"]; x.Code != 0 || x.Fin.Unix() != 1797000900 {
		t.Errorf("Active Backup lue par ses versions : %+v", x)
	}
	// Mot de passe et session : dans le corps, jamais dans l'adresse.
	if c := f.corps["SYNO.API.Auth login"]; !strings.HasPrefix(c, "|") || !strings.Contains(c, "passwd=s%26cret%3D1") || strings.Contains(c, "otp_code") {
		t.Errorf("connexion : %s", c)
	}
	// Deuxième lecture : même session, versions pas recomptées ; session
	// perdue : une nouvelle connexion ; nouvelle sauvegarde : recompte.
	compter := func(op string) int { return strings.Count(f.operations(), op) }
	nv := compter("SYNO.Backup.Version list")
	f.perdue = true
	f.statut["1"] = `{"last_bkp_result":"backingup","last_bkp_time":"2026/12/20 03:00"}`
	maintenant = maintenant.Add(5 * time.Minute)
	if r, err = s.releve(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := compter("SYNO.API.Auth login"); n != 2 {
		t.Errorf("%d connexions", n)
	}
	if n := compter("SYNO.Backup.Version list"); n != nv+1 {
		t.Errorf("versions comptées %d fois après %d", n, nv)
	}
	// En cours : la dernière exécution terminée reste montrée.
	if x := r.Travaux[0]; !x.EnCours || x.Code != 0 || !x.Fin.Equal(utc("2026-12-19T01:42:00Z")) || !x.Debut.Equal(utc("2026-12-20T01:00:00Z")) {
		t.Errorf("en cours : %+v", x)
	}
	s.fermer()
	if !strings.HasSuffix(f.operations(), "SYNO.API.Auth logout") {
		t.Error("session pas rendue")
	}
	// Rien d'autre que des lectures.
	permis := map[string]bool{"SYNO.API.Info query": true, "SYNO.API.Auth login": true, "SYNO.API.Auth logout": true, "SYNO.Core.System info": true,
		"SYNO.Backup.Task list": true, "SYNO.Backup.Task status": true, "SYNO.Backup.Version list": true, "SYNO.ActiveBackup.Task list": true}
	for _, op := range strings.Split(f.operations(), ",") {
		if !permis[op] {
			t.Errorf("appel inattendu : %s", op)
		}
	}
}

// Connexion refusée : bon motif, et le NAS n'est pas martelé.
func TestSynologyConnexionRefusee(t *testing.T) {
	for code, motif := range map[int]string{400: "identifiants", 401: "identifiants", 402: "droits", 403: "code2fa", 404: "code2fa", 406: "code2fa",
		407: "bloque", 408: "mdp_expire", 410: "mdp_expire"} {
		maintenant := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
		f := &fauxNAS{refusLogin: code}
		s := lecteurNAS(t, f.demarrer(t), &maintenant)
		for i := 0; i < 6; i++ { // 25 min
			if _, err := s.releve(context.Background()); Motif(err) != motif || strings.Contains(err.Error(), "s&cret") {
				t.Fatalf("%d : %v (%s)", code, err, Motif(err))
			}
			maintenant = maintenant.Add(5 * time.Minute)
		}
		if len(f.codes) != 2 {
			t.Errorf("%d : %d connexions en 25 min", code, len(f.codes))
		}
		maintenant = maintenant.Add(10 * time.Minute)
		f.refusLogin = 0
		if _, err := s.releve(context.Background()); err != nil {
			t.Errorf("%d : pas repris : %v", code, err)
		}
	}
}

// Double authentification : le code du moment est calculé et envoyé.
func TestSynology2FA(t *testing.T) {
	maintenant := time.Unix(1111111109, 0)
	f := &fauxNAS{}
	cfg := f.demarrer(t)
	cfg.Cle2FA = cle2FATest
	s := lecteurNAS(t, cfg, &maintenant)
	if _, err := s.releve(context.Background()); err != nil {
		t.Fatal(err)
	}
	if attendu, _ := totp.A(cle2FATest, maintenant); len(f.codes) != 1 || f.codes[0] != attendu || attendu != "081804" {
		t.Errorf("codes envoyés : %v", f.codes)
	}
	// Clé que le serveur n'a pas pu déchiffrer : rien n'est envoyé.
	cfg.Cle2FA = config.PrefixeSecretChiffre + "x"
	s = lecteurNAS(t, cfg, &maintenant)
	if _, err := s.releve(context.Background()); Motif(err) != "secret" || len(f.codes) != 1 {
		t.Errorf("clé chiffrée : %v, %d connexions", err, len(f.codes))
	}
}

// Un seul des deux outils lisible, ou aucun.
func TestSynologyUnSeulOutil(t *testing.T) {
	maintenant := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	lire := func(f *fauxNAS) (*Releve, error, *synology) {
		s := lecteurNAS(t, f.demarrer(t), &maintenant)
		r, err := s.releve(context.Background())
		return r, err, s
	}
	// Active Backup installé mais pas activé : Hyper Backup seul, sans erreur.
	f := &fauxNAS{refusABB: 1000}
	if r, err, s := lire(f); err != nil || len(r.Travaux) != 4 {
		t.Errorf("pas activé : %v %+v", err, r)
	} else {
		// Lu une fois, puis en panne : montré.
		f.refusABB = 0
		_, _ = s.releve(context.Background())
		f.refusABB = 1000
		if r, err = s.releve(context.Background()); err == nil || len(r.Travaux) != 4 {
			t.Errorf("outil perdu pas signalé : %v", err)
		}
	}
	// Droit refusé : toujours montré, l'autre outil reste lu.
	if r, err, _ := lire(&fauxNAS{refusABB: 105}); !errors.Is(err, errDroits) || len(r.Travaux) != 4 {
		t.Errorf("droit refusé : %v", err)
	}
	if r, err, _ := lire(&fauxNAS{pannes: true}); Motif(err) != "http" || len(r.Travaux) != 4 {
		t.Errorf("panne : %v", err)
	}
	// Aucun des deux paquets ; chemin d'API piégé.
	sans := `{"SYNO.API.Auth":{"path":"entry.cgi","maxVersion":7}}`
	if _, err, _ := lire(&fauxNAS{apis: sans}); Motif(err) != "sans_outil" {
		t.Errorf("aucun paquet : %v", err)
	}
	for _, chemin := range []string{"../../autre.cgi", "//ailleurs.exemple/x.cgi", "entry.cgi?x=1", ""} {
		if _, err, _ := lire(&fauxNAS{apis: strings.ReplaceAll(sans, "entry.cgi", chemin)}); Motif(err) != "api" {
			t.Errorf("chemin %q : %v", chemin, err)
		}
	}
	// DSM qui refuse les champs en plus : la liste courte, une fois pour toutes.
	f = &fauxNAS{refusLong: true}
	r, err, s := lire(f)
	if err != nil || r.Travaux[0].Code != 0 || r.Travaux[0].Fin.IsZero() || !s.statutSimple {
		t.Errorf("liste courte : %v %+v", err, r)
	}
}

// Séries envoyées : deux sources pour un NAS, et relevé incomplet envoyé.
func TestSynologySeries(t *testing.T) {
	f := &fauxNAS{refusABB: 105}
	cfg := f.demarrer(t)
	c := nouveauClient(cfg)
	l := nouveauLecteur(c)
	dernier := ""
	var series []string
	envoyer := func(b *metrics.Batch) {
		series = nil
		for _, x := range b.Samples {
			e := x.Name
			for _, y := range x.Labels {
				if y.Name != "" {
					e += " " + y.Name + "=" + y.Value
				}
			}
			series = append(series, fmt.Sprintf("%s %v", e, x.Value))
		}
	}
	tour(context.Background(), cfg, c, l, envoyer, nil, &dernier)
	tout := strings.Join(series, "\n")
	for _, a := range []string{"up 0", "motif=droits", "mirador_tache_code source=hyperbackup tache=Documents 1", "empreinte="} {
		if !strings.Contains(tout, a) {
			t.Errorf("série absente : %s\n%s", a, tout)
		}
	}
	f.refusABB = 0
	tour(context.Background(), cfg, c, l, envoyer, nil, &dernier)
	tout = strings.Join(series, "\n")
	for _, a := range []string{"up 1", "mirador_tache_code source=activebackup tache=Hyper-V 2",
		"mirador_tache_resume source=hyperbackup tache=Photos vers le nuage rang=1 nom=Versions gardées valeur=12 1", "mirador_sauvapi_travaux 7"} {
		if !strings.Contains(tout, a) {
			t.Errorf("série absente : %s\n%s", a, tout)
		}
	}
	if strings.Count(tout, "mirador_sauvapi_certificat_info") != 1 {
		t.Error("certificat en double")
	}
}

func TestDateEtFuseauDSM(t *testing.T) {
	tz := time.FixedZone("x", 3600)
	for s, attendu := range map[string]string{"2026/12/19 03:05": "2026-12-19T02:05:00Z", "2026-1-2 3:4:5": "2026-01-02T02:04:05Z",
		"1797110000": "2026-12-12T21:13:20Z", "1797110000000": "2026-12-12T21:13:20Z"} {
		if d := dateDSM(s, tz); d.UTC().Format(time.RFC3339) != attendu {
			t.Errorf("%s : %s", s, d.UTC())
		}
	}
	for _, s := range []string{"", "0", "-1", "jamais", "1970/01/01 01:00"} {
		if !dateDSM(s, tz).IsZero() {
			t.Errorf("%q : date lue", s)
		}
	}
	t0 := time.Date(2026, 7, 1, 10, 0, 0, 0, time.UTC)
	if _, n := t0.In(fuseauNAS("2026/7/1 15:31:40", t0)).Zone(); n != 5*3600+1800 {
		t.Errorf("fuseau : %d s", n)
	}
	if fuseauNAS("", t0) != time.Local || fuseauNAS("2001/1/1 0:0:0", t0) != time.Local || fuseauNAS(t0.In(time.Local).Format("2006/1/2 15:4:5"), t0) != time.Local {
		t.Error("fuseau du collecteur attendu")
	}
}

// Réponses piégées ou d'une autre forme : jamais d'arrêt, jamais de faux résultat.
func FuzzSynology(f *testing.F) {
	for _, s := range []string{hbListe, abbListe, abbDetail, dsmAPIs, `[]`, `{"task_list":{"1":{}}}`, `{"tasks":[{"task_id":{},"task_name":[],"last_result":"x"}]}`} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, corps string) {
		s := nouveauSynology(&client{})
		s.c.http = &http.Client{Transport: reponse(func(r *http.Request) string {
			_ = r.ParseForm()
			if r.PostForm.Get("api") == "SYNO.API.Info" {
				return `{"success":true,"data":` + dsmAPIs + `}`
			}
			if r.PostForm.Get("method") == "login" {
				return `{"success":true,"data":{"sid":"a"}}`
			}
			return `{"success":true,"data":` + corps + `}`
		})}
		s.c.base = "https://nas.invalid"
		r, _ := s.releve(context.Background())
		if r == nil {
			return
		}
		for _, x := range r.Travaux {
			if x.Nom == "" || len([]rune(x.Nom)) > 2*longueurMax+4 || (x.Source != sourceHyperBackup && x.Source != sourceActiveBackup) {
				t.Fatalf("travail : %+v", x)
			}
		}
	})
}

type reponse func(*http.Request) string

func (f reponse) RoundTrip(r *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(f(r))), Request: r}, nil
}

func BenchmarkLectureSynology(b *testing.B) {
	f := &fauxNAS{}
	cfg := f.demarrer(&testing.T{})
	defer f.srv.Close()
	c := nouveauClient(cfg)
	l := nouveauLecteur(c)
	dernier := ""
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tour(context.Background(), cfg, c, l, func(*metrics.Batch) {}, nil, &dernier)
	}
}
