// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/changements"
	"mirador-stack/internal/server/cve"
	"mirador-stack/internal/server/cyber"
	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/geoip"
	"mirador-stack/internal/server/portsinternet"
)

// Page « Cybersécurité » (SPEC § 348) : ce que mirador sait déjà de la
// sécurité du parc, à un seul endroit, le plus grave d'abord. Rien n'est
// mesuré pour elle : alertes, métriques, changements et flux déjà gardés.

// groupeCyber : un genre de point, avec les machines concernées.
type groupeCyber struct {
	Gravite string // erreur, attention, info
	Sujet   string // voir sujetsCyber
	Titre   string // en français, traduits à l'affichage
	Aide    string
	// Corriger : quoi faire, quand l'aide dit seulement pourquoi (SPEC § 513).
	Corriger string
	Lignes   []ligneCyber
	Partout  []partoutCyber // même conteneur, mêmes droits, sur plusieurs machines
}

// Cochables : points qui s'acceptent ; « tout cocher » à partir de deux.
func (g groupeCyber) Cochables() (n int) {
	for _, l := range g.Lignes {
		if l.Cle != "" {
			n++
		}
	}
	return n
}

type ligneCyber struct {
	Cle     string // « C'est voulu » : vide si ça ne s'accepte pas
	Machine string
	Texte   string
	Lien    string
	Voir    string // texte du lien
	Rancon  bool   // utilisée par des rançongiciels
	Objet   string // conteneur
	Raisons []raisonCyber
	// Même point sans la machine : « C'est voulu partout » (SPEC § 365).
	// Vide si ça ne s'accepte pas ainsi.
	ClePartout string
	// entiere : clé jamais raccourcie, pour retrouver un point accepté avant
	// un renommage de la machine (flotte.PointAccepte.Avant).
	entiere string
	// Suivi : clé de l'âge quand le point ne s'accepte pas ; Depuis : début
	// connu ; Age : « depuis 12 j », déjà traduit (SPEC § 396).
	Suivi  string
	Depuis time.Time
	Age    string
	alerte bool
}

// partoutCyber : un conteneur à accepter en un clic pour toutes les machines.
type partoutCyber struct {
	Cle, Objet string
	Raisons    []raisonCyber
	N          int // machines
}

// partoutDe : les conteneurs présents avec les mêmes droits sur au moins
// deux machines, les plus répandus d'abord.
func partoutDe(ls []ligneCyber) (out []partoutCyber) {
	rang := map[string]int{}
	for _, l := range ls {
		if l.ClePartout == "" {
			continue
		}
		i, vu := rang[l.ClePartout]
		if !vu {
			i = len(out)
			rang[l.ClePartout] = i
			out = append(out, partoutCyber{Cle: l.ClePartout, Objet: l.Objet, Raisons: l.Raisons})
		}
		out[i].N++
	}
	out = slices.DeleteFunc(out, func(p partoutCyber) bool { return p.N < 2 })
	slices.SortStableFunc(out, func(a, b partoutCyber) int { return cmp.Or(cmp.Compare(b.N, a.N), cmp.Compare(a.Objet, b.Objet)) })
	return out
}

// raisonCyber : un droit risqué d'un conteneur ; Texte est traduit.
type raisonCyber struct{ Texte, Detail string }

type adresseCyber struct {
	IP, Pays string
	Reseau   geoip.Reseau
	N, SSH   int
	// Mots de passe de messagerie refusés, connexions ratées à mirador,
	// requêtes d'attaque sur un site (SPEC § 487).
	Mail, Mirador, Web int
	CS                 int  // alertes de CrowdSec (SPEC § 504)
	CSPasse            bool // dont une au moins sur autre chose qu'un refus du pare-feu (SPEC § 510)
	BanCS              bool // bannie par CrowdSec en ce moment
	Bloquee            bool
	Blocable           bool     // bouton « Bloquer »
	Boite              string   // ouverte avec succès depuis ce réseau (SPEC § 485)
	Listes             []string // listes publiques qui la connaissent (SPEC § 356)
}

// donneesCyber : seules les données de l'onglet ouvert sont calculées.
type donneesCyber struct {
	PointsCyber
	Vue     string // onglet ouvert ; vide : « À traiter »
	Onglets []ongletCyber
	// Pastille de « À traiter », visible dans tous les onglets.
	NbOnglet, GravesOnglet int

	Majs       int // mises à jour de sécurité en attente, toutes machines
	Machines   []machineCyber
	Bilan      vueBilan // notes des machines (SPEC § 513)
	Reste      int      // machines pas montrées
	CourbeSSH  courbeCyber
	CourbeFlux courbeCyber
	NbChange   int
	Rangement  rangementCyber
	Regles     []pointSuivi // réglés depuis 30 jours
	NbRegles   int
	Cles       vueCles
	Carte      *carteAttaquesVue
	Suivis     []ligneSuivi   // réseaux bloqués depuis la carte
	Adresses   []adresseCyber // les premières de NbAdresses
	NbAdresses int
	// Colonnes montrées seulement s'il y a quelque chose dedans.
	ColMail, ColMirador, ColWeb, ColCS bool
	Connexions                         []connexionCyber
	Refus                              []compteLieu
	NbRefus                            int
	ListeActive                        bool // liste de blocage activée
	Chrono                             donneesChrono
	Internet                           vueInternet
	Mails                              vueMails // listes noires du mail
	Personnes                          vuePersonnes
	Rapport                            vueRapport
	Incomplet                          bool // une lecture a échoué : la page le dit
	// Fiche d'une seule machine ou personne : son nom sert de titre, et le fil
	// ramène à la liste (SPEC § 597).
	Fiche string
}

