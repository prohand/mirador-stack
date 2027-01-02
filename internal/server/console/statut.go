// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"math"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/servicesmetier"
	"mirador-stack/internal/server/web"
)

// Page de statut publique (SPEC § 84, idée reprise de Checkmate ; écartée
// au § 12.2, acceptée le 20/11 avec ces protections) : /status/<jeton>,
// sans connexion, servie avant la liste d'adresses autorisées. Seules les
// applications choisies y paraissent, par leur nom : jamais de machine,
// d'adresse IP, de message d'alerte ni de log. Sans cookie ; un seul script,
// /status.js, qui recharge la page en fond (SPEC § 182).

const cleStatut = "page_statut"

// titreStatutDefaut : titre par défaut (traduit à l'affichage s'il n'a pas
// été changé ; un titre écrit par l'administrateur reste tel quel).
const titreStatutDefaut = "État des services"

// ReglagesStatut : réglage de la page (Réglages › Interface).
type ReglagesStatut struct {
	Actif        bool     `json:"actif"`
	Titre        string   `json:"titre"`
	Jeton        string   `json:"jeton"` // partie secrète de l'adresse (à partager)
	Applications []string `json:"applications"`
}

// remplie : prête à être publiée d'un clic.
func (r ReglagesStatut) remplie() bool { return r.Jeton != "" && len(r.Applications) > 0 }

const joursStatut = 90

func lireStatut(ctx context.Context, db *sql.DB) ReglagesStatut {
	r := ReglagesStatut{Titre: titreStatutDefaut}
	_, _ = lireJSONReglage(ctx, db, cleStatut, &r)
	return r
}

// lireStatutSur : à utiliser avant d'écrire (voir reglage_sur.go) : sinon
// l'adresse partagée de la page serait perdue.
func lireStatutSur(ctx context.Context, db *sql.DB) (ReglagesStatut, error) {
	r := ReglagesStatut{Titre: titreStatutDefaut}
	return r, lireReglageSur(ctx, db, cleStatut, &r)
}

func nouveauJetonStatut() string {
	b := make([]byte, 18)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// --- Page publique ----------------------------------------------------------

//go:embed gabarits/statut/statut.html
var gabaritStatut string

//go:embed gabarits/statut/statut.css
var styleStatut []byte

// verStyleStatut : empreinte de la feuille de style, mise dans son adresse
// (« ?v=… ») comme pour /static/ : une page restée ouverte voit qu'elle a
// changé et se recharge (recharge-page.js, SPEC § 625).
var verStyleStatut = func() string {
	e := sha256.Sum256(styleStatut)
	return hex.EncodeToString(e[:6])
}()

// verScriptStatut : empreinte du script (le même que l'écran mural).
func verScriptStatut() string {
	if s := statiques["/static/recharge-page.js"]; s != nil {
		return s.ver
	}
	return ""
}

// cacheStatut : un an avec la bonne empreinte ; une heure pour les adresses
// sans empreinte ou dépassées (anciennes pages, liens gardés), toujours servies.
func cacheStatut(r *http.Request, ver string) string {
	if v := r.URL.Query().Get("v"); v != "" && v == ver {
		return cacheStatique(v, ver)
	}
	return "public, max-age=3600"
}

// Gabarit de la page, un par langue (SPEC § 159) : {{t}} et {{tf}} dans la
// langue des messages. Préparé au premier affichage.
var (
	pagesStatut   = map[i18n.Langue]*template.Template{}
	pagesStatutMu sync.Mutex
)

func pageStatut(l i18n.Langue) *template.Template {
	pagesStatutMu.Lock()
	defer pagesStatutMu.Unlock()
	if p, ok := pagesStatut[l]; ok {
		return p
	}
	p := template.Must(template.New("statut").Funcs(fonctions(l)).Parse(gabaritStatut))
	pagesStatut[l] = p
	return p
}

type jourStatut struct{ Classe, Titre string }

type appStatut struct {
	Nom, Texte, Classe string
	Dispo              string // « 99,98 % »
	Jours              []jourStatut
}

type incidentStatut struct {
	EnCours bool
	Titre   string // « Nextcloud en panne »
	Quand   string
}

type donneesStatut struct {
	Titre      string
	Bandeau    string
	ClasseBand string
	Apps       []appStatut
	Incidents  []incidentStatut
	Le         string
	Debut      string
	// Adresses du style et du script, avec leur empreinte.
	Style, Script string
}

// servirStatut : /status/<jeton>, /status.css et /status.js.
func (c *Console) servirStatut(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "méthode refusée", http.StatusMethodNotAllowed)
		return
	}
	h := w.Header()
	h.Set("X-Robots-Tag", "noindex, nofollow")
	h.Set("Referrer-Policy", "no-referrer")
	if r.URL.Path == "/status.css" {
		h.Set("Content-Type", "text/css; charset=utf-8")
		h.Set("Cache-Control", cacheStatut(r, verStyleStatut))
		_, _ = w.Write(styleStatut)
		return
	}
	// Script qui recharge la page en fond (SPEC § 182, revue de
	// l'interface du 10/12) : le même que l'écran mural, servi ici car
	// /static/ suit la liste d'adresses autorisées et cette page est publique.
	if r.URL.Path == "/status.js" {
		s := statiques["/static/recharge-page.js"]
		if s == nil {
			http.NotFound(w, r)
			return
		}
		h.Set("Content-Type", "text/javascript; charset=utf-8")
		h.Set("Cache-Control", cacheStatut(r, s.ver))
		_, _ = w.Write(s.brut)
		return
	}
	t := c.maintenant()
	if !c.statuts.permis(cleLimite(web.AdresseClient(r)), t) {
		http.Error(w, "trop d'appels", http.StatusTooManyRequests)
		return
	}
	ctx := r.Context()
	reg := lireStatut(ctx, c.db)
	jeton := strings.TrimPrefix(r.URL.Path, "/status/")
	if !reg.Actif || reg.Jeton == "" || len(jeton) > 64 || subtle.ConstantTimeCompare([]byte(jeton), []byte(reg.Jeton)) != 1 {
		http.NotFound(w, r)
		return
	}
	// Langue des messages (Réglages › Interface), pas celle d'un compte :
	// la page est publique.
	l := i18n.Lire(lireInterface(ctx, c.db).LangueMessages)
	d := c.donneesStatut(ctx, reg, t, l)
	var buf bytes.Buffer
	if err := pageStatut(l).Execute(&buf, d); err != nil {
		http.Error(w, "page indisponible", http.StatusInternalServerError)
		return
	}
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	_, _ = w.Write(buf.Bytes())
}

