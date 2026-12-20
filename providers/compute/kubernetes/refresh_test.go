package kubernetes

import (
	"context"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	kube "github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// refreshAPI answers lists from a map the test changes between passes,
// and records every write.
type refreshAPI struct {
	mu     sync.Mutex
	lists  map[string]string
	writes []string
}

func (f *refreshAPI) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	path := r.URL.Path
	if r.Method == http.MethodGet {
		if r.URL.RawQuery != "" {
			path += "?" + r.URL.RawQuery
		}
		if path == "/api/v1/namespaces/kube-system/services/kube-dns" {
			_, _ = io.WriteString(w, `{"metadata":{"name":"kube-dns"},"spec":{"clusterIP":"10.43.0.10"}}`)
			return
		}
		_, _ = io.WriteString(w, `{"items":[`+f.lists[path]+`]}`)
		return
	}
	body, _ := io.ReadAll(r.Body)
	f.writes = append(f.writes, r.Method+" "+r.URL.Path+" "+string(body))
	switch r.Method {
	case http.MethodPost:
		w.WriteHeader(http.StatusCreated)
		if strings.HasSuffix(r.URL.Path, "/eviction") {
			_, _ = io.WriteString(w, `{"kind":"Status","status":"Success"}`)
			return
		}
		_, _ = w.Write(body)
	default:
		_, _ = io.WriteString(w, `{"metadata":{"name":"x"}}`)
	}
}

func (f *refreshAPI) set(path, items string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lists[path] = items
}

func (f *refreshAPI) took() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.writes
	f.writes = nil
	return out
}

func newRefreshFake(t *testing.T, f *refreshAPI) *Provider {
	t.Helper()
	srv := httptest.NewTLSServer(http.HandlerFunc(f.handle))
	t.Cleanup(srv.Close)
	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	client, err := kube.NewClient(kube.Config{Host: srv.URL, CAData: caPEM})
	if err != nil {
		t.Fatal(err)
	}
	p := NewProvider(client, Config{})
	p.dnsWait, p.now = 0, func() time.Time { return time.Unix(1765500000, 0) }
	return p
}

var conversion = time.Date(2026, 12, 12, 0, 39, 0, 0, time.UTC)

const (
	before = "2026-12-12T00:01:00Z"
	after  = "2026-12-12T00:50:00Z"
	marked = `"annotations":{"serendip.io/restarted-for":"2026-12-12T00:39:00Z"}`
)

func refreshPod(ns, name, owner, started string, extra ...string) string {
	refs := ""
	if owner != "" {
		kind, n, _ := strings.Cut(owner, "/")
		refs = `,"ownerReferences":[{"apiVersion":"apps/v1","kind":"` + kind + `","name":"` + n + `","uid":"u","controller":true}]`
	}
	ann := ""
	if len(extra) > 0 {
		ann = `,"annotations":{"kubernetes.io/config.mirror":"x"}`
	}
	return `{"metadata":{"namespace":"` + ns + `","name":"` + name + `","creationTimestamp":"` + started + `"` + refs + ann + `},"status":{"phase":"Running"}}`
}

func deployment(ns, name, ann string, available int) string {
	return `{"metadata":{"namespace":"` + ns + `","name":"` + name + `"},"spec":{"replicas":1,"template":{"metadata":{` + ann + `}}},` +
		`"status":{"availableReplicas":` + itoa(available) + `}}`
}

func itoa(i int) string { return string(rune('0' + i)) }

func replicaSet(ns, name, deploy string) string {
	return `{"metadata":{"namespace":"` + ns + `","name":"` + name + `","ownerReferences":[{"apiVersion":"apps/v1","kind":"Deployment","name":"` +
		deploy + `","uid":"d","controller":true}]},"spec":{},"status":{}}`
}

