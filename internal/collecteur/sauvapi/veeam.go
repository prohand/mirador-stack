// SPDX-License-Identifier: GPL-3.0-or-later

package sauvapi

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

// Veeam Backup & Replication : API REST du serveur de sauvegarde (v12 et
// plus, port 9419). Appels faits, tous en lecture :
//   - POST /api/oauth2/token : connexion (utilisateur et mot de passe),
//     jeton gardé jusqu'à son expiration ;
//   - GET /api/v1/serverInfo : version ;
//   - GET /api/v1/jobs/states : travaux, dernier résultat, prochaine heure ;
//   - GET /api/v1/sessions : dernières exécutions (heures, message) ;
//   - GET /api/v1/backupInfrastructure/repositories/states : dépôts ;
//   - POST /api/oauth2/logout : fermeture à l'arrêt.
//
// Compte : rôle « Veeam Backup Viewer » (lecture seule).
// Forme des réponses tirée de la documentation de l'API (v12, révision
// 1.1-rev0) ; à confirmer sur un vrai serveur (SPEC § 257.6).

// versionVeeam : révision d'API demandée (v12.0 et plus la comprennent).
const versionVeeam = "1.1-rev0"

// maxVeeam : travaux et exécutions lus par appel.
const maxVeeam = 500

type veeam struct {
	c      *client
	jeton  string
	expire time.Time
}

func (v *veeam) entetes() []string {
	return []string{"x-api-version", versionVeeam, "Authorization", "Bearer " + v.jeton}
}

// connecter : nouveau jeton si l'ancien a expiré (marge d'une minute).
func (v *veeam) connecter(ctx context.Context, t time.Time) error {
	if v.jeton != "" && t.Before(v.expire.Add(-time.Minute)) {
		return nil
	}
	form := url.Values{"grant_type": {"password"}, "username": {v.c.cfg.Utilisateur}, "password": {v.c.cfg.MotDePasse}}
	var r struct {
		Jeton  string `json:"access_token"`
		Expire int64  `json:"expires_in"`
	}
	if err := v.c.appel(ctx, http.MethodPost, "/api/oauth2/token", strings.NewReader(form.Encode()),
		"application/x-www-form-urlencoded", &r, "x-api-version", versionVeeam); err != nil {
		return err
	}
	if r.Jeton == "" {
		return errIdentifiants
	}
	if r.Expire <= 0 {
		r.Expire = 900
	}
	v.jeton, v.expire = r.Jeton, t.Add(time.Duration(r.Expire)*time.Second)
	return nil
}

func (v *veeam) lire(ctx context.Context, chemin string, r any) error {
	err := v.c.appel(ctx, http.MethodGet, chemin, nil, "", r, v.entetes()...)
	if errors.Is(err, errIdentifiants) {
		// Jeton refusé (serveur redémarré) : une nouvelle connexion, une fois.
		v.jeton = ""
		if err = v.connecter(ctx, time.Now()); err == nil {
			err = v.c.appel(ctx, http.MethodGet, chemin, nil, "", r, v.entetes()...)
		}
	}
	return err
}

// Formes des réponses (champs utiles seulement).
type (
	veeamEtat struct {
		ID         string `json:"id"`
		Nom        string `json:"name"`
		Genre      string `json:"type"`
		Statut     string `json:"status"` // running, inactive, disabled
		Dernier    string `json:"lastRun"`
		Resultat   string `json:"lastResult"` // None, Success, Warning, Failed
		Prochain   string `json:"nextRun"`
		Depot      string `json:"repositoryName"`
		NbObjets   int    `json:"objectsCount"`
		Desactive  bool   `json:"isDisabled"`
		Planifie   bool   `json:"isScheduled"`
		Descriptif string `json:"description"`
	}
	veeamSession struct {
		JobID    string `json:"jobId"`
		Nom      string `json:"name"`
		Genre    string `json:"sessionType"`
		Debut    string `json:"creationTime"`
		Fin      string `json:"endTime"`
		Etat     string `json:"state"` // Starting, Working, Stopping, Stopped…
		Resultat struct {
			Resultat string `json:"result"`
			Message  string `json:"message"`
		} `json:"result"`
	}
	veeamDepot struct {
		Nom      string   `json:"name"`
		Capacite float64  `json:"capacityGB"`
		Libre    float64  `json:"freeGB"`
		EnLigne  *bool    `json:"isOnline"`
		Utilise  *float64 `json:"usedSpaceGB"`
	}
)

// dateVeeam : heure ISO 8601 ; zéro si vide ou illisible (« 0001-… »).
func dateVeeam(s string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(s))
	if err != nil || t.Year() < 2000 {
		return time.Time{}
	}
	return t
}

