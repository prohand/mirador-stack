// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/auth"
	"mirador-stack/internal/server/entrants"
	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/messagerie"
	"mirador-stack/internal/server/notif"
	"mirador-stack/internal/server/stockage"
)

// Intégrations (SPEC § 256) : page Configuration › Intégrations. Tout ce
// que mirador relève ou prévient, au même endroit, avec l'état de chacun.
//
// Lecture seule : la page lit ce que les autres pages calculent déjà (vue
// « Collecte » des collecteurs, sauvegardes, canaux, sondes…) ; rien n'est
// réglé ici, chaque carte mène à sa page de réglage. Seul choix propre à la
// page : cacher une carte (rien n'est arrêté).
//
// Coût : celui des pages lues (une vue Collecte par collecteur, la page
// Sauvegardes), à l'ouverture de la page. En fond, toutes les 2 min, le
// même calcul sans les sauvegardes écrit mirador_integration_etat (règle
// IntegrationEnErreur).

// carteIntegration : une intégration.
type carteIntegration struct {
	Cle     string // identifiant stable (cacher, série de l'alerte)
	Nom     string
	Icone   string
	Teinte  string // bleu, violet, vert, orange, rouge, gris
	Etat    string // ok, erreur, attention, vide (à configurer), eteint (désactivée)
	Chiffre string // « 11 machines » (en gras)
	Detail  string // « versions 0.7.3 (9) »
	Cause   string // ce qui ne va pas
	Pied    string // « dernière donnée il y a 12 s »
	Lien    string
	Regler  string // page de réglage, si « Ouvrir » mène ailleurs (SPEC § 584)
	Allumer bool   // service réglé puis éteint : la carte reste, avec « Allumer »
	Neuf    bool
	// Couverte : une autre règle prévient déjà (AgentMuet, SondeEnEchec,
	// règles des sauvegardes…) : pas d'IntegrationEnErreur en double.
	Couverte bool
	// Alerte : qui prévient (page seulement, SPEC § 259.1).
	Alerte alerteCarte
	// Testable : bouton « Tester » ; Confirmer : question posée avant
	// (webhook entrant : la fausse alerte part vers les notifications).
	Testable  bool
	Confirmer string
}

// TexteEtat : libellé de la pastille.
func (k carteIntegration) TexteEtat() string {
	switch k.Etat {
	case "erreur":
		return "en erreur"
	case "attention":
		return "à regarder"
	case "vide":
		return "à configurer"
	case "eteint":
		if k.Allumer {
			return "éteinte"
		}
		return "désactivée"
	}
	return "active"
}

// Filtres : groupes de la carte pour les onglets (toutes, actives…).
func (k carteIntegration) Filtres() string {
	switch k.Etat {
	case "erreur", "attention":
		return "probleme"
	case "vide", "eteint":
		return "vide"
	}
	return "active"
}

type familleIntegration struct {
	Titre, Sous string
	Cartes      []carteIntegration
	// Page seulement (retour du 21/12, SPEC § 258) : cartes « à configurer »
	// ou désactivées, montrées à part en tuiles courtes sous les autres ;
	// comptes de la famille pour la ligne de titre.
	Proposees                   []carteIntegration
	NbOk, NbErreur, NbAttention int
	// Ancre (#famille-…) pour le sommaire, et avis propre à la famille
	// (ex. aucun canal de notification réglé) ; retour du 21/12, § 258.7.
	Ancre, Avis string
}

type donneesIntegrations struct {
	Familles                          []familleIntegration
	NbActives, NbErreur, NbAttention  int
	NbVides                           int
	TexteErreur, TexteAttention       string
	Masquees                          []carteIntegration
	Filtre                            string // ?voir=probleme|active|vide
	Q                                 string
	ProblemesCaches, VidesCachees, Nb int
	NbEteintes                        int // désactivées (onglet « À configurer » avec les vides)
	// Suggestions : logiciels repérés par les agents, carte pas encore
	// réglée (SPEC § 259.3).
	Suggestions []suggestionIntegration
}

// integrationsMasquees : cartes cachées par ce compte (SPEC § 259.4 ;
// avant : une liste commune à tous les comptes).
func (c *Console) integrationsMasquees(ctx context.Context, compte int64) map[string]bool {
	m, _ := c.integrationsMasqueesSur(ctx, compte)
	return m
}

// integrationsMasqueesSur : à utiliser avant d'écrire (voir reglage_sur.go).
func (c *Console) integrationsMasqueesSur(ctx context.Context, compte int64) (map[string]bool, error) {
	var l []string
	brut, err := auth.IntegrationsCachees(ctx, c.db, compte)
	if err == nil && brut != "" {
		_ = json.Unmarshal([]byte(brut), &l) // illisible : rien de caché, sans gravité
	}
	m := map[string]bool{}
	for _, k := range l {
		m[k] = true
	}
	return m, errReglage(err)
}

func (c *Console) pageIntegrations(q *req) {
	d := c.calculerIntegrations(q.r.Context(), q, true)
	masq := c.integrationsMasquees(q.r.Context(), q.s.UtilisateurID)
	d.Filtre = q.r.URL.Query().Get("voir")
	d.Q = strings.ToLower(strings.TrimSpace(q.r.URL.Query().Get("q")))
	if len(d.Q) > 60 {
		d.Q = couperUTF8(d.Q, 60)
	}
	regles, _ := alertes.ListerRegles(q.r.Context(), c.db)
	// Pas de suggestion pendant une recherche ni sur l'onglet des problèmes.
	if d.Q == "" && (d.Filtre == "" || d.Filtre == "vide") {
		d.Suggestions = c.suggestionsIntegrations(q.r.Context(), q, d, masq)
	}
	var familles []familleIntegration
	for i, f := range d.Familles {
		f.Ancre = "famille-" + strconv.Itoa(i+1)
		f.Avis = avisFamille(q, f)
		var gardees []carteIntegration
		for _, k := range f.Cartes {
			if masq[k.Cle] {
				d.Masquees = append(d.Masquees, k)
				continue
			}
			if d.Filtre != "" && k.Filtres() != d.Filtre {
				continue
			}
			if d.Q != "" && !strings.Contains(strings.ToLower(k.Nom+" "+k.Chiffre+" "+k.Detail+" "+f.Titre), d.Q) {
				continue
			}
			if k.Etat != "vide" && k.Etat != "eteint" {
				k.Alerte = resumerAlertes(q, k, regles)
			}
			if k.Testable = testable(k); k.Testable {
				if _, wh := idWebhookCarte(k.Cle); wh {
					k.Confirmer = q.T("Ouvrir une fausse alerte sur ce webhook ? Elle passe par les notifications comme une vraie, puis se ferme seule dans 3 min.")
				}
			}
			gardees = append(gardees, k)
		}
		if len(gardees) > 0 {
			f.Cartes, f.Proposees = rangerCartes(gardees)
			for _, k := range f.Cartes {
				switch k.Etat {
				case "erreur":
					f.NbErreur++
				case "attention":
					f.NbAttention++
				case "eteint":
				default:
					f.NbOk++
				}
			}
			familles = append(familles, f)
		}
	}
	d.Familles = familles
	c.rendre(q, "integrations", "Intégrations", "integrations", d)
}

