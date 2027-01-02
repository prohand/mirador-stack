// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"math"
	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/notif"
	"net/url"
	"sort"
	"strings"
	"time"
)

// Vue d'ensemble, nouvelle présentation (maquette validée le 22/11, SPEC
// § 120) : un bandeau pour le plus grave, des cases (machines, alertes,
// sondes, certificats, stockage), la liste « À regarder » du plus grave au
// moins grave, « Le parc d'un coup d'œil » (une pastille par machine et la
// carte de chaleur du processeur réduite aux 5 plus chargées) et une ligne
// de pied (sauvegarde, canaux, mode ombre).
//
// Coût : 3 requêtes instantanées en plus (sondes, deux échéances de
// certificats), passées par le cache de requêtes ; le reste vient des
// données déjà lues pour la page (parc, alertes, canaux, sauvegarde).

// aRegarder : une ligne de la liste « À regarder ».
type aRegarder struct {
	Classe       string // erreur, attention, info
	Icone, Puce  string // icône et couleur de sa puce
	Titre, Texte string
	Lien, Action string
	Court        string // mot court pour le bandeau (« disque », « paquets de sécurité »…)
}

// bandeauAccueil : le plus grave en haut de la page (ou « tout va bien »).
type bandeauAccueil struct {
	Classe       string // erreur, attention, ok
	Titre, Texte string
	Lien, Action string
}

// casesSondes, caseCertificat : cases du haut.
type casesSondes struct {
	Total, OK int
	Echecs    string
	noms      []string // sondes en échec (Echecs dans une autre langue)
}

type caseCertificat struct {
	Jours   int
	Nom     string
	Machine string // certificat lu par l'agent d'une machine ("" : sonde)
	Lien    string // page où le voir (retour du 26/11 : « Voir » menait à /probes)
	Classe  string // ok, attention, erreur
	Connu   bool
	Expire  bool // déjà passé : Jours dit depuis combien de jours
}

// siteApercu : pastilles d'un site (« Le parc d'un coup d'œil »).
type siteApercu struct {
	Titre    string
	Machines []puceEquipement
	// Grand parc (SPEC § 141, maquette validée le 27/11) : une ligne par
	// site, barre d'état, seules les machines à regarder sont nommées.
	Total, Erreurs, Attentions, Ok int
	ARegarder                      int
	PctErreur, PctAttention, PctOk int
	Lien                           string
}

// donneesRegarder : tout ce qui est propre à la nouvelle présentation.
type donneesRegarder struct {
	Bandeau  bandeauAccueil
	Regarder []aRegarder
	Sondes   casesSondes
	Cert     caseCertificat
	Apercu   []siteApercu
	NbSites  int // sites nommés (sous-titre de la page)
	// ApercuCompact : grand parc, une ligne par site ; SitesVerts : sites
	// tout verts non montrés (« + N autres sites, tous verts »).
	ApercuCompact bool
	SitesVerts    int
	// ChaleurCPU : carte du processeur réduite aux plus chargées.
	ChaleurCPU *vueChaleur
}

// lignesChaleurApercu : machines de la carte de chaleur réduite.
const lignesChaleurApercu = 5

