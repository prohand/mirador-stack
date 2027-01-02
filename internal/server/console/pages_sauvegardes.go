// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"mirador-stack/internal/agent/config"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/sauvegarde"
	"mirador-stack/internal/server/taches"
)

// Page « Sauvegardes » (SPEC § 236, demande du 17/12) : toutes les
// sauvegardes, quel que soit l'outil, au même endroit.
//
// C'est une vue : elle relit ce que mirador sait déjà, sans rien copier.
//   - tâches suivies qui sont des sauvegardes (taches.EstSauvegarde) :
//     Proxmox VE et Backup Server, timers et conteneurs reconnus par leur
//     nom (restic, borg…), signaux curl, journal Windows ;
//   - contrôles de fichiers et de dossiers du modèle « Sauvegarde » ;
//   - sauvegardes détectées mais pas encore suivies (proposées) ;
//   - couverture : VM Proxmox sans travail de sauvegarde, machines sans
//     aucune sauvegarde connue ;
//   - stockage : datastores Proxmox Backup Server ;
//   - sauvegarde du serveur mirador lui-même.
// Les réglages d'une tâche restent ceux de « Tâches planifiées » (même
// formulaire). mirador ne lance ni ne restaure rien sur les machines.
//
// Coût à l'ouverture : celui de la page Tâches (requêtes instantanées des
// séries mirador_tache_*, historique en base), plus trois requêtes
// instantanées (contrôles de fichiers, datastores PBS, leur pente sur un
// jour) et la liste des machines.

// Catégories d'une ligne (tuiles, tri, résumé par site).
const (
	sauvOK        = "ok"
	sauvEchec     = "echec"
	sauvRetard    = "retard"
	sauvAttention = "attention" // durée ou taille inhabituelle
	sauvInconnu   = "inconnu"   // jamais vue
)

// rangSauv : ordre d'affichage (problèmes d'abord).
var rangSauv = map[string]int{sauvEchec: 0, sauvRetard: 1, sauvAttention: 2, sauvInconnu: 3, sauvOK: 4}

// ligneSauv : une sauvegarde de la liste (tâche suivie ou fichier contrôlé).
type ligneSauv struct {
	Nom, Sous      string // nom affiché ; destination, chemin…
	Machine, Site  string
	Outil          string // « restic », « Proxmox VE », « Fichier »…
	Fin            time.Time
	Detail         string // « durée 12 min · 1 204 fichiers »
	Taille         string
	ProchaineTexte string
	EtatClasse     string // classe de la pastille : ok, erreur, attention, inconnu
	EtatTexte      string
	Anomalies      []taches.Anomalie
	Frise          []caseFriseTache
	Categorie      string
	Classe         string      // trait de la ligne : echec, ok
	Tache          *ligneTache // tâche suivie : réglages, « Voir l'erreur »
}

// groupeSauv : lignes d'un site.
type groupeSauv struct {
	Site       string
	Lignes     []ligneSauv
	NbProbleme int
}

// resumeSiteSauv : une pastille du résumé par site.
type resumeSiteSauv struct {
	Site                         string
	Nb, NbEchec, NbRetard, NbAtt int
	Classe                       string // er, at, ok (puces-tache)
	Lien                         string // la page filtrée sur ce site
	Actif                        bool
}

// stockageSauv : un datastore Proxmox Backup Server.
type stockageSauv struct {
	Machine, Nom    string
	Outil           string // « Proxmox Backup Server », « Veeam Backup & Replication »…
	Utilise, Total  string
	Pct             int
	Classe          string
	PleinDans       string // « environ 140 jours » ; vide : ne se remplit pas
	PleinBientot    bool   // moins de 30 jours
	S3              bool   // stockage S3 : place du cache local, sans prévision (retour du 17/12)
	GroupesEnRetard int
	// Dernière vérification et dernier nettoyage (garbage collection) du
	// datastore, lus dans les tâches PBS (retour du 17/12) ; nil : aucun.
	Verif, GC *entretienSauv
}

// entretienSauv : dernière tâche d'entretien d'un datastore.
// Absent : aucune tâche de ce genre vue, alors que le serveur PBS en a pour
// d'autres datastores (assistant root en place) ; Ancien : dernière tâche
// plus vieille que le seuil du genre (SPEC § 238).
type entretienSauv struct {
	Fin    time.Time
	OK     bool
	Absent bool
	Ancien bool
}

// Seuils d'un entretien trop ancien (SPEC § 238). Vérification : souvent
// chaque semaine, et PBS revérifie au bout de 30 jours (« outdated-after ») ;
// au-delà de 35 jours, aucune n'a tourné depuis plus d'un mois. Nettoyage :
// chaque jour en général, chaque semaine au plus lent.
const (
	verifAncienne = 35 * 24 * time.Hour
	gcAncien      = 8 * 24 * time.Hour
)

// Probleme : l'entretien demande un coup d'œil (échec, absent, ancien).
func (e *entretienSauv) Probleme() bool { return e != nil && (!e.OK || e.Absent || e.Ancien) }

// proposeeSauv : sauvegarde détectée sur une machine, pas encore suivie.
type proposeeSauv struct {
	tacheDetectee
	Outil string
}

// machineSansSauv : machine avec agent sans aucune sauvegarde connue.
type machineSansSauv struct{ Nom, Site, Motif string }

// machineManuelle : machine sauvegardée à la main (SPEC § 238 : export de
// la configuration d'OPNsense, d'un NAS…), avec un rappel tous les N jours.
type machineManuelle struct {
	Nom, Site, Quoi string
	Jours           int
	Derniere        time.Time // zéro : jamais notée
	Echeance        time.Time // zéro : à faire dès maintenant
	ARefaire        bool
}

// proposeeIgnoree : sauvegarde détectée que l'utilisateur ne veut pas voir.
type proposeeIgnoree struct{ Cle, Nom, Machine string }

// Affiche : nom à montrer (SPEC § 421) ; la source est dans la clé.
func (p proposeeIgnoree) Affiche() string {
	if strings.HasPrefix(p.Cle, p.Machine+"|pbs|") {
		return taches.NomLisible("pbs", p.Nom)
	}
	return p.Nom
}