// PointsCyber : les points à traiter (page, compteur du menu, résumé).
type PointsCyber struct {
	Groupes  []groupeCyber
	Acceptes []pointAccepte
	NbPoints int // hors « info »
	Graves   int
	masques  []pointMasque
}

// pointMasque : point accepté, encore présent.
type pointMasque struct {
	groupe groupeCyber
	ligne  ligneCyber
}

// Points acceptés (« C'est voulu ») : réglage « cyber.acceptes ».
const (
	cleCyberAcceptes = flotte.CleCyberAcceptes
	maxCyberAcceptes = 500
	prefixePartout   = "ct*|" // conteneur accepté sur toutes les machines
)

type pointAccepte struct{ flotte.PointAccepte }

// Partout : accepté pour toutes les machines (SPEC § 365).
func (p pointAccepte) Partout() bool {
	genre, _, _ := strings.Cut(p.Cle, "|")
	return strings.HasSuffix(genre, "*")
}

func (c *Console) lireCyberAcceptes(ctx context.Context) []pointAccepte {
	var l []pointAccepte
	if _, err := lireJSONReglage(ctx, c.db, cleCyberAcceptes, &l); err != nil {
		c.lectureRatee(ctx, "cybersécurité : points acceptés", err)
	}
	return encoreAcceptes(l, c.maintenant())
}

// encoreAcceptes : sans les points reportés dont la date est passée (SPEC
// § 487) ; ils reviennent dans « À traiter ».
func encoreAcceptes(l []pointAccepte, t time.Time) []pointAccepte {
	return slices.DeleteFunc(l, func(p pointAccepte) bool { return p.Jusqu > 0 && p.Jusqu <= t.Unix() })
}

const reportCyber = 30 * unJour // « Me le redire dans 30 jours »

// couvert : point accepté, ou qui s'est amélioré depuis : « SPF, DMARC »
// accepté, il ne reste que « DMARC » (relecture du 25/12).
func couvert(accepte map[string]bool, cle string) bool {
	if cle == "" || accepte[cle] {
		return cle != ""
	}
	genre, reste, _ := strings.Cut(cle, "|")
	objet, liste, ok := strings.Cut(reste, "|")
	if !ok || genre != "mail" && genre != "mail!" && genre != "listee" {
		return false
	}
	manque := decoupeListe(liste)
	for k := range accepte {
		g, r, _ := strings.Cut(k, "|")
		o, l, _ := strings.Cut(r, "|")
		if g != genre && g != genre+"!" || o != objet {
			continue
		}
		if vus := decoupeListe(l); !slices.ContainsFunc(manque, func(x string) bool { return !slices.Contains(vus, x) }) {
			return true
		}
	}
	return false
}

func decoupeListe(s string) []string { return strings.Split(strings.ReplaceAll(s, ", ", ","), ",") }

func clesAcceptees(l []pointAccepte) map[string]bool {
	out := map[string]bool{}
	for _, x := range l {
		if x.Avant == "" { // sinon : voir accepteAvant
			out[x.Cle] = true
		}
	}
	return out
}

// accepteAvant : point accepté sous l'ancien nom de la machine, avec une clé
// trop longue pour être réécrite au renommage : elle est recalculée ici.
func accepteAvant(l []pointAccepte, x ligneCyber) bool {
	return x.entiere != "" && slices.ContainsFunc(l, func(p pointAccepte) bool {
		return p.Avant != "" && p.Machine == x.Machine && p.Cle == coupeCle(flotte.RemplacerMachineCle(x.entiere, p.Avant))
	})
}

// portsSensibles : services sans protection propre, ou qui n'ont rien à
// faire ouverts à tout le réseau.
var portsSensibles = map[string]string{
	"1433": "SQL Server", "2375": "Docker (sans mot de passe)", "2379": "etcd", "3306": "MySQL / MariaDB",
	"5432": "PostgreSQL", "5984": "CouchDB", "6379": "Redis", "9200": "Elasticsearch", "11211": "Memcached", "27017": "MongoDB",
}

