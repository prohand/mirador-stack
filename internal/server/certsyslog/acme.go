// SPDX-License-Identifier: GPL-3.0-or-later

package certsyslog

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"database/sql"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"golang.org/x/crypto/acme"

	"mirador-stack/internal/adresses"
	"mirador-stack/internal/server/secrets"
)

// --- ACME ---------------------------------------------------------------------------

// Emetteur : obtient un certificat pour une CSR (ACME en vrai, faux dans
// les tests du gestionnaire).
type Emetteur interface {
	Obtenir(ctx context.Context, nom string, csrDER []byte) (chainePEM string, err error)
}

// delaiNettoyage : retrait du TXT du défi. CSC attend la fin de sa publication
// (jusqu'à 15 min) ; sans limite, un fournisseur qui ne finit jamais bloquait
// tous les renouvellements. Variable pour les tests.
var delaiNettoyage = 20 * time.Minute

// ACME : démarche ACME avec le défi DNS-01 chez le fournisseur DNS choisi.
type ACME struct {
	DB     *sql.DB
	Cle    []byte       // clé du serveur (secrets chiffrés)
	Client *http.Client // vers l'annuaire ACME
	// BasesDNS, ClientDNS : adresses des API DNS et client HTTP (tests ;
	// vides = vraies API). Fournisseur, zone et identifiants sont lus
	// dans les réglages.
	BasesDNS  map[string]string
	ClientDNS *http.Client
	// Attente : délai fixe entre la pose du TXT et la demande de validation
	// (tests ; il coupe aussi la vérification active, sauf VerifDNS donnée).
	Attente time.Duration
	// VerifDNS : vérification de la publication (tests ; nil = serveurs DNS
	// de la zone interrogés directement), Pas : entre deux vérifications.
	VerifDNS VerifDNS
	Pas      time.Duration
	Journal  *slog.Logger // facultatif
}

// Obtenir : compte (créé au premier usage), commande, défi DNS-01, CSR,
// chaîne de certificats (PEM).
func (a *ACME) Obtenir(ctx context.Context, nom string, csrDER []byte) (string, error) {
	r, err := LireReglages(ctx, a.DB)
	if err != nil {
		return "", err
	}
	ids, err := r.identifiants(a.Cle)
	if err != nil {
		return "", err
	}
	dns, err := nouveauFournisseur(r.FournisseurEffectif(), ids, r.Domaine, a.BasesDNS, a.ClientDNS)
	if err != nil {
		return "", err
	}
	sousNom, err := nomDansDomaine(nom, r.Domaine)
	if err != nil {
		return "", err
	}
	suivre(ctx, EtapeCompte, "", time.Time{})
	compte, err := a.compte(ctx, &r)
	if err != nil {
		return "", err
	}
	client := a.Client
	if client == nil {
		client = adresses.ClientLAN(time.Minute)
	}
	c := &acme.Client{Key: compte, DirectoryURL: r.AnnuaireEffectif(), HTTPClient: client, UserAgent: "mirador-server"}
	if _, err := c.Register(ctx, &acme.Account{}, acme.AcceptTOS); err != nil && !errors.Is(err, acme.ErrAccountAlreadyExists) {
		return "", fmt.Errorf("compte ACME : %w", err)
	}
	suivre(ctx, EtapeCommande, "", time.Time{})
	commande, err := c.AuthorizeOrder(ctx, acme.DomainIDs(nom))
	if err != nil {
		return "", fmt.Errorf("commande ACME : %w", err)
	}
	for _, u := range commande.AuthzURLs {
		z, err := c.GetAuthorization(ctx, u)
		if err != nil {
			return "", err
		}
		if z.Status == acme.StatusValid {
			continue
		}
		var defi *acme.Challenge
		for _, ch := range z.Challenges {
			if ch.Type == "dns-01" {
				defi = ch
			}
		}
		if defi == nil {
			return "", errors.New("ACME : pas de défi DNS-01 proposé")
		}
		valeur, err := c.DNS01ChallengeRecord(defi.Token)
		if err != nil {
			return "", err
		}
		suivre(ctx, EtapeDNS, "", time.Time{})
		if err := dns.Poser(ctx, sousNom, valeur); err != nil {
			return "", err
		}
		defer func() { // nettoyage, même après l'annulation de ctx, mais jamais sans fin
			ctxN, fin := context.WithTimeout(context.WithoutCancel(ctx), delaiNettoyage)
			defer fin()
			_ = dns.Retirer(ctxN, sousNom, valeur)
		}()
		max, fixe := attentes(r, dns)
		verif, pas := a.VerifDNS, a.Pas
		if a.Attente > 0 {
			max, fixe = a.Attente, a.Attente
		} else if verif == nil {
			verif = verifDNSReel
		}
		if pas == 0 {
			pas = pasVerification
		}
		if err := attendrePublication(ctx, verif, pas, r.Domaine, nom, valeur, max, fixe); err != nil {
			return "", err
		}
		suivre(ctx, EtapeValidation, "", time.Time{})
		if _, err := c.Accept(ctx, defi); err != nil {
			return "", fmt.Errorf("ACME : défi refusé : %w", err)
		}
		if _, err := c.WaitAuthorization(ctx, z.URI); err != nil {
			return "", fmt.Errorf("ACME : validation : %w", err)
		}
	}
	if commande, err = c.WaitOrder(ctx, commande.URI); err != nil {
		return "", fmt.Errorf("ACME : commande : %w", err)
	}
	suivre(ctx, EtapeEmission, "", time.Time{})
	ders, _, err := c.CreateCertFromOrder(ctx, commande, csrDER, true)
	if err != nil {
		return "", fmt.Errorf("ACME : certificat : %w", err)
	}
	var sortie bytes.Buffer
	for _, d := range ders {
		_ = pem.Encode(&sortie, &pem.Block{Type: "CERTIFICATE", Bytes: d})
	}
	// Après le certificat : un échec ici ne le fait pas perdre.
	if err := a.renouvelerCompte(ctx, c, compte, r.CompteChiffre); err != nil && a.Journal != nil {
		a.Journal.Warn("compte ACME : clé pas encore remplacée, nouvel essai au prochain certificat", "erreur", err)
	}
	return sortie.String(), nil
}

