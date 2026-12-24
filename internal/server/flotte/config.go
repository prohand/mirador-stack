// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/agent/distant"
	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/ingestion"
	"mirador-stack/internal/server/ipam"
	"mirador-stack/internal/server/modeles"
	"mirador-stack/internal/server/secrets"
	"mirador-stack/internal/server/traficweb"
	essais "mirador-stack/internal/sondes"
)

// Portées de la configuration des agents (SPEC § 6.7) : défaut global, puis
// groupe, puis machine. Gardées dans la table « reglages ».
const prefixeConfig = "config_agent:"

var formatGroupe = regexp.MustCompile(`^[A-Za-z0-9._-]{1,63}$`)

// ValiderPortee : « defaut », « groupe:NOM » ou « machine:ID ».
func ValiderPortee(p string) error {
	switch {
	case p == "defaut":
		return nil
	case strings.HasPrefix(p, "groupe:") && formatGroupe.MatchString(strings.TrimPrefix(p, "groupe:")):
		return nil
	case strings.HasPrefix(p, "machine:"):
		if id, err := strconv.ParseInt(strings.TrimPrefix(p, "machine:"), 10, 64); err == nil && id > 0 {
			return nil
		}
	}
	return fmt.Errorf("portée %q invalide (defaut, groupe:NOM ou machine:ID)", p)
}

// verifierDocument : même contrôle que l'agent (champs connus seulement,
// mêmes bornes), pour refuser une erreur dès l'enregistrement.
func verifierDocument(doc []byte) error {
	d, err := distant.Decoder(bytes.NewReader(doc))
	if err != nil {
		return err
	}
	base := config.Defaut()
	base.Nom, base.Site, base.Env = "verification", "site", "env"
	base.URLMetriques = "https://exemple.invalid/api/agent/v1/metrics"
	a, err := distant.Appliquer(base, d)
	if err != nil {
		return err
	}
	// Revue du 19/12, SPEC § 245 : au-delà de 1 min, les courbes et les
	// alertes se trompent (l'agent l'accepte encore pour les anciens
	// réglages, mais envoie toutes les minutes).
	if a.Intervalle > config.IntervalleMaxUtile {
		return fmt.Errorf("intervalle de collecte %s : 1 min au plus (au-delà, courbes et alertes faussées)", a.Intervalle)
	}
	return nil
}

// CorrigerIntervalles : ramène à 1 min les intervalles de collecte plus
// longs déjà enregistrés (revue du 19/12, SPEC § 245 ; l'interface
// acceptait jusqu'à 5 min). Appelé au démarrage du serveur ; chaque
// changement a sa ligne d'audit (par « mirador »). Renvoie les portées
// corrigées.
func CorrigerIntervalles(ctx context.Context, db *sql.DB, maintenant time.Time) ([]string, error) {
	portees, err := porteesTropLentes(ctx, db)
	if err != nil {
		return nil, err
	}
	for _, p := range portees {
		if err := ModifierConfig(ctx, db, p, func(m map[string]any) { m["intervalle"] = "1m" }, "mirador", maintenant); err != nil {
			return nil, fmt.Errorf("portée %s : %w", p, err)
		}
	}
	return portees, nil
}

// porteesTropLentes : portées dont l'intervalle de collecte dépasse 1 min.
func porteesTropLentes(ctx context.Context, db *sql.DB) ([]string, error) {
	lignes, err := db.QueryContext(ctx, `SELECT cle, valeur FROM reglages WHERE cle LIKE ? ORDER BY cle`, prefixeConfig+"%")
	if err != nil {
		return nil, err
	}
	defer lignes.Close()
	var portees []string
	for lignes.Next() {
		var cle, valeur string
		if err := lignes.Scan(&cle, &valeur); err != nil {
			return nil, err
		}
		var d struct {
			Intervalle *config.Duree `json:"intervalle"`
		}
		if json.Unmarshal([]byte(valeur), &d) == nil && d.Intervalle != nil &&
			time.Duration(*d.Intervalle) > config.IntervalleMaxUtile {
			portees = append(portees, strings.TrimPrefix(cle, prefixeConfig))
		}
	}
	return portees, lignes.Err()
}

