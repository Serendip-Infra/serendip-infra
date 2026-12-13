package openbao

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// Spec 036 T011: the opt-in workload audit.

const configMapPath = "/api/v1/namespaces/serendip-system/configmaps/openbao-config"

// auditBed is OpenBao's ConfigMap, its pod and its API, faked: the
// ConfigMap holds keys, the pod sees them once synced, and a reload makes
// OpenBao list the device the mounted file declares.
type auditBed struct {
	t  *testing.T
	mu sync.Mutex
	// data is the ConfigMap's; mounted what the pod sees.
	data    map[string]string
	mounted string
	devices []string
	applies []appliedObject
	reloads int
	// reloadTakes: a reload changes the listed devices.
	reloadTakes bool
	logText     string
	logSince    time.Duration
	podErr      error
}

func newAuditBed(t *testing.T) (*auditBed, *Provider) {
	b := &auditBed{t: t, data: map[string]string{"server.hcl": serverConfigHCL}, reloadTakes: true}
	kube := newTestKubeClient(t, b.kube)
	bao, _ := newTestServerClient(t, b.bao)
	p := NewProvider(bao).WithCluster(kube)
	p.audit.pod = b
	return b, p
}

func (b *auditBed) kube(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	defer b.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.Method == http.MethodGet && r.URL.Path == configMapPath:
		data, _ := json.Marshal(b.data)
		json.NewEncoder(w).Encode(kubernetes.Object{APIVersion: "v1", Kind: "ConfigMap", Data: data})
	case r.Method == http.MethodPatch && r.URL.Path == configMapPath:
		raw, _ := io.ReadAll(r.Body)
		var body kubernetes.Object
		json.Unmarshal(raw, &body)
		b.applies = append(b.applies, appliedObject{path: r.URL.Path, fieldManager: r.URL.Query().Get("fieldManager"), body: body, raw: raw})
		var data map[string]string
		if len(body.Data) > 0 {
			json.Unmarshal(body.Data, &data)
		}
		// Server-side apply: the audit manager owns only audit.hcl.
		if v, ok := data[auditConfigKey]; ok {
			b.data[auditConfigKey] = v
		} else {
			delete(b.data, auditConfigKey)
		}
		w.Write(raw)
	default:
		b.t.Errorf("unexpected cluster request %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusInternalServerError)
	}
}

func (b *auditBed) bao(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if r.Method != http.MethodGet || r.URL.Path != "/v1/sys/audit" {
		b.t.Errorf("unexpected OpenBao request %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	data := map[string]any{}
	for _, d := range b.devices {
		data[d+"/"] = map[string]any{"type": "file", "path": d + "/"}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"data": data})
}

// sync is the kubelet updating the mounted file.
func (b *auditBed) sync() {
	b.mu.Lock()
	b.mounted = b.data[auditConfigKey]
	b.mu.Unlock()
}

func (b *auditBed) mountedAudit(context.Context) (string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.mounted, b.podErr
}

func (b *auditBed) reload(context.Context) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.reloads++
	if b.podErr != nil {
		return b.podErr
	}
	if b.reloadTakes {
		b.devices = nil
		if strings.Contains(b.mounted, `audit "file" "workload"`) {
			b.devices = []string{auditDevice}
		}
	}
	return nil
}

func (b *auditBed) log(_ context.Context, since time.Duration) (io.ReadCloser, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.logSince = since
	if b.podErr != nil {
		return nil, b.podErr
	}
	return io.NopCloser(strings.NewReader(b.logText)), nil
}