// Criterion 10 with Amendment 2 (T026 F11), at the provider: what ran
// through the conversion restarts, the cluster's system first, each
// workload asked once, an OnDelete one by evicting its old pods; then a
// Service made now must resolve.
func TestRefreshWatchers(t *testing.T) {
	f := &refreshAPI{lists: map[string]string{
		"/apis/apps/v1/deployments": deployment("kube-system", "coredns", "", 1) + "," + deployment("shop", "web", "", 1) + "," +
			`{"metadata":{"namespace":"shop","name":"held"},"spec":{"replicas":1,"paused":true,"template":{"metadata":{}}},"status":{"availableReplicas":1}}`,
		"/apis/apps/v1/replicasets": replicaSet("kube-system", "coredns-1", "coredns") + "," + replicaSet("shop", "web-1", "web") + "," +
			replicaSet("shop", "held-1", "held"),
		"/apis/apps/v1/daemonsets": "",
		"/apis/apps/v1/statefulsets": `{"metadata":{"namespace":"shop","name":"db"},"spec":{"replicas":1,"updateStrategy":{"type":"OnDelete"},` +
			`"template":{"metadata":{}}},"status":{"readyReplicas":1}}`,
		"/api/v1/pods": strings.Join([]string{
			refreshPod("kube-system", "coredns-1-a", "ReplicaSet/coredns-1", before),
			refreshPod("shop", "web-1-a", "ReplicaSet/web-1", before),
			refreshPod("shop", "db-0", "StatefulSet/db", before),
			refreshPod("shop", "loose", "", before),                                 // nothing would start it again
			refreshPod("kube-system", "helm-install-x", "Job/helm-install", before), // a Job's: neither restarted nor named
			refreshPod("shop", "held-1-a", "ReplicaSet/held-1", before),             // paused: named, not waited for
			refreshPod("shop", "fresh", "ReplicaSet/web-1", after),                  // started after: not touched
			refreshPod("kube-system", "static", "Node/n1", before, "mirror"),        // the node's own
		}, ","),
	}}
	p := newRefreshFake(t, f)
	var asked []string
	p.lookup = func(_ context.Context, addr, host string) (bool, error) {
		asked = append(asked, addr+" "+host)
		return true, nil
	}
	ctx := context.Background()

	// Pass 1: only the system restarts; the rest waits for it.
	got, err := p.RefreshWatchers(ctx, conversion)
	if err != nil {
		t.Fatal(err)
	}
	w := f.took()
	if len(w) != 1 || !strings.HasPrefix(w[0], "PATCH /apis/apps/v1/namespaces/kube-system/deployments/coredns ") ||
		!strings.Contains(w[0], `"serendip.io/restarted-for":"2026-12-12T00:39:00Z"`) {
		t.Fatalf("pass 1 writes %q", w)
	}
	if !slices.Equal(got.Restarted, []string{"Deployment kube-system/coredns"}) || len(got.Waiting) != 3 ||
		!strings.Contains(got.Waiting[1], "not restarted yet") || got.DNS != reconcile.DNSNotChecked {
		t.Fatalf("pass 1 %+v", got)
	}
	if !slices.Equal(got.Unmanaged, []string{"Deployment shop/held (paused)", "shop/loose"}) {
		t.Errorf("unmanaged %v", got.Unmanaged)
	}

	// Pass 2: the system is back (a new pod, the old one gone); the rest
	// restarts, the OnDelete StatefulSet by evicting its old pod.
	f.set("/apis/apps/v1/deployments", deployment("kube-system", "coredns", marked, 1)+","+deployment("shop", "web", "", 1))
	f.set("/api/v1/pods", strings.Join([]string{
		refreshPod("kube-system", "coredns-2-a", "ReplicaSet/coredns-1", after),
		refreshPod("shop", "web-1-a", "ReplicaSet/web-1", before),
		refreshPod("shop", "db-0", "StatefulSet/db", before),
	}, ","))
	if got, err = p.RefreshWatchers(ctx, conversion); err != nil {
		t.Fatal(err)
	}
	w = f.took()
	var paths []string
	for _, x := range w {
		paths = append(paths, strings.Join(strings.Fields(x)[:2], " "))
	}
	want := []string{"PATCH /apis/apps/v1/namespaces/shop/statefulsets/db", "POST /api/v1/namespaces/shop/pods/db-0/eviction",
		"PATCH /apis/apps/v1/namespaces/shop/deployments/web"}
	slices.Sort(want)
	slices.Sort(paths)
	if !slices.Equal(paths, want) {
		t.Fatalf("pass 2 writes %v, want %v", paths, want)
	}
	if len(got.Restarted) != 3 || len(got.Waiting) != 2 || got.DNS != reconcile.DNSNotChecked {
		t.Fatalf("pass 2 %+v", got)
	}
	if !slices.Equal(got.Unmanaged, nil) {
		t.Errorf("pass 2 unmanaged %v: its old pods gone, nothing to name", got.Unmanaged)
	}

	// Pass 3: everything back; nothing asked again; the canary resolves
	// and is removed.
	f.set("/apis/apps/v1/deployments", deployment("kube-system", "coredns", marked, 1)+","+deployment("shop", "web", marked, 1))
	f.set("/apis/apps/v1/statefulsets", `{"metadata":{"namespace":"shop","name":"db"},"spec":{"replicas":1,"updateStrategy":{"type":"OnDelete"},`+
		`"template":{"metadata":{`+marked+`}}},"status":{"readyReplicas":1}}`)
	f.set("/api/v1/pods", refreshPod("shop", "db-0", "StatefulSet/db", after))
	f.set("/api/v1/namespaces/kube-system/services?labelSelector=serendip.io%2Fdns-check", `{"metadata":{"name":"serendip-dns-check-1765500000"}}`)
	if got, err = p.RefreshWatchers(ctx, conversion); err != nil {
		t.Fatal(err)
	}
	if len(got.Waiting) != 0 || len(got.Restarted) != 3 || got.DNS != reconcile.DNSResolved {
		t.Fatalf("pass 3 %+v", got)
	}
	w = f.took()
	if len(w) != 3 || !strings.HasPrefix(w[1], "POST /api/v1/namespaces/kube-system/services ") ||
		!strings.Contains(w[1], `"serendip.io/dns-check":"true"`) || !strings.HasPrefix(w[2], "DELETE ") {
		t.Errorf("pass 3 writes %q: want the leftover removed, the canary made, then removed", w)
	}
	if !slices.Equal(asked, []string{"10.43.0.10 kubernetes.default.svc.cluster.local", "10.43.0.10 serendip-dns-check-1765500000.kube-system.svc.cluster.local"}) {
		t.Errorf("DNS asked %v", asked)
	}
}

