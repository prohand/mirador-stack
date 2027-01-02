// SPDX-License-Identifier: GPL-3.0-or-later

package sauvapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"mirador-stack/internal/agent/config"
	"mirador-stack/internal/collecteur/epingle"
	"mirador-stack/internal/collecteur/jsonborne"
)

// Client HTTP commun à Veeam, Commvault et Synology : JSON seulement, écrit avec la
// bibliothèque standard (aucune dépendance ajoutée). Mêmes règles que les
// hôtes VMware : adresse du LAN seulement (contrôlée à chaque connexion),
// TLS 1.2 au moins, certificat épinglé ou premier vu gardé, pas de proxy
// ni de redirection, réponse bornée.

// tailleMaxReponse : une réponse (500 travaux Veeam ≈ 400 Kio).
const tailleMaxReponse = 16 << 20

// controleLAN : contrôle de l'adresse jointe (remplacé dans les tests).
var controleLAN = config.ControleLAN

// Erreurs repérables (motifs envoyés au serveur).
var (
	errIdentifiants = errors.New("identifiants refusés par le serveur de sauvegarde")
	errDroits       = errors.New("accès interdit : le compte n'a pas le droit de lecture")
	errEmpreinte    = errors.New("certificat du serveur différent de l'empreinte épinglée")
	errReponse      = errors.New("réponse illisible ou trop grande")
	errSecret       = errors.New("mot de passe non déchiffré par le serveur Mirador")
	errAPI          = errors.New("API introuvable à cette adresse (port ou version)")
	errCode2FA      = errors.New("code de double authentification demandé ou refusé")
	errBloque       = errors.New("adresse du collecteur bloquée par le serveur de sauvegarde")
	errMdpExpire    = errors.New("mot de passe expiré ou à changer")
	errSansOutil    = errors.New("ni Hyper Backup ni Active Backup for Business sur ce NAS")
)

// client : connexion à un serveur, gardée entre deux lectures (un seul
// login tant que le jeton vit : moins de journaux de connexion là-bas).
type client struct {
	cfg     config.SauvegardeAPI
	http    *http.Client
	epingle *epingle.Epingle
	base    string // https://hôte:port, sans « / » final
}

func nouveauClient(cfg config.SauvegardeAPI) *client {
	c := &client{cfg: cfg, base: strings.TrimSuffix(cfg.Adresse, "/")}
	c.epingle = epingle.Nouvelle(cfg.Empreinte, true, errEmpreinte)
	d := &net.Dialer{Timeout: 10 * time.Second, Control: controleLAN}
	c.http = &http.Client{Timeout: 60 * time.Second,
		Transport: &http.Transport{Proxy: nil, DialContext: d.DialContext, TLSClientConfig: c.epingle.TLS(),
			MaxIdleConns: 1, MaxConnsPerHost: 1, IdleConnTimeout: 70 * time.Minute},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return c
}

// maxLus : éléments gardés d'une liste de la réponse ; les suivants sont lus
// puis jetés sans allocation. Large : une semaine d'un gros Commvault.
const maxLus = 10000

// maxDepots : dépôts gardés par serveur de sauvegarde.
const maxDepots = 200

// listeBornee : liste d'une réponse, au plus maxLus éléments (SPEC § 274 :
// 16 Mio de « {} » faisaient plus de 2 Gio de mémoire, donc l'arrêt du
// collecteur).
type listeBornee[T any] []T

func (l *listeBornee[T]) UnmarshalJSON(b []byte) (err error) {
	*l, err = jsonborne.Liste[T](b, maxLus)
	return err
}

// appel : une requête ; v reçoit le JSON de la réponse (nil : ignorée).
// Codes 401 et 403 : erreurs repérables ; 404 : errAPI. entetes : paires
// nom, valeur.
func (c *client) appel(ctx context.Context, methode, chemin string, corps io.Reader, typeCorps string, v any, entetes ...string) error {
	req, err := http.NewRequestWithContext(ctx, methode, c.base+chemin, corps)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "mirador-collector")
	if typeCorps != "" {
		req.Header.Set("Content-Type", typeCorps)
	}
	for i := 0; i+1 < len(entetes); i += 2 {
		req.Header.Set(entetes[i], entetes[i+1])
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	lecteur := io.LimitReader(resp.Body, tailleMaxReponse+1)
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		_, _ = io.Copy(io.Discard, io.LimitReader(lecteur, 64<<10))
		return errIdentifiants
	case resp.StatusCode == http.StatusForbidden:
		_, _ = io.Copy(io.Discard, io.LimitReader(lecteur, 64<<10))
		return errDroits
	case resp.StatusCode == http.StatusNotFound:
		_, _ = io.Copy(io.Discard, io.LimitReader(lecteur, 64<<10))
		return errAPI
	case resp.StatusCode < 200 || resp.StatusCode > 299:
		// Veeam : erreur de connexion en 400 (« invalid_grant »).
		var e struct {
			Erreur string `json:"error"`
		}
		brut, _ := io.ReadAll(io.LimitReader(lecteur, 64<<10))
		if resp.StatusCode == http.StatusBadRequest && json.Unmarshal(brut, &e) == nil && e.Erreur == "invalid_grant" {
			return errIdentifiants
		}
		return fmt.Errorf("%s → HTTP %d", chemin, resp.StatusCode)
	}
	if v == nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(lecteur, 64<<10))
		return nil
	}
	brut, err := io.ReadAll(lecteur)
	if err != nil {
		return err
	}
	if len(brut) > tailleMaxReponse || json.Unmarshal(brut, v) != nil {
		return errReponse
	}
	return nil
}

// fermerConnexions : connexions inactives fermées (arrêt).
func (c *client) fermerConnexions() { c.http.CloseIdleConnections() }
