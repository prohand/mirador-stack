// SPDX-License-Identifier: GPL-3.0-or-later

package majserveur

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Reprise d'une mise à jour coupée en route (bug n° 33 du 25/12) : VPS
// redémarré, service tué… Docker ne relance pas un conteneur arrêté par
// « compose stop » : le serveur restait éteint, et l'interface avec lui.
//
// Chaque mise à jour note où elle en est dans en-cours.json (dossier du
// service, à root), effacé à la fin. S'il est encore là au lancement
// suivant (mirador-maj-serveur.path le surveille, donc dès le démarrage du
// VPS), reprendre termine selon ce fichier ET le .env du compose, qui
// désigne la version à lancer :
//   - .env d'avant : rien n'a changé, le serveur est relancé ;
//   - .env de la nouvelle version : la fin normale est refaite (lancer,
//     attendre, puis succès ou retour arrière avec la copie de la base).
//     Une nouvelle version qui a déjà démarré n'est JAMAIS défaite ;
//   - .env changé à la main depuis : on ne touche à rien.

// NomSuivi : fichier du dossier DossierSauvegardes.
const NomSuivi = "en-cours.json"

// maxReprises : au-delà, le service ne recommence plus (une version qui
// ferait redémarrer la machine, par exemple).
const maxReprises = 3

const (
	phaseArret    = "arret"    // rien de changé (téléchargement, arrêt, copie de la base)
	phaseNouvelle = "nouvelle" // base copiée ; .env en cours de changement ou changé
	phaseRetour   = "retour"   // retour à l'ancienne version
)

// enCours : contenu de en-cours.json.
type enCours struct {
	Phase        string `json:"phase"`
	Version      string `json:"version"`
	Avant        string `json:"avant"`
	Debut        int64  `json:"debut"`
	Ref          string `json:"ref"`           // nouvelle image (par son empreinte)
	Copie        string `json:"copie"`         // nom du dossier de la copie de la base
	ImageAvant   string `json:"image_avant"`   // MIRADOR_IMAGE d'avant (vide : absente)
	VersionAvant string `json:"version_avant"` // MIRADOR_VERSION d'avant (vide : absente)
	Reprises     int    `json:"reprises"`
	SansBase     bool   `json:"sans_base,omitempty"` // retour arrière : base d'avant pas remise
}

// suivre note la mise à jour en cours sur le disque.
func (h *Hote) suivre(e enCours) error {
	h.suivi = &e
	return EcrireJSON(h.R.DossierSauvegardes, NomSuivi, e, 0o600)
}

func (h *Hote) oublierSuivi() {
	h.suivi = nil
	if err := os.Remove(filepath.Join(h.R.DossierSauvegardes, NomSuivi)); err != nil && !errors.Is(err, os.ErrNotExist) && h.Journal != nil {
		fmt.Fprintln(h.Journal, "suivi non effacé :", err)
	}
}