// postIntegrations : cacher ou remontrer une carte (pour ce compte), ou
// tester une intégration.
func (c *Console) postIntegrations(q *req) {
	ctx := q.r.Context()
	f := q.r.PostForm
	cle := strings.TrimSpace(f.Get("cle"))
	if f.Get("action") == "tester" {
		msg, err := c.testerIntegration(q, cle)
		c.retour(q, "/integrations", err, msg)
		return
	}
	if f.Get("action") == "allumer" {
		c.retour(q, "/integrations", c.allumerService(q, cle), texteService(true))
		return
	}
	masq, err := c.integrationsMasqueesSur(ctx, q.s.UtilisateurID)
	if err != nil {
		c.retour(q, "/integrations", err, "")
		return
	}
	switch f.Get("action") {
	case "masquer":
		if cle == "" || len(cle) > 60 {
			c.retour(q, "/integrations", errIntegrationInconnue, "")
			return
		}
		masq[cle] = true
	case "montrer":
		delete(masq, cle)
	case "tout_montrer":
		masq = map[string]bool{}
	}
	l := make([]string, 0, len(masq))
	for k := range masq {
		l = append(l, k)
	}
	sort.Strings(l)
	brut, _ := json.Marshal(l)
	if len(l) == 0 {
		brut = nil
	}
	err = auth.DefinirIntegrationsCachees(ctx, c.db, q.s.UtilisateurID, string(brut))
	c.retour(q, "/integrations", err, "carte cachée ou remontrée pour votre compte (rien n'est arrêté)")
}

// testable : la carte a-t-elle un bouton « Tester » (SPEC § 259.2) ?
// Canaux de notification, battement de vie, webhooks entrants réglés.
func testable(k carteIntegration) bool {
	if k.Etat == "vide" || k.Etat == "eteint" {
		return false
	}
	_, wh := idWebhookCarte(k.Cle)
	return strings.HasPrefix(k.Cle, "canal-") || k.Cle == "battement" || wh
}

// idWebhookCarte : « webhook-12 » → 12.
func idWebhookCarte(cle string) (int64, bool) {
	s, ok := strings.CutPrefix(cle, "webhook-")
	if !ok {
		return 0, false
	}
	id, err := strconv.ParseInt(s, 10, 64)
	return id, err == nil && id > 0
}

// testerIntegration : « Tester » d'une carte (SPEC § 259.2).
//   - canal : un message d'essai, comme « Tester » dans Réglages ›
//     Notifications (résultat noté là-bas) ;
//   - battement de vie : un battement envoyé tout de suite ;
//   - webhook entrant : une fausse alerte ouverte comme si l'outil
//     l'avait envoyée, fermée seule après 3 min (entrants.Essai).
//
// Rien d'autre n'est possible : la clé est comparée à ces trois formes.
// Audité (qui a déclenché un message vers l'extérieur).
func (c *Console) testerIntegration(q *req, cle string) (string, error) {
	ctx := q.r.Context()
	var msg string
	switch id, wh := idWebhookCarte(cle); {
	case strings.HasPrefix(cle, "canal-"):
		canal := strings.TrimPrefix(cle, "canal-")
		if _, err := notif.DemanderTest(ctx, c.db, canal, q.t); err != nil {
			return "", err
		}
		msg = q.Tf("message d'essai demandé sur %s : il arrive dans quelques secondes (résultat dans Réglages › Notifications)", canal)
	case cle == "battement":
		if c.opt.Postier == nil {
			return "", errors.New("service de notification absent")
		}
		if err := c.opt.Postier.TesterHeartbeat(ctx); err != nil {
			return "", err
		}
		msg = q.T("battement envoyé : le service a répondu")
	case wh:
		if !c.hooks.permis("w:"+strconv.FormatInt(id, 10), q.t) {
			return "", errors.New("trop d'essais pour ce webhook : attendre une minute")
		}
		w, err := entrants.Lire(ctx, c.db, id)
		if err != nil {
			return "", errIntegrationInconnue
		}
		if err := entrants.Essai(ctx, c.db, w, q.T("Essai depuis Mirador : tout va bien, rien à faire"), q.t); err != nil {
			return "", err
		}
		c.ecrireAlertesEntrantes(ctx, nil, q.t)
		msg = q.Tf("fausse alerte ouverte sur « %s » : elle passe par les notifications et se ferme seule dans 3 min", w.Nom)
	default:
		return "", errIntegrationInconnue
	}
	_ = Auditer(ctx, c.db, q.qui(), "integration_testee", cle, "", "", q.ip.String(), q.t)
	return msg, nil
}

var errIntegrationInconnue = errors.New("intégration inconnue")

// --- Calcul ------------------------------------------------------------------------------

// calculerIntegrations : toutes les familles. avecSauvegardes faux (calcul
// de fond) : sans la page Sauvegardes, couverte par ses propres règles.
func (c *Console) calculerIntegrations(ctx context.Context, q *req, avecSauvegardes bool) donneesIntegrations {
	t := q.t
	machines, _ := c.machines(ctx)
	var collecteurs, agents, directs []flotte.InfoMachine
	for _, m := range machines {
		if m.Statut != "approuvee" {
			continue
		}
		switch {
		case m.Type == "collecteur":
			collecteurs = append(collecteurs, m)
		case m.Type == "agent" && m.Version != "":
			agents = append(agents, m)
		case m.Type == "agent" && m.TokensActifs > 0:
			directs = append(directs, m)
		}
	}
	vues := make([]vueCollecte, len(collecteurs))
	for i, m := range collecteurs {
		eqs, _ := flotte.EquipementsDe(ctx, c.db, m.ID)
		vues[i] = c.collecteDe(ctx, m, eqs, c.syslogAvecAvancementL(ctx, m, t, q.l), c.snmpDe(ctx, m), "", "", "", t).enLangue(q.l)
	}
	r, _ := notif.LireReglages(ctx, c.db)
	var d donneesIntegrations
	d.Familles = []familleIntegration{
		{Titre: "Agents", Sous: "sur les machines", Cartes: c.cartesAgents(ctx, q, agents, directs)},
		{Titre: "Réseau", Sous: "relevé par un collecteur", Cartes: c.cartesReseau(q, collecteurs, vues)},
		{Titre: "Hyperviseurs", Sous: "machines virtuelles et conteneurs", Cartes: c.cartesHyperviseurs(ctx, q, collecteurs, vues)},
	}
	if avecSauvegardes && c.sauvegardesActif() {
		d.Familles = append(d.Familles, familleIntegration{Titre: "Sauvegardes", Sous: "travaux et dernières réussites",
			Cartes: c.cartesSauvegardes(q, collecteurs, vues)})
	}
	d.Familles = append(d.Familles,
		familleIntegration{Titre: "Adresses (IPAM)", Cartes: c.cartesAdresses(ctx, q, collecteurs, vues, agents)},
		familleIntegration{Titre: "Sources de données", Cartes: c.cartesSources(ctx, q, collecteurs, vues)},
		familleIntegration{Titre: "Messagerie", Cartes: c.cartesMail(q)},
		familleIntegration{Titre: "Tunnels", Cartes: c.cartesTunnels(q)},
		familleIntegration{Titre: "Protection", Cartes: c.cartesCrowdsec(q)},
		familleIntegration{Titre: "Notifications", Sous: "vers vous", Cartes: c.cartesNotifications(q, r)},
		familleIntegration{Titre: "Vers Mirador", Sous: "d'autres outils envoient leurs alertes", Cartes: c.cartesEntrants(ctx, q)},
		familleIntegration{Titre: "Connexion", Cartes: c.cartesConnexion(ctx)},
	)
	for _, f := range d.Familles {
		for _, k := range f.Cartes {
			switch k.Etat {
			case "ok":
				d.NbActives++
			case "erreur":
				d.NbErreur++
				if d.TexteErreur == "" {
					d.TexteErreur = k.Nom + premierTexte(texteSi(k.Cause != "", q.T(" : ")+k.Cause), "")
				}
			case "attention":
				d.NbAttention++
				if d.TexteAttention == "" {
					d.TexteAttention = k.Nom + premierTexte(texteSi(k.Cause != "", q.T(" : ")+k.Cause), "")
				}
			case "vide":
				d.NbVides++
			case "eteint":
				d.NbEteintes++
			}
		}
	}
	return d
}