// DefinirConfig enregistre (ou retire, si doc est vide ou « {} ») la
// configuration d'une portée, avec une ligne d'audit.
func DefinirConfig(ctx context.Context, db *sql.DB, portee string, doc []byte, qui string, maintenant time.Time) error {
	if err := ValiderPortee(portee); err != nil {
		return err
	}
	vide := len(bytes.TrimSpace(doc)) == 0
	var normalise []byte
	if !vide {
		var m map[string]json.RawMessage
		if err := json.Unmarshal(doc, &m); err != nil {
			return fmt.Errorf("document JSON illisible : %w", err)
		}
		vide = len(m) == 0
		if !vide {
			var err error
			if normalise, err = json.Marshal(m); err != nil { // clés triées, sans espaces
				return err
			}
			if err := verifierDocument(normalise); err != nil {
				return err
			}
		}
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // sans effet après Commit
	var avant string
	_ = tx.QueryRowContext(ctx, `SELECT valeur FROM reglages WHERE cle = ?`, prefixeConfig+portee).Scan(&avant)
	if vide {
		_, err = tx.ExecContext(ctx, `DELETE FROM reglages WHERE cle = ?`, prefixeConfig+portee)
	} else {
		_, err = tx.ExecContext(ctx, `INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, ?, ?, ?)
			ON CONFLICT(cle) DO UPDATE SET valeur = excluded.valeur, modifie_le = excluded.modifie_le, modifie_par = excluded.modifie_par`,
			prefixeConfig+portee, string(normalise), maintenant.Unix(), qui)
	}
	if err != nil {
		return err
	}
	// Audit sans secret : les mots de passe chiffrés (SNMP, UniFi) sont
	// remplacés par « *** » (audit du 16/11, SPEC § 34), les adresses sont
	// sans identifiants ni requête (exporteurs, SPEC § 304).
	if err := audit(ctx, tx, maintenant.Unix(), qui, "config_agent", portee,
		essais.JSONSansSecret(secrets.MasquerConfig(avant)), essais.JSONSansSecret(secrets.MasquerConfig(string(normalise))), ""); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	SignalerConfig() // agents en attente : nouvelle configuration tout de suite
	return nil
}

// ConfigMachine assemble la configuration d'une machine (défaut, modèles de
// surveillance, groupe, puis machine : la plus précise l'emporte, clé par
// clé) et son ETag.
func ConfigMachine(ctx context.Context, db *sql.DB, machine int64) (doc []byte, etag string, err error) {
	var groupe, typeMachine, nom, site string
	if err := db.QueryRowContext(ctx, `SELECT groupe, type, nom, site FROM machines WHERE id = ?`, machine).Scan(&groupe, &typeMachine, &nom, &site); err != nil {
		return nil, "", err
	}
	portees := []string{"defaut", "modeles"}
	if groupe != "" {
		portees = append(portees, "groupe:"+groupe)
	}
	portees = append(portees, "machine:"+strconv.FormatInt(machine, 10))
	fusion := map[string]json.RawMessage{}
	for _, p := range portees {
		// Modèles de surveillance (SPEC § 24.2) : après le défaut, avant les
		// réglages faits à la main pour le groupe ou la machine.
		if p == "modeles" {
			effs, err := modeles.Effectifs(ctx, db, machine, groupe)
			if err != nil {
				return nil, "", err
			}
			cm, err := modeles.ConfigEffective(effs)
			if err != nil {
				return nil, "", err
			}
			for k, v := range cm {
				fusion[k] = v
			}
			continue
		}
		var valeur string
		err := db.QueryRowContext(ctx, `SELECT valeur FROM reglages WHERE cle = ?`, prefixeConfig+p).Scan(&valeur)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, "", err
		}
		var m map[string]json.RawMessage
		if err := json.Unmarshal([]byte(valeur), &m); err != nil {
			return nil, "", fmt.Errorf("configuration %s abîmée en base : %w", p, err)
		}
		for k, v := range m {
			fusion[k] = v
		}
	}
	// Adresses IP (SPEC § 158) : préfixe et MAC des adresses demandés à
	// toutes les machines quand l'IPAM est activé ; jamais saisi à la main
	// (une valeur venue des réglages est remplacée).
	// Étape 2 (SPEC § 163) : voisins ARP / NDP lus sur les machines non
	// exclues (Réglages › IPAM) ; même règle : posé ici seulement.
	delete(fusion, "ipam")
	delete(fusion, "ipam_voisins")
	delete(fusion, "ipam_dhcp")
	regIpam, errIpam := ipam.Lire(ctx, db)
	if errIpam == nil && regIpam.Actif {
		fusion["ipam"] = json.RawMessage("true")
	}
	if errIpam == nil && regIpam.VoisinsPour(nom) {
		fusion["ipam_voisins"] = json.RawMessage("true")
	}
	// Baux DHCP locaux (SPEC § 167) : source « DHCP » cochée ; l'agent ne lit
	// que des fichiers aux chemins figés, et n'envoie rien s'il n'en trouve pas.
	if errIpam == nil && regIpam.Actif && regIpam.Leazone {
		fusion["ipam_dhcp"] = json.RawMessage("true")
	}
	// Trafic web (SPEC § 219) : posé ici seulement (module coché, machine
	// non exclue) ; jamais saisi à la main.
	for _, k := range []string{"trafic_web", "trafic_web_ignorer", "trafic_web_sans_detail", "trafic_web_adresses",
		"trafic_web_formats", "trafic_web_repli"} {
		delete(fusion, k)
	}
	if typeMachine != "collecteur" {
		if tw := traficweb.PourAgent(ctx, db, machine); tw.Actif {
			fusion["trafic_web"] = json.RawMessage("true")
			if len(tw.Ignorer) > 0 {
				fusion["trafic_web_ignorer"], _ = json.Marshal(tw.Ignorer)
			}
			if tw.SansDetail {
				fusion["trafic_web_sans_detail"] = json.RawMessage("true")
			}
			if tw.Adresses != "" {
				fusion["trafic_web_adresses"], _ = json.Marshal(tw.Adresses)
			}
			if len(tw.Formats) > 0 {
				fusion["trafic_web_formats"], _ = json.Marshal(tw.Formats)
			}
			if len(tw.Repli) > 0 {
				fusion["trafic_web_repli"], _ = json.Marshal(tw.Repli)
			}
		}
	}
	// Module Sauvegardes décoché (SPEC § 236.9) : posé ici seulement, jamais
	// saisi à la main ; l'agent Windows ne lit plus les journaux de Windows
	// Server Backup et de Veeam.
	delete(fusion, "sans_sauvegardes")
	if typeMachine != "collecteur" && SauvegardesCoupees(ctx, db) {
		fusion["sans_sauvegardes"] = json.RawMessage("true")
	}
	// Collecteur (SPEC § 23.13) : la liste de ses équipements est posée par
	// le serveur (rattachements de l'interface), jamais saisie à la main.
	if typeMachine == "collecteur" {
		if fusion["collecteur"], err = configCollecteur(ctx, db, machine, fusion["collecteur"]); err != nil {
			return nil, "", err
		}
		if errIpam == nil {
			if fusion["collecteur"], err = avecPingIPAM(ctx, db, fusion["collecteur"], site, regIpam); err != nil {
				return nil, "", err
			}
		}
	}
	if doc, err = json.Marshal(fusion); err != nil {
		return nil, "", err
	}
	// Défense en profondeur : un document qui ne passerait pas chez l'agent
	// n'est pas envoyé (l'agent le refuserait de toute façon).
	if err := verifierDocument(doc); err != nil {
		return nil, "", fmt.Errorf("configuration fusionnée invalide : %w", err)
	}
	h := sha256.Sum256(doc)
	return doc, `"` + hex.EncodeToString(h[:16]) + `"`, nil
}

