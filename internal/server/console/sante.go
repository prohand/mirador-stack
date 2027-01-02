// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"math"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/certsyslog"
	"mirador-stack/internal/server/charge"
	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/heuresure"
	"mirador-stack/internal/server/notif"
	"mirador-stack/internal/server/sauvegarde"
	essais "mirador-stack/internal/sondes"
)

// Page « Santé de mirador » (SPEC § 121, maquette validée le 22/11) : tout
// ce qui fait tourner mirador, d'un coup d'œil. Une carte pour le serveur
// (VPS), une par collecteur, une pour les agents et les envois directs ;
// chaque ligne : état, une phrase, deux ou trois chiffres, lien vers son
// réglage. Services root repérés (mirador-maj-serveur, assistant root des
// agents).
//
// Lecture seule : la page lit ce que les services envoient déjà (métriques
// internes du serveur, séries des collecteurs et des agents, base) ; aucune
// commande à distance.
//
// Coût : une vingtaine de requêtes instantanées (cache de 20 s de la
// console) et quelques lectures en base, à l'ouverture de la page. La
// pastille du menu reprend le dernier calcul (2 min au plus), refait en
// arrière-plan (boucle de la console) : jamais sur le chemin d'une autre page.

// ligneSante : un service.
type ligneSante struct {
	Etat      string // ok, attention, erreur, eteint
	Icone     string
	Nom       string
	Version   string
	Root      bool
	RootTexte string // texte de la pastille (« root » par défaut)
	RootAide  string // info-bulle de la pastille, si le texte habituel serait faux
	Sous      string // phrase d'explication
	Alerte    string // ce qui ne va pas (mis en avant)
	Chiffres  []chiffreSante
	Lien      string
	LienTexte string
	Zone      string // serveur, lan
	// Ancre : id de la ligne sur la page (« sante-0-3 ») : le bandeau
	// « à regarder » y mène (SPEC § 270).
	Ancre string
	// Reserve : la page de ce service est aux administrateurs. Un compte
	// « lecture » voit l'état, ni les noms, ni les adresses, ni l'erreur.
	Reserve bool
}

type chiffreSante struct{ Valeur, Legende string }

// carteSante : un bloc (serveur, un collecteur, agents).
type carteSante struct {
	Titre, Sous, Icone string
	Lignes             []ligneSante
	NbProblemes, NbOK  int
	// NbEteints : services « pas utilisés », regroupés sur une ligne
	// repliée en bas de la carte (SPEC § 270) ; comptés aussi dans NbOK.
	NbEteints int
	// Agents (SPEC § 124) : les deux morceaux expliqués, puis machine par machine.
	Duo        bool
	ParMachine []ligneParMachine
	// parMachineL : les mêmes lignes écrites dans une autre langue
	// (SPEC § 159), refaites par traduireSante.
	parMachineL func(l i18n.Langue) []ligneParMachine
}

type donneesSante struct {
	Cartes                   []carteSante
	NbServices, NbProblemes  int
	NbRoot, NbServeur, NbLAN int
	Problemes                []problemeSante // bandeau « à regarder », une ligne par service
	CalculeLe                time.Time
	Arrets                   []arretVu // administrateurs seulement (SPEC § 553)
}

// problemeSante : une ligne du bandeau « à regarder » (SPEC § 270) : le
// service, ce qui ne va pas, et l'ancre de sa ligne plus bas.
type problemeSante struct{ Nom, Texte, Ancre string }

// EnMarche, Actifs : « 9 / 12 en marche » dans l'en-tête de la carte (les
// services pas utilisés ne comptent pas).
func (k carteSante) EnMarche() int { return k.NbOK - k.NbEteints }
func (k carteSante) Actifs() int   { return len(k.Lignes) - k.NbEteints }

func (l ligneSante) Probleme() bool { return l.Etat == "attention" || l.Etat == "erreur" }

// TexteEtat : libellé de la pastille d'état.
func (l ligneSante) TexteEtat() string {
	switch l.Etat {
	case "attention":
		return "À regarder"
	case "erreur":
		return "En panne"
	case "eteint":
		return "Pas utilisé"
	}
	return "En marche"
}

// Groupes : filtres de la page (« probleme root serveur lan »).
func (l ligneSante) Groupes() string {
	g := []string{l.Zone}
	if l.Probleme() {
		g = append(g, "probleme")
	}
	if l.Root {
		g = append(g, "root")
	}
	return strings.Join(g, " ")
}

// cacheSante : dernier calcul (pastille du menu).
type cacheSante struct {
	mu sync.Mutex
	nb int
	le time.Time
}

const fraicheurSante = 2 * time.Minute

// nbSante : services à regarder, pour la pastille du menu (dernier calcul :
// la page elle-même, ou la boucle de la console toutes les 2 min).
func (c *Console) nbSante() int {
	c.sante.mu.Lock()
	defer c.sante.mu.Unlock()
	return c.sante.nb
}

// tourSante : recalcul de fond (boucle de la console), jamais sur le
// chemin d'une autre page.
func (c *Console) tourSante(ctx context.Context, t time.Time) {
	c.sante.mu.Lock()
	frais := t.Sub(c.sante.le) < fraicheurSante
	c.sante.mu.Unlock()
	if !frais {
		c.noterSante(c.calculerSante(ctx, t))
	}
}

func (c *Console) noterSante(d donneesSante) {
	c.sante.mu.Lock()
	c.sante.nb, c.sante.le = d.NbProblemes, d.CalculeLe
	c.sante.mu.Unlock()
}

func (c *Console) pageSante(q *req) {
	d := c.calculerSante(q.r.Context(), q.t)
	c.noterSante(d)
	if q.admin() {
		d.Arrets = c.arretsVus(q.l)
	} else {
		reserverSante(&d)
	}
	traduireSante(q.l, &d)
	c.rendre(q, "sante", "Santé de Mirador", "sante", d)
}

const detailReserve = "en panne : le détail est réservé aux administrateurs"

// reserverSante : page d'un compte « lecture » (SPEC § 415).
func reserverSante(d *donneesSante) {
	d.Problemes = d.Problemes[:0]
	for i := range d.Cartes {
		for j := range d.Cartes[i].Lignes {
			l := &d.Cartes[i].Lignes[j]
			if l.Reserve {
				if l.Lien != "/containers" && !strings.HasPrefix(l.Lien, cheminDomaines) { // ouvertes à tous
					l.Lien = ""
				}
				if l.Alerte != "" {
					l.Alerte = detailReserve
				}
			}
			if l.Probleme() {
				d.Problemes = append(d.Problemes, problemeSante{nomSimple(l.Nom), premierTexte(l.Alerte, l.Sous), l.Ancre})
			}
		}
	}
}