// avisFamille : ce qui manque à toute une famille, montré sous son titre.
// Notifications sans aucun canal actif : mirador calcule les alertes mais ne
// peut prévenir personne (le reste de la page ne le disait pas).
func avisFamille(q *req, f familleIntegration) string {
	if f.Titre != "Notifications" {
		return ""
	}
	for _, k := range f.Cartes {
		// Seuls les canaux comptent (« Battement de vie » n'en est pas un).
		if strings.HasPrefix(k.Cle, "canal-") && k.Etat != "vide" && k.Etat != "eteint" {
			return ""
		}
	}
	return q.T("Aucun canal réglé : les alertes sont calculées mais personne n'est prévenu. Telegram est le plus simple pour commencer.")
}

// rangerCartes : d'abord ce qui demande d'agir (erreur, puis à regarder),
// puis les actives ; l'ordre du catalogue est gardé à rang égal. Les cartes
// à configurer ou désactivées (sauf un service éteint) vont à part (tuiles courtes en bas de la
// famille) : elles ne repoussent plus les cartes utiles vers le bas.
func rangerCartes(l []carteIntegration) (utiles, proposees []carteIntegration) {
	rang := map[string]int{"erreur": 0, "attention": 1, "ok": 2, "eteint": 3}
	for _, k := range l {
		if k.Etat == "vide" || k.Etat == "eteint" && !k.Allumer {
			proposees = append(proposees, k)
		} else {
			utiles = append(utiles, k)
		}
	}
	sort.SliceStable(utiles, func(i, j int) bool { return rang[utiles[i].Etat] < rang[utiles[j].Etat] })
	return utiles, proposees
}

// depuisLisible : « il y a 12 s » (vide sans date).
func depuisLisible(q *req, quand, t time.Time) string {
	if quand.IsZero() {
		return ""
	}
	return q.Tf("il y a %s", dureeLisible(t.Sub(quand)))
}

// celluleVersCarte : état d'une cellule de la vue Collecte (ok, attention,
// erreur, gris) vers l'état d'une carte.
func celluleVersCarte(cl string) string {
	switch cl {
	case "ok", "erreur", "attention":
		return cl
	}
	return "ok"
}

// pire : le plus grave de deux états.
func pire(a, b string) string {
	rang := map[string]int{"vide": 0, "eteint": 0, "ok": 1, "attention": 2, "erreur": 3}
	if rang[b] > rang[a] {
		return b
	}
	return a
}

// --- Agents ------------------------------------------------------------------------------

func (c *Console) cartesAgents(ctx context.Context, q *req, agents, directs []flotte.InfoMachine) []carteIntegration {
	t := q.t
	// Système de chaque machine (node_uname_info, comme les modèles).
	os := c.parEtiquette(ctx, `max by (instance, sysname) (last_over_time(node_uname_info[1h]))`, t, "instance", "sysname")
	sys := map[string]string{}
	for k := range os {
		inst, nom, _ := strings.Cut(k, "\x00")
		sys[inst] = nom
	}
	type compte struct {
		n, muettes int
		dernier    time.Time
		versions   map[string]int
	}
	par := map[string]*compte{"Linux": {}, "Windows": {}, "FreeBSD": {}}
	for _, m := range agents {
		s := sys[m.Nom]
		if par[s] == nil {
			s = "Linux"
		}
		x := par[s]
		x.n++
		vu := time.Unix(m.VuLe, 0)
		if m.VuLe == 0 || t.Sub(vu) > delaiMuette {
			x.muettes++
		}
		if vu.After(x.dernier) {
			x.dernier = vu
		}
		if x.versions == nil {
			x.versions = map[string]int{}
		}
		x.versions[versionCourte(m.Version)]++
	}
	var out []carteIntegration
	for _, s := range []struct{ nom, icone string }{{"Linux", "machines"}, {"Windows", "ecran"}, {"FreeBSD", "routeur"}} {
		x := par[s.nom]
		k := carteIntegration{Cle: "agent-" + strings.ToLower(s.nom), Nom: q.Tf("Agent %s", s.nom), Icone: s.icone, Teinte: "bleu",
			Lien: "/machines", Couverte: true}
		if x.n == 0 {
			k.Etat, k.Teinte, k.Detail, k.Lien = "vide", "gris", q.T("installer mirador-agent : une commande, sans port ouvert"), "/machines/add"
			k.Pied = q.T("aucune machine")
			out = append(out, k)
			continue
		}
		k.Etat, k.Chiffre = "ok", q.Tf("%d machine(s)", x.n)
		var vs []string
		for v, n := range x.versions {
			vs = append(vs, v+" ("+strconv.Itoa(n)+")")
		}
		sort.Sort(sort.Reverse(sort.StringSlice(vs)))
		k.Detail = q.Tf("versions %s", strings.Join(vs, ", "))
		if x.muettes > 0 {
			k.Etat, k.Cause = "attention", q.Tf("%d machine(s) sans nouvelles depuis plus de 5 min", x.muettes)
			if x.muettes == x.n {
				k.Etat = "erreur"
			}
		}
		k.Pied = q.Tf("dernière donnée %s", depuisLisible(q, x.dernier, t))
		out = append(out, accorderCarte(q, k))
	}
	// Envois sans agent (Telegraf, protocole Influx).
	if len(directs) > 0 {
		k := carteIntegration{Cle: "envoi-direct", Nom: q.T("Envois sans agent (Influx)"), Icone: "envoi", Teinte: "bleu", Etat: "ok",
			Chiffre: q.Tf("%d équipement(s)", len(directs)), Lien: "/mirador-health"}
		var dernier time.Time
		muets := 0
		for _, m := range directs {
			if c.opt.Ingestion != nil {
				if s, ok := c.opt.Ingestion.DerniereReception(m.ID); ok && s > 0 {
					if v := time.Unix(s, 0); v.After(dernier) {
						dernier = v
					}
					if t.Sub(time.Unix(s, 0)) > 10*time.Minute {
						muets++
					}
					continue
				}
			}
			muets++
		}
		k.Detail = q.T("Telegraf, pare-feu, NAS : protocole Influx")
		if muets > 0 {
			k.Etat, k.Cause = "attention", q.Tf("%d équipement(s) sans envoi depuis 10 min", muets)
		}
		k.Pied = q.Tf("dernier envoi %s", premierTexte(depuisLisible(q, dernier, t), q.T("jamais")))
		out = append(out, accorderCarte(q, k))
	}
	return out
}

// accorderCarte : « 1 machine(s) » → « 1 machine ».
func accorderCarte(q *req, k carteIntegration) carteIntegration {
	k.Chiffre, k.Cause = accorderTexteL(q.l, k.Chiffre), accorderTexteL(q.l, k.Cause)
	return k
}

// --- Réseau (collecteurs) ----------------------------------------------------------------