func (c *Console) lirePointsCyber(ctx context.Context, t time.Time) (d PointsCyber) {
	d.Acceptes = c.lireCyberAcceptes(ctx)
	accepte := clesAcceptees(d.Acceptes)
	anciens := c.anciensNoms()
	ajouter := func(sujet string, gs ...groupeCyber) {
		for _, g := range gs {
			g.Sujet = sujet
			g.Lignes = slices.DeleteFunc(g.Lignes, func(l ligneCyber) bool {
				// Machine renommée : ses mesures à l'ancien nom restent lisibles
				// une heure ou deux jours ; le nouveau nom dit la même chose.
				if l.Machine != "" && anciens[l.Machine] != "" {
					return true
				}
				if couvert(accepte, l.Cle) || couvert(accepte, l.ClePartout) || accepteAvant(d.Acceptes, l) {
					d.masques = append(d.masques, pointMasque{groupeCyber{Gravite: g.Gravite, Titre: g.Titre}, l})
					return true
				}
				return false
			})
			if len(g.Lignes) == 0 {
				continue
			}
			slices.SortStableFunc(g.Lignes, func(a, b ligneCyber) int {
				return cmp.Or(cmp.Compare(a.Machine, b.Machine), cmp.Compare(a.Objet, b.Objet))
			})
			g.Partout = partoutDe(g.Lignes)
			d.Groupes = append(d.Groupes, g)
			if g.Gravite != "info" {
				d.NbPoints += len(g.Lignes)
			}
			if g.Gravite == "erreur" {
				d.Graves += len(g.Lignes)
			}
		}
	}
	ajouter("alertes", c.alertesCyber(ctx)...)
	ajouter("traces", c.tracesCyber(ctx, t)...)
	ajouter("bilan", c.bilanCyber(ctx, t)...)
	ajouter("majs", c.faillesCyber(ctx, t))
	acces, ports := c.reglagesCyber(ctx, t)
	ajouter("acces", acces...)
	ajouter("acces", c.clesSSHCyber(ctx, t), c.clesCourtesCyber(ctx, t))
	ajouter("reseau", ports)
	droits, bases, ouverts := c.conteneursCyber(ctx, t)
	ajouter("conteneurs", droits, bases, ouverts)
	ajouter("reseau", c.portsInternetCyber(ctx)...)
	ajouter("domaines", c.domainesCyber(ctx, t)...)
	ajouter("domaines", c.caaCyber(ctx))
	ajouter("acces", c.partisCyber(ctx, t))
	ajouter("acces", c.secretsLogsCyber(ctx, t))
	ajouter("acces", c.sudoCyber(ctx, t)...)
	ajouter("windows", c.windowsCyber(ctx, t)...)
	ajouter("majs", c.supportCyber(ctx, t)...)
	ajouter("majs", c.redemarrageCyber(ctx, t))
	ajouter("reseau", c.tlsCyber(ctx, t))
	ajouter("reseau", c.p256Cyber(ctx, t)...)
	ajouter("domaines", c.listesNoiresCyber(ctx), c.volsCyber(ctx, t))
	ajouter("domaines", c.domainesMailCyber(ctx, accepte)...)
	ajouter("sauvegardes", c.sauvegardesCyber(ctx, t)...)
	ajouter("acces", c.comptesOubliesCyber(ctx, t), c.departsPrevusCyber(ctx, t), c.miradorSans2FACyber(ctx, t), c.miradorOubliesCyber(ctx, t))
	ajouter("domaines", c.transfertsCyber(ctx, t)...)
	ajouter("domaines", c.aliasDehorsCyber(), c.boitesOublieesCyber(t))
	ajouter("majs", c.versionMailCyber())
	ajouter("reseau", c.hstsCyber(ctx, t))
	ajouter("majs", c.imagesCyber(ctx, t))
	ajouter("reglages", c.inactifsCyber(ctx))
	slices.SortStableFunc(d.Groupes, func(a, b groupeCyber) int { return cmp.Compare(rangCyber(a.Gravite), rangCyber(b.Gravite)) })
	return d
}

type ongletCyber struct{ Cle, Nom string }

var ongletsCyber = []ongletCyber{{"", "À traiter"}, {"machines", "Machines"}, {"connexions", "Accès"}, {"personnes", "Personnes"}, {"adresses", "Attaques"}, {"internet", "Vu d'Internet"}, {"chronologie", "Chronologie"}, {"rapport", "Rapport du mois"}}

func (c *Console) pageCyber(q *req) {
	// Une lecture ratée est dite dans la page : une partie vide faute de
	// données ressemblait à « rien à signaler ».
	ctx, lectures := suivreLectures(q.r.Context())
	q.r = q.r.WithContext(ctx)
	t := q.t
	d := donneesCyber{Vue: q.r.URL.Query().Get("vue"), Onglets: ongletsCyber}
	if d.Vue == "changements" { // ancien onglet (avant le § 401) : un filtre
		d.Vue = "chronologie"
	}
	if !slices.ContainsFunc(ongletsCyber, func(o ongletCyber) bool { return o.Cle == d.Vue }) {
		d.Vue = ""
	}
	depuis := t.Add(-dureeChangements)
	d.NbOnglet, d.GravesOnglet = c.nbCyber(ctx, t)
	switch d.Vue {
	case "":
		d.PointsCyber = c.lirePointsCyber(ctx, t)
		d.NbOnglet, d.GravesOnglet = d.NbPoints, d.Graves
		for _, v := range c.parEtiquette(ctx, exprPaquetsSecurite, t, "instance") {
			d.Majs += int(v)
		}
		// Compté comme la chronologie filtrée où mène la tuile.
		_, d.NbChange = c.changementsCyber(ctx, filtreChangements{depuis: depuis, portsOuverts: true, max: 1}, append(slices.Clone(changements.Cyber), changements.Port)...)
		d.CourbeSSH, d.CourbeFlux = c.courbesCyber(ctx, t)
		c.datesPoints(ctx, q.l, &d.PointsCyber, t)
		d.Regles, d.NbRegles = c.pointsRegles(ctx, t)
		sujet, parMachine := choixPoints(q.r.URL.Query())
		d.Rangement = rangerPoints(q.l, d.PointsCyber, sujet, parMachine)
	case "machines":
		var notes map[string]*bilanMachine
		d.Bilan, notes = c.lireBilans(ctx, q.r.URL.Query().Get("machine"), t)
		if d.Fiche = d.Bilan.Choisie; d.Fiche != "" {
			break // le bilan d'une seule machine
		}
		d.Machines = c.machinesCyber(ctx, t)
		for i := range d.Machines {
			d.Machines[i].Bilan = notes[d.Machines[i].Nom]
		}
		if n := len(d.Machines); n > maxMachinesCyber && q.r.URL.Query().Get("machines") != "toutes" {
			d.Machines, d.Reste = d.Machines[:maxMachinesCyber], n-maxMachinesCyber
		}
	case "adresses":
		d.CourbeSSH, d.CourbeFlux = c.courbesCyber(ctx, t)
		c.adressesCyber(q, &d)
	case "connexions":
		d.Connexions, d.Cles = c.connexionsCyber(ctx, t), c.vueClesSSH(ctx, t)
		var err error
		if d.Refus, d.NbRefus, err = c.refusConsole(ctx, debutAttaques(true, t), t, ""); err != nil {
			c.lectureRatee(ctx, "cybersécurité : connexions ratées", err)
		}
	case "personnes":
		id := q.r.URL.Query().Get("personne")
		d.Personnes = c.vuePersonnes(ctx, id, t)
		if d.Personnes.Une != nil {
			d.Fiche = d.Personnes.Une.Nom
		} else if id != "" && !lectures.ratee.Load() { // retirée de la liste, ou adresse fausse
			c.introuvable(q, "Personne introuvable", "cyber", "Cette personne n'est plus dans la liste, ou l'adresse est fausse.",
				lienAide{"/cybersecurity?vue=personnes", "Toutes les personnes"})
			return
		}
	case "rapport":
		d.Rapport = c.vueRapport(ctx, q.l, q.r.URL.Query().Get("mois"), t)
	case "internet":
		d.Internet, d.Mails = c.vueInternet(q), c.vueMails(ctx)
	case "chronologie":
		d.Chrono = c.chronoCyber(q)
	}
	d.Incomplet = lectures.ratee.Load()
	c.rendre(q, "cyber", cmp.Or(d.Fiche, "Cybersécurité"), "cyber", d)
}

