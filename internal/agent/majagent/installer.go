// SPDX-License-Identifier: GPL-3.0-or-later

package majagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mirador-stack/internal/atomique"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"mirador-stack/internal/protocole"
	"mirador-stack/internal/signature"
)

// Installateur gère le dossier des binaires (SPEC.md § 6.8) :
//
//	/var/lib/mirador-agent/bin/            (appartient à l'utilisateur de l'agent)
//	  mirador-agent-1.2.3                  binaires (0755)
//	  current -> mirador-agent-1.2.3       lien lancé par l'unité systemd
//	  precedent -> mirador-agent-1.1.0     version précédente (retour arrière)
//	  essai.json                           mise à jour en cours d'essai
//	  echec.json                           dernier échec (signalé au serveur)
//
// L'agent se met à jour sans root. Il ne peut pas toucher à l'assistant root,
// rangé ailleurs et appartenant à root : l'assistant se met à jour lui-même à
// partir de ce dossier (SPEC.md § 22.5).
type Installateur struct {
	Dossier string
	// SelfTest lance le nouveau binaire en mode contrôle ; remplaçable dans les tests.
	SelfTest   func(ctx context.Context, chemin string) error
	maintenant func() time.Time
}

// Essai : mise à jour activée, en attente de confirmation.
type Essai struct {
	Precedent string    `json:"precedent"` // nom du binaire précédent
	Nouveau   string    `json:"nouveau"`
	Debut     time.Time `json:"debut"`
	// Reprise : début du second délai, donné une seule fois quand la machine
	// a été éteinte pendant l'essai (voir Reprendre).
	Reprise time.Time `json:"reprise,omitzero"`
}

// NewInstallateur prépare l'installateur ; configuration : fichier passé au
// -self-test du nouveau binaire.
func NewInstallateur(dossier, configuration string) *Installateur {
	return &Installateur{
		Dossier: dossier,
		SelfTest: func(ctx context.Context, chemin string) error {
			// Format d'abord (SPEC § 181 (revue du 10/12)) : un binaire signé
			// mais fait pour un autre système n'est même pas lancé.
			if err := VerifierFormatFichier(chemin); err != nil {
				return err
			}
			cmd := exec.CommandContext(ctx, chemin, "-self-test", "-config", configuration) // #nosec G204 -- binaire vérifié (signature + SHA-256), arguments figés
			cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin"}
			sortie, err := cmd.CombinedOutput()
			if err != nil {
				return fmt.Errorf("self-test du nouveau binaire en échec : %v : %s", err, strings.TrimSpace(string(sortie)))
			}
			return nil
		},
		maintenant: time.Now,
	}
}

// suffixeManifeste : manifeste signé gardé à côté de chaque binaire.
const suffixeManifeste = ".manifeste.json"

var reVersion = regexp.MustCompile(`^[0-9]{1,5}\.[0-9]{1,5}\.[0-9]{1,5}$`)

