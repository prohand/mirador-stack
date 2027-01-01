// SPDX-License-Identifier: GPL-3.0-or-later

package webtrafic

import (
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"mirador-stack/internal/agent/metrics"
	"mirador-stack/internal/protocole"
)

// Compteurs par site (SPEC § 219.3), envoyés à chaque relevé comme des
// compteurs Prometheus (cumulés depuis le démarrage de l'agent) :
//   - mirador_web_requetes_total{site, serveur, classe} : 2xx…5xx, autre, tcp ;
//   - mirador_web_octets_total{site, serveur, sens} : envoye, recu ;
//   - mirador_web_duree_secondes_bucket{site, serveur, le}, _sum, _count :
//     12 seaux fixes (médiane, p95, p99 calculés par le serveur) ;
//   - si le journal dit qui a répondu (SPEC § 599) :
//     mirador_web_app_secondes_total{part} : temps pris par l'application, et
//     temps total des mêmes requêtes ; mirador_web_5xx_total{origine} :
//     rendues par l'application, par le proxy seul, ou application muette.
// Une ligne n'est jamais envoyée telle quelle.

// Bornes (protection mémoire et nombre de séries).
const (
	// MaxSites : sites par agent. Au-delà, le trafic va dans « autres ».
	MaxSites = 50
	// oubliSite : un site sans requête depuis 24 h est oublié (place rendue).
	oubliSite = 24 * time.Hour
)

// SiteAutres : trafic des sites au-delà de MaxSites, ou d'un nom jamais
// servi (Host inventé par un robot).
const SiteAutres = "autres"

// SiteSansNom : format sans nom d'hôte ni routeur (common, combined).
const SiteSansNom = "-"

// seaux : bornes hautes des seaux de durée, en secondes. 9 avec +Inf
// (mesure du 13/12 : les seaux font l'essentiel des séries d'un site ;
// 5 s et 10 s retirés, au-delà de 2,5 s tout est « lent », seuil proposé
// 800 ms). Les mêmes pour le direct : protocole.DirectWebBornes.
//
// 5, 10 et 30 s remis le 27/12 (SPEC § 445) : tout ce qui dépassait 2,5 s
// s'affichait « 2,5 s », impossible de voir la vraie lenteur.
var seaux = func() (out [nbBornes]float64) {
	n := copy(out[:], protocole.DirectWebBornes[:])
	copy(out[n:], protocole.DirectWebBornesLongues[:])
	return out
}()

const (
	nbCourtes = protocole.DirectWebNbSeaux - 1 // bornes jusqu'à 2,5 s
	nbBornes  = nbCourtes + protocole.DirectWebNbLongs
)

// tempsReponse : la durée est-elle un temps de réponse ? Pas pour un
// WebSocket (code 101, ou CONNECT en HTTP/2) : c'est alors la durée de toute
// la connexion, des minutes ou des heures (SPEC § 445). La requête, elle,
// reste comptée. Ni pour un agent mirador qui demande sa configuration : le
// serveur garde exprès sa demande ouverte 40 s (SPEC § 463). Ni pour une page
// de mirador qui se met à jour toute seule (SPEC § 542).
func tempsReponse(r *Requete) bool {
	return r.Duree >= 0 && r.Code != 101 && r.Methode != "CONNECT" && !strings.HasSuffix(r.Chemin, protocole.CheminConfig) &&
		!protocole.FluxConsole(r.Chemin)
}

// textesSeaux : étiquettes « le » (format Prometheus), dernier = +Inf.
var textesSeaux = func() []string {
	out := make([]string, 0, len(seaux)+1)
	for _, s := range seaux {
		out = append(out, strconv.FormatFloat(s, 'g', -1, 64))
	}
	return append(out, "+Inf")
}()

// classes : familles de code, dans l'ordre de l'envoi.
var classes = [...]string{"2xx", "3xx", "4xx", "5xx", "autre", "tcp"}

func classeDe(r *Requete) int {
	switch {
	case r.TCP:
		return 5
	case r.Code >= 200 && r.Code < 300:
		return 0
	case r.Code >= 300 && r.Code < 400:
		return 1
	case r.Code >= 400 && r.Code < 500:
		return 2
	case r.Code >= 500 && r.Code < 600:
		return 3
	}
	return 4
}

// statSite : compteurs d'un site pour un type de serveur.
type statSite struct {
	requetes       [len(classes)]uint64
	envoye, recu   uint64
	duree          [nbBornes + 1]uint64 // non cumulés (cumulés à l'envoi)
	sommeDuree     float64
	nbDuree        uint64
	origine        bool                         // le journal dit qui a répondu
	appVue         bool                         // le journal donne le temps de l'application
	app, mesure    float64                      // secondes : application, et total des mêmes requêtes
	e5xx           [protocole.NbOrigines]uint64 // 5xx par origine
	derniere       time.Time
	cleSite, cleSv string
}

// Compteurs : tous les sites de la machine. Sûr entre goroutines.
type Compteurs struct {
	mu         sync.Mutex
	sites      map[[2]string]*statSite // {site, serveur}
	nbNoms     int                     // sites nommés gardés (borne MaxSites)
	maintenant func() time.Time
}

// NouveauxCompteurs : compteurs vides.
func NouveauxCompteurs() *Compteurs {
	return &Compteurs{sites: map[[2]string]*statSite{}, maintenant: time.Now}
}

