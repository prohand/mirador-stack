// SPDX-License-Identifier: GPL-3.0-or-later

package notif

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"

	adminv1 "mirador-stack/internal/server/notif/olvid/pb/olvid/daemon/admin/v1"
	cmdv1 "mirador-stack/internal/server/notif/olvid/pb/olvid/daemon/command/v1"
	dtv1 "mirador-stack/internal/server/notif/olvid/pb/olvid/daemon/datatypes/v1"
	svcv1 "mirador-stack/internal/server/notif/olvid/pb/olvid/daemon/services/v1"
	"mirador-stack/internal/server/secrets"
)

// Assistant d'installation Olvid (décidé le 10/11, SPEC § 18.13) : le
// daemon est lancé par l'utilisateur (profil « olvid » du compose de
// mirador) ; mirador ne pilote jamais Docker. L'assistant reçoit la clé
// ADMIN du daemon une seule fois, s'en sert pour créer (ou reprendre)
// l'identité du bot et une clé CLIENT dédiée, puis l'oublie : seule la clé
// client est gardée (chiffrée), comme avant.
//
// Parcours inspiré des « intégrations » de Gladys et de gladys-olvid
// (repris de gladys-olvid : un bot = une identité, une clé client par
// application), réécrit en Go.

// ResultatInstallOlvid : ce que l'assistant a fait.
type ResultatInstallOlvid struct {
	Identite uint64
	Nom      string
	Creee    bool // identité créée (sinon reprise)
}

// nomCleClient : nom de la clé client créée pour mirador dans le daemon.
const nomCleClient = "mirador-server"

// verifierNomBot : nom affiché du bot, 1 à 40 caractères visibles.
func verifierNomBot(s string) error {
	if s == "" || len([]rune(s)) > 40 {
		return errors.New("nom du bot : 1 à 40 caractères")
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return errors.New("nom du bot : caractère interdit")
		}
	}
	return nil
}

// PingOlvid : le daemon répond-il à cette adresse ? (sans clé)
func PingOlvid(ctx context.Context, adresse string) error {
	adresse = strings.TrimSpace(adresse)
	if err := VerifierAdresseOlvid(adresse); err != nil {
		return fmt.Errorf("adresse du daemon : %w", err)
	}
	conn, err := grpc.NewClient(adresse, grpc.WithTransportCredentials(insecure.NewCredentials()), numeroteurOlvid())
	if err != nil {
		return fmt.Errorf("olvid : %w", err)
	}
	defer conn.Close()
	c, annuler := context.WithTimeout(ctx, 5*time.Second)
	defer annuler()
	_, err = svcv1.NewToolCommandServiceClient(conn).Ping(c, &cmdv1.PingRequest{})
	// Le Ping est envoyé sans clé : le daemon répond « pas de clé »
	// (Unauthenticated). C'est la preuve qu'il est joignable et qu'il parle
	// gRPC (retour du 05/12 : ce refus était affiché comme un échec).
	if s, ok := status.FromError(err); ok && (s.Code() == codes.Unauthenticated || s.Code() == codes.PermissionDenied) {
		return nil
	}
	if err != nil {
		// Cause dite en clair (nom introuvable, port fermé, pas de route :
		// SPEC § 153, demande de l'utilisateur). Le bouton demande le code
		// 2FA et l'adresse est limitée au réseau privé (SPEC § 181) : sonder
		// des ports n'apprend rien de plus à un admin.
		return erreurGRPC("vérification", err)
	}
	return nil
}