func (c *Console) cartesReseau(q *req, cols []flotte.InfoMachine, vues []vueCollecte) []carteIntegration {
	t := q.t
	noms := func(f func(v vueCollecte) bool) []string {
		var l []string
		for i, v := range vues {
			if f(v) {
				l = append(l, cols[i].Nom)
			}
		}
		return l
	}
	muet := func(i int) bool { return cols[i].VuLe == 0 || t.Sub(time.Unix(cols[i].VuLe, 0)) > delaiMuette }
	sansCollecteur := func(k carteIntegration, aide string) carteIntegration {
		k.Etat, k.Teinte, k.Detail, k.Lien, k.Pied = "vide", "gris", aide, "/mirador-health", q.T("aucun collecteur sur le LAN")
		return k
	}
	var out []carteIntegration

	// SNMP.
	k := carteIntegration{Cle: "snmp", Nom: "SNMP", Icone: "reseau", Teinte: "violet"}
	n, ko := 0, 0
	for i, v := range vues {
		n += v.SNMPActifs
		for _, x := range v.Lignes {
			if x.SNMP != nil && x.SNMP.Classe == "erreur" {
				ko++
			}
		}
		if v.SNMPActifs > 0 && muet(i) {
			k.Cause = q.Tf("collecteur %s muet", cols[i].Nom)
		}
	}
	switch {
	case len(cols) == 0:
		k = sansCollecteur(k, q.T("switchs, NAS, onduleurs : SNMP v3 en lecture seule"))
	case n == 0:
		k.Etat, k.Teinte, k.Detail, k.Lien, k.Pied = "vide", "gris", q.T("switchs, NAS, onduleurs : SNMP v3 en lecture seule"),
			"/machines/"+url.PathEscape(cols[0].Nom)+"#snmp", q.T("aucun équipement")
	default:
		k.Etat, k.Chiffre, k.Lien = "ok", q.Tf("%d équipement(s)", n), "/machines/"+url.PathEscape(cols[0].Nom)+"#snmp"
		k.Detail = q.Tf("par %s", strings.Join(noms(func(v vueCollecte) bool { return v.SNMPActifs > 0 }), ", "))
		if ko > 0 {
			k.Etat, k.Cause = "attention", q.Tf("%d équipement(s) sans réponse", ko)
		}
		if k.Cause != "" && ko == 0 {
			k.Etat = "attention"
		}
		k.Pied = q.T("relevé toutes les 30 s à 5 min")
	}
	out = append(out, accorderCarte(q, k))

	// UniFi, NetFlow, Syslog : une cellule d'état par collecteur.
	type parCol struct {
		cle, nom, icone, aide, ancre string
		lire                         func(v vueCollecte) (regle bool, classe, texte, detail string)
	}
	for _, p := range []parCol{
		{"unifi", "UniFi", "wifi", q.T("bornes et switchs UniFi, clients connectés (contrôleur en lecture seule)"), "#unifi",
			func(v vueCollecte) (bool, string, string, string) {
				return v.UniFi.Texte != "", v.UniFi.Classe, v.UniFi.Texte, v.UniFi.Detail
			}},
		{"netflow", "NetFlow", "graphique", q.T("bande passante par adresse, vue par le pare-feu"), "#netflow",
			func(v vueCollecte) (bool, string, string, string) {
				return v.NetFlow.Regle, v.NetFlow.Classe, v.NetFlow.Etat, v.NetFlow.Detail
			}},
		{"syslog", "Syslog TLS", "logs", q.T("journaux du pare-feu, du NAS, des switchs (TLS)"), "#syslog",
			func(v vueCollecte) (bool, string, string, string) {
				return v.SyslogClasse != "" && v.SyslogClasse != "gris", v.SyslogClasse, v.SyslogEtat, v.SyslogDetail
			}},
	} {
		k := carteIntegration{Cle: p.cle, Nom: p.nom, Icone: p.icone, Teinte: "violet"}
		if len(cols) == 0 {
			out = append(out, sansCollecteur(k, p.aide))
			continue
		}
		var par []string
		for i, v := range vues {
			regle, cl, texte, detail := p.lire(v)
			if !regle {
				continue
			}
			par = append(par, cols[i].Nom)
			if k.Lien == "" {
				k.Lien = "/machines/" + url.PathEscape(cols[i].Nom) + p.ancre
			}
			e := celluleVersCarte(cl)
			if muet(i) {
				e, texte, detail = "attention", q.Tf("collecteur %s muet", cols[i].Nom), ""
			}
			if pire(k.Etat, e) != k.Etat || k.Etat == "" {
				k.Etat = pire(k.Etat, e)
				if e != "ok" {
					k.Cause = strings.Trim(texte+" · "+detail, " ·")
				}
			}
			if k.Detail == "" {
				k.Detail = detail
			}
		}
		if len(par) == 0 {
			k.Etat, k.Teinte, k.Detail, k.Lien, k.Pied = "vide", "gris", p.aide, "/machines/"+url.PathEscape(cols[0].Nom)+p.ancre, q.T("pas réglé")
		} else {
			k.Chiffre = q.Tf("par %s", strings.Join(par, ", "))
			if k.Etat != "ok" {
				k.Detail = ""
			}
		}
		out = append(out, k)
	}

	// Cartes de gestion (iDRAC, iLO… : BmcInjoignable prévient déjà).
	k = carteIntegration{Cle: "bmc", Nom: q.T("Cartes de gestion (iDRAC, iLO, IPMI)"), Icone: "carte-mere", Teinte: "violet", Couverte: true}
	nb, pb := 0, 0
	for i, v := range vues {
		for _, x := range v.Bmc.Liste {
			nb++
			if k.Lien == "" {
				k.Lien = "/machines/" + url.PathEscape(cols[i].Nom) + "#bmc"
			}
			if e := celluleVersCarte(x.Etat.Classe); e != "ok" {
				pb++
				k.Etat = pire(k.Etat, e)
				k.Cause = x.Machine + q.T(" : ") + x.Etat.Texte
			}
		}
	}
	if nb == 0 {
		if len(cols) == 0 {
			k = sansCollecteur(k, q.T("ventilateurs, alimentations, températures (Redfish, en lecture seule)"))
		} else {
			k.Etat, k.Teinte, k.Lien, k.Pied = "vide", "gris", "/machines/"+url.PathEscape(cols[0].Nom)+"#bmc", q.T("pas réglé")
			k.Detail = q.T("ventilateurs, alimentations, températures (Redfish, en lecture seule)")
		}
	} else {
		k.Etat = pire("ok", k.Etat)
		k.Chiffre = q.Tf("%d carte(s)", nb)
		if pb > 1 {
			k.Cause = q.Tf("%d carte(s) à regarder", pb)
		}
	}
	out = append(out, accorderCarte(q, k))
	return out
}

// --- Hyperviseurs -----------------------------------------------------------------------