// regarderAccueilL : liste, bandeau, cases et aperçu, d'après d (déjà rempli).
func (c *Console) regarderAccueilL(ctx context.Context, lg i18n.Langue, d *donneesAccueil, majEchec map[string]string, t time.Time) donneesRegarder {
	// tr : texte fixe ; trf : texte avec des valeurs, « (s) » accordés.
	tr := func(s string) string { return i18n.T(lg, s) }
	trf := func(format string, v ...any) string { return accorderTexteL(lg, i18n.Tf(lg, format, v...)) }
	noms := func(n []string) string { return resumeNomsL(lg, n) }
	var r donneesRegarder
	r.Sondes = c.casesSondes(ctx, t)
	r.Sondes.Echecs = noms(r.Sondes.noms)
	r.Cert = c.caseCertificat(ctx, t)

	// Machines muettes, mises à jour en échec, disques, paquets, redémarrages.
	var muettes, disques, disquesDe, securite, redemarrer []string
	nbSecu := 0
	for _, l := range d.Parc {
		if l.Muette {
			muettes = append(muettes, l.Nom)
		}
		if l.PleinDans != "" {
			disques = append(disques, trf("%s : %s", l.Nom, l.PleinTexte(lg)))
			disquesDe = append(disquesDe, l.Nom)
		}
		if l.PaquetsSecurite > 0 {
			nbSecu += l.PaquetsSecurite
			securite = append(securite, l.Nom)
		}
		if l.Redemarrage {
			redemarrer = append(redemarrer, l.Nom)
		}
	}
	add := func(x aRegarder) { r.Regarder = append(r.Regarder, x) }
	if n := len(muettes); n > 0 {
		add(aRegarder{Classe: "erreur", Icone: "machines", Puce: "rouge", Titre: trf("%d machine(s) muette(s)", n),
			Texte: trf("%s · plus de 5 min sans données", noms(muettes)), Lien: "/machines?filtre=problemes", Action: tr("Voir")})
	}
	for _, nom := range trieesCles(majEchec) {
		add(aRegarder{Classe: "erreur", Icone: "telechargement", Puce: "rouge", Titre: trf("%s : mise à jour en échec", nom),
			Texte: majEchec[nom], Lien: "/machines/" + url.PathEscape(nom) + "#maj", Action: tr("Voir")})
	}
	if !d.SauvegardeOK {
		add(aRegarder{Classe: "erreur", Icone: "sauvegarde", Puce: "rouge", Titre: tr("Aucune sauvegarde réussie du serveur"),
			Texte: tr("la base du serveur n'est pas sauvegardée"), Lien: "/settings/backups", Action: tr("Régler")})
	}
	for _, e := range d.Canaux {
		if e.EnPanne {
			add(aRegarder{Classe: "erreur", Icone: "courrier", Puce: "rouge", Titre: trf("Canal %s en panne", majusculeTexte(e.Nom)),
				Texte: i18n.Message(lg, e.Erreur), Lien: "/settings/notifications", Action: tr("Voir")})
		}
	}
	if r.Sondes.Total > r.Sondes.OK {
		n := r.Sondes.Total - r.Sondes.OK
		add(aRegarder{Classe: "erreur", Icone: "globe", Puce: "rouge", Titre: trf("%d sonde(s) en échec", n),
			Texte: r.Sondes.Echecs, Lien: "/probes", Action: tr("Voir")})
	}
	if n := c.nbTachesEnProbleme(ctx, t); n > 0 {
		add(aRegarder{Classe: "attention", Icone: "calendrier", Puce: "orange", Court: tr("tâches"), Titre: trf("%d tâche(s) planifiée(s) en échec ou en retard", n),
			Texte: tr("timers, conteneurs, tâches suivies"), Lien: "/tasks?filtre=probleme", Action: tr("Détail")})
	}
	if n := c.nbSauvegardesEnProbleme(ctx, t); n > 0 {
		add(aRegarder{Classe: "attention", Icone: "sauvegarde", Puce: "orange", Court: tr("sauvegardes"), Titre: trf("%d sauvegarde(s) à regarder", n),
			Texte: tr("en échec, en retard ou pas comme d'habitude"), Lien: "/backups?filtre=probleme#sauvegardes", Action: tr("Détail")})
	}
	if len(disques) > 0 {
		titre := tr("1 disque bientôt plein")
		if len(disques) > 1 {
			titre = trf("%d disques bientôt pleins", len(disques))
		}
		// Une machine : ses graphiques Disques ; plusieurs : machines à
		// regarder (retour du 26/11 : « Voir » menait à toutes les machines).
		lien := "/machines?filtre=problemes"
		if len(disquesDe) == 1 {
			lien = "/machines/" + url.PathEscape(disquesDe[0]) + "#" + ancre("Disques")
		}
		add(aRegarder{Classe: "attention", Icone: "disque", Puce: "orange", Court: tr("disque"), Titre: titre,
			Texte: noms(disques), Lien: lien, Action: tr("Voir")})
	}
	if r.Cert.Connu && r.Cert.Classe != "ok" {
		x := aRegarder{Classe: r.Cert.Classe, Icone: "cadenas", Puce: "orange", Court: tr("certificat"), Titre: trf("Certificat bientôt expiré : %s", r.Cert.Nom),
			Texte: trf("expire dans %d j", r.Cert.Jours), Lien: r.Cert.Lien, Action: tr("Voir")}
		if r.Cert.Expire {
			x.Puce, x.Titre, x.Texte = "rouge", trf("Certificat expiré : %s", r.Cert.Nom), trf("expiré depuis %d j", r.Cert.Jours)
			if r.Cert.Jours == 0 {
				x.Texte = tr("expiré depuis moins d'un jour")
			}
		}
		x.Texte += texteSi(r.Cert.Machine != "", " · "+r.Cert.Machine)
		add(x)
	}
	if nbSecu > 0 {
		add(aRegarder{Classe: "attention", Icone: "securite", Puce: "orange", Court: tr("paquets de sécurité"), Titre: trf("%d paquet(s) de sécurité à installer", nbSecu),
			Texte: noms(securite), Lien: "/machines", Action: tr("Voir")})
	}
	if len(redemarrer) > 0 {
		add(aRegarder{Classe: "attention", Icone: "eclair", Puce: "orange", Court: tr("redémarrage"), Titre: trf("%d machine(s) à redémarrer", len(redemarrer)),
			Texte: trf("%s · après une mise à jour", noms(redemarrer)), Lien: "/machines", Action: tr("Voir")})
	}
	// Règles qui ont perdu leurs mesures (SPEC § 276) : elles ne peuvent
	// plus sonner. Celles jamais servies : page Règles seulement.
	var aveugles []string
	for nom, a := range c.reglesAveugles(ctx) {
		if a.Jours > 0 {
			aveugles = append(aveugles, tr(libelleRegle(nom)))
		}
	}
	if n := len(aveugles); n > 0 {
		sort.Strings(aveugles)
		add(aRegarder{Classe: "attention", Icone: "alertes", Puce: "orange", Court: tr("règles sans mesure"), Titre: trf("%d règle(s) d'alerte sans mesure", n),
			Texte: trf("%s · ne peuvent plus sonner", noms(aveugles)), Lien: "/rules?f=mesure", Action: tr("Voir")})
	}
	// Systèmes qui ne reçoivent plus de correctifs, ou bientôt (SPEC § 280).
	var finis []string
	for _, e := range echeancesAPrevoir(c.echeances(ctx, lg, "", t), func(e *echeanceMachine) bool {
		return e.Support.Passee() || e.Support.dans(joursEcheanceUrgent)
	}) {
		finis = append(finis, e.Machine)
	}
	if n := len(finis); n > 0 {
		add(aRegarder{Classe: "attention", Icone: "horloge", Puce: "orange", Court: tr("fin de support"), Titre: trf("%d machine(s) sans support, ou bientôt", n),
			Texte: trf("%s · plus de correctifs de sécurité", noms(finis)), Lien: "/inventory#echeances", Action: tr("Voir")})
	}
	// Contrats, licences, abonnements : du jour du rappel jusqu'à une nouvelle
	// date (SPEC § 500).
	if ls := EcheancesARappeler(ctx, c.db, t); len(ls) > 0 && perimetreDe(ctx) == nil {
		var ns []string
		for _, e := range ls {
			ns = append(ns, e.Nom)
		}
		add(aRegarder{Classe: "attention", Icone: "horloge", Puce: "orange", Court: tr("échéance proche"), Titre: trf("%d échéance(s) à renouveler", len(ls)),
			Texte: noms(ns), Lien: cheminEcheances, Action: tr("Voir")})
	}
	// Bases de données dont la version n'est plus suivie (SPEC § 423).
	if ls := c.basesFinies(ctx, t); len(ls) > 0 {
		add(aRegarder{Classe: "attention", Icone: "base", Puce: "orange", Court: tr("base à mettre à jour"), Titre: trf("%d base(s) de données sans correctifs, ou bientôt", len(ls)),
			Texte: noms(ls), Lien: cheminBases, Action: tr("Voir")})
	}
	if d.Nouveautes > 0 {
		add(aRegarder{Classe: "info", Icone: "loupe", Puce: "bleu", Court: tr("éléments à valider"), Titre: trf("%d élément(s) détecté(s) à valider", d.Nouveautes),
			Texte: tr("services, conteneurs, tâches trouvés par les agents"), Lien: "/machines", Action: tr("Voir")})
	}
	if d.EnAttente > 0 {
		add(aRegarder{Classe: "info", Icone: "machines", Puce: "bleu", Court: tr("machine en attente"), Titre: trf("%d machine(s) en attente d'approbation", d.EnAttente),
			Texte: tr("elles n'envoient rien tant qu'elles ne sont pas approuvées"), Lien: "/machines#attente", Action: tr("Examiner")})
	}
	// Alertes ouvertes depuis 7 jours ou plus (SPEC § 281).
	if ls := alertesOubliees(d.Alertes, d.Prises); len(ls) > 0 {
		add(aRegarder{Classe: "info", Icone: "horloge", Puce: "bleu", Court: tr("alerte ancienne"), Titre: trf("%d alerte(s) ouverte(s) depuis 7 jours ou plus", len(ls)),
			Texte: trf("la plus ancienne : %d jour(s) · à réparer, ou règle à ajuster", ls[0].Jours), Lien: "/alerts#longues", Action: tr("Voir")})
	}
	// Silences de plus de 7 jours en cours (SPEC § 224.16) : un silence
	// oublié cache des pannes.
	if ss, err := notif.ListerSilences(ctx, c.db, false, t); err == nil {
		n, plusLong := 0, 0
		for _, s := range ss {
			if s.Long() && !t.Before(s.Debut) {
				n++
				plusLong = max(plusLong, s.Jours())
			}
		}
		if n > 0 {
			add(aRegarder{Classe: "info", Icone: "horloge", Puce: "bleu", Court: tr("silence long"), Titre: trf("%d silence(s) de plus de 7 jours", n),
				Texte: trf("le plus long : %d jours · un silence oublié cache des pannes", plusLong), Lien: "/mute", Action: tr("Voir")})
		}
	}
	if len(d.Canaux) == 0 {
		add(aRegarder{Classe: "info", Icone: "courrier", Puce: "bleu", Court: tr("aucun canal"), Titre: tr("Aucun canal de notification"),
			Texte: tr("les alertes ne partent nulle part"), Lien: "/settings/notifications", Action: tr("Configurer")})
	}

	// Du plus grave au moins grave : le bandeau reprend la première ligne. Un
	// certificat expiré, ajouté après une tâche en retard, laissait « Tout va
	// bien » en haut (revue du 02/01).
	rang := map[string]int{"erreur": 0, "attention": 1, "info": 2}
	sort.SliceStable(r.Regarder, func(i, j int) bool { return rang[r.Regarder[i].Classe] < rang[r.Regarder[j].Classe] })

	// Bandeau : le plus grave, sinon « tout va bien ».
	switch {
	case len(d.Sites) > 0:
		// Le bloc « Sites injoignables » le dit déjà, en plus détaillé.
	case len(muettes) > 0:
		titre := tr("1 machine ne répond plus")
		if len(muettes) > 1 {
			titre = trf("%d machines ne répondent plus", len(muettes))
		}
		r.Bandeau = bandeauAccueil{Classe: "erreur", Titre: titre,
			Texte: noms(muettes) + modeOmbreL(lg, d.Mode), Lien: "/machines?filtre=problemes", Action: tr("Voir les machines")}
		// Pas trois fois la même chose (SPEC § 224.2) : le bandeau le dit,
		// la ligne « N machines muettes » quitte « À regarder ».
		r.Regarder = sansPremierSi(r.Regarder, "machines")
	case d.Critiques > 0:
		r.Bandeau = bandeauAccueil{Classe: "erreur", Titre: trf("%d alerte(s) critique(s) en cours", d.Critiques),
			Texte: tr("voir la liste des alertes en cours plus bas") + modeOmbreL(lg, d.Mode), Lien: "/alerts", Action: tr("Voir les alertes")}
	case len(r.Regarder) > 0 && r.Regarder[0].Classe == "erreur":
		x := r.Regarder[0]
		r.Bandeau = bandeauAccueil{Classe: "attention", Titre: x.Titre, Texte: x.Texte, Lien: x.Lien, Action: x.Action}
		r.Regarder = r.Regarder[1:] // déjà dans le bandeau (SPEC § 224.2)
	// Retour du 25/11 (SPEC § 127) : « Tout va bien » s'affichait avec des
	// avertissements en cours ou des pastilles orange ou rouges.
	case d.Avertissements > 0:
		r.Bandeau = bandeauAccueil{Classe: "attention", Titre: trf("%d avertissement(s) en cours", d.Avertissements),
			Texte: resumeAvertissementsL(lg, d.Alertes) + modeOmbreL(lg, d.Mode), Lien: "/alerts", Action: tr("Voir les alertes")}
	case len(aRegarderMachines(d, majEchec)) > 0:
		// Retour du 26/11 : le bandeau dit pourquoi (« sup : disque plein
		// dans 13 j ») et mène à l'endroit qui le montre.
		rs := raisonsMachinesL(lg, d, majEchec)
		textes := make([]string, len(rs))
		for i, x := range rs {
			textes[i] = trf("%s : %s", x.Nom, x.Raison)
		}
		b := bandeauAccueil{Classe: "attention", Titre: trf("%d machine(s) à regarder", len(rs)),
			Texte: noms(textes), Lien: "/machines?filtre=problemes", Action: tr("Voir les machines")}
		if len(rs) == 1 {
			b.Lien, b.Action = rs[0].Lien, trf("Voir %s", rs[0].Nom)
		}
		r.Bandeau = b
	default:
		// Texte : ce que les cases du dessous ne disent pas (retour du
		// 22/11 : « 5 sur 5 répondent » répétait la case Machines) ; les
		// points sans urgence et les simples infos sont comptés à part.
		var points, infos []string
		for _, x := range r.Regarder {
			if x.Classe == "info" {
				infos = append(infos, x.Court)
			} else {
				points = append(points, x.Court)
			}
		}
		var morceaux []string
		// Alertes prises en charge : dites ici, sans couleur (SPEC § 449).
		titre, pris := tr("Tout va bien"), 0
		for _, a := range d.Prises {
			if a.Etat == "active" && a.Sourdine == "" {
				pris++
			}
		}
		if pris > 0 {
			titre = tr("Rien à traiter")
			morceaux = append(morceaux, trf("%d alerte(s) prise(s) en charge", pris))
		}
		if n := len(points); n > 0 {
			morceaux = append(morceaux, trf("%d point(s) sans urgence plus bas (%s)", n, strings.Join(points, ", ")))
		}
		if n := len(infos); n > 0 {
			morceaux = append(morceaux, trf("%d info(s) (%s)", n, strings.Join(infos, ", ")))
		}
		texte := tr("rien à regarder pour l'instant")
		if len(morceaux) > 0 {
			texte = strings.Join(morceaux, " · ")
		}
		r.Bandeau = bandeauAccueil{Classe: "ok", Titre: titre, Texte: texte}
	}

	// Aperçu par site.
	parSite := map[string][]puceEquipement{}
	for _, l := range d.Parc {
		p := puceEquipement{Nom: l.Nom, Point: "ok", Prises: l.Prises}
		switch {
		case l.Muette || l.ClasseEtat == "erreur" || majEchec[l.Nom] != "":
			p.Point = "erreur"
		case l.ClasseEtat == "attention" || l.PleinDans != "":
			p.Point = "attention"
		}
		parSite[l.Site] = append(parSite[l.Site], p)
	}
	for _, s := range trieesCles(parSite) {
		ms := parSite[s]
		rang := map[string]int{"erreur": 0, "attention": 1, "ok": 2}
		sort.SliceStable(ms, func(i, j int) bool {
			if rang[ms[i].Point] != rang[ms[j].Point] {
				return rang[ms[i].Point] < rang[ms[j].Point]
			}
			return ms[i].Nom < ms[j].Nom
		})
		r.Apercu = append(r.Apercu, siteApercu{Titre: s, Machines: ms})
	}
	for _, a := range r.Apercu {
		if a.Titre != "" {
			r.NbSites++
		}
	}
	// « sans site » en dernier.
	sort.SliceStable(r.Apercu, func(i, j int) bool { return r.Apercu[i].Titre != "" && r.Apercu[j].Titre == "" })
	if len(d.Parc) > seuilCompact {
		r.ApercuCompact = true
		r.Apercu, r.SitesVerts = compacterApercu(r.Apercu)
	}

	if len(d.Chaleur) > 0 {
		h := d.Chaleur[0] // processeur
		if len(h.Lignes) > lignesChaleurApercu {
			h.Lignes = h.Lignes[:lignesChaleurApercu]
		}
		h.Cachees = 0
		r.ChaleurCPU = &h
	}
	return r
}

