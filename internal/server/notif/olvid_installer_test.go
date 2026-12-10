// SPDX-License-Identifier: GPL-3.0-or-later

package notif

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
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

const cleAdminTest = "cle-admin-de-test"

// fauxDaemonInstall : identités et clés client (services admin).
type fauxDaemonInstall struct {
	svcv1.UnimplementedIdentityAdminServiceServer
	svcv1.UnimplementedClientKeyAdminServiceServer
	mu         sync.Mutex
	identites  []*dtv1.Identity
	clesClient int
}

func autoriseAdmin(ctx context.Context) error {
	md, _ := metadata.FromIncomingContext(ctx)
	if v := md.Get("daemon-client-key"); len(v) != 1 || v[0] != cleAdminTest {
		return status.Error(codes.Unauthenticated, "invalid admin client key")
	}
	return nil
}

func (f *fauxDaemonInstall) IdentityList(_ *adminv1.IdentityListRequest, flux grpc.ServerStreamingServer[adminv1.IdentityListResponse]) error {
	if err := autoriseAdmin(flux.Context()); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return flux.Send(&adminv1.IdentityListResponse{Identities: f.identites})
}

func (f *fauxDaemonInstall) IdentityNew(ctx context.Context, r *adminv1.IdentityNewRequest) (*adminv1.IdentityNewResponse, error) {
	if err := autoriseAdmin(ctx); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	id := &dtv1.Identity{Id: uint64(len(f.identites) + 1), DisplayName: r.GetIdentityDetails().GetFirstName()}
	f.identites = append(f.identites, id)
	return &adminv1.IdentityNewResponse{Identity: id}, nil
}

func (f *fauxDaemonInstall) ClientKeyNew(ctx context.Context, r *adminv1.ClientKeyNewRequest) (*adminv1.ClientKeyNewResponse, error) {
	if err := autoriseAdmin(ctx); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.clesClient++
	return &adminv1.ClientKeyNewResponse{ClientKey: &dtv1.ClientKey{Name: r.GetName(), Key: "cle-client-generee", IdentityId: r.GetIdentityId()}}, nil
}

func TestInstallerOlvid(t *testing.T) {
	ctx := context.Background()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f := &fauxDaemonInstall{}
	s := grpc.NewServer()
	svcv1.RegisterIdentityAdminServiceServer(s, f)
	svcv1.RegisterClientKeyAdminServiceServer(s, f)
	go func() { _ = s.Serve(l) }()
	t.Cleanup(s.Stop)
	adr := l.Addr().String()
	db := baseTest(t)

	// Mauvaise clé admin : refus clair, rien d'enregistré.
	if _, err := InstallerOlvid(ctx, db, cleTest, adr, "fausse", "mirador", "test", time.Now()); err == nil {
		t.Fatal("clé admin fausse acceptée")
	}
	if _, err := InstallerOlvid(ctx, db, cleTest, "sans-port", cleAdminTest, "mirador", "test", time.Now()); err == nil {
		t.Fatal("adresse sans port acceptée")
	}
	// Premier passage : identité créée, canal actif, clé client chiffrée.
	res, err := InstallerOlvid(ctx, db, cleTest, adr, cleAdminTest, "mirador", "test", time.Now())
	if err != nil || !res.Creee || res.Identite != 1 {
		t.Fatalf("installation : %+v %v", res, err)
	}
	r, _ := LireReglages(ctx, db)
	if o := r.Canaux.Olvid; o == nil || !o.Actif || o.Adresse != adr || o.Discussion != 0 {
		t.Fatalf("réglages : %+v", r.Canaux.Olvid)
	}
	var brut string
	_ = db.QueryRow(`SELECT valeur FROM reglages WHERE cle = 'notifications'`).Scan(&brut)
	if strings.Contains(brut, "cle-client-generee") || strings.Contains(brut, cleAdminTest) {
		t.Fatal("clé en clair en base")
	}
	// Second passage : identité reprise (pas de doublon), nouvelle clé client.
	res, err = InstallerOlvid(ctx, db, cleTest, adr, cleAdminTest, "Mirador", "test", time.Now())
	if err != nil || res.Creee || res.Identite != 1 || len(f.identites) != 1 || f.clesClient != 2 {
		t.Fatalf("reprise : %+v %v (%d identités, %d clés)", res, err, len(f.identites), f.clesClient)
	}
}