type vueSauvegardes struct {
	Chrono                               chronoSauv  // onglet Chronologie (SPEC § 417)
	Desactive                            bool        // module Sauvegardes décoché (SPEC § 236.9)
	Lignes                               []ligneSauv // après filtres
	NbSuivies, NbReussies24              int
	NbEchec, NbRetard, NbAttention, NbOK int
	NbSans                               int // VM et machines sans sauvegarde
	Serveur                              ligneSante
	// Tuile « Serveur mirador » : âge de la dernière copie réussie (« il y
	// a 36 s ») et mots fixes, traduits un par un (un texte composé
	// « … il y a 36 s · chaque jour » restait à moitié en français).
	ServeurQuand string
	ServeurNote  []string
	Sites        []resumeSiteSauv
	Groupes      []groupeSauv
	Proposees    []proposeeSauv
	// SPEC § 238 : détectées masquées (VM ou CT supprimé, ou « Ignorer »).
	NbSupprimees int
	Ignorees     []proposeeIgnoree
	// Sauvegardes faites à la main (SPEC § 238).
	Manuelles           []machineManuelle
	NbManuellesARefaire int
	// Essais de restauration (SPEC § 279).
	Essais         []ligneEssai
	NbEssaisAFaire int
	SansEssai      []sansEssai
	Aujourdhui     string // AAAA-MM-JJ, date proposée
	SansSauvegarde []vmSansSauvegarde
	Exclus         []alertes.InviteExclu
	// Couverture des machines (SPEC § 236, partie 4).
	Couverture      bool
	MachinesSans    []machineSansSauv
	MachinesExclues []machineSansSauv
	Stockages       []stockageSauv
	// Dernière copie par VM ou machine (SPEC § 236.10), après recherche.
	Copies        []copieVM
	NbCopiesVM    int  // avant recherche et limite
	NbCopiesPb    int  // lignes hors OK (avant recherche)
	CopiesTronque bool // plus de maxCopiesVue lignes
	HorsSite      vueHorsSite
	// Rapport de la semaine (SPEC § 236.10) : jour, heure, marche/arrêt.
	Rapport          ReglageResume
	Jours            []string
	Probleme         bool
	Q, Site          string
	ChoixSites       []string
	Mots, MotsDefaut string
	Base             string
	Ajout            bool
	Nouveau          *nouveauPing
	Machines         []string
	// Liens des onglets (filtres gardés).
	LienToutes, LienProbleme, LienTousSites string
	NbProbleme                              int // lignes hors OK (onglet)
	// Page simplifiée (SPEC § 263) : 4 tuiles et des onglets.
	NbTotal                    int // lignes avant filtres (tuile « À jour »)
	DetailRegarder, DetailSans string
	Onglets                    ongletsSauv
	// Relevés des tâches illisibles : dit dans le rapport de la semaine.
	relevesIllisibles bool
}

// --- Réglage de la couverture -------------------------------------------------

// cleCouverture : réglage { "actif": bool, "exclus": { machine: motif } }.
const cleCouverture = "sauvegardes_couverture"

type reglageCouverture struct {
	Actif  bool              `json:"actif"`
	Exclus map[string]string `json:"exclus,omitempty"`
	// SPEC § 238 : sauvegardes détectées ignorées (clé machine|source|nom
	// → nom affiché) et machines sauvegardées à la main.
	Ignorees  map[string]proposeeIgnoree `json:"ignorees,omitempty"`
	Manuelles map[string]sauvManuelle    `json:"manuelles,omitempty"`
	// Essais de restauration (SPEC § 279), clé « machine|quoi ».
	Essais map[string]essaiPrevu `json:"essais,omitempty"`
	// Endroits dits « ailleurs » ou « sur place » (SPEC § 497).
	Lieux map[string]string `json:"lieux,omitempty"`
}

// sauvManuelle : ce qui est sauvegardé à la main, le rappel, la dernière
// fois notée (« Sauvegardé aujourd'hui »).
type sauvManuelle struct {
	Quoi     string `json:"quoi,omitempty"`
	Jours    int    `json:"jours"`
	Derniere int64  `json:"derniere,omitempty"` // unix ; 0 : jamais notée
}

// Bornes des réglages manuels (SPEC § 238).
const (
	maxReglagesCouverture = 5000
	joursManuelleDefaut   = 90
)

// lireCouverture : active par défaut (simple information, sans alerte).
func (c *Console) lireCouverture(ctx context.Context) reglageCouverture {
	r, _ := c.lireCouvertureSur(ctx)
	return r
}

// lireCouvertureSur : à utiliser avant d'écrire (voir reglage_sur.go).
func (c *Console) lireCouvertureSur(ctx context.Context) (reglageCouverture, error) {
	r := reglageCouverture{Actif: true}
	err := lireReglageSur(ctx, c.db, cleCouverture, &r)
	if r.Exclus == nil {
		r.Exclus = map[string]string{}
	}
	if r.Ignorees == nil {
		r.Ignorees = map[string]proposeeIgnoree{}
	}
	if r.Manuelles == nil {
		r.Manuelles = map[string]sauvManuelle{}
	}
	if r.Essais == nil {
		r.Essais = map[string]essaiPrevu{}
	}
	if r.Lieux == nil {
		r.Lieux = map[string]string{}
	}
	return r, err
}

func (c *Console) ecrireCouverture(ctx context.Context, r reglageCouverture, qui string, t time.Time) error {
	if len(r.Exclus) > maxReglagesCouverture || len(r.Ignorees) > maxReglagesCouverture || len(r.Manuelles) > maxReglagesCouverture ||
		len(r.Lieux) > maxReglagesCouverture {
		return errors.New("trop de machines ou de sauvegardes réglées")
	}
	b, _ := json.Marshal(r)
	_, err := c.db.ExecContext(ctx, `INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, ?, ?, ?)
		ON CONFLICT(cle) DO UPDATE SET valeur = excluded.valeur, modifie_le = excluded.modifie_le, modifie_par = excluded.modifie_par`,
		cleCouverture, string(b), t.Unix(), qui)
	return err
}

// --- Calcul ------------------------------------------------------------------

// categorieSauv : catégorie d'une tâche suivie.
func categorieSauv(l ligneTache, maintenant time.Time) string {
	switch {
	case !l.Etat.Echeance.IsZero() && maintenant.After(l.Etat.Echeance):
		return sauvRetard
	case l.T.Releve.Fin.IsZero():
		return sauvInconnu
	case l.T.Releve.Code != 0:
		return sauvEchec
	case len(l.Etat.Anomalies) > 0:
		return sauvAttention
	}
	return sauvOK
}

// outilTache : outil affiché d'une tâche (reconnu, sinon la source).
func outilTache(l i18n.Langue, t taches.Tache, mots []string) string {
	if o, ok := taches.Reconnue(t.Source, t.Nom, mots); ok && o != "" {
		return o
	}
	if t.Libelle != "" {
		if o, ok := taches.OutilDe(t.Libelle, mots); ok && o != "" {
			return o
		}
	}
	return i18n.T(l, textesSources[t.Source])
}