func rangCyber(g string) int { return slices.Index([]string{"erreur", "attention", "info"}, g) }

// alertesCyber : alertes actives du groupe « securite », et pare-feu ouvert.
// Failles exploitées, traces, listes noires et domaines ont leur propre bloc.
func (c *Console) alertesCyber(ctx context.Context) []groupeCyber {
	if c.opt.Alertes == nil {
		return nil
	}
	groupes := map[string]string{}
	regles, err := alertes.ListerRegles(ctx, c.db)
	c.lectureRatee(ctx, "cybersécurité : règles", err)
	for _, r := range regles {
		groupes[r.Nom] = r.Groupe
	}
	aide := "Alertes actives du groupe « securite » : ouvrir l'alerte pour ce qu'il faut faire."
	graves := groupeCyber{Gravite: "erreur", Titre: "Alertes de sécurité critiques", Aide: aide}
	autres := groupeCyber{Gravite: "attention", Titre: "Alertes de sécurité", Aide: aide}
	infos := groupeCyber{Gravite: "info", Titre: "Alertes de sécurité, pour information", Aide: aide}
	for _, a := range c.opt.Alertes.EnCours() {
		if a.ActiveLe.IsZero() || a.Regle == "FailleExploiteeACorriger" || a.Regle == "MailTransfertNouveau" || a.Regle == "AdresseSurListeNoire" ||
			a.Regle == "DomaineServeursDNS" || a.Regle == "CertificatInconnu" || a.Regle == "DomaineRegistre" || a.Regle == "DomaineAdresse" ||
			a.Regle == "TraceDePiratage" || a.Regle == "ProgrammeEfface" ||
			(groupes[a.Regle] != "securite" && !strings.HasPrefix(a.Regle, "ParefeuInput")) {
			continue
		}
		if a.Regle == "PortInternetNouveau" {
			// Service dangereux : déjà dans son propre bloc.
			if n, _ := strconv.Atoi(a.Etiquettes.Get("port")); portsinternet.ServiceDe(n).Danger != "" {
				continue
			}
		}
		l := ligneCyber{Machine: a.Etiquettes.Get("instance"), Texte: a.Resume, Lien: fmt.Sprintf("/alerts/%d", a.ID), Voir: "Voir l'alerte", Depuis: a.ActiveLe, alerte: true}
		switch a.Gravite {
		case alertes.Critique:
			graves.Lignes = append(graves.Lignes, l)
		case alertes.Info:
			infos.Lignes = append(infos.Lignes, l)
		default:
			autres.Lignes = append(autres.Lignes, l)
		}
	}
	return []groupeCyber{graves, autres, infos}
}

// faillesCyber : failles déjà exploitées qu'une mise à jour en attente corrige.
func (c *Console) faillesCyber(ctx context.Context, _ time.Time) groupeCyber {
	g := groupeCyber{Gravite: "erreur", Titre: "Failles déjà exploitées, correction disponible",
		Aide: "Des attaquants s'en servent déjà (liste de la CISA) : installer les mises à jour de sécurité de ces machines en premier."}
	l, err := cve.ACorriger(ctx, c.db, 200)
	c.lectureRatee(ctx, "cybersécurité : failles", err)
	place := map[string]int{}
	for _, x := range l {
		k := x.Machine + "\x00" + x.Paquet
		if i, ok := place[k]; ok {
			g.Lignes[i].Texte += ", " + x.CVE
			g.Lignes[i].Rancon = g.Lignes[i].Rancon || x.Rancon
			continue
		}
		place[k] = len(g.Lignes)
		g.Lignes = append(g.Lignes, ligneCyber{Machine: x.Machine, Texte: x.Paquet + " : " + x.CVE, Rancon: x.Rancon, Suivi: "faille|" + x.Paquet,
			Lien: lienMachine(x.Machine) + "#paquets", Voir: "Mises à jour"})
	}
	return g
}

