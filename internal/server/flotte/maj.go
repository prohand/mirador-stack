// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mirador-stack/internal/atomique"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"mirador-stack/internal/agent/majagent"
	"mirador-stack/internal/heure"
	"mirador-stack/internal/motif"
	"mirador-stack/internal/protocole"
	"mirador-stack/internal/server/certsyslog"
	"mirador-stack/internal/signature"
)

// formatVersionPubliee : versions « 1.2.3 » seulement (comme l'agent).
var formatVersionPubliee = regexp.MustCompile(`^[0-9]{1,5}\.[0-9]{1,5}\.[0-9]{1,5}$`)

// cleCible : réglage global de la version assignée à toutes les machines.
const cleCible = "version_agent_cible"

// nomBinaire : fichier d'un binaire publié (mirador-agent-1.2.3-linux-amd64).
func nomBinaire(produit, version, arch string) string {
	return produit + "-" + version + "-linux-" + arch
}

// produits : produits publiés (SPEC § 23.13).
var produits = map[string]bool{protocole.ProduitAgent: true, protocole.ProduitCollecteur: true}

// ProduitDe : binaire qu'une machine utilise, d'après son type.
func ProduitDe(typeMachine string) string {
	if typeMachine == "collecteur" {
		return protocole.ProduitCollecteur
	}
	return protocole.ProduitAgent
}

