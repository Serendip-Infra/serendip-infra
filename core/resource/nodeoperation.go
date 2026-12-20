package resource

import (
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// KindNodeOperation is one approved host action for one Node's agent
// (spec 031 plan decision 2). It exists only because an executed
// Approval (or an approved topology plan's step) created it; the agent
// never invents one. Azure: an Arc machine's run command.
const KindNodeOperation Kind = "NodeOperation"

// NodeOperationType is the fixed set of things an agent can be asked to
// do. There is no free-form command (RP-175).
type NodeOperationType string

const (
	// OpAdopt: report the machine's cluster settings for a machine that
	// is already a cluster member (the primary, or one joined by hand).
	OpAdopt NodeOperationType = "adopt"
	// OpIssueJoinToken: on the primary, make a short-lived worker join
	// token. Its result travels in memory only (plan decision 7).
	OpIssueJoinToken NodeOperationType = "issueJoinToken"
	// OpReadServerToken: on the primary, read the control-plane join
	// credential, for an approved plan step only.
	OpReadServerToken NodeOperationType = "readServerToken"
	OpJoinWorker      NodeOperationType = "joinWorker"
	OpJoinServer      NodeOperationType = "joinServer"
	// OpBackupDatastore and OpConvertDatastore: the HA plan's guarded
	// conversion of the primary's datastore.
	OpBackupDatastore  NodeOperationType = "backupDatastore"
	OpConvertDatastore NodeOperationType = "convertDatastore"
	OpRestartCluster   NodeOperationType = "restartCluster"
	// OpDisableBundledIngress: on a control-plane member, turn the
	// cluster's bundled ingress controller off and restart the cluster's
	// service; reports the settings afresh (spec 037).
	OpDisableBundledIngress NodeOperationType = "disableBundledIngress"
	// OpPrepareReplicatedStorage: set the machine up for the replicated
	// storage package; reports what it changed (spec 032 T016).
	OpPrepareReplicatedStorage NodeOperationType = "prepareReplicatedStorage"
	// OpLeave: uninstall the cluster from the machine and clean up.
	OpLeave NodeOperationType = "leave"
)

// nodeOpRequired are the parameters each type can't run without; the
// others in nodeOpParams are optional (an address the agent otherwise
// chooses itself).
var nodeOpRequired = map[NodeOperationType][]string{
	OpIssueJoinToken:   {"forNode"},
	OpReadServerToken:  {"forNode"},
	OpJoinWorker:       {"version", "server"},
	OpJoinServer:       {"version", "server"},
	OpConvertDatastore: {"backup"},
	OpLeave:            {"role"},
}

// nodeOpParams are each type's allowed parameters. None is a secret: a
// credential is handed to the agent in its claim answer, never stored
// (plan decision 7).
var nodeOpParams = map[NodeOperationType][]string{
	OpAdopt:           nil,
	OpIssueJoinToken:  {"forNode"},
	OpReadServerToken: {"forNode"},
	// settings are the cluster's settings, as the primary's adopt reported
	// them: a new member must share them as server flags (plan decision
	// 10); a worker takes only the host settings its network needs from
	// them (bug #527).
	OpJoinWorker:               {"version", "server", "address", "settings"},
	OpJoinServer:               {"version", "server", "address", "settings"},
	OpBackupDatastore:          nil,
	OpConvertDatastore:         {"backup"},
	OpRestartCluster:           nil,
	OpLeave:                    {"role"},
	OpDisableBundledIngress:    nil,
	OpPrepareReplicatedStorage: nil,
}

// nodeOpResults are the result keys each type may report. The two token
// operations report none: their token goes to serendipd's memory through
// a separate call, never into the record (plan decision 7).
var nodeOpResults = map[NodeOperationType][]string{
	OpAdopt:            {"clusterVersion", "datastore", "settings"},
	OpIssueJoinToken:   nil,
	OpReadServerToken:  nil,
	OpJoinWorker:       {"clusterVersion", "clusterName"},
	OpJoinServer:       {"clusterVersion", "clusterName"},
	OpBackupDatastore:  {"backup", "bytes"},
	OpConvertDatastore: {"datastore"},
	OpRestartCluster:   nil,
	OpLeave:            {"leftovers"},
	// settings: the member's settings read after the change, as adopt's.
	OpDisableBundledIngress:    {"settings"},
	OpPrepareReplicatedStorage: {"changed"},
}

var (
	// versionRE is a cluster version, such as v1.2.3+build1.
	versionRE = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+[0-9A-Za-z.+-]{0,40}$`)
	// backupRE is an absolute path of plain segments.
	backupRE = regexp.MustCompile(`^(/[A-Za-z0-9._-]+)+$`)
	// settingRE is one "name=value" setting: a lower-case name, and a
	// value of the characters addresses, lists and switches use (no
	// blank or quote, so it can't become a second setting).
	settingRE = regexp.MustCompile(`^[a-z][a-z0-9-]{0,63}=[A-Za-z0-9.,:/_-]{1,255}$`)
	// hostRE is a DNS name: labels of letters, digits and hyphens.
	hostRE = regexp.MustCompile(`^([A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?\.)*[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?$`)
)

// hostAddress reports whether a is an address a machine can be reached
// on: not unspecified, loopback, multicast or link-local, and without a
// zone. A 4in6 form is read as its IPv4 address.
func hostAddress(v string) bool {
	a, err := netip.ParseAddr(v)
	if err != nil || a.Zone() != "" {
		return false
	}
	a = a.Unmap()
	return !a.IsUnspecified() && !a.IsLoopback() && !a.IsMulticast() && !a.IsLinkLocalUnicast()
}

// plainPath reports whether p is an absolute path of plain segments, none
// of them "." or "..".
func plainPath(p string) bool {
	if len(p) > 512 || !backupRE.MatchString(p) {
		return false
	}
	for _, seg := range strings.Split(p[1:], "/") {
		if seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

// validParam checks one parameter's value by what it is: a bare server
// URL (no user, path or query, so nothing can ride in it), an IP address,
// a version, a path, a Node ID or a role.
func validParam(k, v string) bool {
	switch k {
	case "server":
		u, err := url.Parse(v)
		if err != nil || u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
			(u.Path != "" && u.Path != "/") || u.Port() == "" {
			return false
		}
		port, err := strconv.Atoi(u.Port())
		h := u.Hostname()
		return err == nil && port > 0 && port < 65536 && len(h) <= 253 && (hostAddress(h) || hostRE.MatchString(h))
	case "address":
		return hostAddress(v)
	case "version":
		return versionRE.MatchString(v)
	case "backup":
		return plainPath(v)
	case "forNode":
		return idRE.MatchString(v) && v != "." && v != ".."
	case "role":
		return NodeRole(v).Valid()
	case "settings":
		return validSettings(v)
	}
	return false
}

// MaxSettingsLen bounds a settings line, as an adopt result carries it.
const MaxSettingsLen = 1000

// validSettings checks a settings line: "name=value" pairs, one blank
// between them, each name once. Which names a cluster takes is the
// agent's to check.
func validSettings(v string) bool {
	if len(v) > MaxSettingsLen {
		return false
	}
	seen := map[string]bool{}
	for _, kv := range strings.Split(v, " ") {
		if !settingRE.MatchString(kv) {
			return false
		}
		name, _, _ := strings.Cut(kv, "=")
		if seen[name] {
			return false
		}
		seen[name] = true
	}
	return true
}

// Valid reports whether t is a known operation type.
func (t NodeOperationType) Valid() bool {
	_, ok := nodeOpParams[t]
	return ok
}

// NodeOperationSpec is what the agent is asked to do.
type NodeOperationSpec struct {
	Type   NodeOperationType `json:"type"`
	Params map[string]string `json:"params,omitempty"`
	// ApprovalID is the Approval that allowed it; PlanID and PlanStep
	// the plan step, when it's one.
	ApprovalID string `json:"approvalId,omitempty"`
	PlanID     string `json:"planId,omitempty"`
	PlanStep   int    `json:"planStep,omitempty"`
}

// NodeOperationPhase is where an operation is.
type NodeOperationPhase string

const (
	OpPending   NodeOperationPhase = "Pending"
	OpClaimed   NodeOperationPhase = "Claimed"
	OpSucceeded NodeOperationPhase = "Succeeded"
	OpFailed    NodeOperationPhase = "Failed"
)

// OperationProgress is one line the agent reported while it worked.
type OperationProgress struct {
	At      time.Time `json:"at"`
	Message string    `json:"message"`
}

// MaxOperationProgress bounds the progress kept per operation.
const MaxOperationProgress = 50

// NodeOperationStatus is recorded by the server from the agent's
// reports.
type NodeOperationStatus struct {
	Status
	Phase      NodeOperationPhase  `json:"phase"`
	ClaimedAt  time.Time           `json:"claimedAt,omitzero"`
	FinishedAt time.Time           `json:"finishedAt,omitzero"`
	Progress   []OperationProgress `json:"progress,omitempty"`
	// Result holds what the operation found (a version, a path); never a
	// secret.
	Result map[string]string `json:"result,omitempty"`
	Error  string            `json:"error,omitempty"`
}

type NodeOperation = Resource[NodeOperationSpec, NodeOperationStatus]

var nodeOpMoves = map[NodeOperationPhase][]NodeOperationPhase{
	OpPending: {OpClaimed, OpFailed},
	OpClaimed: {OpSucceeded, OpFailed},
}

// NodeOperationTransition checks a phase change: an operation is claimed
// once and finishes once.
func NodeOperationTransition(from, to NodeOperationPhase) error {
	if slices.Contains(nodeOpMoves[from], to) {
		return nil
	}
	return invalid("an operation can't move from %q to %q", from, to)
}

// secretish are parameter or result keys that would suggest a secret.
var secretish = []string{"token", "password", "secret", "key", "credential"}

func looksSecret(k string) bool {
	k = strings.ToLower(k)
	for _, s := range secretish {
		if strings.Contains(k, s) {
			return true
		}
	}
	return false
}

// ValidateNodeOperation checks an operation as the server creates it.
func ValidateNodeOperation(m Metadata, s NodeOperationSpec) error {
	if len(m.OwnerRefs) != 1 || m.OwnerRefs[0].Kind != KindNode {
		return invalid("metadata.ownerRefs: an operation is owned by exactly one Node")
	}
	allowed, ok := nodeOpParams[s.Type]
	if !ok {
		return invalid("type: %q is not a node operation", s.Type)
	}
	for k, v := range s.Params {
		if looksSecret(k) {
			return invalid("params.%s: an operation never carries a secret", k)
		}
		if !slices.Contains(allowed, k) {
			return invalid("params.%s: not a parameter of %s", k, s.Type)
		}
		if !validParam(k, v) {
			return invalid("params.%s: not a valid %s", k, k)
		}
	}
	for _, k := range nodeOpRequired[s.Type] {
		if _, ok := s.Params[k]; !ok {
			return invalid("params.%s: %s needs it", k, s.Type)
		}
	}
	if s.ApprovalID == "" && s.PlanID == "" {
		return invalid("an operation needs the Approval or plan that allowed it")
	}
	if err := refID("approvalId", s.ApprovalID, false); err != nil {
		return err
	}
	if err := refID("planId", s.PlanID, false); err != nil {
		return err
	}
	if s.PlanStep < 0 || (s.PlanStep > 0 && s.PlanID == "") {
		return invalid("planStep: only with planId, 1 or more")
	}
	return nil
}

// MaxOperationTextLen bounds a progress line, an error and a result
// value.
const MaxOperationTextLen = 1024

// ValidateOperationReport checks what an agent reports back about an
// operation of type t: only that type's result keys, and plain one-line
// text. It can't tell a secret from other text, so the agent never puts
// one in a report; the token operations may report no result at all.
func ValidateOperationReport(t NodeOperationType, result map[string]string, message, errText string) error {
	allowed, ok := nodeOpResults[t]
	if !ok {
		return invalid("type: %q is not a node operation", t)
	}
	for k, v := range result {
		if !slices.Contains(allowed, k) {
			return invalid("result.%s: not a result of %s", k, t)
		}
		if !validText(v, MaxOperationTextLen) || strings.ContainsAny(v, "\n\t") {
			return invalid("result.%s: at most %d characters, one line", k, MaxOperationTextLen)
		}
	}
	if !validText(message, MaxOperationTextLen) || !validText(errText, MaxOperationTextLen) {
		return invalid("message and error: at most %d characters, no control characters", MaxOperationTextLen)
	}
	return nil
}
