// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"mirador-stack/internal/heure"
	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/auth"
	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/ipam"
	"mirador-stack/internal/server/modeles"
	"mirador-stack/internal/server/notif"
	"mirador-stack/internal/server/traficweb"
)

// Assistant de premier démarrage et modules affichés (demande du 08/12 :
// application pour tous les environnements, SPEC § 167).
//
// Après la toute première connexion d'un administrateur (2FA créée), une
// page unique propose : langues, fuseau, adresses, équipements utilisés,
// alertes de base, puis la suite (canal de notification, première machine).
// « Passer » garde les valeurs par défaut. L'assistant reste disponible
// ensuite (Réglages › Fonctions).
//
// Modules : un module décoché disparaît des menus et des formulaires
// d'ajout ; rien n'est supprimé, les pages restent joignables par leur
// adresse, et un module déjà en service (ex. Olvid actif, relevé UniFi
// déclaré) reste affiché. Exception : le schéma réseau décoché est
// désactivé pour de bon (page 404, rien de calculé, SPEC § 214.5). Coût : une petite liste en mémoire, relue avec
// les réglages de l'interface (aucune requête de plus par page).

// cleAssistant, cleModules : clés de la table reglages.
const (
	cleAssistant = "assistant"
	cleModules   = "modules"
)

// moduleAffiche : un module que l'on peut masquer.
type moduleAffiche struct {
	Cle, Titre, Aide string
	Defaut           bool // coché par défaut dans l'assistant (base neuve)
	// AActiver : module décoché tant qu'on ne l'a pas coché, même après une
	// mise à jour (trafic web, SPEC § 219.8) : rangé dans « actifs ».
	AActiver bool
}

// modulesAffiches : liste fermée (les clés servent dans les gabarits).
// SNMP, UniFi et Leazone n'y sont plus (SPEC § 452) : la case ne cachait qu'un
// bloc vide de la page du collecteur et n'arrêtait aucun relevé.
var modulesAffiches = []moduleAffiche{
	{Cle: "docker", Titre: "Docker", Aide: "page Conteneurs, état des conteneurs des machines", Defaut: true},
	{Cle: "bande_passante", Titre: "Bande passante et NetFlow", Aide: "page Bande passante, réception NetFlow par un collecteur"},
	{Cle: "schema", Titre: "Schéma réseau", Aide: "page Schéma réseau : sous-réseaux, hôtes, VM et conteneurs dessinés tout seuls ; éteint, la page est coupée et rien n'est calculé", Defaut: true},
	{Cle: cleModuleSauvegardes, Titre: "Sauvegardes", Aide: "page Sauvegardes : toutes les sauvegardes, quelle que soit la source, et les machines qui n'en ont pas ; éteint, la page et son compteur sont coupés et les agents Windows ne lisent plus les journaux de Windows Server Backup et de Veeam", Defaut: true},
	{Cle: cleModuleEcheances, Titre: "Garantie et fin de support", Aide: "fiche de chaque machine et Inventaire : fin de support du système et fin de garantie, rappelées avant la date ; éteint, rien n'est cherché ni montré, les dates saisies sont gardées", Defaut: true},
	{Cle: cleModuleEnergie, Titre: "Consommation électrique", Aide: "page Consommation : watts, kWh et coût des onduleurs et des serveurs ; éteint, la page est coupée et rien n'est calculé, les réglages saisis sont gardés", Defaut: true},
	{Cle: "olvid", Titre: "Olvid", Aide: "messagerie chiffrée pour les notifications"},
	{Cle: traficweb.CleModule, Titre: "Trafic web", Aide: "page Trafic web : requêtes, erreurs et temps de réponse de nginx, Traefik, Caddy, Apache, HAProxy et Nginx Proxy Manager ; éteint, les agents ne lisent aucun journal d'accès", AActiver: true},
}

// cleModuleSauvegardes : module « Sauvegardes » (SPEC § 236.9), coché
// d'office (la page ne fait que relire des données déjà là).
const cleModuleSauvegardes = flotte.CleModuleSauvegardes

// ReglagesModules : modules masqués (clé « modules »). Une liste de ce qui
// est masqué (et non de ce qui est affiché) : un module ajouté par une
// version future apparaît d'office.
type ReglagesModules struct {
	Caches []string `json:"caches"`
	// Actifs : modules « à activer » cochés (les autres restent masqués).
	Actifs []string `json:"actifs,omitempty"`
}

// moduleAActiver : module de la liste fermée qui démarre décoché.
func moduleAActiver(cle string) bool {
	return slices.ContainsFunc(modulesAffiches, func(m moduleAffiche) bool { return m.Cle == cle && m.AActiver })
}