// calculerSante : toute la page.
func (c *Console) calculerSante(ctx context.Context, t time.Time) donneesSante {
	d := donneesSante{CalculeLe: t}
	machines, _ := c.machines(ctx)
	sondes, _ := flotte.LireSondes(ctx, c.db)
	lues := c.sondesLues(ctx, t)

	serveur := carteSante{Titre: "Serveur · Mirador", Icone: "base", Sous: c.adresseInterface(ctx)}
	serveur.Lignes = c.lignesServeur(ctx, t, sondes, lues)
	d.Cartes = append(d.Cartes, serveur)

	var collecteurs []flotte.InfoMachine
	for _, m := range machines {
		if m.Type == "collecteur" && m.Statut == "approuvee" {
			collecteurs = append(collecteurs, m)
		}
	}
	for _, m := range collecteurs {
		d.Cartes = append(d.Cartes, c.carteCollecteurSante(ctx, m, sondes, lues, t))
	}
	// Carte des agents, puis celle des envois directs s'il y en a.
	d.Cartes = append(d.Cartes, c.cartesAgentsSante(ctx, machines, t)...)

	// Totaux et bandeau. Les quatre cases du haut sont retirées (SPEC § 270) :
	// leur résumé est dans l'en-tête de chaque carte.
	for i := range d.Cartes {
		k := &d.Cartes[i]
		for j := range k.Lignes {
			l := &k.Lignes[j]
			l.Ancre = "sante-" + strconv.Itoa(i) + "-" + strconv.Itoa(j)
			d.NbServices++
			if l.Probleme() {
				k.NbProblemes++
				d.NbProblemes++
				d.Problemes = append(d.Problemes, problemeSante{nomSimple(l.Nom), premierTexte(l.Alerte, l.Sous), l.Ancre})
			} else {
				k.NbOK++
			}
			if l.Etat == "eteint" {
				k.NbEteints++
			}
			if l.Root {
				d.NbRoot++
			}
			if l.Zone == "lan" {
				d.NbLAN++
			} else {
				d.NbServeur++
			}
		}
	}
	return d
}

// --- Serveur -----------------------------------------------------------------

func (c *Console) lignesServeur(ctx context.Context, t time.Time, sondes []essais.Sonde, lues map[string]map[string]alertes.Echantillon) []ligneSante {
	var out []ligneSante
	srv := func(l ligneSante) { l.Zone = "serveur"; out = append(out, l) }

	// mirador-server.
	l := ligneSante{Etat: "ok", Icone: "base", Nom: "mirador-server", Version: versionCourte(c.opt.Version), Lien: "/settings/server", LienTexte: "Mise à jour"}
	l.Sous = "le serveur et l'interface"
	if !c.opt.Debut.IsZero() {
		l.Sous += " · en marche depuis " + dureeLisible(t.Sub(c.opt.Debut))
	}
	// Mémoire propre du programme (retour du 26/11 : la RSS compte aussi le
	// cache des fichiers de la base de mesures, que le noyau reprend).
	if v, ok := c.une(ctx, `mirador_processus_anon_octets{job="mirador"}`, t); ok && v > 0 {
		l.Chiffres = append(l.Chiffres, chiffreSante{tailleLisible(int64(v)), "mémoire propre"})
	} else if v, ok := c.une(ctx, `mirador_processus_rss_octets{job="mirador"}`, t); ok {
		l.Chiffres = append(l.Chiffres, chiffreSante{tailleLisible(int64(v)), "mémoire"})
	}
	e := c.taillesStockage(t)
	if total := e.Brut + e.Agrege + e.Logs + e.Base; total > 0 {
		l.Chiffres = append(l.Chiffres, chiffreSante{tailleLisible(total), "données"})
	}
	srv(l)

	if l, ok := c.ligneCalcul(ctx, t); ok {
		srv(l)
	}
	if l, ok := c.ligneRamasseMiettes(ctx, t); ok {
		srv(l)
	}

	if l, ok := c.ligneMemoireConteneur(ctx, t); ok {
		srv(l)
	}
	// Arrêts imprévus et tâches relancées (SPEC § 552 et 553).
	for _, l := range c.lignesMarche(t) {
		srv(l)
	}

	// mirador-maj-serveur (root, sur le VPS).
	srv(c.ligneMajServeur(ctx, t))

	// Réception des données.
	l = ligneSante{Etat: "ok", Icone: "envoi", Nom: "Réception des données", Sous: "agents, collecteurs et équipements · /api/agent/v1", Lien: "/machines", LienTexte: "Machines"}
	if v, ok := c.une(ctx, `60 * sum(rate(mirador_points_recus_total{job="mirador"}[5m]))`, t); ok {
		l.Chiffres = append(l.Chiffres, chiffreSante{nombreCourt(v) + " /min", "points reçus"})
		if v == 0 && t.Sub(c.opt.Debut) > 10*time.Minute {
			l.Etat, l.Alerte = "erreur", "aucune donnée reçue depuis 5 min"
		}
	}
	if v, ok := c.une(ctx, `sum(increase(mirador_points_rejetes_total{job="mirador"}[1h]))`, t); ok {
		l.Chiffres = append(l.Chiffres, chiffreSante{nombreCourt(v), "rejetés 1 h"})
	}
	if c.opt.Ingestion != nil {
		k := &c.opt.Ingestion.Compteurs
		refus := k.Refus401.Load() + k.Refus403.Load()
		l.Chiffres = append(l.Chiffres, chiffreSante{strconv.FormatUint(refus, 10), "jetons refusés"})
	}
	srv(l)

	// Stockage des métriques et logs.
	cons, _ := LireConservation(ctx, c.db)
	_, disque := c.cartesConservation(e, cons, t)
	l = ligneSante{Etat: "ok", Icone: "graphique", Nom: "Stockage des métriques", Lien: "/settings/retention", LienTexte: "Conservation"}
	l.Sous = "base de séries · " + strings.ToLower(premierTexte(disque.Texte, "place sur le disque"))
	switch disque.Classe {
	case "erreur":
		l.Etat, l.Alerte, l.Sous = "erreur", disque.Texte, "base de séries"
	case "attention":
		l.Etat, l.Alerte, l.Sous = "attention", disque.Texte, "base de séries"
	}
	l.Chiffres = append(l.Chiffres, chiffreSante{tailleLisible(e.Brut + e.Agrege), "taille"})
	if e.Series > 0 {
		l.Chiffres = append(l.Chiffres, chiffreSante{nombreCourt(float64(e.Series)), "séries"})
	}
	if disque.Total > 0 {
		l.Chiffres = append(l.Chiffres, chiffreSante{tailleLisible(disque.Libre), "disque libre"})
	}
	if c.opt.Metriques != nil {
		if jusqua, oui := c.opt.Metriques.Bloque(); oui {
			l.Etat, l.Alerte = "erreur", "mesures refusées : d'autres sont datées du futur, jusqu'au "+jusqua.In(fuseau.Load()).Format("02/01/2006 15:04")
		}
		ecritureEnPanne(&l, &c.opt.Metriques.Sante, t)
	}
	srv(l)
	if h := heuresure.EtatCourant(); h.Douteuse { // rien à dire le reste du temps (SPEC § 625)
		srv(ligneSante{Etat: "erreur", Icone: "horloge", Nom: "Heure du serveur", Sous: "l'heure d'avant est gardée, rien n'est supprimé",
			Alerte: "l'heure a avancé d'un coup de " + dureeLisible(h.Ecart) + " : à corriger sur le serveur (timedatectl)"})
	}
	l = ligneSante{Etat: "ok", Icone: "logs", Nom: "Logs", Sous: "syslog des équipements et journaux des agents", Lien: "/logs", LienTexte: "Logs"}
	if v, ok := c.une(ctx, `60 * sum(rate(mirador_logs_recues_total{job="mirador"}[5m]))`, t); ok {
		l.Chiffres = append(l.Chiffres, chiffreSante{nombreCourt(v) + " /min", "lignes"})
	}
	l.Chiffres = append(l.Chiffres, chiffreSante{tailleLisible(e.Logs), "taille"})
	if c.opt.Logs != nil {
		c.pertesLogs(&l, t)
	}
	srv(l)

	// Règles et alertes.
	srv(c.ligneRegles(t))
	// Notifications.
	srv(c.ligneNotifications(ctx, t))
	// Sauvegarde.
	srv(c.ligneSauvegarde(ctx, t))
	// Certificats des collecteurs.
	srv(c.ligneCertificats(ctx, t))
	// Sondes du serveur.
	l = ligneSondes(sondes, lues, essais.ServeurLocal, "Sondes du serveur", "depuis le VPS : sites publics, ping, DNS")
	if l.Etat == "eteint" && len(sondes) > 0 {
		// Aucune sonde faite depuis le VPS, mais il y en a sur les
		// collecteurs : le dire, sinon « aucune sonde » laisse croire que
		// la page Sondes est vide alors qu'elle en liste (retour du 04/12).
		l.Sous = accorderTexte("aucune sonde depuis le VPS · " + strconv.Itoa(len(sondes)) +
			" sonde(s) faite(s) par les collecteurs (voir leur carte)")
	}
	// Battement (HetrixTools…) : appel sortant du serveur, pas une sonde.
	// Le dire, sinon « aucune sonde depuis le VPS » laisse croire qu'il ne
	// part pas (retour du 08/12).
	if hb := c.battement(ctx); l.Etat == "eteint" && hb != "" {
		l.Sous += " · le heartbeat vers " + hb + " n'est pas une sonde (Réglages › Notifications)"
	}
	srv(l)
	// Page de statut publique.
	st := lireStatut(ctx, c.db)
	l = ligneSante{Etat: "eteint", Icone: "mur", Nom: "Page de statut publique", Sous: "désactivée · aucune adresse publique", Lien: "/settings/status-page", LienTexte: "Réglages"}
	if st.Actif && st.Jeton != "" {
		l.Etat, l.Sous = "ok", accorderTexte("publiée · "+strconv.Itoa(len(st.Applications))+" application(s) montrée(s)")
	}
	srv(l)
	// Autres services du serveur (SPEC § 335).
	for _, l := range c.lignesAutresServices(ctx, t) {
		srv(l)
	}
	return out
}