// ligneDeTache : ligne de la page pour une tâche suivie.
func ligneDeTache(q *req, l ligneTache, site string, mots []string) ligneSauv {
	x := ligneSauv{Nom: l.T.Affiche(), Machine: l.T.Machine, Site: site, Outil: outilTache(q.l, l.T, mots), Fin: l.Fin,
		ProchaineTexte: l.ProchaineTexte, EtatClasse: l.Etat.Classe, EtatTexte: l.Etat.Texte, Anomalies: l.Etat.Anomalies,
		Categorie: categorieSauv(l, q.t), Classe: l.Classe}
	lt := l
	x.Tache = &lt
	if len(l.Frise) > 10 {
		x.Frise = l.Frise[len(l.Frise)-10:]
	} else {
		x.Frise = l.Frise
	}
	r := l.T.Releve
	var sous []string
	if r.Stockage != "" {
		sous = append(sous, q.T("vers")+" "+r.Stockage)
	}
	if n := len(r.VMs); n > 0 {
		sous = append(sous, strconv.Itoa(n)+" VM/CT")
	}
	x.Sous = strings.Join(sous, " · ")
	var det []string
	if l.Duree != "" {
		det = append(det, q.Tf("durée %s", l.Duree))
	}
	if r.AvecFich {
		det = append(det, q.Tf("%s fichiers", nombreLisible(int(min(r.Fichiers, math.MaxInt32)))))
	}
	x.Detail = strings.Join(det, " · ")
	if o, ok := r.Taille(); ok {
		x.Taille = q.V(tailleGrande(o))
	}
	return x
}

// fichiersSauv : contrôles de fichiers et de dossiers du modèle
// « Sauvegarde » (lus par l'agent toutes les 15 min). État : les alertes
// en cours sur ce fichier (SauvegardeAncienne, SauvegardeTropPetite…).
func (c *Console) fichiersSauv(ctx context.Context, q *req, sites map[string]string) []ligneSauv {
	ech, err := c.instantParc(ctx, `{__name__=~"mirador_check_(ok|fichier_age_secondes|fichier_taille_octets|dossier_taille_octets|dossier_fichiers)", modele="sauvegarde"}`, q.t)
	if err != nil || len(ech) == 0 {
		return nil
	}
	type cle struct{ machine, typ, cible string }
	type val struct {
		ok, vu       bool
		age, taille  float64
		avecAge      bool
		avecTaille   bool
		fichiers     float64
		avecFichiers bool
	}
	vals := map[cle]*val{}
	for _, e := range ech {
		k := cle{e.Etiquettes.Get("instance"), e.Etiquettes.Get("type"), e.Etiquettes.Get("cible")}
		if k.machine == "" || k.cible == "" || math.IsNaN(e.Valeur) {
			continue
		}
		v := vals[k]
		if v == nil {
			if len(vals) >= 1000 {
				continue
			}
			v = &val{}
			vals[k] = v
		}
		switch e.Etiquettes.Get("__name__") {
		case "mirador_check_ok":
			v.ok, v.vu = e.Valeur == 1, true
		case "mirador_check_fichier_age_secondes":
			v.age, v.avecAge = e.Valeur, true
		case "mirador_check_fichier_taille_octets", "mirador_check_dossier_taille_octets":
			v.taille, v.avecTaille = e.Valeur, true
		case "mirador_check_dossier_fichiers":
			v.fichiers, v.avecFichiers = e.Valeur, true
		}
	}
	// Alertes en cours sur ces fichiers.
	alertesDe := map[cle]string{}
	graves := map[cle]bool{}
	if c.opt.Alertes != nil {
		for _, a := range c.opt.Alertes.EnCours() {
			if a.Etiquettes.Get("modele") != "sauvegarde" {
				continue
			}
			k := cle{a.Etiquettes.Get("instance"), a.Etiquettes.Get("type"), a.Etiquettes.Get("cible")}
			if k.typ == "" { // règle sans l'étiquette type : fichier ou dossier
				for _, t := range []string{"fichier", "dossier"} {
					if vals[cle{k.machine, t, k.cible}] != nil {
						k.typ = t
					}
				}
			}
			if _, deja := alertesDe[k]; !deja {
				alertesDe[k] = q.T(libelleRegle(a.Regle))
			}
			if a.Gravite == "critical" {
				graves[k] = true
			}
		}
	}
	var out []ligneSauv
	for k, v := range vals {
		x := ligneSauv{Nom: k.cible, Machine: k.machine, Site: sites[k.machine], Outil: q.T("Fichier"),
			Categorie: sauvOK, EtatClasse: "ok", EtatTexte: "OK", Classe: "ok"}
		if k.typ == "dossier" {
			x.Outil = q.T("Dossier")
		}
		if v.avecAge {
			x.Fin = q.t.Add(-time.Duration(v.age) * time.Second)
		}
		if v.avecTaille {
			x.Taille = q.V(tailleGrande(v.taille))
		}
		if v.avecFichiers {
			x.Detail = q.Tf("%s fichiers", nombreLisible(int(min(v.fichiers, math.MaxInt32))))
		}
		switch a, ok := alertesDe[k]; {
		case ok:
			x.EtatTexte, x.EtatClasse, x.Classe = a, "attention", "echec"
			x.Categorie = sauvAttention
			if graves[k] {
				x.EtatClasse, x.Categorie = "erreur", sauvEchec
			}
			if strings.Contains(a, "ncienne") || strings.Contains(strings.ToLower(a), "old") {
				x.Categorie = sauvRetard
			}
		case v.vu && !v.ok:
			x.EtatTexte, x.EtatClasse, x.Categorie, x.Classe = q.T("Introuvable"), "erreur", sauvEchec, "echec"
		}
		out = append(out, x)
	}
	return out
}