// Publier enregistre une version signée de l'agent. La signature est vérifiée
// ici aussi avec les clés publiques réglées dans l'interface (celles que
// reçoivent les agents à l'installation) : une erreur est vue tout de suite,
// pas sur 25 machines.
func Publier(ctx context.Context, db *sql.DB, dossier string, m *protocole.Manifeste, binaire []byte, qui string, maintenant time.Time) error {
	if !formatVersionPubliee.MatchString(m.Version) || !architectures[m.Architecture] || !produits[m.ProduitEffectif()] {
		return fmt.Errorf("produit %q, version %q ou architecture %q invalide", m.ProduitEffectif(), m.Version, m.Architecture)
	}
	cles, err := clesVerification(ctx, db)
	if err != nil {
		return err
	}
	if cles == "" {
		return errors.New("aucune clé publique réglée : la saisir d'abord (Mises à jour des agents › Clé publique)")
	}
	if err := majagent.VerifierSignature(m, cles); err != nil {
		return fmt.Errorf("manifeste : %w", err)
	}
	if err := majagent.VerifierBinaire(m, binaire); err != nil {
		return fmt.Errorf("binaire : %w", err)
	}
	if err := os.MkdirAll(dossier, 0o700); err != nil {
		return err
	}
	chemin := filepath.Join(dossier, nomBinaire(m.ProduitEffectif(), m.Version, m.Architecture))
	// Ordre (revue du 16/12, SPEC § 230.3) : fichier temporaire écrit et
	// synchronisé, puis la base, puis le renommage. Avant, le binaire était
	// remplacé d'abord : si la base échouait ensuite (republication d'une
	// version), le fichier ne correspondait plus à l'empreinte enregistrée.
	tmp, err := ecrireTemporaire(dossier, filepath.Base(chemin), binaire)
	if err != nil {
		return err
	}
	defer os.Remove(tmp) //nolint:errcheck // déjà renommé si tout va bien
	retour := 0
	if m.RetourAutorise {
		retour = 1
	}
	signatures := ""
	if m.Signatures != nil {
		b, err := json.Marshal(m.Signatures)
		if err != nil {
			return err
		}
		signatures = string(b)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // sans effet après Commit
	if _, err := tx.ExecContext(ctx, `INSERT INTO versions_binaires(produit, version, architecture, sha256, taille, retour_autorise, retour_jusqua, signature, signatures, publiee_le, publiee_par)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT(produit, version, architecture) DO UPDATE SET sha256 = excluded.sha256, taille = excluded.taille,
		retour_autorise = excluded.retour_autorise, retour_jusqua = excluded.retour_jusqua, signature = excluded.signature, signatures = excluded.signatures, publiee_le = excluded.publiee_le, publiee_par = excluded.publiee_par`,
		m.ProduitEffectif(), m.Version, m.Architecture, m.SHA256, m.Taille, retour, m.RetourJusqua, m.Signature, signatures, maintenant.Unix(), qui); err != nil {
		return err
	}
	objet := m.Version + "/" + m.Architecture
	if m.Produit != "" {
		objet = m.Produit + " " + objet
	}
	if err := audit(ctx, tx, maintenant.Unix(), qui, "version_publiee", objet, "", m.SHA256, ""); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if err := os.Rename(tmp, chemin); err != nil {
		return err
	}
	atomique.SyncDossier(dossier)
	return nil
}

// ecrireTemporaire : fichier temporaire unique du dossier, écrit et
// synchronisé sur le disque ; renvoie son chemin.
func ecrireTemporaire(dossier, nom string, contenu []byte) (string, error) {
	f, err := os.CreateTemp(dossier, "."+nom+".tmp-*")
	if err != nil {
		return "", err
	}
	_, err = f.Write(contenu)
	if err == nil {
		err = f.Chmod(0o600)
	}
	if err == nil {
		err = f.Sync()
	}
	if errClose := f.Close(); err == nil {
		err = errClose
	}
	if err != nil {
		_ = os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

// DefinirCible assigne une version (machine = 0 : toutes les machines sans
// version propre). version vide = retirer l'assignation.
func DefinirCible(ctx context.Context, db *sql.DB, machine int64, version, qui string, maintenant time.Time) error {
	if version != "" {
		if !formatVersionPubliee.MatchString(version) {
			return fmt.Errorf("version %q invalide", version)
		}
		var n int
		if err := db.QueryRowContext(ctx, `SELECT count(*) FROM versions_binaires WHERE version = ?`, version).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return fmt.Errorf("version %s non publiée", version)
		}
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // sans effet après Commit
	objet := "toutes"
	if machine == 0 {
		_, err = tx.ExecContext(ctx, `INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, ?, ?, ?)
			ON CONFLICT(cle) DO UPDATE SET valeur = excluded.valeur, modifie_le = excluded.modifie_le, modifie_par = excluded.modifie_par`,
			cleCible, `"`+version+`"`, maintenant.Unix(), qui)
	} else {
		objet = fmt.Sprint("machine:", machine)
		var res sql.Result
		res, err = tx.ExecContext(ctx, `UPDATE machines SET version_cible = ? WHERE id = ?`, version, machine)
		if err == nil {
			if n, _ := res.RowsAffected(); n == 0 {
				err = errors.New("machine inconnue")
			}
		}
	}
	if err != nil {
		return err
	}
	if err := audit(ctx, tx, maintenant.Unix(), qui, "version_cible", objet, "", version, ""); err != nil {
		return err
	}
	return tx.Commit()
}

// DureeMajForcee : pendant ce temps après « Mettre à jour maintenant », la
// fenêtre horaire des mises à jour est ignorée pour cette machine.
const DureeMajForcee = 24 * time.Hour

// ForcerMaj : bouton « Mettre à jour maintenant » / « Réessayer la mise à
// jour » d'une machine (SPEC § 44). La version reste celle assignée (signée,
// vérifiée par l'agent comme d'habitude) ; seuls changent :
//   - la fenêtre horaire, ignorée pendant DureeMajForcee ;
//   - pour un agent qui annonce « reessai » : une version déjà en échec est
//     retentée (la demande est plus récente que l'échec).
//
// L'agent est réveillé tout de suite (même canal que « Actualiser ») ; un
// agent ancien vérifie à son rythme (15 min au plus).
func ForcerMaj(ctx context.Context, db *sql.DB, machine int64, qui string, maintenant time.Time) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // sans effet après Commit
	var nom, echec string
	if err := tx.QueryRowContext(ctx, `SELECT nom, maj_echec FROM machines WHERE id = ? AND statut = 'approuvee'`, machine).Scan(&nom, &echec); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return errors.New("machine inconnue ou pas approuvée")
		}
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE machines SET maj_forcee_le = ? WHERE id = ?`, maintenant.Unix(), machine); err != nil {
		return err
	}
	if err := audit(ctx, tx, maintenant.Unix(), qui, "maj_forcee", nom, echec, "", ""); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	DemanderActualisation(machine, maintenant)
	return nil
}

// cible renvoie la version assignée à une machine et son architecture.
func (f *Flotte) cible(ctx context.Context, machine int64) (version, arch string, err error) {
	if err = f.opt.DB.QueryRowContext(ctx, `SELECT version_cible, architecture FROM machines WHERE id = ?`, machine).Scan(&version, &arch); err != nil {
		return
	}
	if version == "" {
		var v string
		e := f.opt.DB.QueryRowContext(ctx, `SELECT valeur FROM reglages WHERE cle = ?`, cleCible).Scan(&v)
		if e != nil && !errors.Is(e, sql.ErrNoRows) {
			return "", "", e
		}
		if len(v) >= 2 {
			version = v[1 : len(v)-1]
		}
	}
	return version, arch, nil
}

func (f *Flotte) manifeste(ctx context.Context, produit, version, arch string) (*protocole.Manifeste, error) {
	m := &protocole.Manifeste{Version: version, Architecture: arch}
	if produit != protocole.ProduitAgent {
		m.Produit = produit
	}
	var retour int
	var signatures string
	err := f.opt.DB.QueryRowContext(ctx, `SELECT sha256, taille, retour_autorise, retour_jusqua, signature, signatures FROM versions_binaires WHERE produit = ? AND version = ? AND architecture = ?`,
		produit, version, arch).Scan(&m.SHA256, &m.Taille, &retour, &m.RetourJusqua, &m.Signature, &signatures)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	m.RetourAutorise = retour == 1
	if err == nil && signatures != "" {
		m.Signatures, err = signature.Lire([]byte(signatures))
	}
	return m, err
}

// nouvelleCle : document à joindre à cette version (SPEC § 579), seulement si
// elle est signée par la clé annoncée : plus tôt, il ne servirait à rien.
func (f *Flotte) nouvelleCle(ctx context.Context, m *protocole.Manifeste) *signature.Annonce {
	if m.Signatures == nil {
		return nil
	}
	a, err := LireNouvelleCle(ctx, f.opt.DB)
	if err != nil {
		f.opt.Journal.Warn("nouvelle clé de signature pas transmise", "erreur", err)
		return nil
	}
	cles, err := clesVerification(ctx, f.opt.DB)
	if err != nil || !majagent.AnnonceUtile(m, a, cles) {
		return nil
	}
	return a
}

// maj : version assignée. Rien (manifeste nul) si aucune version n'est
// assignée, si l'agent l'a déjà, ou si elle n'existe pas pour son architecture.
func (f *Flotte) maj(w http.ResponseWriter, r *http.Request) {
	machine, liberer, ok := f.opt.Ingestion.AccueillirLeger(w, r)
	if !ok {
		return
	}
	defer liberer()
	version, arch, err := f.cible(r.Context(), machine.ID)
	if err != nil {
		erreur(w, http.StatusServiceUnavailable, "base indisponible")
		return
	}
	var rep protocole.ReponseMaj
	// « Mettre à jour maintenant » (SPEC § 44) : fenêtre horaire ignorée
	// pendant DureeMajForcee ; « reessai » seulement pour un agent qui le
	// comprend (les anciens refusent tout champ inconnu de la réponse).
	var forcee int64
	_ = f.opt.DB.QueryRowContext(r.Context(), `SELECT maj_forcee_le FROM machines WHERE id = ?`, machine.ID).Scan(&forcee)
	maintenant := f.opt.Maintenant()
	recente := forcee > 0 && maintenant.Sub(time.Unix(forcee, 0)) < DureeMajForcee
	if forcee > 0 && ACapacite(capacitesDe(r), protocole.CapaciteReessai) {
		rep.Reessai = forcee
	}
	fen, _ := LireFenetre(r.Context(), f.opt.DB)
	if version != "" && version != r.Header.Get(protocole.EnteteVersion) && (recente || fen.Contient(maintenant)) {
		if rep.Manifeste, err = f.manifeste(r.Context(), ProduitDe(machine.Type), version, arch); err != nil {
			erreur(w, http.StatusServiceUnavailable, "base indisponible")
			return
		}
		// Programme absent après une restauration (SPEC § 518) : rien n'est
		// proposé, l'agent ne note pas d'échec. La page le dit.
		if _, err := os.Stat(filepath.Join(f.opt.DossierVersions, nomBinaire(ProduitDe(machine.Type), version, arch))); errors.Is(err, fs.ErrNotExist) { // #nosec G703 -- valeurs de la base, vérifiées à la publication
			rep.Manifeste = nil
		}
		if rep.Manifeste != nil && r.Header.Get(protocole.EnteteSignatures) != "" {
			rep.Signatures = rep.Manifeste.Signatures
			rep.NouvelleCle = f.nouvelleCle(r.Context(), rep.Manifeste)
		}
	}
	repondreJSON(w, http.StatusOK, rep)
}

// binaire : seulement la version assignée à cette machine, pour son
// architecture (une machine ne peut pas télécharger n'importe quoi).
func (f *Flotte) binaire(w http.ResponseWriter, r *http.Request) {
	machine, liberer, ok := f.opt.Ingestion.AccueillirTelechargement(w, r)
	if !ok {
		return
	}
	defer liberer()
	version, arch, err := f.cible(r.Context(), machine.ID)
	if err != nil {
		erreur(w, http.StatusServiceUnavailable, "base indisponible")
		return
	}
	q := r.URL.Query()
	if version == "" || q.Get(protocole.ParametreVersion) != version || q.Get(protocole.ParametreArchitecture) != arch {
		erreur(w, http.StatusNotFound, "version non assignée à cette machine")
		return
	}
	produit := ProduitDe(machine.Type)
	m, err := f.manifeste(r.Context(), produit, version, arch)
	if err != nil || m == nil {
		erreur(w, http.StatusNotFound, "version non publiée")
		return
	}
	fd, err := os.Open(filepath.Join(f.opt.DossierVersions, nomBinaire(produit, version, arch))) // #nosec G304 -- nom fabriqué à partir de valeurs vérifiées
	if err != nil {
		erreur(w, http.StatusNotFound, "binaire absent")
		return
	}
	defer fd.Close()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", fmt.Sprint(m.Taille))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	h := sha256.New()
	if err := envoyerBinaire(w, io.TeeReader(io.LimitReader(fd, m.Taille), h)); err != nil {
		f.opt.Journal.Warn("envoi d'un binaire interrompu", "machine", machine.Nom, "erreur", err)
		return
	}
	if hex.EncodeToString(h.Sum(nil)) != m.SHA256 {
		// Fichier modifié sur le serveur : l'agent le refusera (empreinte), on le signale ici.
		f.opt.Journal.Error("binaire publié modifié sur le disque du serveur", "version", version, "arch", arch)
	}
}

// --- Battement ---------------------------------------------------------------------

var formatTexteCourt = motif.Doit(`^[\p{L}\p{N} .,:;/()'+_-]*$`, 0, 200)

func (f *Flotte) battre(w http.ResponseWriter, r *http.Request) {
	m, liberer, ok := f.opt.Ingestion.AccueillirLeger(w, r)
	if !ok {
		return
	}
	defer liberer()
	var b protocole.Battement
	if err := lireJSON(r, &b); err != nil {
		erreur(w, http.StatusBadRequest, "battement illisible")
		return
	}
	if !formatVersion.MatchString(b.Version) || (b.Architecture != "" && !architectures[b.Architecture]) ||
		!utf8.ValidString(b.MajEssai+b.MajEchec) || !formatTexteCourt.MatchString(b.MajEssai) || !formatTexteCourt.MatchString(b.MajEchec) {
		erreur(w, http.StatusBadRequest, "battement invalide")
		return
	}
	// Demande de certificat du syslog (collecteur seulement, SPEC § 23.14) :
	// vérifiée et rangée ; un agent qui en enverrait une est ignoré.
	if b.CSRSyslog != "" && m.Type == "collecteur" {
		if err := certsyslog.NoterCSR(r.Context(), f.opt.DB, m.ID, b.CSRSyslog, f.opt.Maintenant()); err != nil {
			f.opt.Journal.Warn("demande de certificat du syslog refusée", "collecteur", m.Nom, "erreur", err)
		}
	}
	x := battement{le: f.opt.Maintenant().Unix(), b: b, capacites: capacitesDe(r)}
	// Nom connu seulement : le texte est montré dans l'interface (SPEC § 575).
	if e := r.Header.Get(protocole.EnteteEchange); e != "" {
		if _, ok := protocole.LireEchange(e); ok {
			x.echange = e
		}
	}
	if e := r.Header.Get(protocole.EnteteCleDouble); formatCleDouble.MatchString(e) {
		x.cleDouble = e
	}
	f.mu.Lock()
	nouveau := f.connus[m.ID] != x.etat()
	if nouveau {
		delete(f.battements, m.ID) // un battement plus ancien du lot n'écrasera pas celui-ci
	} else {
		f.battements[m.ID] = x
	}
	f.mu.Unlock()
	// Quelque chose a changé (nouvelle version, redémarrage, essai ou échec
	// de mise à jour, capacités) : écrit tout de suite, pour que la page de
	// la machine le montre aussitôt (SPEC § 62). Sinon : lot de la minute.
	if nouveau {
		if err := f.ecrireBattement(r.Context(), f.opt.DB, m.ID, x); err != nil {
			f.mu.Lock()
			f.battements[m.ID] = x // réessayé avec le lot de la minute
			f.mu.Unlock()
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// etat : ce qui, dans un battement, mérite d'être écrit tout de suite s'il
// change (l'heure seule, non).
func (x battement) etat() string {
	return strings.Join([]string{x.b.Version, x.b.Architecture, strconv.FormatInt(x.b.Demarrage.Unix(), 10),
		x.b.MajEssai, x.b.MajEchec, x.capacites, x.echange, x.cleDouble}, "\x00")
}

// execution : base ou transaction.
type execution interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// ecrireBattement : écrit un battement et le note comme connu.
func (f *Flotte) ecrireBattement(ctx context.Context, db execution, id int64, x battement) error {
	demarrage := int64(0)
	if !x.b.Demarrage.IsZero() {
		demarrage = x.b.Demarrage.Unix()
	}
	if _, err := db.ExecContext(ctx, `UPDATE machines SET battement_le = ?, version_agent = ?,
		architecture = CASE WHEN ? = '' THEN architecture ELSE ? END,
		demarrage_le = ?, maj_essai = ?, maj_echec = ?, capacites = ?, echange_tls = ?, cle_double = ? WHERE id = ?`,
		x.le, x.b.Version, x.b.Architecture, x.b.Architecture, demarrage, x.b.MajEssai, x.b.MajEchec, x.capacites, x.echange, x.cleDouble, id); err != nil {
		return err
	}
	f.mu.Lock()
	f.connus[id] = x.etat()
	f.mu.Unlock()
	return nil
}

// EcrireBattements : une transaction par minute pour toutes les machines
// (battements sans changement ; les autres sont déjà écrits).
func (f *Flotte) EcrireBattements(ctx context.Context) error {
	f.mu.Lock()
	lot := f.battements
	f.battements = make(map[int64]battement, len(lot))
	f.mu.Unlock()
	if len(lot) == 0 {
		return nil
	}
	tx, err := f.opt.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // sans effet après Commit
	for id, x := range lot {
		if err := f.ecrireBattement(ctx, tx, id, x); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// --- Fenêtre horaire des mises à jour ------------------------------------------------

// Fenetre : les agents ne reçoivent une nouvelle version que pendant cette
// plage horaire (brief : « fenêtre horaire autorisée »). Hors de la plage,
// la réponse dit « rien à faire » : l'agent redemandera plus tard.
type Fenetre struct {
	Active bool   `json:"active"`
	Debut  string `json:"debut"` // HH:MM
	Fin    string `json:"fin"`   // HH:MM (peut passer minuit : 22:00 → 05:00)
	Fuseau string `json:"fuseau"`
}

const cleFenetre = "maj_fenetre"

// FenetreDefaut : désactivée (toute heure).
func FenetreDefaut() Fenetre {
	return Fenetre{Debut: "02:00", Fin: "05:00", Fuseau: heure.FuseauDefaut()}
}

func minutes(hhmm string) (int, error) {
	t, err := time.Parse("15:04", hhmm)
	if err != nil {
		return 0, fmt.Errorf("heure %q : HH:MM attendu", hhmm)
	}
	return t.Hour()*60 + t.Minute(), nil
}

// Valider : heures lisibles, fuseau connu.
func (f Fenetre) Valider() error {
	_, e1 := minutes(f.Debut)
	_, e2 := minutes(f.Fin)
	_, e3 := time.LoadLocation(f.Fuseau)
	if f.Fuseau == "" {
		e3 = errors.New("fuseau vide")
	}
	if err := errors.Join(e1, e2, e3); err != nil {
		return err
	}
	if f.Debut == f.Fin {
		return errors.New("début et fin identiques")
	}
	return nil
}

// Contient dit si t est dans la fenêtre (toujours vrai si elle est inactive).
func (f Fenetre) Contient(t time.Time) bool {
	if !f.Active {
		return true
	}
	loc, err := time.LoadLocation(f.Fuseau)
	if err != nil {
		return true
	}
	d, e1 := minutes(f.Debut)
	fi, e2 := minutes(f.Fin)
	if e1 != nil || e2 != nil {
		return true
	}
	l := t.In(loc)
	m := l.Hour()*60 + l.Minute()
	if d < fi {
		return m >= d && m < fi
	}
	return m >= d || m < fi // passe minuit
}

// LireFenetre : réglage en base ou défaut.
func LireFenetre(ctx context.Context, db *sql.DB) (Fenetre, error) {
	f := FenetreDefaut()
	var v string
	err := db.QueryRowContext(ctx, `SELECT valeur FROM reglages WHERE cle = ?`, cleFenetre).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return f, nil
	}
	if err != nil {
		return f, err
	}
	if err := json.Unmarshal([]byte(v), &f); err != nil {
		return FenetreDefaut(), err
	}
	return f, nil
}

// EcrireFenetre : enregistre la fenêtre (audit).
func EcrireFenetre(ctx context.Context, db *sql.DB, f Fenetre, qui string, maintenant time.Time) error {
	if err := f.Valider(); err != nil {
		return err
	}
	b, _ := json.Marshal(f)
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // sans effet après Commit
	if _, err := tx.ExecContext(ctx, `INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, ?, ?, ?)
		ON CONFLICT(cle) DO UPDATE SET valeur = excluded.valeur, modifie_le = excluded.modifie_le, modifie_par = excluded.modifie_par`,
		cleFenetre, string(b), maintenant.Unix(), qui); err != nil {
		return err
	}
	if err := audit(ctx, tx, maintenant.Unix(), qui, "maj_fenetre", "", "", string(b), ""); err != nil {
		return err
	}
	return tx.Commit()
}

// CibleGlobale : version assignée à toutes les machines sans version propre.
func CibleGlobale(ctx context.Context, db *sql.DB) (string, error) {
	var v string
	err := db.QueryRowContext(ctx, `SELECT valeur FROM reglages WHERE cle = ?`, cleCible).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if len(v) >= 2 {
		v = v[1 : len(v)-1]
	}
	return v, err
}

// VersionPubliee : un binaire publié sur le serveur (agent ou collecteur).
type VersionPubliee struct {
	Produit, Version, Architecture, SHA256, PublieePar string
	Taille, PublieeLe                                  int64
	RetourAutorise                                     bool
}

// Fichier : nom du binaire dans le dossier des versions.
func (v VersionPubliee) Fichier() string { return nomBinaire(v.Produit, v.Version, v.Architecture) }

// marqueGitHub : fin de « publiée par » d'une version importée.
const marqueGitHub = " (GitHub "

// ParGitHub : « publiée par » d'une version importée du dépôt.
func ParGitHub(qui, depot string) string { return qui + marqueGitHub + depot + ")" }

// Reprenable : importée de GitHub ; elle peut l'être de nouveau.
func (v VersionPubliee) Reprenable() bool { return strings.Contains(v.PublieePar, marqueGitHub) }

// FichiersReprenables : binaires laissés hors des sauvegardes (SPEC § 518).
func FichiersReprenables(ctx context.Context, db *sql.DB) (map[string]bool, error) {
	rows, err := db.QueryContext(ctx, `SELECT produit, version, architecture, publiee_par FROM versions_binaires`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var v VersionPubliee
		if err := rows.Scan(&v.Produit, &v.Version, &v.Architecture, &v.PublieePar); err != nil {
			return nil, err
		}
		if v.Reprenable() {
			out[v.Fichier()] = true
		}
	}
	return out, rows.Err()
}

// ListerVersions : versions publiées, plus récentes d'abord.
func ListerVersions(ctx context.Context, db *sql.DB) ([]VersionPubliee, error) {
	rows, err := db.QueryContext(ctx, `SELECT produit, version, architecture, sha256, taille, retour_autorise, publiee_le, publiee_par
		FROM versions_binaires ORDER BY publiee_le DESC, produit LIMIT 200`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []VersionPubliee
	for rows.Next() {
		var v VersionPubliee
		var r int
		if err := rows.Scan(&v.Produit, &v.Version, &v.Architecture, &v.SHA256, &v.Taille, &r, &v.PublieeLe, &v.PublieePar); err != nil {
			return nil, err
		}
		v.RetourAutorise = r == 1
		out = append(out, v)
	}
	return out, rows.Err()
}
