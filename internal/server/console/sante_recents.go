// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"slices"
	"strconv"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/dnspublic"
	"mirador-stack/internal/server/imagesdocker"
	"mirador-stack/internal/server/portsinternet"
	"mirador-stack/internal/server/rapportsmail"
	"mirador-stack/internal/server/transparence"
)

// Page « Santé de mirador » : services ajoutés en décembre (SPEC § 414).
// Même principe que sante_services.go : des états déjà connus, rien n'est
// demandé dehors. Ce que ces services trouvent (tunnel coupé, port ouvert,
// certificat inconnu…) a déjà sa page et ses alertes : ici, on dit seulement
// si le service marche.

const (
	// silenceCourt : lectures faites chaque minute (messagerie, Pangolin). Un
	// seul essai raté ne compte pas.
	silenceCourt = 15 * time.Minute
	// silenceJour : vérifications faites une fois par jour.
	silenceJour = 48 * time.Hour
)

func (c *Console) lignesRecentes(ctx context.Context, t time.Time) []ligneSante {
	return []ligneSante{c.ligneMessagerie(t), c.ligneRapports(ctx, t), c.lignePangolin(t), c.ligneCrowdsec(t), c.lignePBS(ctx, t), c.ligneBases(ctx, t), c.ligneDNS(ctx, t),
		c.lignePorts(ctx, t), c.ligneCertificatsPublics(ctx, t), c.ligneImages(ctx, t), c.ligneMalveillants(t)}
}

// ilYA ajoute « 4 min · dernière lecture », si la date est connue.
func ilYA(l *ligneSante, le, t time.Time, legende string) {
	if !le.IsZero() && le.Unix() > 0 {
		l.Chiffres = append(l.Chiffres, chiffreSante{dureeLisible(max(0, t.Sub(le))), legende})
	}
}

// lectureServeur : un serveur lu chaque minute.
type lectureServeur struct {
	nom, erreur string
	le          time.Time // dernière lecture réussie
}

// lectures : la plus vieille lecture, et les serveurs qui ne répondent plus.
func lectures(l *ligneSante, vus []lectureServeur, t time.Time) {
	var vieille time.Time
	var ko []string
	erreur := ""
	for _, x := range vus {
		if !x.le.IsZero() && (vieille.IsZero() || x.le.Before(vieille)) {
			vieille = x.le
		}
		if x.erreur != "" && t.Sub(x.le) > silenceCourt {
			ko, erreur = append(ko, x.nom), x.erreur
		}
	}
	l.Chiffres = []chiffreSante{{strconv.Itoa(len(vus)), "serveurs"}}
	ilYA(l, vieille, t, "dernière lecture")
	switch {
	case len(ko) == 1:
		l.Etat, l.Alerte = "attention", ko[0]+" ne répond pas : "+erreur
	case len(ko) > 1:
		l.Etat, l.Alerte = "attention", "ne répondent pas : "+resumeNoms(ko)
	}
}

func (c *Console) ligneMessagerie(t time.Time) ligneSante {
	l := ligneSante{Etat: "eteint", Icone: "courrier", Nom: "Messagerie (mailcow, Stalwart)", Reserve: true, Sous: "aucun serveur réglé", Lien: cheminMail + "?vue=etat", LienTexte: "Voir"}
	if c.opt.Messagerie == nil {
		return l
	}
	if c.opt.Messagerie.Eteint() {
		l.Sous = "éteint dans Réglages › Fonctions"
		return l
	}
	var vus []lectureServeur
	for _, s := range c.opt.Messagerie.Liste() {
		e := s.Etat()
		vus = append(vus, lectureServeur{premierTexte(e.Nom, s.ID), e.Erreur, e.Le})
	}
	if len(vus) == 0 {
		return l
	}
	l.Etat, l.Sous = "ok", "journaux et état lus par l'API"
	lectures(&l, vus, t)
	if n := tailleMail(c.opt.Donnees); n > 0 {
		l.Chiffres = append(l.Chiffres, chiffreSante{tailleLisible(n), "données"})
	}
	return l
}

