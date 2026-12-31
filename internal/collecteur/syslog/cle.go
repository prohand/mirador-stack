// SPDX-License-Identifier: GPL-3.0-or-later

package syslog

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"
)

// Clé et certificat du syslog (SPEC § 23.8) : la clé privée est créée sur
// le collecteur et n'en sort jamais ; il envoie seulement une demande de
// certificat (CSR) au serveur, qui fait la démarche ACME et renvoie le
// certificat dans la configuration.

// ChargerOuCreerCle : clé ECDSA P-384 du fichier (0600), créée si absente.
func ChargerOuCreerCle(chemin string) (*ecdsa.PrivateKey, error) {
	if brut, err := os.ReadFile(chemin); err == nil && len(bytes.TrimSpace(brut)) > 0 { // #nosec G304 -- chemin de la configuration locale
		bloc, _ := pem.Decode(brut)
		if bloc == nil || bloc.Type != "EC PRIVATE KEY" {
			return nil, errors.New("clé du syslog illisible : " + chemin)
		}
		return x509.ParseECPrivateKey(bloc.Bytes)
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	// Absente, ou vide (coupure de courant pendant la première écriture :
	// relecture du 21/11, le syslog restait coupé pour toujours) : créée.
	// La clé ne sert qu'au certificat du syslog : une nouvelle clé donne
	// une nouvelle demande de certificat au serveur.
	cle, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		return nil, err
	}
	der, err := x509.MarshalECPrivateKey(cle)
	if err != nil {
		return nil, err
	}
	tmp := chemin + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600) // #nosec G304 -- chemin de la configuration locale
	if err != nil {
		return nil, err
	}
	_, err = f.Write(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der}))
	if err == nil {
		err = f.Sync() // sur le disque avant le renommage
	}
	if errF := f.Close(); err == nil {
		err = errF
	}
	if err != nil {
		return nil, err
	}
	return cle, os.Rename(tmp, chemin)
}

// Cles : clé en service, et celle de la demande de certificat. Ce sont les
// mêmes, sauf pendant le passage d'une clé P-256 (avant la version 0.59) à une
// clé P-384 (SPEC § 576) : l'ancienne sert jusqu'à l'arrivée du certificat de
// la nouvelle, le syslog n'est jamais coupé.
type Cles struct {
	EnService, Demandee *ecdsa.PrivateKey
	chemin              string
}

const suffixeSuivante = ".suivante"

// ChargerCles : clé du fichier ; trop courte (moins de 384 bits), une
// nouvelle est préparée à côté.
func ChargerCles(chemin string) (Cles, error) {
	c := Cles{chemin: chemin}
	var err error
	if c.EnService, err = ChargerOuCreerCle(chemin); err != nil {
		return c, err
	}
	c.Demandee = c.EnService
	if c.EnService.Curve.Params().BitSize < 384 {
		c.Demandee, err = ChargerOuCreerCle(chemin + suffixeSuivante)
	}
	return c, err
}

// Recevoir : le certificat est pour la nouvelle clé, elle remplace l'ancienne.
// Fichier pas remplacé : la nouvelle clé sert quand même, nouvel essai au
// prochain démarrage.
func (c *Cles) Recevoir(chainePEM string) error {
	if c.Demandee == c.EnService {
		return nil
	}
	bloc, _ := pem.Decode([]byte(chainePEM))
	if bloc == nil {
		return nil
	}
	feuille, err := x509.ParseCertificate(bloc.Bytes)
	if err != nil || !c.Demandee.PublicKey.Equal(feuille.PublicKey) {
		return nil // certificat de l'ancienne clé, ou illisible (dit par Definir)
	}
	c.EnService = c.Demandee
	return os.Rename(c.chemin+suffixeSuivante, c.chemin)
}

// DemandeCertificat : CSR (PEM) pour ce nom DNS.
func DemandeCertificat(cle *ecdsa.PrivateKey, nom string) (string, error) {
	der, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{
		Subject: pkix.Name{CommonName: nom}, DNSNames: []string{nom}}, cle)
	if err != nil {
		return "", err
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der})), nil
}

// Certificats : certificat courant, remplacé sans couper les connexions.
type Certificats struct {
	mu   sync.RWMutex
	cert *tls.Certificate
	fin  time.Time
}

// Definir : chaîne PEM reçue du serveur, vérifiée avec la clé (une chaîne
// qui ne correspond pas à la clé, ou périmée, est refusée).
func (c *Certificats) Definir(chainePEM string, cle *ecdsa.PrivateKey, nom string, maintenant time.Time) error {
	der, err := x509.MarshalECPrivateKey(cle)
	if err != nil {
		return err
	}
	cert, err := tls.X509KeyPair([]byte(chainePEM), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der}))
	if err != nil {
		return fmt.Errorf("certificat du syslog : %w", err)
	}
	feuille, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		return err
	}
	if err := feuille.VerifyHostname(nom); err != nil {
		return fmt.Errorf("certificat du syslog : %w", err)
	}
	if maintenant.After(feuille.NotAfter) {
		return errors.New("certificat du syslog périmé")
	}
	cert.Leaf = feuille
	c.mu.Lock()
	c.cert, c.fin = &cert, feuille.NotAfter
	c.mu.Unlock()
	return nil
}

// Obtenir : pour tls.Config.GetCertificate.
func (c *Certificats) Obtenir(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.cert == nil {
		return nil, errors.New("certificat du syslog pas encore reçu")
	}
	return c.cert, nil
}

// Fin : échéance du certificat courant (zéro si aucun).
func (c *Certificats) Fin() time.Time {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.fin
}
