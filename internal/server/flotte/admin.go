// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/alertes"
	"mirador-stack/internal/server/ingestion"
	"mirador-stack/internal/server/modeles"
	essais "mirador-stack/internal/sondes"
)

// Actions d'administration des machines. Utilisées par les commandes du
// serveur (partie 5) puis par l'interface (étape 5). Chaque action écrit une
// ligne d'audit ; aucun secret n'y figure.
//
// Effet sur un serveur en marche : immédiat pour un token tout neuf ; une
// révocation faite depuis une commande (autre processus) prend effet au plus
// tard après la durée du cache des tokens (60 s).

// PrefixeJeton : jetons d'enrôlement, repérables par les détecteurs de secrets.
const PrefixeJeton = "mirador_enrol_"

// ErrMachineInconnue : aucun machine de ce nom.
var ErrMachineInconnue = errors.New("machine inconnue")

// InfoMachine : ce que montre la liste des machines.
type InfoMachine struct {
	ID                                   int64
	Nom, Type, Statut, Site, Env, Groupe string
	Version, Architecture, VersionCible  string
	IPEnrolement, IPsAutorisees          string
	DerniereIP, MajEssai, MajEchec       string
	VuLe, BattementLe, CreeLe            int64
	TokensActifs                         int
	NomDuJeton                           bool // nom choisi à la création du jeton
	// ParDeploiement : demande faite avec un jeton de déploiement (plusieurs
	// machines) ; montré dans la liste d'attente (revue du 09/12, M3).
	ParDeploiement bool
	Capacites      string // annoncées par l'agent (« surveillance »…)
	DemarrageLe    int64  // démarrage de l'agent
	// Empreinte de la machine (SPEC § 19.8) : dernière reçue, et celle à
	// laquelle le token est lié ('' : pas lié).
	EmpreinteVue, EmpreinteLiee string
	// AdresseVue : adresse du serveur appelée par la machine à la dernière
	// réception (nom d'hôte, port s'il n'est pas 443 ; SPEC § 172).
	AdresseVue string
	// Echange : échange de clés de la liaison de l'agent (« X25519MLKEM768 » ;
	// vide : agent plus ancien ou sans HTTPS, SPEC § 575).
	Echange string
	// CleDouble : nouvelle clé de signature de la machine (SPEC § 581) :
	// empreintes, « aucune », « manuelle » ; vide : agent trop ancien.
	CleDouble string
}

// PostQuantique : la liaison de l'agent résiste à un ordinateur quantique.
func (i InfoMachine) PostQuantique() bool {
	c, ok := protocole.LireEchange(i.Echange)
	return ok && protocole.PostQuantique(c)
}

// Surveillance : l'agent connaît les réglages de surveillance (SPEC § 19).
func (i InfoMachine) Surveillance() bool {
	return ACapacite(i.Capacites, protocole.CapaciteSurveillance)
}

// Systeme : « linux », « windows » ou « freebsd », d'après ce que l'agent annonce.
func (i InfoMachine) Systeme() string { return systemeAgent(i.Capacites) }

// Checks : l'agent fait les checks des modèles (SPEC § 24.10).
func (i InfoMachine) Checks() bool {
	return ACapacite(i.Capacites, protocole.CapaciteChecks)
}

// ChecksImpossibles : types de checks que le système de cette machine ne
// permet pas (Windows, FreeBSD) ; ils ne sont pas envoyés à son agent.
func (i InfoMachine) ChecksImpossibles() map[string]bool {
	return config.TypesCheckImpossibles(systemeAgent(i.Capacites))
}

// Elements : l'agent sait retirer un élément précis et chercher des
// certificats aux chemins ajoutés dans l'interface (SPEC § 21).
func (i InfoMachine) Elements() bool {
	return ACapacite(i.Capacites, protocole.CapaciteElements)
}

// Fichiers : l'agent sait surveiller des fichiers et dossiers choisis (SPEC § 511).
func (i InfoMachine) Fichiers() bool {
	return ACapacite(i.Capacites, protocole.CapaciteFichiers)
}

// CreerJeton fabrique un jeton d'enrôlement à usage unique, valable duree.
// Le jeton n'est affiché qu'une fois ; seule son empreinte est gardée.
func CreerJeton(ctx context.Context, db *sql.DB, duree time.Duration, qui string, maintenant time.Time) (string, error) {
	return CreerJetonEtiquettes(ctx, db, duree, Etiquettes{}, qui, maintenant)
}

// Etiquettes : site, type (env) et groupe d'une machine ; Nom (jeton) :
// nom imposé à la future machine (” = celui qu'elle propose).
type Etiquettes struct {
	Site, Env, Groupe, Nom string
	// TypeMachine : « agent » (défaut) ou « collecteur » (mirador-collector,
	// SPEC § 23.13), choisi par l'admin à la création du jeton.
	TypeMachine string
}