// T028 live: a workload failing before the conversion (crash-looping, its
// image missing) never becomes available, so waiting for it held step 5
// until its limit and stopped the plan. It's restarted, marked on the
// workload with the same write, named, and not waited for, on this pass
// and the next ones, even after its rollout replaced its old pods.
func deploymentAnn(ns, name, meta, tmpl string, available int) string {
	return `{"metadata":{"namespace":"` + ns + `","name":"` + name + `"` + meta + `},"spec":{"replicas":1,"template":{"metadata":{` + tmpl + `}}},` +
		`"status":{"availableReplicas":` + itoa(available) + `}}`
}

func TestRefreshWatchers_UnavailableBeforeIsntWaitedFor(t *testing.T) {
	f := &refreshAPI{lists: map[string]string{
		"/apis/apps/v1/deployments":  deployment("shop", "web", "", 1) + "," + deployment("shop", "broken", "", 0),
		"/apis/apps/v1/replicasets":  replicaSet("shop", "web-1", "web") + "," + replicaSet("shop", "broken-1", "broken"),
		"/apis/apps/v1/daemonsets":   "",
		"/apis/apps/v1/statefulsets": "",
		"/api/v1/pods": refreshPod("shop", "web-1-a", "ReplicaSet/web-1", before) + "," +
			refreshPod("shop", "broken-1-a", "ReplicaSet/broken-1", before),
	}}
	p := newRefreshFake(t, f)
	p.lookup = func(context.Context, string, string) (bool, error) { return true, nil }
	ctx := context.Background()

	got, err := p.RefreshWatchers(ctx, conversion)
	if err != nil {
		t.Fatal(err)
	}
	var brokenPatch, webPatch string
	for _, w := range f.took() {
		switch {
		case strings.Contains(w, "/deployments/broken "):
			brokenPatch = w
		case strings.Contains(w, "/deployments/web "):
			webPatch = w
		}
	}
	if !strings.Contains(brokenPatch, `"serendip.io/restarted-for":"2026-12-12T00:39:00Z"`) ||
		!strings.Contains(brokenPatch, `"metadata":{"annotations":{"serendip.io/unavailable-for":"2026-12-12T00:39:00Z"}}`) {
		t.Errorf("the unavailable workload's restart %q: want the marker on its template and on itself", brokenPatch)
	}
	if webPatch == "" || strings.Contains(webPatch, "unavailable-for") {
		t.Errorf("the available workload's restart %q: restarted, not marked unavailable", webPatch)
	}
	if !slices.Equal(got.Unavailable, []string{"Deployment shop/broken"}) || len(got.Waiting) != 1 || !strings.Contains(got.Waiting[0], "shop/web") {
		t.Fatalf("pass 1 %+v: want broken named, only web waited for", got)
	}

	// Later: web is back; broken's rollout replaced its old pod with a new
	// one that isn't ready either. The marker on it keeps it named.
	f.set("/apis/apps/v1/deployments", deployment("shop", "web", marked, 1)+","+
		deploymentAnn("shop", "broken", `,"annotations":{"serendip.io/unavailable-for":"2026-12-12T00:39:00Z"}`, marked, 0))
	f.set("/api/v1/pods", refreshPod("shop", "broken-2-a", "ReplicaSet/broken-1", after))
	if got, err = p.RefreshWatchers(ctx, conversion); err != nil {
		t.Fatal(err)
	}
	if len(got.Waiting) != 0 || got.DNS != reconcile.DNSResolved || !slices.Equal(got.Unavailable, []string{"Deployment shop/broken"}) {
		t.Fatalf("pass 2 %+v", got)
	}
	for _, w := range f.took() {
		if strings.Contains(w, "/deployments/") {
			t.Errorf("asked again: %q", w)
		}
	}
}