// Turning the audit on goes in steps: apply, wait for the file, SIGHUP;
// then a call with nothing to change makes only the ConfigMap GET.
func TestSetWorkloadAudit_OnInSteps(t *testing.T) {
	ctx := context.Background()
	b, p := newAuditBed(t)

	err := p.SetWorkloadAudit(ctx, true)
	if !errors.Is(err, reconcile.ErrWorkloadAuditPending) {
		t.Fatalf("first call = %v, want pending", err)
	}
	if len(b.applies) != 1 || b.applies[0].fieldManager != AuditFieldManager || b.data[auditConfigKey] != auditConfigHCL ||
		b.data["server.hcl"] != serverConfigHCL {
		t.Fatalf("applies %+v, data %v", b.applies, b.data)
	}
	if !strings.Contains(string(b.applies[0].raw), `file_path = \"stdout\"`) {
		t.Errorf("applied %s", b.applies[0].raw)
	}
	// The kubelet hasn't updated the file yet: still pending, no reload.
	if err := p.SetWorkloadAudit(ctx, true); !errors.Is(err, reconcile.ErrWorkloadAuditPending) || b.reloads != 0 {
		t.Fatalf("before the file = %v, reloads %d", err, b.reloads)
	}
	b.sync()
	if err := p.SetWorkloadAudit(ctx, true); err != nil || b.reloads != 1 {
		t.Fatalf("after the file = %v, reloads %d", err, b.reloads)
	}
	if len(b.applies) != 1 {
		t.Errorf("applied again: %d", len(b.applies))
	}
	// Confirmed: nothing more than the GET.
	b.devices = nil // even if OpenBao were asked, it isn't
	if err := p.SetWorkloadAudit(ctx, true); err != nil || b.reloads != 1 {
		t.Errorf("confirmed call = %v, reloads %d", err, b.reloads)
	}
}

// Turning it off removes only audit.hcl (applying no data), and SIGHUP
// takes the device away.
func TestSetWorkloadAudit_Off(t *testing.T) {
	ctx := context.Background()
	b, p := newAuditBed(t)
	b.data[auditConfigKey] = auditConfigHCL
	b.mounted = auditConfigHCL
	b.devices = []string{auditDevice}

	if err := p.SetWorkloadAudit(ctx, false); !errors.Is(err, reconcile.ErrWorkloadAuditPending) {
		t.Fatalf("first call = %v", err)
	}
	if len(b.applies) != 1 || b.applies[0].fieldManager != AuditFieldManager || len(b.applies[0].body.Data) != 0 {
		t.Fatalf("applies %+v", b.applies)
	}
	if _, ok := b.data[auditConfigKey]; ok || b.data["server.hcl"] != serverConfigHCL {
		t.Fatalf("data %v", b.data)
	}
	b.sync()
	if err := p.SetWorkloadAudit(ctx, false); err != nil || b.reloads != 1 || len(b.devices) != 0 {
		t.Fatalf("after the file = %v, reloads %d, devices %v", err, b.reloads, b.devices)
	}
}

// Already as asked (OpenBao lists what the file says): no apply and no
// reload, only confirmed.
func TestSetWorkloadAudit_AlreadyInEffect(t *testing.T) {
	ctx := context.Background()
	for _, on := range []bool{true, false} {
		b, p := newAuditBed(t)
		if on {
			b.data[auditConfigKey], b.mounted, b.devices = auditConfigHCL, auditConfigHCL, []string{auditDevice}
		}
		if err := p.SetWorkloadAudit(ctx, on); err != nil || len(b.applies) != 0 || b.reloads != 0 {
			t.Errorf("on=%v: %v, applies %d, reloads %d", on, err, len(b.applies), b.reloads)
		}
	}
}

// A reload OpenBao doesn't take stays pending (and is sent again next
// time); a changed ConfigMap forgets what was confirmed.
func TestSetWorkloadAudit_ReloadNotTakenAndDrift(t *testing.T) {
	ctx := context.Background()
	b, p := newAuditBed(t)
	b.data[auditConfigKey], b.mounted = auditConfigHCL, auditConfigHCL
	b.reloadTakes = false
	if err := p.SetWorkloadAudit(ctx, true); !errors.Is(err, reconcile.ErrWorkloadAuditPending) || b.reloads != 1 {
		t.Fatalf("not taken = %v, reloads %d", err, b.reloads)
	}
	b.reloadTakes = true
	if err := p.SetWorkloadAudit(ctx, true); err != nil || b.reloads != 2 {
		t.Fatalf("taken = %v, reloads %d", err, b.reloads)
	}
	// Someone removed audit.hcl by hand: applied again.
	delete(b.data, auditConfigKey)
	if err := p.SetWorkloadAudit(ctx, true); !errors.Is(err, reconcile.ErrWorkloadAuditPending) || len(b.applies) != 1 {
		t.Fatalf("drift = %v, applies %d", err, len(b.applies))
	}
}