// TypeOuDefaut : type de la machine (agent si vide).
func (e Etiquettes) TypeOuDefaut() string {
	if e.TypeMachine == "" {
		return "agent"
	}
	return e.TypeMachine
}

func (e Etiquettes) verifier() error {
	if t := e.TypeOuDefaut(); t != "agent" && t != "collecteur" {
		return errors.New("type de machine inconnu (agent ou collecteur)")
	}
	if e.Nom != "" && !FormatNom.MatchString(e.Nom) {
		return errors.New("nom de machine invalide (lettres, chiffres, . _ -)")
	}
	for _, v := range []string{e.Site, e.Env, e.Groupe} {
		if !formatEtiquette.MatchString(v) {
			return fmt.Errorf("valeur %q invalide (lettres, chiffres, . _ -)", v)
		}
	}
	return nil
}

// CreerJetonEtiquettes : jeton d'enrôlement qui porte déjà le site, le type
// et le groupe de la future machine (copiés sur elle à sa demande).
func CreerJetonEtiquettes(ctx context.Context, db *sql.DB, duree time.Duration, e Etiquettes, qui string, maintenant time.Time) (string, error) {
	if err := e.verifier(); err != nil {
		return "", err
	}
	if duree < time.Minute || duree > 7*24*time.Hour {
		return "", errors.New("durée de validité entre 1 min et 7 jours")
	}
	return creerJeton(ctx, db, duree, 0, e, qui, maintenant)
}

// Limites d'un jeton de déploiement (SPEC § 170).
const (
	DeploiementMax      = 10000               // machines au plus par jeton
	DeploiementDureeMax = 30 * 24 * time.Hour // validité au plus
)

// CreerJetonDeploiement : jeton valable pour « machines » machines au plus
// (installation en masse : MSI par GPO ou Intune, script). Pas de nom
// imposé (chaque machine garde son nom d'hôte), agents seulement. Chaque
// machine reste « en attente » jusqu'à l'approbation dans l'interface.
func CreerJetonDeploiement(ctx context.Context, db *sql.DB, duree time.Duration, machines int, e Etiquettes, qui string, maintenant time.Time) (string, error) {
	if err := e.verifier(); err != nil {
		return "", err
	}
	if e.Nom != "" {
		return "", errors.New("jeton de déploiement : pas de nom imposé (chaque machine garde le sien)")
	}
	if e.TypeOuDefaut() != "agent" {
		return "", errors.New("jeton de déploiement : agents seulement")
	}
	if machines < 2 || machines > DeploiementMax {
		return "", fmt.Errorf("jeton de déploiement : entre 2 et %d machines", DeploiementMax)
	}
	if duree < time.Minute || duree > DeploiementDureeMax {
		return "", errors.New("durée de validité entre 1 min et 30 jours")
	}
	return creerJeton(ctx, db, duree, machines, e, qui, maintenant)
}