// siteDe : nom du site d'une requête. Le nom demandé (Host), sinon le
// routeur (Traefik) ou le frontend (HAProxy), sinon « - ».
func siteDe(r *Requete) string {
	if r.Hote != "" {
		return r.Hote
	}
	if r.Routeur != "" {
		return r.Routeur
	}
	return SiteSansNom
}

// Ajouter compte une requête ; renvoie le nom sous lequel le site est
// compté (« autres » au-delà de 50 sites ou pour un nom jamais servi).
func (c *Compteurs) Ajouter(r *Requete, serveur string) string {
	nom := siteDe(r)
	cl := classeDe(r)
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.site(nom, serveur, cl)
	s.requetes[cl]++
	if r.Envoye > 0 {
		s.envoye += uint64(r.Envoye)
	}
	if r.Recu > 0 {
		s.recu += uint64(r.Recu)
	}
	if tempsReponse(r) {
		i := sort.SearchFloat64s(seaux[:], r.Duree)
		s.duree[i]++
		s.sommeDuree += r.Duree
		s.nbDuree++
		// « Proxy seul » compris (rien dans l'application), mais seulement si
		// ce journal donne aussi le temps de l'application : sinon sa part
		// serait toujours de 0 %.
		s.appVue = s.appVue || r.DureeApp > 0
		if s.appVue && r.tempsAppConnu() {
			s.app += min(r.DureeApp, r.Duree)
			s.mesure += r.Duree
		}
	}
	if r.Origine != protocole.OrigineInconnue || r.DureeApp > 0 {
		s.origine = true
	}
	if cl == 3 {
		s.e5xx[r.Origine]++
	}
	s.derniere = c.maintenant()
	return s.cleSite
}

// site : compteurs du site. Un nom n'est gardé que s'il a été servi (code
// < 400 : un Host inventé reçoit une erreur) et s'il reste de la place ;
// sinon le trafic va dans « autres ».
func (c *Compteurs) site(nom, serveur string, classe int) *statSite {
	if s := c.sites[[2]string{nom, serveur}]; s != nil {
		return s
	}
	special := nom == SiteSansNom || nom == SiteAutres
	if !special {
		servi := classe == 0 || classe == 1 || classe == 5
		if !servi || c.nbNoms >= MaxSites {
			nom = SiteAutres
			if s := c.sites[[2]string{nom, serveur}]; s != nil {
				return s
			}
			special = true
		}
	}
	s := &statSite{cleSite: nom, cleSv: serveur}
	c.sites[[2]string{nom, serveur}] = s
	if !special {
		c.nbNoms++
	}
	return s
}

// Collecter ajoute les compteurs au lot de métriques, et oublie les sites
// sans requête depuis 24 h.
func (c *Compteurs) Collecter(b *metrics.Batch) {
	c.mu.Lock()
	defer c.mu.Unlock()
	maintenant := c.maintenant()
	cles := make([][2]string, 0, len(c.sites))
	for k, s := range c.sites {
		if maintenant.Sub(s.derniere) > oubliSite {
			delete(c.sites, k)
			if k[0] != SiteSansNom && k[0] != SiteAutres {
				c.nbNoms--
			}
			continue
		}
		cles = append(cles, k)
	}
	sort.Slice(cles, func(i, j int) bool {
		if cles[i][0] != cles[j][0] {
			return cles[i][0] < cles[j][0]
		}
		return cles[i][1] < cles[j][1]
	})
	for _, k := range cles {
		s := c.sites[k]
		site, sv := metrics.L("site", s.cleSite), metrics.L("serveur", s.cleSv)
		// Les 4 familles HTTP toujours (un taux à 0 reste lisible) ; HAProxy
		// en TCP : seulement « tcp ».
		tcp := s.requetes[5] > 0
		for i, n := range s.requetes {
			if n > 0 || (i < 4 && !tcp) {
				b.Add("mirador_web_requetes_total", float64(n), site, sv, metrics.L("classe", classes[i]))
			}
		}
		b.Add("mirador_web_octets_total", float64(s.envoye), site, sv, metrics.L("sens", "envoye"))
		b.Add("mirador_web_octets_total", float64(s.recu), site, sv, metrics.L("sens", "recu"))
		if s.origine {
			// Toujours les trois : un compteur qui apparaît à 1 ne se voit pas
			// augmenter.
			for o := protocole.OrigineApp; o < protocole.NbOrigines; o++ {
				b.Add("mirador_web_5xx_total", float64(s.e5xx[o]), site, sv, metrics.L("origine", protocole.NomsOrigines[o]))
			}
		}
		if s.nbDuree == 0 {
			continue // format sans durée : pas d'histogramme
		}
		var cumul uint64
		for i, n := range s.duree {
			cumul += n
			b.Add("mirador_web_duree_secondes_bucket", float64(cumul), site, sv, metrics.L("le", textesSeaux[i]))
		}
		b.Add("mirador_web_duree_secondes_sum", s.sommeDuree, site, sv)
		b.Add("mirador_web_duree_secondes_count", float64(s.nbDuree), site, sv)
		if s.origine {
			b.Add("mirador_web_app_secondes_total", s.app, site, sv, metrics.L("part", "application"))
			b.Add("mirador_web_app_secondes_total", s.mesure, site, sv, metrics.L("part", "total"))
		}
	}
}

// NbSites : sites suivis (mesures, tests).
func (c *Compteurs) NbSites() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.sites)
}
