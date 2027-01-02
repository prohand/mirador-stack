// SPDX-License-Identifier: GPL-3.0-or-later

package crowdsec

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"mirador-stack/internal/adresses"
	"mirador-stack/internal/version"
)

const (
	delai     = 60 * time.Second
	tailleMax = 128 << 20 // une réponse, lue au fil de l'eau
	petite    = 8 << 20   // les autres réponses
	// Le jeton de CrowdSec vaut une heure ; repris un peu avant.
	margeJeton = 5 * time.Minute
	dureeJeton = time.Hour
)

var errTropGros = errors.New("CrowdSec : réponse trop grosse") //nolint:staticcheck // nom propre

// cible : où et avec quel compte se connecter.
type cible struct {
	Adresse, Compte, MotDePasse string
	Prive                       bool
}

// client de l'API locale de CrowdSec (LAPI), avec un compte « machine » : lui
// seul peut lire les alertes. Une clé de bouncer ne lit que les décisions.
type client struct {
	cible
	http *http.Client

	mu    sync.Mutex
	jeton string
	fin   time.Time
}

// clientHTTP : certificat vérifié, ni redirection (le mot de passe partirait
// ailleurs), ni proxy. Adresse interne : seulement si l'administrateur l'a
// permis, et jamais la machine elle-même ni le lien local (métadonnées des
// clouds). En http, le mot de passe est en clair : réseau privé seulement.
func clientHTTP(c cible) *http.Client {
	enClair := strings.HasPrefix(c.Adresse, "http://")
	refuser := func(ip net.IP) bool {
		interne := adresses.InterditeServeur(ip)
		if !c.Prive || adresses.LocaleOuLienLocal(ip) {
			return interne
		}
		return enClair && !interne
	}
	d := &net.Dialer{Timeout: 10 * time.Second, Control: adresses.Controle(refuser, "refusée (CrowdSec) : adresse interne pas autorisée, ou http hors d'un réseau privé")}
	return &http.Client{Timeout: delai,
		Transport: &http.Transport{Proxy: nil, DialContext: d.DialContext, TLSHandshakeTimeout: 10 * time.Second,
			MaxIdleConns: 2, IdleConnTimeout: 90 * time.Second, ForceAttemptHTTP2: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func nouveauClient(c cible, h *http.Client) *client {
	if h == nil {
		h = clientHTTP(c)
	}
	return &client{cible: c, http: h}
}

// agent : CrowdSec refuse la connexion sans la forme « nom/version ».
func agent() string {
	v := strings.Map(func(r rune) rune {
		if r <= ' ' || r > '~' || r == '/' {
			return -1
		}
		return r
	}, version.Version)
	return "mirador-server/" + v
}

func (c *client) envoyer(ctx context.Context, methode, chemin, jeton string, corps any) (*http.Response, error) {
	var lu io.Reader
	if corps != nil {
		b, err := json.Marshal(corps)
		if err != nil {
			return nil, err
		}
		lu = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, methode, c.Adresse+chemin, lu)
	if err != nil {
		return nil, errAdresse
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", agent())
	if corps != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if jeton != "" {
		req.Header.Set("Authorization", "Bearer "+jeton)
	}
	rep, err := c.http.Do(req)
	if err != nil {
		var u *url.Error // sans l'adresse complète
		if errors.As(err, &u) {
			err = u.Err
		}
		return nil, fmt.Errorf("serveur injoignable : %w", err)
	}
	return rep, nil
}

// connecter : un jeton neuf.
func (c *client) connecter(ctx context.Context) (string, error) {
	rep, err := c.envoyer(ctx, http.MethodPost, "/v1/watchers/login", "", map[string]any{"machine_id": c.Compte, "password": c.MotDePasse, "scenarios": []string{}})
	if err != nil {
		return "", err
	}
	defer rep.Body.Close()
	switch rep.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden:
		return "", errors.New("CrowdSec refuse le compte : nom ou mot de passe faux, ou compte pas validé (cscli machines list)") //nolint:staticcheck // nom propre
	default:
		return "", errReponse(rep)
	}
	var x struct {
		Jeton string `json:"token"`
	}
	if json.NewDecoder(io.LimitReader(rep.Body, 1<<20)).Decode(&x) != nil || x.Jeton == "" {
		return "", errIllisible
	}
	return x.Jeton, nil
}

// errAbsent : mauvaise adresse, ou fonction absente d'une version ancienne.
var errAbsent = errors.New("rien à cette adresse : est-ce bien celle de l'API locale de CrowdSec ?")

var errRefus = errors.New("CrowdSec refuse cette demande") //nolint:staticcheck // nom propre

var errIllisible = errors.New("réponse illisible : est-ce bien l'adresse de l'API locale de CrowdSec ?")

var errCoupee = errors.New("réponse de CrowdSec coupée avant la fin : trop lente, ou connexion perdue")

// lectureRatee : pourquoi la réponse n'a pas pu être lue. Un texte qui n'est
// pas du JSON : mauvaise adresse. Tout le reste (délai, connexion fermée) :
// l'adresse est bonne, inutile d'envoyer l'utilisateur la vérifier (SPEC § 625).
func lectureRatee(err error) error {
	faute, syntaxe := errors.AsType[*json.SyntaxError](err)
	if syntaxe && faute.Error() == "unexpected end of JSON input" { // texte juste, mais pas fini
		return errCoupee
	}
	_, genre := errors.AsType[*json.UnmarshalTypeError](err)
	switch {
	case errors.Is(err, errIllisible), errors.Is(err, errCoupee):
		return err
	case err == nil, syntaxe, genre:
		return errIllisible
	}
	return errCoupee
}

func errReponse(rep *http.Response) error {
	switch {
	case rep.StatusCode >= 300 && rep.StatusCode < 400:
		return errors.New("l'adresse renvoie vers une autre page : page de connexion d'un proxy devant CrowdSec ?")
	case rep.StatusCode == http.StatusNotFound:
		return errAbsent
	case rep.StatusCode == http.StatusForbidden:
		return errRefus
	}
	return fmt.Errorf("CrowdSec : réponse %d", rep.StatusCode) //nolint:staticcheck // nom propre
}

// jetonValable : celui d'avant, ou un neuf.
func (c *client) jetonValable(ctx context.Context, neuf bool) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !neuf && c.jeton != "" && time.Now().Before(c.fin) {
		return c.jeton, nil
	}
	j, err := c.connecter(ctx)
	if err != nil {
		c.jeton = ""
		return "", err
	}
	c.jeton, c.fin = j, time.Now().Add(dureeJeton-margeJeton)
	return j, nil
}

// demander : avec le jeton ; refusé (CrowdSec redémarré), une seconde fois
// avec un neuf. La réponse est à fermer.
func (c *client) demander(ctx context.Context, methode, chemin string, corps any) (*http.Response, error) {
	for essai := range 2 {
		j, err := c.jetonValable(ctx, essai > 0)
		if err != nil {
			return nil, err
		}
		rep, err := c.envoyer(ctx, methode, chemin, j, corps)
		if err != nil {
			return nil, err
		}
		if rep.StatusCode == http.StatusUnauthorized && essai == 0 {
			_ = rep.Body.Close()
			continue
		}
		if rep.StatusCode != http.StatusOK && rep.StatusCode != http.StatusCreated {
			defer rep.Body.Close()
			if rep.StatusCode == http.StatusUnauthorized {
				return nil, errors.New("CrowdSec refuse le compte") //nolint:staticcheck // nom propre
			}
			return nil, errReponse(rep)
		}
		return rep, nil
	}
	return nil, errIllisible // jamais atteint
}

func (c *client) lireJSON(ctx context.Context, methode, chemin string, corps, v any) error {
	rep, err := c.demander(ctx, methode, chemin, corps)
	if err != nil {
		return err
	}
	defer rep.Body.Close()
	brut, err := io.ReadAll(io.LimitReader(rep.Body, petite+1))
	switch {
	case err != nil:
		return errCoupee
	case len(brut) > petite:
		return errTropGros
	case v == nil:
		return nil
	case json.Unmarshal(brut, v) != nil:
		return errIllisible
	}
	return nil
}

// battre : dit à CrowdSec que le compte sert encore. Sans cela, son ménage
// automatique (agents_autodelete) pourrait l'effacer.
func (c *client) battre(ctx context.Context) error {
	return c.lireJSON(ctx, http.MethodGet, "/v1/heartbeat", nil, nil)
}

// --- Alertes ---------------------------------------------------------------------

type metas []struct {
	Cle    string `json:"key"`
	Valeur string `json:"value"`
}

type sourceLAPI struct {
	Portee string `json:"scope"`
	Valeur string `json:"value"`
	AS     string `json:"as_number"`
	ASNom  string `json:"as_name"`
	Pays   string `json:"cn"`
}

type evenementLAPI struct {
	Le    string `json:"timestamp"`
	Metas metas  `json:"meta"`
}

type decisionLAPI struct {
	ID       int64  `json:"id"`
	Duree    string `json:"duration"`
	Scenario string `json:"scenario"`
	Type     string `json:"type"`
	Portee   string `json:"scope"`
	Valeur   string `json:"value"`
	Origine  string `json:"origin"`
}

type alerteLAPI struct {
	ID                                           int64
	Machine, Scenario, Message, Debut, Fin, Cree string
	N                                            int
	Simulee                                      bool
	Source                                       sourceLAPI
	Metas                                        metas
	Evenements                                   []evenementLAPI // les derniers
	Decisions                                    []decisionLAPI  // les premières
	Reste                                        int             // décisions en plus, comptées seulement
}

// lire : champ par champ. Une liste importée dans CrowdSec fait une seule
// alerte de 100 000 décisions : elle n'est jamais entière en mémoire.
func (a *alerteLAPI) lire(d *json.Decoder) error {
	if x, err := d.Token(); err != nil || x != json.Delim('{') {
		return lectureRatee(err)
	}
	champs := map[string]any{"id": &a.ID, "machine_id": &a.Machine, "scenario": &a.Scenario, "message": &a.Message, "start_at": &a.Debut, "stop_at": &a.Fin,
		"created_at": &a.Cree, "events_count": &a.N, "simulated": &a.Simulee, "source": &a.Source, "meta": &a.Metas}
	for d.More() {
		cle, err := d.Token()
		if err != nil {
			return lectureRatee(err)
		}
		nom, _ := cle.(string)
		switch nom {
		case "events":
			err = chacun(d, func(e evenementLAPI) {
				if a.Evenements = append(a.Evenements, e); len(a.Evenements) > maxEvts {
					a.Evenements = a.Evenements[1:]
				}
			})
		case "decisions":
			err = chacun(d, func(x decisionLAPI) {
				if len(a.Decisions) < maxParAlrt {
					a.Decisions = append(a.Decisions, x)
				} else {
					a.Reste++
				}
			})
		default:
			v, connu := champs[nom]
			if !connu {
				v = new(json.RawMessage)
			}
			err = d.Decode(v)
		}
		if err != nil {
			return lectureRatee(err)
		}
	}
	if _, err := d.Token(); err != nil {
		return lectureRatee(err)
	}
	return nil
}

// chacun : les éléments d'une liste, un par un. « null » : aucun.
func chacun[T any](d *json.Decoder, f func(T)) error {
	x, err := d.Token()
	if err == nil && x == nil {
		return nil
	}
	if err != nil || x != json.Delim('[') {
		return lectureRatee(err)
	}
	for d.More() {
		var v T
		if err := d.Decode(&v); err != nil {
			return lectureRatee(err)
		}
		f(v)
	}
	if _, err := d.Token(); err != nil { // réponse coupée : pas complète
		return lectureRatee(err)
	}
	return nil
}

// alertes : GET /v1/alerts, rendues une à une : une réponse de plusieurs Mo
// n'est jamais gardée entière. Les listes communautaires ne sont pas lues.
func (c *client) alertes(ctx context.Context, v url.Values, f func(*alerteLAPI) error) error {
	v.Set("include_capi", "false")
	v.Set("limit", "0") // toutes ; cent sinon
	rep, err := c.demander(ctx, http.MethodGet, "/v1/alerts?"+v.Encode(), nil)
	if err != nil {
		return err
	}
	defer rep.Body.Close()
	borne := &io.LimitedReader{R: rep.Body, N: tailleMax}
	err = parcourir(borne, f)
	if borne.N <= 0 {
		return errTropGros
	}
	return err
}

func parcourir(r io.Reader, f func(*alerteLAPI) error) error {
	d := json.NewDecoder(r)
	x, err := d.Token()
	if err == nil && x == nil {
		return nil // « null » : rien
	}
	if err != nil || x != json.Delim('[') {
		return lectureRatee(err)
	}
	for d.More() {
		var a alerteLAPI
		if err := a.lire(d); err != nil {
			return err
		}
		if err := f(&a); err != nil {
			return err
		}
	}
	if _, err := d.Token(); err != nil { // réponse coupée : pas complète
		return lectureRatee(err)
	}
	return nil
}

// une alerte par son numéro. errAbsent : CrowdSec ne l'a plus.
func (c *client) une(ctx context.Context, id int64) (*alerteLAPI, error) {
	rep, err := c.demander(ctx, http.MethodGet, "/v1/alerts/"+strconv.FormatInt(id, 10), nil)
	if err != nil {
		return nil, err
	}
	defer rep.Body.Close()
	var a alerteLAPI
	if err := a.lire(json.NewDecoder(io.LimitReader(rep.Body, tailleMax))); err != nil {
		return nil, err
	}
	return &a, nil
}

// ilYA : durée écrite comme CrowdSec la lit.
func ilYA(d time.Duration) string { return strconv.FormatInt(int64(max(d, 0)/time.Second), 10) + "s" }

// --- Listes blanches -----------------------------------------------------------------

type listeLAPI struct {
	Nom         string `json:"name"`
	Description string `json:"description"`
	Console     bool   `json:"console_managed"`
	Lignes      []struct {
		Valeur      string    `json:"value"`
		Description string    `json:"description"`
		Expire      time.Time `json:"expiration"`
	} `json:"items"`
}

func (c *client) listes(ctx context.Context) (l []listeLAPI, err error) {
	err = c.lireJSON(ctx, http.MethodGet, "/v1/allowlists?with_content=true", nil, &l)
	return l, err
}

func (c *client) permise(ctx context.Context, valeur string) (oui bool, raison string, err error) {
	var x struct {
		Oui    bool   `json:"allowlisted"`
		Raison string `json:"reason"`
	}
	err = c.lireJSON(ctx, http.MethodGet, "/v1/allowlists/check/"+url.PathEscape(valeur), nil, &x)
	return x.Oui, nettoyer(x.Raison, maxTexte), err
}

// --- Écritures -----------------------------------------------------------------------

// bannir : une alerte avec sa décision, comme « cscli decisions add ».
func (c *client) bannir(ctx context.Context, m Mesure, t time.Time) error {
	cible := m.Cible
	portee, valeur := "Range", cible.String()
	if cible.IsSingleIP() {
		portee, valeur = "Ip", cible.Addr().String()
	}
	type o = map[string]any
	source := o{"scope": portee, "value": valeur}
	if portee == "Range" {
		source["range"] = valeur
	} else {
		source["ip"] = valeur
	}
	scenario := prefixeMirador + m.Raison
	le := t.UTC().Format(time.RFC3339)
	var ids []string
	if err := c.lireJSON(ctx, http.MethodPost, "/v1/alerts", []o{{
		"scenario": scenario, "scenario_hash": "", "scenario_version": "", "message": scenario, "capacity": 0, "leakspeed": "0", "simulated": false,
		"events_count": 1, "events": []o{}, "start_at": le, "stop_at": le, "remediation": true, "source": source,
		"decisions": []o{{"duration": m.Duree.String(), "origin": "cscli", "scenario": scenario, "scope": portee, "type": m.Genre, "value": valeur}},
	}}, &ids); err != nil {
		return err
	}
	if len(ids) == 0 {
		return errors.New("CrowdSec n'a rien enregistré") //nolint:staticcheck // nom propre
	}
	return nil
}

// lever : fin de toutes les décisions sur cette valeur exacte, d'où qu'elles
// viennent. Une plage qui la contient n'est pas touchée.
func (c *client) lever(ctx context.Context, valeur string) (int, error) {
	var x struct {
		N string `json:"nbDeleted"`
	}
	if err := c.lireJSON(ctx, http.MethodDelete, "/v1/decisions?"+url.Values{"value": {valeur}}.Encode(), nil, &x); err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(x.N)
	if err != nil {
		return 0, errIllisible
	}
	return n, nil
}

func (c *client) leverUne(ctx context.Context, id int64) error {
	return c.lireJSON(ctx, http.MethodDelete, "/v1/decisions/"+strconv.FormatInt(id, 10), nil, nil)
}

// effacer une alerte, ses événements et ses décisions. CrowdSec ne l'accepte que
// depuis ses adresses de confiance.
func (c *client) effacer(ctx context.Context, id int64) error {
	return c.lireJSON(ctx, http.MethodDelete, "/v1/alerts/"+strconv.FormatInt(id, 10), nil, nil)
}
