package run

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/serendip-infra/serendip-infra/agent/bootstrap"
	"github.com/serendip-infra/serendip-infra/agent/client"
	"github.com/serendip-infra/serendip-infra/agent/discover"
)

// Bounds the server holds a report to (core/resource.ValidateNodeReport).
const (
	maxAddresses = 32
	maxDNS       = 16
	maxText      = 256
)

// Whether the machine is set up for replicated storage, as core/resource's
// NodeReport names it.
const (
	storagePrepared    = "prepared"
	storageNotPrepared = "notPrepared"
)

// freeDiskStep is the free disk's rounding: a report that changes with
// every write to the disk would be written every 30 s (RP-178).
const freeDiskStep = 1 << 30

// Machine reads the report from files under root ("/" on a host; a temp
// directory in tests). Only cheap local reads: it runs every heartbeat.
type Machine struct {
	Root string
	// Interfaces lists address prefixes; nil reads the host's.
	Interfaces func() []string
	// FreeDisk reads the free bytes on the root filesystem; nil reads
	// the host's.
	FreeDisk func() int64
	// Instance reads the instance ID of a Serendip control plane on this
	// machine ("" when none answers): LocalInstance on a host, nil (not
	// read) in tests.
	Instance func(ctx context.Context) string
}

// Report reads the machine's report now.
func (m Machine) Report(ctx context.Context) client.Report {
	root := m.Root
	if root == "" {
		root = "/"
	}
	host, _ := os.Hostname()
	rep := client.Report{
		OS:               runtime.GOOS,
		Distribution:     short(osName(filepath.Join(root, "etc/os-release"))),
		Kernel:           short(readLine(filepath.Join(root, "proc/sys/kernel/osrelease"))),
		Arch:             runtime.GOARCH,
		Hostname:         short(strings.ToLower(host)),
		ClusterInstalled: exists(filepath.Join(root, "usr/local/bin/k3s")) || exists(filepath.Join(root, "etc/rancher/k3s")),
	}
	if exists(filepath.Join(root, "run/systemd/system")) {
		rep.InitSystem = "systemd"
	}
	ifaces := m.Interfaces
	if ifaces == nil {
		ifaces = hostPrefixes
	}
	rep.Addresses = ifaces()
	if len(rep.Addresses) > maxAddresses {
		rep.Addresses = rep.Addresses[:maxAddresses]
	}
	rep.DNSServers = nameservers(filepath.Join(root, "etc/resolv.conf"))
	free := m.FreeDisk
	if free == nil {
		free = func() int64 { return freeBytes(root) }
	}
	rep.FreeDiskBytes = free() / freeDiskStep * freeDiskStep
	rep.ReplicatedStorage = storageNotPrepared
	if len(bootstrap.StorageHostMissing(root)) == 0 {
		rep.ReplicatedStorage = storagePrepared
	}
	if m.Instance != nil {
		rep.ControlPlaneInstance = m.Instance(ctx)
	}
	return rep
}

// LocalHealthURL is where serendipd answers on the machine it runs on
// (its console listener; spec 031 plan decision 9).
const LocalHealthURL = "http://127.0.0.1:8088/healthz"

// instanceRE is an instance ID as serendipd makes one: plain ID
// characters, so a stray answer can't put anything else in a report.
var instanceRE = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// LocalInstance reads the instance ID of the Serendip control plane on
// this machine from its /healthz (spec 031 plan decision 9): matching
// serendipd's own marks the primary. "" when nothing answers within a
// second, or the answer isn't serendipd's.
func LocalInstance(ctx context.Context) string { return instanceAt(ctx, LocalHealthURL) }

func instanceAt(ctx context.Context, url string) string {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return ""
	}
	resp, err := localHTTP.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	var body struct {
		Instance string `json:"instance"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&body) != nil ||
		!instanceRE.MatchString(body.Instance) {
		return ""
	}
	return body.Instance
}

// localHTTP never goes through a proxy: the address is this machine's.
var localHTTP = &http.Client{Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true}, CheckRedirect: func(*http.Request, []*http.Request) error {
	return http.ErrUseLastResponse
}}

// Hardware measures the machine once (spec 004's discovery), for the
// report at start and the join.
func Hardware(ctx context.Context) (client.Hardware, error) {
	res, err := discover.Discover(ctx)
	if err != nil {
		return client.Hardware{}, err
	}
	return client.Hardware{CPUCores: res.CPUCores, MemoryBytes: res.MemoryBytes, DiskType: res.DiskType,
		DiskBytes: res.DiskBytes, NetworkMbps: res.NetworkMbps, VirtualizationSupport: res.VirtualizationSupport}, nil
}

// hostPrefixes lists every up, non-loopback interface's addresses with
// their prefix lengths ("10.10.0.4/24"), so the planner can tell a subnet.
func hostPrefixes() []string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []string
	for _, iface := range ifaces {
		if iface.Flags&net.FlagLoopback != 0 || iface.Flags&net.FlagUp == 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			if p, err := netip.ParsePrefix(a.String()); err == nil && !p.Addr().IsLinkLocalUnicast() {
				out = append(out, p.String())
			}
		}
	}
	return out
}

// osName is os-release's PRETTY_NAME (or NAME).
func osName(path string) string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var name, pretty string
	sc := bufio.NewScanner(bytes.NewReader(raw))
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), "=")
		if !ok {
			continue
		}
		v = strings.Trim(v, `"'`)
		switch k {
		case "PRETTY_NAME":
			pretty = v
		case "NAME":
			name = v
		}
	}
	if pretty != "" {
		return pretty
	}
	return name
}

// nameservers reads resolv.conf's nameserver lines that are addresses.
func nameservers(path string) []string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var out []string
	sc := bufio.NewScanner(bytes.NewReader(raw))
	for sc.Scan() && len(out) < maxDNS {
		f := strings.Fields(sc.Text())
		if len(f) >= 2 && f[0] == "nameserver" {
			if a, err := netip.ParseAddr(f[1]); err == nil && a.Zone() == "" {
				out = append(out, a.String())
			}
		}
	}
	return out
}

func readLine(path string) string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	line, _, _ := strings.Cut(string(raw), "\n")
	return strings.TrimSpace(line)
}

// short keeps a text field within the server's bound, on one line.
func short(s string) string { return truncate(oneLine(s), maxText) }

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// FreeBytes is the free space available to root on path's filesystem (0
// when it can't be read, and off Linux).
func FreeBytes(path string) int64 { return freeBytes(path) }
