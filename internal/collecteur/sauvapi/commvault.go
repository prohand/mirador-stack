// SPDX-License-Identifier: GPL-3.0-or-later

package sauvapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"
)

// Commvault : API REST du Web Server (Command Center). Appels faits, tous
// en lecture :
//   - POST <api>/Login : connexion (mot de passe en base64, comme le
//     demande l'API), jeton « QSDK … » gardé tant qu'il est accepté ;
//   - GET <api>/Job : travaux de sauvegarde des 7 derniers jours ;
//   - GET <api>/StoragePool : capacité et place libre des pools ;
//   - POST <api>/Logout : fermeture à l'arrêt.
//
// <api> : « /commandcenter/api » (versions récentes), sinon
// « /webconsole/api » (essayé si le premier répond 404).
// Compte : rôle « View » (lecture seule) sur les clients à suivre.
// Forme des réponses tirée de la documentation de l'API ; à confirmer sur
// un vrai serveur (SPEC § 257.6).

// cheminsCommvault : préfixes essayés, dans l'ordre.
var cheminsCommvault = []string{"/commandcenter/api", "/webconsole/api"}

// fenetreCommvault : travaux terminés lus (7 jours).
const fenetreCommvault = 7 * 24 * time.Hour

// maxCommvault : travaux (tâches) gardés.
const maxCommvault = 500

type commvault struct {
	c     *client
	api   string // préfixe retenu
	jeton string
}

func (v *commvault) connecter(ctx context.Context) error {
	if v.jeton != "" {
		return nil
	}
	corps, _ := json.Marshal(map[string]string{"username": v.c.cfg.Utilisateur,
		"password": base64.StdEncoding.EncodeToString([]byte(v.c.cfg.MotDePasse))})
	var r struct {
		Jeton   string `json:"token"`
		Erreurs listeBornee[struct {
			Code    int    `json:"errorCode"`
			Message string `json:"errLogMessage"`
		}] `json:"errList"`
	}
	chemins := cheminsCommvault
	if v.api != "" {
		chemins = []string{v.api}
	}
	var err error
	for _, p := range chemins {
		err = v.c.appel(ctx, http.MethodPost, p+"/Login", bytes.NewReader(corps), "application/json", &r)
		if errors.Is(err, errAPI) {
			continue
		}
		if err != nil {
			return err
		}
		v.api = p
		break
	}
	if err != nil {
		return err
	}
	if r.Jeton == "" || len(r.Erreurs) > 0 {
		return errIdentifiants
	}
	v.jeton = r.Jeton
	return nil
}

func (v *commvault) lire(ctx context.Context, chemin string, r any) error {
	err := v.c.appel(ctx, http.MethodGet, v.api+chemin, nil, "", r, "Authtoken", v.jeton)
	if errors.Is(err, errIdentifiants) {
		// Jeton expiré : une nouvelle connexion, une fois.
		v.jeton = ""
		if err = v.connecter(ctx); err == nil {
			err = v.c.appel(ctx, http.MethodGet, v.api+chemin, nil, "", r, "Authtoken", v.jeton)
		}
	}
	return err
}

// Formes des réponses (champs utiles seulement).
type (
	cvResume struct {
		ID        int64  `json:"jobId"`
		Statut    string `json:"status"`
		Debut     int64  `json:"jobStartTime"`
		Fin       int64  `json:"jobEndTime"`
		Genre     string `json:"jobType"`
		Niveau    string `json:"backupLevelName"`
		Raison    string `json:"pendingReason"`
		Client    string `json:"destClientName"`
		Strategie struct {
			Nom string `json:"storagePolicyName"`
		} `json:"storagePolicy"`
		SousClient struct {
			Client     string `json:"clientName"`
			Appli      string `json:"appName"`
			Ensemble   string `json:"backupsetName"`
			SousClient string `json:"subclientName"`
		} `json:"subclient"`
	}
	cvPool struct {
		Entite struct {
			Nom string `json:"storagePoolName"`
		} `json:"storagePoolEntity"`
		Capacite float64 `json:"totalCapacity"`  // Mio
		Libre    float64 `json:"totalFreeSpace"` // Mio
		Statut   string  `json:"status"`
	}
)

// codeCommvault : 0 réussie (avec avertissements compris), 2 réussie avec
// des erreurs (des fichiers manquent), 1 en échec ; enCours vrai pour un
// travail pas encore fini.
func codeCommvault(statut string) (code int, enCours bool) {
	s := strings.ToLower(strings.TrimSpace(statut))
	switch {
	case s == "completed", strings.HasPrefix(s, "completed w/ one or more warnings"), s == "committed":
		return 0, false
	case strings.HasPrefix(s, "completed w/ one or more errors"), strings.HasPrefix(s, "partial"):
		return 2, false
	case strings.HasPrefix(s, "fail"), strings.HasPrefix(s, "kill"), strings.Contains(s, "no data"):
		return 1, false
	case strings.HasPrefix(s, "running"), strings.HasPrefix(s, "waiting"), strings.HasPrefix(s, "pending"),
		strings.HasPrefix(s, "queued"), strings.HasPrefix(s, "suspended"), strings.HasPrefix(s, "interrupt"):
		return 0, true
	}
	return 1, false // statut inconnu : à regarder
}

