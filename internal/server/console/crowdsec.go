// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/server/crowdsec"
)

// Page « CrowdSec » (SPEC § 504), à la place de crowdsec-web-ui. Rien n'est
// demandé à CrowdSec à l'affichage : ce qui a été lu dans la dernière minute.
// Seuls bannir, débannir et l'essai du réglage lui parlent.

const (
	cheminCrowdsec = "/crowdsec"
	parPageCS      = 50
	maxCSVCS       = 20_000
	maxDebannir    = 100
	maxBannir      = 20
	maxEffacer     = 100
)

var ongletsCrowdsec = []ongletCyber{{"", "Vue d'ensemble"}, {"bannissements", "Bannissements"}, {"alertes", "Alertes"}, {"listes", "Listes blanches"}, {"mesures", "Mesures"}, {"reglages", "Réglages"}}

type periodeCS struct {
	Cle, Nom string
	Duree    time.Duration
	N        int // barres du graphique
}

var periodesCrowdsec = []periodeCS{{"24h", "24 h", 24 * time.Hour, 48}, {"7j", "7 jours", 7 * unJour, 56}, {"30j", "30 jours", 30 * unJour, 60}, {"90j", "90 jours", 90 * unJour, 90}}

// dureesBan : durées proposées.
var dureesBan = []struct {
	Cle, Nom string
	D        time.Duration
}{{"4h", "4 heures", 4 * time.Hour}, {"1j", "1 jour", unJour}, {"7j", "7 jours", 7 * unJour}, {"30j", "30 jours", 30 * unJour}, {"90j", "90 jours", 90 * unJour}, {"1a", "1 an", crowdsec.DureeMax}}

// mesureCS : une mesure à prendre contre une adresse.
type mesureCS struct{ Cle, Nom, Fait string }

var mesuresCS = []mesureCS{{"ban", "Bannir", "bannie"}, {"captcha", "Demander un captcha", "soumise à un captcha"}}

// choixBan : ce que proposent les formulaires de bannissement.
type choixBan struct {
	Durees   any
	Mesures  []mesureCS
	Serveurs []choixCS // un seul CrowdSec : vide
}

func (c *Console) choixBannir(pris int64) choixBan {
	x := choixBan{Durees: dureesBan, Mesures: mesuresCS}
	if l := c.opt.Crowdsec.Etats(); len(l) > 1 {
		for _, e := range l {
			x.Serveurs = append(x.Serveurs, choixCS{Nom: e.Titre(), Lien: strconv.FormatInt(e.ID, 10), Pris: e.ID == pris})
		}
	}
	return x
}

// dureeEcrite : « 12h », « 3 jours », « 2 semaines », « 90 min »…
func dureeEcrite(s string) (time.Duration, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	i := strings.IndexFunc(s, func(r rune) bool { return r < '0' || r > '9' })
	if i > 0 && i <= 6 {
		n, _ := strconv.Atoi(s[:i])
		unites := map[string]time.Duration{"m": time.Minute, "min": time.Minute, "minute": time.Minute, "h": time.Hour, "heure": time.Hour, "hour": time.Hour,
			"j": unJour, "d": unJour, "jour": unJour, "day": unJour, "sem": 7 * unJour, "w": 7 * unJour, "semaine": 7 * unJour, "week": 7 * unJour, "mois": 30 * unJour, "month": 30 * unJour,
			"an": crowdsec.DureeMax, "y": crowdsec.DureeMax, "year": crowdsec.DureeMax}
		u := strings.TrimSpace(s[i:])
		x, ok := unites[u]
		if !ok {
			x, ok = unites[strings.TrimSuffix(u, "s")]
		}
		if ok && n > 0 && time.Duration(n) <= crowdsec.DureeMax/x { // avant de multiplier : 585 ans débordait
			return time.Duration(n) * x, nil
		}
	}
	return 0, errors.New("durée : un nombre et une unité, d'une minute à un an (12h, 3j, 2 semaines)")
}

// finsBan : bannissements qui se terminent bientôt.
type finBan struct {
	Cle, Nom string
	D        time.Duration
}

var finsBan = []finBan{{"1h", "dans l'heure", time.Hour}, {"24h", "dans les 24 h", unJour}, {"7j", "dans les 7 jours", 7 * unJour}}

// originesCS : qui a banni.
var originesCS = map[string]string{"crowdsec": "un scénario", "cscli": "à la main", "console": "console en ligne", "cscli-import": "liste importée", "remediation_sync": "console en ligne"}

type barreCS struct {
	crowdsec.Rang
	Texte string // nom lisible
	Pct   int
	Lien  string
}

type classementCS struct {
	Titre, Genre string
	Lignes       []barreCS
}

// groupeCS : une adresse et toutes ses alertes.
type groupeCS struct {
	crowdsec.Groupe
	Plus   int    // scénarios pas montrés
	Lien   string // ses alertes
	PageIP bool
	Actif  bool // bannie en ce moment
	Mesure string
}

type banCS struct {
	crowdsec.Decision
	Parti   string // nom de l'origine
	Lien    string
	PageIP  bool
	EnCours bool
	Reste   int    // part de la durée encore à courir, en %
	Serveur string // s'il y en a plusieurs
}