// attenteCompte : temps laissé au changement de clé du compte.
var attenteCompte = 30 * time.Second

// renouvelerCompte : clé de compte de moins de 384 bits (P-256, avant la
// version 0.59) remplacée par une clé P-384, sur le même compte (SPEC § 576).
func (a *ACME) renouvelerCompte(ctx context.Context, c *acme.Client, ancienne *ecdsa.PrivateKey, ancienChiffre string) error {
	if ancienne.Curve.Params().BitSize >= 384 {
		return nil
	}
	cle, chiffre, err := a.nouvelleCle()
	if err != nil {
		return err
	}
	// Bornée : la bibliothèque réessaie sans fin sur une erreur 5xx, et le
	// certificat déjà obtenu attend.
	ctxA, fin := context.WithTimeout(ctx, attenteCompte)
	defer fin()
	if err := c.AccountKeyRollover(ctxA, cle); err != nil {
		return err
	}
	// Réglages relus : la démarche dure jusqu'à 30 min, ils ont pu changer.
	r, err := LireReglages(ctx, a.DB)
	if err != nil || r.CompteChiffre != ancienChiffre {
		return err
	}
	r.CompteChiffre = chiffre
	return ecrireReglages(ctx, a.DB, r, "", time.Now())
}

// nouvelleCle : clé de compte P-384, et sa forme chiffrée pour la base.
func (a *ACME) nouvelleCle() (*ecdsa.PrivateKey, string, error) {
	cle, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		return nil, "", err
	}
	der, err := x509.MarshalECPrivateKey(cle)
	if err != nil {
		return nil, "", err
	}
	chiffre, err := secrets.Chiffrer(a.Cle, UsageCompte, string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der})))
	return cle, chiffre, err
}

