// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"cmp"
	"context"
	"net/netip"
	"net/url"
	"slices"
	"sync"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/attaques"
	"mirador-stack/internal/server/crowdsec"
	"mirador-stack/internal/server/cyber"
	"mirador-stack/internal/server/flotte"
)

// Carte des attaques, en haut de Cybersécurité › Attaques (SPEC § 510, 515).
//
// On compte des ADRESSES, pas des paquets ni des essais : une adresse vue par
// SSH et par CrowdSec compte une fois, et les blocages (des milliers par jour)
// n'écrasent pas le reste. Deux groupes :
//   - « a passé le pare-feu » : elle a essayé un mot de passe, attaqué un site
//     ou fait réagir CrowdSec ;
//   - « arrêtée par le pare-feu » : rien d'autre que des blocages.

// adressesLues : par source ; les plus insistantes d'abord.
const (
	adressesLues    = 5000
	blocagesMontres = 500 // adresses seulement bloquées, proposées au tableau
	maxPucesPays    = 16
	dureeFondDirect = 5 * time.Minute
)

// Passe : le pare-feu l'a laissée passer. Quelques mots de passe refusés à la
// messagerie ou à mirador : quelqu'un s'est trompé (fautesFrappe).
func (a adresseCyber) Passe() bool {
	return a.SSH+a.Web > 0 || a.CSPasse || a.Mail+a.Mirador >= fautesFrappe
}

// touche : vue par cette source.
func (a adresseCyber) touche(genre string) bool {
	switch genre {
	case attaques.Messagerie:
		return a.Mail > 0
	case attaques.SSH:
		return a.SSH > 0
	case attaques.Web:
		return a.Web > 0
	case attaques.CrowdSec:
		return a.CSPasse
	case attaques.Mirador:
		return a.Mirador > 0
	}
	return true
}

// bilanAttaques : les adresses vues sur la période.
type bilanAttaques struct {
	Adresses []adresseCyber // les plus insistantes d'abord
	Arretees int            // toutes, pas seulement celles gardées ci-dessus
	Arrets   map[string]int // adresses arrêtées, par pays
	DuPays   []string       // arrêtées du pays choisi, les plus bloquées d'abord
}

// debutAttaques : début de la période, en jours entiers UTC (les connexions SSH
// ratées sont comptées par jour). 7 jours : les adresses ne sont pas gardées
// plus longtemps.
func debutAttaques(semaine bool, t time.Time) time.Time {
	jours := 1
	if semaine {
		jours = 6
	}
	return time.Unix(debutJour(t.AddDate(0, 0, -jours)), 0)
}