// intervalleEtat : période d'une alerte d'application.
type intervalleEtat struct {
	d, f  int64 // secondes
	panne bool
	// enCours : l'alerte n'est pas fermée (f vaut alors l'heure actuelle).
	enCours bool
}

// etatInconnu : ni mesure récente, ni alerte en cours (page de statut).
const etatInconnu = -1

// etatParAlertes : état d'une application d'après ses alertes en cours, quand
// son état n'est pas lisible dans les mesures.
func etatParAlertes(ivs []intervalleEtat) int {
	etat := etatInconnu
	for _, iv := range ivs {
		switch {
		case iv.enCours && iv.panne:
			return servicesmetier.Panne
		case iv.enCours:
			etat = servicesmetier.Degrade
		}
	}
	return etat
}

func (c *Console) donneesStatut(ctx context.Context, reg ReglagesStatut, t time.Time, l i18n.Langue) donneesStatut {
	loc := fuseau.Load()
	// Dates et durées dans la langue de la page.
	jourMois, dateHeure := "02/01", "02/01 15:04"
	if l == i18n.EN {
		jourMois, dateHeure = "Jan 2", "Jan 2 15:04"
	}
	arretL := func(s int64) string { return i18n.Valeur(l, i18n.T(l, dureeArret(s))) }
	d := donneesStatut{Titre: reg.Titre, Le: t.In(loc).Format(dateHeure),
		Style: "/status.css?v=" + verStyleStatut, Script: "/status.js?v=" + verScriptStatut()}
	if reg.Titre == titreStatutDefaut {
		d.Titre = i18n.T(l, titreStatutDefaut)
	}
	// Applications choisies qui existent encore.
	existe := map[string]bool{}
	if ss, err := servicesmetier.Lire(ctx, c.db); err == nil {
		for _, s := range ss {
			existe[s.Nom] = true
		}
	}
	var noms []string
	for _, n := range reg.Applications {
		if existe[n] {
			noms = append(noms, n)
		}
	}
	// État actuel : série écrite chaque minute par le serveur (§ 50). Lue sur
	// 15 min : un redémarrage ou une mise à jour ne fait pas passer la page
	// par « État inconnu ».
	etats := map[string]int{}
	if c.lecteur != nil {
		if ech, err := c.instant(ctx, `max by (service) (last_over_time(mirador_service_etat[15m]))`, t); err == nil {
			for _, e := range ech {
				if !math.IsNaN(e.Valeur) {
					etats[e.Etiquettes.Get("service")] = int(e.Valeur)
				}
			}
		}
	}
	// Historique : alertes ApplicationEnPanne / ApplicationDegradee (gardées
	// en base bien plus longtemps que les métriques brutes).
	j0 := t.In(loc).AddDate(0, 0, -(joursStatut - 1))
	j0 = time.Date(j0.Year(), j0.Month(), j0.Day(), 0, 0, 0, 0, loc)
	d.Debut = i18n.Tf(l, "il y a %d jours", joursStatut)
	parApp := c.historiqueApplications(ctx, j0, t)
	nbPanne, nbDegrade := 0, 0
	var touchees, inconnues []string
	for _, n := range noms {
		a := appStatut{Nom: n}
		// Mesure absente ou illisible : l'alerte en cours fait foi ; sans elle,
		// on ne sait pas, et on ne dit pas « Fonctionne ».
		etat, lu := etats[n]
		if !lu {
			etat = etatParAlertes(parApp[n])
		}
		switch etat {
		case servicesmetier.Panne:
			a.Texte, a.Classe = i18n.T(l, "En panne"), "k"
			nbPanne++
			touchees = append(touchees, n)
		case servicesmetier.Degrade:
			a.Texte, a.Classe = i18n.T(l, "Perturbé"), "a"
			nbDegrade++
			touchees = append(touchees, n)
		case etatInconnu:
			a.Texte, a.Classe = i18n.T(l, "État inconnu"), "n"
			inconnues = append(inconnues, n)
		default:
			a.Texte, a.Classe = i18n.T(l, "Fonctionne"), ""
		}
		var pannes []intervalle
		for _, iv := range parApp[n] {
			if iv.panne {
				pannes = append(pannes, intervalle{iv.d, iv.f})
			}
		}
		pannes = reunir(pannes)
		total := t.Unix() - j0.Unix()
		arret := dureeDans(pannes, j0.Unix(), t.Unix())
		a.Dispo = i18n.Valeur(l, pct(100*(1-float64(arret)/float64(total)))) + " %"
		for k := 0; k < joursStatut; k++ {
			j := j0.AddDate(0, 0, k)
			jf := j.AddDate(0, 0, 1)
			if jf.After(t) {
				jf = t
			}
			jour := j.Format(jourMois)
			var titre string
			classe := ""
			for _, iv := range parApp[n] {
				if iv.d < jf.Unix() && iv.f > j.Unix() {
					if iv.panne {
						classe = "k"
					} else if classe == "" {
						classe = "a"
					}
				}
			}
			switch classe {
			case "k":
				titre = i18n.Tf(l, "%s : en panne %s", jour, arretL(dureeDans(pannes, j.Unix(), jf.Unix())))
			case "a":
				titre = i18n.Tf(l, "%s : perturbé", jour)
			default:
				titre = i18n.Tf(l, "%s : fonctionne", jour)
			}
			a.Jours = append(a.Jours, jourStatut{classe, titre})
		}
		d.Apps = append(d.Apps, a)
	}
	switch {
	case len(noms) == 0:
		d.Bandeau, d.ClasseBand = i18n.T(l, "Aucun service à afficher pour le moment."), "n"
	case len(inconnues) == len(noms):
		d.Bandeau, d.ClasseBand = i18n.T(l, "État des services inconnu pour le moment"), "n"
	case nbPanne+nbDegrade == 0 && len(inconnues) > 0:
		d.Bandeau, d.ClasseBand = i18n.Tf(l, "Aucune panne connue · état inconnu : %s", strings.Join(inconnues, ", ")), "n"
	case nbPanne+nbDegrade == 0:
		d.Bandeau, d.ClasseBand = i18n.T(l, "Tous les services fonctionnent"), ""
	case len(touchees) == 1 && nbPanne == 1:
		d.Bandeau, d.ClasseBand = i18n.Tf(l, "Un service en panne : %s", touchees[0]), "k"
	case len(touchees) == 1:
		d.Bandeau, d.ClasseBand = i18n.Tf(l, "Un service perturbé : %s", touchees[0]), "a"
	default:
		cl := "a"
		if nbPanne > 0 {
			cl = "k"
		}
		d.Bandeau, d.ClasseBand = i18n.Tf(l, "%d services touchés : %s", len(touchees), strings.Join(touchees, ", ")), cl
	}
	// Incidents : en cours, puis terminés des 14 derniers jours (10 au plus).
	type inc struct {
		incidentStatut
		debut int64
	}
	var incs []inc
	depuis := t.Add(-14 * 24 * time.Hour).Unix()
	for _, n := range noms {
		for _, iv := range parApp[n] {
			enCours := iv.f >= t.Unix()-60
			if !enCours && iv.f < depuis {
				continue
			}
			titreInc := i18n.Tf(l, "%s perturbé", n)
			if iv.panne {
				titreInc = i18n.Tf(l, "%s en panne", n)
			}
			x := inc{incidentStatut{EnCours: enCours, Titre: titreInc}, iv.d}
			deb := time.Unix(iv.d, 0).In(loc)
			if enCours {
				x.Quand = i18n.Tf(l, "depuis %s", deb.Format(dateHeure))
			} else {
				fin := time.Unix(iv.f, 0).In(loc)
				formatFin := "15:04"
				if !memeJour(deb, fin) {
					formatFin = dateHeure // finie un autre jour : sa date aussi
				}
				x.Quand = deb.Format(dateHeure) + " → " + fin.Format(formatFin) + " (" + arretL(iv.f-iv.d) + ")"
			}
			incs = append(incs, x)
		}
	}
	sort.SliceStable(incs, func(i, j int) bool {
		if incs[i].EnCours != incs[j].EnCours {
			return incs[i].EnCours
		}
		return incs[i].debut > incs[j].debut
	})
	for i, x := range incs {
		if i == 10 {
			break
		}
		d.Incidents = append(d.Incidents, x.incidentStatut)
	}
	return d
}

