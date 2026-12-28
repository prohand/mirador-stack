// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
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
)

var ongletsCrowdsec = []ongletCyber{{"", "Vue d'ensemble"}, {"bannissements", "Bannissements"}, {"alertes", "Alertes"}, {"listes", "Listes blanches"}, {"reglages", "Réglages"}}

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
}

type banCS struct {
	crowdsec.Decision
	Parti   string // nom de l'origine
	Lien    string
	PageIP  bool
	EnCours bool
	Reste   int // part de la durée encore à courir, en %
}

type alerteCS struct {
	crowdsec.Alerte
	PageIP bool
	Actif  bool // encore bannie
}

type donneesCrowdsec struct {
	E       crowdsec.Etat
	Pret    bool // réglé et allumé
	Eteinte bool
	Vue     string
	Onglets []ongletCyber
	Lu      int64
	Durees  any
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
	F        crowdsec.Filtre
	Total    int
	Page     int
	Pages    int
	Prec     string
	Suiv     string
	CSV      string
	Filtres  []choixCS // choisis : un clic les retire
	Bans     []banCS
	Origine  string
	Origines []choixCS
	Alertes  []alerteCS
	Groupes  []groupeCS // alertes rangées par adresse
	ParIP    bool
	LienUne  string // les deux façons de ranger
	LienIP   string
	JSON     string
	FinDans  string
	Fins     []choixCS
	Ici      string // adresse de cette page, pour y revenir
	Une      *alerteCS
	Suite    []evenementCS
	Hub      string // fiche du scénario
	Unes     []banCS
	ABannir  string // adresse déjà écrite dans le formulaire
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
		http.NotFound(q.w, q.r)
		return d, false
	}
	d = donneesCrowdsec{E: s.Etat(), Pret: s.Regle(), Eteinte: s.Configure() && s.Eteint(), Onglets: ongletsCrowdsec, Durees: dureesBan}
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

func contientCS(texte string, l ...string) bool {
	texte = strings.ToLower(texte)
	return slices.ContainsFunc(l, func(s string) bool { return strings.Contains(strings.ToLower(s), texte) })
}

func (c *Console) vueBan(x crowdsec.Decision) banCS {
	t := c.maintenant().Unix()
	return banCS{EnCours: x.Fin > t, Reste: max(1, pctDe(x.Fin-t, x.Fin-x.Debut)), Decision: x, Parti: cmp.Or(originesCS[x.Origine], x.Origine), PageIP: adressePubliqueCS(x.Valeur), Lien: cheminCrowdsec + "/alert/" + strconv.FormatInt(x.Alerte, 10)}
}

