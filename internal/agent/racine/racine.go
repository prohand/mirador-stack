// SPDX-License-Identifier: GPL-3.0-or-later

// Package racine est l'« assistant root » de mirador-agent (SPEC.md § 6.4).
//
// Certaines mesures demandent les droits root : politique du pare-feu, état
// SMART des disques, certificats rangés dans des dossiers réservés à root
// (/etc/letsencrypt/live, /etc/pve). L'agent principal tourne SANS root : il
// ne peut pas les faire.
//
// Fonctionnement :
//   - une copie du binaire, posée par le script d'installation dans un dossier
//     appartenant à root, est lancée par un timer systemd toutes les 15 min
//     avec l'option -collecte-root ;
//   - elle fait les mesures, avec des programmes et des arguments FIGÉS dans
//     le code, puis écrit un petit fichier JSON dans /run/mirador-agent/
//     (mémoire, pas de disque) et s'arrête ;
//   - l'agent lit ce fichier et envoie les valeurs.
//
// L'assistant n'ouvre aucune connexion réseau (seul échange : l'API locale
// d'Incus / LXD, par son socket Unix, en GET, SPEC § 214.10). L'agent ne le modifie jamais :
// c'est l'assistant lui-même qui se remplace par la version signée de l'agent,
// après avoir revérifié la signature en root (SPEC.md § 22.5 ; refusé avec
// MIRADOR_MAJ_RACINE=non). De la configuration distante, il ne lit que DEUX
// clés, avec des règles strictes : les chemins de certificats ajoutés dans
// l'interface (SPEC.md § 21.3 ; MIRADOR_CERTIFICATS_DISTANTS=non l'en
// empêche) et les fichiers à surveiller (§ 511 ; MIRADOR_FICHIERS_DISTANTS=non).
package racine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/version"
)

// Resultat est le contenu du fichier écrit par l'assistant.
type Resultat struct {
	Version     string       `json:"version"`
	Format      int          `json:"format,omitempty"` // FormatAssistant (0 : assistant d'avant le 12/11)
	Horodatage  time.Time    `json:"horodatage"`
	PareFeu     *PareFeu     `json:"pare_feu,omitempty"`
	Smart       []Disque     `json:"smart,omitempty"`
	SmartLu     time.Time    `json:"smart_lu,omitempty"`
	Certificats *Certificats `json:"certificats,omitempty"`
	Proxmox     *Proxmox     `json:"proxmox,omitempty"` // nœud Proxmox : liste des invités
	// Disques des VM (nœud Proxmox), mesurés à chaque passage, même léger.
	DisquesVM map[string]DisqueVM `json:"disques_vm,omitempty"`
	DisquesLe time.Time           `json:"disques_le,omitempty"`
	// Cluster Proxmox (SPEC § 408, format 14), relu même au passage léger.
	Cluster      *ClusterPVE      `json:"cluster,omitempty"`
	Replications []ReplicationPVE `json:"replications,omitempty"`
	ClusterLe    time.Time        `json:"cluster_le,omitempty"`
	// Tâches Proxmox VE / Proxmox Backup Server (sauvegardes…), SPEC § 80.
	Taches []TacheProxmox `json:"taches,omitempty"`
	// PBS : datastores de Proxmox Backup Server (SPEC § 198, format 8).
	PBS []DatastorePBS `json:"pbs,omitempty"`
	// Invités de libvirt, Incus / LXD et nspawn (SPEC § 214.10, format 9).
	InvitesHV []InviteHV `json:"invites_hv,omitempty"`
	// Fichiers sensibles et réglages de sshd (SPEC § 346, format 11).
	Securite *Securite `json:"securite,omitempty"`
	Erreurs  []string  `json:"erreurs,omitempty"`
	// Bases en fichier, SQLite et DuckDB (SPEC § 427, format 15).
	Bases []BaseFichier `json:"bases,omitempty"`
	// Recherche faite, et programmes que l'assistant n'a pas pu regarder
	// (SPEC § 434) ; nil : recherche coupée, ou assistant plus ancien.
	BasesRefus *int `json:"bases_refus,omitempty"`
	// Place : ce qui remplit les disques, lu la nuit (SPEC § 519).
	Place *Place `json:"place,omitempty"`
	// PlaceEssai : lecture des disques commencée et jamais finie (assistant
	// arrêté en route) : pas de nouvel essai avant la nuit suivante (SPEC § 541).
	PlaceEssai time.Time `json:"place_essai,omitzero"`
}

