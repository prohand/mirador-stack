// SPDX-License-Identifier: GPL-3.0-or-later

package sondes

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"slices"
	"time"
)

// RefusP256 : jour où Chrome et Edge refusent les sites dont une autorité de
// certification a une clé P-256 (annonce de Google du 3/12/2026, SPEC § 607).
var RefusP256 = time.Date(2027, time.March, 15, 0, 0, 0, 0, time.UTC)

// oidSCT : preuve d'inscription dans les registres publics de certificats.
// Chrome l'exige des autorités publiques ; une autorité privée n'en met pas.
var oidSCT = asn1.ObjectIdentifier{1, 3, 6, 1, 4, 1, 11129, 2, 4, 2}

// autoriteP256 : une autorité du certificat de ce site a-t-elle une clé P-256 ?
// La clé du site lui-même ne compte pas. Non aussi pour une autorité privée,
// que Chrome ne refuse pas, et pour un certificat pas vérifié (on ne sait pas).
func autoriteP256(e *tls.ConnectionState) bool {
	if len(e.VerifiedChains) == 0 || !certificatPublic(e) {
		return false
	}
	// Plusieurs chemins possibles (certificat croisé) : signalé seulement si
	// tous passent par une clé P-256.
	return !slices.ContainsFunc(e.VerifiedChains, func(chaine []*x509.Certificate) bool {
		return !slices.ContainsFunc(chaine[1:], cleP256)
	})
}

func certificatPublic(e *tls.ConnectionState) bool {
	return len(e.SignedCertificateTimestamps) > 0 || slices.ContainsFunc(e.VerifiedChains[0][0].Extensions, func(x pkix.Extension) bool { return x.Id.Equal(oidSCT) })
}

func cleP256(c *x509.Certificate) bool {
	k, ok := c.PublicKey.(*ecdsa.PublicKey)
	return ok && k.Curve == elliptic.P256()
}