func (c *Console) cartesHyperviseurs(ctx context.Context, q *req, cols []flotte.InfoMachine, vues []vueCollecte) []carteIntegration {
	t := q.t
	compter := func(expr string) (hotes []string, invites int) {
		for k, v := range c.parEtiquette(ctx, expr, t, "instance") {
			hotes = append(hotes, k)
			invites += int(v)
		}
		sort.Strings(hotes)
		return hotes, invites
	}
	var out []carteIntegration
	// Proxmox VE (agent sur l'hôte) : ProxmoxListeInvitesIndisponible prévient.
	h, n := compter(`count by (instance) (last_over_time(mirador_pve_invite_info[15m]))`)
	k := carteIntegration{Cle: "proxmox", Nom: "Proxmox VE", Icone: "base", Teinte: "vert", Couverte: true}
	if len(h) == 0 {
		k.Etat, k.Teinte, k.Lien = "vide", "gris", "/machines/add"
		k.Detail, k.Pied = q.T("VM et conteneurs : l'agent sur l'hôte suffit, sans jeton d'API"), q.T("aucun hôte")
	} else {
		k.Etat, k.Chiffre, k.Lien = "ok", strings.Join(h, ", "), "/dashboards/proxmox"
		k.Detail = accorderTexteL(q.l, q.Tf("%d invité(s)", n))
	}
	out = append(out, accorderCarte(q, k))

	// VMware (collecteur, API vSphere en lecture seule).
	k = carteIntegration{Cle: "vsphere", Nom: "VMware ESXi / vCenter", Icone: "nuage", Teinte: "vert"}
	nb, vms := 0, 0
	for i, v := range vues {
		for _, x := range v.VSphere.Liste {
			nb++
			vms += x.VMs
			if k.Lien == "" {
				k.Lien = "/machines/" + url.PathEscape(cols[i].Nom) + "#vsphere"
			}
			if e := celluleVersCarte(x.Etat.Classe); e != "ok" {
				k.Etat, k.Cause = pire(k.Etat, e), x.Machine+q.T(" : ")+x.Etat.Texte
			}
		}
	}
	if nb == 0 {
		k.Etat, k.Teinte, k.Detail, k.Pied = "vide", "gris", q.T("VM, instantanés et outils invités, par l'API de l'hôte (lecture seule)"), q.T("aucun hôte")
		k.Lien = "/mirador-health"
		if len(cols) > 0 {
			k.Lien = "/machines/" + url.PathEscape(cols[0].Nom) + "#vsphere"
		}
	} else {
		k.Etat, k.Chiffre, k.Detail = pire("ok", k.Etat), q.Tf("%d hôte(s)", nb), q.Tf("%d VM", vms)
	}
	out = append(out, accorderCarte(q, k))

	// Hyper-V (agent Windows).
	h, n = compter(`count by (instance) (last_over_time(mirador_invite_info{plateforme="hyperv"}[15m]))`)
	k = carteIntegration{Cle: "hyperv", Nom: "Hyper-V", Icone: "conteneur", Teinte: "vert", Couverte: true}
	if len(h) == 0 {
		k.Etat, k.Teinte, k.Lien, k.Detail, k.Pied = "vide", "gris", "/machines/add", q.T("VM et points de contrôle, lus par l'agent Windows"), q.T("aucun hôte")
	} else {
		k.Etat, k.Chiffre, k.Detail, k.Lien = "ok", strings.Join(h, ", "), q.Tf("%d VM", n), "/network-map?vue=hebergement"
	}
	out = append(out, k)

	// Docker (agent).
	if !c.modulesCaches()["docker"] {
		h, _ = compter(`count by (instance) (last_over_time(node_docker_up[15m]))`)
		k = carteIntegration{Cle: "docker", Nom: "Docker", Icone: "conteneur", Teinte: "vert", Couverte: true}
		if len(h) == 0 {
			k.Etat, k.Teinte, k.Lien, k.Detail, k.Pied = "vide", "gris", "/machines/add", q.T("conteneurs, redémarrages, santé : lus par l'agent"), q.T("aucun hôte")
		} else {
			k.Etat, k.Chiffre, k.Lien = "ok", q.Tf("%d hôte(s)", len(h)), "/containers"
			if pb := c.nbConteneursProblemes(ctx, t); pb > 0 {
				k.Etat, k.Cause = "attention", q.Tf("%d conteneur(s) à regarder", pb)
			}
		}
		out = append(out, accorderCarte(q, k))
	}
	return out
}

// --- Sauvegardes ------------------------------------------------------------------------

// outilsSauvegarde : cartes de la famille, dans l'ordre ; les autres outils
// (restic, borg…) sont réunis dans « Autres outils ».
var outilsSauvegarde = []struct{ cle, outil, icone, aide string }{
	{"pbs", "Proxmox Backup Server", "sauvegarde", "datastores et dernière sauvegarde de chaque VM, lus par l'agent sur le PBS"},
	{"vzdump", "Proxmox VE", "base", "sauvegardes planifiées des VM et conteneurs (vzdump), lues par l'agent sur l'hôte"},
	{"wsb", "Windows Server Backup", "ecran", "lu par l'agent Windows dans le journal d'événements"},
	{"veeam", "Veeam Agent", "sauvegarde", "Veeam Agent for Windows : lu par l'agent Windows dans le journal d'événements"},
}

func (c *Console) cartesSauvegardes(q *req, cols []flotte.InfoMachine, vues []vueCollecte) []carteIntegration {
	t := q.t
	// Sans les paramètres de la page : « ?q= » d'Intégrations filtrait aussi
	// les sauvegardes, et une carte en service disparaissait.
	v := c.donneesVueSauvegardes(q.sansParametres())
	type compte struct {
		n, echec, retard int
		aSuivre          int // détectées, pas encore suivies
		dernier          time.Time
		cause            string
		machines         map[string]bool
	}
	par := map[string]*compte{}
	cleDe := func(outil string) string {
		o := strings.ToLower(outil)
		// Serveurs lus par leur API (SPEC § 257) : leurs propres cartes.
		switch o {
		case "veeam backup & replication":
			return "veeam-br"
		case "commvault":
			return "commvault"
		case "hyper backup", "active backup": // SPEC § 628
			return "synology"
		}
		for _, x := range outilsSauvegarde {
			if strings.Contains(o, strings.ToLower(x.outil)) || (x.cle == "veeam" && strings.Contains(o, "veeam")) {
				return x.cle
			}
		}
		return "autres"
	}
	for _, l := range v.Lignes {
		k := cleDe(l.Outil)
		x := par[k]
		if x == nil {
			x = &compte{machines: map[string]bool{}}
			par[k] = x
		}
		x.n++
		x.machines[l.Machine] = true
		if l.Fin.After(x.dernier) {
			x.dernier = l.Fin
		}
		switch l.Categorie {
		case "echec":
			x.echec++
			x.cause = l.Nom + q.T(" : ") + l.EtatTexte
		case "retard":
			x.retard++
			if x.cause == "" {
				x.cause = l.Nom + q.T(" : ") + l.EtatTexte
			}
		}
	}
	// Détectées, pas encore suivies : comptées à part (pas d'état d'échec :
	// rien n'est encore suivi).
	for _, p := range v.Proposees {
		k := cleDe(p.Outil)
		if par[k] == nil {
			par[k] = &compte{machines: map[string]bool{}}
		}
		par[k].aSuivre++
	}
	carte := func(cle, nom, icone, aide string) carteIntegration {
		k := carteIntegration{Cle: "sauv-" + cle, Nom: nom, Icone: icone, Teinte: "orange", Lien: "/backups", Couverte: true}
		x := par[cle]
		if x == nil {
			k.Etat, k.Teinte, k.Detail, k.Pied = "vide", "gris", q.T(aide), q.T("aucune sauvegarde vue")
			return k
		}
		if x.n == 0 { // seulement des sauvegardes détectées
			k.Etat, k.Chiffre, k.Detail = "attention", q.Tf("%d à suivre", x.aSuivre), q.T(aide)
			k.Cause = q.T("détectées, pas encore suivies : les suivre pour être prévenu d'un échec")
			return accorderCarte(q, k)
		}
		k.Etat, k.Chiffre = "ok", q.Tf("%d sauvegarde(s)", x.n)
		ms := make([]string, 0, len(x.machines))
		for m := range x.machines {
			if m != "" {
				ms = append(ms, m)
			}
		}
		sort.Strings(ms)
		if len(ms) > 3 {
			ms = append(ms[:3], "…")
		}
		k.Detail = strings.Join(ms, ", ")
		switch {
		case x.echec > 0:
			k.Etat, k.Cause = "erreur", x.cause
		case x.retard > 0:
			k.Etat, k.Cause = "attention", x.cause
		}
		k.Pied = q.Tf("dernière fin %s", premierTexte(depuisLisible(q, x.dernier, t), q.T("inconnue")))
		if x.aSuivre > 0 {
			k.Pied += " · " + q.Tf("%d à suivre", x.aSuivre)
		}
		return accorderCarte(q, k)
	}
	var out []carteIntegration
	for _, x := range outilsSauvegarde {
		out = append(out, carte(x.cle, x.outil, x.icone, x.aide))
	}
	out = append(out, c.cartesSauvegardesAPI(q, cols, vues, carte)...)
	if par["autres"] != nil {
		out = append(out, carte("autres", q.T("Autres outils (restic, borg, signal curl…)"), "dossier", ""))
	}
	return out
}