// stockagesSauv : datastores des Proxmox Backup Server, dépôts Veeam et
// pools Commvault (SPEC § 257) : place, et date à laquelle ils seront
// pleins au rythme du dernier jour.
func (c *Console) stockagesSauv(ctx context.Context, q *req, det map[string]*taches.Detectee) []stockageSauv {
	// Dépôts des serveurs lus par leur API : même forme, étiquette
	// « datastore » prise dans « depot ».
	const depots = `label_replace(mirador_depot_octets, "datastore", "$1", "depot", "(.+)")`
	ech, err := c.instantParc(ctx, `mirador_pbs_datastore_octets or `+depots, q.t)
	if err != nil || len(ech) == 0 {
		return nil
	}
	type cle struct{ m, ds string }
	total, libre := map[cle]float64{}, map[cle]float64{}
	outil := map[cle]string{}
	for _, e := range ech {
		k := cle{e.Etiquettes.Get("instance"), e.Etiquettes.Get("datastore")}
		switch e.Etiquettes.Get("logiciel") {
		case config.LogicielVeeam, config.LogicielCommvault:
			outil[k] = config.NomLogiciel(e.Etiquettes.Get("logiciel"))
		}
		if k.m == "" || k.ds == "" || math.IsNaN(e.Valeur) {
			continue
		}
		if e.Etiquettes.Get("type") == "total" {
			total[k] = e.Valeur
		} else {
			libre[k] = e.Valeur
		}
	}
	pente := map[cle]float64{} // octets libres par seconde (négatif : se remplit)
	if ech, err := c.instantParc(ctx, `deriv(mirador_pbs_datastore_octets{type="libre"}[1d]) or label_replace(deriv(mirador_depot_octets{type="libre"}[1d]), "datastore", "$1", "depot", "(.+)")`, q.t); err == nil {
		for _, e := range ech {
			pente[cle{e.Etiquettes.Get("instance"), e.Etiquettes.Get("datastore")}] = e.Valeur
		}
	}
	// Datastores sur S3 (PBS 4) : la place lue est celle du cache local, que
	// PBS vide lui-même ; « plein dans N jours » n'y a pas de sens.
	s3 := map[cle]bool{}
	if ech, err := c.instantParc(ctx, `mirador_pbs_datastore_s3`, q.t); err == nil {
		for _, e := range ech {
			s3[cle{e.Etiquettes.Get("instance"), e.Etiquettes.Get("datastore")}] = true
		}
	}
	retards := map[cle]int{}
	if ech, err := c.instantParc(ctx, `mirador_pbs_groupe_derniere_timestamp_seconds`, q.t); err == nil {
		for _, e := range ech {
			if age := q.t.Sub(time.Unix(int64(e.Valeur), 0)); age > pbsRetard && age <= pbsAbandonne {
				retards[cle{e.Etiquettes.Get("instance"), e.Etiquettes.Get("datastore")}]++
			}
		}
	}
	// Entretien : la plus récente de chaque genre, par datastore.
	entretien := map[cle]map[string]*entretienSauv{}
	for _, x := range det {
		genre, ds, ok := taches.MaintenancePBS(x.Nom)
		if x.Source != "pbs" || !ok || x.Releve.Fin.IsZero() {
			continue
		}
		k := cle{x.Machine, ds}
		if entretien[k] == nil {
			entretien[k] = map[string]*entretienSauv{}
		}
		if e := entretien[k][genre]; e == nil || x.Releve.Fin.After(e.Fin) {
			entretien[k][genre] = &entretienSauv{Fin: x.Releve.Fin, OK: x.Releve.Code == 0}
		}
	}
	// Serveurs PBS dont les tâches d'entretien sont lues (au moins une vue) :
	// sur ceux-là seulement, une tâche manquante est signalée.
	entretienLu := map[string]bool{}
	for k := range entretien {
		entretienLu[k.m] = true
	}
	// Entretien absent ou trop ancien (SPEC § 238).
	completer := func(k cle, genre string, seuil time.Duration) *entretienSauv {
		e := entretien[k][genre]
		switch {
		case e == nil && entretienLu[k.m]:
			return &entretienSauv{Absent: true}
		case e != nil && q.t.Sub(e.Fin) > seuil:
			c := *e
			c.Ancien = true
			return &c
		}
		return e
	}
	var out []stockageSauv
	for k, t := range total {
		if t <= 0 {
			continue
		}
		u := t - libre[k]
		s := stockageSauv{Machine: k.m, Nom: k.ds, Outil: premierTexte(outil[k], "Proxmox Backup Server"), Total: q.V(tailleGrande(t)), Utilise: q.V(tailleGrande(u)),
			Pct: int(math.Round(100 * u / t)), GroupesEnRetard: retards[k], S3: s3[k],
			Verif: completer(k, taches.EntretienVerif, verifAncienne), GC: completer(k, taches.EntretienGC, gcAncien)}
		switch {
		case s.S3:
			s.Classe = "" // cache : jamais en rouge
		case s.Pct >= 90:
			s.Classe = "erreur"
		case s.Pct >= 80:
			s.Classe = "attention"
		default:
			s.Classe = "ok"
		}
		if p := pente[k]; !s.S3 && p < 0 && !math.IsNaN(p) && !math.IsInf(p, 0) {
			jours := libre[k] / -p / 86400
			if jours < 3650 {
				s.PleinDans = q.Tf("environ %d jours", int(math.Max(1, math.Round(jours))))
				s.PleinBientot = jours < 30
			}
		}
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Machine != out[j].Machine {
			return comparerNaturel(out[i].Machine, out[j].Machine) < 0
		}
		return out[i].Nom < out[j].Nom
	})
	return out
}

// couvertes : machines qui ont au moins une sauvegarde connue :
//   - une sauvegarde (suivie ou détectée) ou un fichier de sauvegarde sur
//     la machine (le serveur Proxmox lui-même, le NAS…) ;
//   - une VM du même nom dans une sauvegarde Proxmox VE (le nom de la VM est
//     souvent celui de la machine : « web1 » ou « web1.exemple.lan »).
//
// Noms complets, et noms sans domaine sous « court:web1 » (voir estCouverte).
func couvertes(lignes []ligneSauv, det map[string]*taches.Detectee, mots []string) map[string]bool {
	out := map[string]bool{}
	ajouterNom := func(n string) {
		n = strings.ToLower(strings.TrimSpace(n))
		if n == "" {
			return
		}
		out[n] = true
		if court := sansDomaine(n); court != n {
			out["court:"+court] = true
		}
	}
	for _, l := range lignes {
		ajouterNom(l.Machine)
		if l.Tache != nil {
			for _, v := range l.Tache.T.Releve.VMs {
				ajouterNom(v.Nom)
			}
		}
	}
	for _, d := range det {
		if _, ok := taches.Reconnue(d.Source, d.Nom, mots); ok {
			ajouterNom(d.Machine)
			for _, v := range d.Releve.VMs {
				ajouterNom(v.Nom)
			}
		}
	}
	return out
}

// invitesConnus : numéros des VM et CT connus de Proxmox VE (inventaire des
// agents). Vide si aucun Proxmox n'est suivi : rien n'est alors masqué.
func (c *Console) invitesConnus(ctx context.Context, t time.Time) map[string]bool {
	ids := map[string]bool{}
	if ech, err := c.instantParc(ctx, `max by (id) (mirador_pve_invite_info)`, t); err == nil {
		for _, e := range ech {
			ids[e.Etiquettes.Get("id")] = true
		}
	}
	return ids
}

// inviteSupprime : « backup NasOullins:ct-107 » (tâche PBS) concerne-t-elle
// une VM ou un CT qui n'existe plus ? Oui si Proxmox est suivi, que ce
// numéro n'y est plus, et que la dernière sauvegarde date de plus de 36 h
// (une sauvegarde quotidienne manquée). La condition d'âge protège un PBS
// qui reçoit aussi les sauvegardes d'un Proxmox non suivi par mirador :
// ses sauvegardes récentes restent visibles.
func inviteSupprime(nom string, fin time.Time, ids map[string]bool, t time.Time) bool {
	typ, id, ok := strings.Cut(nom, " ")
	if !ok || typ != "backup" || len(ids) == 0 {
		return false
	}
	_, groupe, ok := strings.Cut(taches.Desechapper(id), ":")
	if !ok {
		return false
	}
	genre, num, ok := strings.Cut(groupe, "-") // « ct-107 » (le / de ct/107 devient -)
	if !ok {
		genre, num, ok = strings.Cut(groupe, "/")
	}
	if !ok || (genre != "ct" && genre != "vm") || num == "" || strings.Trim(num, "0123456789") != "" {
		return false
	}
	return !ids[num] && (fin.IsZero() || t.Sub(fin) > pbsRetard)
}