type alerteCS struct {
	crowdsec.Alerte
	PageIP  bool
	Actif   bool   // encore bannie
	BanSous string // ce qui est banni : elle-même, ou une plage autour
	Mesure  string // si ce n'est pas un bannissement : « captcha »
	Serveur string // s'il y en a plusieurs
}

type donneesCrowdsec struct {
	E       crowdsec.Etat
	Pret    bool // réglé et allumé
	Eteinte bool
	Vue     string
	Onglets []ongletCyber
	Lu      int64
	Bannir  choixBan
	// Plusieurs CrowdSec
	Etats    []etatCS
	Serveur  int64 // choisi ; 0 : tous
	Serveurs []choixCS
	// Vue d'ensemble
	P                         periodeCS
	Periodes                  []periodeCS
	NbBannis, NbAlertes, NbIP int
	NbBannies                 int
	Ecarts                    [3]string // alertes, adresses, part bannie : avec la période d'avant
	Part                      int       // alertes suivies d'un bannissement, en %
	Monde                     *carteTWVue
	NbPays                    int
	Pic                       string
	Constats                  []constatCS
	Dessin                    histogramme
	Classements               []classementCS
	// Listes
	F          crowdsec.Filtre
	Texte      string // recherche écrite
	ErrTexte   string
	Recherches []raccourciLogs
	Requete    string // adresse de la recherche affichée
	Total      int
	Page       int
	Pages      int
	Prec       string
	Suiv       string
	CSV        string
	Filtres    []choixCS // choisis : un clic les retire
	Bans       []banCS
	Origine    string
	Origines   []choixCS
	Alertes    []alerteCS
	Groupes    []groupeCS // alertes rangées par adresse
	ParIP      bool
	LienUne    string // les deux façons de ranger
	LienIP     string
	JSON       string
	FinDans    string
	Fins       []choixCS
	Ici        string // adresse de cette page, pour y revenir
	Une        *alerteCS
	Suite      []evenementCS
	Hub        string // fiche du scénario
	Unes       []banCS
	ABannir    string // adresse déjà écrite dans le formulaire
	Mes        *vueMesuresCS
	Forms      []formCS
	Ajout      *formCS
}

// etatCS : un CrowdSec, dans la vue d'ensemble.
type etatCS struct {
	crowdsec.Etat
	Lu              int64
	Bannis, Alertes int
	Lien            string
}

// Vers : une partie de la page, en gardant le CrowdSec choisi.
func (d donneesCrowdsec) Vers(vue string) string {
	v := url.Values{}
	if vue != "" {
		v.Set("vue", vue)
	}
	return d.lien(v)
}

func (d *donneesCrowdsec) lien(v url.Values) string {
	if d.Serveur > 0 {
		v.Set("serveur", strconv.FormatInt(d.Serveur, 10))
	}
	return lienCS(v)
}

type choixCS struct {
	Nom  string
	N    int
	Lien string
	Pris bool
}

func (c *Console) crowdsecActif() bool { return c.opt.Crowdsec != nil && c.opt.Crowdsec.Regle() }

func periodeCrowdsec(cle, defaut string) periodeCS {
	for _, k := range []string{cle, defaut} {
		for _, p := range periodesCrowdsec {
			if p.Cle == k {
				return p
			}
		}
	}
	return periodesCrowdsec[0]
}

// adressePubliqueCS : la page « Adresse IP » sait montrer cette adresse.
func adressePubliqueCS(s string) bool {
	a, err := netip.ParseAddr(s)
	return err == nil && !a.IsPrivate() && !a.IsLoopback()
}

func lienCS(v url.Values) string { return avecValeurs(cheminCrowdsec, v) }

func (c *Console) baseCrowdsec(q *req) (d donneesCrowdsec, ok bool) {
	s := c.opt.Crowdsec
	if s == nil {
		c.fonctionAbsente(q, "crowdsec")
		return d, false
	}
	d = donneesCrowdsec{E: s.Etat(), Pret: s.Regle(), Eteinte: s.Configure() && s.Eteint()}
	l := s.Etats()
	d.Serveur, _ = strconv.ParseInt(q.r.URL.Query().Get("serveur"), 10, 64)
	if i := slices.IndexFunc(l, func(e crowdsec.Etat) bool { return e.ID == d.Serveur }); i < 0 || len(l) == 1 {
		d.Serveur = 0
	} else {
		d.E = l[i]
	}
	mesures := false
	for _, e := range l {
		x := etatCS{Etat: e, Lien: lienCS(url.Values{"serveur": {strconv.FormatInt(e.ID, 10)}})}
		if !e.Le.IsZero() {
			x.Lu = e.Le.Unix()
		}
		d.Etats, mesures = append(d.Etats, x), mesures || len(e.Mesures) > 0
	}
	if len(l) > 1 {
		v := maps.Clone(q.r.URL.Query())
		v.Del("page")
		choix := func(nom, cle string) {
			if v.Del("serveur"); cle != "" {
				v.Set("serveur", cle)
			}
			d.Serveurs = append(d.Serveurs, choixCS{Nom: nom, Lien: lienCS(v), Pris: cle == strconv.FormatInt(d.Serveur, 10) || cle == "" && d.Serveur == 0})
		}
		choix(q.T("Tous"), "")
		for _, e := range l {
			choix(e.Titre(), strconv.FormatInt(e.ID, 10))
		}
	}
	d.Bannir = c.choixBannir(d.Serveur)
	for _, o := range ongletsCrowdsec {
		if o.Cle != "mesures" || mesures {
			d.Onglets = append(d.Onglets, o)
		}
	}
	if !d.E.Le.IsZero() {
		d.Lu = d.E.Le.Unix()
	}
	return d, true
}