// cleModuleConnue : clé de la liste fermée.
func cleModuleConnue(cle string) bool {
	return slices.ContainsFunc(modulesAffiches, func(m moduleAffiche) bool { return m.Cle == cle })
}

func lireModules(ctx context.Context, db *sql.DB) ReglagesModules {
	var r ReglagesModules
	if _, err := lireJSONReglage(ctx, db, cleModules, &r); err != nil {
		return ReglagesModules{}
	}
	r.Caches = slices.DeleteFunc(r.Caches, func(c string) bool { return !cleModuleConnue(c) })
	r.Actifs = slices.DeleteFunc(r.Actifs, func(c string) bool { return !moduleAActiver(c) })
	return r
}

// carte : modules masqués, pour la page.
func (r ReglagesModules) carte() map[string]bool {
	m := make(map[string]bool, len(r.Caches)+1)
	for _, c := range r.Caches {
		m[c] = true
	}
	// Module « à activer » : masqué sauf s'il est dans « actifs ».
	for _, md := range modulesAffiches {
		if md.AActiver {
			m[md.Cle] = !slices.Contains(r.Actifs, md.Cle)
		}
	}
	return m
}

// Module : le module est affiché (gabarits : {{if $.Module "docker"}}).
func (p Page) Module(cle string) bool { return !p.Caches[cle] }

// modulesCaches : liste gardée en mémoire (relue avec l'interface).
func (c *Console) modulesCaches() map[string]bool {
	if m := c.modulesCourant.Load(); m != nil {
		return *m
	}
	// Pas encore lue : modules « à activer » masqués.
	return ReglagesModules{}.carte()
}

// appliquerModules : relecture (démarrage, boucle de la console,
// enregistrement).
func (c *Console) appliquerModules(ctx context.Context) {
	if lu, err := lireJSONReglage(ctx, c.db, cleModules, &ReglagesModules{}); err != nil && !lu && c.modulesCourant.Load() != nil {
		return // base occupée : ceux d'avant restent, relus au prochain passage
	}
	m := lireModules(ctx, c.db).carte()
	c.modulesCourant.Store(&m)
}

// ecrireModules : enregistre la liste (audit), puis l'applique.
func (c *Console) ecrireModules(ctx context.Context, r ReglagesModules, qui, adresse string, t time.Time) error {
	return c.appliquer(ctx, c.changerModules(ctx, r, qui, adresse, t))
}

func (c *Console) changerModules(ctx context.Context, r ReglagesModules, qui, adresse string, t time.Time) reglageChange {
	avant := lireModules(ctx, c.db)
	slices.Sort(r.Caches)
	r.Caches = slices.Compact(r.Caches)
	if r.Caches == nil {
		r.Caches = []string{}
	}
	r.Caches = slices.DeleteFunc(r.Caches, moduleAActiver)
	slices.Sort(r.Actifs)
	r.Actifs = slices.Compact(slices.DeleteFunc(r.Actifs, func(c string) bool { return !moduleAActiver(c) }))
	b, _ := json.Marshal(r)
	a, _ := json.Marshal(avant)
	ecrire := func(tx *sql.Tx) error {
		return errors.Join(ecrireReglage(ctx, tx, cleModules, string(b), qui, t),
			Auditer(ctx, tx, qui, "reglages_modules", cleModules, string(a), string(b), adresse, t))
	}
	return reglageChange{ecrire, func() error {
		c.appliquerModules(ctx)
		// Schéma réseau activé ou coupé : les collecteurs relisent leur
		// configuration (relevé de la topologie, SPEC § 214.5).
		// Trafic web coché ou décoché : les agents commencent ou arrêtent de
		// lire les journaux d'accès (SPEC § 219.8).
		// Sauvegardes coché ou décoché : les agents Windows lisent ou non les
		// journaux de Windows Server Backup et de Veeam (SPEC § 236.9).
		if slices.Contains(avant.Caches, "schema") != slices.Contains(r.Caches, "schema") ||
			slices.Contains(avant.Actifs, traficweb.CleModule) != slices.Contains(r.Actifs, traficweb.CleModule) ||
			slices.Contains(avant.Caches, cleModuleSauvegardes) != slices.Contains(r.Caches, cleModuleSauvegardes) {
			flotte.SignalerConfig()
		}
		return nil
	}}
}

// modulesDuFormulaire : cases « module_<clé> » cochées = affichés.
func modulesDuFormulaire(f champs) ReglagesModules {
	r := ReglagesModules{Caches: []string{}}
	for _, m := range modulesAffiches {
		switch coche := f.coche("module_" + m.Cle); {
		case m.AActiver && coche:
			r.Actifs = append(r.Actifs, m.Cle)
		case !m.AActiver && !coche:
			r.Caches = append(r.Caches, m.Cle)
		}
	}
	return r
}