// manuellesVue : machines sauvegardées à la main, à refaire en premier.
func manuellesVue(cv reglageCouverture, sites map[string]string, t time.Time) []machineManuelle {
	var out []machineManuelle
	for nom, m := range cv.Manuelles {
		x := machineManuelle{Nom: nom, Site: sites[nom], Quoi: m.Quoi, Jours: max(1, m.Jours)}
		if m.Derniere > 0 {
			x.Derniere = time.Unix(m.Derniere, 0)
			x.Echeance = x.Derniere.Add(time.Duration(x.Jours) * 24 * time.Hour)
		}
		x.ARefaire = x.Derniere.IsZero() || t.After(x.Echeance)
		out = append(out, x)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ARefaire != out[j].ARefaire {
			return out[i].ARefaire
		}
		return comparerNaturel(out[i].Nom, out[j].Nom) < 0
	})
	return out
}

// estCouverte : même nom, ou l'un des deux écrit sans son domaine (« web1 » et
// « web1.exemple.lan »). Deux domaines différents (« srv.paris » et
// « srv.lyon ») ou deux adresses IP sont deux machines : avant (revue du
// 02/01), la sauvegarde de l'une cachait l'absence de sauvegarde de l'autre.
func estCouverte(cv map[string]bool, nom string) bool {
	n := strings.ToLower(nom)
	if cv[n] {
		return true
	}
	if court := sansDomaine(n); court != n {
		return cv[court]
	}
	return cv["court:"+n]
}

// sansDomaine : « web1.exemple.lan » → « web1 » ; une adresse IP reste entière.
func sansDomaine(nom string) string {
	if _, err := netip.ParseAddr(nom); err == nil {
		return nom
	}
	court, _, _ := strings.Cut(nom, ".")
	return court
}

