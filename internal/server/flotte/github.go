// SPDX-License-Identifier: GPL-3.0-or-later

package flotte

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"mirador-stack/internal/agent/majagent"
	"mirador-stack/internal/protocole"
	"mirador-stack/internal/signature"
)

// Versions signées par la CI de GitHub (choix du 11/11, SPEC § 18.26) : à
// chaque tag « vX.Y.Z », la CI compile l'agent, le signe avec la clé gardée
// dans les secrets GitHub et ajoute à la Release :
//   mirador-agent-X.Y.Z-linux-ARCH et mirador-agent-X.Y.Z-linux-ARCH.manifeste.json
//   (et de même mirador-collector-…, facultatif)
// L'interface importe ces fichiers ; le serveur vérifie la signature avec
// les clés publiques réglées (il n'a jamais la clé privée). Le dépôt source
// est un réglage : un fork règle le sien (et sa propre clé).

// DepotDefaut : dépôt officiel. Ses versions ne sont acceptées que si sa clé
// publique est réglée : un fork qui garde ce défaut avec sa propre clé voit
// simplement l'import refusé (signature).
const DepotDefaut = "prohand/mirador-stack"

const cleDepot = "maj.depot_versions"

var (
	formatDepot = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,38}/[A-Za-z0-9._-]{1,100}$`)
	formatTag   = regexp.MustCompile(`^v?([0-9]{1,5}\.[0-9]{1,5}\.[0-9]{1,5})$`)
)

// LireDepot : dépôt GitHub d'où importer les versions.
func LireDepot(ctx context.Context, db *sql.DB) (string, error) {
	var v string
	err := db.QueryRowContext(ctx, `SELECT valeur FROM reglages WHERE cle = ?`, cleDepot).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return DepotDefaut, nil
	}
	return v, err
}

// DefinirDepot : « propriétaire/dépôt » (audit).
func DefinirDepot(ctx context.Context, db *sql.DB, depot, qui string, maintenant time.Time) error {
	depot = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(depot), "https://github.com/"))
	depot = strings.TrimSuffix(depot, "/")
	if !formatDepot.MatchString(depot) {
		return errors.New("dépôt : « propriétaire/nom » attendu (ex. " + DepotDefaut + ")")
	}
	avant, err := LireDepot(ctx, db)
	if err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // sans effet après Commit
	if _, err := tx.ExecContext(ctx, `INSERT INTO reglages(cle, valeur, modifie_le, modifie_par) VALUES (?, ?, ?, ?)
		ON CONFLICT(cle) DO UPDATE SET valeur = excluded.valeur, modifie_le = excluded.modifie_le, modifie_par = excluded.modifie_par`,
		cleDepot, depot, maintenant.Unix(), qui); err != nil {
		return err
	}
	if err := audit(ctx, tx, maintenant.Unix(), qui, "depot_versions", "", avant, depot, ""); err != nil {
		return err
	}
	return tx.Commit()
}

// SourceGitHub : où et comment télécharger (adresse remplaçable dans les tests).
type SourceGitHub struct {
	Base   string       // défaut https://github.com
	Client *http.Client // défaut : clientGitHub()
	// Architectures : seules celles-ci sont importées (vide = toutes). Par
	// défaut, l'interface passe celles du parc (SPEC § 22.6).
	Architectures map[string]bool
}

// clientGitHub : HTTPS seulement ; redirections suivies seulement vers
// GitHub (les fichiers des Releases sont servis par *.githubusercontent.com).
func clientGitHub() *http.Client {
	return &http.Client{Timeout: 3 * time.Minute,
		CheckRedirect: func(r *http.Request, via []*http.Request) error {
			h := r.URL.Hostname()
			if len(via) > 3 || r.URL.Scheme != "https" ||
				(h != "github.com" && !strings.HasSuffix(h, ".githubusercontent.com")) {
				return errors.New("redirection refusée : " + r.URL.Redacted())
			}
			return nil
		}}
}

// ImporterGitHub : importe la version « tag » (vX.Y.Z) du dépôt : pour chaque
// architecture, manifeste signé + binaire, vérifiés puis publiés (Publier).
// Une architecture absente de la Release est sautée ; au moins une exigée.
// Renvoie les architectures importées.
func ImporterGitHub(ctx context.Context, db *sql.DB, dossier string, src SourceGitHub, depot, tag, qui string, maintenant time.Time) ([]string, error) {
	if !formatDepot.MatchString(depot) {
		return nil, errors.New("dépôt invalide")
	}
	m := formatTag.FindStringSubmatch(strings.TrimSpace(tag))
	if m == nil {
		return nil, errors.New("version : vX.Y.Z attendu (ex. v0.2.9)")
	}
	version := m[1]
	if src.Base == "" {
		src.Base = "https://github.com"
	}
	if src.Client == nil {
		src.Client = clientGitHub()
	}
	var faites []string
	var erreurs []error
	// Agent puis collecteur (SPEC § 23.13) : le collecteur est facultatif
	// (versions d'avant l'étape 6, ou pas encore publié pour ce tag).
	for _, produit := range []string{protocole.ProduitAgent, protocole.ProduitCollecteur} {
		for _, arch := range []string{"amd64", "arm64", "arm"} { // arm : absent des versions d'avant (ignoré)
			if len(src.Architectures) > 0 && !src.Architectures[arch] {
				continue // architecture absente du parc
			}
			fait, err := importerUn(ctx, db, dossier, src, depot, produit, version, arch, qui, maintenant)
			if err != nil {
				if errors.Is(err, errSansCle) {
					return faites, err
				}
				erreurs = append(erreurs, err)
			}
			if fait {
				nom := arch
				if produit != protocole.ProduitAgent {
					nom = "collecteur " + arch
				}
				faites = append(faites, nom)
			}
		}
	}
	if len(faites) == 0 && len(erreurs) == 0 {
		return nil, fmt.Errorf("aucune version signée v%s dans les Releases de %s (CI pas finie, ou clé de signature absente des secrets GitHub ?)", version, depot)
	}
	return faites, errors.Join(erreurs...)
}

var (
	errAbsent  = errors.New("absent")
	errSansCle = errors.New("aucune clé publique réglée : la saisir d'abord (Clé publique de signature)")
)

// importerUn : manifeste signé puis binaire d'un produit et d'une
// architecture. Absent de la Release : (false, nil).
func importerUn(ctx context.Context, db *sql.DB, dossier string, src SourceGitHub, depot, produit, version, arch, qui string, maintenant time.Time) (bool, error) {
	nom := nomBinaire(produit, version, arch)
	quoi := arch
	if produit != protocole.ProduitAgent {
		quoi = produit + " " + arch
	}
	base := src.Base + "/" + depot + "/releases/download/" + url.PathEscape("v"+version) + "/"
	brutM, err := telechargerGitHub(ctx, src.Client, base+nom+".manifeste.json", 64<<10)
	if errors.Is(err, errAbsent) {
		return false, nil // non publié pour ce tag
	}
	if err != nil {
		return false, fmt.Errorf("%s : manifeste : %w", quoi, err)
	}
	var man protocole.Manifeste
	dec := json.NewDecoder(bytes.NewReader(brutM))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&man); err != nil {
		return false, fmt.Errorf("%s : manifeste illisible : %w", quoi, err)
	}
	if man.Version != version || man.Architecture != arch || man.ProduitEffectif() != produit {
		return false, fmt.Errorf("%s : manifeste pour %s %s/%s", quoi, man.ProduitEffectif(), man.Version, man.Architecture)
	}
	// Signature vérifiée AVANT de télécharger le binaire (comme l'agent).
	cles, err := clesVerification(ctx, db)
	if err != nil {
		return false, err
	}
	if cles == "" {
		return false, errSansCle
	}
	if err := majagent.VerifierSignature(&man, cles); err != nil {
		return false, fmt.Errorf("%s : %w (version signée par une autre clé ?)", quoi, err)
	}
	// Nouvelles signatures (SPEC § 578), si la version en a : gardées pour les
	// machines qui connaissent la nouvelle clé, ce sont elles qui les vérifient.
	brutS, err := telechargerGitHub(ctx, src.Client, base+nom+signature.Suffixe, signature.TailleMaxFichier)
	if err == nil {
		man.Signatures, err = signature.Lire(brutS)
	}
	if err != nil && !errors.Is(err, errAbsent) {
		return false, fmt.Errorf("%s : signatures : %w", quoi, err)
	}
	bin, err := telechargerGitHub(ctx, src.Client, base+nom, majagent.TailleMax)
	if err != nil {
		return false, fmt.Errorf("%s : binaire : %w", quoi, err)
	}
	if err := Publier(ctx, db, dossier, &man, bin, qui, maintenant); err != nil {
		return false, fmt.Errorf("%s : %w", quoi, err)
	}
	return true, nil
}

func telechargerGitHub(ctx context.Context, client *http.Client, adresse string, max int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, adresse, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "mirador-server")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return nil, errAbsent
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("réponse %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > max {
		return nil, errors.New("fichier trop gros")
	}
	return b, nil
}

// DerniereVersionGitHub : dernière version finale publiée du dépôt (« X.Y.Z »),
// lue sur la redirection de github.com/DEPOT/releases/latest (pas d'API :
// pas de limite de requêtes, pas de jeton). Pour la page « Mise à jour du
// serveur » (SPEC § 102).
func DerniereVersionGitHub(ctx context.Context, src SourceGitHub, depot string) (string, error) {
	tag, err := DernierTagGitHub(ctx, src, depot)
	if err != nil {
		return "", err
	}
	m := formatTag.FindStringSubmatch(tag)
	if m == nil {
		return "", fmt.Errorf("dernière version %q : pas au format vX.Y.Z", tag)
	}
	return m[1], nil
}

// DernierTagGitHub : le nom de cette version, tel que publié (« 2026-12a »).
func DernierTagGitHub(ctx context.Context, src SourceGitHub, depot string) (string, error) {
	if !formatDepot.MatchString(depot) {
		return "", errors.New("dépôt invalide")
	}
	base := src.Base
	if base == "" {
		base = "https://github.com"
	}
	client := &http.Client{Timeout: 10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if src.Client != nil {
		client.Transport = src.Client.Transport
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, base+"/"+depot+"/releases/latest", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "mirador-server")
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	_ = resp.Body.Close()
	if resp.StatusCode < 300 || resp.StatusCode > 399 {
		return "", fmt.Errorf("réponse %d (aucune version publiée ?)", resp.StatusCode)
	}
	loc := resp.Header.Get("Location")
	i := strings.LastIndex(loc, "/tag/")
	if i < 0 {
		return "", errors.New("réponse inattendue de GitHub")
	}
	tag, err := url.PathUnescape(loc[i+len("/tag/"):])
	if err != nil || tag == "" || len(tag) > 50 {
		return "", errors.New("réponse inattendue de GitHub")
	}
	return tag, nil
}