func (c *Console) ligneRapports(ctx context.Context, t time.Time) ligneSante {
	l := ligneSante{Etat: "eteint", Icone: "courrier", Nom: "Rapports DMARC et TLS", Reserve: true, Sous: "aucune boîte réglée", Lien: cheminRapports, LienTexte: "Voir"}
	if c.opt.Rapports == nil {
		return l
	}
	r, err := rapportsmail.LireReglage(ctx, c.db)
	if err != nil {
		return illisible(l)
	}
	if r.Hote == "" {
		return l
	}
	l.Etat, l.Sous = "ok", "boîte relevée à la fréquence réglée"
	e := c.opt.Rapports.Etat()
	ilYA(&l, e.Le, t, "dernier relevé")
	switch {
	case e.Erreur != "":
		l.Etat, l.Alerte = "attention", "relevé impossible : "+e.Erreur
	case e.Plein:
		l.Etat, l.Alerte = "attention", "base pleine : les nouveaux rapports ne sont plus gardés"
	}
	return l
}

// ligneBases : bases PostgreSQL, MySQL et MariaDB (SPEC § 406 et 421). La
// page n'est au menu qu'avec une base suivie : cette ligne y mène toujours.
func (c *Console) ligneBases(ctx context.Context, t time.Time) ligneSante {
	l := ligneSante{Etat: "eteint", Icone: "base", Nom: "Bases de données", Sous: "aucune base suivie", Lien: cheminBases, LienTexte: "Voir"}
	if c.lecteur == nil {
		return l
	}
	bases := c.lireBases(ctx, i18n.FR, t)
	if len(bases) == 0 {
		return l
	}
	var muettes []string
	for _, b := range bases {
		if b.Muette {
			muettes = append(muettes, b.Machine)
		}
	}
	l.Etat, l.Sous = "ok", "PostgreSQL, MySQL et MariaDB, lus par le collecteur"
	l.Chiffres = []chiffreSante{{strconv.Itoa(len(bases)), "bases"}, {strconv.Itoa(len(muettes)), "sans nouvelles"}}
	if len(muettes) > 0 {
		l.Etat, l.Alerte = "attention", "n'envoie plus rien : "+resumeNoms(muettes)
	}
	return l
}

// lignePBS : Proxmox Backup Server, lu par l'agent installé dessus (SPEC
// § 421). Un serveur lu ces dernières 24 h et qui n'envoie plus rien est nommé.
func (c *Console) lignePBS(ctx context.Context, t time.Time) ligneSante {
	l := ligneSante{Etat: "eteint", Icone: "sauvegarde", Nom: "Proxmox Backup Server", Sous: "aucun : installer l'agent sur le PBS", Lien: "/backups", LienTexte: "Sauvegardes"}
	if c.lecteur == nil {
		return l
	}
	// Une série par datastore.
	const place = `mirador_pbs_datastore_octets{type="total"}`
	hier, err := c.instant(ctx, `count by (instance) (last_over_time(`+place+`[1d]))`, t)
	if err != nil {
		l.Etat, l.Sous, l.Alerte = "attention", "", "métriques illisibles"
		return l
	}
	if len(hier) == 0 {
		return l
	}
	vus := map[string]bool{}
	datastores := 0
	maintenant, err := c.instant(ctx, `count by (instance) (`+place+`)`, t)
	if err != nil {
		l.Etat, l.Sous, l.Alerte = "attention", "", "métriques illisibles"
		return l
	}
	for _, e := range maintenant {
		vus[e.Etiquettes.Get("instance")] = true
		datastores += int(e.Valeur)
	}
	var muets []string
	for _, e := range hier {
		if n := e.Etiquettes.Get("instance"); !vus[n] {
			muets = append(muets, n)
		}
	}
	l.Etat, l.Sous = "ok", "lu par l'agent installé sur le PBS"
	l.Chiffres = []chiffreSante{{strconv.Itoa(len(hier)), "serveurs"}, {strconv.Itoa(datastores), "datastores"}}
	if len(muets) > 0 {
		slices.Sort(muets)
		l.Etat, l.Alerte = "attention", "n'envoie plus rien : "+resumeNoms(muets)
	}
	return l
}