// donneesVueSauvegardes : tout le contenu de la page.
func (c *Console) donneesVueSauvegardes(q *req) vueSauvegardes {
	ctx := q.r.Context()
	dt := c.donneesTaches(q, "")
	mots := taches.LireMots(ctx, c.db)
	d := vueSauvegardes{relevesIllisibles: dt.relevesIllisibles, Base: dt.Base, SansSauvegarde: dt.SansSauvegarde, Exclus: dt.Exclus, Machines: dt.Machines,
		Mots: strings.Join(mots, "\n"), MotsDefaut: strings.Join(taches.MotsDefaut(), "\n")}
	parc, _ := c.parcChoix(ctx)
	// Toutes les sauvegardes, avant filtres.
	var toutes []ligneSauv
	for _, l := range dt.Suivies {
		if taches.EstSauvegarde(l.T, mots) {
			toutes = append(toutes, ligneDeTache(q, l, parc.site[l.T.Machine], mots))
			d.NbReussies24 += reussies24(avecDerniere(dt.hist[l.T.Cle], l.T.Releve), q.t)
		}
	}
	toutes = append(toutes, c.fichiersSauv(ctx, q, parc.site)...)
	cv := c.lireCouverture(ctx)
	invites := c.invitesConnus(ctx, q.t)
	for _, x := range append(append([]tacheDetectee{}, dt.Detectees...), dt.DuSysteme...) {
		if o, ok := taches.Reconnue(x.Source, x.Nom, mots); ok && !x.Systeme {
			// SPEC § 238 : ignorée par l'utilisateur, ou sauvegarde PBS d'une
			// VM ou d'un CT qui n'existe plus (CT 107 supprimé, retour du 18/12).
			if _, ignoree := cv.Ignorees[taches.CleAgent(x.Machine, x.Source, x.Nom)]; ignoree {
				continue
			}
			if x.Source == "pbs" && inviteSupprime(x.Nom, x.Fin, invites, q.t) {
				d.NbSupprimees++
				continue
			}
			if o == "" {
				o = x.SourceTexte
			}
			d.Proposees = append(d.Proposees, proposeeSauv{tacheDetectee: x, Outil: o})
		}
	}
	for _, x := range cv.Ignorees {
		d.Ignorees = append(d.Ignorees, x)
	}
	sort.Slice(d.Ignorees, func(i, j int) bool { return d.Ignorees[i].Cle < d.Ignorees[j].Cle })
	d.Manuelles = manuellesVue(cv, parc.site, q.t)
	for _, m := range d.Manuelles {
		if m.ARefaire {
			d.NbManuellesARefaire++
		}
	}
	d.Essais, d.SansEssai = essaisVue(cv, q.t), sansEssaiPrevu(toutes, cv)
	d.Aujourdhui = q.t.In(fuseau.Load()).Format(time.DateOnly)
	for _, e := range d.Essais {
		if e.AFaire {
			d.NbEssaisAFaire++
		}
	}
	// Couverture des machines : machines avec agent, sans aucune sauvegarde.
	d.Couverture = cv.Actif
	if cv.Actif {
		ok := couvertes(toutes, dt.det, mots)
		if rows, err := c.db.QueryContext(ctx, `SELECT nom, site FROM machines WHERE statut = 'approuvee' AND type = 'agent'`); err == nil {
			for rows.Next() {
				var m machineSansSauv
				if rows.Scan(&m.Nom, &m.Site) != nil || estCouverte(ok, m.Nom) {
					continue
				}
				if _, manuelle := cv.Manuelles[m.Nom]; manuelle {
					continue // sauvegardée à la main : rangée à part (SPEC § 238)
				}
				if motif, exclue := cv.Exclus[m.Nom]; exclue {
					m.Motif = motif
					d.MachinesExclues = append(d.MachinesExclues, m)
				} else {
					d.MachinesSans = append(d.MachinesSans, m)
				}
			}
			c.lectureIncomplete(rows.Err(), "donneesVueSauvegardes")
			_ = rows.Close()
		}
		for _, l := range [][]machineSansSauv{d.MachinesSans, d.MachinesExclues} {
			sort.Slice(l, func(i, j int) bool { return comparerNaturel(l[i].Nom, l[j].Nom) < 0 })
		}
	}
	d.NbSans = len(d.SansSauvegarde) + len(d.MachinesSans)
	d.Stockages = c.stockagesSauv(ctx, q, dt.det)
	d.Rapport, d.Jours = c.lireRapportSauv(ctx), joursResume
	copies := c.copiesSauv(ctx, q, dt.det)
	d.HorsSite = c.horsSite(ctx, copies, toutes, dt.hist, d.Stockages, cv, parc.site, q.t)
	d.Serveur = c.ligneSauvegarde(ctx, q.t)
	d.ServeurQuand, d.ServeurNote = c.tuileServeur(ctx, q)
	// Compteurs et résumé par site (avant filtres).
	parSite := map[string]*resumeSiteSauv{}
	for _, l := range toutes {
		if l.Tache != nil {
			d.NbSuivies++
		}
		switch l.Categorie {
		case sauvEchec:
			d.NbEchec++
		case sauvRetard:
			d.NbRetard++
		case sauvAttention:
			d.NbAttention++
		case sauvOK:
			d.NbOK++
		}
		r := parSite[l.Site]
		if r == nil {
			r = &resumeSiteSauv{Site: l.Site}
			parSite[l.Site] = r
		}
		r.Nb++
		switch l.Categorie {
		case sauvEchec:
			r.NbEchec++
		case sauvRetard:
			r.NbRetard++
		case sauvAttention:
			r.NbAtt++
		}
	}
	for _, r := range parSite {
		switch {
		case r.NbEchec > 0:
			r.Classe = "er"
		case r.NbRetard+r.NbAtt > 0:
			r.Classe = "at"
		default:
			r.Classe = "ok"
		}
		d.Sites = append(d.Sites, *r)
		if r.Site != "" {
			d.ChoixSites = append(d.ChoixSites, r.Site)
		}
	}
	sort.Slice(d.Sites, func(i, j int) bool {
		a, b := d.Sites[i], d.Sites[j]
		if (a.Site == "") != (b.Site == "") {
			return b.Site == ""
		}
		if ra, rb := rangClasseSite(a.Classe), rangClasseSite(b.Classe); ra != rb {
			return ra < rb
		}
		return comparerNaturel(a.Site, b.Site) < 0
	})
	sort.Slice(d.ChoixSites, func(i, j int) bool { return comparerNaturel(d.ChoixSites[i], d.ChoixSites[j]) < 0 })
	if len(d.Sites) < 2 {
		d.Sites = nil // un seul site : pas de résumé (SPEC § 236.2)
	}
	// Filtres : problème, site, recherche.
	v := q.r.URL.Query()
	d.Probleme = v.Get("filtre") == "probleme"
	d.Q = couperUTF8(strings.TrimSpace(v.Get("q")), 100)
	if s := v.Get("site"); s != "" && slices.Contains(d.ChoixSites, s) {
		d.Site = s
	}
	qmin := strings.ToLower(d.Q)
	for _, l := range toutes {
		if d.Probleme && l.Categorie == sauvOK {
			continue
		}
		if d.Site != "" && l.Site != d.Site {
			continue
		}
		if qmin != "" && !strings.Contains(strings.ToLower(l.Nom+" "+l.Machine+" "+l.Outil+" "+l.Sous), qmin) {
			continue
		}
		d.Lignes = append(d.Lignes, l)
	}
	sort.SliceStable(d.Lignes, func(i, j int) bool {
		a, b := d.Lignes[i], d.Lignes[j]
		if rangSauv[a.Categorie] != rangSauv[b.Categorie] {
			return rangSauv[a.Categorie] < rangSauv[b.Categorie]
		}
		if a.Machine != b.Machine {
			return comparerNaturel(a.Machine, b.Machine) < 0
		}
		return comparerNaturel(a.Nom, b.Nom) < 0
	})
	d.Groupes = grouperSauv(d.Lignes, d.Sites != nil && d.Site == "")
	// Dernière copie par VM : même recherche, « problème » garde les
	// lignes hors OK. Le site ne s'applique pas (une VM n'en a pas).
	d.NbCopiesVM = len(copies)
	for _, l := range copies {
		if l.Classe != "ok" {
			d.NbCopiesPb++
		}
		if d.Probleme && l.Classe == "ok" {
			continue
		}
		if qmin != "" && !strings.Contains(strings.ToLower(l.Groupe+" "+l.Nom+" "+strings.Join(l.Ou, " ")), qmin) {
			continue
		}
		if len(d.Copies) == maxCopiesVue {
			d.CopiesTronque = true
			break
		}
		d.Copies = append(d.Copies, l)
	}
	d.NbProbleme = d.NbEchec + d.NbRetard + d.NbAttention
	d.NbTotal = len(toutes)
	tuilesSauvL(&d, q.l)
	d.LienToutes, d.LienProbleme = lienSauvegardes(false, d.Site, d.Q), lienSauvegardes(true, d.Site, d.Q)
	d.LienTousSites = lienSauvegardes(d.Probleme, "", d.Q)
	for i := range d.Sites {
		d.Sites[i].Lien = lienSauvegardes(d.Probleme, d.Sites[i].Site, d.Q)
		d.Sites[i].Actif = d.Site != "" && d.Sites[i].Site == d.Site
	}
	return d
}

// rangClasseSite : sites en échec, puis à regarder, puis à jour.
func rangClasseSite(c string) int {
	switch c {
	case "er":
		return 0
	case "at":
		return 1
	}
	return 2
}

// tuileServeur : texte de la tuile « Serveur mirador ».
func (c *Console) tuileServeur(ctx context.Context, q *req) (quand string, note []string) {
	r, _ := sauvegarde.LireReglages(ctx, c.db)
	der, trouvee, _ := sauvegarde.DerniereReussie(ctx, c.db)
	if !trouvee {
		return "", []string{"la base du serveur n'est pas sauvegardée"}
	}
	age := q.t.Sub(time.Unix(der.Fin, 0))
	quand = q.Tf("il y a %s", q.V(dureeLisible(age)))
	note = []string{"dernière réussie"}
	switch {
	case !r.Actif:
		note = append(note, "sauvegarde quotidienne désactivée")
	case age > 48*time.Hour:
		note = append(note, "en retard")
	default:
		note = append(note, "chaque jour")
	}
	return quand, note
}

// avecDerniere : l'historique, plus la dernière exécution relevée si elle
// n'y est pas encore (notée au plus une minute après, ou tâche suivie depuis
// peu).
func avecDerniere(hist []taches.Execution, r taches.Releve) []taches.Execution {
	if r.Fin.IsZero() {
		return hist
	}
	for _, e := range hist {
		if e.Fin.Unix() == r.Fin.Unix() {
			return hist
		}
	}
	return append(append([]taches.Execution(nil), hist...), taches.Execution{Fin: r.Fin, Code: r.Code})
}

// reussies24 : exécutions réussies terminées dans les dernières 24 h.
func reussies24(hist []taches.Execution, maintenant time.Time) int {
	n := 0
	for _, e := range hist {
		if e.Code == 0 && maintenant.Sub(e.Fin) <= 24*time.Hour && !e.Fin.After(maintenant) {
			n++
		}
	}
	return n
}