// codeVeeam : 0 réussie (avertissement compris : le travail est fait),
// 1 en échec.
func codeVeeam(resultat string) int {
	if strings.EqualFold(resultat, "Failed") {
		return 1
	}
	return 0
}

// releveVeeam : une lecture complète.
func (v *veeam) releve(ctx context.Context) (*Releve, error) {
	if err := v.connecter(ctx, time.Now()); err != nil {
		return nil, err
	}
	r := &Releve{}
	var info struct {
		Version string `json:"buildVersion"`
	}
	if v.lire(ctx, "/api/v1/serverInfo", &info) == nil {
		r.Version = info.Version
	}
	var etats struct {
		Data listeBornee[veeamEtat] `json:"data"`
	}
	if err := v.lire(ctx, "/api/v1/jobs/states?limit=500", &etats); err != nil {
		return nil, err
	}
	var sessions struct {
		Data listeBornee[veeamSession] `json:"data"`
	}
	// Dernières exécutions, des plus récentes aux plus anciennes : heures
	// exactes et message d'échec. Facultatif (droits plus étroits) : sans
	// elles, l'heure du dernier passage suffit.
	_ = v.lire(ctx, "/api/v1/sessions?limit=500&orderColumn=CreationTime&orderAsc=false", &sessions)
	parTravail := map[string][]veeamSession{}
	for _, s := range sessions.Data {
		parTravail[s.JobID] = append(parTravail[s.JobID], s)
	}
	for _, e := range etats.Data {
		if len(r.Travaux) >= maxVeeam {
			break
		}
		if e.Desactive || strings.EqualFold(e.Statut, "disabled") || propre(e.Nom) == "" {
			continue
		}
		t := Travail{Nom: propre(e.Nom), Genre: propre(e.Genre), Depot: propre(e.Depot), Objets: e.NbObjets,
			Prochaine: dateVeeam(e.Prochain)}
		// Exécution terminée la plus récente, et celle en cours s'il y en a.
		l := parTravail[e.ID]
		sort.SliceStable(l, func(i, j int) bool { return dateVeeam(l[i].Debut).After(dateVeeam(l[j].Debut)) })
		var finie, enCours *veeamSession
		for i := range l {
			s := &l[i]
			if strings.EqualFold(s.Etat, "Stopped") {
				if finie == nil {
					finie = s
				}
			} else if enCours == nil && finie == nil {
				enCours = s
			}
		}
		switch {
		case finie != nil:
			t.Debut, t.Fin = dateVeeam(finie.Debut), dateVeeam(finie.Fin)
			t.Code = codeVeeam(finie.Resultat.Resultat)
			if t.Code != 0 || strings.EqualFold(finie.Resultat.Resultat, "Warning") {
				t.Message = propreLong(finie.Resultat.Message)
			}
		case e.Resultat != "" && !strings.EqualFold(e.Resultat, "None"):
			// Sans exécution lue : le dernier passage de l'état du travail.
			t.Fin = dateVeeam(e.Dernier)
			t.Debut = t.Fin
			t.Code = codeVeeam(e.Resultat)
		}
		if enCours != nil {
			t.Debut, t.EnCours = dateVeeam(enCours.Debut), true
		} else if strings.EqualFold(e.Statut, "running") && t.Fin.IsZero() {
			t.EnCours = true
		}
		r.Travaux = append(r.Travaux, t)
	}
	var depots struct {
		Data listeBornee[veeamDepot] `json:"data"`
	}
	// Dépôts : facultatif aussi.
	if v.lire(ctx, "/api/v1/backupInfrastructure/repositories/states?limit=200", &depots) == nil {
		for _, d := range depots.Data {
			if len(r.Depots) >= maxDepots {
				break
			}
			if propre(d.Nom) == "" || d.Capacite <= 0 {
				continue
			}
			x := Depot{Nom: propre(d.Nom), Capacite: d.Capacite * (1 << 30), Libre: d.Libre * (1 << 30)}
			if d.EnLigne != nil {
				x.AEtat, x.EnLigne = true, *d.EnLigne
			}
			r.Depots = append(r.Depots, x)
		}
	}
	return r, nil
}

// fermer : le jeton est rendu (au mieux, 5 s au plus).
func (v *veeam) fermer() {
	if v.jeton == "" {
		return
	}
	ctx, fin := context.WithTimeout(context.Background(), 5*time.Second)
	defer fin()
	_ = v.c.appel(ctx, http.MethodPost, "/api/oauth2/logout", nil, "", nil, v.entetes()...)
	v.jeton = ""
}