// Failures are errors, not pending; without a cluster there's no audit.
func TestSetWorkloadAudit_Failures(t *testing.T) {
	ctx := context.Background()
	b, p := newAuditBed(t)
	b.data[auditConfigKey], b.mounted = auditConfigHCL, auditConfigHCL
	b.podErr = errors.New("exec refused")
	if err := p.SetWorkloadAudit(ctx, true); err == nil || errors.Is(err, reconcile.ErrWorkloadAuditPending) {
		t.Errorf("exec refused = %v", err)
	}
	bare := NewProvider(nil)
	if err := bare.SetWorkloadAudit(ctx, true); !errors.Is(err, reconcile.ErrWorkloadAuditUnsupported) {
		t.Errorf("no cluster = %v", err)
	}
}

// auditSecret is a Secret whose value path is secret/data/sec-a/app/a.
var auditSecret = resource.Secret{Metadata: resource.Metadata{ID: "sec-a", Name: "a"}, Spec: resource.SecretSpec{Path: "app/a"}}

const workloadPrincipal = "01a26f9b-d197-7506-8ca1-783c6d5a5e75"

// auditLine builds an audit entry shaped as OpenBao 2.7.1 writes them
// (T001; the request entry is the same without response and error).
func auditLine(typ, op, path, role string, policies []string, version int, errText string) string {
	e := map[string]any{
		"time": "2026-12-13T12:00:00.123456Z",
		"type": typ,
		"auth": map[string]any{
			"client_token": "hmac-sha256:aaaa", "accessor": "hmac-sha256:bbbb", "display_name": "kubernetes-ns-sa",
			"policies": policies, "metadata": map[string]any{"role": role, "service_account_name": "sa", "service_account_namespace": "ns"},
		},
		"request": map[string]any{"id": "r1", "operation": op, "mount_type": "kv", "path": path,
			"data": map[string]any{"data": map[string]any{"password": "hmac-sha256:cccc"}}},
	}
	if typ == "response" {
		resp := map[string]any{"mount_type": "kv"}
		if version > 0 {
			resp["data"] = map[string]any{"created_time": "hmac-sha256:dddd", "destroyed": false, "version": version}
		}
		e["response"] = resp
		if errText != "" {
			e["error"] = errText
		}
	}
	b, _ := json.Marshal(e)
	return string(b)
}

const valueA = "secret/data/sec-a/app/a"

func TestAuditEntry(t *testing.T) {
	p := NewProvider(nil)
	wl := workloadNamePrefix + workloadPrincipal
	for _, tc := range []struct {
		name string
		line string
		ok   bool
		want reconcile.SecretAccessEntry
	}{
		{name: "a workload's read", line: auditLine("response", "read", valueA, wl, []string{"default", wl}, 0, ""), ok: true,
			want: reconcile.SecretAccessEntry{Operation: "read", Outcome: "allowed", By: reconcile.Accessor{Type: "workload", PrincipalID: workloadPrincipal}}},
		{name: "a workload's write", line: auditLine("response", "update", valueA, wl, nil, 4, ""), ok: true,
			want: reconcile.SecretAccessEntry{Operation: "write", Outcome: "allowed", By: reconcile.Accessor{Type: "workload", PrincipalID: workloadPrincipal}}},
		{name: "a refused write", line: auditLine("response", "create", valueA, wl, nil, 0, "1 error occurred:\n\t* permission denied\n\n"), ok: true,
			want: reconcile.SecretAccessEntry{Operation: "write", Outcome: "denied", By: reconcile.Accessor{Type: "workload", PrincipalID: workloadPrincipal}}},
		{name: "Serendip's read (root)", line: auditLine("response", "read", valueA, "", []string{"root"}, 0, ""), ok: true,
			want: reconcile.SecretAccessEntry{Operation: "read", Outcome: "allowed", By: reconcile.Accessor{Type: "serendip"}}},
		{name: "someone else's delete that failed", line: auditLine("response", "delete", valueA, "", []string{"ops"}, 0, "internal error"), ok: true,
			want: reconcile.SecretAccessEntry{Operation: "delete", Outcome: "failed", By: reconcile.Accessor{Type: "other"}}},
		{name: "a role that isn't a workload's", line: auditLine("response", "read", valueA, "serendip-wl-not a principal", nil, 0, ""), ok: true,
			want: reconcile.SecretAccessEntry{Operation: "read", Outcome: "allowed", By: reconcile.Accessor{Type: "other"}}},
		{name: "the request entry", line: auditLine("request", "read", valueA, wl, nil, 0, "")},
		{name: "another Secret", line: auditLine("response", "read", "secret/data/sec-b/app/a", wl, nil, 0, "")},
		{name: "the metadata path", line: auditLine("response", "read", "secret/metadata/sec-a/app/a", "", []string{"root"}, 0, "")},
		{name: "a longer path", line: auditLine("response", "read", valueA+"/x", wl, nil, 0, "")},
		{name: "OpenBao's own log line", line: `2026-12-13T11:54:18.852Z [INFO]  core: vault is unsealed`},
		{name: "not JSON", line: `{"time":`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := p.AuditEntry(auditSecret, tc.line)
			if ok != tc.ok {
				t.Fatalf("ok = %v, want %v", ok, tc.ok)
			}
			if !ok {
				return
			}
			tc.want.Time = time.Date(2026, 12, 13, 12, 0, 0, 123456000, time.UTC)
			if got != tc.want {
				t.Errorf("entry %+v, want %+v", got, tc.want)
			}
		})
	}
}