// attaquesDepuis : voir debutAttaques. pays : celui choisi sur la carte, dont
// les adresses sont gardées même peu bloquées.
func (c *Console) attaquesDepuis(ctx context.Context, pays string, debut, t time.Time) bilanAttaques {
	f := c.opt.Flux
	par := map[string]*adresseCyber{}
	prendre := func(ip string) *adresseCyber {
		if par[ip] == nil {
			par[ip] = &adresseCyber{IP: ip, Pays: paysDeTexte(c, ip)}
		}
		return par[ip]
	}
	if f != nil && f.SSH != nil {
		if l, err := f.SSH.Insistantes(ctx, debut, 1, adressesLues, ""); err != nil {
			c.lectureRatee(ctx, "cybersécurité : SSH", err)
		} else {
			for _, x := range l {
				prendre(x.IP).SSH = x.N
			}
		}
	}
	mails, err := c.insistantsMail(ctx, debut, 1)
	c.lectureRatee(ctx, "cybersécurité : mots de passe de messagerie", err)
	for ip, n := range mails {
		prendre(ip).Mail = n
	}
	// Une adresse locale qui se trompe de mot de passe n'est pas une attaque.
	compter := func(quoi, sql string, poser func(*adresseCyber, int)) {
		c.lectureRatee(ctx, "cybersécurité : "+quoi, c.parcourirLignes(ctx, sql, []any{debut.Unix(), adressesLues}, func(lire func(...any) error) error {
			var ip string
			var n int
			if err := lire(&ip, &n); err != nil {
				return err
			}
			if a, err := netip.ParseAddr(ip); err == nil && !flotte.AdresseLocale(a) {
				poser(prendre(ip), n)
			}
			return nil
		}))
	}
	if c.crowdsecActif() { // SPEC § 504
		l, err := c.opt.Crowdsec.ParAdresse(ctx, crowdsec.Filtre{Debut: debut.Unix()}, 0, adressesLues)
		c.lectureRatee(ctx, "cybersécurité : CrowdSec", err)
		for _, x := range l {
			if a, err := netip.ParseAddr(x.Valeur); err == nil && !flotte.AdresseLocale(a) {
				p := prendre(x.Valeur)
				p.CS = x.N
				p.CSPasse = slices.ContainsFunc(x.Scenarios, func(s string) bool { return !crowdsec.DuPareFeu(s) && !crowdsec.ALaMain(s) })
			}
		}
	}
	c.ecrireEchecs(ctx, t)
	compter("connexions ratées à Mirador", `SELECT ip, sum(n) FROM console_echecs WHERE jour >= ? GROUP BY ip ORDER BY 2 DESC, 1 LIMIT ?`,
		func(a *adresseCyber, n int) { a.Mirador = n })
	compter("attaques web", `SELECT adresse, sum(n) FROM cyber_evenements WHERE type = '`+cyber.WebAttaque+`' AND seau >= ? AND adresse != '' GROUP BY adresse ORDER BY 2 DESC, 1 LIMIT ?`,
		func(a *adresseCyber, n int) { a.Web = n })
	// Les blocages en dernier : on sait alors qui a passé le pare-feu.
	b := bilanAttaques{Arrets: map[string]int{}}
	if f != nil && f.Entrants != nil {
		c.lectureRatee(ctx, "cybersécurité : flux bloqués", f.Entrants.ChaqueAdresse(ctx, debut, t, func(ip string, n int) {
			x := par[ip]
			if x != nil {
				x.N = n
			}
			if x != nil && x.Passe() {
				return
			}
			b.Arretees++
			if x == nil {
				x = &adresseCyber{IP: ip, Pays: paysDeTexte(c, ip), N: n}
				if b.Arretees <= blocagesMontres || pays != "" && x.Pays == pays && len(b.DuPays) < blocagesMontres {
					par[ip] = x
				}
			}
			if pays != "" && x.Pays == pays {
				b.DuPays = append(b.DuPays, ip)
			}
			b.Arrets[x.Pays]++
		}))
	}
	// Un mot de passe essayé ou une attaque web pèsent plus qu'un paquet
	// bloqué : le pare-feu les a laissés passer.
	poids := func(a adresseCyber) int { return a.N + 20*(a.SSH+a.Mail+a.Mirador+a.CS) + 5*a.Web }
	for _, a := range par {
		if a.N+a.SSH+a.Web+a.CS == 0 && (a.Mail+a.Mirador < fautesFrappe || adresseLocale(a.IP)) {
			continue
		}
		b.Adresses = append(b.Adresses, *a)
	}
	slices.SortFunc(b.Adresses, func(a, b adresseCyber) int { return cmp.Or(cmp.Compare(poids(b), poids(a)), cmp.Compare(a.IP, b.IP)) })
	return b
}

// parPays : adresses de ce genre qui ont passé le pare-feu ; vide : toutes.
func (b bilanAttaques) parPays(genre string) map[string]int {
	m := map[string]int{}
	for _, a := range b.Adresses {
		if a.Passe() && a.touche(genre) {
			m[a.Pays]++
		}
	}
	return m
}

// paysAttaque : un pays de la carte.
type paysAttaque struct {
	Code, D, Titre, Lien string
	Vu, Choisi           bool // Vu : une adresse au moins, du côté montré
}

// lienAttaques : une ligne de filtre, ou un pays sous la carte.
type lienAttaques struct {
	Nom, Lien, Code string
	N, Pct          int
	Choisi          bool
	Hausse          int    // de plus hier qu'avant-hier ; 0 : rien à signaler
	Nouveau         bool   // vu depuis hier seulement
	Titre           string // infobulle
}

