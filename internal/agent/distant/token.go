// SPDX-License-Identifier: GPL-3.0-or-later

package distant

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"mirador-stack/internal/protocole"
)

// Renouvellement automatique du token (SPEC § 196). Une fois par jour,
// l'agent demande au serveur s'il faut changer de token (le serveur décide :
// token de plus de 90 jours). S'il en reçoit un :
//  1. il l'écrit sur son disque (fichier temporaire puis renommage : jamais
//     de fichier à moitié écrit) ;
//  2. il redémarre sur place ; le nouveau processus lit le nouveau token ;
//  3. son premier envoi confirme le changement au serveur, qui garde
//     l'ancien valable encore 24 h.
//
// En cas d'échec à n'importe quelle étape, l'ancien token marche toujours :
// la machine ne peut pas se retrouver bloquée.
//
// Pas de demande si le dossier du token n'est pas modifiable par l'agent
// (token posé par l'administrateur, mode sans mirador-server), pendant
// l'essai d'une mise à jour, ni quand le token est refusé.

// RaisonToken : redémarrage pour utiliser un token renouvelé (relance sur
// place, comme pour une configuration modifiée).
const RaisonToken = "token renouvelé" // #nosec G101 -- texte du journal, pas un secret

// SurPlace : la raison du redémarrage demande une relance sur place (sans
// passer par systemd ni le gestionnaire de services de Windows).
func SurPlace(raison string) bool { return raison == RaisonConfiguration || raison == RaisonToken }

// Rythme des demandes : la première 10 min à 1 h après le démarrage, puis
// une par jour (± 20 %).
const (
	premiereDemandeToken = 10 * time.Minute
	rythmeDemandeToken   = 24 * time.Hour
)

func (l *Lien) boucleToken(ctx context.Context) {
	if l.fichierToken() == "" {
		return
	}
	attente := l.premierDelaiToken
	if attente == 0 {
		attente = premiereDemandeToken + alea(25*time.Minute)
	}
	for {
		if !attendre(ctx, attente) {
			return
		}
		attente = alea(rythmeDemandeToken)
		if l.rythmeToken > 0 {
			attente = l.rythmeToken
		}
		fini, err := l.demanderToken(ctx)
		if err != nil {
			l.Journal.Warn("renouvellement du token", "erreur", err)
		}
		if fini {
			return
		}
	}
}

// fichierToken : chemin du token de l'agent (” : pas de renouvellement).
func (l *Lien) fichierToken() string { return l.Cfg.FichierToken }

// demanderToken : une demande. fini : plus rien à faire jusqu'au prochain
// démarrage (serveur trop ancien, nouveau token enregistré, dossier non
// modifiable).
func (l *Lien) demanderToken(ctx context.Context) (fini bool, err error) {
	if l.Refus.Actif() {
		return false, nil // token refusé : le problème est ailleurs
	}
	if l.Installateur != nil {
		if e, _ := l.Installateur.EnEssai(); e != nil {
			return false, nil // mise à jour à l'essai : pas de redémarrage de plus
		}
	}
	chemin := l.fichierToken()
	if err := dossierModifiable(filepath.Dir(chemin)); err != nil {
		l.Journal.Info("token posé par l'administrateur (dossier non modifiable par l'agent) : pas de renouvellement automatique", "dossier", filepath.Dir(chemin))
		return true, nil
	}
	ctx, annuler := context.WithTimeout(ctx, 30*time.Second)
	defer annuler()
	resp, brut, err := l.requete(ctx, http.MethodPost, protocole.CheminToken, nil, nil, 4<<10)
	if err != nil {
		return false, err
	}
	switch resp.StatusCode {
	case http.StatusNoContent:
		return false, nil // token encore récent
	case http.StatusNotFound:
		return true, nil // serveur d'avant le § 196
	case http.StatusOK:
	default:
		return false, errors.New("réponse HTTP " + resp.Status)
	}
	var r protocole.ReponseToken
	if err := json.Unmarshal(brut, &r); err != nil {
		return false, errors.New("réponse illisible")
	}
	if len(r.Token) < 20 || len(r.Token) > 256 || strings.ContainsAny(r.Token, " \t\r\n") {
		return false, errors.New("token reçu mal formé")
	}
	if err := ecrireToken(chemin, r.Token); err != nil {
		// L'ancien token reste valable ; demain, le serveur en remet un autre.
		return false, errors.Join(errors.New("nouveau token non enregistré, l'ancien reste valable"), err)
	}
	l.Journal.Info("token renouvelé par le serveur : enregistré, redémarrage pour l'utiliser")
	if l.Redemarrer != nil {
		l.Redemarrer(RaisonToken)
	}
	return true, nil
}

// dossierModifiable : l'agent peut-il créer un fichier dans le dossier ?
func dossierModifiable(dossier string) error {
	f, err := os.CreateTemp(dossier, ".essai-*")
	if err != nil {
		return err
	}
	nom := f.Name()
	return errors.Join(f.Close(), os.Remove(nom))
}