// fauxPing : le vrai daemon refuse un Ping sans clé (Unauthenticated,
// journal du VPS du 05/12 : « Ping: UNAUTHENTICATED: No client key »).
type fauxPing struct {
	svcv1.UnimplementedToolCommandServiceServer
}

func (fauxPing) Ping(ctx context.Context, _ *cmdv1.PingRequest) (*cmdv1.PingResponse, error) {
	md, _ := metadata.FromIncomingContext(ctx)
	if len(md.Get("daemon-client-key")) == 0 {
		return nil, status.Error(codes.Unauthenticated, "No client key")
	}
	return &cmdv1.PingResponse{}, nil
}

// TestPingOlvid : un refus « pas de clé » veut dire « le daemon répond » ;
// un port fermé est dit en clair, sans texte en double.
func TestPingOlvid(t *testing.T) {
	ctx := context.Background()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := grpc.NewServer()
	svcv1.RegisterToolCommandServiceServer(s, fauxPing{})
	go func() { _ = s.Serve(l) }()
	defer s.Stop()
	if err := PingOlvid(ctx, l.Addr().String()); err != nil {
		t.Fatalf("daemon qui répond « pas de clé » : %v", err)
	}

	// Port fermé : on ouvre puis referme un port pour en avoir un libre.
	l2, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ferme := l2.Addr().String()
	_ = l2.Close()
	err = PingOlvid(ctx, ferme)
	// SPEC § 181 (revue du 10/12) : un seul message, sans la cause réseau
	// (port fermé, pas de route…) : l'assistant ne sert pas à sonder les ports.
	if !errors.Is(err, ErrOlvidInjoignable) || strings.Contains(err.Error(), "port fermé") {
		t.Fatalf("port fermé : %v", err)
	}
	if strings.Count(err.Error(), "injoignable") != 1 {
		t.Fatalf("texte en double : %v", err)
	}
	// Service qui ne parle pas gRPC : même message.
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(404) }))
	defer web.Close()
	if err := PingOlvid(ctx, strings.TrimPrefix(web.URL, "http://")); !errors.Is(err, ErrOlvidInjoignable) {
		t.Fatalf("serveur web : %v", err)
	}
	// Adresse publique ou nom avec un point : refusés avant toute connexion
	// (la clé partirait en clair).
	for _, a := range []string{"8.8.8.8:50051", "olvid.exemple.fr:50051", "169.254.169.254:80", "[2001:db8::1]:50051"} {
		if err := PingOlvid(ctx, a); err == nil || errors.Is(err, ErrOlvidInjoignable) {
			t.Errorf("%s : %v (refus attendu avant connexion)", a, err)
		}
	}

	if err := PingOlvid(ctx, "sans-port"); err == nil || !strings.Contains(err.Error(), "hôte:port") {
		t.Fatalf("adresse sans port : %v", err)
	}
}

// TestCauseInjoignable : messages réels de gRPC (Go) ramenés à une cause
// simple ; un message inconnu n'ajoute rien (jamais le texte brut).
func TestCauseInjoignable(t *testing.T) {
	cas := map[string]string{
		`connection error: desc = "transport: Error while dialing: dial tcp: lookup mirador-olvid on 127.0.0.11:53: no such host"`: "nom introuvable",
		`connection error: desc = "transport: Error while dialing: dial tcp 172.30.0.21:50051: connect: connection refused"`:       "port fermé",
		`connection error: desc = "transport: Error while dialing: dial tcp 10.0.0.9:50051: i/o timeout"`:                          "pas de route",
		`connection error: desc = "transport: Error while dialing: dial tcp 10.0.0.9:50051: connect: no route to host"`:            "pas de route",
	}
	for msg, attendu := range cas {
		if c := causeInjoignable(msg); !strings.Contains(c, attendu) {
			t.Errorf("%q → %q, attendu %q", msg, c, attendu)
		}
	}
	if c := causeInjoignable("autre chose secret=xyz"); c != "" {
		t.Errorf("message inconnu : %q", c)
	}
}