// filtreAttaques : les choix de la page, tous dans son adresse.
type filtreAttaques struct {
	Arretees bool   // les adresses arrêtées ; sinon celles qui sont passées
	Genre    string // vide : tous
	Pays     string // code ; vide : tous
	Semaine  bool   // 7 jours ; sinon depuis hier
	Reseau   string // réseau à bloquer, dans le détail du pays (SPEC § 516)
}

// lien : la même page avec ces choix.
func (f filtreAttaques) lien(ancre string) string {
	x := url.Values{"vue": {"adresses"}}
	for cle, v := range map[string]string{"par": f.Genre, "pays": f.Pays, "reseau": f.Reseau} {
		if v != "" {
			x.Set(cle, v)
		}
	}
	if f.Arretees {
		x.Set("cote", "arretees")
	}
	if f.Semaine {
		x.Set("periode", "7j")
	}
	return "/cybersecurity?" + x.Encode() + ancre
}

func lireFiltreAttaques(par url.Values) (f filtreAttaques) {
	f.Arretees, f.Semaine = par.Get("cote") == "arretees", par.Get("periode") == "7j"
	// Un essai reçu par un service n'a pas été arrêté : pas de genre de ce côté.
	if g := par.Get("par"); slices.Contains(attaques.Genres, g) && !f.Arretees {
		f.Genre = g
	}
	if p := par.Get("pays"); codeISOValide(p) {
		f.Pays = p
	}
	if r := par.Get("reseau"); f.Pays != "" && len(r) <= maxNomReseau {
		f.Reseau = r
	}
	return f
}

type carteAttaquesVue struct {
	F                 filtreAttaques
	Passees, Arretees int
	Ecart             string // hier et avant-hier ; vide : pas comparable
	NomGenre, NomPays string
	Genres, Puces     []lienAttaques
	PlusPays          int // pas montrés sous la carte
	Inconnus          int // adresses sans pays
	Contours          []paysAttaque
	Bord, Grille      string
	Ronds, Zoom       []rondCarte // le monde ; l'Europe
	PaysZoom          []string    // contours repris dans le zoom
	Zone              [4]float64
	Maison            [2]float64
	MaisonZoom        bool // « vos serveurs » est dans le zoom
	Detail            *detailPays
	Ports             []portVise // côté arrêtées
	Vide              bool       // aucune adresse
	SansPays          bool       // GeoIP pas activée
}

// Filtre : la page ne montre qu'une partie.
func (v *carteAttaquesVue) Filtre() bool { return v.F.Genre != "" || v.F.Pays != "" || v.F.Arretees }

func (v *carteAttaquesVue) filtrer(l []adresseCyber) []adresseCyber {
	if !v.Filtre() {
		return l
	}
	var out []adresseCyber
	for _, a := range l {
		if (v.F.Pays == "" || a.Pays == v.F.Pays) && (v.F.Genre == "" || a.Passe() && a.touche(v.F.Genre)) && !(v.F.Arretees && a.Passe()) {
			out = append(out, a)
		}
	}
	return out
}

// Liens de la page. Un pays mène à son détail, sous la carte.
func (v *carteAttaquesVue) SansPaysChoisi() string {
	f := v.F
	f.Pays = ""
	return f.lien("")
}
func (v *carteAttaquesVue) SansGenre() string {
	f := v.F
	f.Genre = ""
	return f.lien("#adresses")
}
func (v *carteAttaquesVue) Cote(arretees bool) string {
	f := v.F
	if f.Arretees = arretees; arretees {
		f.Genre = ""
	}
	return f.lien("")
}
func (v *carteAttaquesVue) Periode(semaine bool) string {
	f := v.F
	f.Semaine = semaine
	return f.lien("")
}
func (v *carteAttaquesVue) lienGenre(genre string) string {
	f := v.F
	f.Genre = genre
	return f.lien("")
}
func (v *carteAttaquesVue) lienPays(code string) string {
	f := v.F
	f.Pays = code
	return f.lien("#pays")
}

