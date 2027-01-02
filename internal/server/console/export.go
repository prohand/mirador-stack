// SPDX-License-Identifier: GPL-3.0-or-later

package console

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"mirador-stack/internal/i18n"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/dnspublic"
	"mirador-stack/internal/server/domaines"
	"mirador-stack/internal/server/flotte"
	"mirador-stack/internal/server/notif"
	"mirador-stack/internal/server/sauvegarde"
	"mirador-stack/internal/server/secrets"
	"mirador-stack/internal/server/texte"
)

// Export / import de toute la configuration en YAML (brief), format
// versionné. Secrets : masqués (« *** » : gardés tels quels à l'import) ou,
// au choix, chiffrés (lisibles seulement par un serveur qui a la même clé des
// secrets). Les machines sont désignées par leur nom (pas leur numéro), pour
// pouvoir importer sur un autre serveur.

// VersionExport : version du format.
const VersionExport = 1

type machineExport struct {
	Nom           string `json:"nom"`
	Site          string `json:"site,omitempty"`
	Env           string `json:"env,omitempty"`
	Groupe        string `json:"groupe,omitempty"`
	IPsAutorisees string `json:"ips_autorisees,omitempty"`
	VersionCible  string `json:"version_cible,omitempty"`
	Notes         string `json:"notes,omitempty"` // notes libres (SPEC § 248.1)
	// Garantie et fin de support saisies (SPEC § 280).
	Garantie     string `json:"garantie,omitempty"`
	GarantieNote string `json:"garantie_note,omitempty"`
	Support      string `json:"support,omitempty"`
}

// domainesExport : domaines écrits et notes (SPEC § 472).
type domainesExport struct {
	Surveilles []string            `json:"surveilles"`
	Notes      []noteDomaineExport `json:"notes"`
}

type noteDomaineExport struct {
	Domaine        string `json:"domaine"`
	Prix           int64  `json:"prix_centimes,omitempty"`
	Renouvellement string `json:"renouvellement,omitempty"`
	Responsable    string `json:"responsable,omitempty"`
	Note           string `json:"note,omitempty"`
	Expire         string `json:"expire,omitempty"`
}

type sourdineExport struct {
	Inhibitions  []inhibitionExport  `json:"inhibitions"`
	Dependances  []dependanceExport  `json:"dependances"`
	Maintenances []maintenanceExport `json:"maintenances"`
}

type inhibitionExport struct {
	Source      string   `json:"source"`
	Cible       string   `json:"cible"`
	Egales      []string `json:"egales"`
	Commentaire string   `json:"commentaire,omitempty"`
}

type dependanceExport struct {
	Enfant      string `json:"enfant"`
	Parent      string `json:"parent"`
	Commentaire string `json:"commentaire,omitempty"`
}

type maintenanceExport struct {
	Cible       string            `json:"cible"`
	Debut       time.Time         `json:"debut"`
	Fin         time.Time         `json:"fin"`
	Recurrence  *notif.Recurrence `json:"recurrence,omitempty"`
	Commentaire string            `json:"commentaire,omitempty"`
}

// Configuration : tout ce qui se règle dans l'interface.
type Configuration struct {
	Version       int             `json:"version"`
	ExporteLe     time.Time       `json:"exporte_le"`
	Serveur       string          `json:"serveur"`
	Regles        []alertes.Regle `json:"regles"`
	Notifications notif.Reglages  `json:"notifications"`
	// AncienVmalert : partie « vmalert » des exports d'avant le 08/12
	// (comparaison avec vmalert supprimée, SPEC § 161) : acceptée à
	// l'import, puis ignorée. Jamais écrite.
	AncienVmalert json.RawMessage   `json:"vmalert,omitempty"`
	Securite      Securite          `json:"securite"`
	Conservation  Conservation      `json:"conservation"`
	Interface     ReglagesInterface `json:"interface"`
	// Modules : modules masqués (SPEC § 167), importés avec « interface ».
	// Absent des exports plus anciens : rien n'est changé.
	Modules      *ReglagesModules          `json:"modules,omitempty"`
	Sauvegarde   sauvegarde.Reglages       `json:"sauvegarde"`
	FenetreMaj   flotte.Fenetre            `json:"fenetre_maj"`
	CibleAgents  string                    `json:"cible_agents,omitempty"`
	ConfigAgents map[string]map[string]any `json:"config_agents"` // portée → document (machine:NOM)
	Machines     []machineExport           `json:"machines"`
	Sourdine     sourdineExport            `json:"sourdine"`
	Domaines     domainesExport            `json:"domaines"` // absent des exports d'avant le 28/12
	Modeles      *modelesExport            `json:"modeles"`  // absent des exports d'avant la 0.60 (SPEC § 589)
}