// grouperSauv : un groupe par site (sites en problème d'abord), ou un seul
// groupe sans titre.
func grouperSauv(lignes []ligneSauv, parSite bool) []groupeSauv {
	if len(lignes) == 0 {
		return nil
	}
	if !parSite {
		g := groupeSauv{Lignes: lignes}
		for _, l := range lignes {
			if l.Categorie != sauvOK {
				g.NbProbleme++
			}
		}
		return []groupeSauv{g}
	}
	idx := map[string]int{}
	var out []groupeSauv
	for _, l := range lignes {
		i, ok := idx[l.Site]
		if !ok {
			i = len(out)
			idx[l.Site] = i
			out = append(out, groupeSauv{Site: l.Site})
		}
		out[i].Lignes = append(out[i].Lignes, l)
		if l.Categorie != sauvOK {
			out[i].NbProbleme++
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if (a.Site == "") != (b.Site == "") {
			return b.Site == ""
		}
		if (a.NbProbleme > 0) != (b.NbProbleme > 0) {
			return a.NbProbleme > 0
		}
		return comparerNaturel(a.Site, b.Site) < 0
	})
	return out
}

// nbSauvegardesEnProbleme : compteur du menu (sauvegardes suivies en échec,
// en retard ou inhabituelles), d'après les séries écrites chaque minute.
func (c *Console) nbSauvegardesEnProbleme(ctx context.Context, t time.Time) int {
	if c.lecteur == nil || !c.sauvegardesActif() {
		return 0
	}
	ech, err := c.instant(ctx, `count(((mirador_tache_echeance_timestamp_seconds < time())
		or on (instance, source, tache) (mirador_tache_suivie and on (instance, source, tache) mirador_tache_code != 0)
		or on (instance, source, tache) max by (instance, source, tache) (mirador_tache_anomalie))
		and on (instance, source, tache) mirador_tache_sauvegarde) or vector(0)`, t)
	if err != nil || len(ech) == 0 || math.IsNaN(ech[0].Valeur) {
		return 0
	}
	return int(ech[0].Valeur)
}

// --- Pages ---------------------------------------------------------------------

// sauvegardesActif : module « Sauvegardes » coché (Réglages › Interface ›
// Modules, SPEC § 236.9).
func (c *Console) sauvegardesActif() bool { return !c.modulesCaches()[cleModuleSauvegardes] }

// lienSansSauvegarde : liste des VM sans sauvegarde (Sauvegardes ›
// Couverture ; module décoché : page Tâches).
func (c *Console) lienSansSauvegarde() string {
	if c.sauvegardesActif() {
		return "/backups#couverture"
	}
	return "/tasks"
}

func (c *Console) pageVueSauvegardes(q *req) {
	// Module décoché : la page n'existe plus (404) et rien n'est calculé
	// (demande du 17/12 : « désactivable comme le trafic »).
	if !c.sauvegardesActif() {
		c.rendreCode(q, http.StatusNotFound, "sauvegardes-vue", "Sauvegardes", "sauvegardes", vueSauvegardes{Desactive: true})
		return
	}
	d := c.donneesVueSauvegardes(q)
	d.Ajout = q.r.URL.Query().Get("ajout") == "1"
	d.Chrono = c.chronologieSauv(q.r.Context(), q, &d)
	c.rendre(q, "sauvegardes-vue", "Sauvegardes", "sauvegardes", d)
}

// retourSauvegardes : adresse de retour vers cette page (formulaires des
// tâches envoyés à /tasks).
func retourSauvegardes(r string) bool {
	if r != "/backups" && !strings.HasPrefix(r, "/backups?") && !strings.HasPrefix(r, "/backups#") {
		return false
	}
	return !strings.ContainsAny(r, "\\\r\n") && !strings.Contains(r, "//") && len(r) < 300
}

