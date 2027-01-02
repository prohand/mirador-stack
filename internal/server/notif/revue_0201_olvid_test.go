// SPDX-License-Identifier: GPL-3.0-or-later

package notif

import (
	"context"
	"net"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	adminv1 "mirador-stack/internal/server/notif/olvid/pb/olvid/daemon/admin/v1"
	cmdv1 "mirador-stack/internal/server/notif/olvid/pb/olvid/daemon/command/v1"
	dtv1 "mirador-stack/internal/server/notif/olvid/pb/olvid/daemon/datatypes/v1"
	svcv1 "mirador-stack/internal/server/notif/olvid/pb/olvid/daemon/services/v1"
)

// daemonIdentites : chaque identité a sa clé client, et le daemon dit à qui
// est une clé.
type daemonIdentites struct {
	fauxDaemonInstall
	svcv1.UnimplementedIdentityCommandServiceServer
}

var clesIdentites = map[uint64]string{1: "cle-gladys", 2: "cle-mirador"}

func (f *daemonIdentites) ClientKeyNew(_ context.Context, r *adminv1.ClientKeyNewRequest) (*adminv1.ClientKeyNewResponse, error) {
	return &adminv1.ClientKeyNewResponse{ClientKey: &dtv1.ClientKey{Key: clesIdentites[r.GetIdentityId()], IdentityId: r.GetIdentityId()}}, nil
}

func (f *daemonIdentites) IdentityGet(ctx context.Context, _ *cmdv1.IdentityGetRequest) (*cmdv1.IdentityGetResponse, error) {
	md, _ := metadata.FromIncomingContext(ctx)
	for id, cle := range clesIdentites {
		if v := md.Get("daemon-client-key"); len(v) == 1 && v[0] == cle {
			return &cmdv1.IdentityGetResponse{Identity: &dtv1.Identity{Id: id}}, nil
		}
	}
	return nil, status.Error(codes.Unauthenticated, "clé inconnue")
}

// L'assistant relancé avec une autre identité du même daemon gardait la
// discussion de l'ancienne : les alertes ne pouvaient plus partir.
func TestOlvidAutreIdentiteDiscussionAChoisir(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f := &daemonIdentites{fauxDaemonInstall: fauxDaemonInstall{identites: []*dtv1.Identity{{Id: 1, DisplayName: "gladys"}, {Id: 2, DisplayName: "mirador"}}}}
	s := grpc.NewServer()
	svcv1.RegisterIdentityAdminServiceServer(s, f)
	svcv1.RegisterClientKeyAdminServiceServer(s, f)
	svcv1.RegisterIdentityCommandServiceServer(s, f)
	go func() { _ = s.Serve(l) }()
	t.Cleanup(s.Stop)
	db, ctx := baseTest(t), t.Context()
	installer := func(nom string) error {
		_, err := InstallerOlvid(ctx, db, cleTest, l.Addr().String(), cleAdminTest, nom, "test", time.Now())
		return err
	}
	discussion := func() uint64 {
		t.Helper()
		r, err := LireReglages(ctx, db)
		if err != nil {
			t.Fatal(err)
		}
		return r.Canaux.Olvid.Discussion
	}
	if err := installer("gladys"); err != nil {
		t.Fatal(err)
	}
	if err := ChoisirDiscussion(ctx, db, cleTest, 77, "test", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := installer("gladys"); err != nil || discussion() != 77 {
		t.Errorf("même identité : discussion %d (%v), 77 attendue", discussion(), err)
	}
	// Canal de secours : pas de changement tant qu'une discussion est exigée.
	r, _ := LireReglages(ctx, db)
	r.Canaux.Telegram = &Telegram{Actif: true, Jeton: jetonTest, Chat: "-1001234"}
	r.Canaux.Secours = NomOlvid
	if err := EcrireReglages(ctx, db, r, cleTest, "test", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := installer("mirador"); err == nil || discussion() != 77 {
		t.Errorf("canal de secours : accepté, discussion %d", discussion())
	}
	r, _ = LireReglages(ctx, db)
	r.Canaux.Secours = ""
	if err := EcrireReglages(ctx, db, r, cleTest, "test", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := installer("mirador"); err != nil || discussion() != 0 {
		t.Errorf("autre identité : discussion %d gardée (%v)", discussion(), err)
	}
}