func (c *Console) ligneMajServeur(ctx context.Context, t time.Time) ligneSante {
	l := ligneSante{Etat: "ok", Icone: "telechargement", Nom: "mirador-maj-serveur", Root: true, Lien: "/settings/server", LienTexte: "Mise à jour",
		Sous: "VPS · lancé seulement à la demande (root : il pilote Docker) · n'ouvre aucun port · vérifie la signature"}
	v := c.vueMajServeur(ctx, t, false)
	switch {
	case !v.Active:
		l.Etat, l.Sous = "eteint", "pas installé : mise à jour du serveur à la main (docker pull)"
		return l
	case !v.Installe:
		l.Etat, l.Alerte = "attention", "service du VPS absent (dossier d'échange introuvable)"
	case v.Etat != nil && v.Etat.Etat == "echec":
		l.Etat, l.Alerte = "attention", premierTexte(v.Etat.Message, "dernière mise à jour en échec")
	case v.Service != nil && len(v.Service.Problemes) > 0:
		l.Etat, l.Alerte = "attention", v.Service.Problemes[0]
	}
	if v.Service != nil {
		l.Version = versionCourte(v.Service.Version)
		if v.Service.Le > 0 {
			l.Chiffres = append(l.Chiffres, chiffreSante{dureeLisible(t.Sub(time.Unix(v.Service.Le, 0))), "dernier contrôle"})
		}
	}
	switch {
	case v.Proposer && v.Derniere != "":
		l.Chiffres = append(l.Chiffres, chiffreSante{v.Derniere, "disponible"})
	case v.Derniere != "":
		l.Chiffres = append(l.Chiffres, chiffreSante{"à jour", "serveur"})
	}
	return l
}

func (c *Console) ligneRegles(t time.Time) ligneSante {
	l := ligneSante{Etat: "ok", Icone: "regles", Nom: "Règles et alertes", Lien: "/rules", LienTexte: "Règles"}
	if c.opt.Alertes == nil {
		l.Etat, l.Sous = "eteint", "moteur d'alertes arrêté"
		return l
	}
	s := c.opt.Alertes.Sante()
	enErreur, enAlerte := 0, 0
	for _, r := range s {
		if r.Erreur != "" {
			enErreur++
		}
		enAlerte += r.EnAlerte
	}
	l.Sous = accorderTexte(strconv.Itoa(len(s)) + " règle(s) chargée(s)")
	dern := c.opt.Alertes.DerniereEvaluationOK()
	switch {
	case dern.IsZero() && t.Sub(c.opt.Debut) > 5*time.Minute:
		l.Etat, l.Alerte = "erreur", "aucune évaluation réussie depuis le démarrage"
	case !dern.IsZero() && t.Sub(dern) > 5*time.Minute:
		l.Etat, l.Alerte = "erreur", "plus d'évaluation réussie depuis "+dureeLisible(t.Sub(dern))
	case enErreur > 0:
		l.Etat, l.Alerte = "attention", accorderTexte(strconv.Itoa(enErreur)+" règle(s) en erreur")
	}
	if !dern.IsZero() {
		l.Chiffres = append(l.Chiffres, chiffreSante{dureeLisible(t.Sub(dern)), "dernier tour"})
	}
	l.Chiffres = append(l.Chiffres, chiffreSante{strconv.Itoa(enErreur), "en erreur"}, chiffreSante{strconv.Itoa(enAlerte), "en alerte"})
	return l
}

func (c *Console) ligneNotifications(ctx context.Context, t time.Time) ligneSante {
	l := ligneSante{Etat: "ok", Icone: "courrier", Nom: "Notifications", Lien: "/settings/notifications", LienTexte: "Canaux"}
	if c.opt.Postier == nil {
		l.Etat, l.Sous = "eteint", "envoi des notifications arrêté"
		return l
	}
	canaux, _, hbErreur := c.opt.Postier.Etat()
	var parts, pannes []string
	for _, k := range canaux {
		if k.EnPanne {
			txt := majusculeDebut(k.Nom) + " en panne"
			if k.Erreur != "" {
				txt += " (" + k.Erreur + ")"
			}
			pannes = append(pannes, txt)
			if k.Role == "principal" {
				l.Etat = "erreur"
			}
		} else {
			parts = append(parts, majusculeDebut(k.Nom)+" OK")
		}
	}
	switch {
	case len(canaux) == 0:
		l.Etat, l.Alerte = "attention", "aucun canal : les alertes ne partent nulle part"
	case len(pannes) > 0:
		if l.Etat != "erreur" {
			l.Etat = "attention"
		}
		l.Alerte = strings.Join(pannes, " · ")
	}
	if hb := c.battement(ctx); hb != "" {
		// Heartbeat en échec (SPEC § 335) : plus personne ne préviendrait si
		// le serveur s'arrêtait.
		if hbErreur != "" {
			if l.Etat == "ok" {
				l.Etat = "attention"
			}
			l.Alerte = strings.TrimPrefix(l.Alerte+" · heartbeat vers "+hb+" en échec : "+strings.TrimPrefix(hbErreur, "heartbeat : "), " · ")
		} else {
			parts = append(parts, "heartbeat vers "+hb)
		}
	}
	l.Sous = strings.Join(parts, " · ")
	if c.opt.Aiguilleur != nil && c.opt.Aiguilleur.Mode() == notif.Ombre {
		l.Sous = strings.TrimPrefix(l.Sous+" · mode ombre : aucune notification envoyée", " · ")
	}
	// Envois des dernières 24 h (table envois, heures en millisecondes).
	ok, echec := 0, 0
	if rows, err := c.db.QueryContext(ctx, `SELECT statut, COUNT(*) FROM envois WHERE le >= ? AND type <> 'test' GROUP BY statut`, t.Add(-24*time.Hour).UnixMilli()); err == nil {
		for rows.Next() {
			var st string
			var n int
			if rows.Scan(&st, &n) == nil {
				switch st {
				case "ok":
					ok = n
				case "echec":
					echec = n
				}
			}
		}
		c.lectureIncomplete(rows.Err(), "ligneNotifications")
		_ = rows.Close()
	}
	l.Chiffres = append(l.Chiffres, chiffreSante{strconv.Itoa(ok), "envoyées 24 h"}, chiffreSante{strconv.Itoa(echec), "échecs 24 h"})
	if n := c.opt.Postier.TailleFile(ctx); n > 0 {
		l.Chiffres = append(l.Chiffres, chiffreSante{strconv.Itoa(n), "en attente"})
	}
	return l
}

