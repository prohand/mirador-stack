// SPDX-License-Identifier: GPL-3.0-or-later

package leazone

import (
	"crypto/x509"
	"errors"
	"net"
	"strings"
	"syscall"
)

// Motifs d'échec envoyés au serveur (série mirador_releve_erreur) : une
// liste fermée de mots courts, jamais le texte de l'erreur (pas de fuite du
// jeton, pas d'étiquette à valeurs sans fin). Le texte complet reste dans le
// journal du collecteur. La console traduit chaque motif en phrase.
const (
	MotifInjoignable   = "injoignable"    // pas de réponse (pare-feu, mauvaise IP)
	MotifRefuse        = "refuse"         // rien n'écoute sur ce port
	MotifDNS           = "dns"            // nom inconnu
	MotifHorsLAN       = "hors_lan"       // le nom mène hors du LAN
	MotifCertificatNom = "certificat_nom" // certificat pour un autre nom
	MotifCertificat    = "certificat"     // certificat non reconnu
	MotifEmpreinte     = "empreinte"      // certificat ≠ empreinte épinglée
	MotifJeton         = "jeton"          // HTTP 401
	MotifDroits        = "droits"         // HTTP 403
	MotifHTTP          = "http"           // autre code HTTP
	MotifReponse       = "reponse"        // réponse illisible ou trop grande
	MotifSecret        = "secret"         // jeton resté chiffré
	MotifAutre         = "autre"
)

// Erreurs repérables par errors.Is (sans lire leur texte).
var (
	errJeton     = errors.New("Leazone : jeton refusé (révoqué, expiré, ou second facteur exigé pour son compte)")
	errDroits    = errors.New("Leazone : droits insuffisants (compte « readonly » au moins)")
	errEmpreinte = errors.New("certificat de Leazone différent de l'empreinte épinglée")
	errReponse   = errors.New("Leazone : réponse illisible")
	errAbsent    = errors.New("Leazone : point de l'API absent (version ancienne)")
)

// Motif : motif court d'une erreur de relevé.
func Motif(err error) string {
	var dns *net.DNSError
	var nom x509.HostnameError
	var autorite x509.UnknownAuthorityError
	var invalide x509.CertificateInvalidError
	var ne net.Error
	switch {
	case err == nil:
		return ""
	case errors.Is(err, errSecret):
		return MotifSecret
	case errors.Is(err, errJeton):
		return MotifJeton
	case errors.Is(err, errDroits):
		return MotifDroits
	case errors.Is(err, errEmpreinte):
		return MotifEmpreinte
	case errors.Is(err, errReponse):
		return MotifReponse
	case errors.As(err, &dns):
		return MotifDNS
	case errors.As(err, &nom):
		return MotifCertificatNom
	case errors.As(err, &autorite), errors.As(err, &invalide):
		return MotifCertificat
	case strings.Contains(err.Error(), "hors du LAN refusée"):
		return MotifHorsLAN
	case errors.Is(err, syscall.ECONNREFUSED):
		return MotifRefuse
	case errors.As(err, &ne) && ne.Timeout():
		return MotifInjoignable
	case errors.Is(err, syscall.EHOSTUNREACH), errors.Is(err, syscall.ENETUNREACH):
		return MotifInjoignable
	case strings.Contains(err.Error(), "→ HTTP "):
		return MotifHTTP
	}
	return MotifAutre
}
