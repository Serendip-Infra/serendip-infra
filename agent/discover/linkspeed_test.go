package discover

import (
	"os"
	"path/filepath"
	"testing"
)

// fakeNet builds root/sys/class/net/<iface>/{speed,device} and
// root/proc/net/route. speed "" means no speed file; physical adds a
// device entry.
type fakeIface struct {
	name     string
	speed    string
	physical bool
}

func fakeNet(t *testing.T, route string, ifaces ...fakeIface) string {
	t.Helper()
	root := t.TempDir()
	for _, f := range ifaces {
		dir := filepath.Join(root, "sys", "class", "net", f.name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if f.speed != "" {
			if err := os.WriteFile(filepath.Join(dir, "speed"), []byte(f.speed+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if f.physical {
			if err := os.MkdirAll(filepath.Join(dir, "device"), 0o755); err != nil {
				t.Fatal(err)
			}
		}
	}
	if route != "" {
		p := filepath.Join(root, "proc", "net", "route")
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(route), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

const routeHeader = "Iface\tDestination\tGateway \tFlags\tRefCnt\tUse\tMetric\tMask\t\tMTU\tWindow\tIRTT\n"

// The L480 (bug #528): a 1000 Mb/s uplink holding the default route,
// Cilium's and Tailscale's virtual interfaces at 10000 or unknown.
var l480 = []fakeIface{
	{"enp0s31f6", "1000", true},
	{"cilium_host", "10000", false},
	{"cilium_net", "10000", false},
	{"cilium_vxlan", "-1", false},
	{"lxc05af9793f93d", "10000", false},
	{"tailscale0", "", false},
}

const l480Route = routeHeader +
	"enp0s31f6\t00000000\t0101A8C0\t0003\t0\t0\t100\t00000000\t0\t0\t0\n" +
	"enp0s31f6\t0001A8C0\t00000000\t0001\t0\t0\t100\t00FFFFFF\t0\t0\t0\n" +
	"cilium_host\t00002A0A\t0100A0A0\t0003\t0\t0\t0\t00FFFFFF\t0\t0\t0\n"

func names(ifaces []fakeIface) []string {
	out := make([]string, 0, len(ifaces))
	for _, f := range ifaces {
		out = append(out, f.name)
	}
	return out
}

func TestNetworkMbps(t *testing.T) {
	tests := []struct {
		name   string
		route  string
		ifaces []fakeIface
		up     []string // nil: every iface
		want   int
	}{
		{name: "the L480: the default route's uplink, not Cilium's 10000", route: l480Route, ifaces: l480, want: 1000},
		{name: "no route table: the fastest physical interface", ifaces: l480, want: 1000},
		{
			name:   "the lowest metric's default route wins",
			route:  routeHeader + "eth1\t00000000\t0101A8C0\t0003\t0\t0\t600\t00000000\t0\t0\t0\n" + "eth0\t00000000\t0101A8C0\t0003\t0\t0\t100\t00000000\t0\t0\t0\n",
			ifaces: []fakeIface{{"eth0", "1000", true}, {"eth1", "2500", true}},
			want:   1000,
		},
		{
			name:   "default route on a bridge without a speed: the fastest physical",
			route:  routeHeader + "br0\t00000000\t0101A8C0\t0003\t0\t0\t0\t00000000\t0\t0\t0\n",
			ifaces: []fakeIface{{"br0", "", false}, {"eno1", "2500", true}, {"eno2", "1000", true}},
			want:   2500,
		},
		{
			name:   "default route on an interface that is down: the fastest physical up",
			route:  routeHeader + "eth1\t00000000\t0101A8C0\t0003\t0\t0\t0\t00000000\t0\t0\t0\n",
			ifaces: []fakeIface{{"eth0", "1000", true}, {"eth1", "10000", true}},
			up:     []string{"eth0"},
			want:   1000,
		},
		{
			name:   "default route through a virtual interface with a speed: that speed",
			route:  routeHeader + "tun0\t00000000\t00000000\t0001\t0\t0\t0\t00000000\t0\t0\t0\n",
			ifaces: []fakeIface{{"tun0", "100", false}, {"eth0", "1000", true}},
			want:   100,
		},
		{name: "only virtual interfaces: 0", ifaces: []fakeIface{{"veth1", "10000", false}, {"cilium_host", "10000", false}}, want: 0},
		{name: "physical with unknown speed (Wi-Fi, WSL2): 0", ifaces: []fakeIface{{"wlp2s0", "-1", true}, {"eth0", "", true}}, want: 0},
		{name: "nothing at all", want: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := fakeNet(t, tt.route, tt.ifaces...)
			up := tt.up
			if up == nil {
				up = names(tt.ifaces)
			}
			if got := networkMbps(root, up); got != tt.want {
				t.Errorf("networkMbps = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestDefaultRouteIface(t *testing.T) {
	if got := defaultRouteIface(fakeNet(t, l480Route)); got != "enp0s31f6" {
		t.Errorf("defaultRouteIface = %q, want enp0s31f6", got)
	}
	if got := defaultRouteIface(fakeNet(t, routeHeader)); got != "" {
		t.Errorf("no default route: got %q", got)
	}
	if got := defaultRouteIface(t.TempDir()); got != "" {
		t.Errorf("no route file: got %q", got)
	}
	garbled := routeHeader + "eth0\t00000000\t0\t0003\t0\t0\tx\t00000000\n" + "short line\n"
	if got := defaultRouteIface(fakeNet(t, garbled)); got != "" {
		t.Errorf("garbled lines: got %q", got)
	}
}
