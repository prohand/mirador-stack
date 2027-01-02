// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/agent/distant"
	"mirador-stack/internal/protocole"
)

// Surveillance choisie dans l'interface (SPEC.md § 19) : ce que chaque
// machine envoie ou non. Les choix sont des clés de la configuration distante
// (valeurs typées, jamais de commande), le plus souvent à la portée de la
// machine.

// clesSurveillance : clés apparues avec la surveillance. Un agent plus ancien
// refuserait un document qui en contient une (champ inconnu) : elles ne sont
// envoyées qu'aux agents qui annoncent la capacité « surveillance ».
var clesSurveillance = map[string]bool{
	"temperatures": true, "docker_metriques": true, "ventilateurs": true, "zfs": true, "mdraid": true,
	"systemd_validation": true, "systemd_surveiller": true,
	"envoyer_pare_feu": true, "envoyer_smart": true, "envoyer_certificats": true,
}

// CleSurveillance dit si une clé demande un agent qui connaît la surveillance.
func CleSurveillance(cle string) bool { return clesSurveillance[cle] }

// clesElements : éléments choisis un par un (SPEC.md § 21), envoyés
// seulement aux agents qui annoncent la capacité « elements ».
var clesElements = map[string]bool{
	"ignorer_disques": true, "ignorer_interfaces": true, "ignorer_montages": true,
	"certificats_ajout": true, "certificats_ignorer": true,
}

// clesFichiers : fichiers et dossiers à surveiller (SPEC § 511), envoyés
// seulement aux agents qui annoncent la capacité « f ».
var clesFichiers = map[string]bool{"fichiers_surveilles": true}

// clesProxmox : réglages des nœuds Proxmox (SPEC.md § 23.7), envoyés
// seulement aux agents qui annoncent la capacité « proxmox ».
var clesProxmox = map[string]bool{"proxmox_disques": true}

// clesChecks : checks des modèles (SPEC.md § 24.10), envoyés seulement aux
// agents qui annoncent la capacité « checks ».
var clesChecks = map[string]bool{"checks": true}

// clesCollecteur : réglages de mirador-collector (SPEC § 23.13), envoyés
// seulement à un binaire qui annonce la capacité « collecteur ».
var clesCollecteur = map[string]bool{"collecteur": true}

// clesIpam : adresses IP (SPEC § 158), posé par le serveur quand l'IPAM est
// activé, envoyé seulement aux agents qui annoncent la capacité « ipam ».
var clesIpam = map[string]bool{"ipam": true}

// clesIpamVoisins : voisins ARP / NDP (SPEC § 163), envoyé seulement aux
// agents et collecteurs qui annoncent la capacité « ipam_voisins ».
var clesIpamVoisins = map[string]bool{"ipam_voisins": true}

// clesIpamDhcp : baux DHCP locaux (SPEC § 167), envoyé seulement aux agents
// qui annoncent la capacité « ipam_dhcp ».
var clesIpamDhcp = map[string]bool{"ipam_dhcp": true}

// clesTraficWeb : journaux d'accès des serveurs web (SPEC § 219), envoyés
// seulement aux agents qui annoncent la capacité « web ».
var clesTraficWeb = map[string]bool{"trafic_web": true, "trafic_web_ignorer": true,
	"trafic_web_sans_detail": true, "trafic_web_adresses": true, "trafic_web_formats": true, "trafic_web_repli": true}

// clesSauvegardes : module Sauvegardes décoché (SPEC § 236.9), envoyé
// seulement aux agents Windows qui annoncent la capacité « sauvegardes ».
var clesSauvegardes = map[string]bool{"sans_sauvegardes": true}

// clesProxy : proxy sortant (SPEC § 174), envoyé seulement aux agents qui
// annoncent la capacité « proxy ».
var clesProxy = map[string]bool{"proxy": true}

// Jusqu'à 400 caractères (0.7.2) : place pour les capacités à venir ; les
// binaires restent sous 100 pour les serveurs plus anciens.
var formatCapacites = regexp.MustCompile(`^[a-z0-9,_-]{0,400}$`)

