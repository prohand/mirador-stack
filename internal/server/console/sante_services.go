// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/server/cve"
	"mirador-stack/internal/server/domaines"
	"mirador-stack/internal/server/entrants"
	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/geoip"
	"mirador-stack/internal/server/ipam"
	"mirador-stack/internal/server/stockage"
)

// Page « Santé de mirador » : services ajoutés le 24/12 (SPEC § 335). Même
// principe que sante.go : la page lit des états déjà connus (mémoire, base,
// séries), rien n'est demandé dehors. Un service pas activé est « pas utilisé ».

// --- Serveur -----------------------------------------------------------------

const (
	// memoireHaute : part de la limite du conteneur, sans les fichiers que
	// le noyau peut reprendre.
	memoireHaute = 0.85
	// relecturesHautes : fichiers relus du disque en 1 h faute de place.
	relecturesHautes = 1 << 30
)

// ligneMemoireConteneur : mémoire du conteneur face à sa limite. Vu le
// 24/12 : limite trop basse, le noyau jetait puis relisait sans arrêt les
// fichiers de la base de mesures (CPU et disque occupés pour rien).
func (c *Console) ligneMemoireConteneur(ctx context.Context, t time.Time) (ligneSante, bool) {
	total, ok := c.une(ctx, `mirador_conteneur_memoire_octets{job="mirador"}`, t)
	if !ok {
		return ligneSante{}, false // hors conteneur, ou cgroup v1
	}
	fichiers, _ := c.une(ctx, `mirador_conteneur_memoire_fichiers_octets{job="mirador"}`, t)
	limite, _ := c.une(ctx, `mirador_go_limite_conteneur_octets{job="mirador"}`, t)
	propre := max(0, total-fichiers)
	l := ligneSante{Etat: "ok", Icone: "memoire", Nom: "Mémoire du conteneur",
		Sous: "les fichiers gardés en mémoire peuvent être repris par le noyau : une mémoire presque pleine n'est pas forcément un problème"}
	if limite > 0 {
		l.Chiffres = append(l.Chiffres, chiffreSante{tailleLisible(int64(total)) + " / " + tailleLisible(int64(limite)), "utilisée"})
	} else {
		l.Chiffres = append(l.Chiffres, chiffreSante{tailleLisible(int64(total)), "utilisée"})
	}
	l.Chiffres = append(l.Chiffres, chiffreSante{tailleLisible(int64(fichiers)), "dont fichiers"})
	relues, vu := c.une(ctx, `increase(mirador_conteneur_relectures_octets_total{job="mirador"}[1h])`, t)
	if vu {
		l.Chiffres = append(l.Chiffres, chiffreSante{tailleLisible(int64(relues)), "relus du disque 1 h"})
	}
	// Au démarrage, la base est relue en entier : pas jugé.
	recent := !c.opt.Debut.IsZero() && t.Sub(c.opt.Debut) < fenetreCPU1h
	switch {
	case limite > 0 && propre >= memoireHaute*limite:
		l.Etat, l.Alerte = "attention", "mémoire du conteneur presque pleine : le noyau peut tuer le serveur, augmenter mem_limit"
	case vu && !recent && relues >= relecturesHautes:
		l.Etat, l.Alerte = "attention", "limite trop basse : les mêmes fichiers sont relus du disque sans arrêt, augmenter mem_limit"
	}
	return l, true
}

// ecritureEnPanne : le stockage n'arrive plus à écrire depuis 1 min.
func ecritureEnPanne(l *ligneSante, s *stockage.Sante, t time.Time) bool {
	panne, depuis := s.EnPanne(t, time.Minute)
	if panne {
		l.Etat, l.Alerte = "erreur", "écriture impossible depuis "+dureeLisible(t.Sub(depuis))
	}
	return panne
}

