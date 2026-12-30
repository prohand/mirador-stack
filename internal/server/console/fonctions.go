// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"errors"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"time"

	"mirador-stack/internal/server/cve"
	"mirador-stack/internal/server/imagesdocker"
	"mirador-stack/internal/server/malveillants"
	"mirador-stack/internal/server/messagerie"
	"mirador-stack/internal/server/pangolin"
	"mirador-stack/internal/server/traficweb"
	"mirador-stack/internal/server/transparence"
)

// Réglages › Fonctions (SPEC § 283, demande du 22/12) : tout ce qui
// s'active ou se coupe, sur une seule page. Avant : modules, failles (CVE),
// pays des adresses et Explorer dans Interface, l'IPAM sur sa page.
//
// La page ne garde rien elle-même : chaque case écrit le réglage déjà
// existant (clés « modules », « interface », « ipam »), avec son audit.
// Page de statut et connexion unique : à remplir avant d'être activées,
// elles s'activent sur leur page ; leur état est montré ici.

// cheminFonctions : adresse de la page.
const cheminFonctions = "/settings/features"

// ligneFonction : une fonction de la page.
type ligneFonction struct {
	Cle, Titre, Aide string
	Champ            string // nom de la case
	Coche            bool
	// Page : la case change un réglage d'une autre page (statut, connexion
	// unique, messagerie, tunnels, SPEC § 416.5). L'état montré part avec le
	// formulaire : seul un vrai clic change quelque chose.
	Page           bool
	Vide           bool   // rien de réglé sur cette page : case grisée
	Code           string // code 2FA : "allumer" ou "toujours" ; vide : aucun
	Dehors         string // ce qui sort du serveur ou devient visible de dehors ; vide : rien
	Etat           pastilleEtat
	Regler, Ouvrir string // liens, vides : aucun
}

// groupeFonctions : un bloc de la page.
type groupeFonctions struct {
	Titre  string
	Lignes []ligneFonction
}

type donneesFonctions struct {
	Groupes []groupeFonctions
	GeoIP   bool
	CVE     bool
	Pays    string // pays des pare-feu (carte des flux bloqués)
	Geo     etatGeoIP
	CVEEtat cve.Etat
	// Malveillants : état de chaque liste (nil : réglage décoché).
	Malveillants []malveillants.EtatSource
}

// pagesFonctions : page à ouvrir et réglages de chaque module.
var pagesFonctions = map[string]struct{ Ouvrir, Regler string }{
	"docker":             {"/containers", ""},
	"bande_passante":     {"/bandwidth", ""},
	"schema":             {"/network-map", ""},
	cleModuleSauvegardes: {"/backups", ""},
	cleModuleEcheances:   {"/inventory", ""},
	cleModuleEnergie:     {cheminEnergie, ""},
	traficweb.CleModule:  {"/web-traffic", "/settings/web-traffic"},
	"olvid":              {"", "/settings/notifications"},
}