// TailleMaxFichier borne la lecture du fichier par l'agent.
const TailleMaxFichier = 1 << 20

// periodeSmart : SMART n'est relu que toutes les 30 minutes (l'assistant
// tourne toutes les 15) ; entre-temps, la mesure précédente est reprise.
const periodeSmart = 30 * time.Minute

// Executer fait les mesures demandées par la configuration et écrit le
// fichier de résultat.
func Executer(cfg config.Agent, maintenant time.Time) error {
	if os.Geteuid() != 0 {
		return errors.New("l'assistant doit tourner en root (timer mirador-agent-root)")
	}
	precedent, _ := Lire(cfg.FichierRoot) // mesure SMART précédente, si elle existe
	// Passage « disques » demandé par l'agent (nœud Proxmox) : seulement les
	// disques des VM et le cluster, le reste est repris du dernier passage complet (moins
	// de 20 min ; sinon passage complet). Ni mise à jour ni certificats.
	if precedent != nil && maintenant.Sub(precedent.Horodatage) < 20*time.Minute &&
		demandeDisques(cfg.FichierActualiser, maintenant) {
		r := *precedent
		disques, err := lireDisquesVM()
		if err != nil {
			fmt.Fprintln(os.Stderr, "disques des VM :", err)
		}
		r.DisquesVM, r.DisquesLe = disques, maintenant.UTC()
		for _, err := range mesurerCluster(&r, maintenant) {
			fmt.Fprintln(os.Stderr, err)
		}
		return Ecrire(cfg.FichierRoot, &r)
	}
	var errDistants error
	if cfg.CertificatsDistants && cfg.Serveur != "" && cfg.FichierConfigDistante != "" {
		cfg.CertificatsAjout, _, errDistants = MotifsDistants(cfg.FichierConfigDistante)
	} else {
		cfg.CertificatsAjout = nil
	}
	var errChemins error
	if cfg.FichiersDistants && cfg.Serveur != "" && cfg.FichierConfigDistante != "" {
		cfg.FichiersAjout, errChemins = CheminsDistants(cfg.FichierConfigDistante)
	} else {
		cfg.FichiersAjout = nil
	}
	debut, prog := time.Now(), programmesReels()
	r := mesurerVite(cfg, maintenant, precedent, prog)
	if disques, err := lireDisquesVM(); err != nil {
		r.Erreurs = append(r.Erreurs, "disques des VM : "+err.Error())
	} else if disques != nil {
		r.DisquesVM, r.DisquesLe = disques, maintenant.UTC()
	}
	if errDistants != nil {
		r.Erreurs = append(r.Erreurs, "certificats : "+errDistants.Error())
	}
	if errChemins != nil {
		r.Erreurs = append(r.Erreurs, "fichiers surveillés : "+errChemins.Error())
	}
	// Mise à jour de l'assistant lui-même (SPEC § 22.5) : sert au passage
	// suivant. Le résultat est dans le journal (systemd) et dans root.json.
	if cible, err := os.Executable(); err == nil {
		msg, err := MettreAJourAssistant(cfg, cible)
		if err != nil {
			r.Erreurs = append(r.Erreurs, "mise à jour de l'assistant : "+err.Error())
			fmt.Fprintln(os.Stderr, "mise à jour de l'assistant root refusée :", err)
		} else if msg != "" {
			fmt.Fprintln(os.Stderr, msg)
		}
		// Nouvelle version du script mirador-blocage, s'il est installé ici (SPEC § 616).
		msg, err = PoserScriptBlocage(cfg, cible)
		if err != nil {
			r.Erreurs = append(r.Erreurs, "script mirador-blocage : "+err.Error())
			fmt.Fprintln(os.Stderr, "script mirador-blocage :", err)
		} else if msg != "" {
			fmt.Fprintln(os.Stderr, msg)
		}
	}
	if err := Ecrire(cfg.FichierRoot, r); err != nil {
		return err
	}
	// Ce qui peut attendre un disque muet ou un partage réseau mort : après, le
	// reste est déjà servi (SPEC § 625).
	if mesurerLent(r, cfg, maintenant, prog) {
		if err := Ecrire(cfg.FichierRoot, r); err != nil {
			return err
		}
	}
	// Disques en dernier (SPEC § 519) : la lecture peut durer deux minutes, le
	// reste est déjà servi. Pas au premier passage après un démarrage, ni si ce
	// passage a déjà trop duré : systemd l'arrête au bout de cinq minutes.
	if !cfg.PlaceDisque || precedent == nil || time.Since(debut) > dureeAvantPlace {
		return nil
	}
	return mesurerPlaces(r, maintenant, func() error { return Ecrire(cfg.FichierRoot, r) })
}