func (c *Console) lignePangolin(t time.Time) ligneSante {
	l := ligneSante{Etat: "eteint", Icone: "globe", Nom: "Tunnels Pangolin", Reserve: true, Sous: "aucun serveur réglé", Lien: cheminTunnels, LienTexte: "Voir"}
	if c.opt.Pangolin == nil {
		return l
	}
	if c.opt.Pangolin.Eteint() {
		l.Sous = "éteint dans Réglages › Fonctions"
		return l
	}
	var vus []lectureServeur
	ouverts := 0
	for _, e := range c.opt.Pangolin.Etats() {
		vus = append(vus, lectureServeur{e.Nom, e.Erreur, e.Le})
		ouverts += e.EnLignes()
	}
	if len(vus) == 0 {
		return l
	}
	l.Etat, l.Sous = "ok", "état des tunnels lu par l'API"
	lectures(&l, vus, t)
	l.Chiffres = append(l.Chiffres, chiffreSante{strconv.Itoa(ouverts), "tunnels ouverts"})
	return l
}

func (c *Console) ligneCrowdsec(t time.Time) ligneSante {
	l := ligneSante{Etat: "eteint", Icone: "mur", Nom: "CrowdSec", Reserve: true, Sous: "pas réglé", Lien: cheminCrowdsec, LienTexte: "Voir"}
	s := c.opt.Crowdsec
	if s == nil || !s.Configure() {
		return l
	}
	if s.Eteint() {
		l.Sous = "éteint dans Réglages › Fonctions"
		return l
	}
	e := s.Etat()
	l.Etat, l.Sous = "ok", "alertes et bannissements lus par l'API"
	var vus []lectureServeur
	for _, x := range s.Etats() {
		nom := "CrowdSec"
		if len(s.Etats()) > 1 {
			nom = x.Titre()
		}
		vus = append(vus, lectureServeur{nom, x.Erreur, x.Le})
	}
	lectures(&l, vus, t)
	l.Chiffres = append(l.Chiffres, chiffreSante{strconv.Itoa(len(s.Actives(t)) + e.Reste), "bannissements en cours"})
	return l
}

func (c *Console) ligneDNS(ctx context.Context, t time.Time) ligneSante {
	l := ligneSante{Etat: "eteint", Icone: "securite", Nom: "DNS de vos domaines et listes noires", Sous: "aucun domaine suivi", Lien: cheminDomaines + "#domaines-suivis", LienTexte: "Domaines"}
	if c.opt.DNSPublic == nil {
		return l
	}
	r, err := dnspublic.Lire(ctx, c.db)
	if err != nil {
		return illisible(l)
	}
	if r.Le == 0 {
		return l
	}
	l.Etat, l.Sous = "ok", "SPF, DKIM, DMARC, DNSSEC : une fois par jour"
	l.Chiffres = []chiffreSante{{strconv.Itoa(len(r.Domaines)), "domaines"}, {strconv.Itoa(len(r.Adresses)), "adresses"}}
	le := time.Unix(r.Le, 0)
	ilYA(&l, le, t, "dernière vérification")
	switch {
	case t.Sub(le) > silenceJour && t.Sub(c.opt.Debut) > time.Hour:
		l.Etat, l.Alerte = "attention", "plus de vérification depuis "+dureeLisible(t.Sub(le))
	case len(r.Adresses) > 0 && len(r.Muettes) == len(dnspublic.ListesNoires):
		l.Etat, l.Alerte = "attention", "aucune liste noire ne répond au DNS du serveur"
	case r.Incomplet:
		l.Sous = "le DNS n'a pas répondu à tout : nouvel essai dans l'heure"
	}
	return l
}

func (c *Console) lignePorts(ctx context.Context, t time.Time) ligneSante {
	l := ligneSante{Etat: "eteint", Icone: "mur", Nom: "Ports vus d'Internet", Reserve: true, Sous: "aucune adresse à tester", Lien: cheminInternet, LienTexte: "Voir"}
	if c.opt.PortsInternet == nil {
		return l
	}
	liste, err := portsinternet.Lire(ctx, c.db)
	if err != nil {
		return illisible(l)
	}
	if len(liste) == 0 {
		return l
	}
	res, err := portsinternet.Resultats(ctx, c.db)
	if err != nil {
		return illisible(l)
	}
	l.Etat, l.Sous = "ok", "vos adresses publiques, testées une fois par jour"
	l.Chiffres = []chiffreSante{{strconv.Itoa(len(liste)), "adresses"}}
	var dernier int64
	erreur, bons, attente := "", 0, false
	for _, a := range liste {
		x := res[a]
		dernier = max(dernier, x.Le)
		if x.Muet > 0 {
			attente = true // premier silence : pas une panne, un second essai tranche
		} else if x.Erreur != "" {
			erreur = x.Erreur
		}
		if t.Sub(time.Unix(x.Complet, 0)) <= silenceJour {
			bons++
		}
	}
	ilYA(&l, time.Unix(dernier, 0), t, "dernier test")
	switch {
	case dernier == 0:
		l.Sous = "premier test en attente"
	case bons == 0 && erreur != "":
		l.Etat, l.Alerte = "attention", "test impossible : "+erreur
	case attente:
		l.Sous = "aucune réponse au premier essai : un second le confirme dans l'heure"
	}
	return l
}

