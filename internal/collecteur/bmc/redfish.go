// SPDX-License-Identifier: GPL-3.0-or-later

package bmc

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/collecteur/epingle"
	"mirador-stack/internal/collecteur/jsonborne"
)

// Redfish : API HTTPS des cartes récentes. Une lecture : 6 à 12 GET
// (Systems, Chassis et leurs Thermal / Power, Managers), en « Basic »
// sur la connexion TLS gardée ouverte. Seuls des chemins relatifs
// « /redfish/v1/… » donnés par la carte sont suivis (jamais une adresse
// complète, jamais une redirection ; seul un « / » final manquant est
// ajouté, voir get).

// Plafonds Redfish.
const (
	tailleMaxRedfish = 2 << 20 // une réponse
	maxMembres       = 4       // systèmes, châssis, contrôleurs
)

// controleLAN : contrôle de l'adresse jointe (remplacé dans les tests).
var controleLAN = config.ControleLAN

// redfish : lecteur Redfish.
type redfish struct {
	cfg     config.Bmc
	http    *http.Client
	epingle *epingle.Epingle // empreinte réglée, ou premier certificat vu gardé
}

// NouveauRedfish : TLS 1.2 au moins ; certificat épinglé si une empreinte
// est réglée, sinon certificat fait maison des cartes accepté, relevé pour
// pouvoir l'épingler, et le premier vu gardé tant que le lecteur vit
// (revue du 16/12 : le mot de passe ne part pas vers une autre machine) ; pas de proxy ni de redirection ;
// adresse du LAN seulement.
func NouveauRedfish(cfg config.Bmc) Lecteur {
	r := &redfish{cfg: cfg}
	r.epingle = epingle.Nouvelle(cfg.Empreinte, true, errEmpreinte)
	tlsCfg := r.epingle.TLS()
	d := &net.Dialer{Timeout: 10 * time.Second, Control: controleLAN}
	r.http = &http.Client{Timeout: 30 * time.Second,
		Transport: &http.Transport{Proxy: nil, DialContext: d.DialContext, TLSClientConfig: tlsCfg,
			MaxIdleConns: 1, MaxConnsPerHost: 1, IdleConnTimeout: 20 * time.Minute},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return r
}

func (r *redfish) Fermer() { r.http.CloseIdleConnections() }

// maxListeRedfish : éléments lus au plus dans une liste d'une réponse. Plus
// que ce qui est gardé (capteurs absents sautés ensuite).
const maxListeRedfish = 512

// listeRedfish : liste JSON bornée pendant le décodage. Une carte piratée
// pouvait répondre 2 Mio de « {},{},… », soit plus de 100 Mio une fois
// décodés (revue du 22/12, SPEC § 285 ; même garde que UniFi, § 181).
type listeRedfish[T any] []T

func (l *listeRedfish[T]) UnmarshalJSON(b []byte) error {
	v, err := jsonborne.Liste[T](b, maxListeRedfish)
	*l = v
	return err
}

// lien : {"@odata.id": "/redfish/v1/…"}.
type lien struct {
	ID string `json:"@odata.id"`
}

type etatRedfish struct {
	State        string `json:"State"`
	Health       string `json:"Health"`
	HealthRollup string `json:"HealthRollup"`
}

// cheminValide : chemin relatif sous /redfish/v1, sans « .. » ni requête.
func cheminValide(chemin string) bool {
	return strings.HasPrefix(chemin, "/redfish/v1") && !strings.Contains(chemin, "..") && !strings.ContainsAny(chemin, "?#\\ ")
}

// memeAvecBarre : la carte renvoie-t-elle vers la même adresse avec un
// « / » final ? Même protocole, même hôte, même chemin, rien de plus.
func memeAvecBarre(resp *http.Response) bool {
	switch resp.StatusCode {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
	default:
		return false
	}
	vers, err := resp.Location()
	if err != nil {
		return false
	}
	de := resp.Request.URL
	port := func(u *url.URL) string {
		if p := u.Port(); p != "" || u.Scheme != "https" {
			return p
		}
		return "443"
	}
	return vers.Scheme == de.Scheme && strings.EqualFold(vers.Hostname(), de.Hostname()) && port(vers) == port(de) &&
		vers.User == nil && vers.RawQuery == "" && vers.Fragment == "" &&
		!strings.HasSuffix(de.Path, "/") && vers.Path == de.Path+"/"
}

// get : un GET JSON d'un chemin relatif de la carte.
//
// Certaines cartes (iLO 5, anciens firmwares) renvoient « …/Systems » vers
// « …/Systems/ » (HTTP 308) : la carte n'était jamais lue (revue du 25/12,
// n° 53). La demande est refaite une fois avec le « / », sur l'adresse
// réglée : l'adresse reçue sert seulement à vérifier, elle n'est jamais
// suivie, donc les identifiants ne partent pas ailleurs.
func (r *redfish) get(ctx context.Context, chemin string, v any) error {
	err := r.getUn(ctx, chemin, v)
	if errors.Is(err, errBarre) {
		return r.getUn(ctx, chemin+"/", v)
	}
	return err
}

// errBarre : la carte veut le même chemin avec un « / » final.
var errBarre = errors.New("carte de gestion : « / » final demandé")

// errPage404 : la carte répond, mais n'a pas cette page.
var errPage404 = errors.New("page absente")

func (r *redfish) getUn(ctx context.Context, chemin string, v any) error {
	if !cheminValide(chemin) {
		return errReponse
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(r.cfg.Adresse, "/")+chemin, nil)
	if err != nil {
		return err
	}
	req.SetBasicAuth(r.cfg.Utilisateur, r.cfg.MotDePasse)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "mirador-collector")
	resp, err := r.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return errIdentifiants
	case resp.StatusCode == http.StatusForbidden:
		return errDroits
	case resp.StatusCode != http.StatusOK:
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		if memeAvecBarre(resp) {
			return errBarre
		}
		if resp.StatusCode == http.StatusNotFound {
			return fmt.Errorf("carte de gestion %s → HTTP 404 : %w", chemin, errPage404)
		}
		return fmt.Errorf("carte de gestion %s → HTTP %d", chemin, resp.StatusCode)
	}
	corps, err := io.ReadAll(io.LimitReader(resp.Body, tailleMaxRedfish+1))
	if err != nil {
		return err
	}
	if len(corps) > tailleMaxRedfish || json.Unmarshal(corps, v) != nil {
		return errReponse
	}
	return nil
}

