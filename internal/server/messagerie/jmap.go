// SPDX-License-Identifier: GPL-3.0-or-later

package messagerie

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
)

// JMAP : interface d'administration de Stalwart 1.x (SPEC § 379). Des appels
// groupés dans un POST ; les ensembles y sont écrits {"valeur": true}.
type JMAP struct {
	base, cle string
	http      *http.Client
}

const jmapPage = 500 // objets par appel, limite d'origine de Stalwart

// NouveauJMAP : adresse vérifiée par Adresse.
func NouveauJMAP(adresse, cle string, h *http.Client) *JMAP {
	if h == nil {
		h = clientHTTP()
	}
	return &JMAP{base: adresse, cle: cle, http: h}
}

type appel struct {
	methode string
	args    any
}

func (a appel) MarshalJSON() ([]byte, error) {
	return json.Marshal([]any{a.methode, a.args, a.methode})
}

type erreurJMAP struct {
	Type        string   `json:"type"`
	Description string   `json:"description"`
	Properties  []string `json:"properties"`
}

func (e erreurJMAP) Error() string {
	switch e.Type {
	case "forbidden":
		if strings.Contains(e.Description, "not authorized") {
			return "cette clé n'a pas ce droit"
		}
	case "notFound":
		return "n'existe plus"
	case "unknownMethod":
		return "Stalwart trop ancien : version 1.0 au moins"
	}
	return strings.TrimSpace(nettoyer(e.Type, 60) + " " + nettoyer(e.Description, 200))
}

func (j *JMAP) requete(ctx context.Context, methode, chemin string, corps io.Reader, vers any) error {
	q, err := http.NewRequestWithContext(ctx, methode, j.base+chemin, corps)
	if err != nil {
		return err
	}
	q.Header.Set("Authorization", "Bearer "+j.cle)
	q.Header.Set("Accept", "application/json")
	if corps != nil {
		q.Header.Set("Content-Type", "application/json")
	}
	r, err := j.http.Do(q)
	if err != nil {
		return errReseau(err)
	}
	defer r.Body.Close()
	switch {
	case r.StatusCode == http.StatusUnauthorized || r.StatusCode == http.StatusForbidden:
		return errors.New("clé refusée par Stalwart (clé, date de fin ou adresse autorisée)")
	case r.StatusCode == http.StatusNotFound:
		return errors.New("pas d'interface d'administration à cette adresse")
	case r.StatusCode != http.StatusOK:
		return fmt.Errorf("Stalwart répond %d", r.StatusCode) //nolint:staticcheck // nom propre
	}
	b, err := io.ReadAll(io.LimitReader(r.Body, tailleMax+1))
	if err != nil {
		return errReseau(err)
	}
	if len(b) > tailleMax {
		return errors.New("réponse trop grosse")
	}
	if err := json.Unmarshal(b, vers); err != nil {
		return errors.New("réponse illisible : est-ce bien un Stalwart ?")
	}
	return nil
}

// appeler : les réponses, dans l'ordre des appels.
func (j *JMAP) appeler(ctx context.Context, appels ...appel) ([]json.RawMessage, error) {
	corps, err := json.Marshal(map[string]any{"using": []string{"urn:ietf:params:jmap:core", "urn:stalwart:jmap"}, "methodCalls": appels})
	if err != nil {
		return nil, err
	}
	var r struct {
		Reponses [][]json.RawMessage `json:"methodResponses"`
	}
	if err := j.requete(ctx, http.MethodPost, "/jmap/", bytes.NewReader(corps), &r); err != nil {
		return nil, err
	}
	out := make([]json.RawMessage, 0, len(r.Reponses))
	for _, x := range r.Reponses {
		if len(x) < 2 {
			return nil, errors.New("réponse illisible : est-ce bien un Stalwart ?")
		}
		if string(x[0]) == `"error"` {
			var e erreurJMAP
			_ = json.Unmarshal(x[1], &e) // sinon : erreur sans détail
			return nil, e
		}
		out = append(out, x[1])
	}
	if len(out) != len(appels) {
		return nil, errors.New("réponse incomplète")
	}
	return out, nil
}