// nomsAttaques : ce qui a reçu l'essai (la carte et le grand écran).
var nomsAttaques = map[string]string{"": "Toutes", attaques.Messagerie: "Mots de passe de messagerie", attaques.SSH: "Connexions SSH",
	attaques.Web: "Attaques sur un site web", attaques.CrowdSec: "Alertes CrowdSec", attaques.Mirador: "Connexions à Mirador"}

func (c *Console) carteAttaques(q *req, f filtreAttaques, b bilanAttaques) *carteAttaquesVue {
	ctx := q.r.Context()
	reseau := f.Reseau
	f.Reseau = "" // les liens de la page ne le gardent pas
	v := &carteAttaquesVue{F: f, Arretees: b.Arretees, Bord: bordCarte, Grille: grilleCarte, Maison: c.maisonCarte(ctx), PaysZoom: paysDuZoom, Zone: zoneEurope,
		SansPays: c.opt.GeoIP == nil || !lireInterface(ctx, c.db).GeoIP}
	v.MaisonZoom = dansEurope(v.Maison)
	if f.Genre != "" {
		v.NomGenre = q.T(nomsAttaques[f.Genre])
	}
	if f.Pays != "" {
		v.NomPays = nomPaysCarte(q.l, f.Pays)
	}
	// Les lignes de filtre, chacune avec son nombre d'adresses.
	n := map[string]int{}
	for _, a := range b.Adresses {
		if !a.Passe() {
			continue
		}
		v.Passees++
		for _, g := range attaques.Genres {
			if a.touche(g) {
				n[g]++
			}
		}
	}
	n[""] = v.Passees
	v.Vide = v.Passees+v.Arretees == 0
	for _, g := range append([]string{""}, attaques.Genres...) {
		if !f.Arretees && (n[g] > 0 || g == f.Genre) {
			v.Genres = append(v.Genres, lienAttaques{Nom: q.T(nomsAttaques[g]), Lien: v.lienGenre(g), N: n[g], Pct: pctDe(int64(n[g]), int64(max(v.Passees, 1))), Choisi: g == f.Genre})
		}
	}
	passes, arrets := b.parPays(f.Genre), b.Arrets
	if f.Genre != "" { // un essai reçu par un service n'a pas été arrêté
		arrets = nil
	}
	par := passes // ce que la carte montre
	if f.Arretees {
		par = arrets
	}
	v.Inconnus = par[""]
	delete(par, "")
	// La comparaison : hier et avant-hier, donc pas sur 7 jours. Les blocages
	// ne gardent que les plus grosses adresses de chaque heure : pas comparés.
	var evol *evolutionAttaques
	if !f.Arretees && !f.Semaine {
		evol = c.evolutionAttaques(ctx, f.Genre, q.t)
	}
	if evol != nil && f.Genre == "" {
		v.Ecart = texteEcart(q.l, evol.Total)
	}
	titre := func(code string) string {
		return nomPaysCarte(q.l, code) + deuxPointsOutils(q.l) + titreAttaque(q.l, passes[code], arrets[code])
	}
	for _, p := range paysProjetes {
		x := paysAttaque{Code: p.Code, D: p.D, Choisi: p.Code == f.Pays && p.Code != "", Vu: par[p.Code] > 0}
		if p.Code != "" && passes[p.Code]+arrets[p.Code] > 0 {
			x.Lien, x.Titre = v.lienPays(p.Code), titre(p.Code)
		}
		v.Contours = append(v.Contours, x)
	}
	v.Ronds, v.Zoom = rondsAttaques(q.l, par, v.Maison, func(code string, n int, r *rondCarte) {
		if code == "" {
			r.Titre = q.T("Europe, voir le zoom") + deuxPointsOutils(q.l) + i18n.Valeur(q.l, nombreLisible(n))
			return
		}
		r.Titre, r.Lien, r.Choisi = titre(code), v.lienPays(code), code == f.Pays
	})
	// Sous la carte : les petits pays sont trop serrés pour un clic.
	for code, x := range par {
		p := lienAttaques{Code: code, Nom: nomPaysCarte(q.l, code), N: x, Lien: v.lienPays(code), Choisi: code == f.Pays}
		if evol != nil {
			if e := evol.Pays[code]; e.Nouveau {
				p.Nouveau, p.Titre = true, q.T("Aucune adresse de ce pays les cinq jours d'avant")
			} else if p.Hausse = e.Hausse(); p.Hausse > 0 {
				p.Titre = texteEcart(q.l, e)
			}
		}
		v.Puces = append(v.Puces, p)
	}
	slices.SortFunc(v.Puces, func(a, b lienAttaques) int { return cmp.Or(cmp.Compare(b.N, a.N), cmp.Compare(a.Nom, b.Nom)) })
	if n := len(v.Puces); n > maxPucesPays+1 { // une seule de plus : montrée
		// Le pays choisi reste montré, même loin dans la liste.
		if i := slices.IndexFunc(v.Puces, func(x lienAttaques) bool { return x.Choisi }); i >= maxPucesPays {
			v.Puces[maxPucesPays-1] = v.Puces[i]
		}
		v.Puces, v.PlusPays = v.Puces[:maxPucesPays], n-maxPucesPays
	}
	if f.Pays != "" && passes[f.Pays]+arrets[f.Pays] > 0 {
		v.Detail = &detailPays{Passees: passes[f.Pays], Arretees: arrets[f.Pays]}
		if evol != nil {
			v.Detail.Ecart = texteEcart(q.l, evol.Pays[f.Pays])
		}
		ips := b.DuPays
		if !f.Arretees {
			ips = nil
			for _, a := range b.Adresses {
				if a.Pays == f.Pays && a.Passe() && a.touche(f.Genre) {
					ips = append(ips, a.IP)
				}
			}
		}
		c.detailler(q, v, v.Detail, reseau, ips)
	}
	if f.Arretees {
		v.Ports = c.portsVises(ctx, f, debutAttaques(f.Semaine, q.t), q.t)
	}
	return v
}