// assistantFait : l'assistant a été vu (enregistré ou passé).
func assistantFait(ctx context.Context, db *sql.DB) bool {
	var r struct {
		Fait bool `json:"fait"`
	}
	ok, err := lireJSONReglage(ctx, db, cleAssistant, &r)
	// Base illisible : on ne bloque personne sur l'assistant.
	return err != nil || (ok && r.Fait)
}

func marquerAssistantFait(ctx context.Context, db *sql.DB, qui string, t time.Time) error {
	return ecrireReglage(ctx, db, cleAssistant, `{"fait":true}`, qui, t)
}

// --- Page --------------------------------------------------------------------------

// caseModule : case de la page (assistant ou Réglages › Interface).
type caseModule struct {
	moduleAffiche
	Coche bool
}

type donneesAssistant struct {
	Langue, LangueMessages, Fuseau string
	Fuseaux                        []string
	Lien, Ingestion                string
	Modules                        []caseModule
	Ipam                           bool
	ModelesAuto                    bool
	Fait                           bool // déjà fait : relancé depuis les réglages
}

// casesModules : cases cochées d'après les réglages (ou les défauts de
// l'assistant pour une base neuve).
func casesModules(r ReglagesModules, neuf bool) []caseModule {
	caches := r.carte()
	out := make([]caseModule, 0, len(modulesAffiches))
	for _, m := range modulesAffiches {
		coche := !caches[m.Cle]
		if neuf {
			coche = m.Defaut
		}
		out = append(out, caseModule{moduleAffiche: m, Coche: coche})
	}
	return out
}

func (c *Console) pageAssistant(q *req) {
	ctx := q.r.Context()
	ri := lireInterface(ctx, c.db)
	fait := assistantFait(ctx, c.db)
	dejaModules, _ := lireJSONReglage(ctx, c.db, cleModules, &ReglagesModules{})
	d := donneesAssistant{Langue: string(q.l), LangueMessages: ri.LangueMessages, Fuseau: ri.Fuseau,
		Ingestion: ri.Ingestion, Fait: fait, ModelesAuto: !fait || modeles.LireAuto(ctx, c.db),
		Modules: casesModules(lireModules(ctx, c.db), !fait && !dejaModules)}
	if !fait && d.LangueMessages == "" {
		d.LangueMessages = d.Langue // base neuve : messages dans la langue de l'administrateur
	}
	if rn, err := notif.LireReglages(ctx, c.db); err == nil {
		d.Lien = rn.Lien
	}
	if ri, err := ipam.Lire(ctx, c.db); err == nil {
		d.Ipam = ri.Actif
	}
	d.Fuseaux = slices.Clone(heure.Fuseaux)
	if !slices.Contains(d.Fuseaux, d.Fuseau) {
		d.Fuseaux = append([]string{d.Fuseau}, d.Fuseaux...)
	}
	c.rendre(q, "assistant", "Premiers pas", "reglages", d)
}

// postAssistant : « Passer » (rien d'autre que « fait ») ou « Enregistrer ».
func (c *Console) postAssistant(q *req) {
	ctx := q.r.Context()
	f := champs{q}
	if f.texte("action") == "passer" {
		if err := marquerAssistantFait(ctx, c.db, q.qui(), q.t); err != nil {
			c.retour(q, "/setup", err, "")
			return
		}
		c.retour(q, "/", nil, "valeurs par défaut gardées ; tout se règle ensuite dans Réglages")
		return
	}
	if err := c.enregistrerAssistant(q, f); err != nil {
		c.retour(q, "/setup", err, "")
		return
	}
	vers := "/"
	switch f.texte("suite") {
	case "notifications":
		vers = "/settings/notifications"
	case "machine":
		vers = "/machines/add"
	}
	c.retour(q, vers, nil, "premiers réglages enregistrés")
}