// creerJeton : jeton aléatoire, seule son empreinte est gardée en base.
// machines : 0 = usage unique, sinon jeton de déploiement.
func creerJeton(ctx context.Context, db *sql.DB, duree time.Duration, machines int, e Etiquettes, qui string, maintenant time.Time) (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	jeton := PrefixeJeton + base64.RawURLEncoding.EncodeToString(b)
	em := ingestion.Empreinte(jeton)
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback() //nolint:errcheck // sans effet après Commit
	if e.Nom != "" {
		if err := nomLibre(ctx, tx, e.Nom, 0); err != nil {
			return "", err
		}
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM jetons_enrolement WHERE nom = ? AND utilise_le = 0 AND expire_le > ?`,
			e.Nom, maintenant.Unix()).Scan(&n); err != nil {
			return "", err
		}
		if n > 0 {
			return "", errors.New("un jeton valable existe déjà pour ce nom")
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO jetons_enrolement(empreinte, expire_le, cree_par, cree_le, site, env, groupe, nom, type, utilisations_max) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		em[:], maintenant.Add(duree).Unix(), qui, maintenant.Unix(), e.Site, e.Env, e.Groupe, e.Nom, e.TypeOuDefaut(), machines); err != nil {
		return "", err
	}
	detail := "*** expire " + maintenant.Add(duree).UTC().Format(time.RFC3339)
	if machines > 0 {
		detail += fmt.Sprintf(" (déploiement, %d machines)", machines)
	}
	if err := audit(ctx, tx, maintenant.Unix(), qui, "jeton_cree", "", "", detail, ""); err != nil {
		return "", err
	}
	return jeton, tx.Commit()
}

// TokenCreeLe : date du token actif le plus récent d'une machine (0 :
// aucun token actif). Renouvellement en cours (SPEC § 196) : ni le token
// remis pas encore utilisé, ni l'ancien en délai de grâce ne comptent ;
// il en reste un, celui que la machine utilise.
func TokenCreeLe(ctx context.Context, db *sql.DB, machine int64) (int64, error) {
	var t sql.NullInt64
	err := db.QueryRowContext(ctx, `SELECT max(cree_le) FROM tokens WHERE machine_id = ? AND revoque_le = 0 AND remplace_id = 0 AND expire_le = 0`, machine).Scan(&t)
	return t.Int64, err
}

// ListerMachines : toutes les machines, par nom.
func ListerMachines(ctx context.Context, db *sql.DB) ([]InfoMachine, error) {
	rows, err := db.QueryContext(ctx, `SELECT m.id, m.nom, m.type, m.statut, m.site, m.env, m.groupe, m.version_agent, m.architecture,
		m.version_cible, m.ip_enrolement, m.ips_autorisees, m.derniere_ip, m.maj_essai, m.maj_echec, m.vu_le, m.battement_le, m.cree_le,
		(SELECT count(*) FROM tokens t WHERE t.machine_id = m.id AND t.revoque_le = 0 AND t.remplace_id = 0 AND t.expire_le = 0),
		EXISTS(SELECT 1 FROM jetons_enrolement j WHERE j.machine_id = m.id AND j.nom != ''),
		EXISTS(SELECT 1 FROM jetons_enrolement j WHERE j.machine_id = m.id AND j.parent_id != 0),
		m.capacites, m.demarrage_le, m.empreinte_vue, m.empreinte_liee, m.adresse_vue, m.echange_tls, m.cle_double
		FROM machines m ORDER BY m.nom`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []InfoMachine
	for rows.Next() {
		var i InfoMachine
		if err := rows.Scan(&i.ID, &i.Nom, &i.Type, &i.Statut, &i.Site, &i.Env, &i.Groupe, &i.Version, &i.Architecture,
			&i.VersionCible, &i.IPEnrolement, &i.IPsAutorisees, &i.DerniereIP, &i.MajEssai, &i.MajEchec, &i.VuLe, &i.BattementLe,
			&i.CreeLe, &i.TokensActifs, &i.NomDuJeton, &i.ParDeploiement, &i.Capacites, &i.DemarrageLe,
			&i.EmpreinteVue, &i.EmpreinteLiee, &i.AdresseVue, &i.Echange, &i.CleDouble); err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

// IDMachine renvoie l'identifiant d'une machine par son nom.
func IDMachine(ctx context.Context, db *sql.DB, nom string) (int64, error) {
	var id int64
	err := db.QueryRowContext(ctx, `SELECT id FROM machines WHERE nom = ?`, nom).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrMachineInconnue
	}
	return id, err
}

// changer : modification d'une machine + audit, dans une transaction.
func changer(ctx context.Context, db *sql.DB, nom, qui, action, apres string, maintenant time.Time,
	f func(tx *sql.Tx, id int64) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // sans effet après Commit
	var id int64
	if err := tx.QueryRowContext(ctx, `SELECT id FROM machines WHERE nom = ?`, nom).Scan(&id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrMachineInconnue
		}
		return err
	}
	if err := f(tx, id); err != nil {
		return err
	}
	if err := audit(ctx, tx, maintenant.Unix(), qui, action, nom, "", apres, ""); err != nil {
		return err
	}
	return tx.Commit()
}

// Approuver une machine en attente. avecIP : l'adresse de la demande
// d'enrôlement devient la liste des adresses autorisées (si elle est vide).
func Approuver(ctx context.Context, db *sql.DB, nom string, avecIP bool, qui string, maintenant time.Time) error {
	return changer(ctx, db, nom, qui, "approuver", "approuvee", maintenant, func(tx *sql.Tx, id int64) error {
		if _, err := tx.ExecContext(ctx, `UPDATE machines SET statut = 'approuvee' WHERE id = ?`, id); err != nil {
			return err
		}
		if avecIP {
			_, err := tx.ExecContext(ctx, `UPDATE machines SET ips_autorisees = ip_enrolement WHERE id = ? AND ips_autorisees = ''`, id)
			return err
		}
		return nil
	})
}

// fermerEnrolement : le jeton d'enrôlement déjà utilisé par une machine ne
// redonne plus de token (SPEC § 314). Tout : même une demande approuvée dont
// le token n'a pas encore été pris.
func fermerEnrolement(ctx context.Context, tx *sql.Tx, machine int64, tout bool, maintenant time.Time) error {
	_, err := tx.ExecContext(ctx, `UPDATE jetons_enrolement SET expire_le = min(expire_le, ?1), token_remis_le = max(token_remis_le, 1)
		WHERE machine_id = ?2 AND (token_remis_le > 0 OR ?3)`, maintenant.Unix(), machine, tout)
	return err
}

// Refuser une machine : statut « refusée » et tokens révoqués.
func Refuser(ctx context.Context, db *sql.DB, nom, qui string, maintenant time.Time) error {
	return changer(ctx, db, nom, qui, "refuser", "refusee", maintenant, func(tx *sql.Tx, id int64) error {
		if _, err := tx.ExecContext(ctx, `UPDATE machines SET statut = 'refusee' WHERE id = ?`, id); err != nil {
			return err
		}
		if err := fermerEnrolement(ctx, tx, id, false, maintenant); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE tokens SET revoque_le = ? WHERE machine_id = ? AND revoque_le = 0`, maintenant.Unix(), id)
		return err
	})
}

