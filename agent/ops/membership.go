package ops

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/serendip-infra/serendip-infra/agent/client"
)

// metricsURL is etcd's local metrics endpoint on a K3s control-plane
// member: plain HTTP on loopback, no certificate (T001, U8).
const metricsURL = "http://127.0.0.1:2381/metrics"

const (
	// metricsTimeout bounds one read: it runs in every heartbeat.
	metricsTimeout = 2 * time.Second
	// maxMetrics bounds what's read; etcd's page is a few hundred KB.
	maxMetrics = 4 << 20
)

// metricsClient goes straight to loopback: no proxy, no idle
// connections kept between heartbeats.
var metricsClient = &http.Client{Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true}}

// Membership is this machine's view of the cluster's replicated
// datastore, for its heartbeat (spec 031 Amendment 1): nil unless it's a
// control-plane member with a replicated datastore whose metrics answer.
func (h Host) Membership(ctx context.Context) *client.Membership {
	h = h.withDefaults()
	if h.installed() != installServer || !h.exists(etcdDir) {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, metricsTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, h.MetricsURL, nil)
	if err != nil {
		return nil
	}
	resp, err := h.HTTP.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxMetrics))
		return nil
	}
	m, ok := parseMembership(io.LimitReader(resp.Body, maxMetrics))
	if !ok {
		return nil
	}
	return &m
}

// parseMembership reads etcd's Prometheus text: active peers are the
// etcd_network_active_peers series (one per other member) at 1 or more;
// the leader is etcd_server_has_leader. Without the latter it isn't
// etcd's page, and nothing is reported.
func parseMembership(r io.Reader) (client.Membership, bool) {
	var m client.Membership
	found := false
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 4<<10), 1<<20)
	for sc.Scan() {
		// Most of the page is other series: skipped before any work.
		b := sc.Bytes()
		if !bytes.HasPrefix(b, []byte("etcd_network_active_peers")) && !bytes.HasPrefix(b, []byte("etcd_server_has_leader")) {
			continue
		}
		line := strings.TrimSpace(string(b))
		name := line
		if i := strings.IndexAny(line, "{ "); i >= 0 {
			name = line[:i]
		}
		if name != "etcd_network_active_peers" && name != "etcd_server_has_leader" {
			continue
		}
		rest := line[len(name):]
		if i := strings.LastIndexByte(line, '}'); i >= 0 {
			rest = line[i+1:]
		}
		f := strings.Fields(rest)
		if len(f) == 0 {
			continue
		}
		v, err := strconv.ParseFloat(f[0], 64)
		if err != nil {
			continue
		}
		if name == "etcd_server_has_leader" {
			m.HasLeader, found = v >= 1, true
		} else if v >= 1 {
			m.ActivePeers++
		}
	}
	return m, found && sc.Err() == nil
}