// passages : services qui lisent beaucoup de choses une fois par jour ; ils
// ne sont en panne que si plus rien n'est lu depuis deux jours.
type passages struct {
	n, bons int
	dernier int64
	erreur  string
}

func (p *passages) ajouter(le int64, erreur string, t time.Time) {
	p.n++
	p.dernier = max(p.dernier, le)
	if erreur != "" {
		p.erreur = erreur
	}
	if t.Sub(time.Unix(le, 0)) <= silenceJour {
		p.bons++
	}
}

func (p passages) noter(l *ligneSante, t time.Time, legende string) {
	l.Chiffres = []chiffreSante{{strconv.Itoa(p.n), legende}}
	ilYA(l, time.Unix(p.dernier, 0), t, "dernière vérification")
	if p.bons == 0 && p.erreur != "" {
		l.Etat, l.Alerte = "attention", "vérification impossible : "+p.erreur
	}
}

func (c *Console) ligneCertificatsPublics(ctx context.Context, t time.Time) ligneSante {
	l := ligneSante{Etat: "eteint", Icone: "cadenas", Nom: "Certificats à vérifier", Reserve: true, Sous: "désactivé", Lien: cheminFonctions, LienTexte: "Réglages"}
	if c.opt.Certificats == nil || !c.CertificatsActifs() {
		return l
	}
	m, err := transparence.Lire(ctx, c.db)
	if err != nil {
		return illisible(l)
	}
	l.Etat, l.Sous, l.Lien, l.LienTexte = "ok", "journaux publics, par Cert Spotter", cheminDomaines+"#certificats", "Domaines"
	var p passages
	for _, d := range m {
		p.ajouter(d.Le, d.Erreur, t)
	}
	p.noter(&l, t, "domaines")
	return l
}

func (c *Console) ligneImages(ctx context.Context, t time.Time) ligneSante {
	l := ligneSante{Etat: "eteint", Icone: "conteneur", Nom: "Versions des images Docker", Reserve: true, Sous: "désactivé", Lien: cheminFonctions, LienTexte: "Réglages"}
	if c.opt.Images == nil || !c.ImagesActives() {
		return l
	}
	m, err := imagesdocker.Lire(ctx, c.db)
	if err != nil {
		return illisible(l)
	}
	l.Etat, l.Sous, l.Lien, l.LienTexte = "ok", "comparées à leur registre une fois par jour", "/containers", "Conteneurs"
	var p passages
	for _, x := range m {
		if x.Le > 0 || x.EnPanne() { // ni privée, ni construite chez vous
			p.ajouter(x.Le, texteSi(x.EnPanne(), x.Erreur), t)
		}
	}
	p.noter(&l, t, "images")
	return l
}

func (c *Console) ligneMalveillants(t time.Time) ligneSante {
	l := ligneSante{Etat: "eteint", Icone: "bouclier", Nom: "Adresses malveillantes connues", Sous: "désactivé", Lien: cheminFonctions, LienTexte: "Réglages"}
	if c.opt.Malveillants == nil || !c.MalveillantsActif() {
		return l
	}
	l.Etat, l.Sous = "ok", "listes publiques gardées sur le serveur"
	n := 0
	var vieille time.Time
	var ko []string
	for _, e := range c.opt.Malveillants.Etats() {
		n += e.N
		if !e.LueLe.IsZero() && (vieille.IsZero() || e.LueLe.Before(vieille)) {
			vieille = e.LueLe
		}
		if e.Erreur != "" && t.Sub(e.LueLe) > silenceJour {
			ko = append(ko, e.Nom)
		}
	}
	l.Chiffres = []chiffreSante{{nombreCourt(float64(n)), "adresses et plages"}}
	ilYA(&l, vieille, t, "dernière lecture")
	if len(ko) > 0 {
		l.Etat, l.Alerte = "attention", "listes plus mises à jour : "+resumeNoms(ko)
	}
	return l
}