func (f *Flotte) config(w http.ResponseWriter, r *http.Request) {
	m, liberer, ok := f.opt.Ingestion.AccueillirLeger(w, r)
	if !ok {
		return
	}
	libere := false
	defer func() {
		if !libere {
			liberer()
		}
	}()
	charger := func() ([]byte, string, error) {
		doc, etag, err := ConfigMachine(r.Context(), f.opt.DB, m.ID)
		if err != nil {
			return nil, "", err
		}
		// Agent d'avant la surveillance (SPEC § 19) ou les éléments (§ 21) :
		// il refuserait tout le document à cause d'une clé qu'il ne connaît
		// pas. On les lui retire.
		if retirer := clesInconnues(capacitesDe(r)); len(retirer) > 0 {
			if doc, etag, err = sansCles(doc, retirer); err != nil {
				return nil, "", err
			}
		}
		// Collecteur d'avant les sondes de services (SPEC § 48) : il
		// refuserait la clé collecteur.services ; on la lui retire.
		if m.Type == "collecteur" && !ACapacite(capacitesDe(r), protocole.CapaciteSondes) {
			if doc, etag, err = sansServices(doc); err != nil {
				return nil, "", err
			}
		}
		// Collecteur d'avant le texte interdit des sondes (SPEC § 244) : il
		// refuserait le champ contenu_interdit ; on le retire de ses sondes.
		if m.Type == "collecteur" && !ACapacite(capacitesDe(r), protocole.CapaciteSondesInterdit) {
			if doc, etag, err = sansContenuInterdit(doc, etag); err != nil {
				return nil, "", err
			}
		}
		// Collecteur d'avant le NetFlow (0.6.37, SPEC § 146) : il refuserait
		// la clé collecteur.netflow, donc toute sa configuration (retour à
		// une version précédente). On la lui retire ; le reste est appliqué.
		if m.Type == "collecteur" && !ACapacite(capacitesDe(r), config.CapaciteNetFlow) {
			if doc, etag, err = retirerCleCollecteur(doc, etag, "netflow"); err != nil {
				return nil, "", err
			}
		}
		// Même règle pour Leazone et le scan ping de l'IPAM (SPEC § 163)
		// et pour les exporteurs Prometheus (SPEC § 178) et la découverte
		// des services (SPEC § 197), les cartes de gestion (SPEC § 199) et
		// les hôtes VMware (SPEC § 214.8).
		if m.Type == "collecteur" {
			for _, cle := range []string{config.CapaciteLeazone, config.CapaciteIpamPing, config.CapaciteExporteurs, config.CapaciteDecouverte, config.CapaciteBmc, config.CapaciteVSphere, config.CapaciteSauvegardesAPI} {
				// Ici, la capacité porte le nom de la clé.
				if ACapacite(capacitesDe(r), cle) {
					continue
				}
				if doc, etag, err = retirerCleCollecteur(doc, etag, cle); err != nil {
					return nil, "", err
				}
			}
			// SNMP v1/v2c, niveaux v3 et topologie (SPEC § 214.6) : selon la
			// capacité du collecteur et l'état du module « Schéma réseau ».
			topo := f.opt.Topologie != nil && f.opt.Topologie()
			if doc, etag, err = adapterSNMP(doc, etag, ACapacite(capacitesDe(r), config.CapaciteSNMP2), topo); err != nil {
				return nil, "", err
			}
			// Collecteur d'avant les secours Leazone (SPEC § 164) : il
			// refuserait le champ « leazone.secours » ; il lit le principal seul.
			if !ACapacite(capacitesDe(r), config.CapaciteLeazoneSecours) {
				if doc, etag, err = sansSecoursLeazone(doc, etag); err != nil {
					return nil, "", err
				}
			}
		}
		// Collecteur : mots de passe SNMP déchiffrés pour lui seul, à
		// l'envoi (ils restent chiffrés en base ; même ETag).
		if m.Type == "collecteur" {
			if doc, err = dechiffrerSecretsCollecteur(doc, f.opt.Cle); err != nil {
				return nil, "", err
			}
		}
		return doc, etag, nil
	}
	signal := attenteSignal() // avant la lecture : aucun changement manqué
	signalMachine := attenteSignalMachine(m.ID)
	// Direct (SPEC § 97) : une page qui commence à regarder la machine
	// réveille son agent ; un direct déjà demandé mais pas encore commencé
	// par l'agent est répondu tout de suite.
	var signalDirect <-chan struct{}
	directEnAttente := false
	if f.opt.Direct != nil {
		signalDirect = f.opt.Direct.Signal(m.ID)
		directEnAttente = f.opt.Direct.Reste(m.ID) > 0 && r.Header.Get(protocole.EnteteDirectActif) != "1"
	}
	doc, etag, err := charger()
	if err != nil {
		f.opt.Journal.Error("configuration d'une machine", "machine", m.Nom, "erreur", err)
		erreur(w, http.StatusServiceUnavailable, "configuration indisponible")
		return
	}
	// Demande gardée ouverte (SPEC § 22) : rien de neuf pour cet agent,
	// on attend un changement. La place de décodage de l'ingestion est
	// rendue pendant l'attente (elle ne sert qu'aux envois de données).
	actu := actualisationDe(m.ID)
	vu, _ := strconv.ParseInt(r.Header.Get(protocole.EnteteActualise), 10, 64)
	// « Vérifier maintenant » (SPEC § 127) : seulement pour un agent qui
	// envoie EnteteVerifie (il sait le faire) ; un ancien agent n'est jamais
	// réveillé pour rien.
	_, avecVerif := r.Header[http.CanonicalHeaderKey(protocole.EnteteVerifie)]
	verif := verificationDe(m.ID)
	vuVerif, _ := strconv.ParseInt(r.Header.Get(protocole.EnteteVerifie), 10, 64)
	verifEnAttente := avecVerif && verif > vuVerif
	if avecVerif && vuVerif > 0 { // accusé : le relevé complet est lancé (SPEC § 184)
		noterAccuse(m.ID, vuVerif)
	}
	// Essais de sondes demandés (SPEC § 108) : seulement pour un collecteur
	// qui envoie EnteteSonde (il sait les faire).
	_, avecSonde := r.Header[http.CanonicalHeaderKey(protocole.EnteteSonde)]
	vuSonde, _ := strconv.ParseInt(r.Header.Get(protocole.EnteteSonde), 10, 64)
	essaisEnAttente := func() (int64, []string) {
		if !avecSonde {
			return 0, nil
		}
		return essaisDe(m.ID, vuSonde, time.Now())
	}
	dernierEssai, nomsEssai := essaisEnAttente()
	if attente := lireAttente(r.Header.Get(protocole.EnteteAttendre)); attente > 0 &&
		r.Header.Get("If-None-Match") == etag && actu <= vu && !directEnAttente && len(nomsEssai) == 0 && !verifEnAttente {
		liberer()
		libere = true
		minuterie := time.NewTimer(attente)
		select {
		case <-signal:
		case <-signalMachine:
		case <-signalDirect:
		case <-minuterie.C:
		case <-r.Context().Done():
			// Agent parti, ou arrêt du serveur (contexte de base annulé,
			// web.go). Avant, rien n'était écrit : net/http répondait
			// « 200 » sans corps, et l'agent journalisait « configuration
			// distante illisible : EOF ». Une erreur franche (503) dit ce
			// qui se passe ; un agent parti ne la lit pas (sans effet).
			// SPEC § 183.
			minuterie.Stop()
			w.Header().Set("Retry-After", "5")
			erreur(w, http.StatusServiceUnavailable, "serveur en cours d'arrêt")
			return
		}
		minuterie.Stop()
		// Revue du 28/11 (B9) : la machine a pu être révoquée ou refusée
		// pendant l'attente ; le token est relu en base (sans cache) avant
		// de renvoyer une configuration, qui peut contenir des secrets.
		if m2, err := f.opt.Ingestion.Reverifier(r); err != nil || m2.ID != m.ID {
			if err != nil && !errors.Is(err, ingestion.ErrToken) && !errors.Is(err, ingestion.ErrIP) && !errors.Is(err, ingestion.ErrEmpreinte) {
				erreur(w, http.StatusServiceUnavailable, "configuration indisponible")
				return
			}
			erreur(w, http.StatusUnauthorized, "token refusé")
			return
		}
		if doc, etag, err = charger(); err != nil {
			erreur(w, http.StatusServiceUnavailable, "configuration indisponible")
			return
		}
		actu = actualisationDe(m.ID)
		dernierEssai, nomsEssai = essaisEnAttente()
		verif = verificationDe(m.ID)
	}
	if v := protocole.FormerSonder(dernierEssai, nomsEssai); v != "" {
		w.Header().Set(protocole.EnteteSonder, v)
	}
	w.Header().Set(protocole.EnteteAttente, "1") // ce serveur sait garder la demande ouverte
	if f.opt.Direct != nil {
		if reste := f.opt.Direct.Reste(m.ID); reste > 0 {
			w.Header().Set(protocole.EnteteDirect, strconv.Itoa(reste))
			ecrireModeDirect(w, f.opt.Direct, m.ID)
		}
	}
	if actu > 0 {
		w.Header().Set(protocole.EnteteActualiser, strconv.FormatInt(actu, 10))
	}
	if avecVerif && verif > 0 {
		w.Header().Set(protocole.EnteteVerifier, strconv.FormatInt(verif, 10))
	}
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "no-store")
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(doc)
}