// enregistrerAssistant : chaque partie passe par le même chemin que sa page
// de réglages (validation, audit).
func (c *Console) enregistrerAssistant(q *req, f champs) error {
	ctx := q.r.Context()
	// 1. Langue du compte (« » : celle du navigateur).
	if l := f.texte("langue"); l != q.u.Langue {
		if l != "" && !i18n.Valide(l) {
			return errors.New("langue : fr ou en")
		}
		if err := auth.DefinirLangue(ctx, c.db, q.u.ID, l); err != nil {
			return err
		}
		c.oublierComptes()
		poserCookieLangue(q.w, l)
	}
	// 2. Interface : fuseau, langue des messages, adresse d'ingestion.
	avant, _, err := lireInterfaceSur(ctx, c.db)
	if err != nil {
		return err
	}
	r := avant
	r.Fuseau = f.texte("fuseau")
	r.LangueMessages = f.texte("langue_messages")
	if r.LangueMessages == "fr" {
		r.LangueMessages = "" // « » = français, comme Réglages › Interface
	}
	ing, err := normaliserIngestion(f.texte("ingestion"))
	if err != nil {
		return err
	}
	lien := sansBarre(f.texte("lien"))
	rn, errN := notif.LireReglages(ctx, c.db)
	if errN != nil {
		return errN
	}
	// Connexion unique active sur cette adresse : son code frais et l'adresse
	// de retour à déclarer sont sur la page Interface (SPEC § 452).
	if o := c.lireOIDC(ctx); lien != sansBarre(rn.Lien) && o.Actif && o.suitLien(rn.Lien) {
		return errors.New("adresse de l'interface utilisée par la connexion unique : la changer dans Réglages › Interface")
	}
	// Adresses reprises dans les commandes (root) et les messages, et
	// application automatique des alertes (Machines › Modèles demande aussi le
	// code ; revue du 09/12, F1 : l'assistant peut être rejoué) : code 2FA ou
	// mode administration (ouvert juste après la connexion). Vérifié avant
	// toute écriture.
	auto := f.coche("modeles_auto")
	if ing != r.Ingestion || lien != rn.Lien || auto != modeles.LireAuto(ctx, c.db) {
		if err := c.verifierCode(q); err != nil {
			return err
		}
	}
	r.Ingestion = ing
	if err := r.valider(); err != nil {
		return err
	}
	if err := c.enregistrerInterface(ctx, avant, r, q.qui(), q.ip.String(), q.t); err != nil {
		return err
	}
	if lienAvant := rn.Lien; lien != lienAvant {
		if err := c.ecrireLien(q, lien); err != nil {
			return err
		}
		if _, err := c.suivreLien(q, lienAvant, lien); err != nil { // inactive : rien à déclarer
			return err
		}
	}
	if err := c.alignerFuseauMessages(ctx, r.Fuseau, r.LangueMessages, q.qui(), q.t); err != nil {
		return err
	}
	// 3. Modules affichés.
	if err := c.ecrireModules(ctx, modulesDuFormulaire(f), q.qui(), q.ip.String(), q.t); err != nil {
		return err
	}
	// 4. Adresses IP (IPAM) : même réglage que Réglages › IPAM.
	if err := c.activerIpam(q, f.coche("ipam")); err != nil {
		return err
	}
	// 5. Alertes de base : modèles détectés appliqués automatiquement
	// (Linux, Docker, certificats…), comme Machines › Modèles.
	if auto != modeles.LireAuto(ctx, c.db) {
		if err := modeles.DefinirAuto(ctx, c.db, auto, q.qui(), q.t); err != nil {
			return err
		}
	}
	return marquerAssistantFait(ctx, c.db, q.qui(), q.t)
}

// activerIpam : active ou coupe les adresses IP (rien d'autre ne change).
func (c *Console) activerIpam(q *req, actif bool) error {
	l, err := c.changerIpam(q, actif)
	if err != nil {
		return err
	}
	return c.appliquer(q.r.Context(), l...)
}

// changerIpam : rien si l'IPAM est déjà dans cet état.
func (c *Console) changerIpam(q *req, actif bool) ([]reglageChange, error) {
	ctx := q.r.Context()
	avant, err := ipam.Lire(ctx, c.db)
	if err != nil || avant.Actif == actif {
		return nil, err
	}
	r := avant
	r.Actif = actif
	b, _ := json.Marshal(r)
	a, _ := json.Marshal(avant)
	return []reglageChange{{
		ecrire: func(tx *sql.Tx) error {
			return errors.Join(ecrireReglage(ctx, tx, ipam.Cle, string(b), q.qui(), q.t),
				Auditer(ctx, tx, q.qui(), "reglages_ipam", ipam.Cle, string(a), string(b), q.ip.String(), q.t))
		},
		suite: func() error {
			c.retenirIpam(actif)
			flotte.SignalerConfig() // les agents envoient (ou non) préfixes et MAC
			return nil
		}}}, nil
}

// apresConnexion : page après la connexion d'un administrateur, tant que
// l'assistant n'a été ni enregistré ni passé.
func (c *Console) apresConnexion(ctx context.Context, u auth.Utilisateur) string {
	if u.Role == auth.RoleAdmin && !assistantFait(ctx, c.db) {
		return "/setup"
	}
	return "/"
}