// Revoquer tous les tokens d'une machine (elle reste approuvée : un nouveau
// token ou un nouvel enrôlement la remet en service).
func Revoquer(ctx context.Context, db *sql.DB, nom, qui string, maintenant time.Time) error {
	return changer(ctx, db, nom, qui, "revoquer", "tokens révoqués", maintenant, func(tx *sql.Tx, id int64) error {
		if err := fermerEnrolement(ctx, tx, id, true, maintenant); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE tokens SET revoque_le = ? WHERE machine_id = ? AND revoque_le = 0`, maintenant.Unix(), id)
		return err
	})
}

// TokenManuel : installation sans enrôlement (comme le script de l'étape 2).
// Crée la machine approuvée si elle n'existe pas, révoque ses anciens tokens
// et renvoie un nouveau token, affiché une seule fois.
func TokenManuel(ctx context.Context, db *sql.DB, nom, qui string, maintenant time.Time) (string, error) {
	if !FormatNom.MatchString(nom) {
		return "", errors.New("nom de machine invalide")
	}
	token, err := NouveauToken()
	if err != nil {
		return "", err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback() //nolint:errcheck // sans effet après Commit
	var id int64
	err = tx.QueryRowContext(ctx, `SELECT id FROM machines WHERE nom = ?`, nom).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		// Ni réservé, ni ancien nom d'une autre machine (SPEC § 319).
		if err := nomLibre(ctx, tx, nom, 0); err != nil {
			return "", err
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO machines(id, nom, statut, cree_le) VALUES (`+idNeuf+`, ?, 'approuvee', ?)`, nom, maintenant.Unix())
		if err != nil {
			return "", err
		}
		if id, err = res.LastInsertId(); err != nil {
			return "", err
		}
	} else if err != nil {
		return "", err
	}
	if err := fermerEnrolement(ctx, tx, id, true, maintenant); err != nil {
		return "", err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE tokens SET revoque_le = ? WHERE machine_id = ? AND revoque_le = 0`, maintenant.Unix(), id); err != nil {
		return "", err
	}
	e := ingestion.Empreinte(token)
	if _, err := tx.ExecContext(ctx, `INSERT INTO tokens(machine_id, empreinte, cree_le) VALUES (?, ?, ?)`, id, e[:], maintenant.Unix()); err != nil {
		return "", err
	}
	if err := audit(ctx, tx, maintenant.Unix(), qui, "token_manuel", nom, "", "***", ""); err != nil {
		return "", err
	}
	return token, tx.Commit()
}

// DefinirIPs : adresses ou préfixes autorisés pour le token de la machine
// (vide = toutes celles admises par nginx).
func DefinirIPs(ctx context.Context, db *sql.DB, nom, liste, qui string, maintenant time.Time) error {
	prefixes, err := ingestion.LireIPs(liste)
	if err != nil {
		return fmt.Errorf("liste d'adresses invalide : %w", err)
	}
	var morceaux []string
	for _, p := range prefixes {
		morceaux = append(morceaux, p.String())
	}
	norme := strings.Join(morceaux, ", ")
	return changer(ctx, db, nom, qui, "ips_autorisees", norme, maintenant, func(tx *sql.Tx, id int64) error {
		_, err := tx.ExecContext(ctx, `UPDATE machines SET ips_autorisees = ? WHERE id = ?`, norme, id)
		return err
	})
}

var formatEtiquette = regexp.MustCompile(`^[A-Za-z0-9._-]{0,63}$`)

// LierEmpreinte lie le token de la machine à l'empreinte qu'elle envoie en ce
// moment (lier = true), ou retire ce lien. Lié, le token est refusé s'il est
// présenté par une autre machine, ou par un agent trop ancien pour envoyer
// son empreinte.
func LierEmpreinte(ctx context.Context, db *sql.DB, nom string, lier bool, qui string, maintenant time.Time) error {
	if !lier {
		return changer(ctx, db, nom, qui, "machine_empreinte", "non liée", maintenant,
			func(tx *sql.Tx, id int64) error {
				_, err := tx.ExecContext(ctx, `UPDATE machines SET empreinte_liee = '' WHERE id = ?`, id)
				return err
			})
	}
	var vue string
	if err := db.QueryRowContext(ctx, `SELECT empreinte_vue FROM machines WHERE nom = ?`, nom).Scan(&vue); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrMachineInconnue
		}
		return err
	}
	if !ingestion.EmpreinteValide(vue) {
		return errors.New("cette machine n'a pas encore envoyé d'empreinte (agent trop ancien, ou /etc/machine-id absent)")
	}
	return changer(ctx, db, nom, qui, "machine_empreinte", "liée à "+vue[:8]+"…", maintenant,
		func(tx *sql.Tx, id int64) error {
			_, err := tx.ExecContext(ctx, `UPDATE machines SET empreinte_liee = ? WHERE id = ?`, vue, id)
			return err
		})
}

// DefinirEtiquettes : site, env et groupe (groupe = portée de configuration).
func DefinirEtiquettes(ctx context.Context, db *sql.DB, nom, site, env, groupe, qui string, maintenant time.Time) error {
	if err := (Etiquettes{Site: site, Env: env, Groupe: groupe}).verifier(); err != nil {
		return err
	}
	return changer(ctx, db, nom, qui, "etiquettes", "site="+site+" env="+env+" groupe="+groupe, maintenant,
		func(tx *sql.Tx, id int64) error {
			_, err := tx.ExecContext(ctx, `UPDATE machines SET site = ?, env = ?, groupe = ? WHERE id = ?`, site, env, groupe, id)
			return err
		})
}

var errNomInvalide = errors.New("nouveau nom invalide (lettres, chiffres, . _ -)")

// Renommer change le nom d'une machine (étiquette instance / host des
// prochaines données ; l'historique garde l'ancien nom). Appeler ensuite
// Oublier sur le cache des tokens pour un effet immédiat.
func Renommer(ctx context.Context, db *sql.DB, nom, nouveau, qui string, maintenant time.Time) error {
	if !FormatNom.MatchString(nouveau) {
		return errNomInvalide
	}
	err := changer(ctx, db, nom, qui, "renommer", nouveau, maintenant, func(tx *sql.Tx, id int64) error {
		if err := nomLibre(ctx, tx, nouveau, id); err != nil {
			return err
		}
		// L'ancien nom est gardé (historique rattaché au nouveau nom à la
		// lecture), sauf pour une machine encore en attente (aucune donnée).
		// Revenir à un ancien nom l'enlève de la liste.
		var statut string
		if err := tx.QueryRowContext(ctx, `SELECT statut FROM machines WHERE id = ?`, id).Scan(&statut); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM noms_anciens WHERE machine_id = ? AND nom = ?`, id, nouveau); err != nil {
			return err
		}
		if statut != "en_attente" {
			if _, err := tx.ExecContext(ctx, `INSERT INTO noms_anciens(machine_id, nom, jusqu_a) VALUES (?, ?, ?)
				ON CONFLICT(nom) DO UPDATE SET machine_id = excluded.machine_id, jusqu_a = excluded.jusqu_a`, id, nom, maintenant.Unix()); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE machines SET nom = ? WHERE id = ?`, nouveau, id); err != nil {
			return err
		}
		return renommerReferences(ctx, tx, nom, nouveau, maintenant)
	})
	if err == nil {
		SignalerConfig() // collecteur : équipements et relevés au nouveau nom tout de suite
	}
	return err
}

// renommerReferences : les réglages qui désignent une machine par son nom
// suivent le renommage (relecture du 21/11 : renommer un collecteur
// bloquait toutes les sondes, « n'est ni le serveur ni un collecteur
// approuvé » ; une maintenance « machine:ancien » ne faisait plus taire
// les alertes). Dépendances aussi (revue du 27/11) : après le renommage
// du routeur, ses machines dépendantes n'étaient plus tues à sa panne.
func renommerReferences(ctx context.Context, tx *sql.Tx, ancien, nouveau string, maintenant time.Time) error {
	for _, r := range referencesMachine {
		if _, err := tx.ExecContext(ctx, r.renommer, r.prefixe+nouveau, r.prefixe+ancien); err != nil {
			return err
		}
	}
	if err := renommerParNom(ctx, tx, ancien, nouveau); err != nil {
		return err
	}
	if err := reglagesDuNom(ctx, tx, ancien, nouveau); err != nil {
		return err
	}
	// Silences et autres sélecteurs qui nomment la machine (revue du 02/01/2027).
	if err := alertes.SuivreSelecteurs(ctx, tx, alertes.EtiquettesMachine, ancien, nouveau, maintenant); err != nil {
		return err
	}
	return sourdineEtSondes(ctx, tx, func(s *essais.Sonde) bool {
		change := false
		if s.Depuis == ancien && ancien != essais.ServeurLocal {
			s.Depuis, change = nouveau, true
		}
		if s.Machine == ancien {
			s.Machine, change = nouveau, true
		}
		return change
	})
}

// referencesMachine : réglages qui désignent une machine par son nom, en
// UNE liste pour le renommage et la suppression (revue du 16/12, SPEC
// § 230.4 : les deux listes séparées avaient divergé). Requêtes écrites en
// entier (pas de nom de table assemblé).
var referencesMachine = []struct{ prefixe, renommer, oublier string }{
	{"machine:", `UPDATE maintenances SET cible = ? WHERE cible = ?`, `DELETE FROM maintenances WHERE cible = ?`},
	{"", `UPDATE dependances SET parent = ? WHERE parent = ?`, `DELETE FROM dependances WHERE parent = ?`},
	{"machine:", `UPDATE dependances SET enfant = ? WHERE enfant = ?`, `DELETE FROM dependances WHERE enfant = ?`},
	// Paquets en attente et leur date (SPEC § 233) : suivent le nom, pour
	// garder « En attente depuis » après un renommage.
	{"", `UPDATE paquets_attente SET machine = ? WHERE machine = ?`, `DELETE FROM paquets_attente WHERE machine = ?`},
	{"", `UPDATE paquets_suivis SET machine = ? WHERE machine = ?`, `DELETE FROM paquets_suivis WHERE machine = ?`},
	// Sources des webhooks entrants rattachées à la main (SPEC § 256, 274).
	{"", `UPDATE webhooks_entrants_machines SET machine = ? WHERE machine = ?`, `DELETE FROM webhooks_entrants_machines WHERE machine = ?`},
}

// sourdineEtSondes : la sourdine est relue tout de suite (même compteur que
// notif.ecrire) ; les sondes sont changées par f (vrai : modifiée) et
// réécrites si besoin. Réglage des sondes illisible : laissé tel quel
// (signalé ailleurs).
func sourdineEtSondes(ctx context.Context, tx *sql.Tx, f func(*essais.Sonde) bool) error {
	if _, err := tx.ExecContext(ctx, `INSERT INTO generations(nom, valeur) VALUES ('sourdine', 1)
		ON CONFLICT(nom) DO UPDATE SET valeur = valeur + 1`); err != nil {
		return err
	}
	var v string
	err := tx.QueryRowContext(ctx, `SELECT valeur FROM reglages WHERE cle = ?`, cleSondes).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var sondes []essais.Sonde
	if json.Unmarshal([]byte(v), &sondes) != nil {
		return nil
	}
	change := false
	for i := range sondes {
		change = f(&sondes[i]) || change
	}
	if !change {
		return nil
	}
	brut, err := json.Marshal(sondes)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE reglages SET valeur = ? WHERE cle = ?`, string(brut), cleSondes)
	return err
}