// Installer écrit le binaire vérifié, le teste, puis l'active de façon
// atomique. L'agent doit ensuite s'arrêter : systemd le relance sur la
// nouvelle version.
func (i *Installateur) Installer(ctx context.Context, m *protocole.Manifeste, binaire []byte) error {
	if !reVersion.MatchString(m.Version) {
		return fmt.Errorf("version %q invalide", m.Version)
	}
	if err := VerifierBinaire(m, binaire); err != nil {
		return err
	}
	nom := ProduitCourant + "-" + m.Version
	final := filepath.Join(i.Dossier, nom)

	i.oublierTelechargements() // restes d'un arrêt brutal (jusqu'à 64 Mio chacun)
	tmp, err := os.CreateTemp(i.Dossier, ".telechargement-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(binaire); err != nil {
		return errors.Join(err, tmp.Close())
	}
	if err := tmp.Sync(); err != nil {
		return errors.Join(err, tmp.Close())
	}
	if err := tmp.Chmod(0o755); err != nil { // #nosec G302 -- binaire exécutable
		return errors.Join(err, tmp.Close())
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	// Contrôle du nouveau binaire sous son nom temporaire, AVANT de le
	// renommer (relecture du 21/11 : en cas d'échec, un binaire du même nom
	// déjà présent, par exemple la version « precedent », était supprimé).
	ctxTest, annuler := context.WithTimeout(ctx, 30*time.Second)
	defer annuler()
	if err := i.SelfTest(ctxTest, tmp.Name()); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), final); err != nil {
		return err
	}
	// Manifeste signé gardé à côté du binaire : l'assistant root s'en sert
	// pour vérifier LUI-MÊME la signature avant de se mettre à jour (SPEC §
	// 22.5). Écrit sous l'identité de l'agent : sans valeur pour un faussaire
	// (la signature est revérifiée par root avec sa propre clé).
	if brut, err := json.Marshal(m); err == nil {
		_ = os.WriteFile(final+suffixeManifeste, brut, 0o644) // #nosec G306 -- manifeste public
	}
	// Les nouvelles signatures à part (SPEC § 578) ; jamais celles d'avant à
	// côté d'un binaire remplacé.
	_ = os.Remove(final + signature.Suffixe)
	if m.Signatures != nil {
		if brut, err := json.Marshal(m.Signatures); err == nil {
			_ = os.WriteFile(final+signature.Suffixe, brut, 0o644) // #nosec G306 -- signatures publiques
		}
	}

	precedent, _ := os.Readlink(filepath.Join(i.Dossier, "current"))
	essai := Essai{Precedent: filepath.Base(precedent), Nouveau: nom, Debut: i.maintenant().UTC()}
	if err := i.ecrireJSON("essai.json", essai); err != nil {
		return err
	}
	// Une étape suivante qui échoue (disque plein…) ne laisse pas d'essai
	// fantôme : l'agent reste sur l'ancienne version, sans « essai en cours »
	// sans fin (relecture du 21/11).
	abandon := func(err error) error {
		return errors.Join(err, os.Remove(filepath.Join(i.Dossier, "essai.json")))
	}
	// Lien fixe vers l'ancienne version : l'unité systemd de retour arrière
	// (mirador-agent-retour) lance toujours « bin/precedent -retour-arriere ».
	if essai.Precedent != "" && essai.Precedent != "." {
		lienTmp := filepath.Join(i.Dossier, "precedent.nouveau")
		_ = os.Remove(lienTmp)
		if err := os.Symlink(essai.Precedent, lienTmp); err != nil {
			return abandon(err)
		}
		if err := os.Rename(lienTmp, filepath.Join(i.Dossier, "precedent")); err != nil {
			return abandon(err)
		}
	}
	if err := i.basculer(nom); err != nil {
		return abandon(err)
	}
	return nil
}

// basculer remplace le lien « current » de façon atomique (lien temporaire
// puis renommage : il n'existe jamais d'instant sans lien valide).
func (i *Installateur) basculer(cible string) error {
	tmp := filepath.Join(i.Dossier, "current.nouveau")
	_ = os.Remove(tmp)
	if err := os.Symlink(cible, tmp); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(i.Dossier, "current"))
}

// cible : nom du binaire visé par un lien du dossier (« current »,
// « precedent »), vide si le lien est absent.
func (i *Installateur) cible(lien string) string {
	c, err := os.Readlink(filepath.Join(i.Dossier, lien))
	if err != nil {
		return ""
	}
	return filepath.Base(c)
}

// EnEssai renvoie la mise à jour en cours d'essai (nil s'il n'y en a pas).
// Un essai qui ne concerne ni la version en service ni un retour vers la
// précédente est oublié : le script d'installation a été relancé entre-temps
// avec une autre version (bug n° 8 du 25/12).
func (i *Installateur) EnEssai() (*Essai, error) {
	var e Essai
	brut, err := os.ReadFile(filepath.Join(i.Dossier, "essai.json")) // #nosec G304 -- dossier de l'agent
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(brut, &e); err != nil {
		return nil, err
	}
	if c := i.cible("current"); c != "" && c != e.Nouveau && c != e.Precedent {
		_ = os.Remove(filepath.Join(i.Dossier, "essai.json"))
		return nil, nil
	}
	return &e, nil
}

