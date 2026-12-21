// SPDX-License-Identifier: GPL-3.0-or-later

package sauvapi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/agent/metrics"
)

// Faux serveurs (forme des réponses tirée de la documentation des deux
// API, raccourcie). Aucun vrai serveur n'est contacté.

const (
	veeamEtats = `{"data":[
 {"id":"j1","name":"Sauvegarde VM prod","type":"VSphereBackup","status":"inactive","lastRun":"2026-12-19T22:00:05+01:00","lastResult":"Failed","nextRun":"2026-12-20T22:00:00+01:00","repositoryName":"Depot NAS","objectsCount":12},
 {"id":"j2","name":"Copie hors site","type":"BackupCopy","status":"running","lastRun":"2026-12-19T23:00:00+01:00","lastResult":"Warning","nextRun":"","repositoryName":"S3"},
 {"id":"j3","name":"Ancien travail","type":"VSphereBackup","status":"disabled","lastResult":"Success"},
 {"id":"j4","name":"Agent serveur fichiers","type":"WindowsAgentBackup","status":"inactive","lastRun":"2026-12-19T21:00:00+01:00","lastResult":"Success"}
],"pagination":{"total":4}}`
	veeamSessions = `{"data":[
 {"jobId":"j2","name":"Copie hors site","creationTime":"2026-12-20T01:00:00+01:00","endTime":"0001-01-01T00:00:00","state":"Working","result":{"result":"None"}},
 {"jobId":"j1","name":"Sauvegarde VM prod","creationTime":"2026-12-19T22:00:05+01:00","endTime":"2026-12-19T22:41:10+01:00","state":"Stopped","result":{"result":"Failed","message":"Error: insufficient free space\non repository"}},
 {"jobId":"j2","name":"Copie hors site","creationTime":"2026-12-19T23:00:00+01:00","endTime":"2026-12-19T23:30:00+01:00","state":"Stopped","result":{"result":"Warning","message":"Processing finished with warnings"}},
 {"jobId":"j1","name":"Sauvegarde VM prod","creationTime":"2026-12-18T22:00:00+01:00","endTime":"2026-12-18T22:30:00+01:00","state":"Stopped","result":{"result":"Success","message":""}}
]}`
	veeamDepots = `{"data":[{"name":"Depot NAS","capacityGB":2000,"freeGB":150,"usedSpaceGB":1850,"isOnline":true},{"name":"vide","capacityGB":0}]}`

	cvJobs = `{"totalRecordsWithoutPaging":4,"jobs":[
 {"jobSummary":{"jobId":101,"status":"Completed","jobStartTime":1766170800,"jobEndTime":1766172600,"jobType":"Backup","storagePolicy":{"storagePolicyName":"Plan-Or"},"subclient":{"clientName":"srv-fic","appName":"File System","backupsetName":"defaultBackupSet","subclientName":"default"}}},
 {"jobSummary":{"jobId":99,"status":"Failed","jobStartTime":1766084400,"jobEndTime":1766086200,"pendingReason":"Failure reason:<br>Unable to connect to the client","subclient":{"clientName":"srv-fic","appName":"File System","backupsetName":"defaultBackupSet","subclientName":"default"}}},
 {"jobSummary":{"jobId":102,"status":"Completed w/ one or more errors","jobStartTime":1766170800,"jobEndTime":1766174400,"pendingReason":"Some files could not be backed up","subclient":{"clientName":"srv-sql","appName":"SQL Server","backupsetName":"defaultBackupSet","subclientName":"bases"}}},
 {"jobSummary":{"jobId":103,"status":"Running","jobStartTime":1766180000,"jobEndTime":0,"subclient":{"clientName":"srv-sql","appName":"SQL Server","backupsetName":"defaultBackupSet","subclientName":"bases"}}}
]}`
	cvPools = `{"storagePoolList":[{"storagePoolEntity":{"storagePoolName":"Pool disque"},"totalCapacity":1048576,"totalFreeSpace":262144,"status":"Online"}]}`
)

type faux struct {
	srv   *httptest.Server
	mu    sync.Mutex
	ops   []string
	corps map[string]string
	// refuser : identifiants refusés ; ancien : Commvault en /webconsole seul.
	refuser, ancien bool
}

func (f *faux) noter(op, corps string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ops = append(f.ops, op)
	if f.corps == nil {
		f.corps = map[string]string{}
	}
	f.corps[op] = corps
}

func (f *faux) operations() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.ops, ",")
}

