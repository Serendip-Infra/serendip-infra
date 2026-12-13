package openbao

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// The opt-in workload audit (spec 036 item 13, plan decision 15). OpenBao
// 2.7 refuses to turn audit devices on through its API (T001), so the
// device is declared in its config and reloaded by SIGHUP, as the TLS
// certificate is. It writes JSON entries to OpenBao's stdout, where the
// logs package collects them like any pod's log.
//
// The declaration is its own file, audit.hcl, in OpenBao's ConfigMap,
// applied under its own field manager (AuditFieldManager): the Deployer's
// apply of server.hcl never removes it, and turning the audit off removes
// only it. OpenBao reads every file in its config directory, at start and
// on SIGHUP.
//
// OpenBao has no audit filter (Vault's is Enterprise-only), so every
// caller is audited, Serendip's own checks included (RP-225).

const (
	// AuditFieldManager owns audit.hcl in OpenBao's ConfigMap.
	AuditFieldManager = "serendip-openbao-audit"
	// auditConfigKey is the ConfigMap key, and file, holding the device.
	auditConfigKey = "audit.hcl"
	// auditDevice is the device's path.
	auditDevice = "workload"
	// auditConfigHCL declares the device: JSON entries on stdout. Values
	// and tokens in them are HMAC'd (T001).
	auditConfigHCL = `audit "file" "` + auditDevice + `" {
  options {
    file_path = "stdout"
  }
}
`
	// auditLookback is how far back AuditedWriter reads OpenBao's log for
	// a write: a write is noticed within a resync, and this leaves room
	// for passes that were missed.
	auditLookback = 10 * time.Minute
	// maxAuditLine is the longest log line read as an entry; a longer one
	// is skipped.
	maxAuditLine = 1 << 20
	// reloadChecks and reloadCheckEvery bound the wait for OpenBao to
	// take a reloaded config.
	reloadChecks     = 10
	reloadCheckEvery = 300 * time.Millisecond
)

// Audit states, as auditState.confirmed holds them.
const (
	auditUnknown int32 = iota
	auditOff
	auditOn
)

// auditState is what SetWorkloadAudit last saw in effect.
type auditState struct {
	// mu serialises SetWorkloadAudit.
	mu sync.Mutex
	// confirmed is auditUnknown, auditOff or auditOn: in effect, as last
	// seen. AuditedWriter reads it without mu.
	confirmed atomic.Int32
	// pod, when set, replaces OpenBao's pod (tests).
	pod auditPod
}

// auditPod is what the audit does in OpenBao's pod.
type auditPod interface {
	// mountedAudit is the content of the audit.hcl OpenBao would load
	// now, "" when there's none.
	mountedAudit(ctx context.Context) (string, error)
	// reload makes OpenBao load its config again.
	reload(ctx context.Context) error
	// log streams OpenBao's log since that long ago.
	log(ctx context.Context, since time.Duration) (io.ReadCloser, error)
}

func (p *Provider) auditPod() auditPod {
	if p.audit.pod != nil {
		return p.audit.pod
	}
	return openBaoPod{client: p.cluster}
}

var _ reconcile.WorkloadAuditor = (*Provider)(nil)

// SetWorkloadAudit makes OpenBao's workload audit device on or off. Once
// it's seen in effect, a call with nothing to change costs one GET of the
// ConfigMap. A change goes in steps, each call taking the next that's due:
//  1. apply audit.hcl (or remove it), then pending;
//  2. pending until the kubelet has updated the mounted file (about 60 s
//     on kind, T001);
//  3. SIGHUP, then check OpenBao lists the device (or doesn't).
func (p *Provider) SetWorkloadAudit(ctx context.Context, on bool) error {
	if p.cluster == nil {
		return reconcile.ErrWorkloadAuditUnsupported
	}
	p.audit.mu.Lock()
	defer p.audit.mu.Unlock()
	want, wantState := "", auditOff
	if on {
		want, wantState = auditConfigHCL, auditOn
	}
	cm, err := p.cluster.Get(ctx, namespacedPath("configmaps", ConfigMapName))
	if err != nil {
		return fmt.Errorf("read ConfigMap %s: %w", ConfigMapName, err)
	}
	have, err := configMapValue(cm, auditConfigKey)
	if err != nil {
		return fmt.Errorf("ConfigMap %s: %w", ConfigMapName, err)
	}
	if have != want {
		p.audit.confirmed.Store(auditUnknown)
		if err := applyAuditConfig(ctx, p.cluster, want); err != nil {
			return fmt.Errorf("apply ConfigMap %s: %w", ConfigMapName, err)
		}
		return fmt.Errorf("%w: its configuration is written, and OpenBao's pod is yet to see it", reconcile.ErrWorkloadAuditPending)
	}
	if p.audit.confirmed.Load() == wantState {
		return nil
	}
	enabled, err := p.auditEnabled(ctx)
	if err != nil {
		return err
	}
	if enabled == on {
		p.audit.confirmed.Store(wantState)
		return nil
	}
	pod := p.auditPod()
	mounted, err := pod.mountedAudit(ctx)
	if err != nil {
		return fmt.Errorf("read OpenBao's mounted audit configuration: %w", err)
	}
	if mounted != want {
		return fmt.Errorf("%w: waiting for the kubelet to update OpenBao's configuration file", reconcile.ErrWorkloadAuditPending)
	}
	if err := pod.reload(ctx); err != nil {
		return fmt.Errorf("send SIGHUP to OpenBao: %w", err)
	}
	// OpenBao reloads as it handles the signal.
	for range reloadChecks {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(reloadCheckEvery):
		}
		if enabled, err = p.auditEnabled(ctx); err == nil && enabled == on {
			p.audit.confirmed.Store(wantState)
			return nil
		}
	}
	if err != nil {
		return err
	}
	return fmt.Errorf("%w: OpenBao hasn't taken its reloaded configuration yet", reconcile.ErrWorkloadAuditPending)
}