func (c *Console) pageCrowdsec(q *req) {
	d, ok := c.baseCrowdsec(q)
	if !ok {
		return
	}
	v := q.r.URL.Query()
	d.Vue = v.Get("vue")
	if !d.Pret || !slices.ContainsFunc(d.Onglets, func(o ongletCyber) bool { return o.Cle == d.Vue }) {
		d.Vue = ""
	}
	var err error
	switch {
	case !d.Pret:
		d.Vue = "reglages"
	case d.Vue == "":
		err = c.vueCrowdsec(q, &d)
	case d.Vue == "bannissements":
		c.bansCrowdsec(q, &d)
	case d.Vue == "alertes":
		err = c.alertesCrowdsec(q, &d)
	case d.Vue == "mesures":
		d.Mes = c.mesuresCrowdsec(d.Serveur, len(d.Etats) > 1)
	}
	if err == nil && d.Vue == "reglages" {
		err = c.formsCrowdsec(q, &d)
	}
	if err != nil {
		c.erreurCrowdsec(q, err)
		return
	}
	c.rendre(q, "crowdsec", "CrowdSec", "crowdsec", d)
}

func (c *Console) erreurCrowdsec(q *req, err error) {
	c.journal.Error("crowdsec", "erreur", err)
	http.Error(q.w, q.T("Erreur interne : voir les logs du serveur."), http.StatusInternalServerError)
}

// decouper : la page demandée d'une liste de n lignes.
func (d *donneesCrowdsec) decouper(v url.Values, n int) (debut, fin int) {
	d.Total, d.Pages = n, max(1, (n+parPageCS-1)/parPageCS)
	p, _ := strconv.Atoi(v.Get("page"))
	d.Page = min(max(p, 1), d.Pages)
	lien := func(p int) string {
		w := url.Values{}
		for k, x := range v {
			if k != "page" && k != "bannir" {
				w[k] = x
			}
		}
		if p > 1 {
			w.Set("page", strconv.Itoa(p))
		}
		return lienCS(w)
	}
	if d.Page > 1 {
		d.Prec = lien(d.Page - 1)
	}
	if d.Page < d.Pages {
		d.Suiv = lien(d.Page + 1)
	}
	debut = (d.Page - 1) * parPageCS
	return debut, min(n, debut+parPageCS)
}

// nomServeurCS : vide s'il n'y a qu'un CrowdSec, le dire n'apprend rien.
func (c *Console) nomServeurCS(id int64) string {
	l := c.opt.Crowdsec.Etats()
	if i := slices.IndexFunc(l, func(e crowdsec.Etat) bool { return e.ID == id }); i >= 0 && len(l) > 1 {
		return l[i].Titre()
	}
	return ""
}

func (c *Console) vueBan(x crowdsec.Decision) banCS {
	t := c.maintenant().Unix()
	return banCS{Serveur: c.nomServeurCS(x.Serveur()), EnCours: x.Fin > t, Reste: max(1, pctDe(x.Fin-t, x.Fin-x.Debut)), Decision: x, Parti: cmp.Or(originesCS[x.Origine], x.Origine), PageIP: adressePubliqueCS(x.Valeur), Lien: cheminCrowdsec + "/alert/" + strconv.FormatInt(x.Alerte, 10)}
}

// bansChoisis : bannissements en cours, avec les filtres de la page.
func (c *Console) bansChoisis(q *req, d *donneesCrowdsec) (l []crowdsec.Decision, par map[string]int) {
	v := q.r.URL.Query()
	c.chercherCrowdsec(q, d, crowdsec.DansBans)
	d.Origine = v.Get("origine")
	par = map[string]int{}
	avant := int64(math.MaxInt64)
	if i := slices.IndexFunc(finsBan, func(x finBan) bool { return x.Cle == v.Get("fin") }); i >= 0 {
		d.FinDans, avant = finsBan[i].Cle, q.t.Add(finsBan[i].D).Unix()
	}
	for _, x := range c.opt.Crowdsec.Actives(q.t) {
		if x.Fin > avant || d.ErrTexte != "" || d.Serveur > 0 && x.Serveur() != d.Serveur || !d.F.Requete.Garde(&x) {
			continue
		}
		par[x.Origine]++
		if d.Origine == "" || d.Origine == x.Origine {
			l = append(l, x)
		}
	}
	if d.FinDans != "" { // la fin la plus proche d'abord
		slices.SortStableFunc(l, func(a, b crowdsec.Decision) int { return cmp.Compare(a.Fin, b.Fin) })
	}
	return l, par
}