// groupesFonctions : toutes les fonctions, avec leur état.
func (c *Console) groupesFonctions(q *req, ri ReglagesInterface, d *donneesFonctions) []groupeFonctions {
	ctx := q.r.Context()
	pages := groupeFonctions{Titre: "Pages et données"}
	dehors := groupeFonctions{Titre: "Vers l'extérieur"}
	for _, m := range casesModules(lireModules(ctx, c.db), false) {
		p := pagesFonctions[m.Cle]
		l := ligneFonction{Cle: m.Cle, Titre: m.Titre, Aide: m.Aide, Champ: "module_" + m.Cle, Coche: m.Coche, Regler: p.Regler}
		if m.Coche {
			l.Ouvrir = p.Ouvrir
		}
		switch m.Cle {
		case "olvid":
			l.Dehors = "envoie les alertes choisies, chiffrées de bout en bout, une fois le canal réglé"
			if c.olvidActive(ctx) {
				l.Etat = pastilleEtat{"canal actif", "ok"}
			}
			dehors.Lignes = append(dehors.Lignes, l)
		default:
			pages.Lignes = append(pages.Lignes, l)
		}
	}
	ipamActif := c.ipamActif(ctx)
	li := ligneFonction{Cle: "ipam", Titre: "IPAM (adresses IP)", Champ: "ipam", Coche: ipamActif, Regler: "/settings/ipam",
		Aide: "page IPAM : sous-réseaux et adresses remplis tout seuls ; éteint, page et menu retirés, les agents n'envoient plus le préfixe ni la MAC de leurs adresses"}
	le := ligneFonction{Cle: "explorer", Titre: "Explorer", Champ: "explorer", Coche: ri.Explorer,
		Aide: "page pour tracer une requête PromQL libre, sans créer de tableau ; administrateurs seulement"}
	if ipamActif {
		li.Ouvrir = "/ipam"
	}
	if ri.Explorer && q.admin() {
		le.Ouvrir = "/explorer"
	}
	pages.Lignes = append(pages.Lignes, li, le)

	lc := ligneFonction{Cle: "cve", Titre: "Failles corrigées par les mises à jour (CVE)", Champ: "cve", Coche: ri.CVE,
		Aide:   "page d'une machine Debian ou Ubuntu, liste des paquets : failles corrigées par chaque mise à jour de sécurité en attente, et leur gravité ; éteint, tout ce qui a été lu est supprimé",
		Dehors: "envoie à api.osv.dev le nom et la version des paquets à mettre à jour, et la distribution ; jamais le nom ni l'adresse d'une machine ; télécharge chez www.cisa.gov la liste publique des failles déjà exploitées"}
	if ri.CVE {
		lc.Regler = "#cve-detail"
		switch {
		case d.CVEEtat.Erreur != "":
			lc.Etat = pastilleEtat{"erreur", "erreur"}
		case d.CVEEtat.Derniere.IsZero():
			lc.Etat = pastilleEtat{"pas encore vérifié", "attention"}
		}
	}
	lg := ligneFonction{Cle: "geoip", Titre: "Pays des adresses (GéoIP)", Champ: "geoip", Coche: ri.GeoIP,
		Aide:   "pays des flux bloqués du pare-feu et des connexions à l'interface, cherché sur le serveur ; éteint, la base est supprimée du disque",
		Dehors: "télécharge une base chaque mois chez download.db-ip.com ; aucune adresse n'est envoyée"}
	if ri.GeoIP {
		lg.Regler = "#geoip-detail"
		switch {
		case d.Geo.Erreur != "":
			lg.Etat = pastilleEtat{"erreur", "erreur"}
		case d.Geo.Fichier.IsZero():
			lg.Etat = pastilleEtat{"pas encore téléchargée", "attention"}
		}
	}
	st := lireStatut(ctx, c.db)
	ls := ligneFonction{Cle: "statut", Titre: "Page de statut", Regler: "/settings/status-page", Champ: "statut", Page: true, Coche: st.Actif, Vide: !st.Actif && !st.remplie(), Code: "allumer",
		Aide:   "page publique à partager : état des applications choisies, sans détail technique",
		Dehors: "visible sans connexion par toute personne qui a le lien"}
	lm := ligneFonction{Cle: "malveillants", Titre: "Adresses malveillantes connues", Champ: "malveillants", Coche: ri.Malveillants,
		Aide: "listes publiques d'adresses qui attaquent : repérées dans la page Cybersécurité, et alerte si une machine en appelle une (flux sortants) ; éteint, les listes sont supprimées du disque",
		Dehors: "télécharge une fois par jour cinq listes chez www.spamhaus.org, feodotracker.abuse.ch, lists.blocklist.de, cinsscore.com et " +
			"rules.emergingthreats.net ; aucune adresse n'est envoyée"}
	if ri.Malveillants {
		lm.Regler = "#malveillants-detail"
		lues := 0
		for _, e := range d.Malveillants {
			if e.N > 0 {
				lues++
			}
			if e.Erreur != "" {
				lm.Etat = pastilleEtat{"erreur", "attention"}
			}
		}
		if lues == 0 && lm.Etat.Texte == "" {
			lm.Etat = pastilleEtat{"pas encore téléchargée", "attention"}
		}
	}
	lt := ligneFonction{Cle: "certificats", Titre: "Certificats à vérifier", Champ: "certificats", Coche: ri.Certificats, Regler: "/domains#certificats",
		Aide:   "prévient si une autorité jamais vue crée un certificat pour un de vos domaines (journaux publics des certificats) ; éteint, tout ce qui a été lu est supprimé",
		Dehors: "envoie une fois par jour à api.certspotter.com le nom de vos domaines"}
	li2 := ligneFonction{Cle: "images", Titre: "Images Docker plus récentes", Champ: "images_docker", Coche: ri.ImagesDocker,
		Aide:   "dit quels conteneurs tournent avec une image dont une version plus récente est publiée sous le même nom ; rien n'est installé ; éteint, tout ce qui a été lu est supprimé",
		Dehors: "demande une fois par jour à chaque registre (Docker Hub, ghcr.io…) la version des images que vous utilisez, sans compte ; les registres privés ne sont pas lus"}
	if ri.Certificats {
		lt.Etat = c.etatCertificats(ctx)
	}
	if ri.ImagesDocker {
		li2.Ouvrir, li2.Etat = "/containers", c.etatImages(ctx)
	}
	dehors.Lignes = append([]ligneFonction{lc, lg, lm, lt, li2}, append(dehors.Lignes, ls)...)
	if q.admin() { // page réservée aux administrateurs
		o := c.lireOIDC(ctx)
		lo := ligneFonction{Cle: "sso", Titre: "Connexion unique", Regler: "/settings/sso", Champ: "sso", Page: true, Coche: o.Actif, Vide: !o.Actif && !o.remplie(), Code: "toujours",
			Aide: "OpenID Connect (Keycloak, Authentik, Entra ID, Google…) : bouton sur la page de connexion", Dehors: "échange avec le fournisseur choisi à chaque connexion"}
		if o.Actif && !o.pret() {
			lo.Etat = pastilleEtat{"incomplète : bouton caché", "attention"}
		}
		dehors.Lignes = append(dehors.Lignes, lo)
		ha, _ := lireDomotique(ctx, c.db)
		dehors.Lignes = append(dehors.Lignes, ligneFonction{Cle: "domotique", Titre: "Domotique (Home Assistant, Gladys)", Regler: cheminDomotique, Champ: "domotique", Page: true,
			Coche: ha.Actif, Vide: ha.Empreinte == "", Code: "allumer",
			Aide: "état de Mirador à lire depuis un autre logiciel : alertes, machines, sondes, sauvegardes", Dehors: "lisible avec le jeton, depuis les adresses autorisées ; rien ne peut être changé par cet accès"})
		if c.opt.Messagerie != nil {
			lb := ligneFonction{Cle: "mail", Titre: "Messagerie (mailcow, Stalwart)", Regler: cheminMailReglages, Champ: "mail", Page: true, Coche: c.opt.Messagerie.Regle(), Vide: c.opt.Messagerie.Regles() == 0,
				Aide: "messages reçus et envoyés, file d'attente, quarantaine, rapports DMARC et adresses bloquées de vos serveurs de messagerie, avec alertes", Dehors: "lit l'API de vos serveurs de messagerie chaque minute ; n'y change rien sans clé d'écriture et code 2FA"}
			if l := c.opt.Messagerie.Liste(); len(l) > 0 {
				lb.Ouvrir = cheminMail
				if slices.ContainsFunc(l, func(s *messagerie.Suivi) bool { return s.Etat().Erreur != "" }) {
					lb.Etat = pastilleEtat{"erreur", "erreur"}
				}
			}
			dehors.Lignes = append(dehors.Lignes, lb)
		}
		if c.opt.Pangolin != nil {
			lt := ligneFonction{Cle: "tunnels", Titre: "Tunnels (Pangolin)", Regler: cheminTunnels, Champ: "tunnels", Page: true, Coche: c.opt.Pangolin.Regle(), Vide: c.opt.Pangolin.Regles() == 0,
				Aide: "état des tunnels vers vos sites, avec une alerte quand l'un est coupé", Dehors: "lit l'API de vos serveurs Pangolin chaque minute ; n'y change rien"}
			if l := c.opt.Pangolin.Etats(); len(l) > 0 {
				lt.Ouvrir = cheminTunnels
				if slices.ContainsFunc(l, func(e pangolin.Etat) bool { return e.Erreur != "" }) {
					lt.Etat = pastilleEtat{"erreur", "erreur"}
				}
			}
			dehors.Lignes = append(dehors.Lignes, lt)
		}
		if s := c.opt.Crowdsec; s != nil {
			lc := ligneFonction{Cle: "crowdsec", Titre: "CrowdSec", Regler: cheminCrowdsec + "?vue=reglages", Champ: "crowdsec", Page: true, Coche: s.Regle(), Vide: !s.Configure(),
				Aide: "alertes et bannissements de votre CrowdSec ; bannir et débannir d'ici", Dehors: "lit l'API de votre CrowdSec chaque minute ; n'y change rien sans code 2FA"}
			if s.Regle() {
				lc.Ouvrir = cheminCrowdsec
				if s.Etat().Erreur != "" {
					lc.Etat = pastilleEtat{"erreur", "erreur"}
				}
			}
			dehors.Lignes = append(dehors.Lignes, lc)
		}
	}
	return []groupeFonctions{pages, dehors}
}