// compte : clé du compte ACME (créée et enregistrée chiffrée au premier usage).
func (a *ACME) compte(ctx context.Context, r *Reglages) (*ecdsa.PrivateKey, error) {
	if r.CompteChiffre != "" {
		p, err := secrets.Dechiffrer(a.Cle, UsageCompte, r.CompteChiffre)
		if err != nil {
			return nil, err
		}
		bloc, _ := pem.Decode([]byte(p))
		if bloc == nil {
			return nil, errors.New("clé du compte ACME illisible")
		}
		return x509.ParseECPrivateKey(bloc.Bytes)
	}
	cle, chiffre, err := a.nouvelleCle()
	if err != nil {
		return nil, err
	}
	r.CompteChiffre = chiffre
	return cle, ecrireReglages(ctx, a.DB, *r, "", time.Now())
}

// Saisie : réglages du certificat saisis dans l'interface.
type Saisie struct {
	Fournisseur, Domaine, Annuaire string
	// AttenteMax : maximum d'attente de la publication DNS, en secondes
	// (0 = selon le fournisseur).
	AttenteMax int
	// Identifiants : champs du fournisseur (secret vide = garder l'actuel,
	// si le fournisseur ne change pas).
	Identifiants map[string]string
}

// DefinirReglages : fournisseur DNS, zone, annuaire et identifiants
// (secrets chiffrés, jamais réaffichés).
func DefinirReglages(ctx context.Context, db *sql.DB, cle []byte, s Saisie, qui string, maintenant time.Time) error {
	r, err := LireReglages(ctx, db)
	if err != nil {
		return err
	}
	if s.Fournisseur == "" {
		return errors.New("choisir le fournisseur DNS")
	}
	info := InfoDe(s.Fournisseur)
	if info == nil {
		return errors.New("fournisseur DNS inconnu")
	}
	domaine := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(s.Domaine), "."))
	if _, err := nomDansDomaine(domaine, domaine); err != nil || len(domaine) > 253 || strings.ContainsAny(domaine, " /") {
		return errors.New("zone DNS invalide (ex. exemple.org)")
	}
	annuaire := strings.TrimSpace(s.Annuaire)
	if annuaire != "" {
		u, err := url.Parse(annuaire)
		if err != nil || u.Scheme != "https" || u.Host == "" {
			return errors.New("annuaire ACME : adresse https:// attendue")
		}
	}
	if annuaire != r.Annuaire {
		r.CompteChiffre = "" // nouvel annuaire : nouveau compte
	}
	// Identifiants : ceux déjà rangés servent si le fournisseur ne change pas.
	anciens := map[string]string{}
	if r.FournisseurEffectif() == info.Nom {
		if anciens, err = r.identifiants(cle); err != nil {
			anciens = map[string]string{}
		}
	}
	params, secretsClairs := map[string]string{}, map[string]string{}
	for _, ch := range info.Champs {
		v := strings.TrimSpace(s.Identifiants[ch.Nom])
		if v == "" {
			v = anciens[ch.Nom]
		}
		switch {
		case v == "":
			return fmt.Errorf("%s : « %s » obligatoire", info.Titre, ch.Titre)
		case len(v) > 300 || strings.ContainsAny(v, " \r\n\t\"'"):
			return fmt.Errorf("%s : « %s » invalide", info.Titre, ch.Titre)
		case ch.Choix != nil && !slices.Contains(ch.Choix, v):
			return fmt.Errorf("%s : « %s » inconnu", info.Titre, ch.Titre)
		}
		if ch.Secret {
			secretsClairs[ch.Nom] = v
		} else {
			params[ch.Nom] = v
		}
	}
	brut, err := json.Marshal(secretsClairs)
	if err != nil {
		return err
	}
	if r.IdentifiantsChiffre, err = secrets.Chiffrer(cle, UsageIdentifiants, string(brut)); err != nil {
		return err
	}
	r.Fournisseur, r.Parametres, r.JetonChiffre = info.Nom, params, ""
	if s.AttenteMax != 0 && (s.AttenteMax < int(AttenteMaxMin/time.Second) || s.AttenteMax > int(AttenteMaxPlafond/time.Second)) {
		return errors.New("attente de publication DNS : entre 10 s et 30 min")
	}
	r.Domaine, r.Annuaire, r.AttenteMax = domaine, annuaire, s.AttenteMax
	return ecrireReglages(ctx, db, r, qui, maintenant)
}