// pertesLogs : écriture en panne, lignes perdues, blocs abîmés.
func (c *Console) pertesLogs(l *ligneSante, t time.Time) {
	if ecritureEnPanne(l, &c.opt.Logs.Sante, t) {
		return
	}
	perdues, abimes := c.opt.Logs.LignesPerdues.Load(), c.opt.Logs.BlocsAbimes.Load()
	switch {
	case perdues > 0:
		l.Etat, l.Alerte = "attention", accorderTexte(strconv.FormatUint(perdues, 10)+" ligne(s) perdue(s) depuis le démarrage")
	case abimes > 0:
		l.Etat, l.Alerte = "attention", accorderTexte(strconv.FormatUint(abimes, 10)+" bloc(s) de logs abîmé(s) depuis le démarrage")
	}
}

// lignesAutresServices : flux bloqués, liste de blocage, webhooks, IPAM et
// ce que le serveur va chercher sur Internet.
func (c *Console) lignesAutresServices(ctx context.Context, t time.Time) []ligneSante {
	return append([]ligneSante{c.ligneFluxBloques(), c.ligneListeBlocage(ctx, t), c.ligneWebhooks(ctx, t), c.ligneIpam(ctx, t),
		c.ligneGeoIP(t), c.ligneFailles(ctx, t), c.ligneDomaines(ctx, t)}, c.lignesRecentes(ctx, t)...)
}

func (c *Console) ligneFluxBloques() ligneSante {
	l := ligneSante{Etat: "eteint", Icone: "bouclier", Nom: "Flux bloqués", Sous: "aucun blocage reçu depuis le démarrage", Lien: "/blocked-flows", LienTexte: "Voir"}
	if c.opt.Flux == nil || c.opt.Flux.Entrants == nil || c.opt.Flux.Sortants == nil {
		return l
	}
	entrants, sortants := c.opt.Flux.Entrants, c.opt.Flux.Sortants
	if entrants.Recus()+sortants.Recus() == 0 {
		return l
	}
	l.Etat, l.Sous = "ok", "blocages des pare-feu, lus dans leurs journaux"
	heure := func(m interface{ ParMinute(int) ([]int, int) }) string {
		minutes, n := m.ParMinute(59)
		for _, x := range minutes {
			n += x
		}
		return nombreCourt(float64(n))
	}
	l.Chiffres = []chiffreSante{{heure(entrants), "entrants 1 h"}, {heure(sortants), "sortants 1 h"}}
	return l
}

func (c *Console) ligneListeBlocage(ctx context.Context, t time.Time) ligneSante {
	l := ligneSante{Etat: "eteint", Icone: "mur", Nom: "Liste de blocage", Sous: "pas publiée", Lien: "/blocked-flows?vue=blocage", LienTexte: "Voir"}
	r := c.lireBlocage(ctx)
	if !r.Actif {
		return l
	}
	l.Etat, l.Sous = "ok", "publiée pour les pare-feu"
	c.blocage.mu.Lock()
	if c.blocage.bonne {
		l.Chiffres = append(l.Chiffres, chiffreSante{strconv.Itoa(len(c.blocage.liste.Publiees) + len(c.blocage.liste.Plages)), "adresses et plages"})
	}
	c.blocage.mu.Unlock()
	lecteurs := 0
	var retards []string
	for _, x := range c.lecteursVus(ctx, nil, t) {
		if x.Essai {
			continue
		}
		lecteurs++
		if x.Retard && !x.Script { // les scripts ont leur ligne (ligneScriptBlocage)
			retards = append(retards, premierTexte(x.Nom, x.IP))
		}
	}
	l.Chiffres = append(l.Chiffres, chiffreSante{strconv.Itoa(lecteurs), "lecteurs"})
	switch {
	case len(retards) > 0:
		l.Etat, l.Alerte = "attention", "ne lisent plus la liste : "+resumeNoms(retards)
	case r.Hetrix:
		if h := c.etatHetrix(ctx); h.Erreur != "" && t.Sub(time.Unix(h.Le, 0)) > 48*time.Hour {
			l.Etat, l.Alerte = "attention", "sondes HetrixTools pas à jour : "+h.Erreur
		}
	}
	return l
}