// postVueSauvegardes : actions propres à la page. Les réglages d'une tâche
// passent par /tasks (même formulaire, retour ici).
//   - creer : nouvelle sauvegarde signalée par curl (code 2FA, comme /tasks) ;
//   - mots : liste des mots qui désignent une sauvegarde ;
//   - couverture : activer ou non la liste des machines sans sauvegarde ;
//   - exclure_machine / reintegrer_machine : « Ne pas surveiller » ;
//   - essai_… : essais de restauration (essais_restauration.go).
func (c *Console) postVueSauvegardes(q *req) {
	if !c.sauvegardesActif() {
		c.fonctionAbsente(q, "sauvegardes")
		return
	}
	ctx := q.r.Context()
	f := q.r.PostForm
	var err error
	msg := ""
	switch f.Get("action") {
	case "creer":
		if err = c.verifierCode(q); err != nil {
			break
		}
		var t taches.Tache
		if t, err = lireReglagesTache(f); err == nil {
			t.Machine, t.Sauvegarde = f.Get("machine"), 1
			var jeton string
			if jeton, err = taches.CreerPing(ctx, c.db, t, q.t); err == nil {
				_ = Auditer(ctx, c.db, q.qui(), "tache_creee", t.Nom, "", "", q.ip.String(), q.t)
				d := c.donneesVueSauvegardes(q)
				d.Nouveau = &nouveauPing{Nom: t.Nom, URL: d.Base + "/ping/" + jeton}
				d.Ajout = true
				d.Chrono = c.chronologieSauv(ctx, q, &d)
				c.rendre(q, "sauvegardes-vue", "Sauvegardes", "sauvegardes", d)
				return
			}
		}
		if err != nil {
			c.retour(q, "/backups?ajout=1#ajouter", err, "")
			return
		}
	case "mots":
		if err = taches.EcrireMots(ctx, c.db, f.Get("mots"), q.qui(), q.t); err == nil {
			msg = "liste des mots enregistrée"
			_ = Auditer(ctx, c.db, q.qui(), "sauvegardes_mots", "", "", "", q.ip.String(), q.t)
		}
	case "couverture":
		var cv reglageCouverture
		if cv, err = c.lireCouvertureSur(ctx); err != nil {
			break
		}
		cv.Actif = f.Get("actif") == "1"
		if err = c.ecrireCouverture(ctx, cv, q.qui(), q.t); err == nil {
			msg = "réglage enregistré"
		}
	case "exclure_machine":
		if err = c.verifierCode(q); err != nil {
			break
		}
		m := strings.TrimSpace(f.Get("machine"))
		if m == "" || len(m) > 200 {
			err = errors.New("machine inconnue")
			break
		}
		var cv reglageCouverture
		if cv, err = c.lireCouvertureSur(ctx); err != nil {
			break
		}
		cv.Exclus[m] = couperUTF8(strings.TrimSpace(f.Get("motif")), 200)
		if err = c.ecrireCouverture(ctx, cv, q.qui(), q.t); err == nil {
			msg = m + " : plus signalée sans sauvegarde"
			_ = Auditer(ctx, c.db, q.qui(), "sauvegarde_exclure", m, "", "", q.ip.String(), q.t)
		}
	case "ignorer_proposee":
		// SPEC § 238 : une sauvegarde détectée qui ne sert plus (VM
		// supprimée, ancien essai) ; elle ne compte pas, la cacher suffit.
		if err = c.verifierCode(q); err != nil {
			break
		}
		x := proposeeIgnoree{Nom: couperUTF8(f.Get("nom"), 200), Machine: couperUTF8(f.Get("machine"), 200)}
		if x.Nom == "" || x.Machine == "" {
			err = errors.New("sauvegarde inconnue")
			break
		}
		x.Cle = taches.CleAgent(x.Machine, couperUTF8(f.Get("source"), 40), x.Nom)
		var cv reglageCouverture
		if cv, err = c.lireCouvertureSur(ctx); err != nil {
			break
		}
		cv.Ignorees[x.Cle] = x
		if err = c.ecrireCouverture(ctx, cv, q.qui(), q.t); err == nil {
			msg = x.Nom + " : ignorée"
			_ = Auditer(ctx, c.db, q.qui(), "sauvegarde_ignoree", x.Machine+" "+x.Nom, "", "", q.ip.String(), q.t)
		}
	case "reprendre_proposee":
		var cv reglageCouverture
		if cv, err = c.lireCouvertureSur(ctx); err != nil {
			break
		}
		delete(cv.Ignorees, f.Get("cle"))
		if err = c.ecrireCouverture(ctx, cv, q.qui(), q.t); err == nil {
			msg = "sauvegarde de nouveau proposée"
		}
	case "manuelle_machine":
		// SPEC § 238 : « Sauvegarde manuelle » (fw, nas : export de la
		// configuration à la main). La machine sort de « sans sauvegarde »
		// et revient « à refaire » tous les N jours.
		if err = c.verifierCode(q); err != nil {
			break
		}
		m := strings.TrimSpace(f.Get("machine"))
		jours, _ := strconv.Atoi(f.Get("jours"))
		if m == "" || len(m) > 200 {
			err = errors.New("machine inconnue")
			break
		}
		if jours < 1 || jours > 3650 {
			err = errors.New("rappel : entre 1 et 3650 jours")
			break
		}
		var cv reglageCouverture
		if cv, err = c.lireCouvertureSur(ctx); err != nil {
			break
		}
		ancienne := cv.Manuelles[m]
		cv.Manuelles[m] = sauvManuelle{Quoi: couperUTF8(strings.TrimSpace(f.Get("quoi")), 200), Jours: jours, Derniere: ancienne.Derniere}
		if f.Get("faite") == "1" {
			cv.Manuelles[m] = sauvManuelle{Quoi: cv.Manuelles[m].Quoi, Jours: jours, Derniere: q.t.Unix()}
		}
		if err = c.ecrireCouverture(ctx, cv, q.qui(), q.t); err == nil {
			msg = m + " : sauvegarde manuelle, rappel tous les " + strconv.Itoa(jours) + " jours"
			_ = Auditer(ctx, c.db, q.qui(), "sauvegarde_manuelle", m, "", "", q.ip.String(), q.t)
		}
	case "manuelle_faite":
		var cv reglageCouverture
		if cv, err = c.lireCouvertureSur(ctx); err != nil {
			break
		}
		m := f.Get("machine")
		x, ok := cv.Manuelles[m]
		if !ok {
			err = errors.New("machine inconnue")
			break
		}
		x.Derniere = q.t.Unix()
		cv.Manuelles[m] = x
		if err = c.ecrireCouverture(ctx, cv, q.qui(), q.t); err == nil {
			msg = m + " : sauvegarde notée aujourd'hui"
		}
	case "manuelle_retirer":
		var cv reglageCouverture
		if cv, err = c.lireCouvertureSur(ctx); err != nil {
			break
		}
		delete(cv.Manuelles, f.Get("machine"))
		if err = c.ecrireCouverture(ctx, cv, q.qui(), q.t); err == nil {
			msg = f.Get("machine") + " : plus de sauvegarde manuelle"
		}
	case "reintegrer_machine":
		var cv reglageCouverture
		if cv, err = c.lireCouvertureSur(ctx); err != nil {
			break
		}
		delete(cv.Exclus, f.Get("machine"))
		if err = c.ecrireCouverture(ctx, cv, q.qui(), q.t); err == nil {
			msg = f.Get("machine") + " : de nouveau surveillée"
		}
	case "essai_prevoir", "essai_noter", "essai_retirer":
		msg, err = c.postEssai(ctx, q, f)
	case "lieu":
		msg, err = c.postLieu(q, f)
	case "rapport":
		// Rapport de la semaine (SPEC § 236.10) : réglage sans secret.
		j, _ := strconv.Atoi(f.Get("jour"))
		r := ReglageResume{Actif: f.Get("actif") == "1", Jour: j, Heure: f.Get("heure")}
		if err = c.ecrireRapportSauv(ctx, r, q.qui(), q.ip.String(), q.t); err == nil {
			msg = "rapport des sauvegardes désactivé"
			if r.Actif {
				msg = "rapport des sauvegardes : chaque " + r.NomJour() + " à " + r.Heure
			}
		}
		c.retour(q, "/backups#rapport", err, msg)
		return
	case "rapport-essai":
		switch {
		case c.informer == nil:
			err = errors.New("service de notification absent")
		case !c.informer(ctx, groupeRapportSauv, c.texteRapportSauv(ctx, q.t)):
			err = errors.New("rapport pas encore envoyé : aucun canal n'a répondu. Il partira seul dès qu'un canal marchera (voir l'historique des envois)")
		default:
			msg = "rapport envoyé (en mode ombre : noté dans l'historique des envois seulement)"
		}
		c.retour(q, "/backups#rapport", err, msg)
		return
	default:
		err = errors.New("action inconnue")
	}
	// Retour sur l'onglet de l'action (SPEC § 263) : l'ancre ouvre l'onglet.
	vers := "/backups"
	switch f.Get("action") {
	case "mots", "couverture":
		vers = "/backups#reglages"
	case "exclure_machine", "reintegrer_machine", "manuelle_machine", "manuelle_faite", "manuelle_retirer":
		vers = "/backups#couverture"
	case "essai_prevoir", "essai_noter", "essai_retirer":
		vers = "/backups#essais"
	case "lieu":
		vers = "/backups#hors-site"
	case "ignorer_proposee", "reprendre_proposee":
		vers = "/backups#proposees"
	}
	c.retour(q, vers, err, msg)
}

// lienSauvegardes : adresse de la page avec un filtre changé (gabarit).
func lienSauvegardes(probleme bool, site, q string) string {
	v := url.Values{}
	if probleme {
		v.Set("filtre", "probleme")
	}
	if site != "" {
		v.Set("site", site)
	}
	if q != "" {
		v.Set("q", q)
	}
	if len(v) == 0 {
		return "/backups"
	}
	return "/backups?" + v.Encode()
}