// reBalise : balises HTML de la raison d'un échec (« <br> »).
var reBalise = regexp.MustCompile(`<[^>]{0,200}>`)

// nomCommvault : tâche = client · agent · sous-client (le jeu de
// sauvegarde « defaultBackupSet » est omis).
func nomCommvault(j cvResume) string {
	var parts []string
	cl := j.SousClient.Client
	if cl == "" {
		cl = j.Client
	}
	for _, p := range []string{cl, j.SousClient.Appli, j.SousClient.Ensemble, j.SousClient.SousClient} {
		p = propre(p)
		if p == "" || strings.EqualFold(p, "defaultBackupSet") {
			continue
		}
		parts = append(parts, p)
	}
	return propre(strings.Join(parts, " · "))
}

func dateUnix(s int64) time.Time {
	if s <= 0 {
		return time.Time{}
	}
	return time.Unix(s, 0)
}

// releveCommvault : une lecture complète.
func (v *commvault) releve(ctx context.Context) (*Releve, error) {
	if err := v.connecter(ctx); err != nil {
		return nil, err
	}
	var jobs struct {
		Jobs listeBornee[struct {
			Resume cvResume `json:"jobSummary"`
		}] `json:"jobs"`
	}
	if err := v.lire(ctx, "/Job?jobFilter=Backup&completedJobLookupTime="+itoa(int64(fenetreCommvault/time.Second)), &jobs); err != nil {
		return nil, err
	}
	// Dernier travail fini et travail en cours, par tâche.
	type etat struct {
		t            Travail
		finie        time.Time
		debutEnCours time.Time
	}
	par := map[string]*etat{}
	var ordre []string
	for _, x := range jobs.Jobs {
		j := x.Resume
		nom := nomCommvault(j)
		if nom == "" {
			continue
		}
		e := par[nom]
		if e == nil {
			if len(par) >= maxCommvault {
				continue
			}
			e = &etat{t: Travail{Nom: nom, Genre: propre(j.SousClient.Appli), Depot: propre(j.Strategie.Nom)}}
			par[nom] = e
			ordre = append(ordre, nom)
		}
		code, enCours := codeCommvault(j.Statut)
		debut, fin := dateUnix(j.Debut), dateUnix(j.Fin)
		if enCours {
			if debut.After(e.debutEnCours) {
				e.debutEnCours = debut
			}
			continue
		}
		if fin.IsZero() || !fin.After(e.finie) {
			continue
		}
		e.finie = fin
		e.t.Debut, e.t.Fin, e.t.Code, e.t.Message = debut, fin, code, ""
		if code != 0 {
			msg := strings.TrimSpace(reBalise.ReplaceAllString(j.Raison, " "))
			if msg == "" {
				msg = j.Statut
			}
			e.t.Message = propreLong(msg)
		}
	}
	r := &Releve{}
	for _, nom := range ordre {
		e := par[nom]
		if !e.debutEnCours.IsZero() && e.debutEnCours.After(e.finie) {
			e.t.Debut, e.t.EnCours = e.debutEnCours, true
		}
		r.Travaux = append(r.Travaux, e.t)
	}
	var pools struct {
		Liste listeBornee[cvPool] `json:"storagePoolList"`
	}
	// Pools de stockage : facultatif (droits plus étroits).
	if v.lire(ctx, "/StoragePool", &pools) == nil {
		for _, p := range pools.Liste {
			if len(r.Depots) >= maxDepots {
				break
			}
			if propre(p.Entite.Nom) == "" || p.Capacite <= 0 {
				continue
			}
			d := Depot{Nom: propre(p.Entite.Nom), Capacite: p.Capacite * (1 << 20), Libre: p.Libre * (1 << 20)}
			if p.Statut != "" {
				d.AEtat, d.EnLigne = true, strings.EqualFold(p.Statut, "online")
			}
			r.Depots = append(r.Depots, d)
		}
	}
	return r, nil
}

// fermer : le jeton est rendu (au mieux, 5 s au plus).
func (v *commvault) fermer() {
	if v.jeton == "" {
		return
	}
	ctx, fin := context.WithTimeout(context.Background(), 5*time.Second)
	defer fin()
	_ = v.c.appel(ctx, http.MethodPost, v.api+"/Logout", nil, "", nil, "Authtoken", v.jeton)
	v.jeton = ""
}