// reglagesCyber : réglages risqués (SPEC § 347) : accès, puis ports.
func (c *Console) reglagesCyber(ctx context.Context, t time.Time) (acces []groupeCyber, bases groupeCyber) {
	root := groupeCyber{Gravite: "erreur", Titre: "SSH : root peut se connecter avec un mot de passe",
		Aide: "Dans /etc/ssh/sshd_config : « PermitRootLogin prohibit-password » (clé seulement) ou « no », puis « systemctl reload ssh ». Garder une session ouverte pendant l'essai."}
	vide := groupeCyber{Gravite: "erreur", Titre: "SSH : mots de passe vides acceptés",
		Aide: "Dans /etc/ssh/sshd_config : « PermitEmptyPasswords no », puis « systemctl reload ssh »."}
	mdp := groupeCyber{Gravite: "attention", Titre: "SSH : mots de passe acceptés",
		Aide: "Un mot de passe se devine, pas une clé. Une fois votre clé installée : « PasswordAuthentication no » et « KbdInteractiveAuthentication no », puis « systemctl reload ssh ». Garder une session ouverte pendant l'essai."}
	cles := groupeCyber{Gravite: "info", Titre: "Clés SSH autorisées pas suivies",
		Aide: "L'assistant root de ces machines n'a pas encore le droit de lire les dossiers personnels : relancer la commande d'installation de l'agent (page Agents). Le contenu des clés ne sort jamais de la machine."}
	ports := groupeCyber{Gravite: "attention", Titre: "Bases de données ouvertes à tout le réseau",
		Aide: "Le service écoute sur toutes les adresses. Le pare-feu le ferme peut-être : à vérifier. Sinon, le faire écouter sur 127.0.0.1 seulement."}
	lire := func(expr string) []alertes.Echantillon {
		l, err := c.instantParc(ctx, expr, t)
		c.lectureRatee(ctx, "cybersécurité : métriques", err)
		return l
	}
	for _, x := range c.sshdParMachine(ctx, t) {
		ligne := func(genre, texte string) ligneCyber {
			return ligneCyber{Cle: genre + "|" + x.machine, Machine: x.machine, Lien: lienMachine(x.machine), Voir: "Voir la machine", Texte: texte}
		}
		// Les deux points graves sont dits : accepter l'un ne cache pas l'autre.
		if x.vide {
			vide.Lignes = append(vide.Lignes, ligne("ssh-vide", "PermitEmptyPasswords yes"))
		}
		if x.root {
			root.Lignes = append(root.Lignes, ligne("ssh-root", "PermitRootLogin yes"))
		}
		if x.mdp && !x.vide && !x.root {
			mdp.Lignes = append(mdp.Lignes, ligne("ssh-mdp", "PasswordAuthentication yes"))
		}
	}
	for _, e := range lire(`max by (instance) (last_over_time(mirador_cles_ssh_lues[1h])) == 0`) {
		m := e.Etiquettes.Get("instance")
		cles.Lignes = append(cles.Lignes, ligneCyber{Cle: "cles|" + m, Machine: m, Lien: "/settings/agents", Voir: "Agents"})
	}
	var nums []string
	for p := range portsSensibles {
		nums = append(nums, p)
	}
	slices.Sort(nums)
	for _, e := range lire(`max by (instance, port) (last_over_time(mirador_port_ecoute{adresse="*", port=~"` + strings.Join(nums, "|") + `"}[15m]))`) {
		m, p := e.Etiquettes.Get("instance"), e.Etiquettes.Get("port")
		ports.Lignes = append(ports.Lignes, ligneCyber{Cle: "port|" + m + "|" + p, Machine: m, Texte: portsSensibles[p] + " · tcp/" + p,
			Lien: lienMachine(m), Voir: "Voir la machine"})
	}
	return []groupeCyber{vide, root, mdp, cles}, ports
}

// inactifsCyber : ce qui aiderait et n'est pas activé.
func (c *Console) inactifsCyber(ctx context.Context) groupeCyber {
	g := groupeCyber{Gravite: "info", Titre: "Protections pas activées"}
	if !c.CVEActive() {
		g.Lignes = append(g.Lignes, ligneCyber{Cle: "module|cve", Texte: "Failles corrigées par les mises à jour", Lien: cheminFonctions, Voir: "Activer"})
	}
	if c.opt.Malveillants != nil && !c.MalveillantsActif() {
		g.Lignes = append(g.Lignes, ligneCyber{Cle: "module|malveillants", Texte: "Adresses malveillantes connues", Lien: cheminFonctions, Voir: "Activer"})
	}
	if c.opt.PortsInternet != nil {
		l, err := portsinternet.Lire(ctx, c.db)
		noterLecture(ctx, err)
		if err == nil && len(l) == 0 {
			g.Lignes = append(g.Lignes, ligneCyber{Cle: "module|internet", Texte: "Test des ports ouverts sur Internet", Lien: cheminInternet, Voir: "Activer"})
		}
	}
	if v := c.vueMails(ctx); v.Possible && len(v.Domaines) == 0 {
		g.Lignes = append(g.Lignes, ligneCyber{Cle: "module|domaines", Texte: "Surveillance DNS de vos domaines", Lien: cheminDomaines + "#domaines-suivis", Voir: "Activer"})
	}
	if c.opt.Certificats != nil && !c.CertificatsActifs() {
		g.Lignes = append(g.Lignes, ligneCyber{Cle: "module|certificats", Texte: "Certificats à vérifier", Lien: cheminFonctions, Voir: "Activer"})
	}
	if c.opt.Images != nil && !c.ImagesActives() && !c.modulesCaches()["docker"] {
		g.Lignes = append(g.Lignes, ligneCyber{Cle: "module|images", Texte: "Images Docker plus récentes", Lien: cheminFonctions, Voir: "Activer"})
	}
	if !c.lireBlocage(ctx).Actif {
		g.Lignes = append(g.Lignes, ligneCyber{Cle: "module|blocage", Texte: "Liste de blocage des adresses insistantes", Lien: "/blocked-flows?vue=blocage", Voir: "Activer"})
	}
	return g
}

// fautesFrappe : en dessous, quelqu'un s'est trompé de mot de passe.
const fautesFrappe = 5

func adresseLocale(ip string) bool {
	a, err := netip.ParseAddr(ip)
	return err != nil || flotte.AdresseLocale(a)
}