func (c *Console) bansCrowdsec(q *req, d *donneesCrowdsec) {
	v := q.r.URL.Query()
	if a, err := netip.ParseAddr(strings.TrimSpace(v.Get("bannir"))); err == nil {
		d.ABannir = a.Unmap().WithZone("").String()
	}
	l, par := c.bansChoisis(q, d)
	w := url.Values{"vue": {"bannissements"}}
	if d.Texte != "" {
		w.Set("q", d.Texte)
	}
	if d.FinDans != "" {
		w.Set("fin", d.FinDans)
	}
	if len(par) > 1 || d.Origine != "" {
		tous := 0
		for _, n := range par {
			tous += n
		}
		d.Origines = []choixCS{{Nom: "tous", N: tous, Lien: d.lien(w), Pris: d.Origine == ""}}
		cles := make([]string, 0, len(par))
		for o := range par {
			cles = append(cles, o)
		}
		slices.Sort(cles)
		for _, o := range cles {
			w.Set("origine", o)
			d.Origines = append(d.Origines, choixCS{cmp.Or(originesCS[o], o), par[o], d.lien(w), d.Origine == o})
		}
	}
	for _, x := range finsBan {
		d.Fins = append(d.Fins, choixCS{Nom: x.Nom, Lien: x.Cle, Pris: x.Cle == d.FinDans})
	}
	d.CSV, d.JSON = avecValeurs("/crowdsec.csv", v), avecValeurs("/crowdsec.json", v)
	debut, fin := d.decouper(v, len(l))
	v.Del("bannir")
	d.Ici = lienCS(v) // retour après « Débannir » : mêmes filtres, même page
	for _, x := range l[debut:fin] {
		d.Bans = append(d.Bans, c.vueBan(x))
	}
}

// filtreCrowdsec : filtres des alertes dans l'adresse de la page.
func (c *Console) filtreCrowdsec(q *req, d *donneesCrowdsec) {
	v := q.r.URL.Query()
	lire := func(k string) string { return raccourcirTexte(strings.TrimSpace(v.Get(k)), 120) }
	d.P, d.Periodes = periodeCrowdsec(v.Get("periode"), "7j"), periodesCrowdsec
	d.F = crowdsec.Filtre{Debut: q.t.Add(-d.P.Duree).Unix(), Serveur: d.Serveur, Valeur: lire("ip"), Scenario: lire("scenario"), Machine: lire("machine"), Pays: lire("pays"), Reseau: lire("reseau"), Cible: lire("cible"), Revenues: v.Get("revenues") == "1", Simulees: v.Get("simulees") == "1"}
	if x := v.Get("bannies"); x == "oui" || x == "non" {
		d.F.Bannies = x
	}
	c.chercherCrowdsec(q, d, crowdsec.DansAlertes)
}

// enCoursCS : bannie en ce moment ; mesure : dite si c'est autre chose ; par :
// l'adresse ou la plage bannie, à débannir.
func (c *Console) enCoursCS(ip string, t time.Time) (oui bool, mesure, par string) {
	d := c.opt.Crowdsec.Active(ip, t)
	if d == nil {
		return false, "", ""
	}
	if d.Genre != "ban" {
		mesure = d.Genre
	}
	return true, mesure, d.Valeur
}

func (c *Console) vueAlerteCS(a crowdsec.Alerte, t time.Time) alerteCS {
	x := alerteCS{Alerte: a, PageIP: adressePubliqueCS(a.Valeur), Serveur: c.nomServeurCS(a.Serveur())}
	x.Actif, x.Mesure, x.BanSous = c.enCoursCS(a.Valeur, t)
	return x
}

func (c *Console) alertesCrowdsec(q *req, d *donneesCrowdsec) error {
	v := q.r.URL.Query()
	c.filtreCrowdsec(q, d)
	if d.ErrTexte != "" {
		d.decouper(v, 0)
		return nil
	}
	n, nbIP, _, err := c.opt.Crowdsec.Total(q.r.Context(), d.F)
	if err != nil {
		return err
	}
	d.NbIP = nbIP
	revenues := ""
	if d.F.Revenues {
		revenues = q.T("après un bannissement")
	}
	for _, x := range [][2]string{{"ip", d.F.Valeur}, {"scenario", d.F.Scenario}, {"machine", d.F.Machine}, {"pays", d.F.Pays}, {"reseau", d.F.Reseau}, {"cible", d.F.Cible}, {"revenues", revenues}} {
		if x[1] == "" {
			continue
		}
		w := url.Values{}
		for k, y := range v {
			if k != x[0] && k != "page" {
				w[k] = y
			}
		}
		nom := x[1]
		switch x[0] {
		case "pays":
			nom = libFlux(q.l, nomPaysOuCode(nom))
		case "scenario":
			nom = q.T(scenarioCS(nom))
		}
		d.Filtres = append(d.Filtres, choixCS{Nom: nom, Lien: lienCS(w)})
	}
	d.CSV, d.JSON = avecValeurs("/crowdsec.csv", v), avecValeurs("/crowdsec.json", v)
	d.ParIP = v.Get("ranger") == "adresse"
	w := url.Values{}
	for k, y := range v {
		if k != "ranger" && k != "page" {
			w[k] = y
		}
	}
	d.LienUne = lienCS(w)
	w.Set("ranger", "adresse")
	d.LienIP = lienCS(w)
	if d.ParIP {
		debut, _ := d.decouper(v, nbIP)
		d.Ici = lienCS(v)
		d.Groupes, err = c.groupesCS(q, d, d.F, debut, parPageCS)
		return err
	}
	debut, _ := d.decouper(v, n)
	d.Ici = lienCS(v)
	l, err := c.opt.Crowdsec.Alertes(q.r.Context(), d.F, debut, parPageCS)
	for _, a := range l {
		d.Alertes = append(d.Alertes, c.vueAlerteCS(a, q.t))
	}
	return err
}

