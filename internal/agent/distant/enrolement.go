// SPDX-License-Identifier: GPL-3.0-or-later

package distant

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mirador-stack/internal/atomique"
	"net/http"
	"os"
	"regexp"
	"runtime"
	"strings"
	"time"

	"mirador-stack/internal/agent/envoi"
	"mirador-stack/internal/protocole"
	"mirador-stack/internal/version"
)

// Enrolement : première connexion d'une machine (SPEC.md, « Enrôlement ») :
//  1. le script d'installation reçoit un jeton à usage unique, généré dans
//     l'interface ;
//  2. l'agent l'envoie ; la machine apparaît « en attente d'approbation » ;
//  3. l'agent redemande de temps en temps ; une fois approuvée, il reçoit son
//     token définitif, l'écrit dans son fichier (0600) et n'a plus besoin du
//     jeton d'enrôlement.
type Enrolement struct {
	URL          string // https://serveur/api/agent/v1/enroll
	Jeton        string
	NomPropose   string
	SitePropose  string // site et type proposés (le serveur garde ceux du jeton s'il y en a)
	EnvPropose   string
	FichierToken string
	// FichierIdentifiant : identifiant aléatoire de cette demande, gardé sur
	// disque (SPEC § 170) : un agent relancé pendant l'attente (redémarrage
	// de la machine) reste reconnu par le serveur. Vide : en mémoire seulement.
	FichierIdentifiant string
	Client             *http.Client
	AttenteMin         time.Duration // entre deux demandes (défaut 30 s)
	AttenteMax         time.Duration // plafond du délai demandé par le serveur (défaut 5 min)
	Journal            *slog.Logger  // nil : rien n'est écrit
}

// NouveauClient : client HTTPS des échanges avec le serveur (TLS 1.2 minimum,
// autorités du système, proxy de l'environnement, pas de redirection).
func NouveauClient() *http.Client {
	return &http.Client{
		Timeout: 5 * time.Minute, // un binaire de mise à jour peut être long à venir
		// Connexions HTTP/2 vérifiées (ping) : voir envoi.TransportServeur.
		Transport: envoi.TransportServeur(),
		// Jamais de redirection suivie : le jeton d'enrôlement et le token
		// ne partent que vers l'adresse réglée (revue du 16/12, SPEC § 230).
		CheckRedirect: envoi.SansRedirection,
	}
}

// ErrRefuse : jeton invalide, expiré, ou demande rejetée dans l'interface.
var ErrRefuse = errors.New("enrôlement refusé")

// Executer demande l'enrôlement jusqu'à l'approbation (ou l'arrêt du contexte).
func (e *Enrolement) Executer(ctx context.Context) error {
	if e.AttenteMin == 0 {
		e.AttenteMin = 30 * time.Second
	}
	if e.AttenteMax == 0 {
		e.AttenteMax = 5 * time.Minute
	}
	id, err := identifiantDemande(e.FichierIdentifiant)
	if err != nil {
		return err
	}
	demande := protocole.DemandeEnrolement{
		Jeton: e.Jeton, NomPropose: e.NomPropose, SitePropose: e.SitePropose, EnvPropose: e.EnvPropose, Version: version.Version,
		Architecture: runtime.GOARCH, Identifiant: id,
	}
	// Dernière erreur écrite au journal, et quand : la même n'est redite
	// qu'une fois par heure (bug n° 60 du 25/12 : rien n'était écrit, une
	// machine sans accès au serveur attendait sans fin en silence).
	derniereErreur, ecriteLe := "", time.Time{}
	for {
		rep, err := e.demander(ctx, demande)
		attente := e.AttenteMin
		if err == nil && derniereErreur != "" {
			derniereErreur = ""
			e.journal(slog.LevelInfo, "enrôlement : serveur joint, en attente d'approbation dans mirador")
		}
		switch {
		case err != nil: // on réessaie
			if ctx.Err() != nil {
				return ctx.Err()
			}
			m := rePortLocal.ReplaceAllString(err.Error(), "")
			if m != derniereErreur || time.Since(ecriteLe) >= time.Hour {
				derniereErreur, ecriteLe = m, time.Now()
				e.journal(slog.LevelWarn, "enrôlement : demande non aboutie, nouvel essai toutes les "+attente.String()+
					" (détail : option -diagnostic)", "erreur", m)
			}
		case rep.Statut == protocole.Refuse:
			return fmt.Errorf("%w : %s", ErrRefuse, rep.Message)
		case rep.Statut == protocole.Approuve:
			if len(rep.Token) < 32 {
				return errors.New("token définitif trop court")
			}
			return ecrireToken(e.FichierToken, rep.Token)
		case rep.Attente > 0:
			attente = max(attente, time.Duration(rep.Attente)*time.Second)
		}
		attente = min(attente, e.AttenteMax)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(attente):
		}
	}
}

// rePortLocal : « read tcp 10.0.0.2:41234->10.0.0.1:443 » ; le port local
// change à chaque essai, pas la cause.
var rePortLocal = regexp.MustCompile(`\S+->`)

func (e *Enrolement) journal(niveau slog.Level, texte string, args ...any) {
	if e.Journal != nil {
		e.Journal.Log(context.Background(), niveau, texte, args...)
	}
}

func (e *Enrolement) demander(ctx context.Context, d protocole.DemandeEnrolement) (*protocole.ReponseEnrolement, error) {
	corps, err := json.Marshal(d)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.URL, bytes.NewReader(corps))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(protocole.EnteteProtocole, "1")
	resp, err := e.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		return nil, fmt.Errorf("enrôlement : HTTP %d", resp.StatusCode)
	}
	var rep protocole.ReponseEnrolement
	dec := json.NewDecoder(io.LimitReader(resp.Body, 64<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&rep); err != nil {
		return nil, err
	}
	return &rep, nil
}

// identifiantDemande : 128 bits aléatoires en hexadécimal, repris du fichier
// s'il en contient déjà un (même demande après une relance), sinon tirés et
// écrits (0600). Fichier impossible à écrire : l'identifiant reste en mémoire.
func identifiantDemande(chemin string) (string, error) {
	if chemin != "" {
		if brut, err := os.ReadFile(chemin); err == nil { // #nosec G304 -- chemin fixe, dans le dossier d'état de l'agent
			if id := strings.TrimSpace(string(brut)); formatIdentifiant.MatchString(id) {
				return id, nil
			}
		}
	}
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	id := hex.EncodeToString(b)
	if chemin != "" {
		_ = os.WriteFile(chemin, []byte(id+"\n"), 0o600)
	}
	return id, nil
}

var formatIdentifiant = regexp.MustCompile(`^[0-9a-f]{32}$`)

// ecrireToken enregistre le token définitif (0600, écriture atomique avec
// fsync : paquet atomique, revue du 16/12).
func ecrireToken(chemin, token string) error {
	return atomique.Ecrire(chemin, []byte(token+"\n"), 0o600)
}
