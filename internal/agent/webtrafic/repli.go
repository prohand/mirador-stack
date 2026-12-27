// SPDX-License-Identifier: GPL-3.0-or-later

package webtrafic

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"mirador-stack/internal/agent/metrics"
)

// Repli sur les métriques du serveur web (SPEC § 219.14) : quand aucun
// journal d'un serveur n'est lu sur la machine (droits, format inconnu,
// journal coupé), l'agent lit sa page de métriques :
//   - Traefik : /metrics (format Prometheus), par routeur, sinon par
//     service, sinon par point d'entrée ;
//   - Caddy : /metrics (admin, port 2019), par hôte si « per_host » est
//     réglé, sinon par serveur (srv0…) ;
//   - nginx : page stub_status (nombre total de requêtes seulement).
// Les séries envoyées sont celles des journaux (mirador_web_requetes_total,
// _octets_total, _duree_secondes_*), avec l'étiquette origine="metriques".
// Seuls des nombres sont tirés de la page : rien d'autre n'est gardé.

// Repli : une page de métriques (validée par le paquet config).
type Repli struct {
	Serveur string // traefik, caddy, nginx
	Adresse string // http://IP[:port]/chemin
}

// Bornes du repli.
const (
	periodeRepli   = 30 * time.Second // comme le relevé par défaut
	delaiRepli     = 3 * time.Second
	tailleMaxRepli = 4 << 20 // page Traefik de quelques centaines de routeurs
	ligneMaxRepli  = 64 << 10
)

// États publiés dans mirador_web_repli_info.
const (
	RepliLu          = "lu"          // page lue, trafic envoyé
	RepliInutile     = "inutile"     // journaux du même serveur lus : page ignorée
	RepliAttente     = "attente"     // pas encore lue
	RepliInjoignable = "injoignable" // connexion, délai, code HTTP
	RepliIllisible   = "illisible"   // aucune métrique attendue dans la page
	RepliTropGrand   = "trop_grand"  // page au-delà de 4 Mio
)

// etatRepli : dernière lecture d'une page.
type etatRepli struct {
	cfg   Repli
	u     *url.URL
	etat  string
	sites []siteRepli // trafic lu (vide hors état « lu »)
	// nommes : sites publiés sous leur nom (50 au plus), figés d'une
	// lecture à l'autre (voir finirSites). Lu et écrit seulement par la
	// boucle des replis (tournerReplis) : pas de verrou.
	nommes map[string]bool
}

// siteRepli : compteurs d'un site tirés de la page (cumulés par le serveur
// web depuis son démarrage).
type siteRepli struct {
	site         string
	requetes     [len(classes)]float64
	envoye, recu float64
	cumul        [nbBornes + 1]float64 // seaux cumulés, dernier = +Inf
	bornes       int                   // bornes envoyées : pas au-delà de celles du serveur web
	somme, nb    float64
	avecDuree    bool
}