// Confirmer : le nouvel agent a réussi à joindre le serveur. L'essai est
// terminé ; seuls la version actuelle et la précédente sont gardées. Un
// échec noté avant est oublié : il restait affiché pour toujours dans
// l'interface (bug n° 23 du 25/12).
func (i *Installateur) Confirmer() error {
	e, err := i.EnEssai()
	if err != nil || e == nil {
		return err
	}
	if err := os.Remove(filepath.Join(i.Dossier, "essai.json")); err != nil {
		return err
	}
	if i.cible("current") == e.Nouveau {
		_ = os.Remove(filepath.Join(i.Dossier, "echec.json"))
	}
	i.nettoyer(e.Nouveau, e.Precedent)
	return nil
}

// Revenu : la version précédente est déjà remise en service, il ne reste
// qu'à noter l'échec (disque plein au moment du retour arrière).
func (i *Installateur) Revenu(e *Essai) bool {
	return e != nil && e.Nouveau != e.Precedent && i.cible("current") == e.Precedent
}

// Reprendre donne à l'essai un second délai complet, compté de maintenant :
// machine éteinte (ou agent arrêté) pendant tout le premier. Une seule fois,
// notée sur le disque : sinon une version qui plante sans arrêt ne serait
// jamais retirée. Faux si c'est déjà fait ou impossible à noter.
func (i *Installateur) Reprendre(e *Essai) bool {
	if !e.Reprise.IsZero() {
		return false
	}
	n := *e
	n.Reprise = i.maintenant().UTC()
	if i.ecrireJSON("essai.json", n) != nil {
		return false
	}
	*e = n
	return true
}

// RetourArriere remet la version précédente (le nouvel agent ne s'est pas
// signalé à temps, ou ne démarre pas) et note l'échec pour le serveur. Si
// elle est déjà remise, seul l'échec est noté.
func (i *Installateur) RetourArriere(raison string) error {
	e, err := i.EnEssai()
	if err != nil {
		return err
	}
	if e == nil || e.Precedent == "" || e.Precedent == "." {
		return errors.New("aucune version précédente connue")
	}
	if !strings.HasPrefix(e.Precedent, ProduitCourant+"-") || strings.ContainsAny(e.Precedent, "/\\") {
		return fmt.Errorf("nom de version précédente invalide %q", e.Precedent)
	}
	// Jamais de lien vers un binaire absent : l'agent ne démarrerait plus.
	if _, err := os.Stat(filepath.Join(i.Dossier, e.Precedent)); err != nil {
		return fmt.Errorf("version précédente introuvable : %w", err)
	}
	if !i.Revenu(e) {
		if err := i.basculer(e.Precedent); err != nil {
			return err
		}
	}
	// Échec non noté (disque plein) : essai.json est gardé, sinon la version
	// cassée serait réinstallée en boucle ; l'ancienne version, relancée,
	// réessaiera de noter l'échec (relecture du 21/11).
	if err := i.ecrireJSON("echec.json", map[string]string{
		"version": strings.TrimPrefix(e.Nouveau, ProduitCourant+"-"), "raison": raison,
		"date": i.maintenant().UTC().Format(time.RFC3339), "en_service": e.Precedent,
	}); err != nil {
		return fmt.Errorf("%w : %v", ErrEchecNonNote, err)
	}
	return os.Remove(filepath.Join(i.Dossier, "essai.json"))
}

// ErrEchecNonNote : retour arrière fait (lien « current » remis), mais
// l'échec n'a pas pu être noté. L'agent doit quand même redémarrer.
var ErrEchecNonNote = errors.New("retour arrière fait, échec non noté")

// DernierEchec : version et raison du dernier retour arrière (vides s'il n'y
// en a pas). L'agent ne retente pas une version qui a déjà échoué. L'échec
// ne compte plus si la version en service a changé depuis (script
// d'installation relancé) ou si c'est justement elle.
func (i *Installateur) DernierEchec() (version, raison string) {
	var e map[string]string
	brut, err := os.ReadFile(filepath.Join(i.Dossier, "echec.json")) // #nosec G304 -- dossier de l'agent
	if err != nil || json.Unmarshal(brut, &e) != nil {
		return "", ""
	}
	if c := i.cible("current"); c != "" &&
		(c == ProduitCourant+"-"+e["version"] || e["en_service"] != "" && c != e["en_service"]) {
		return "", ""
	}
	return e["version"], e["raison"]
}