func (c *Console) ligneSauvegarde(ctx context.Context, t time.Time) ligneSante {
	l := ligneSante{Etat: "ok", Icone: "sauvegarde", Nom: "Sauvegarde du serveur", Lien: "/settings/backups", LienTexte: "Sauvegarde de Mirador"}
	r, _ := sauvegarde.LireReglages(ctx, c.db)
	der, trouvee, _ := sauvegarde.DerniereReussie(ctx, c.db)
	switch {
	case !trouvee:
		l.Etat, l.Alerte = "erreur", "aucune sauvegarde réussie : la base du serveur n'est pas sauvegardée"
	case t.Sub(time.Unix(der.Fin, 0)) > 48*time.Hour:
		l.Etat, l.Alerte = "attention", "dernière réussite il y a "+dureeLisible(t.Sub(time.Unix(der.Fin, 0)))
	}
	if trouvee {
		l.Sous = "dernière réussie il y a " + dureeLisible(t.Sub(time.Unix(der.Fin, 0)))
		l.Chiffres = append(l.Chiffres, chiffreSante{tailleLisible(der.Taille), "taille"})
	}
	if r.Actif {
		l.Sous = strings.TrimPrefix(l.Sous+" · chaque jour", " · ")
		if p := r.Prochaine(t); !p.IsZero() {
			l.Chiffres = append(l.Chiffres, chiffreSante{"dans " + dureeLisible(p.Sub(t)), "prochaine"})
		}
	} else {
		l.Sous = strings.TrimPrefix(l.Sous+" · pas de sauvegarde planifiée", " · ")
		if l.Etat == "ok" {
			l.Etat, l.Alerte = "attention", "sauvegarde quotidienne désactivée"
		}
	}
	return l
}

func (c *Console) ligneCertificats(ctx context.Context, t time.Time) ligneSante {
	l := ligneSante{Etat: "eteint", Icone: "cadenas", Nom: "Certificats (Let's Encrypt)", Sous: "aucun certificat demandé (syslog TLS des collecteurs)",
		Lien: "/settings/certificates", LienTexte: "Certificats"}
	cs, _ := certsyslog.ListerCollecteurs(ctx, c.db)
	reste, rouge, orange := time.Duration(math.MaxInt64), "", false
	var noms []string
	for _, k := range cs {
		if k.Etat.Fin == 0 && !k.Etat.CSR {
			continue
		}
		noms = append(noms, premierTexte(k.Etat.Nom, k.Nom))
		if k.Etat.Erreur != "" && l.Alerte == "" {
			l.Alerte = k.Nom + " : " + k.Etat.Erreur
		}
		if k.Etat.Fin > 0 {
			// Délais propres à chaque certificat (court ou non, SPEC § 391).
			r := time.Unix(k.Etat.Fin, 0).Sub(t)
			renouveler, _, limite := certsyslog.Delais(k.Etat.Certificat)
			if reste = min(reste, r); r <= limite && rouge == "" {
				if rouge = "expire dans " + resteCertificat(r); r <= 0 {
					rouge = "certificat expiré"
				}
			}
			orange = orange || r <= renouveler
		}
	}
	if len(noms) == 0 {
		return l
	}
	l.Etat, l.Sous = "ok", strings.Join(noms, " · ")+" · renouvellement automatique"
	switch {
	case rouge != "":
		l.Etat, l.Alerte = "erreur", rouge
	case orange, l.Alerte != "":
		l.Etat = "attention"
	}
	if reste != math.MaxInt64 {
		k := chiffreSante{resteCertificat(reste), "expire dans"}
		if reste <= 0 {
			k = chiffreSante{"expiré", "certificat"}
		}
		l.Chiffres = append(l.Chiffres, k)
	}
	return l
}

// ligneSondes : sondes faites par depuis (serveur ou un collecteur).
func ligneSondes(sondes []essais.Sonde, lues map[string]map[string]alertes.Echantillon, depuis, nom, sous string) ligneSante {
	l := ligneSante{Etat: "eteint", Icone: "globe", Nom: nom, Sous: "aucune sonde", Lien: "/probes", LienTexte: "Sondes"}
	n, echecs := 0, 0
	for _, s := range sondes {
		if s.Depuis != depuis {
			continue
		}
		n++
		if _, classe, _ := etatSondeLue(lues, s); classe == "erreur" {
			echecs++
		}
	}
	if n == 0 {
		return l
	}
	l.Etat, l.Sous = "ok", sous
	if echecs > 0 {
		l.Etat, l.Alerte = "attention", accorderTexte(strconv.Itoa(echecs)+" sonde(s) en échec")
	}
	l.Chiffres = []chiffreSante{{strconv.Itoa(n), "sondes"}, {strconv.Itoa(echecs), "en échec"}}
	return l
}

// --- Collecteurs ---------------------------------------------------------------