// nomsReserves : adresses de l'interface placées sous /machines/ ; une
// machine de ce nom aurait une page inaccessible (/machines/ajouter…).
// « mirador-server » (revue du 28/11, B8) : étiquette instance des mesures
// internes du serveur (server.InstanceServeur, sondes du serveur) ; une
// machine de ce nom mêlerait ses séries aux siennes et pourrait fausser les
// règles qui les lisent. Comparaison sans tenir compte de la casse.
// Les adresses d'avant l'anglais (§ 143) restent réservées.
var nomsReserves = map[string]bool{"add": true, "token": true, "msi": true, "bulk": true, "device": true,
	"ajouter": true, "jeton": true, "equipement": true, "mirador-server": true,
	// « Depuis » des sondes faites par le serveur lui-même (SPEC § 319).
	essais.ServeurLocal: true}

// NomReserve : nom pris par l'interface, refusé pour une machine.
func NomReserve(nom string) bool { return nomsReserves[strings.ToLower(nom)] }

// lecteurLigne : la base ou une transaction.
type lecteurLigne interface {
	QueryRowContext(ctx context.Context, sql string, args ...any) *sql.Row
}

// nomLibre : ni une autre machine, ni l'ancien nom d'une autre machine
// (son historique y est rattaché). sauf = la machine elle-même (0 = aucune).
func nomLibre(ctx context.Context, tx lecteurLigne, nom string, sauf int64) error {
	if NomReserve(nom) {
		return errors.New("ce nom est réservé par l'interface : en choisir un autre")
	}
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM machines WHERE nom = ? AND id != ?`, nom, sauf).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return errors.New("ce nom est déjà pris")
	}
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM noms_anciens WHERE nom = ? AND machine_id != ?`, nom, sauf).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return errors.New("ce nom est l'ancien nom d'une autre machine (son historique y est rattaché)")
	}
	return nil
}