// pageAlerteCrowdsec : GET /crowdsec/alert/{id}.
func (c *Console) pageAlerteCrowdsec(q *req) {
	d, ok := c.baseCrowdsec(q)
	if !ok {
		return
	}
	id, _ := strconv.ParseInt(q.r.PathValue("id"), 10, 64)
	var a *crowdsec.Alerte
	if d.Pret {
		var err error
		if a, err = c.opt.Crowdsec.Une(q.r.Context(), id); err != nil {
			c.erreurCrowdsec(q, err)
			return
		}
	}
	if a == nil {
		c.introuvable(q, "Alerte introuvable", "crowdsec", "Cette alerte CrowdSec n'est plus gardée par Mirador, ou l'adresse est fausse.",
			lienAide{cheminCrowdsec + "?vue=alertes", "Alertes CrowdSec"})
		return
	}
	d.Vue = "alertes"
	x := c.vueAlerteCS(*a, q.t)
	d.Une = &x
	d.Suite, d.Hub = suiteCS(a.Detail.Evenements), ficheScenario(a.Scenario)
	for _, y := range a.Decisions[:min(len(a.Decisions), 200)] {
		d.Unes = append(d.Unes, c.vueBan(y))
	}
	c.rendre(q, "crowdsec-alerte", "Alerte CrowdSec", "crowdsec", d)
}

// csvCrowdsec : GET /crowdsec.csv ou .json, la liste affichée avec ses filtres.
func (c *Console) csvCrowdsec(q *req) {
	d, ok := c.baseCrowdsec(q)
	if !ok {
		return
	}
	if !d.Pret {
		c.fonctionAbsente(q, "crowdsec")
		return
	}
	var lignes [][]string // la première : les noms des champs du JSON
	var titres []string   // ceux du CSV, traduits
	enJSON := strings.HasSuffix(q.r.URL.Path, ".json")
	vrai := func(b bool) string {
		if enJSON {
			return strconv.FormatBool(b)
		}
		return ouiNon(q, b)
	}
	sur := func(s string) string { // « =1+1 » : protégé pour un tableur seulement
		if enJSON {
			return s
		}
		return csvSur(s)
	}
	nom, noms := "alertes", c.nomsCrowdsec()
	quand := func(s int64) string { return time.Unix(s, 0).In(fuseau.Load()).Format("2006-01-02 15:04:05") }
	if q.r.URL.Query().Get("vue") == "bannissements" {
		nom = "bannissements"
		l, _ := c.bansChoisis(q, &d)
		if d.ErrTexte != "" {
			http.Error(q.w, q.T(d.ErrTexte), http.StatusBadRequest)
			return
		}
		titres = []string{"Début", "Fin", "Genre", "Portée", "Adresse", "Pays", "Hébergeur", "Origine", "Scénario", "Machine", "CrowdSec"}
		lignes = append(lignes, []string{"debut", "fin", "genre", "portee", "adresse", "pays", "hebergeur", "origine", "scenario", "machine", "crowdsec"})
		for _, x := range l {
			lignes = append(lignes, []string{quand(x.Debut), quand(x.Fin), sur(x.Genre), sur(x.Portee), sur(x.Valeur), x.Pays, sur(x.Reseau), sur(x.Origine), sur(x.Scenario), sur(x.Machine), sur(noms[x.Serveur()])})
		}
	} else {
		c.filtreCrowdsec(q, &d)
		if d.ErrTexte != "" {
			http.Error(q.w, q.T(d.ErrTexte), http.StatusBadRequest)
			return
		}
		l, err := c.opt.Crowdsec.Alertes(q.r.Context(), d.F, 0, maxCSVCS)
		if err != nil {
			c.erreurCrowdsec(q, err)
			return
		}
		titres = []string{"Date", "Scénario", "Adresse", "Pays", "Hébergeur", "Machine", "Cible", "Événements", "Bannie", "Simulée", "Message", "CrowdSec"}
		lignes = append(lignes, []string{"date", "scenario", "adresse", "pays", "hebergeur", "machine", "cible", "evenements", "bannie", "simulee", "message", "crowdsec"})
		for _, x := range l {
			lignes = append(lignes, []string{quand(x.T), sur(x.Scenario), sur(x.Valeur), x.Pays, sur(x.Reseau), sur(x.Machine), sur(x.Cible), strconv.Itoa(x.N), vrai(x.Bannie), vrai(x.Simulee), sur(x.Message), sur(noms[x.Serveur()])})
		}
	}
	q.w.Header().Set("Cache-Control", "no-store")
	if enJSON {
		l := make([]map[string]string, 0, len(lignes))
		for _, x := range lignes[1:] {
			o := make(map[string]string, len(x))
			for i, cle := range lignes[0] {
				o[cle] = x[i]
			}
			l = append(l, o)
		}
		q.w.Header().Set("Content-Type", "application/json; charset=utf-8")
		q.w.Header().Set("Content-Disposition", `attachment; filename="mirador-crowdsec-`+nom+`.json"`)
		_ = json.NewEncoder(q.w).Encode(l)
		return
	}
	_ = csvTableur(q, "mirador-crowdsec-"+nom+".csv", titres...).WriteAll(lignes[1:])
}