// dureeAvantPlace : avec les deux minutes de la lecture des disques, le passage
// tient dans les cinq minutes de systemd (TimeoutStartSec).
const dureeAvantPlace = 150 * time.Second

// Mesurer fait toutes les mesures avec les programmes donnés (remplacés dans les tests).
func Mesurer(cfg config.Agent, maintenant time.Time, precedent *Resultat, prog programmes) *Resultat {
	r := mesurerVite(cfg, maintenant, precedent, prog)
	mesurerLent(r, cfg, maintenant, prog)
	return r
}

// mesurerLent : SMART et datastores PBS. Faux : rien de nouveau à écrire.
func mesurerLent(r *Resultat, cfg config.Agent, maintenant time.Time, prog programmes) bool {
	nouveau := false
	if cfg.Smart && (r.SmartLu.IsZero() || maintenant.Sub(r.SmartLu) >= periodeSmart) {
		disques, err := lireSmart(prog)
		if err != nil {
			r.Erreurs = append(r.Erreurs, "smart : "+err.Error())
		}
		r.Smart, r.SmartLu, nouveau = disques, maintenant.UTC(), true
	}
	// Datastores PBS (SPEC § 198 ; rien hors PBS : configuration absente).
	pbs, err := lireDatastoresPBS()
	if err != nil {
		r.Erreurs = append(r.Erreurs, "datastores PBS : "+err.Error())
	}
	nouveau = nouveau || err != nil || pbs != nil || r.PBS != nil
	r.PBS = pbs
	return nouveau
}

// mesurerVite : tout le reste. SMART et PBS gardent leur mesure précédente en
// attendant mesurerLent.
func mesurerVite(cfg config.Agent, maintenant time.Time, precedent *Resultat, prog programmes) *Resultat {
	r := &Resultat{Version: version.Version, Format: FormatAssistant, Horodatage: maintenant.UTC()}
	if cfg.PareFeu {
		pf, err := lirePareFeu(prog)
		if err != nil {
			r.Erreurs = append(r.Erreurs, "pare-feu : "+err.Error())
		} else {
			r.PareFeu = pf
		}
	}
	if precedent != nil {
		if cfg.Smart {
			r.Smart, r.SmartLu = precedent.Smart, precedent.SmartLu
		}
		r.PBS = precedent.PBS
	}
	if len(cfg.Certificats) > 0 || len(cfg.CertificatsAjout) > 0 {
		r.Certificats = lireCertificats(cfg.Certificats, cfg.CertificatsAjout)
	}
	// Nœud Proxmox : liste des invités (rien ailleurs : /etc/pve absent).
	pve, err := lireProxmox()
	if err != nil {
		r.Erreurs = append(r.Erreurs, "proxmox : "+err.Error())
	}
	couvertureSauvegardes(pve) // VM oubliées (SPEC § 95)
	r.Proxmox = pve
	for _, err := range mesurerCluster(r, maintenant) {
		r.Erreurs = append(r.Erreurs, err.Error())
	}
	// Sauvegardes et tâches Proxmox (rien hors Proxmox : fichiers absents).
	r.Taches = lireTachesProxmox()
	// Hyperviseurs Linux (SPEC § 214.10 ; rien sans eux : dossiers et
	// sockets absents).
	hv, errs := lireHyperviseurs(context.Background())
	for _, err := range errs {
		r.Erreurs = append(r.Erreurs, err.Error())
	}
	r.InvitesHV = hv
	if cfg.Securite {
		r.Securite = lireSecurite("")
		var avant *Traces
		if precedent != nil && precedent.Securite != nil {
			avant = precedent.Securite.Traces
		}
		r.Securite.Traces = lireTraces("", avant, maintenant)
		r.Securite.Controles = controler("", r.Securite, r.Securite.Traces)
		r.Securite.Choisis = lireChoisis("", cheminsSurveilles(cfg))
	}
	if cfg.PlaceDisque && precedent != nil {
		r.Place, r.PlaceEssai = precedent.Place, precedent.PlaceEssai
	}
	if cfg.BasesFichiers {
		var avant []BaseFichier
		if precedent != nil {
			avant = precedent.Bases
		}
		bases, refus, err := lireBasesFichier(dossierProcBases, cfg.BasesChemins, avant, maintenant)
		if err != nil {
			r.Erreurs = append(r.Erreurs, "bases en fichier : "+err.Error())
		}
		r.Bases, r.BasesRefus = bases, &refus
	}
	return r
}