// --- Adresses -------------------------------------------------------------------------------

func (c *Console) cartesAdresses(ctx context.Context, q *req, cols []flotte.InfoMachine, vues []vueCollecte, agents []flotte.InfoMachine) []carteIntegration {
	t := q.t
	var out []carteIntegration
	k := carteIntegration{Cle: "leazone", Nom: "Leazone (DHCP)", Icone: "routeur", Teinte: "orange"}
	for i, v := range vues {
		if v.Leazone.Regle == nil {
			continue
		}
		k.Lien = "/machines/" + url.PathEscape(cols[i].Nom) + "#leazone"
		k.Chiffre = q.Tf("par %s", cols[i].Nom)
		e := celluleVersCarte(v.Leazone.Etat.Classe)
		texte, detail := v.Leazone.Etat.Texte, v.Leazone.Etat.Detail
		if cols[i].VuLe == 0 || t.Sub(time.Unix(cols[i].VuLe, 0)) > delaiMuette {
			e, texte, detail = "attention", q.Tf("collecteur %s muet", cols[i].Nom), ""
		}
		k.Etat = pire(k.Etat, e)
		if e != "ok" {
			k.Cause = strings.Trim(texte+" · "+detail, " ·")
		} else {
			k.Detail = strings.Trim(texte+" · "+detail, " ·")
		}
	}
	if k.Etat == "" {
		k.Etat, k.Teinte, k.Detail, k.Pied = "vide", "gris", q.T("étendues et baux DHCP lus par le collecteur (API en lecture seule)"), q.T("pas réglé")
		k.Lien = "/mirador-health"
		if len(cols) > 0 {
			k.Lien = "/machines/" + url.PathEscape(cols[0].Nom) + "#leazone"
		}
	}
	out = append(out, k)

	// Baux lus par les agents (dnsmasq, Pi-hole, ISC, Kea).
	noms := map[string]bool{}
	for _, m := range agents {
		noms[m.Nom] = true
	}
	k = carteIntegration{Cle: "baux-agent", Nom: q.T("Baux DHCP lus par l'agent"), Icone: "dossier", Teinte: "orange", Lien: "/settings/ipam"}
	var par []string
	nb := 0
	for inst, v := range c.parEtiquette(ctx, `count by (instance) (last_over_time(mirador_dhcp_bail_info[35m]))`, t, "instance") {
		if noms[inst] {
			par = append(par, inst)
			nb += int(v)
		}
	}
	sort.Strings(par)
	if len(par) == 0 {
		k.Etat, k.Teinte, k.Detail, k.Pied = "vide", "gris", q.T("dnsmasq, Pi-hole, ISC dhcpd, Kea : sur la machine du serveur DHCP"), q.T("pas réglé")
	} else {
		k.Etat, k.Chiffre, k.Detail = "ok", strings.Join(par, ", "), q.Tf("%d bail(s)", nb)
	}
	out = append(out, accorderCarte(q, k))

	k = carteIntegration{Cle: "ipam", Nom: "IPAM", Icone: "reseau", Teinte: "orange", Lien: "/ipam", Couverte: true}
	if c.ipamActif(ctx) {
		k.Etat, k.Detail = "ok", q.T("sous-réseaux, adresses et appareils inconnus")
	} else {
		k.Etat, k.Teinte, k.Detail, k.Lien, k.Pied = "eteint", "gris", q.T("sous-réseaux, adresses et appareils inconnus"), "/settings/ipam", q.T("désactivé")
	}
	out = append(out, k)
	return out
}

// --- Sources de données ------------------------------------------------------------------------

func (c *Console) cartesSources(ctx context.Context, q *req, cols []flotte.InfoMachine, vues []vueCollecte) []carteIntegration {
	t := q.t
	var out []carteIntegration
	// Exporteurs Prometheus (collecteur).
	k := carteIntegration{Cle: "exporteurs", Nom: q.T("Exporteurs Prometheus"), Icone: "graphique", Teinte: "bleu"}
	nb := 0
	for i, v := range vues {
		for _, x := range v.Exporteurs.Liste {
			nb++
			if k.Lien == "" {
				k.Lien = "/machines/" + url.PathEscape(cols[i].Nom) + "#exporteurs"
			}
			e := celluleVersCarte(x.Etat.Classe)
			if cols[i].VuLe == 0 || t.Sub(time.Unix(cols[i].VuLe, 0)) > delaiMuette {
				e, x.Etat.Texte = "attention", q.Tf("collecteur %s muet", cols[i].Nom)
			}
			if e != "ok" {
				k.Etat, k.Cause = pire(k.Etat, e), x.Nom+q.T(" : ")+x.Etat.Texte
			}
		}
	}
	if nb == 0 {
		k.Etat, k.Teinte, k.Detail, k.Pied = "vide", "gris", q.T("toute page /metrics du LAN, lue par le collecteur"), q.T("aucun exporteur")
		k.Lien = "/mirador-health"
		if len(cols) > 0 {
			k.Lien = "/machines/" + url.PathEscape(cols[0].Nom) + "#exporteurs"
		}
	} else {
		k.Etat, k.Chiffre = pire("ok", k.Etat), q.Tf("%d exporteur(s)", nb)
	}
	out = append(out, accorderCarte(q, k))

	// Bases de données (SPEC § 406), lues par ces exporteurs.
	k = carteIntegration{Cle: "bases", Nom: q.T("Bases de données"), Icone: "base", Teinte: "bleu", Lien: cheminBases, Couverte: true}
	if l := c.lireBases(ctx, q.l, t); len(l) == 0 {
		k.Etat, k.Teinte, k.Detail, k.Pied = "vide", "gris", q.T("PostgreSQL, MySQL, MariaDB : connexions, copies, requêtes lentes"), q.T("aucune base")
	} else {
		k.Etat, k.Chiffre = "ok", q.Tf("%d base(s)", len(l))
		for _, x := range l {
			if x.Etat != "ok" {
				k.Etat, k.Cause = map[string]string{"erreur": "erreur"}[x.Etat], x.Machine+q.T(" : ")+q.T(x.Texte)
				k.Etat = cmp.Or(k.Etat, "attention")
				break // les plus graves d'abord
			}
		}
	}
	out = append(out, accorderCarte(q, k))

	// Sondes (SondeEnEchec prévient).
	sondes, _ := flotte.LireSondes(ctx, c.db)
	k = carteIntegration{Cle: "sondes", Nom: q.T("Sondes"), Icone: "globe", Teinte: "bleu", Lien: "/probes", Couverte: true}
	if len(sondes) == 0 {
		k.Etat, k.Teinte, k.Detail, k.Pied = "vide", "gris", q.T("HTTP, TCP, ping, DNS, certificats : depuis le serveur ou le LAN"), q.T("aucune sonde")
	} else {
		k.Etat, k.Chiffre, k.Detail = "ok", q.Tf("%d sonde(s)", len(sondes)), q.T("HTTP, TCP, ping, DNS, certificats")
		if n := c.nbSondesEnEchec(ctx, t); n > 0 {
			k.Etat, k.Cause = "erreur", q.Tf("%d sonde(s) en échec", n)
		}
	}
	out = append(out, accorderCarte(q, k))

	// Trafic web (journaux d'accès lus par l'agent).
	k = carteIntegration{Cle: "trafic-web", Nom: q.T("Trafic web"), Icone: "web", Teinte: "bleu", Lien: "/web-traffic/sources"}
	if !c.traficWebActif() {
		k.Etat, k.Teinte, k.Detail, k.Lien, k.Pied = "eteint", "gris", q.T("nginx, Apache, Caddy, Traefik : journaux d'accès lus par l'agent"),
			"/settings/web-traffic", q.T("module désactivé")
	} else {
		srcs := c.parEtiquette(ctx, `max by (instance, source, etat) (last_over_time(mirador_web_source_info[5m]))`, t, "instance", "source", "etat")
		illisibles := 0
		hotes := map[string]bool{}
		for cle := range srcs {
			p := strings.Split(cle, "\x00")
			hotes[p[0]] = true
			if len(p) > 2 && p[2] == "illisible" {
				illisibles++
			}
		}
		if len(srcs) == 0 {
			k.Etat, k.Teinte, k.Detail, k.Pied = "vide", "gris", q.T("nginx, Apache, Caddy, Traefik : journaux d'accès lus par l'agent"), q.T("aucun journal lu")
		} else {
			k.Etat, k.Chiffre, k.Detail = "ok", q.Tf("%d source(s)", len(srcs)), accorderTexteL(q.l, q.Tf("%d machine(s)", len(hotes)))
			if illisibles > 0 {
				k.Etat, k.Cause = "attention", q.Tf("%d source(s) illisible(s)", illisibles)
				k.Couverte = true // JournalAccesIllisible prévient
			}
		}
	}
	out = append(out, accorderCarte(q, k))
	return out
}