func (c *Console) carteCollecteurSante(ctx context.Context, m flotte.InfoMachine, sondes []essais.Sonde, lues map[string]map[string]alertes.Echantillon, t time.Time) carteSante {
	k := carteSante{Titre: "Collecteur · " + m.Nom, Icone: "reseau"}
	k.Sous = premierTexte(m.Site, "sans site") + " · aucun service root (seul le réglage du ping se fait en root, au démarrage)"
	page := "/machines/" + url.PathEscape(m.Nom)
	lan := func(l ligneSante) { l.Zone = "lan"; k.Lignes = append(k.Lignes, l) }
	inst := `instance=` + strconv.Quote(m.Nom)

	// Le collecteur lui-même.
	l := ligneSante{Etat: "ok", Icone: "reseau", Nom: "mirador-collector", Version: versionCourte(m.Version), Lien: page, LienTexte: "Page",
		Sous: "écoute seulement sur le LAN · mise à jour signée"}
	if m.VuLe == 0 || t.Sub(time.Unix(m.VuLe, 0)) > delaiMuette {
		// Nom du collecteur dans le texte : le résumé « services à
		// regarder » en montrait deux identiques (revue du 27/11).
		l.Etat, l.Alerte = "erreur", m.Nom+" muet : plus de données depuis "+dureeLisible(t.Sub(time.Unix(m.VuLe, 0)))
		if m.VuLe == 0 {
			l.Alerte = m.Nom + " : jamais vu, aucune donnée reçue"
		}
	}
	if m.VuLe > 0 {
		l.Chiffres = append(l.Chiffres, chiffreSante{dureeLisible(t.Sub(time.Unix(m.VuLe, 0))), "dernier envoi"})
	}
	if v, ok := c.une(ctx, `max(mirador_agent_resident_memory_bytes{`+inst+`})`, t); ok {
		l.Chiffres = append(l.Chiffres, chiffreSante{tailleLisible(int64(v)), "mémoire"})
	}
	if v, ok := c.une(ctx, `100 * (1 - avg(rate(node_cpu_seconds_total{mode="idle", `+inst+`}[5m])))`, t); ok {
		l.Chiffres = append(l.Chiffres, chiffreSante{strconv.FormatFloat(v, 'f', 0, 64) + " %", "CPU machine"})
	}
	lan(l)

	// Compagnon des processus (0.6.13).
	l = ligneSante{Etat: "ok", Icone: "cpu", Nom: "Compagnon des processus", Lien: page, LienTexte: "Page",
		Sous: "mirador-collector-processus · sans réseau · voit tous les processus de la machine"}
	if v, ok := c.une(ctx, `max(last_over_time(mirador_collecteur_compagnon{`+inst+`}[10m]))`, t); !ok {
		l.Etat, l.Sous = "eteint", "arrive avec le collecteur 0.6.13 (puis relancer une fois le script d'installation)"
	} else if v == 0 {
		l.Etat, l.Alerte = "attention", "pas installé : relancer une fois le script d'installation du collecteur"
	}
	lan(l)

	// Syslog, SNMP, UniFi : vue de l'onglet « Collecte ».
	eqs, _ := flotte.EquipementsDe(ctx, c.db, m.ID)
	sys := c.syslogAvecAvancement(ctx, m, t)
	snmp := c.snmpDe(ctx, m)
	v := c.collecteDe(ctx, m, eqs, sys, snmp, "", "", "", t)

	l = ligneSante{Etat: etatDeClasse(v.SyslogClasse), Icone: "cadenas", Nom: "Syslog TLS", Lien: page + "#syslog", LienTexte: "Voir",
		Sous: strings.TrimPrefix(strings.TrimSpace(v.SyslogEtat+" · "+v.SyslogDetail), "· ")}
	if l.Probleme() {
		l.Alerte, l.Sous = v.SyslogEtat, v.SyslogDetail
	}
	if l.Etat != "eteint" {
		l.Chiffres = append(l.Chiffres, chiffreSante{strconv.Itoa(len(v.Emetteurs)), "émetteurs"}, chiffreSante{strconv.Itoa(v.Refus24h), "refus 24 h"})
	}
	lan(l)

	lan(c.ligneFluxCollecteur(ctx, m, t))

	l = ligneSante{Etat: "eteint", Icone: "stockage", Nom: "SNMP v3", Sous: "aucun relevé SNMP", Lien: page + "#snmp", LienTexte: "Voir"}
	if v.SNMPActifs > 0 {
		l.Etat, l.Sous = "ok", "relevé en lecture seule, authentifié et chiffré"
		ko := 0
		for _, x := range v.Lignes {
			if x.SNMP != nil && x.SNMP.Classe == "erreur" {
				ko++
			}
		}
		if ko > 0 {
			l.Etat, l.Alerte = "attention", accorderTexte(strconv.Itoa(ko)+" équipement(s) sans réponse")
		}
		l.Chiffres = []chiffreSante{{strconv.Itoa(v.SNMPActifs), "équipements"}, {strconv.Itoa(ko), "sans réponse"}}
	}
	lan(l)

	l = ligneSante{Etat: etatDeClasse(v.UniFi.Classe), Icone: "wifi", Nom: "Contrôleur UniFi", Lien: page + "#unifi", LienTexte: "Voir",
		Sous: premierTexte(strings.TrimSpace(v.UniFi.Texte+" · "+v.UniFi.Detail), "aucun contrôleur")}
	l.Sous = strings.Trim(l.Sous, " ·")
	if v.UniFi.Texte == "" {
		l.Etat, l.Sous = "eteint", "aucun contrôleur UniFi"
	}
	if l.Probleme() {
		l.Alerte = v.UniFi.Texte
	}
	// Chiffres (retour du 08/12 : ligne sans chiffres) : équipements UniFi
	// et clients connectés, au dernier relevé (5 min).
	if snmp.UniFi != nil && l.Etat != "eteint" {
		ui := `instance=` + strconv.Quote(snmp.UniFi.Machine)
		nb := func(serie string) string {
			n, _ := c.une(ctx, `count(last_over_time(`+serie+`{job="unifi", `+ui+`}[10m]))`, t)
			return strconv.FormatFloat(n, 'f', 0, 64)
		}
		l.Chiffres = append(l.Chiffres, chiffreSante{nb("unpoller_device_info"), "équipements"}, chiffreSante{nb("unpoller_client_uptime_seconds"), "clients"})
	}
	lan(l)

	// Leazone (SPEC § 163) : étendues et baux DHCP lus.
	if v.Leazone.Regle != nil {
		l = ligneSante{Etat: etatDeClasse(v.Leazone.Etat.Classe), Icone: "reseau", Nom: "Leazone (DHCP)", Lien: page + "#leazone", LienTexte: "Voir",
			Sous: strings.Trim(strings.TrimSpace(v.Leazone.Etat.Texte+" · "+v.Leazone.Etat.Detail), " ·")}
		if l.Probleme() {
			l.Alerte = v.Leazone.Etat.Texte
		}
		li := `instance=` + strconv.Quote(v.Leazone.Regle.Machine)
		nb := func(serie string) string {
			n, _ := c.une(ctx, `count(last_over_time(`+serie+`{`+li+`}[35m]))`, t)
			return strconv.FormatFloat(n, 'f', 0, 64)
		}
		l.Chiffres = append(l.Chiffres, chiffreSante{nb("mirador_dhcp_etendue_info"), "étendues"}, chiffreSante{nb("mirador_dhcp_bail_info"), "baux"})
		lan(l)
	}

	// Autres relevés de l'onglet « Collecte » (SPEC § 335).
	for _, l := range c.lignesReleves(ctx, m, v, t) {
		lan(l)
	}

	lan(ligneSondes(sondes, lues, m.Nom, "Sondes du LAN", "faites depuis le collecteur"))
	return k
}

// --- Agents et envois directs ------------------------------------------------------