// The source names OpenBao's container log, and phrases that match only
// answers on this Secret's value path: the metadata path and another
// Secret's don't hold them.
func TestAuditLogSource(t *testing.T) {
	src, err := NewProvider(nil).AuditLogSource(auditSecret)
	if err != nil {
		t.Fatal(err)
	}
	if src.Partition != "serendip-system" || src.Instance != "openbao-0" || src.Container != "openbao" {
		t.Errorf("source %+v", src)
	}
	match := func(line string) bool {
		for _, ph := range src.Phrases {
			if !strings.Contains(line, ph) {
				return false
			}
		}
		return true
	}
	wl := workloadNamePrefix + workloadPrincipal
	if !match(auditLine("response", "read", valueA, wl, nil, 0, "")) {
		t.Errorf("phrases %q don't match the value's answer", src.Phrases)
	}
	for _, line := range []string{
		auditLine("request", "read", valueA, wl, nil, 0, ""),
		auditLine("response", "read", "secret/metadata/sec-a/app/a", "", []string{"root"}, 0, ""),
		auditLine("response", "read", "secret/data/sec-ab/app/a", wl, nil, 0, ""),
	} {
		if match(line) {
			t.Errorf("phrases %q match %s", src.Phrases, line)
		}
	}
	for _, ph := range src.Phrases {
		if strings.ContainsAny(ph, `'\`) {
			t.Errorf("phrase %q holds a quote or a backslash", ph)
		}
	}
}

// AuditedWriter finds the answer to the write that made the version, in
// the log's last auditLookback.
func TestAuditedWriter(t *testing.T) {
	wl := workloadNamePrefix + workloadPrincipal
	log := strings.Join([]string{
		`2026-12-13T11:54:18.852Z [INFO]  core: adding new audit device: path=workload/`,
		auditLine("request", "update", valueA, wl, nil, 0, ""),
		auditLine("response", "update", valueA, wl, nil, 2, ""),
		auditLine("response", "create", valueA, wl, nil, 0, "permission denied"),
		auditLine("response", "update", "secret/data/sec-b/app/a", wl, nil, 3, ""),
		auditLine("response", "update", valueA, "", []string{"root"}, 3, ""),
		auditLine("response", "read", valueA, wl, nil, 0, ""),
	}, "\n") + "\n"
	ctx := context.Background()
	for _, tc := range []struct {
		name    string
		version int64
		want    reconcile.AuditedWriter
	}{
		{name: "a workload's write", version: 2, want: reconcile.AuditedWriter{Found: true, PrincipalID: workloadPrincipal}},
		{name: "Serendip's credentials", version: 3, want: reconcile.AuditedWriter{Found: true}},
		{name: "not in the log", version: 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, p := newAuditBed(t)
			b.logText = log
			got, err := p.AuditedWriter(ctx, auditSecret, tc.version)
			if err != nil || got != tc.want {
				t.Errorf("AuditedWriter = %+v, %v; want %+v", got, err, tc.want)
			}
			if b.logSince != auditLookback {
				t.Errorf("read the log since %s", b.logSince)
			}
		})
	}
}

// Known off, no version, or no cluster: the log isn't read. A log that
// can't be read is an error.
func TestAuditedWriter_NotRead(t *testing.T) {
	ctx := context.Background()
	b, p := newAuditBed(t)
	b.podErr = errors.New("no pod")
	p.audit.confirmed.Store(auditOff)
	if got, err := p.AuditedWriter(ctx, auditSecret, 2); err != nil || got.Found {
		t.Errorf("known off = %+v, %v", got, err)
	}
	p.audit.confirmed.Store(auditUnknown)
	if got, err := p.AuditedWriter(ctx, auditSecret, 0); err != nil || got.Found {
		t.Errorf("no version = %+v, %v", got, err)
	}
	if _, err := p.AuditedWriter(ctx, auditSecret, 2); err == nil {
		t.Error("an unreadable log isn't an error")
	}
	if got, err := NewProvider(nil).AuditedWriter(ctx, auditSecret, 2); err != nil || got.Found {
		t.Errorf("no cluster = %+v, %v", got, err)
	}
}

// scanLines hands over every line, the last without a newline too, and
// skips one longer than the bound without losing the next.
func TestScanLines(t *testing.T) {
	long := strings.Repeat("x", 200<<10)
	in := "a\n" + long + "\nb\n" + strings.Repeat("y", 100<<10) + "\nc"
	var got []string
	if err := scanLines(strings.NewReader(in), 150<<10, func(line []byte) {
		s := strings.TrimSuffix(string(line), "\n")
		if len(s) > 10 {
			s = s[:1] + "…"
		}
		got = append(got, s)
	}); err != nil {
		t.Fatal(err)
	}
	if want := []string{"a", "b", "y…", "c"}; strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("lines %v, want %v", got, want)
	}
}

func TestClient_AuditDevices(t *testing.T) {
	client, _ := newTestServerClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"workload/":{"type":"file"},"data":{"workload/":{"type":"file"},"other/":{"type":"file"}}}`))
	})
	got, err := client.AuditDevices(context.Background())
	if err != nil || strings.Join(got, ",") != "other,workload" {
		t.Errorf("AuditDevices = %v, %v", got, err)
	}
}