// --- Notifications ------------------------------------------------------------------------------

func (c *Console) cartesNotifications(q *req, r notif.Reglages) []carteIntegration {
	etats := map[string]notif.EtatCanal{}
	var hbOK time.Time
	var hbErr string
	if c.opt.Postier != nil {
		var l []notif.EtatCanal
		l, hbOK, hbErr = c.opt.Postier.Etat()
		for _, e := range l {
			etats[e.Nom] = e
		}
	}
	cn := r.Canaux
	canaux := []struct {
		cle, nom, icone, aide, lien string
		actif                       bool
	}{
		{notif.NomTelegram, "Telegram", "envoi", "bot dans un groupe, bouton « Acquitter »", "/settings/notifications", cn.Telegram != nil && cn.Telegram.Actif},
		{notif.NomOlvid, "Olvid", "cadenas", "messagerie chiffrée de bout en bout, daemon local", "/settings/olvid", cn.Olvid != nil && cn.Olvid.Actif},
		{notif.NomNtfy, "ntfy", "telephone", "notifications sur le téléphone, serveur ntfy", "/settings/notifications", cn.Ntfy != nil && cn.Ntfy.Actif},
		{notif.NomEmail, q.T("Mail"), "courrier", "SMTP avec TLS", "/settings/notifications", cn.Email != nil && cn.Email.Actif},
		{notif.NomApplication, q.T("Application (push)"), "telephone", "notifications de l'application installée", "/settings/notifications", cn.Application != nil && cn.Application.Actif},
		{notif.NomWebhook, q.T("Webhook sortant"), "web", "Discord, Teams, Slack, Mattermost, Gotify, Matrix…", "/settings/notifications", cn.Webhook != nil && cn.Webhook.Actif},
	}
	var out []carteIntegration
	for _, x := range canaux {
		k := carteIntegration{Cle: "canal-" + x.cle, Nom: x.nom, Icone: x.icone, Teinte: "rouge", Lien: x.lien}
		if !x.actif {
			if x.cle == notif.NomOlvid && c.modulesCaches()["olvid"] {
				continue
			}
			k.Etat, k.Teinte, k.Detail, k.Pied, k.Lien = "vide", "gris", q.T(x.aide), q.T("pas réglé"), "/settings/notifications"
			out = append(out, k)
			continue
		}
		k.Etat, k.Detail = "ok", q.T(x.aide)
		switch x.cle {
		case cn.Principal:
			k.Chiffre = q.T("canal principal")
		case cn.Secours:
			k.Chiffre = q.T("canal de secours")
		default:
			k.Chiffre = q.T("canal actif")
		}
		if e, ok := etats[x.cle]; ok {
			if e.EnPanne {
				k.Etat, k.Cause = "erreur", premierTexte(e.Erreur, q.T("en panne"))
				if !e.Depuis.IsZero() {
					k.Cause += " · " + q.Tf("depuis %s", dureeLisible(q.t.Sub(e.Depuis)))
				}
			}
			if !e.Verifie.IsZero() {
				k.Pied = q.Tf("vérifié %s", depuisLisible(q, e.Verifie, q.t))
			}
		}
		out = append(out, k)
	}
	// Battement vers un service extérieur (HetrixTools, Healthchecks.io…).
	k := carteIntegration{Cle: "battement", Nom: q.T("Battement de vie"), Icone: "activite", Teinte: "rouge", Lien: "/settings/notifications"}
	if hb := cn.Heartbeat; hb != nil && hb.Actif {
		k.Etat, k.Chiffre, k.Detail = "ok", hb.NomService(), q.T("prévient si Mirador lui-même s'arrête")
		if hbErr != "" {
			k.Etat, k.Cause = "erreur", hbErr
		}
		if !hbOK.IsZero() {
			k.Pied = q.Tf("dernier envoi %s", depuisLisible(q, hbOK, q.t))
		}
	} else {
		k.Etat, k.Teinte, k.Detail, k.Pied = "vide", "gris", q.T("HetrixTools, Healthchecks.io, Uptime Kuma… préviennent si Mirador s'arrête"), q.T("pas réglé")
	}
	out = append(out, k)
	return out
}

// --- Webhooks entrants ------------------------------------------------------------------------