// pageFonctions : GET /settings/features (?ip= : essai d'une adresse GéoIP).
func (c *Console) pageFonctions(q *req) {
	ctx := q.r.Context()
	ri := lireInterface(ctx, c.db)
	d := donneesFonctions{GeoIP: ri.GeoIP, CVE: ri.CVE, Pays: ri.PaysCarte, Geo: c.etatGeoIP(q.r.URL.Query().Get("ip"))}
	d.CVEEtat, _ = cve.LireEtat(ctx, c.db)
	if c.opt.Malveillants != nil && ri.Malveillants {
		d.Malveillants = c.opt.Malveillants.Etats()
	}
	d.Groupes = c.groupesFonctions(q, ri, &d)
	c.rendre(q, "fonctions", "Fonctions", "reglages", d)
}

// etatGeoIP renseigne l'état de la base ; ip : adresse à essayer (lecture
// seule, rien ne sort du serveur).
func (c *Console) etatGeoIP(ip string) etatGeoIP {
	var e etatGeoIP
	if c.opt.GeoIP == nil {
		return e
	}
	e.Fichier, e.EnMemoire, e.Erreur = c.opt.GeoIP.Etat()
	e.Essai, e.Demande = c.opt.GeoIP.Essais()
	e.Taille = c.opt.GeoIP.Taille()
	e.MoisDernier = !e.Fichier.IsZero() && e.Fichier.UTC().Format("2006-01") < c.maintenant().UTC().Format("2006-01")
	s := strings.TrimSpace(ip)
	if s == "" || len(s) > 45 {
		return e
	}
	e.TestIP = s
	switch a, err := netip.ParseAddr(s); {
	case err != nil:
		e.TestErreur = "adresse IP illisible"
	case e.Taille == 0:
		e.TestErreur = "base pas encore téléchargée"
	case a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast():
		e.TestErreur = "adresse privée : pas de pays"
	default:
		if e.TestPays = c.opt.GeoIP.Pays(a); e.TestPays == "" {
			e.TestErreur = "pays inconnu pour cette adresse"
		}
	}
	return e
}