// InstallerOlvid : identité du bot (créée si absente) + clé client, puis
// canal Olvid enregistré et activé. cleAdmin n'est ni gardée ni journalisée.
func InstallerOlvid(ctx context.Context, db *sql.DB, cleSecrets []byte, adresse, cleAdmin, nomBot, qui string, t time.Time) (ResultatInstallOlvid, error) {
	var res ResultatInstallOlvid
	adresse, nomBot, cleAdmin = strings.TrimSpace(adresse), strings.TrimSpace(nomBot), strings.TrimSpace(cleAdmin)
	// La clé admin part en clair (gRPC sans TLS) : adresse privée ou locale
	// seulement (SPEC § 181 (revue du 10/12)).
	if err := VerifierAdresseOlvid(adresse); err != nil {
		return res, fmt.Errorf("adresse du daemon : %w", err)
	}
	if cleAdmin == "" || len(cleAdmin) > 200 {
		return res, errors.New("clé admin du daemon manquante")
	}
	if err := verifierNomBot(nomBot); err != nil {
		return res, err
	}
	conn, err := grpc.NewClient(adresse, grpc.WithTransportCredentials(insecure.NewCredentials()), numeroteurOlvid())
	if err != nil {
		return res, fmt.Errorf("olvid : %w", err)
	}
	defer conn.Close()
	adm := &olvid{cle: cleAdmin} // même en-tête que la clé client
	appel := func() (context.Context, context.CancelFunc) {
		c, annuler := context.WithTimeout(ctx, delaiAppel)
		return adm.ctx(c), annuler
	}

	// 1. Identité du bot : reprise si une identité porte déjà ce nom.
	c, annuler := appel()
	flux, err := svcv1.NewIdentityAdminServiceClient(conn).IdentityList(c, &adminv1.IdentityListRequest{})
	if err != nil {
		annuler()
		return res, erreurGRPC("liste des identités (clé admin ?)", err)
	}
	err = lireFlux(flux, func(r *adminv1.IdentityListResponse) int {
		for _, x := range r.GetIdentities() {
			if res.Identite == 0 && strings.EqualFold(strings.TrimSpace(x.GetDisplayName()), nomBot) {
				res.Identite, res.Nom = x.GetId(), x.GetDisplayName()
			}
		}
		return len(r.GetIdentities())
	})
	annuler()
	if err = erreurNil("liste des identités (clé admin ?)", err); err != nil {
		return res, err
	}
	// La discussion choisie n'existe que pour l'identité d'avant : elle est à
	// choisir de nouveau si l'identité change (revue du 02/01).
	r, err := LireReglages(ctx, db)
	if err != nil {
		return res, err
	}
	var o Olvid // confirmation 0 = 30 s par défaut
	if r.Canaux.Olvid != nil {
		o = *r.Canaux.Olvid
	}
	if res.Identite == 0 || o.Adresse != adresse || autreIdentite(ctx, conn, cleSecrets, o.Cle, res.Identite) {
		if o.Discussion != 0 && (r.Canaux.Principal == NomOlvid || r.Canaux.Secours == NomOlvid) {
			return res, errors.New("Olvid est le canal principal ou de secours, et la discussion sera à choisir de nouveau : prendre d'abord un autre canal (Réglages › Notifications)")
		}
		o.Discussion = 0
	}
	if res.Identite == 0 {
		c, annuler = appel()
		r, err := svcv1.NewIdentityAdminServiceClient(conn).IdentityNew(c, &adminv1.IdentityNewRequest{
			IdentityDetails: &dtv1.IdentityDetails{FirstName: &nomBot}})
		annuler()
		if err != nil {
			return res, erreurGRPC("création de l'identité du bot", err)
		}
		res.Identite, res.Nom, res.Creee = r.GetIdentity().GetId(), r.GetIdentity().GetDisplayName(), true
		if res.Identite == 0 {
			return res, errors.New("olvid : le daemon n'a pas rendu le numéro de l'identité")
		}
	}

	// 2. Clé client dédiée à mirador (une nouvelle à chaque passage : les
	// anciennes se suppriment dans le CLI si besoin).
	c, annuler = appel()
	ck, err := svcv1.NewClientKeyAdminServiceClient(conn).ClientKeyNew(c, &adminv1.ClientKeyNewRequest{
		Name: nomCleClient, IdentityId: res.Identite})
	annuler()
	if err != nil {
		return res, erreurGRPC("création de la clé client", err)
	}
	cle := ck.GetClientKey().GetKey()
	if cle == "" {
		return res, errors.New("olvid : le daemon n'a pas rendu de clé client")
	}

	// 3. Canal Olvid activé. La discussion se choisit ensuite dans la page Olvid.
	o.Actif, o.Adresse, o.Cle = true, adresse, cle
	r.Canaux.Olvid = &o
	return res, EcrireReglages(ctx, db, r, cleSecrets, qui, t)
}

// autreIdentite : la clé client d'avant est celle d'une autre identité que id.
// Faux si le daemon ne le dit pas (clé retirée) : la discussion est alors gardée.
func autreIdentite(ctx context.Context, conn *grpc.ClientConn, cleSecrets []byte, cleAvant string, id uint64) bool {
	if cleAvant == "" {
		return false
	}
	cle, err := secrets.Dechiffrer(cleSecrets, usageOlvid, cleAvant)
	if err != nil {
		return false
	}
	c, annuler := context.WithTimeout(ctx, delaiAppel)
	defer annuler()
	r, err := svcv1.NewIdentityCommandServiceClient(conn).IdentityGet((&olvid{cle: cle}).ctx(c), &cmdv1.IdentityGetRequest{})
	return err == nil && r.GetIdentity().GetId() != 0 && r.GetIdentity().GetId() != id
}