// --- Réglage (Réglages › Interface) ------------------------------------------

type donneesStatutReglage struct {
	ReglagesStatut
	URL          string
	Applications []string // toutes les applications
	Choisies     map[string]bool
}

func (c *Console) donneesStatutReglage(q *req) donneesStatutReglage {
	ctx := q.r.Context()
	r := lireStatut(ctx, c.db)
	d := donneesStatutReglage{ReglagesStatut: r, Choisies: map[string]bool{}}
	if r.Jeton != "" {
		d.URL = "https://" + q.r.Host + "/status/" + r.Jeton
	}
	if ss, err := servicesmetier.Lire(ctx, c.db); err == nil {
		for _, s := range ss {
			d.Applications = append(d.Applications, s.Nom)
		}
	}
	for _, a := range r.Applications {
		d.Choisies[a] = true
	}
	return d
}

func (c *Console) postStatut(q *req) {
	ctx := q.r.Context()
	f := champs{q}
	r, err := lireStatutSur(ctx, c.db)
	if err != nil {
		c.retour(q, "/settings/status-page", err, "")
		return
	}
	switch f.texte("action") {
	case "jeton":
		r.Jeton = nouveauJetonStatut()
	case "enregistrer":
		r.Actif = f.coche("actif")
		r.Titre = strings.TrimSpace(f.texte("titre"))
		r.Applications = nil
		existe := map[string]bool{}
		if ss, err := servicesmetier.Lire(ctx, c.db); err == nil {
			for _, s := range ss {
				existe[s.Nom] = true
			}
		}
		for _, a := range q.r.PostForm["applications"] {
			if existe[a] {
				r.Applications = append(r.Applications, a)
			}
		}
		if r.Jeton == "" {
			r.Jeton = nouveauJetonStatut()
		}
	default:
		c.retour(q, "/settings/status-page", errors.New("action inconnue"), "")
		return
	}
	// Revue du 28/11 : publier la page (l'activer, la garder active en
	// changeant son contenu) ou changer son adresse demande le code 2FA, ou
	// le mode administration. La désactiver n'en demande pas.
	if f.texte("action") == "jeton" || r.Actif {
		if err := c.verifierCode(q); err != nil {
			c.retour(q, "/settings/status-page", err, "")
			return
		}
	}
	if r.Titre == "" {
		r.Titre = titreStatutDefaut
	}
	if len([]rune(r.Titre)) > 80 || strings.ContainsAny(r.Titre, "\r\n<>") {
		c.retour(q, "/settings/status-page", errors.New("titre : 80 caractères au plus, sans < >"), "")
		return
	}
	detail, ok := "", "page de statut enregistrée"
	if f.texte("action") == "jeton" {
		detail, ok = "nouvelle adresse", "nouvelle adresse : l'ancienne ne marche plus"
	}
	c.retour(q, "/settings/status-page", c.appliquer(ctx, c.changerStatut(ctx, q, r, detail)), ok)
}

// ecrireStatut : réglages déjà vérifiés, code 2FA aussi. detail : texte de
// l'audit, vide : ce qui est publié.
func (c *Console) changerStatut(ctx context.Context, q *req, r ReglagesStatut, detail string) reglageChange {
	if detail == "" {
		detail = fmt.Sprintf("actif=%v applications=%s", r.Actif, strings.Join(r.Applications, ","))
	}
	brut, _ := json.Marshal(r)
	return reglageChange{ecrire: func(tx *sql.Tx) error {
		return errors.Join(ecrireReglage(ctx, tx, cleStatut, string(brut), q.qui(), q.t),
			Auditer(ctx, tx, q.qui(), "page_statut", "", "", detail, q.ip.String(), q.t))
	}}
}