// membres : liens d'une collection (maxMembres au plus). Un lien qui
// n'est pas un chemin relatif de la carte est ignoré (jamais suivi).
func (r *redfish) membres(ctx context.Context, chemin string) ([]string, error) {
	var c struct {
		Members listeRedfish[lien] `json:"Members"`
	}
	if err := r.get(ctx, chemin, &c); err != nil {
		return nil, err
	}
	var out []string
	for _, m := range c.Members {
		if len(out) < maxMembres && cheminValide(m.ID) {
			out = append(out, m.ID)
		}
	}
	return out, nil
}

// Lire : systèmes (santé, alimentation), châssis (températures,
// ventilateurs, blocs d'alimentation, consommation), contrôleur (firmware).
func (r *redfish) Lire(ctx context.Context) (*Releve, error) {
	rel := &Releve{Sante: map[string]int{}}
	if strings.HasPrefix(r.cfg.MotDePasse, config.PrefixeSecretChiffre) {
		return nil, errSecret
	}
	systemes, err := r.membres(ctx, "/redfish/v1/Systems")
	rel.Empreinte = r.epingle.Vue()
	if err != nil {
		return rel, err
	}
	for _, chemin := range systemes {
		var s struct {
			Manufacturer     string      `json:"Manufacturer"`
			Model            string      `json:"Model"`
			PowerState       string      `json:"PowerState"`
			Status           etatRedfish `json:"Status"`
			ProcessorSummary struct {
				Status etatRedfish `json:"Status"`
			} `json:"ProcessorSummary"`
			MemorySummary struct {
				Status etatRedfish `json:"Status"`
			} `json:"MemorySummary"`
		}
		if err := r.get(ctx, chemin, &s); err != nil {
			return rel, err
		}
		if rel.Modele == "" {
			rel.Fabricant, rel.Modele = s.Manufacturer, s.Model
		}
		if s.PowerState != "" {
			allume := strings.EqualFold(s.PowerState, "On")
			rel.Allume = &allume
		}
		pire(rel.Sante, "systeme", santeRedfish(premier(s.Status.HealthRollup, s.Status.Health)))
		pire(rel.Sante, "processeurs", santeRedfish(premier(s.ProcessorSummary.Status.HealthRollup, s.ProcessorSummary.Status.Health)))
		pire(rel.Sante, "memoire", santeRedfish(premier(s.MemorySummary.Status.HealthRollup, s.MemorySummary.Status.Health)))
	}
	chassis, err := r.membres(ctx, "/redfish/v1/Chassis")
	if err != nil {
		return rel, err
	}
	// Un châssis secondaire (baie de disques…) peut annoncer des pages que la
	// carte n'a pas (404) : les autres sont lus quand même. Aucune page lue :
	// l'erreur est rendue. Toute autre erreur arrête la lecture.
	lues, absente := 0, error(nil)
	suite := func(err error) bool {
		switch {
		case err == nil:
			lues++
		case errors.Is(err, errPage404):
			absente = cmp.Or(absente, err)
		default:
			return false
		}
		return true
	}
	for _, chemin := range chassis {
		var c struct {
			Thermal lien `json:"Thermal"`
			Power   lien `json:"Power"`
		}
		if err := r.get(ctx, chemin, &c); errors.Is(err, errPage404) {
			absente = cmp.Or(absente, err)
			continue
		} else if err != nil {
			return rel, err
		}
		if cheminValide(c.Thermal.ID) {
			if err := r.thermique(ctx, c.Thermal.ID, rel); !suite(err) {
				return rel, err
			}
		}
		if cheminValide(c.Power.ID) {
			if err := r.puissance(ctx, c.Power.ID, rel); !suite(err) {
				return rel, err
			}
		}
	}
	if lues == 0 && absente != nil {
		return rel, absente
	}
	// Firmware de la carte : facultatif (un refus ici ne fait pas échouer).
	if ms, err := r.membres(ctx, "/redfish/v1/Managers"); err == nil && len(ms) > 0 {
		var m struct {
			FirmwareVersion string `json:"FirmwareVersion"`
			Model           string `json:"Model"`
		}
		if r.get(ctx, ms[0], &m) == nil {
			rel.Firmware = strings.TrimSpace(m.Model + " " + m.FirmwareVersion)
		}
	}
	return rel, nil
}