func (c *Console) configuration(ctx context.Context, avecSecrets bool, t time.Time) (Configuration, error) {
	cf := Configuration{Version: VersionExport, ExporteLe: t.UTC(), Serveur: c.opt.Version, ConfigAgents: map[string]map[string]any{}}
	var e [12]error
	cf.Regles, e[0] = alertes.ListerRegles(ctx, c.db)
	cf.Notifications, e[1] = notif.LireReglages(ctx, c.db)
	cf.Securite, e[3] = LireSecurite(ctx, c.db)
	cf.Conservation, e[4] = LireConservation(ctx, c.db)
	cf.Interface = lireInterface(ctx, c.db)
	mod := lireModules(ctx, c.db)
	cf.Modules = &mod
	cf.Sauvegarde, e[5] = sauvegarde.LireReglages(ctx, c.db)
	cf.FenetreMaj, e[6] = flotte.LireFenetre(ctx, c.db)
	cf.CibleAgents, e[7] = flotte.CibleGlobale(ctx, c.db)
	if !avecSecrets {
		cf.Notifications = cf.Notifications.Masques()
		cf.Sauvegarde = cf.Sauvegarde.Masques()
	}
	ms, err := c.machines(ctx)
	e[8] = err
	noms := map[string]string{}
	notes, _ := flotte.ToutesNotes(ctx, c.db)
	dates, _ := flotte.ToutesEcheances(ctx, c.db)
	for _, m := range ms {
		noms[strconv.FormatInt(m.ID, 10)] = m.Nom
		cf.Machines = append(cf.Machines, machineExport{Nom: m.Nom, Site: m.Site, Env: m.Env, Groupe: m.Groupe,
			IPsAutorisees: m.IPsAutorisees, VersionCible: m.VersionCible, Notes: notes[m.Nom],
			Garantie: dates[m.Nom].Garantie, GarantieNote: dates[m.Nom].GarantieNote, Support: dates[m.Nom].Support})
	}
	rows, err := c.db.QueryContext(ctx, `SELECT substr(cle, 14), valeur FROM reglages WHERE cle LIKE 'config\_agent:%' ESCAPE '\'`)
	if err == nil {
		for rows.Next() {
			var p, v string
			if rows.Scan(&p, &v) != nil {
				continue
			}
			if id, ok := strings.CutPrefix(p, "machine:"); ok {
				if noms[id] == "" {
					// Reste d'une machine supprimée (base d'avant la
					// migration 0055) : rien à exporter, et surtout pas une
					// portée « machine: » sans nom (SPEC § 181, revue du 10/12).
					continue
				}
				p = "machine:" + noms[id]
			}
			doc := map[string]any{}
			if json.Unmarshal([]byte(v), &doc) == nil {
				if !avecSecrets {
					secrets.Masquer(doc) // mots de passe SNMP / UniFi chiffrés → « *** »
				}
				masquerAdressesConfig(doc) // « ?token=… » : jamais chiffré, donc retiré des deux exports (SPEC § 590)
				cf.ConfigAgents[p] = doc
			}
		}
		err = rows.Err() // lecture coupée : export refusé plutôt qu'incomplet
		_ = rows.Close() // lecture seule : une erreur de fermeture est sans effet
	}
	e[9] = err
	cf.Sourdine, e[2] = c.sourdineActuelle(ctx, t)
	cf.Domaines, e[10] = c.domainesActuels(ctx)
	cf.Modeles, e[11] = c.modelesActuels(ctx, true)
	return cf, errors.Join(e[:]...)
}