func demarrer(t *testing.T, f *faux, h http.HandlerFunc) {
	t.Helper()
	f.srv = httptest.NewUnstartedServer(h)
	f.srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	f.srv.StartTLS()
	t.Cleanup(f.srv.Close)
	ancien := controleLAN
	controleLAN = nil // le serveur de test écoute sur 127.0.0.1
	t.Cleanup(func() { controleLAN = ancien })
}

func fauxVeeam(t *testing.T, f *faux) config.SauvegardeAPI {
	demarrer(t, f, func(w http.ResponseWriter, r *http.Request) {
		corps, _ := io.ReadAll(r.Body)
		f.noter(r.Method+" "+r.URL.Path, string(corps))
		if r.Header.Get("x-api-version") == "" {
			w.WriteHeader(400)
			return
		}
		if r.URL.Path != "/api/oauth2/token" && r.Header.Get("Authorization") != "Bearer jeton-veeam" {
			w.WriteHeader(401)
			return
		}
		switch r.URL.Path {
		case "/api/oauth2/token":
			if f.refuser {
				w.WriteHeader(400)
				_, _ = io.WriteString(w, `{"error":"invalid_grant","error_description":"bad credentials"}`)
				return
			}
			_, _ = io.WriteString(w, `{"access_token":"jeton-veeam","token_type":"bearer","expires_in":900}`)
		case "/api/v1/serverInfo":
			_, _ = io.WriteString(w, `{"name":"vbr","buildVersion":"12.2.0.334"}`)
		case "/api/v1/jobs/states":
			_, _ = io.WriteString(w, veeamEtats)
		case "/api/v1/sessions":
			_, _ = io.WriteString(w, veeamSessions)
		case "/api/v1/backupInfrastructure/repositories/states":
			_, _ = io.WriteString(w, veeamDepots)
		case "/api/oauth2/logout":
			w.WriteHeader(200)
		default:
			w.WriteHeader(404)
		}
	})
	return config.SauvegardeAPI{Machine: "vbr", Logiciel: config.LogicielVeeam, Adresse: f.srv.URL, Utilisateur: `LAB\lecture`, MotDePasse: "s&cret=1"}
}

func fauxCommvault(t *testing.T, f *faux) config.SauvegardeAPI {
	demarrer(t, f, func(w http.ResponseWriter, r *http.Request) {
		corps, _ := io.ReadAll(r.Body)
		f.noter(r.Method+" "+r.URL.Path, string(corps))
		p := r.URL.Path
		prefixe := "/commandcenter/api"
		if f.ancien {
			prefixe = "/webconsole/api"
		}
		if !strings.HasPrefix(p, prefixe+"/") {
			w.WriteHeader(404)
			return
		}
		p = strings.TrimPrefix(p, prefixe)
		if p != "/Login" && r.Header.Get("Authtoken") != "QSDK abc" {
			w.WriteHeader(401)
			return
		}
		switch p {
		case "/Login":
			if f.refuser {
				_, _ = io.WriteString(w, `{"errList":[{"errorCode":5,"errLogMessage":"Invalid credentials"}]}`)
				return
			}
			_, _ = io.WriteString(w, `{"token":"QSDK abc","userName":"lecture"}`)
		case "/Job":
			_, _ = io.WriteString(w, cvJobs)
		case "/StoragePool":
			_, _ = io.WriteString(w, cvPools)
		case "/Logout":
			w.WriteHeader(200)
		default:
			w.WriteHeader(404)
		}
	})
	return config.SauvegardeAPI{Machine: "commserve", Logiciel: config.LogicielCommvault, Adresse: f.srv.URL, Utilisateur: "lecture", MotDePasse: "p@ss"}
}

func paris(s string) time.Time {
	t, _ := time.Parse(time.RFC3339, s)
	return t
}