// clientRepli : pas de proxy (page locale), pas de redirection, connexion
// seulement vers la boucle locale ou une adresse privée (contrôlée au
// moment de la connexion, après toute résolution).
func clientRepli() *http.Client {
	d := &net.Dialer{Timeout: delaiRepli, Control: controleRepli}
	return &http.Client{
		Timeout: delaiRepli,
		Transport: &http.Transport{Proxy: nil, DialContext: d.DialContext, MaxIdleConns: 5,
			IdleConnTimeout: 2 * periodeRepli, ResponseHeaderTimeout: delaiRepli, DisableCompression: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func controleRepli(_, adresse string, _ syscall.RawConn) error {
	hote, _, err := net.SplitHostPort(adresse)
	if err != nil {
		return err
	}
	a, err := netip.ParseAddr(hote)
	if err != nil || !(a.Unmap().IsLoopback() || a.Unmap().IsPrivate()) {
		return fmt.Errorf("adresse %s refusée (boucle locale ou LAN seulement)", hote)
	}
	return nil
}

// tournerReplis : lecture des pages toutes les 30 s, jusqu'à l'arrêt.
func (l *Lecteur) tournerReplis(ctx context.Context) {
	client := clientRepli()
	defer client.CloseIdleConnections()
	t := time.NewTicker(periodeRepli)
	defer t.Stop()
	for {
		l.lireReplis(ctx, client)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// lireReplis : une passe sur les pages. Une page dont le serveur a un
// journal lu n'est pas demandée.
func (l *Lecteur) lireReplis(ctx context.Context, client *http.Client) {
	for _, r := range l.replis {
		if l.journalLu(r.cfg.Serveur) {
			l.majRepli(r, RepliInutile, nil)
			continue
		}
		if r.nommes == nil {
			r.nommes = map[string]bool{}
		}
		etat, sites := lirePage(ctx, client, r.u, r.cfg.Serveur, r.nommes)
		if etat != RepliLu {
			l.opt.Journal.Debug("trafic web : page de métriques non lue", "adresse", r.u.Redacted(), "etat", etat)
		}
		l.majRepli(r, etat, sites)
	}
}

func (l *Lecteur) majRepli(r *etatRepli, etat string, sites []siteRepli) {
	l.mu.Lock()
	r.etat, r.sites = etat, sites
	l.mu.Unlock()
}

// journalLu : une source de ce serveur a au moins une ligne reconnue.
// Nginx Proxy Manager compte comme nginx (même stub_status).
func (l *Lecteur) journalLu(serveur string) bool {
	l.mu.Lock()
	srcs := make([]*source, 0, len(l.sources))
	for _, s := range l.sources {
		if s.serveur == serveur || (serveur == "nginx" && s.serveur == "npm") {
			srcs = append(srcs, s)
		}
	}
	l.mu.Unlock()
	for _, s := range srcs {
		s.mu.Lock()
		lu := s.reconnues > 0
		s.mu.Unlock()
		if lu {
			return true
		}
	}
	return false
}

// lirePage : GET borné puis lecture selon le serveur. nommes : sites
// publiés sous leur nom (voir finirSites ; nil : aucun encore).
func lirePage(ctx context.Context, client *http.Client, u *url.URL, serveur string, nommes map[string]bool) (string, []siteRepli) {
	ctx, fin := context.WithTimeout(ctx, delaiRepli)
	defer fin()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return RepliInjoignable, nil
	}
	req.Header.Set("Accept", "text/plain")
	resp, err := client.Do(req)
	if err != nil {
		return RepliInjoignable, nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return RepliInjoignable, nil
	}
	corps := &lecteurBorne{r: resp.Body, reste: tailleMaxRepli}
	var sites []siteRepli
	switch serveur {
	case "nginx":
		sites, err = lireStubStatus(corps)
	default:
		sites, err = lireMetriquesWeb(corps, serveur, nommes)
	}
	switch {
	case corps.depasse:
		return RepliTropGrand, nil
	case err != nil:
		return RepliIllisible, nil
	}
	return RepliLu, sites
}

// lecteurBorne : comme io.LimitReader, mais dit si la borne est atteinte.
type lecteurBorne struct {
	r       io.Reader
	reste   int64
	depasse bool
}

func (b *lecteurBorne) Read(p []byte) (int, error) {
	if b.reste <= 0 {
		b.depasse = true
		return 0, io.EOF
	}
	if int64(len(p)) > b.reste {
		p = p[:b.reste]
	}
	n, err := b.r.Read(p)
	b.reste -= int64(n)
	return n, err
}

var errPageVide = errors.New("aucune métrique attendue")

// lireStubStatus : page « Active connections: 2 / server accepts handled
// requests / 16630948 16630948 31070465 / Reading… ». Seul le troisième
// nombre (requêtes) est gardé, compté en « autre » (pas de code).
func lireStubStatus(r io.Reader) ([]siteRepli, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 512), 4096)
	entete := false
	for sc.Scan() {
		ligne := strings.TrimSpace(sc.Text())
		if entete {
			champs := strings.Fields(ligne)
			if len(champs) != 3 {
				break
			}
			n, err := strconv.ParseUint(champs[2], 10, 64)
			if err != nil {
				break
			}
			s := siteRepli{site: SiteSansNom}
			s.requetes[4] = float64(n)
			return []siteRepli{s}, nil
		}
		entete = strings.HasPrefix(ligne, "server accepts handled requests")
	}
	return nil, errPageVide
}

// --- Format texte de Prometheus ------------------------------------------------------------

// serieProm : une ligne « nom{étiquettes} valeur ».
type serieProm struct {
	nom    string
	etiq   map[string]string
	valeur float64
}

// lireLigneProm : découpe une ligne ; ok = false pour un commentaire ou
// une ligne mal formée (ignorée). etiq est vidée puis remplie (une seule
// table pour toute la page : pas d'allocation par ligne).
func lireLigneProm(ligne string, garder func(string) bool, etiq map[string]string) (serieProm, bool) {
	var s serieProm
	if ligne == "" || ligne[0] == '#' {
		return s, false
	}
	i := strings.IndexAny(ligne, "{ ")
	if i <= 0 {
		return s, false
	}
	s.nom = ligne[:i]
	if !garder(s.nom) {
		return s, false
	}
	clear(etiq)
	s.etiq = etiq
	reste := ligne[i:]
	if reste[0] == '{' {
		var ok bool
		reste, ok = lireEtiquettes(reste[1:], etiq)
		if !ok {
			return s, false
		}
	}
	reste = strings.TrimLeft(reste, " ")
	if j := strings.IndexByte(reste, ' '); j >= 0 {
		reste = reste[:j] // horodatage facultatif
	}
	v, err := strconv.ParseFloat(reste, 64)
	if err != nil || v != v || v < 0 { // NaN ou négatif : ignoré
		return s, false
	}
	s.valeur = v
	return s, true
}

// lireEtiquettes : « a="x",b="y\"z"} reste » → étiquettes, reste. 20
// étiquettes au plus (une ligne n'en a jamais autant).
func lireEtiquettes(t string, etiq map[string]string) (string, bool) {
	for {
		t = strings.TrimLeft(t, " ,")
		if t == "" {
			return "", false
		}
		if t[0] == '}' {
			return t[1:], true
		}
		eg := strings.IndexByte(t, '=')
		if eg <= 0 || eg+1 >= len(t) || t[eg+1] != '"' || len(etiq) >= 20 {
			return "", false
		}
		nom := strings.TrimSpace(t[:eg])
		t = t[eg+2:]
		// Cas courant : pas d'échappement, la valeur est une sous-chaîne.
		fin := strings.IndexByte(t, '"')
		if fin < 0 {
			return "", false
		}
		if strings.IndexByte(t[:fin], '\\') < 0 {
			etiq[nom] = t[:fin]
			t = t[fin+1:]
			continue
		}
		var v strings.Builder
		fini := false
		for j := 0; j < len(t); j++ {
			c := t[j]
			if c == '\\' && j+1 < len(t) {
				j++
				if t[j] == 'n' {
					v.WriteByte('\n')
				} else {
					v.WriteByte(t[j])
				}
				continue
			}
			if c == '"' {
				t, fini = t[j+1:], true
				break
			}
			v.WriteByte(c)
		}
		if !fini {
			return "", false
		}
		etiq[nom] = v.String()
	}
}

// --- Traefik et Caddy ----------------------------------------------------------------------

// accumul : compteurs d'un site dans un groupe (niveau Traefik, handler
// Caddy), avant le choix du groupe.
type accumul struct {
	siteRepli
	// Requêtes par classe, comptées de deux façons : les séries
	// « requests_total » et « …_duration_seconds_count ». Une page a les
	// deux ; choisirRequetes en garde une seule, à la fin de la lecture.
	parTotal, parDuree [len(classes)]float64
	parBorne           map[float64]float64 // seaux du serveur web : borne → cumul
}

// niveauxTraefik : du plus fin au plus grossier ; le premier présent est
// pris (les routeurs demandent addRoutersLabels).
var niveauxTraefik = []string{"router", "service", "entrypoint"}

// lireMetriquesWeb : page Prometheus de Traefik ou de Caddy. nommes :
// voir finirSites.
func lireMetriquesWeb(r io.Reader, serveur string, nommes map[string]bool) ([]siteRepli, error) {
	prefixe := "traefik_"
	if serveur == "caddy" {
		prefixe = "caddy_http_"
	}
	garder := func(nom string) bool { return strings.HasPrefix(nom, prefixe) }
	type cle struct{ groupe, site string }
	acc := map[cle]*accumul{}
	etiq := make(map[string]string, 8)
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 4096), ligneMaxRepli)
	for sc.Scan() {
		s, ok := lireLigneProm(sc.Text(), garder, etiq)
		if !ok {
			continue
		}
		groupe, site, mesure, ok := classerSerie(serveur, s)
		if !ok || !mesuresGardees[mesure] {
			continue
		}
		k := cle{groupe, site}
		a := acc[k]
		if a == nil {
			if len(acc) >= 4*MaxSites*len(niveauxTraefik) {
				continue // page démesurée : le reste est ignoré
			}
			a = &accumul{siteRepli: siteRepli{site: site}, parBorne: map[float64]float64{}}
			acc[k] = a
		}
		ajouterSerie(a, mesure, s)
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if len(acc) == 0 {
		return nil, errPageVide
	}
	for _, a := range acc {
		a.choisirRequetes()
	}
	// Choix du groupe.
	gardes := map[string]*accumul{}
	if serveur == "traefik" {
		for _, niv := range niveauxTraefik {
			for k, a := range acc {
				if k.groupe == niv {
					gardes[k.site] = a
				}
			}
			if len(gardes) > 0 {
				break
			}
		}
	} else {
		// Caddy compte une requête dans chaque handler traversé
		// (subroute, reverse_proxy…) : par site, le handler qui en a le
		// plus.
		for k, a := range acc {
			if g := gardes[k.site]; g == nil || total(a) > total(g) {
				gardes[k.site] = a
			}
		}
	}
	return finirSites(gardes, nommes), nil
}

// mesuresGardees : séries lues (fin du nom, après traefik_<niveau>_ ou
// caddy_http_) ; les autres (requêtes en cours, erreurs…) sont ignorées.
var mesuresGardees = map[string]bool{"requests_total": true, "request_duration_seconds_bucket": true,
	"request_duration_seconds_sum": true, "request_duration_seconds_count": true,
	"responses_bytes_total": true, "requests_bytes_total": true,
	"response_size_bytes_sum": true, "request_size_bytes_sum": true}

// classerSerie : groupe, site et mesure d'une série ; ok = false pour une
// série qui ne sert pas.
func classerSerie(serveur string, s serieProm) (groupe, site, mesure string, ok bool) {
	nom := s.nom
	if serveur == "traefik" {
		for _, niv := range niveauxTraefik {
			p := "traefik_" + niv + "_"
			if !strings.HasPrefix(nom, p) {
				continue
			}
			mesure = strings.TrimPrefix(nom, p)
			switch niv {
			case "router", "service":
				site = nomRouteur(s.etiq[niv])
				if site == "" {
					return "", "", "", false
				}
			default:
				site = SiteSansNom
			}
			return niv, site, mesure, true
		}
		return "", "", "", false
	}
	mesure = strings.TrimPrefix(nom, "caddy_http_")
	site = strings.ToLower(s.etiq["host"])
	if site == "" {
		site = s.etiq["server"]
	}
	if site == "" || len(site) > 100 {
		site = SiteSansNom
	}
	return s.etiq["handler"], site, mesure, true
}

// ajouterSerie : une série dans les compteurs d'un site.
func ajouterSerie(a *accumul, mesure string, s serieProm) {
	classe := func() int {
		code, _ := strconv.Atoi(s.etiq["code"])
		return classeDe(&Requete{Code: code})
	}
	// Connexions longues (SPEC § 445) : leur durée n'est pas un temps de
	// réponse. Traefik les reconnaît lui-même (étiquette « protocol »).
	longue := s.etiq["code"] == "101" || s.etiq["protocol"] == "websocket" || s.etiq["protocol"] == "sse"
	switch mesure {
	case "requests_total":
		a.parTotal[classe()] += s.valeur
	case "request_duration_seconds_bucket":
		if longue {
			return
		}
		le := s.etiq["le"]
		b, err := strconv.ParseFloat(le, 64)
		if err != nil {
			return
		}
		if _, deja := a.parBorne[b]; deja || len(a.parBorne) < 64 {
			a.parBorne[b] += s.valeur
		}
		a.avecDuree = true
	case "request_duration_seconds_sum":
		if !longue {
			a.somme += s.valeur
		}
	case "request_duration_seconds_count":
		if !longue {
			a.nb += s.valeur
		}
		a.parDuree[classe()] += s.valeur
	case "responses_bytes_total", "response_size_bytes_sum":
		a.envoye += s.valeur
	case "requests_bytes_total", "request_size_bytes_sum":
		a.recu += s.valeur
	}
}

// choisirRequetes : le compte de requêtes gardé pour ce site. Bug n° 25 du
// 25/12 : les deux séries étaient lues dans l'ordre de la page, et
// « request_duration… » vient avant « requests_total » : requêtes comptées
// deux fois (Traefik) ou une seconde fois en « autre » (Caddy, dont
// « requests_total » n'a pas de code).
func (a *accumul) choisirRequetes() {
	// parCode : un compte dont au moins une série porte un code HTTP.
	parCode := func(r [len(classes)]float64) bool { return somme(r) > r[classeSansCode] }
	a.requetes = a.parTotal
	if somme(a.parTotal) == 0 || (!parCode(a.parTotal) && parCode(a.parDuree)) {
		a.requetes = a.parDuree
	}
}

// classeSansCode : classe d'une requête sans code HTTP connu (« autre »).
var classeSansCode = classeDe(&Requete{})

func somme(r [len(classes)]float64) float64 {
	var t float64
	for _, n := range r {
		t += n
	}
	return t
}

func total(a *accumul) float64 { return somme(a.requetes) }

// finirSites : seaux ramenés aux nôtres, 50 sites au plus (le reste dans
// « autres »), tri par nom.
//
// nommes : sites déjà publiés sous leur nom, gardés d'une lecture à
// l'autre (complété ici ; nil : aucun, rien n'est retenu). Revue du 17/12 :
// avant, les 50 premiers étaient choisis à chaque lecture d'après leur
// trafic ; quand le classement changeait, un site passait de « autres » à
// son nom (ou l'inverse) et le compteur « autres » baissait : le serveur y
// voyait une remise à zéro (fausse pointe de trafic). Maintenant, un site
// nommé une fois le reste ; un site nouveau prend une place libre (les
// plus gros d'abord), sinon il va dans « autres », pour toujours.
func finirSites(gardes map[string]*accumul, nommes map[string]bool) []siteRepli {
	if nommes == nil {
		nommes = map[string]bool{}
	}
	liste := make([]*accumul, 0, len(gardes))
	for _, a := range gardes {
		if a.avecDuree {
			a.cumul, a.bornes = ramenerSeaux(a.parBorne, a.nb)
		}
		liste = append(liste, a)
	}
	sort.Slice(liste, func(i, j int) bool {
		if ti, tj := total(liste[i]), total(liste[j]); ti != tj {
			return ti > tj
		}
		return liste[i].site < liste[j].site
	})
	// Places libres : données aux sites nouveaux, les plus gros d'abord.
	for _, a := range liste {
		if len(nommes) >= MaxSites {
			break
		}
		nommes[a.site] = true
	}
	out := make([]siteRepli, 0, min(len(liste), MaxSites+1))
	var autres *siteRepli
	for _, a := range liste {
		if nommes[a.site] {
			out = append(out, a.siteRepli)
			continue
		}
		if autres == nil {
			out = append(out, siteRepli{site: SiteAutres, avecDuree: true, bornes: nbBornes})
			autres = &out[len(out)-1]
		}
		for c := range autres.requetes {
			autres.requetes[c] += a.requetes[c]
		}
		autres.envoye += a.envoye
		autres.recu += a.recu
		autres.somme += a.somme
		autres.nb += a.nb
		autres.avecDuree = autres.avecDuree && a.avecDuree
		if a.avecDuree {
			autres.bornes = min(autres.bornes, a.bornes)
		}
		for c := range autres.cumul {
			autres.cumul[c] += a.cumul[c]
		}
	}
	slices.SortFunc(out, func(a, b siteRepli) int { return strings.Compare(a.site, b.site) })
	return out
}

// ramenerSeaux : cumul aux bornes du serveur web → cumul à nos bornes, par
// interpolation linéaire (comme histogram_quantile). Au-delà de la plus
// grande borne finie du serveur, le cumul reste celui de cette borne. Une
// somme de compteurs à coefficients fixes : le résultat ne décroît pas
// d'un relevé à l'autre. Second résultat : nombre de nos bornes à envoyer ;
// au-delà de 2,5 s, seulement celles que le serveur web mesure (Traefik
// s'arrête souvent à 5 s : dire « plus de 30 s » serait faux, SPEC § 445).
func ramenerSeaux(bornes map[float64]float64, nb float64) ([nbBornes + 1]float64, int) {
	var out [nbBornes + 1]float64
	utiles := nbCourtes
	type point struct{ b, c float64 }
	pts := []point{{0, 0}}
	for b, c := range bornes {
		if b > 0 && b < 1e300 { // +Inf à part
			pts = append(pts, point{b, c})
		}
	}
	sort.Slice(pts, func(i, j int) bool { return pts[i].b < pts[j].b })
	for i, x := range seaux {
		if i >= nbCourtes && x <= pts[len(pts)-1].b {
			utiles = i + 1
		}
		j := sort.Search(len(pts), func(k int) bool { return pts[k].b >= x })
		switch {
		case j == len(pts):
			out[i] = pts[len(pts)-1].c
		case pts[j].b == x || j == 0:
			out[i] = pts[j].c
		default:
			p, q := pts[j-1], pts[j]
			out[i] = p.c + (q.c-p.c)*(x-p.b)/(q.b-p.b)
		}
		if out[i] > nb {
			out[i] = nb
		}
	}
	out[len(seaux)] = nb
	return out, utiles
}

// collecterReplis : trafic des pages lues, et état de chaque page.
func (l *Lecteur) collecterReplis(b *metrics.Batch) {
	if len(l.replis) == 0 {
		return
	}
	type copie struct {
		cfg   Repli
		etat  string
		sites []siteRepli
	}
	l.mu.Lock()
	cs := make([]copie, len(l.replis))
	for i, r := range l.replis {
		cs[i] = copie{r.cfg, r.etat, r.sites}
	}
	l.mu.Unlock()
	orig := metrics.L("origine", "metriques")
	for _, c := range cs {
		b.Add("mirador_web_repli_info", 1, metrics.L("serveur", c.cfg.Serveur),
			metrics.L("adresse", metrics.Propre(c.cfg.Adresse, 256)), metrics.L("etat", c.etat))
		for _, s := range c.sites {
			site, sv := metrics.L("site", s.site), metrics.L("serveur", c.cfg.Serveur)
			for i, n := range s.requetes {
				if n > 0 || (i < 4 && c.cfg.Serveur != "nginx") {
					b.Add("mirador_web_requetes_total", n, site, sv, metrics.L("classe", classes[i]), orig)
				}
			}
			if c.cfg.Serveur != "nginx" {
				b.Add("mirador_web_octets_total", s.envoye, site, sv, metrics.L("sens", "envoye"), orig)
				b.Add("mirador_web_octets_total", s.recu, site, sv, metrics.L("sens", "recu"), orig)
			}
			if !s.avecDuree || s.nb == 0 {
				continue
			}
			for i, n := range s.cumul {
				if i >= s.bornes && i < nbBornes {
					continue
				}
				b.Add("mirador_web_duree_secondes_bucket", n, site, sv, metrics.L("le", textesSeaux[i]), orig)
			}
			b.Add("mirador_web_duree_secondes_sum", s.somme, site, sv, orig)
			b.Add("mirador_web_duree_secondes_count", s.nb, site, sv, orig)
		}
	}
}

// preparerReplis : adresses relues (déjà validées par la configuration ;
// une adresse mal formée est ignorée et notée dans le journal).
func preparerReplis(rs []Repli, journal *slog.Logger) []*etatRepli {
	var out []*etatRepli
	vus := map[string]bool{}
	for _, r := range rs {
		u, err := url.Parse(r.Adresse)
		if err != nil || u.Scheme != "http" || u.User != nil || vus[r.Adresse] || len(out) >= 5 {
			journal.Warn("trafic web : page de métriques ignorée", "serveur", r.Serveur)
			continue
		}
		switch r.Serveur {
		case "traefik", "caddy", "nginx":
		default:
			journal.Warn("trafic web : page de métriques ignorée", "serveur", r.Serveur)
			continue
		}
		vus[r.Adresse] = true
		out = append(out, &etatRepli{cfg: r, u: u, etat: RepliAttente})
	}
	return out
}
