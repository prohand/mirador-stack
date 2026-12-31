// SPDX-License-Identifier: GPL-3.0-or-later

package majagent

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"mirador-stack/internal/atomique"
	"mirador-stack/internal/protocole"
	"mirador-stack/internal/signature"
)

// Passage à la nouvelle clé (SPEC § 579). Le document « nouvelle clé », signé
// par la clé Ed25519 posée à l'installation, arrive avec une mise à jour.
//
// La machine ne l'adopte que si CETTE version porte déjà les signatures de la
// nouvelle clé : un document arrivé trop tôt bloquerait toutes ses mises à
// jour. Une fois adoptée, Ed25519 ne suffit plus et aucun autre document n'est
// accepté.
//
// L'agent garde le document dans son dossier et le revérifie à chaque lecture ;
// l'assistant root le vérifie à son tour, puis écrit la clé chez lui. Un
// collecteur n'a pas d'assistant root : son document gardé suffit.

// NomAnnonce : document gardé, dans le dossier des binaires de l'agent.
const NomAnnonce = "nouvelle-cle.json"

// ErrAnnonceGardee : document gardé abîmé. Jamais un retour silencieux à
// Ed25519 seul.
var ErrAnnonceGardee = errors.New("document de nouvelle clé gardé illisible (" + NomAnnonce + ") : relancer le script d'installation avec --cle-publique")

// verifierAnnonce : clé annoncée, si une clé Ed25519 connue l'a signée.
func verifierAnnonce(a *signature.Annonce, connues string) (*signature.Publique, error) {
	pub, _, err := cles(connues)
	if err != nil {
		return nil, err
	}
	return a.Verifier(pub)
}

// VerifierAnnonce : pour le serveur, avant de garder un document.
func VerifierAnnonce(a *signature.Annonce, connues string) error {
	_, err := verifierAnnonce(a, connues)
	return err
}

// AnnonceUtile : ce document est bon, et cette version est signée par la clé
// qu'il annonce.
func AnnonceUtile(m *protocole.Manifeste, a *signature.Annonce, connues string) bool {
	if a == nil || m.Signatures == nil {
		return false
	}
	p, err := verifierAnnonce(a, connues)
	return err == nil && p.Verifier(m.MessageSigne(), m.Signatures) == nil
}

// AvecNouvelleCle ajoute aux clés de la machine la nouvelle clé : celle qu'elle
// a déjà adoptée, sinon celle qui arrive avec cette version (adoptee : à garder
// avec GarderAnnonce). Un document reçu mais inutile est ignoré : la version
// est alors jugée avec les clés d'avant.
func AvecNouvelleCle(dossier, connues string, m *protocole.Manifeste, recue *signature.Annonce) (toutes string, adoptee *signature.Annonce, err error) {
	if _, doubles, err := cles(connues); err != nil || len(doubles) > 0 {
		return connues, nil, ignorerSansCle(err)
	}
	gardee, err := lireAnnonceGardee(dossier)
	if gardee != nil {
		if err = VerifierAnnonce(gardee, connues); err == nil {
			return connues + "," + gardee.Cle, nil, nil
		}
	}
	if AnnonceUtile(m, recue, connues) {
		return connues + "," + recue.Cle, recue, nil
	}
	if err != nil {
		return "", nil, ErrAnnonceGardee
	}
	return connues, nil, nil
}

// ignorerSansCle : aucune clé connue n'est pas une erreur ici, la vérification
// du manifeste le dira.
func ignorerSansCle(err error) error {
	if errors.Is(err, ErrSansCle) {
		return nil
	}
	return err
}

func lireAnnonceGardee(dossier string) (*signature.Annonce, error) {
	brut, err := os.ReadFile(filepath.Join(dossier, NomAnnonce)) // #nosec G304 -- dossier de l'agent
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return signature.LireAnnonce(brut)
}

// GarderAnnonce : document adopté, gardé avant d'installer quoi que ce soit.
func GarderAnnonce(dossier string, a *signature.Annonce) error {
	brut, err := json.Marshal(a)
	if err != nil {
		return err
	}
	return atomique.Ecrire(filepath.Join(dossier, NomAnnonce), brut, 0o644)
}

// EcrireCleDouble : clé adoptée par root, dans SON fichier (FichierClesDoubles).
func EcrireCleDouble(chemin, cle string) error {
	if err := atomique.Ecrire(chemin, []byte("# Clé PUBLIQUE de signature (P-384 et ML-DSA), vérifiée par root (SPEC § 579)\n"+cle+"\n"), 0o644); err != nil {
		return fmt.Errorf("nouvelle clé : %w", err)
	}
	return nil
}

// EmpreintesDoubles : clés doubles que cette machine exige (SPEC § 581) : celles
// du fichier root, sinon celle du document adopté.
func EmpreintesDoubles(dossier, connues string) (out []string) {
	if gardee, _ := lireAnnonceGardee(dossier); gardee != nil && VerifierAnnonce(gardee, connues) == nil {
		connues += "," + gardee.Cle
	}
	for _, k := range strings.Split(connues, ",") {
		if e := EmpreinteCle(k); signature.EstDouble(k) && e != "" && !slices.Contains(out, e) {
			out = append(out, e)
		}
	}
	return out
}