func (c *Console) domainesActuels(ctx context.Context) (d domainesExport, err error) {
	var e1, e2 error
	d.Surveilles, e1 = dnspublic.LireDomaines(ctx, c.db)
	notes, e2 := domaines.ListerNotes(ctx, c.db)
	for _, nom := range slices.Sorted(maps.Keys(notes)) {
		n := notes[nom]
		d.Notes = append(d.Notes, noteDomaineExport{nom, n.Prix, n.Renouvellement, n.Responsable, n.Note, n.Expire})
	}
	return d, errors.Join(e1, e2)
}

// importerDomaines : ajoute les domaines qui manquent ; une note du fichier
// remplace celle d'ici, les autres restent.
func (c *Console) importerDomaines(ctx context.Context, q *req, d domainesExport, note func(nom string, err error), dejaLa func(nom string)) {
	ici, err := c.domainesActuels(ctx)
	if err != nil {
		note(q.T("domaines"), err)
		return
	}
	l, err := dnspublic.Valider(append(slices.Clone(ici.Surveilles), d.Surveilles...))
	switch {
	case err == nil && len(l) == len(ici.Surveilles):
		dejaLa(q.T("domaines surveillés"))
	case err == nil:
		err = c.enregistrerDomaines(q, l)
		fallthrough
	default:
		note(q.T("domaines surveillés"), err)
	}
	for _, x := range d.Notes {
		nom := q.Tf("note du domaine %s", x.Domaine)
		if slices.Contains(ici.Notes, x) {
			dejaLa(nom)
			continue
		}
		n := domaines.Note{Nom: x.Domaine, Prix: x.Prix, Renouvellement: x.Renouvellement, Responsable: x.Responsable, Note: x.Note, Expire: x.Expire, Par: q.qui()}
		err := n.Valider()
		if err == nil && (n.Nom == "" || domaines.Principal(n.Nom) != n.Nom) {
			err = errors.New("domaine inconnu")
		}
		if err == nil {
			err = c.ecrireNote(ctx, n, q)
		}
		note(nom, err)
	}
}

// sourdineActuelle : maintenances (pas celles finies), inhibitions, dépendances.
func (c *Console) sourdineActuelle(ctx context.Context, t time.Time) (s sourdineExport, err error) {
	inh, e1 := notif.ListerInhibitions(ctx, c.db)
	for _, i := range inh {
		s.Inhibitions = append(s.Inhibitions, inhibitionExport{i.Source, i.Cible, i.Egales, i.Commentaire})
	}
	deps, e2 := notif.ListerDependances(ctx, c.db)
	for _, d := range deps {
		s.Dependances = append(s.Dependances, dependanceExport{d.Enfant, d.Parent, d.Commentaire})
	}
	mts, e3 := notif.ListerMaintenances(ctx, c.db)
	for _, m := range mts {
		if m.Recurrence != nil || m.Fin.After(t) {
			s.Maintenances = append(s.Maintenances, maintenanceExport{m.Cible, m.Debut, m.Fin, m.Recurrence, m.Commentaire})
		}
	}
	return s, errors.Join(e1, e2, e3)
}

// Même contenu, même clé : un élément déjà là n'est pas ajouté une seconde fois
// quand on importe à nouveau le même fichier (SPEC § 468).
func (i inhibitionExport) cle() string {
	i.Egales = append([]string{}, i.Egales...) // absente ou vide : pareil
	return cleImport(i)
}
func (d dependanceExport) cle() string { return cleImport(d) }
func (m maintenanceExport) cle() string {
	m.Debut, m.Fin = m.Debut.UTC(), m.Fin.UTC()
	return cleImport(m)
}
func cleImport(v any) string {
	b, _ := json.Marshal(v)
	return fmt.Sprintf("%T %s", v, b)
}