// adressesCyber : la carte des attaques (cyber_carte.go) et le tableau des
// adresses les plus insistantes, avec le même filtre.
func (c *Console) adressesCyber(q *req, d *donneesCyber) {
	ctx, t := q.r.Context(), q.t
	f := lireFiltreAttaques(q.r.URL.Query())
	a := c.attaquesDepuis(ctx, f.Pays, debutAttaques(f.Semaine, t), t)
	d.Carte = c.carteAttaques(q, f, a)
	d.Suivis = c.reseauxSuivis(ctx)
	d.Adresses = d.Carte.filtrer(a.Adresses)
	d.NbAdresses = len(d.Adresses)
	nb := maxAdressesCyber
	if d.Carte.Filtre() {
		nb = maxAdressesFiltre
	}
	d.Adresses = d.Adresses[:min(len(d.Adresses), nb)]
	r := c.lireBlocage(ctx)
	l, err := c.listeBlocage(ctx, t)
	c.lectureRatee(ctx, "cybersécurité : liste de blocage", err)
	// Pas de bouton sur une adresse protégée : le serveur le refuserait.
	var garde *gardeBlocage
	if d.ListeActive = r.Actif; r.Actif && len(d.Adresses) > 0 {
		if garde, err = c.jamaisBloquees(ctx, r, t); err != nil {
			c.lectureRatee(ctx, "cybersécurité : adresses protégées", err)
		}
	}
	var ips []string
	for _, x := range d.Adresses {
		ips = append(ips, x.IP)
		d.ColMail, d.ColMirador, d.ColWeb, d.ColCS = d.ColMail || x.Mail > 0, d.ColMirador || x.Mirador > 0, d.ColWeb || x.Web > 0, d.ColCS || x.CS > 0
	}
	noms := c.reseauxDe(ips)
	boites, err := c.reseauxUtilisateurs(ctx, ips)
	c.lectureRatee(ctx, "cybersécurité : utilisateurs de la messagerie", err)
	for i := range d.Adresses {
		x := &d.Adresses[i]
		x.Reseau, x.Listes = noms[x.IP], c.malveillante(x.IP)
		x.Bloquee = r.Actif && l.bloque(x.IP)
		x.BanCS = c.crowdsecActif() && c.opt.Crowdsec.Active(x.IP, t) != nil
		if garde != nil && !x.Bloquee {
			_, err := verifierAjout(q, garde, x.IP)
			x.Blocable, x.Boite = err == nil, boites[x.IP]
		}
	}
}

// bloque : l'adresse est-elle publiée, seule ou par une plage ?
func (l listeCalculee) bloque(ip string) bool {
	a, err := netip.ParseAddr(ip)
	return err == nil && (slices.Contains(l.Publiees, ip) || slices.ContainsFunc(l.Plages, func(p netip.Prefix) bool { return p.Contains(a) }))
}

// postCyber : « C'est voulu » et « Remettre ».
// maxClesCyber : clés d'un même point, acceptées en un clic ; maxLotCyber :
// points cochés dans la page (SPEC § 536).
const (
	maxClesCyber = 20
	maxLotCyber  = 200
)

// lotCyber : points cochés, « titre<tabulation>clé ». Rend le titre de chaque
// clé, ou une erreur si un seul point est mal formé (rien n'est alors écrit).
func lotCyber(cases []string) (map[string]string, error) {
	if len(cases) > maxLotCyber {
		return nil, errors.New("trop de points cochés : 200 au plus à la fois")
	}
	titres := make(map[string]string, len(cases))
	for _, x := range cases {
		titre, cle, ok := strings.Cut(x, "\t")
		if !ok || cle == "" || len(cle) > 200 || len(titre) > 300 {
			return nil, errors.New("point inconnu")
		}
		titres[cle] = titre
	}
	return titres, nil
}