// auditEnabled says whether OpenBao lists the workload audit device.
func (p *Provider) auditEnabled(ctx context.Context) (bool, error) {
	var devices []string
	err := p.retried(ctx, func() error {
		var err error
		devices, err = p.client.AuditDevices(ctx)
		return err
	})
	if err != nil {
		return false, fmt.Errorf("list OpenBao's audit devices: %w", err)
	}
	return slices.Contains(devices, auditDevice), nil
}

// configMapValue is key's value in cm's data, "" when it has none.
func configMapValue(cm kubernetes.Object, key string) (string, error) {
	if len(cm.Data) == 0 {
		return "", nil
	}
	var data map[string]string
	if err := json.Unmarshal(cm.Data, &data); err != nil {
		return "", fmt.Errorf("decode data: %w", err)
	}
	return data[key], nil
}

// applyAuditConfig applies audit.hcl as content under AuditFieldManager;
// "" applies no data, which removes the key only that manager owns.
func applyAuditConfig(ctx context.Context, client *kubernetes.Client, content string) error {
	obj := kubernetes.Object{
		APIVersion: "v1",
		Kind:       "ConfigMap",
		Metadata:   kubernetes.ObjectMeta{Name: ConfigMapName, Namespace: Namespace},
	}
	if content != "" {
		data, err := json.Marshal(map[string]string{auditConfigKey: content})
		if err != nil {
			return err
		}
		obj.Data = data
	}
	_, err := client.Apply(ctx, namespacedPath("configmaps", ConfigMapName), obj, AuditFieldManager)
	return err
}

// auditEntry is the part of one OpenBao audit entry read here. Values,
// tokens and accessors in it are HMAC'd; the path, the operation, numbers
// and the auth metadata aren't (T001).
type auditEntry struct {
	Time time.Time `json:"time"`
	Type string    `json:"type"`
	Auth struct {
		Policies []string          `json:"policies"`
		Metadata map[string]string `json:"metadata"`
	} `json:"auth"`
	Request struct {
		Operation string `json:"operation"`
		Path      string `json:"path"`
	} `json:"request"`
	Response struct {
		Data map[string]any `json:"data"`
	} `json:"response"`
	Error string `json:"error"`
}

// parseAuditLine reads line as an audit entry; false for OpenBao's other
// log lines.
func parseAuditLine(line []byte) (auditEntry, bool) {
	line = bytes.TrimSpace(line)
	if len(line) == 0 || line[0] != '{' {
		return auditEntry{}, false
	}
	var e auditEntry
	if err := json.Unmarshal(line, &e); err != nil || e.Type == "" {
		return auditEntry{}, false
	}
	return e, true
}

// accessor is who made e's call: a workload's sign-in names its role
// (workloadName), and Serendip uses the root token; anyone else is other.
func (e auditEntry) accessor() reconcile.Accessor {
	if id, ok := strings.CutPrefix(e.Auth.Metadata["role"], workloadNamePrefix); ok && checkPrincipalID(id) == nil {
		return reconcile.Accessor{Type: reconcile.AccessorWorkload, PrincipalID: id}
	}
	if slices.Contains(e.Auth.Policies, "root") {
		return reconcile.Accessor{Type: reconcile.AccessorSerendip}
	}
	return reconcile.Accessor{Type: reconcile.AccessorOther}
}

// version is the KV v2 version a write's answer names, 0 when none.
func (e auditEntry) version() int64 {
	if v, ok := e.Response.Data["version"].(float64); ok && v > 0 && v == float64(int64(v)) {
		return int64(v)
	}
	return 0
}

// isWrite says whether e is an operation that writes a value.
func (e auditEntry) isWrite() bool {
	switch e.Request.Operation {
	case "create", "update", "patch":
		return true
	}
	return false
}