// thermique : températures et ventilateurs (ressource « Thermal »).
func (r *redfish) thermique(ctx context.Context, chemin string, rel *Releve) error {
	var t struct {
		Temperatures listeRedfish[struct {
			Name           string      `json:"Name"`
			ReadingCelsius *float64    `json:"ReadingCelsius"`
			Status         etatRedfish `json:"Status"`
		}] `json:"Temperatures"`
		Fans listeRedfish[struct {
			Name         string      `json:"Name"`
			FanName      string      `json:"FanName"` // anciens iLO / iDRAC
			Reading      *float64    `json:"Reading"`
			ReadingUnits string      `json:"ReadingUnits"`
			Status       etatRedfish `json:"Status"`
		}] `json:"Fans"`
	}
	if err := r.get(ctx, chemin, &t); err != nil {
		return err
	}
	for _, x := range t.Temperatures {
		if x.ReadingCelsius == nil || absent(x.Status) || len(rel.Temperatures) >= maxTemperatures {
			continue
		}
		rel.Temperatures = append(rel.Temperatures, Mesure{Nom: nomCapteur(x.Name), Valeur: *x.ReadingCelsius, Sante: santeRedfish(x.Status.Health)})
	}
	for _, x := range t.Fans {
		if absent(x.Status) || len(rel.Ventilateurs) >= maxVentilateurs {
			continue
		}
		m := Mesure{Nom: nomCapteur(premier(x.Name, x.FanName)), Sante: santeRedfish(x.Status.Health)}
		if x.Reading != nil {
			m.Valeur = *x.Reading
			m.Unite = "rpm"
			if strings.EqualFold(x.ReadingUnits, "Percent") {
				m.Unite = "pourcent"
			}
		}
		rel.Ventilateurs = append(rel.Ventilateurs, m)
	}
	return nil
}

// puissance : consommation et blocs d'alimentation (ressource « Power »).
func (r *redfish) puissance(ctx context.Context, chemin string, rel *Releve) error {
	var p struct {
		PowerControl listeRedfish[struct {
			PowerConsumedWatts *float64 `json:"PowerConsumedWatts"`
		}] `json:"PowerControl"`
		PowerSupplies listeRedfish[struct {
			Name   string      `json:"Name"`
			Status etatRedfish `json:"Status"`
		}] `json:"PowerSupplies"`
	}
	if err := r.get(ctx, chemin, &p); err != nil {
		return err
	}
	for _, x := range p.PowerControl {
		if x.PowerConsumedWatts != nil && *x.PowerConsumedWatts >= 0 {
			w := *x.PowerConsumedWatts
			if rel.Puissance != nil {
				w += *rel.Puissance // plusieurs châssis : total
			}
			rel.Puissance = &w
			break
		}
	}
	for _, x := range p.PowerSupplies {
		if absent(x.Status) || len(rel.Alimentations) >= maxAlimentations {
			continue
		}
		rel.Alimentations = append(rel.Alimentations, Mesure{Nom: nomCapteur(x.Name), Sante: santeRedfish(x.Status.Health)})
	}
	return nil
}

// absent : capteur sans matériel (emplacement vide) ou coupé.
func absent(e etatRedfish) bool {
	return strings.EqualFold(e.State, "Absent") || strings.EqualFold(e.State, "Disabled")
}

// pire : garde la plus mauvaise santé d'une partie (plusieurs systèmes).
func pire(m map[string]int, partie string, s int) {
	if s < 0 {
		return
	}
	if v, ok := m[partie]; !ok || s > v {
		m[partie] = s
	}
}

func premier(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