// The DNS check: a known name first tells "can't ask from here" (the
// check skipped) from "asked, and wrong" (not resolved, asked again on
// the next pass).
func TestRefreshWatchers_DNSOutcomes(t *testing.T) {
	notFound := &net.DNSError{Err: "no such host", IsNotFound: true}
	for _, tc := range []struct {
		name         string
		known, novel error // nil: resolves
		want         reconcile.DNSCheck
		asked        int
	}{
		{"new Service not found", nil, notFound, reconcile.DNSNotResolved, 4},
		{"new Service server failure", nil, &net.DNSError{Err: "server misbehaving", IsTemporary: true}, reconcile.DNSNotResolved, 4},
		{"timed out", &net.DNSError{Err: "i/o timeout", IsTimeout: true}, nil, reconcile.DNSUnreachable, 1},
		{"no route", errors.New("dial udp 10.43.0.10:53: no route to host"), nil, reconcile.DNSUnreachable, 1},
		{"known name not found", notFound, nil, reconcile.DNSNotResolved, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &refreshAPI{lists: map[string]string{}}
			p := newRefreshFake(t, f)
			asked := 0
			p.lookup = func(_ context.Context, _, host string) (bool, error) {
				asked++
				err := tc.novel
				if strings.HasPrefix(host, "kubernetes.default.") {
					err = tc.known
				}
				return err == nil, err
			}
			got, err := p.RefreshWatchers(context.Background(), conversion)
			if err != nil {
				t.Fatal(err)
			}
			if got.DNS != tc.want || got.DNSMessage == "" || asked != tc.asked {
				t.Fatalf("DNS %q %q asked %d, want %q asked %d", got.DNS, got.DNSMessage, asked, tc.want, tc.asked)
			}
		})
	}
}

// A pass that runs out of time during the first question says nothing about
// the DNS: the check isn't skipped as unreachable, it's made again.
func TestRefreshWatchers_OutOfTimeIsNotUnreachable(t *testing.T) {
	p := newRefreshFake(t, &refreshAPI{lists: map[string]string{}})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p.lookup = func(context.Context, string, string) (bool, error) {
		cancel()
		return false, &net.DNSError{Err: "i/o timeout", IsTimeout: true}
	}
	got, err := p.RefreshWatchers(ctx, conversion)
	if err != nil || got.DNS != reconcile.DNSNotResolved || !strings.Contains(got.DNSMessage, "cut short") {
		t.Errorf("RefreshWatchers = %+v, %v", got, err)
	}
}