// --- Actions -----------------------------------------------------------------------------

// postCrowdsec : POST /crowdsec.
func (c *Console) postCrowdsec(q *req) {
	s := c.opt.Crowdsec
	if s == nil {
		c.fonctionAbsente(q, "crowdsec")
		return
	}
	f := champs{q}
	reglages := cheminCrowdsec + "?vue=reglages"
	vers := cheminCrowdsec + "?vue=bannissements"
	// Retour à la page d'où l'on vient, jamais ailleurs.
	if x := f.texte("retour"); (strings.HasPrefix(x, "/address?") || strings.HasPrefix(x, cheminCrowdsec+"/alert/") || strings.HasPrefix(x, cheminCrowdsec+"?")) && !strings.ContainsAny(x, "\\\r\n") {
		vers = x
	}
	switch f.texte("action") {
	case "relire":
		s.Demander()
		c.retour(q, cheminCrowdsec, nil, "lecture demandée : résultat dans quelques secondes")
	case "enregistrer":
		n, err := c.reglerCrowdsec(q, f)
		if err == nil {
			reglages = cheminCrowdsec
		}
		c.retour(q, reglages, err, accorderTexteL(q.l, q.Tf("CrowdSec enregistré : %d alerte(s) depuis hier", n)))
	case "desactiver":
		c.retour(q, cheminCrowdsec, c.basculerCrowdsec(q, false), texteService(false))
	case "activer":
		c.retour(q, cheminCrowdsec, c.basculerCrowdsec(q, true), texteService(true))
	case "retirer":
		c.retour(q, reglages, c.retirerCrowdsec(q, f), "ce CrowdSec n'est plus suivi : mot de passe et alertes supprimés de Mirador")
	case "recherche", "recherche-supprimer":
		vers, fait, err := c.rechercheCrowdsec(q, f)
		c.retour(q, vers, err, fait)
	case "effacer":
		n, err := c.effacerCrowdsec(q)
		if err == nil && strings.HasPrefix(vers, cheminCrowdsec+"/alert/") { // elle n'existe plus
			vers = cheminCrowdsec + "?vue=alertes"
		}
		c.retour(q, vers, err, accorderTexteL(q.l, q.Tf("%d alerte(s) supprimée(s) de CrowdSec et de Mirador", n)))
	case "bannir":
		n, err := c.bannirCrowdsec(q, f)
		fait := "adresse bannie : CrowdSec la donne à vos machines dans la minute"
		if n > 1 {
			fait = q.Tf("%d adresses bannies : CrowdSec les donne à vos machines dans la minute", n)
		}
		if f.texte("mesure") == "captcha" {
			fait = accorderTexteL(q.l, q.Tf("captcha demandé pour %d adresse(s) : vos machines suivent dans la minute", n))
		}
		c.retour(q, vers, err, fait)
	case "debannir":
		n, err := c.debannirCrowdsec(q)
		c.retour(q, vers, err, accorderTexteL(q.l, q.Tf("%d bannissement(s) retiré(s) : vos machines suivent dans la minute", n)))
	default:
		c.retour(q, cheminCrowdsec, errors.New("action inconnue"), "")
	}
}

// cibleBan : une adresse, un /24 ou un /64, jamais à protéger. Les mêmes
// règles que la liste de blocage de mirador.
func (c *Console) cibleBan(q *req, texte string) (netip.Prefix, error) {
	garde, err := c.jamaisBloquees(q.r.Context(), c.lireBlocage(q.r.Context()), q.t)
	if err != nil {
		return netip.Prefix{}, err
	}
	texte = strings.TrimSpace(texte)
	if !strings.Contains(texte, "/") {
		a, err := verifierAjout(q, garde, texte)
		if err != nil {
			return netip.Prefix{}, err
		}
		return netip.PrefixFrom(a, a.BitLen()), c.refuserUtilisateurs(q, []string{a.String()})
	}
	p, err := lirePlage(texte)
	if err != nil {
		return p, err
	}
	if p.Contains(q.ip.Unmap()) || garde.touche(p) {
		return p, errors.New("plage qui contient une adresse protégée, ou la vôtre : jamais bloquée")
	}
	return p, c.refuserUtilisateurs(q, []string{p.Addr().String()})
}

