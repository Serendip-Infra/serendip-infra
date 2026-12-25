package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/agent/client"
	"github.com/serendip-infra/serendip-infra/api"
	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/event"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// Spec 034 T014 through the real listener: two agents that joined over
// plain HTTP ask for the CA on the same port, move to TLS with the
// credential they had, and plain HTTP is refused once both have.
func TestAgentChannel_JoinedAgentsMoveToTLSAndPlainCloses(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := sqlite.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	bus := event.NewInProcessBus()
	stores := sqlite.NewNodeStores(db, bus)
	for _, code := range []string{"sjoin_one", "sjoin_two"} {
		if _, err := stores.Invitations.Create(audit.WithActor(ctx, "person:owner"), resource.JoinInvitation{Metadata: resource.Metadata{Name: code},
			Spec:   resource.JoinInvitationSpec{ExpiresAt: time.Now().Add(time.Hour)},
			Status: resource.JoinInvitationStatus{Phase: resource.InvitationActive, CodeHash: resource.InvitationCodeHash(code)}}); err != nil {
			t.Fatal(err)
		}
	}
	a, secrets, ca, _ := newTestAgentTLS(t, "127.0.0.1")
	cert, key, _ := ca.issue(t, 2, "127.0.0.1")
	secrets.put(agentRef, cert, key)
	a.reload(ctx)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	channel := &api.AgentChannel{Addr: addr, Trust: a.Trust, Readiness: a.Readiness}
	api.NewServer(db, bus, nil, nil, nil, nil, nil, api.WithAgentChannel(channel))
	srv := &http.Server{Handler: channel.Handler(), ReadHeaderTimeout: time.Second}
	go func() { _ = srv.Serve(newSniffListener(ln, a.config(), time.Second)) }()
	t.Cleanup(func() { _ = srv.Close() })

	// Two machines joined; then their Nodes are made as before spec 034:
	// no TLS use recorded, the agents on http://.
	joiner, err := client.NewAgent("https://"+addr, "", ca.caPEM())
	if err != nil {
		t.Fatal(err)
	}
	report := client.Report{OS: "linux", Kernel: "6.8.0", Arch: "amd64", InitSystem: "systemd", AgentVersion: "0.31.0"}
	hw := client.Hardware{CPUCores: 4, MemoryBytes: 8 << 30, DiskType: "nvme", DiskBytes: 128 << 30}
	var joined []client.Joined
	for i, code := range []string{"sjoin_one", "sjoin_two"} {
		report.Hostname = []string{"worker-1", "worker-2"}[i]
		j, err := joiner.Join(ctx, code, "", hw, report)
		if err != nil {
			t.Fatal(err)
		}
		n, err := stores.Nodes.Get(ctx, j.NodeID)
		if err != nil {
			t.Fatal(err)
		}
		n.Status.AgentTLSSince = time.Time{}
		if _, err := stores.Nodes.Update(ctx, n); err != nil {
			t.Fatal(err)
		}
		joined = append(joined, j)
	}
	plain := func(j client.Joined) *client.Agent {
		c, err := client.NewAgent("http://"+addr, j.Credential, nil)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	move := func(j client.Joined) *client.Agent {
		t.Helper()
		got, err := plain(j).ChannelCA(ctx, j.NodeID)
		if err != nil {
			t.Fatalf("CA over plain HTTP: %v", err)
		}
		if got.Server != "https://"+addr || got.CA != string(ca.caPEM()) {
			t.Fatalf("CA answer = %s %q; want https://%s and the channel's CA", got.Server, got.CA, addr)
		}
		over, err := client.NewAgent(got.Server, j.Credential, []byte(got.CA))
		if err != nil {
			t.Fatal(err)
		}
		if err := over.Heartbeat(ctx, j.NodeID, client.Heartbeat{AgentVersion: "0.34.0"}); err != nil {
			t.Fatalf("heartbeat over TLS with the same credential: %v", err)
		}
		return over
	}
	plainHeartbeat := func(j client.Joined) error {
		return plain(j).Heartbeat(ctx, j.NodeID, client.Heartbeat{AgentVersion: "0.31.0"})
	}

	one := move(joined[0])
	if n, _ := stores.Nodes.Get(ctx, joined[0].NodeID); n.Status.AgentTLSSince.IsZero() {
		t.Error("worker-1's first TLS use wasn't recorded")
	}
	if err := plainHeartbeat(joined[1]); err != nil {
		t.Fatalf("plain HTTP refused while worker-2 hadn't moved: %v", err)
	}
	move(joined[1])
	var se *client.StatusError
	if err := plainHeartbeat(joined[1]); !errors.As(err, &se) || se.Code != http.StatusForbidden {
		t.Fatalf("plain heartbeat once both moved = %v, want 403", err)
	}
	if at, err := sqlite.PlainAgentChannelClosed(ctx, db); err != nil || at.IsZero() {
		t.Errorf("plain HTTP closed at %v, %v; want recorded", at, err)
	}
	if _, err := one.Operations(ctx, joined[0].NodeID); err != nil {
		t.Errorf("worker-1 over TLS after the close: %v", err)
	}
}
