// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/entrants"
	"mirador-stack/internal/server/web"
)

// Domotique (SPEC § 555) : l'état de Mirador en JSON, pour Home Assistant,
// Gladys ou un script. Lecture seule, une seule adresse : GET /api/v1/state.
//
// Sécurité :
//   - coupé par défaut (404, comme une page qui n'existe pas) ;
//   - servi après la liste d'adresses autorisées, comme les pages ;
//   - un jeton à part (256 bits), gardé haché, montré une seule fois ; il
//     n'ouvre pas de session et ne change rien ;
//   - des nombres seulement ; noms des machines et des alertes sur demande ;
//     jamais d'adresse IP, de message ni de version ;
//   - 60 lectures par minute et par adresse, réponse gardée 10 s.
const (
	cleDomotique      = "domotique"
	cheminDomotique   = "/settings/home-automation"
	cheminEtatExterne = "/api/v1/state"
	domotiqueMinute   = 60
	gardeEtatExterne  = 10 * time.Second
	maxListeExterne   = 200
)

// ReglagesDomotique : table reglages, clé « domotique ».
type ReglagesDomotique struct {
	Actif     bool   `json:"actif"`
	Noms      bool   `json:"noms,omitempty"`      // aussi les noms des machines et des alertes
	Empreinte string `json:"empreinte,omitempty"` // SHA-256 du jeton
	CreeLe    int64  `json:"cree_le,omitempty"`
}

func lireDomotique(ctx context.Context, db *sql.DB) (r ReglagesDomotique, err error) {
	_, err = lireJSONReglage(ctx, db, cleDomotique, &r)
	return r, err
}

// etatExterne : réponse. Clés en anglais : elles s'écrivent dans la
// configuration d'un autre logiciel, et ne changent pas avec la langue.
type etatExterne struct {
	Status   string         `json:"status"` // ok, warning, critical
	Updated  string         `json:"updated_at"`
	Alerts   comptesAlertes `json:"alerts"`
	Machines struct {
		Total   int `json:"total"`
		Online  int `json:"online"`
		Offline int `json:"offline"`
	} `json:"machines"`
	Probes     enEchec          `json:"probes"`
	Containers enEchec          `json:"containers"`
	Tasks      enEchec          `json:"tasks"`
	Backups    enEchec          `json:"backups"`
	AlertList  []alerteExterne  `json:"alert_list,omitempty"`
	MachList   []machineExterne `json:"machine_list,omitempty"`
}

type comptesAlertes struct {
	Total        int `json:"total"` // à traiter : sans les silences ni les prises en charge
	Critical     int `json:"critical"`
	Warning      int `json:"warning"`
	Info         int `json:"info"`
	Acknowledged int `json:"acknowledged"`
}

type enEchec struct {
	Failing int `json:"failing"`
}

type alerteExterne struct {
	Name     string `json:"name"`
	Machine  string `json:"machine,omitempty"`
	Severity string `json:"severity"`
	Since    string `json:"since"`
}

type machineExterne struct {
	Name   string `json:"name"`
	Site   string `json:"site,omitempty"`
	Online bool   `json:"online"`
	Alerts int    `json:"alerts"`
}

// cacheDomotique : dernière réponse calculée, et dernière lecture réussie
// (pour la page de réglage ; en mémoire seulement).
type cacheDomotique struct {
	mu       sync.Mutex
	etat     etatExterne
	le       time.Time
	lectures int
	lueLe    time.Time
	luePar   string
}

// servirEtatExterne : GET /api/v1/state.
func (c *Console) servirEtatExterne(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	t := c.maintenant()
	adr := web.AdresseClient(r)
	if !c.hooks.permisN("etat:"+cleLimite(adr), t, domotiqueMinute) {
		http.Error(w, "too many requests", http.StatusTooManyRequests)
		return
	}
	reg, err := lireDomotique(r.Context(), c.db)
	if err != nil {
		c.journal.Error("domotique : réglage illisible", "erreur", err)
		http.Error(w, "server error", http.StatusInternalServerError)
		return
	}
	if !reg.Actif || reg.Empreinte == "" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		h.Set("Allow", "GET, HEAD")
		http.Error(w, "read only: GET", http.StatusMethodNotAllowed)
		return
	}
	if !jetonDomotique(r, reg.Empreinte) {
		c.journal.Warn("domotique : jeton refusé", "ip", adr.String())
		if c.hooksAudit.noter("etat:"+cleLimite(adr), t) {
			_ = Auditer(r.Context(), c.db, "domotique", "domotique_refuse", "jeton refusé", "", "", adr.String(), t)
		}
		h.Set("WWW-Authenticate", `Bearer realm="mirador"`)
		http.Error(w, "invalid token", http.StatusUnauthorized)
		return
	}
	e, err := c.etatExterne(r.Context(), t)
	if err != nil {
		c.journal.Warn("domotique : état pas calculé", "erreur", err)
		h.Set("Retry-After", "30")
		http.Error(w, "busy, retry later", http.StatusServiceUnavailable) // plutôt que « tout va bien »
		return
	}
	c.domotique.mu.Lock()
	c.domotique.lectures++
	c.domotique.lueLe, c.domotique.luePar = t, adr.String()
	c.domotique.mu.Unlock()
	if !reg.Noms {
		e.AlertList, e.MachList = nil, nil
	} else if l := langueRequete(r); len(e.AlertList) > 0 {
		noms := make([]alerteExterne, len(e.AlertList)) // copie : la réponse gardée sert à tous
		for i, a := range e.AlertList {
			a.Name = i18n.T(l, a.Name)
			noms[i] = a
		}
		e.AlertList = noms
	}
	h.Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(e)
}