// testdata/audit-2.7.1.jsonl is three answers OpenBao 2.7.1 logged on
// serendip-t018 (T011, 2026-12-13; HMACs and request IDs redacted): a
// workload's write (version 4), another's read, and its refused write.
func TestAuditEntry_RealLines(t *testing.T) {
	raw, err := os.ReadFile("testdata/audit-2.7.1.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	sec := resource.Secret{Metadata: resource.Metadata{ID: "01a26f9b-ce30-7e4f-b9b3-8f51a86fc9e6"}, Spec: resource.SecretSpec{Path: "t036h/a"}}
	p := NewProvider(nil)
	src, _ := p.AuditLogSource(sec)
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	w := reconcile.Accessor{Type: reconcile.AccessorWorkload, PrincipalID: "01a26f9b-d197-7506-8ca1-783c6d5a5e75"}
	v := reconcile.Accessor{Type: reconcile.AccessorWorkload, PrincipalID: "01a26f9b-d239-772a-aa57-d7a1f70a92ee"}
	want := []reconcile.SecretAccessEntry{
		{Operation: "write", Outcome: "allowed", By: w},
		{Operation: "read", Outcome: "allowed", By: v},
		{Operation: "write", Outcome: "denied", By: v},
	}
	if len(lines) != len(want) {
		t.Fatalf("%d lines", len(lines))
	}
	for i, line := range lines {
		for _, ph := range src.Phrases {
			if !strings.Contains(line, ph) {
				t.Errorf("line %d lacks the phrase %q", i, ph)
			}
		}
		got, ok := p.AuditEntry(sec, line)
		got.Time = time.Time{}
		if !ok || got != want[i] {
			t.Errorf("line %d: %+v, %v; want %+v", i, got, ok, want[i])
		}
	}
	e, _ := parseAuditLine([]byte(lines[0]))
	if e.version() != 4 || !e.isWrite() {
		t.Errorf("the write's version %d", e.version())
	}
}