// capacitesDe lit l'en-tête X-Mirador-Capacites (vide pour un ancien agent).
func capacitesDe(r *http.Request) string {
	c := strings.ToLower(strings.TrimSpace(r.Header.Get(protocole.EnteteCapacites)))
	if !formatCapacites.MatchString(c) {
		return ""
	}
	return c
}

// ACapacite cherche une capacité dans la liste « a,b,c ».
func ACapacite(liste, capacite string) bool {
	for _, c := range strings.Split(liste, ",") {
		if c == capacite {
			return true
		}
	}
	return false
}

// systemeAgent : système de l'agent (comme runtime.GOOS), déduit de ses
// capacités. Tous annoncent « checks » ; « proxmox » n'existe que sous
// Linux et « sauvegardes » que sous Windows (SPEC § 236.9). Un agent Windows
// d'avant ce dernier réglage passe pour un FreeBSD : comme avant, il est à
// mettre à jour.
func systemeAgent(capacites string) string {
	switch {
	case ACapacite(capacites, protocole.CapaciteSauvegardes):
		return "windows"
	case ACapacite(capacites, protocole.CapaciteChecks) && !ACapacite(capacites, protocole.CapaciteProxmox) &&
		!ACapacite(capacites, protocole.CapaciteElements) && !ACapacite(capacites, protocole.CapaciteCollecteur):
		return "freebsd"
	}
	return "linux"
}