func (c *Console) bannirCrowdsec(q *req, f champs) (n int, err error) {
	var m crowdsec.Mesure
	dit := ""
	if x := f.texte("duree_libre"); x != "" && f.texte("duree") == "libre" {
		if m.Duree, err = dureeEcrite(x); err != nil {
			return 0, err
		}
		dit = x
	}
	for _, x := range dureesBan {
		if x.Cle == f.texte("duree") {
			m.Duree, dit = x.D, x.Nom
		}
	}
	if m.Duree == 0 {
		return 0, errors.New("durée inconnue")
	}
	m.Genre = cmp.Or(f.texte("mesure"), "ban")
	if !slices.Contains(crowdsec.Genres, m.Genre) {
		return 0, errors.New("mesure inconnue")
	}
	if m.Genre != "ban" {
		dit = m.Genre + " · " + dit
	}
	var serveur int64 // 0 : tous
	if x := f.texte("serveur"); x != "" {
		if serveur, _ = strconv.ParseInt(x, 10, 64); c.nomsCrowdsec()[serveur] == "" {
			return 0, errors.New("CrowdSec inconnu") //nolint:staticcheck // nom propre
		}
		dit += " · " + c.nomsCrowdsec()[serveur]
	}
	raison := cmp.Or(f.texte("raison"), map[bool]string{true: "bannie à la main", false: "captcha demandé à la main"}[m.Genre == "ban"])
	if len([]rune(raison)) > 80 || strings.ContainsFunc(raison, func(r rune) bool { return r < ' ' }) {
		return 0, errors.New("raison : 80 caractères au plus")
	}
	if err := c.verifierCode(q); err != nil {
		return 0, err
	}
	// Tout est vérifié avant le premier bannissement.
	var cibles []netip.Prefix
	for _, x := range slices.Compact(slices.Sorted(slices.Values(q.r.PostForm["ip"]))) {
		if len(cibles) == maxBannir {
			return 0, errors.New("vingt adresses au plus à la fois")
		}
		p, err := c.cibleBan(q, x)
		if err != nil {
			if len(q.r.PostForm["ip"]) > 1 {
				err = fmt.Errorf("%s : %w", raccourcirTexte(x, 50), err)
			}
			return 0, err
		}
		cibles = append(cibles, p)
	}
	if len(cibles) == 0 {
		return 0, errors.New("rien de coché")
	}
	ctx, fin := context.WithTimeout(q.r.Context(), 45*time.Second)
	defer fin()
	m.Raison = raison
	defer func() {
		if n > 0 {
			c.fermerBloquees(context.WithoutCancel(ctx), q.t)
		}
	}()
	for _, p := range cibles {
		m.Cible = p
		valeur := strings.TrimSuffix(strings.TrimSuffix(p.String(), "/32"), "/128")
		err = c.opt.Crowdsec.Bannir(ctx, serveur, m, q.t)
		apres := "fait"
		if err != nil {
			apres = err.Error()
		}
		if err = errors.Join(err, Auditer(context.WithoutCancel(ctx), c.db, q.qui(), "crowdsec_bannir", valeur+" · "+dit+" · "+raison, "", apres, q.ip.String(), q.t)); err != nil {
			if n > 0 {
				err = fmt.Errorf("%d bannie(s), puis %s : %w", n, valeur, err)
			}
			return n, err
		}
		n++
	}
	return n, nil
}

func (c *Console) debannirCrowdsec(q *req) (n int, err error) {
	cibles := slices.Compact(slices.Sorted(slices.Values(q.r.PostForm["cible"])))
	if len(cibles) == 0 {
		return 0, errors.New("rien de coché")
	}
	if len(cibles) > maxDebannir {
		return 0, errors.New("cent adresses au plus à la fois")
	}
	for _, x := range cibles {
		if x == "" || len(x) > 200 {
			return 0, errors.New("adresse illisible")
		}
	}
	if err := c.verifierCode(q); err != nil {
		return 0, err
	}
	ctx, fin := context.WithTimeout(q.r.Context(), 45*time.Second)
	defer fin()
	var faites []string
	for _, x := range cibles {
		var k int
		if k, err = c.opt.Crowdsec.Debannir(ctx, x); err != nil {
			break
		}
		n, faites = n+k, append(faites, x)
	}
	apres := "fait"
	if err != nil { // une partie a pu être faite
		apres = err.Error()
		faites = cibles
	}
	if err == nil && n == 0 {
		return 0, errors.New("rien à débannir : aucun bannissement en cours pour exactement cette adresse ou cette plage")
	}
	return n, errors.Join(err, Auditer(context.WithoutCancel(ctx), c.db, q.qui(), "crowdsec_debannir", ciblesAudit(faites), "", apres, q.ip.String(), q.t))
}

// changerCrowdsec : interrupteur de CrowdSec.
func (c *Console) changerCrowdsec(q *req, oui bool) []reglageChange {
	s := c.opt.Crowdsec
	if oui != s.Eteint() {
		return nil // déjà fait
	}
	val, action := "1", "crowdsec_eteint"
	if oui {
		val, action = "", "crowdsec_allume"
	}
	ctx := context.WithoutCancel(q.r.Context())
	return []reglageChange{{
		ecrire: func(tx *sql.Tx) error {
			return ecrireReglageAuditTx(ctx, tx, crowdsec.CleEteint, val, q.qui(), action, "", q.t)
		},
		suite: func() error {
			if err := s.Synchroniser(ctx); err != nil {
				return err
			}
			s.Demander()
			return nil
		}}}
}

// basculerCrowdsec : interrupteur de l'onglet Réglages.
func (c *Console) basculerCrowdsec(q *req, oui bool) error {
	return c.appliquer(context.WithoutCancel(q.r.Context()), c.changerCrowdsec(q, oui)...)
}

