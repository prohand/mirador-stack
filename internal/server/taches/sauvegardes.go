// SPDX-License-Identifier: GPL-3.0-or-later

package taches

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"mirador-stack/internal/server/nompbs"
)

// Reconnaître une sauvegarde (SPEC § 236) : la page « Sauvegardes » montre
// les tâches qui en sont. Sans réglage :
//   - Proxmox VE (vzdump) et Proxmox Backup Server : toujours ;
//   - journal Windows : Windows Server Backup, Veeam Agent ;
//   - Veeam Backup & Replication et Commvault (API, SPEC § 257), Hyper Backup
//     et Active Backup d'un NAS Synology (SPEC § 628) : toujours ;
//   - timers systemd, conteneurs Docker, signaux curl : d'après leur nom,
//     qui contient un mot de la liste (restic, borg, pg_dump, backup…).
// L'utilisateur peut forcer « oui » ou « non » sur chaque tâche, et
// modifier la liste des mots (réglage sauvegardes_mots).
//
// Coût : une comparaison de chaînes par tâche et par mot, à l'ouverture
// de la page et une fois par minute (séries du menu) ; rien de stocké.

// SourceWindows : tâche lue dans le journal d'événements Windows (agent).
const SourceWindows = "windows"

// Serveurs de sauvegarde lus par le collecteur avec leur API (SPEC § 257) :
// la source est le logiciel ; toutes leurs tâches sont des sauvegardes.
const (
	SourceVeeam     = "veeam"
	SourceCommvault = "commvault"
)

// NAS Synology lu par le collecteur (SPEC § 628) : une source par outil. Le
// même NAS peut avoir les deux.
const (
	SourceHyperBackup  = "hyperbackup"
	SourceActiveBackup = "activebackup"
)

// motOutil : un mot cherché dans le nom et l'outil affiché.
type motOutil struct{ Mot, Outil string }

// motsConnus : outils connus, du plus précis au plus général (resticprofile
// avant restic, borgmatic avant borg). Outil vide : mot générique, l'outil
// reste la source (« Timer systemd »).
var motsConnus = []motOutil{
	{"resticprofile", "resticprofile"}, {"autorestic", "autorestic"}, {"restic", "restic"},
	{"borgmatic", "borgmatic"}, {"borg", "Borg"}, {"kopia", "Kopia"},
	{"rclone", "rclone"}, {"rsnapshot", "rsnapshot"}, {"rsync", "rsync"},
	{"duplicati", "Duplicati"}, {"duplicacy", "Duplicacy"}, {"duplicity", "duplicity"},
	{"bacula", "Bacula"}, {"bareos", "Bareos"}, {"urbackup", "UrBackup"},
	{"zrepl", "zrepl"}, {"sanoid", "sanoid"}, {"syncoid", "syncoid"},
	{"pgbackrest", "pgBackRest"}, {"pg_dumpall", "pg_dump"}, {"pg_dump", "pg_dump"}, {"pgdump", "pg_dump"},
	{"mysqldump", "mysqldump"}, {"mariadb-dump", "mysqldump"}, {"mariabackup", "mariabackup"}, {"xtrabackup", "XtraBackup"},
	{"proxmox-backup-client", "Proxmox Backup Client"}, {"veeam", "Veeam"}, {"hyper backup", "Hyper Backup"},
	{"hyperbackup", "Hyper Backup"}, {"timeshift", "Timeshift"}, {"wbadmin", "Windows Server Backup"},
	{"windows server backup", "Windows Server Backup"},
	{"backup", ""}, {"sauvegarde", ""},
}

// MotsDefaut : liste des mots proposée (une ligne par mot).
func MotsDefaut() []string {
	out := make([]string, len(motsConnus))
	for i, m := range motsConnus {
		out[i] = m.Mot
	}
	return out
}

// cleMots : réglage où la liste modifiée est gardée.
const cleMots = "sauvegardes_mots"

// LireMots : liste des mots (réglée, sinon celle par défaut).
func LireMots(ctx context.Context, db *sql.DB) []string {
	var brut string
	var mots []string
	if db.QueryRowContext(ctx, `SELECT valeur FROM reglages WHERE cle = ?`, cleMots).Scan(&brut) != nil ||
		json.Unmarshal([]byte(brut), &mots) != nil || len(mots) == 0 {
		return MotsDefaut()
	}
	return mots
}

// decouperMots : une ligne (ou une virgule) par mot, en minuscules, sans doublon.
func decouperMots(brut string) []string {
	var out []string
	vu := map[string]bool{}
	for _, m := range strings.FieldsFunc(brut, func(r rune) bool { return r == '\n' || r == '\r' || r == ',' }) {
		m = strings.ToLower(strings.TrimSpace(m))
		if m != "" && !vu[m] {
			vu[m] = true
			out = append(out, m)
		}
	}
	return out
}