// sansPremierSi : retire la première ligne de « À regarder » si son icône
// est celle donnée (la ligne reprise par le bandeau du haut).
func sansPremierSi(l []aRegarder, icone string) []aRegarder {
	if len(l) > 0 && l[0].Icone == icone {
		return l[1:]
	}
	return l
}

// resumeAvertissementsL : « Service en échec (vps-web) · Disque bientôt
// plein (nas) » pour les avertissements actifs (3 au plus, puis « et N
// autres »), dans la langue l.
func resumeAvertissementsL(l i18n.Langue, as []resumeAlerte) string {
	var morceaux []string
	n := 0
	for _, a := range as {
		if a.Etat != "active" || a.Sourdine != "" || a.Gravite != alertes.Avertissement {
			continue
		}
		n++
		if len(morceaux) < 3 {
			t := i18n.T(l, libelleRegle(a.Regle))
			if a.Machine != "" {
				t += " (" + a.Machine + ")"
			}
			morceaux = append(morceaux, t)
		}
	}
	if n > len(morceaux) {
		morceaux = append(morceaux, accorderTexteL(l, i18n.Tf(l, "et %d autre(s)", n-len(morceaux))))
	}
	return strings.Join(morceaux, " · ")
}

// aRegarderMachines : machines dont la pastille de l'aperçu est orange ou
// rouge (même règle que l'aperçu plus bas), par nom. Une alerte prise en
// charge ne compte pas, sauf une critique (SPEC § 459).
func aRegarderMachines(d *donneesAccueil, majEchec map[string]string) []string {
	var out []string
	for _, l := range d.Parc {
		if l.Muette || l.ClasseEtat == "erreur" || l.ClasseEtat == "attention" || l.PleinDans != "" || majEchec[l.Nom] != "" {
			out = append(out, l.Nom)
		}
	}
	sort.Strings(out)
	return out
}