// bansChoisis : bannissements en cours, avec les filtres de la page.
func (c *Console) bansChoisis(q *req, d *donneesCrowdsec) (l []crowdsec.Decision, par map[string]int) {
	v := q.r.URL.Query()
	d.F.Texte, d.Origine = raccourcirTexte(strings.TrimSpace(v.Get("q")), 100), v.Get("origine")
	par = map[string]int{}
	avant := int64(math.MaxInt64)
	if i := slices.IndexFunc(finsBan, func(x finBan) bool { return x.Cle == v.Get("fin") }); i >= 0 {
		d.FinDans, avant = finsBan[i].Cle, q.t.Add(finsBan[i].D).Unix()
	}
	for _, x := range c.opt.Crowdsec.Actives(q.t) {
		if x.Fin > avant {
			continue
		}
		// Une adresse cherchée trouve aussi la plage qui la couvre.
		if d.F.Texte != "" && !contientCS(d.F.Texte, x.Valeur, x.Scenario, x.Reseau, x.Machine, x.Pays) && !dansPlage(x.Valeur, d.F.Texte) {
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

func dansPlage(plage, ip string) bool {
	p, err := netip.ParsePrefix(plage)
	a, err2 := netip.ParseAddr(ip)
	return err == nil && err2 == nil && p.Contains(a.Unmap())
}

func (c *Console) bansCrowdsec(q *req, d *donneesCrowdsec) {
	v := q.r.URL.Query()
	if a, err := netip.ParseAddr(strings.TrimSpace(v.Get("bannir"))); err == nil {
		d.ABannir = a.Unmap().WithZone("").String()
	}
	l, par := c.bansChoisis(q, d)
	w := url.Values{"vue": {"bannissements"}}
	if d.F.Texte != "" {
		w.Set("q", d.F.Texte)
	}
	if d.FinDans != "" {
		w.Set("fin", d.FinDans)
	}
	if len(par) > 1 || d.Origine != "" {
		tous := 0
		for _, n := range par {
			tous += n
		}
		d.Origines = []choixCS{{Nom: "tous", N: tous, Lien: lienCS(w), Pris: d.Origine == ""}}
		cles := make([]string, 0, len(par))
		for o := range par {
			cles = append(cles, o)
		}
		slices.Sort(cles)
		for _, o := range cles {
			w.Set("origine", o)
			d.Origines = append(d.Origines, choixCS{cmp.Or(originesCS[o], o), par[o], lienCS(w), d.Origine == o})
		}
	}
	for _, x := range finsBan {
		d.Fins = append(d.Fins, choixCS{Nom: x.Nom, Lien: x.Cle, Pris: x.Cle == d.FinDans})
	}
	d.CSV, d.JSON = avecValeurs("/crowdsec.csv", v), avecValeurs("/crowdsec.json", v)
	debut, fin := d.decouper(v, len(l))
	for _, x := range l[debut:fin] {
		d.Bans = append(d.Bans, c.vueBan(x))
	}
}

// filtreCrowdsec : filtres des alertes dans l'adresse de la page.
func filtreCrowdsec(q *req, d *donneesCrowdsec) {
	v := q.r.URL.Query()
	lire := func(k string) string { return raccourcirTexte(strings.TrimSpace(v.Get(k)), 120) }
	d.P, d.Periodes = periodeCrowdsec(v.Get("periode"), "7j"), periodesCrowdsec
	d.F = crowdsec.Filtre{Debut: q.t.Add(-d.P.Duree).Unix(), Texte: lire("q"), Valeur: lire("ip"), Scenario: lire("scenario"), Machine: lire("machine"), Pays: lire("pays"), Reseau: lire("reseau"), Cible: lire("cible"), Revenues: v.Get("revenues") == "1", Simulees: v.Get("simulees") == "1"}
	if x := v.Get("bannies"); x == "oui" || x == "non" {
		d.F.Bannies = x
	}
}

func (c *Console) vueAlerteCS(a crowdsec.Alerte, t time.Time) alerteCS {
	return alerteCS{Alerte: a, PageIP: adressePubliqueCS(a.Valeur), Actif: c.opt.Crowdsec.Active(a.Valeur, t) != nil}
}

func (c *Console) alertesCrowdsec(q *req, d *donneesCrowdsec) error {
	v := q.r.URL.Query()
	filtreCrowdsec(q, d)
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
		d.Groupes, err = c.groupesCS(q, d.F, d.P, debut, parPageCS)
		return err
	}
	debut, _ := d.decouper(v, n)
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
		http.NotFound(q.w, q.r)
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
		http.NotFound(q.w, q.r)
		return
	}
	var lignes [][]string
	nom := "alertes"
	quand := func(s int64) string { return time.Unix(s, 0).In(fuseau.Load()).Format("2006-01-02 15:04:05") }
	if q.r.URL.Query().Get("vue") == "bannissements" {
		nom = "bannissements"
		l, _ := c.bansChoisis(q, &d)
		lignes = append(lignes, []string{"debut", "fin", "genre", "portee", "adresse", "pays", "hebergeur", "origine", "scenario", "machine"})
		for _, x := range l {
			lignes = append(lignes, []string{quand(x.Debut), quand(x.Fin), csvSur(x.Genre), csvSur(x.Portee), csvSur(x.Valeur), x.Pays, csvSur(x.Reseau), csvSur(x.Origine), csvSur(x.Scenario), csvSur(x.Machine)})
		}
	} else {
		filtreCrowdsec(q, &d)
		l, err := c.opt.Crowdsec.Alertes(q.r.Context(), d.F, 0, maxCSVCS)
		if err != nil {
			c.erreurCrowdsec(q, err)
			return
		}
		lignes = append(lignes, []string{"date", "scenario", "adresse", "pays", "hebergeur", "machine", "cible", "evenements", "bannie", "simulee", "message"})
		for _, x := range l {
			lignes = append(lignes, []string{quand(x.T), csvSur(x.Scenario), csvSur(x.Valeur), x.Pays, csvSur(x.Reseau), csvSur(x.Machine), csvSur(x.Cible), strconv.Itoa(x.N), strconv.FormatBool(x.Bannie), strconv.FormatBool(x.Simulee), csvSur(x.Message)})
		}
	}
	q.w.Header().Set("Cache-Control", "no-store")
	if strings.HasSuffix(q.r.URL.Path, ".json") {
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
	q.w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	q.w.Header().Set("Content-Disposition", `attachment; filename="mirador-crowdsec-`+nom+`.csv"`)
	w := csv.NewWriter(q.w)
	_ = w.WriteAll(lignes)
}

// --- Actions -----------------------------------------------------------------------------

// postCrowdsec : POST /crowdsec.
func (c *Console) postCrowdsec(q *req) {
	s := c.opt.Crowdsec
	if s == nil {
		http.NotFound(q.w, q.r)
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
	case "retirer":
		c.retour(q, reglages, c.retirerCrowdsec(q), "CrowdSec n'est plus suivi : mot de passe et alertes effacés de mirador")
	case "bannir":
		n, err := c.bannirCrowdsec(q, f)
		fait := "adresse bannie : CrowdSec la donne à vos machines dans la minute"
		if n > 1 {
			fait = q.Tf("%d adresses bannies : CrowdSec les donne à vos machines dans la minute", n)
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
	i := slices.IndexFunc(dureesBan, func(x struct {
		Cle, Nom string
		D        time.Duration
	}) bool {
		return x.Cle == f.texte("duree")
	})
	if i < 0 {
		return 0, errors.New("durée inconnue")
	}
	raison := cmp.Or(f.texte("raison"), "bannie à la main")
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
	for _, p := range cibles {
		valeur := strings.TrimSuffix(strings.TrimSuffix(p.String(), "/32"), "/128")
		err = c.opt.Crowdsec.Bannir(ctx, p, raison, dureesBan[i].D, q.t)
		apres := "fait"
		if err != nil {
			apres = err.Error()
		}
		if err = errors.Join(err, Auditer(context.WithoutCancel(ctx), c.db, q.qui(), "crowdsec_bannir", valeur+" · "+dureesBan[i].Nom+" · "+raison, "", apres, q.ip.String(), q.t)); err != nil {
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
	return n, errors.Join(err, Auditer(context.WithoutCancel(ctx), c.db, q.qui(), "crowdsec_debannir", ciblesAudit(faites), "", apres, q.ip.String(), q.t))
}

func (c *Console) reglerCrowdsec(q *req, f champs) (n int, err error) {
	c.muCrowdsec.Lock() // deux formulaires en même temps
	defer c.muCrowdsec.Unlock()
	ctx, s := q.r.Context(), c.opt.Crowdsec
	avant, _, err := crowdsec.LireReglage(ctx, c.db)
	if err != nil {
		return 0, err
	}
	x := crowdsec.Reglage{Compte: f.texte("compte"), Prive: f.coche("prive")}
	if x.Adresse, err = crowdsec.Adresse(f.texte("adresse"), x.Prive); err != nil {
		return 0, err
	}
	if x.Compte == "" || len(x.Compte) > 128 || strings.ContainsFunc(x.Compte, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return 0, errors.New("compte : le nom donné à « cscli machines add », sans espace")
	}
	mdp := q.r.PostFormValue("mdp")
	switch {
	case len(mdp) > 200:
		return 0, errors.New("mot de passe : 200 caractères au plus")
	case mdp != "":
	case avant.MotDePasse == "":
		return 0, errors.New("mot de passe à saisir")
	case x.Adresse != avant.Adresse || x.Compte != avant.Compte: // sinon il partirait chez un autre
		return 0, errors.New("adresse ou compte changé : saisir aussi le mot de passe")
	default:
		if mdp, err = crowdsec.Dechiffrer(c.opt.Cle, avant.MotDePasse); err != nil {
			return 0, errors.New("mot de passe illisible : le saisir à nouveau")
		}
	}
	if err := c.verifierCode(q); err != nil {
		return 0, err
	}
	essai, fin := context.WithTimeout(ctx, 30*time.Second)
	defer fin()
	if n, err = s.Essayer(essai, x, mdp); err != nil {
		return 0, err
	}
	if x.MotDePasse, err = crowdsec.Chiffrer(c.opt.Cle, mdp); err != nil {
		return 0, err
	}
	b, err := json.Marshal(x) // #nosec G117 -- mot de passe chiffré
	if err != nil {
		return 0, err
	}
	if err := c.ecrireReglageAudite(ctx, crowdsec.CleReglage, string(b), "crowdsec_regle", x.Adresse+" · "+x.Compte, q); err != nil {
		return 0, err
	}
	if err := s.Synchroniser(context.WithoutCancel(ctx)); err != nil {
		return 0, err
	}
	s.Demander()
	return n, nil
}

func (c *Console) retirerCrowdsec(q *req) error {
	c.muCrowdsec.Lock()
	defer c.muCrowdsec.Unlock()
	ctx := context.WithoutCancel(q.r.Context())
	avant, ok, err := crowdsec.LireReglage(ctx, c.db)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("CrowdSec n'est pas réglé") //nolint:staticcheck // nom propre
	}
	if err := c.dansTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM reglages WHERE cle IN (?, ?)`, crowdsec.CleReglage, crowdsec.CleEteint); err != nil {
			return err
		}
		return Auditer(ctx, tx, q.qui(), "crowdsec_retire", avant.Adresse+" · "+avant.Compte, "", "", q.ip.String(), q.t)
	}); err != nil {
		return err
	}
	return c.opt.Crowdsec.Retirer(ctx)
}

// changerCrowdsec : interrupteur de Réglages › Fonctions.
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

// cartesCrowdsec : page Intégrations.
func (c *Console) cartesCrowdsec(q *req) []carteIntegration {
	s := c.opt.Crowdsec
	if s == nil {
		return nil
	}
	k := carteIntegration{Cle: "crowdsec", Nom: "CrowdSec", Icone: "mur", Teinte: "gris", Lien: cheminCrowdsec, Couverte: true, Etat: pasSuivi(s.Configure() && s.Eteint()),
		Detail: q.T("alertes et bannissements, bannir et débannir"), Pied: q.T("pas réglé")}
	if !s.Regle() {
		return []carteIntegration{k}
	}
	e := s.Etat()
	k.Teinte, k.Etat, k.Pied = "bleu", "ok", ""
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
	Ban     *banCS // en cours
	Total   int    // alertes, 90 jours
	Alertes []alerteCS
	Avant   int // bannissements passés, 90 jours
	Durees  any
	Boite   bool   // réseau d'un utilisateur : case à cocher
	Proteg  bool   // jamais bannie d'ici
	Blanche string // liste blanche de CrowdSec où elle est
	Lien    string
}

func (c *Console) crowdsecAdresse(q *req, ip string) (*adresseCS, error) {
	if !c.crowdsecActif() {
		return nil, nil
	}
	s, ctx := c.opt.Crowdsec, q.r.Context()
	total, l, ds, err := s.Adresse(ctx, ip, q.t.Add(-crowdsec.Garde), 5)
	if err != nil {
		return nil, err
	}
	x := &adresseCS{Total: total, Durees: dureesBan, Lien: lienCS(url.Values{"vue": {"alertes"}, "periode": {"90j"}, "ip": {ip}, "simulees": {"1"}})}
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