// jetonDomotique : en-tête « Authorization: Bearer <jeton> » seulement ; dans
// l'adresse, il finirait dans les journaux des serveurs web.
func jetonDomotique(r *http.Request, empreinte string) bool {
	a := r.Header.Get("Authorization")
	if len(a) < 8 || len(a) > 200 || !strings.EqualFold(a[:7], "bearer ") {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(entrants.Empreinte(strings.TrimSpace(a[7:]))), []byte(empreinte)) == 1
}

// etatExterne : mêmes calculs que le menu et la vue d'ensemble, gardés 10 s.
func (c *Console) etatExterne(ctx context.Context, t time.Time) (etatExterne, error) {
	d := &c.domotique
	d.mu.Lock()
	defer d.mu.Unlock()
	if a := t.Sub(d.le); a >= 0 && a < gardeEtatExterne {
		return d.etat, nil
	}
	// Un lecteur qui raccroche n'arrête pas le calcul.
	ctx, fin := context.WithTimeout(alertes.PourCompte(sansPerimetre(context.WithoutCancel(ctx)), 0), 20*time.Second)
	defer fin()
	e, err := c.calculerEtatExterne(ctx, t)
	if err != nil {
		return e, err
	}
	d.etat, d.le = e, t
	return e, nil
}

func (c *Console) calculerEtatExterne(ctx context.Context, t time.Time) (e etatExterne, err error) {
	e.Status, e.Updated = "ok", t.UTC().Format(time.RFC3339)
	parMachine := map[string]int{}
	actives, _ := separerAttente(c.alertesEnCours(""))
	actives, prises := separerPrises(actives)
	actives, _ = separerMasquees(actives)
	e.Alerts.Acknowledged = len(prises)
	for _, a := range actives {
		if a.Etat != "active" || a.Sourdine != "" {
			continue
		}
		e.Alerts.Total++
		parMachine[a.Machine]++
		switch a.Gravite {
		case alertes.Critique:
			e.Alerts.Critical++
			e.Status = "critical"
		case alertes.Avertissement:
			e.Alerts.Warning++
			if e.Status == "ok" {
				e.Status = "warning"
			}
		default:
			e.Alerts.Info++
		}
		if len(e.AlertList) < maxListeExterne {
			e.AlertList = append(e.AlertList, alerteExterne{Name: libelleRegle(a.Regle), Machine: a.Machine, Severity: a.Gravite,
				Since: time.UnixMilli(a.Depuis).UTC().Format(time.RFC3339)})
		}
	}
	ms, err := c.machines(ctx)
	if err != nil {
		return e, err
	}
	for _, m := range ms {
		if m.Statut != "approuvee" {
			continue
		}
		la := t.Sub(time.Unix(m.VuLe, 0)) <= delaiMuette
		e.Machines.Total++
		if la {
			e.Machines.Online++
		} else {
			e.Machines.Offline++
		}
		if len(e.MachList) < maxListeExterne {
			e.MachList = append(e.MachList, machineExterne{Name: m.Nom, Site: m.Site, Online: la, Alerts: parMachine[m.Nom]})
		}
	}
	if c.lecteur != nil {
		e.Probes.Failing = c.nbSondesEnEchec(ctx, t)
		e.Containers.Failing = c.nbConteneursProblemes(ctx, t)
		e.Tasks.Failing = c.nbTachesEnProbleme(ctx, t)
		e.Backups.Failing = c.nbSauvegardesEnProbleme(ctx, t)
		// Ces compteurs valent 0 quand le stockage ne répond pas : une
		// dernière question le vérifie, pour ne pas annoncer « rien ».
		if _, err := c.instant(ctx, `vector(1)`, t); err != nil {
			return e, err
		}
	}
	return e, ctx.Err()
}

// --- Réglage (Réglages › Domotique) ------------------------------------------