// postFonctions : cases (« fonctions »), pays des pare-feu, et demandes
// « télécharger » et « vérifier maintenant ».
func (c *Console) postFonctions(q *req) {
	f := champs{q}
	r := lireInterface(q.r.Context(), c.db)
	switch f.texte("action") {
	case "fonctions":
		err := c.enregistrerFonctions(q, f)
		c.retour(q, cheminFonctions, err, "fonctions enregistrées")
	case "geoip_pays":
		avant := r
		r.PaysCarte = strings.ToUpper(strings.TrimSpace(f.texte("pays_carte")))
		err := r.valider()
		if err == nil {
			err = c.enregistrerInterface(q.r.Context(), avant, r, q.qui(), q.ip.String(), q.t)
		}
		c.retour(q, cheminFonctions+"#geoip-detail", err, "pays de vos pare-feu enregistré")
	case "geoip":
		// « Télécharger maintenant » : fait par le serveur dans la minute.
		if c.opt.GeoIP != nil && r.GeoIP {
			c.demanderGeoIP()
		}
		c.retour(q, cheminFonctions+"#geoip-detail", nil, "téléchargement de la base GéoIP demandé (dans la minute)")
	case "cve":
		if c.opt.CVEDemander != nil && r.CVE {
			c.opt.CVEDemander()
		}
		c.retour(q, cheminFonctions+"#cve-detail", nil, "vérification des failles demandée (dans la minute)")
	case "malveillants":
		if c.opt.Malveillants != nil && r.Malveillants {
			c.opt.Malveillants.Demander()
		}
		c.retour(q, cheminFonctions+"#malveillants-detail", nil, "téléchargement des listes demandé (dans la minute)")
	default:
		// Une case absente veut dire « décochée » : un envoi incomplet ne
		// doit rien couper.
		http.Error(q.w, q.T("requête invalide"), http.StatusBadRequest)
	}
}