// sansChecksImpossibles : retire les checks que le système de l'agent ne
// permet pas (revue du 25/12) : ils sonnaient sans raison, et un chemin
// « /… » faisait refuser toute la configuration à un agent Windows. Document
// sans ces checks : rendu tel quel, avec son ETag.
func sansChecksImpossibles(doc []byte, etag, systeme string) ([]byte, string, error) {
	impossibles := config.TypesCheckImpossibles(systeme)
	if len(impossibles) == 0 {
		return doc, etag, nil
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(doc, &m); err != nil {
		return nil, "", err
	}
	var checks []config.Check
	if brut, ok := m["checks"]; !ok || json.Unmarshal(brut, &checks) != nil {
		return doc, etag, nil
	}
	gardes := slices.DeleteFunc(slices.Clone(checks), func(c config.Check) bool { return impossibles[c.Type] })
	if len(gardes) == len(checks) {
		return doc, etag, nil
	}
	delete(m, "checks")
	if len(gardes) > 0 {
		brut, err := json.Marshal(gardes)
		if err != nil {
			return nil, "", err
		}
		m["checks"] = brut
	}
	out, err := json.Marshal(m)
	if err != nil {
		return nil, "", err
	}
	h := sha256.Sum256(out)
	return out, `"` + hex.EncodeToString(h[:16]) + `"`, nil
}

// clesInconnues : clés que l'agent ne comprendrait pas, d'après ses capacités.
func clesInconnues(capacites string) map[string]bool {
	out := map[string]bool{}
	if !ACapacite(capacites, protocole.CapaciteSurveillance) {
		for k := range clesSurveillance {
			out[k] = true
		}
	}
	if !ACapacite(capacites, protocole.CapaciteElements) {
		for k := range clesElements {
			out[k] = true
		}
	}
	if !ACapacite(capacites, protocole.CapaciteFichiers) {
		for k := range clesFichiers {
			out[k] = true
		}
	}
	if !ACapacite(capacites, protocole.CapaciteProxmox) {
		for k := range clesProxmox {
			out[k] = true
		}
	}
	if !ACapacite(capacites, protocole.CapaciteChecks) {
		for k := range clesChecks {
			out[k] = true
		}
	}
	if !ACapacite(capacites, protocole.CapaciteCollecteur) {
		for k := range clesCollecteur {
			out[k] = true
		}
	}
	if !ACapacite(capacites, protocole.CapaciteIpam) {
		for k := range clesIpam {
			out[k] = true
		}
	}
	if !ACapacite(capacites, protocole.CapaciteIpamVoisins) {
		for k := range clesIpamVoisins {
			out[k] = true
		}
	}
	if !ACapacite(capacites, protocole.CapaciteIpamDhcp) {
		for k := range clesIpamDhcp {
			out[k] = true
		}
	}
	if !ACapacite(capacites, protocole.CapaciteProxy) {
		for k := range clesProxy {
			out[k] = true
		}
	}
	if !ACapacite(capacites, protocole.CapaciteSauvegardes) {
		for k := range clesSauvegardes {
			out[k] = true
		}
	}
	if !ACapacite(capacites, protocole.CapaciteTraficWeb) {
		for k := range clesTraficWeb {
			out[k] = true
		}
	}
	return out
}

// sansCles retire des clés d'une configuration fusionnée et recalcule son
// ETag (agent trop ancien pour les comprendre).
func sansCles(doc []byte, retirer map[string]bool) ([]byte, string, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(doc, &m); err != nil {
		return nil, "", err
	}
	for k := range m {
		if retirer[k] {
			delete(m, k)
		}
	}
	out, err := json.Marshal(m)
	if err != nil {
		return nil, "", err
	}
	h := sha256.Sum256(out)
	return out, `"` + hex.EncodeToString(h[:16]) + `"`, nil
}

// ConfigEffective : configuration distante d'une machine, toutes portées
// fusionnées (nil = valeur par défaut de l'agent).
func ConfigEffective(ctx context.Context, db *sql.DB, machine int64) (*distant.ConfigDistante, error) {
	doc, _, err := ConfigMachine(ctx, db, machine)
	if err != nil {
		return nil, err
	}
	return distant.Decoder(bytes.NewReader(doc))
}

// LireConfigPortee : configuration réglée pour une portée (vide si rien).
func LireConfigPortee(ctx context.Context, db *sql.DB, portee string) (map[string]any, error) {
	if err := ValiderPortee(portee); err != nil {
		return nil, err
	}
	var valeur string
	err := db.QueryRowContext(ctx, `SELECT valeur FROM reglages WHERE cle = ?`, prefixeConfig+portee).Scan(&valeur)
	if err == sql.ErrNoRows {
		return map[string]any{}, nil
	}
	if err != nil {
		return nil, err
	}
	m := map[string]any{}
	dec := json.NewDecoder(strings.NewReader(valeur))
	dec.UseNumber()
	return m, dec.Decode(&m)
}

// ModifierConfig lit la configuration d'une portée, laisse « changer » la
// modifier clé par clé (nil = retirer la clé), puis l'enregistre avec les
// mêmes contrôles et la même ligne d'audit que DefinirConfig.
func ModifierConfig(ctx context.Context, db *sql.DB, portee string, changer func(m map[string]any), qui string, maintenant time.Time) error {
	return ModifierConfigSi(ctx, db, portee, func(m map[string]any) error { changer(m); return nil }, qui, maintenant)
}

var verrouConfig sync.Mutex

// ModifierConfigSi : comme ModifierConfig, mais rien n'est enregistré si
// « changer » renvoie une erreur (relecture du 21/11 : une saisie refusée
// pouvait écrire un document à moitié changé, avec sa ligne d'audit).
// Un seul changement à la fois : sinon deux pages qui règlent deux parties de
// la même configuration s'effaçaient l'une l'autre (revue du 02/01). « changer »
// ne doit donc pas appeler ModifierConfig.
func ModifierConfigSi(ctx context.Context, db *sql.DB, portee string, changer func(m map[string]any) error, qui string, maintenant time.Time) error {
	if err := ValiderPortee(portee); err != nil {
		return err
	}
	verrouConfig.Lock()
	defer verrouConfig.Unlock()
	var valeur string
	err := db.QueryRowContext(ctx, `SELECT valeur FROM reglages WHERE cle = ?`, prefixeConfig+portee).Scan(&valeur)
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	m := map[string]any{}
	if valeur != "" {
		dec := json.NewDecoder(strings.NewReader(valeur))
		dec.UseNumber() // les nombres sont réécrits tels quels
		if err := dec.Decode(&m); err != nil {
			return err
		}
	}
	if err := changer(m); err != nil {
		return err
	}
	for k, v := range m {
		if v == nil {
			delete(m, k)
		}
	}
	doc, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return DefinirConfig(ctx, db, portee, doc, qui, maintenant)
}

// sansServices : retire collecteur.services (collecteur qui n'annonce pas
// la capacité « sondes », SPEC § 48) et recalcule l'ETag.
func sansServices(doc []byte) ([]byte, string, error) {
	return sansCleCollecteur(doc, "services")
}

// retirerCleCollecteur : comme sansCleCollecteur, mais un document sans
// cette clé est rendu tel quel, avec son ETag (un ancien collecteur ne
// recharge pas sa configuration pour rien).
func retirerCleCollecteur(doc []byte, etag, cle string) ([]byte, string, error) {
	var m struct {
		Collecteur map[string]json.RawMessage `json:"collecteur"`
	}
	if err := json.Unmarshal(doc, &m); err != nil {
		return nil, "", err
	}
	if _, ok := m.Collecteur[cle]; !ok {
		return doc, etag, nil
	}
	return sansCleCollecteur(doc, cle)
}

// sansSynology : retire les NAS Synology (SPEC § 628) de
// collecteur.sauvegardes_api, pour un collecteur qui ne les connaît pas ; les
// autres serveurs de sauvegarde sont gardés. ETag recalculé.
func sansSynology(doc []byte, etag string) ([]byte, string, error) {
	var m, c map[string]json.RawMessage
	if err := json.Unmarshal(doc, &m); err != nil {
		return nil, "", err
	}
	var liste []map[string]any
	if json.Unmarshal(m["collecteur"], &c) != nil || json.Unmarshal(c[config.CapaciteSauvegardesAPI], &liste) != nil {
		return doc, etag, nil // pas de collecteur, ou aucun serveur de sauvegarde
	}
	garde := slices.DeleteFunc(slices.Clone(liste), func(e map[string]any) bool { return e["logiciel"] == config.LogicielSynology })
	switch len(garde) {
	case len(liste):
		return doc, etag, nil
	case 0:
		return retirerCleCollecteur(doc, etag, config.CapaciteSauvegardesAPI)
	}
	var err error
	if c[config.CapaciteSauvegardesAPI], err = json.Marshal(garde); err != nil {
		return nil, "", err
	}
	if m["collecteur"], err = json.Marshal(c); err != nil {
		return nil, "", err
	}
	out, err := json.Marshal(m)
	if err != nil {
		return nil, "", err
	}
	h := sha256.Sum256(out)
	return out, `"` + hex.EncodeToString(h[:16]) + `"`, nil
}

// sansSecoursLeazone : retire collecteur.leazone.secours (serveurs de
// secours du cluster Leazone, SPEC § 164) pour un collecteur qui ne les
// connaît pas ; le reste de « leazone » est gardé. ETag recalculé.
func sansSecoursLeazone(doc []byte, etag string) ([]byte, string, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(doc, &m); err != nil {
		return nil, "", err
	}
	var c map[string]json.RawMessage
	if brut, ok := m["collecteur"]; !ok || json.Unmarshal(brut, &c) != nil {
		return doc, etag, nil
	}
	var l map[string]json.RawMessage
	if brut, ok := c["leazone"]; !ok || json.Unmarshal(brut, &l) != nil {
		return doc, etag, nil
	}
	if _, ok := l["secours"]; !ok {
		return doc, etag, nil
	}
	delete(l, "secours")
	var err error
	if c["leazone"], err = json.Marshal(l); err != nil {
		return nil, "", err
	}
	if m["collecteur"], err = json.Marshal(c); err != nil {
		return nil, "", err
	}
	out, err := json.Marshal(m)
	if err != nil {
		return nil, "", err
	}
	h := sha256.Sum256(out)
	return out, `"` + hex.EncodeToString(h[:16]) + `"`, nil
}

// sansContenuInterdit : retire contenu_interdit des sondes de
// collecteur.services (collecteur d'avant SPEC § 244). Document sans ce
// champ : rendu tel quel, avec son ETag.
func sansContenuInterdit(doc []byte, etag string) ([]byte, string, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(doc, &m); err != nil {
		return nil, "", err
	}
	var c map[string]json.RawMessage
	if brut, ok := m["collecteur"]; !ok || json.Unmarshal(brut, &c) != nil {
		return doc, etag, nil
	}
	var services []map[string]json.RawMessage
	if brut, ok := c["services"]; !ok || json.Unmarshal(brut, &services) != nil {
		return doc, etag, nil
	}
	change := false
	for _, s := range services {
		if _, ok := s["contenu_interdit"]; ok {
			delete(s, "contenu_interdit")
			change = true
		}
	}
	if !change {
		return doc, etag, nil
	}
	var err error
	if c["services"], err = json.Marshal(services); err != nil {
		return nil, "", err
	}
	if m["collecteur"], err = json.Marshal(c); err != nil {
		return nil, "", err
	}
	out, err := json.Marshal(m)
	if err != nil {
		return nil, "", err
	}
	h := sha256.Sum256(out)
	return out, `"` + hex.EncodeToString(h[:16]) + `"`, nil
}

// sansCleCollecteur : retire collecteur.<cle> (réglage qu'un collecteur
// plus ancien ne connaît pas : il refuserait toute sa configuration) et
// recalcule l'ETag.
func sansCleCollecteur(doc []byte, cle string) ([]byte, string, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(doc, &m); err != nil {
		return nil, "", err
	}
	if brut, ok := m["collecteur"]; ok {
		var c map[string]json.RawMessage
		if err := json.Unmarshal(brut, &c); err != nil {
			return nil, "", err
		}
		if _, ok := c[cle]; ok {
			delete(c, cle)
			nouveau, err := json.Marshal(c)
			if err != nil {
				return nil, "", err
			}
			m["collecteur"] = nouveau
		}
	}
	out, err := json.Marshal(m)
	if err != nil {
		return nil, "", err
	}
	h := sha256.Sum256(out)
	return out, `"` + hex.EncodeToString(h[:16]) + `"`, nil
}

// adapterSNMP : relevés SNMP envoyés à un collecteur (SPEC § 214.6).
//   - nouveau (snmp2) : « topologie » posé sur chaque relevé si le module
//     « Schéma réseau » est actif ;
//   - ancien : seuls les relevés v3 authPriv aux protocoles qu'il connaît
//     lui sont envoyés (il refuserait toute sa configuration sinon), sans
//     topologie.
//
// ETag recalculé seulement si le document change.
func adapterSNMP(doc []byte, etag string, nouveau, onduleur, topologie bool) ([]byte, string, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(doc, &m); err != nil {
		return nil, "", err
	}
	var c map[string]json.RawMessage
	if brut, ok := m["collecteur"]; !ok || json.Unmarshal(brut, &c) != nil {
		return doc, etag, nil
	}
	brutS, ok := c["snmp"]
	if !ok {
		return doc, etag, nil
	}
	var cibles []map[string]any
	if err := json.Unmarshal(brutS, &cibles); err != nil {
		return nil, "", err
	}
	change := false
	garde := cibles[:0]
	for _, x := range cibles {
		// Préréglage inconnu du collecteur : il refuserait tout (SPEC § 437).
		if x["prereglage"] == "onduleur" && !onduleur {
			change = true
			continue
		}
		if nouveau {
			if topologie {
				x["topologie"] = true
				change = true
			}
			garde = append(garde, x)
			continue
		}
		v, _ := x["version"].(string)
		n, _ := x["niveau"].(string)
		a, _ := x["auth"].(string)
		p, _ := x["chiffrement"].(string)
		if (v == "" || v == config.SNMPv3) && (n == "" || n == config.AuthPriv) &&
			slices.Contains(config.AncienAuthSNMP, a) && slices.Contains(config.AncienChiffrementSNMP, p) {
			delete(x, "version")
			delete(x, "niveau")
			garde = append(garde, x)
		}
		change = true
	}
	if !change {
		return doc, etag, nil
	}
	var err error
	if len(garde) == 0 {
		delete(c, "snmp")
	} else if c["snmp"], err = json.Marshal(garde); err != nil {
		return nil, "", err
	}
	if m["collecteur"], err = json.Marshal(c); err != nil {
		return nil, "", err
	}
	out, err := json.Marshal(m)
	if err != nil {
		return nil, "", err
	}
	h := sha256.Sum256(out)
	return out, `"` + hex.EncodeToString(h[:16]) + `"`, nil
}