func (c *Console) cartesEntrants(ctx context.Context, q *req) []carteIntegration {
	l, _ := entrants.Lister(ctx, c.db)
	var out []carteIntegration
	for _, w := range l {
		k := carteIntegration{Cle: "webhook-" + strconv.FormatInt(w.ID, 10), Nom: w.Nom, Icone: "telechargement", Teinte: "bleu",
			Lien: "/integrations/webhooks/" + strconv.FormatInt(w.ID, 10), Couverte: true,
			Detail: q.Tf("webhook entrant · %s", entrants.NomFormat(w.Format))}
		switch {
		case !w.Actif:
			k.Etat, k.Teinte, k.Pied = "eteint", "gris", q.T("désactivé : les messages sont refusés")
		case w.Recus == 0:
			k.Etat, k.Pied = "ok", q.T("rien reçu pour l'instant")
		default:
			k.Etat = "ok"
			k.Pied = q.Tf("dernier message %s", depuisLisible(q, w.DernierLe, q.t))
		}
		if w.Ouvertes > 0 {
			k.Chiffre = accorderTexteL(q.l, q.Tf("%d alerte(s) ouverte(s)", w.Ouvertes))
		} else if w.Actif {
			k.Chiffre = q.Tf("%d message(s) reçu(s)", w.Recus)
			k.Chiffre = accorderTexteL(q.l, k.Chiffre)
		}
		out = append(out, k)
	}
	noms := make([]string, 0, len(entrants.Formats))
	for _, f := range entrants.Formats {
		noms = append(noms, f.Nom)
	}
	out = append(out, carteIntegration{Cle: "webhook-nouveau", Nom: q.T("Nouveau webhook entrant"), Icone: "telechargement", Teinte: "gris",
		Etat: "vide", Neuf: len(l) == 0, Detail: strings.Join(noms, ", "), Pied: q.T("ouvre ou ferme des alertes, rien d'autre"),
		Lien: "/integrations/webhooks/new"})
	return out
}

// --- Connexion ----------------------------------------------------------------------------

func (c *Console) cartesConnexion(ctx context.Context) []carteIntegration {
	r := c.lireOIDC(ctx)
	k := carteIntegration{Cle: "oidc", Nom: "OIDC", Icone: "utilisateurs", Teinte: "bleu", Lien: "/settings/sso",
		Detail: "Authentik, Keycloak, Entra ID, Google…"}
	switch {
	case r.pret():
		k.Etat, k.Chiffre = "ok", r.Emetteur
	case r.Actif:
		k.Etat, k.Cause = "attention", "réglage incomplet"
	default:
		k.Etat, k.Teinte, k.Pied = "vide", "gris", "comptes locaux seulement"
	}
	return []carteIntegration{k}
}

// --- Calcul de fond : série mirador_integration_etat ----------------------------------------

// cacheIntegrations : dernier calcul de fond.
type cacheIntegrations struct {
	mu sync.Mutex
	le time.Time
}

// MetriqueIntegration : état d'une intégration réglée (0 ok, 1 en erreur,
// 2 à regarder), lue par la règle IntegrationEnErreur. Seulement les cartes
// réglées et que rien d'autre ne surveille.
const MetriqueIntegration = "mirador_integration_etat"

// tourIntegrations : toutes les 2 min, dans la boucle de la console.
func (c *Console) tourIntegrations(ctx context.Context, t time.Time) {
	if c.opt.Metriques == nil {
		return
	}
	c.integ.mu.Lock()
	frais := t.Sub(c.integ.le) < 2*time.Minute
	if !frais {
		c.integ.le = t
	}
	c.integ.mu.Unlock()
	if frais {
		return
	}
	hr, _ := http.NewRequestWithContext(ctx, http.MethodGet, "/integrations", nil)
	q := &req{r: hr, s: &auth.Session{}, t: t, l: i18n.FR}
	d := c.calculerIntegrations(ctx, q, false)
	if err := c.opt.Metriques.Ecrire(ctx, seriesIntegrations(d, t)); err != nil {
		c.journal.Warn("intégrations : séries non écrites", "erreur", err)
	}
}

// seriesIntegrations : une série par carte réglée et non couverte.
func seriesIntegrations(d donneesIntegrations, t time.Time) []stockage.Serie {
	var out []stockage.Serie
	for _, f := range d.Familles {
		for _, k := range f.Cartes {
			if k.Couverte || k.Etat == "vide" || k.Etat == "eteint" {
				continue
			}
			v := 0.0
			switch k.Etat {
			case "erreur":
				v = 1
			case "attention":
				v = 2
			}
			s := stockage.Serie{Points: []stockage.Point{{T: t.UnixMilli(), V: v}}}
			s.Remplacer("__name__", MetriqueIntegration)
			s.Remplacer("instance", "mirador-server")
			s.Remplacer("job", "mirador")
			s.Remplacer("integration", k.Cle)
			s.Remplacer("nom", k.Nom)
			out = append(out, s)
		}
	}
	return out
}

// --- Messagerie (SPEC § 375) ----------------------------------------------------------------

// carteEteinte : carte d'un service sans serveur lu. Jamais réglé : « à
// configurer ». Réglé puis éteint : la carte reste, avec « Allumer ».
func carteEteinte(q *req, k carteIntegration, eteint bool, regler string) carteIntegration {
	k.Etat, k.Pied = "vide", q.T("pas réglé")
	if eteint {
		k.Etat, k.Allumer, k.Regler, k.Pied = "eteint", true, regler, q.T("réglages gardés")
	}
	return k
}

// texteService : message après l'interrupteur d'un service.
func texteService(oui bool) string {
	if oui {
		return "service allumé : résultat dans quelques secondes"
	}
	return "service éteint dans Mirador, réglages gardés"
}

// allumerService : « Allumer » d'une carte de la page Intégrations.
func (c *Console) allumerService(q *req, cle string) error {
	var l []reglageChange
	switch {
	case cle == "mail" && c.opt.Messagerie != nil:
		l = c.changerMail(q, true)
	case cle == "pangolin" && c.opt.Pangolin != nil:
		l = c.changerTunnels(q, true)
	case cle == "crowdsec" && c.opt.Crowdsec != nil:
		l = c.changerCrowdsec(q, true)
	default:
		return errIntegrationInconnue
	}
	return c.appliquer(context.WithoutCancel(q.r.Context()), l...)
}

func (c *Console) cartesMail(q *req) (l []carteIntegration) {
	if c.opt.Messagerie == nil {
		return nil
	}
	suivis := c.opt.Messagerie.Liste()
	if len(suivis) == 0 {
		return []carteIntegration{carteEteinte(q, carteIntegration{Cle: "mail", Nom: "mailcow, Stalwart", Icone: "courrier", Teinte: "gris", Lien: cheminMail, Couverte: true,
			Detail: q.T("messages, file d'attente, quarantaine et blocages")}, c.opt.Messagerie.Eteint(), cheminMailReglages)}
	}
	reglages, err := messagerie.LireReglages(q.r.Context(), c.db)
	if err != nil {
		c.journal.Warn("messagerie : réglage", "erreur", err)
	}
	for i, s := range suivis {
		k := carteIntegration{Cle: "mail", Nom: "mailcow", Icone: "courrier", Teinte: "bleu", Lien: cheminMail + "?serveur=" + s.ID, Regler: cheminMailReglages + "&serveur=" + s.ID, Couverte: true}
		if i > 0 {
			k.Cle += "-" + s.ID
		}
		if j := slices.IndexFunc(reglages, func(r messagerie.Reglage) bool { return r.ID == s.ID }); j >= 0 {
			k.Nom = nomGenre(reglages[j].Genre)
			if len(suivis) > 1 {
				k.Nom += " · " + reglages[j].Nom
			}
		}
		switch e := s.Etat(); {
		case e.Erreur != "":
			k.Etat, k.Cause = "erreur", q.T(e.Erreur)
		default:
			k.Etat, k.Detail = "ok", accorderTexteL(q.l, q.Tf("%d boîte(s) · %d en attente", len(e.Boites), e.NbFile))
			k.Chiffre = e.Version
			if !e.Le.IsZero() {
				k.Pied = q.Tf("dernière lecture %s", depuisLisible(q, e.Le, q.t))
			}
		}
		l = append(l, k)
	}
	return l
}