// importerSourdine ajoute ce qui manque ; note : une ligne du rapport.
func (c *Console) importerSourdine(ctx context.Context, q *req, s sourdineExport, note func(nom string, err error), dejaLa func(nom string)) {
	actuelle, err := c.sourdineActuelle(ctx, q.t)
	if err != nil {
		note(q.T("maintenances, règles de silence, dépendances"), err)
		return
	}
	vus := map[string]bool{}
	for _, i := range actuelle.Inhibitions {
		vus[i.cle()] = true
	}
	for _, d := range actuelle.Dependances {
		vus[d.cle()] = true
	}
	for _, m := range actuelle.Maintenances {
		vus[m.cle()] = true
	}
	un := func(nom, cle string, ajouter func() (int64, error)) {
		if vus[cle] {
			dejaLa(nom)
			return
		}
		_, err := ajouter()
		vus[cle] = err == nil
		note(nom, err)
	}
	for _, i := range s.Inhibitions {
		un(q.Tf("règle de silence %s", i.Source), i.cle(), func() (int64, error) {
			return notif.AjouterInhibition(ctx, c.db, i.Source, i.Cible, i.Egales, q.qui(), i.Commentaire, q.t)
		})
	}
	for _, d := range s.Dependances {
		un(q.Tf("dépendance %s", d.Enfant), d.cle(), func() (int64, error) {
			return notif.AjouterDependance(ctx, c.db, d.Enfant, d.Parent, q.qui(), d.Commentaire, q.t)
		})
	}
	for _, m := range s.Maintenances {
		un(q.Tf("maintenance %s", m.Cible), m.cle(), func() (int64, error) {
			return notif.AjouterMaintenance(ctx, c.db, m.Cible, m.Debut, m.Fin, m.Recurrence, q.qui(), m.Commentaire, q.t)
		})
	}
}

// versYAML : passe par JSON pour garder les mêmes noms de champs partout.
func versYAML(v any) ([]byte, error) {
	j, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var gen any
	if err := json.Unmarshal(j, &gen); err != nil {
		return nil, err
	}
	var b bytes.Buffer
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(gen); err != nil {
		return nil, err
	}
	return b.Bytes(), enc.Close()
}

// exportConfiguration : GET = sans les secrets ; POST = avec les secrets
// chiffrés, après le code 2FA ou en mode administration (audit du 16/11,
// SPEC § 34 : avant, un simple lien suffisait).
func (c *Console) exportConfiguration(q *req) {
	avec := false
	if q.r.Method == http.MethodPost {
		if err := c.verifierCode(q); err != nil {
			c.retour(q, "/settings/export", err, "")
			return
		}
		avec = true
	} else if q.r.URL.Query().Get("secrets") != "" {
		c.retour(q, "/settings/export", errors.New("export avec les secrets : utiliser le bouton de cette page (code 2FA demandé)"), "")
		return
	}
	cf, err := c.configuration(q.r.Context(), avec, q.t)
	if err != nil {
		http.Error(q.w, q.T(err.Error()), http.StatusInternalServerError)
		return
	}
	b, err := versYAML(cf)
	if err != nil {
		http.Error(q.w, q.T(err.Error()), http.StatusInternalServerError)
		return
	}
	// Pas de ligne d'audit, pas d'export (SPEC § 181, revue du 10/12 :
	// l'erreur était ignorée, l'export avec secrets partait sans trace).
	if err := Auditer(q.r.Context(), c.db, q.qui(), "export_configuration", "", "", map[bool]string{true: "secrets chiffrés", false: "sans secret"}[avec], q.ip.String(), q.t); err != nil {
		http.Error(q.w, q.T("journal d'audit indisponible : export refusé"), http.StatusInternalServerError)
		return
	}
	q.w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
	q.w.Header().Set("Content-Disposition", `attachment; filename="mirador-configuration-`+q.t.Format("2006-01-02")+`.yaml"`)
	_, _ = q.w.Write(b)
}