// raisonMachine : pourquoi une machine est à regarder, et où le voir. Le
// disque mène à la rangée « Disques » des graphiques (ancre « r-disques »,
// la même que le sommaire de la page machine).
type raisonMachine struct{ Nom, Raison, Lien string }

// raisonsMachinesL : machines de aRegarderMachines avec la raison la plus
// grave de chacune (muette, mise à jour en échec, alerte, disque).
func raisonsMachinesL(lg i18n.Langue, d *donneesAccueil, majEchec map[string]string) []raisonMachine {
	trf := func(format string, v ...any) string { return accorderTexteL(lg, i18n.Tf(lg, format, v...)) }
	parNom := map[string]ligneParc{}
	for _, l := range d.Parc {
		parNom[l.Nom] = l
	}
	var out []raisonMachine
	for _, nom := range aRegarderMachines(d, majEchec) {
		l, page := parNom[nom], "/machines/"+url.PathEscape(nom)
		x := raisonMachine{Nom: nom, Lien: page}
		switch {
		case l.Muette:
			x.Raison = i18n.T(lg, "plus de données depuis plus de 5 min")
		case majEchec[nom] != "":
			x.Raison, x.Lien = i18n.T(lg, "mise à jour de l'agent en échec"), page+"#maj"
		case l.ClasseEtat == "erreur" || l.ClasseEtat == "attention":
			// Celles qui restent à traiter d'abord ; sinon, les critiques
			// prises en charge.
			n := critiquesPrises(d, nom)
			x.Raison, x.Lien = trf("%d alerte(s) en cours", max(l.Alertes-n, 1)), page+"#activite"
			if n > 0 && l.Alertes <= n {
				x.Raison = trf("%d alerte(s) prise(s) en charge", n)
			}
		default:
			x.Raison, x.Lien = trf("disque %s", l.PleinTexte(lg)), page+"#"+ancre("Disques")
		}
		out = append(out, x)
	}
	return out
}