// Ecrire enregistre le résultat de façon atomique (fichier temporaire puis
// renommage) : l'agent ne lit jamais un fichier à moitié écrit.
// Droits : 0640, groupe de l'agent (hérité du dossier /run/mirador-agent,
// créé en 2750 root:mirador-agent par tmpfiles.d : voir le script).
func Ecrire(chemin string, r *Resultat) error {
	donnees, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if len(donnees) > TailleMaxFichier {
		return fmt.Errorf("résultat trop gros (%d octets)", len(donnees))
	}
	dir := filepath.Dir(chemin)
	tmp, err := os.CreateTemp(dir, ".root-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // sans effet après le renommage
	if _, err := tmp.Write(donnees); err != nil {
		return errors.Join(err, tmp.Close())
	}
	if err := tmp.Chmod(0o640); err != nil { // #nosec G302 -- lu par l'agent, par son groupe
		return errors.Join(err, tmp.Close())
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), chemin)
}

// Lire relit le fichier de résultat (côté agent, ou par l'assistant pour
// reprendre la mesure SMART précédente).
func Lire(chemin string) (*Resultat, error) {
	f, err := os.Open(chemin) // #nosec G304 -- chemin issu de la configuration validée
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if info.Size() > TailleMaxFichier {
		return nil, fmt.Errorf("%s trop gros", chemin)
	}
	brut, err := io.ReadAll(io.LimitReader(f, TailleMaxFichier))
	if err != nil {
		return nil, err
	}
	// Champs inconnus refusés (fichier falsifié, SPEC § 15.4)…
	var r Resultat
	dec := json.NewDecoder(bytes.NewReader(brut))
	dec.DisallowUnknownFields()
	errStrict := dec.Decode(&r)
	if errStrict == nil {
		return &r, nil
	}
	// … sauf si le fichier vient d'un assistant plus récent que l'agent
	// (retour de l'agent seul à une version précédente) : ses nouveaux champs
	// sont ignorés. Avant, SMART, pare-feu et certificats étaient perdus avec
	// eux (bug n° 61 du 25/12).
	r = Resultat{}
	if json.Unmarshal(brut, &r) != nil || r.Format <= FormatAssistant {
		return nil, fmt.Errorf("%s illisible : %w", chemin, errStrict)
	}
	return &r, nil
}

// ContenuDemandeDisques : écrit par l'agent dans le fichier « actualiser »
// pour un passage léger (disques des VM seulement).
const ContenuDemandeDisques = "disques"

// demandeDisques : le fichier « actualiser » (dossier de l'agent : contenu
// non fiable, il ne peut que RÉDUIRE le travail) a été touché il y a moins
// d'une minute avec le contenu « disques ». Un « Actualiser » de l'interface
// y écrit une date : passage complet.
func demandeDisques(chemin string, maintenant time.Time) bool {
	if chemin == "" {
		return false
	}
	info, err := os.Lstat(chemin)
	if err != nil || !info.Mode().IsRegular() || maintenant.Sub(info.ModTime()) > time.Minute {
		return false
	}
	brut, err := lireSansLien(chemin, 128)
	return err == nil && strings.HasPrefix(string(brut), ContenuDemandeDisques)
}