// liste : tous les objets d'un genre, au plus max.
func liste[T any](ctx context.Context, j *JMAP, genre string, proprietes []string, maxi int) (l []T, err error) {
	for {
		lire := map[string]any{"#ids": map[string]string{"resultOf": "x:" + genre + "/query", "name": "x:" + genre + "/query", "path": "/ids"}}
		if proprietes != nil {
			lire["properties"] = proprietes
		}
		r, err := j.appeler(ctx, appel{"x:" + genre + "/query", map[string]any{"filter": map[string]any{}, "position": len(l), "limit": jmapPage}}, appel{"x:" + genre + "/get", lire})
		if err != nil {
			return nil, err
		}
		var x struct {
			Liste []json.RawMessage `json:"list"`
		}
		if err := json.Unmarshal(r[1], &x); err != nil {
			return nil, errors.New("réponse illisible")
		}
		for _, b := range x.Liste {
			var o T
			if json.Unmarshal(b, &o) == nil { // un objet bizarre n'arrête pas tout
				l = append(l, o)
			} else {
				l = append(l, *new(T)) // compté : la page suivante commence après lui
			}
		}
		if len(x.Liste) < jmapPage || len(l) >= maxi {
			return l[:min(len(l), maxi)], nil
		}
	}
}

// modifier : création, changement ou suppression d'un objet. L'échec d'un
// seul est une erreur.
func (j *JMAP) modifier(ctx context.Context, genre string, args map[string]any) error {
	r, err := j.appeler(ctx, appel{"x:" + genre + "/set", args})
	if err != nil {
		return err
	}
	var x struct {
		NonCrees     map[string]erreurJMAP `json:"notCreated"`
		NonChanges   map[string]erreurJMAP `json:"notUpdated"`
		NonSupprimes map[string]erreurJMAP `json:"notDestroyed"`
	}
	if err := json.Unmarshal(r[0], &x); err != nil {
		return errors.New("réponse illisible")
	}
	for _, m := range []map[string]erreurJMAP{x.NonCrees, x.NonChanges, x.NonSupprimes} {
		for _, e := range m {
			return e
		}
	}
	return nil
}

// Compte : droits de la clé et édition.
func (j *JMAP) compte(ctx context.Context) (droits []string, edition string, err error) {
	var x struct {
		Droits  []string `json:"permissions"`
		Edition string   `json:"edition"`
	}
	err = j.requete(ctx, http.MethodGet, "/api/account", nil, &x)
	return x.Droits, nettoyer(x.Edition, 30), err
}

// DroitsLecture : ce que doit pouvoir la clé de lecture ; rien d'autre.
var DroitsLecture = []string{"authenticate",
	"sysQueuedMessageGet", "sysQueuedMessageQuery", "sysAccountGet", "sysAccountQuery", "sysDomainGet", "sysDomainQuery",
	"sysDkimSignatureGet", "sysDkimSignatureQuery", "sysBlockedIpGet", "sysBlockedIpQuery",
	"sysDmarcExternalReportGet", "sysDmarcExternalReportQuery", "sysTlsExternalReportGet", "sysTlsExternalReportQuery"}

// DroitsAction : en plus, pour la clé des actions.
var DroitsAction = []string{"sysQueuedMessageUpdate", "sysQueuedMessageDestroy", "sysBlockedIpCreate", "sysBlockedIpDestroy",
	"sysActionCreate", "actionReloadBlockedIps"}

// Version : Stalwart ne donne que son édition. La file doit être lisible.
func (j *JMAP) Version(ctx context.Context) (string, error) {
	droits, edition, err := j.compte(ctx)
	if err != nil {
		return "", err
	}
	if !slices.Contains(droits, "sysQueuedMessageGet") || !slices.Contains(droits, "sysQueuedMessageQuery") {
		return "", errors.New("cette clé ne peut pas lire la file d'attente : droits à compléter")
	}
	return edition, nil
}

// ensemble : {"valeur": true}.
type ensemble map[string]bool

// idJMAP : numéro interne écrit comme les identifiants de l'API.
func idJMAP(n uint64) string {
	const alphabet = "abcdefghijklmnopqrstuvwxyz792013"
	if n == 0 {
		return "a"
	}
	var b []byte
	for ; n > 0; n >>= 5 {
		b = append(b, alphabet[n&31])
	}
	slices.Reverse(b)
	return string(b)
}