func (c *Console) postCyber(q *req) {
	ctx, f := q.r.Context(), champs{q}
	// Retour sur le même filtre (SPEC § 401).
	vers := lienPoints(choixPoints(url.Values{"sujet": {f.texte("sujet")}, "par": {f.texte("par")}}))
	ici := f.texte("retour") == "domaines" // « C'est voulu » de la page Domaines (SPEC § 472)
	if ici {
		if vers = cheminDomaines; f.texte("domaine") != "" {
			vers = lienDomaine(f.texte("domaine"))
		}
		vers += "#a-faire"
	}
	if m := f.texte("machine"); f.texte("retour") == "bilan" && m != "" && len(m) <= 200 {
		vers = lienBilan(m) + "#bilan"
	}
	if a := f.texte("action"); a == "internet" || a == "tester" {
		c.postInternet(q, a)
		return
	} else if a == "cle" {
		c.postNomCle(q)
		return
	} else if strings.HasPrefix(a, "personne-") {
		c.postPersonne(q, strings.TrimPrefix(a, "personne-"))
		return
	}
	// Plusieurs clés : un même événement donne plusieurs points (SPEC § 534).
	cles := slices.Compact(slices.Sorted(slices.Values(q.r.PostForm["cle"])))
	// Points cochés dans la page : chacun garde son titre (SPEC § 536).
	lot, err := lotCyber(q.r.PostForm["lot"])
	if err != nil {
		c.retour(q, vers, err, "")
		return
	}
	maxCles := maxClesCyber
	if len(lot) > 0 {
		cles, maxCles = slices.Sorted(maps.Keys(lot)), maxLotCyber
	}
	// Lecture puis écriture : un clic à la fois, et rien n'est écrit si la
	// lecture a échoué (toute la liste serait perdue).
	c.verrouCyber.Lock()
	defer c.verrouCyber.Unlock()
	var l []pointAccepte
	if _, err := lireJSONReglage(ctx, c.db, cleCyberAcceptes, &l); err != nil {
		c.retour(q, vers, err, "")
		return
	}
	// Accepter : le point d'une machine renommée depuis (même clé raccourcie,
	// voir flotte.PointAccepte) n'est pas celui-ci, il reste.
	l = slices.DeleteFunc(encoreAcceptes(l, q.t), func(x pointAccepte) bool {
		return slices.Contains(cles, x.Cle) && (x.Avant == "" || f.texte("action") == "remettre")
	})
	action, ok := "cyber_remis", "point remis dans la liste"
	switch f.texte("action") {
	case "accepter", "reporter":
		texte := f.texte("texte")
		if len(cles) == 0 || len(cles) > maxCles || len(texte) > 300 || slices.ContainsFunc(cles, func(x string) bool { return x == "" || len(x) > 200 }) {
			c.retour(q, vers, errors.New("point inconnu"), "")
			return
		}
		if len(l)+len(cles) > maxCyberAcceptes {
			c.retour(q, vers, errors.New("trop de points acceptés : en remettre quelques-uns"), "")
			return
		}
		p := pointAccepte{flotte.PointAccepte{Texte: texte, Par: q.qui(), Le: q.t.Unix()}}
		reporter := f.texte("action") == "reporter"
		if reporter {
			p.Jusqu = q.t.Add(reportCyber).Unix()
		}
		for _, p.Cle = range cles {
			if len(lot) > 0 {
				p.Texte = lot[p.Cle]
			}
			l = append(l, p)
		}
		if reporter {
			action, ok = "cyber_reporte", "point reporté : il revient ici dans 30 jours"
			if len(cles) > 1 && len(lot) > 0 {
				ok = "points reportés : ils reviennent ici dans 30 jours"
			}
			break
		}
		if action, ok = "cyber_accepte", "point accepté : plus montré ici"; ici {
			ok = "point accepté. Pour le remettre : Cybersécurité, « points acceptés »"
		} else if len(lot) > 1 {
			ok = "points acceptés : plus montrés ici"
		}
	case "remettre":
	default:
		c.retour(q, vers, errors.New("action inconnue"), "")
		return
	}
	brut, err := json.Marshal(l)
	if err == nil {
		err = c.ecrireReglageAudite(ctx, cleCyberAcceptes, string(brut), action, strings.Join(cles, ", "), q)
	}
	c.oublierCompteurCyber()
	c.retour(q, vers, err, ok)
}

func (c *Console) ecrireReglageAudite(ctx context.Context, cle, valeur, action, objet string, q *req) error {
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // sans effet après Commit
	if _, err := tx.ExecContext(ctx, `INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, ?, ?, ?)
		ON CONFLICT(cle) DO UPDATE SET valeur = excluded.valeur, modifie_le = excluded.modifie_le, modifie_par = excluded.modifie_par`,
		cle, valeur, q.t.Unix(), q.qui()); err != nil {
		return err
	}
	if err := Auditer(ctx, tx, q.qui(), action, objet, "", "", q.ip.String(), q.t); err != nil {
		return err
	}
	return tx.Commit()
}

// --- Page d'une adresse (SPEC § 349) ---------------------------------------------

// sshReussie : connexion SSH réussie depuis l'adresse.
type sshReussie struct {
	Machine, Utilisateur string
	Premiere, Derniere   int64
}

type requeteAdresse struct {
	Site, Machine, Methode, Chemin string
	Code                           int
	Le                             int64
}

type donneesAdresse struct {
	V     *vueAdresse // nil : rien demandé
	Texte string
}

type vueAdresse struct {
	B        *rechercheBlocage
	Actif    bool // liste de blocage activée
	P        periodeAdresse
	Periodes []lienFlux
	Locale   bool
	PareFeux []portBloque // pare-feu, port et règle (SPEC § 543)
	Mail     []essaisMail
	Rates    []compteLieu
	Reussies []sshReussie
	Requetes []requeteAdresse
	Attaques []attaqueAdresse // attaques web (SPEC § 488)
	NbWeb    int
	Web      bool // module Trafic web actif
	Logs     string
	Retour   string
	Machine  string       // machine du parc qui porte cette adresse
	Refus    []compteLieu // connexions ratées à mirador (une ligne au plus)
	Rien     bool
	Listes   []string // listes publiques qui la connaissent
	Chrono   string
	CS       *adresseCS // CrowdSec (SPEC § 504) ; nil : pas réglé
}

// compteLieu : un nombre par pare-feu ou par machine.
type compteLieu struct {
	Nom  string
	N    int
	Le   int64  // dernier vu (s)
	Jour string // JJ/MM/AAAA (SSH ratées : comptées par jour)
}

// attaqueAdresse : requêtes d'attaque du même genre, sur la même machine.
type attaqueAdresse struct {
	Machine, Texte string
	N              int
	Le             int64
	Servi          bool // le site a répondu : à regarder
}

const maxAttaquesAdresse = 15

func (c *Console) attaquesAdresse(q *req, ip string, debut time.Time) (l []attaqueAdresse, total int, err error) {
	err = c.parcourirLignes(q.r.Context(), `SELECT machine, type, detail, sum(n), max(derniere) FROM cyber_evenements
		WHERE adresse = ? AND seau >= ? AND type IN ('`+cyber.WebAttaque+`', '`+cyber.WebServi+`') GROUP BY machine, type, detail ORDER BY type DESC, 4 DESC, detail`,
		[]any{ip, debut.Unix()}, func(lire func(...any) error) error {
			var x attaqueAdresse
			var typ, detail string
			if err := lire(&x.Machine, &typ, &detail, &x.N, &x.Le); err != nil {
				return err
			}
			// Une page servie est aussi comptée comme attaque.
			if x.Servi = typ == cyber.WebServi; !x.Servi {
				total += x.N
			}
			if x.Texte = texteChrono(q.l, cyber.Evenement{Type: typ, Detail: detail}); len(l) < maxAttaquesAdresse {
				l = append(l, x)
			}
			return nil
		})
	return l, total, err
}