type donneesDomotique struct {
	ReglagesDomotique
	Jeton    string // en clair, juste après sa création
	URL      string
	Lectures int
	LueLe    int64
	LuePar   string
	Curl     string
	HA       string
}

func (c *Console) pageDomotique(q *req) { c.rendreDomotique(q, "") }

func (c *Console) rendreDomotique(q *req, jeton string) {
	r, err := lireDomotique(q.r.Context(), c.db)
	if err != nil {
		c.journal.Error("domotique : réglage illisible", "erreur", err)
	}
	d := donneesDomotique{ReglagesDomotique: r, Jeton: jeton, URL: "https://" + q.r.Host + cheminEtatExterne}
	montre := premierTexte(jeton, "<"+q.T("jeton")+">")
	d.Curl = "curl -H 'Authorization: Bearer " + montre + "' " + d.URL
	d.HA = `rest:
  - resource: ` + d.URL + `
    headers:
      Authorization: "Bearer ` + montre + `"
    scan_interval: 60
    sensor:
      - name: "` + q.T("Mirador alertes") + `"
        value_template: "{{ value_json.alerts.total }}"
      - name: "` + q.T("Mirador machines hors ligne") + `"
        value_template: "{{ value_json.machines.offline }}"
    binary_sensor:
      - name: "Mirador"
        device_class: problem
        value_template: "{{ value_json.status != 'ok' }}"`
	c.domotique.mu.Lock()
	d.Lectures, d.LuePar = c.domotique.lectures, c.domotique.luePar
	if !c.domotique.lueLe.IsZero() {
		d.LueLe = c.domotique.lueLe.Unix()
	}
	c.domotique.mu.Unlock()
	if jeton != "" {
		q.w.Header().Set("Cache-Control", "no-store")
	}
	c.rendre(q, "domotique", "Domotique", "reglages", d)
}

func (c *Console) postDomotique(q *req) {
	ctx := q.r.Context()
	f := champs{q}
	avant, err := lireDomotique(ctx, c.db)
	if err != nil {
		c.retour(q, cheminDomotique, err, "")
		return
	}
	r, jeton, ok := avant, "", "réglage enregistré"
	switch f.texte("action") {
	case "jeton":
		b := make([]byte, 32)
		if _, err := rand.Read(b); err != nil {
			c.retour(q, cheminDomotique, err, "")
			return
		}
		jeton = base64.RawURLEncoding.EncodeToString(b)
		r.Actif, r.Empreinte, r.CreeLe = true, entrants.Empreinte(jeton), q.t.Unix()
		ok = "jeton créé : copiez-le maintenant, il ne sera plus montré"
	case "enregistrer":
		r.Actif, r.Noms = f.coche("actif"), f.coche("noms")
		if r.Actif && r.Empreinte == "" {
			c.retour(q, cheminDomotique, errDomotiqueJeton, "")
			return
		}
	case "supprimer":
		r, ok = ReglagesDomotique{Noms: avant.Noms}, "jeton supprimé : l'accès est coupé"
	default:
		c.retour(q, cheminDomotique, errors.New("action inconnue"), "")
		return
	}
	// Ouvrir l'accès ou montrer plus demande le code ; le réduire, non.
	if jeton != "" || r.Actif && (!avant.Actif || r.Noms && !avant.Noms) {
		if err := c.verifierCode(q); err != nil {
			c.retour(q, cheminDomotique, err, "")
			return
		}
	}
	if err := c.appliquer(ctx, c.changerDomotique(ctx, q, avant, r)); err != nil {
		c.retour(q, cheminDomotique, err, "")
		return
	}
	if jeton == "" {
		c.retour(q, cheminDomotique, nil, ok)
		return
	}
	c.flash(q, q.T(ok), "")
	c.rendreDomotique(q, jeton)
}

var errDomotiqueJeton = errors.New("domotique : créer d'abord un jeton")

// changerDomotique : réglage déjà vérifié, code 2FA aussi. L'audit ne garde
// pas l'empreinte du jeton.
func (c *Console) changerDomotique(ctx context.Context, q *req, avant, r ReglagesDomotique) reglageChange {
	resume := func(x ReglagesDomotique) string {
		s := "coupé"
		if x.Actif {
			s = "actif"
		}
		if x.Noms {
			s += ", avec les noms"
		}
		if x.CreeLe > 0 {
			s += ", jeton du " + time.Unix(x.CreeLe, 0).UTC().Format("2006-01-02 15:04")
		}
		return s
	}
	brut, _ := json.Marshal(r)
	return reglageChange{ecrire: func(tx *sql.Tx) error {
		return errors.Join(ecrireReglage(ctx, tx, cleDomotique, string(brut), q.qui(), q.t),
			Auditer(ctx, tx, q.qui(), "domotique", "", resume(avant), resume(r), q.ip.String(), q.t))
	}}
}