// LireConfiguration : YAML → Configuration, champ inconnu = refus.
func LireConfiguration(r io.Reader) (Configuration, error) {
	var cf Configuration
	brut, err := io.ReadAll(io.LimitReader(r, 4<<20+1))
	if err != nil {
		return cf, err
	}
	if len(brut) > 4<<20 {
		return cf, errors.New("fichier trop gros (4 Mo au plus)")
	}
	// L'export n'écrit jamais d'alias (SPEC § 320).
	if err := texte.VerifierYAML(brut, 0); err != nil {
		return cf, err
	}
	var gen any
	if err := yaml.Unmarshal(brut, &gen); err != nil {
		return cf, fmt.Errorf("YAML illisible : %w", err)
	}
	j, err := json.Marshal(gen)
	if err != nil {
		return cf, fmt.Errorf("YAML non convertible : %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(j))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cf); err != nil {
		return cf, fmt.Errorf("configuration : %w", err)
	}
	if cf.Version != VersionExport {
		return cf, fmt.Errorf("version %d du format non gérée (attendue : %d)", cf.Version, VersionExport)
	}
	return cf, nil
}

// postImporterConfiguration : chaque partie est appliquée par sa fonction
// habituelle (mêmes contrôles, même audit). Rapport partie par partie.
func (c *Console) postImporterConfiguration(q *req) {
	ctx := q.r.Context()
	rapport, err := func() ([]string, error) {
		if err := q.r.ParseMultipartForm(4 << 20); err != nil {
			return nil, errors.New("fichier illisible (4 Mo au plus)")
		}
		defer q.r.MultipartForm.RemoveAll() //nolint:errcheck // en mémoire sous 4 Mio
		// Partie « securite » : nouveau code 2FA, toujours, comme la page
		// Sécurité (le mode administration ne suffit pas : audit du 16/11,
		// SPEC § 34). Les autres parties : code ou mode administration.
		verifier := c.verifierCode
		for _, p := range q.r.MultipartForm.Value["parties"] {
			if p == "securite" {
				verifier = c.verifierCodeFrais
			}
		}
		if err := verifier(q); err != nil {
			return nil, err
		}
		fh, _, err := q.r.FormFile("fichier")
		if err != nil {
			return nil, errors.New("aucun fichier")
		}
		defer fh.Close()
		cf, err := LireConfiguration(fh)
		if err != nil {
			return nil, err
		}
		parties := map[string]bool{}
		for _, p := range q.r.MultipartForm.Value["parties"] {
			parties[p] = true
		}
		var rap []string
		// note : une ligne du rapport, dans la langue de l'interface. nom
		// est déjà traduit (tr / q.Tf) ; les noms saisis restent tels quels.
		note := func(nom string, err error) {
			if err != nil {
				rap = append(rap, q.Tf("%s : ÉCHEC — %s", nom, q.T(err.Error())))
			} else {
				rap = append(rap, q.Tf("%s : appliqué", nom))
			}
		}
		tr := q.T
		qui := q.qui()
		if parties["regles"] {
			n, err := alertes.Enregistrer(ctx, c.db, cf.Regles, qui, q.t)
			nom := fmt.Sprintf("règles (%d changée(s))", n)
			if q.l == i18n.EN {
				// En français, le texte d'origine est gardé tel quel.
				nom = accorderTexteL(q.l, q.Tf("règles (%d changée(s))", n))
			}
			note(nom, err)
		}
		if parties["notifications"] {
			cf.Notifications.Canaux.Tous = []string{} // un seul canal à la fois
			note(tr("notifications"), notif.EcrireReglages(ctx, c.db, cf.Notifications, c.opt.Cle, qui, q.t))
		}
		if parties["conservation"] {
			_, err := EcrireConservation(ctx, c.db, cf.Conservation, qui, q.ip.String(), q.t)
			note(tr("conservation (une réduction attend 5 min)"), err)
		}
		if parties["securite"] {
			if !cf.Securite.AdresseAutorisee(q.ip) {
				note(tr("sécurité"), errors.New("la liste d'adresses importée exclut votre adresse"))
			} else {
				_, err := EcrireSecurite(ctx, c.db, cf.Securite, qui, q.ip.String(), q.t)
				note(tr("sécurité (liste d'adresses à confirmer)"), err)
			}
		}
		if parties["sauvegarde"] {
			avant, err := sauvegarde.LireReglages(ctx, c.db)
			if err == nil {
				var r sauvegarde.Reglages
				if r, err = sauvegarde.PreparerSecrets(cf.Sauvegarde, avant, c.opt.Cle); err == nil {
					err = sauvegarde.EcrireReglages(ctx, c.db, r, qui, q.t)
				}
			}
			note(tr("sauvegardes"), err)
		}
		if parties["agents"] {
			ids := map[string]int64{}
			ms, _ := c.machines(ctx)
			for _, m := range ms {
				ids[m.Nom] = m.ID
			}
			for p, doc := range cf.ConfigAgents {
				portee := p
				if nom, ok := strings.CutPrefix(p, "machine:"); ok {
					if ids[nom] == 0 {
						note(q.Tf("configuration %s", p), errors.New("machine inconnue ici"))
						continue
					}
					portee = "machine:" + strconv.FormatInt(ids[nom], 10)
				}
				// « *** » = secret actuel gardé (export sans les secrets).
				var actuel any
				var brut string
				err := c.db.QueryRowContext(ctx, `SELECT valeur FROM reglages WHERE cle = ?`, "config_agent:"+portee).Scan(&brut)
				if err == nil {
					_ = json.Unmarshal([]byte(brut), &actuel)
				} else if !errors.Is(err, sql.ErrNoRows) {
					note(q.Tf("configuration %s", p), errReglage(err))
					continue
				}
				// Adresses d'abord : un secret n'est gardé que pour la même adresse.
				err = reprendreAdresses(doc, actuel)
				var garde any
				if err == nil {
					garde, err = secrets.Garder(doc, actuel)
				}
				if err == nil {
					err = flotte.ChiffrerSecretsConfig(c.opt.Cle, garde)
				}
				if err != nil {
					note(q.Tf("configuration %s", p), err)
					continue
				}
				b, _ := json.Marshal(garde)
				note(q.Tf("configuration %s", p), flotte.DefinirConfig(ctx, c.db, portee, b, qui, q.t))
			}
			note(tr("fenêtre des mises à jour"), flotte.EcrireFenetre(ctx, c.db, cf.FenetreMaj, qui, q.t))
		}
		if parties["machines"] {
			for _, m := range cf.Machines {
				if _, err := flotte.IDMachine(ctx, c.db, m.Nom); err != nil {
					continue // seulement les machines déjà enrôlées ici
				}
				err := flotte.DefinirEtiquettes(ctx, c.db, m.Nom, m.Site, m.Env, m.Groupe, qui, q.t)
				if err == nil {
					err = flotte.DefinirIPs(ctx, c.db, m.Nom, m.IPsAutorisees, qui, q.t)
				}
				if err == nil && m.Notes != "" {
					err = flotte.DefinirNotes(ctx, c.db, m.Nom, m.Notes, qui, q.t)
				}
				if e := (flotte.Echeances{Garantie: m.Garantie, GarantieNote: m.GarantieNote, Support: m.Support}); err == nil && e != (flotte.Echeances{}) {
					err = flotte.DefinirEcheances(ctx, c.db, m.Nom, e, qui, q.t)
				}
				note(q.Tf("machine %s", m.Nom), err)
			}
		}
		if parties["modeles"] { // après les machines (groupes) et les règles (celles des modèles personnels)
			if cf.Modeles == nil {
				note(tr("modèles"), errors.New("absents de ce fichier (export d'une version plus ancienne)"))
			} else {
				c.importerModeles(ctx, q, cf.Modeles, note, func(nom string) { rap = append(rap, q.Tf("%s : déjà là", nom)) })
			}
		}
		if parties["sourdine"] {
			c.importerSourdine(ctx, q, cf.Sourdine, note, func(nom string) { rap = append(rap, q.Tf("%s : déjà là", nom)) })
		}
		if parties["domaines"] {
			c.importerDomaines(ctx, q, cf.Domaines, note, func(nom string) { rap = append(rap, q.Tf("%s : déjà là", nom)) })
		}
		if parties["interface"] {
			// Même chemin que le formulaire : ligne d'audit, et le mode
			// debug n'est jamais importé (il garde sa fin actuelle, bornée
			// à 240 min par le formulaire).
			actuel, abime, err := lireInterfaceSur(ctx, c.db)
			if abime { // le fichier remplace tout : rien à garder
				err = nil
			}
			cf.Interface.DebugJusqua = actuel.DebugJusqua
			if err == nil {
				err = cf.Interface.valider()
			}
			if err == nil {
				err = c.enregistrerInterface(ctx, actuel, cf.Interface, qui, q.ip.String(), q.t)
			}
			if err == nil && cf.Modules != nil {
				m := *cf.Modules
				m.Caches = slices.DeleteFunc(slices.Clone(m.Caches), func(x string) bool { return !cleModuleConnue(x) })
				err = c.ecrireModules(ctx, m, qui, q.ip.String(), q.t)
			}
			note(tr("interface"), err)
		}
		if len(rap) == 0 {
			return nil, errors.New("aucune partie choisie")
		}
		return rap, nil
	}()
	if err != nil {
		c.retour(q, "/settings/export", err, "")
		return
	}
	c.rendre(q, "import", "Import de la configuration", "reglages", rapport)
}
