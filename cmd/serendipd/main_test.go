package main

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestParseNodePort(t *testing.T) {
	tests := []struct {
		raw     string
		want    int32
		wantErr bool
	}{
		{"", 30080, false},
		{"31000", 31000, false},
		{"30000", 30000, false},
		{"32767", 32767, false},
		{"29999", 0, true},
		{"32768", 0, true},
		{"80", 0, true},
		{"abc", 0, true},
	}
	for _, tt := range tests {
		got, err := parseNodePort(tt.raw)
		if (err != nil) != tt.wantErr || got != tt.want {
			t.Errorf("parseNodePort(%q) = (%d, %v), want (%d, err=%v)", tt.raw, got, err, tt.want, tt.wantErr)
		}
	}
}

func TestParseAPIKeys(t *testing.T) {
	tests := []struct {
		raw  string
		want map[string]string
	}{
		{"", map[string]string{}},
		{"k1:alice,k2:bench", map[string]string{"k1": "alice", "k2": "bench"}},
		{"k1:alice,bad,:x,k3:", map[string]string{"k1": "alice"}},
		// An API key may not pose as a person the identity provider logged in.
		{"k1:person:admin,k2:alice", map[string]string{"k2": "alice"}},
		// Nor as an agent an agent issuer authenticated.
		{"k1:agent:am-dev/x,k2:alice", map[string]string{"k2": "alice"}},
		// Nor as Serendip itself, whose own activity is hidden by default.
		{"k1:system:alerts,k2:serendipd,k3:node:w1,k4:alice", map[string]string{"k4": "alice"}},
	}
	for _, tt := range tests {
		if got := parseAPIKeys(tt.raw); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("parseAPIKeys(%q) = %v, want %v", tt.raw, got, tt.want)
		}
	}
}

func TestAgentChannelConfig(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "f")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name, addr, bins, host string
		off, fails             bool
	}{
		{name: "off", off: true},
		{name: "binaries without an address", bins: dir, fails: true},
		{name: "no port", addr: "192.168.1.22", fails: true},
		{name: "the console's address", addr: "127.0.0.1:8088", fails: true},
		{name: "binaries not a directory", addr: "192.168.1.22:8089", bins: file, fails: true},
		{name: "binaries missing", addr: "192.168.1.22:8089", bins: filepath.Join(dir, "nope"), fails: true},
		// Spec 034: the certificate names the host, so it must be one.
		{name: "every address", addr: ":8089", bins: dir, fails: true},
		{name: "every IPv4 address", addr: "0.0.0.0:8089", fails: true},
		{name: "every IPv6 address", addr: "[::]:8089", fails: true},
		{name: "a zone", addr: "[fe80::1%eth0]:8089", fails: true},
		{name: "address only", addr: "192.168.1.22:8089", host: "192.168.1.22"},
		{name: "with binaries", addr: "192.168.1.22:8089", bins: dir, host: "192.168.1.22"},
		{name: "IPv6", addr: "[fd00::22]:8089", host: "fd00::22"},
		{name: "a name", addr: "node-1.lan:8089", host: "node-1.lan"},
	}
	for _, c := range cases {
		got, err := agentChannelConfig(c.addr, c.bins, "127.0.0.1:8088")
		switch {
		case c.fails && err == nil:
			t.Errorf("%s: no error", c.name)
		case !c.fails && err != nil:
			t.Errorf("%s: %v", c.name, err)
		case !c.fails && (got == nil) != c.off:
			t.Errorf("%s: config %+v", c.name, got)
		case got != nil && (got.addr != c.addr || got.binaries != c.bins || got.certificateName() != c.host):
			t.Errorf("%s: config %+v", c.name, got)
		}
	}
	if (*agentListenConfig)(nil).certificateName() != "" {
		t.Error("the channel off names a certificate")
	}
}