func titreAttaque(l i18n.Langue, passees, arretees int) string {
	var s string
	if passees > 0 {
		s = accorderTexteL(l, i18n.Tf(l, "%d adresse(s) passée(s)", passees))
	}
	if arretees > 0 {
		if s != "" {
			s += ", "
		}
		s += accorderTexteL(l, i18n.Tf(l, "%d arrêtée(s)", arretees))
	}
	return s
}

// fondAttaques : ronds et couleurs du grand écran. Calculés pour tous les
// écrans à la fois, toutes les 5 minutes.
type fondAttaques struct {
	mu     sync.Mutex
	expire time.Time
	fond   *fondCarte
}

func (c *Console) fondDuDirect(ctx context.Context, t time.Time) *fondCarte {
	f := &c.fondDirect
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fond != nil && t.Before(f.expire) {
		return f.fond
	}
	ctx, lectures := suivreLectures(ctx)
	fond := fondDe(c.attaquesDepuis(ctx, "", debutAttaques(false, t), t), c.maisonCarte(ctx))
	if f.fond != nil && (ctx.Err() != nil || lectures.ratee.Load()) {
		return f.fond // le dernier complet
	}
	if ctx.Err() == nil && !lectures.ratee.Load() { // incomplet : pas gardé
		f.fond, f.expire = fond, t.Add(dureeFondDirect)
	}
	return fond
}

// nomPaysCarte : nom d'usage (« Chine », pas « République populaire de Chine »).
func nomPaysCarte(l i18n.Langue, code string) string {
	if l == i18n.FR {
		return nomCourtPays(code)
	}
	return libFlux(l, nomPaysOuCode(code))
}

// PeriodeFiche : celle de la fiche d'une adresse, pour y retrouver les chiffres
// du tableau (SPEC § 543).
func (f filtreAttaques) PeriodeFiche() string {
	if f.Semaine {
		return "7j"
	}
	return "hier"
}