func (c *Console) ligneWebhooks(ctx context.Context, t time.Time) ligneSante {
	l := ligneSante{Etat: "eteint", Icone: "envoi", Nom: "Webhooks entrants", Sous: "aucun webhook", Lien: "/integrations", LienTexte: "Intégrations"}
	ws, err := entrants.Lister(ctx, c.db)
	if err != nil {
		return illisible(l)
	}
	actifs := 0
	var dernier time.Time
	for _, w := range ws {
		if !w.Actif {
			continue
		}
		actifs++
		if w.DernierLe.After(dernier) {
			dernier = w.DernierLe
		}
	}
	if actifs == 0 {
		return l
	}
	l.Etat, l.Sous = "ok", "alertes reçues d'autres outils"
	l.Chiffres = []chiffreSante{{strconv.Itoa(actifs), "webhooks"}}
	if !dernier.IsZero() {
		l.Chiffres = append(l.Chiffres, chiffreSante{dureeLisible(t.Sub(dernier)), "dernier message"})
	}
	return l
}

func (c *Console) ligneIpam(ctx context.Context, t time.Time) ligneSante {
	l := ligneSante{Etat: "eteint", Icone: "reseau", Nom: "Adresses IP (IPAM)", Sous: "désactivé", Lien: cheminFonctions, LienTexte: "Réglages"}
	if !ipam.Actif(ctx, c.db) {
		return l // la page répondrait seulement « désactivé »
	}
	l.Lien, l.LienTexte = "/ipam", "Voir"
	// Index sur « derniere » : lecture immédiate.
	var derniere, vues int64
	if err := c.db.QueryRowContext(ctx, `SELECT COALESCE((SELECT MAX(derniere) FROM ipam_adresses), 0),
		(SELECT COUNT(*) FROM ipam_adresses WHERE derniere >= ?)`, t.Add(-24*time.Hour).Unix()).Scan(&derniere, &vues); err != nil {
		return illisible(l)
	}
	l.Etat, l.Sous = "ok", "adresses vues par les agents et les collecteurs"
	l.Chiffres = []chiffreSante{{strconv.FormatInt(vues, 10), "vues 24 h"}}
	if derniere > 0 {
		age := t.Sub(time.Unix(derniere, 0))
		l.Chiffres = append(l.Chiffres, chiffreSante{dureeLisible(age), "dernier relevé"})
		if age > time.Hour && t.Sub(c.opt.Debut) > time.Hour {
			l.Etat, l.Alerte = "attention", "plus d'adresse relevée depuis "+dureeLisible(age)
		}
	}
	return l
}

// ageGeoIP : DB-IP publie une base par mois ; au-delà, elle n'est plus suivie.
const ageGeoIP = 45 * 24 * time.Hour

func (c *Console) ligneGeoIP(t time.Time) ligneSante {
	l := ligneSante{Etat: "eteint", Icone: "globe", Nom: "Pays et hébergeurs des adresses", Sous: "désactivé", Lien: cheminFonctions, LienTexte: "Réglages"}
	if c.opt.GeoIP == nil || !c.GeoIPActive() {
		return l
	}
	l.Etat, l.Sous = "ok", "bases DB-IP gardées sur le serveur"
	base := func(b *geoip.Base, legende string) {
		fichier, _, erreur := b.Etat()
		if !fichier.IsZero() {
			l.Chiffres = append(l.Chiffres, chiffreSante{dureeLisible(t.Sub(fichier)), legende})
		}
		if l.Alerte != "" || erreur == "" {
			return
		}
		if fichier.IsZero() {
			l.Etat, l.Alerte = "attention", "téléchargement impossible : "+erreur
		} else if t.Sub(fichier) > ageGeoIP {
			l.Etat, l.Alerte = "attention", "base plus mise à jour : "+erreur
		}
	}
	base(c.opt.GeoIP, "base des pays")
	if c.opt.Reseaux != nil && c.ReseauxActifs() {
		base(c.opt.Reseaux, "base des hébergeurs")
	}
	return l
}