func TestVeeam(t *testing.T) {
	f := &faux{}
	cfg := fauxVeeam(t, f)
	c := nouveauClient(cfg)
	l := nouveauLecteur(c)
	r, err := l.releve(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	// Identifiants envoyés en formulaire (encodés : « & » et « = » ne cassent rien).
	if corps := f.corps["POST /api/oauth2/token"]; !strings.Contains(corps, "password=s%26cret%3D1") || !strings.Contains(corps, "username=LAB%5Clecture") {
		t.Errorf("connexion : %s", corps)
	}
	if r.Version != "12.2.0.334" || len(r.Travaux) != 3 || len(r.Depots) != 1 {
		t.Fatalf("relevé : %+v", r)
	}
	j1 := r.Travaux[0]
	if j1.Nom != "Sauvegarde VM prod" || j1.Code != 1 || j1.Depot != "Depot NAS" || j1.Objets != 12 ||
		!j1.Debut.Equal(paris("2026-12-19T22:00:05+01:00")) || !j1.Fin.Equal(paris("2026-12-19T22:41:10+01:00")) ||
		j1.Message != "Error: insufficient free space on repository" || !j1.Prochaine.Equal(paris("2026-12-20T22:00:00+01:00")) {
		t.Errorf("travail en échec : %+v", j1)
	}
	j2 := r.Travaux[1]
	if j2.Code != 0 || !j2.EnCours || !j2.Debut.Equal(paris("2026-12-20T01:00:00+01:00")) || j2.Message != "Processing finished with warnings" {
		t.Errorf("travail en cours avec avertissement : %+v", j2)
	}
	// Sans exécution lue : l'état du travail.
	if j4 := r.Travaux[2]; j4.Code != 0 || !j4.Fin.Equal(paris("2026-12-19T21:00:00+01:00")) {
		t.Errorf("travail sans exécution : %+v", j4)
	}
	if d := r.Depots[0]; d.Capacite != 2000*(1<<30) || d.Libre != 150*(1<<30) || !d.AEtat || !d.EnLigne {
		t.Errorf("dépôt : %+v", d)
	}
	// Deuxième lecture : le jeton est gardé (pas de nouvelle connexion).
	if _, err := l.releve(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(f.operations(), "POST /api/oauth2/token"); n != 1 {
		t.Errorf("%d connexions : %s", n, f.operations())
	}
	l.fermer()
	if !strings.HasSuffix(f.operations(), "POST /api/oauth2/logout") {
		t.Errorf("pas de déconnexion : %s", f.operations())
	}
	// Aucune écriture : seuls la connexion et la déconnexion sont des POST.
	for _, op := range strings.Split(f.operations(), ",") {
		if !strings.HasPrefix(op, "GET ") && op != "POST /api/oauth2/token" && op != "POST /api/oauth2/logout" {
			t.Errorf("appel inattendu : %s", op)
		}
	}
}

func TestCommvault(t *testing.T) {
	for _, ancien := range []bool{false, true} {
		f := &faux{ancien: ancien}
		cfg := fauxCommvault(t, f)
		c := nouveauClient(cfg)
		l := nouveauLecteur(c)
		r, err := l.releve(context.Background())
		if err != nil {
			t.Fatalf("ancien=%v : %v", ancien, err)
		}
		var login struct{ Username, Password string }
		for k, v := range f.corps {
			if strings.HasSuffix(k, "/Login") && v != "" {
				_ = json.Unmarshal([]byte(v), &login)
			}
		}
		if login.Password != base64.StdEncoding.EncodeToString([]byte("p@ss")) {
			t.Errorf("mot de passe : %q", login.Password)
		}
		if len(r.Travaux) != 2 || len(r.Depots) != 1 {
			t.Fatalf("relevé : %+v", r)
		}
		fic := r.Travaux[0]
		if fic.Nom != "srv-fic · File System · default" || fic.Code != 0 || fic.Depot != "Plan-Or" ||
			!fic.Fin.Equal(time.Unix(1766172600, 0)) || fic.Message != "" {
			t.Errorf("srv-fic : %+v", fic)
		}
		sql := r.Travaux[1]
		if sql.Code != 2 || !sql.EnCours || !sql.Debut.Equal(time.Unix(1766180000, 0)) || !sql.Fin.Equal(time.Unix(1766174400, 0)) ||
			sql.Message != "Some files could not be backed up" {
			t.Errorf("srv-sql : %+v", sql)
		}
		if d := r.Depots[0]; d.Capacite != 1<<40 || d.Libre != 1<<38 || !d.EnLigne {
			t.Errorf("pool : %+v", d)
		}
		l.fermer()
		if !strings.HasSuffix(f.operations(), "/Logout") {
			t.Errorf("pas de déconnexion : %s", f.operations())
		}
	}
}

func TestEchecs(t *testing.T) {
	f := &faux{refuser: true}
	cfg := fauxVeeam(t, f)
	if _, err := nouveauLecteur(nouveauClient(cfg)).releve(context.Background()); Motif(err) != "identifiants" {
		t.Errorf("Veeam refusé : %v", err)
	}
	g := &faux{refuser: true}
	cfg = fauxCommvault(t, g)
	if _, err := nouveauLecteur(nouveauClient(cfg)).releve(context.Background()); Motif(err) != "identifiants" {
		t.Errorf("Commvault refusé : %v", err)
	}
	// Empreinte épinglée différente : refusé avant tout envoi du mot de passe.
	h := &faux{}
	cfg = fauxVeeam(t, h)
	cfg.Empreinte = strings.Repeat("ab", 32)
	if _, err := nouveauLecteur(nouveauClient(cfg)).releve(context.Background()); Motif(err) != "empreinte" {
		t.Errorf("empreinte : %v", err)
	}
	if h.operations() != "" {
		t.Errorf("requête envoyée malgré l'empreinte : %s", h.operations())
	}
	// Mot de passe pas déchiffré par le serveur : rien n'est envoyé, motif « secret ».
	cfg.Empreinte, cfg.MotDePasse = "", config.PrefixeSecretChiffre+"xxx"
	var lot *metrics.Batch
	dernier := ""
	c := nouveauClient(cfg)
	tour(context.Background(), cfg, c, nouveauLecteur(c), func(b *metrics.Batch) { lot = b }, nil, &dernier)
	if !contientSerie(lot, "up", 0) || !strings.Contains(etiquettes(lot), "motif=secret") || h.operations() != "" {
		t.Errorf("secret : %s / %s", etiquettes(lot), h.operations())
	}
}

// Séries d'une lecture réussie : format commun des tâches.
func TestSeries(t *testing.T) {
	f := &faux{}
	cfg := fauxVeeam(t, f)
	c := nouveauClient(cfg)
	var lot *metrics.Batch
	dernier := ""
	tour(context.Background(), cfg, c, nouveauLecteur(c), func(b *metrics.Batch) { lot = b }, nil, &dernier)
	if !contientSerie(lot, "up", 1) {
		t.Fatalf("up : %s", etiquettes(lot))
	}
	e := etiquettes(lot)
	for _, m := range []string{
		"mirador_tache_code{source=veeam,tache=Sauvegarde VM prod}=1",
		"mirador_tache_message{source=veeam,tache=Sauvegarde VM prod,message=Error: insufficient free space on repository}=1",
		"mirador_tache_prochaine_timestamp_seconds{source=veeam,tache=Sauvegarde VM prod}",
		"mirador_depot_octets{depot=Depot NAS,type=libre}",
		"mirador_depot_en_ligne{depot=Depot NAS}=1",
		"mirador_sauvapi_info{version=12.2.0.334}=1",
		"mirador_sauvapi_certificat_info{",
	} {
		if !strings.Contains(e, m) {
			t.Errorf("absent : %s", m)
		}
	}
}

func TestCodeCommvault(t *testing.T) {
	for statut, attendu := range map[string]int{"Completed": 0, "Completed w/ one or more warnings": 0, "Completed w/ one or more errors": 2,
		"Failed": 1, "Killed": 1, "Failed to Start": 1, "inconnu": 1} {
		if c, _ := codeCommvault(statut); c != attendu {
			t.Errorf("%s : %d", statut, c)
		}
	}
	if _, enCours := codeCommvault("Running"); !enCours {
		t.Error("Running pas en cours")
	}
}

func etiquettes(b *metrics.Batch) string {
	if b == nil {
		return ""
	}
	var s strings.Builder
	for _, x := range b.Samples {
		s.WriteString(x.Name + "{")
		for i, l := range x.Labels[:x.N] {
			if i > 0 {
				s.WriteString(",")
			}
			s.WriteString(l.Name + "=" + l.Value)
		}
		s.WriteString("}=" + strconv.FormatFloat(x.Value, 'g', -1, 64) + "\n")
	}
	return s.String()
}

func contientSerie(b *metrics.Batch, nom string, v float64) bool {
	if b == nil {
		return false
	}
	for _, x := range b.Samples {
		if x.Name == nom && x.Value == v {
			return true
		}
	}
	return false
}

// SPEC § 274 : 16 Mio d'éléments vides dans une réponse ne remplissent pas
// la mémoire du collecteur (avant : plus de 2 Gio).
func TestReponseEnormeBornee(t *testing.T) {
	corps := `{"data":[` + strings.Repeat("{},", 5_000_000) + `{}]}`
	var r struct {
		Data listeBornee[veeamSession] `json:"data"`
	}
	if courseActive {
		corps = `{"data":[` + strings.Repeat("{},", 100_000) + `{}]}`
	}
	brut := []byte(corps)
	var m0, m1 runtime.MemStats
	runtime.ReadMemStats(&m0)
	if err := json.Unmarshal(brut, &r); err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&m1)
	if len(r.Data) != maxLus {
		t.Errorf("%d éléments gardés, %d attendus", len(r.Data), maxLus)
	}
	t.Logf("%d Kio alloués pour %d Mio reçus", (m1.TotalAlloc-m0.TotalAlloc)>>10, len(brut)>>20)
	if a := m1.TotalAlloc - m0.TotalAlloc; a > 48<<20 && !courseActive {
		t.Errorf("%d Mio alloués", a>>20)
	}
}