var _ reconcile.SecretWriterAuditor = (*Provider)(nil)

// AuditedWriter finds the write that made version of sec's value in
// OpenBao's log of the last auditLookback, from the audit entry that
// answered it. Not found while the audit is known to be off, or when the
// log no longer holds the write (OpenBao restarted, or it's older).
func (p *Provider) AuditedWriter(ctx context.Context, sec resource.Secret, version int64) (reconcile.AuditedWriter, error) {
	if p.cluster == nil || version <= 0 || p.audit.confirmed.Load() == auditOff {
		return reconcile.AuditedWriter{}, nil
	}
	rc, err := p.auditPod().log(ctx, auditLookback)
	if err != nil {
		return reconcile.AuditedWriter{}, fmt.Errorf("read OpenBao's log: %w", err)
	}
	defer rc.Close()
	path := valuePath(sec)
	var found reconcile.AuditedWriter
	err = scanLines(rc, maxAuditLine, func(line []byte) {
		e, ok := parseAuditLine(line)
		if !ok || e.Type != "response" || e.Request.Path != path || e.Error != "" || !e.isWrite() || e.version() != version {
			return
		}
		found = reconcile.AuditedWriter{Found: true}
		if by := e.accessor(); by.Type == reconcile.AccessorWorkload {
			found.PrincipalID = by.PrincipalID
		}
	})
	return found, err
}

// scanLines calls fn with each line of r, skipping any longer than max.
func scanLines(r io.Reader, max int, fn func(line []byte)) error {
	br := bufio.NewReaderSize(r, 64<<10)
	var long []byte
	skipping := false
	for {
		chunk, err := br.ReadSlice('\n')
		switch {
		case errors.Is(err, bufio.ErrBufferFull):
			if !skipping {
				long = append(long, chunk...)
				if len(long) > max {
					long, skipping = nil, true
				}
			}
			continue
		case err != nil && !errors.Is(err, io.EOF):
			return err
		}
		if !skipping {
			if len(long) > 0 {
				long = append(long, chunk...)
				if len(long) <= max {
					fn(long)
				}
			} else {
				fn(chunk)
			}
		}
		long, skipping = long[:0], false
		if err != nil {
			return nil
		}
	}
}

var _ reconcile.SecretAuditReader = (*Provider)(nil)

// AuditLogSource is OpenBao's container log, the answers to calls on
// sec's value path. The phrase names the path by sec's ID, which the
// server chose, so it's safe in any query; AuditEntry checks the full
// path.
func (p *Provider) AuditLogSource(sec resource.Secret) (reconcile.PlatformLogSource, error) {
	return reconcile.PlatformLogSource{
		Partition: Namespace, Instance: podName, Container: containerName,
		Phrases: []string{`"type":"response"`, `"path":"` + DefaultKVMount + "/data/" + idSegment(sec) + "/"},
	}, nil
}

// idSegment is sec's ID as storageKey writes it.
func idSegment(sec resource.Secret) string {
	key := storageKey(sec)
	return key[:strings.IndexByte(key, '/')]
}

// AuditEntry reads one line of OpenBao's log as an access to sec's value:
// the answer to a call on its value path. It never carries a value: the
// entry's are HMAC'd, and none is copied.
func (p *Provider) AuditEntry(sec resource.Secret, line string) (reconcile.SecretAccessEntry, bool) {
	e, ok := parseAuditLine([]byte(line))
	if !ok || e.Type != "response" || e.Request.Path != valuePath(sec) {
		return reconcile.SecretAccessEntry{}, false
	}
	op := reconcile.SecretOperationOther
	switch {
	case e.Request.Operation == "read":
		op = reconcile.SecretOperationRead
	case e.isWrite():
		op = reconcile.SecretOperationWrite
	case e.Request.Operation == "delete":
		op = reconcile.SecretOperationDelete
	}
	outcome := reconcile.AccessAllowed
	switch {
	case strings.Contains(e.Error, "permission denied"):
		outcome = reconcile.AccessDenied
	case e.Error != "":
		outcome = reconcile.AccessFailed
	}
	return reconcile.SecretAccessEntry{Time: e.Time.UTC(), Operation: op, Outcome: outcome, By: e.accessor()}, true
}

func (p openBaoPod) mountedAudit(ctx context.Context) (string, error) {
	out, err := p.client.Exec(ctx, Namespace, podName, containerName,
		[]string{"sh", "-c", "cat /openbao/config/" + auditConfigKey + " 2>/dev/null || true"})
	return string(out), err
}

func (p openBaoPod) log(ctx context.Context, since time.Duration) (io.ReadCloser, error) {
	return p.client.Stream(ctx, fmt.Sprintf("/api/v1/namespaces/%s/pods/%s/log?container=%s&sinceSeconds=%d",
		Namespace, podName, containerName, int(since.Seconds())))
}