func (c *Console) cartesAgentsSante(ctx context.Context, machines []flotte.InfoMachine, t time.Time) []carteSante {
	k := carteSante{Titre: "Agents des machines", Icone: "ecran", Sous: "deux morceaux par machine : l'agent et son assistant root"}
	cible, _ := flotte.CibleGlobale(ctx, c.db)

	// Agents.
	var avecAgent []flotte.InfoMachine
	for _, m := range machines {
		if m.Type == "agent" && m.Statut == "approuvee" && m.Version != "" {
			avecAgent = append(avecAgent, m)
		}
	}
	l := ligneSante{Etat: "ok", Icone: "machines", Nom: "Agents", Lien: "/updates", LienTexte: "Mises à jour", Zone: "lan"}
	enLigne, aJour, retard, echec := 0, 0, 0, 0
	echanges, postQuantiques := 0, 0 // liaisons connues (SPEC § 575)
	var muettes, enEchec []string
	for _, m := range avecAgent {
		if t.Sub(time.Unix(m.VuLe, 0)) <= delaiMuette {
			enLigne++
		} else {
			muettes = append(muettes, m.Nom)
		}
		if m.Echange != "" {
			echanges++
			if m.PostQuantique() {
				postQuantiques++
			}
		}
		cm := cible
		if m.VersionCible != "" {
			cm = m.VersionCible
		}
		switch etatMaj(m, cm) {
		case majAJour:
			aJour++
		case majEchec:
			echec++
			enEchec = append(enEchec, m.Nom)
		default:
			retard++
		}
	}
	switch {
	case len(avecAgent) == 0:
		l.Etat, l.Sous = "eteint", "aucune machine avec agent"
	case aJour == len(avecAgent):
		l.Sous = "tous à jour" + texteSi(cible != "", " ("+cible+")") + " · mise à jour signée, par machine"
	default:
		l.Sous = strconv.Itoa(aJour) + " sur " + strconv.Itoa(len(avecAgent)) + " à jour" + texteSi(cible != "", " ("+cible+")")
	}
	switch {
	case echec > 0:
		l.Etat, l.Alerte = "attention", "mise à jour en échec : "+resumeNoms(enEchec)
	case len(muettes) > 0:
		l.Etat, l.Alerte = "attention", accorderTexte(strconv.Itoa(len(muettes))+" muette(s) : ")+resumeNoms(muettes)
	}
	total := strconv.Itoa(len(avecAgent))
	l.Chiffres = []chiffreSante{{strconv.Itoa(enLigne) + " / " + total, "en ligne"}, {strconv.Itoa(aJour) + " / " + total, "à jour"}}
	if echanges > 0 { // un agent plus ancien ne le dit pas : pas compté
		l.Chiffres = append(l.Chiffres, chiffreSante{strconv.Itoa(postQuantiques) + " / " + strconv.Itoa(echanges), "post-quantique"})
	}

	k.Lignes = append(k.Lignes, l)

	// Assistants root (SPEC § 124, maquette validée le 23/11) : une ligne à
	// part, sous celle des agents ; les deux morceaux sont expliqués en tête
	// de carte et détaillés machine par machine.
	rs := c.racines(ctx, t)
	if len(rs) > 0 {
		r := ligneSante{Etat: "ok", Icone: "bouclier", Nom: "Assistants root", Root: true, RootTexte: "root · sans réseau", Zone: "lan",
			Lien: "#par-machine", LienTexte: "Par machine",
			Sous: "relevé toutes les 15 min sur chaque machine · se mettent à jour avec l'agent (signature revérifiée par root)"}
		var anciens, fautifs []string
		nbAJour := 0
		for inst, x := range rs {
			if x.Ancien() {
				anciens = append(anciens, inst)
			}
			if x.Erreurs > 0 {
				fautifs = append(fautifs, inst)
			}
			if !x.ConnuAJour || x.AJour {
				nbAJour++
			}
		}
		sort.Strings(anciens)
		sort.Strings(fautifs)
		switch {
		case len(anciens) > 0:
			r.Etat, r.Alerte = "attention", "relevé ancien sur "+resumeNoms(anciens)
		case len(fautifs) > 0:
			r.Etat, r.Alerte = "attention", "erreurs sur "+resumeNoms(fautifs)
		case nbAJour < len(rs):
			r.Etat, r.Alerte = "attention", accorderTexte(strconv.Itoa(len(rs)-nbAJour)+" à mettre à jour")
		}
		r.Chiffres = []chiffreSante{{strconv.Itoa(nbAJour) + " / " + strconv.Itoa(len(rs)), "à jour"},
			{dureeLisible(plusVieux(rs)), "relevé le plus ancien"}}
		k.Lignes = append(k.Lignes, r)
	}
	// Pare-feu lus par les agents (SPEC § 336).
	if len(avecAgent) > 0 {
		k.Lignes = append(k.Lignes, c.ligneFluxAgents(ctx, avecAgent, t))
	}
	k.Lignes = append(k.Lignes, c.ligneScriptBlocage(ctx, t))
	k.Duo = true
	k.ParMachine = lignesParMachine(avecAgent, rs, cible, t)
	k.parMachineL = func(l i18n.Langue) []ligneParMachine { return lignesParMachineL(avecAgent, rs, cible, t, l) }
	cartes := []carteSante{k}

	e := carteSante{Titre: "Envois directs des équipements", Icone: "bouclier", Sous: "sans agent : Telegraf ou autre, avec un jeton propre"}
	// Envois directs (Telegraf d'OPNsense…) : machine sans agent avec son token.
	for _, m := range machines {
		if m.Type != "agent" || m.Statut != "approuvee" || m.Version != "" || m.TokensActifs == 0 {
			continue
		}
		l := ligneSante{Etat: "ok", Icone: "bouclier", Nom: "Envoi direct · " + m.Nom, Zone: "lan",
			Lien: "/machines/" + url.PathEscape(m.Nom), LienTexte: "Voir", Sous: "jeton propre (Telegraf ou autre)"}
		if m.IPsAutorisees != "" {
			l.Sous += " · adresses autorisées " + m.IPsAutorisees
		}
		var envoi int64
		var refus bool
		if c.opt.Ingestion != nil {
			envoi, _ = c.opt.Ingestion.DerniereReception(m.ID)
			if r, ok := c.opt.Ingestion.DernierRefus(m.ID); ok && r.T > envoi {
				refus = true
				l.Etat, l.Alerte = "erreur", "envoi refusé : "+r.Motif+texteSi(r.Adresse != "", " (depuis "+r.Adresse+")")
			}
		}
		switch {
		case envoi > 0:
			l.Chiffres = append(l.Chiffres, chiffreSante{dureeLisible(t.Sub(time.Unix(envoi, 0))), "dernier envoi"})
			if !refus && t.Sub(time.Unix(envoi, 0)) > 10*time.Minute {
				l.Etat, l.Alerte = "attention", "plus rien reçu depuis "+dureeLisible(t.Sub(time.Unix(envoi, 0)))
			}
		case !refus && t.Sub(c.opt.Debut) > 10*time.Minute:
			l.Etat, l.Alerte = "attention", "rien reçu avec ce jeton depuis le démarrage du serveur"
		}
		e.Lignes = append(e.Lignes, l)
	}
	if len(e.Lignes) > 0 {
		cartes = append(cartes, e)
	}
	return cartes
}

// --- Petits outils ---------------------------------------------------------------

// une : valeur d'une requête à un seul résultat.
func (c *Console) une(ctx context.Context, expr string, t time.Time) (float64, bool) {
	ech, err := c.instant(ctx, expr, t)
	if err != nil || len(ech) != 1 || math.IsNaN(ech[0].Valeur) || math.IsInf(ech[0].Valeur, 0) {
		return 0, false
	}
	return ech[0].Valeur, true
}

func (c *Console) adresseInterface(ctx context.Context) string {
	a := lireInterface(ctx, c.db).Ingestion
	if u, err := url.Parse(a); err == nil && u.Host != "" {
		return u.Host
	}
	return ""
}

func etatDeClasse(classe string) string {
	switch classe {
	case "ok", "attention", "erreur":
		return classe
	case "", "gris":
		return "eteint"
	}
	return "ok"
}

func versionCourte(v string) string {
	if i := strings.IndexByte(v, ' '); i > 0 {
		return v[:i]
	}
	return v
}

// nombreCourt : « 823 », « 1 029 », « 24 k », « 1,2 M » (écriture française ;
// i18n.Valeur pour l'anglais).
func nombreCourt(v float64) string {
	switch {
	case v >= 1e6:
		return virgule(strconv.FormatFloat(v/1e6, 'f', 1, 64)) + " M"
	case v >= 10000:
		return strconv.FormatFloat(v/1000, 'f', 0, 64) + " k"
	case v >= 1000:
		return nombreLisible(int(math.Round(v)))
	case v >= 10 || v == math.Trunc(v):
		return strconv.FormatFloat(v, 'f', 0, 64)
	}
	return virgule(strconv.FormatFloat(v, 'f', 1, 64))
}