// AnciensNoms : anciens noms d'une machine (du plus récent au plus ancien).
func AnciensNoms(ctx context.Context, db *sql.DB, id int64) ([]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT nom FROM noms_anciens WHERE machine_id = ? ORDER BY jusqu_a DESC`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// NomsAnciens : ancien nom → nom actuel (rattachement de l'historique).
func NomsAnciens(ctx context.Context, db *sql.DB) (map[string]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT a.nom, m.nom FROM noms_anciens a JOIN machines m ON m.id = a.machine_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var ancien, actuel string
		if err := rows.Scan(&ancien, &actuel); err != nil {
			return nil, err
		}
		out[ancien] = actuel
	}
	return out, rows.Err()
}

// Supprimer efface une machine, ses tokens et tout ce qui est rangé sous
// son numéro ou son nom (SPEC § 228). L'historique des métriques et les
// logs sont traités à part, au choix de l'administrateur (console).
func Supprimer(ctx context.Context, db *sql.DB, nom, qui string, maintenant time.Time) error {
	err := changer(ctx, db, nom, qui, "supprimer_machine", "", maintenant, func(tx *sql.Tx, id int64) error {
		// Sondes faites depuis ce collecteur : refus (relecture du 21/11 :
		// sinon plus aucune sonde ne pouvait être enregistrée).
		var v string
		if err := tx.QueryRowContext(ctx, `SELECT valeur FROM reglages WHERE cle = ?`, cleSondes).Scan(&v); err == nil {
			var sondes []essais.Sonde
			if json.Unmarshal([]byte(v), &sondes) == nil {
				n := 0
				for _, s := range sondes {
					if s.Depuis == nom && nom != essais.ServeurLocal {
						n++
					}
				}
				if n > 0 {
					return fmt.Errorf("%d sonde(s) faite(s) depuis %s : les faire depuis un autre collecteur ou les retirer d'abord (page Sondes)", n, nom)
				}
			}
		}
		// Anciens noms lus AVANT la suppression (la cascade les efface) : les
		// tâches, adresses SSH et changements rangés sous un ancien nom
		// partent aussi (revue du 16/12, SPEC § 230.2).
		noms, err := nomsAnciensDe(ctx, tx, id)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM machines WHERE id = ?`, id); err != nil {
			return err
		}
		if err := oublierRestes(ctx, tx, id); err != nil {
			return err
		}
		if err := oublierReferences(ctx, tx, nom); err != nil {
			return err
		}
		for _, n := range append(noms, nom) {
			if err := oublierParNom(ctx, tx, n); err != nil {
				return err
			}
			if err := relevesDuNom(ctx, tx, n, ""); err != nil {
				return err
			}
			// Nom réutilisé plus tard : voir CoupuresNoms.
			if _, err := tx.ExecContext(ctx, `INSERT INTO noms_supprimes(nom, le) VALUES (?, ?)
				ON CONFLICT (nom) DO UPDATE SET le = max(le, excluded.le)`, n, maintenant.UnixMilli()); err != nil {
				return err
			}
		}
		return nil
	})
	if err == nil {
		SignalerConfig() // collecteur : plus de relevé de cet équipement
	}
	return err
}