// critiquesPrises : alertes critiques prises en charge d'une machine, encore
// comptées par la ligne du parc. Celles en sourdine n'y sont pas non plus.
func critiquesPrises(d *donneesAccueil, machine string) int {
	n := 0
	for _, a := range d.Prises {
		if a.Machine == machine && a.Etat == "active" && a.Sourdine == "" && !sansCouleur(a.Gravite) {
			n++
		}
	}
	return n
}

// modeOmbreL : précision ajoutée au bandeau quand rien n'est envoyé, dans
// la langue l.
func modeOmbreL(l i18n.Langue, mode string) string {
	if mode == "ombre" {
		return i18n.T(l, " · aucune notification envoyée (mode ombre)")
	}
	return ""
}

// majusculeTexte : première lettre en capitale.
func majusculeTexte(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	return strings.ToUpper(string(r[0])) + string(r[1:])
}

// trieesCles : clés d'une carte, triées (vide en dernier).
func trieesCles[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// casesSondes : sondes réussies sur le total, et les noms en échec.
func (c *Console) casesSondes(ctx context.Context, t time.Time) casesSondes {
	var s casesSondes
	// Valeur des 5 dernières minutes d'abord (cible actuelle) ; sinon la
	// dernière des 65 min (sonde réglée à plus de 5 min, SPEC § 244).
	ech, err := c.instantParc(ctx, `max by (instance, sonde, type, cible) (mirador_sonde_succes) or max by (instance, sonde, type, cible) (last_over_time(mirador_sonde_succes[`+fenetreSondes+`]))`, t)
	if err != nil {
		return s
	}
	// Sondes supprimées : leurs séries restent lisibles 65 min ; on ne
	// compte que les sondes qui existent (retour du 04/12) et actives.
	// Et que le résultat de qui fait la sonde (SPEC § 319).
	reglees := c.sondesFaites(ctx)
	var echecs []string
	vues := map[string]bool{}
	for _, e := range ech {
		nom := e.Etiquettes.Get("sonde")
		if vues[nom] || !sondeActuelle(reglees, e.Etiquettes) {
			continue
		}
		vues[nom] = true
		s.Total++
		if e.Valeur >= 1 {
			s.OK++
		} else {
			echecs = append(echecs, nom)
		}
	}
	sort.Strings(echecs)
	s.Echecs, s.noms = resumeNoms(echecs), echecs
	return s
}

// caseCertificat : échéance la plus proche, sondes HTTP du serveur et des
// collecteurs, et sondes de certificats des collecteurs.
func (c *Console) caseCertificat(ctx context.Context, t time.Time) caseCertificat {
	var out caseCertificat
	min := math.Inf(1)
	reglees := c.sondesFaites(ctx) // sonde supprimée : son certificat n'est plus suivi
	for _, x := range []struct{ expr, etiq string }{
		{`min by (instance, sonde, type, cible) (last_over_time(mirador_sonde_certificat_fin_timestamp_seconds[1h]))`, "sonde"},
		{`min by (instance, path) (last_over_time(ssl_cert_not_after_timestamp_seconds[1h]))`, "path"},
	} {
		ech, err := c.instantParc(ctx, x.expr, t)
		if err != nil {
			continue
		}
		for _, e := range ech {
			if x.etiq == "sonde" && !sondeActuelle(reglees, e.Etiquettes) {
				continue
			}
			if e.Valeur < min {
				min, out.Nom, out.Connu = e.Valeur, e.Etiquettes.Get(x.etiq), true
				out.Machine = ""
				if x.etiq == "path" {
					out.Machine = e.Etiquettes.Get("instance")
				}
			}
		}
	}
	if !out.Connu {
		return out
	}
	// Certificat d'un fichier lu par un agent : tableau « Certificats TLS »
	// filtré sur sa machine ; certificat d'une sonde : page Sondes.
	out.Lien = "/probes"
	if out.Machine != "" {
		out.Lien = "/dashboards/certificats-tls?instance=" + url.QueryEscape(out.Machine)
	}
	reste := time.Unix(int64(min), 0).Sub(t)
	out.Jours = int(math.Floor(reste.Hours() / 24))
	switch {
	case reste <= 0:
		out.Classe, out.Expire, out.Jours = "erreur", true, int(-reste.Hours()/24)
	case out.Jours < 7:
		out.Classe = "erreur"
	case out.Jours < 21:
		out.Classe = "attention"
	default:
		out.Classe = "ok"
	}
	return out
}

// sitesApercuMax : lignes de sites montrées dans l'aperçu compact (tous les
// sites à problème, puis des sites verts jusqu'à ce nombre).
const sitesApercuMax = 8

// compacterApercu : grand parc. Comptes et barre par site, seules les
// machines à regarder gardées ; sites à problème d'abord (les plus touchés
// en tête), sites verts ensuite, le reste résumé.
func compacterApercu(sites []siteApercu) ([]siteApercu, int) {
	for i := range sites {
		s := &sites[i]
		s.Total = len(s.Machines)
		var garde []puceEquipement
		for _, m := range s.Machines {
			switch m.Point {
			case "erreur":
				s.Erreurs++
			case "attention":
				s.Attentions++
			default:
				s.Ok++
				continue
			}
			garde = append(garde, m)
		}
		s.Machines = garde
		s.ARegarder = s.Erreurs + s.Attentions
		if s.Total > 0 {
			s.PctErreur = (s.Erreurs*100 + s.Total - 1) / s.Total
			s.PctAttention = (s.Attentions*100 + s.Total - 1) / s.Total
			s.PctOk = max(0, 100-s.PctErreur-s.PctAttention)
		}
		s.Lien = "/machines?site=" + url.QueryEscape(s.Titre)
		if s.Titre == "" {
			s.Lien = "/machines"
		}
	}
	sort.SliceStable(sites, func(i, j int) bool {
		pi, pj := sites[i].Erreurs*1000+sites[i].Attentions, sites[j].Erreurs*1000+sites[j].Attentions
		return pi > pj
	})
	var out []siteApercu
	verts := 0
	for _, s := range sites {
		if s.Erreurs+s.Attentions > 0 || len(out) < sitesApercuMax {
			out = append(out, s)
			continue
		}
		verts++
	}
	return out, verts
}