func premierTexte(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

func texteSi(c bool, s string) string {
	if c {
		return s
	}
	return ""
}

func nomSimple(n string) string { return strings.TrimPrefix(n, "Envoi direct · ") }

// objectifCPU : objectif du serveur (PROGRES, étape 3) : moins de 5 % d'un cœur.
const objectifCPU = 5.0

// demarrageCPU : après un démarrage, l'objectif n'est pas jugé tant que
// les 15 min regardées contiennent encore le calcul du démarrage.
const demarrageCPU = 20 * time.Minute

// alerteCPU : début de l'alerte « au-dessus de l'objectif » (suivi du
// pourcentage et d'une parenthèse fermante). Traduit à part : le « % d' »
// du texte ne peut pas servir de modèle au catalogue.
const alerteCPU = "au-dessus de l'objectif de 5 % d'un cœur sur 1 h, hors interface ("

// alerteCPU15 : même alerte, jugée sur 15 min (serveur en marche depuis
// moins de fenetreCPU1h).
const alerteCPU15 = "au-dessus de l'objectif de 5 % d'un cœur sur 15 min, hors interface ("

// fenetreCPU1h : marche minimale pour juger sur 1 h. 1 h 05 et non 1 h :
// la fenêtre ne doit plus contenir les premières minutes du démarrage
// (même marge que demarrageCPU pour les 15 min).
const fenetreCPU1h = time.Hour + 5*time.Minute

// nomsParties : libellés des parties comptées (charge).
var nomsParties = map[string]string{"mesures": "réception des mesures", "logs": "réception des logs",
	"alertes": "règles d'alerte", "interface": "interface", "fond": "tâches de fond"}

// ligneCalcul : temps de calcul du serveur sur 15 min, total et par partie
// (retour du 26/11 : 4,9 % pour un objectif de 5 %, sans savoir qui
// consomme). Les parties comptent le temps passé (proche du CPU) ; le
// ramasse-miettes est à part.
func (c *Console) ligneCalcul(ctx context.Context, t time.Time) (ligneSante, bool) {
	total, ok := c.une(ctx, `100 * rate(mirador_serveur_cpu_secondes_total{job="mirador"}[15m])`, t)
	if !ok {
		return ligneSante{}, false
	}
	pct := func(v float64) string { return strings.Replace(strconv.FormatFloat(v, 'f', 1, 64), ".", ",", 1) + " %" }
	l := ligneSante{Etat: "ok", Icone: "cpu", Nom: "Temps de calcul",
		Sous: "part d'un cœur sur 15 min, et ce qui la prend (objectif : moins de 5 % sur 1 h, hors interface)"}
	l.Chiffres = append(l.Chiffres, chiffreSante{pct(total), "au total"})
	type part struct {
		nom string
		v   float64
	}
	var parts []part
	interfaceV := 0.0
	if ech, err := c.instant(ctx, `100 * rate(mirador_serveur_temps_secondes_total{job="mirador"}[15m])`, t); err == nil {
		for _, e := range ech {
			if n := nomsParties[e.Etiquettes.Get("partie")]; n != "" {
				parts = append(parts, part{n, e.Valeur})
			}
			if e.Etiquettes.Get("partie") == "interface" {
				interfaceV = e.Valeur
			}
		}
	}
	// Objectif jugé sans la part « interface » (décision du 04/12) : la
	// carte couvre 15 min, et regarder la page fait monter ce chiffre ;
	// naviguer est un usage normal, pas un travail de fond. Le total reste
	// affiché tel quel.
	// Jugé sur 1 h (SPEC § 157) : en régime le serveur est à ~4 %, avec
	// des pointes de 15 min à 5-6 % (rattrapage, gros calcul) qui faisaient
	// passer la carte en « à regarder » pour rien. Sur 1 h, une pointe
	// isolée ne suffit plus ; une hausse qui dure, si. Moins d'une heure de
	// données (démarrage) : les 15 min servent.
	// Serveur redémarré depuis moins d'une heure (mise à jour) : la fenêtre
	// de 1 h mêle l'ancien programme et tout le calcul du démarrage
	// (compteur repris à zéro, relecture de la base) : vu le 17/12, 5,2 %
	// « sur 1 h » 18 min après une mise à jour, pour 4,0 % sur 15 min. On
	// juge alors sur les 15 min, et pas du tout pendant les premières
	// minutes (le démarrage est encore dans ces 15 min).
	hors := max(0, total-interfaceV)
	enMarche := time.Duration(1 << 62) // inconnu (tests) : comme un serveur en marche depuis longtemps
	if !c.opt.Debut.IsZero() {
		enMarche = t.Sub(c.opt.Debut)
	}
	debutAlerte := alerteCPU15
	if enMarche >= fenetreCPU1h {
		debutAlerte = alerteCPU
		if t1, ok := c.une(ctx, `100 * rate(mirador_serveur_cpu_secondes_total{job="mirador"}[1h])`, t); ok {
			i1, _ := c.une(ctx, `100 * rate(mirador_serveur_temps_secondes_total{job="mirador", partie="interface"}[1h])`, t)
			hors = max(0, t1-i1)
		}
	}
	if enMarche < demarrageCPU {
		l.Sous += " · démarrage récent : objectif jugé après " + dureeLisible(demarrageCPU)
	} else if hors >= objectifCPU {
		l.Etat, l.Alerte = "attention", debutAlerte+pct(hors)+")"
	}
	if v, ok := c.une(ctx, `100 * rate(mirador_serveur_cpu_gc_secondes_total{job="mirador"}[15m])`, t); ok {
		parts = append(parts, part{"ramasse-miettes", v})
	}
	sort.Slice(parts, func(i, j int) bool { return parts[i].v > parts[j].v })
	for _, p := range parts {
		l.Chiffres = append(l.Chiffres, chiffreSante{pct(p.v), p.nom})
	}
	return l, true
}

// Textes de la ligne « Ramasse-miettes » (SPEC § 237).
const (
	sousRamasse        = "nettoyage de la mémoire de Go, sur 15 min : moins il reste de marge avant le nettoyage, plus il passe souvent"
	sousRamassePlafond = "nettoyage de la mémoire de Go, sur 15 min : le plafond GOMEMLIMIT réduit la marge ; le relever espacerait les passages"
	// Plafond déjà au maximum sûr pour la limite du conteneur (SPEC § 240) :
	// conseiller de le relever seul pousserait au même arrêt brutal que le 18/12.
	sousRamassePlafondMax = "nettoyage de la mémoire de Go, sur 15 min : le plafond GOMEMLIMIT réduit la marge ; il est déjà au plus haut pour la limite du conteneur, le relever demande d'augmenter aussi mem_limit"
	// alerteGOMEMLIMIT : début de l'alerte, suivi de « 230,0 Mo) » après une espace (SPEC § 239).
	alerteGOMEMLIMIT = "GOMEMLIMIT trop près de la limite du conteneur, le noyau peut tuer le serveur (au plus"
)

// ligneRamasseMiettes : pourquoi le ramasse-miettes prend du temps de calcul
// (SPEC § 237, 2,8 % d'un cœur vu le 18/12). Son coût dépend de deux
// choses : la mémoire allouée par minute, et la marge laissée avant chaque
// nettoyage (objectif du tas moins mémoire vivante). Quand GOMEMLIMIT
// décide de cette marge, la phrase le dit. Ligne d'information : l'objectif
// de temps de calcul est jugé par la ligne au-dessus.
func (c *Console) ligneRamasseMiettes(ctx context.Context, t time.Time) (ligneSante, bool) {
	vivant, ok := c.une(ctx, `mirador_go_tas_vivant_octets{job="mirador"}`, t)
	if !ok || vivant <= 0 {
		return ligneSante{}, false // ancien serveur : séries pas encore écrites
	}
	objectif, _ := c.une(ctx, `mirador_go_tas_objectif_octets{job="mirador"}`, t)
	plafond, _ := c.une(ctx, `mirador_go_plafond_octets{job="mirador"}`, t)
	gogc, _ := c.une(ctx, `mirador_go_gogc_pourcent{job="mirador"}`, t)
	l := ligneSante{Etat: "ok", Icone: "cpu", Nom: "Ramasse-miettes", Sous: sousRamasse}
	g := charge.MemoireGo{Vivant: uint64(vivant), Objectif: uint64(objectif), GOGC: uint64(gogc)}
	limite, _ := c.une(ctx, `mirador_go_limite_conteneur_octets{job="mirador"}`, t)
	if g.PlafondDecide() {
		l.Sous = sousRamassePlafond
		if limite > 0 && plafond >= float64(charge.PlafondConseille(int64(limite))) {
			l.Sous = sousRamassePlafondMax
		}
	}
	un := func(v float64) string { return strings.Replace(strconv.FormatFloat(v, 'f', 1, 64), ".", ",", 1) }
	if v, ok := c.une(ctx, `60 * rate(mirador_go_nettoyages_total{job="mirador"}[15m])`, t); ok {
		l.Chiffres = append(l.Chiffres, chiffreSante{un(v), "passages par minute"})
	}
	if v, ok := c.une(ctx, `60 * rate(mirador_go_alloue_octets_total{job="mirador"}[15m])`, t); ok {
		l.Chiffres = append(l.Chiffres, chiffreSante{tailleLisible(int64(v)), "alloués par minute"})
	}
	l.Chiffres = append(l.Chiffres, chiffreSante{tailleLisible(int64(vivant)), "mémoire vivante"})
	if objectif > vivant {
		l.Chiffres = append(l.Chiffres, chiffreSante{tailleLisible(int64(objectif - vivant)), "marge avant nettoyage"})
	}
	// Plafond absent : Go donne la plus grande valeur possible (pas affichée).
	if plafond > 0 && plafond < 1<<50 {
		l.Chiffres = append(l.Chiffres, chiffreSante{tailleLisible(int64(plafond)), "plafond (GOMEMLIMIT)"})
	}
	// SPEC § 239 : plafond trop près de la limite du conteneur. Go ne compte
	// pas les fichiers de la base projetés en mémoire (52 Mio le 18/12) :
	// le conteneur dépasse sa limite et le noyau tue le serveur.
	if limite > 0 {
		l.Chiffres = append(l.Chiffres, chiffreSante{tailleLisible(int64(limite)), "limite du conteneur"})
		if conseille := charge.PlafondConseille(int64(limite)); plafond > float64(conseille) {
			l.Etat, l.Alerte = "attention", alerteGOMEMLIMIT+" "+tailleLisible(conseille)+")"
		}
	}
	return l, true
}

// --- Traduction de la page -------------------------------------------------------

// texteSante : un texte calculé de la page dans la langue demandée. Le
// texte entier d'abord (traduction exacte ou modèle du catalogue) ; sinon
// chaque morceau séparé par « · » à part (noms, versions et textes inconnus
// restent tels quels). Accord anglais ensuite (« (s) » selon le nombre).
// Le français est rendu tel quel.
func texteSante(l i18n.Langue, s string) string {
	if l != i18n.EN || s == "" {
		return s
	}
	if v := i18n.T(l, s); v != s {
		return accorderTexteL(l, v) // traduction exacte
	}
	// Plusieurs morceaux, tous connus (traduits, ou un seul mot : nom,
	// adresse, version) : chacun à part. Sinon un modèle pris sur le texte
	// entier avalerait la suite dans sa dernière valeur (« dernière réussie
	// il y a 3 min · chaque jour » → « … 3 min · chaque jour ago »).
	if p := strings.Split(s, " · "); len(p) > 1 {
		connus := true
		for _, m := range p {
			connus = connus && (!strings.Contains(m, " ") || i18n.Message(l, m) != m ||
				strings.HasPrefix(m, "il y a ") || strings.HasPrefix(m, "dans "))
		}
		if connus {
			for i := range p {
				p[i] = texteSante(l, p[i])
			}
			return strings.Join(p, " · ")
		}
	}
	if v := i18n.Message(l, s); v != s {
		return accorderTexteL(l, v)
	}
	for _, debut := range []string{alerteCPU, alerteCPU15, alerteGOMEMLIMIT} {
		if strings.HasPrefix(s, debut) {
			return i18n.T(l, debut) + i18n.Valeur(l, strings.TrimPrefix(s, debut))
		}
	}
	p := strings.Split(s, " · ")
	if len(p) == 1 {
		// Date relative (« il y a 4 min », « dans 3 h ») : mise en forme seule.
		if strings.HasPrefix(s, "il y a ") || strings.HasPrefix(s, "dans ") {
			return i18n.Valeur(l, s)
		}
		return s
	}
	for i := range p {
		p[i] = texteSante(l, p[i])
	}
	return strings.Join(p, " · ")
}

// traduireSante : textes de la page en anglais (calculés en français,
// comme la pastille du menu qui ne garde que des nombres). Le bandeau
// « à regarder » est refait à partir des lignes traduites.
func traduireSante(l i18n.Langue, d *donneesSante) {
	if l != i18n.EN {
		return
	}
	d.Problemes = d.Problemes[:0]
	for i := range d.Cartes {
		k := &d.Cartes[i]
		k.Titre, k.Sous = texteSante(l, k.Titre), texteSante(l, k.Sous)
		for j := range k.Lignes {
			x := &k.Lignes[j]
			if x.Probleme() {
				d.Problemes = append(d.Problemes, problemeSante{texteSante(l, nomSimple(x.Nom)), texteSante(l, premierTexte(x.Alerte, x.Sous)), x.Ancre})
			}
			x.Nom, x.Sous, x.Alerte = texteSante(l, x.Nom), texteSante(l, x.Sous), texteSante(l, x.Alerte)
			x.RootTexte, x.LienTexte = texteSante(l, x.RootTexte), i18n.T(l, x.LienTexte)
			x.RootAide = texteSante(l, x.RootAide)
			for n := range x.Chiffres {
				ch := &x.Chiffres[n]
				ch.Valeur, ch.Legende = i18n.Valeur(l, i18n.T(l, ch.Valeur)), i18n.T(l, ch.Legende)
			}
		}
		if k.parMachineL != nil {
			k.ParMachine = k.parMachineL(l)
			continue
		}
		for j := range k.ParMachine {
			m := &k.ParMachine[j]
			m.Agent, m.Racine = texteSante(l, m.Agent), texteSante(l, m.Racine)
			m.Releve = releveSante(l, m.Releve)
		}
	}
}

// releveSante : « il y a 4 min · pare-feu, SMART » (colonne « Relevé root »).
func releveSante(l i18n.Langue, s string) string {
	p := strings.Split(s, " · ")
	for i, m := range p {
		if strings.Contains(m, ", ") || m == "pare-feu" || m == "certificats" {
			lu := strings.Split(m, ", ")
			for j := range lu {
				// « pare-feu » : clé au singulier/pluriel (« (s) ») ; ici un seul.
				lu[j] = i18n.Pluriel(l, 1, i18n.T(l, lu[j]))
			}
			p[i] = strings.Join(lu, ", ")
			continue
		}
		p[i] = texteSante(l, m)
	}
	return strings.Join(p, " · ")
}

// battement : nom du service qui reçoit le heartbeat du serveur, d'après
// le service choisi (« HetrixTools », « Healthchecks.io »…) ; service
// « autre » : le nom du site de l'adresse (ex. « kuma.exemple.fr », jamais
// le chemin, qui porte le secret). Vide s'il est arrêté.
func (c *Console) battement(ctx context.Context) string {
	r, err := notif.LireReglages(ctx, c.db)
	if err != nil || r.Canaux.Heartbeat == nil || !r.Canaux.Heartbeat.Actif || r.Canaux.Heartbeat.URL == "" {
		return ""
	}
	for _, s := range notif.ServicesHeartbeat {
		if s.Code == r.Canaux.Heartbeat.Service {
			return s.Nom
		}
	}
	if site := r.Canaux.Heartbeat.SiteHeartbeat(c.opt.Cle); site != "" {
		return site
	}
	return "le service externe"
}