// CoupuresNoms : noms de machines supprimées et date de leur suppression
// (ms). Ce qui a été gardé sous ces noms avant cette date (métriques, logs,
// alertes passées) appartient à l'ancienne machine : un compte limité à un
// site ou à un groupe ne le voit pas, même si le nom resservait dans son
// périmètre (SPEC § 316).
func CoupuresNoms(ctx context.Context, db *sql.DB) (map[string]int64, error) {
	rows, err := db.QueryContext(ctx, `SELECT nom, le FROM noms_supprimes`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var nom string
		var le int64
		if err := rows.Scan(&nom, &le); err != nil {
			return nil, err
		}
		out[nom] = le
	}
	return out, rows.Err()
}

// nomsAnciensDe : anciens noms de la machine (renommages).
func nomsAnciensDe(ctx context.Context, tx *sql.Tx, id int64) ([]string, error) {
	rows, err := tx.QueryContext(ctx, `SELECT nom FROM noms_anciens WHERE machine_id = ?`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// oublierReferences : pendant de renommerReferences pour une suppression
// (revue du 16/12, SPEC § 230.2). Maintenances « machine:NOM » et
// dépendances où la machine est parent ou enfant : retirées (sinon une
// nouvelle machine du même nom en hériterait). Sondes rattachées à la
// machine : gardées mais détachées (réglage de l'utilisateur, comme les
// tâches « ping »).
func oublierReferences(ctx context.Context, tx *sql.Tx, nom string) error {
	for _, r := range referencesMachine {
		if _, err := tx.ExecContext(ctx, r.oublier, r.prefixe+nom); err != nil {
			return err
		}
	}
	if err := reglagesDuNom(ctx, tx, nom, ""); err != nil {
		return err
	}
	return sourdineEtSondes(ctx, tx, func(s *essais.Sonde) bool {
		if s.Machine != nom {
			return false
		}
		s.Machine = ""
		return true
	})
}

// oublierParNom : ce qui est rangé sous le NOM de la machine (pas son
// numéro), dans la même transaction que la suppression (SPEC § 228.1) :
//   - tâches planifiées lues par l'agent et leurs exécutions (une tâche
//     « ping », créée à la main, est gardée mais détachée de la machine) ;
//   - adresses SSH vues et adresses SSH « connues » propres à la machine
//     (celles valables pour toutes les machines restent) ;
//   - historique des changements (paquets, noyau, redémarrages…) et son
//     état de comparaison (clés « type|machine|… »).
//
// Avant, ces lignes restaient : une nouvelle machine du même nom en
// héritait (anciennes tâches « en retard », anciennes adresses SSH).
func oublierParNom(ctx context.Context, tx *sql.Tx, nom string) error {
	for _, r := range []struct {
		sql  string
		args []any
	}{
		// Exécutions des tâches suivies ou non (clé « machine|source|nom »).
		{`DELETE FROM taches_executions WHERE ` + conditionCleTache, []any{nom}},
		{`DELETE FROM taches WHERE machine = ? AND source != 'ping'`, []any{nom}},
		{`UPDATE taches SET machine = '' WHERE machine = ? AND source = 'ping'`, []any{nom}},
		{`DELETE FROM ssh_adresses WHERE machine = ?`, []any{nom}},
		{`DELETE FROM ssh_connues WHERE machine = ?`, []any{nom}},
		{`DELETE FROM changements WHERE machine = ?`, []any{nom}},
		{`DELETE FROM cyber_points WHERE machine = ?`, []any{nom}},
		{`DELETE FROM cyber_evenements WHERE machine = ?`, []any{nom}},
		{`DELETE FROM ssh_habitudes WHERE machine = ?`, []any{nom}},
		// Clé « type|machine » ou « type|machine|… » : le 2e morceau seul.
		{`DELETE FROM changements_etat WHERE substr(cle, instr(cle, '|') + 1) = ?
			OR substr(cle, instr(cle, '|') + 1, length(?) + 1) = ? || '|'`, []any{nom, nom, nom}},
	} {
		if _, err := tx.ExecContext(ctx, r.sql, r.args...); err != nil {
			return err
		}
	}
	return nil
}

// idNeuf : numéro d'une nouvelle machine, jamais déjà donné (migration
// 0054 ; SPEC § 181, revue du 10/12). Un déclencheur refuse en base toute
// création qui reprendrait un numéro.
const idNeuf = `(SELECT dernier + 1 FROM machines_ids)`

// oublierRestes : ce qui est rangé sous le numéro d'une machine supprimée
// sans clé étrangère « ON DELETE CASCADE » : sa configuration d'agent (avec
// les secrets chiffrés d'un collecteur), ses modèles et seuils, ses pannes.
// Même transaction que la suppression (SPEC § 181, revue du 10/12 : une
// nouvelle machine qui reprenait le numéro en héritait).
func oublierRestes(ctx context.Context, tx *sql.Tx, id int64) error {
	portee := modeles.PorteeMachine(id) // « machine:<id> »
	for _, r := range []struct {
		sql string
		arg any
	}{
		{`DELETE FROM reglages WHERE cle = ?`, prefixeConfig + portee},
		{`DELETE FROM modeles_attribues WHERE portee = ?`, portee},
		{`DELETE FROM pannes WHERE machine_id = ?`, id},
		{`DELETE FROM coupures_envoi WHERE machine_id = ?`, id},
		{`DELETE FROM incidents_agent WHERE machine_id = ?`, id},
	} {
		if _, err := tx.ExecContext(ctx, r.sql, r.arg); err != nil {
			return err
		}
	}
	return nil
}