// cartesCrowdsec : page Intégrations.
func (c *Console) cartesCrowdsec(q *req) []carteIntegration {
	s := c.opt.Crowdsec
	if s == nil {
		return nil
	}
	k := carteIntegration{Cle: "crowdsec", Nom: "CrowdSec", Icone: "mur", Teinte: "gris", Lien: cheminCrowdsec, Couverte: true,
		Detail: q.T("alertes et bannissements, bannir et débannir")}
	if !s.Regle() {
		return []carteIntegration{carteEteinte(q, k, s.Configure() && s.Eteint(), cheminCrowdsec+"?vue=reglages")}
	}
	e := s.Etat()
	if n := len(s.Etats()); n > 1 {
		k.Nom = q.Tf("CrowdSec (%d)", n)
	}
	k.Teinte, k.Etat, k.Regler = "bleu", "ok", cheminCrowdsec+"?vue=reglages"
	if e.Erreur != "" {
		k.Etat, k.Cause = "erreur", q.T(e.Erreur)
	} else {
		k.Detail = accorderTexteL(q.l, q.Tf("%d bannissement(s) en cours · %d alerte(s) depuis une heure", len(s.Actives(q.t))+e.Reste, e.Heure))
	}
	if !e.Le.IsZero() {
		k.Pied = q.Tf("dernière lecture %s", depuisLisible(q, e.Le, q.t))
	}
	return []carteIntegration{k}
}

// --- Autres pages --------------------------------------------------------------------------

// adresseCS : ce que CrowdSec sait d'une adresse (page « Adresse IP »).
type adresseCS struct {
	Periode string // des alertes
	Ban     *banCS // en cours
	Total   int    // alertes, 90 jours
	Alertes []alerteCS
	Avant   int // bannissements passés, 90 jours
	Bannir  choixBan
	Boite   bool   // réseau d'un utilisateur : case à cocher
	Proteg  bool   // jamais bannie d'ici
	Blanche string // liste blanche de CrowdSec où elle est
	Lien    string
}

func (c *Console) crowdsecAdresse(q *req, ip string, p periodeAdresse) (*adresseCS, error) {
	if !c.crowdsecActif() {
		return nil, nil
	}
	s, ctx := c.opt.Crowdsec, q.r.Context()
	total, l, ds, err := s.Adresse(ctx, ip, q.t.Add(-crowdsec.Garde), 5)
	if err != nil {
		return nil, err
	}
	nom := q.Tf("%d jours", 90)
	if p.Cle != "" { // ouverte par le chiffre d'un tableau : ce qu'il compte
		if total, l, _, err = s.Adresse(ctx, ip, p.Debut, 20); err != nil {
			return nil, err
		}
		nom = p.Nom
	}
	x := &adresseCS{Periode: nom, Total: total, Bannir: c.choixBannir(0), Lien: lienCS(url.Values{"vue": {"alertes"}, "periode": {"90j"}, "ip": {ip}, "simulees": {"1"}})}
	x.Blanche = listeBlancheCS(s.Etat(), ip)
	for _, a := range l {
		x.Alertes = append(x.Alertes, c.vueAlerteCS(a, q.t))
	}
	for _, d := range ds {
		if d.Fin <= q.t.Unix() {
			x.Avant++
		}
	}
	if d := s.Active(ip, q.t); d != nil {
		b := c.vueBan(*d)
		x.Ban = &b
		return x, nil
	}
	garde, err := c.jamaisBloquees(ctx, c.lireBlocage(ctx), q.t)
	if err != nil {
		return x, err
	}
	_, refus := verifierAjout(q, garde, ip)
	x.Proteg = refus != nil
	m, err := c.reseauxUtilisateurs(ctx, []string{ip})
	x.Boite = m[ip] != ""
	return x, err
}

// chronoCrowdsec : alertes de CrowdSec dans la Chronologie.
func (c *Console) chronoCrowdsec(q *req, d *donneesChrono, debut time.Time) (ls []ligneChrono, err error) {
	if !c.crowdsecActif() {
		return nil, nil
	}
	l, err := c.opt.Crowdsec.Alertes(q.r.Context(), crowdsec.Filtre{Debut: debut.Unix(), Valeur: d.IP, Machine: d.Machine}, 0, maxChrono+1)
	for _, a := range l {
		x := ligneChrono{Le: time.Unix(a.Fin, 0), Titre: "CrowdSec", Classe: "c-so", Texte: a.Scenario, Machine: a.Machine, N: a.N, Lien: cheminCrowdsec + "/alert/" + strconv.FormatInt(a.ID, 10)}
		if a.Bannie {
			x.Classe, x.Texte = "c-lg", a.Scenario+" · "+q.T("bannie")
		}
		if adressePubliqueCS(a.Valeur) {
			x.IP = a.Valeur
		} else {
			x.Texte += " · " + a.Valeur
		}
		if x.Le.After(q.t) {
			x.Le = q.t
		}
		if a.Fin-a.T >= 60 {
			x.Depuis = time.Unix(a.T, 0)
		}
		ls = append(ls, x)
	}
	return ls, err
}