// enregistrerFonctions n'écrit que ce qui change : une ligne d'audit par
// réglage changé. Tout est écrit d'un coup, ou rien (SPEC § 468).
func (c *Console) enregistrerFonctions(q *req, f champs) error {
	ctx := q.r.Context()
	// D'abord celles qui peuvent être refusées (code 2FA, fournisseur muet).
	l, err := c.basculerPages(q, f)
	if err != nil {
		return err
	}
	avant := lireInterface(ctx, c.db)
	r := avant
	r.GeoIP, r.CVE, r.Explorer, r.Malveillants = f.coche("geoip"), f.coche("cve"), f.coche("explorer"), f.coche("malveillants")
	r.Certificats, r.ImagesDocker = f.coche("certificats"), f.coche("images_docker")
	if r != avant {
		x := c.changerInterface(ctx, avant, r, q.qui(), q.ip.String(), q.t)
		afficher := x.suite
		x.suite = func() error { return errors.Join(afficher(), c.suivreFonctions(ctx, avant, r)) }
		l = append(l, x)
	}
	// Comparés une fois rangés : l'ordre des listes ne compte pas.
	if m := modulesDuFormulaire(f); !memesModules(m, lireModules(ctx, c.db)) {
		l = append(l, c.changerModules(ctx, m, q.qui(), q.ip.String(), q.t))
	}
	adresses, err := c.changerIpam(q, f.coche("ipam"))
	if err != nil {
		return err
	}
	return c.appliquer(ctx, append(l, adresses...)...)
}

// basculerPages : cases qui changent le réglage d'une autre page. Mêmes
// règles que là-bas : code 2FA pour publier la page de statut, code neuf pour
// toucher à la connexion unique. Rien n'est écrit ici.
func (c *Console) basculerPages(q *req, f champs) (l []reglageChange, err error) {
	ctx := q.r.Context()
	change := func(cle string) bool { // case absente ou grisée : rien
		vu := f.texte("vu_" + cle)
		return vu != "" && (vu == "1") != f.coche(cle)
	}
	statut, sso, domotique := change("statut"), change("sso"), change("domotique")
	ha, err := lireDomotique(ctx, c.db)
	if err != nil {
		return nil, err
	}
	haApres := ha
	haApres.Actif = f.coche("domotique")
	if domotique && haApres.Actif && ha.Empreinte == "" {
		return nil, errDomotiqueJeton
	}
	st, avant := lireStatut(ctx, c.db), c.lireOIDC(ctx)
	apres := avant
	apres.Actif, st.Actif = f.coche("sso"), f.coche("statut")
	if statut && st.Actif && !st.remplie() {
		return nil, errors.New("page de statut : choisir d'abord les applications à montrer")
	}
	if sso {
		if err := apres.valider(); err != nil {
			return nil, err
		}
		if strings.TrimSpace(f.texte("code")) == "" { // sans JavaScript : pas un essai manqué
			return nil, errors.New("connexion unique : code 2FA demandé, à changer sur sa page")
		}
		if err := c.verifierCodeFrais(q); err != nil {
			return nil, err
		}
	} else if statut && st.Actif || domotique && haApres.Actif {
		if err := c.verifierCode(q); err != nil {
			return nil, err
		}
	}
	if sso {
		x, err := c.changerOIDC(ctx, q, avant, apres)
		if err != nil {
			return nil, err
		}
		l = append(l, x)
	}
	if statut {
		l = append(l, c.changerStatut(ctx, q, st, ""))
	}
	if domotique {
		l = append(l, c.changerDomotique(ctx, q, ha, haApres))
	}
	if c.opt.Messagerie != nil && change("mail") {
		l = append(l, c.changerMail(q, f.coche("mail"))...)
	}
	if c.opt.Pangolin != nil && change("tunnels") {
		l = append(l, c.changerTunnels(q, f.coche("tunnels"))...)
	}
	if c.opt.Crowdsec != nil && change("crowdsec") {
		l = append(l, c.changerCrowdsec(q, f.coche("crowdsec"))...)
	}
	return l, nil
}