// reprendre termine une mise à jour coupée en route (aucune : rien à faire).
func (h *Hote) reprendre(ctx context.Context) error {
	var e enCours
	err := LireJSON(filepath.Join(h.R.DossierSauvegardes, NomSuivi), &e)
	var dernier Etat
	coupee := LireJSON(filepath.Join(h.R.DossierEtat, NomEtat), &dernier) == nil && dernier.Etat == EtatEnCours
	if errors.Is(err, ErrAbsent) && !coupee {
		return nil
	}
	h.etat = Etat{Etat: EtatEnCours, Version: e.Version, Avant: e.Avant, Debut: h.maintenant().Unix()}
	if coupee {
		h.etat.Version, h.etat.Avant, h.etat.Etapes = dernier.Version, dernier.Avant, dernier.Etapes // suite du déroulé affiché
	}
	h.noter("mise à jour coupée en route (machine redémarrée ?) : reprise")
	if err == nil {
		err = e.verifier()
	}
	if err != nil {
		// Coupée par une version plus ancienne de ce service (sans suivi),
		// ou suivi illisible : on relance ce que dit le .env.
		return h.relancer(ctx, "mise à jour coupée en route : serveur relancé avec la version du .env du compose, à vérifier")
	}
	e.Reprises++
	if err := h.suivre(e); err != nil {
		h.noter("suivi de la mise à jour non écrit : %v", err)
	}
	if e.Reprises > maxReprises {
		return h.finir(EtatEchec, fmt.Sprintf("mise à jour coupée %d fois : intervention à la main nécessaire (copie de la base : %s)", e.Reprises, e.Copie))
	}
	env, err := lireEnv(filepath.Join(h.R.DossierCompose, fichierEnv))
	if err != nil {
		return h.finir(EtatEchec, "mise à jour coupée en route, .env du compose illisible ("+err.Error()+") : intervention à la main nécessaire")
	}
	image := valeurEnv(env, "MIRADOR_IMAGE")
	switch {
	case e.Phase == phaseNouvelle && image == e.Ref:
		if h.dejaDemarree(e.Version) {
			_, _ = h.Docker.Lancer(ctx, "compose", "up", "-d", h.R.Service)
			return h.reussir(ctx)
		}
		return h.demarrerNouvelle(ctx)
	case e.Phase == phaseRetour && image == e.Ref:
		return h.revenir(ctx)
	case e.Phase == phaseRetour && image == e.ImageAvant:
		return h.relancerAncienne(ctx) // base déjà remise : ne pas la remettre deux fois
	case image == e.ImageAvant:
		return h.relancer(ctx, fmt.Sprintf("mise à jour vers %s coupée en route avant tout changement : serveur relancé en %s, refaire la demande", e.Version, e.Avant))
	}
	return h.finir(EtatEchec, "mise à jour coupée en route, et .env du compose changé depuis : rien n'a été touché, vérifier que le serveur tourne")
}

// relancer : « compose up -d » (sans effet si le serveur tourne déjà), puis
// fin en échec avec ce message.
func (h *Hote) relancer(ctx context.Context, message string) error {
	if _, err := h.Docker.Lancer(ctx, "compose", "up", "-d", h.R.Service); err != nil {
		return h.finir(EtatEchec, message+" ; mais il n'a PAS pu être relancé : "+err.Error())
	}
	return h.finir(EtatEchec, message)
}

// dejaDemarree : la nouvelle version a déjà démarré une fois. Sa présence a
// été effacée après l'arrêt de l'ancienne : elle seule a pu l'écrire depuis.
// Sans regarder les dates : l'horloge peut être fausse juste après un
// démarrage, et une mise à jour réussie ne doit pas être défaite.
func (h *Hote) dejaDemarree(version string) bool {
	if b, err := os.ReadFile(filepath.Join(h.R.DossierSauvegardes, fichierVersion)); err == nil && strings.TrimSpace(string(b)) == version { // #nosec G304 -- dossier du service (root)
		return true
	}
	var p Presence
	return LireJSON(filepath.Join(h.R.DossierDemande, NomPresence), &p) == nil && p.Version == version
}

// verifier : suivi complet et bien formé.
func (e enCours) verifier() error {
	if err := errors.Join(ValiderVersion(e.Version), ValiderVersion(e.Avant)); err != nil {
		return err
	}
	switch e.Phase {
	case phaseArret:
		return nil
	case phaseNouvelle, phaseRetour:
		if e.Ref != "" && strings.HasPrefix(e.Copie, "avant-") && filepath.Base(e.Copie) == e.Copie {
			return nil
		}
	}
	return errors.New(NomSuivi + " incomplet")
}

// remettreValeur : CLE=val, ou ligne retirée si elle n'existait pas (val vide).
func remettreValeur(lignes []string, cle, val string) []string {
	if val != "" {
		return avecValeur(lignes, cle, val)
	}
	var out []string
	for _, l := range lignes {
		if k, _, ok := strings.Cut(strings.TrimSpace(l), "="); ok && strings.TrimSpace(k) == cle {
			continue
		}
		out = append(out, l)
	}
	return out
}