// EffacerEchecAvant : oublie le dernier échec s'il date d'avant t (demande
// « Réessayer la mise à jour » faite après l'échec, SPEC § 44). Renvoie vrai
// si un échec a été oublié : la version peut alors être retentée. Un échec
// sans date (fichier ancien) est aussi oublié.
//
// Relecture du 21/11 : t vient de l'horloge du serveur, la date de l'échec
// de celle de l'agent. Une horloge d'agent en retard faisait oublier
// l'échec à chaque passage (réinstallation en boucle). Désormais chaque
// demande du serveur ne sert qu'une fois (reessai.json garde la dernière
// prise en compte), quelle que soit l'heure de l'agent.
func (i *Installateur) EffacerEchecAvant(t time.Time) bool {
	var vu struct {
		T time.Time `json:"t"`
	}
	cheminVu := filepath.Join(i.Dossier, "reessai.json")
	brutVu, errVu := os.ReadFile(cheminVu) // #nosec G304 -- dossier de l'agent
	dejaVu := errVu == nil && json.Unmarshal(brutVu, &vu) == nil
	if dejaVu && !t.After(vu.T) {
		return false // cette demande a déjà servi
	}
	var e map[string]string
	chemin := filepath.Join(i.Dossier, "echec.json")
	brut, err := os.ReadFile(chemin) // #nosec G304 -- dossier de l'agent
	if err != nil || json.Unmarshal(brut, &e) != nil {
		return false
	}
	// Première demande vue par cette version (pas encore de reessai.json) :
	// la règle d'avant s'applique une dernière fois (échec plus récent que
	// la demande : on ne recommence pas).
	if d, err := time.Parse(time.RFC3339, e["date"]); !dejaVu && err == nil && !d.Before(t) {
		_ = i.ecrireJSON("reessai.json", map[string]time.Time{"t": t})
		return false
	}
	if i.ecrireJSON("reessai.json", map[string]time.Time{"t": t}) != nil {
		return false // sans trace de la demande, pas de nouvel essai (évite la boucle)
	}
	return os.Remove(chemin) == nil
}

// nettoyer supprime les anciens binaires, sauf ceux à garder (et leur
// manifeste signé, dont l'assistant root a besoin : SPEC § 22.5). La version
// en service et la précédente (liens) ne sont jamais supprimées.
func (i *Installateur) nettoyer(garder ...string) {
	entrees, err := os.ReadDir(i.Dossier)
	if err != nil {
		return
	}
	ok := map[string]bool{}
	for _, g := range append(garder, i.cible("current"), i.cible("precedent")) {
		if g == "" {
			continue
		}
		ok[g] = true
		ok[g+suffixeManifeste] = true
		ok[g+signature.Suffixe] = true
	}
	for _, e := range entrees {
		if strings.HasPrefix(e.Name(), ProduitCourant+"-") && !ok[e.Name()] {
			_ = os.Remove(filepath.Join(i.Dossier, e.Name()))
		}
	}
	i.oublierTelechargements()
}

// oublierTelechargements : un fichier « .telechargement-* » n'existe que
// pendant Installer ; s'il en reste un (agent tué en pleine écriture), il
// est retiré (revue du 27/11 : il n'était jamais nettoyé). Seulement ceux
// de plus d'une heure : jamais celui d'une installation en cours.
func (i *Installateur) oublierTelechargements() {
	entrees, err := os.ReadDir(i.Dossier)
	if err != nil {
		return
	}
	for _, e := range entrees {
		if !strings.HasPrefix(e.Name(), ".telechargement-") {
			continue
		}
		if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > time.Hour {
			_ = os.Remove(filepath.Join(i.Dossier, e.Name()))
		}
	}
}

// ecrireJSON : écriture atomique avec fsync (paquet atomique, revue du
// 16/12 ; avant, sans fsync).
func (i *Installateur) ecrireJSON(nom string, v any) error {
	brut, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return atomique.Ecrire(filepath.Join(i.Dossier, nom), brut, 0o600)
}