// EcrireMots : enregistre la liste (vide : retour à la liste par défaut).
// Bornes : 100 mots, 2 à 40 caractères chacun. Gardée en JSON (comme les
// autres réglages : export, import).
func EcrireMots(ctx context.Context, db *sql.DB, brut, qui string, t time.Time) error {
	mots := decouperMots(brut)
	if len(mots) == 0 {
		_, err := db.ExecContext(ctx, `DELETE FROM reglages WHERE cle = ?`, cleMots)
		return err
	}
	if len(mots) > 100 {
		return errors.New("100 mots au plus")
	}
	for _, m := range mots {
		if n := len([]rune(m)); n < 2 || n > 40 || strings.ContainsAny(m, "\x00\t") {
			return errors.New("mot « " + m + " » : 2 à 40 caractères")
		}
	}
	b, _ := json.Marshal(mots)
	_, err := db.ExecContext(ctx, `INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, ?, ?, ?)
		ON CONFLICT(cle) DO UPDATE SET valeur = excluded.valeur, modifie_le = excluded.modifie_le, modifie_par = excluded.modifie_par`,
		cleMots, string(b), t.Unix(), qui)
	return err
}

// OutilDe : outil reconnu dans le nom (« restic »), d'après la liste de
// mots ; ok faux : aucun mot trouvé. Un mot ajouté par l'utilisateur est
// affiché tel quel.
func OutilDe(nom string, mots []string) (outil string, ok bool) {
	n := strings.ToLower(nom)
	connu := map[string]string{}
	for _, m := range motsConnus {
		connu[m.Mot] = m.Outil
	}
	// Un outil précis l'emporte sur un mot générique (« sauvegarde-restic » :
	// restic) ; entre deux, le plus long (« resticprofile » plutôt que « restic »).
	meilleur, generique := "", true
	for _, m := range mots {
		if !strings.Contains(n, m) {
			continue
		}
		o, existe := connu[m]
		gen := existe && o == ""
		if meilleur == "" || (generique && !gen) || (gen == generique && len(m) > len(meilleur)) {
			meilleur, generique = m, gen
		}
	}
	if meilleur == "" {
		return "", false
	}
	if o, existe := connu[meilleur]; existe {
		return o, true
	}
	return meilleur, true
}

// Reconnue : la tâche est-elle une sauvegarde d'après sa source et son
// nom ? (Sans tenir compte du choix de l'utilisateur.) Outil : nom à
// afficher, vide s'il n'est pas connu.
func Reconnue(source, nom string, mots []string) (outil string, ok bool) {
	switch source {
	case "pve":
		if strings.HasPrefix(nom, "vzdump") {
			return "Proxmox VE", true
		}
		return "", false
	case "pbs":
		// Vérification, nettoyage, élagage : l'entretien d'un datastore, pas
		// une sauvegarde (rangés dans « Stockage », retour du 17/12).
		if _, _, ok := MaintenancePBS(nom); ok {
			return "", false
		}
		return "Proxmox Backup Server", true
	case SourceVeeam:
		return "Veeam Backup & Replication", true
	case SourceCommvault:
		return "Commvault", true
	case SourceHyperBackup:
		return "Hyper Backup", true
	case SourceActiveBackup:
		return "Active Backup", true // nom court : la colonne « Outil » est étroite
	case SourceWindows:
		if o, ok := OutilDe(nom, mots); ok && o != "" {
			return o, true
		}
		return "", true // seules des sauvegardes sont lues dans le journal
	case "systemd":
		// « backup » dans le nom, mais pas une sauvegarde de l'utilisateur
		// (SPEC § 626) : recherche des mises à jour de Proxmox Backup Server,
		// copie de la liste des paquets Debian.
		if strings.HasPrefix(nom, "proxmox-backup-daily-update") || strings.HasPrefix(nom, "dpkg-db-backup") {
			return "", false
		}
	}
	return OutilDe(nom, mots)
}

// Genres d'entretien d'un datastore PBS.
const (
	EntretienVerif   = "verif"   // verify, verificationjob
	EntretienGC      = "gc"      // garbage_collection
	EntretienElagage = "elagage" // prune, prunejob
)

// MaintenancePBS : tâche d'entretien d'un datastore Proxmox Backup Server
// (« garbage_collection store1 », « verificationjob store1:v-1a2b »,
// « prunejob store1:p-… »), avec le datastore lu dans l'identifiant.
func MaintenancePBS(nom string) (genre, datastore string, ok bool) {
	typ, id, _ := strings.Cut(nom, " ")
	switch typ {
	case "verify", "verificationjob":
		genre = EntretienVerif
	case "garbage_collection":
		genre = EntretienGC
	case "prune", "prunejob":
		genre = EntretienElagage
	default:
		return "", "", false
	}
	datastore, _, _ = strings.Cut(id, ":")
	return genre, Desechapper(datastore), true
}

// Desechapper : voir nompbs.
func Desechapper(s string) string { return nompbs.Desechapper(s) }

// EstSauvegarde : choix de l'utilisateur, sinon Reconnue. Le nom affiché
// compte aussi (« Sauvegarde NAS » sur un timer « nas.timer »).
func EstSauvegarde(t Tache, mots []string) bool {
	switch t.Sauvegarde {
	case -1:
		return false
	case 1:
		return true
	}
	if _, ok := Reconnue(t.Source, t.Nom, mots); ok {
		return true
	}
	if t.Libelle != "" {
		_, ok := OutilDe(t.Libelle, mots)
		return ok
	}
	return false
}
