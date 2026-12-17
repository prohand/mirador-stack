// SPDX-License-Identifier: GPL-3.0-or-later

// Package epingle : épinglage TLS par empreinte SHA-256, commun aux
// clients du collecteur (UniFi, Leazone, exporteurs, cartes de gestion,
// vSphere). Revue du 16/12 (SPEC § 230.4) : la même fonction était
// recopiée cinq fois.
package epingle

import (
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
)

// Epingle : règle de vérification d'un client et dernier certificat vu.
type Epingle struct {
	attendue  string // empreinte réglée (hex, minuscules) ; vide : aucune
	premierVu bool   // sans empreinte : retenir le premier certificat vu
	ecart     error  // erreur rendue quand le certificat ne correspond pas

	mu     sync.Mutex
	vue    string // empreinte du dernier certificat vu
	gardee string // premier certificat vu (mode premierVu)
}

// Nouvelle prépare la règle.
//   - attendue non vide : seul ce certificat est accepté.
//   - attendue vide et premierVu : certificat fait maison accepté, mais le
//     premier vu est retenu tant que le client vit ; un autre certificat
//     ensuite est refusé (sinon le mot de passe peut partir vers n'importe
//     quelle machine du LAN qui prend l'adresse).
//   - attendue vide sans premierVu : vérification normale par les CA.
//
// ecart : erreur propre au client (motif « empreinte » côté serveur).
func Nouvelle(attendue string, premierVu bool, ecart error) *Epingle {
	return &Epingle{attendue: attendue, premierVu: premierVu, ecart: ecart}
}

// Empreinte : SHA-256 du certificat, en hexadécimal.
func Empreinte(brut []byte) string {
	h := sha256.Sum256(brut)
	return hex.EncodeToString(h[:])
}

// Vue : empreinte du dernier certificat vu (pour l'afficher et pouvoir
// l'épingler dans l'interface) ; vide avant la première connexion.
func (e *Epingle) Vue() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.vue
}

// TLS : configuration du client, TLS 1.2 au moins.
func (e *Epingle) TLS() *tls.Config {
	cfg := &tls.Config{MinVersion: tls.VersionTLS12}
	if e.attendue == "" && !e.premierVu {
		return cfg
	}
	// #nosec G402 -- vérification par les CA remplacée par l'empreinte
	// (VerifyConnection ci-dessous) : épinglée, ou premier certificat vu
	// gardé (certificat fait maison sur le LAN, choix affiché dans
	// l'interface).
	cfg.InsecureSkipVerify = true
	// VerifyConnection : appelée à chaque connexion, y compris une session
	// TLS reprise (VerifyPeerCertificate ne l'est pas).
	cfg.VerifyConnection = e.verifier
	return cfg
}

func (e *Epingle) verifier(cs tls.ConnectionState) error {
	if len(cs.PeerCertificates) == 0 {
		return errors.New("aucun certificat")
	}
	vue := Empreinte(cs.PeerCertificates[0].Raw)
	e.mu.Lock()
	defer e.mu.Unlock()
	e.vue = vue
	switch {
	case e.attendue != "":
		if vue != e.attendue {
			return e.ecart
		}
	case e.gardee == "":
		e.gardee = vue
	case vue != e.gardee:
		return fmt.Errorf("%w (changé depuis la première connexion : épingler la nouvelle empreinte ou redémarrer le collecteur)", e.ecart)
	}
	return nil
}