func (c *Console) ligneFailles(ctx context.Context, t time.Time) ligneSante {
	l := ligneSante{Etat: "eteint", Icone: "securite", Nom: "Failles des mises à jour (OSV.dev)", Sous: "désactivé", Lien: cheminFonctions, LienTexte: "Réglages"}
	if !c.CVEActive() {
		return l
	}
	e, err := cve.LireEtat(ctx, c.db)
	if err != nil {
		return illisible(l)
	}
	l.Etat, l.Sous = "ok", "failles corrigées par les mises à jour en attente"
	l.Chiffres = []chiffreSante{{strconv.Itoa(e.MisesAJour), "mises à jour connues"}}
	if !e.Derniere.IsZero() {
		l.Chiffres = append(l.Chiffres, chiffreSante{dureeLisible(t.Sub(e.Derniere)), "dernière vérification"})
	}
	// Une erreur seule est réessayée 6 h après : signalée quand plus aucune
	// vérification ne réussit depuis deux jours.
	if e.Erreur != "" {
		var bonnes int
		if err := c.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM cve_paquets WHERE erreur = '' AND verifie_le >= ?`,
			t.Add(-48*time.Hour).Unix()).Scan(&bonnes); err == nil && bonnes == 0 {
			l.Etat, l.Alerte = "attention", "vérification impossible : "+e.Erreur
		}
	}
	return l
}

func (c *Console) ligneDomaines(ctx context.Context, t time.Time) ligneSante {
	l := ligneSante{Etat: "eteint", Icone: "calendrier", Nom: "Expiration des noms de domaine", Sous: "aucun domaine suivi", Lien: "/domains", LienTexte: "Domaines"}
	ds, err := domaines.Lister(ctx, c.db)
	if err != nil {
		return illisible(l)
	}
	if len(ds) == 0 {
		return l
	}
	l.Etat, l.Sous = "ok", "dates lues une fois par jour chez les registres"
	lus, dejaLus := 0, 0
	erreur := ""
	var proche time.Time
	for _, d := range ds {
		if d.Erreur == "" {
			lus++
		} else if !d.Expire.IsZero() && !d.ALaMain {
			dejaLus++
			erreur = d.Erreur
		}
		if !d.Expire.IsZero() && (proche.IsZero() || d.Expire.Before(proche)) {
			proche = d.Expire
		}
	}
	l.Chiffres = []chiffreSante{{strconv.Itoa(len(ds)), "domaines"}}
	if proche.After(t) {
		l.Chiffres = append(l.Chiffres, chiffreSante{"dans " + dureeLisible(proche.Sub(t)), "première expiration"})
	}
	// Certaines extensions ne donnent jamais leur date : signalé seulement
	// si plus rien ne répond alors que des dates ont déjà été lues.
	if lus == 0 && dejaLus > 0 {
		l.Etat, l.Alerte = "attention", "plus aucune date lue : "+erreur
	}
	return l
}

// illisible : lecture de la base en échec, à ne pas prendre pour « pas utilisé ».
func illisible(l ligneSante) ligneSante {
	l.Etat, l.Alerte, l.Sous = "attention", "état illisible dans la base", ""
	return l
}

// --- Collecteurs ---------------------------------------------------------------

// lignesReleves : relevés de l'onglet « Collecte » absents de la page.
func (c *Console) lignesReleves(ctx context.Context, m flotte.InfoMachine, v vueCollecte, t time.Time) []ligneSante {
	page := "/machines/" + url.PathEscape(m.Nom)

	nf := ligneSante{Etat: "eteint", Icone: "activite", Nom: "NetFlow (bande passante)", Sous: "pas réglé", Lien: page + "#netflow", LienTexte: "Voir"}
	if v.NetFlow.Regle {
		nf.Etat, nf.Sous = etatDeClasse(v.NetFlow.Classe), strings.TrimPrefix(v.NetFlow.Etat+" · "+v.NetFlow.Detail, " · ")
		if nf.Probleme() {
			nf.Alerte, nf.Sous = v.NetFlow.Etat, v.NetFlow.Detail
		}
		// Les flux arrivent, mais le serveur ne reçoit pas les résumés.
		inst := `instance=` + strconv.Quote(m.Nom)
		if x, ok := c.une(ctx, `sum(increase(mirador_collecteur_netflow_resumes_total{result=~"rejected|dropped", `+inst+`}[1h]))`, t); ok && x >= 1 && nf.Etat == "ok" {
			nf.Etat, nf.Alerte = "attention", "des résumés n'arrivent pas au serveur (journal du collecteur)"
		}
		nf.Chiffres = []chiffreSante{{strconv.Itoa(len(v.NetFlow.Exportateurs)), "pare-feu"}, {strconv.Itoa(v.NetFlow.Refus24h), "refus 24 h"}}
	}

	var exporteurs, cartes, hotes, sauvegardes []releveVu
	for _, x := range v.Exporteurs.Liste {
		exporteurs = append(exporteurs, releveVu{x.Machine + " (" + x.Nom + ")", x.Etat})
	}
	for _, x := range v.Bmc.Liste {
		cartes = append(cartes, releveVu{x.Machine, x.Etat})
	}
	for _, x := range v.VSphere.Liste {
		hotes = append(hotes, releveVu{x.Machine, x.Etat})
	}
	for _, x := range v.SauvAPI.Liste {
		sauvegardes = append(sauvegardes, releveVu{x.Machine, x.Etat})
	}
	return []ligneSante{nf,
		ligneReleves(ligneSante{Icone: "graphique", Nom: "Exporteurs Prometheus", Sous: "métriques lues sur le LAN", Lien: page + "#exporteurs"}, exporteurs, "exporteurs"),
		ligneReleves(ligneSante{Icone: "carte-mere", Nom: "Cartes de gestion", Sous: "iDRAC, iLO et autres, en lecture seule", Lien: page + "#bmc"}, cartes, "cartes"),
		ligneReleves(ligneSante{Icone: "machines", Nom: "Hôtes VMware", Sous: "ESXi et vCenter, en lecture seule", Lien: page + "#vsphere"}, hotes, "hôtes"),
		ligneReleves(ligneSante{Icone: "sauvegarde", Nom: "Serveurs Veeam et Commvault", Sous: "travaux de sauvegarde, en lecture seule", Lien: page + "#sauvapi"}, sauvegardes, "serveurs")}
}

// releveVu : une cible relevée et son état.
type releveVu struct {
	nom  string
	etat cellule
}

// ligneReleves : état d'un ensemble de cibles ; la première en échec est nommée.
func ligneReleves(l ligneSante, vus []releveVu, legende string) ligneSante {
	l.LienTexte = "Voir"
	if len(vus) == 0 {
		l.Etat, l.Sous = "eteint", "pas réglé"
		return l
	}
	l.Etat = "ok"
	var ko []string
	for _, x := range vus {
		if x.etat.Classe == "erreur" || x.etat.Classe == "attention" {
			ko = append(ko, x.nom)
		}
	}
	if len(ko) > 0 {
		l.Etat, l.Alerte = "attention", "relevé en échec ou incomplet : "+resumeNoms(ko)
	}
	l.Chiffres = []chiffreSante{{strconv.Itoa(len(vus)), legende}, {strconv.Itoa(len(ko)), "en échec"}}
	return l
}