func (c *Console) pageAdresse(q *req) {
	ctx := q.r.Context()
	texte := strings.TrimSpace(q.r.URL.Query().Get("ip"))
	d := donneesAdresse{Texte: fmt.Sprintf("%.60s", texte)}
	if texte == "" {
		c.rendre(q, "adresse", "Adresse IP", "cyber", d)
		return
	}
	r := c.lireBlocage(ctx)
	l := listeCalculee{}
	if r.Actif {
		var err error
		if l, err = c.listeBlocage(ctx, q.t); err != nil {
			c.journal.Warn("adresse : liste de blocage", "erreur", err)
		}
	}
	v := &vueAdresse{B: c.chercherBlocage(ctx, q, r, l, texte), Actif: r.Actif, P: lirePeriodeAdresse(q, q.r.URL.Query().Get("periode"))}
	d.V = v
	if v.B.Erreur != "" {
		c.rendre(q, "adresse", "Adresse IP", "cyber", d)
		return
	}
	ip := v.B.IP
	v.Retour, v.Periodes = lienAdresse(ip, v.P.Cle), v.P.choix(q, ip)
	v.Logs = "/logs?" + url.Values{"q": {`"` + ip + `"`}, "periode": {"24h"}}.Encode()
	a, _ := netip.ParseAddr(ip)
	v.Locale = flotte.AdresseLocale(a)
	v.Listes, v.Chrono = c.malveillante(ip), lienChrono("", ip)
	noter := func(quoi string, err error) {
		if err != nil {
			c.journal.Warn("adresse : "+quoi, "erreur", err)
		}
	}
	debut := v.P.Debut
	var err error
	// Les totaux du haut sont ceux des tableaux, sur la même période.
	v.B.N, v.B.PareFeux, v.B.SSH = 0, 0, 0
	if f := c.opt.Flux; f != nil {
		if f.Entrants != nil {
			v.PareFeux, v.B.N, err = c.portsAdresse(q, ip, debut)
			noter("flux bloqués", err)
			for i, x := range v.PareFeux {
				if i == 0 || x.PareFeu != v.PareFeux[i-1].PareFeu {
					v.B.PareFeux++
				}
			}
		}
		if f.SSH != nil {
			l, err := f.SSH.ParMachine(ctx, ip, debut)
			noter("SSH ratées", err)
			for _, x := range l {
				v.B.SSH += int(x.N)
				v.Rates = append(v.Rates, compteLieu{Nom: x.Nom, N: int(x.N), Jour: time.Unix(x.Le, 0).UTC().Format("02/01/2006")})
			}
		}
	}
	noter("SSH réussies", c.parcourirLignes(ctx, `SELECT machine, utilisateur, premiere, derniere FROM ssh_adresses WHERE adresse = ? ORDER BY derniere DESC LIMIT 50`,
		[]any{ip}, func(lire func(...any) error) error {
			var x sshReussie
			err := lire(&x.Machine, &x.Utilisateur, &x.Premiere, &x.Derniere)
			v.Reussies = append(v.Reussies, x)
			return err
		}))
	v.Mail, v.B.Mail, err = c.mailAdresse(q, ip, debut)
	noter("messagerie", err)
	depuis := debut
	if v.P.Cle != "hier" {
		depuis = debutAttaques(true, q.t) // comptées par jour : 7 au plus
	}
	v.Refus, _, err = c.refusConsole(ctx, depuis, q.t, ip)
	noter("connexions ratées à Mirador", err)
	v.Attaques, v.NbWeb, err = c.attaquesAdresse(q, ip, debut)
	noter("attaques web", err)
	if v.Web = !c.modulesCaches()["trafic_web"]; v.Web {
		noter("requêtes HTTP", c.parcourirLignes(ctx, `SELECT m.nom, e.t, e.site, e.methode, e.chemin, e.code FROM trafic_web_erreur e
			JOIN machines m ON m.id = e.machine_id WHERE e.client = ? ORDER BY e.t DESC LIMIT 20`,
			[]any{ip}, func(lire func(...any) error) error {
				var x requeteAdresse
				err := lire(&x.Machine, &x.Le, &x.Site, &x.Methode, &x.Chemin, &x.Code)
				x.Le /= 1000
				v.Requetes = append(v.Requetes, x)
				return err
			}))
	}
	ms, err := c.adressesMachines(ctx)
	noter("machines", err)
	for _, m := range ms {
		if m.Prefixe.Contains(a) {
			v.Machine = m.Nom
		}
	}
	v.CS, err = c.crowdsecAdresse(q, ip, v.P)
	noter("CrowdSec", err)
	v.Rien = (v.CS == nil || v.CS.Total == 0 && v.CS.Ban == nil) && len(v.PareFeux)+len(v.Rates)+len(v.Reussies)+len(v.Requetes)+len(v.Refus)+len(v.Attaques)+len(v.Mail) == 0
	c.rendre(q, "adresse", "Adresse IP", "cyber", d)
}

func (c *Console) parcourirLignes(ctx context.Context, sql string, args []any, f func(lire func(...any) error) error) error {
	rows, err := c.db.QueryContext(ctx, sql, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := f(rows.Scan); err != nil {
			return err
		}
	}
	return rows.Err()
}