func memesModules(a, b ReglagesModules) bool {
	x, y := a.carte(), b.carte()
	for _, m := range modulesAffiches {
		if x[m.Cle] != y[m.Cle] {
			return false
		}
	}
	return true
}

// suivreFonctions : effet immédiat d'une case (réglage déjà enregistré).
// Cochée : premier téléchargement ou première lecture dans la minute ;
// décochée : ce qui a été lu est effacé.
func (c *Console) suivreFonctions(ctx context.Context, avant, r ReglagesInterface) error {
	var errs []error
	if c.opt.GeoIP != nil && r.GeoIP != avant.GeoIP {
		if r.GeoIP {
			c.demanderGeoIP()
		} else {
			c.opt.GeoIP.Supprimer()
		}
	}
	if r.CVE != avant.CVE {
		if !r.CVE {
			errs = append(errs, cve.Effacer(ctx, c.db))
		} else if c.opt.CVEDemander != nil {
			c.opt.CVEDemander()
		}
	}
	if c.opt.Malveillants != nil && r.Malveillants != avant.Malveillants {
		if r.Malveillants {
			c.opt.Malveillants.Demander()
		} else {
			c.opt.Malveillants.Supprimer()
		}
	}
	if r.Certificats != avant.Certificats && c.opt.Certificats != nil {
		if r.Certificats {
			c.opt.Certificats.Demander()
		} else {
			errs = append(errs, transparence.Effacer(ctx, c.db))
		}
	}
	if r.ImagesDocker != avant.ImagesDocker && c.opt.Images != nil {
		if r.ImagesDocker {
			c.opt.Images.Demander()
		} else {
			errs = append(errs, imagesdocker.Effacer(ctx, c.db))
		}
	}
	return errors.Join(errs...)
}

// etatCertificats et etatImages : pastille de la page Fonctions.
func (c *Console) etatCertificats(ctx context.Context) pastilleEtat {
	m, _ := transparence.Lire(ctx, c.db)
	if len(m) == 0 {
		return pastilleEtat{"pas encore vérifié", "attention"}
	}
	for _, x := range m {
		if x.Erreur != "" {
			return pastilleEtat{"erreur", "attention"}
		}
	}
	return pastilleEtat{}
}

func (c *Console) etatImages(ctx context.Context) pastilleEtat {
	m, _ := imagesdocker.Lire(ctx, c.db)
	lues := 0
	for _, x := range m {
		if x.Le > 0 {
			lues++
		}
	}
	if lues == 0 {
		return pastilleEtat{"pas encore vérifié", "attention"}
	}
	return pastilleEtat{}
}

// etatGeoIP : base GéoIP (pays des adresses) et essai d'une adresse.
type etatGeoIP struct {
	Fichier                      time.Time
	EnMemoire                    bool
	Erreur                       string
	MoisDernier                  bool      // celle de ce mois n'est pas encore publiée
	Essai                        time.Time // dernier essai de téléchargement
	Demande                      bool      // téléchargement demandé, pas encore fait
	Taille                       int64     // sur le disque
	TestIP, TestPays, TestErreur string
}
